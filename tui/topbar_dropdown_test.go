package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func seedManyTabsApp(t *testing.T, w, h, count int) *App {
	t.Helper()
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	cfg.ShowTabBar = true
	a := newTestAppInternal(t, cfg)
	closePanesAfter(t, a)
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	terms := make([]ship.Terminal, count)
	for i := range count {
		addr := fmt.Sprintf("t%d", i+1)
		terms[i] = ship.Terminal{Address: addr, State: "live", Cwd: "/tmp", Argv: []string{"zsh"}}
	}
	a.session.ApplyInitial(0, terms)
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "alpha-one", "t1")
	for i := 1; i < count; i++ {
		tbID := fmt.Sprintf("tb%d", i+1)
		name := fmt.Sprintf("tab-%02d-long", i+1)
		if i == count-1 {
			name = "final-very-long-label"
		}
		a.session.CreateTabWithID("", "sp1", tbID, name, fmt.Sprintf("t%d", i+1))
	}
	a.session.SelectTab("", "sp1", "tb1")
	return a
}

func findRuneColOnRow(scr uv.Screen, row int, target string) (int, bool) {
	b := scr.Bounds()
	for x := b.Min.X; x < b.Max.X; x++ {
		c := scr.CellAt(x, row)
		if c != nil && c.Content == target {
			return x, true
		}
	}
	return -1, false
}

func findTabArrowCol(scr uv.Screen, target string) (int, bool) {
	const row = 1
	b := scr.Bounds()
	for x := b.Min.X; x < b.Max.X; x++ {
		c := scr.CellAt(x, row)
		if c == nil || c.Content != target {
			continue
		}
		if target == "<" {
			prev := scr.CellAt(x-1, row)
			next := scr.CellAt(x+1, row)
			if (prev == nil || prev.Content != "<") && next != nil && next.Content == " " {
				return x, true
			}
			continue
		}
		if target == ">" {
			prev := scr.CellAt(x-1, row)
			next := scr.CellAt(x+1, row)
			if prev != nil && prev.Content == " " && (next == nil || next.Content != ">") {
				return x, true
			}
			continue
		}
		return x, true
	}
	return -1, false
}

func assertTabArrowBold(t *testing.T, scr uv.Screen, x int, wantBold bool, label string) {
	t.Helper()
	c := scr.CellAt(x, 1)
	got := c != nil && c.Style.Attrs&uv.AttrBold != 0
	if got != wantBold {
		t.Fatalf("%s bold=%v, want %v", label, got, wantBold)
	}
}

