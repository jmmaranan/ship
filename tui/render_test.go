package tui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

type testModal struct {
	id     string
	bounds uv.Rectangle
}

func (m *testModal) ID() string { return m.id }
func (m *testModal) Bounds(full uv.Rectangle) uv.Rectangle {
	if !m.bounds.Empty() {
		return m.bounds
	}
	return uv.Rect(full.Min.X+10, full.Min.Y+5, 30, 6)
}
func (m *testModal) Draw(scr uv.Screen, full uv.Rectangle, _ *tui.HitMap) *uv.Cursor {
	b := m.Bounds(full)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := uv.EmptyCell
			scr.SetCell(x, y, &c)
		}
	}
	msg := "MODAL-OPEN"
	for i, r := range msg {
		c := uv.Cell{Content: string(r), Width: 1}
		scr.SetCell(b.Min.X+1+i, b.Min.Y+1, &c)
	}
	return nil
}
func (m *testModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	if ev.Key().Code == uv.KeyEscape {
		return true, true
	}
	return true, false
}
func (m *testModal) HandlePaste(_ uv.PasteEvent) bool { return true }

func TestRenderNestedStackUnionHeaderAndModal(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t3", State: "live", Cwd: "/tmp"})

	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "stackspace", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "main",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{{
						ID: "stk1", Type: ship.NodeStack, Active: "rowA",
						Children: []*ship.Node{
							{
								ID: "rowA", Type: ship.NodeRow, Title: "paired",
								Children: []*ship.Node{
									{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
									{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
								},
							},
							{ID: "b3", Type: ship.NodeBlock, Title: "other", Content: &ship.NodeContent{Terminal: "t3"}},
						},
					}},
				},
			}},
		}},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{
		Client:      core,
		Config:      ship.DefaultConfig(),
		Backend:     hb,
		NoAutoSpawn: true,
	})

	waitCond(t, 2*time.Second, func() bool {
		txt := screenText(t, app)
		return strings.Contains(txt, "stackspace") && strings.Contains(txt, "s1:paired") && strings.Contains(txt, "s2:other")
	}, "nested NodeStack union tab strip rendered")

	// Confirm the union tab strip appears only once (not duplicated per tile).
	if count := strings.Count(screenText(t, app), "s1:paired"); count != 1 {
		t.Fatalf("expected 1 union stack header 's1:paired', got %d", count)
	}

	app.PushModal(&testModal{id: "m1"})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "MODAL-OPEN")
	}, "modal rendered")

	hb.send(uv.KeyPressEvent{Code: uv.KeyEscape})
	waitCond(t, 2*time.Second, func() bool {
		return !strings.Contains(screenText(t, app), "MODAL-OPEN")
	}, "modal closed on Esc")
}

func TestRenderKittyProbeGatingAndMode2026(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "gfx", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
				},
			}},
		}},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{
		Client:      core,
		Config:      ship.DefaultConfig(),
		Backend:     hb,
		NoAutoSpawn: true,
	})

	waitCond(t, 2*time.Second, func() bool {
		out := hb.out.String()
		return strings.Contains(out, "\x1b_Gi=16777214,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\")
	}, "startup Kitty t=d capability probe emitted")

	waitCond(t, 2*time.Second, func() bool {
		return len(core.Streams()) >= 1
	}, "stream attached")

	// Before KittyGraphicsEvent confirms support, raw Kitty image transmit APCs must be withheld.
	s := core.Streams()[0]
	imgSeq := []byte("\x1b_Ga=T,f=24,s=1,v=1,i=42;AAAA\x1b\\")
	s.PushData(imgSeq)
	time.Sleep(120 * time.Millisecond)
	if strings.Contains(hb.out.String(), "a=T,f=24") {
		t.Fatalf("raw Kitty APC leaked before host confirmation")
	}

	// Confirm host Kitty support and verify rehydration emits the image inside Mode 2026 flush.
	hb.send(uv.KittyGraphicsEvent{Payload: []byte("OK")})
	waitCond(t, 2*time.Second, func() bool {
		out := hb.out.String()
		return strings.Contains(out, "\x1b[?2026h") && strings.Contains(out, "\x1b[?2026l")
	}, "Mode 2026 synchronized update wrapper emitted")
}
