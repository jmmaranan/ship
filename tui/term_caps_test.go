package tui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/tui"
)

type terminalProfile struct {
	name             string
	pixel1016        ansi.ModeSetting
	grapheme2027     ansi.ModeSetting
	sendReports      bool
	wantPixelEnabled bool
	wantReset2027    bool
	wantReanchor     bool
}

func TestTier0TerminalCapabilityProfiles(t *testing.T) {
	profiles := []terminalProfile{
		{
			name:             "ghostty",
			pixel1016:        ansi.ModeReset,
			grapheme2027:     ansi.ModeSet,
			sendReports:      true,
			wantPixelEnabled: true,
			wantReset2027:    false,
			wantReanchor:     false,
		},
		{
			name:             "foot",
			pixel1016:        ansi.ModeReset,
			grapheme2027:     ansi.ModeSet,
			sendReports:      true,
			wantPixelEnabled: true,
			wantReset2027:    false,
			wantReanchor:     false,
		},
		{
			name:             "alacritty",
			pixel1016:        ansi.ModeNotRecognized,
			grapheme2027:     ansi.ModeNotRecognized,
			sendReports:      true,
			wantPixelEnabled: false,
			wantReset2027:    false,
			wantReanchor:     true,
		},
		{
			name:             "mode2027-reset-settable",
			pixel1016:        ansi.ModePermanentlySet,
			grapheme2027:     ansi.ModeReset,
			sendReports:      true,
			wantPixelEnabled: true,
			wantReset2027:    true,
			wantReanchor:     false,
		},
		{
			name:             "mode1016-perm-reset-mode2027-perm-reset",
			pixel1016:        ansi.ModePermanentlyReset,
			grapheme2027:     ansi.ModePermanentlyReset,
			sendReports:      true,
			wantPixelEnabled: false,
			wantReset2027:    false,
			wantReanchor:     true,
		},
		{
			name:             "unanswered",
			sendReports:      false,
			wantPixelEnabled: false,
			wantReset2027:    false,
			wantReanchor:     false,
		},
	}

	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			runCapabilityProfile(t, prof)
		})
	}
}

