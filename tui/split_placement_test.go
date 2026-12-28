package tui_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/hc"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

type proxyCoreClient struct {
	ship.CoreClient
	docSet func(ctx context.Context, name, machine string, value any, version uint64) (uint64, error)
}

func (p *proxyCoreClient) DocSet(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
	if p.docSet != nil {
		return p.docSet(ctx, name, machine, value, version)
	}
	return p.CoreClient.DocSet(ctx, name, machine, value, version)
}

func videoLayoutDoc(tabID, prefix string) ship.LayoutDoc {
	return ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID:     "sp1",
			Name:   "ship",
			Folder: "/tmp/ship",
			Tabs: []ship.Tab{{
				ID:   tabID,
				Name: "1",
				Root: &ship.Node{
					ID:   tabID,
					Type: ship.NodeRow,
					Children: []*ship.Node{
						{
							ID:   prefix + "left",
							Type: ship.NodeColumn,
							Children: []*ship.Node{
								{
									ID:   prefix + "top",
									Type: ship.NodeRow,
									Children: []*ship.Node{
										{ID: prefix + "t19", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t19"}},
										{ID: prefix + "t1z", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1z"}},
									},
								},
								{
									ID:   prefix + "bot",
									Type: ship.NodeRow,
									Children: []*ship.Node{
										{ID: prefix + "t1s", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1s"}},
										{ID: prefix + "t1y", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1y"}},
									},
								},
							},
						},
						{ID: prefix + "t1b", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1b"}},
					},
				},
			}},
		}},
	}
}

func seedVideoCore(t *testing.T) *mock.CoreClient {
	t.Helper()
	core := mock.NewCoreClient()
	for _, id := range []string{"t19", "t1z", "t1s", "t1y", "t1b"} {
		core.SeedTerminal(&ship.Terminal{Address: id, State: "live", Cwd: "/tmp/ship", Argv: []string{"-zsh"}})
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", videoLayoutDoc("tb1", "nd_"), 0); err != nil {
		t.Fatal(err)
	}
	return core
}

func loadCoreLayoutDoc(t *testing.T, core *mock.CoreClient) ship.LayoutDoc {
	t.Helper()
	snap, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		t.Fatalf("DocGet: %v", err)
	}
	var doc ship.LayoutDoc
	if err := json.Unmarshal(snap.Value, &doc); err != nil {
		t.Fatalf("unmarshal LayoutDoc: %v", err)
	}
	return doc
}

func coreHasTerminalInDoc(core *mock.CoreClient, localID string) bool {
	snap, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		return false
	}
	var doc ship.LayoutDoc
	if err := json.Unmarshal(snap.Value, &doc); err != nil {
		return false
	}
	_, _, n := doc.FindTerminal(localID)
	return n != nil
}

func coreTerminalHasSpaceLabel(core *mock.CoreClient, addr string) bool {
	term, err := core.GetTerminal(context.Background(), addr)
	if err != nil {
		return false
	}
	return term.Labels[ship.LabelSpace] == "sp1" && term.Labels[ship.LabelTab] != ""
}

func assertNodeChildren(t *testing.T, n *ship.Node, wantType ship.NodeType, wantTerms ...string) {
	t.Helper()
	if n == nil || n.Type != wantType || len(n.Children) != len(wantTerms) {
		t.Fatalf("node mismatch: got %+v, want %s(%v)", n, wantType, wantTerms)
	}
	for i, want := range wantTerms {
		c := n.Children[i]
		if c.Type != ship.NodeBlock || c.Content == nil || c.Content.Terminal != want {
			t.Fatalf("child[%d] = %+v, want %q", i, c, want)
		}
	}
}

func findTokenPos(screen, token string) (x, y int, ok bool) {
	for row, line := range strings.Split(screen, "\n") {
		if col := strings.Index(line, token); col >= 0 {
			return col, row, true
		}
	}
	return 0, 0, false
}

