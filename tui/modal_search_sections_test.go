package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

func TestMobileSearchButtonAndTapActiveToToggle(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	a.comp.renderFrame()

	// Verify [SEARCH] highlights active when hubModal is open and toggles off on 2nd tap.
	a.input.openHubModal(hubTabSearch)
	btns, _ := buildMobileMenuButtons(60, &mobileBarState{focus: a.panels.focus, hubOpen: a.input.hasHubModal()})
	if !btns[3].active || btns[3].label != " SEARCH " {
		t.Fatalf("expected [SEARCH] active when hub open, got %+v", btns[3])
	}
	a.input.openHubModal(hubTabSearch)
	if a.input.hasHubModal() {
		t.Fatal("2nd [SEARCH] tap did not toggle hubModal closed")
	}

	// [FILES] active on panelFileViewer and tapping it closes viewer and returns to panelNone.
	a.panels.drawer.viewer.open = true
	a.panels.focus = panelFileViewer
	btns, _ = buildMobileMenuButtons(60, &mobileBarState{focus: a.panels.focus})
	if !btns[4].active {
		t.Fatalf("expected [FILES] active on panelFileViewer, got %+v", btns[4])
	}
	a.panels.toggleMobilePanel(panelFiles)
	if a.panels.focus != panelNone || a.panels.drawer.viewer.open {
		t.Fatalf("toggling active [FILES] from viewer: focus=%v viewerOpen=%v", a.panels.focus, a.panels.drawer.viewer.open)
	}

	// [CHANGES] active on panelDiffViewer and tapping it closes diff viewer and returns to panelNone.
	a.panels.drawer.diff.open = true
	a.panels.focus = panelDiffViewer
	btns, _ = buildMobileMenuButtons(60, &mobileBarState{focus: a.panels.focus})
	if !btns[5].active {
		t.Fatalf("expected [CHANGES] active on panelDiffViewer, got %+v", btns[5])
	}
	a.panels.toggleMobilePanel(panelChanges)
	if a.panels.focus != panelNone || a.panels.drawer.diff.open {
		t.Fatalf("toggling active [CHANGES] from diff viewer: focus=%v diffOpen=%v", a.panels.focus, a.panels.drawer.diff.open)
	}
	a.panels.focusMobilePanel(panelSpaces)
	a.panels.toggleMobilePanel(panelSpaces)
	if a.panels.focus != panelNone {
		t.Fatalf("toggling active [SPACES] returned %v, want panelNone", a.panels.focus)
	}
}

func TestMobileBottomBarAboveModalAt60And34Cols(t *testing.T) {
	for _, tc := range []struct {
		w      int
		search string
		files  string
	}{
		{60, "SEARCH", "FILES"},
		{34, "SEARCH", "FILES"},
	} {
		assertMobileBarTapFlow(t, tc.w, tc.search, tc.files)
	}
}

func assertMobileBarTapFlow(t *testing.T, w int, searchLbl, filesLbl string) {
	t.Helper()
	a := seedMobileTwoPaneApp(t, w, 16)
	a.comp.renderFrame()
	barY := 14
	row := drawnRowSlice(a, barY, 0, w)
	sx := findColInRow(row, searchLbl)
	if sx < 0 {
		t.Fatalf("width %d bottom bar missing %q: %q", w, searchLbl, row)
	}
	// 1st tap opens hub on Search tab and renders lit [SEARCH] ABOVE modal.
	tapBarAt(a, sx+1)
	a.comp.renderFrame()
	if !a.input.hasHubModal() {
		t.Fatalf("width %d 1st tap on %s did not open hub", w, searchLbl)
	}
	h := a.input.modals[0].modal.(*hubModal)
	if h.tab != hubTabSearch || h.Bounds(uv.Rect(0, 0, w, 16)).Max.Y != barY-1 {
		t.Fatalf("width %d modal overlapped bottom bar: bounds=%+v barTop=%d", w, h.Bounds(uv.Rect(0, 0, w, 16)), barY-1)
	}
	if cell := a.comp.scr.CellAt(sx+1, barY); cell == nil || cell.Style.Bg != a.pal.Focus {
		t.Fatalf("width %d %s not lit with Focus bg above modal: %+v", w, searchLbl, cell)
	}
	// Capture mode ignores bottom bar taps.
	h.keybinds.capturing = true
	tapBarAt(a, sx+1)
	if !a.input.hasHubModal() {
		t.Fatalf("width %d tap during capture closed hub", w)
	}
	h.keybinds.capturing = false
	// 2nd tap closes hub.
	tapBarAt(a, sx+1)
	if a.input.hasHubModal() {
		t.Fatalf("width %d 2nd tap on %s did not close hub", w, searchLbl)
	}
	// Tap [FILES] while Search is open closes hub and opens FILES.
	tapBarAt(a, sx+1)
	a.comp.renderFrame()
	fx := findColInRow(drawnRowSlice(a, barY, 0, w), filesLbl)
	tapBarAt(a, fx+1)
	if a.input.hasHubModal() || a.panels.focus != panelFiles {
		t.Fatalf("width %d tap %s with Search open: hub=%v focus=%v", w, filesLbl, a.input.hasHubModal(), a.panels.focus)
	}
}

