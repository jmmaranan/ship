package tui

import (
	"maps"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestHubKeybindsMultiChordArgsAndShiftedConflict(t *testing.T) {
	a, saved := setupHubTestApp(t, nil)
	a.cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+h", Action: "focus_left"},
		{Key: "prefix+left", Action: "focus_left"},
		{Key: "prefix+1", Action: "select_tab", Args: map[string]string{"index": "1"}},
		{Key: "prefix+2", Action: "select_tab", Args: map[string]string{"index": "2"}},
		{Key: "prefix+?", Action: "open_help"},
	}
	a.opts.ValidActions = func() []string { return []string{"focus_left", "open_help", "select_tab"} }
	defs := append([]ship.Keybind(nil), a.cfg.Keybinds...)
	a.opts.DefaultKeybinds = func() []ship.Keybind { return append([]ship.Keybind(nil), defs...) }
	a.input.keymap = compileKeymap(a.cfg.PrefixKey, a.cfg.Keybinds)

	_, _ = a.dispatchAction("open_help", nil)
	hub := a.input.modals[0].modal.(*hubModal)

	// B2: unbinding one focus_left chord preserves sibling chord.
	if len(hub.keybinds.rows) < 5 {
		t.Fatalf("expected individual rows per chord/arg, got %d", len(hub.keybinds.rows))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'x', Text: "x"})
	if firstKeybindForAction(a.cfg.Keybinds, "focus_left") != "prefix+left" {
		t.Fatalf("sibling focus_left chord wiped: %+v", a.cfg.Keybinds)
	}
	// Tombstone written for prefix+h in OnSaveConfig payload.
	foundTomb := false
	for _, b := range saved.Keybinds {
		if b.Key == "prefix+h" && b.Action == "none" {
			foundTomb = true
		}
	}
	if !foundTomb {
		t.Fatalf("expected 'none' tombstone for prefix+h in saved keybinds: %+v", saved.Keybinds)
	}

	assertSelectTabRebindAndShiftedConflict(t, a, hub)
}

func assertSelectTabRebindAndShiftedConflict(t *testing.T, a *App, hub *hubModal) {
	t.Helper()
	// B2: rebinding select_tab (index=1) preserves Args{"index":"1"} and sibling index=2.
	selIdx := -1
	for i, r := range hub.keybinds.rows {
		if r.action == "select_tab" && r.args["index"] == "1" {
			selIdx = i
			break
		}
	}
	if selIdx < 0 {
		t.Fatalf("missing select_tab index=1 row: %+v", hub.keybinds.rows)
	}
	hub.keybinds.cursor = selIdx
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	// Header [Esc] button click during capture must NOT dismiss hub.
	a.comp.renderFrame()
	box := hub.Bounds(uv.Rect(0, 0, 120, 32))
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Max.X - 4, Y: box.Min.Y + 1, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || !hub.keybinds.capturing {
		t.Fatal("header Esc click during capture dismissed modal")
	}

	// B8: Kitty CSI-u Shift+/ (ShiftedCode '?') detects conflict with prefix+? (open_help).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Mod: uv.ModShift, ShiftedCode: '?', Text: "?"})
	if hub.keybinds.pendingConflict != "open_help" {
		t.Fatalf("Shift+/ conflict = %q, want open_help (chord=%q)", hub.keybinds.pendingConflict, hub.keybinds.pendingChord)
	}
	// Esc cancels capture cleanly.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if hub.keybinds.capturing {
		t.Fatal("Esc did not cancel key capture")
	}

	// Rebind select_tab index=1 to prefix+f2 and verify Args intact + Alt+P toggles prefix.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'p', Mod: uv.ModAlt})
	if hub.keybinds.capturePrefix {
		t.Fatal("Alt+P did not toggle capturePrefix off")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'p', Mod: uv.ModAlt})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyF2})
	foundIdx1 := false
	for _, b := range a.cfg.Keybinds {
		if b.Key == "prefix+f2" && b.Action == "select_tab" && maps.Equal(b.Args, map[string]string{"index": "1"}) {
			foundIdx1 = true
		}
	}
	if !foundIdx1 {
		t.Fatalf("select_tab index=1 rebind lost Args: %+v", a.cfg.Keybinds)
	}
}

