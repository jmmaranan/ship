package mock

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func TestMockParityKillClosesStreamsAndFinishedGuards(t *testing.T) {
	ctx := context.Background()
	c := NewCoreClient()
	defer func() { _ = c.Close() }()

	term, err := c.RunTerminal(ctx, ship.RunRequest{Argv: []string{"sh"}})
	if err != nil {
		t.Fatalf("RunTerminal: %v", err)
	}
	sObs, err := c.Attach(ctx, ship.AttachRequest{Terminal: term.Address, Observe: true, ResizeNotifications: true, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach observe: %v", err)
	}
	if !sObs.SupportsResizeNotifications() {
		t.Fatalf("observer attach should support resize notifications")
	}
	sCtrl, err := c.Attach(ctx, ship.AttachRequest{Terminal: term.Address, Observe: false, ResizeNotifications: true, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach controller: %v", err)
	}
	if sCtrl.SupportsResizeNotifications() {
		t.Fatalf("non-observer attach must not report resize notifications")
	}

	if len(c.Streams()) != 2 {
		t.Fatalf("expected 2 active streams, got %d", len(c.Streams()))
	}

	if _, err = c.KillTerminal(ctx, term.Address); err != nil {
		t.Fatalf("KillTerminal: %v", err)
	}
	for name, s := range map[string]ship.Stream{"observer": sObs, "controller": sCtrl} {
		ev := <-s.Events()
		if ev.Kind != ship.FrameClose || ev.Reason != "killed" || ev.Signal == nil || *ev.Signal != 1 {
			t.Fatalf("%s close event = %+v, want FrameClose killed signal=1", name, ev)
		}
		<-s.Done()
		if s.Err() != nil {
			t.Fatalf("%s Err() = %v, want nil", name, s.Err())
		}
	}

	assertFinishedTerminalErrors(ctx, t, c, term.Address)
}

func assertFinishedTerminalErrors(ctx context.Context, t *testing.T, c *CoreClient, addr string) {
	t.Helper()
	if _, err := c.Attach(ctx, ship.AttachRequest{Terminal: addr, Cols: 80, Rows: 24}); !ship.IsErrorKind(err, ship.ErrFinished) {
		t.Fatalf("Attach finished = %v, want ErrFinished", err)
	}
	if _, err := c.Send(ctx, ship.SendRequest{Terminal: addr, Text: "hi"}); !ship.IsErrorKind(err, ship.ErrFinished) {
		t.Fatalf("Send finished = %v, want ErrFinished", err)
	}
	if _, err := c.SendKeys(ctx, addr, []string{"Enter"}); !ship.IsErrorKind(err, ship.ErrFinished) {
		t.Fatalf("SendKeys finished = %v, want ErrFinished", err)
	}
	if _, _, err := c.Interrupt(ctx, addr, nil); !ship.IsErrorKind(err, ship.ErrFinished) {
		t.Fatalf("Interrupt finished = %v, want ErrFinished", err)
	}
	if _, err := c.PutFile(ctx, addr, "a.txt", []byte("x")); !ship.IsErrorKind(err, ship.ErrFinished) {
		t.Fatalf("PutFile finished = %v, want ErrFinished", err)
	}
	if _, err := c.SetKeep(ctx, addr, true); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("SetKeep finished = %v, want ErrInvalid", err)
	}
}

func TestMockParityUnknownMachineAndDocNameValidation(t *testing.T) {
	ctx := context.Background()
	c := NewCoreClient()
	defer func() { _ = c.Close() }()

	if _, err := c.RunTerminal(ctx, ship.RunRequest{On: "missing"}); !ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		t.Fatalf("RunTerminal unknown machine = %v, want ErrMachineUnknown", err)
	}
	if _, err := c.GetTerminal(ctx, "missing/t1"); !ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		t.Fatalf("GetTerminal unknown machine = %v, want ErrMachineUnknown", err)
	}
	if _, err := c.DocGet(ctx, "layout", "missing"); !ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		t.Fatalf("DocGet unknown machine = %v, want ErrMachineUnknown", err)
	}
	if _, err := c.DocSet(ctx, "layout", "missing", map[string]int{"a": 1}, 0); !ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		t.Fatalf("DocSet unknown machine = %v, want ErrMachineUnknown", err)
	}
	if _, err := c.DocDelete(ctx, "layout", "missing", 0); !ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		t.Fatalf("DocDelete unknown machine = %v, want ErrMachineUnknown", err)
	}
	if _, err := c.ConnectMachine(ctx, "missing"); !ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		t.Fatalf("ConnectMachine unknown = %v, want ErrMachineUnknown", err)
	}
	if _, err := c.RenameMachine(ctx, "missing", "new"); !ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		t.Fatalf("RenameMachine unknown = %v, want ErrMachineUnknown", err)
	}
	if err := c.RemoveMachine(ctx, "missing"); !ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		t.Fatalf("RemoveMachine unknown = %v, want ErrMachineUnknown", err)
	}

	for _, good := range []string{"theme", "tabs", "todo"} {
		if _, err := c.DocGet(ctx, good, ""); err != nil {
			t.Fatalf("DocGet(%q) unexpectedly failed: %v", good, err)
		}
	}
	for _, bad := range []string{"", "a/b", "a b", "a\nb", "\t", "A", "t7", "t1b", "-bad", "abcdefghijklmnopqrstuvwxyz0123456"} {
		if _, err := c.DocGet(ctx, bad, ""); !ship.IsErrorKind(err, ship.ErrInvalid) {
			t.Fatalf("DocGet(%q) = %v, want ErrInvalid", bad, err)
		}
		if _, err := c.DocSet(ctx, bad, "", map[string]int{"a": 1}, 0); !ship.IsErrorKind(err, ship.ErrInvalid) {
			t.Fatalf("DocSet(%q) = %v, want ErrInvalid", bad, err)
		}
		if _, err := c.DocDelete(ctx, bad, "", 0); !ship.IsErrorKind(err, ship.ErrInvalid) {
			t.Fatalf("DocDelete(%q) = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestMockLifecycleEventsAndConcurrentOrdering(t *testing.T) {
	ctx := context.Background()
	c := NewCoreClient()
	defer func() { _ = c.Close() }()

	es1, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe 1: %v", err)
	}
	defer func() { _ = es1.Close() }()
	es2, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe 2: %v", err)
	}
	defer func() { _ = es2.Close() }()

	term, err := c.RunTerminal(ctx, ship.RunRequest{})
	if err != nil {
		t.Fatalf("RunTerminal: %v", err)
	}
	if _, err = c.SetKeep(ctx, term.Address, true); err != nil {
		t.Fatalf("SetKeep: %v", err)
	}
	if _, err = c.SetLabels(ctx, term.Address, map[string]string{"k": "v"}); err != nil {
		t.Fatalf("SetLabels: %v", err)
	}
	if _, err = c.KillTerminal(ctx, term.Address); err != nil {
		t.Fatalf("KillTerminal: %v", err)
	}
	if err = c.RemoveTerminal(ctx, term.Address); err != nil {
		t.Fatalf("RemoveTerminal: %v", err)
	}
	if _, err = c.DocSet(ctx, "layout", "", map[string]int{"x": 1}, 0); err != nil {
		t.Fatalf("DocSet: %v", err)
	}

	assertLifecycleSequence(t, es1, es2, []string{"created", "keep", "labels", "finished", "removed", "doc"})
	assertConcurrentBroadcastOrder(t, c, es1, es2, 20)
}

