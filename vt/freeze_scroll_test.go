package vt_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship/vt"
)

func TestMode2026SyncHoldsCollapseAndDirectSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	sink := &recordingSink{nextID: 10}
	p := vt.New(vt.Options{
		Cols:          80,
		Rows:          24,
		KittyGraphics: true,
		GraphicsSink:  sink,
		Now:           func() time.Time { return now },
	})
	defer func() { _ = p.Close() }()

	var dense strings.Builder
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&dense, "dense transcript row %02d\r\n", i)
	}
	_, _ = p.Write([]byte(dense.String()))
	_, _ = p.Write([]byte("\x1b[1;1H\x1b_Ga=T,f=100,i=3,c=2,r=2,C=1;AAAA\x1b\\"))
	p.FreezeForResize()

	rgBefore := p.RenderGen()
	// Open Mode 2026, clear screen + delete image + write 1 prompt line.
	_, _ = p.Write([]byte("\x1b[?2026h\x1b[2J\x1b[H\x1b_Ga=d,d=A\x1b\\> "))
	if p.RenderGen() != rgBefore {
		t.Fatalf("renderGen must not advance while Mode 2026 sync is open")
	}
	if len(p.DirectPlacementsSnapshot()) != 1 {
		t.Fatalf("expected syncDirect snapshot preserved during Mode 2026")
	}
	// Close Mode 2026 -> collapse hold now activates.
	_, _ = p.Write([]byte("\x1b[?2026l"))
	if !p.IsCollapseHolding() {
		t.Fatalf("expected collapseHold after ?2026l collapsed redraw")
	}
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("expected direct placements cleared after ?2026l")
	}
}

func TestReplacementPaintSplitAndSameWrite(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 10, ScrollbackLines: 100})
	defer func() { _ = p.Close() }()

	var lines strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&lines, "hist-%02d\r\n", i)
	}
	_, _ = p.Write([]byte(lines.String()))
	p.ScrollBy(5)
	savedSB := p.ScrollbackLen()

	// Split \x18\x1b[!p across two Write calls, emit CSI 2 J + content + \x1b[?9001h.
	_, _ = p.Write([]byte("\x18\x1b"))
	_, _ = p.Write([]byte("[!p\x1b[2J\x1b[Hrepainted\x1b[?9001h"))
	if p.ScrollbackLen() != savedSB {
		t.Fatalf("replacement paint duplicated scrollback: got %d, want %d", p.ScrollbackLen(), savedSB)
	}
	if p.ScrollOffset() != 5 {
		t.Fatalf("replacement paint lost ScrollOffset: got %d, want 5", p.ScrollOffset())
	}

	// Same-Write start+end must not trigger false collapseHold.
	p.FreezeForResize()
	_, _ = p.Write([]byte("\x18\x1b[!p\x1b[2J\x1b[H>\x1b[?9001l"))
	if p.IsCollapseHolding() {
		t.Fatalf("replacement paint inside single Write triggered false collapseHold")
	}
}

func TestPostResizeCSI3JGuardAndReconcile(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 40, Rows: 5, ScrollbackLines: 200, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	var hist strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&hist, "entry-%02d\r\n", i)
	}
	_, _ = p.Write([]byte(hist.String()))
	beforeSB := p.ScrollbackLen()
	if beforeSB < 10 {
		t.Fatalf("expected scrollback >= 10, got %d", beforeSB)
	}

	// Resize arms postResizeWindow; CSI 3 J must be swallowed and history preserved.
	p.Resize(50, 5)
	_, _ = p.Write([]byte("\x1b[3J"))
	if p.ScrollbackLen() != beforeSB {
		t.Fatalf("CSI 3 J during postResizeWindow cleared scrollback: got %d, want %d", p.ScrollbackLen(), beforeSB)
	}
	// App re-emits full history starting with head anchor -> deduplicated.
	_, _ = p.Write([]byte(hist.String()))
	if p.ScrollbackLen() > beforeSB+2 {
		t.Fatalf("expected full-history re-emit deduplicated, got %d (before=%d)", p.ScrollbackLen(), beforeSB)
	}

	// Outside postResizeWindow, CSI 3 J clears scrollback normally.
	now = now.Add(5 * time.Second)
	_, _ = p.Write([]byte("\x1b[3J"))
	if p.ScrollbackLen() != 0 {
		t.Fatalf("CSI 3 J outside postResizeWindow should clear scrollback, got %d", p.ScrollbackLen())
	}
}

