package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

func assertFocusCyclesTo(t *testing.T, a *App, action, want string) {
	t.Helper()
	_, _ = a.dispatchAction(action, nil)
	if a.activeTerminalAddr() != want {
		t.Fatalf("%s got %q, want %q", action, a.activeTerminalAddr(), want)
	}
}

func TestMobileR2StackZoomedAndShortColumnSplits(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 60, 20
	a.comp.scr.Resize(60, 20)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
		{Address: "t3", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "alpha", "/tmp", "tb1", "1", "t1")
	_, _ = a.session.StackFocused("t2")
	_, _ = a.session.StackFocused("t3")
	_ = a.session.FocusTerminal("t1")
	for _, addr := range []string{"t1", "t2", "t3"} {
		rt := newPaneRuntime(a, addr, 10, 5)
		t.Cleanup(rt.close)
		a.runtimes[addr] = rt
	}
	a.syncPaneSizes()
	a.comp.renderFrame()
	scr := dumpScreen(a.comp.scr)
	if !strings.Contains(scr, "1/3") {
		t.Fatalf("expected 1/3 badge for 3-pane mobile stack:\n%s", scr)
	}
	rowIdx, colIdx := findBadgePos(scr, "1/3")
	if rowIdx < 0 {
		t.Fatal("1/3 badge coords not found")
	}
	if _, _, ok := a.input.hitmap.dispatchClick(colIdx, rowIdx); !ok {
		t.Fatal("1/3 badge click not handled")
	}
	if a.activeTerminalAddr() != "t2" {
		t.Fatalf("badge click focused %q, want t2", a.activeTerminalAddr())
	}
	if w, _ := a.runtimes["t2"].vt.Size(); w != 58 {
		t.Fatalf("after badge click t2 width=%d, want 58", w)
	}
	assertFocusCyclesTo(t, a, "focus_down", "t3")
	assertFocusCyclesTo(t, a, "focus_up", "t2")
	assertFocusCyclesTo(t, a, "focus_left", "t1")

	assertMobileZoomedAndShortColumnSplits(t)
}

func assertMobileZoomedAndShortColumnSplits(t *testing.T) {
	t.Helper()
	a2 := seedMobileTwoPaneApp(t, 60, 20)
	a2.session.ToggleZoom()
	a2.comp.renderFrame()
	if !strings.Contains(dumpScreen(a2.comp.scr), "1/2") {
		t.Fatalf("zoomed 2-pane split on mobile lost 1/2 badge:\n%s", dumpScreen(a2.comp.scr))
	}
	assertFocusCyclesTo(t, a2, "focus_right", "t2")

	a3 := newTestAppInternal(t, ship.DefaultConfig())
	a3.comp.width, a3.comp.height = 60, 8
	a3.comp.scr.Resize(60, 8)
	terms := []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
		{Address: "t3", State: "live", Cwd: "/tmp"},
		{Address: "t4", State: "live", Cwd: "/tmp"},
		{Address: "t5", State: "live", Cwd: "/tmp"},
	}
	a3.session.ApplyInitial(0, terms)
	a3.session.CreateSpaceWithIDs("", "sp1", "short", "/tmp", "tb1", "1", "t1")
	for _, id := range []string{"t2", "t3", "t4", "t5"} {
		_, _ = a3.session.SplitFocused(ship.NodeColumn, id)
	}
	for i := range terms {
		addr := terms[i].Address
		rt := newPaneRuntime(a3, addr, 20, 5)
		t.Cleanup(rt.close)
		a3.runtimes[addr] = rt
	}
	_, _ = a3.runtimes["t1"].vt.Write([]byte("PANE_ONE_MARKER"))
	_, _ = a3.runtimes["t5"].vt.Write([]byte("PANE_FIVE_MARKER"))
	_ = a3.session.FocusTerminal("t5")
	a3.syncPaneSizes()
	a3.comp.renderFrame()
	out := dumpScreen(a3.comp.scr)
	if !strings.Contains(out, "5/5") || !strings.Contains(out, "PANE_FIVE_MARKER") || strings.Contains(out, "PANE_ONE_MARKER") {
		t.Fatalf("5-pane 60x8 mobile did not draw active t5 with 5/5:\n%s", out)
	}
}

func findBadgePos(scr, badge string) (row, col int) {
	for r, line := range strings.Split(scr, "\n") {
		if idx := strings.Index(line, badge); idx >= 0 {
			return r, ansi.StringWidth(line[:idx])
		}
	}
	return -1, -1
}

