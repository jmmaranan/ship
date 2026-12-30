package toml_test

import (
	"context"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/toml"
)

func TestLoadMissingReturnsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "config.toml")
	cfg, err := toml.Load(path)
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if cfg.PrefixKey != "ctrl+b" {
		t.Fatalf("PrefixKey = %q, want ctrl+b", cfg.PrefixKey)
	}
	if cfg.SidebarWidth != 28 {
		t.Fatalf("SidebarWidth = %d, want 28", cfg.SidebarWidth)
	}
	if len(cfg.Keybinds) != len(toml.DefaultKeybinds()) {
		t.Fatalf("len(Keybinds) = %d, want %d", len(cfg.Keybinds), len(toml.DefaultKeybinds()))
	}
}

func TestSaveAndLoadRoundTripAndPerms(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfgdir")
	path := filepath.Join(dir, "config.toml")

	cfg := ship.DefaultConfig()
	cfg.PrefixKey = "ctrl+a"
	cfg.Theme = "tokyo_night"
	cfg.SidebarWidth = 34
	cfg.ScrollbackLines = 25000
	cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+v", Action: "split_right"},
		{Key: "prefix+1", Action: "select_tab", Args: map[string]string{"index": "1"}},
	}

	if err := toml.Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	dInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if got := dInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("dir perm = %o, want 0700", got)
	}
	fInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat file: %v", err)
	}
	if got := fInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("file perm = %o, want 0600", got)
	}

	loaded, err := toml.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.PrefixKey != "ctrl+a" || loaded.Theme != "tokyo_night" || loaded.SidebarWidth != 34 || loaded.ScrollbackLines != 25000 {
		t.Fatalf("unexpected loaded config: %+v", loaded)
	}
}

func TestDecodeValidationAndUnknownKeys(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"syntax error", "prefix_key = [\n"},
		{"unknown key", "bogus_flag = true\n"},
		{"prefix in prefix_key", "prefix_key = \"prefix+b\"\n"},
		{"unknown theme", "theme = \"does_not_exist\"\n"},
		{"invalid key chord", "[[keybinds]]\nkey = \"prefix+shift+shift+r\"\naction = \"reload_config\"\n"},
		{"invalid action", "[[keybinds]]\nkey = \"prefix+v\"\naction = \"launch_missiles\"\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := toml.Decode([]byte(tc.src))
			if !ship.IsErrorKind(err, ship.ErrInvalid) {
				t.Fatalf("Decode(%q) err = %v, want ErrInvalid", tc.name, err)
			}
		})
	}
}

func TestDecodeClampsAndMergesKeybinds(t *testing.T) {
	src := `
sidebar_width = 999
scrollback_lines = 5
[[keybinds]]
key = "prefix+R"
action = "detach"
[[keybinds]]
key = "prefix+q"
action = "none"
[[keybinds]]
key = "prefix+f1"
action = "toggle_zoom"
`
	cfg, err := toml.Decode([]byte(src))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if cfg.SidebarWidth != 60 {
		t.Fatalf("SidebarWidth = %d, want clamped 60", cfg.SidebarWidth)
	}
	if cfg.ScrollbackLines != 100 {
		t.Fatalf("ScrollbackLines = %d, want clamped 100", cfg.ScrollbackLines)
	}
	foundR := false
	foundQ := false
	foundF1 := false
	for _, kb := range cfg.Keybinds {
		switch kb.Key {
		case "prefix+shift+r":
			foundR = true
			if kb.Action != "detach" {
				t.Fatalf("prefix+shift+r action = %q, want detach", kb.Action)
			}
		case "prefix+q":
			foundQ = true
		case "prefix+f1":
			foundF1 = true
			if kb.Action != "toggle_zoom" {
				t.Fatalf("prefix+f1 action = %q, want toggle_zoom", kb.Action)
			}
		}
	}
	if !foundR || foundQ || !foundF1 {
		t.Fatalf("keybind merge mismatch: foundR=%v foundQ=%v foundF1=%v", foundR, foundQ, foundF1)
	}
}