func installSequentialSpawner(t *testing.T, core *mock.CoreClient, ids ...string) {
	t.Helper()
	var idx atomic.Int32
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		if req.Labels[ship.LabelSpace] != "" || req.Labels[ship.LabelTab] != "" {
			t.Errorf("spawn must omit placement labels to avoid passive peer pre-adoption, got %v", req.Labels)
		}
		i := int(idx.Add(1)) - 1
		if i >= len(ids) {
			t.Fatalf("unexpected extra spawn #%d", i+1)
		}
		term := ship.Terminal{
			Address: ids[i],
			State:   "live",
			Cwd:     req.Cwd,
			Argv:    []string{"-zsh"},
		}
		core.SeedTerminal(&term)
		raw, _ := json.Marshal(term)
		// Broadcast created immediately so passive viewers race with the spawner.
		core.BroadcastEvent(&ship.Event{Method: "event", Type: "created", Terminal: term.Address, Data: raw})
		return term, nil
	}
}

func mustDo(t *testing.T, app *tui.App, action string, args map[string]any) {
	t.Helper()
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: action, Args: args}); err != nil {
		t.Fatalf("Execute(%s): %v", action, err)
	}
}

func TestTwoViewersCommanderVideoSplitPlacement(t *testing.T) {
	core := seedVideoCore(t)
	installSequentialSpawner(t, core, "t20", "t21", "t22", "t23")

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	viewerA := startApp(t, tui.Options{Client: core, Config: cfg, Backend: newHeadlessBackend(140, 40), NoAutoSpawn: true})
	viewerB := startApp(t, tui.Options{Client: core, Config: cfg, Backend: newHeadlessBackend(140, 40), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 10 }, "both viewers attached to 5 initial panes")

	// Viewer B keeps stale focus on top-left t19 throughout.
	mustDo(t, viewerB, "focus_terminal", map[string]any{"terminal": "t19"})

	// 1) H_SPLIT below t1y -> t20 must stay directly below t1y, never yanked to top row.
	mustDo(t, viewerA, "focus_terminal", map[string]any{"terminal": "t1y"})
	mustDo(t, viewerA, "split_down", nil)
	waitCond(t, 2*time.Second, func() bool {
		return coreHasTerminalInDoc(core, "t20") && coreTerminalHasSpaceLabel(core, "t20")
	}, "t20 saved and labeled")
	// Allow passive Viewer B time to process both doc and label events; must not yank t20.
	time.Sleep(120 * time.Millisecond)

	doc := loadCoreLayoutDoc(t, core)
	left := doc.Spaces[0].Tabs[0].Root.Children[0]
	assertNodeChildren(t, left.Children[0], ship.NodeRow, "t19", "t1z")
	assertNodeChildren(t, left.Children[1].Children[1], ship.NodeColumn, "t1y", "t20")

	// 2) V_SPLIT right of t1z -> t21 opens immediately to the right of t1z (not left).
	mustDo(t, viewerA, "focus_terminal", map[string]any{"terminal": "t1z"})
	mustDo(t, viewerA, "split_right", nil)
	waitCond(t, 2*time.Second, func() bool {
		return coreHasTerminalInDoc(core, "t21") && coreTerminalHasSpaceLabel(core, "t21")
	}, "t21 saved and labeled")

	doc = loadCoreLayoutDoc(t, core)
	assertNodeChildren(t, doc.Spaces[0].Tabs[0].Root.Children[0].Children[0], ship.NodeRow, "t19", "t1z", "t21")

	// 3) V_SPLIT right of bottom-left t1s -> t22 opens immediately right of t1s on bottom row.
	mustDo(t, viewerA, "focus_terminal", map[string]any{"terminal": "t1s"})
	mustDo(t, viewerA, "split_right", nil)
	waitCond(t, 2*time.Second, func() bool {
		return coreHasTerminalInDoc(core, "t22") && coreTerminalHasSpaceLabel(core, "t22")
	}, "t22 saved and labeled")

	assertVideoSplitConverged(t, core, viewerB)

	// 4) new_tab with 2 viewers preserves non-empty tab name "2".
	mustDo(t, viewerA, "new_tab", nil)
	waitCond(t, 2*time.Second, func() bool {
		return coreHasTerminalInDoc(core, "t23") && coreTerminalHasSpaceLabel(core, "t23")
	}, "t23 saved in tab 2")
	doc = loadCoreLayoutDoc(t, core)
	if len(doc.Spaces[0].Tabs) != 2 || doc.Spaces[0].Tabs[1].Name != "2" {
		t.Fatalf("expected second tab named %q, got %+v", "2", doc.Spaces[0].Tabs)
	}
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, viewerB), "2")
	}, "viewerB renders tab 2 name")
}