func assertScrollArrowsForSize(t *testing.T, w, h int) {
	t.Helper()
	a := seedManyTabsApp(t, w, h, 12)
	a.comp.renderFrame()
	const tabRow = 1
	rightX, ok := findTabArrowCol(a.comp.scr, ">")
	if !ok {
		t.Fatalf("expected right overflow arrow > at %dx%d:\n%s", w, h, dumpScreen(a.comp.scr))
	}
	assertTabArrowBold(t, a.comp.scr, rightX, true, fmt.Sprintf("enabled > %dx%d", w, h))
	fixedRightX := rightX
	leftInitX, hasInitLeft := findTabArrowCol(a.comp.scr, "<")
	if !hasInitLeft {
		t.Fatalf("expected pinned left arrow < on overflowing bar at %dx%d:\n%s", w, h, dumpScreen(a.comp.scr))
	}
	assertTabArrowBold(t, a.comp.scr, leftInitX, false, fmt.Sprintf("disabled < %dx%d", w, h))
	a.input.hitmap.dispatchClick(leftInitX, tabRow)
	if _, _, tb, _ := a.session.ActiveCursor(); tb != "tb1" {
		t.Fatalf("clicking disabled < changed active tab to %q", tb)
	}
	// Clicking > steps active tab focus forward tb1 -> tb2 -> ... -> tb12 without drifting.
	for i := 2; i <= 12; i++ {
		a.input.hitmap.dispatchClick(fixedRightX, tabRow)
		a.comp.renderFrame()
		want := fmt.Sprintf("tb%d", i)
		if _, _, activeTabID, _ := a.session.ActiveCursor(); activeTabID != want {
			t.Fatalf("clicking > step %d selected %q, want %q", i-1, activeTabID, want)
		}
		if curRX, found := findTabArrowCol(a.comp.scr, ">"); !found || curRX != fixedRightX {
			t.Fatalf("right arrow > drifted from %d to %d (found=%v)", fixedRightX, curRX, found)
		}
	}
	// At last tab (tb12) and scrolled to end, > is dimmed and no-op; < steps back to tb11.
	assertTabArrowBold(t, a.comp.scr, fixedRightX, false, fmt.Sprintf("disabled > %dx%d", w, h))
	if !strings.Contains(dumpScreen(a.comp.scr), "final-very") {
		t.Fatalf("expected final tab visible at tb12 (%dx%d):\n%s", w, h, dumpScreen(a.comp.scr))
	}
	leftX, foundLeft := findTabArrowCol(a.comp.scr, "<")
	if !foundLeft {
		t.Fatalf("expected left overflow arrow < at tb12:\n%s", dumpScreen(a.comp.scr))
	}
	assertTabArrowBold(t, a.comp.scr, leftX, true, fmt.Sprintf("enabled < %dx%d", w, h))
	a.input.hitmap.dispatchClick(leftX, tabRow)
	a.comp.renderFrame()
	if _, _, tb, _ := a.session.ActiveCursor(); tb != "tb11" {
		t.Fatalf("clicking < at tb12 selected %q, want tb11", tb)
	}
	// Boundary snap-back: at active tb1 with manual scroll > 0, < is enabled and snaps back to startIdx=0.
	a.session.SelectTab("", "sp1", "tb1")
	a.comp.renderFrame()
	a.comp.tabScroll.manual = true
	a.comp.tabScroll.startIdx = 3
	a.comp.renderFrame()
	assertTabArrowBold(t, a.comp.scr, leftX, true, fmt.Sprintf("snap-back < %dx%d", w, h))
	a.input.hitmap.dispatchClick(leftX, tabRow)
	a.comp.renderFrame()
	if a.comp.tabScroll.manual || a.comp.tabScroll.startIdx != 0 {
		t.Fatalf("expected < snap-back to clear manual & reset startIdx=0, got manual=%v startIdx=%d", a.comp.tabScroll.manual, a.comp.tabScroll.startIdx)
	}
	if _, _, tb, _ := a.session.ActiveCursor(); tb != "tb1" {
		t.Fatalf("snap-back < changed active tab to %q", tb)
	}
}

func TestTabOverflowZoomStabilityAndRapidDoubleClick(t *testing.T) {
	a := seedManyTabsApp(t, 60, 20, 4)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
		{Address: "t4", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
		{Address: "t5", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
	})
	a.session.SelectTab("", "sp1", "tb1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t5")
	a.session.ToggleZoom()
	md, _ := a.session.Doc("")
	itemsActive, _ := a.comp.measureTabs("", md.Doc.Spaces[0].Tabs, "tb1")
	wZoomActive := tabsMaxTotalWidth(itemsActive)
	a.session.SelectTab("", "sp1", "tb2")
	itemsOther, _ := a.comp.measureTabs("", md.Doc.Spaces[0].Tabs, "tb2")
	wZoomOther := tabsMaxTotalWidth(itemsOther)
	if wZoomActive != wZoomOther {
		t.Fatalf("tabsMaxTotalWidth varied across tab switch with zoomed tab: active=%d other=%d", wZoomActive, wZoomOther)
	}
	if !tabsOverflow(itemsActive, wZoomOther-1) || !tabsOverflow(itemsOther, wZoomOther-1) {
		t.Fatal("expected overflow rail stable across zoomed/unzoomed tab switch")
	}

	b := seedManyTabsApp(t, 60, 20, 6)
	b.comp.renderFrame()
	rightX, ok := findTabArrowCol(b.comp.scr, ">")
	if !ok {
		t.Fatalf("expected > arrow:\n%s", dumpScreen(b.comp.scr))
	}
	b.input.hitmap.dispatchClick(rightX, 1)
	b.input.hitmap.dispatchClick(rightX, 1)
	if _, _, tb, _ := b.session.ActiveCursor(); tb != "tb3" {
		t.Fatalf("rapid double-click on > landed on %q, want tb3", tb)
	}
}

