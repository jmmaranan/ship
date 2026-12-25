package hc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func TestBuildBridgeEnvStripsHCSocketAndCrossSession(t *testing.T) {
	t.Setenv("HC_SESSION", "default")
	t.Setenv("HC_SOCKET", "/run/user/1000/herdr-core/default.sock")
	t.Setenv("HC_TERMINAL_SOCKET", "/tmp/term.sock")
	t.Setenv("HC_TERMINAL_ID", "t9s")
	t.Setenv("HC_SCOPE", "scope-1")

	env := buildBridgeEnv("ship-v2-test-abc", nil)
	kv := make(map[string]string, len(env))
	for _, item := range env {
		k, v, ok := strings.Cut(item, "=")
		if ok {
			kv[k] = v
		}
	}
	if kv["HC_SESSION"] != "ship-v2-test-abc" {
		t.Fatalf("HC_SESSION = %q, want ship-v2-test-abc", kv["HC_SESSION"])
	}
	for _, stripped := range []string{"HC_SOCKET", "HC_TERMINAL_SOCKET", "HC_TERMINAL_ID", "HC_SCOPE"} {
		if _, exists := kv[stripped]; exists {
			t.Fatalf("expected %s to be stripped, got %q", stripped, kv[stripped])
		}
	}
}

func TestAttachDisconnectAfterReplyClosesDone(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{
			"channel":  15,
			"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
		fs.sendFrame(15, ship.FrameData, []byte("final-bytes"))
		fs.sendFrame(15, ship.FrameClose, []byte(`{"reason":"exited","exit_code":7}`))
		fs.close()
	}()

	s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	ev1 := <-s.Events()
	if ev1.Kind != ship.FrameData || string(ev1.Data) != "final-bytes" {
		t.Fatalf("ev1 = %+v, want FrameData final-bytes", ev1)
	}
	ev2 := <-s.Events()
	if ev2.Kind != ship.FrameClose || ev2.Reason != "exited" || ev2.ExitCode == nil || *ev2.ExitCode != 7 {
		t.Fatalf("ev2 = %+v, want FrameClose exited/7", ev2)
	}
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatalf("Stream.Done() hung after immediate disconnect")
	}
	if s.Err() != nil {
		t.Fatalf("Stream.Err() = %v, want nil after clean early FrameClose", s.Err())
	}
}

func TestCancelSendEmitsCancelRequest(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := client.Send(ctx, ship.SendRequest{Terminal: "t1", Text: "draft"})
		errCh <- err
	}()

	req := fs.readReq()
	if req.Method != "terminal.send" {
		t.Fatalf("got method %q, want terminal.send", req.Method)
	}
	cancel()
	if err := <-errCh; !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("Send err = %v, want ErrCancelled", err)
	}
	f := fs.readFrame()
	if f.Channel != 0 || f.Kind != ship.FrameData {
		t.Fatalf("expected channel 0 FrameData cancel notification, got ch=%d kind=%d", f.Channel, f.Kind)
	}
	var note struct {
		Method string `json:"method"`
		Params struct {
			ID uint64 `json:"id"`
		} `json:"params"`
	}
	if err := json.Unmarshal(f.Payload, &note); err != nil {
		t.Fatalf("unmarshal cancel notification: %v", err)
	}
	if note.Method != "$/cancelRequest" || note.Params.ID != req.ID {
		t.Fatalf("unexpected cancel notification: %+v (want id %d)", note, req.ID)
	}
}

func TestNewClientCancelAfterReturnDoesNotKillClient(t *testing.T) {
	for i := 0; i < 200; i++ {
		clientConn, serverConn := net.Pipe()
		go func() {
			defer func() { _ = serverConn.Close() }()
			br := bufio.NewReader(serverConn)
			if _, err := br.ReadString('\n'); err != nil {
				return
			}
			_, _ = serverConn.Write([]byte(defaultHelloOK + "\n"))
			f, err := ReadFrame(br)
			if err != nil {
				return
			}
			var req decodedReq
			_ = json.Unmarshal(f.Payload, &req)
			raw, _ := EncodeFrame(0, ship.FrameData, []byte(`{"jsonrpc":"2.0","id":`+strings.TrimSpace(string(mustJSON(req.ID)))+`,"result":{"templates":[]}}`))
			_, _ = serverConn.Write(raw)
		}()

		ctx, cancel := context.WithCancel(context.Background())
		c, err := NewClient(ctx, clientConn, clientConn, clientConn.Close)
		if err != nil {
			cancel()
			t.Fatalf("iter %d NewClient: %v", i, err)
		}
		cancel()
		if _, err = c.ListTemplates(context.Background()); err != nil {
			_ = c.Close()
			t.Fatalf("iter %d ListTemplates after handshake cancel(): %v", i, err)
		}
		_ = c.Close()
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestDocSetNoHTMLEscaping(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{"version": 1})
	}()
	// Using '<' would expand 6x under HTML escaping and exceed 1 MiB.
	raw := strings.Repeat("<", 300<<10)
	if _, err := client.DocSet(context.Background(), "layout", "", raw, 0); err != nil {
		t.Fatalf("DocSet with '<' chars failed: %v", err)
	}
}

func TestEarlyFrameOverflowFailsStream(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		// Overflow maxEarlyBytesPerChannel (512 KiB) before sending AttachResult.
		fs.sendFrame(21, ship.FrameData, bytes.Repeat([]byte("a"), maxEarlyBytesPerChannel+1))
		fs.sendJSON(req.ID, map[string]any{
			"channel":  21,
			"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
	}()
	s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	<-s.Done()
	if !ship.IsErrorKind(s.Err(), ship.ErrIO) {
		t.Fatalf("Stream.Err() = %v, want ErrIO on early overflow", s.Err())
	}
	f := fs.readFrame()
	if f.Channel != 21 || f.Kind != ship.FrameClose {
		t.Fatalf("expected FrameClose(21) on overflow, got ch=%d kind=%d", f.Channel, f.Kind)
	}
}

func TestChunkedPutFileSuccess(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	var transferID string
	var chunks int
	go func() {
		for {
			f, err := ReadFrame(fs.br)
			if err != nil {
				return
			}
			var req decodedReq
			_ = json.Unmarshal(f.Payload, &req)
			switch req.Method {
			case "terminal.put_begin":
				var p struct {
					Transfer string `json:"transfer"`
				}
				_ = json.Unmarshal(req.Params, &p)
				if !isValidTransferID(p.Transfer) {
					fs.sendRPCError(req.ID, -32602, "invalid transfer id", "invalid_params", "")
					return
				}
				transferID = p.Transfer
				fs.sendJSON(req.ID, map[string]any{"transfer": p.Transfer})
			case "terminal.put_chunk":
				chunks++
				fs.sendJSON(req.ID, map[string]any{"bytes": MaxPutChunkBytes})
			case "terminal.put_finish":
				fs.sendJSON(req.ID, map[string]any{"bytes": MaxPutChunkBytes + 5, "path": "/tmp/ok.bin"})
			}
		}
	}()

	data := bytes.Repeat([]byte("q"), MaxPutChunkBytes+5)
	gotPath, err := client.PutFile(context.Background(), "t1", "ok.bin", data)
	if err != nil {
		t.Fatalf("PutFile chunked success failed: %v", err)
	}
	if gotPath != "/tmp/ok.bin" || chunks != 2 || len(transferID) != 32 {
		t.Fatalf("unexpected chunked upload result: path=%q chunks=%d transfer=%q", gotPath, chunks, transferID)
	}
}
