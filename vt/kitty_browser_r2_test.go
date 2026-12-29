package vt_test

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

func TestR2DirectDeleteThenPutAndVirtualOrder(t *testing.T) {
	sink := &recordingSink{nextID: 10}
	p := vt.New(vt.Options{Cols: 40, Rows: 12, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=1;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=p,i=1,p=1,c=2,r=2,C=1\x1b\\"))
	gen1 := p.DirectPlacementsSnapshot()[0].Gen
	if gen1 == 0 {
		t.Fatalf("expected non-zero DirectPlacement.Gen")
	}

	// Same-frame direct delete+re-put (d=i, d=a, positional) must NOT emit Delete:true placement APCs,
	// and must bump DirectPlacement.Gen so tui re-emits a=p.
	for _, delCmd := range []string{
		"\x1b_Ga=d,d=i,i=1,p=1\x1b\\",
		"\x1b_Ga=d,d=a\x1b\\",
		"\x1b[1;1H\x1b_Ga=d,d=c\x1b\\",
	} {
		before := len(sink.snapshot())
		_, _ = p.Write([]byte("\x1b[?2026h" + delCmd + "\x1b_Ga=p,i=1,p=1,c=2,r=2,C=1\x1b\\\x1b[?2026l"))
		for _, b := range sink.snapshot()[before:] {
			if b.Delete {
				t.Fatalf("direct delete %q unexpectedly emitted Delete:true batch: %q", delCmd, string(b.Data))
			}
		}
		snap := p.DirectPlacementsSnapshot()
		if len(snap) != 1 || snap[0].Gen <= gen1 {
			t.Fatalf("after %q + re-put: want Gen > %d, got %+v", delCmd, gen1, snap)
		}
		gen1 = snap[0].Gen
	}

	// U=1 virtual delete emits Delete:false (into preGfxBytes) to stay ordered before a=p,U=1.
	_, _ = p.Write([]byte("\x1b_Ga=p,U=1,i=1,p=5,c=2,r=1\x1b\\"))
	beforeVirt := len(sink.snapshot())
	_, _ = p.Write([]byte("\x1b_Ga=d,d=i,i=1,p=5\x1b\\\x1b_Ga=p,U=1,i=1,p=5,c=2,r=1\x1b\\"))
	batches := sink.snapshot()[beforeVirt:]
	if len(batches) < 2 || batches[0].Delete || !strings.Contains(string(batches[0].Data), "d=i") {
		t.Fatalf("expected U=1 virtual delete with Delete:false before put, got %+v", batches)
	}
	if !strings.Contains(string(batches[1].Data), "a=p,U=1") {
		t.Fatalf("expected U=1 re-put after delete, got %+v", batches)
	}
}

func TestR2ChunkedAnimationFrameContinuations(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=10;AAAA\x1b\\"))
	before := len(sink.snapshot())
	// Repeated a=f,i=10,r=3 on continuation chunks must NOT abort the upload!
	_, _ = p.Write([]byte("\x1b_Ga=f,i=10,r=3,m=1;QUFC\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=f,i=10,r=3,m=1;Q0RE\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=f,i=10,r=3,m=0;RUZG\x1b\\"))
	batches := sink.snapshot()[before:]
	if len(batches) != 1 || !strings.Contains(string(batches[0].Data), "QUFCQ0RERUZG") {
		t.Fatalf("expected assembled chunked a=f payload QUFCQ0RERUZG, got %+v", batches)
	}

	// Different image ID aborts stale chunk upload.
	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=20,m=1;AA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=q,t=d,i=21;AAAA\x1b\\"))
	if len(replies) == 0 || !strings.Contains(replies[len(replies)-1], "i=21;OK") {
		t.Fatalf("expected different command to abort stale chunk upload: %v", replies)
	}
}

func TestR2DeleteAllPreservesQueuedImageDeletes(t *testing.T) {
	sink := &recordingSink{nextID: 100}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=1;AAAA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=2;AAAA\x1b\\"))

	// Inside ?2026h, delete image 1 (queued Delete:true) then issue d=A (clears image 2).
	// Both hostID=100 and hostID=101 must be deleted on flush!
	before := len(sink.snapshot())
	_, _ = p.Write([]byte("\x1b[?2026h\x1b_Ga=d,d=I,i=1\x1b\\\x1b_Ga=d,d=A\x1b\\\x1b[?2026l"))
	var joined strings.Builder
	for _, b := range sink.snapshot()[before:] {
		if b.Delete {
			joined.Write(b.Data)
		}
	}
	got := joined.String()
	if !strings.Contains(got, "d=I,i=100") || !strings.Contains(got, "d=I,i=101") {
		t.Fatalf("d=A lost queued d=I delete batch: %q", got)
	}
}

func TestR2SyncTimeoutFlushesHeldBatchesAndEscCAndShmOverflow(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Unix(1000, 0).UnixNano())
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{
		Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink,
		Now: func() time.Time { return time.Unix(0, clock.Load()) },
	})
	defer func() { _ = p.Close() }()
	p.SetGraphicsShmEnabled(true)

	// Sync timeout flushes held batches.
	_, _ = p.Write([]byte("\x1b[?2026h\x1b_Ga=t,f=100,i=1;AAAA\x1b\\"))
	if len(sink.snapshot()) != 0 {
		t.Fatalf("batch should be held during ?2026h")
	}
	clock.Add(int64(2 * time.Second))
	if !p.ExpireTimers() || len(sink.snapshot()) != 1 {
		t.Fatalf("expected ExpireTimers to flush held ?2026h batch, got %d batches", len(sink.snapshot()))
	}

	// ESC c resets live cursor to (0,0) on both screens during ?2026h.
	_, _ = p.Write([]byte("\x1b[?2026h\x1b[6;9H\x1bc\x1b_Ga=t,f=100,i=2;AAAA\x1b\\\x1b_Ga=p,i=2,p=1,c=1,r=1,C=1\x1b\\\x1b[?2026l"))
	if !hasPlacementAt(p.DirectPlacementsSnapshot(), 1, 0, 0, 0) {
		t.Fatalf("ESC c did not reset liveCur to (0,0): %+v", p.DirectPlacementsSnapshot())
	}

	// t=t outside os.TempDir() rejected.
	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })
	outside := base64.StdEncoding.EncodeToString([]byte("/var/tty-graphics-protocol-evil.png"))
	_, _ = p.Write([]byte("\x1b_Ga=q,t=t,i=5;" + outside + "\x1b\\"))
	if len(replies) == 0 || !strings.Contains(replies[len(replies)-1], "EINVAL") {
		t.Fatalf("expected t=t outside TempDir rejected with EINVAL, got %v", replies)
	}

	// U=1 3rd diacritic MSB + BasicColor remap verified.
	hiID := uint32(0x01000001)
	_, _ = fmt.Fprintf(p, "\x1b_Ga=T,U=1,f=100,i=%d,p=1,c=1,r=1;AAAA\x1b\\", hiID)
	ph := string([]rune{vt.KittyPlaceholderRune, vt.KittyDiacritics[0], vt.KittyDiacritics[0], vt.KittyDiacritics[1]})
	_, _ = p.Write([]byte("\x1b[1;1H\x1b[31m" + ph)) // ansi.BasicColor(1) | (1<<24) == 0x01000001
	buf := uv.NewScreenBuffer(4, 2)
	p.Blit(buf, buf.Bounds(), vt.BlitOptions{})
	cell := buf.CellAt(0, 0)
	wantHostID := sink.snapshot()[len(sink.snapshot())-1].HostID
	r, g, b, _ := cell.Style.Fg.RGBA()
	gotID := ((r >> 8) << 16) | ((g >> 8) << 8) | (b >> 8)
	if gotID != wantHostID {
		t.Fatalf("U=1 MSB+BasicColor remap got hostID=%d, want %d", gotID, wantHostID)
	}
	if ids := p.GraphicsSnapshot().HostIDs(); len(ids) == 0 {
		t.Fatalf("expected GraphicsSnapshot.HostIDs() non-empty")
	}
}

