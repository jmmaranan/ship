package tui_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

func seedSinglePaneCore(t *testing.T) *mock.CoreClient {
	t.Helper()
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp/ship", Argv: []string{"-zsh"}})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("ship", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	return core
}

func installGatedSpawner(core *mock.CoreClient, id string) (entered <-chan struct{}, release chan<- struct{}) {
	enteredCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var once sync.Once
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		once.Do(func() {
			close(enteredCh)
			<-releaseCh
		})
		term := ship.Terminal{
			Address: id,
			State:   "live",
			Cwd:     req.Cwd,
			Argv:    []string{"-zsh"},
		}
		core.SeedTerminal(&term)
		raw, _ := json.Marshal(term)
		core.BroadcastEvent(&ship.Event{Method: "event", Type: "created", Terminal: term.Address, Data: raw})
		return term, nil
	}
	return enteredCh, releaseCh
}

func waitSpawnEntered(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("RunTerminal never entered")
	}
}

func coreDocFirstSpaceID(core *mock.CoreClient, localID string) (string, bool) {
	snap, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		return "", false
	}
	var doc ship.LayoutDoc
	if json.Unmarshal(snap.Value, &doc) != nil {
		return "", false
	}
	sp, _, n := doc.FindTerminal(localID)
	if n == nil || sp == nil {
		return "", false
	}
	return sp.ID, true
}

func TestS1aClosePaneBeforeRunTerminalReturns(t *testing.T) {
	core := seedSinglePaneCore(t)
	entered, release := installGatedSpawner(core, "t2")

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "t1 attached")

	mustDo(t, app, "split_right", nil)
	waitSpawnEntered(t, entered)

	// Close sole pane t1 while t2 is spawning; tab1 closes leaving space empty.
	mustDo(t, app, "close_pane", nil)
	close(release)

	waitCond(t, 2*time.Second, func() bool {
		spID, ok := coreDocFirstSpaceID(core, "t2")
		if !ok {
			return false
		}
		term, err := core.GetTerminal(context.Background(), "t2")
		return err == nil && term.Labels[ship.LabelSpace] == spID && term.Labels[ship.LabelTab] != ""
	}, "t2 mounted into fallback tab, saved, and labeled")
}

func TestS1bDeleteSpaceBeforeNewTabReturns(t *testing.T) {
	core := seedSinglePaneCore(t)
	entered, release := installGatedSpawner(core, "t2")

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "t1 attached")

	mustDo(t, app, "new_tab", nil)
	waitSpawnEntered(t, entered)

	// Delete the entire space before new_tab's RunTerminal returns.
	mustDo(t, app, "delete_space", nil)
	close(release)

	waitCond(t, 2*time.Second, func() bool {
		spID, ok := coreDocFirstSpaceID(core, "t2")
		if !ok {
			return false
		}
		term, err := core.GetTerminal(context.Background(), "t2")
		return err == nil && term.Labels[ship.LabelSpace] == spID && term.Labels[ship.LabelTab] != ""
	}, "t2 mounted into recreated fallback space, saved, and labeled")
}

func TestS2ConflictCapPreservesPendingSpawn(t *testing.T) {
	core := seedVideoCore(t)
	installSequentialSpawner(t, core, "t20")

	var conflicts atomic.Int32
	var allowCommit atomic.Bool
	var docMu sync.Mutex
	proxy := &proxyCoreClient{
		CoreClient: core,
		docSet: func(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
			docMu.Lock()
			defer docMu.Unlock()
			if !allowCommit.Load() {
				conflicts.Add(1)
				// Peer keeps bumping version without t20 across initial save + 3 retries.
				peerDoc := videoLayoutDoc("tb_peer", "peer_")
				snap, err := core.DocGet(ctx, name, machine)
				if err != nil {
					t.Errorf("DocGet inside conflict hook: %v", err)
				}
				if _, err := core.DocSet(ctx, name, machine, peerDoc, snap.Version); err != nil {
					t.Errorf("inject peer conflict: %v", err)
				}
				return 0, &ship.Error{Kind: ship.ErrConflict, Op: "doc.set", Message: "version mismatch"}
			}
			return core.DocSet(ctx, name, machine, value, version)
		},
	}

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: proxy, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 5 }, "initial panes attached")

	mustDo(t, app, "focus_terminal", map[string]any{"terminal": "t1y"})
	mustDo(t, app, "split_down", nil)

	waitCond(t, 3*time.Second, func() bool {
		return conflicts.Load() >= 4 && strings.Contains(screenText(t, app), "conflict persisted")
	}, "conflict cap reached and toast shown")

	// Atomically inject peer2 and open commit gate while holding docMu so no
	// in-flight Save can race between DocGet, peer2 DocSet, and allowCommit.
	docMu.Lock()
	snap, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		docMu.Unlock()
		t.Fatal(err)
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", videoLayoutDoc("tb_peer", "peer2_"), snap.Version); err != nil {
		docMu.Unlock()
		t.Fatal(err)
	}
	allowCommit.Store(true)
	docMu.Unlock()

	waitCond(t, 2*time.Second, func() bool {
		return coreHasTerminalInDoc(core, "t20") && coreTerminalHasSpaceLabel(core, "t20")
	}, "pending spawn t20 survived conflict cap and committed on next reload")

	doc := loadCoreLayoutDoc(t, core)
	assertNodeChildren(t, doc.Spaces[0].Tabs[0].Root.Children[0].Children[1].Children[1], ship.NodeColumn, "t1y", "t20")
}

