package vt_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmmaranan/ship/vt"
)

type recordingSink struct {
	mu      sync.Mutex
	nextID  uint32
	batches []vt.HostGraphicBatch
}

func (s *recordingSink) AllocHostID() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nextID == 0 {
		s.nextID = 100
	}
	id := s.nextID
	s.nextID++
	return id
}

func (s *recordingSink) SendGraphics(batch vt.HostGraphicBatch) { //nolint:gocritic // hugeParam: vt.GraphicsSink interface signature
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, batch)
}

func (s *recordingSink) snapshot() []vt.HostGraphicBatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]vt.HostGraphicBatch, len(s.batches))
	copy(out, s.batches)
	return out
}

func TestKittyGraphicsVirtualDirectChunkedAndDelete(t *testing.T) {
	sink := &recordingSink{nextID: 500}
	p := vt.New(vt.Options{Cols: 80, Rows: 24, KittyGraphics: true, GraphicsSink: sink})
	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) {
		replies = append(replies, string(b))
	})

	// Chunked upload m=1..m=0 for paneID=11, direct placement (each chunk is its own APC ... ST).
	_, _ = p.Write([]byte("\x1b_Ga=T,f=100,i=11,c=4,r=2,m=1;AA\x1b\\"))
	_, _ = p.Write([]byte("\x1b_Gm=0;AA\x1b\\"))
	if snap := p.DirectPlacementsSnapshot(); len(snap) != 1 || snap[0].HostID != 500 {
		t.Fatalf("expected 1 direct placement hostID=500, got %+v", snap)
	}

	// Scroll up shifts direct placement.
	_, _ = p.Write([]byte("\x1b[1S"))
	if snap := p.DirectPlacementsSnapshot(); len(snap) != 1 || snap[0].Row != -1 {
		t.Fatalf("expected scrolled direct placement at row -1, got %+v", snap)
	}

	// Virtual placement a=p,U=1 on image 11.
	_, _ = p.Write([]byte("\x1b_Ga=p,U=1,i=11,p=3,c=2,r=2\x1b\\"))
	if gs := p.GraphicsSnapshot(); gs == nil {
		t.Fatalf("expected non-nil GraphicsSnapshot")
	} else if hid, ok := gs.LookupHostID(11, 3); !ok || hid != 500 {
		t.Fatalf("LookupHostID(11,3) = (%d,%v), want (500,true)", hid, ok)
	}

	// Rehydrate re-emits retained image upload.
	before := len(sink.snapshot())
	if !p.RehydrateHostGraphics() || len(sink.snapshot()) <= before {
		t.Fatalf("RehydrateHostGraphics did not re-emit")
	}

	// Direct put & delete helpers produce valid APC sequences.
	assertDirectHostSeqs(t)

	// Delete image via d=I.
	_, _ = p.Write([]byte("\x1b_Ga=d,d=I,i=11\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("expected direct placements cleared after d=I")
	}
	if len(replies) == 0 || !strings.Contains(replies[0], "OK") {
		t.Fatalf("expected OK graphics replies, got %v", replies)
	}
	_ = p.Close()
}

func assertDirectHostSeqs(t *testing.T) {
	t.Helper()
	putSeq := string(vt.AppendHostDirectPutSeq(nil, &vt.DirectPlacement{HostID: 500, PlacementID: 3, Cols: 2, Rows: 2, Z: -1}))
	if !strings.Contains(putSeq, "a=p") || !strings.Contains(putSeq, "i=500") || !strings.Contains(putSeq, "z=-1") {
		t.Fatalf("unexpected direct put seq: %q", putSeq)
	}
	delSeq := string(vt.AppendHostDeleteSeq(nil, 500))
	if !strings.Contains(delSeq, "d=I,i=500") {
		t.Fatalf("unexpected delete seq: %q", delSeq)
	}
}

func TestKittyGraphicsDisabledDropsQuietly(t *testing.T) {
	sink := &recordingSink{nextID: 1}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: false, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("\x1b_Ga=T,f=100,i=1;AAAA\x1b\\"))
	if len(sink.snapshot()) != 0 || p.GraphicsSnapshot() != nil || len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("disabled graphics should emit and retain nothing")
	}
}