func assertLifecycleSequence(t *testing.T, es1, es2 ship.EventStream, wantTypes []string) {
	t.Helper()
	for i, want := range wantTypes {
		ev1 := <-es1.Events()
		ev2 := <-es2.Events()
		if ev1.Type != want || ev2.Type != want || ev1.Seq != ev2.Seq {
			t.Fatalf("event %d mismatch: ev1=%+v ev2=%+v want=%q", i, ev1, ev2, want)
		}
		assertLifecycleEventData(t, want, &ev1)
	}
}

func assertLifecycleEventData(t *testing.T, want string, ev *ship.Event) {
	t.Helper()
	switch want {
	case "doc":
		var doc struct {
			Name    string `json:"name"`
			Version uint64 `json:"version"`
		}
		if uerr := json.Unmarshal(ev.Data, &doc); uerr != nil || doc.Name != "layout" || doc.Version != 1 {
			t.Fatalf("doc event data = %s err=%v", string(ev.Data), uerr)
		}
	case "finished":
		var fin struct {
			Reason string `json:"reason"`
			Signal *int32 `json:"signal"`
		}
		if uerr := json.Unmarshal(ev.Data, &fin); uerr != nil || fin.Reason != "killed" || fin.Signal == nil || *fin.Signal != 1 {
			t.Fatalf("finished event data = %s err=%v", string(ev.Data), uerr)
		}
	case "labels":
		assertLabelsEventData(t, ev.Data)
	case "removed":
	default:
		if len(ev.Data) == 0 {
			t.Fatalf("expected non-empty Data payload on %q event, got %+v", want, ev)
		}
	}
}