func runCapabilityProfile(t *testing.T, prof terminalProfile) {
	t.Helper()
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.Mouse = true
	cfg.SidebarVisible = false
	cfg.LayoutMode = "desktop"

	hb := newHeadlessBackend(60, 20)
	app, err := tui.New(tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	if err != nil {
		t.Fatalf("tui.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()

	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")
	waitCond(t, 2*time.Second, func() bool {
		out := hb.out.String()
		return strings.Contains(out, "\x1b[?1016$p") && strings.Contains(out, "\x1b[?2027$p")
	}, "startup DECRQM probes emitted")

	startupOut := hb.out.String()
	if strings.Contains(startupOut, "\x1b[?2027h") {
		t.Fatalf("%s: startup must NOT eagerly emit ?2027h (out=%q)", prof.name, startupOut)
	}

	hb.out.Reset()
	if prof.sendReports {
		hb.send(uv.ModeReportEvent{Mode: ansi.DECMode(1016), Value: prof.pixel1016})
		hb.send(uv.ModeReportEvent{Mode: ansi.ModeUnicodeCore, Value: prof.grapheme2027})
	}
	hb.send(uv.CellSizeEvent{Width: 10, Height: 20})

	stream := core.Streams()[0]
	stream.PushData([]byte("\x1b[?1003h\x1b[?1016h\r\n👨‍👩‍👧‍👦 👍🏽 ⚠️ 1️⃣\r\n"))

	assertProfileMode2027Enable(t, prof, hb)
	assertProfileMouse(t, prof, hb, stream)
	assertProfileReanchor(t, prof, hb)

	// Capture teardown output exclusively.
	hb.out.Reset()
	cancel()
	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("App.Run error: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("App.Run did not exit on cancel")
	}
	teardownOut := hb.out.String()
	gotReset := strings.Contains(teardownOut, "\x1b[?2027l")
	if gotReset != prof.wantReset2027 {
		t.Fatalf("%s: teardown emitted ?2027l=%v, want %v (out=%q)", prof.name, gotReset, prof.wantReset2027, teardownOut)
	}
}

func assertProfileMode2027Enable(t *testing.T, prof terminalProfile, hb *headlessBackend) {
	t.Helper()
	if prof.wantReset2027 {
		waitCond(t, 2*time.Second, func() bool {
			return strings.Contains(hb.out.String(), "\x1b[?2027h")
		}, "reactive ?2027h emitted after ModeReset")
		return
	}
	time.Sleep(60 * time.Millisecond)
	if strings.Contains(hb.out.String(), "\x1b[?2027h") {
		t.Fatalf("%s: must NOT emit ?2027h (out=%q)", prof.name, hb.out.String())
	}
}

func assertProfileMouse(t *testing.T, prof terminalProfile, hb *headlessBackend, stream interface{ SentInputs() [][]byte }) {
	t.Helper()
	if prof.wantPixelEnabled {
		waitCond(t, 2*time.Second, func() bool {
			return strings.Contains(hb.out.String(), "\x1b[?1016h")
		}, "outer ?1016h enabled")
		return
	}
	time.Sleep(80 * time.Millisecond)
	if strings.Contains(hb.out.String(), "\x1b[?1016h") {
		t.Fatalf("%s: outer terminal must NOT emit ?1016h when unsupported", prof.name)
	}
	// Cell coords (5, 9) on non-?1016 host must map to pane-local pixel center, NOT top-left (0,0).
	// Pane inner starts at (1,6): cell (5,9) -> local cell (4,3) -> px center (45, 70) -> 1-based (46, 71).
	hb.send(uv.MouseClickEvent{X: 5, Y: 9, Button: uv.MouseLeft})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(joinBytes(stream.SentInputs()), "\x1b[<0;46;71M")
	}, "non-?1016 cell click mapped via cell-center fallback")
}

func assertProfileReanchor(t *testing.T, prof terminalProfile, hb *headlessBackend) {
	t.Helper()
	if prof.wantReanchor {
		waitCond(t, 2*time.Second, func() bool {
			out := hb.out.String()
			return strings.Contains(out, "\x1b[?7l") && strings.Contains(out, "\x1b[?7h") && strings.Contains(out, "\x1b8")
		}, "non-?2027 emoji row re-anchored with ?7l/?7h + DECRC")
		return
	}
	time.Sleep(60 * time.Millisecond)
	if strings.Contains(hb.out.String(), "\x1b[?7l\x1b[") {
		t.Fatalf("%s: unexpected non-?2027 re-anchor sequence in %q", prof.name, hb.out.String())
	}
}

func TestTier0AlacrittyRightBorderReanchorOnLeftEditAndIdleZeroBytes(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.Mouse = true
	cfg.SidebarVisible = false
	cfg.LayoutMode = "desktop"

	hb := newHeadlessBackend(60, 20)
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	hb.send(uv.ModeReportEvent{Mode: ansi.DECMode(1016), Value: ansi.ModeNotRecognized})
	hb.send(uv.ModeReportEvent{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeNotRecognized})

	stream := core.Streams()[0]
	hb.out.Reset()
	stream.PushData([]byte("\x1b[1;1HA 👨‍👩‍👧‍👦 Z"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b[?7l") && strings.Contains(hb.out.String(), "│")
	}, "initial emoji row re-anchored")

	// Idle frame after initial render should emit zero re-anchor bytes.
	time.Sleep(50 * time.Millisecond)
	hb.out.Reset()
	app.ShowToast("idle-check", false)
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "idle-check")
	}, "toast rendered")
	if strings.Contains(hb.out.String(), "\x1b[?7l") {
		t.Fatalf("unchanged emoji row should not emit re-anchor bytes: %q", hb.out.String())
	}

	// Editing a cell to the LEFT of the emoji must invalidate the row signature and re-anchor again.
	hb.out.Reset()
	// Pane inner starts at (1,6): "A " occupies cols 1..2, emoji occupies cols 3..4 (width 2),
	// so re-anchor after the emoji lands at 0-based (5,6) => 1-based CUP \x1b[7;6H.
	stream.PushData([]byte("\x1b[1;1HB"))
	waitCond(t, 2*time.Second, func() bool {
		out := hb.out.String()
		return strings.Contains(out, "\x1b[?7l") && strings.Contains(out, "\x1b[7;6H")
	}, "edit left of emoji re-anchored row 7 starting at col 6")
}

func TestMode2027ResetRepaintsFrameZero(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	cfg.LayoutMode = "desktop"

	hb := newHeadlessBackend(60, 20)
	startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	stream := core.Streams()[0]
	stream.PushData([]byte("\x1b[1;1HFRAME0_MARKER"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "FRAME0_MARKER")
	}, "frame-0 drawn before ModeReset")

	// Clear buffer so only bytes emitted after ModeReset are observed.
	hb.out.Reset()
	hb.send(uv.ModeReportEvent{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeReset})
	waitCond(t, 2*time.Second, func() bool {
		out := hb.out.String()
		setIdx := strings.Index(out, "\x1b[?2027h")
		if setIdx < 0 {
			return false
		}
		after := out[setIdx:]
		return strings.Contains(after, "FRAME0_MARKER")
	}, "frame-0 repainted after reactive ?2027h")
}
