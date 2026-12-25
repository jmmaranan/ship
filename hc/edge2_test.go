package hc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func TestWedgedSocketCloseAndCallTimeout(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		r1 := fs.readReq()
		fs.sendJSON(r1.ID, map[string]any{
			"channel":  31,
			"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
		r2 := fs.readReq()
		fs.sendJSON(r2.ID, map[string]any{"channel": 32, "seq": 1, "terminals": []any{}})
		// Stop reading completely to wedge net.Pipe writes inside writeLoop.
		<-fs.closed
	}()

	s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	es, err := client.Subscribe(context.Background())
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	// Wedge writeLoop with a large write that cannot complete while peer isn't reading.
	_ = s.SendInput([]byte("wedge"))

	start := time.Now()
	if err = s.Close(); err != nil {
		t.Fatalf("Stream.Close: %v", err)
	}
	if err = es.Close(); err != nil {
		t.Fatalf("EventStream.Close: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err = client.ListTemplates(ctx); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("Call on wedged socket err = %v, want ErrCancelled", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("wedged close/cancel took %v, want < 500ms", elapsed)
	}
}

func TestRefusedAttachesWithStrayFrameClose(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		for i := 0; i < 300; i++ {
			req := fs.readReq()
			// Emit stray FrameClose on unannounced channel before refusing attach.
			fs.sendFrame(uint32(1000+i), ship.FrameClose, nil)
			fs.sendRPCError(req.ID, -32000, "refused", "unreachable", "")
		}
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{
			"channel":  5000,
			"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
	}()

	for i := 0; i < 300; i++ {
		if _, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "remote/t1", Cols: 80, Rows: 24}); !ship.IsErrorKind(err, ship.ErrUnreachable) {
			t.Fatalf("refused attach %d err = %v, want ErrUnreachable", i, err)
		}
	}
	s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("healthy attach after 300 refused attaches failed: %v", err)
	}
	_ = s.Close()
}

func TestClientCloseAfterDisconnectUnblocksUnreadStream(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{
			"channel":  41,
			"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
		for i := 0; i < streamEventBufSize+50; i++ {
			fs.sendFrame(41, ship.FrameData, []byte("x"))
		}
		fs.close()
	}()

	s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	// Wait for remote disconnect while leaving Events() unread.
	select {
	case <-client.done:
	case <-time.After(2 * time.Second):
		t.Fatalf("client.done did not close after server drop")
	}
	if err = client.Close(); err != nil {
		t.Fatalf("Client.Close: %v", err)
	}
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatalf("Stream.Done() stayed open after Client.Close() post-disconnect")
	}
}

func TestMalformedFrameResizeFailsStream(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{
			"channel":  44,
			"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
		fs.sendFrame(44, ship.FrameResize, []byte{1, 2}) // invalid length != 4
	}()

	s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	<-s.Done()
	if !ship.IsErrorKind(s.Err(), ship.ErrIO) {
		t.Fatalf("Stream.Err() = %v, want ErrIO on malformed resize", s.Err())
	}
	f := fs.readFrame()
	if f.Channel != 44 || f.Kind != ship.FrameClose {
		t.Fatalf("expected FrameClose(44), got ch=%d kind=%d", f.Channel, f.Kind)
	}
}

func TestWrapContextErrNoDuplicateMessage(t *testing.T) {
	err := wrapContextErr("terminal.send", context.Canceled)
	got := err.Error()
	if got != "terminal.send: context canceled" {
		t.Fatalf("Error() = %q, want %q", got, "terminal.send: context canceled")
	}
}

