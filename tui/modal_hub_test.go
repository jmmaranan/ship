package tui

import (
	"errors"
	"image/color"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func setupHubTestApp(t *testing.T, saveFn func(ship.Config) error) (*App, *ship.Config) {
	t.Helper()
	var saved ship.Config
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	a.comp.width, a.comp.height = 120, 32
	a.comp.scr.Resize(120, 32)
	a.cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+v", Action: "split_right"},
		{Key: "prefix+c", Action: "new_tab"},
		{Key: "prefix+?", Action: "open_help"},
		{Key: "prefix+,", Action: "open_settings"},
		{Key: "prefix+ctrl+p", Action: "command_palette"},
	}
	a.input.keymap = compileKeymap(a.cfg.PrefixKey, a.cfg.Keybinds)
	a.opts.ValidActions = func() []string {
		return []string{"command_palette", "new_tab", "open_help", "open_settings", "split_right", "toggle_zoom"}
	}
	a.opts.DefaultKeybinds = func() []ship.Keybind {
		return []ship.Keybind{
			{Key: "prefix+v", Action: "split_right"},
			{Key: "prefix+c", Action: "new_tab"},
			{Key: "prefix+z", Action: "toggle_zoom"},
		}
	}
	a.opts.NormalizeKey = func(spec string) (string, bool, error) {
		return spec, strings.HasPrefix(spec, "prefix+"), nil
	}
	a.opts.ThemeNames = func() []string { return []string{"catppuccin", "dracula", "nord"} }
	a.opts.ResolveTheme = func(name string) (ship.Palette, error) {
		switch name {
		case "dracula":
			return ship.Palette{
				Name: "dracula", Bg: color.RGBA{0x28, 0x2a, 0x36, 0xff},
				Surface: color.RGBA{0x34, 0x37, 0x46, 0xff}, SurfaceHi: color.RGBA{0x44, 0x47, 0x5a, 0xff},
				Border: color.RGBA{0x4f, 0x52, 0x66, 0xff}, Focus: color.RGBA{0xff, 0xb8, 0x6c, 0xff},
				Accent: color.RGBA{0xbd, 0x93, 0xf9, 0xff}, Text: color.RGBA{0xf8, 0xf8, 0xf2, 0xff},
				Subtext: color.RGBA{0xd6, 0xd8, 0xe3, 0xff}, Muted: color.RGBA{0x62, 0x72, 0xa4, 0xff},
				Green: color.RGBA{0x50, 0xfa, 0x7b, 0xff}, Yellow: color.RGBA{0xf1, 0xfa, 0x8c, 0xff},
				Red: color.RGBA{0xff, 0x55, 0x55, 0xff}, Blue: color.RGBA{0x8b, 0xe9, 0xfd, 0xff},
			}, nil
		case "nord":
			return ship.Palette{
				Name: "nord", Bg: color.RGBA{0x2e, 0x34, 0x40, 0xff},
				Surface: color.RGBA{0x3b, 0x42, 0x52, 0xff}, SurfaceHi: color.RGBA{0x43, 0x4c, 0x5e, 0xff},
				Border: color.RGBA{0x4c, 0x56, 0x6a, 0xff}, Focus: color.RGBA{0xd0, 0x87, 0x70, 0xff},
				Accent: color.RGBA{0x88, 0xc0, 0xd0, 0xff}, Text: color.RGBA{0xec, 0xef, 0xf4, 0xff},
				Subtext: color.RGBA{0xd8, 0xde, 0xe9, 0xff}, Muted: color.RGBA{0x61, 0x6e, 0x88, 0xff},
				Green: color.RGBA{0xa3, 0xbe, 0x8c, 0xff}, Yellow: color.RGBA{0xeb, 0xcb, 0x8b, 0xff},
				Red: color.RGBA{0xbf, 0x61, 0x6a, 0xff}, Blue: color.RGBA{0x81, 0xa1, 0xc1, 0xff},
			}, nil
		default:
			return ship.Palette{
				Name: "catppuccin", Bg: color.RGBA{0x1e, 0x1e, 0x2e, 0xff},
				Surface: color.RGBA{0x18, 0x18, 0x25, 0xff}, SurfaceHi: color.RGBA{0x31, 0x32, 0x44, 0xff},
				Border: color.RGBA{0x45, 0x47, 0x5a, 0xff}, Focus: color.RGBA{0xfa, 0xb3, 0x87, 0xff},
				Accent: color.RGBA{0x89, 0xb4, 0xfa, 0xff}, Text: color.RGBA{0xcd, 0xd6, 0xf4, 0xff},
				Subtext: color.RGBA{0xba, 0xc2, 0xde, 0xff}, Muted: color.RGBA{0x6c, 0x70, 0x86, 0xff},
				Green: color.RGBA{0xa6, 0xe3, 0xa1, 0xff}, Yellow: color.RGBA{0xf9, 0xe2, 0xaf, 0xff},
				Red: color.RGBA{0xf3, 0x8b, 0xa8, 0xff}, Blue: color.RGBA{0x89, 0xb4, 0xfa, 0xff},
			}, nil
		}
	}
	a.opts.OnSaveConfig = func(nc ship.Config) error {
		if saveFn != nil {
			if err := saveFn(nc); err != nil {
				return err
			}
		}
		saved = nc
		return nil
	}
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/repo", Labels: map[string]string{ship.LabelTitle: "AlphaAgent"}},
		{Address: "t2", State: "live", Cwd: "/web"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "backend", "/repo", "tb1", "api", "t1")
	a.session.CreateSpaceWithIDs("", "sp2", "frontend", "/web", "tb2", "ui", "t2")
	a.comp.renderFrame()
	return a, &saved
}