func TestTopbarOverflowArrowsScrollWithoutSwitchingActive(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"mobile_48x20", 48, 20},
		{"mobile_60x24", 60, 24},
		{"desktop_100x30", 100, 30},
		{"desktop_140x36", 140, 36},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertScrollArrowsForSize(t, tc.w, tc.h)
		})
	}
}

func TestTopbarDropdownButtonPlacementAndCompactThresholds(t *testing.T) {
	// Desktop omits ▾ even with multiple tabs.
	desk := seedManyTabsApp(t, 100, 30, 5)
	desk.comp.renderFrame()
	if _, hasDrop := findRuneColOnRow(desk.comp.scr, 1, "▾"); hasDrop {
		t.Fatalf("desktop 100x30 must NOT render ▾ button:\n%s", dumpScreen(desk.comp.scr))
	}
	if _, hasPlus := findRuneColOnRow(desk.comp.scr, 1, "+"); !hasPlus {
		t.Fatalf("expected + button on desktop 100x30 bar:\n%s", dumpScreen(desk.comp.scr))
	}

	// Mobile renders ▾ immediately left of + when >= 13 cols and > 1 tab.
	a := seedManyTabsApp(t, 60, 24, 5)
	a.comp.renderFrame()
	dropX, ok := findRuneColOnRow(a.comp.scr, 1, "▾")
	if !ok {
		t.Fatalf("expected ▾ button on mobile 60x24 bar:\n%s", dumpScreen(a.comp.scr))
	}
	plusX, ok := findRuneColOnRow(a.comp.scr, 1, "+")
	if !ok {
		t.Fatalf("expected + button on mobile 60x24 bar:\n%s", dumpScreen(a.comp.scr))
	}
	if plusX-dropX != 3 {
		t.Fatalf("expected ▾ immediately left of + (delta 3), got dropX=%d plusX=%d", dropX, plusX)
	}

	// Narrow 12-col mobile interior keeps "+" while hiding "▾" (10..12 cols).
	var hits HitMap
	buf := uv.NewScreenBuffer(12, 1)
	a.comp.drawSegmentedTabs(buf, &tabBarDrawReq{
		span:    uv.Rect(0, 0, 12, 1),
		anchorY: 1,
		machine: "",
		spaceID: "sp1",
		tabID:   "tb1",
	}, &hits)
	if _, hasDrop := findRuneColOnRow(buf, 0, "▾"); hasDrop {
		t.Fatalf("expected ▾ hidden at 12 cols (<13 remaining after gap):\n%s", dumpScreen(buf))
	}
	if _, hasPlus := findRuneColOnRow(buf, 0, "+"); !hasPlus {
		t.Fatalf("expected + kept at 12 cols (>=10 remaining after gap):\n%s", dumpScreen(buf))
	}
}

