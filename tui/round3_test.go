package tui_test

import (
	"bytes"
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

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

func TestRound3B1AndM7RetainsScrollbackOnFailedReattachAndNoDuplicate(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("b1", "t1"), 0); err != nil {
		t.Fatal(err)
	}

	var hookMu sync.Mutex
	var failAttach atomic.Bool
	var allowReattach atomic.Bool
	var failedAttempts atomic.Int32
	core.AttachFunc = func(ctx context.Context, req ship.AttachRequest) (ship.Stream, error) {
		if failAttach.Load() && !allowReattach.Load() {
			failedAttempts.Add(1)
			return nil, errors.New("core unreachable")
		}
		hookMu.Lock()
		saved := core.AttachFunc
		core.AttachFunc = nil
		s, err := core.Attach(ctx, req)
		core.AttachFunc = saved
		hookMu.Unlock()
		return s, err
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) == 1 }, "initial attach")

	s1 := core.Streams()[0]
	s1.PushData([]byte("ONCE-ONLY-LINE\r\n"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "ONCE-ONLY-LINE")
	}, "initial text visible")

	// Drop stream while subsequent attaches fail; text MUST stay visible.
	failAttach.Store(true)
	s1.Fail(errors.New("drop"))
	waitCond(t, 2*time.Second, func() bool { return failedAttempts.Load() >= 2 }, "at least 2 failed reattaches")
	if txt := screenText(t, app); !strings.Contains(txt, "ONCE-ONLY-LINE") {
		t.Fatalf("B1: scrollback wiped during failed reattach attempts: %q", txt)
	}

	// Allow reattach and replay history; content MUST appear exactly once (M7).
	allowReattach.Store(true)
	var s2 *mock.Stream
	waitCond(t, 3*time.Second, func() bool {
		for _, s := range core.Streams() {
			if s != s1 && s.TerminalSnapshot().Address == "t1" {
				s2 = s
				return true
			}
		}
		return false
	}, "reattached stream s2")
	s2.PushData([]byte("ONCE-ONLY-LINE\r\n"))
	time.Sleep(80 * time.Millisecond)
	txt := screenText(t, app)
	if n := strings.Count(txt, "ONCE-ONLY-LINE"); n != 1 {
		t.Fatalf("M7: expected ONCE-ONLY-LINE exactly once after reattach, got %d:\n%s", n, txt)
	}
}

func TestRound3B2ResizeWhileAttachInFlight(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("b2", "t1"), 0); err != nil {
		t.Fatal(err)
	}

	attachStarted := make(chan struct{}, 1)
	releaseAttach := make(chan struct{})
	var reqCols, reqRows atomic.Int64
	core.AttachFunc = func(ctx context.Context, req ship.AttachRequest) (ship.Stream, error) {
		reqCols.Store(int64(req.Cols))
		reqRows.Store(int64(req.Rows))
		select {
		case attachStarted <- struct{}{}:
		default:
		}
		<-releaseAttach
		core.AttachFunc = nil
		return core.Attach(ctx, req)
	}

	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	select {
	case <-attachStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("Attach never started")
	}

	// Resize window while Attach is blocked and wait past the 16ms debounce.
	hb.send(uv.WindowSizeEvent{Width: 140, Height: 42})
	time.Sleep(50 * time.Millisecond)
	close(releaseAttach)

	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) == 1 }, "attached")
	s := core.Streams()[0]
	oldCols := int(reqCols.Load())
	oldRows := int(reqRows.Load())
	waitCond(t, 2*time.Second, func() bool {
		for _, r := range s.Resizes() {
			if int(r.Cols) > oldCols && int(r.Rows) > oldRows {
				return true
			}
		}
		return false
	}, "stream.Resize recorded larger dimensions after in-flight Attach")
}

