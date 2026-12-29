package tui

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

func seedSpacesTreeApp(t *testing.T, h int) *App {
	t.Helper()
	const w = 120
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"agy"}, Status: &ship.Status{State: "blocked"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
		{Address: "t4", State: "live", Cwd: "/tmp", Argv: []string{"vim"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "alpha", "/tmp", "tb1", "main", "t1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")
	_, _ = a.session.StackFocused("t3")
	a.session.CreateSpaceWithIDs("", "sp2", "beta", "/tmp", "tb2", "docs", "t4")
	a.session.SelectSpace("", "sp1")
	_ = a.session.FocusTerminal("t2")
	for _, addr := range []string{"t1", "t2", "t3", "t4"} {
		rt := newPaneRuntime(a, addr, 20, 10)
		t.Cleanup(rt.close)
		a.runtimes[addr] = rt
	}
	return a
}

func renderSidebarTo(t *testing.T, a *App, w, h int) (scr string, buf *uv.ScreenBuffer) {
	t.Helper()
	b := uv.NewScreenBuffer(w, h)
	buf = &b
	a.input.hitmap.Reset()
	layout := a.currentBentoLayout()
	if layout.mobile {
		a.panels.drawSpacesBox(buf, layout.mobilePanel, a.panels.sidebarSpacesList(), &a.input.hitmap)
	} else {
		a.panels.drawSidebar(buf, layout.side, layout.sideGap, &a.input.hitmap)
	}
	return dumpBuf(buf), buf
}

func findTextCol(scr, needle string) (row, col int) {
	for r, line := range strings.Split(scr, "\n") {
		if idx := strings.Index(line, needle); idx >= 0 {
			return r, ansi.StringWidth(line[:idx])
		}
	}
	return -1, -1
}

func TestSpacesPinningGroupingAndAction(t *testing.T) {
	a := seedSpacesTreeApp(t, 32)
	scr, _ := renderSidebarTo(t, a, 120, 32)
	if strings.Contains(scr, "PINNED") || strings.Contains(scr, "OTHERS") {
		t.Fatalf("expected no PINNED/OTHERS headers in SPACES when 0 spaces pinned:\n%s", scr)
	}

	// toggle_pin_space pins active sp1; verify PINNED (1) and OTHERS (1) appear.
	if _, err := a.dispatchAction("toggle_pin_space", nil); err != nil {
		t.Fatalf("toggle_pin_space: %v", err)
	}
	scr, _ = renderSidebarTo(t, a, 120, 32)
	if !strings.Contains(scr, "PINNED (1)") || !strings.Contains(scr, "OTHERS (1)") {
		t.Fatalf("expected PINNED (1) and OTHERS (1) headers:\n%s", scr)
	}

	// Pinning all spaces omits empty OTHERS header.
	if _, err := a.dispatchAction("toggle_pin_space", map[string]any{"machine": "", "space_id": "sp2"}); err != nil {
		t.Fatalf("toggle_pin_space sp2: %v", err)
	}
	rows := a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	if rows[0].kind != spacesRowGroup || rows[0].label != "PINNED" || rows[0].count != 2 {
		t.Fatalf("expected single PINNED (2) group, got %+v", rows[0])
	}
	if slices.ContainsFunc(rows, func(r spacesRow) bool { return r.kind == spacesRowGroup && r.groupKey == spacesGrpOthers }) {
		t.Fatal("empty OTHERS group should not be emitted")
	}

	// Unpin sp2 via '*' on sp2 row; verify cursor tracks sp2 into OTHERS.
	a.panels.focusPanel(panelSpaces)
	sp2Key := spacesSpaceKey("", "sp2")
	a.panels.spaces.cursorKey = sp2Key
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: '*', Text: "*"}))
	if a.panels.spaces.cursorKey != sp2Key {
		t.Fatalf("cursor did not follow sp2 on unpin: got %q", a.panels.spaces.cursorKey)
	}

	// Collapsing PINNED and pinning sp2 lands cursor on PINNED header.
	a.panels.spaces.groupCollapsed[spacesGrpPinned] = true
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: '*', Text: "*"}))
	if a.panels.spaces.cursorKey != spacesGroupKey(spacesGrpPinned) {
		t.Fatalf("pinning into collapsed PINNED got cursor %q, want %q", a.panels.spaces.cursorKey, spacesGroupKey(spacesGrpPinned))
	}
}