func TestNormalizeKeySpec(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		prefix bool
	}{
		{"prefix+R", "prefix+shift+r", true},
		{"PREFIX+shift+r", "prefix+shift+r", true},
		{"alt+ctrl+escape", "ctrl+alt+esc", false},
		{"prefix+PageUp", "prefix+pgup", true},
		{"prefix+minus", "prefix+-", true},
		{"prefix+plus", "prefix++", true},
		{"prefix++", "prefix++", true},
		{"prefix+?", "prefix+?", true},
		{"prefix+{", "prefix+{", true},
		{"BackTab", "shift+tab", false},
	}
	for _, tc := range cases {
		got, pfx, err := toml.NormalizeKeySpec(tc.in)
		if err != nil {
			t.Fatalf("NormalizeKeySpec(%q): %v", tc.in, err)
		}
		if got != tc.want || pfx != tc.prefix {
			t.Fatalf("NormalizeKeySpec(%q) = (%q, %v), want (%q, %v)", tc.in, got, pfx, tc.want, tc.prefix)
		}
	}
	bad := []string{"", "ctrl+ctrl+a", "foo+a", "a+prefix+b", "prefix+nonexistent", "prefix+"}
	for _, in := range bad {
		if _, _, err := toml.NormalizeKeySpec(in); !ship.IsErrorKind(err, ship.ErrInvalid) {
			t.Fatalf("NormalizeKeySpec(%q) err = %v, want ErrInvalid", in, err)
		}
	}
}

func TestBuiltinThemesCompleteAndContrast(t *testing.T) {
	themes := toml.BuiltinThemes()
	if !slices.Contains(themes, "catppuccin") || !slices.Contains(themes, "omarchy") {
		t.Fatalf("unexpected BuiltinThemes: %v", themes)
	}
	for _, name := range themes {
		pal, err := toml.ResolvePalette(name)
		if err != nil {
			t.Fatalf("ResolvePalette(%q): %v", name, err)
		}
		colors := []color.Color{
			pal.Bg, pal.Surface, pal.SurfaceHi, pal.Border, pal.Focus,
			pal.Accent, pal.AccentFg, pal.Text, pal.Subtext, pal.Muted,
			pal.Green, pal.Yellow, pal.Red, pal.Blue,
		}
		for i, c := range colors {
			if c == nil {
				t.Fatalf("theme %q color index %d is nil", name, i)
			}
			_, _, _, a := c.RGBA()
			if a != 0xffff {
				t.Fatalf("theme %q color index %d is not opaque (a=%#x)", name, i, a)
			}
		}
	}
}