func TestStreamFocusFactsAndAutoInput(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		r1 := fs.readReq()
		fs.sendJSON(r1.ID, map[string]any{
			"channel":         51,
			"automatic_input": true,
			"terminal":        map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
		r2 := fs.readReq()
		fs.sendJSON(r2.ID, map[string]any{
			"channel":         52,
			"automatic_input": false,
			"terminal":        map[string]any{"address": "t2", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
	}()

	s1, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach t1: %v", err)
	}
	s2, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t2", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach t2: %v", err)
	}

	fg := "#ffffff"
	if err = s1.Focus(true); err != nil {
		t.Fatalf("Focus(true): %v", err)
	}
	if err = s1.Focus(false); err != nil {
		t.Fatalf("Focus(false): %v", err)
	}
	if err = s1.SendFacts(ship.Display{Fg: &fg}); err != nil {
		t.Fatalf("SendFacts: %v", err)
	}
	if err = s1.SendAutomaticInput([]byte("esc-auto")); err != nil {
		t.Fatalf("s1.SendAutomaticInput: %v", err)
	}
	if err = s2.SendAutomaticInput([]byte("esc-fallback")); err != nil {
		t.Fatalf("s2.SendAutomaticInput: %v", err)
	}

	verifyFocusFactsAndAutoInputFrames(t, fs, fg)
}

func assertFrame(t *testing.T, f *Frame, ch uint32, kind uint8, payload string) {
	t.Helper()
	if f.Channel != ch || f.Kind != kind || string(f.Payload) != payload {
		t.Fatalf("got frame ch=%d kind=%d payload=%q, want ch=%d kind=%d payload=%q", f.Channel, f.Kind, string(f.Payload), ch, kind, payload)
	}
}

func verifyFocusFactsAndAutoInputFrames(t *testing.T, fs *fakeServer, fg string) {
	t.Helper()
	f1 := fs.readFrame()
	assertFrame(t, &f1, 51, ship.FrameFocus, string([]byte{1}))
	f2 := fs.readFrame()
	assertFrame(t, &f2, 51, ship.FrameFocus, string([]byte{0}))
	f3 := fs.readFrame()
	if f3.Channel != 51 || f3.Kind != ship.FrameFacts || !strings.Contains(string(f3.Payload), fg) {
		t.Fatalf("unexpected facts frame: %+v", f3)
	}
	var disp ship.Display
	if err := json.Unmarshal(f3.Payload, &disp); err != nil || disp.Fg == nil || *disp.Fg != fg {
		t.Fatalf("facts json decode failed: %+v %v", disp, err)
	}
	f4 := fs.readFrame()
	assertFrame(t, &f4, 51, ship.FrameAutomaticInput, "esc-auto")
	f5 := fs.readFrame()
	assertFrame(t, &f5, 52, ship.FrameData, "esc-fallback")
}

func TestEventStreamEnvelopeAndUnknownMethod(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{"channel": 60, "seq": 1, "terminals": []any{}})
	}()
	es, err := client.Subscribe(context.Background())
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = es.Close() }()

	unknown := `{"jsonrpc":"2.0","method":"future_note","params":{"x":1}}` + "\n"
	created := `{"jsonrpc":"2.0","method":"event","params":{"seq":2,"type":"created","terminal":"t1","data":{"address":"t1"}}}` + "\n"
	hb := `{"jsonrpc":"2.0","method":"heartbeat","params":{"seq":2}}` + "\n"
	fs.sendFrame(60, ship.FrameData, []byte(unknown+created+hb))

	ev1 := <-es.Events()
	if ev1.Method != "event" || ev1.Type != "created" || ev1.Terminal != "t1" || ev1.Seq != 2 || len(ev1.Data) == 0 {
		t.Fatalf("unexpected created event: %+v", ev1)
	}
	ev2 := <-es.Events()
	if ev2.Method != "heartbeat" || ev2.Seq != 2 {
		t.Fatalf("unexpected heartbeat event: %+v", ev2)
	}
	wantCredits := safeUint32(len(unknown) + len(created) + len(hb))
	var gotCredits uint32
	for gotCredits < wantCredits {
		f := fs.readFrame()
		if f.Channel != 60 || f.Kind != ship.FrameCredit {
			t.Fatalf("expected FrameCredit(60), got ch=%d kind=%d", f.Channel, f.Kind)
		}
		n, decErr := DecodeCreditPayload(f.Payload)
		if decErr != nil {
			t.Fatalf("DecodeCreditPayload: %v", decErr)
		}
		gotCredits += n
	}
	if gotCredits != wantCredits {
		t.Fatalf("credits = %d, want %d", gotCredits, wantCredits)
	}
}

