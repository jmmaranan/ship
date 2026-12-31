package tui_test

import (
	"context"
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

func TestR2DirectDeleteThenReputSameFrameAndResizeQuery(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.KittyGraphics = true
	cfg.SidebarVisible = false

	hb := newHeadlessBackend(60, 20)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	stream := core.Streams()[0]
	waitKittyConfirmed(t, stream, hb)

	// WindowSizeEvent must emit CSI 16 t cell-size query.
	beforeRsz := len(hb.out.String())
	hb.send(uv.WindowSizeEvent{Width: 64, Height: 22})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String()[beforeRsz:], "\x1b[16t")
	}, "CSI 16 t emitted on WindowSizeEvent")

	hb.send(uv.CellSizeEvent{Width: 10, Height: 20})
	// Frame 1: upload image 1 and place p=1.
	stream.PushData([]byte("\x1b[?2026h\x1b[1;1H\x1b_Ga=t,f=32,s=40,v=40,i=1;AAAA\x1b\\\x1b_Ga=p,i=1,p=1,C=1\x1b\\\x1b[?2026l"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.outputSafe(), "a=p,q=2,i=")
	}, "initial p=1 emitted")

	// Frame 2: delete p=1 AND re-put p=1 inside same ?2026h..l frame.
	// Must re-emit a=p (via bumped Gen) with NO trailing d=i deleting the new placement!
	beforeFrame2 := len(hb.out.String())
	stream.PushData([]byte("\x1b[?2026h\x1b_Ga=d,d=i,i=1,p=1\x1b\\\x1b_Ga=p,i=1,p=1,C=1\x1b\\\x1b[?2026l"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String()[beforeFrame2:], "a=p,q=2,i=")
	}, "same-frame delete+re-put re-emitted a=p")
	delta := hb.out.String()[beforeFrame2:]
	if strings.Contains(delta, "d=i,i=") && strings.LastIndex(delta, "d=i,i=") > strings.LastIndex(delta, "a=p,q=2,i=") {
		t.Fatalf("d=i appeared after re-put a=p in same frame: %q", delta)
	}
}

func (hb *headlessBackend) outputSafe() string {
	return hb.out.String()
}

func TestR2PrefixChordReleaseSuppressionAndResetOnNextPress(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false

	hb := newHeadlessBackend(60, 20)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	stream := core.Streams()[0]
	stream.PushData([]byte("\x1b[>3u"))
	time.Sleep(30 * time.Millisecond)

	// Ctrl+B z -> release 'z' must be suppressed.
	before := len(stream.SentInputs())
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: 'z', Text: "z"})
	hb.send(uv.KeyReleaseEvent{Code: 'z', Text: "z"})
	time.Sleep(40 * time.Millisecond)
	if got := joinBytes(stream.SentInputs()[before:]); strings.Contains(got, "122;1:3u") {
		t.Fatalf("chord KeyReleaseEvent('z') leaked to pane: %q", got)
	}

	// If chord KeyReleaseEvent('z') was NOT reported, next KeyPressEvent('z') clears suppression
	// so the second KeyReleaseEvent('z') IS forwarded to the pane!
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: 'z', Text: "z"}) // unzooms, no release sent
	time.Sleep(30 * time.Millisecond)
	beforeNext := len(stream.SentInputs())
	hb.send(uv.KeyPressEvent{Code: 'z', Text: "z"})
	hb.send(uv.KeyReleaseEvent{Code: 'z', Text: "z"})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(joinBytes(stream.SentInputs()[beforeNext:]), "122;1:3u")
	}, "legitimate subsequent KeyReleaseEvent('z') forwarded after unreported prefix release")
}

func TestR2PixelModeChromeClickAndToastRow(t *testing.T) {
	core := seedSinglePaneCore(t)
	cfg := ship.DefaultConfig()
	cfg.Mouse = true
	cfg.SidebarVisible = false
	cfg.LayoutMode = "desktop"

	hb := newHeadlessBackend(60, 20)
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	stream := core.Streams()[0]
	hb.send(uv.ModeReportEvent{Mode: ansi.DECMode(1016), Value: ansi.ModeReset})
	hb.send(uv.CellSizeEvent{Width: 10, Height: 20})
	stream.PushData([]byte("\x1b[?1003h\x1b[?1016h"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b[?1016h")
	}, "outer pixel mouse enabled")

	// Clicking right-drawer toggle '<<' in top bar (cell X=57, Y=1 -> px 575, 25) must open drawer!
	hb.send(uv.MouseClickEvent{X: 575, Y: 25, Button: uv.MouseLeft})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "FILES")
	}, "chrome click in ?1016h pixel mode opened FILES drawer")

	// Toast must render on the bottom status bar row (Y=19).
	app.ShowToast("bottom-row-toast", false)
	waitCond(t, 2*time.Second, func() bool {
		lines := strings.Split(screenText(t, app), "\n")
		return len(lines) >= 20 && strings.Contains(lines[19], "bottom-row-toast")
	}, "toast rendered on bottom status bar row Y=19")
}

type twoRectModal struct {
	id string
	r  uv.Rectangle
}

func (m twoRectModal) ID() string                                                 { return m.id }
func (m twoRectModal) Draw(_ uv.Screen, _ uv.Rectangle, _ *tui.HitMap) *uv.Cursor { return nil }
func (m twoRectModal) HandleKey(_ uv.KeyPressEvent) (handled, closeModal bool)    { return true, false }
func (m twoRectModal) HandlePaste(_ uv.PasteEvent) bool                           { return false }
func (m twoRectModal) Bounds(_ uv.Rectangle) uv.Rectangle                         { return m.r }

