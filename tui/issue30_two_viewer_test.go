package tui_test

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

type recordingCoreClient struct {
	*mock.CoreClient

	mu                  sync.Mutex
	events              []string
	docSetCount         int
	callerClearDocCount int
	relabeledAfterClose []string
	closedCaller        bool
}

func (r *recordingCoreClient) DocSet(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
	newVer, err := r.CoreClient.DocSet(ctx, name, machine, value, version)
	if err == nil {
		r.mu.Lock()
		r.docSetCount++
		r.events = append(r.events, "docset")
		r.mu.Unlock()
	}
	return newVer, err
}

func (r *recordingCoreClient) SetKeep(ctx context.Context, terminal string, keep bool) (ship.Terminal, error) {
	r.mu.Lock()
	if !keep {
		r.events = append(r.events, "keep:false:"+terminal)
	}
	r.mu.Unlock()
	return r.CoreClient.SetKeep(ctx, terminal, keep)
}

func (r *recordingCoreClient) SetLabels(ctx context.Context, terminal string, labels map[string]string) (ship.Terminal, error) {
	r.mu.Lock()
	sp, hasSp := labels[ship.LabelSpace]
	if terminal == "t1" && hasSp && sp == "" {
		r.callerClearDocCount = r.docSetCount
		r.events = append(r.events, "clear:t1")
	}
	if r.closedCaller && hasSp && sp != "" && (terminal == "t1" || terminal == "t2") {
		r.relabeledAfterClose = append(r.relabeledAfterClose, terminal+"="+sp)
	}
	r.mu.Unlock()
	return r.CoreClient.SetLabels(ctx, terminal, labels)
}

func TestTwoViewerCloseKeepAndCallerNoRelabelRace(t *testing.T) {
	base := mock.NewCoreClient()
	base.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp", Keep: false, Labels: map[string]string{
		ship.LabelSpace: "s1", ship.LabelTab: "tab1", ship.LabelWhere: "main / 1",
	}})
	base.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp", Keep: true, Labels: map[string]string{
		ship.LabelSpace: "s1", ship.LabelTab: "tab1", ship.LabelWhere: "main / 1",
	}})
	base.SeedTerminal(&ship.Terminal{Address: "t3", State: "live", Cwd: "/tmp", Keep: false, Labels: map[string]string{
		ship.LabelSpace: "s1", ship.LabelTab: "tab1", ship.LabelWhere: "main / 1",
	}})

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
						{ID: "b3", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3"}},
					},
				},
			}},
		}},
	}
	if _, err := base.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	core := &recordingCoreClient{CoreClient: base}
	v1 := startApp(t, tui.Options{
		Client:      core,
		Config:      ship.DefaultConfig(),
		Caller:      "t1",
		Backend:     newHeadlessBackend(100, 30),
		NoAutoSpawn: true,
	})
	v2 := startApp(t, tui.Options{
		Client:      core,
		Config:      ship.DefaultConfig(),
		Backend:     newHeadlessBackend(100, 30),
		NoAutoSpawn: true,
	})

	waitCond(t, 3*time.Second, func() bool {
		return len(base.Streams()) >= 6
	}, "both viewers attached to all 3 terminals")

	// Close keep=true t2 from v1 -> killed and removed; neither viewer re-mounts or re-labels it.
	_, _ = v1.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "t2"}})
	_, _ = v1.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "close_pane"})

	waitCond(t, 3*time.Second, func() bool {
		terms, _, err := base.ListTerminals(context.Background(), false, nil)
		if err != nil {
			return false
		}
		for i := range terms {
			if terms[i].Address == "t2" {
				return false
			}
		}
		return true
	}, "keep=true t2 removed from core")

	// Close Caller t1 from v1 -> DocSet commits BEFORE SetLabels clears t1's labels.
	core.mu.Lock()
	core.closedCaller = true
	core.mu.Unlock()
	_, _ = v1.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "t1"}})
	_, _ = v1.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "close_pane"})

	waitCond(t, 3*time.Second, func() bool {
		core.mu.Lock()
		defer core.mu.Unlock()
		return slices.Contains(core.events, "clear:t1")
	}, "caller t1 labels cleared after DocSet")

	// Give peer viewer time to process doc + labels events.
	time.Sleep(150 * time.Millisecond)

	core.mu.Lock()
	if core.callerClearDocCount == 0 {
		t.Fatalf("caller t1 labels cleared before DocSet committed (events=%v)", core.events)
	}
	if len(core.relabeledAfterClose) > 0 {
		t.Fatalf("peer viewer re-labeled closed panes: %v (events=%v)", core.relabeledAfterClose, core.events)
	}
	if !slices.Contains(core.events, "keep:false:t2") {
		t.Fatalf("expected keep:false:t2 before kill/remove, got %v", core.events)
	}
	core.mu.Unlock()

	assertFinalDocOnlyT3(t, base)
	_ = v2
}

func assertFinalDocOnlyT3(t *testing.T, base *mock.CoreClient) {
	t.Helper()
	snap, err := base.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		t.Fatal(err)
	}
	var finalDoc ship.LayoutDoc
	if err := json.Unmarshal(snap.Value, &finalDoc); err != nil {
		t.Fatal(err)
	}
	if _, _, n1 := finalDoc.FindTerminal("t1"); n1 != nil {
		t.Fatalf("t1 still mounted in persisted doc: %s", string(snap.Value))
	}
	if _, _, n2 := finalDoc.FindTerminal("t2"); n2 != nil {
		t.Fatalf("t2 still mounted in persisted doc: %s", string(snap.Value))
	}
	if _, _, n3 := finalDoc.FindTerminal("t3"); n3 == nil {
		t.Fatalf("t3 unexpectedly missing from persisted doc: %s", string(snap.Value))
	}
}
