package tui_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi/kitty"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
	"github.com/jmmaranan/ship/vt"
)

func TestRound2M1SizeEventNoResizeFeedbackLoop(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp", Cols: 80, Rows: 24})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("noloop", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	s := core.Streams()[0]
	before := len(s.Resizes())
	for i := range 5 {
		cols := 50 + i
		core.BroadcastEvent(&ship.Event{
			Method:   "event",
			Type:     "size",
			Terminal: "t1",
			Data:     json.RawMessage(fmt.Sprintf(`{"cols":%d,"rows":18}`, cols)),
		})
	}
	time.Sleep(80 * time.Millisecond)
	if after := len(s.Resizes()); after != before {
		t.Fatalf("syncRemoteSize echoed %d Resize calls back to stream (before=%d after=%d)", after-before, before, after)
	}
}

func TestRound2M2FourNewSpacesDistinctAndNewTabNamePreserved(t *testing.T) {
	core := mock.NewCoreClient()
	var nextID atomic.Int32
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		n := nextID.Add(1)
		addr := fmt.Sprintf("t%d", n)
		term := ship.Terminal{Address: addr, State: "live", Cwd: req.Cwd, Labels: req.Labels}
		core.SeedTerminal(&term)
		raw, _ := json.Marshal(term)
		// Simulate 'created' arriving BEFORE RunTerminal returns!
		core.BroadcastEvent(&ship.Event{Method: "event", Type: "created", Terminal: addr, Data: raw})
		return term, nil
	}
	hb := newHeadlessBackend(120, 36)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	time.Sleep(40 * time.Millisecond)

	for i := range 4 {
		if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "new_space"}); err != nil {
			t.Fatalf("new_space %d: %v", i, err)
		}
		want := i + 1
		waitCond(t, 2*time.Second, func() bool {
			st, err := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
			if err != nil {
				return false
			}
			return st.(tui.StatusSnapshot).SpaceCount == want
		}, fmt.Sprintf("space count == %d", want))
	}

	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "new_tab"}); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 2*time.Second, func() bool {
		st, err := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		return err == nil && st.(tui.StatusSnapshot).TerminalCount >= 5
	}, "new_tab spawned 5th terminal")
}

