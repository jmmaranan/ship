package tui

import (
	"errors"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func focusOverrideApp(t *testing.T) (*App, *hubSettingsTab) {
	t.Helper()
	cfg := ship.DefaultConfig()
	cfg.FocusColor = "sage"
	a := seed010App(t, &cfg)
	if sameColor(a.pal.Focus, a.theme.BaseFocus) {
		t.Fatal("precondition: override should differ from the theme focus color")
	}
	return a, &hubSettingsTab{}
}

func assertThemeFocusRestorable(t *testing.T, a *App, st *hubSettingsTab, want uvColor) {
	t.Helper()
	if !sameColor(a.theme.BaseFocus, want) {
		t.Errorf("BaseFocus = %v, want theme focus %v", a.theme.BaseFocus, want)
	}
	for range focusColorOptions {
		if a.cfg.FocusColor == focusColorTheme {
			break
		}
		st.adjust(a, setFocusColor, 1)
	}
	if !sameColor(a.pal.Focus, want) {
		t.Errorf("focus_color=theme shows %v, want %v", a.pal.Focus, want)
	}
}

// Every save path must hand applyConfig the theme's own focus color, not the
// overridden one, or focus_color="theme" can no longer restore it.
func TestBaseFocusSurvivesPrefixCapture(t *testing.T) {
	a, st := focusOverrideApp(t)
	want := a.theme.BaseFocus
	st.capturingPrefix = true
	st.handlePrefixCapture(a, uv.KeyPressEvent{Code: 'g', Mod: uv.ModCtrl})
	if a.cfg.PrefixKey != "ctrl+g" {
		t.Fatalf("prefix = %q, want ctrl+g", a.cfg.PrefixKey)
	}
	assertThemeFocusRestorable(t, a, st, want)
}

func TestBaseFocusSurvivesKeybindReset(t *testing.T) {
	a, st := focusOverrideApp(t)
	want := a.theme.BaseFocus
	a.opts.DefaultKeybinds = func() []ship.Keybind {
		return []ship.Keybind{{Key: "prefix+c", Action: "new_tab"}}
	}
	(&hubKeybindsTab{}).resetAll(a)
	assertThemeFocusRestorable(t, a, st, want)
}

func TestBaseFocusSurvivesFailedSave(t *testing.T) {
	a, st := focusOverrideApp(t)
	want, shown := a.theme.BaseFocus, a.pal.Focus
	a.opts.OnSaveConfig = func(ship.Config) error { return errors.New("disk full") }
	st.adjust(a, setBorderStyle, 1)
	if a.cfg.BorderStyle != borderStyleRounded || !sameColor(a.pal.Focus, shown) {
		t.Fatalf("rollback left border=%q focus=%v", a.cfg.BorderStyle, a.pal.Focus)
	}
	a.opts.OnSaveConfig = nil
	assertThemeFocusRestorable(t, a, st, want)
}

func cellContrastAt(t *testing.T, a *App, x, y int, want string) float64 {
	t.Helper()
	c := a.comp.scr.CellAt(x, y)
	if c == nil || c.Content != want {
		t.Fatalf("cell (%d,%d) = %+v, want %q", x, y, c, want)
	}
	return contrastRatio(c.Style.Fg, c.Style.Bg)
}

func activeTabContrast(t *testing.T, a *App) float64 {
	t.Helper()
	bar := a.currentBentoLayout().tabBar
	for x := bar.Min.X; x < bar.Max.X; x++ {
		if c := a.comp.scr.CellAt(x, bar.Min.Y+1); c != nil && c.Content == "×" {
			return contrastRatio(c.Style.Fg, c.Style.Bg)
		}
	}
	t.Fatal("active tab close glyph not rendered")
	return 0
}

// Measures rendered cells on light palettes, where pastel presets are weakest.
func TestFocusPresetRenderedContrastLightThemes(t *testing.T) {
	palettes := testBuiltInPalettes()
	palettes["tokyo_night_day"] = ship.Palette{
		Name: "tokyo_night_day", Bg: rgbC(0xe1e2e7), Surface: rgbC(0xd5d6db), SurfaceHi: rgbC(0xc8c9ce),
		Border: rgbC(0xa8aecb), Focus: rgbC(0xb15c00), Accent: rgbC(0x2e7de9), Text: rgbC(0x3760bf),
		Subtext: rgbC(0x6172b0), Muted: rgbC(0x848cb5), Green: rgbC(0x587539), Yellow: rgbC(0x8c6c3e),
		Red: rgbC(0xf52a65), Blue: rgbC(0x2e7de9),
	}
	palettes["gruvbox_light"] = ship.Palette{
		Name: "gruvbox_light", Bg: rgbC(0xfbf1c7), Surface: rgbC(0xf2e5bc), SurfaceHi: rgbC(0xebdbb2),
		Border: rgbC(0xd5c4a1), Focus: rgbC(0xaf3a03), Accent: rgbC(0x076678), Text: rgbC(0x3c3836),
		Subtext: rgbC(0x504945), Muted: rgbC(0x7c6f64), Green: rgbC(0x79740e), Yellow: rgbC(0xb57614),
		Red: rgbC(0x9d0006), Blue: rgbC(0x076678),
	}
	for _, name := range []string{"catppuccin_latte", "tokyo_night_day", "gruvbox_light"} {
		base, ok := palettes[name]
		if !ok {
			t.Fatalf("missing test palette %q", name)
		}
		for _, fc := range focusColorOptions[1:] {
			cfg := ship.DefaultConfig()
			cfg.FocusColor = fc
			a := seed010App(t, &cfg)
			p := normalizePalette(&base)
			a.applyConfig(&cfg, &p)
			a.comp.renderFrame()
			if r := activeTabContrast(t, a); r < minPillContrast {
				t.Errorf("%s/%s active tab pill contrast %.2f < %.1f", name, fc, r, minPillContrast)
			}
			a.panels.focusPanel(panelSpaces)
			a.comp.renderFrame()
			side := a.currentBentoLayout().side
			if r := cellContrastAt(t, a, side.Min.X+2, side.Min.Y+1, "S"); r < minPillContrast {
				t.Errorf("%s/%s SPACES title contrast %.2f < %.1f", name, fc, r, minPillContrast)
			}
			if r := cellContrastAt(t, a, side.Min.X, side.Min.Y, "╭"); r < 3.0 {
				t.Errorf("%s/%s focused sidebar border contrast %.2f < 3.0", name, fc, r)
			}
		}
	}
}

// Keeping selected-row text legible must not fade the selection into the
// active row or the sidebar background.
func TestCursorRowStaysDistinctFromActiveAndRail(t *testing.T) {
	const minRowDistance = 18.0
	for _, base := range []ship.Palette{
		{
			Name: "one_dark", Bg: rgbC(0x282c34), Surface: rgbC(0x2c313c), SurfaceHi: rgbC(0x3e4451),
			Border: rgbC(0x4b5263), Focus: rgbC(0xd19a66), Accent: rgbC(0x61afef), Text: rgbC(0xabb2bf),
			Subtext: rgbC(0x9da5b4), Muted: rgbC(0x5c6370), Green: rgbC(0x98c379), Yellow: rgbC(0xe5c07b),
			Red: rgbC(0xe06c75), Blue: rgbC(0x61afef),
		},
		{
			Name: "omarchy:rose-pine", Bg: rgbC(0xfaf4ed), Surface: rgbC(0xede7e1), SurfaceHi: rgbC(0xf2e9e1),
			Border: rgbC(0xcecacd), Focus: rgbC(0xcf8057), Accent: rgbC(0x56949f), Text: rgbC(0x575279),
			Subtext: rgbC(0x575279), Muted: rgbC(0xcecacd), Green: rgbC(0x286983), Yellow: rgbC(0xea9d34),
			Red: rgbC(0xb4637a), Blue: rgbC(0x56949f),
		},
	} {
		for _, fc := range focusColorOptions {
			p := normalizePalette(&base)
			applyFocusColorOverride(&p, fc)
			th := deriveTheme(&p)
			if d := rgbDistance(th.CursorRowBg, th.ActiveRowBg); d < minRowDistance {
				t.Errorf("%s/%s cursor vs active row distance %.1f < %.0f", base.Name, fc, d, minRowDistance)
			}
			if d := rgbDistance(th.CursorRowBg, th.RailBg); d < minRowDistance {
				t.Errorf("%s/%s cursor row vs rail distance %.1f < %.0f", base.Name, fc, d, minRowDistance)
			}
			if r := contrastRatio(cursorTextFg(p.Text, th.CursorRowBg), th.CursorRowBg); r < minPillContrast {
				t.Errorf("%s/%s cursor row text contrast %.2f < %.1f", base.Name, fc, r, minPillContrast)
			}
		}
	}
}
