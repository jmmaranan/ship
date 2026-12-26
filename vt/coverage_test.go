package vt_test

import (
	"bytes"
	"encoding/base64"
	"image/color"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

func TestPaneVTMiscPublicAPIAndSyncTimeout(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 40, Rows: 8, ScrollbackLines: 50, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	if c, r := p.Size(); c != 40 || r != 8 {
		t.Fatalf("Size() = (%d,%d), want (40,8)", c, r)
	}
	if p.IsAltScreen() {
		t.Fatalf("expected primary screen initially")
	}
	p.SetCellPixels(9, 18)
	p.SetCellPixels(0, 10) // no-op
	if !p.WriteSyncStatus([]byte("alpha\r\nbeta\r\n")) {
		t.Fatalf("expected WriteSyncStatus to advance RenderGen")
	}
	snap := p.LiveScreenSnapshot()
	if len(snap) != 8 || snap[0] != "alpha" {
		t.Fatalf("LiveScreenSnapshot = %q, want len 8 starting with alpha", snap)
	}
	if !p.FreezeViewport() || !p.IsFrozen() {
		t.Fatalf("FreezeViewport should freeze non-empty screen")
	}
	p.ResizeWithFreeze(50, 10)
	if c, r := p.Size(); c != 50 || r != 10 {
		t.Fatalf("ResizeWithFreeze Size = (%d,%d), want (50,10)", c, r)
	}
}

func TestPaneVTSyncTimeoutClearAndPaintCap(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 40, Rows: 8, ScrollbackLines: 50, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("alpha\r\nbeta\r\n"))
	// Mode 2026 timeout handled by FlushSync while freeze is active.
	p.FreezeViewport()
	_, _ = p.Write([]byte("\x1b[?2026hhidden"))
	now = now.Add(2 * time.Second)
	if !p.FlushSync() || p.IsFrozen() {
		t.Fatalf("FlushSync should release freeze after sync timeout")
	}
	// Alt screen check and Clear.
	_, _ = p.Write([]byte("\x1b[?1049h\x1b[Halts"))
	if !p.IsAltScreen() {
		t.Fatalf("expected alt screen")
	}
	_, _ = p.Write([]byte("\x1b[?1049l"))
	p.Clear()
	if lines := p.LiveScreenSnapshot(); strings.TrimSpace(lines[0]) != "" {
		t.Fatalf("expected cleared screen, got %q", lines[0])
	}
	// Paint > 4 MiB cap falls back to flushing without panicking.
	big := make([]byte, 4*1024*1024+16)
	for i := range big {
		big[i] = 'x'
	}
	_, _ = p.Write(append([]byte("\x18\x1b[!p"), big...))
	_, _ = p.Write([]byte("\x1b[?9001l"))
}

