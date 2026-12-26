package vt_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship/vt"
)

func TestB1MultiChunkRedrawAndRepeatedResizeDedup(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 60, Rows: 30, ScrollbackLines: 1000, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	// Populate 200 lines (171 in scrollback, 29+1 visible).
	var hist strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&hist, "hist-row-%03d\r\n", i)
	}
	_, _ = p.Write([]byte(hist.String()))
	beforeSB := p.ScrollbackLen()

	// Resize, clear, then deliver redraw in two chunks (first chunk releases freeze).
	p.ResizeWithFreeze(62, 30)
	_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H"))
	var part1, part2 strings.Builder
	for i := 0; i < 15; i++ {
		fmt.Fprintf(&part1, "hist-row-%03d\r\n", i)
	}
	for i := 15; i < 200; i++ {
		fmt.Fprintf(&part2, "hist-row-%03d\r\n", i)
	}
	_, _ = p.Write([]byte(part1.String()))
	_, _ = p.Write([]byte(part2.String()))
	if p.ScrollbackLen() > beforeSB+5 {
		t.Fatalf("multi-chunk redraw doubled scrollback: got %d, before=%d", p.ScrollbackLen(), beforeSB)
	}

	// Follow-up 2J+3J inside the 1.5s sbGuardUntil window must still preserve scrollback.
	now = now.Add(50 * time.Millisecond)
	savedSB := p.ScrollbackLen()
	_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H"))
	if p.ScrollbackLen() < savedSB {
		t.Fatalf("follow-up 2J+3J inside sbGuardUntil cleared scrollback: got %d, want >= %d", p.ScrollbackLen(), savedSB)
	}
}

func TestB1RepeatedClippedScreenResizesNoDuplicates(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 40, Rows: 10, ScrollbackLines: 200, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	var screen strings.Builder
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&screen, "screen-line-%02d", i)
		if i < 9 {
			screen.WriteString("\r\n")
		}
	}
	_, _ = p.Write([]byte(screen.String()))
	if p.ScrollbackLen() != 0 {
		t.Fatalf("expected 0 scrollback initially, got %d", p.ScrollbackLen())
	}
	for r := 0; r < 5; r++ {
		now = now.Add(10 * time.Millisecond)
		p.Resize(40+r+1, 10)
		_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + screen.String()))
	}
	if p.ScrollbackLen() != 0 {
		t.Fatalf("5x repeated resize + 2J+3J duplicated screen into scrollback: got %d lines", p.ScrollbackLen())
	}
}

func TestB1SoftWrapPreservedAcrossCSI3JDedup(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 12, Rows: 4, ScrollbackLines: 100, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("WRAPTOKEN_ABCDEFGHIJ\r\nline1\r\nline2\r\nline3\r\nline4\r\n"))
	p.Resize(12, 4)
	_, _ = p.Write([]byte("\x1b[3J"))
	// Second CSI 3 J triggers suffix trim on scrollback containing soft-wrapped row.
	_, _ = p.Write([]byte("dup-a\r\ndup-b\r\ndup-c\r\n\x1b[3J"))
	matches := p.Search("WRAPTOKEN_ABCDEF")
	if len(matches) != 1 || matches[0].EndAbsRow <= matches[0].AbsRow {
		t.Fatalf("expected soft-wrapped search match preserved after suffix trim, got %+v", matches)
	}
	got := p.ExtractSelection(matches[0].AbsRow, matches[0].StartCol, matches[0].EndAbsRow, matches[0].EndCol, false)
	if strings.Contains(got, "\n") || got != "WRAPTOKEN_ABCDEF" {
		t.Fatalf("soft-wrap ExtractSelection after suffix trim = %q", got)
	}

	// Prefix trim via full-history re-emit also preserves soft-wrap flags.
	_, _ = p.Write([]byte("WRAPTOKEN_ABCDEFGHIJ\r\nline1\r\nline2\r\nline3\r\nline4\r\n"))
	if m2 := p.Search("WRAPTOKEN_ABCDEF"); len(m2) == 0 || m2[0].EndAbsRow <= m2[0].AbsRow {
		t.Fatalf("expected soft-wrapped match preserved after prefix trim, got %+v", m2)
	}
}

