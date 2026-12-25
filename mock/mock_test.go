package mock

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func TestMockCoreClientLifecycle(t *testing.T) {
	ctx := context.Background()
	c := NewCoreClient()
	defer func() { _ = c.Close() }()

	ver, core, feats := c.HelloInfo()
	if ver == "" || core.ID == "" || len(feats) == 0 {
		t.Fatalf("unexpected HelloInfo: %q %+v %v", ver, core, feats)
	}

	es, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = es.Close() }()

	term, err := c.RunTerminal(ctx, ship.RunRequest{
		Name:   "dev",
		Argv:   []string{"sh"},
		Labels: map[string]string{"role": "impl"},
	})
	if err != nil {
		t.Fatalf("RunTerminal: %v", err)
	}
	// Mutating returned Labels must not mutate client state.
	term.Labels["role"] = "tampered"
	got, err := c.GetTerminal(ctx, term.Address)
	if err != nil {
		t.Fatalf("GetTerminal: %v", err)
	}
	if got.Labels["role"] != "impl" {
		t.Fatalf("expected defensive clone, got role=%q", got.Labels["role"])
	}

	// SetLabels "" deletes key and RemoveTerminal enforces non-live guard.
	verifyLabelsAndRemoval(ctx, t, c, term.Address)

	// Drain lifecycle events emitted by RunTerminal, SetLabels, KillTerminal, RemoveTerminal.
	for _, wantType := range []string{"created", "labels", "finished", "removed"} {
		ev := <-es.Events()
		if ev.Type != wantType {
			t.Fatalf("lifecycle event = %+v, want type %q", ev, wantType)
		}
	}

	c.BroadcastEvent(&ship.Event{Method: "event", Type: "ping", Terminal: "t99"})
	ev := <-es.Events()
	if ev.Seq != 5 || ev.Terminal != "t99" {
		t.Fatalf("broadcast event = %+v, want seq=5 t99", ev)
	}
}

func verifyLabelsAndRemoval(ctx context.Context, t *testing.T, c *CoreClient, addr string) {
	t.Helper()
	got, err := c.SetLabels(ctx, addr, map[string]string{"role": "", "k": "v"})
	if err != nil {
		t.Fatalf("SetLabels: %v", err)
	}
	if _, exists := got.Labels["role"]; exists || got.Labels["k"] != "v" {
		t.Fatalf("unexpected labels after update: %+v", got.Labels)
	}
	if err = c.RemoveTerminal(ctx, addr); !ship.IsErrorKind(err, ship.ErrLive) {
		t.Fatalf("RemoveTerminal live err = %v, want ErrLive", err)
	}
	if _, err = c.KillTerminal(ctx, addr); err != nil {
		t.Fatalf("KillTerminal: %v", err)
	}
	if err = c.RemoveTerminal(ctx, addr); err != nil {
		t.Fatalf("RemoveTerminal finished: %v", err)
	}
}

func TestMockCoreClientHooks(t *testing.T) {
	c := NewCoreClient()
	defer func() { _ = c.Close() }()
	wantErr := errors.New("hook boom")
	c.GetTerminalFunc = func(context.Context, string) (ship.Terminal, error) {
		return ship.Terminal{}, wantErr
	}
	if _, err := c.GetTerminal(context.Background(), "t1"); !errors.Is(err, wantErr) {
		t.Fatalf("hook err = %v, want %v", err, wantErr)
	}
}

func TestMockCoreClientDocs(t *testing.T) {
	ctx := context.Background()
	c := NewCoreClient()
	defer func() { _ = c.Close() }()

	if _, err := c.DocSet(ctx, "layout", "", nil, 0); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("DocSet nil = %v, want ErrInvalid", err)
	}
	if _, err := c.DocSet(ctx, "layout", "", json.RawMessage("null"), 0); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("DocSet null = %v, want ErrInvalid", err)
	}
	if _, err := c.DocSet(ctx, "layout", "", make([]byte, MaxDocBytes+1), 0); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("DocSet >1MiB = %v, want ErrInvalid", err)
	}

	snap, err := c.DocGet(ctx, "layout", "")
	if err != nil || snap.Version != 0 {
		t.Fatalf("DocGet initial = (%+v, %v), want v0", snap, err)
	}
	v1, err := c.DocSet(ctx, "layout", "", map[string]int{"a": 1}, 0)
	if err != nil || v1 != 1 {
		t.Fatalf("DocSet v1 = (%d, %v), want (1, nil)", v1, err)
	}
	if _, err = c.DocSet(ctx, "layout", "", map[string]int{"a": 2}, 0); !ship.IsErrorKind(err, ship.ErrConflict) {
		t.Fatalf("DocSet stale = %v, want ErrConflict", err)
	}
	v2, err := c.DocDelete(ctx, "layout", "", v1)
	if err != nil || v2 != 2 {
		t.Fatalf("DocDelete = (%d, %v), want (2, nil)", v2, err)
	}
	snap, err = c.DocGet(ctx, "layout", "")
	if err != nil || snap.Version != 2 || string(snap.Value) != "null" {
		t.Fatalf("DocGet after delete = (%+v, %v), want v2 null", snap, err)
	}
}