func TestR2ShmOverflowAndCleanupOwnHostShm(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux /dev/shm test")
	}
	src := fmt.Sprintf("ship-vt-r2-%d", time.Now().UnixNano())
	if err := vt.CreateLocalShmProbe(src, make([]byte, 32)); err != nil {
		t.Skipf("cannot create /dev/shm object: %v", err)
	}
	t.Cleanup(func() { _ = vt.CleanupDroppedShm(src) })

	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 20, Rows: 8, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()
	p.SetGraphicsShmEnabled(true)

	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })
	enc := base64.StdEncoding.EncodeToString([]byte(src))
	// O=math.MaxInt64, S=1 must NOT wrap around int64 addition!
	_, _ = p.Write([]byte("\x1b_Ga=t,t=s,f=32,s=1,v=1,i=1,O=9223372036854775807,S=1;" + enc + "\x1b\\"))
	if len(replies) == 0 || !strings.Contains(replies[len(replies)-1], "EINVAL") {
		t.Fatalf("expected int64 overflow O=/S= rejected with EINVAL, got %v", replies)
	}

	// Valid O=4, S=16 forwards S=16 and O=4 and creates own ship-k-<pid>-* link.
	_, _ = p.Write([]byte("\x1b_Ga=t,t=s,f=32,s=2,v=2,i=2,O=4,S=16;" + enc + "\x1b\\"))
	seq := string(sink.snapshot()[len(sink.snapshot())-1].Data)
	if !strings.Contains(seq, "S=16") || !strings.Contains(seq, "O=4") {
		t.Fatalf("expected S=16 and O=4 forwarded in %q", seq)
	}
	ownLink := sink.snapshot()[len(sink.snapshot())-1].HostShmName
	if ownLink == "" {
		t.Fatalf("expected HostShmName on Linux t=s batch")
	}
	removed := vt.CleanupOwnHostShm()
	if removed == 0 {
		t.Fatalf("expected CleanupOwnHostShm to remove own link %q", ownLink)
	}
	if _, err := os.Stat(filepath.Join(string(os.PathSeparator)+"dev", "shm", ownLink)); !os.IsNotExist(err) {
		t.Fatalf("own link %q still exists after CleanupOwnHostShm", ownLink)
	}
}

