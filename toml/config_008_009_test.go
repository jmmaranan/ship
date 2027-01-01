package toml_test

import (
	"slices"
	"testing"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/toml"
)

func TestConfig008And009DefaultsAndRoundTrip(t *testing.T) {
	t.Parallel()

	cfg, err := toml.Decode([]byte(""))
	if err != nil {
		t.Fatalf("Decode empty: %v", err)
	}
	if cfg.ConfirmClose != "smart" {
		t.Fatalf("default confirm_close = %q, want smart", cfg.ConfirmClose)
	}
	if cfg.Notifications != "auto" {
		t.Fatalf("default notifications = %q, want auto", cfg.Notifications)
	}
	if cfg.BellOnAlert {
		t.Fatal("default bell_on_alert = true, want false")
	}

	// Normalization & round-trip.
	raw := []byte(`
confirm_close = "  ALWAYS  "
notifications = "  OSC "
bell_on_alert = true
`)
	cfg, err = toml.Decode(raw)
	if err != nil {
		t.Fatalf("Decode normalized: %v", err)
	}
	if cfg.ConfirmClose != "always" || cfg.Notifications != "osc" || !cfg.BellOnAlert {
		t.Fatalf("unexpected decoded values: %+v", cfg)
	}
	enc, err := toml.Encode(cfg)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	re, err := toml.Decode(enc)
	if err != nil {
		t.Fatalf("Decode round-trip: %v", err)
	}
	if re.ConfirmClose != "always" || re.Notifications != "osc" || !re.BellOnAlert {
		t.Fatalf("round-trip mismatch: %+v", re)
	}

	// Invalid values fail with ErrInvalid.
	assertInvalidConfig008And009(t)
}

func assertInvalidConfig008And009(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"bad confirm_close", `confirm_close = "sometimes"`},
		{"bad notifications", `notifications = "email"`},
	} {
		if _, err := toml.Decode([]byte(tc.src)); !ship.IsErrorKind(err, ship.ErrInvalid) {
			t.Fatalf("%s: err = %v, want ErrInvalid", tc.name, err)
		}
	}
}

func TestConfig009ActionsAndDefaultKeybinds(t *testing.T) {
	t.Parallel()
	actions := toml.ValidActions()
	for _, want := range []string{"open_notifications", "open_errors"} {
		if !slices.Contains(actions, want) {
			t.Fatalf("ValidActions missing %q", want)
		}
	}
	defs := toml.DefaultKeybinds()
	var gotNotifs, gotErrs bool
	for _, kb := range defs {
		if kb.Key == "prefix+shift+o" && kb.Action == "open_notifications" {
			gotNotifs = true
		}
		if kb.Key == "prefix+shift+e" && kb.Action == "open_errors" {
			gotErrs = true
		}
	}
	if !gotNotifs || !gotErrs {
		t.Fatalf("missing default keybinds: notifs=%v errs=%v", gotNotifs, gotErrs)
	}
}