func TestRound3F2BackoffCooldownIgnoresEventStorm(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("f2", "t1"), 0); err != nil {
		t.Fatal(err)
	}

	var docGets atomic.Int32
	var failDoc atomic.Bool
	docFailed := make(chan struct{}, 8)
	core.DocGetFunc = func(_ context.Context, name, machine string) (ship.DocSnapshot, error) {
		docGets.Add(1)
		if failDoc.Load() {
			select {
			case docFailed <- struct{}{}:
			default:
			}
			return ship.DocSnapshot{}, errors.New("doc down")
		}
		return ship.DocSnapshot{
			Version: 1,
			Value:   json.RawMessage(`{"spaces":[{"id":"s1","name":"f2","folder":"/tmp","tabs":[{"id":"tab1","name":"1","root":{"id":"tab1","type":"row","children":[{"id":"b1","type":"block","content":{"terminal":"t1"}}]}}]}]}`),
		}, nil
	}

	var attachCalls atomic.Int32
	var failAttach atomic.Bool
	var hookMu sync.Mutex
	core.AttachFunc = func(ctx context.Context, req ship.AttachRequest) (ship.Stream, error) {
		attachCalls.Add(1)
		if failAttach.Load() {
			return nil, errors.New("attach down")
		}
		hookMu.Lock()
		saved := core.AttachFunc
		core.AttachFunc = nil
		s, err := core.Attach(ctx, req)
		core.AttachFunc = saved
		hookMu.Unlock()
		return s, err
	}

	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) == 1 }, "initial attach")

	// Trigger DocGet backoff cooldown and verify 50 events within 60ms (<< 250ms backoff) cause 0 extra DocGets.
	failDoc.Store(true)
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "doc", Machine: "", Data: json.RawMessage(`{"name":"herdr-app","version":2}`)})
	select {
	case <-docFailed:
	case <-time.After(2 * time.Second):
		t.Fatal("docGet failure did not fire")
	}
	time.Sleep(15 * time.Millisecond)
	baseDoc := docGets.Load()
	for i := range 50 {
		core.BroadcastEvent(&ship.Event{
			Method:  "event",
			Type:    "doc",
			Machine: "",
			Data:    json.RawMessage(fmt.Sprintf(`{"name":"herdr-app","version":%d}`, 10+i)),
		})
	}
	time.Sleep(60 * time.Millisecond)
	if got := docGets.Load() - baseDoc; got != 0 {
		t.Fatalf("F2: 50 events during docGet cooldown caused %d extra DocGet calls", got)
	}

	// Trigger reattach backoff cooldown and verify 50 events within 60ms (<< 200ms backoff) cause 0 extra Attaches.
	failAttach.Store(true)
	s1 := core.Streams()[0]
	s1.Fail(errors.New("drop"))
	waitCond(t, 2*time.Second, func() bool { return attachCalls.Load() >= 2 }, "initial reattach backoff armed")
	time.Sleep(15 * time.Millisecond)
	baseAttach := attachCalls.Load()
	for i := range 50 {
		core.BroadcastEvent(&ship.Event{
			Method:  "event",
			Type:    "doc",
			Machine: "",
			Data:    json.RawMessage(fmt.Sprintf(`{"name":"herdr-app","version":%d}`, 100+i)),
		})
	}
	time.Sleep(60 * time.Millisecond)
	if got := attachCalls.Load() - baseAttach; got != 0 {
		t.Fatalf("F2: 50 events during reattach cooldown caused %d extra Attach calls", got)
	}
}

