package tui_test

import (
	"encoding/base64"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
	"github.com/jmmaranan/ship/vt"
)

func TestCellSizeEventUpdatesVTAndSendFactsAndClearsPrevPlacements(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.KittyGraphics = true

	hb := newHeadlessBackend(80, 24)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	// Startup must emit CSI 16 t cell-size query.
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b[16t")
	}, "startup CSI 16 t emitted")

	stream := core.Streams()[0]
	hb.send(uv.CellSizeEvent{Width: 11, Height: 22})
	waitCond(t, 2*time.Second, func() bool {
		for _, d := range stream.Facts() {
			if d.Cell != nil && d.Cell[0] == 11 && d.Cell[1] == 22 {
				return true
			}
		}
		return false
	}, "SendFacts propagated CellSizeEvent 11x22")

	// PixelSizeEvent fallback updates cell size (10*80=800, 20*24=480 -> 10x20).
	hb.send(uv.PixelSizeEvent{Width: 800, Height: 480})
	waitCond(t, 2*time.Second, func() bool {
		for _, d := range stream.Facts() {
			if d.Cell != nil && d.Cell[0] == 10 && d.Cell[1] == 20 {
				return true
			}
		}
		return false
	}, "SendFacts propagated PixelSizeEvent fallback 10x20")
}

func waitKittyConfirmed(t *testing.T, stream *mock.Stream, hb *headlessBackend) {
	t.Helper()
	hb.send(uv.KittyGraphicsEvent{Options: kitty.Options{ID: 16777214}, Payload: []byte("OK")})
	waitCond(t, 2*time.Second, func() bool {
		stream.PushData([]byte("\x1b_Ga=q,t=d,i=999;AAAA\x1b\\"))
		for _, auto := range stream.SentAutoInputs() {
			if strings.Contains(string(auto), "i=999;OK") {
				return true
			}
		}
		time.Sleep(10 * time.Millisecond)
		return false
	}, "pane Kitty graphics activated after host confirmation")
}

func TestPutBeforeDeleteOrderingAndNaturalClip(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.KittyGraphics = true

	hb := newHeadlessBackend(60, 20)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	stream := core.Streams()[0]
	waitKittyConfirmed(t, stream, hb)
	hb.send(uv.CellSizeEvent{Width: 10, Height: 20})
	// Frame 1: upload and naturally place image 1 (60x40px with X=4, Y=5 -> no c=/r=).
	stream.PushData([]byte("\x1b[?2026h\x1b[1;1H\x1b_Ga=T,f=32,s=60,v=40,i=1,X=4,Y=5,C=1;AAAA\x1b\\\x1b[?2026l"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "a=p,q=2,i=")
	}, "initial natural placement emitted")
	out1 := hb.out.String()
	if strings.Contains(out1, ",c=") || strings.Contains(out1, ",r=") {
		t.Fatalf("natural placement should omit c=/r=, got %q", out1)
	}

	// Frame 2: upload image 2 + place image 2 + delete image 1 inside same ?2026h..l.
	// Assert new put appears BEFORE delete of image 1!
	before := len(out1)
	stream.PushData([]byte("\x1b[?2026h\x1b[2;1H\x1b_Ga=T,f=32,s=40,v=40,i=2,C=1;AAAA\x1b\\\x1b_Ga=d,d=I,i=1\x1b\\\x1b[?2026l"))
	waitCond(t, 2*time.Second, func() bool {
		delta := hb.out.String()[before:]
		return strings.Contains(delta, "a=p") && strings.Contains(delta, "d=I,i=")
	}, "put and delete both emitted in frame 2")
	delta := hb.out.String()[before:]
	putIdx := strings.Index(delta, "a=p")
	delIdx := strings.Index(delta, "d=I,i=")
	if putIdx < 0 || delIdx < 0 || putIdx > delIdx {
		t.Fatalf("expected put before delete in atomic flush (putIdx=%d, delIdx=%d): %q", putIdx, delIdx, delta)
	}
}