func findColInRow(row, needle string) int {
	idx := strings.Index(row, needle)
	if idx < 0 {
		return -1
	}
	return ansi.StringWidth(row[:idx])
}

func tapBarAt(a *App, x int) {
	a.input.handleMouseClick(uv.MouseClickEvent{X: x, Y: 15, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: x, Y: 15, Button: uv.MouseLeft})
}

func TestSearchTabSectionsIndentationNoBulletsAndHeaderSkip(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.session.SetSpacePinned("", "sp1", true)
	a.session.RenameSpace("", "sp1", "日本語スペース")
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/repo", Argv: []string{"bash"}},
		{Address: "t99", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}, Status: &ship.Status{State: "working"}},
	})
	a.cfg.Keybinds = append(a.cfg.Keybinds, ship.Keybind{Key: "prefix+shift+x", Action: actCloseTab})
	a.opts.ValidActions = func() []string { return []string{actCloseTab, actSplitRight} }
	_, _ = a.dispatchAction("command_palette", nil)
	h := a.input.modals[0].modal.(*hubModal)
	s := &h.search
	a.comp.renderFrame()

	assertSearchSectionRows(t, s.items)
	assertSearchDrawnIndentAndCJK(t, a, h)
	assertSearchHeaderSkipAndScroll(t, a, h)
}

func drawnRowWide(a *App, y, x0, x1 int) string {
	var b strings.Builder
	for x := x0; x < x1; {
		c := a.comp.scr.CellAt(x, y)
		if c == nil || c.Content == "" {
			b.WriteByte(' ')
			x++
			continue
		}
		b.WriteString(c.Content)
		x += max(1, c.Width)
	}
	return b.String()
}

func assertSearchDrawnIndentAndCJK(t *testing.T, a *App, h *hubModal) {
	t.Helper()
	box := h.Bounds(uv.Rect(0, 0, 120, 32))
	cols := map[string]int{}
	for y := box.Min.Y + 4; y < box.Max.Y-2; y++ {
		line := drawnRowWide(a, y, box.Min.X+1, box.Max.X-1)
		assertNoSearchNoise(t, line)
		recordSearchRowCol(cols, line)
	}
	hdr := cols["hdr"]
	want := map[string]int{"sp": hdr + 2, "tb": hdr + 4, "p": hdr + 6, "un": hdr + 2, "act": cols["actHdr"] + 2}
	for k, w := range want {
		if cols[k] != w {
			t.Fatalf("indent mismatch %s=%d want=%d (all=%v)", k, cols[k], w, cols)
		}
	}
}

func assertNoSearchNoise(t *testing.T, line string) {
	t.Helper()
	for _, bad := range []string{"SPACE", "PANE", "★", "◦", "●"} {
		if strings.Contains(line, bad) {
			t.Fatalf("Search row leaked %q: %q", bad, line)
		}
	}
}

