package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestSearchTabShowsCanonicalActionNameOnly(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.cfg.Keybinds = append(a.cfg.Keybinds, ship.Keybind{Key: "prefix+shift+x", Action: actCloseTab})
	a.opts.ValidActions = func() []string { return []string{actCloseTab} }
	_, _ = a.dispatchAction("command_palette", nil)
	a.comp.renderFrame()
	h := a.input.modals[0].modal.(*hubModal)
	box := h.Bounds(uv.Rect(0, 0, 120, 32))
	var found bool
	for y := box.Min.Y + 4; y < box.Max.Y-2; y++ {
		line := drawnRowSlice(a, y, box.Min.X+1, box.Max.X-1)
		if strings.Contains(line, "Close active tab") {
			t.Fatalf("Search tab must not show verbose action description: %q", line)
		}
		if strings.Contains(line, actCloseTab) {
			found = true
			if !strings.Contains(line, "prefix+shift+x") {
				t.Fatalf("Search tab close_tab row missing bound chord: %q", line)
			}
		}
	}
	if !found {
		t.Fatalf("Search tab did not display %q", actCloseTab)
	}
}

func TestBlocker1StalePressReleaseAndDragLatchGuards(t *testing.T) {
	// Hold row -> filter shrinks list to 0 -> release: 0 panic, 0 action across Settings/Search/Keybinds/Launcher.
	a, _ := setupHubTestApp(t, nil)
	a.comp.width, a.comp.height = 120, 32
	a.comp.scr.Resize(120, 32)
	_, _ = a.dispatchAction("open_settings", nil)
	h := a.input.modals[0].modal.(*hubModal)
	a.comp.renderFrame()
	box := h.Bounds(uv.Rect(0, 0, 120, 32))
	origTheme := a.cfg.Theme
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "zzzzzz")
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	if a.cfg.Theme != origTheme {
		t.Fatalf("stale Settings release mutated theme %q -> %q", origTheme, a.cfg.Theme)
	}
	// Hold row -> Esc -> release: 0 action and drag latch cleared.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if a.input.drag.active {
		t.Fatal("popModalBySeq did not clear input.drag")
	}
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	if a.cfg.Theme != origTheme {
		t.Fatal("release after Esc mutated theme")
	}
	// Hold row -> Tab switch -> release: 0 action and drag latch cleared.
	_, _ = a.dispatchAction("open_settings", nil)
	h = a.input.modals[0].modal.(*hubModal)
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	h.switchTab(hubTabKeybinds)
	if a.input.drag.active {
		t.Fatal("switchTab did not clear input.drag")
	}
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	if h.keybinds.capturing {
		t.Fatal("release after Tab started keybind capture")
	}
	// Press row + slide sideways off dialog + release: 0 action.
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: 1, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 1, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	if h.keybinds.capturing {
		t.Fatal("sideways slide off dialog activated Keybinds row")
	}
}

func TestBlocker1MachinesIdentityAndSubModeGuard(t *testing.T) {
	a, _, mm := setupMachinesCRUDApp(t, []ship.Machine{
		{Name: "zeta", Target: "ssh://zeta", State: machineStateConn},
	})
	a.session.CreateSpaceWithIDs("zeta", "sp-z", "zsp", "/z", "tb-z", "1", "z1")
	a.actionSelectSpace("", "sp1")
	a.comp.renderFrame()
	box := mm.Bounds(uv.Rect(0, 0, 120, 30))
	// Hold "zeta" (row 1 at box.Min.Y+4), insert "alpha" ahead of it, then release -> MUST act on "zeta"!
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 4, Button: uv.MouseLeft})
	a.session.UpsertMachine(&ship.Machine{Name: "alpha", Target: "ssh://alpha", State: machineStateConn})
	mm.rebuildRows()
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 4, Button: uv.MouseLeft})
	if mach, spID, _, _ := a.session.ActiveCursor(); mach != "zeta" || spID != "sp-z" {
		t.Fatalf("release after insert selected (%q, %q), want (zeta, sp-z)", mach, spID)
	}
	// Hold row -> press 'a' (Add form opens, clears drag) -> release keeps Add form open.
	_, _ = a.dispatchAction("open_machines", nil)
	mm = a.input.modals[0].modal.(*machinesModal)
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 3, Button: uv.MouseLeft})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	if mm.mode != machineModeAdd || a.input.drag.active {
		t.Fatalf("openAdd did not clear drag: mode=%v drag=%v", mm.mode, a.input.drag.active)
	}
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 3, Button: uv.MouseLeft})
	if mm.mode != machineModeAdd {
		t.Fatalf("release after 'a' closed Add form: mode=%v", mm.mode)
	}
}

func TestBlocker2SettingsFilteredValueCycleNoJump(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.cfg.Theme = "catppuccin"
	_, _ = a.dispatchAction("open_settings", nil)
	h := a.input.modals[0].modal.(*hubModal)
	st := &h.settings
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "catppuccin")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(st.rows) == 0 || st.rows[0].id != setTheme {
		t.Fatalf("expected Theme at row 0 when filtering by value 'catppuccin': %+v", st.rows)
	}
	// Pressing Right twice MUST change Theme twice (catppuccin -> dracula -> nord), never jumping away!
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyRight})
	if a.cfg.Theme != "dracula" || st.rows[st.cursor].id != setTheme {
		t.Fatalf("1st Right: theme=%q row=%v, want dracula & setTheme", a.cfg.Theme, st.rows[st.cursor].id)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyRight})
	if a.cfg.Theme != "nord" || st.rows[st.cursor].id != setTheme {
		t.Fatalf("2nd Right: theme=%q row=%v, want nord & setTheme", a.cfg.Theme, st.rows[st.cursor].id)
	}
	// Tap on filtered Settings row adjusts that filtered row (NOT raw index 0!).
	st.filter.clear()
	st.filtering = true
	typeKeys(a, "mouse")
	st.filtering = false
	origMouse := a.cfg.Mouse
	a.comp.renderFrame()
	box := h.Bounds(uv.Rect(0, 0, 120, 32))
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	if a.cfg.Mouse == origMouse {
		t.Fatal("tap on filtered Mouse row did not toggle Mouse")
	}
}