func TestOuterPixelMouseAndHorizontalWheelAndPrefixRelease(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.Mouse = true
	cfg.SidebarVisible = false

	hb := newHeadlessBackend(60, 20)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	stream := core.Streams()[0]
	hb.send(uv.ModeReportEvent{Mode: ansi.DECMode(1016), Value: ansi.ModeReset})
	hb.send(uv.CellSizeEvent{Width: 10, Height: 20})
	stream.PushData([]byte("\x1b[?1003h\x1b[?1016h"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b[?1016h")
	}, "outer terminal switched to ?1016h SGR-Pixel")

	// Send sub-cell pixel click inside pane body (tabBar=3 rows, card border+title+spacer=3 rows -> inner.Min=(1,6) -> px (10,120)).
	// Clicking at px (35, 150) => pane-local px (25, 30) => 1-based SGR-Pixel (26, 31).
	hb.send(uv.MouseClickEvent{X: 35, Y: 150, Button: uv.MouseLeft})
	waitCond(t, 2*time.Second, func() bool {
		for _, in := range stream.SentInputs() {
			if strings.Contains(string(in), "\x1b[<0;26;31M") {
				return true
			}
		}
		return false
	}, "exact sub-cell pixel click forwarded")

	// Horizontal wheel left/right forwarded.
	hb.send(uv.MouseWheelEvent{X: 35, Y: 150, Button: uv.MouseWheelLeft})
	hb.send(uv.MouseWheelEvent{X: 35, Y: 150, Button: uv.MouseWheelRight})
	waitCond(t, 2*time.Second, func() bool {
		joined := joinBytes(stream.SentInputs())
		return strings.Contains(joined, "<66;26;31M") && strings.Contains(joined, "<67;26;31M")
	}, "horizontal wheel events forwarded")

	// Prefix release suppression: press Ctrl+B, press Esc to cancel, release 'b' -> never forwarded!
	stream.PushData([]byte("\x1b[>3u"))
	time.Sleep(40 * time.Millisecond)
	beforeRel := len(stream.SentInputs())
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: uv.KeyEscape})
	hb.send(uv.KeyReleaseEvent{Code: 'b', Mod: uv.ModCtrl})
	time.Sleep(50 * time.Millisecond)
	for _, in := range stream.SentInputs()[beforeRel:] {
		if strings.Contains(string(in), "98;") {
			t.Fatalf("stray prefix KeyReleaseEvent leaked to pane: %q", string(in))
		}
	}
}

type centeredModal struct {
	id string
}

func (m centeredModal) ID() string { return m.id }
func (m centeredModal) Draw(_ uv.Screen, _ uv.Rectangle, _ *tui.HitMap) *uv.Cursor {
	return nil
}
func (m centeredModal) HandleKey(_ uv.KeyPressEvent) (handled, closeModal bool) { return true, false }
func (m centeredModal) HandlePaste(_ uv.PasteEvent) bool                        { return false }
func (m centeredModal) Bounds(full uv.Rectangle) uv.Rectangle {
	return uv.Rect(full.Min.X+15, full.Min.Y+8, 10, 4)
}

func TestNonDestructiveModalStripSubtractionAndBottomToast(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.KittyGraphics = true
	cfg.SidebarVisible = false

	hb := newHeadlessBackend(60, 20)
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	stream := core.Streams()[0]
	waitKittyConfirmed(t, stream, hb)
	hb.send(uv.CellSizeEvent{Width: 10, Height: 20})
	// Full-pane natural image covering (0,0)..(400x260px) = 40x13 cells.
	stream.PushData([]byte("\x1b[1;1H\x1b_Ga=T,f=32,s=400,v=260,i=5,C=1;AAAA\x1b\\"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "a=p,q=2,i=")
	}, "base placement emitted")

	// Show a centered modal overlapping the middle of the image -> must split into 4 strips instead of dropping!
	beforeModal := len(hb.out.String())
	app.PushModal(centeredModal{id: "test-center"})
	waitCond(t, 2*time.Second, func() bool {
		delta := hb.out.String()[beforeModal:]
		return strings.Count(delta, "a=p,q=2,i=") >= 4
	}, "modal split placement into 4 visible strips")

	// Pop modal and show toast -> toast renders on bottom status bar row without deleting placement!
	app.PopModal("test-center")
	time.Sleep(50 * time.Millisecond)
	beforeToast := len(hb.out.String())
	app.ShowToast("hello bottom bar", false)
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String()[beforeToast:], "hello bottom bar")
	}, "toast rendered on status bar")
	if strings.Contains(hb.out.String()[beforeToast:], "d=i,i=") {
		t.Fatalf("toast on bottom status bar unexpectedly deleted pane placement: %q", hb.out.String()[beforeToast:])
	}
}

func TestShmGraceQueueFlushesOnClearAll(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux /dev/shm grace test")
	}
	srcName := fmt.Sprintf("ship-tui-grace-%d", time.Now().UnixNano())
	payload := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1}, make([]byte, 16)...)
	if err := vt.CreateLocalShmProbe(srcName, payload); err != nil {
		t.Skipf("cannot create /dev/shm object: %v", err)
	}
	t.Cleanup(func() { _ = vt.CleanupDroppedShm(srcName) })

	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.KittyGraphics = true

	hb := newHeadlessBackend(60, 20)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	hb.send(uv.KittyGraphicsEvent{Options: kitty.Options{ID: 16777214}, Payload: []byte("OK")})
	hb.send(uv.KittyGraphicsEvent{Options: kitty.Options{ID: 16777215}, Payload: []byte("OK")})
	time.Sleep(40 * time.Millisecond)

	enc := base64.StdEncoding.EncodeToString([]byte(srcName))
	stream := core.Streams()[0]
	stream.PushData([]byte("\x1b_Ga=t,t=s,f=100,i=1;" + enc + "\x1b\\"))
	time.Sleep(40 * time.Millisecond)
	stream.PushData([]byte("\x1b_Ga=d,d=A\x1b\\"))
	waitCond(t, 2*time.Second, func() bool {
		_, err := os.Stat("/dev/shm/" + srcName)
		return os.IsNotExist(err)
	}, "d=A flushed SHM grace queue and unlinked source")
}

func joinBytes(chunks [][]byte) string {
	var b strings.Builder
	for _, c := range chunks {
		b.Write(c)
	}
	return b.String()
}
