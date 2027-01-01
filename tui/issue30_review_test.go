package tui_test

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

// hookedDocCore runs beforeSet with the running count of viewer saves just
// before each of them reaches the core.
type hookedDocCore struct {
	*mock.CoreClient
	saves     atomic.Int32
	beforeSet func(n int32)
}

func (c *hookedDocCore) DocSet(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
	c.beforeSet(c.saves.Add(1))
	return c.CoreClient.DocSet(ctx, name, machine, value, version)
}

func reviewPane(id string) *ship.Node {
	return &ship.Node{ID: "n-" + id, Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: id}}
}

// startCloseRaceApp mounts t1 and t2 in space s1 and t3 in space s2, with ship
// itself hosted in t1.
func startCloseRaceApp(t *testing.T, beforeSet func(base *mock.CoreClient, n int32)) (*mock.CoreClient, *tui.App, *hookedDocCore) {
	t.Helper()
	base := mock.NewCoreClient()
	for addr, where := range map[string][3]string{
		"t1": {"s1", "tab1", "main / 1"}, "t2": {"s1", "tab1", "main / 1"}, "t3": {"s2", "tab2", "extra / 1"},
	} {
		base.SeedTerminal(&ship.Terminal{Address: addr, State: "live", Cwd: "/tmp", Labels: map[string]string{
			ship.LabelSpace: where[0], ship.LabelTab: where[1], ship.LabelWhere: where[2],
		}})
	}
	doc := ship.LayoutDoc{Spaces: []ship.Space{
		{ID: "s1", Name: "main", Tabs: []ship.Tab{{ID: "tab1", Name: "1", Root: &ship.Node{
			ID: "tab1", Type: ship.NodeRow, Children: []*ship.Node{reviewPane("t1"), reviewPane("t2")},
		}}}},
		{ID: "s2", Name: "extra", Tabs: []ship.Tab{{ID: "tab2", Name: "1", Root: &ship.Node{
			ID: "tab2", Type: ship.NodeRow, Children: []*ship.Node{reviewPane("t3")},
		}}}},
	}}
	if _, err := base.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}
	core := &hookedDocCore{CoreClient: base, beforeSet: func(n int32) { beforeSet(base, n) }}
	app := startApp(t, tui.Options{
		Client: core, Config: ship.DefaultConfig(), Caller: "t1",
		Backend: newHeadlessBackend(100, 30), NoAutoSpawn: true,
	})
	waitCond(t, 3*time.Second, func() bool { return len(base.Streams()) >= 2 }, "panes attached")
	return base, app, core
}

func reviewDo(t *testing.T, app *tui.App, action string, args map[string]any) {
	t.Helper()
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: action, Args: args}); err != nil {
		t.Fatalf("%s: %v", action, err)
	}
}

func savedLayout(t *testing.T, base *mock.CoreClient) (doc ship.LayoutDoc, version uint64) {
	t.Helper()
	snap, err := base.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		t.Error(err)
		return doc, 0
	}
	if err := json.Unmarshal(snap.Value, &doc); err != nil {
		t.Error(err)
	}
	return doc, snap.Version
}

// peerSave stands in for a second viewer saving the layout it currently sees.
func peerSave(t *testing.T, base *mock.CoreClient) {
	t.Helper()
	doc, ver := savedLayout(t, base)
	if _, err := base.DocSet(context.Background(), ship.DocHerdrApp, "", doc, ver); err != nil {
		t.Error(err)
	}
}