func TestMobileR2HiddenPaneSafetyPasteAndCloseAndResizeMode(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	rt1 := a.runtimes["t1"]
	rt1.vt.SetGraphicsConfig(false, nil)
	a.panels.focusMobilePanel(panelFiles)

	// Paste while hidden on mobile FILES must return early without scrolling/affecting hidden pane.
	_, _ = rt1.vt.Write([]byte(strings.Repeat("line\r\n", 40)))
	rt1.vt.ScrollBy(5)
	a.input.handlePaste(uv.PasteEvent{Content: "rm -rf /\n"})
	if rt1.vt.ScrollOffset() != 5 {
		t.Fatalf("paste while on mobile FILES reached hidden pane (scroll offset changed to %d)", rt1.vt.ScrollOffset())
	}

	// close_pane while on mobile FILES returns to SHIP without closing hidden pane t1.
	_, _ = a.dispatchAction("close_pane", nil)
	if a.panels.focus != panelNone {
		t.Fatalf("mobile close_pane on FILES got focus=%v, want panelNone", a.panels.focus)
	}
	if _, ok := a.session.Terminal("t1"); !ok {
		t.Fatal("mobile close_pane on FILES closed hidden pane t1")
	}

	// resize_mode ignored on mobile; toggle_sidebar toggles SPACES <-> SHIP without mutating SidebarVisible.
	a.cfg.SidebarVisible = false
	_, _ = a.dispatchAction("resize_mode", nil)
	if a.input.resizeMode {
		t.Fatal("resize_mode must be ignored on mobile")
	}
	_, _ = a.dispatchAction("toggle_sidebar", nil)
	if a.panels.focus != panelSpaces || a.cfg.SidebarVisible {
		t.Fatalf("mobile toggle_sidebar got focus=%v SidebarVisible=%v", a.panels.focus, a.cfg.SidebarVisible)
	}
	_, _ = a.dispatchAction("toggle_sidebar", nil)
	if a.panels.focus != panelNone || a.cfg.SidebarVisible {
		t.Fatalf("second mobile toggle_sidebar got focus=%v SidebarVisible=%v", a.panels.focus, a.cfg.SidebarVisible)
	}
}

func assertMobileFoldsAndRevealGuards(t *testing.T, a *App) {
	t.Helper()
	a.panels.focus = panelHerd
	a.panels.handleKey(uv.KeyPressEvent{Code: 'h'})
	a.panels.focus = panelFiles
	a.panels.drawer.files = nil
	a.panels.handleKey(uv.KeyPressEvent{Code: 'h'})
	a.panels.focus = panelChanges
	a.panels.handleKey(uv.KeyPressEvent{Code: 'h'})
	if a.panels.filesFolded || a.panels.changesFolded {
		t.Fatalf("mobile h/Left folded FILES=%v CHANGES=%v", a.panels.filesFolded, a.panels.changesFolded)
	}
	_, _ = a.dispatchAction("focus_sidebar", nil)
	_, _ = a.dispatchAction("focus_drawer", nil)
	if a.cfg.SidebarVisible || a.panels.drawerOpen {
		t.Fatal("mobile focus_sidebar/focus_drawer mutated desktop flags")
	}
	a.panels.filesFolded = true
	a.panels.focus = panelChanges
	a.panels.drawer.applyFilesOnlySnapshot(&drawerFilesSnapshot{
		targetRel: "a.go", isReveal: true,
		files: []drawerFileEntry{{relPath: "a.go", name: "a.go"}},
	})
	if a.panels.focus != panelFiles || !a.panels.filesFolded {
		t.Fatalf("mobile CHANGES reveal got focus=%v filesFolded=%v", a.panels.focus, a.panels.filesFolded)
	}
}