func TestMockCoreClientDocNoHTMLEscaping(t *testing.T) {
	ctx := context.Background()
	c := NewCoreClient()
	defer func() { _ = c.Close() }()
	if _, err := c.DocSet(ctx, "html", "", "<tag>&</tag>", 0); err != nil {
		t.Fatalf("DocSet html chars failed: %v", err)
	}
	snap, err := c.DocGet(ctx, "html", "")
	if err != nil || string(snap.Value) != `"<tag>&</tag>"` {
		t.Fatalf("DocGet html = (%q, %v), want unescaped", string(snap.Value), err)
	}
}

func TestMockCoreClientMachinesAndUploads(t *testing.T) {
	ctx := context.Background()
	c := NewCoreClient()
	defer func() { _ = c.Close() }()

	m, err := c.AddMachine(ctx, ship.MachineAddRequest{Name: "box", Target: "ssh://box"})
	if err != nil || m.State != "" {
		t.Fatalf("AddMachine = (%+v, %v), want empty State", m, err)
	}
	if m, err = c.ConnectMachine(ctx, "box"); err != nil || m.State != "connected" {
		t.Fatalf("ConnectMachine = (%+v, %v), want connected", m, err)
	}
	if m, err = c.RenameMachine(ctx, "box", "box2"); err != nil || m.Name != "box2" || m.State != "" {
		t.Fatalf("RenameMachine = (%+v, %v)", m, err)
	}
	if err = c.RemoveMachine(ctx, "box2"); err != nil {
		t.Fatalf("RemoveMachine: %v", err)
	}

	term, _ := c.RunTerminal(ctx, ship.RunRequest{})
	if _, err = c.PutFile(ctx, term.Address, "huge", make([]byte, MaxPutBytes+1)); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("PutFile >8MiB = %v, want ErrInvalid", err)
	}
	payload := []byte("abc")
	if _, err = c.PutFile(ctx, term.Address, "/tmp/test.txt", payload); err != nil {
		t.Fatalf("PutFile: %v", err)
	}
	payload[0] = 'z'
	if string(c.Uploads()[0].Data) != "abc" {
		t.Fatalf("expected cloned upload payload, got %q", string(c.Uploads()[0].Data))
	}
}

func TestMockStreamAndEventStreamAndControllerContracts(t *testing.T) {
	term := ship.Terminal{Address: "t1", Labels: map[string]string{"k": "v"}}
	s := NewStream(1, &term, true, false)

	// Defensive snapshot.
	term.Labels["k"] = "tampered"
	if s.TerminalSnapshot().Labels["k"] != "v" {
		t.Fatalf("TerminalSnapshot mutated by caller")
	}

	// AutoInput falls back to SentInputs when automaticInput == false.
	if err := s.SendAutomaticInput([]byte("reply")); err != nil {
		t.Fatalf("SendAutomaticInput: %v", err)
	}
	if len(s.SentAutoInputs()) != 0 || string(s.SentInputs()[0]) != "reply" {
		t.Fatalf("expected fallback to SentInputs, got auto=%v in=%v", s.SentAutoInputs(), s.SentInputs())
	}
	if err := s.Resize(0, 10); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("Resize(0,10) = %v, want ErrInvalid", err)
	}

	// Full unread buffer must not block Close().
	for i := 0; i < defaultEventBufSize+20; i++ {
		s.PushData([]byte("x"))
	}
	done := make(chan struct{})
	go func() {
		_ = s.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("mock.Stream.Close blocked on unread full Events()")
	}
	<-s.Done()
	if err := s.SendCredit(10); !ship.IsErrorKind(err, ship.ErrUnavailable) {
		t.Fatalf("SendCredit after close = %v, want ErrUnavailable", err)
	}

	// EventStream Fail(nil) closes Events() cleanly before Done().
	es := NewEventStream(5, []ship.Terminal{term})
	es.PushEvent(&ship.Event{Method: "event", Seq: 6})
	es.Fail(nil)
	ev := <-es.Events()
	if ev.Seq != 6 {
		t.Fatalf("got seq %d, want 6", ev.Seq)
	}
	if _, ok := <-es.Events(); ok {
		t.Fatalf("expected Events() closed")
	}
	<-es.Done()
	if es.Err() != nil {
		t.Fatalf("Err() = %v, want nil", es.Err())
	}

	// Controller records cloned args.
	ctrl := &Controller{}
	args := map[string]any{"x": 1}
	_, _ = ctrl.Execute(context.Background(), ship.ControlRequest{Op: "action", Action: "split", Args: args})
	args["x"] = 99
	if ctrl.Requests()[0].Args["x"] != 1 {
		t.Fatalf("controller request args were not cloned")
	}
}