func TestHubModalTabsToggleResponsiveAndBackdrop(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)

	// Open Search tab via command_palette.
	if _, err := a.dispatchAction("command_palette", nil); err != nil {
		t.Fatal(err)
	}
	if len(a.input.modals) != 1 {
		t.Fatalf("modals len = %d, want 1", len(a.input.modals))
	}
	hub := a.input.modals[0].modal.(*hubModal)
	if hub.tab != hubTabSearch {
		t.Fatalf("tab = %d, want search", hub.tab)
	}

	// Re-invoke open_help -> switches tab on SAME hub (no duplicate modal).
	_, _ = a.dispatchAction("open_help", nil)
	if len(a.input.modals) != 1 || hub.tab != hubTabKeybinds {
		t.Fatalf("expected single hub switched to keybinds, len=%d tab=%d", len(a.input.modals), hub.tab)
	}
	// Re-invoke open_settings -> switches tab on SAME hub.
	_, _ = a.dispatchAction("open_settings", nil)
	if len(a.input.modals) != 1 || hub.tab != hubTabSettings {
		t.Fatalf("expected single hub switched to settings, len=%d tab=%d", len(a.input.modals), hub.tab)
	}
	// Tab / Shift+Tab / Alt+1..3 cycle cleanly.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyTab})
	if hub.tab != hubTabSearch {
		t.Fatalf("Tab from settings got %d, want search", hub.tab)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '2', Mod: uv.ModAlt})
	if hub.tab != hubTabKeybinds {
		t.Fatalf("Alt+2 got %d, want keybinds", hub.tab)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyTab, Mod: uv.ModShift})
	if hub.tab != hubTabSearch {
		t.Fatalf("Shift+Tab from keybinds got %d, want search", hub.tab)
	}

	// Desktop bounds centered; click inside keeps open; click outside dismisses.
	assertHubDesktopBoundsAndClicks(t, a, hub)
	// Mobile bounds cover full screen.
	assertHubMobileAndToggleClose(t, a)
}

func assertHubDesktopBoundsAndClicks(t *testing.T, a *App, hub *hubModal) {
	t.Helper()
	a.comp.renderFrame()
	full := uv.Rect(0, 0, 120, 32)
	box := hub.Bounds(full)
	if box == full || box.Min.X <= 0 || box.Min.Y <= 0 {
		t.Fatalf("expected centered desktop bounds, got %v", box)
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 2, Y: box.Min.Y + 2, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 {
		t.Fatal("click inside modal dismissed it")
	}
	// Click header tab pill [ Settings ].
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 25, Y: box.Min.Y + 1, Button: uv.MouseLeft})
	if hub.tab != hubTabSettings {
		t.Fatalf("clicking Settings header pill gave tab=%d", hub.tab)
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: 0, Y: 0, Button: uv.MouseLeft})
	if len(a.input.modals) != 0 {
		t.Fatal("backdrop click outside bounds did not dismiss modal")
	}
}