// assertPaneStaysClosed checks that addr is out of the saved layout and, if it
// is still running, carries no placement labels that would mount it again.
func assertPaneStaysClosed(t *testing.T, base *mock.CoreClient, addr string) {
	t.Helper()
	doc, _ := savedLayout(t, base)
	if _, _, n := doc.FindTerminal(addr); n != nil {
		t.Error("closed pane is back in the saved layout")
	}
	terms, _, err := base.ListTerminals(context.Background(), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range terms {
		if terms[i].Address == addr && terms[i].Labels[ship.LabelSpace] != "" {
			t.Errorf("closed pane keeps its placement labels: %v", terms[i].Labels)
		}
	}
}

// TestCloseDuringEarlierSaveIsNotForgotten closes a pane while a save sent
// before the close is still on its way. That save must not count as the commit
// of the close, neither for ship's own pane (t1) nor for an ordinary one (t2).
func TestCloseDuringEarlierSaveIsNotForgotten(t *testing.T) {
	for name, tc := range map[string]struct {
		pane     string
		conflict bool
	}{
		"own pane, next save succeeds":  {"t1", false},
		"own pane, next save conflicts": {"t1", true},
		"ordinary pane, conflict":       {"t2", true},
	} {
		t.Run(name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			base, app, core := startCloseRaceApp(t, func(base *mock.CoreClient, n int32) {
				switch {
				case n == 1:
					close(entered)
					<-release
				case n == 2 && tc.conflict:
					peerSave(t, base)
				}
			})
			reviewDo(t, app, "focus_terminal", map[string]any{"terminal": tc.pane})
			reviewDo(t, app, "rename_space", map[string]any{"name": "renamed"})
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("first save never started")
			}
			reviewDo(t, app, "close_pane", nil)
			close(release)
			waitCond(t, 3*time.Second, func() bool { return core.saves.Load() >= 2 }, "close saved")
			time.Sleep(400 * time.Millisecond)

			assertPaneStaysClosed(t, base, tc.pane)
		})
	}
}

// TestDeleteSpaceConflictLeavesNoEmptySpace deletes a space while another
// viewer saves the layout at the same moment.
func TestDeleteSpaceConflictLeavesNoEmptySpace(t *testing.T) {
	base, app, core := startCloseRaceApp(t, func(base *mock.CoreClient, n int32) {
		if n == 1 {
			peerSave(t, base)
		}
	})
	reviewDo(t, app, "focus_terminal", map[string]any{"terminal": "t3"})
	reviewDo(t, app, "delete_space", nil)
	waitCond(t, 3*time.Second, func() bool { return core.saves.Load() >= 2 }, "delete saved after the conflict")
	time.Sleep(400 * time.Millisecond)
	doc, _ := savedLayout(t, base)
	for i := range doc.Spaces {
		if doc.Spaces[i].ID == "s2" {
			t.Errorf("deleted space is still there with %d tabs", len(doc.Spaces[i].Tabs))
		}
	}
}

// TestCloseLastKeptPaneFinishesBeforeQuit checks that ship, which quits once its
// last pane closes, does not exit before that pane is really gone.
func TestCloseLastKeptPaneFinishesBeforeQuit(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp", Keep: true})
	doc := ship.LayoutDoc{Spaces: []ship.Space{{ID: "s1", Name: "main", Tabs: []ship.Tab{{ID: "tab1", Name: "1", Root: reviewPane("t1")}}}}}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}
	// A slow core that also refuses to clear keep must not stop the close.
	var killed, removed atomic.Bool
	core.SetKeepFunc = func(ctx context.Context, _ string, _ bool) (ship.Terminal, error) {
		time.Sleep(200 * time.Millisecond)
		return ship.Terminal{}, &ship.Error{Kind: ship.ErrUnavailable, Err: ctx.Err()}
	}
	core.KillTerminalFunc = func(ctx context.Context, addr string) (ship.Terminal, error) {
		time.Sleep(200 * time.Millisecond)
		killed.Store(ctx.Err() == nil)
		return ship.Terminal{Address: addr, State: "finished"}, ctx.Err()
	}
	core.RemoveTerminalFunc = func(ctx context.Context, _ string) error {
		removed.Store(ctx.Err() == nil)
		return ctx.Err()
	}
	app, err := tui.New(tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: newHeadlessBackend(100, 30), NoAutoSpawn: true})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { done <- app.Run(ctx) }()
	waitCond(t, 3*time.Second, func() bool { return len(core.Streams()) >= 1 }, "pane attached")
	reviewDo(t, app, "close_pane", nil)
	select {
	case err = <-done:
		if err != nil {
			t.Fatalf("App.Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ship did not quit after its last pane closed")
	}
	if !killed.Load() || !removed.Load() {
		t.Fatalf("ship quit early: killed=%v removed=%v", killed.Load(), removed.Load())
	}
}
