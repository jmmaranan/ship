package vt_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

func TestC1MultiStepResizeDragPreservesReflowedSBGuard(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 80, Rows: 10, ScrollbackLines: 2000, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	// Write 100 long lines that fit in 1 row at 80 cols but wrap to 2 rows at 40 cols.
	for i := 0; i < 100; i++ {
		_, _ = fmt.Fprintf(p, "ROW_%03d_%s\r\n", i, strings.Repeat("a", 65))
	}
	p.Resize(78, 10)
	_, _ = p.Write([]byte("\x1b[3J"))
	// Drag narrower to 40 cols while csi3JActive is armed -> history reflows to ~200 lines.
	p.Resize(40, 10)
	reflowed := p.ScrollbackLen()
	if reflowed < 150 {
		t.Fatalf("expected reflowed scrollback >= 150, got %d", reflowed)
	}
	// Second CSI 3 J must NOT chop reflowed history back down to the old-width count (~90).
	_, _ = p.Write([]byte("\x1b[3J"))
	if p.ScrollbackLen() < reflowed-2 {
		t.Fatalf("multi-step resize drag lost history on 2nd CSI 3 J: got %d, want >= %d", p.ScrollbackLen(), reflowed-2)
	}
	// Exercise postCount > 0 + hasPreED2 reflow path: ED 2 + CSI 3 J, push 3 lines, then narrow.
	p2 := vt.New(vt.Options{Cols: 80, Rows: 10, ScrollbackLines: 2000, Now: func() time.Time { return now }})
	defer func() { _ = p2.Close() }()
	for i := 0; i < 40; i++ {
		_, _ = fmt.Fprintf(p2, "pre-%02d-%s\r\n", i, strings.Repeat("c", 60))
	}
	p2.Resize(78, 10)
	_, _ = p2.Write([]byte("\x1b[2J\x1b[3J"))
	for i := 0; i < 4; i++ {
		_, _ = fmt.Fprintf(p2, "post-%d-%s\r\n", i, strings.Repeat("d", 60))
	}
	p2.Resize(30, 10)
	_, _ = p2.Write([]byte("\x1b[3J"))
	if p2.ScrollbackLen() < 40 {
		t.Fatalf("hasPreED2+postCount>0 resize drag lost history: got %d", p2.ScrollbackLen())
	}
}

func TestC2SubHistoryAnchorAndBurstFallback(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 80, Rows: 15, ScrollbackLines: 2000, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	// 20 shell lines followed by 80 agent transcript lines.
	for i := 0; i < 20; i++ {
		_, _ = fmt.Fprintf(p, "$ shell-command-%02d\r\n", i)
	}
	var transcript strings.Builder
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&transcript, "agent-transcript-entry-%03d\r\n", i)
	}
	_, _ = p.Write([]byte(transcript.String()))
	beforeSB := p.ScrollbackLen()

	p.Resize(76, 15)
	_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + transcript.String()))
	if p.ScrollbackLen() > beforeSB+2 {
		t.Fatalf("sub-history anchor failed to dedup transcript: got %d, before=%d", p.ScrollbackLen(), beforeSB)
	}
	if got := p.LineText(0); got != "$ shell-command-00" {
		t.Fatalf("shell prefix lost: row 0 = %q, want %q", got, "$ shell-command-00")
	}

	// Burst fallback with reformatted box-drawing borders carrying the preserved head token.
	now = now.Add(2 * time.Second)
	p.Resize(72, 15)
	_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H"))
	now = now.Add(50 * time.Millisecond)
	var reformatted strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&reformatted, "╭─ $ shell-command-%02d ─╮\r\n", i)
	}
	for i := 0; i < 80; i++ {
		fmt.Fprintf(&reformatted, "╭─ agent-transcript-entry-%03d ─╮\r\n", i)
	}
	_, _ = p.Write([]byte(reformatted.String()))
	if p.ScrollbackLen() > 110 {
		t.Fatalf("burst fallback failed to dedup reformatted full redraw: got %d lines", p.ScrollbackLen())
	}
}