func TestTabMenuModalToggleKeysClickScrollSpinnerAndOcclusion(t *testing.T) {
	a := seedManyTabsApp(t, 60, 12, 14)
	// Mark tb3 with a live working coding agent without wiping other terminals.
	terms := make([]ship.Terminal, 14)
	for i := range 14 {
		terms[i] = ship.Terminal{Address: fmt.Sprintf("t%d", i+1), State: "live", Cwd: "/tmp", Argv: []string{"zsh"}}
	}
	terms[2].Argv = []string{"claude"}
	terms[2].Status = &ship.Status{State: "working"}
	a.session.ApplyInitial(0, terms)
	a.session.SelectTab("", "sp1", "tb1")
	a.comp.renderFrame()
	dropX, ok := findRuneColOnRow(a.comp.scr, 1, "▾")
	if !ok {
		t.Fatalf("missing ▾ button:\n%s", dumpScreen(a.comp.scr))
	}

	// Open menu.
	a.input.hitmap.dispatchClick(dropX, 1)
	if !a.input.hasTabMenuModal() {
		t.Fatal("clicking ▾ did not open tabMenuModal")
	}
	a.comp.renderFrame()
	if _, hasUp := findRuneColOnRow(a.comp.scr, 1, "▴"); !hasUp {
		t.Fatalf("expected ▴ highlight when menu is open:\n%s", dumpScreen(a.comp.scr))
	}
	if !strings.Contains(dumpScreen(a.comp.scr), spinnerFrames[0]) {
		t.Fatalf("expected working spinner inside tab menu:\n%s", dumpScreen(a.comp.scr))
	}

	// Verify scrollbar rendered on 14 tabs in 12-row viewport and DimBackdrop() is false.
	top := a.input.modals[len(a.input.modals)-1].modal.(*tabMenuModal)
	if top.DimBackdrop() {
		t.Fatal("tabMenuModal must return DimBackdrop()==false")
	}
	box := top.Bounds(uv.Rect(0, 0, 60, 12))
	if box.Empty() || box.Max.Y > 12-mobileBottomBarHeight(12) {
		t.Fatalf("tabMenuModal bounds leaked over mobile bottom bar: %v", box)
	}

	// Outside click dismisses menu cleanly.
	a.input.hitmap.dispatchClick(0, 10)
	if a.input.hasTabMenuModal() {
		t.Fatal("outside click did not dismiss tabMenuModal")
	}

	assertTabMenuKeys(t, a)
}

func assertTabMenuKeys(t *testing.T, a *App) {
	t.Helper()
	// Re-open, navigate with j/k + Enter, verify tab switch and close.
	a.comp.renderFrame()
	dropX, _ := findRuneColOnRow(a.comp.scr, 1, "▾")
	a.input.hitmap.dispatchClick(dropX, 1)
	a.comp.renderFrame()
	handled, closeM := a.input.modals[len(a.input.modals)-1].modal.HandleKey(uv.KeyPressEvent{Code: 'j', Text: "j"})
	if !handled || closeM {
		t.Fatalf("j nav unexpected: handled=%v close=%v", handled, closeM)
	}
	a.input.modals[len(a.input.modals)-1].modal.HandleKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	if a.input.hasTabMenuModal() {
		t.Fatal("Enter did not close tabMenuModal")
	}
	if _, _, tb, _ := a.session.ActiveCursor(); tb != "tb2" {
		t.Fatalf("Enter selected %q, want tb2", tb)
	}

	// Direct digit shortcut 4 selects tb4 immediately.
	a.comp.renderFrame()
	dropX, _ = findRuneColOnRow(a.comp.scr, 1, "▾")
	a.input.hitmap.dispatchClick(dropX, 1)
	a.comp.renderFrame()
	a.input.modals[len(a.input.modals)-1].modal.HandleKey(uv.KeyPressEvent{Code: '4', Text: "4"})
	if _, _, tb, _ := a.session.ActiveCursor(); tb != "tb4" {
		t.Fatalf("digit 4 selected %q, want tb4", tb)
	}

	// Esc dismisses without changing tab.
	a.comp.renderFrame()
	dropX, _ = findRuneColOnRow(a.comp.scr, 1, "▾")
	a.input.hitmap.dispatchClick(dropX, 1)
	a.comp.renderFrame()
	handled, closeM = a.input.modals[len(a.input.modals)-1].modal.HandleKey(uv.KeyPressEvent{Code: uv.KeyEscape})
	if !handled || !closeM {
		t.Fatalf("Esc expected handled=true close=true, got (%v, %v)", handled, closeM)
	}
	a.input.popModalNow(modalTabMenuID)
	if _, _, tb, _ := a.session.ActiveCursor(); tb != "tb4" {
		t.Fatalf("Esc changed active tab to %q", tb)
	}
}