func TestLoadOmarchyPaletteModernAndLegacy(t *testing.T) {
	dir := t.TempDir()
	modernPath := filepath.Join(dir, "modern.toml")
	modern := `
mode = "light"
background = "#fafafa"
dark_background = "#f0f0f0"
lighter_background = "#e0e0e0"
foreground = "#222222"
muted = "#777777"
accent = "#ff5500"
orange = "#ff5500"
magenta = "#aa00ff"
green = "#00aa00"
yellow = "#ccaa00"
red = "#cc0000"
blue = "#0055cc"
`
	if err := os.WriteFile(modernPath, []byte(modern), 0o600); err != nil {
		t.Fatal(err)
	}
	pal, ok := toml.LoadOmarchyPaletteFrom(modernPath, "solar")
	if !ok {
		t.Fatal("LoadOmarchyPaletteFrom modern returned ok=false")
	}
	if pal.Name != "omarchy:solar" {
		t.Fatalf("Name = %q, want omarchy:solar", pal.Name)
	}
	ar, ag, ab, _ := pal.Accent.RGBA()
	fr, fg, fb, _ := pal.Focus.RGBA()
	if ar == fr && ag == fg && ab == fb {
		t.Fatalf("expected distinct Focus color when orange == accent")
	}

	legacyPath := filepath.Join(dir, "legacy.toml")
	legacy := `
color0 = "#101018"
color1 = "#e04040"
color2 = "#40e040"
color3 = "#e0e040"
color4 = "#4040e0"
color5 = "#e040e0"
color7 = "#d0d0d0"
color8 = "#505060"
`
	if err := os.WriteFile(legacyPath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	lpal, ok := toml.LoadOmarchyPaletteFrom(legacyPath, "")
	if !ok {
		t.Fatal("LoadOmarchyPaletteFrom legacy returned ok=false")
	}
	if lpal.Name != "omarchy" {
		t.Fatalf("Name = %q, want omarchy", lpal.Name)
	}
}

func setupFakeOmarchy(t *testing.T) (base, curDir, link, themeB string) {
	t.Helper()
	base = t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	themeA := filepath.Join(base, "themeA")
	themeB = filepath.Join(base, "themeB")
	for _, d := range []string{themeA, themeB} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(themeA, "colors.toml"), []byte("accent = \"#112233\"\nbackground = \"#000000\"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(themeA, "theme.name"), []byte("alpha\n"), 0o600)
	_ = os.WriteFile(filepath.Join(themeA, "theme.generation"), []byte("1\n"), 0o600)
	_ = os.WriteFile(filepath.Join(themeB, "colors.toml"), []byte("accent = \"#445566\"\nbackground = \"#111111\"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(themeB, "theme.name"), []byte("beta\n"), 0o600)
	_ = os.WriteFile(filepath.Join(themeB, "theme.generation"), []byte("2\n"), 0o600)
	curDir = filepath.Join(base, "state", "omarchy", "current")
	if err := os.MkdirAll(curDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link = filepath.Join(curDir, "theme")
	if err := os.Symlink(themeA, link); err != nil {
		t.Fatal(err)
	}
	return base, curDir, link, themeB
}

func TestWatchSymlinkSwapAndSingleShotError(t *testing.T) {
	base, curDir, link, themeB := setupFakeOmarchy(t)

	cfgPath := filepath.Join(base, "config", "ship", "config.toml")
	cfg := ship.DefaultConfig()
	cfg.Theme = "auto"
	if err := toml.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	type event struct {
		pal ship.Palette
		err error
	}
	var mu sync.Mutex
	var events []event
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = toml.Watch(ctx, toml.WatchOptions{
			ConfigPath: cfgPath,
			Interval:   25 * time.Millisecond,
			OnChange: func(_ ship.Config, pal ship.Palette, err error) {
				mu.Lock()
				events = append(events, event{pal: pal, err: err})
				mu.Unlock()
			},
		})
	}()

	// Let Watch capture the initial themeA signature before swapping.
	time.Sleep(60 * time.Millisecond)

	// Atomic symlink swap -> omarchy:beta.
	tmpLink := filepath.Join(curDir, "theme.tmp")
	if err := os.Symlink(themeB, tmpLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpLink, link); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, &mu, func() bool {
		return len(events) >= 1 && events[0].err == nil && strings.Contains(events[0].pal.Name, "beta")
	})

	// Write malformed config and ensure error is emitted only once.
	if err := os.WriteFile(cfgPath, []byte("not_a_valid_key = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, &mu, func() bool {
		return len(events) >= 2 && ship.IsErrorKind(events[1].err, ship.ErrInvalid)
	})
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	errCount := 0
	for _, ev := range events {
		if ev.err != nil {
			errCount++
		}
	}
	mu.Unlock()
	if errCount != 1 {
		t.Fatalf("expected single-shot error callback, got %d", errCount)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Watch did not stop on context cancel")
	}
}

func waitForEvent(t *testing.T, mu *sync.Mutex, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := pred()
		mu.Unlock()
		if ok {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timed out waiting for watch event")
}

func TestVisualConfigFieldsDefaultsAndRoundTrip(t *testing.T) {
	cfg, err := toml.Decode([]byte(""))
	if err != nil {
		t.Fatalf("Decode empty: %v", err)
	}
	if cfg.IconStyle != "unicode" || cfg.PillStyle != "tonal" || !cfg.StatusBar {
		t.Fatalf("unexpected visual defaults: icon_style=%q pill_style=%q status_bar=%v", cfg.IconStyle, cfg.PillStyle, cfg.StatusBar)
	}

	in := "icon_style = \"  NERD \"\npill_style = \"Plain\"\nstatus_bar = false\n"
	dec, err := toml.Decode([]byte(in))
	if err != nil {
		t.Fatalf("Decode visual fields: %v", err)
	}
	if dec.IconStyle != "nerd" || dec.PillStyle != "plain" || dec.StatusBar {
		t.Fatalf("unexpected normalized visual config: %+v", dec)
	}
	enc, err := toml.Encode(dec)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	dec2, err := toml.Decode(enc)
	if err != nil {
		t.Fatalf("Decode round-trip: %v", err)
	}
	if dec2.IconStyle != "nerd" || dec2.PillStyle != "plain" || dec2.StatusBar {
		t.Fatalf("round-trip mismatch: %+v", dec2)
	}
}

func TestVisualConfigFieldsRejectInvalidEnums(t *testing.T) {
	if _, err := toml.Decode([]byte(`icon_style = "emoji"`)); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad icon_style, got %v", err)
	}
	if _, err := toml.Decode([]byte(`pill_style = "bubble"`)); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for bad pill_style, got %v", err)
	}
}

func TestDefaultKeybindsSectionExactPanelToggles(t *testing.T) {
	want := map[string]string{
		"prefix+w": "toggle_spaces",
		"prefix+a": "toggle_herd",
		"prefix+f": "toggle_files",
		"prefix+d": "toggle_changes",
		"prefix+e": "toggle_drawer",
	}
	got := make(map[string]string)
	for _, kb := range toml.DefaultKeybinds() {
		if _, ok := want[kb.Key]; ok {
			got[kb.Key] = kb.Action
		}
	}
	for k, act := range want {
		if got[k] != act {
			t.Fatalf("DefaultKeybinds[%q] = %q, want %q", k, got[k], act)
		}
		if !toml.ValidateAction(act) {
			t.Fatalf("ValidateAction(%q) = false", act)
		}
	}
	for _, compat := range []string{"toggle_sidebar", "focus_sidebar", "focus_drawer", "set_layout_mode"} {
		if !toml.ValidateAction(compat) {
			t.Fatalf("ValidateAction(%q) = false", compat)
		}
	}
}

func TestLayoutModeConfigValidationAndRoundTrip(t *testing.T) {
	cfg, err := toml.Decode([]byte(""))
	if err != nil {
		t.Fatalf("Decode empty: %v", err)
	}
	if cfg.LayoutMode != "auto" {
		t.Fatalf("default LayoutMode = %q, want auto", cfg.LayoutMode)
	}

	for _, tc := range []struct {
		in   string
		want string
	}{
		{`layout_mode = "auto"`, "auto"},
		{`layout_mode = "  MOBILE "`, "mobile"},
		{`layout_mode = "Desktop"`, "desktop"},
		{`layout_mode = ""`, "auto"},
	} {
		dec, err := toml.Decode([]byte(tc.in))
		if err != nil {
			t.Fatalf("Decode(%s): %v", tc.in, err)
		}
		if dec.LayoutMode != tc.want {
			t.Fatalf("Decode(%s) LayoutMode = %q, want %q", tc.in, dec.LayoutMode, tc.want)
		}
		enc, err := toml.Encode(dec)
		if err != nil {
			t.Fatalf("Encode(%s): %v", tc.want, err)
		}
		dec2, err := toml.Decode(enc)
		if err != nil {
			t.Fatalf("Decode round-trip(%s): %v", tc.want, err)
		}
		if dec2.LayoutMode != tc.want {
			t.Fatalf("round-trip LayoutMode = %q, want %q", dec2.LayoutMode, tc.want)
		}
	}

	if _, err := toml.Decode([]byte(`layout_mode = "tablet"`)); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for invalid layout_mode, got %v", err)
	}
	bad := ship.DefaultConfig()
	bad.LayoutMode = "tablet"
	if _, err := toml.Encode(bad); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("expected ErrInvalid from Encode for invalid layout_mode, got %v", err)
	}
}