func TestResizeNarrowingAnchorsTextAndClearsSelection(t *testing.T) {
	p := vt.New(vt.Options{Cols: 40, Rows: 6, ScrollbackLines: 200})
	defer func() { _ = p.Close() }()

	var b strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&b, "line %02d payload\r\n", i)
	}
	_, _ = p.Write([]byte(b.String()))
	p.SetSelection(2, 0, 2, 5)
	p.ScrollBy(10)
	topBefore := p.LineText(p.ViewportTopAbsRow())
	p.Resize(20, 6)
	if _, _, _, _, ok := p.SelectionBounds(); ok {
		t.Fatalf("expected active selection cleared on dimension change")
	}
	topAfter := p.LineText(p.ViewportTopAbsRow())
	if !strings.Contains(topAfter, strings.Fields(topBefore)[0]+" "+strings.Fields(topBefore)[1]) {
		t.Fatalf("narrowing resize lost text anchor: before=%q after=%q", topBefore, topAfter)
	}
}

func TestScrollbackRingEvictionShiftsSelection(t *testing.T) {
	p := vt.New(vt.Options{Cols: 40, Rows: 4, ScrollbackLines: 6})
	defer func() { _ = p.Close() }()

	for i := 0; i < 10; i++ {
		_, _ = fmt.Fprintf(p, "row-%02d\r\n", i)
	}
	p.SetSelection(3, 0, 5, 3)
	// Push 2 more lines -> ring evicts 2 oldest rows; selection shifts up by 2.
	_, _ = p.Write([]byte("new-a\r\nnew-b\r\n"))
	r0, _, r1, _, ok := p.SelectionBounds()
	if !ok || r0 != 1 || r1 != 3 {
		t.Fatalf("shifted selection = (%d,%d,%v), want (1,3,true)", r0, r1, ok)
	}
	// Evict past selection -> cleared.
	for i := 0; i < 10; i++ {
		_, _ = fmt.Fprintf(p, "drop-%02d\r\n", i)
	}
	if _, _, _, _, ok = p.SelectionBounds(); ok {
		t.Fatalf("expected selection cleared once evicted off ring")
	}
}

func TestDirectPlacementMarginsAndAltScreenScroll(t *testing.T) {
	sink := &recordingSink{nextID: 20}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	// Alt screen with DECSTBM [2..6] and DECLRMM [5..30].
	_, _ = p.Write([]byte("\x1b[?1049h\x1b[2;6r\x1b[?69h\x1b[5;30s"))
	_, _ = p.Write([]byte("\x1b[4;10H\x1b_Ga=T,f=100,i=9,c=2,r=2,C=1;AAAA\x1b\\"))
	if dp := p.DirectPlacementsSnapshot(); len(dp) != 1 || dp[0].Row != 3 {
		t.Fatalf("expected alt placement at row 3, got %+v", dp)
	}
	// Move to bottom margin and linefeed -> scrolls placement up.
	_, _ = p.Write([]byte("\x1b[6;10H\n"))
	if dp := p.DirectPlacementsSnapshot(); len(dp) != 1 || dp[0].Row != 2 {
		t.Fatalf("expected scrolled alt placement at row 2, got %+v", dp)
	}
	// IL at row 2 shifts down; DL shifts up.
	_, _ = p.Write([]byte("\x1b[2;10H\x1b[1L"))
	if dp := p.DirectPlacementsSnapshot(); len(dp) != 1 || dp[0].Row != 3 {
		t.Fatalf("expected IL shift to row 3, got %+v", dp)
	}
	_, _ = p.Write([]byte("\x1b[2;10H\x1b[1M"))
	if dp := p.DirectPlacementsSnapshot(); len(dp) != 1 || dp[0].Row != 2 {
		t.Fatalf("expected DL shift to row 2, got %+v", dp)
	}
	// RIS clears all graphics & direct placements.
	_, _ = p.Write([]byte("\x1bc"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("expected RIS to clear direct placements")
	}
}
