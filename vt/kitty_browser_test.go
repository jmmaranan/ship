package vt_test

import (
	"encoding/base64"
	"fmt"
	"image/color"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship/vt"
)

func TestLiveParserCursorDuringSync2026AndFuzz(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 40, Rows: 16, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=1;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b[1;1H\x1b[?2026h\x1b[6;12H\x1b_Ga=p,i=1,p=1,c=2,r=1,C=1\x1b\\"))
	p.WithViewportRead(func(v *vt.ViewportView) {
		if v.Cursor.X != 0 || v.Cursor.Y != 0 {
			t.Fatalf("frozen viewport cursor drifted during ?2026h: got (%d,%d), want (0,0)", v.Cursor.X, v.Cursor.Y)
		}
	})
	_, _ = p.Write([]byte("\x1b[?2026l"))
	if snap := p.DirectPlacementsSnapshot(); len(snap) != 1 || snap[0].Col != 11 || snap[0].Row != 5 {
		t.Fatalf("placement during ?2026h landed at %+v, want (11,5)", snap)
	}

	// cvt's setAltScreenMode(true) clears and homes alt-screen cursor to (0,0) for ?47h/?1047h/?1049h.
	_, _ = p.Write([]byte("\x1b[?2026h\x1b[8;15H\x1b[?1049h\x1b_Ga=p,i=1,p=2,c=2,r=1,C=1\x1b\\\x1b[?2026l"))
	if !hasPlacementAt(p.DirectPlacementsSnapshot(), 2, 1, 0, 0) {
		t.Fatalf("AltScreen(true) during ?2026h must home live cursor to (0,0): %+v", p.DirectPlacementsSnapshot())
	}

	runCursorSyncFuzz(t, p, 400)
}

func hasPlacementAt(dps []vt.DirectPlacement, pid uint32, screen, col, row int) bool {
	for i := range dps {
		dp := &dps[i]
		if dp.PlacementID == pid && (screen < 0 || dp.Screen == screen) && dp.Col == col && dp.Row == row {
			return true
		}
	}
	return false
}

func runCursorSyncFuzz(t *testing.T, p *vt.PaneVT, iters int) {
	t.Helper()
	rng := rand.New(rand.NewPCG(42, 7)) //nolint:gosec // G404: deterministic fuzz seed
	inAlt := true
	cur := uv.Position{}
	for i := 0; i < iters; i++ {
		if i%25 == 0 {
			_, _ = p.Write([]byte("\x1bc\x1b_Ga=t,f=100,i=1;AAAA\x1b\\"))
			inAlt = false
			cur = uv.Position{}
		}
		if i%17 == 0 {
			nw, nh := 30+rng.IntN(20), 10+rng.IntN(12)
			p.Resize(nw, nh)
			cur.X = min(cur.X, nw-1)
			cur.Y = min(cur.Y, nh-1)
		}
		cols, rows := p.Size()
		var buf strings.Builder
		buf.WriteString("\x1b[?2026h")
		switch rng.IntN(4) {
		case 0:
			// Switch alt screen without explicit CUP: must land at (0,0) on enter.
			if !inAlt {
				buf.WriteString("\x1b[?1049h")
				inAlt = true
				cur = uv.Position{}
			} else {
				cur.X = rng.IntN(cols)
				cur.Y = rng.IntN(rows)
				fmt.Fprintf(&buf, "\x1b[%d;%dH", cur.Y+1, cur.X+1)
			}
		case 1:
			cur.X = rng.IntN(cols)
			cur.Y = rng.IntN(rows)
			fmt.Fprintf(&buf, "\x1b[%d;%dH", cur.Y+1, cur.X+1)
		default:
			if inAlt {
				buf.WriteString("\x1b[?1049l\x1b[?1049h")
				cur = uv.Position{}
			} else {
				cur.X = rng.IntN(cols)
				cur.Y = rng.IntN(rows)
				fmt.Fprintf(&buf, "\x1b[%d;%dH", cur.Y+1, cur.X+1)
			}
		}
		pid := uint32(10 + i)
		fmt.Fprintf(&buf, "\x1b_Ga=p,i=1,p=%d,c=1,r=1,C=1\x1b\\\x1b[?2026l", pid)
		_, _ = p.Write([]byte(buf.String()))
		if !hasPlacementAt(p.DirectPlacementsSnapshot(), pid, -1, cur.X, cur.Y) {
			t.Fatalf("fuzz iter %d (alt=%v): placement pid=%d want (%d,%d), got %+v", i, inAlt, pid, cur.X, cur.Y, p.DirectPlacementsSnapshot())
		}
	}
}

func TestNaturalPlacementAndOffsetResolution(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 80, Rows: 24, CellPxW: 10, CellPxH: 20, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	// Transmit 25x35 image (with s=/v=) and place naturally with X=6, Y=8 (no c=/r=).
	_, _ = p.Write([]byte("\x1b[1;1H\x1b_Ga=T,f=32,s=25,v=35,i=7,X=6,Y=8,C=1;AAAA\x1b\\"))
	snap := p.DirectPlacementsSnapshot()
	if len(snap) != 1 {
		t.Fatalf("expected 1 placement, got %d", len(snap))
	}
	dp := snap[0]
	if !dp.Natural {
		t.Fatalf("expected Natural=true when c=0 and r=0")
	}
	// (6+25+9)/10 = 4 cols, (8+35+19)/20 = 3 rows.
	if dp.Cols != 4 || dp.Rows != 3 {
		t.Fatalf("offset-aware natural cells = (%d,%d), want (4,3)", dp.Cols, dp.Rows)
	}
	putSeq := string(vt.AppendHostDirectPutSeq(nil, &dp))
	if strings.Contains(putSeq, ",c=") || strings.Contains(putSeq, ",r=") {
		t.Fatalf("AppendHostDirectPutSeq must omit c=/r= for Natural placement: %q", putSeq)
	}
	if !strings.Contains(putSeq, ",X=6") || !strings.Contains(putSeq, ",Y=8") {
		t.Fatalf("AppendHostDirectPutSeq missing X/Y offsets: %q", putSeq)
	}
}

func TestRetentionBudgetAndPlacedProtection(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 80, Rows: 24, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	// Retain 220 direct tiles (exceeds old 64 cap, well under new 1024 cap).
	for i := 1; i <= 220; i++ {
		_, _ = fmt.Fprintf(p, "\x1b_Ga=T,f=100,i=%d,c=1,r=1,C=1;AAAA\x1b\\", i)
	}
	if got := len(p.DirectPlacementsSnapshot()); got != 220 {
		t.Fatalf("expected 220 live placements retained, got %d", got)
	}

	// Fill remaining slots up to 1024 with unplaced images (transmit-only a=t).
	for i := 221; i <= 1024; i++ {
		_, _ = fmt.Fprintf(p, "\x1b_Ga=t,f=100,i=%d;AAAA\x1b\\", i)
	}
	// Adding one more should evict unplaced image 221, NOT placed image 1!
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=1025;AAAA\x1b\\"))
	foundPlaced1 := false
	for _, dp := range p.DirectPlacementsSnapshot() {
		if dp.ImageID == 1 {
			foundPlaced1 = true
			break
		}
	}
	if !foundPlaced1 {
		t.Fatalf("LRU evicted placed image 1 instead of unplaced image 221")
	}
}

func TestSyncAlignedGraphicsAndUploadCancellation(t *testing.T) {
	sink := &recordingSink{nextID: 50}
	p := vt.New(vt.Options{Cols: 80, Rows: 24, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })

	// Start ?2026h, transmit image 10 (reply must be immediate, batch must be held!).
	_, _ = p.Write([]byte("\x1b[?2026h\x1b_Ga=t,f=100,i=10;AAAA\x1b\\"))
	if len(sink.snapshot()) != 0 {
		t.Fatalf("expected transmit batch held while ?2026h active, got %d batches", len(sink.snapshot()))
	}
	if len(replies) != 1 || !strings.Contains(replies[0], "OK") {
		t.Fatalf("expected immediate OK reply during ?2026h, got %v", replies)
	}

	// Delete image 10 inside the same ?2026h frame -> cancels pending upload cleanly!
	_, _ = p.Write([]byte("\x1b_Ga=d,d=I,i=10\x1b\\\x1b[?2026l"))
	if len(sink.snapshot()) != 0 {
		t.Fatalf("expected canceled upload to emit 0 batches to host, got %+v", sink.snapshot())
	}

	// Verify stable SynthID assigned when PlacementID == 0.
	_, _ = p.Write([]byte("\x1b_Ga=T,f=100,i=20,c=2,r=1,C=1;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=T,f=100,i=21,c=2,r=1,C=1;AAAA\x1b\\"))
	snap := p.DirectPlacementsSnapshot()
	if len(snap) != 2 || snap[0].SynthID == 0 || snap[1].SynthID == 0 || snap[0].SynthID == snap[1].SynthID {
		t.Fatalf("expected distinct non-zero SynthIDs, got %+v", snap)
	}
}

func TestShmHardLinkTwoViewersAndDeadPIDSweep(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux /dev/shm hard-link test")
	}
	srcName := fmt.Sprintf("ship-vt-hl-%d", time.Now().UnixNano())
	payload := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1}, make([]byte, 16)...)
	if err := vt.CreateLocalShmProbe(srcName, payload); err != nil {
		t.Skipf("cannot create /dev/shm test object: %v", err)
	}
	t.Cleanup(func() { _ = vt.CleanupDroppedShm(srcName) })

	sink1 := &recordingSink{nextID: 100}
	sink2 := &recordingSink{nextID: 200}
	v1 := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink1})
	v2 := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink2})
	defer func() { _ = v1.Close(); _ = v2.Close() }()
	v1.SetGraphicsShmEnabled(true)
	v2.SetGraphicsShmEnabled(true)

	enc := base64.StdEncoding.EncodeToString([]byte(srcName))
	_, _ = v1.Write([]byte("\x1b_Ga=t,t=s,f=100,i=1;" + enc + "\x1b\\"))
	_, _ = v2.Write([]byte("\x1b_Ga=t,t=s,f=100,i=1;" + enc + "\x1b\\"))

	b1 := sink1.snapshot()
	b2 := sink2.snapshot()
	if len(b1) == 0 || len(b2) == 0 || b1[0].HostShmName == "" || b2[0].HostShmName == "" {
		t.Fatalf("expected private hard-link names on both viewers: b1=%+v b2=%+v", b1, b2)
	}
	if b1[0].HostShmName == b2[0].HostShmName || b1[0].HostShmName == srcName {
		t.Fatalf("expected distinct private hard-links: v1=%q v2=%q src=%q", b1[0].HostShmName, b2[0].HostShmName, srcName)
	}
	t.Cleanup(func() {
		_ = vt.CleanupDroppedShm(b1[0].HostShmName)
		_ = vt.CleanupDroppedShm(b2[0].HostShmName)
	})

	// Unlinking Viewer 1's link must leave source & Viewer 2's link intact!
	if err := vt.CleanupDroppedShm(b1[0].HostShmName); err != nil {
		t.Fatalf("unlink v1 link: %v", err)
	}
	if _, err := os.Stat("/dev/shm/" + b2[0].HostShmName); err != nil {
		t.Fatalf("viewer 2 hard-link vanished after viewer 1 unlinked: %v", err)
	}

	// Dead PID sweep removes dead ship-k-* and ship-shm-probe-* while preserving own PID.
	deadClone := "ship-k-999999-1"
	deadProbe := "ship-shm-probe-999999-1"
	_ = vt.CreateLocalShmProbe(deadClone, []byte("x"))
	_ = vt.CreateLocalShmProbe(deadProbe, []byte("x"))
	swept := vt.SweepDeadShmFiles()
	if swept < 2 {
		t.Fatalf("expected SweepDeadShmFiles to remove >=2 dead-PID files, removed %d", swept)
	}
	if _, err := os.Stat("/dev/shm/" + b2[0].HostShmName); err != nil {
		t.Fatalf("SweepDeadShmFiles removed live self-PID link: %v", err)
	}
}

