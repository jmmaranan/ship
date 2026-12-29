package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

type modalSpec struct {
	id   string
	app  *tui.App
	next tui.Modal
	mode string // "self-pop" or "replace"
	got  chan rune
}

// nonComparableModal intentionally stays a value struct with a slice field so
// any interface equality comparison (==) against it panics at runtime.
type nonComparableModal struct {
	tags []string
	spec *modalSpec
}

func (m nonComparableModal) ID() string                                           { return m.spec.id }
func (m nonComparableModal) Draw(uv.Screen, uv.Rectangle, *tui.HitMap) *uv.Cursor { return nil }
func (m nonComparableModal) HandleMouse(uv.MouseEvent) bool                       { return false }
func (m nonComparableModal) HandlePaste(uv.PasteEvent) bool                       { return false }
func (m nonComparableModal) HandleKey(ev uv.KeyPressEvent) (handled, closeSelf bool) {
	if m.spec.got != nil {
		m.spec.got <- ev.Key().Code
	}
	switch m.spec.mode {
	case "self-pop":
		m.spec.app.PopModal(m.spec.id)
		return true, true
	case "replace":
		m.spec.app.PushModal(m.spec.next)
		return true, true
	default:
		return true, false
	}
}

func TestRound4X1ModalSelfPopAndReplaceNonComparable(t *testing.T) {
	core := mock.NewCoreClient()
	hb := newHeadlessBackend(80, 24)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	time.Sleep(30 * time.Millisecond)

	// (a) HandleKey calls PopModal(ownID) and returns closeModal=true -> no panic.
	selfGot := make(chan rune, 2)
	app.PushModal(nonComparableModal{
		tags: []string{"uncomparable"},
		spec: &modalSpec{id: "self", app: app, mode: "self-pop", got: selfGot},
	})
	if app.PopModal("sync-barrier") {
		t.Fatal("unexpected sync-barrier modal")
	}
	hb.send(uv.KeyPressEvent{Code: 'x'})
	select {
	case ch := <-selfGot:
		if ch != 'x' {
			t.Fatalf("self-pop modal got %q, want 'x'", ch)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("self-pop modal never received key")
	}
	if app.PopModal("self") {
		t.Fatal("self-pop modal should already be removed")
	}

	// (b) HandleKey calls PushModal(next) and returns closeModal=true on non-comparable value structs.
	firstGot := make(chan rune, 2)
	nextGot := make(chan rune, 2)
	nextModal := nonComparableModal{
		tags: []string{"child"},
		spec: &modalSpec{id: "next", app: app, mode: "stay", got: nextGot},
	}
	app.PushModal(nonComparableModal{
		tags: []string{"parent"},
		spec: &modalSpec{id: "first", app: app, next: nextModal, mode: "replace", got: firstGot},
	})
	if app.PopModal("sync-barrier") {
		t.Fatal("unexpected sync-barrier modal")
	}
	hb.send(uv.KeyPressEvent{Code: '1'})
	select {
	case ch := <-firstGot:
		if ch != '1' {
			t.Fatalf("first modal got %q, want '1'", ch)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first modal never received key")
	}

	// Ensure handleKeyPress has completed its post-return popModalBySeq before asserting.
	if app.PopModal("first") {
		t.Fatal("X1: first modal should have been removed by seq")
	}

	// Next key must reach "next" (it was NOT accidentally popped by first returning closeModal=true).
	hb.send(uv.KeyPressEvent{Code: '2'})
	select {
	case ch := <-nextGot:
		if ch != '2' {
			t.Fatalf("next modal got %q, want '2'", ch)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("X1: next modal did not stay on top to receive second key")
	}
	if !app.PopModal("next") {
		t.Fatal("X1: next modal should still be present on stack")
	}
}

func seedX2Core(t *testing.T) *mock.CoreClient {
	t.Helper()
	c := mock.NewCoreClient()
	c.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := c.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("x2", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	return c
}

func installFailableHooks(c *mock.CoreClient, failOld *atomic.Bool, docGetFailed, attachFailed *atomic.Int32) {
	var mu sync.Mutex
	c.DocGetFunc = func(ctx context.Context, name, machine string) (ship.DocSnapshot, error) {
		if failOld.Load() {
			docGetFailed.Add(1)
			return ship.DocSnapshot{}, errors.New("old doc get down")
		}
		mu.Lock()
		saved := c.DocGetFunc
		c.DocGetFunc = nil
		snap, err := c.DocGet(ctx, name, machine)
		c.DocGetFunc = saved
		mu.Unlock()
		return snap, err
	}
	c.DocSetFunc = func(_ context.Context, _, _ string, _ any, _ uint64) (uint64, error) {
		return 0, errors.New("old doc set down")
	}
	c.AttachFunc = func(ctx context.Context, req ship.AttachRequest) (ship.Stream, error) {
		if failOld.Load() {
			attachFailed.Add(1)
			return nil, errors.New("old attach down")
		}
		mu.Lock()
		saved := c.AttachFunc
		c.AttachFunc = nil
		s, err := c.Attach(ctx, req)
		c.AttachFunc = saved
		mu.Unlock()
		return s, err
	}
}

func installSignalHooks(c *mock.CoreClient) (docGot, attached chan time.Time) {
	docGot = make(chan time.Time, 4)
	attached = make(chan time.Time, 4)
	var mu sync.Mutex
	c.DocGetFunc = func(ctx context.Context, name, machine string) (ship.DocSnapshot, error) {
		select {
		case docGot <- time.Now():
		default:
		}
		mu.Lock()
		saved := c.DocGetFunc
		c.DocGetFunc = nil
		snap, err := c.DocGet(ctx, name, machine)
		c.DocGetFunc = saved
		mu.Unlock()
		return snap, err
	}
	c.AttachFunc = func(ctx context.Context, req ship.AttachRequest) (ship.Stream, error) {
		select {
		case attached <- time.Now():
		default:
		}
		mu.Lock()
		saved := c.AttachFunc
		c.AttachFunc = nil
		s, err := c.Attach(ctx, req)
		c.AttachFunc = saved
		mu.Unlock()
		return s, err
	}
	return docGot, attached
}

func awaitFast(t *testing.T, ch <-chan time.Time, since time.Time, label string) {
	t.Helper()
	select {
	case at := <-ch:
		if elapsed := at.Sub(since); elapsed > 150*time.Millisecond {
			t.Fatalf("X2: post-reconnect %s delayed by stale backoff: %v", label, elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("X2: post-reconnect %s never fired", label)
	}
}

func TestRound4X2ReconnectClearsBackoffState(t *testing.T) {
	oldCore := seedX2Core(t)
	es := mock.NewEventStream(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	oldCore.SubscribeFunc = func(context.Context) (ship.EventStream, error) { return es, nil }

	var failOld atomic.Bool
	var docGetFailed, attachFailed atomic.Int32
	installFailableHooks(oldCore, &failOld, &docGetFailed, &attachFailed)

	newCore := seedX2Core(t)
	newDocGot, newAttached := installSignalHooks(newCore)

	reconnectedAt := make(chan time.Time, 1)
	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{
		Client: oldCore,
		Reconnect: func(context.Context) (ship.CoreClient, error) {
			reconnectedAt <- time.Now()
			return newCore, nil
		},
		Config:      ship.DefaultConfig(),
		Backend:     hb,
		NoAutoSpawn: true,
	})
	waitCond(t, 2*time.Second, func() bool { return len(oldCore.Streams()) == 1 }, "initial attach on oldCore")

	failOld.Store(true)
	oldCore.Streams()[0].Fail(errors.New("old stream drop"))
	es.PushEvent(&ship.Event{Method: "event", Type: "doc", Machine: "", Data: json.RawMessage(`{"name":"herdr-app","version":2}`)})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "new_space"})
	waitCond(t, 2*time.Second, func() bool {
		return docGetFailed.Load() >= 1 && attachFailed.Load() >= 1
	}, "oldCore backoff populated")

	es.Fail(errors.New("disconnect"))
	var recT time.Time
	select {
	case recT = <-reconnectedAt:
	case <-time.After(2 * time.Second):
		t.Fatal("reconnect did not happen")
	}
	awaitFast(t, newDocGot, recT, "DocGet")
	awaitFast(t, newAttached, recT, "Attach")
}