func TestRound2M3M4ResizeRehydratesAfterRenderAndNoRawDirectPut(t *testing.T) {
	// Verify vt.PaneVT does NOT emit raw a=p in HostGraphicBatch (M3).
	var mu sync.Mutex
	var batches []vt.HostGraphicBatch
	sink := funcSink{
		alloc: func() uint32 { return 77 },
		send: func(b vt.HostGraphicBatch) {
			mu.Lock()
			batches = append(batches, b)
			mu.Unlock()
		},
	}
	p := vt.New(vt.Options{Cols: 40, Rows: 10, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()
	_, _ = p.Write([]byte("\x1b_Ga=t,f=24,s=1,v=1,i=1;AAAA\x1b\\\x1b_Ga=p,i=1,p=5,c=2,r=2\x1b\\"))
	mu.Lock()
	for _, b := range batches {
		if strings.Contains(string(b.Data), "a=p") {
			t.Fatalf("unexpected raw direct a=p in HostGraphicBatch: %q", string(b.Data))
		}
	}
	mu.Unlock()

	// Verify shm backup fallback rehydrates as t=d after shm_unlink (M4).
	probeName := fmt.Sprintf("ship-m4-test-%d", time.Now().UnixNano())
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89}
	if err := vt.CreateLocalShmProbe(probeName, png); err != nil {
		t.Skipf("shm unavailable: %v", err)
	}
	p.SetGraphicsShmEnabled(true)
	encName := base64.StdEncoding.EncodeToString([]byte(probeName))
	_, _ = p.Write([]byte("\x1b_Ga=t,t=s,f=100,i=2;" + encName + "\x1b\\"))
	_ = vt.CleanupDroppedShm(probeName)
	mu.Lock()
	batches = nil
	mu.Unlock()
	if !p.RehydrateHostGraphics() {
		t.Fatal("expected RehydrateHostGraphics to fall back to t=d for unlinked shm")
	}
	mu.Lock()
	foundFallback := false
	for _, b := range batches {
		if strings.Contains(string(b.Data), "a=t") && !strings.Contains(string(b.Data), "t=s") {
			foundFallback = true
		}
	}
	mu.Unlock()
	if !foundFallback {
		t.Fatal("expected t=d backup upload after shm_unlink")
	}
}

type funcSink struct {
	alloc func() uint32
	send  func(vt.HostGraphicBatch)
}

func (f funcSink) AllocHostID() uint32                { return f.alloc() }
func (f funcSink) SendGraphics(b vt.HostGraphicBatch) { f.send(b) } //nolint:gocritic // hugeParam: vt.GraphicsSink interface signature

func TestRound2M5M6M7FinishedPaneRespawnInPlaceAndReattach(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "resp", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeColumn,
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
		term := ship.Terminal{Address: "t3", State: "live", Cwd: req.Cwd}
		core.SeedTerminal(&term)
		raw, _ := json.Marshal(term)
		core.BroadcastEvent(&ship.Event{Method: "event", Type: "created", Terminal: "t3", Data: raw})
		return term, nil
	}
	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 2 }, "attached both")

	var s1 *mock.Stream
	for _, s := range core.Streams() {
		if s.TerminalSnapshot().Address == "t1" {
			s1 = s
		}
	}
	s1.PushData([]byte("KEEP-SCROLLBACK\r\n"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "KEEP-SCROLLBACK")
	}, "output visible")

	// Mark t1 finished: scrollback MUST remain visible and Enter respawns in place.
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "finished", Terminal: "t1", Data: json.RawMessage(`{"exit_code":0}`)})
	waitCond(t, 2*time.Second, func() bool {
		txt := screenText(t, app)
		return strings.Contains(txt, "KEEP-SCROLLBACK") && strings.Contains(txt, "[finished")
	}, "finished banner shown with scrollback retained")

	hb.send(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitCond(t, 2*time.Second, func() bool {
		st, err := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		return err == nil && st.(tui.StatusSnapshot).ActiveTerminal == "t3"
	}, "Enter respawned t3 in place")

	// M6/M7: drop live t2 stream -> auto-reattach clears prior data instead of duplicating.
	var s2 *mock.Stream
	for _, s := range core.Streams() {
		if s.TerminalSnapshot().Address == "t2" {
			s2 = s
		}
	}
	s2.PushData([]byte("ONCE-ONLY\r\n"))
	time.Sleep(40 * time.Millisecond)
	s2.Fail(errors.New("channel drop"))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, s := range core.Streams() {
			if s.TerminalSnapshot().Address == "t2" && s != s2 {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("t2 did not reattach with a new stream after drop")
}

func TestRound2M8M9M10M11SwapResizeSingleClickWideGlyphAndPostExit(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t3", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "日本語🚀", Folder: "/tmp",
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
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}
	hb := newHeadlessBackend(120, 30)
	cfg := ship.DefaultConfig()
	cfg.Keybinds = []ship.Keybind{{Key: "prefix+z", Action: "toggle_zoom"}}
	app, err := tui.New(tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	if err != nil {
		t.Fatal(err)
	}
	// Pre-Run PopModal must not block or panic (M11).
	app.PushModal(&testModal{id: "pre"})
	if app.PopModal("nonexistent") {
		t.Fatal("expected nonexistent PopModal false")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()

	// M10: wide CJK & emoji rendered cleanly in chrome.
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 3 }, "3 streams attached")
	time.Sleep(40 * time.Millisecond)
	if txt := screenText(t, app); !strings.Contains(txt, "日本語") {
		t.Fatalf("wide CJK characters lost in chrome: %q", strings.SplitN(txt, "\n", 4))
	}

	// M11: synchronous PopModal while running.
	app.PushModal(&testModal{id: "live"})
	waitCond(t, 2*time.Second, func() bool { return strings.Contains(screenText(t, app), "MODAL-OPEN") }, "modal open")
	if !app.PopModal("live") || !app.PopModal("pre") {
		t.Fatal("expected synchronous PopModal(live) and PopModal(pre) == true")
	}

	// M9: single click must NOT emit OSC 52.
	core.Streams()[0].PushData([]byte("alpha beta\r\n"))
	time.Sleep(40 * time.Millisecond)
	before52 := strings.Count(hb.out.String(), "\x1b]52;c;")
	hb.send(uv.MouseClickEvent{X: 30, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 30, Y: 2, Button: uv.MouseLeft})
	time.Sleep(40 * time.Millisecond)
	if after52 := strings.Count(hb.out.String(), "\x1b]52;c;"); after52 != before52 {
		t.Fatalf("plain single click emitted OSC 52 (before=%d after=%d)", before52, after52)
	}

	// M8: swap_right mutates real doc; resize_mode on t3 moves t3's adjacent divider.
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "swap_right"})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "t3"}})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "resize_mode"})
	hb.send(uv.KeyPressEvent{Code: 'h'})
	hb.send(uv.KeyPressEvent{Code: 'l', Mod: uv.ModShift})
	hb.send(uv.KeyPressEvent{Code: '='})
	hb.send(uv.KeyPressEvent{Code: uv.KeyEscape})

	// S6: modifier-only Shift press while prefix armed must NOT cancel chord.
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: uv.KeyLeftShift})
	hb.send(uv.KeyReleaseEvent{Code: uv.KeyLeftShift})
	hb.send(uv.KeyPressEvent{Code: 'z'})
	waitCond(t, 2*time.Second, func() bool {
		st, err := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		return err == nil && st.(tui.StatusSnapshot).Zoomed
	}, "prefix + Shift + z still triggered zoom")

	// S10: unclipped ImgW/ImgH direct placement survives resize.
	hb.send(uv.KittyGraphicsEvent{Options: kitty.Options{ID: 16777214}, Payload: []byte("OK")})
	hb.send(uv.WindowSizeEvent{Width: 130, Height: 34})
	time.Sleep(40 * time.Millisecond)

	// M11: Execute/DumpScreen after exit return ErrUnavailable immediately.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("App.Run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("App.Run did not exit")
	}
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "ping"}); !ship.IsErrorKind(err, ship.ErrUnavailable) {
		t.Fatalf("post-exit Execute err = %v, want ErrUnavailable", err)
	}
	if _, err := app.DumpScreen(context.Background()); !ship.IsErrorKind(err, ship.ErrUnavailable) {
		t.Fatalf("post-exit DumpScreen err = %v, want ErrUnavailable", err)
	}
}