func TestMousePixelEncodingAndHorizontalWheel(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24, CellPxW: 9, CellPxH: 18})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b[?1003h\x1b[?1016h"))
	if !p.MousePixelEnabled() {
		t.Fatalf("expected MousePixelEnabled true under ?1003h + ?1016h")
	}
	click := uv.MouseClickEvent{X: 0, Y: 0, Button: uv.MouseLeft}
	if got := string(p.EncodeMousePixel(click, 13, 25)); got != "\x1b[<0;14;26M" {
		t.Fatalf("EncodeMousePixel(13,25) = %q, want ESC[<0;14;26M", got)
	}
	wl := uv.MouseWheelEvent{Button: uv.MouseWheelLeft}
	wr := uv.MouseWheelEvent{Button: uv.MouseWheelRight}
	if got := string(p.EncodeMousePixel(wl, 5, 10)); !strings.Contains(got, "<66;6;11M") {
		t.Fatalf("horizontal wheel left = %q", got)
	}
	if got := string(p.EncodeMousePixel(wr, 5, 10)); !strings.Contains(got, "<67;6;11M") {
		t.Fatalf("horizontal wheel right = %q", got)
	}

	// Fallback to cell coords when ?1016l + ?1006h.
	_, _ = p.Write([]byte("\x1b[?1016l\x1b[?1006h"))
	if p.MousePixelEnabled() {
		t.Fatalf("expected MousePixelEnabled false under ?1006h")
	}
	if got := string(p.EncodeMousePixel(click, 18, 36)); got != "\x1b[<0;3;3M" {
		t.Fatalf("cell fallback = %q, want ESC[<0;3;3M", got)
	}
}

func TestProtocolCompletenessSOAndTmpAndChunkAbortAndDeleteIPAndU1(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()
	p.SetGraphicsShmEnabled(true)

	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })

	// Local t=t temp file with tty-graphics-protocol marker, S=4, O=2 -> unlinked after read.
	tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("tty-graphics-protocol-test-%d", time.Now().UnixNano()))
	if err := os.WriteFile(tmpPath, []byte("xxABCDyy"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(tmpPath) })
	encTmp := base64.StdEncoding.EncodeToString([]byte(tmpPath))
	_, _ = p.Write([]byte("\x1b_Ga=t,t=t,f=32,s=1,v=1,i=5,O=2,S=4;" + encTmp + "\x1b\\"))
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatalf("expected local t=t temp file unlinked after read")
	}

	// Non-marker temp path rejected; t=f rejected ENOTSUP.
	encBad := base64.StdEncoding.EncodeToString([]byte(filepath.Join(os.TempDir(), "plain.png")))
	_, _ = p.Write([]byte("\x1b_Ga=q,t=t,i=6;" + encBad + "\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=q,t=f,i=7;L2V0Yy9wYXNzd2Q=\x1b\\"))
	if !strings.Contains(replies[len(replies)-2], "EINVAL") || !strings.Contains(replies[len(replies)-1], "ENOTSUP") {
		t.Fatalf("unexpected t=t/t=f replies: %v", replies)
	}

	// Stale chunked upload aborted cleanly when non-continuation command arrives.
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=30,m=1;AA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=q,t=d,i=31;AAAA\x1b\\"))
	if got := replies[len(replies)-1]; !strings.Contains(got, "i=31;OK") {
		t.Fatalf("expected non-continuation command to abort stale upload and reply OK: %q", got)
	}

	// d=I,i=40,p=1 keeps image while p=2 remains; d=I,i=40,p=2 frees image.
	assertDeleteIPAndU1(t, p, sink)
}