func TestMobileR2ClicksFoldsToastAndWideningFocus(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	a.cfg.SidebarVisible, a.panels.drawerOpen = false, false
	a.panels.spacesFolded, a.panels.herdFolded = true, true

	a.panels.focusMobilePanel(panelSpaces)
	a.comp.renderFrame()
	spTxt := dumpScreen(a.comp.scr)
	if !strings.Contains(spTxt, "alpha") || strings.Contains(spTxt, " < ") || strings.Contains(spTxt, " > ") {
		t.Fatalf("mobile SPACES should render unfolded without chevrons:\n%s", spTxt)
	}
	clickRowContaining(t, a, spTxt, "alpha")
	if a.panels.focus != panelNone {
		t.Fatalf("clicking mobile SPACES row got focus=%v, want panelNone", a.panels.focus)
	}

	a.panels.focusMobilePanel(panelHerd)
	a.comp.renderFrame()
	hdTxt := dumpScreen(a.comp.scr)
	if !strings.Contains(hdTxt, "agy") || strings.Contains(hdTxt, " < ") || strings.Contains(hdTxt, " > ") {
		t.Fatalf("mobile HERD should render unfolded without chevrons:\n%s", hdTxt)
	}
	clickRowContaining(t, a, hdTxt, "agy")
	if a.panels.focus != panelNone || a.activeTerminalAddr() != "t2" {
		t.Fatalf("clicking mobile HERD row got focus=%v active=%q", a.panels.focus, a.activeTerminalAddr())
	}

	assertMobileFoldsAndRevealGuards(t, a)

	a.panels.focus = panelNone
	a.showToastNow("BLOCKING_TOAST", false)
	a.comp.renderFrame()
	row, col := findBadgePos(dumpScreen(a.comp.scr), "BLOCKING_TOAST")
	if row != 16 || col < 0 {
		t.Fatalf("expected toast on row 16 (above 3-row mobile bottom bar), got (%d,%d)", row, col)
	}
	a.input.hitmap.dispatchClick(col+2, row)
	if a.panels.focus != panelNone {
		t.Fatalf("toast click leaked through to menu button, focus=%v", a.panels.focus)
	}
	a.toast.visible = false

	a.cfg.SidebarVisible, a.panels.drawerOpen = true, false
	a.panels.focusMobilePanel(panelFiles)
	a.comp.renderFrame()
	a.comp.width, a.comp.height = 120, 30
	a.panels.reconcileFocus()
	if a.panels.focus != panelNone {
		t.Fatalf("widening mobile FILES -> desktop (drawerOpen=false) got focus=%v, want panelNone", a.panels.focus)
	}
}

func clickRowContaining(t *testing.T, a *App, scr, needle string) {
	t.Helper()
	for r, line := range strings.Split(scr, "\n") {
		if r >= a.comp.height-mobileBottomBarHeight(a.comp.height) {
			continue // skip bottom menu bar and spacer
		}
		if idx := strings.Index(line, needle); idx >= 0 {
			col := ansi.StringWidth(line[:idx])
			if _, _, ok := a.input.hitmap.dispatchClick(col, r); !ok {
				t.Fatalf("click on %q at (%d,%d) unhandled", needle, col, r)
			}
			return
		}
	}
	t.Fatalf("row containing %q not found:\n%s", needle, scr)
}

func assertDrawnMobileButtonContrast(t *testing.T, a *App, width, y int) {
	t.Helper()
	st := mobileBarState{
		focus:   panelNone,
		counts:  mobileTriageCounts{blocked: 1},
		spinner: spinnerFrames[0],
	}
	btns, gap := buildMobileMenuButtons(width, &st)
	totalW := mobileButtonsTotalWidth(btns, gap)
	x := (width - totalW) / 2
	for _, b := range btns {
		c := a.comp.scr.CellAt(x+1, y)
		if c == nil || c.Style.Fg == nil || c.Style.Bg == nil {
			t.Fatalf("missing Fg/Bg on drawn menu button %q", b.label)
		}
		r := contrastRatio(c.Style.Fg, c.Style.Bg)
		minReq := minInactiveContrast
		if b.active || b.count > 0 || (b.compact && (b.act == mobileActWorking || b.act == mobileActBlocked || b.act == mobileActDone)) {
			minReq = minPillContrast
		}
		if r < minReq {
			t.Fatalf("drawn button %q (active=%v count=%d) contrast %.2f < %.1f", b.label, b.active, b.count, r, minReq)
		}
		x += b.width + gap
	}
}

func TestMobileR2DrawnMenuCellContrastAndModePTYSize(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	a.comp.renderFrame()
	assertDrawnMobileButtonContrast(t, a, 60, 18)

	_, _ = a.dispatchAction("set_layout_mode", map[string]any{"mode": "desktop"})
	if dw, _ := a.runtimes["t1"].vt.Size(); dw >= 58 {
		t.Fatalf("expected desktop narrow width < 58, got %d", dw)
	}
	_, _ = a.dispatchAction("set_layout_mode", map[string]any{"mode": "mobile"})
	if mw, _ := a.runtimes["t1"].vt.Size(); mw != 58 {
		t.Fatalf("expected mobile full width 58, got %d", mw)
	}
	a.runtimes["t1"].vt = vt.New(vt.Options{Cols: 20, Rows: 10})
	a.panels.focusMobilePanel(panelSpaces)
	a.panels.focusMobilePanel(panelNone)
	if w, _ := a.runtimes["t1"].vt.Size(); w != 58 {
		t.Fatalf("returning to [SHIP] left t1 width=%d, want 58", w)
	}
}