func TestR2CancelPendingUploadDropsAnimAndVirtualFollowUps(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 20, Rows: 8, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	// Upload + animation frame + delete in a single Write must leave zero orphaned a=f batches.
	_, _ = p.Write([]byte(
		"\x1b_Ga=t,f=100,i=1;AAAA\x1b\\" +
			"\x1b_Ga=f,f=100,i=1,r=2;BBBB\x1b\\" +
			"\x1b_Ga=d,d=I,i=1\x1b\\",
	))
	if got := sink.snapshot(); len(got) != 0 {
		t.Fatalf("expected canceled upload + a=f to emit 0 batches, got %+v", got)
	}

	// Upload + U=1 virtual placement + delete in a single Write must leave zero orphaned a=p batches.
	_, _ = p.Write([]byte(
		"\x1b_Ga=t,f=100,i=2;AAAA\x1b\\" +
			"\x1b_Ga=p,U=1,i=2,p=1,c=2,r=2\x1b\\" +
			"\x1b_Ga=d,d=I,i=2\x1b\\",
	))
	if got := sink.snapshot(); len(got) != 0 {
		t.Fatalf("expected canceled upload + a=p,U=1 to emit 0 batches, got %+v", got)
	}
}

func TestR2FlushedUploadFollowUpThenDeleteEmitsHostDelete(t *testing.T) {
	hasDeleteFor := func(batches []vt.HostGraphicBatch, hostID uint32) bool {
		want := fmt.Sprintf("a=d,d=I,i=%d,q=2", hostID)
		for _, b := range batches {
			if b.Delete && strings.Contains(string(b.Data), want) {
				return true
			}
		}
		return false
	}

	cases := []struct {
		name     string
		upload   string
		followUp string
		remove   string
	}{
		{
			name:     "virtual_put_then_delete",
			upload:   "\x1b_Ga=t,f=100,i=1;AAAA\x1b\\",
			followUp: "\x1b_Ga=p,U=1,i=1,p=1,c=2,r=1\x1b\\",
			remove:   "\x1b_Ga=d,d=I,i=1\x1b\\",
		},
		{
			name:     "virtual_del_then_reupload",
			upload:   "\x1b_Ga=T,U=1,f=100,i=2,p=1,c=2,r=1;AAAA\x1b\\",
			followUp: "\x1b_Ga=d,d=i,i=2,p=1\x1b\\",
			remove:   "\x1b_Ga=T,U=1,f=100,i=2,p=1,c=2,r=1;BBBB\x1b\\",
		},
		{
			name:     "anim_frame_then_delete",
			upload:   "\x1b_Ga=t,f=100,i=3;AAAA\x1b\\",
			followUp: "\x1b_Ga=f,f=100,i=3,r=2;BBBB\x1b\\",
			remove:   "\x1b_Ga=d,d=I,i=3\x1b\\",
		},
		{
			name:     "anim_control_then_delete",
			upload:   "\x1b_Ga=t,f=100,i=4;AAAA\x1b\\",
			followUp: "\x1b_Ga=a,i=4,s=3\x1b\\",
			remove:   "\x1b_Ga=d,d=I,i=4\x1b\\",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink := &recordingSink{nextID: 50}
			p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
			defer func() { _ = p.Close() }()

			// Flush the upload FIRST in its own Write (simulating already delivered to host).
			_, _ = p.Write([]byte(tc.upload))
			up := sink.snapshot()
			if len(up) == 0 || up[0].HostID == 0 || up[0].PayloadBytes <= 0 {
				t.Fatalf("expected flushed upload with HostID>0 and PayloadBytes>0, got %+v", up)
			}
			priorHostID := up[0].HostID

			// Now send follow-up + delete/replace together inside ?2026h..l.
			// dropPendingForHost must drop the follow-up WITHOUT canceling host d=I!
			before := len(sink.snapshot())
			_, _ = p.Write([]byte("\x1b[?2026h" + tc.followUp + tc.remove + "\x1b[?2026l"))
			if !hasDeleteFor(sink.snapshot()[before:], priorHostID) {
				t.Fatalf("missing host d=I for prior hostID=%d in %+v", priorHostID, sink.snapshot()[before:])
			}
		})
	}
}