func TestHubSettingsPrefixSafetyScrollbackAndReloadSuppression(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.cfg.Theme = "gruvbox-light"
	a.opts.ThemeNames = func() []string { return []string{"catppuccin", "gruvbox_light", "nord"} }
	_, _ = a.dispatchAction("open_settings", nil)
	hub := a.input.modals[0].modal.(*hubModal)

	// Normalized theme alias cycling: gruvbox-light -> nord.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyRight})
	if a.cfg.Theme != "nord" {
		t.Fatalf("gruvbox-light cycle right = %q, want nord", a.cfg.Theme)
	}

	// Custom ScrollbackLines = 1500 steps cleanly to 2000 (+1) then 1000 (-1).
	hub.settings.cursor = int(setScrollbackLines)
	a.cfg.ScrollbackLines = 1500
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyRight})
	if a.cfg.ScrollbackLines != 2000 {
		t.Fatalf("1500 + step = %d, want 2000", a.cfg.ScrollbackLines)
	}
	a.cfg.ScrollbackLines = 1500
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyLeft})
	if a.cfg.ScrollbackLines != 1000 {
		t.Fatalf("1500 - step = %d, want 1000", a.cfg.ScrollbackLines)
	}

	// B10: PrefixKey rejects bare 'a', Enter, Space; accepts F2.
	hub.settings.cursor = int(setPrefixKey)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	for _, bad := range []uv.KeyPressEvent{
		{Code: 'a', Text: "a"},
		{Code: uv.KeyEnter},
		{Code: uv.KeySpace, Text: " "},
	} {
		a.input.handleKeyPress(bad)
		if !hub.settings.capturingPrefix || !a.toast.isError {
			t.Fatalf("expected unsafe prefix key %+v rejected", bad)
		}
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyF2})
	if hub.settings.capturingPrefix || a.cfg.PrefixKey != "f2" {
		t.Fatalf("F2 prefix capture failed: cap=%v key=%q", hub.settings.capturingPrefix, a.cfg.PrefixKey)
	}

	// ReloadConfig right after modal save does not clobber toast with "Config reloaded".
	a.showToastNow("Bound f2", false)
	a.input.lastSaveAt = time.Now()
	a.ReloadConfig(a.cfg, a.pal)
	a.loop.drainPosts()
	if strings.Contains(a.toast.text, "Config reloaded") {
		t.Fatalf("redundant Config reloaded clobbered toast: %q", a.toast.text)
	}

	assertSearchAndLineInputR2(t, hub)
}

func assertSearchAndLineInputR2(t *testing.T, hub *hubModal) {
	t.Helper()
	// Search omits unusable/unimplemented actions.
	hub.switchTab(hubTabSearch)
	for i := range hub.search.items {
		it := &hub.search.items[i]
		if it.action == "toggle_board" || it.action == "focus_terminal" || it.action == "toast" || it.action == "select_tab" {
			t.Fatalf("search leaked non-searchable action %q", it.action)
		}
	}

	// Grapheme-safe Backspace & KpEnter in modalLineInput.
	inp := modalLineInput{maxRunes: 20}
	inp.set("ae\u0301")
	changed, _, _ := inp.handleKey(uv.Key{Code: uv.KeyBackspace})
	if !changed || inp.text != "a" {
		t.Fatalf("grapheme Backspace gave %q (changed=%v), want 'a'", inp.text, changed)
	}
	if _, isEnter, _ := inp.handleKey(uv.Key{Code: uv.KeyKpEnter}); !isEnter {
		t.Fatal("KeyKpEnter did not register as Enter")
	}
}