func TestRound3F3DragSelectionClampedToOriginPane(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "f3", Folder: "/tmp",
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
	hb := newHeadlessBackend(100, 20)
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) == 2 }, "both panes attached")

	var s1 *mock.Stream
	for _, s := range core.Streams() {
		if s.TerminalSnapshot().Address == "t1" {
			s1 = s
		}
	}
	const wantText = "LEFTPANE_START_1234567890_END"
	s1.PushData([]byte(wantText))
	waitCond(t, 2*time.Second, func() bool { return strings.Contains(screenText(t, app), "LEFTPANE_START") }, "left text visible")

	hb.out.Reset()
	// Start drag at (1, 4) inside left pane card (3-row tab bar + 1-row card top border, 1-col card left border)
	// and drag into right pane (x=55).
	hb.send(uv.MouseClickEvent{X: 1, Y: 4, Button: uv.MouseLeft})
	hb.send(uv.MouseMotionEvent{X: 55, Y: 4, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 55, Y: 4, Button: uv.MouseLeft})

	waitCond(t, 2*time.Second, func() bool { return strings.Contains(hb.out.String(), "\x1b]52;c;") }, "OSC 52 emitted")
	raw := hb.out.String()
	idx := strings.Index(raw, "\x1b]52;c;")
	rest := raw[idx+len("\x1b]52;c;"):]
	end := strings.IndexAny(rest, "\x07\x1b")
	if end < 0 {
		t.Fatalf("unterminated OSC 52: %q", rest)
	}
	decoded, err := base64.StdEncoding.DecodeString(rest[:end])
	if err != nil {
		t.Fatalf("decode OSC 52 payload %q: %v", rest[:end], err)
	}
	if string(decoded) != wantText {
		t.Fatalf("F3: OSC 52 text = %q, want %q", string(decoded), wantText)
	}
}

type loopSymmetryModal struct {
	testModal
	app *tui.App
	ok  chan bool
}

func (m *loopSymmetryModal) HandleKey(ev uv.KeyPressEvent) (handled, closeSelf bool) {
	if ev.Key().Code == 'p' {
		m.app.PushModal(&testModal{id: "nested"})
		m.ok <- m.app.PopModal("nested")
		return true, false
	}
	return false, false
}

func TestRound3PushModalPopModalSymmetry(t *testing.T) {
	core := mock.NewCoreClient()
	hb := newHeadlessBackend(80, 24)
	app, err := tui.New(tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	if err != nil {
		t.Fatal(err)
	}
	// Pre-Run symmetry.
	app.PushModal(&testModal{id: "pre"})
	if !app.PopModal("pre") {
		t.Fatal("pre-Run PushModal followed immediately by PopModal must return true")
	}

	// On-loop symmetry.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	defer func() {
		cancel()
		if runErr := <-done; runErr != nil {
			t.Errorf("App.Run: %v", runErr)
		}
	}()

	res := make(chan bool, 1)
	app.PushModal(&loopSymmetryModal{testModal: testModal{id: "outer"}, app: app, ok: res})
	time.Sleep(30 * time.Millisecond)
	hb.send(uv.KeyPressEvent{Code: 'p'})
	select {
	case ok := <-res:
		if !ok {
			t.Fatal("on-loop PushModal followed immediately by PopModal returned false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for on-loop PushModal/PopModal symmetry check")
	}
}

func TestRound3S2LocalSaveNotDelayedByPeerBackoff(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "t1b", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "peer/t2", State: "live", Cwd: "/tmp"})
	core.SeedTerminal(&ship.Terminal{Address: "peer/t2b", State: "live", Cwd: "/tmp"})
	core.SeedMachine(&ship.Machine{Name: "peer", ID: "m-peer", State: "connected"})
	twoPaneDoc := func(space, a, b string) ship.LayoutDoc {
		return ship.LayoutDoc{
			Spaces: []ship.Space{{
				ID: "s1", Name: space, Folder: "/tmp",
				Tabs: []ship.Tab{{
					ID: "tab1", Name: "1",
					Root: &ship.Node{
						ID: "tab1", Type: ship.NodeRow,
						Children: []*ship.Node{
							{ID: "b1", Type: ship.NodeBlock, Size: ship.WeightSize(0.3), Content: &ship.NodeContent{Terminal: a}},
							{ID: "b2", Type: ship.NodeBlock, Size: ship.WeightSize(0.7), Content: &ship.NodeContent{Terminal: b}},
						},
					},
				}},
			}},
		}
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", twoPaneDoc("s2", "t1", "t1b"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "peer", twoPaneDoc("p", "t2", "t2b"), 0); err != nil {
		t.Fatal(err)
	}

	var hookMu sync.Mutex
	var peerFails atomic.Int32
	localSaved := make(chan time.Time, 4)
	core.DocSetFunc = func(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
		if machine == "peer" {
			peerFails.Add(1)
			return 0, errors.New("peer doc down")
		}
		hookMu.Lock()
		saved := core.DocSetFunc
		core.DocSetFunc = nil
		v, err := core.DocSet(ctx, name, machine, value, version)
		core.DocSetFunc = saved
		hookMu.Unlock()
		if err == nil {
			localSaved <- time.Now()
		}
		return v, err
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 4 }, "local and peer attached")

	// Dirty peer doc via equalize_panes and wait for >= 2 failed saves so peer backoff is >= 500ms.
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "peer/t2"}})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "equalize_panes"})
	waitCond(t, 3*time.Second, func() bool { return peerFails.Load() >= 2 }, "peer save backoff armed >= 500ms")

	// Now dirty local doc: its 50ms save must NOT wait for peer's >= 500ms backoff.
	start := time.Now()
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "t1"}})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "equalize_panes"})
	select {
	case at := <-localSaved:
		if elapsed := at.Sub(start); elapsed > 350*time.Millisecond {
			t.Fatalf("S2: local save delayed by peer backoff: %v", elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("S2: local save did not fire promptly")
	}
}

func TestRound3S4SingleFocusReportNoEscIInput(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("s4", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) == 1 }, "attached")
	s := core.Streams()[0]
	hb.send(uv.FocusEvent{})
	hb.send(uv.BlurEvent{})
	waitCond(t, 2*time.Second, func() bool { return len(s.Focused()) >= 2 }, "focus and blur sent via stream.Focus")
	for _, b := range s.SentInputs() {
		if bytes.Contains(b, []byte("\x1b[I")) || bytes.Contains(b, []byte("\x1b[O")) {
			t.Fatalf("S4: unexpected raw focus escape in SendInput: %q", b)
		}
	}
}

