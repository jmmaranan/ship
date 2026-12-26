package vt_test

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

func TestEncodeKeyLegacyAndDECModes(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer func() { _ = p.Close() }()

	if got := string(p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyUp})); got != "\x1b[A" {
		t.Fatalf("KeyUp normal = %q, want ESC[A", got)
	}
	_, _ = p.Write([]byte("\x1b[?1h\x1b[?66h\x1b[?67h"))
	if got := string(p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyUp})); got != "\x1bOA" {
		t.Fatalf("KeyUp DECCKM = %q, want ESCOA", got)
	}
	if got := string(p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyKp1})); got != "\x1bOq" {
		t.Fatalf("Kp1 DECNKM = %q, want ESCOq", got)
	}
	if got := string(p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyBackspace})); got != "\x08" {
		t.Fatalf("Backspace DECBKM = %q, want BS", got)
	}
	if got := string(p.EncodeKey(uv.KeyPressEvent{Code: 'c', Mod: uv.ModCtrl})); got != "\x03" {
		t.Fatalf("Ctrl+C = %q, want ETX", got)
	}
	if got := string(p.EncodeKey(uv.KeyPressEvent{Code: 'x', Mod: uv.ModAlt, Text: "x"})); got != "\x1bx" {
		t.Fatalf("Alt+X = %q, want ESC x", got)
	}
	if got := p.EncodeKey(uv.KeyReleaseEvent{Code: 'a'}); got != nil {
		t.Fatalf("KeyRelease without kitty flag 2 = %q, want nil", got)
	}
}

func TestEncodeKeyKittyProtocolAllFlags(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer func() { _ = p.Close() }()

	// Push flag 1 (disambiguate) + flag 2 (events) + flag 4 (alternate) + flag 8 (all) + flag 16 (text) = 31.
	_, _ = p.Write([]byte("\x1b[>31u"))
	kf, _ := p.KeyboardState()
	if kf != 31 {
		t.Fatalf("kittyFlags = %d, want 31", kf)
	}

	press := uv.KeyPressEvent{Code: 'a', Mod: uv.ModShift, ShiftedCode: 'A', BaseCode: 'a', Text: "A"}
	if got := string(p.EncodeKey(press)); got != "\x1b[97:65:97;2;65u" {
		t.Fatalf("kitty press = %q, want ESC[97:65:97;2;65u", got)
	}
	rep := uv.KeyPressEvent{Code: 'a', IsRepeat: true, Text: "a"}
	if got := string(p.EncodeKey(rep)); got != "\x1b[97;1:2;97u" {
		t.Fatalf("kitty repeat = %q, want ESC[97;1:2;97u", got)
	}
	rel := uv.KeyReleaseEvent{Code: 'a'}
	if got := string(p.EncodeKey(rel)); got != "\x1b[97;1:3u" {
		t.Fatalf("kitty release = %q, want ESC[97;1:3u", got)
	}

	// Alt screen has an independent Kitty keyboard stack.
	_, _ = p.Write([]byte("\x1b[?1049h"))
	if altKF, _ := p.KeyboardState(); altKF != 0 {
		t.Fatalf("alt screen kittyFlags = %d, want 0", altKF)
	}
	_, _ = p.Write([]byte("\x1b[=1;1u"))
	if altKF, _ := p.KeyboardState(); altKF != 1 {
		t.Fatalf("alt screen set kittyFlags = %d, want 1", altKF)
	}
	_, _ = p.Write([]byte("\x1b[?1049l"))
	if mainKF, _ := p.KeyboardState(); mainKF != 31 {
		t.Fatalf("restored main kittyFlags = %d, want 31", mainKF)
	}
	// Pop restores 0.
	_, _ = p.Write([]byte("\x1b[<1u"))
	if mainKF, _ := p.KeyboardState(); mainKF != 0 {
		t.Fatalf("popped main kittyFlags = %d, want 0", mainKF)
	}
}