func TestR2MultiOccluderPreservesMoreThanFourStrips(t *testing.T) {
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
	stream.PushData([]byte("\x1b[1;1H\x1b_Ga=T,f=32,s=500,v=260,i=5,C=1;AAAA\x1b\\"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "a=p,q=2,i=")
	}, "base placement emitted")

	before := len(hb.out.String())
	app.PushModal(twoRectModal{id: "m1", r: uv.Rect(10, 6, 8, 3)})
	app.PushModal(twoRectModal{id: "m2", r: uv.Rect(30, 10, 8, 3)})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Count(hb.out.String()[before:], "a=p,q=2,i=") > 4
	}, "multi-occluder subtraction preserved >4 strips")
}

func TestR2PerPaneClearAllGraceDoesNotFlushSibling(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux /dev/shm grace test")
	}
	src1 := fmt.Sprintf("ship-tui-p1-%d", time.Now().UnixNano())
	src2 := fmt.Sprintf("ship-tui-p2-%d", time.Now().UnixNano())
	if err := vt.CreateLocalShmProbe(src1, make([]byte, 32)); err != nil {
		t.Skipf("cannot create /dev/shm object: %v", err)
	}
	if err := vt.CreateLocalShmProbe(src2, make([]byte, 32)); err != nil {
		_ = vt.CleanupDroppedShm(src1)
		t.Skipf("cannot create /dev/shm object: %v", err)
	}
	t.Cleanup(func() {
		_ = vt.CleanupDroppedShm(src1)
		_ = vt.CleanupDroppedShm(src2)
	})

	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "main", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{
						{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
						{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
					},
				},
			}},
		}},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}
	cfg := ship.DefaultConfig()
	cfg.KittyGraphics = true
	hb := newHeadlessBackend(80, 24)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 2 }, "both panes attached")

	s1, s2 := core.Streams()[0], core.Streams()[1]
	waitKittyConfirmed(t, s1, hb)
	hb.send(uv.KittyGraphicsEvent{Options: kitty.Options{ID: 16777215}, Payload: []byte("OK")})
	time.Sleep(40 * time.Millisecond)

	e1 := base64.StdEncoding.EncodeToString([]byte(src1))
	e2 := base64.StdEncoding.EncodeToString([]byte(src2))
	s1.PushData([]byte("\x1b_Ga=t,t=s,f=32,s=2,v=2,i=1;" + e1 + "\x1b\\"))
	s2.PushData([]byte("\x1b_Ga=t,t=s,f=32,s=2,v=2,i=1;" + e2 + "\x1b\\"))
	time.Sleep(30 * time.Millisecond)
	// Pane 2 deletes its image (enters 200ms grace queue).
	s2.PushData([]byte("\x1b_Ga=d,d=I,i=1\x1b\\"))
	time.Sleep(20 * time.Millisecond)
	// Pane 1 calls d=A: must flush src1 immediately while src2 stays alive inside its 200ms grace window!
	s1.PushData([]byte("\x1b_Ga=d,d=A\x1b\\"))
	waitCond(t, 1*time.Second, func() bool {
		_, err := os.Stat("/dev/shm/" + src1)
		return os.IsNotExist(err)
	}, "pane 1 d=A flushed src1")
	if _, err := os.Stat("/dev/shm/" + src2); err != nil {
		t.Fatalf("pane 1 d=A prematurely flushed sibling pane 2 grace entry %s: %v", src2, err)
	}
	// After 200ms grace expires, src2 is unlinked too.
	waitCond(t, 1*time.Second, func() bool {
		_, err := os.Stat("/dev/shm/" + src2)
		return os.IsNotExist(err)
	}, "src2 unlinked after 200ms grace window")
}

func TestR2PixelModeBorderDragAndResize(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "main", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{
						{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
						{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
					},
				},
			}},
		}},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}
	cfg := ship.DefaultConfig()
	cfg.Mouse = true
	cfg.SidebarVisible = false
	cfg.LayoutMode = "desktop"

	hb := newHeadlessBackend(80, 24)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 2 }, "both panes attached")

	s1 := streamForTerminal(core, "t1")
	if s1 == nil {
		t.Fatal("missing stream for t1")
	}
	hb.send(uv.ModeReportEvent{Mode: ansi.DECMode(1016), Value: ansi.ModeReset})
	hb.send(uv.CellSizeEvent{Width: 10, Height: 20})
	s1.PushData([]byte("\x1b[?1003h\x1b[?1016h"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b[?1016h")
	}, "outer pixel mouse enabled")

	// Wait for initial attach settle, then drag the split seam using raw ?1016h pixel coords.
	// Two equal cards in an 80-col viewport meet around cell X=39..40 (px 395); dragging to
	// px 495 (cell 49) expands left pane t1 from ~38 cols to ~48 cols.
	resizesBefore := len(s1.Resizes())
	inputsBefore := len(s1.SentInputs())
	hb.send(uv.MouseClickEvent{X: 395, Y: 205, Button: uv.MouseLeft})
	hb.send(uv.MouseMotionEvent{X: 495, Y: 205, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 495, Y: 205, Button: uv.MouseLeft})
	waitCond(t, 2*time.Second, func() bool {
		for _, r := range s1.Resizes()[resizesBefore:] {
			if r.Cols > 40 {
				return true
			}
		}
		return false
	}, "pixel-mode border drag expanded left pane t1")
	if got := len(s1.SentInputs()); got != inputsBefore {
		t.Fatalf("border drag leaked %d mouse event(s) into pane t1", got-inputsBefore)
	}
}