func TestSpacesNestedTreeExpandIndentLeavesAndHighlight(t *testing.T) {
	a := seedSpacesTreeApp(t, 34)
	a.session.SetSpacePinned("", "sp1", true)
	sp1Key := spacesSpaceKey("", "sp1")
	tb1Key := spacesTabKey("", "sp1", "tb1")
	a.panels.focus = panelNone

	// Active ancestor highlight while space is collapsed: sp1 row gets ActiveRowBg.
	rows := a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	if i := slices.IndexFunc(rows, func(r spacesRow) bool { return r.isActive }); i < 0 || rows[i].key != sp1Key {
		t.Fatalf("expected collapsed sp1 active ancestor, got %+v", rows)
	}

	// Click sp1 chevron to expand in place (stays in SPACES).
	scr, _ := renderSidebarTo(t, a, 120, 34)
	spRow, spCol := findTextCol(scr, "▸ alpha")
	if spRow < 0 {
		t.Fatalf("alpha chevron not found:\n%s", scr)
	}
	a.input.hitmap.dispatchClick(spCol, spRow)
	if !a.panels.spaces.spaceExpanded[sp1Key] || a.panels.focus != panelSpaces {
		t.Fatalf("chevron click failed: expanded=%v focus=%v", a.panels.spaces.spaceExpanded[sp1Key], a.panels.focus)
	}
	// Active ancestor moves to collapsed tab tb1.
	rows = a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	if i := slices.IndexFunc(rows, func(r spacesRow) bool { return r.isActive }); i < 0 || rows[i].key != tb1Key {
		t.Fatalf("expected collapsed tb1 active ancestor, got %+v", rows)
	}

	// Click tb1 chevron to expand; all 3 leaves (t1 split, t2+t3 stacked) must appear.
	scr, _ = renderSidebarTo(t, a, 120, 34)
	tbRow, tbCol := findTextCol(scr, "▸ main")
	if tbRow < 0 {
		t.Fatalf("main tab chevron not found:\n%s", scr)
	}
	a.input.hitmap.dispatchClick(tbCol, tbRow)
	if !a.panels.spaces.tabExpanded[tb1Key] {
		t.Fatal("tab chevron click did not expand tb1")
	}

	assertExpandedSpacesTreeAndActiveBg(t, a)
}

func assertExpandedSpacesTreeAndActiveBg(t *testing.T, a *App) {
	t.Helper()
	scr, buf := renderSidebarTo(t, a, 120, 34)
	grpRow, grpCol := findTextCol(scr, "▾ ★ PINNED (1)")
	_, sp2Col := findTextCol(scr, "▾ alpha")
	tbRow, tb2Col := findTextCol(scr, "▾ main")
	paneRow, _ := findTextCol(scr, "t2")
	if grpCol < 0 || sp2Col != grpCol+2 || tb2Col != sp2Col+2 {
		t.Fatalf("unexpected indent cols: grp=%d space=%d tab=%d\n%s", grpCol, sp2Col, tb2Col, scr)
	}
	// Verify SPACES group-count inline ink contrast.
	if gLine := lineText(buf, grpRow); strings.Contains(gLine, "(1)") {
		cIdx := strings.Index(gLine, "(1)")
		cell := buf.CellAt(ansi.StringWidth(gLine[:cIdx])+1, grpRow)
		if cell == nil || contrastRatio(cell.Style.Fg, cell.Style.Bg) < minMutedContrast {
			t.Fatalf("SPACES group count contrast below %.1f on %q", minMutedContrast, gLine)
		}
	}
	// Verify tab right-side pane count (>1).
	if tbLine := lineText(buf, tbRow); !strings.Contains(tbLine, " 3 ") {
		t.Fatalf("expected tab right-side pane count ' 3 ' on %q", tbLine)
	}
	if !strings.Contains(scr, "t1") || !strings.Contains(scr, "t2") || !strings.Contains(scr, "t3") {
		t.Fatalf("expected all split+stack leaves t1/t2/t3:\n%s", scr)
	}
	// Verify pane +2 indent on its LEFT glyph/name column (not right-aligned addr).
	assertLeftContentCol(t, buf, paneRow, tb2Col+2)
	assertExpandedActiveRowAndGroupCollapse(t, a, tb2Col+2, paneRow)
}

func assertLeftContentCol(t *testing.T, buf *uv.ScreenBuffer, row, wantCol int) {
	t.Helper()
	for x := 0; x < buf.Width(); x++ {
		c := buf.CellAt(x, row)
		if c != nil && c.Content != "" && c.Content != " " && c.Content != "│" {
			if x != wantCol {
				t.Fatalf("pane left glyph col=%d, want %d on %q", x, wantCol, lineText(buf, row))
			}
			return
		}
	}
	t.Fatalf("no left content found on row %d: %q", row, lineText(buf, row))
}

