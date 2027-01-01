package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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

func singlePaneDoc(space, addr string) ship.LayoutDoc { //nolint:unparam // keeps helper flexible for other tests
	return ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: space, Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: addr}}},
				},
			}},
		}},
	}
}

func TestPhase1SizeEventMultiViewerSync(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp", Cols: 80, Rows: 24})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("sz", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "stream attached")

	s := core.Streams()[0]
	before := len(s.Resizes())
	core.BroadcastEvent(&ship.Event{
		Method:   "event",
		Type:     "size",
		Terminal: "t1",
		Data:     json.RawMessage(`{"cols":55,"rows":18}`),
	})
	time.Sleep(80 * time.Millisecond)
	for _, r := range s.Resizes()[before:] {
		if r.Cols == 55 && r.Rows == 18 {
			t.Fatalf("syncRemoteSize echoed Resize(55, 18) back to stream (M1 feedback loop)")
		}
	}
}

func TestPhase1DisconnectExitAndReconnect(t *testing.T) {
	t.Run("exit without reconnect", func(t *testing.T) {
		core := mock.NewCoreClient()
		var es atomic.Pointer[mock.EventStream]
		core.SubscribeFunc = func(_ context.Context) (ship.EventStream, error) {
			s := mock.NewEventStream(1, nil)
			es.Store(s)
			return s, nil
		}
		hb := newHeadlessBackend(80, 24)
		app, err := tui.New(tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- app.Run(context.Background()) }()
		waitCond(t, 2*time.Second, func() bool { return es.Load() != nil }, "subscribed")
		wantErr := errors.New("core stopped")
		es.Load().Fail(wantErr)
		select {
		case got := <-done:
			if !errors.Is(got, wantErr) {
				t.Fatalf("App.Run err = %v, want %v", got, wantErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("App.Run did not exit on disconnect without Reconnect")
		}
	})

	t.Run("reconnect resumes", func(t *testing.T) {
		core1 := mock.NewCoreClient()
		var es1 atomic.Pointer[mock.EventStream]
		core1.SubscribeFunc = func(_ context.Context) (ship.EventStream, error) {
			s := mock.NewEventStream(1, nil)
			es1.Store(s)
			return s, nil
		}
		core2 := mock.NewCoreClient()
		core2.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
		if _, err := core2.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("reconnected", "t1"), 0); err != nil {
			t.Fatal(err)
		}
		var reconnected atomic.Bool
		hb := newHeadlessBackend(80, 24)
		app := startApp(t, tui.Options{
			Client: core1,
			Reconnect: func(_ context.Context) (ship.CoreClient, error) {
				reconnected.Store(true)
				return core2, nil
			},
			Config:      ship.DefaultConfig(),
			Backend:     hb,
			NoAutoSpawn: true,
		})
		waitCond(t, 2*time.Second, func() bool { return es1.Load() != nil }, "first subscribe")
		es1.Load().Fail(errors.New("drop"))
		waitCond(t, 2*time.Second, func() bool {
			return reconnected.Load() && strings.Contains(screenText(t, app), "reconnected")
		}, "reconnected and loaded doc from new client")
	})
}

func TestPhase1DocSetBackoffRetry(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("bk", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		return ship.Terminal{Address: "t2", State: "live", Cwd: req.Cwd}, nil
	}
	core.DocSetFunc = func(_ context.Context, _, _ string, _ any, _ uint64) (uint64, error) {
		if calls.Add(1) == 1 {
			return 0, errors.New("transient io error")
		}
		return 2, nil
	}
	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "split_right"}); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 2*time.Second, func() bool { return calls.Load() >= 2 }, "failed DocSet retried via backoff")
}

