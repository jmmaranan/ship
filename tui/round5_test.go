package tui_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

func TestRound5Fix1CursorCUPAfterUnrelatedCellUpdate(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("snow", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) == 1 }, "attached")

	s := core.Streams()[0]
	// Frame 1: 3-row boxed tab bar (rows 0..2) + 3-row card top chrome places inner at
	// screen (1, 6), so pane col 5, row 10 is screen (6, 16) => CUP \x1b[17;7H.
	s.PushData([]byte("\x1b[11;6H"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b[17;7H")
	}, "initial cursor CUP emitted")

	hb.out.Reset()
	// Frame 2: modify cell at (20, 3) (falling snowflake) while pane cursor stays at (5, 10).
	s.PushData([]byte("\x1b7\x1b[4;21H*\x1b8"))
	waitCond(t, 2*time.Second, func() bool {
		raw := hb.out.String()
		return strings.Contains(raw, "*") && strings.Contains(raw, "\x1b[?2026l")
	}, "frame 2 snowflake flushed")

	raw := hb.out.String()
	// Expect DECRC restore before Render, DECSC save after Render, and explicit CUP
	// back to the prompt strictly between '*' and the closing Mode 2026 end marker.
	starIdx := strings.Index(raw, "*")
	endSyncIdx := strings.Index(raw[starIdx:], "\x1b[?2026l")
	if endSyncIdx < 0 {
		t.Fatalf("missing closing Mode 2026 after snowflake: %q", raw)
	}
	segment := raw[starIdx : starIdx+endSyncIdx]
	cup := "\x1b[17;7H"
	if !strings.Contains(segment, cup) {
		t.Fatalf("Fix 1: expected explicit %q after '*' and before Mode 2026 end, got %q", cup, segment)
	}
	if !strings.Contains(segment, "\x1b7") {
		t.Fatalf("Fix 1: expected DECSC (\\x1b7) after Render(), got %q", segment)
	}
}

func TestRound5Fix2AutoCloseFinishedShellAndHideFromHERD(t *testing.T) {
	core := mock.NewCoreClient()
	zero := int32(0)
	one := int32(1)
	exited := "exited"

	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"-bash"}})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"pytest"}})
	core.SeedTerminal(&ship.Terminal{
		Address:  "t_old",
		State:    "finished",
		Cwd:      "/tmp",
		Argv:     []string{"-bash"},
		Reason:   &exited,
		ExitCode: &zero,
	})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "main", Folder: "/tmp",
			Tabs: []ship.Tab{
				{ID: "tab1", Name: "1", Root: &ship.Node{ID: "tab1", Type: ship.NodeRow, Children: []*ship.Node{{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}}}},
				{ID: "tab2", Name: "2", Root: &ship.Node{ID: "tab2", Type: ship.NodeRow, Children: []*ship.Node{{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}}}}},
			},
		}},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var gotRm []bool
	var removed []string
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		mu.Lock()
		gotRm = append(gotRm, req.Rm)
		mu.Unlock()
		term := ship.Terminal{Address: "t_new", State: "live", Cwd: req.Cwd, Labels: req.Labels, Argv: []string{"-zsh"}}
		core.SeedTerminal(&term)
		raw, _ := json.Marshal(term)
		core.BroadcastEvent(&ship.Event{Method: "event", Type: "created", Terminal: "t_new", Data: raw})
		return term, nil
	}
	core.RemoveTerminalFunc = func(_ context.Context, addr string) error {
		mu.Lock()
		removed = append(removed, addr)
		mu.Unlock()
		return nil
	}

	hb := newHeadlessBackend(120, 30)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 2 }, "attached")

	// Unmounted finished bash must NOT appear in HERD sidebar.
	if txt := screenText(t, app); strings.Contains(txt, "t_old") {
		t.Fatalf("Fix 2: unmounted finished terminal t_old leaked into HERD:\n%s", txt)
	}

	// R2: Spawned shells MUST set Rm: false so daemon restarts preserve saved layouts.
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "new_tab"}); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(gotRm) == 1 && !gotRm[0]
	}, "RunRequest.Rm == false on spawned shell")

	// Finished interactive shell (even non-zero exit) auto-closes and calls RemoveTerminal.
	t1Done := ship.Terminal{Address: "t1", State: "finished", Cwd: "/tmp", Argv: []string{"-bash"}, Reason: &exited, ExitCode: &one}
	core.SeedTerminal(&t1Done)
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "finished", Terminal: "t1", Data: json.RawMessage(`{"reason":"exited","exit_code":1}`)})
	waitCond(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, a := range removed {
			if a == "t1" {
				return true
			}
		}
		return false
	}, "finished shell t1 auto-removed")

	// Non-shell command exiting non-zero stays mounted with [finished recovery banner.
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "t2"}})
	t2Done := ship.Terminal{Address: "t2", State: "finished", Cwd: "/tmp", Argv: []string{"pytest"}, Reason: &exited, ExitCode: &one}
	core.SeedTerminal(&t2Done)
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "finished", Terminal: "t2", Data: json.RawMessage(`{"reason":"exited","exit_code":1}`)})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "[finished")
	}, "non-zero non-shell t2 stays mounted with recovery banner")
}