func assertExpandedActiveRowAndGroupCollapse(t *testing.T, a *App, checkX, paneRow int) {
	t.Helper()
	rows := a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	if i := slices.IndexFunc(rows, func(r spacesRow) bool { return r.isActive }); i < 0 || rows[i].addr != "t2" {
		t.Fatalf("expected expanded active pane t2, got %+v", rows)
	}
	a.panels.focus = panelNone
	_, buf := renderSidebarTo(t, a, 120, 34)
	if c := buf.CellAt(checkX, paneRow); c == nil || !sameColor(c.Style.Bg, a.theme.ActiveRowBg) {
		t.Fatalf("active pane row did not render ActiveRowBg at (%d,%d)", checkX, paneRow)
	}
	a.panels.spaces.groupCollapsed[spacesGrpPinned] = true
	rows = a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	if len(rows) == 0 || rows[0].kind != spacesRowGroup || !rows[0].isActive {
		t.Fatalf("expected collapsed PINNED group active ancestor, got %+v", rows)
	}
}

func TestSpacesKeyboardNavigationHintsAndMobileReturn(t *testing.T) {
	a := seedSpacesTreeApp(t, 32)
	hints := panelModeHints(panelSpaces)
	if !slices.Contains(hints, statusHint{"*", "pin"}) {
		t.Fatalf("panelModeHints(panelSpaces) missing {'*', 'pin'}: %+v", hints)
	}

	a.panels.focusPanel(panelSpaces)
	a.panels.spaces.cursorKey = spacesSpaceKey("", "sp1")
	// l expands sp1 -> l steps into tb1 -> l expands tb1 -> l steps into t1 -> l previews t1 (stays in SPACES).
	for range 5 {
		a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	}
	if a.activeTerminalAddr() != "t1" || a.panels.focus != panelSpaces {
		t.Fatalf("expected preview t1 in SPACES, got addr=%q focus=%v", a.activeTerminalAddr(), a.panels.focus)
	}
	// Enter on pane row activates and exits to pane.
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if a.panels.focus != panelNone || a.activeTerminalAddr() != "t1" {
		t.Fatalf("Enter on pane row got focus=%v addr=%q", a.panels.focus, a.activeTerminalAddr())
	}

	// Mobile SPACES tree: h never folds box; clicking pane row switches back to SHIP.
	a.comp.width, a.comp.height = 60, 24
	a.panels.spacesFolded = false
	a.panels.focusMobilePanel(panelSpaces)
	a.panels.spaces.spaceExpanded[spacesSpaceKey("", "sp1")] = true
	a.panels.spaces.tabExpanded[spacesTabKey("", "sp1", "tb1")] = true
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if a.panels.spacesFolded {
		t.Fatal("h on mobile SPACES must not fold box")
	}
	scr, _ := renderSidebarTo(t, a, 60, 24)
	r, c := findTextCol(scr, "t3")
	if r < 0 {
		t.Fatalf("mobile expanded pane t3 not found:\n%s", scr)
	}
	a.input.hitmap.dispatchClick(c, r)
	if a.panels.focus != panelNone || a.activeTerminalAddr() != "t3" {
		t.Fatalf("mobile pane row click got focus=%v addr=%q, want panelNone/t3", a.panels.focus, a.activeTerminalAddr())
	}
}

func TestHerdInlineCountsNoDuplicateAndAlertContrast(t *testing.T) {
	a := seedGroupedHerdApp(t)
	a.panels.herdGroupCollapsed[groupKeyAgents] = true
	buf := uv.NewScreenBuffer(120, 32)
	a.input.hitmap.Reset()
	layout := a.currentBentoLayout()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	scr := dumpBuf(&buf)

	for _, want := range []string{"PINNED (1)", "AGENTS (2)", "TERMINALS (3)", "! 1"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q in HERD output:\n%s", want, scr)
		}
	}
	for y := 0; y < buf.Height(); y++ {
		line := lineText(&buf, y)
		if strings.Contains(line, "TERMINALS (3)") {
			rest := strings.TrimSpace(strings.SplitN(line, "TERMINALS (3)", 2)[1])
			if strings.HasPrefix(rest, "3") {
				t.Fatalf("HERD group header must not duplicate count on the right: %q", line)
			}
			idx := strings.Index(line, "(3)")
			col := ansi.StringWidth(line[:idx]) + 1
			cell := buf.CellAt(col, y)
			if cell == nil || contrastRatio(cell.Style.Fg, cell.Style.Bg) < minMutedContrast {
				t.Fatalf("HERD inline count contrast below %.1f at (%d,%d)", minMutedContrast, col, y)
			}
		}
	}
}

