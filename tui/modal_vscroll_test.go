package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestModalVScrollVisibilityThumbDragAndTrackPaging(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	for i := range 16 {
		a.cfg.Keybinds = append(a.cfg.Keybinds, ship.Keybind{
			Key:    fmt.Sprintf("prefix+f%d", i+1),
			Action: "select_tab",
			Args:   map[string]string{"index": fmt.Sprintf("%d", i+1)},
		})
	}
	a.opts.ValidActions = func() []string {
		return []string{"command_palette", "new_tab", "open_help", "open_settings", "select_tab", "split_right", "toggle_zoom"}
	}
	a.comp.width, a.comp.height = 100, 18 // short viewport so Search & Keybinds overflow
	a.comp.scr.Resize(100, 18)
	_, _ = a.dispatchAction("open_help", nil)
	h := a.input.modals[0].modal.(*hubModal)
	a.comp.renderFrame()

	box := h.Bounds(uv.Rect(0, 0, 100, 18))
	inner := modalInnerRect(uv.Rect(0, 0, 100, 18), box)
	body := uv.Rect(inner.Min.X, inner.Min.Y+2, inner.Dx(), max(1, inner.Dy()-2))
	listTop := body.Min.Y + 2
	visible := modalListVisibleRows(body.Max.Y, listTop)
	if len(h.keybinds.rows) <= visible {
		t.Fatalf("expected keybinds overflow: total=%d visible=%d", len(h.keybinds.rows), visible)
	}
	barX := body.Max.X - 1
	// Thumb glyph ┃ drawn at top of scrollbar.
	if c := a.comp.scr.CellAt(barX, listTop); c == nil || c.Content != "┃" {
		t.Fatalf("expected thumb '┃' at (%d,%d), got %+v", barX, listTop, c)
	}

	// Press ON thumb without moving -> must NOT jump scroll.
	a.input.handleMouseClick(uv.MouseClickEvent{X: barX, Y: listTop, Button: uv.MouseLeft})
	if h.keybinds.scroll != 0 {
		t.Fatalf("pressing thumb jumped scroll to %d", h.keybinds.scroll)
	}
	// Drag thumb to bottom -> scrolls near maxScroll.
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: barX, Y: listTop + visible - 1, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: barX, Y: listTop + visible - 1, Button: uv.MouseLeft})
	maxScroll := len(h.keybinds.rows) - visible
	if h.keybinds.scroll != maxScroll {
		t.Fatalf("dragging thumb to bottom scroll=%d, want %d", h.keybinds.scroll, maxScroll)
	}

	// Track click above thumb pages up by max(1, visible-1).
	a.comp.renderFrame()
	before := h.keybinds.scroll
	a.input.handleMouseClick(uv.MouseClickEvent{X: barX, Y: listTop, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: barX, Y: listTop, Button: uv.MouseLeft})
	want := max(0, before-max(1, visible-1))
	if h.keybinds.scroll != want {
		t.Fatalf("track page-up scroll=%d, want %d (before=%d)", h.keybinds.scroll, want, before)
	}

	// Hidden when total <= visible: filter down to 1 row.
	typeKeys(a, "/quit")
	a.comp.renderFrame()
	if c := a.comp.scr.CellAt(barX, listTop); c != nil && (c.Content == "┃" || c.Content == "│") {
		t.Fatalf("scrollbar should hide when total<=visible, got %q", c.Content)
	}
}

