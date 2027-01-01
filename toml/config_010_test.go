package toml_test

import (
	"strings"
	"testing"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/toml"
)

func TestConfig010DefaultsRoundTripAndClamping(t *testing.T) {
	cfg, err := toml.Decode(nil)
	if err != nil {
		t.Fatalf("Decode(nil): %v", err)
	}
	if cfg.BorderStyle != "rounded" || cfg.FocusColor != "theme" || !cfg.ShowTabBar ||
		cfg.DrawerWidth != 28 || cfg.ToastDurationMs != 3000 || cfg.KeepTerminals {
		t.Fatalf("unexpected 010 defaults: %+v", cfg)
	}

	raw := `
border_style = " SQUARE "
focus_color = " #AABBCC "
show_tab_bar = false
drawer_width = 999
toast_duration_ms = 500
keep_terminals = true
`
	dec, err := toml.Decode([]byte(raw))
	if err != nil {
		t.Fatalf("Decode valid overrides: %v", err)
	}
	assertDecoded010Overrides(t, &dec)

	enc, err := toml.Encode(dec)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	re, err := toml.Decode(enc)
	if err != nil {
		t.Fatalf("re-Decode: %v", err)
	}
	assertDecoded010Overrides(t, &re)
}

func assertDecoded010Overrides(t *testing.T, cfg *ship.Config) {
	t.Helper()
	if cfg.BorderStyle != "square" {
		t.Fatalf("BorderStyle = %q, want square", cfg.BorderStyle)
	}
	if cfg.FocusColor != "#aabbcc" {
		t.Fatalf("FocusColor = %q, want #aabbcc", cfg.FocusColor)
	}
	if cfg.ShowTabBar {
		t.Fatal("ShowTabBar should be false")
	}
	if cfg.DrawerWidth != 56 {
		t.Fatalf("DrawerWidth = %d, want clamped 56", cfg.DrawerWidth)
	}
	if cfg.ToastDurationMs != 1000 {
		t.Fatalf("ToastDurationMs = %d, want clamped 1000", cfg.ToastDurationMs)
	}
	if !cfg.KeepTerminals {
		t.Fatal("KeepTerminals should be true")
	}
}

func TestConfig010ValidationRejectsInvalidValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"bad border_style", `border_style = "double"`},
		{"bad focus_color name", `focus_color = "neon"`},
		{"bad focus_color hex len", `focus_color = "#abc"`},
		{"bad focus_color hex char", `focus_color = "#gggggg"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := toml.Decode([]byte(tc.raw))
			if !ship.IsErrorKind(err, ship.ErrInvalid) {
				t.Fatalf("%s: got err=%v, want ErrInvalid", tc.name, err)
			}
			if !strings.Contains(err.Error(), "invalid") {
				t.Fatalf("%s: unexpected error message %v", tc.name, err)
			}
		})
	}
}