func TestCloseFlushesQueuedSendInput(t *testing.T) {
	for i := 0; i < 50; i++ {
		client, fs := newFakePipe(t, nil)
		gotInput := make(chan string, 1)
		go func() {
			req := fs.readReq()
			fs.sendJSON(req.ID, map[string]any{
				"channel":  70,
				"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
			})
			f, err := ReadFrame(fs.br)
			if err == nil && f.Channel == 70 && f.Kind == ship.FrameData {
				gotInput <- string(f.Payload)
				return
			}
			gotInput <- ""
		}()
		s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
		if err != nil {
			t.Fatalf("iter %d Attach: %v", i, err)
		}
		if err = s.SendInput([]byte("hello\n")); err != nil {
			t.Fatalf("iter %d SendInput: %v", i, err)
		}
		_ = client.Close()
		if got := <-gotInput; got != "hello\n" {
			t.Fatalf("iter %d server received %q, want %q", i, got, "hello\n")
		}
	}
}

func TestWriteErrorWaitsForReadLoopDrain(t *testing.T) {
	for i := 0; i < 50; i++ {
		client, fs := newFakePipe(t, nil)
		go func() {
			req := fs.readReq()
			fs.sendJSON(req.ID, map[string]any{
				"channel":  80,
				"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
			})
			fs.sendFrame(80, ship.FrameData, []byte("last-output"))
			fs.sendFrame(80, ship.FrameClose, []byte(`{"reason":"exited","exit_code":9}`))
			fs.close()
		}()
		s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
		if err != nil {
			t.Fatalf("iter %d Attach: %v", i, err)
		}
		go func() {
			for j := 0; j < 20; j++ {
				_ = s.SendCredit(64)
			}
		}()
		var gotData bool
		var gotClose bool
		for ev := range s.Events() {
			if ev.Kind == ship.FrameData && string(ev.Data) == "last-output" {
				gotData = true
			}
			if ev.Kind == ship.FrameClose && ev.ExitCode != nil && *ev.ExitCode == 9 {
				gotClose = true
			}
		}
		<-s.Done()
		if !gotData || !gotClose {
			t.Fatalf("iter %d lost final frames: gotData=%v gotClose=%v err=%v", i, gotData, gotClose, s.Err())
		}
	}
}

func TestAttachRPCErrorCancelledDecrementsOpenInFlight(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendRPCError(req.ID, -32000, "remote cancel", "cancelled", "")
	}()
	if _, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24}); !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("Attach err = %v, want ErrCancelled", err)
	}
	client.streamsMu.Lock()
	inFlight := client.openInFlight
	client.streamsMu.Unlock()
	if inFlight != 0 {
		t.Fatalf("openInFlight = %d after remote cancelled error, want 0", inFlight)
	}
}

func TestEventStreamPartialAfterUnknownMethodNoDoubleCredit(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{"channel": 90, "seq": 1, "terminals": []any{}})
	}()
	es, err := client.Subscribe(context.Background())
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = es.Close() }()

	unknown := "\n" + `{"jsonrpc":"2.0","method":"future_note","params":{}}` + "\n"
	part1 := `{"jsonrpc":"2.0","method":"event","params":{"seq":2,`
	part2 := `"type":"created","terminal":"t1","data":{}}}` + "\n"
	wantTotal := safeUint32(len(unknown) + len(part1) + len(part2))

	fs.sendFrame(90, ship.FrameData, []byte(unknown+part1))
	fs.sendFrame(90, ship.FrameData, []byte(part2))

	ev := <-es.Events()
	if ev.Method != "event" || ev.Seq != 2 || ev.Terminal != "t1" {
		t.Fatalf("unexpected event: %+v", ev)
	}
	var gotCredits uint32
	for gotCredits < wantTotal {
		f := fs.readFrame()
		if f.Channel != 90 || f.Kind != ship.FrameCredit {
			t.Fatalf("expected FrameCredit(90), got ch=%d kind=%d", f.Channel, f.Kind)
		}
		n, decErr := DecodeCreditPayload(f.Payload)
		if decErr != nil {
			t.Fatalf("DecodeCreditPayload: %v", decErr)
		}
		gotCredits += n
	}
	if gotCredits != wantTotal {
		t.Fatalf("credits = %d, want exact %d (double-credit bug)", gotCredits, wantTotal)
	}
}
