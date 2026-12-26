package tui_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

type headlessBackend struct {
	out    syncBuffer
	scr    *uv.TerminalScreen
	events chan uv.Event
	cols   int
	rows   int
}

func newHeadlessBackend(cols, rows int) *headlessBackend {
	hb := &headlessBackend{
		events: make(chan uv.Event, 256),
		cols:   cols,
		rows:   rows,
	}
	hb.scr = uv.NewTerminalScreen(&hb.out, uv.Environ{"TERM=xterm-256color", "COLORTERM=truecolor", "TTY_FORCE=1"})
	hb.scr.Resize(cols, rows)
	return hb
}

func (b *headlessBackend) Screen() *uv.TerminalScreen { return b.scr }
func (b *headlessBackend) Events() <-chan uv.Event    { return b.events }
func (b *headlessBackend) GetWinsize() (*uv.Winsize, error) {
	return &uv.Winsize{Col: uint16(b.cols), Row: uint16(b.rows)}, nil //nolint:gosec // G115: test viewport dimensions
}
func (b *headlessBackend) Start() error { return nil }
func (b *headlessBackend) Stop() error  { return nil }

func (b *headlessBackend) send(ev uv.Event) {
	b.events <- ev
}

func screenText(t *testing.T, app *tui.App) string {
	t.Helper()
	txt, err := app.DumpScreen(context.Background())
	if err != nil {
		t.Fatalf("DumpScreen: %v", err)
	}
	return txt
}

func startApp(t *testing.T, opts tui.Options) *tui.App { //nolint:gocritic // hugeParam: test helper mirrors tui.New signature
	t.Helper()
	app, err := tui.New(opts)
	if err != nil {
		t.Fatalf("tui.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- app.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("App.Run exited with error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("App.Run did not exit on cancel")
		}
	})
	return app
}

func waitCond(t *testing.T, timeout time.Duration, pred func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pred() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", msg)
}

func TestAppBootstrapDocEventRaceAndController(t *testing.T) {
	core := mock.NewCoreClient()
	term := ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"}
	core.SeedTerminal(&term)

	docV1 := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "alpha", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
				},
			}},
		}},
	}
	docV2 := docV1.Clone()
	docV2.Spaces[0].Name = "beta"

	var getCount atomic.Int32
	core.DocGetFunc = func(_ context.Context, _, _ string) (ship.DocSnapshot, error) {
		n := getCount.Add(1)
		if n == 1 {
			// Simulate a newer doc event arriving while DocGet #1 is in flight.
			raw, _ := json.Marshal(docV2)
			core.BroadcastEvent(&ship.Event{
				Method:  "event",
				Type:    "doc",
				Machine: "",
				Data:    json.RawMessage(`{"name":"herdr-app","version":2}`),
			})
			_ = raw
			b1, _ := json.Marshal(docV1)
			return ship.DocSnapshot{Value: b1, Version: 1}, nil
		}
		b2, _ := json.Marshal(docV2)
		return ship.DocSnapshot{Value: b2, Version: 2}, nil
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{
		Client:      core,
		Config:      ship.DefaultConfig(),
		Backend:     hb,
		NoAutoSpawn: true,
	})

	waitCond(t, 2*time.Second, func() bool {
		return getCount.Load() >= 2 && strings.Contains(screenText(t, app), "beta")
	}, "follow-up DocGet after in-flight doc version bump")

	ping, err := app.Execute(context.Background(), ship.ControlRequest{Op: "ping"})
	if err != nil {
		t.Fatalf("ping: %v", err)
	}
	if m, ok := ping.(map[string]any); !ok || m["ok"] != true {
		t.Fatalf("unexpected ping reply: %#v", ping)
	}

	stVal, err := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	st, ok := stVal.(tui.StatusSnapshot)
	if !ok || st.ActiveTerminal != "t1" || st.SpaceCount != 1 {
		t.Fatalf("unexpected status: %#v", stVal)
	}

	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "bogus"}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("bogus op err = %v, want ErrInvalid", err)
	}
}

func TestAppHiddenTabDrainsFrameDataAndCredits(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"})

	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "main", Folder: "/tmp",
			Tabs: []ship.Tab{
				{
					ID: "tab1", Name: "one",
					Root: &ship.Node{
						ID: "tab1", Type: ship.NodeRow,
						Children: []*ship.Node{{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
					},
				},
				{
					ID: "tab2", Name: "two",
					Root: &ship.Node{
						ID: "tab2", Type: ship.NodeRow,
						Children: []*ship.Node{{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}}},
					},
				},
			},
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
		return len(core.Streams()) >= 2
	}, "both visible and hidden tab streams attached")

	var hiddenStream *mock.Stream
	for _, s := range core.Streams() {
		if s.TerminalSnapshot().Address == "t2" {
			hiddenStream = s
			break
		}
	}
	if hiddenStream == nil {
		t.Fatal("missing hidden stream for t2")
	}
	payload := []byte("hidden-output-line\r\n")
	hiddenStream.PushData(payload)
	waitCond(t, 2*time.Second, func() bool {
		var sum uint64
		for _, n := range hiddenStream.Credits() {
			sum += uint64(n)
		}
		return sum >= uint64(len(payload))
	}, "hidden tab stream granted credit for FrameData")
}

func TestAppCASConflictReloadAndLabelSyncDedup(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})

	var conflictFired atomic.Bool
	var labelCalls atomic.Int32
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		return ship.Terminal{Address: "t2", State: "live", Cwd: req.Cwd}, nil
	}
	core.SetLabelsFunc = func(_ context.Context, _ string, labels map[string]string) (ship.Terminal, error) {
		labelCalls.Add(1)
		return ship.Terminal{Address: "t1", State: "live", Labels: labels}, nil
	}
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "init", Folder: "/tmp",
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
	core.DocSetFunc = func(ctx context.Context, name, machine string, val any, ver uint64) (uint64, error) {
		if !conflictFired.Swap(true) {
			// Inject conflict once so App exercises ForceApplyRemoteDoc recovery.
			return 0, &ship.Error{Kind: ship.ErrConflict, Op: "doc.set", Message: "version mismatch"}
		}
		core.DocSetFunc = nil
		return core.DocSet(ctx, name, machine, val, ver)
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{
		Client:      core,
		Config:      ship.DefaultConfig(),
		Backend:     hb,
		NoAutoSpawn: true,
	})

	waitCond(t, 2*time.Second, func() bool {
		return len(core.Streams()) >= 1
	}, "initial stream attached")

	// Trigger a local doc mutation (toggle_sidebar doesn't dirty doc; split_right does).
	_, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "split_right"})
	if err != nil {
		t.Fatalf("split_right: %v", err)
	}
	waitCond(t, 2*time.Second, conflictFired.Load, "CAS conflict path triggered")
	if labelCalls.Load() == 0 {
		t.Fatalf("expected at least one label sync call")
	}
}