func TestTabMenuModalIdentitySafetyMobileAndTinyViewports(t *testing.T) {
	a := seedManyTabsApp(t, 48, 20, 6)
	a.comp.renderFrame()
	dropX, ok := findRuneColOnRow(a.comp.scr, 1, "▾")
	if !ok {
		t.Fatalf("expected ▾ on mobile 48x20:\n%s", dumpScreen(a.comp.scr))
	}
	a.input.hitmap.dispatchClick(dropX, 1)
	a.comp.renderFrame()
	m := a.input.modals[len(a.input.modals)-1].modal.(*tabMenuModal)
	box := m.Bounds(uv.Rect(0, 0, 48, 20))
	if box.Max.Y > 20-mobileBottomBarHeight(20) {
		t.Fatalf("mobile tabMenuModal overlapped bottom bar: %v", box)
	}
	// Close tb3 while menu is open; selecting captured stale row must be a safe no-op.
	stale := tabMenuRow{machine: "", spaceID: "sp1", tabID: "tb3"}
	a.session.CloseTab("", "tb3")
	m.selectTabRow(&stale)
	if a.input.hasTabMenuModal() {
		t.Fatal("selecting stale tab should close menu safely")
	}

	// Tiny viewports must render without panicking.
	for _, sz := range [][2]int{{40, 5}, {60, 6}, {1, 1}} {
		a.comp.width, a.comp.height = sz[0], sz[1]
		a.comp.scr.Resize(sz[0], sz[1])
		a.input.toggleTabMenuModal(sz[0]-1, 1)
		a.comp.renderFrame()
		a.input.popModalNow(modalTabMenuID)
	}
}

func TestSelectTabWindowFromPullsLeftOnTrailingSlack(t *testing.T) {
	items := []tabMeasure{
		{idx: 0, tabID: "t1", width: 8},
		{idx: 1, tabID: "t2", width: 8},
		{idx: 2, tabID: "t3", width: 8},
		{idx: 3, tabID: "t4", width: 8},
	}
	s, e := selectTabWindowFromFixed(items, 3, 25)
	if e != 3 || s >= 3 {
		t.Fatalf("expected selectTabWindowFromFixed to pull start left when trailing slack remains, got (%d, %d)", s, e)
	}
}

func TestTopbarNarrowOverflowKeepsRightArrowAndDropdownInvariants(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"narrow_mobile_28x20", 28, 20},
		{"narrow_desktop_36x24", 36, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := seedManyTabsApp(t, tc.w, tc.h, 6)
			a.comp.renderFrame()
			if _, hasRight := findTabArrowCol(a.comp.scr, ">"); !hasRight {
				t.Fatalf("narrow bar %dx%d dropped > arrow:\n%s", tc.w, tc.h, dumpScreen(a.comp.scr))
			}
		})
	}

	// Verify numbering >=10, wheel over rows updates scroll+cursor, mobile resize re-anchor, and mobile->desktop auto-close.
	a := seedManyTabsApp(t, 48, 12, 12)
	a.comp.renderFrame()
	dropX, _ := findRuneColOnRow(a.comp.scr, 1, "▾")
	a.input.hitmap.dispatchClick(dropX, 1)
	a.comp.renderFrame()
	m := a.input.modals[len(a.input.modals)-1].modal.(*tabMenuModal)
	rows := m.rows()
	if len(rows) != 12 || !strings.HasPrefix(rows[9].label, "10:") || !strings.HasPrefix(rows[11].label, "12:") {
		t.Fatalf("expected 10:/12: numbering on tabs 10+, got %q / %q", rows[9].label, rows[11].label)
	}
	boxBefore := m.Bounds(uv.Rect(0, 0, 48, 12))
	// Wheel down directly over row content (not scrollbar).
	a.input.hitmap.dispatchWheel(boxBefore.Min.X+3, boxBefore.Min.Y+2, -3)
	a.comp.renderFrame()
	if m.scroll == 0 || m.cursor == 0 {
		t.Fatalf("wheel over menu row did not scroll & move cursor: scroll=%d cursor=%d", m.scroll, m.cursor)
	}
	// Resize wider within mobile (48 -> 72): menu right edge tracks moved ▴ button.
	a.comp.width, a.comp.height = 72, 24
	a.comp.scr.Resize(72, 24)
	a.comp.renderFrame()
	newDropX, ok := findRuneColOnRow(a.comp.scr, 1, "▴")
	if !ok {
		t.Fatalf("expected ▴ after mobile resize:\n%s", dumpScreen(a.comp.scr))
	}
	boxAfter := m.Bounds(uv.Rect(0, 0, 72, 24))
	if boxAfter.Max.X != newDropX+2 {
		t.Fatalf("menu did not re-anchor to moved ▴ button: box.Max.X=%d want %d", boxAfter.Max.X, newDropX+2)
	}
	// Resize mobile -> desktop (72 -> 100): tabMenuModal auto-closes cleanly.
	a.comp.width, a.comp.height = 100, 24
	a.comp.scr.Resize(100, 24)
	a.comp.renderFrame()
	if a.input.hasTabMenuModal() {
		t.Fatal("tabMenuModal must auto-close when resizing from mobile to desktop")
	}
}