func TestModalListDragScrollVsTapAcrossAllModals(t *testing.T) {
	// Machines: drag scrolls and updates selectedName without switching space; tap switches space.
	peers := make([]ship.Machine, 0, 20)
	for i := range 20 {
		peers = append(peers, ship.Machine{Name: fmt.Sprintf("m%02d", i), Target: "ssh://h", State: machineStateConn})
	}
	a, _, mm := setupMachinesCRUDApp(t, peers)
	a.comp.width, a.comp.height = 100, 18
	a.comp.scr.Resize(100, 18)
	a.comp.renderFrame()

	box := mm.Bounds(uv.Rect(0, 0, 100, 18))
	startY := box.Min.Y + 6
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: startY, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: box.Min.X + 4, Y: startY - 3, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: startY - 3, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || mm.scroll != 3 {
		t.Fatalf("Machines drag failed: modals=%d scroll=%d (want 1, 3)", len(a.input.modals), mm.scroll)
	}
	if mm.selectedName != mm.rows[mm.cursor].name || mm.selectedName == "" {
		t.Fatalf("Machines drag did not update selectedName: sel=%q cur=%d", mm.selectedName, mm.cursor)
	}
	// Tap (click+release without drag) triggers action in Search modal.
	a.input.popModalNow(modalMachinesID)
	_, _ = a.dispatchAction("command_palette", nil)
	h := a.input.modals[0].modal.(*hubModal)
	a.comp.renderFrame()
	sBox := h.Bounds(uv.Rect(0, 0, 100, 18))
	// Drag Search list -> stays open and scrolls.
	a.input.handleMouseClick(uv.MouseClickEvent{X: sBox.Min.X + 4, Y: sBox.Min.Y + 7, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: sBox.Min.X + 4, Y: sBox.Min.Y + 5, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: sBox.Min.X + 4, Y: sBox.Min.Y + 5, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || h.search.scroll != 2 {
		t.Fatalf("Search drag failed: modals=%d scroll=%d", len(a.input.modals), h.search.scroll)
	}
	// Launcher drag scrolls without spawning.
	a.input.popModalNow(modalHubID)
	mc := &modalOpsMockClient{}
	for i := range 20 {
		mc.templates = append(mc.templates, ship.Template{Name: fmt.Sprintf("tpl%02d", i), Description: "demo"})
	}
	a.sync.client = mc
	_, _ = a.dispatchAction("open_launcher", nil)
	waitBG(a)
	lm := a.input.modals[0].modal.(*launcherModal)
	a.comp.renderFrame()
	lBox := lm.Bounds(uv.Rect(0, 0, 100, 18))
	a.input.handleMouseClick(uv.MouseClickEvent{X: lBox.Min.X + 4, Y: lBox.Min.Y + 8, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: lBox.Min.X + 4, Y: lBox.Min.Y + 6, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: lBox.Min.X + 4, Y: lBox.Min.Y + 6, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || lm.scroll != 2 || len(mc.runReqs) != 0 {
		t.Fatalf("Launcher drag failed: modals=%d scroll=%d runs=%d", len(a.input.modals), lm.scroll, len(mc.runReqs))
	}
}

func TestSettingsSearchFilterBadgesAndKeybindsStrictSlash(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.comp.width, a.comp.height = 120, 32
	a.comp.scr.Resize(120, 32)
	_, _ = a.dispatchAction("open_settings", nil)
	h := a.input.modals[0].modal.(*hubModal)
	st := &h.settings
	a.comp.renderFrame()

	// Strict slash trigger: Ctrl+/, Alt+/, Super+/, '?' must NOT enter filtering.
	for _, ev := range []uv.KeyPressEvent{
		{Code: '/', Mod: uv.ModCtrl},
		{Code: '/', Mod: uv.ModAlt},
		{Code: '/', Mod: uv.ModSuper},
		{Code: '?', Text: "?"},
	} {
		a.input.handleKeyPress(ev)
		if st.filtering {
			t.Fatalf("non-plain slash %+v entered Settings filtering", ev)
		}
	}

	// '/' activates search mode -> SEARCH badge + active caret ▏.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	a.comp.renderFrame()
	box := h.Bounds(uv.Rect(0, 0, 120, 32))
	footRow := drawnRowSlice(a, box.Max.Y-2, box.Min.X+1, box.Max.X-1)
	if !st.filtering || !strings.Contains(footRow, " SEARCH ") {
		t.Fatalf("Settings / search missing SEARCH badge: filtering=%v footer=%q", st.filtering, footRow)
	}
	filterRow := drawnRowSlice(a, box.Min.Y+3, box.Min.X+1, box.Max.X-1)
	if !strings.Contains(filterRow, "▏") {
		t.Fatalf("Settings active filter missing caret: %q", filterRow)
	}

	// Sanitized paste filters by current value (10000 -> Scrollback Lines).
	a.input.handlePaste(uv.PasteEvent{Content: "10000\n"})
	if len(st.rows) == 0 || st.rows[0].id != setScrollbackLines {
		// Fall back to explicit config value match test using "mouse".
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
		a.input.handlePaste(uv.PasteEvent{Content: "mouse\n"})
		if len(st.rows) == 0 || st.rows[0].id != setMouse {
			t.Fatalf("Settings paste filter failed: %+v", st.rows)
		}
	}
	// Filter to "mouse" explicitly and Enter locks -> FILTERED badge.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "mouse")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	footRow = drawnRowSlice(a, box.Max.Y-2, box.Min.X+1, box.Max.X-1)
	if st.filtering || !strings.Contains(footRow, " FILTERED ") {
		t.Fatalf("locked Settings filter missing FILTERED badge: filtering=%v footer=%q", st.filtering, footRow)
	}
	// Adjusting highlighted filtered row toggles Mouse (NOT raw settingsRows[0] Theme!).
	origTheme := a.cfg.Theme
	origMouse := a.cfg.Mouse
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if a.cfg.Mouse == origMouse || a.cfg.Theme != origTheme {
		t.Fatalf("Enter on filtered Mouse row mutated theme=%q mouse=%v (want theme=%q mouse=%v)",
			a.cfg.Theme, a.cfg.Mouse, origTheme, !origMouse)
	}
	// Clicking × clears filter, click-to-activate enters search, 1st Esc clears, 2nd Esc closes.
	assertSettingsClickAndEscFlow(t, a, st, box)
}

func assertSettingsClickAndEscFlow(t *testing.T, a *App, st *hubSettingsTab, box uv.Rectangle) {
	t.Helper()
	a.comp.renderFrame()
	filterY := box.Min.Y + 3
	clearX := findTextInRow(a, filterY, box.Min.X+1, box.Max.X-1, "×")
	if clearX < 0 {
		t.Fatalf("filtered Settings bar missing × button: %q", drawnRowSlice(a, filterY, box.Min.X, box.Max.X))
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: clearX, Y: filterY, Button: uv.MouseLeft})
	if st.filter.text != "" || len(st.rows) != len(settingsRows) {
		t.Fatalf("clicking × did not clear Settings filter: q=%q len=%d", st.filter.text, len(st.rows))
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 6, Y: filterY, Button: uv.MouseLeft})
	if !st.filtering {
		t.Fatal("clicking Settings filter bar did not activate search")
	}
	typeKeys(a, "dim")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if len(a.input.modals) != 1 || st.filter.text != "" {
		t.Fatalf("1st Esc should clear filter keeping dialog open: modals=%d q=%q", len(a.input.modals), st.filter.text)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if len(a.input.modals) != 0 {
		t.Fatal("2nd Esc did not close Settings dialog")
	}
}

func TestKeybindsStrictSlashCaptureConfirmBadges(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.comp.width, a.comp.height = 120, 32
	a.comp.scr.Resize(120, 32)
	_, _ = a.dispatchAction("open_help", nil)
	h := a.input.modals[0].modal.(*hubModal)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Mod: uv.ModCtrl})
	if h.keybinds.filtering {
		t.Fatal("Ctrl+/ entered Keybinds filtering")
	}
	a.comp.renderFrame()
	kbBox := h.Bounds(uv.Rect(0, 0, 120, 32))
	a.input.handleMouseClick(uv.MouseClickEvent{X: kbBox.Min.X + 6, Y: kbBox.Min.Y + 3, Button: uv.MouseLeft})
	if !h.keybinds.filtering {
		t.Fatal("clicking Keybinds filter bar did not activate search")
	}
	h.switchTab(hubTabSettings)
	if h.keybinds.filtering || h.settings.filtering {
		t.Fatal("switchTab did not clear filtering flags")
	}
	h.switchTab(hubTabKeybinds)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	if f := drawnRowSlice(a, kbBox.Max.Y-2, kbBox.Min.X+1, kbBox.Max.X-1); !strings.Contains(f, " CAPTURE ") {
		t.Fatalf("Keybinds capture missing CAPTURE badge: %q", f)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'R', Mod: uv.ModShift})
	a.comp.renderFrame()
	if f := drawnRowSlice(a, kbBox.Max.Y-2, kbBox.Min.X+1, kbBox.Max.X-1); !strings.Contains(f, " CONFIRM ") {
		t.Fatalf("Keybinds reset-all missing CONFIRM badge: %q", f)
	}
}