func TestS3ConflictReloadRestoresUserFocus(t *testing.T) {
	core := seedVideoCore(t)
	installSequentialSpawner(t, core, "t20")

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var firstOnce sync.Once
	proxy := &proxyCoreClient{
		CoreClient: core,
		docSet: func(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
			hit := false
			firstOnce.Do(func() {
				hit = true
				close(firstEntered)
				<-releaseFirst
			})
			if hit {
				// Peer overwrites doc with regenerated IDs (without t20) while save is in flight.
				if _, err := core.DocSet(ctx, name, machine, videoLayoutDoc("tb_peer", "peer_"), version); err != nil {
					t.Errorf("inject peer doc: %v", err)
				}
				return 0, &ship.Error{Kind: ship.ErrConflict, Op: "doc.set", Message: "version mismatch"}
			}
			return core.DocSet(ctx, name, machine, value, version)
		},
	}

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: proxy, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 5 }, "initial panes attached")

	mustDo(t, app, "focus_terminal", map[string]any{"terminal": "t1y"})
	mustDo(t, app, "split_down", nil)
	waitSpawnEntered(t, firstEntered)

	// Switch focus to t19 while t20's DocSet is still in flight.
	mustDo(t, app, "focus_terminal", map[string]any{"terminal": "t19"})
	close(releaseFirst)

	waitCond(t, 2*time.Second, func() bool {
		return coreHasTerminalInDoc(core, "t20")
	}, "t20 committed after conflict reload")

	stVal, err := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
	if err != nil {
		t.Fatal(err)
	}
	st, ok := stVal.(tui.StatusSnapshot)
	if !ok || st.ActiveTerminal != "t19" {
		t.Fatalf("conflict reload stole focus: got %q, want %q", st.ActiveTerminal, "t19")
	}
	doc := loadCoreLayoutDoc(t, core)
	assertNodeChildren(t, doc.Spaces[0].Tabs[0].Root.Children[0].Children[1].Children[1], ship.NodeColumn, "t1y", "t20")
}

func TestS4ShutdownFlushesFallbackLabelsForUncommittedSpawn(t *testing.T) {
	core := seedVideoCore(t)
	installSequentialSpawner(t, core, "t20")

	var conflictHits atomic.Int32
	proxy := &proxyCoreClient{
		CoreClient: core,
		docSet: func(_ context.Context, _, _ string, _ any, _ uint64) (uint64, error) {
			conflictHits.Add(1)
			return 0, &ship.Error{Kind: ship.ErrConflict, Op: "doc.set", Message: "persistent conflict"}
		},
	}

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app, err := tui.New(tui.Options{Client: proxy, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true})
	if err != nil {
		t.Fatalf("tui.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- app.Run(ctx)
	}()

	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 5 }, "initial panes attached")
	mustDo(t, app, "focus_terminal", map[string]any{"terminal": "t1y"})
	mustDo(t, app, "split_down", nil)
	waitCond(t, 2*time.Second, func() bool {
		return conflictHits.Load() >= 1 && len(core.Streams()) >= 6
	}, "t20 spawned and DocSet conflicted")

	// Before shutdown, t20 must still be unlabelled.
	termBefore, err := core.GetTerminal(context.Background(), "t20")
	if err != nil {
		t.Fatal(err)
	}
	if termBefore.Labels[ship.LabelSpace] != "" {
		t.Fatalf("expected t20 unlabelled before shutdown, got %v", termBefore.Labels)
	}

	cancel()
	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("App.Run exited with error: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("App.Run did not exit on cancel")
	}

	termAfter, err := core.GetTerminal(context.Background(), "t20")
	if err != nil {
		t.Fatal(err)
	}
	if termAfter.Labels[ship.LabelSpace] != "sp1" || termAfter.Labels[ship.LabelTab] == "" || termAfter.Labels[ship.LabelWhere] == "" {
		t.Fatalf("shutdown must push fallback placement labels for uncommitted t20, got %v", termAfter.Labels)
	}
}