func TestEncodeKeyModifyOtherKeys(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b[>4;2m"))
	_, modOther := p.KeyboardState()
	if modOther != 2 {
		t.Fatalf("modifyOtherKeys = %d, want 2", modOther)
	}
	got := string(p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyEnter, Mod: uv.ModShift}))
	if got != "\x1b[27;2;13~" {
		t.Fatalf("Shift+Enter modOther=2 = %q, want ESC[27;2;13~", got)
	}
	// DECSTR resets modifyOtherKeys.
	_, _ = p.Write([]byte("\x1b[!p"))
	_, modOther = p.KeyboardState()
	if modOther != 0 {
		t.Fatalf("modifyOtherKeys after DECSTR = %d, want 0", modOther)
	}
}

func TestEncodeMouseModesAndEncodings(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24, CellPxW: 10, CellPxH: 20})
	defer func() { _ = p.Close() }()

	click := uv.MouseClickEvent{Button: uv.MouseLeft}
	rel := uv.MouseReleaseEvent{Button: uv.MouseLeft}
	wheel := uv.MouseWheelEvent{Button: uv.MouseWheelUp}

	// Alt-scroll without mouse tracking.
	_, _ = p.Write([]byte("\x1b[?1049h\x1b[?1007h"))
	if got := string(p.EncodeMouse(wheel, 5, 5)); got != "\x1b[A" {
		t.Fatalf("alt scroll wheel up = %q, want ESC[A", got)
	}
	_, _ = p.Write([]byte("\x1b[?1049l"))

	// SGR 1006.
	_, _ = p.Write([]byte("\x1b[?1000h\x1b[?1006h"))
	if !p.MouseTrackingEnabled() {
		t.Fatalf("expected MouseTrackingEnabled")
	}
	if got := string(p.EncodeMouse(click, 4, 2)); got != "\x1b[<0;5;3M" {
		t.Fatalf("SGR click = %q, want ESC[<0;5;3M", got)
	}
	if got := string(p.EncodeMouse(rel, 4, 2)); got != "\x1b[<0;5;3m" {
		t.Fatalf("SGR release = %q, want ESC[<0;5;3m", got)
	}

	// SGR-Pixel 1016 (ansi.MouseSgr emits 1-based coordinates).
	_, _ = p.Write([]byte("\x1b[?1016h"))
	if got := string(p.EncodeMouse(click, 4, 2)); got != "\x1b[<0;41;41M" {
		t.Fatalf("SGR-Pixel click = %q, want ESC[<0;41;41M", got)
	}

	// URXVT 1015.
	_, _ = p.Write([]byte("\x1b[?1016l\x1b[?1015h"))
	if got := string(p.EncodeMouse(click, 4, 2)); got != "\x1b[32;5;3M" {
		t.Fatalf("URXVT click = %q, want ESC[32;5;3M", got)
	}

	// UTF-8 1005.
	_, _ = p.Write([]byte("\x1b[?1015l\x1b[?1005h"))
	if got := p.EncodeMouse(click, 4, 2); len(got) < 6 || string(got[:3]) != "\x1b[M" {
		t.Fatalf("UTF-8 mouse click = %q, want ESC[M...", got)
	}

	// Any-motion 1003.
	_, _ = p.Write([]byte("\x1b[?1003h"))
	if !p.MouseAnyMotionEnabled() {
		t.Fatalf("expected MouseAnyMotionEnabled")
	}
}