func TestRound5Fix3EmptySpacePrunedAndLastSpaceExits(t *testing.T) {
	core := mock.NewCoreClient()
	exited := "exited"
	zero := int32(0)
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"-bash"}})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"-bash"}})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{
			{ID: "s1", Name: "one", Folder: "/tmp", Tabs: []ship.Tab{{ID: "tab1", Name: "1", Root: &ship.Node{ID: "tab1", Type: ship.NodeRow, Children: []*ship.Node{{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}}}}}},
			{ID: "s2", Name: "two", Folder: "/tmp", Tabs: []ship.Tab{{ID: "tab2", Name: "1", Root: &ship.Node{ID: "tab2", Type: ship.NodeRow, Children: []*ship.Node{{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}}}}}}},
		},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	hb := newHeadlessBackend(100, 30)
	app, err := tui.New(tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 2 }, "both spaces attached")

	// Closing the only pane of s1 prunes s1 while keeping ship running on s2.
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "close_pane"})
	waitCond(t, 2*time.Second, func() bool {
		st, stErr := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		return stErr == nil && st.(tui.StatusSnapshot).SpaceCount == 1
	}, "empty space s1 pruned")

	// Exiting the last shell in s2 quits ship cleanly and flushes the empty LayoutDoc.
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "finished", Cwd: "/tmp", Argv: []string{"-bash"}, Reason: &exited, ExitCode: &zero})
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "finished", Terminal: "t2", Data: json.RawMessage(`{"reason":"exited","exit_code":0}`)})
	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("App.Run exited with error: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Fix 3: App.Run did not exit cleanly after last space closed")
	}
	snap, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		t.Fatal(err)
	}
	var saved ship.LayoutDoc
	if err := json.Unmarshal(snap.Value, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Spaces) != 0 {
		t.Fatalf("Fix 3: expected empty LayoutDoc flushed on exit, got %d spaces", len(saved.Spaces))
	}
}

func TestRound5Fix4ZeroRenderForwardedKeyLeadingEchoAndKittyMode(t *testing.T) {
	// Zero-alloc Session.ActiveTerminalAddr().
	s := ship.NewSession(ship.SessionOptions{DocName: ship.DocHerdrApp})
	s.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	s.CreateSpaceWithIDs("", "sp1", "one", "/tmp", "tb1", "1", "t1")
	if got := s.ActiveTerminalAddr(); got != "t1" {
		t.Fatalf("ActiveTerminalAddr = %q, want t1", got)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = s.ActiveTerminalAddr() }); allocs != 0 {
		t.Fatalf("ActiveTerminalAddr allocs = %v, want 0", allocs)
	}

	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("fast", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) == 1 }, "attached")

	// Wait for attach-hold quiet timer (50ms) to reveal the initial cursor before testing zero-render input.
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b[?25h")
	}, "initial cursor revealed after attach hold")
	initOut := hb.out.String()
	if strings.Contains(initOut, "\x1b[=7;") || strings.Contains(initOut, "\x1b[>7u") {
		t.Fatalf("Fix 4: outer ReportEventTypes enabled by default: %q", initOut)
	}
	if !strings.Contains(initOut, "\x1b[=5;1u") {
		t.Fatalf("Fix 4: expected baseline Kitty flags =5;1u, got %q", initOut)
	}

	// A late startup frame can still follow the cursor reveal on a slow machine;
	// wait for output to settle so it is not mistaken for a keystroke render.
	lastLen, quietSince := -1, time.Now()
	waitCond(t, 5*time.Second, func() bool {
		if n := len(hb.out.String()); n != lastLen {
			lastLen, quietSince = n, time.Now()
		}
		return time.Since(quietSince) >= 150*time.Millisecond
	}, "startup output settled")

	// Forwarded keystrokes trigger ZERO renders before PTY echoes.
	hb.out.Reset()
	hb.send(uv.KeyPressEvent{Code: 'a', Text: "a"})
	hb.send(uv.KeyPressEvent{Code: 'b', Text: "b"})
	hb.send(uv.KeyPressEvent{Code: 'c', Text: "c"})
	stream := core.Streams()[0]
	waitCond(t, 2*time.Second, func() bool {
		n := 0
		for _, b := range stream.SentInputs() {
			n += len(b)
		}
		return n >= 3
	}, "3 keystrokes forwarded")
	time.Sleep(25 * time.Millisecond)
	if hb.out.String() != "" {
		t.Fatalf("Fix 4: forwarded keystrokes triggered unexpected render output: %q", hb.out.String())
	}

	// Leading-edge echo renders immediately upon PTY output after idle.
	start := time.Now()
	stream.PushData([]byte("ECHO-NOW"))
	waitCond(t, 500*time.Millisecond, func() bool {
		return strings.Contains(hb.out.String(), "ECHO-NOW")
	}, "echo rendered")
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("Fix 4: leading-edge echo render slow: %v", elapsed)
	}
}