func assertVideoSplitConverged(t *testing.T, core *mock.CoreClient, viewerB *tui.App) {
	t.Helper()
	doc := loadCoreLayoutDoc(t, core)
	root := doc.Spaces[0].Tabs[0].Root
	if len(root.Children) != 2 || root.Children[1].Content.Terminal != "t1b" {
		t.Fatalf("right pane t1b corrupted: %+v", root.Children)
	}
	left := root.Children[0]
	assertNodeChildren(t, left.Children[0], ship.NodeRow, "t19", "t1z", "t21")
	bot := left.Children[1]
	if bot.Type != ship.NodeRow || len(bot.Children) != 3 {
		t.Fatalf("bottom row = %+v, want [t1s, t22, col(t1y,t20)]", bot)
	}
	if bot.Children[0].Content.Terminal != "t1s" || bot.Children[1].Content.Terminal != "t22" {
		t.Fatalf("bottom row prefix = [%s, %s], want [t1s, t22]",
			bot.Children[0].Content.Terminal, bot.Children[1].Content.Terminal)
	}
	assertNodeChildren(t, bot.Children[2], ship.NodeColumn, "t1y", "t20")
	assertViewerBVideoLayout(t, viewerB)
}

func mustTokenPos(t *testing.T, scr, token string) (x, y int) {
	t.Helper()
	x, y, ok := findTokenPos(scr, token)
	if !ok {
		t.Fatalf("missing pane label %q on viewerB:\n%s", token, scr)
	}
	return x, y
}

func assertViewerBVideoLayout(t *testing.T, viewerB *tui.App) {
	t.Helper()
	waitCond(t, 2*time.Second, func() bool {
		scr := screenText(t, viewerB)
		return strings.Contains(scr, "t20") && strings.Contains(scr, "t21") && strings.Contains(scr, "t22")
	}, "viewerB renders t20, t21, t22")
	scr := screenText(t, viewerB)
	x19, y19 := mustTokenPos(t, scr, "t19")
	x1z, y1z := mustTokenPos(t, scr, "t1z")
	x21, y21 := mustTokenPos(t, scr, "t21")
	x1s, y1s := mustTokenPos(t, scr, "t1s")
	x22, y22 := mustTokenPos(t, scr, "t22")
	_, y1y := mustTokenPos(t, scr, "t1y")
	_, y20 := mustTokenPos(t, scr, "t20")
	if y1z != y19 || y21 != y19 || x21 <= x1z || x1z <= x19 {
		t.Fatalf("top row order wrong on viewerB: t19=(%d,%d) t1z=(%d,%d) t21=(%d,%d)", x19, y19, x1z, y1z, x21, y21)
	}
	if y1s <= y19 || y22 != y1s || x22 <= x1s {
		t.Fatalf("bottom row order wrong on viewerB: t19_y=%d t1s=(%d,%d) t22=(%d,%d)", y19, x1s, y1s, x22, y22)
	}
	if y20 <= y1y {
		t.Fatalf("t20 must be below t1y on viewerB: t1y_y=%d t20_y=%d", y1y, y20)
	}
}