func TestEncodePasteAndFocus(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer func() { _ = p.Close() }()

	if got := string(p.EncodePaste("a\r\nb\nc\x1b[201~")); got != "a\rb\rc" {
		t.Fatalf("unbracketed paste = %q, want a\\rb\\rc", got)
	}
	_, _ = p.Write([]byte("\x1b[?2004h\x1b[?1004h"))
	if !p.BracketedPasteEnabled() || !p.FocusReportingEnabled() {
		t.Fatalf("expected ?2004h and ?1004h")
	}
	if got := string(p.EncodePaste("ok\x1b[201~inj\x1b[31m")); got != "\x1b[200~ok[201~inj[31m\x1b[201~" {
		t.Fatalf("bracketed paste = %q, want ESC stripped", got)
	}
	// Valid multi-byte UTF-8 runes containing 0x9b bytes (ě, 牛) must be preserved; C1 U+009B and raw 0x9b stripped.
	if got := string(p.EncodePaste("ě牛\u009b201~\x9b31m")); got != "\x1b[200~ě牛201~31m\x1b[201~" {
		t.Fatalf("UTF-8/C1 bracketed paste = %q", got)
	}
	// Unbracketed nested paste-end defense.
	_, _ = p.Write([]byte("\x1b[?2004l"))
	if got := string(p.EncodePaste("\x1b[20\x1b[201~1~ok")); got != "ok" {
		t.Fatalf("nested unbracketed paste = %q, want ok", got)
	}
	if got := string(p.EncodeFocus(true)); got != "\x1b[I" {
		t.Fatalf("focus true = %q", got)
	}
	if got := string(p.EncodeFocus(false)); got != "\x1b[O" {
		t.Fatalf("focus false = %q", got)
	}
}

func TestKittyPUAAndModifyOtherKeysEdges(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b[>8u"))
	if got := string(p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyKp0})); got != "\x1b[57399u" {
		t.Fatalf("KeyKp0 kitty = %q, want ESC[57399u", got)
	}
	if got := string(p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyLeftShift})); got != "\x1b[57441u" {
		t.Fatalf("KeyLeftShift kitty = %q, want ESC[57441u", got)
	}

	// DECSTR preserves Kitty keyboard stack.
	_, _ = p.Write([]byte("\x1b[!p"))
	if kf, _ := p.KeyboardState(); kf != 8 {
		t.Fatalf("DECSTR must preserve kittyFlags=8, got %d", kf)
	}
	// modifyOtherKeys edge resets & out-of-range ignore.
	_, _ = p.Write([]byte("\x1b[>4;2m"))
	_, _ = p.Write([]byte("\x1b[>4;9m")) // ignored
	if _, mod := p.KeyboardState(); mod != 2 {
		t.Fatalf("out-of-range modifyOtherKeys should be ignored, got %d", mod)
	}
	_, _ = p.Write([]byte("\x1b[>4n"))
	if _, mod := p.KeyboardState(); mod != 0 {
		t.Fatalf("CSI > 4 n should reset modifyOtherKeys, got %d", mod)
	}
	_, _ = p.Write([]byte("\x1b[>4;1m\x1b[>4m"))
	if _, mod := p.KeyboardState(); mod != 0 {
		t.Fatalf("CSI > 4 m should reset modifyOtherKeys, got %d", mod)
	}
}

func TestREPFilterEdgesAndGraphemeCluster(t *testing.T) {
	p := vt.New(vt.Options{Cols: 40, Rows: 10})
	defer func() { _ = p.Close() }()

	// CAN aborts unterminated OSC string so subsequent REP works.
	_, _ = p.Write([]byte("\x1b]0;unterminated\x18"))
	// Non-digit CSI ? 3 b must NOT be expanded as REP.
	_, _ = p.Write([]byte("\x1b[1;1H─\x1b[?3b"))
	if got := p.LineText(0); got != "─" {
		t.Fatalf("CSI ? 3 b should not expand REP, got %q", got)
	}
	// Cross-chunk REP expansion on multi-rune grapheme cluster (flag).
	_, _ = p.Write([]byte("\x1b[2;1H🇺🇸\x1b["))
	_, _ = p.Write([]byte("2b"))
	want := strings.Repeat("🇺🇸", 3)
	if got := p.LineText(1); got != want {
		t.Fatalf("REP flag cluster = %q, want %q", got, want)
	}
}