func TestVScrollNitsSidewaysThumbPageDownMinThumbAndClearBtns(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	for i := range 20 {
		a.cfg.Keybinds = append(a.cfg.Keybinds, ship.Keybind{
			Key:    fmt.Sprintf("prefix+f%d", i+1),
			Action: "select_tab",
			Args:   map[string]string{"index": fmt.Sprintf("%d", i+1)},
		})
	}
	a.opts.ValidActions = func() []string {
		return []string{"command_palette", "new_tab", "open_help", "open_settings", "select_tab", "split_right", "toggle_zoom"}
	}
	a.comp.width, a.comp.height = 100, 18
	a.comp.scr.Resize(100, 18)
	_, _ = a.dispatchAction("open_help", nil)
	h := a.input.modals[0].modal.(*hubModal)
	a.comp.renderFrame()

	// Min 2-row thumb even for huge total.
	if _, thumbH, _ := modalVScrollGeometry(10, 0, 500, 10); thumbH != 2 {
		t.Fatalf("min thumb height = %d, want 2", thumbH)
	}
	box := h.Bounds(uv.Rect(0, 0, 100, 18))
	inner := modalInnerRect(uv.Rect(0, 0, 100, 18), box)
	body := uv.Rect(inner.Min.X, inner.Min.Y+2, inner.Dx(), max(1, inner.Dy()-2))
	listTop := body.Min.Y + 2
	barX := body.Max.X - 1
	// Sideways-only move on thumb must NOT nudge scroll.
	a.input.handleMouseClick(uv.MouseClickEvent{X: barX, Y: listTop, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: barX - 3, Y: listTop, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: barX - 3, Y: listTop, Button: uv.MouseLeft})
	if h.keybinds.scroll != 0 {
		t.Fatalf("horizontal thumb jitter moved scroll to %d", h.keybinds.scroll)
	}
	// Page-down track click below thumb advances scroll.
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: barX, Y: body.Max.Y - 2, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: barX, Y: body.Max.Y - 2, Button: uv.MouseLeft})
	if h.keybinds.scroll <= 0 {
		t.Fatalf("page-down track click did not advance scroll: %d", h.keybinds.scroll)
	}
	// confirmResetAll cleared on Keybinds filter bar click + SEARCH badge priority over CONFIRM.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'R', Mod: uv.ModShift})
	if !h.keybinds.confirmResetAll {
		t.Fatal("expected confirmResetAll active")
	}
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 6, Y: box.Min.Y + 3, Button: uv.MouseLeft})
	if h.keybinds.confirmResetAll || !h.keybinds.filtering {
		t.Fatalf("clicking Keybinds filter bar: confirmResetAll=%v filtering=%v", h.keybinds.confirmResetAll, h.keybinds.filtering)
	}
	h.keybinds.confirmResetAll = true
	if badge, _ := h.keybinds.statusBar(); badge != modalBadgeSearch {
		t.Fatalf("expected SEARCH badge priority over CONFIRM, got %v", badge)
	}
	// × clear in Keybinds, Search, and Launcher + tab switch ending Settings search.
	assertFilterClearButtons(t, a, h, box)
}

func assertFilterClearButtons(t *testing.T, a *App, h *hubModal, box uv.Rectangle) {
	t.Helper()
	typeKeys(a, "tab")
	a.comp.renderFrame()
	cx := findTextInRow(a, box.Min.Y+3, box.Min.X+1, box.Max.X-1, "×")
	if cx < 0 {
		t.Fatal("Keybinds filter bar missing ×")
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: cx, Y: box.Min.Y + 3, Button: uv.MouseLeft})
	if h.keybinds.filter.text != "" {
		t.Fatalf("Keybinds × did not clear filter: %q", h.keybinds.filter.text)
	}
	h.switchTab(hubTabSettings)
	h.settings.filtering = true
	h.switchTab(hubTabSearch)
	if h.settings.filtering {
		t.Fatal("switchTab did not end Settings filtering")
	}
	typeKeys(a, "work")
	a.comp.renderFrame()
	if sx := findTextInRow(a, box.Min.Y+3, box.Min.X+1, box.Max.X-1, "×"); sx < 0 {
		t.Fatal("Search bar missing ×")
	} else {
		a.input.handleMouseClick(uv.MouseClickEvent{X: sx, Y: box.Min.Y + 3, Button: uv.MouseLeft})
	}
	if h.search.input.text != "" {
		t.Fatalf("Search × did not clear input: %q", h.search.input.text)
	}
	a.input.popModalNow(modalHubID)
	_, _ = a.dispatchAction("open_launcher", nil)
	waitBG(a)
	typeKeys(a, "def")
	a.comp.renderFrame()
	lm := a.input.modals[0].modal.(*launcherModal)
	lBox := lm.Bounds(uv.Rect(0, 0, 100, 18))
	if lx := findTextInRow(a, lBox.Min.Y+3, lBox.Min.X+1, lBox.Max.X-1, "×"); lx < 0 {
		t.Fatal("Launcher bar missing ×")
	} else {
		a.input.handleMouseClick(uv.MouseClickEvent{X: lx, Y: lBox.Min.Y + 3, Button: uv.MouseLeft})
	}
	if lm.input.text != "" {
		t.Fatalf("Launcher × did not clear input: %q", lm.input.text)
	}
}