func TestSingleTabHidesDropdownWithNoGapAndMenuPops(t *testing.T) {
	a := seedManyTabsApp(t, 100, 30, 1)
	a.comp.renderFrame()
	if _, hasDrop := findRuneColOnRow(a.comp.scr, 1, "▾"); hasDrop {
		t.Fatalf("single tab must NOT render ▾ dropdown button:\n%s", dumpScreen(a.comp.scr))
	}
	closeX, hasClose := findRuneColOnRow(a.comp.scr, 1, "×")
	plusX, hasPlus := findRuneColOnRow(a.comp.scr, 1, "+")
	if !hasClose || !hasPlus {
		t.Fatalf("expected × and + on single-tab bar:\n%s", dumpScreen(a.comp.scr))
	}
	if plusX-closeX != 3 {
		t.Fatalf("expected + immediately after single tab with no reserved ▾ gap (delta 3), got closeX=%d plusX=%d", closeX, plusX)
	}
	// If tabMenuModal is open while only 1 tab remains, Draw pops it cleanly.
	a.input.pushModalNow(&tabMenuModal{app: a, spaceKey: "\x00sp1", anchorRightX: 20, anchorY: 3})
	a.comp.renderFrame()
	if a.input.hasTabMenuModal() {
		t.Fatal("tabMenuModal must pop when len(tabs) <= 1")
	}
}

func mouseClickTab(a *App, x int) {
	a.input.handleMouseClick(uv.MouseClickEvent{X: x, Y: 1, Button: uv.MouseLeft})
}

func mouseMoveTab(a *App, x int) {
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: x, Y: 1, Button: uv.MouseLeft})
}

func mouseReleaseTab(a *App, x int) {
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: x, Y: 1, Button: uv.MouseLeft})
}

func TestOverflowTabStripDragHWheelAndTapRelease(t *testing.T) {
	a := seedManyTabsApp(t, 60, 20, 12)
	a.comp.renderFrame()
	const tabRow = 1

	// Horizontal wheel right scrolls toward >; left scrolls back toward <.
	midX := 12
	if !a.input.hitmap.dispatchHWheel(midX, tabRow, 4) {
		t.Fatal("expected HWheel handled on overflowing tab strip")
	}
	if !a.comp.tabScroll.manual || a.comp.tabScroll.startIdx == 0 {
		t.Fatalf("HWheel right did not scroll: manual=%v startIdx=%d", a.comp.tabScroll.manual, a.comp.tabScroll.startIdx)
	}
	a.comp.renderFrame()
	prevStart := a.comp.tabScroll.startIdx
	a.input.hitmap.dispatchHWheel(midX, tabRow, -4)
	if a.comp.tabScroll.startIdx >= prevStart {
		t.Fatalf("HWheel left did not scroll back: before=%d after=%d", prevStart, a.comp.tabScroll.startIdx)
	}
	a.comp.tabScroll.manual = false
	a.comp.tabScroll.startIdx = 0
	a.comp.renderFrame()

	// Real mouse path: drag left (deadzone 3, step 4) then symmetrically back right to exact start.
	mouseClickTab(a, 20)
	mouseMoveTab(a, 18) // 2 cols < 3-col deadzone: no scroll
	if a.comp.tabScroll.startIdx != 0 {
		t.Fatalf("expected 2-col jitter to stay below deadzone, got startIdx=%d", a.comp.tabScroll.startIdx)
	}
	mouseMoveTab(a, 12) // 8 cols left: +2 tabs
	if a.comp.tabScroll.startIdx != 2 || !a.comp.tabScroll.manual {
		t.Fatalf("drag left 8 cols: got startIdx=%d manual=%v, want (2, true)", a.comp.tabScroll.startIdx, a.comp.tabScroll.manual)
	}
	if _, _, tb, _ := a.session.ActiveCursor(); tb != "tb1" {
		t.Fatalf("drag changed active tab to %q", tb)
	}
	// Reversing back to pressX=20 returns symmetrically to startIdx=0.
	mouseMoveTab(a, 20)
	mouseReleaseTab(a, 20)
	if a.comp.tabScroll.startIdx != 0 {
		t.Fatalf("symmetric drag back to start got startIdx=%d, want 0", a.comp.tabScroll.startIdx)
	}

	// Boundary anchor clamp: dragging right past 0 responds immediately on reversal left.
	mouseClickTab(a, 20)
	mouseMoveTab(a, 30) // hits 0 boundary and clamps anchorX=30
	if a.comp.tabScroll.startIdx != 0 {
		t.Fatalf("expected clamped startIdx=0, got %d", a.comp.tabScroll.startIdx)
	}
	mouseMoveTab(a, 26) // 4 cols left from clamped anchor -> immediate step to 1
	mouseReleaseTab(a, 26)
	if a.comp.tabScroll.startIdx != 1 {
		t.Fatalf("boundary reversal dead zone: got startIdx=%d, want 1", a.comp.tabScroll.startIdx)
	}
	assertOverflowTabTapAndClose(t, a)
}