func TestSplitConflictRelocatesPeerPreAdoptionWithRemappedIDs(t *testing.T) {
	core := seedVideoCore(t)
	installSequentialSpawner(t, core, "t20")

	var injected atomic.Bool
	proxy := &proxyCoreClient{
		CoreClient: core,
		docSet: func(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
			if injected.CompareAndSwap(false, true) {
				// Peer beats Viewer A with regenerated Tab.ID & Node.IDs AND
				// pre-adopts t20 into the wrong slot: top row [t19, t20, t1z].
				peerDoc := videoLayoutDoc("tb_peer", "peer_")
				top := peerDoc.Spaces[0].Tabs[0].Root.Children[0].Children[0]
				top.Children = []*ship.Node{
					top.Children[0],
					{ID: "peer_t20", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t20"}},
					top.Children[1],
				}
				if _, err := core.DocSet(ctx, name, machine, peerDoc, version); err != nil {
					t.Errorf("inject peer conflict doc: %v", err)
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

	waitCond(t, 2*time.Second, func() bool {
		snap, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
		return err == nil && snap.Version >= 3
	}, "conflict resolved and v3 committed")

	doc := loadCoreLayoutDoc(t, core)
	left := doc.Spaces[0].Tabs[0].Root.Children[0]
	assertNodeChildren(t, left.Children[0], ship.NodeRow, "t19", "t1z")
	assertNodeChildren(t, left.Children[1].Children[1], ship.NodeColumn, "t1y", "t20")
}

func TestChainedSplitsBeforeFirstDocSetCommits(t *testing.T) {
	core := seedVideoCore(t)
	installSequentialSpawner(t, core, "t20", "t21")

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var firstOnce sync.Once
	proxy := &proxyCoreClient{
		CoreClient: core,
		docSet: func(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
			firstOnce.Do(func() {
				close(firstEntered)
				<-releaseFirst
			})
			return core.DocSet(ctx, name, machine, value, version)
		},
	}

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: proxy, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 5 }, "initial panes attached")

	mustDo(t, app, "focus_terminal", map[string]any{"terminal": "t1y"})
	mustDo(t, app, "split_down", nil)
	select {
	case <-firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("first DocSet never started")
	}

	// While first DocSet (t20) is still blocked in flight, trigger a second split
	// (V_SPLIT on newly focused t20 -> t21).
	mustDo(t, app, "split_right", nil)
	waitCond(t, 2*time.Second, func() bool {
		_, err := core.GetTerminal(context.Background(), "t21")
		return err == nil
	}, "t21 spawned while first DocSet in flight")

	close(releaseFirst)

	waitCond(t, 2*time.Second, func() bool {
		return coreHasTerminalInDoc(core, "t20") && coreHasTerminalInDoc(core, "t21")
	}, "both chained splits t20 and t21 committed")

	doc := loadCoreLayoutDoc(t, core)
	botRight := doc.Spaces[0].Tabs[0].Root.Children[0].Children[1].Children[1]
	if botRight.Type != ship.NodeColumn || len(botRight.Children) != 2 || botRight.Children[0].Content.Terminal != "t1y" {
		t.Fatalf("expected NodeColumn[t1y, NodeRow[t20, t21]], got %+v", botRight)
	}
	assertNodeChildren(t, botRight.Children[1], ship.NodeRow, "t20", "t21")
}

func TestEarlyShellExitBeforeRunTerminalReturns(t *testing.T) {
	core := seedVideoCore(t)
	exited := "exited"
	zero := int32(0)

	var removed sync.Map
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		term := ship.Terminal{
			Address:  "t_fast",
			State:    "finished",
			Cwd:      req.Cwd,
			Argv:     []string{"-zsh"},
			Reason:   &exited,
			ExitCode: &zero,
		}
		core.SeedTerminal(&term)
		return term, nil
	}
	core.RemoveTerminalFunc = func(_ context.Context, addr string) error {
		removed.Store(addr, true)
		return nil
	}

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 5 }, "initial panes attached")

	mustDo(t, app, "focus_terminal", map[string]any{"terminal": "t1y"})
	mustDo(t, app, "split_down", nil)

	waitCond(t, 2*time.Second, func() bool {
		_, ok := removed.Load("t_fast")
		return ok
	}, "early-exited shell t_fast removed without mounting")

	if coreHasTerminalInDoc(core, "t_fast") {
		t.Fatal("early-exited shell t_fast must not be mounted in LayoutDoc")
	}
}