func TestB2RepaintPreservesKittyImagesWhileAppRISReleases(t *testing.T) {
	sink := &recordingSink{nextID: 50}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=T,U=1,f=100,i=7,c=2,r=2;AAAA\x1b\\"))
	before := len(sink.snapshot())
	// Internal repaint (\x18\x1b[!p -> emits \x18\x1bc\x1b[!p) must NOT release retained images.
	_, _ = p.Write([]byte("\x18\x1b[!p\x1b[2J\x1b[Hok\x1b[?9001l"))
	for _, b := range sink.snapshot()[before:] {
		if b.Delete {
			t.Fatalf("internal repaint emitted unexpected delete batch: %q", b.Data)
		}
	}
	if gs := p.GraphicsSnapshot(); gs == nil {
		t.Fatalf("expected virtual GraphicsSnapshot preserved across repaint")
	} else if hid, ok := gs.LookupHostID(7, 0); !ok || hid != 50 {
		t.Fatalf("LookupHostID(7,0) = (%d,%v), want (50,true)", hid, ok)
	}
	if !p.RehydrateHostGraphics() {
		t.Fatalf("expected RehydrateHostGraphics() == true after repaint")
	}

	// Genuine app-sent ESC c (RIS) MUST emit d=I and wipe retained images.
	beforeRIS := len(sink.snapshot())
	_, _ = p.Write([]byte("\x1bc"))
	sawDel := false
	for _, b := range sink.snapshot()[beforeRIS:] {
		if b.Delete && strings.Contains(string(b.Data), "d=I") {
			sawDel = true
		}
	}
	if !sawDel || p.GraphicsSnapshot() != nil {
		t.Fatalf("genuine app RIS should release all images and emit d=I")
	}
}

func TestB3GraphemeSafeChunkBoundaryPlaceholderAndEmoji(t *testing.T) {
	p := vt.New(vt.Options{Cols: 60, Rows: 30})
	defer func() { _ = p.Close() }()

	// 60x30 U+10EEEE + 2 combining diacritics (~14,400 bytes, no ASCII between cells).
	cell := string([]rune{0x10eeee, 0x0305, 0x030d})
	var grid strings.Builder
	for r := 0; r < 30; r++ {
		for c := 0; c < 60; c++ {
			grid.WriteString(cell)
		}
	}
	_, _ = p.Write([]byte(grid.String()))
	p.WithViewportRead(func(v *vt.ViewportView) {
		for y := 0; y < 30; y++ {
			for x := 0; x < 60; x++ {
				got := v.CellAt(x, y).Content
				if got != cell {
					t.Fatalf("placeholder cell (%d,%d) damaged: got %x, want %x", x, y, []rune(got), []rune(cell))
				}
			}
		}
	})

	// 4096+-byte buffer of flags (no ASCII) in a single Write.
	p2 := vt.New(vt.Options{Cols: 80, Rows: 40})
	defer func() { _ = p2.Close() }()
	flag := "🇺🇸"
	flags := strings.Repeat(flag, 600) // 4800 bytes
	_, _ = p2.Write([]byte(flags))
	p2.WithViewportRead(func(v *vt.ViewportView) {
		for x := 0; x < 80; x += 2 {
			if got := v.CellAt(x, 0).Content; got != flag {
				t.Fatalf("flag cell (%d,0) damaged: got %q, want %q", x, got, flag)
			}
		}
	})
}