func TestSpacesTreeWheelScroll(t *testing.T) {
	a := seedSpacesTreeApp(t, 18)
	terms := make([]ship.Terminal, 0, 14)
	terms = append(terms,
		ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"},
		ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"},
		ship.Terminal{Address: "t3", State: "live", Cwd: "/tmp"},
		ship.Terminal{Address: "t4", State: "live", Cwd: "/tmp"},
	)
	for i := range 10 {
		terms = append(terms, ship.Terminal{Address: "tx" + string(rune('a'+i)), State: "live", Cwd: "/tmp"})
	}
	a.session.ApplyInitial(10, terms)
	for i := range 10 {
		spID := "sx" + string(rune('a'+i))
		tID := "tx" + string(rune('a'+i))
		a.session.CreateSpaceWithIDs("", spID, "extra-"+spID, "/tmp", "tb"+spID, "1", tID)
	}
	a.session.SelectSpace("", "sp1")
	scr, _ := renderSidebarTo(t, a, 120, 18)
	if !strings.Contains(scr, "↓ +") || !strings.Contains(scr, " more") {
		t.Fatalf("expected '↓ +N more' overflow line:\n%s", scr)
	}
	a.input.hitmap.dispatchWheel(5, 5, -3)
	if a.panels.spacesScroll.offset <= 0 || !a.panels.spacesScroll.manual {
		t.Fatalf("wheel down did not scroll SPACES: offset=%d manual=%v", a.panels.spacesScroll.offset, a.panels.spacesScroll.manual)
	}
}