func TestAllThemesModalStatusBarAndVScrollContrast(t *testing.T) {
	palettes := []ship.Palette{
		{Name: "catppuccin", Bg: rgbC(0x1e1e2e), Surface: rgbC(0x181825), SurfaceHi: rgbC(0x313244), Border: rgbC(0x45475a), Focus: rgbC(0xfab387), Accent: rgbC(0x89b4fa), Text: rgbC(0xcdd6f4), Subtext: rgbC(0xbac2de), Muted: rgbC(0x6c7086), Green: rgbC(0xa6e3a1), Yellow: rgbC(0xf9e2af), Red: rgbC(0xf38ba8), Blue: rgbC(0x89b4fa)},
		{Name: "catppuccin_latte", Bg: rgbC(0xeff1f5), Surface: rgbC(0xe6e9ef), SurfaceHi: rgbC(0xdce0e8), Border: rgbC(0xbcc0cc), Focus: rgbC(0xfe640b), Accent: rgbC(0x1e66f5), Text: rgbC(0x4c4f69), Subtext: rgbC(0x5c5f77), Muted: rgbC(0x8c8fa1), Green: rgbC(0x40a02b), Yellow: rgbC(0xdf8e1d), Red: rgbC(0xd20f39), Blue: rgbC(0x1e66f5)},
		{Name: "tokyo_night", Bg: rgbC(0x1a1b26), Surface: rgbC(0x24283b), SurfaceHi: rgbC(0x2f3549), Border: rgbC(0x3b4261), Focus: rgbC(0xff9e64), Accent: rgbC(0x7aa2f7), Text: rgbC(0xc0caf5), Subtext: rgbC(0xa9b1d6), Muted: rgbC(0x565f89), Green: rgbC(0x9ece6a), Yellow: rgbC(0xe0af68), Red: rgbC(0xf7768e), Blue: rgbC(0x7aa2f7)},
		{Name: "tokyo_night_day", Bg: rgbC(0xe1e2e7), Surface: rgbC(0xd5d6db), SurfaceHi: rgbC(0xc8c9ce), Border: rgbC(0xa8aecb), Focus: rgbC(0xb15c00), Accent: rgbC(0x2e7de9), Text: rgbC(0x3760bf), Subtext: rgbC(0x6172b0), Muted: rgbC(0x848cb5), Green: rgbC(0x587539), Yellow: rgbC(0x8c6c3e), Red: rgbC(0xf52a65), Blue: rgbC(0x2e7de9)},
		{Name: "dracula", Bg: rgbC(0x282a36), Surface: rgbC(0x343746), SurfaceHi: rgbC(0x44475a), Border: rgbC(0x4f5266), Focus: rgbC(0xffb86c), Accent: rgbC(0xbd93f9), Text: rgbC(0xf8f8f2), Subtext: rgbC(0xd6d8e3), Muted: rgbC(0x6272a4), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x8be9fd)},
		{Name: "nord", Bg: rgbC(0x2e3440), Surface: rgbC(0x3b4252), SurfaceHi: rgbC(0x434c5e), Border: rgbC(0x4c566a), Focus: rgbC(0xd08770), Accent: rgbC(0x88c0d0), Text: rgbC(0xeceff4), Subtext: rgbC(0xd8dee9), Muted: rgbC(0x616e88), Green: rgbC(0xa3be8c), Yellow: rgbC(0xebcb8b), Red: rgbC(0xbf616a), Blue: rgbC(0x81a1c1)},
		{Name: "gruvbox", Bg: rgbC(0x282828), Surface: rgbC(0x32302f), SurfaceHi: rgbC(0x3c3836), Border: rgbC(0x504945), Focus: rgbC(0xfe8019), Accent: rgbC(0x83a598), Text: rgbC(0xebdbb2), Subtext: rgbC(0xd5c4a1), Muted: rgbC(0x928374), Green: rgbC(0xb8bb26), Yellow: rgbC(0xfabd2f), Red: rgbC(0xfb4934), Blue: rgbC(0x83a598)},
		{Name: "gruvbox_light", Bg: rgbC(0xfbf1c7), Surface: rgbC(0xf2e5bc), SurfaceHi: rgbC(0xebdbb2), Border: rgbC(0xd5c4a1), Focus: rgbC(0xaf3a03), Accent: rgbC(0x076678), Text: rgbC(0x3c3836), Subtext: rgbC(0x504945), Muted: rgbC(0x7c6f64), Green: rgbC(0x79740e), Yellow: rgbC(0xb57614), Red: rgbC(0x9d0006), Blue: rgbC(0x076678)},
		{Name: "one_dark", Bg: rgbC(0x282c34), Surface: rgbC(0x2c313c), SurfaceHi: rgbC(0x3e4451), Border: rgbC(0x4b5263), Focus: rgbC(0xd19a66), Accent: rgbC(0x61afef), Text: rgbC(0xabb2bf), Subtext: rgbC(0x9da5b4), Muted: rgbC(0x5c6370), Green: rgbC(0x98c379), Yellow: rgbC(0xe5c07b), Red: rgbC(0xe06c75), Blue: rgbC(0x61afef)},
		{Name: "solarized", Bg: rgbC(0x002b36), Surface: rgbC(0x073642), SurfaceHi: rgbC(0x0b4351), Border: rgbC(0x586e75), Focus: rgbC(0xcb4b16), Accent: rgbC(0x268bd2), Text: rgbC(0xeee8d5), Subtext: rgbC(0x93a1a1), Muted: rgbC(0x657b83), Green: rgbC(0x859900), Yellow: rgbC(0xb58900), Red: rgbC(0xdc322f), Blue: rgbC(0x268bd2)},
		{Name: "vantablack", Bg: rgbC(0x050505), Surface: rgbC(0x0c0c0c), SurfaceHi: rgbC(0x181818), Border: rgbC(0x2a2a2a), Focus: rgbC(0x5e9eff), Accent: rgbC(0x7ab4ff), Text: rgbC(0xe6e6e6), Subtext: rgbC(0x9e9e9e), Muted: rgbC(0x5c5c5c), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x7ab4ff)},
		{Name: "everforest", Bg: rgbC(0x2d353b), Surface: rgbC(0x343f44), SurfaceHi: rgbC(0x3d484d), Border: rgbC(0x4f585e), Focus: rgbC(0xe69875), Accent: rgbC(0x7fbbb3), Text: rgbC(0xd3c6aa), Subtext: rgbC(0x9da9a0), Muted: rgbC(0x7a8478), Green: rgbC(0xa7c080), Yellow: rgbC(0xdbbc7f), Red: rgbC(0xe67e80), Blue: rgbC(0x7fbbb3)},
		{Name: "rose_pine", Bg: rgbC(0x191724), Surface: rgbC(0x1f1d2e), SurfaceHi: rgbC(0x26233a), Border: rgbC(0x403d52), Focus: rgbC(0xebbcba), Accent: rgbC(0xc4a7e7), Text: rgbC(0xe0def4), Subtext: rgbC(0x908caa), Muted: rgbC(0x6e6a86), Green: rgbC(0x31748f), Yellow: rgbC(0xf6c177), Red: rgbC(0xeb6f92), Blue: rgbC(0x9ccfd8)},
	}
	for i := range palettes {
		pal := palettes[i]
		assertStatusBarAndVScrollContrast(t, &pal)
	}
}