func TestRespawnConflictFallbackByAnchorTerminal(t *testing.T) {
	core := seedVideoCore(t)
	exited := "exited"
	one := int32(1)
	core.SeedTerminal(&ship.Terminal{
		Address: "t1y",
		State:   "live",
		Cwd:     "/tmp/ship",
		Argv:    []string{"pytest"},
	})
	installSequentialSpawner(t, core, "t20")

	var injected atomic.Bool
	proxy := &proxyCoreClient{
		CoreClient: core,
		docSet: func(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
			if injected.CompareAndSwap(false, true) {
				// Peer regenerates all Node.IDs while t1y is still present.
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
	hb := newHeadlessBackend(120, 36)
	app := startApp(t, tui.Options{Client: proxy, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 5 }, "initial live panes attached")

	mustDo(t, app, "focus_terminal", map[string]any{"terminal": "t1y"})
	t1yDone := ship.Terminal{
		Address:  "t1y",
		State:    "finished",
		Cwd:      "/tmp/ship",
		Argv:     []string{"pytest"},
		Reason:   &exited,
		ExitCode: &one,
	}
	core.SeedTerminal(&t1yDone)
	core.BroadcastEvent(&ship.Event{
		Method:   "event",
		Type:     "finished",
		Terminal: "t1y",
		Data:     json.RawMessage(`{"reason":"exited","exit_code":1}`),
	})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "[finished")
	}, "finished recovery banner visible for t1y")

	// Press Enter on the finished pane to respawn t1y -> t20.
	hb.send(uv.KeyPressEvent{Code: uv.KeyEnter})

	waitCond(t, 2*time.Second, func() bool {
		return coreHasTerminalInDoc(core, "t20") && !coreHasTerminalInDoc(core, "t1y")
	}, "respawn replaced t1y with t20 after conflict")

	doc := loadCoreLayoutDoc(t, core)
	bot := doc.Spaces[0].Tabs[0].Root.Children[0].Children[1]
	assertNodeChildren(t, bot, ship.NodeRow, "t1s", "t20")
	waitCond(t, 2*time.Second, func() bool {
		_, err := core.GetTerminal(context.Background(), "t1y")
		return err != nil
	}, "replaced terminal t1y removed after DocSet commit")
}

func connectIsolatedPair(t *testing.T) (clientA, clientB *hc.Client) {
	t.Helper()
	bin, ok := hc.ResolveBinary("hc")
	if !ok {
		t.Skip("hc binary not installed; skipping isolated live two-viewer test")
	}
	session, rtDir, cfgDir, stateDir := setupIsolatedTUIHCSession(t)
	opts := hc.ConnectOptions{
		HCBinary: bin,
		Session:  session,
		ExtraEnv: []string{
			"HC_SOCKET=",
			"XDG_RUNTIME_DIR=" + rtDir,
			"XDG_CONFIG_HOME=" + cfgDir,
			"XDG_STATE_HOME=" + stateDir,
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var err error
	clientA, err = hc.Connect(ctx, opts)
	if err != nil {
		t.Fatalf("hc.Connect viewerA: %v", err)
	}
	_, coreInfo, _ := clientA.HelloInfo()
	assertTempTUICoreID(t, stateDir, coreInfo.ID)
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = clientA.Call(stopCtx, "server.stop", []any{}, nil)
		_ = clientA.Close()
	})
	clientB, err = hc.Connect(ctx, opts)
	if err != nil {
		t.Fatalf("hc.Connect viewerB: %v", err)
	}
	t.Cleanup(func() { _ = clientB.Close() })
	return clientA, clientB
}

func loadLiveDoc(t *testing.T, client *hc.Client) ship.LayoutDoc {
	t.Helper()
	snap, err := client.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		t.Fatalf("live DocGet: %v", err)
	}
	var doc ship.LayoutDoc
	if err := json.Unmarshal(snap.Value, &doc); err != nil {
		t.Fatalf("unmarshal live LayoutDoc: %v", err)
	}
	return doc
}