func recordSearchRowCol(cols map[string]int, line string) {
	switch {
	case strings.Contains(line, "SESSIONS ("):
		cols["hdr"] = findColInRow(line, "SESSIONS")
	case strings.Contains(line, "日本語スペース") && !strings.Contains(line, "api"):
		cols["sp"] = findColInRow(line, "日本語スペース")
	case strings.Contains(line, "api"):
		cols["tb"] = findColInRow(line, "api")
	case strings.Contains(line, "t1"):
		cols["p"] = findColInRow(line, "bash")
	case strings.Contains(line, "t99"):
		cols["un"] = findColInRow(line, "zsh")
	case strings.Contains(line, "ACTIONS ("):
		cols["actHdr"] = findColInRow(line, "ACTIONS")
	case strings.Contains(line, actCloseTab):
		cols["act"] = findColInRow(line, actCloseTab)
	}
}

func assertSearchHeaderSkipAndScroll(t *testing.T, a *App, h *hubModal) {
	t.Helper()
	s := &h.search
	if s.pressItem(a, 0) != nil {
		t.Fatal("header row pressItem must return nil")
	}
	if s.selectableCount() != len(s.items)-3 || s.totalCount != len(s.items)-3 {
		t.Fatalf("N/M mismatch: sel=%d total=%d items=%d", s.selectableCount(), s.totalCount, len(s.items))
	}
	t1Count := 0
	for i := range s.items {
		if s.items[i].addr == "t1" {
			t1Count++
		}
	}
	if t1Count != 1 {
		t.Fatalf("mounted pane t1 appeared %d times, want 1", t1Count)
	}
	assertSearchScrollBehavior(t, a, s)
}

func assertSearchScrollBehavior(t *testing.T, a *App, s *hubSearchTab) {
	t.Helper()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyUp})
	if s.cursor != 1 || s.scroll != 0 {
		t.Fatalf("Up from row 1: cursor=%d scroll=%d, want (1, 0)", s.cursor, s.scroll)
	}
	a.comp.width, a.comp.height = 60, 12
	a.comp.scr.Resize(60, 12)
	a.comp.renderFrame()
	dragX, dragY := 6, 6
	a.input.handleMouseClick(uv.MouseClickEvent{X: dragX, Y: dragY, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: dragX, Y: dragY - 1, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: dragX, Y: dragY - 1, Button: uv.MouseLeft})
	a.comp.renderFrame()
	if s.scroll != 1 {
		t.Fatalf("1-row drag from top snapped back: scroll=%d, want 1", s.scroll)
	}
	s.cursor = 1
	s.keepTopHeader = true
	s.ensureScroll(1)
	if s.scroll != 1 {
		t.Fatalf("visible==1 pinned header over selected row: scroll=%d, want 1", s.scroll)
	}
	typeKeys(a, "t99")
	if len(s.items) < 2 || s.items[1].addr != "t99" || s.items[1].indent != 1 {
		t.Fatalf("filtered unmounted t99 indent wrong: %+v", s.items)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	typeKeys(a, "close_tab")
	if len(s.items) == 0 || s.items[0].kind != searchKindHeader || s.items[0].title != "ACTIONS" {
		t.Fatalf("expected only ACTIONS section for close_tab query, got %+v", s.items)
	}
}

func hasSearchItem(items []hubSearchItem, pred func(*hubSearchItem) bool) bool {
	for i := range items {
		if pred(&items[i]) {
			return true
		}
	}
	return false
}

func assertSearchSectionRows(t *testing.T, items []hubSearchItem) {
	t.Helper()
	must := func(label string, pred func(*hubSearchItem) bool) {
		t.Helper()
		if !hasSearchItem(items, pred) {
			t.Fatalf("missing expected %s row in %+v", label, items)
		}
	}
	must("Space(indent 1, no bullets)", func(it *hubSearchItem) bool {
		return it.kind == searchKindSpace && it.indent == 1 && !strings.ContainsAny(it.title, "★◦●")
	})
	must("Tab(indent 2)", func(it *hubSearchItem) bool { return it.kind == searchKindTab && it.indent == 2 })
	must("Pane t1(indent 3)", func(it *hubSearchItem) bool { return it.kind == searchKindPane && it.addr == "t1" && it.indent == 3 })
	must("Unmounted t99(indent 1, working)", func(it *hubSearchItem) bool {
		return it.kind == searchKindPane && it.addr == "t99" && it.indent == 1 && strings.Contains(it.subtitle, "working")
	})
	must("ACTIONS(2) header", func(it *hubSearchItem) bool {
		return it.kind == searchKindHeader && it.title == "ACTIONS" && it.count == 2
	})
}