func TestC3LosslessScrollbackRebuildColorsLinksAndModes(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 14, Rows: 6, ScrollbackLines: 200, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	// Soft-wrapped colored + OSC 8 linked line + wide-wrapped line pushed into scrollback.
	_, _ = p.Write([]byte("\x1b[31m\x1b]8;;https://example.com\x1b\\LONGTOKEN_XYZ123\x1b]8;;\x1b\\\x1b[0m\r\n"))
	_, _ = p.Write([]byte(strings.Repeat("a", 13) + "界tail\r\n"))
	for i := 0; i < 65; i++ {
		_, _ = fmt.Fprintf(p, "filler-%02d\r\n", i)
	}
	// Set green background pen, narrow DECSTBM margins, and disable autowrap (?7l).
	_, _ = p.Write([]byte("\x1b[42m\x1b[2;4r\x1b[?7l"))
	p.Resize(14, 6)
	_, _ = p.Write([]byte("\x1b[3J"))
	// Second CSI 3 J triggers lossless rebuild via isolated temp emulator.
	_, _ = p.Write([]byte("dup-1\r\ndup-2\r\n\x1b[3J"))

	matches := p.Search("LONGTOKEN_XYZ123")
	if len(matches) != 1 || matches[0].EndAbsRow <= matches[0].AbsRow {
		t.Fatalf("soft-wrap match broken after lossless rebuild: %+v", matches)
	}
	p.WithViewportRead(func(_ *vt.ViewportView) {})
	// Scroll to top and inspect cell 0: must retain red FG, OSC 8 URL, and NO green BG bleed.
	p.ScrollBy(p.ScrollbackLen())
	var cell uv.Cell
	p.WithViewportRead(func(v *vt.ViewportView) { cell = v.CellAt(0, 0) })
	if cell.Link.URL != "https://example.com" {
		t.Fatalf("OSC 8 link lost after rebuild: got %q", cell.Link.URL)
	}
	if cell.Style.Fg == nil {
		t.Fatalf("cell foreground color lost after rebuild")
	}
	if cell.Style.Bg != nil {
		t.Fatalf("unexpected background bleed into rebuilt scrollback cell: %v", cell.Style.Bg)
	}
}

