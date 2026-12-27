package tui_test

import (
	"context"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

func TestOptionAR2S4ZoomedFocusResizeAndSidebarNSpawnsSpace(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "z", Folder: "/tmp",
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
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		term := ship.Terminal{Address: "t3", State: "live", Cwd: req.Cwd, Labels: req.Labels}
		core.SeedTerminal(&term)
		return term, nil
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 2 }, "both streams attached")

	var s2 *mock.Stream
	for _, s := range core.Streams() {
		if s.TerminalSnapshot().Address == "t2" {
			s2 = s
		}
	}
	before := len(s2.Resizes())
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "toggle_zoom"})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_right"})
	waitCond(t, 2*time.Second, func() bool { return len(s2.Resizes()) > before }, "S4: focusing t2 while zoomed resized t2 stream")

	// V4: pressing 'n' in SIDEBAR mode creates a new space.
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_sidebar"})
	hb.send(uv.KeyPressEvent{Code: 'n'})
	waitCond(t, 2*time.Second, func() bool {
		st, err := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		return err == nil && st.(tui.StatusSnapshot).SpaceCount == 2
	}, "V4: 'n' in SIDEBAR mode created second space")
}