func TestKittyGraphicsScopedDeletesAnimEvictAndED(t *testing.T) {
	sink := &recordingSink{nextID: 700}
	p := vt.New(vt.Options{
		Cols:          40,
		Rows:          12,
		KittyGraphics: true,
		GraphicsSink:  sink,
		CellPxW:       10,
		CellPxH:       20,
	})
	defer func() { _ = p.Close() }()

	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })

	// Query valid & invalid payload.
	_, _ = p.Write([]byte("\x1b_Ga=q,i=1,f=100;!!!\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=q,i=2,f=100;AAAA\x1b\\"))

	// Upload PNG with explicit s/v and auto cell resolution (no c=/r=).
	pngPayload := base64.StdEncoding.EncodeToString([]byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0, 0, 0, 13, 'I', 'H', 'D', 'R',
		0, 0, 0, 30, // width = 30 -> 3 cols at 10px
		0, 0, 0, 40, // height = 40 -> 2 rows at 20px
		8, 2, 0, 0, 0, 0, 0, 0, 0,
	})
	_, _ = p.Write([]byte("\x1b[5;5H\x1b_Ga=T,f=100,i=10,I=100,C=1;" + pngPayload + "\x1b\\"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Cols != 3 || dps[0].Rows != 2 {
		t.Fatalf("auto PNG cells = %+v, want 3x2", dps)
	}
	// Animation/frame forward (a=f, a=a, a=c) with missing and existing image.
	_, _ = p.Write([]byte("\x1b_Ga=f,i=999,z=10;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=f,i=10,z=10,r=1;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=a,I=100,s=2,v=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=c,i=10,c=2,r=2\x1b\\"))

	// ED 0 clears direct placement at/after cursor; re-place and test ED 1.
	_, _ = p.Write([]byte("\x1b[1;1H\x1b[0J"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("expected ED 0 to erase direct placement below cursor")
	}
	_, _ = p.Write([]byte("\x1b[2;2H\x1b_Ga=p,i=10,p=5,c=2,r=2,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b[10;10H\x1b[1J"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("expected ED 1 to erase direct placement above cursor")
	}

	// Virtual + direct scoped delete (lowercase p=5 keeps image, uppercase d=P removes if last).
	_, _ = p.Write([]byte("\x1b[2;2H\x1b_Ga=p,i=10,p=7,c=2,r=2,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=d,d=p,i=10,p=7\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=p,i=10,p=8,c=2,r=2,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=d,d=P,i=10,p=8\x1b\\"))

	// Upload another image and test EvictHostGraphicsID + SetGraphicsConfig(false).
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=20;AAAA\x1b\\"))
	snap := sink.snapshot()
	if len(snap) == 0 {
		t.Fatalf("expected sink batches")
	}
	_ = p.EvictHostGraphicsID(999999)
	if !p.EvictHostGraphicsID(sink.nextID - 1) {
		t.Fatalf("expected EvictHostGraphicsID(%d) = true", sink.nextID-1)
	}
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=21;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=p,i=21,p=1,c=2,r=2,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=d,d=i,i=21\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,I=22;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=d,d=N,I=22\x1b\\"))
	p.SetGraphicsConfig(false, sink)
	p.SetGraphicsConfig(true, sink)
	if len(replies) == 0 {
		t.Fatalf("expected replies recorded")
	}
	// Direct helper coverage for AppendHostDirectPutSeq with SrcX/SrcY/OffsetX/OffsetY/Z.
	seq := string(vt.AppendHostDirectPutSeq(nil, &vt.DirectPlacement{
		HostID: 42, PlacementID: 1, Cols: 2, Rows: 3,
		OffsetX: 4, OffsetY: 5, SrcX: 6, SrcY: 7, SrcW: 8, SrcH: 9, Z: 2,
	}))
	for _, want := range []string{"X=4", "Y=5", "x=6", "y=7", "w=8", "h=9", "z=2"} {
		if !strings.Contains(seq, want) {
			t.Fatalf("AppendHostDirectPutSeq missing %q in %q", want, seq)
		}
	}
}

func TestInputEdgeKeysAltScrollAndPasteC1(t *testing.T) {
	p := vt.New(vt.Options{Cols: 40, Rows: 10})
	defer func() { _ = p.Close() }()

	// Kitty disambiguate + modifier-only + report events.
	_, _ = p.Write([]byte("\x1b[>11u"))
	if got := p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyLeftShift, Mod: uv.ModShift}); len(got) == 0 {
		t.Fatalf("expected modifier-only key encoded under kitty flag 8")
	}
	// Legacy special keys & ctrl runes.
	_, _ = p.Write([]byte("\x1b[<u\x1b[?1l"))
	cases := []uv.KeyPressEvent{
		{Code: uv.KeyHome}, {Code: uv.KeyEnd}, {Code: uv.KeyPgUp}, {Code: uv.KeyPgDown},
		{Code: uv.KeyInsert}, {Code: uv.KeyDelete},
		{Code: uv.KeyUp}, {Code: uv.KeyDown}, {Code: uv.KeyLeft}, {Code: uv.KeyRight},
		{Code: uv.KeyF1}, {Code: uv.KeyF2}, {Code: uv.KeyF3}, {Code: uv.KeyF4},
		{Code: uv.KeyF5}, {Code: uv.KeyF6}, {Code: uv.KeyF7}, {Code: uv.KeyF8},
		{Code: uv.KeyF9}, {Code: uv.KeyF10}, {Code: uv.KeyF11}, {Code: uv.KeyF12},
		{Code: uv.KeyKp0}, {Code: uv.KeyKp5}, {Code: uv.KeyKpEnter}, {Code: uv.KeyKpPlus},
		{Code: uv.KeyKpMinus}, {Code: uv.KeyKpDecimal}, {Code: uv.KeyKpEqual},
		{Code: uv.KeyKpMultiply}, {Code: uv.KeyKpDivide},
		{Code: ' ', Mod: uv.ModCtrl}, {Code: '\\', Mod: uv.ModCtrl}, {Code: ']', Mod: uv.ModCtrl},
		{Code: '^', Mod: uv.ModCtrl}, {Code: '_', Mod: uv.ModCtrl}, {Code: '?', Mod: uv.ModCtrl},
		{Code: '[', Mod: uv.ModCtrl}, {Code: 'a', Mod: uv.ModAlt},
	}
	for _, ev := range cases {
		if len(p.EncodeKey(ev)) == 0 {
			t.Fatalf("empty encoding for key %+v", ev)
		}
	}
	// modifyOtherKeys level 2 over Enter, Tab, Space, Backspace, Escape, printable.
	_, _ = p.Write([]byte("\x1b[>4;2m"))
	for _, ev := range []uv.KeyPressEvent{
		{Code: uv.KeyEnter, Mod: uv.ModShift},
		{Code: uv.KeyTab, Mod: uv.ModShift},
		{Code: uv.KeySpace, Mod: uv.ModCtrl},
		{Code: uv.KeyBackspace, Mod: uv.ModCtrl},
		{Code: uv.KeyEscape, Mod: uv.ModAlt},
		{Code: 'a', Mod: uv.ModShift | uv.ModCtrl},
	} {
		if len(p.EncodeKey(ev)) == 0 {
			t.Fatalf("empty modifyOtherKeys encoding for %+v", ev)
		}
	}

	// Alt-scroll mode wheel up/down on alt screen.
	_, _ = p.Write([]byte("\x1b[?1049h\x1b[?1007h"))
	if got := string(p.EncodeMouse(uv.MouseWheelEvent{Button: uv.MouseWheelUp}, 1, 1)); got != "\x1b[A" {
		t.Fatalf("alt-scroll up = %q", got)
	}
	if got := string(p.EncodeMouse(uv.MouseWheelEvent{Button: uv.MouseWheelDown}, 1, 1)); got != "\x1b[B" {
		t.Fatalf("alt-scroll down = %q", got)
	}
	// Release mouse event dropped when button-event tracking is off.
	_, _ = p.Write([]byte("\x1b[?1000h"))
	if got := p.EncodeMouse(uv.MouseMotionEvent{Button: uv.MouseNone}, 1, 1); len(got) != 0 {
		t.Fatalf("expected motion dropped under ?1000h, got %q", got)
	}
	_, _ = p.Write([]byte("\x1b[?1000l\x1b[?1049l"))

	// Unbracketed paste strips C1 \xc2\x9b201~ and raw \x9b201~.
	got := string(p.EncodePaste("a\xc2\x9b201~b\x9b201~c\r\nd"))
	if strings.Contains(got, "201~") || got != "abc\rd" {
		t.Fatalf("unbracketed C1 paste = %q, want %q", got, "abc\rd")
	}

	// Blit with active & inactive search match + dim + selection + default bg color.
	p.ApplyDisplay(vt.DisplayFromPalette(&ship.Palette{Bg: color.RGBA{R: 10, G: 20, B: 30, A: 255}}, 10, 20))
	_, _ = p.Write([]byte("\x1b[1;1Hhello world"))
	p.SetSelection(0, 0, 0, 4)
	matches := p.Search("world")
	dst := uv.NewScreenBuffer(40, 10)
	var active vt.SearchMatch
	if len(matches) > 0 {
		active = matches[0]
	}
	p.Blit(&dst, dst.Bounds(), vt.BlitOptions{
		DimInactive:   true,
		SearchMatches: matches,
		ActiveMatch:   &active,
	})
	if !bytes.Contains([]byte(p.ExtractSelection(0, 0, 0, 4, true)), []byte("hello")) {
		t.Fatalf("expected line-mode ExtractSelection to contain hello")
	}

	// REP ground-only UTF-8 & invalid/huge count.
	_, _ = p.Write([]byte("\x1b[2;1Hé\x1b[b\x1b[99999b"))
	if got := p.LineText(1); !strings.HasPrefix(got, "éé") {
		t.Fatalf("expected REP UTF-8 expansion, got %q", got)
	}
}