type stubInputStream struct {
	stubResizeStream
	written []byte
}

func (s *stubInputStream) SendInput(data []byte) error {
	s.mu.Lock()
	s.written = append(s.written, data...)
	s.mu.Unlock()
	return nil
}

func (s *stubInputStream) inputString() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.written)
}

func TestMobileR2CloseTabGuardAndResizeModeAutoExit(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	for _, p := range []panelID{panelFiles, panelSpaces} {
		a.panels.focusMobilePanel(p)
		_, _ = a.dispatchAction("close_tab", nil)
		if a.panels.focus != panelNone {
			t.Fatalf("mobile close_tab on panel %v got focus=%v, want panelNone", p, a.panels.focus)
		}
		md, ok := a.session.Doc("")
		if !ok || len(md.Doc.Spaces) != 1 || len(md.Doc.Spaces[0].Tabs) != 1 {
			t.Fatalf("mobile close_tab on panel %v closed hidden tab", p)
		}
		if _, ok1 := a.session.Terminal("t1"); !ok1 {
			t.Fatalf("mobile close_tab on panel %v closed pane t1", p)
		}
		if _, ok2 := a.session.Terminal("t2"); !ok2 {
			t.Fatalf("mobile close_tab on panel %v closed pane t2", p)
		}
	}
	assertResizeModeAutoExit(t, a)
}

func nodeWeight(n *ship.Node) float64 {
	if n == nil || n.Size == nil || n.Size.Weight == nil {
		return -1
	}
	return *n.Size.Weight
}

func assertResizeModeAutoExit(t *testing.T, a *App) {
	t.Helper()
	st := &stubInputStream{}
	a.runtimes["t1"].setStream(st)

	// Narrowing from desktop to mobile must exit resizeMode so h/l forward cleanly.
	a.comp.handleWindowResize(120, 30)
	_, _ = a.dispatchAction("resize_mode", nil)
	if !a.input.resizeMode {
		t.Fatal("expected resize_mode active on desktop")
	}
	mdBefore, _ := a.session.Doc("")
	w0Before := nodeWeight(mdBefore.Doc.Spaces[0].Tabs[0].Root.Children[0])

	a.comp.handleWindowResize(60, 20)
	if a.input.resizeMode {
		t.Fatal("narrowing to mobile did not exit resizeMode")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'h', Text: "h"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'l', Text: "l"})
	if got := st.inputString(); got != "hl" {
		t.Fatalf("after auto-exiting resizeMode, pane received %q, want %q", got, "hl")
	}
	mdAfter, _ := a.session.Doc("")
	w0After := nodeWeight(mdAfter.Doc.Spaces[0].Tabs[0].Root.Children[0])
	if w0After != w0Before {
		t.Fatalf("hidden split weight changed from %v to %v after h/l", w0Before, w0After)
	}

	// set_layout_mode -> mobile also clears resizeMode.
	a.comp.handleWindowResize(120, 30)
	_, _ = a.dispatchAction("resize_mode", nil)
	if !a.input.resizeMode {
		t.Fatal("expected resize_mode active on desktop before set_layout_mode")
	}
	_, _ = a.dispatchAction("set_layout_mode", map[string]any{"mode": "mobile"})
	if a.input.resizeMode {
		t.Fatal("set_layout_mode mobile did not exit resizeMode")
	}

	// applyConfig switching layout_mode -> mobile also clears resizeMode.
	_, _ = a.dispatchAction("set_layout_mode", map[string]any{"mode": "desktop"})
	_, _ = a.dispatchAction("resize_mode", nil)
	if !a.input.resizeMode {
		t.Fatal("expected resize_mode active before applyConfig mobile")
	}
	cfg := a.cfg.Clone()
	cfg.LayoutMode = "mobile"
	pal := a.pal
	a.applyConfig(&cfg, &pal)
	if a.input.resizeMode {
		t.Fatal("applyConfig mobile did not exit resizeMode")
	}
}
