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

func TestRound6R1UnmountedJobUntouchedAndShDashCStaysMounted(t *testing.T) {
	core := mock.NewCoreClient()
	exited := "exited"
	zero := int32(0)
	three := int32(3)

	// Mounted: t1 is `sh -c "echo hi; exit 3"` (must stay mounted), t2 is non-shell exit 0 (closes, NOT removed).
	// Unmounted: t_bg is another agent's shell job (must NEVER be touched or removed).
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"sh", "-c", "echo hi; exit 3"}})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"pytest"}})
	core.SeedTerminal(&ship.Terminal{Address: "t_bg", State: "live", Cwd: "/tmp", Argv: []string{"bash", "-l"}})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "r1", Folder: "/tmp",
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
	var removed []string
	core.RemoveTerminalFunc = func(_ context.Context, addr string) error {
		mu.Lock()
		removed = append(removed, addr)
		mu.Unlock()
		return nil
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 2 }, "mounted panes attached")

	// R1(a): unmounted background job finishes -> RemoveTerminal MUST NOT be called.
	core.SeedTerminal(&ship.Terminal{Address: "t_bg", State: "finished", Cwd: "/tmp", Argv: []string{"bash", "-l"}, Reason: &exited, ExitCode: &zero})
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "finished", Terminal: "t_bg", Data: json.RawMessage(`{"reason":"exited","exit_code":0}`)})

	// R1(b): mounted non-shell exit 0 closes its tab, but RemoveTerminal MUST NOT be called.
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "finished", Cwd: "/tmp", Argv: []string{"pytest"}, Reason: &exited, ExitCode: &zero})
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "finished", Terminal: "t2", Data: json.RawMessage(`{"reason":"exited","exit_code":0}`)})
	waitCond(t, 2*time.Second, func() bool {
		return !strings.Contains(screenText(t, app), "t2")
	}, "non-shell t2 tab closed and hidden from HERD")

	// R1(c): mounted `sh -c "...; exit 3"` is NOT an interactive shell -> stays mounted with banner.
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "finished", Cwd: "/tmp", Argv: []string{"sh", "-c", "echo hi; exit 3"}, Reason: &exited, ExitCode: &three})
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "finished", Terminal: "t1", Data: json.RawMessage(`{"reason":"exited","exit_code":3}`)})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "[finished")
	}, "sh -c exit 3 stays mounted with banner")

	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(removed) != 0 {
		t.Fatalf("R1: expected zero RemoveTerminal calls for t_bg/t2/t1, got %v", removed)
	}
}

func TestRound6R3TeardownResetsCursorStyleAndColor(t *testing.T) {
	core := mock.NewCoreClient()
	hb := newHeadlessBackend(80, 24)
	app, err := tui.New(tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	if runErr := <-done; runErr != nil {
		t.Fatalf("App.Run: %v", runErr)
	}
	out := hb.out.String()
	if !strings.Contains(out, "\x1b[0 q\x1b]112\x07") {
		t.Fatalf("R3: teardown missing cursor style/color reset \\x1b[0 q\\x1b]112\\x07: %q", out)
	}
}

func TestRound6R4TypingReclaimsSizeAfterRemoteShrink(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("r4", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) == 1 }, "attached")

	s := core.Streams()[0]
	before := len(s.Resizes())
	// Another viewer shrinks the PTY to 40x12; syncRemoteSize must yield without echoing Resize.
	core.BroadcastEvent(&ship.Event{
		Method:   "event",
		Type:     "size",
		Terminal: "t1",
		Data:     json.RawMessage(`{"cols":40,"rows":12}`),
	})
	time.Sleep(50 * time.Millisecond)
	if after := len(s.Resizes()); after != before {
		t.Fatalf("syncRemoteSize echoed unexpected Resize before typing (before=%d after=%d)", before, after)
	}

	// Typing in ship must reclaim ship's solved tile size (> 40x12).
	hb.send(uv.KeyPressEvent{Code: 'a', Text: "a"})
	waitCond(t, 2*time.Second, func() bool {
		for _, r := range s.Resizes()[before:] {
			if r.Cols > 40 && r.Rows > 12 {
				return true
			}
		}
		return false
	}, "typing reclaimed ship tile size after remote shrink")
}
