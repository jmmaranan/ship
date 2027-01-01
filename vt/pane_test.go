package vt_test

import (
	"bytes"
	"image/color"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

func collectReplies(t *testing.T, p *vt.PaneVT) (replyCh <-chan []byte, all func() []byte) {
	t.Helper()
	var mu sync.Mutex
	var buf bytes.Buffer
	ch := make(chan []byte, 32)
	p.DrainReplies(func(b []byte) {
		mu.Lock()
		buf.Write(b)
		mu.Unlock()
		select {
		case ch <- b:
		default:
		}
	})
	return ch, func() []byte {
		mu.Lock()
		defer mu.Unlock()
		return bytes.Clone(buf.Bytes())
	}
}

func waitForReplyContains(t *testing.T, getAll func() []byte, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(string(getAll()), want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for reply containing %q; got %q", want, string(getAll()))
}

func TestPaneVTRepliesSeparatedFromHumanInput(t *testing.T) {
	pal := ship.Palette{
		Text:   color.RGBA{R: 0xcd, G: 0xd6, B: 0xf4, A: 0xff},
		Bg:     color.RGBA{R: 0x1e, G: 0x1e, B: 0x2e, A: 0xff},
		Accent: color.RGBA{R: 0x89, G: 0xb4, B: 0xfa, A: 0xff},
	}
	disp := vt.DisplayFromPalette(&pal, 9, 18)
	p := vt.New(vt.Options{Cols: 80, Rows: 24, Palette: &pal, Display: &disp})
	defer func() { _ = p.Close() }()

	_, getAll := collectReplies(t, p)

	// Human input encoders must never write into DrainReplies.
	if out := p.EncodeKey(uv.KeyPressEvent{Code: 'a', Text: "a"}); string(out) != "a" {
		t.Fatalf("EncodeKey('a') = %q, want 'a'", out)
	}
	if out := p.EncodePaste("hello"); string(out) != "hello" {
		t.Fatalf("EncodePaste = %q, want 'hello'", out)
	}
	if out := p.EncodeMouse(uv.MouseClickEvent{Button: uv.MouseLeft}, 1, 1); out != nil {
		t.Fatalf("EncodeMouse without mode = %q, want nil", out)
	}
	if out := p.EncodeFocus(true); out != nil {
		t.Fatalf("EncodeFocus without mode = %q, want nil", out)
	}
	time.Sleep(20 * time.Millisecond)
	if len(getAll()) != 0 {
		t.Fatalf("human input leaked into DrainReplies: %q", getAll())
	}

	// Automatic queries must flow through DrainReplies.
	_, _ = p.Write([]byte("\x1b[c\x1b[5n\x1b]10;?\x07\x1b]11;?\x07\x1b]12;?\x07\x1b[?u\x1b[?2031h\x1b[?2048h"))
	waitForReplyContains(t, getAll, "\x1b[?0u")
	waitForReplyContains(t, getAll, "10;rgb:")
	waitForReplyContains(t, getAll, "11;rgb:")
	waitForReplyContains(t, getAll, "12;rgb:")
	waitForReplyContains(t, getAll, "0n")
	waitForReplyContains(t, getAll, "\x1b[48;")
	if !p.ColorSchemeUpdatesEnabled() || !p.InBandResizeEnabled() {
		t.Fatalf("expected ?2031h and ?2048h mirrored")
	}
}

func TestPaneVTResizePreservesScrollOffset(t *testing.T) {
	p := vt.New(vt.Options{Cols: 40, Rows: 5, ScrollbackLines: 200})
	defer func() { _ = p.Close() }()

	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("line ")
		b.WriteString(string(rune('A' + i%26)))
		b.WriteByte(' ')
		b.WriteString(strings.Repeat("x", 10))
		b.WriteString("\r\n")
	}
	_, _ = p.Write([]byte(b.String()))
	p.ScrollBy(12)
	topBefore := p.LineText(p.ViewportTopAbsRow())
	p.Resize(50, 6)
	topAfter := p.LineText(p.ViewportTopAbsRow())
	if !strings.Contains(topAfter, strings.TrimSpace(topBefore[:8])) {
		t.Fatalf("anchored resize shifted top line: before=%q after=%q", topBefore, topAfter)
	}
	if !p.ScrollToBottom() || p.ScrollOffset() != 0 {
		t.Fatalf("ScrollToBottom failed, offset=%d", p.ScrollOffset())
	}
}

func TestPaneVTEagerRepliesAndSlowCallbackAndUnlockedSink(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	// Emit query BEFORE DrainReplies is attached — eager pipe reader must buffer it.
	_, _ = p.Write([]byte("\x1b[?u"))
	time.Sleep(15 * time.Millisecond)

	// Stalled onReply callback must not block Write or Close.
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	p.DrainReplies(func([]byte) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected eager buffered reply delivered after DrainReplies attach")
	}
	doneWrite := make(chan struct{})
	go func() {
		_, _ = p.Write([]byte("after-stall\x1b[c"))
		close(doneWrite)
	}()
	select {
	case <-doneWrite:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("Write blocked behind stalled onReply callback")
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close blocked or failed: %v", err)
	}
	close(release)
}

func TestPaneVTGraphicsCallbacksOutsideLock(t *testing.T) {
	var p *vt.PaneVT
	sink := &callbackSink{onSend: func() {
		// Calling PaneVT methods here would deadlock if p.mu were held.
		_ = p.RenderGen()
		_ = p.GraphicsSnapshot()
	}}
	p = vt.New(vt.Options{Cols: 80, Rows: 24, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()
	p.SetGraphicsReplyHandler(func([]byte) {
		_ = p.ContentGen()
	})
	_, _ = p.Write([]byte("\x1b_Ga=T,U=1,f=100,i=5,p=1,c=1,r=1;AAAA\x1b\\"))
	if !sink.called {
		t.Fatalf("expected SendGraphics callback called")
	}
}

type callbackSink struct {
	called bool
	onSend func()
}

func (s *callbackSink) AllocHostID() uint32 { return 77 }
func (s *callbackSink) SendGraphics(vt.HostGraphicBatch) {
	s.called = true
	if s.onSend != nil {
		s.onSend()
	}
}

func TestPaneVTFreezeGuardAndCollapseHold(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 80, Rows: 24, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	var dense strings.Builder
	for i := 0; i < 18; i++ {
		dense.WriteString("transcript row content here\r\n")
	}
	_, _ = p.Write([]byte(dense.String()))

	if !p.FreezeForResize() || !p.IsFrozen() {
		t.Fatalf("FreezeForResize should snapshot non-empty dense grid")
	}
	// Simulate Ink/React post-resize collapse down to 1 prompt line.
	_, _ = p.Write([]byte("\x1b[2J\x1b[H> "))
	if !p.IsFrozen() || !p.IsCollapseHolding() {
		t.Fatalf("expected collapse hold to retain pre-resize snapshot")
	}
	// Dense redraw releases freeze automatically.
	_, _ = p.Write([]byte("\x1b[2J\x1b[H" + dense.String()))
	if p.IsFrozen() || p.IsCollapseHolding() {
		t.Fatalf("expected dense redraw to release collapse hold")
	}

	// Pending resize holds until pending window expires or FlushSync fires.
	p.FreezeForPendingResize(100, 30)
	if !p.IsFrozen() {
		t.Fatalf("expected pending resize freeze")
	}
	if !p.FlushSync() || p.IsFrozen() {
		t.Fatalf("FlushSync should clear freeze")
	}

	// Attach hold holds blank until FlushSync.
	p.BeginAttachHold()
	_, _ = p.Write([]byte("history line\r\n"))
	if !p.IsFrozen() {
		t.Fatalf("expected attach hold to remain frozen during replay")
	}
	p.UnfreezeViewport()
	if p.IsFrozen() {
		t.Fatalf("expected UnfreezeViewport to release attach hold")
	}
}

func TestPaneVTReplacementPaintAndREPUTF8(t *testing.T) {
	p := vt.New(vt.Options{Cols: 40, Rows: 10})
	defer func() { _ = p.Close() }()

	// Replacement paint bracket across split chunks + win32-input-mode stripping.
	_, _ = p.Write([]byte("\x18\x1b[!p"))
	_, _ = p.Write([]byte("hello\x1b[?9001h\x1b[?9001l"))
	if !strings.Contains(p.LineText(0), "hello") {
		t.Fatalf("line 0 = %q, want 'hello'", p.LineText(0))
	}

	// REP (CSI Pn b) after 3-byte UTF-8 box-drawing rune U+2500.
	_, _ = p.Write([]byte("\x1b[2;1H─\x1b[5b"))
	want := strings.Repeat("─", 6)
	if got := p.LineText(1); got != want {
		t.Fatalf("REP UTF-8 line 1 = %q, want %q", got, want)
	}
}

func TestPaneVTMetadataAndConcurrentClose(t *testing.T) {
	p := vt.New(vt.Options{Cols: 80, Rows: 24})
	_, _ = p.Write([]byte("\x1b]0;my-title\x07\x1b]7;file:///tmp/ws\x07\a"))
	if p.Title() != "my-title" {
		t.Fatalf("Title = %q, want my-title", p.Title())
	}
	if p.ReportedCwd() != "file:///tmp/ws" {
		t.Fatalf("ReportedCwd = %q, want file:///tmp/ws", p.ReportedCwd())
	}
	if !p.ConsumeBell() || p.ConsumeBell() {
		t.Fatalf("expected ConsumeBell true once then false")
	}

	p.DrainReplies(func([]byte) {})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			dst := uv.NewScreenBuffer(80, 24)
			for j := 0; j < 20; j++ {
				if id%2 == 0 {
					_, _ = p.Write([]byte("x\x1b[c"))
				} else {
					_ = p.Blit(&dst, dst.Bounds(), vt.BlitOptions{})
				}
			}
		}(i)
	}
	time.Sleep(5 * time.Millisecond)
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("idempotent Close: %v", err)
	}
	wg.Wait()
}