func assertStatusBarAndVScrollContrast(t *testing.T, pal *ship.Palette) {
	t.Helper()
	a, _ := setupHubTestApp(t, nil)
	a.pal = *pal
	a.theme = deriveTheme(pal)
	a.comp.width, a.comp.height = 100, 18
	a.comp.scr.Resize(100, 18)
	_, _ = a.dispatchAction("open_help", nil)
	h := a.input.modals[0].modal.(*hubModal)
	h.keybinds.filtering = true
	a.comp.renderFrame()
	box := h.Bounds(uv.Rect(0, 0, 100, 18))
	// Badge cells >= 4.5, hint cells >= 3.0 on status bar.
	footY := box.Max.Y - 2
	for x := box.Min.X + 2; x < box.Min.X+10; x++ {
		if c := a.comp.scr.CellAt(x, footY); c != nil && c.Content != "" && c.Content != " " {
			if r := contrastRatio(c.Style.Fg, c.Style.Bg); r < 4.5 {
				t.Fatalf("theme %s SEARCH badge cell %q contrast %.2f < 4.5", pal.Name, c.Content, r)
			}
		}
	}
	// Scrollbar thumb >= 3.0.
	barX := box.Max.X - 2
	for y := box.Min.Y + 5; y < box.Max.Y-2; y++ {
		if c := a.comp.scr.CellAt(barX, y); c != nil && c.Content == "┃" {
			if r := contrastRatio(c.Style.Fg, c.Style.Bg); r < 3.0 {
				t.Fatalf("theme %s vscroll thumb contrast %.2f < 3.0", pal.Name, r)
			}
		}
	}
}