func TestB4FlushSyncNoFreezeAndEmptySyncDirect(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	sink := &recordingSink{nextID: 100}
	p := vt.New(vt.Options{
		Cols:          40,
		Rows:          10,
		KittyGraphics: true,
		GraphicsSink:  sink,
		Now:           func() time.Time { return now },
	})
	defer func() { _ = p.Close() }()

	// Open Mode 2026 when 0 direct placements exist, then place an image inside sync.
	_, _ = p.Write([]byte("\x1b[?2026h\x1b[1;1H\x1b_Ga=T,f=100,i=1,c=2,r=2,C=1;AAAA\x1b\\"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 0 {
		t.Fatalf("expected empty syncDirect snapshot while ?2026h open, got %+v", dps)
	}
	rgBefore := p.RenderGen()
	now = now.Add(2 * time.Second)
	// No freeze is active; FlushSync must still return true and bump RenderGen once.
	if !p.FlushSync() {
		t.Fatalf("FlushSync must return true on timed-out Mode 2026 even without freeze")
	}
	if p.RenderGen() != rgBefore+1 {
		t.Fatalf("expected RenderGen incremented by 1, got %d -> %d", rgBefore, p.RenderGen())
	}
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 {
		t.Fatalf("expected new direct placement visible after sync flush, got %+v", dps)
	}
}

func TestB6KittyMediaChunkReuseNoReply(t *testing.T) {
	sink := &recordingSink{nextID: 200}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })

	// B6a: t=f and t=t rejected with ENOTSUP in both a=q and a=t; unknown t=x -> EINVAL.
	_, _ = p.Write([]byte("\x1b_Ga=q,i=1,t=f;L2V0Yy9wYXNzd2Q=\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=t,i=2,t=t;L3RtcC9mb28=\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=q,i=3,t=x;AAAA\x1b\\"))
	if !strings.Contains(replies[0], "ENOTSUP") || !strings.Contains(replies[1], "ENOTSUP") || !strings.Contains(replies[2], "EINVAL") {
		t.Fatalf("unexpected medium replies: %v", replies)
	}

	// B6b: chunked a=f > 4096 bytes strips stale m=1 and preserves r= on continuation chunks.
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=10;AAAA\x1b\\"))
	bigB64 := strings.Repeat("A", 5000)
	beforeAnim := len(sink.snapshot())
	_, _ = p.Write([]byte("\x1b_Ga=f,i=10,r=3,m=1;" + bigB64[:2500] + "\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Gm=0;" + bigB64[2500:] + "\x1b\\"))
	var animOut strings.Builder
	for _, b := range sink.snapshot()[beforeAnim:] {
		animOut.Write(b.Data)
	}
	parts := strings.Split(animOut.String(), "\x1b\\")
	if len(parts) < 3 || !strings.Contains(parts[0], "m=1;") || !strings.Contains(parts[1], "r=3,m=0;") {
		t.Fatalf("expected chunked a=f with r=3 on continuation, got %q", animOut.String())
	}

	// B6c: reusing i=10 emits d=I for old hostID.
	beforeReuse := len(sink.snapshot())
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=10;BBBB\x1b\\"))
	sawOldDel := false
	for _, b := range sink.snapshot()[beforeReuse:] {
		if b.Delete && strings.Contains(string(b.Data), "d=I") {
			sawOldDel = true
		}
	}
	if !sawOldDel {
		t.Fatalf("reusing i=10 must emit d=I for previous host image")
	}

	// B6d: a=d emits ZERO client replies.
	repliesBefore := len(replies)
	_, _ = p.Write([]byte("\x1b_Ga=d,d=I,i=10\x1b\\"))
	if len(replies) != repliesBefore {
		t.Fatalf("a=d must not emit replies, got %v", replies[repliesBefore:])
	}
}

func TestB6PlacementDedupAndPositionalDelete(t *testing.T) {
	sink := &recordingSink{nextID: 250}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=11;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b[2;2H\x1b_Ga=p,i=11,p=4,c=2,r=2,z=7,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b[3;3H\x1b_Ga=p,i=11,p=4,c=2,r=2,z=7,C=1\x1b\\"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 2 {
		t.Fatalf("re-placing same (i=11,p=4) must overwrite in place, got %+v", dps)
	}
	_, _ = p.Write([]byte("\x1b_Ga=d,d=z,z=7\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("d=z without i= should delete matching z=7 placement")
	}
	_, _ = p.Write([]byte("\x1b[2;2H\x1b_Ga=p,i=11,p=5,c=2,r=2,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b[2;2H\x1b_Ga=d,d=c\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("d=c without i= should delete placement covering cursor")
	}
	_, _ = p.Write([]byte("\x1b[2;2H\x1b_Ga=p,i=11,p=6,c=2,r=2,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=d,d=p,x=2,y=2\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("d=p without i= should delete placement covering (2,2)")
	}
}

func TestDirectPlacementDriftSplitOSCMarginAndAltWrap(t *testing.T) {
	sink := &recordingSink{nextID: 300}
	p := vt.New(vt.Options{Cols: 10, Rows: 6, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b[?1049h\x1b[2;2H\x1b_Ga=T,f=100,i=1,c=2,r=2,C=1;AAAA\x1b\\"))
	// Split OSC title containing '\n' across two Writes must NOT shift direct placement.
	_, _ = p.Write([]byte("\x1b]0;part1"))
	_, _ = p.Write([]byte("\npart2\x07"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 1 {
		t.Fatalf("split OSC containing LF shifted direct placement: %+v", dps)
	}
	// Mid-write margin change + LF must apply margins before LF.
	_, _ = p.Write([]byte("\x1b[1;4r\x1b[4;1H\n"))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 0 {
		t.Fatalf("mid-write DECSTBM + LF shifted placement to %+v, want row 0", dps)
	}
	// Reset margins and autowrap on bottom row of alt screen -> shifts placement up.
	_, _ = p.Write([]byte("\x1b_Ga=d,d=a\x1b\\\x1b[1;6r\x1b[2;2H\x1b_Ga=p,i=1,p=9,c=2,r=2,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b[6;1H" + strings.Repeat("X", 15)))
	if dps := p.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 0 {
		t.Fatalf("alt-screen autowrap should shift placement row 1->0, got %+v", dps)
	}
}