func TestC4ApcGCursorSplitEveryCutPointAndLarge(t *testing.T) {
	stream := "\x1b[1;1H\x1b_Ga=T,f=100,i=1,c=6,r=4;AAAA\x1b\\CAPTION"
	for cut := 1; cut < len(stream); cut++ {
		sink := &recordingSink{nextID: 10}
		p := vt.New(vt.Options{Cols: 40, Rows: 12, KittyGraphics: true, GraphicsSink: sink})
		_, _ = p.Write([]byte(stream[:cut]))
		_, _ = p.Write([]byte(stream[cut:]))
		row0 := p.LineText(0)
		row3 := p.LineText(3)
		_ = p.Close()
		if strings.Contains(row0, "CAPTION") || !strings.Contains(row3, "CAPTION") {
			t.Fatalf("cut=%d: CAPTION landed on wrong row (row0=%q, row3=%q)", cut, row0, row3)
		}
	}

	// Large (> 6000B) APC G + trailing CAPTION in a single Write.
	big := "\x1b[1;1H\x1b_Ga=T,f=100,i=2,c=6,r=4;" + strings.Repeat("A", 6400) + "\x1b\\CAPTION"
	sink := &recordingSink{nextID: 20}
	p := vt.New(vt.Options{Cols: 40, Rows: 12, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()
	_, _ = p.Write([]byte(big))
	if strings.Contains(p.LineText(0), "CAPTION") || !strings.Contains(p.LineText(3), "CAPTION") {
		t.Fatalf("large APC G CAPTION landed on wrong row (row0=%q, row3=%q)", p.LineText(0), p.LineText(3))
	}
}

func assertPlaceholderGrid(t *testing.T, label string, p *vt.PaneVT, cell string) {
	t.Helper()
	p.WithViewportRead(func(v *vt.ViewportView) {
		for y := 0; y < 30; y++ {
			for x := 0; x < 60; x++ {
				if got := v.CellAt(x, y).Content; got != cell {
					t.Fatalf("%s damaged (%d,%d): got %x, want %x", label, x, y, []rune(got), []rune(cell))
				}
			}
		}
	})
}

func TestC5CrossWriteGraphemeJoin4095And1Byte(t *testing.T) {
	cell := string([]rune{0x10eeee, 0x0305, 0x030d})
	var grid strings.Builder
	for i := 0; i < 60*30; i++ {
		grid.WriteString(cell)
	}
	raw := []byte(grid.String())

	// 4095-byte herdr-core frame splits.
	p := vt.New(vt.Options{Cols: 60, Rows: 30})
	defer func() { _ = p.Close() }()
	for off := 0; off < len(raw); off += 4095 {
		_, _ = p.Write(raw[off:min(off+4095, len(raw))])
	}
	assertPlaceholderGrid(t, "4095B split", p, cell)

	// 4095-byte splits inside Mode 2026 sync block ending on trailing non-ASCII cluster.
	pSync := vt.New(vt.Options{Cols: 60, Rows: 30})
	defer func() { _ = pSync.Close() }()
	_, _ = pSync.Write([]byte("\x1b[?2026h"))
	for off := 0; off < len(raw); off += 4095 {
		_, _ = pSync.Write(raw[off:min(off+4095, len(raw))])
	}
	_, _ = pSync.Write([]byte("\x1b[?2026l"))
	assertPlaceholderGrid(t, "sync 4095B split", pSync, cell)
	// Also flush syncClusterCarry with a bare trailing emoji inside Mode 2026.
	_, _ = pSync.Write([]byte("\x1b[?2026h\x1b[1;1H👍"))
	_, _ = pSync.Write([]byte("\x1b[?2026l"))
	if got := pSync.LineText(0); !strings.HasPrefix(got, "👍") {
		t.Fatalf("syncClusterCarry emoji lost on ?2026l: got %q", got)
	}

	// 1-byte streaming of U+10EEEE + diacritics, ZWJ family emoji, and immediate 0ns lone emoji.
	p1 := vt.New(vt.Options{Cols: 40, Rows: 6})
	defer func() { _ = p1.Close() }()
	family := "👨‍👩‍👧"
	sample := []byte(cell + family)
	for i := range sample {
		_, _ = p1.Write(sample[i : i+1])
	}
	p1.WithViewportRead(func(v *vt.ViewportView) {
		if got := v.CellAt(0, 0).Content; got != cell {
			t.Fatalf("1B placeholder = %x, want %x", []rune(got), []rune(cell))
		}
		if got := v.CellAt(1, 0).Content; got != family {
			t.Fatalf("1B ZWJ family = %q, want %q", got, family)
		}
	})
	_, _ = p1.Write([]byte("\x1b[2;1H👍"))
	if got := p1.LineText(1); got != "👍" {
		t.Fatalf("lone emoji did not render immediately: got %q", got)
	}
}

func TestDirectImagePositionNits(t *testing.T) {
	sink := &recordingSink{nextID: 400}
	p := vt.New(vt.Options{Cols: 10, Rows: 6, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	// Nit 1: split OSC title with LF at index 0 of second Write must NOT shift direct placement.
	_, _ = p.Write([]byte("\x1b[2;2H\x1b_Ga=T,f=100,i=1,c=2,r=2,C=1;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b]0;title"))
	_, _ = p.Write([]byte("\ncontinued\x07"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 1 {
		t.Fatalf("Nit 1 split OSC LF shifted placement: %+v", dps)
	}

	// Nit 2: main-screen DECSTBM + LF in the same Write applies margins before scrolling.
	_, _ = p.Write([]byte("\x1b[1;4r\x1b[4;1H\n"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 0 {
		t.Fatalf("Nit 2 main-screen DECSTBM+LF shifted placement to %+v, want row 0", dps)
	}

	// Nit 3: alt-screen autowrap with SGR color, right-margin altPhantom across Writes, and ?7l.
	_, _ = p.Write([]byte("\x1b_Ga=d,d=a\x1b\\\x1b[?1049h\x1b[2;2H\x1b_Ga=T,f=100,i=2,c=2,r=2,C=1;AAAA\x1b\\"))
	// Fill bottom row to right margin with colored text (sets altPhantom without scrolling yet).
	_, _ = p.Write([]byte("\x1b[6;1H\x1b[31m0123456789\x1b[0m"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 1 {
		t.Fatalf("Nit 3 filling to right margin should NOT scroll yet: %+v", dps)
	}
	// Next printable char in separate Write triggers phantom wrap scroll (row 1 -> 0).
	_, _ = p.Write([]byte("X"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 0 {
		t.Fatalf("Nit 3 phantom wrap across Writes should scroll row 1->0, got %+v", dps)
	}
	// With ?7l (DECAWM off), writing past right margin on bottom row must NOT scroll placement.
	_, _ = p.Write([]byte("\x1b[?7l\x1b[6;1H" + strings.Repeat("Z", 20)))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 0 {
		t.Fatalf("Nit 3 DECAWM off should not scroll placement: %+v", dps)
	}
	// Check CAN/SUB, double-ESC inside OSC ST, and ESC c abort mid-APC / mid-OSC cleanly.
	_, _ = p.Write([]byte("\x1b_Ga=t,i=9"))
	_, _ = p.Write([]byte("\x18\x1b]0;a\x1b\x1bb\x1b\\ok"))
	// Split right between ESC, '_', and 'G'.
	_, _ = p.Write([]byte("\x1b"))
	_, _ = p.Write([]byte("_"))
	_, _ = p.Write([]byte("Ga=t,f=100,i=15;AAAA\x1b\\"))
	// Main-screen DECSLRM (?69h + CSI s) split and DCS/SOS/PM strings with ESC-ST.
	_, _ = p.Write([]byte("\x1b[?1049l\x1b[?69h\x1b[2;8s\x1b[1;1H\x1b_Ga=p,i=1,c=2,r=2,C=1\x1b\\\r\n"))
	_, _ = p.Write([]byte("\x1bPignored\x1b\\\x1bXignored\x1b\\\x1b^ignored\x1b\\ok\x1b[3;1H界\r\n"))
	// Alt-screen wide-char autowrap hits nextChunkCellWidth non-ASCII branch.
	_, _ = p.Write([]byte("\x1b[?1049h\x1b[6;1H" + strings.Repeat("界", 8)))
}