func TestR2ChunkContinuationMismatchKeys(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=10;AAAA\x1b\\"))
	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })

	interrupts := []struct {
		name string
		seq  string
		want string
	}{
		{"action_mismatch", "\x1b_Ga=q,t=d,i=10;AAAA\x1b\\", "i=10;OK"},
		{"image_id_mismatch", "\x1b_Ga=t,f=100,i=11;AAAA\x1b\\", "i=11;OK"},
		{"format_key_f", "\x1b_Ga=t,f=100,i=10;BBBB\x1b\\", "i=10;OK"},
		{"width_key_s", "\x1b_Ga=t,s=1,i=10;BBBB\x1b\\", "i=10;OK"},
		{"height_key_v", "\x1b_Ga=t,v=1,i=10;BBBB\x1b\\", "i=10;OK"},
		{"medium_key_t", "\x1b_Ga=t,t=d,i=10;BBBB\x1b\\", "i=10;OK"},
	}
	for _, tc := range interrupts {
		t.Run(tc.name, func(t *testing.T) {
			before := len(replies)
			// Open a stale chunked upload for a=t, i=10, then interrupt with tc.seq.
			_, _ = p.Write([]byte("\x1b_Ga=t,f=100,i=10,m=1;QQ\x1b\\"))
			_, _ = p.Write([]byte(tc.seq))
			if len(replies) <= before || !strings.Contains(replies[len(replies)-1], tc.want) {
				t.Fatalf("interrupt %q did not start fresh command: replies=%v", tc.name, replies[before:])
			}
		})
	}
}

func TestR2LiveCurResyncOnEscCAndResizeDuringSync2026(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 30, Rows: 12, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b[?2026h\x1b[10;25H\x1b_Ga=t,f=100,i=1;AAAA\x1b\\\x1bc\x1b_Ga=t,f=100,i=1;AAAA\x1b\\\x1b_Ga=p,i=1,p=1,c=1,r=1,C=1\x1b\\\x1b[?2026l"))
	if snap := p.DirectPlacementsSnapshot(); len(snap) != 1 || snap[0].Col != 0 || snap[0].Row != 0 {
		t.Fatalf("ESC c during ?2026h did not reset liveCur to (0,0): %+v", snap)
	}

	// Move cursor to (24,9), enter ?2026h, resize down to 12x5, then place -> must clamp inside 12x5.
	_, _ = p.Write([]byte("\x1b[10;25H\x1b[?2026h"))
	p.Resize(12, 5)
	_, _ = p.Write([]byte("\x1b_Ga=p,i=1,p=2,c=1,r=1,C=1\x1b\\\x1b[?2026l"))
	found := false
	for _, dp := range p.DirectPlacementsSnapshot() {
		if dp.PlacementID == 2 {
			found = true
			if dp.Col < 0 || dp.Col >= 12 || dp.Row < 0 || dp.Row >= 5 {
				t.Fatalf("Resize during ?2026h left liveCur out of bounds: (%d,%d)", dp.Col, dp.Row)
			}
		}
	}
	if !found {
		t.Fatalf("placement p=2 missing after Resize during ?2026h")
	}
}