func assertLabelsEventData(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var lbl map[string]json.RawMessage
	if uerr := json.Unmarshal(raw, &lbl); uerr != nil {
		t.Fatalf("labels event unmarshal = %v", uerr)
	}
	if _, hasRecord := lbl["record"]; hasRecord {
		t.Fatalf("labels event must omit record, got %s", string(raw))
	}
	if _, hasLabels := lbl["labels"]; !hasLabels {
		t.Fatalf("labels event missing labels field: %s", string(raw))
	}
}

func assertConcurrentBroadcastOrder(t *testing.T, c *CoreClient, es1, es2 ship.EventStream, n int) {
	t.Helper()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.BroadcastEvent(&ship.Event{Method: "event", Type: "ping"})
		}()
	}
	wg.Wait()

	var prev uint64
	for i := 0; i < n; i++ {
		e1 := <-es1.Events()
		e2 := <-es2.Events()
		if e1.Seq != e2.Seq || e1.Seq <= prev {
			t.Fatalf("out-of-order concurrent events: prev=%d e1=%d e2=%d", prev, e1.Seq, e2.Seq)
		}
		prev = e1.Seq
	}
}

func TestMockRemainingMethodsAndStreamOps(t *testing.T) {
	ctx := context.Background()
	c := NewCoreClient()
	errMsg := "bad template"
	c.SeedTerminal(&ship.Terminal{Address: "seed1", State: "live", Labels: map[string]string{"env": "dev"}})
	c.SeedMachine(&ship.Machine{Name: "m1", Target: "host", State: "connected"})
	c.SeedTemplates([]ship.Template{{Name: "shell", Error: &errMsg}})

	terms, machines, err := c.ListTerminals(ctx, false, map[string]string{"env": "dev"})
	if err != nil || len(terms) != 1 || len(machines) != 1 {
		t.Fatalf("ListTerminals = (%d, %d, %v)", len(terms), len(machines), err)
	}
	assertSeededQueries(ctx, t, c)
	assertLiveTerminalCalls(ctx, t, c, "seed1")
	verifyMockStreamOps(t, &terms[0])

	if err = c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err = c.Close(); err != nil {
		t.Fatalf("idempotent Close: %v", err)
	}
	if _, err = c.ListTemplates(ctx); !ship.IsErrorKind(err, ship.ErrUnavailable) {
		t.Fatalf("call after Close = %v, want ErrUnavailable", err)
	}
}

func assertSeededQueries(ctx context.Context, t *testing.T, c *CoreClient) {
	t.Helper()
	if tpls, err := c.ListTemplates(ctx); err != nil || len(tpls) != 1 {
		t.Fatalf("ListTemplates = (%v, %v)", tpls, err)
	}
	if ms, err := c.ListMachines(ctx); err != nil || len(ms) != 1 {
		t.Fatalf("ListMachines = (%v, %v)", ms, err)
	}
}