func TestSpacesPolishClicksGroupsAndCollapseFallback(t *testing.T) {
	a := seedSpacesTreeApp(t, 36)
	a.session.SetSpacePinned("", "sp1", true)
	a.session.ApplyMachines([]ship.Machine{{Name: "box", ID: "m1", State: "connected"}})
	a.session.ApplyInitial(1, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"agy"}, Status: &ship.Status{State: "blocked"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
		{Address: "t4", State: "live", Cwd: "/tmp", Argv: []string{"vim"}},
		{Address: "box/r1", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("box", "rsp1", "remote", "/tmp", "rtb1", "1", "r1")
	a.session.SelectSpace("", "sp1")

	scr, _ := renderSidebarTo(t, a, 120, 36)
	if !strings.Contains(scr, "◦ remote") {
		t.Fatalf("expected remote space marker '◦ remote':\n%s", scr)
	}

	// Space row body click selects sp2 (click body past chevron).
	rSp2, cSp2 := findTextCol(scr, "beta")
	if rSp2 < 0 {
		t.Fatalf("beta row not found:\n%s", scr)
	}
	a.input.hitmap.dispatchClick(cSp2, rSp2)
	if _, spID, _, _ := a.session.ActiveCursor(); spID != "sp2" {
		t.Fatalf("space body click got sp=%q, want sp2", spID)
	}

	// Group header click toggles collapse; Enter and l toggle/expand cleanly.
	rGrp, cGrp := findTextCol(scr, "PINNED (1)")
	a.input.hitmap.dispatchClick(cGrp, rGrp)
	if !a.panels.spaces.groupCollapsed[spacesGrpPinned] {
		t.Fatal("clicking PINNED header did not collapse group")
	}
	a.panels.spaces.cursorKey = spacesGroupKey(spacesGrpPinned)
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if a.panels.spaces.groupCollapsed[spacesGrpPinned] {
		t.Fatal("Enter on collapsed PINNED header did not expand group")
	}
	a.panels.spaces.groupCollapsed[spacesGrpPinned] = true
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	if a.panels.spaces.groupCollapsed[spacesGrpPinned] {
		t.Fatal("l on collapsed PINNED header did not expand group")
	}

	assertSpacesTabClickMobileAndHNav(t, a)
}

func assertSpacesTabClickMobileAndHNav(t *testing.T, a *App) {
	t.Helper()
	sp1Key := spacesSpaceKey("", "sp1")
	tb1Key := spacesTabKey("", "sp1", "tb1")
	a.panels.spaces.spaceExpanded[sp1Key] = true
	a.panels.spaces.tabExpanded[tb1Key] = true

	// h on pane jumps to parent tab; h on expanded tab collapses it.
	a.panels.focusPanel(panelSpaces)
	rows := a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	pIdx := slices.IndexFunc(rows, func(r spacesRow) bool { return r.kind == spacesRowPane && r.addr == "t1" })
	a.panels.spaces.cursorKey = rows[pIdx].key
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if a.panels.spaces.cursorKey != tb1Key {
		t.Fatalf("h on pane got cursor %q, want %q", a.panels.spaces.cursorKey, tb1Key)
	}
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if a.panels.spaces.tabExpanded[tb1Key] {
		t.Fatal("h on expanded tab did not collapse it")
	}

	// Explicit collapsed-PINNED ancestor cursor fallback.
	a.panels.spaces.cursorKey = rows[pIdx].key
	a.panels.spaces.groupCollapsed[spacesGrpPinned] = true
	rows = a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	a.panels.spaces.syncCursor(rows)
	if a.panels.spaces.cursorKey != spacesGroupKey(spacesGrpPinned) {
		t.Fatalf("collapsed PINNED fallback got %q, want %q", a.panels.spaces.cursorKey, spacesGroupKey(spacesGrpPinned))
	}

	// Mobile: h on group header never folds box; tab row body click selects tab & returns to SHIP.
	a.comp.width, a.comp.height = 60, 24
	a.panels.spacesFolded = false
	a.panels.spaces.groupCollapsed[spacesGrpPinned] = false
	a.panels.focusMobilePanel(panelSpaces)
	a.panels.spaces.cursorKey = spacesGroupKey(spacesGrpPinned)
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if a.panels.spacesFolded {
		t.Fatal("h on mobile group header folded SPACES box")
	}
	a.panels.spaces.groupCollapsed[spacesGrpPinned] = false
	scr, _ := renderSidebarTo(t, a, 60, 24)
	rTb, cTb := findTextCol(scr, "main")
	if rTb < 0 {
		t.Fatalf("mobile tab 'main' not found:\n%s", scr)
	}
	a.input.hitmap.dispatchClick(cTb, rTb)
	_, spID, tbID, _ := a.session.ActiveCursor()
	if a.panels.focus != panelNone || spID != "sp1" || tbID != "tb1" {
		t.Fatalf("mobile tab body click got focus=%v sp=%q tb=%q", a.panels.focus, spID, tbID)
	}
}

func TestSpacesDuplicateNodeIDAndActiveSpacePreservesTab(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 34
	a.comp.scr.Resize(120, 34)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
	})
	dupDoc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID: "sp1", Name: "alpha", Folder: "/tmp",
		Tabs: []ship.Tab{
			{ID: "tb1", Name: "one", Root: &ship.Node{ID: "tb1", Type: ship.NodeRow, Children: []*ship.Node{
				{ID: "dup", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
			}}},
			{ID: "tb2", Name: "two", Root: &ship.Node{ID: "tb2", Type: ship.NodeRow, Children: []*ship.Node{
				{ID: "dup", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
			}}},
		},
	}}}
	rawDup, err := json.Marshal(dupDoc)
	if err != nil {
		t.Fatalf("marshal dupDoc: %v", err)
	}
	_ = a.session.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: rawDup, Version: 1})
	a.session.SelectTab("", "sp1", "tb1")
	sp1Key := spacesSpaceKey("", "sp1")
	tb2Key := spacesTabKey("", "sp1", "tb2")
	a.panels.spaces.spaceExpanded[sp1Key] = true
	a.panels.spaces.tabExpanded[tb2Key] = true

	// #1: clicking pane row in tb2 with duplicate nodeID "dup" focuses tb2/t2, NOT tb1/t1.
	scr, _ := renderSidebarTo(t, a, 120, 34)
	rPane, cPane := findTextCol(scr, "t2")
	if rPane < 0 {
		t.Fatalf("dup pane t2 not found:\n%s", scr)
	}
	a.input.hitmap.dispatchClick(cPane, rPane)
	if _, _, tbID, _ := a.session.ActiveCursor(); tbID != "tb2" || a.activeTerminalAddr() != "t2" {
		t.Fatalf("duplicate nodeID click focused tb=%q addr=%q, want tb2/t2", tbID, a.activeTerminalAddr())
	}

	// #2: clicking or pressing Enter on already-active space sp1 preserves active tab tb2.
	a.session.SelectTab("", "sp1", "tb2")
	scr, _ = renderSidebarTo(t, a, 120, 34)
	rSp, cSp := findTextCol(scr, "alpha")
	a.input.hitmap.dispatchClick(cSp, rSp)
	if _, _, tbID, _ := a.session.ActiveCursor(); tbID != "tb2" {
		t.Fatalf("clicking active space reset tab to %q, want tb2", tbID)
	}
	a.panels.focusPanel(panelSpaces)
	a.panels.spaces.cursorKey = sp1Key
	a.panels.handleKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if _, _, tbID, _ := a.session.ActiveCursor(); tbID != "tb2" || a.panels.focus != panelNone {
		t.Fatalf("Enter on active space got tb=%q focus=%v, want tb2/panelNone", tbID, a.panels.focus)
	}
}