func waitLiveDocCond(t *testing.T, client *hc.Client, pred func(*ship.LayoutDoc) bool, msg string) ship.LayoutDoc {
	t.Helper()
	var last ship.LayoutDoc
	waitCond(t, 5*time.Second, func() bool {
		snap, err := client.DocGet(context.Background(), ship.DocHerdrApp, "")
		if err != nil || snap.Version == 0 {
			return false
		}
		var doc ship.LayoutDoc
		if json.Unmarshal(snap.Value, &doc) != nil {
			return false
		}
		last = doc
		return pred(&doc)
	}, msg)
	return last
}

func TestLiveTwoViewersSplitPlacementIsolatedHC(t *testing.T) {
	clientA, clientB := connectIsolatedPair(t)
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false

	viewerA := startApp(t, tui.Options{Client: clientA, Config: cfg, Backend: newHeadlessBackend(120, 36)})
	viewerB := startApp(t, tui.Options{Client: clientB, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true})

	// Wait for initial single-pane space to commit on live core.
	doc := waitLiveDocCond(t, clientA, func(d *ship.LayoutDoc) bool {
		return len(d.Spaces) == 1 && len(d.Spaces[0].Tabs) == 1 &&
			d.Spaces[0].Tabs[0].Root != nil && len(d.Spaces[0].Tabs[0].Root.Children) == 1
	}, "initial live pane persisted")
	firstTerm := doc.Spaces[0].Tabs[0].Root.Children[0].Content.Terminal

	// Wait for Viewer B to see the initial pane and keep Viewer B focused on firstTerm.
	waitCond(t, 5*time.Second, func() bool {
		return strings.Contains(screenText(t, viewerB), firstTerm)
	}, "viewerB renders initial pane")
	mustDo(t, viewerB, "focus_terminal", map[string]any{"terminal": firstTerm})

	// Split right from firstTerm -> [firstTerm, secondTerm].
	mustDo(t, viewerA, "split_right", nil)
	doc = waitLiveDocCond(t, clientA, func(d *ship.LayoutDoc) bool {
		r := d.Spaces[0].Tabs[0].Root
		return r != nil && r.Type == ship.NodeRow && len(r.Children) == 2
	}, "live split_right persisted")
	secondTerm := doc.Spaces[0].Tabs[0].Root.Children[1].Content.Terminal

	// H_SPLIT below secondTerm while Viewer B stays focused on firstTerm ->
	// root must be NodeRow[firstTerm, NodeColumn[secondTerm, thirdTerm]].
	mustDo(t, viewerA, "focus_terminal", map[string]any{"terminal": secondTerm})
	mustDo(t, viewerA, "split_down", nil)
	_ = waitLiveDocCond(t, clientA, func(d *ship.LayoutDoc) bool {
		r := d.Spaces[0].Tabs[0].Root
		return r != nil && len(r.Children) == 2 && r.Children[1].Type == ship.NodeColumn && len(r.Children[1].Children) == 2
	}, "live split_down persisted below secondTerm")
	time.Sleep(150 * time.Millisecond)

	assertLiveSplitLayout(t, clientA, firstTerm, secondTerm)

	// new_tab with both live viewers attached must preserve non-empty tab name "2".
	mustDo(t, viewerA, "new_tab", nil)
	doc = waitLiveDocCond(t, clientA, func(d *ship.LayoutDoc) bool {
		return len(d.Spaces[0].Tabs) == 2
	}, "live new_tab persisted")
	if doc.Spaces[0].Tabs[1].Name != "2" {
		t.Fatalf("live new_tab name = %q, want %q", doc.Spaces[0].Tabs[1].Name, "2")
	}
}

func assertLiveSplitLayout(t *testing.T, client *hc.Client, firstTerm, secondTerm string) {
	t.Helper()
	doc := loadLiveDoc(t, client)
	root := doc.Spaces[0].Tabs[0].Root
	if root.Type != ship.NodeRow || len(root.Children) != 2 || root.Children[0].Content.Terminal != firstTerm {
		t.Fatalf("live root corrupted by passive viewer: %+v", root)
	}
	col := root.Children[1]
	if col.Type != ship.NodeColumn || len(col.Children) != 2 || col.Children[0].Content.Terminal != secondTerm {
		t.Fatalf("live H_SPLIT yanked out of NodeColumn: %+v", col)
	}
}
