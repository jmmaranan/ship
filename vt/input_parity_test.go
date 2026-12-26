package vt_test

import (
	"bytes"
	"testing"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

func readCVTKey(t *testing.T, emu *cvt.Emulator, ch <-chan []byte, ev uv.KeyEvent) string {
	t.Helper()
	emu.SendKey(ev)
	// Sentinel guarantees deterministic draining even when SendKey emits 0 bytes.
	const sentinel = "\x00\xff\x00"
	emu.SendText(sentinel)
	var buf bytes.Buffer
	for {
		chunk := <-ch
		buf.Write(chunk)
		if idx := bytes.Index(buf.Bytes(), []byte(sentinel)); idx >= 0 {
			return string(buf.Bytes()[:idx])
		}
	}
}

func TestEncodeKeyCVTParityMatrix(t *testing.T) {
	modeCases := []struct {
		name string
		seq  string
	}{
		{"default", ""},
		{"decckm", "\x1b[?1h"},
		{"decnkm", "\x1b[?66h"},
		{"modOther1", "\x1b[>4;1m"},
		{"modOther2", "\x1b[>4;2m"},
		{"kitty1", "\x1b[>1u"},
		{"kitty2", "\x1b[>2u"},
		{"kitty3", "\x1b[>3u"},
		{"kitty8", "\x1b[>8u"},
		{"kitty31", "\x1b[>31u"},
	}
	keys := []uv.Key{
		{Code: 'a', Text: "a"},
		{Code: 'A', Text: "A"},
		{Code: uv.KeyEnter},
		{Code: uv.KeyKpEnter},
		{Code: uv.KeyTab},
		{Code: uv.KeyBackspace},
		{Code: uv.KeyEscape},
		{Code: uv.KeyUp},
		{Code: uv.KeyHome},
		{Code: uv.KeyDelete},
		{Code: uv.KeyKp5},
		{Code: uv.KeyF1},
		{Code: uv.KeyF5},
		{Code: uv.KeyLeftShift},
		{Code: uv.KeyCapsLock},
	}
	mods := []uv.KeyMod{
		0,
		uv.ModShift,
		uv.ModCtrl,
		uv.ModAlt,
		uv.ModCtrl | uv.ModShift,
		uv.ModCtrl | uv.ModAlt,
	}

	for _, mc := range modeCases {
		t.Run(mc.name, func(t *testing.T) {
			runParityMode(t, mc.name, mc.seq, keys, mods)
		})
	}
}

func runParityMode(t *testing.T, name, seq string, keys []uv.Key, mods []uv.KeyMod) {
	t.Helper()
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer func() { _ = p.Close() }()
	emu := cvt.NewEmulator(80, 24)
	ch := make(chan []byte, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tmp := make([]byte, 1024)
		for {
			n, err := emu.Read(tmp)
			if n > 0 {
				cp := make([]byte, n)
				copy(cp, tmp[:n])
				ch <- cp
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() {
		_ = emu.Close()
		<-done
	}()
	if seq != "" {
		_, _ = p.Write([]byte(seq))
		_, _ = emu.WriteString(seq)
	}
	for _, k := range keys {
		for _, m := range mods {
			ev := k
			ev.Mod = m
			if m&uv.ModCtrl != 0 || m&uv.ModAlt != 0 {
				ev.Text = ""
			}
			pe := uv.KeyPressEvent(ev)
			got := string(p.EncodeKey(pe))
			want := readCVTKey(t, emu, ch, pe)
			if got != want {
				t.Errorf("mode=%s key=%+v: got %q, cvt=%q", name, ev, got, want)
			}
		}
	}
}

func TestMouseReleaseUTF8AndURXVT(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	defer func() { _ = p.Close() }()

	rel := uv.MouseReleaseEvent{Button: uv.MouseLeft, X: 2, Y: 3}

	// Mode 1005 (UTF-8): release button must encode as 3 + 32 = 35 ('#').
	_, _ = p.Write([]byte("\x1b[?1000h\x1b[?1005h"))
	if got := string(p.EncodeMouse(rel, 2, 3)); got != "\x1b[M##$" {
		t.Fatalf("mode 1005 release = %q, want %q", got, "\x1b[M##$")
	}
	// Mode 1015 (URXVT): release button must encode as 3 + 32 = 35.
	_, _ = p.Write([]byte("\x1b[?1005l\x1b[?1015h"))
	if got := string(p.EncodeMouse(rel, 2, 3)); got != "\x1b[35;3;4M" {
		t.Fatalf("mode 1015 release = %q, want %q", got, "\x1b[35;3;4M")
	}
}