func assertOverflowTabTapAndClose(t *testing.T, a *App) {
	t.Helper()
	const tabRow = 1
	a.comp.tabScroll.manual = false
	a.comp.tabScroll.startIdx = 0
	a.comp.renderFrame()
	tb2X, foundTB2 := findRuneColOnRow(a.comp.scr, tabRow, "2")
	if !foundTB2 {
		t.Fatalf("expected tab 2 visible:\n%s", dumpScreen(a.comp.scr))
	}
	mouseClickTab(a, tb2X)
	mouseReleaseTab(a, tb2X)
	if _, _, tb, _ := a.session.ActiveCursor(); tb != "tb2" {
		t.Fatalf("tap without drag on tab 2 selected %q, want tb2", tb)
	}

	// Drag out past deadzone and back onto ×: latched dragged=true MUST NOT close tab.
	a.comp.renderFrame()
	closeX, foundClose := findRuneColOnRow(a.comp.scr, tabRow, "×")
	if !foundClose {
		t.Fatalf("expected × close glyph on active tab:\n%s", dumpScreen(a.comp.scr))
	}
	mouseClickTab(a, closeX)
	mouseMoveTab(a, closeX-4)
	mouseMoveTab(a, closeX)
	mouseReleaseTab(a, closeX)
	md, _ := a.session.Doc("")
	if len(md.Doc.Spaces[0].Tabs) != 12 {
		t.Fatalf("drag out-and-back onto × closed a tab: remaining=%d", len(md.Doc.Spaces[0].Tabs))
	}

	// Mid-press layout shift (tab removed before release): release must be safe no-op.
	a.comp.renderFrame()
	closeX, _ = findRuneColOnRow(a.comp.scr, tabRow, "×")
	mouseClickTab(a, closeX)
	a.session.CloseTab("", "tb2")
	a.comp.renderFrame()
	mouseReleaseTab(a, closeX)
	mdShift, _ := a.session.Doc("")
	if len(mdShift.Doc.Spaces[0].Tabs) != 11 {
		t.Fatalf("stale release closed another tab: remaining=%d", len(mdShift.Doc.Spaces[0].Tabs))
	}

	// Clean tap release on × closes tab (or opens confirm modal).
	a.comp.renderFrame()
	closeX, _ = findRuneColOnRow(a.comp.scr, tabRow, "×")
	mouseClickTab(a, closeX)
	mouseReleaseTab(a, closeX)
	md2, _ := a.session.Doc("")
	hasConfirm := len(a.input.modals) > 0 && a.input.modals[len(a.input.modals)-1].modal.ID() == modalConfirmID
	if len(md2.Doc.Spaces[0].Tabs) == 11 && !hasConfirm {
		t.Fatal("tap release on × neither closed tab nor opened confirm modal")
	}
}