func assertHubMobileAndToggleClose(t *testing.T, a *App) {
	t.Helper()
	a.comp.handleWindowResize(60, 24)
	_, _ = a.dispatchAction("open_settings", nil)
	mobFull := uv.Rect(0, 0, 60, 24)
	wantMob := uv.Rect(0, 0, 60, 21)
	if got := a.input.modals[0].modal.(*hubModal).Bounds(mobFull); got != wantMob {
		t.Fatalf("mobile bounds = %v, want %v (leaving 3 rows for top spacer + mobile menu bar + bottom spacer)", got, wantMob)
	}
	// Toggling same tab closes hub.
	_, _ = a.dispatchAction("open_settings", nil)
	if len(a.input.modals) != 0 {
		t.Fatal("re-invoking active hub tab did not toggle it closed")
	}
}

func TestHubSearchFuzzyAndEscLayersAndSanitize(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	_, _ = a.dispatchAction("command_palette", nil)
	hub := a.input.modals[0].modal.(*hubModal)

	// Sanitize pasted control chars and enforce 128-rune cap.
	a.input.handlePaste(uv.PasteEvent{Content: "front\n\x00\x1bend"})
	if hub.search.input.text != "frontend" {
		t.Fatalf("sanitized query = %q, want %q", hub.search.input.text, "frontend")
	}
	if len(hub.search.items) < 2 || hub.search.items[0].kind != searchKindHeader || hub.search.items[1].spaceID != "sp2" {
		t.Fatalf("expected SESSIONS header + frontend space first, got %+v", hub.search.items)
	}
	// 1st Esc clears query, keeps modal open.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if len(a.input.modals) != 1 || hub.search.input.text != "" {
		t.Fatalf("1st Esc should clear query only: modals=%d q=%q", len(a.input.modals), hub.search.input.text)
	}
	// Paste > 128 runes capped.
	a.input.handlePaste(uv.PasteEvent{Content: strings.Repeat("x", 200)})
	if got := len([]rune(hub.search.input.text)); got != maxModalQueryRunes {
		t.Fatalf("query rune cap = %d, want %d", got, maxModalQueryRunes)
	}
	// Clear & jump to frontend space.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	typeKeys(a, "frontend")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(a.input.modals) != 0 {
		t.Fatal("Enter on search item should close hub")
	}
	if _, spID, _, _ := a.session.ActiveCursor(); spID != "sp2" {
		t.Fatalf("active space = %q, want sp2", spID)
	}
	// 2nd Esc closes empty search.
	_, _ = a.dispatchAction("command_palette", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if len(a.input.modals) != 0 {
		t.Fatal("Esc on empty query should close hub")
	}
}