func srgbLin(v uint32) float64 {
	x := float64(min(v, 255)) / 255.0
	if x <= 0.04045 {
		return x / 12.92
	}
	return math.Pow((x+0.055)/1.055, 2.4)
}

func testLum(c interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) float64 {
	r, g, b, _ := c.RGBA()
	return 0.2126*srgbLin(r>>8) + 0.7152*srgbLin(g>>8) + 0.0722*srgbLin(b>>8)
}

func testContrastRatio(fg, bg interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) float64 {
	l1, l2 := testLum(fg), testLum(bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func testContrastInk(bg interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) color.Color {
	dark := color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 0xff}
	light := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	if testContrastRatio(dark, bg) >= testContrastRatio(light, bg) {
		return dark
	}
	return light
}

func TestBuiltinThemesMobileMenuContrast(t *testing.T) {
	themes := toml.BuiltinThemes()
	if len(themes) == 0 {
		t.Fatal("expected built-in themes")
	}
	for _, name := range themes {
		pal, err := toml.ResolvePalette(name)
		if err != nil {
			t.Fatalf("ResolvePalette(%q): %v", name, err)
		}
		if pal.Bg == nil || pal.Focus == nil || pal.Subtext == nil || pal.Text == nil {
			t.Fatalf("theme %q has nil palette color: %+v", name, pal)
		}
		ink := testContrastInk(pal.Focus)
		if r := testContrastRatio(ink, pal.Focus); r < 4.5 {
			t.Fatalf("theme %q Focus/contrastInk contrast %.2f < 4.5", name, r)
		}
		if r := testContrastRatio(pal.Text, pal.Bg); r < 4.5 {
			t.Fatalf("theme %q Text/Bg contrast %.2f < 4.5", name, r)
		}
	}
}

func TestOpenSettingsAndValidActionsSorted(t *testing.T) {
	if !toml.ValidateAction("open_settings") {
		t.Fatal("expected open_settings to be valid")
	}
	foundChord := false
	for _, kb := range toml.DefaultKeybinds() {
		if kb.Action == "open_settings" && kb.Key == "prefix+," {
			foundChord = true
			break
		}
	}
	if !foundChord {
		t.Fatal("expected DefaultKeybinds to bind prefix+, -> open_settings")
	}
	actions := toml.ValidActions()
	if len(actions) < 30 {
		t.Fatalf("expected full ValidActions list, got %d", len(actions))
	}
	for i := 1; i < len(actions); i++ {
		if actions[i] <= actions[i-1] {
			t.Fatalf("ValidActions not strictly sorted at %d: %q <= %q", i, actions[i], actions[i-1])
		}
	}
	for _, want := range []string{"command_palette", "open_help", "open_settings", "open_launcher", "open_machines", "rename_pane", "search_scrollback"} {
		found := false
		for _, a := range actions {
			if a == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("ValidActions missing %q", want)
		}
	}
}

func TestSaveLoadTombstoneRoundTripAndSymlink(t *testing.T) {
	dir := t.TempDir()
	realCfg := filepath.Join(dir, "real-config.toml")
	linkCfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(realCfg, []byte("theme = \"catppuccin\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realCfg, linkCfg); err != nil {
		t.Fatal(err)
	}
	cfg, err := toml.Load(linkCfg)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Replace prefix+z with tombstone "none" and rebind split_right to prefix+f9.
	var out []ship.Keybind
	for _, kb := range cfg.Keybinds {
		switch kb.Key {
		case "prefix+z":
			out = append(out, ship.Keybind{Key: "prefix+z", Action: "none"})
		case "prefix+v":
			out = append(out, ship.Keybind{Key: "prefix+v", Action: "none"})
		default:
			out = append(out, kb)
		}
	}
	out = append(out, ship.Keybind{Key: "prefix+f9", Action: "split_right"})
	cfg.Keybinds = out
	if err = toml.Save(linkCfg, cfg); err != nil {
		t.Fatalf("Save through symlink: %v", err)
	}
	assertSymlinkAndReloadedTombstones(t, linkCfg)
}

func assertSymlinkAndReloadedTombstones(t *testing.T, linkCfg string) {
	t.Helper()
	fi, err := os.Lstat(linkCfg)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("toml.Save replaced symlink with regular file")
	}
	reloaded, err := toml.Load(linkCfg)
	if err != nil {
		t.Fatalf("reload Load: %v", err)
	}
	foundRebind := false
	for _, kb := range reloaded.Keybinds {
		if kb.Key == "prefix+z" || kb.Key == "prefix+v" {
			t.Fatalf("default key %q resurrected after Save+Load: %+v", kb.Key, kb)
		}
		if kb.Key == "prefix+f9" && kb.Action == "split_right" {
			foundRebind = true
		}
	}
	if !foundRebind {
		t.Fatal("rebind prefix+f9 -> split_right lost after Save+Load")
	}
}