func assertDeleteIPAndU1(t *testing.T, p *vt.PaneVT, sink *recordingSink) {
	t.Helper()
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=40;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=p,i=40,p=1,c=2,r=1,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=p,i=40,p=2,c=2,r=1,C=1\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=d,d=I,i=40,p=1\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 1 || p.DirectPlacementsSnapshot()[0].PlacementID != 2 {
		t.Fatalf("expected p=2 to survive d=I,i=40,p=1: %+v", p.DirectPlacementsSnapshot())
	}
	if !p.RehydrateHostGraphics() {
		t.Fatalf("expected image 40 retained while placement p=2 exists")
	}
	_, _ = p.Write([]byte("\x1b_Ga=d,d=I,i=40,p=2\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("expected no placements after deleting p=2")
	}

	// U=1 preserves x/y/w/h/X/Y/z and Blit protects Fg from DimInactive/selection/search overlays.
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=41;AAAA\x1b\\"))
	beforeVirt := len(sink.snapshot())
	_, _ = p.Write([]byte("\x1b_Ga=p,U=1,i=41,p=9,c=2,r=1,x=1,y=2,w=3,h=4,X=5,Y=6,z=-2\x1b\\"))
	virtSeq := string(sink.snapshot()[beforeVirt].Data)
	for _, want := range []string{"U=1", "x=1", "y=2", "w=3", "h=4", "X=5", "Y=6", "z=-2"} {
		if !strings.Contains(virtSeq, want) {
			t.Fatalf("virtual a=p missing %q in %q", want, virtSeq)
		}
	}

	// Blit protects U=1 cell Fg from overlays (and supports ansi.BasicColor + 3rd diacritic MSB).
	ph := string([]rune{vt.KittyPlaceholderRune, vt.KittyDiacritics[0], vt.KittyDiacritics[0]})
	_, _ = p.Write([]byte("\x1b[1;1H\x1b[31m" + ph))
	p.SetSelection(0, 0, 0, 5)
	buf := uv.NewScreenBuffer(10, 4)
	m := vt.SearchMatch{AbsRow: 0, StartCol: 0, EndCol: 1}
	p.Blit(buf, buf.Bounds(), vt.BlitOptions{DimInactive: true, ActiveMatch: &m})
	cell := buf.CellAt(0, 0)
	if cell == nil || cell.Style.Attrs&(uv.AttrFaint|uv.AttrReverse) != 0 {
		t.Fatalf("expected U=1 placeholder protected from DimInactive/selection attrs: %+v", cell)
	}
	if _, ok := cell.Style.Fg.(color.RGBA); ok {
		r, g, b, _ := cell.Style.Fg.RGBA()
		if r>>8 == 0x1E && g>>8 == 0x1E && b>>8 == 0x2E {
			t.Fatalf("search overlay corrupted U=1 placeholder Fg: %#v", cell.Style.Fg)
		}
	}
	_ = ansi.BasicColor(1)
}