func TestRound3S7ReconnectClosesOldClient(t *testing.T) {
	oldCore := mock.NewCoreClient()
	newCore := mock.NewCoreClient()
	es := mock.NewEventStream(0, nil)
	oldCore.SubscribeFunc = func(context.Context) (ship.EventStream, error) {
		return es, nil
	}
	var oldClosed atomic.Int32
	oldCore.CloseFunc = func() error {
		oldClosed.Add(1)
		return nil
	}
	var reconnected atomic.Bool
	hb := newHeadlessBackend(80, 24)
	_ = startApp(t, tui.Options{
		Client: oldCore,
		Reconnect: func(context.Context) (ship.CoreClient, error) {
			reconnected.Store(true)
			return newCore, nil
		},
		Config:      ship.DefaultConfig(),
		Backend:     hb,
		NoAutoSpawn: true,
	})
	time.Sleep(40 * time.Millisecond)
	es.Fail(errors.New("disconnect"))
	waitCond(t, 2*time.Second, func() bool { return reconnected.Load() && oldClosed.Load() >= 1 }, "oldClient.Close called on reconnect")
}

func TestRound3S9NoLabelRewriteStormOnExternalLabelsEvent(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("s9", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	var setLabelsCount atomic.Int32
	core.SetLabelsFunc = func(_ context.Context, _ string, labels map[string]string) (ship.Terminal, error) {
		setLabelsCount.Add(1)
		return ship.Terminal{Address: "t1", State: "live", Labels: labels}, nil
	}
	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return setLabelsCount.Load() >= 1 }, "initial label sync sent")
	time.Sleep(40 * time.Millisecond)
	before := setLabelsCount.Load()

	// Deliver external labels events with differing values; must NOT cause a rewrite storm.
	for i := range 10 {
		core.BroadcastEvent(&ship.Event{
			Method:   "event",
			Type:     "labels",
			Terminal: "t1",
			Data:     json.RawMessage(fmt.Sprintf(`{"labels":{"herdr.space":"other-%d"}}`, i)),
		})
	}
	time.Sleep(80 * time.Millisecond)
	if after := setLabelsCount.Load(); after != before {
		t.Fatalf("S9: external labels events caused %d extra SetLabels calls (before=%d after=%d)", after-before, before, after)
	}
}
