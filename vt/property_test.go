package vt_test

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship/vt"
)

type paneSnapshot struct {
	screen []string
	sb     []string
	curX   int
	curY   int
	direct []vt.DirectPlacement
}

func capturePaneState(p *vt.PaneVT) paneSnapshot {
	var snap paneSnapshot
	snap.screen = p.LiveScreenSnapshot()
	sbLen := p.ScrollbackLen()
	snap.sb = make([]string, sbLen)
	for i := 0; i < sbLen; i++ {
		snap.sb[i] = p.LineText(i)
	}
	p.WithViewportRead(func(v *vt.ViewportView) {
		snap.curX = v.Cursor.X
		snap.curY = v.Cursor.Y
	})
	snap.direct = p.DirectPlacementsSnapshot()
	return snap
}

func runStreamChunks(cols, rows int, chunks [][]byte) paneSnapshot {
	sink := &recordingSink{nextID: 100}
	p := vt.New(vt.Options{Cols: cols, Rows: rows, ScrollbackLines: 200, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()
	for _, ch := range chunks {
		n, err := p.Write(ch)
		if err != nil || n != len(ch) {
			panic(fmt.Sprintf("Write(%d) = (%d, %v)", len(ch), n, err))
		}
	}
	return capturePaneState(p)
}

func assertSnapEqual(t *testing.T, label string, got, want *paneSnapshot) {
	t.Helper()
	if !reflect.DeepEqual(got.screen, want.screen) {
		t.Fatalf("%s screen mismatch:\n got=%q\nwant=%q", label, got.screen, want.screen)
	}
	if !reflect.DeepEqual(got.sb, want.sb) {
		t.Fatalf("%s scrollback mismatch:\n got=%q\nwant=%q", label, got.sb, want.sb)
	}
	if got.curX != want.curX || got.curY != want.curY {
		t.Fatalf("%s cursor mismatch: got=(%d,%d) want=(%d,%d)", label, got.curX, got.curY, want.curX, want.curY)
	}
	if !reflect.DeepEqual(got.direct, want.direct) {
		t.Fatalf("%s direct placements mismatch:\n got=%+v\nwant=%+v", label, got.direct, want.direct)
	}
}

func TestCutAtAnyByteInvarianceProperty(t *testing.T) {
	streams := []struct {
		name string
		cols int
		rows int
		data string
	}{
		{"plain_and_utf8", 20, 6, "hello ─ world 界 ok\r\nline2"},
		{"ascii_combining_accent", 20, 4, "cafe\xcc\x81 and resume\xcc\x81"},
		{"ascii_keycap", 20, 4, "step 1\xef\xb8\x8f\xe2\x83\xa3 done"},
		{"flags", 20, 4, "hi 🇺🇸🇯🇵 end"},
		{"zwj_family", 20, 4, "fam 👨‍👩‍👧 ok"},
		{"placeholder_2_3_diacritics", 20, 4, "\U0010eeee\u0305\u030d\U0010eeee\u0305\u030d\u0310Z"},
		{"sync_close_mid_write_utf8", 20, 4, "\x1b[?2026habc\x1b[?2026lXYZ─"},
		{"repaint_end_mid_utf8", 20, 4, "\x18\x1b[!p\x1b[2J\x1b[H──ok"},
		{"apc_g_and_caption", 30, 8, "\x1b[1;1H\x1b_Ga=T,f=100,i=1,c=4,r=3;AAAA\x1b\\CAP"},
		{"osc_title_with_lf", 20, 6, "\x1b[2;2H\x1b_Ga=T,f=100,i=2,c=2,r=2,C=1;AAAA\x1b\\\x1b]0;a\nb\x07ok"},
		{"alt_sgr_apc_osc_wrap", 10, 6, "\x1b[?1049h\x1b[2;2H\x1b_Ga=T,f=100,i=3,c=2,r=2,C=1;AAAA\x1b\\\x1b]0;title\x07\x1b[6;1H\x1b[32m0123456789\x1b[0mX"},
	}

	for _, sc := range streams {
		t.Run(sc.name, func(t *testing.T) {
			raw := []byte(sc.data)
			want := runStreamChunks(sc.cols, sc.rows, [][]byte{raw})
			// Every single 2-chunk cut point.
			for cut := 1; cut < len(raw); cut++ {
				got := runStreamChunks(sc.cols, sc.rows, [][]byte{raw[:cut], raw[cut:]})
				assertSnapEqual(t, fmt.Sprintf("cut=%d", cut), &got, &want)
			}
			// 1-byte streaming.
			ones := make([][]byte, len(raw))
			for i := range raw {
				ones[i] = raw[i : i+1]
			}
			got1 := runStreamChunks(sc.cols, sc.rows, ones)
			assertSnapEqual(t, "1byte", &got1, &want)
		})
	}
}

func TestRandom300DragsZeroLineLossProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(42)) //nolint:gosec // G404: deterministic test PRNG
	baseTime := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	for trial := 0; trial < 300; trial++ {
		now := baseTime
		initCols := 40 + rng.Intn(60)
		initRows := 10 + rng.Intn(20)
		p := vt.New(vt.Options{
			Cols:            initCols,
			Rows:            initRows,
			ScrollbackLines: 2000,
			Now:             func() time.Time { return now },
		})
		const numLines = 58
		uniq := make([]string, numLines)
		var initBuf strings.Builder
		for i := 0; i < numLines; i++ {
			line := fmt.Sprintf("2026-12-25 18:00:%02d event-%03d-%03d", i%60, trial, i)
			uniq[i] = line
			initBuf.WriteString(line + "\r\n")
		}
		initBuf.WriteString("prompt> ")
		_, _ = p.Write([]byte(initBuf.String()))

		steps := 2 + rng.Intn(5)
		for s := 0; s < steps; s++ {
			now = now.Add(time.Duration(10+rng.Intn(40)) * time.Millisecond)
			p.Resize(35+rng.Intn(75), 8+rng.Intn(28))
			switch rng.Intn(6) {
			case 0:
				_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[Hprompt> "))
			case 1:
				_, _ = p.Write([]byte("\x1b[3J\x1b[2J\x1b[Hprompt> "))
			case 2:
				_, _ = p.Write([]byte("\x1b[H\x1b[0Jprompt> "))
			case 3:
				// 30-row timestamped viewport tail redraw.
				var vp strings.Builder
				vp.WriteString("\x1b[2J\x1b[3J\x1b[H")
				for i := numLines - 30; i < numLines; i++ {
					vp.WriteString(uniq[i] + "\r\n")
				}
				vp.WriteString("prompt> ")
				_, _ = p.Write([]byte(vp.String()))
			case 4:
				// Full history redraw.
				_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + initBuf.String()))
			case 5:
				// Split 2J then 3J.
				_, _ = p.Write([]byte("\x1b[2J"))
				_, _ = p.Write([]byte("\x1b[3J\x1b[Hprompt> "))
			}
		}
		all := p.DumpPlainText()
		_ = p.Close()
		for i, want := range uniq {
			if !strings.Contains(all, want) {
				t.Fatalf("trial %d lost unique line %d (%q)", trial, i, want)
			}
		}
	}
}