func TestHubKeybindsCaptureConflictResetAndRollback(t *testing.T) {
	failSave := false
	a, saved := setupHubTestApp(t, func(_ ship.Config) error {
		if failSave {
			return errors.New("disk full")
		}
		return nil
	})
	_, _ = a.dispatchAction("open_help", nil)
	hub := a.input.modals[0].modal.(*hubModal)

	// Filter to toggle_zoom.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "toggle_zoom")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(hub.keybinds.rows) != 1 || hub.keybinds.rows[0].action != "toggle_zoom" {
		t.Fatalf("filtered rows = %+v, want toggle_zoom", hub.keybinds.rows)
	}

	// Capture chord colliding with split_right (prefix+v) -> conflict banner + backdrop suppressed!
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: 0, Y: 0, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || !hub.keybinds.capturing {
		t.Fatal("backdrop click during key capture must not dismiss modal")
	}
	// Send 'v' with NumLock (lock bit must be masked).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'v', Mod: uv.ModNumLock, Text: "v"})
	if hub.keybinds.pendingConflict != "split_right" {
		t.Fatalf("pendingConflict = %q, want split_right", hub.keybinds.pendingConflict)
	}
	// Confirm conflict replacement with Enter.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if firstKeybindForAction(a.cfg.Keybinds, "toggle_zoom") != "prefix+v" {
		t.Fatalf("toggle_zoom chord = %q, want prefix+v", firstKeybindForAction(a.cfg.Keybinds, "toggle_zoom"))
	}
	if firstKeybindForAction(saved.Keybinds, "split_right") != "" {
		t.Fatal("expected split_right unbound after conflict replace")
	}

	// Failed save rolls back unbind.
	failSave = true
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyDelete})
	if firstKeybindForAction(a.cfg.Keybinds, "toggle_zoom") != "prefix+v" {
		t.Fatal("failed save should roll back unbind")
	}
	if !a.toast.isError {
		t.Fatal("expected error toast on failed save")
	}

	// Reset selected & 2-press Shift+R reset all confirmation.
	failSave = false
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Text: "r"})
	if firstKeybindForAction(a.cfg.Keybinds, "toggle_zoom") != "prefix+z" {
		t.Fatalf("reset toggle_zoom = %q, want prefix+z", firstKeybindForAction(a.cfg.Keybinds, "toggle_zoom"))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Mod: uv.ModShift, ShiftedCode: 'R', Text: "R"})
	if firstKeybindForAction(a.cfg.Keybinds, "split_right") != "" {
		t.Fatal("1st Shift+R should only arm confirmation, not reset immediately")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Mod: uv.ModShift, ShiftedCode: 'R', Text: "R"})
	if firstKeybindForAction(a.cfg.Keybinds, "split_right") != "prefix+v" {
		t.Fatal("2nd Shift+R did not restore split_right")
	}
}

func TestHubSettingsLivePreviewPrefixAndRollback(t *testing.T) {
	failSave := false
	a, saved := setupHubTestApp(t, func(_ ship.Config) error {
		if failSave {
			return errors.New("read-only")
		}
		return nil
	})
	a.cfg.Theme = "catppuccin"
	a.pal, _ = a.opts.ResolveTheme("catppuccin")
	a.theme = deriveTheme(&a.pal)

	_, _ = a.dispatchAction("open_settings", nil)
	hub := a.input.modals[0].modal.(*hubModal)

	// Cycle Theme right -> dracula (live palette preview + saved).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyRight})
	if a.cfg.Theme != "dracula" || a.pal.Name != "dracula" || saved.Theme != "dracula" {
		t.Fatalf("theme preview/save failed: cfg=%q pal=%q saved=%q", a.cfg.Theme, a.pal.Name, saved.Theme)
	}

	// Save failure rolls back BOTH cfg and palette!
	failSave = true
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyRight})
	if a.cfg.Theme != "dracula" || a.pal.Name != "dracula" {
		t.Fatalf("rollback failed: cfg=%q pal=%q", a.cfg.Theme, a.pal.Name)
	}
	failSave = false

	// SidebarWidth clamped at 18..60.
	hub.settings.cursor = int(setSidebarWidth)
	a.cfg.SidebarWidth = 20
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyLeft})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyLeft})
	if a.cfg.SidebarWidth != 18 {
		t.Fatalf("SidebarWidth lower clamp = %d, want 18", a.cfg.SidebarWidth)
	}

	// PrefixKey live capture -> ctrl+a.
	hub.settings.cursor = int(setPrefixKey)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Mod: uv.ModCtrl})
	if a.cfg.PrefixKey != "ctrl+a" || saved.PrefixKey != "ctrl+a" {
		t.Fatalf("PrefixKey = %q (saved=%q), want ctrl+a", a.cfg.PrefixKey, saved.PrefixKey)
	}

	// Contrast invariants across mock themes.
	for _, name := range a.opts.ThemeNames() {
		pal, _ := a.opts.ResolveTheme(name)
		th := deriveTheme(&pal)
		mp := modalTextStyles(&pal, &th)
		if r := contrastRatio(mp.primaryFg, mp.boxBg); r < 4.5 {
			t.Fatalf("theme %s primaryFg/boxBg = %.2f < 4.5", name, r)
		}
		if r := contrastRatio(mp.mutedFg, mp.boxBg); r < 3.0 {
			t.Fatalf("theme %s mutedFg/boxBg = %.2f < 3.0", name, r)
		}
		if r := contrastRatio(mp.activeFg, mp.activeBg); r < 4.5 {
			t.Fatalf("theme %s activeFg/activeBg = %.2f < 4.5", name, r)
		}
	}
}