func TestKittyDiacriticsCodec(t *testing.T) {
	if !vt.IsKittyPlaceholder("\U0010EEEE\u0305") {
		t.Fatalf("expected IsKittyPlaceholder true")
	}
	if vt.IsKittyPlaceholder("A") {
		t.Fatalf("expected IsKittyPlaceholder false")
	}
	in := string([]rune{vt.KittyPlaceholderRune, vt.KittyDiacritics[2], vt.KittyDiacritics[4]})
	r, c, msb := vt.DecodeKittyPlaceholder(in)
	if r != 2 || c != 4 || msb != -1 {
		t.Fatalf("DecodeKittyPlaceholder = (%d,%d,%d), want (2,4,-1)", r, c, msb)
	}
	out := vt.ReplaceKittyPlaceholderIDMSB(in, 0x05010203)
	_, _, newMSB := vt.DecodeKittyPlaceholder(out)
	if newMSB != 5 {
		t.Fatalf("expected replaced MSB=5, got %d", newMSB)
	}
}

func TestKittyShmValidationAndSecurity(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux /dev/shm test")
	}
	probeName := fmt.Sprintf("ship-vt-test-%d", time.Now().UnixNano())
	// Minimal PNG signature + IHDR (1x1).
	var pngBuf bytes.Buffer
	pngBuf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	pngBuf.Write([]byte{0, 0, 0, 13, 'I', 'H', 'D', 'R'})
	pngBuf.Write([]byte{0, 0, 0, 1, 0, 0, 0, 1})
	if err := vt.CreateLocalShmProbe(probeName, pngBuf.Bytes()); err != nil {
		t.Skipf("unable to create /dev/shm probe in this environment: %v", err)
	}
	t.Cleanup(func() { _ = vt.CleanupDroppedShm(probeName) })

	// Path traversal rejected.
	if err := vt.CleanupDroppedShm("../passwd"); err == nil {
		t.Fatalf("expected traversal rejection")
	}
	// Symlink in /dev/shm rejected.
	symName := probeName + "-sym"
	symPath := "/dev/shm/" + symName
	if err := os.Symlink("/etc/hosts", symPath); err == nil {
		t.Cleanup(func() { _ = os.Remove(symPath) })
		if cerr := vt.CleanupDroppedShm(symName); cerr == nil {
			t.Fatalf("expected symlink shm rejection")
		}
	}

	sink := &recordingSink{nextID: 700}
	p := vt.New(vt.Options{Cols: 80, Rows: 24, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()
	p.SetGraphicsShmEnabled(true)

	queryName := probeName + "-q"
	if err := vt.CreateLocalShmProbe(queryName, pngBuf.Bytes()); err != nil {
		t.Fatalf("create query shm probe: %v", err)
	}
	t.Cleanup(func() { _ = vt.CleanupDroppedShm(queryName) })

	encodedQuery := base64.StdEncoding.EncodeToString([]byte(queryName))
	var reply string
	p.SetGraphicsReplyHandler(func(b []byte) { reply = string(b) })
	_, _ = p.Write([]byte("\x1b_Ga=q,t=s,i=1;" + encodedQuery + "\x1b\\"))
	if !strings.Contains(reply, "OK") {
		t.Fatalf("shm query reply = %q, want OK", reply)
	}
	if _, err := os.Stat("/dev/shm/" + queryName); !os.IsNotExist(err) {
		t.Fatalf("a=q,t=s left /dev/shm/%s behind (stat err=%v)", queryName, err)
	}

	encoded := base64.StdEncoding.EncodeToString([]byte(probeName))
	_, _ = p.Write([]byte("\x1b_Ga=t,t=s,f=100,i=2;" + encoded + "\x1b\\"))
	if len(sink.snapshot()) == 0 {
		t.Fatalf("expected transmitted shm batch")
	}
	// Under P1-6/P1-7 Option A, RehydrateHostGraphics re-emits t=s via a private
	// hard-link while the source shm object exists, and skips cleanly after shm_unlink.
	beforeRehydrate := len(sink.snapshot())
	if !p.RehydrateHostGraphics() {
		t.Fatalf("expected shm image to rehydrate while shm object exists")
	}
	rehydBatch := sink.snapshot()[beforeRehydrate]
	gotRehyd := string(rehydBatch.Data)
	if !strings.Contains(gotRehyd, "t=s") {
		t.Fatalf("expected t=s rehydration while shm exists, got %q", gotRehyd)
	}
	if rehydBatch.HostShmName != "" {
		t.Cleanup(func() { _ = vt.CleanupDroppedShm(rehydBatch.HostShmName) })
	}
	_ = vt.CleanupDroppedShm(probeName)
	if p.RehydrateHostGraphics() {
		t.Fatalf("expected shm rehydration to skip cleanly after source shm_unlink (zero-copy P1-6)")
	}
}

func TestKittyProtocolConformanceAndChunkingAndDeletes(t *testing.T) {
	sink := &recordingSink{nextID: 800}
	p := vt.New(vt.Options{Cols: 80, Rows: 24, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	var replies []string
	p.SetGraphicsReplyHandler(func(b []byte) { replies = append(replies, string(b)) })

	// Omitted a= defaults to 't' (transmit-only, zero direct placements).
	_, _ = p.Write([]byte("\x1b_Gf=100,i=4;AAAA\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("omitted a= must default to transmit-only")
	}
	// No reply when both i=0 and I=0.
	beforeReplies := len(replies)
	_, _ = p.Write([]byte("\x1b_Gf=100;AAAA\x1b\\"))
	if len(replies) != beforeReplies {
		t.Fatalf("expected reply suppressed when i=0 and I=0, got %v", replies[beforeReplies:])
	}
	// I= image number reply includes I=<n>.
	_, _ = p.Write([]byte("\x1b_Gf=100,I=42;AAAA\x1b\\"))
	if got := replies[len(replies)-1]; !strings.Contains(got, "I=42") {
		t.Fatalf("expected I=42 in reply, got %q", got)
	}

	// Outbound base64 > 4096 bytes chunked into m=1 .. m=0.
	big := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1, 2, 3}, 1600)) // 6400 chars
	_, _ = p.Write([]byte("\x1b_Ga=t,f=32,s=1,v=1,i=50;" + big + "\x1b\\"))
	batches := sink.snapshot()
	last := string(batches[len(batches)-1].Data)
	if !strings.Contains(last, "m=1;") || !strings.Contains(last, "\x1b_Gm=0;") {
		t.Fatalf("expected outbound >4096B chunked with m=1..m=0")
	}

	// Lowercase d=a deletes placements only; image 50 stays retained for rehydration.
	_, _ = p.Write([]byte("\x1b_Ga=p,i=50,p=1,c=2,r=2,C=1\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 1 {
		t.Fatalf("expected placement created")
	}
	_, _ = p.Write([]byte("\x1b_Ga=d,d=a\x1b\\"))
	if len(p.DirectPlacementsSnapshot()) != 0 {
		t.Fatalf("expected placement removed by d=a")
	}
	if !p.RehydrateHostGraphics() {
		t.Fatalf("lowercase d=a must retain images for rehydration")
	}
	// Uppercase d=A removes images and placements.
	_, _ = p.Write([]byte("\x1b_Ga=d,d=A\x1b\\"))
	if p.RehydrateHostGraphics() {
		t.Fatalf("uppercase d=A must free all retained images")
	}
}

func TestKittyEvictionAndVirtualRehydrateAndCursorAdvance(t *testing.T) {
	sink := &recordingSink{nextID: 1000}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	// Direct a=T with C!=1 advances cursor; C=1 does not.
	_, _ = p.Write([]byte("\x1b[1;1H\x1b_Ga=T,f=100,i=1,c=3,r=2;AAAA\x1b\\"))
	p.WithViewportRead(func(v *vt.ViewportView) {
		if v.Cursor.X == 0 && v.Cursor.Y == 0 {
			t.Fatalf("expected cursor to advance after direct a=T without C=1")
		}
	})

	// Virtual U=1 preserves cols/rows/placementID on RehydrateHostGraphics.
	_, _ = p.Write([]byte("\x1b_Ga=T,U=1,f=100,i=2,p=7,c=5,r=3;AAAA\x1b\\"))
	before := len(sink.snapshot())
	if !p.RehydrateHostGraphics() {
		t.Fatalf("expected RehydrateHostGraphics true")
	}
	joined := ""
	for _, b := range sink.snapshot()[before:] {
		joined += string(b.Data)
	}
	if !strings.Contains(joined, "U=1,p=7,c=5,r=3") {
		t.Fatalf("rehydrated virtual sequence missing U=1,p=7,c=5,r=3: %q", joined)
	}

	// Exceeding 1024 retained images emits delete batch for evicted image.
	var sawEvictDelete bool
	beforeEv := len(sink.snapshot())
	for i := 10; i < 1040; i++ {
		_, _ = fmt.Fprintf(p, "\x1b_Ga=t,f=100,i=%d;AAAA\x1b\\", i)
	}
	for _, b := range sink.snapshot()[beforeEv:] {
		if b.Delete {
			sawEvictDelete = true
			break
		}
	}
	if !sawEvictDelete {
		t.Fatalf("expected eviction delete batch when exceeding 1024 retained images")
	}
}