func assertLiveTerminalCalls(ctx context.Context, t *testing.T, c *CoreClient, addr string) {
	t.Helper()
	if _, err := c.ReadTerminal(ctx, addr, 10); err != nil {
		t.Fatalf("ReadTerminal: %v", err)
	}
	if res, serr := c.Send(ctx, ship.SendRequest{Terminal: addr, Text: "hi"}); serr != nil || res.Turn != 1 {
		t.Fatalf("Send = (%+v, %v)", res, serr)
	}
	if turn, kerr := c.SendKeys(ctx, addr, []string{"Enter"}); kerr != nil || turn != 2 {
		t.Fatalf("SendKeys = (%d, %v)", turn, kerr)
	}
	if outcome, key, ierr := c.Interrupt(ctx, addr, nil); ierr != nil || outcome != "sent" || key != "ctrl-c" {
		t.Fatalf("Interrupt = (%q, %q, %v)", outcome, key, ierr)
	}
}

func verifyMockStreamOps(t *testing.T, term *ship.Terminal) {
	t.Helper()
	fg := "#00ff00"
	s := NewStream(7, term, true, true)
	if s.ChannelID() != 7 || !s.SupportsAutomaticInput() {
		t.Fatalf("unexpected stream metadata")
	}
	_ = s.SendInput([]byte("in"))
	_ = s.SendAutomaticInput([]byte("auto"))
	_ = s.SendCredit(64)
	_ = s.Resize(100, 40)
	_ = s.Focus(true)
	_ = s.SendFacts(ship.Display{Fg: &fg})
	s.PushResize(90, 30)
	if len(s.SentInputs()) != 1 || len(s.SentAutoInputs()) != 1 || len(s.Credits()) != 1 || len(s.Resizes()) != 1 || len(s.Focused()) != 1 || len(s.Facts()) != 1 {
		t.Fatalf("stream recording counts mismatch")
	}
	ev := <-s.Events()
	if ev.Kind != ship.FrameResize || ev.Cols != 90 || ev.Rows != 30 {
		t.Fatalf("unexpected PushResize event: %+v", ev)
	}
	wantErr := errors.New("boom")
	s.Fail(wantErr)
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatalf("stream Done timed out after Fail")
	}
	if !errors.Is(s.Err(), wantErr) {
		t.Fatalf("s.Err() = %v, want %v", s.Err(), wantErr)
	}
}

func TestMockEventStreamFailAndContextCancel(t *testing.T) {
	es := NewEventStream(10, nil)
	if es.InitialSeq() != 10 || len(es.InitialTerminals()) != 0 {
		t.Fatalf("unexpected initial EventStream state")
	}
	wantErr := errors.New("drop")
	es.Fail(wantErr)
	<-es.Done()
	if !errors.Is(es.Err(), wantErr) {
		t.Fatalf("es.Err() = %v, want %v", es.Err(), wantErr)
	}

	c := NewCoreClient()
	defer func() { _ = c.Close() }()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ListTemplates(canceled); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("canceled ListTemplates = %v, want ErrCancelled", err)
	}
	if _, err := c.Subscribe(canceled); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("canceled Subscribe = %v, want ErrCancelled", err)
	}
	if _, _, err := c.ListTerminals(canceled, false, nil); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("canceled ListTerminals = %v, want ErrCancelled", err)
	}
	if _, err := c.GetTerminal(canceled, "t1"); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("canceled GetTerminal = %v, want ErrCancelled", err)
	}
	if _, err := c.RunTerminal(canceled, ship.RunRequest{}); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("canceled RunTerminal = %v, want ErrCancelled", err)
	}
	if _, err := c.Attach(canceled, ship.AttachRequest{}); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("canceled Attach = %v, want ErrCancelled", err)
	}
	if _, err := c.ListMachines(canceled); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("canceled ListMachines = %v, want ErrCancelled", err)
	}
}