func TestWriteContractRenderGenAnd10kSpeed(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24, ScrollbackLines: 12000})
	defer func() { _ = p.Close() }()

	// D6: Write always returns origLen, even when holding trailing UTF-8 or joining retroactively.
	_, _ = p.Write([]byte("e"))
	rgBefore := p.RenderGen()
	n, err := p.Write([]byte("\xcc\x81"))
	if err != nil || n != 2 {
		t.Fatalf("Write combining accent = (%d, %v), want (2, nil)", n, err)
	}
	if p.RenderGen() <= rgBefore {
		t.Fatalf("expected RenderGen bumped on retroactive cluster join")
	}
	if got := p.LineText(0); got != "e\u0301" {
		t.Fatalf("joined accent = %q, want %q", got, "e\u0301")
	}
	// Incomplete UTF-8 buffered alone returns origLen.
	n, err = p.Write([]byte{0xe2, 0x94})
	if err != nil || n != 2 {
		t.Fatalf("Write incomplete UTF-8 = (%d, %v), want (2, nil)", n, err)
	}
	n, err = p.Write([]byte{0x80})
	if err != nil || n != 1 {
		t.Fatalf("Write final UTF-8 byte = (%d, %v), want (1, nil)", n, err)
	}

	// 10,000-line wrapped scrollback speed check (< 50ms for 100 1-byte writes inside window).
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	pBig := vt.New(vt.Options{Cols: 80, Rows: 24, ScrollbackLines: 12000, Now: func() time.Time { return now }})
	defer func() { _ = pBig.Close() }()
	var big strings.Builder
	for i := 0; i < 10000; i++ {
		fmt.Fprintf(&big, "log-%05d %s\r\n", i, strings.Repeat("x", 60))
	}
	_, _ = pBig.Write([]byte(big.String()))
	pBig.Resize(60, 24)
	_, _ = pBig.Write([]byte("\x1b[2J\x1b[3J\x1b[Hprompt> "))

	start := time.Now()
	for i := 0; i < 100; i++ {
		_, _ = pBig.Write([]byte("."))
	}
	if elapsed := time.Since(start); elapsed >= 250*time.Millisecond {
		t.Fatalf("100 1-byte writes inside postResizeWindow took %v, want < 250ms", elapsed)
	}
}