func TestPhase1SelfAttachErrRefusedAndMode2027(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("ref", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	var attachCalls atomic.Int32
	core.AttachFunc = func(_ context.Context, _ ship.AttachRequest) (ship.Stream, error) {
		attachCalls.Add(1)
		return nil, &ship.Error{Kind: ship.ErrRefused, Op: "terminal.attach", Message: "self attach"}
	}
	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "self-attach suppressed")
	}, "ErrRefused placeholder rendered")
	if got := attachCalls.Load(); got != 1 {
		t.Fatalf("Attach called %d times on ErrRefused, want 1", got)
	}
	out := hb.out.String()
	if !strings.Contains(out, "\x1b[?2027$p") || strings.Contains(out, "\x1b[?2027h") {
		t.Fatalf("expected startup Mode 2027 query without eager enable (out=%q)", out)
	}
}

func TestPhase1SeparateProbesAndResizeClearsPlacements(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("gfx2", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	hb := newHeadlessBackend(100, 30)
	_ = startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")
	waitCond(t, 2*time.Second, func() bool {
		out := hb.out.String()
		return strings.Contains(out, "i=16777214") && strings.Contains(out, "i=16777215")
	}, "startup Kitty probes emitted")

	// Confirm only direct probe first.
	hb.send(uv.KittyGraphicsEvent{Options: kitty.Options{ID: 16777214}, Payload: []byte("OK")})
	// Confirm shm probe separately.
	hb.send(uv.KittyGraphicsEvent{Options: kitty.Options{ID: 16777215}, Payload: []byte("OK")})

	// Terminal events are handled in order, so once the pane has seen this
	// resize both replies above have been applied.
	s := core.Streams()[0]
	resizesBefore := len(s.Resizes())
	hb.send(uv.WindowSizeEvent{Width: 104, Height: 30})
	waitCond(t, 2*time.Second, func() bool { return len(s.Resizes()) > resizesBefore }, "probe replies processed")

	// Send direct placement and verify re-emission after outer WindowSizeEvent.
	s.PushData([]byte("\x1b_Ga=T,f=24,s=2,v=2,i=7,c=2,r=2;AAAAAAAAAAAAAAAA\x1b\\"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "a=p,q=2")
	}, "direct placement emitted")
	beforeCount := strings.Count(hb.out.String(), "a=p,q=2")
	hb.send(uv.WindowSizeEvent{Width: 110, Height: 32})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Count(hb.out.String(), "a=p,q=2") > beforeCount
	}, "outer resize cleared prevPlacements and re-emitted placement")
}

func TestPhase1VTExpireTimersPreservesCollapseHold(t *testing.T) {
	now := time.Unix(1000, 0)
	p := vt.New(vt.Options{
		Cols: 80, Rows: 24,
		Now: func() time.Time { return now },
	})
	defer func() { _ = p.Close() }()

	var sb strings.Builder
	for i := range 15 {
		fmt.Fprintf(&sb, "dense row %d content\r\n", i)
	}
	_, _ = p.Write([]byte(sb.String()))
	p.FreezeForResize()
	p.ResizeWithFreeze(60, 24)
	// Collapsed redraw inside 1500ms window arms collapseHold.
	_, _ = p.Write([]byte("\x1b[2J\x1b[H\x1b[?2026h\x1b[?2026l\x1b[2J\x1b[Htiny"))
	if !p.IsCollapseHolding() {
		t.Fatal("expected collapseHold to be active")
	}
	// Open a Mode 2026 sync and advance 1050ms (< 1500ms postResizeWindow).
	_, _ = p.Write([]byte("\x1b[?2026h"))
	if !p.SyncActive() {
		t.Fatal("expected SyncActive() == true")
	}
	now = now.Add(1050 * time.Millisecond)
	p.ExpireTimers()
	if p.SyncActive() {
		t.Fatal("expected Mode 2026 sync to close after 1050ms")
	}
	if !p.IsCollapseHolding() || !p.IsFrozen() {
		t.Fatal("ExpireTimers broke 1500ms collapseHold prematurely at 1050ms")
	}
	// Advance past 1500ms -> ExpireTimers releases collapseHold cleanly.
	now = now.Add(500 * time.Millisecond)
	if !p.ExpireTimers() {
		t.Fatal("expected ExpireTimers to release expired collapseHold")
	}
	if p.IsFrozen() || p.IsCollapseHolding() {
		t.Fatal("expected viewport unfrozen after 1550ms")
	}
}
