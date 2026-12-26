package hc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

type fakeServer struct {
	t      *testing.T
	conn   net.Conn
	br     *bufio.Reader
	wmu    sync.Mutex
	closed chan struct{}
	once   sync.Once
}

func newFakePipe(t *testing.T, postHello []byte) (*Client, *fakeServer) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	fs := &fakeServer{
		t:      t,
		conn:   serverConn,
		br:     bufio.NewReader(serverConn),
		closed: make(chan struct{}),
	}
	t.Cleanup(fs.close)

	doneHello := make(chan struct{})
	go func() {
		defer close(doneHello)
		if _, err := fs.br.ReadString('\n'); err != nil {
			return
		}
		fs.writeRaw(append([]byte(defaultHelloOK+"\n"), postHello...))
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := NewClient(ctx, clientConn, clientConn, clientConn.Close)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	<-doneHello
	t.Cleanup(func() { _ = client.Close() })
	return client, fs
}

const defaultHelloOK = `{"jsonrpc":"2.0","id":0,"result":{"generation":1,"version":"0.1.23","core":{"id":"core-1","name":"test"},"framed":true,"features":["resize_notifications","automatic_input"],"methods":[]}}`

func (fs *fakeServer) close() {
	fs.once.Do(func() {
		close(fs.closed)
		_ = fs.conn.Close()
	})
}

func (fs *fakeServer) writeRaw(b []byte) {
	fs.wmu.Lock()
	defer fs.wmu.Unlock()
	_, _ = fs.conn.Write(b)
}

func (fs *fakeServer) sendFrame(ch uint32, kind uint8, payload []byte) {
	raw, err := EncodeFrame(ch, kind, payload)
	if err != nil {
		fs.t.Errorf("sendFrame EncodeFrame: %v", err)
		return
	}
	fs.writeRaw(raw)
}

func (fs *fakeServer) sendJSON(id uint64, result any) {
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	if err != nil {
		fs.t.Errorf("sendJSON marshal: %v", err)
		return
	}
	fs.sendFrame(0, ship.FrameData, b)
}

func (fs *fakeServer) sendRPCError(id uint64, code int, msg, kind, hint string) {
	errObj := map[string]any{"code": code, "message": msg}
	if kind != "" || hint != "" {
		errObj["data"] = map[string]any{"kind": kind, "hint": hint}
	}
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": errObj})
	if err != nil {
		fs.t.Errorf("sendRPCError marshal: %v", err)
		return
	}
	fs.sendFrame(0, ship.FrameData, b)
}

type decodedReq struct {
	ID     uint64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (fs *fakeServer) readFrame() Frame {
	fs.t.Helper()
	f, err := ReadFrame(fs.br)
	if err != nil {
		fs.t.Fatalf("fakeServer.readFrame: %v", err)
	}
	return f
}

func (fs *fakeServer) readReq() decodedReq {
	fs.t.Helper()
	f := fs.readFrame()
	if f.Channel != 0 || f.Kind != ship.FrameData {
		fs.t.Fatalf("expected channel 0 FrameData, got ch=%d kind=%d", f.Channel, f.Kind)
	}
	var req decodedReq
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		fs.t.Fatalf("unmarshal req: %v", err)
	}
	return req
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	dir := "/tmp/sh-hc-" + hex.EncodeToString(buf[:])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll %s: %v", dir, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestConnectMissingBinary(t *testing.T) {
	_, err := Connect(context.Background(), ConnectOptions{HCBinary: "nonexistent-hc-binary-ship-v2"})
	if !ship.IsErrorKind(err, ship.ErrHCMissing) {
		t.Fatalf("err = %v, want ErrHCMissing", err)
	}
}

func TestConnectUnixSocket(t *testing.T) {
	dir := shortTempDir(t)
	sock := filepath.Join(dir, "test.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		br := bufio.NewReader(conn)
		_, _ = br.ReadString('\n')
		_, _ = conn.Write([]byte(defaultHelloOK + "\n"))
		_, _ = io.Copy(io.Discard, br)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := Connect(ctx, ConnectOptions{Socket: sock})
	if err != nil {
		t.Fatalf("Connect(unix): %v", err)
	}
	defer func() { _ = c.Close() }()

	ver, core, feats := c.HelloInfo()
	if ver != "0.1.23" || core.ID != "core-1" || len(feats) != 2 {
		t.Fatalf("unexpected HelloInfo: %q %+v %v", ver, core, feats)
	}
}

func TestHelloEdgeCases(t *testing.T) {
	cases := []struct {
		name     string
		resp     string
		wantKind ship.ErrorKind
	}{
		{
			name:     "unsupported_generation",
			resp:     `{"jsonrpc":"2.0","id":0,"error":{"code":-32000,"message":"old","data":{"kind":"unsupported_generation","hint":"upgrade"}}}`,
			wantKind: ship.ErrUnsupportedGeneration,
		},
		{
			name:     "framed_false",
			resp:     `{"jsonrpc":"2.0","id":0,"result":{"generation":1,"version":"0.1.0","core":{"id":"c","name":"n"},"framed":false}}`,
			wantKind: ship.ErrNeedsFramed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clientConn, serverConn := net.Pipe()
			defer func() { _ = serverConn.Close() }()
			go func() {
				br := bufio.NewReader(serverConn)
				_, _ = br.ReadString('\n')
				_, _ = serverConn.Write([]byte(tc.resp + "\n"))
			}()
			_, err := NewClient(context.Background(), clientConn, clientConn, clientConn.Close)
			if !ship.IsErrorKind(err, tc.wantKind) {
				t.Fatalf("err = %v, want %s", err, tc.wantKind)
			}
		})
	}

	t.Run("context_cancel_during_hello", func(t *testing.T) {
		clientConn, serverConn := net.Pipe()
		defer func() { _ = serverConn.Close() }()
		go func() {
			br := bufio.NewReader(serverConn)
			_, _ = br.ReadString('\n')
			time.Sleep(200 * time.Millisecond)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		_, err := NewClient(ctx, clientConn, clientConn, clientConn.Close)
		if !ship.IsErrorKind(err, ship.ErrCancelled) {
			t.Fatalf("err = %v, want ErrCancelled", err)
		}
	})
}

func TestCoalescedPostHelloAndEarlyFramesAndUnknownKind(t *testing.T) {
	// Coalesce a 5,000-byte unknown-kind frame right behind the hello newline to
	// verify the single bufio.Reader preserves post-hello bytes without corrupting
	// framing or racing RPC registration.
	fHelloCoalesced, _ := EncodeFrame(0, 7, bytes.Repeat([]byte("x"), 5000))
	client, fs := newFakePipe(t, fHelloCoalesced)
	go func() {
		req1 := fs.readReq()
		if req1.Method != "templates.list" {
			t.Errorf("got method %q, want templates.list", req1.Method)
		}
		fs.sendJSON(req1.ID, map[string]any{"templates": []any{}})
		req := fs.readReq()
		if req.Method != "terminal.attach" {
			t.Errorf("got method %q, want terminal.attach", req.Method)
		}
		fs.sendFrame(9, ship.FrameData, []byte("early-hello"))
		fs.sendFrame(9, 7, []byte("future-size-control"))
		fs.sendFrame(9, ship.FrameClose, []byte(`{"reason":"exited","exit_code":0}`))
		fs.sendJSON(req.ID, map[string]any{
			"channel":  9,
			"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
		})
	}()
	if _, err := client.ListTemplates(context.Background()); err != nil {
		t.Fatalf("coalesced post-hello ListTemplates failed: %v", err)
	}

	s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	ev1 := <-s.Events()
	if ev1.Kind != ship.FrameData || string(ev1.Data) != "early-hello" {
		t.Fatalf("ev1 = %+v, want FrameData early-hello", ev1)
	}
	ev2 := <-s.Events()
	if ev2.Kind != ship.FrameClose || ev2.Reason != "exited" || ev2.ExitCode == nil || *ev2.ExitCode != 0 {
		t.Fatalf("ev2 = %+v, want FrameClose exited/0", ev2)
	}
	_, open := <-s.Events()
	if open {
		t.Fatalf("expected Events() to be closed")
	}
	<-s.Done()
	if s.Err() != nil {
		t.Fatalf("clean close Err() = %v, want nil", s.Err())
	}
}

func TestCancelledAttachSendsOrphanedClose(t *testing.T) {
	client, fs := newFakePipe(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := client.Attach(ctx, ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
		errCh <- err
	}()

	req := fs.readReq()
	cancel()
	if err := <-errCh; !ship.IsErrorKind(err, ship.ErrCancelled) {
		t.Fatalf("Attach err = %v, want ErrCancelled", err)
	}

	// Late reply arrives allocating channel 12 -> client must send FrameClose(12)
	// (and $/cancelRequest on channel 0).
	fs.sendJSON(req.ID, map[string]any{
		"channel":  12,
		"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}},
	})

	var gotCancel, gotClose bool
	for i := 0; i < 2; i++ {
		f := fs.readFrame()
		switch {
		case f.Channel == 0 && f.Kind == ship.FrameData:
			var n struct {
				Method string `json:"method"`
				Params struct {
					ID uint64 `json:"id"`
				} `json:"params"`
			}
			if err := json.Unmarshal(f.Payload, &n); err == nil && n.Method == "$/cancelRequest" && n.Params.ID == req.ID {
				gotCancel = true
			}
		case f.Channel == 12 && f.Kind == ship.FrameClose && len(f.Payload) == 0:
			gotClose = true
		default:
			t.Fatalf("unexpected frame: ch=%d kind=%d len=%d", f.Channel, f.Kind, len(f.Payload))
		}
	}
	if !gotCancel {
		t.Fatalf("expected $/cancelRequest for id %d", req.ID)
	}
	if !gotClose {
		t.Fatalf("expected orphaned empty FrameClose(12)")
	}
}

func TestStreamCloseUnreadAndEventsBeforeDone(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{
			"channel":  4,
			"terminal": map[string]any{"address": "t1", "state": "live", "labels": map[string]string{"a": "b"}, "argv": []string{}},
		})
	}()

	s, err := client.Attach(context.Background(), ship.AttachRequest{Terminal: "t1", Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	// Mutating TerminalSnapshot must not affect subsequent snapshots.
	snap := s.TerminalSnapshot()
	snap.Labels["a"] = "mutated"
	if s.TerminalSnapshot().Labels["a"] != "b" {
		t.Fatalf("TerminalSnapshot was not defensively cloned")
	}

	// Overfill the Events() buffer without reading.
	for i := 0; i < streamEventBufSize+50; i++ {
		fs.sendFrame(4, ship.FrameData, []byte("x"))
	}
	// Resize(0, _) rejected.
	if err = s.Resize(0, 24); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("Resize(0,24) err = %v, want ErrInvalid", err)
	}

	// Close must return promptly even with full unread Events().
	closed := make(chan struct{})
	go func() {
		_ = s.Close()
		close(closed)
	}()
	// Drain the FrameClose frame sent by Close() so net.Pipe write does not block.
	if f := fs.readFrame(); f.Channel != 4 || f.Kind != ship.FrameClose {
		t.Fatalf("expected FrameClose(4), got ch=%d kind=%d", f.Channel, f.Kind)
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatalf("Stream.Close blocked on unread full Events() channel")
	}
	// After Close(), Done() is closed and writes fail with ErrUnavailable.
	<-s.Done()
	if err = s.SendInput([]byte("hi")); !ship.IsErrorKind(err, ship.ErrUnavailable) {
		t.Fatalf("SendInput after close = %v, want ErrUnavailable", err)
	}
}

func TestEventStreamBackpressureAndLargeMissedLine(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		req := fs.readReq()
		fs.sendJSON(req.ID, map[string]any{"channel": 5, "seq": 10, "terminals": []any{}})
	}()

	es, err := client.Subscribe(context.Background())
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	// Split a >256 KiB "missed" JSON-RPC 2.0 notification across 5 chunks with no newline until the last chunk.
	pad := strings.Repeat("a", 300<<10)
	fullLine := []byte(`{"jsonrpc":"2.0","method":"missed","params":{"seq":99,"type":"` + pad + `","terminals":[]}}` + "\n")
	chunkSize := 64 << 10
	var gotCredits uint32
	creditDone := make(chan struct{})
	go func() {
		defer close(creditDone)
		for int(gotCredits) < len(fullLine) {
			f := fs.readFrame()
			if f.Channel != 5 || f.Kind != ship.FrameCredit {
				t.Errorf("expected FrameCredit(5), got ch=%d kind=%d", f.Channel, f.Kind)
				return
			}
			n, decErr := DecodeCreditPayload(f.Payload)
			if decErr != nil {
				t.Errorf("DecodeCreditPayload: %v", decErr)
				return
			}
			gotCredits += n
		}
	}()

	for off := 0; off < len(fullLine); off += chunkSize {
		end := min(off+chunkSize, len(fullLine))
		fs.sendFrame(5, ship.FrameData, fullLine[off:end])
	}

	ev := <-es.Events()
	if ev.Method != "missed" || ev.Seq != 99 {
		t.Fatalf("got event %+v, want missed seq 99", ev)
	}

	select {
	case <-creditDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for exact credits: got %d want %d", gotCredits, len(fullLine))
	}
	if int(gotCredits) != len(fullLine) {
		t.Fatalf("total credits = %d, want %d", gotCredits, len(fullLine))
	}

	// Clean remote close must close Events() before Done() with nil Err().
	fs.sendFrame(5, ship.FrameClose, nil)
	if _, ok := <-es.Events(); ok {
		t.Fatalf("expected Events() closed")
	}
	<-es.Done()
	if es.Err() != nil {
		t.Fatalf("Err() = %v, want nil", es.Err())
	}
}

type fakeRPCState struct {
	docDeleteNull        bool
	docSetHasZeroVersion bool
	abortSeen            bool
}

func startFakeRPCServer(fs *fakeServer) (<-chan struct{}, *fakeRPCState) {
	state := &fakeRPCState{}
	doneSrv := make(chan struct{})
	go func() {
		defer close(doneSrv)
		for {
			f, err := ReadFrame(fs.br)
			if err != nil {
				return
			}
			var req decodedReq
			_ = json.Unmarshal(f.Payload, &req)
			serveFakeRPC(fs, &req, state)
		}
	}()
	return doneSrv, state
}

func serveFakeRPC(fs *fakeServer, req *decodedReq, state *fakeRPCState) {
	if serveFakeTerminalRPC(fs, req, state) {
		return
	}
	switch req.Method {
	case "templates.list":
		fs.sendJSON(req.ID, map[string]any{"templates": []any{}})
	case "machine.list":
		fs.sendJSON(req.ID, map[string]any{"machines": []any{}})
	case "machine.add", "machine.connect", "machine.rename":
		fs.sendJSON(req.ID, map[string]any{"name": "m1", "target": "host1", "id": "id-1"})
	case "machine.rm":
		fs.sendJSON(req.ID, map[string]any{})
	case "doc.get":
		fs.sendJSON(req.ID, map[string]any{"value": map[string]any{"k": 1}, "version": 2})
	case "doc.set":
		handleFakeDocSet(fs, req, state)
	}
}

func serveFakeTerminalRPC(fs *fakeServer, req *decodedReq, state *fakeRPCState) bool {
	switch req.Method {
	case "terminal.list":
		fs.sendJSON(req.ID, map[string]any{"terminals": []any{}, "machines": []any{}})
	case "terminal.get", "terminal.run", "terminal.kill", "terminal.keep", "terminal.label":
		fs.sendJSON(req.ID, map[string]any{"address": "t1", "state": "live", "labels": map[string]string{}, "argv": []string{}})
	case "terminal.read":
		fs.sendJSON(req.ID, map[string]any{"text": "ok", "complete": true, "how": "buffer"})
	case "terminal.send":
		fs.sendJSON(req.ID, map[string]any{"turn": 3})
	case "terminal.keys":
		fs.sendJSON(req.ID, map[string]any{"turn": 4})
	case "terminal.interrupt":
		fs.sendJSON(req.ID, map[string]any{"outcome": "sent", "key": "ctrl-c"})
	case "terminal.rm", "terminal.put_abort":
		if req.Method == "terminal.put_abort" {
			state.abortSeen = true
		}
		fs.sendJSON(req.ID, map[string]any{})
	case "terminal.put_begin":
		var p struct {
			Transfer string `json:"transfer"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if !isValidTransferID(p.Transfer) {
			fs.sendRPCError(req.ID, -32602, "invalid transfer id: "+p.Transfer, "invalid_params", "")
			return true
		}
		fs.sendJSON(req.ID, map[string]any{"transfer": p.Transfer})
	case "terminal.put":
		fs.sendJSON(req.ID, map[string]any{"bytes": 2, "path": "/tmp/a.txt"})
	case "terminal.put_chunk":
		fs.sendRPCError(req.ID, -32000, "disk full", "io", "")
	default:
		return false
	}
	return true
}

func handleFakeDocSet(fs *fakeServer, req *decodedReq, state *fakeRPCState) {
	var p struct {
		Value   json.RawMessage `json:"value"`
		Version *uint64         `json:"version"`
	}
	_ = json.Unmarshal(req.Params, &p)
	if bytes.Equal(bytes.TrimSpace(p.Value), []byte("null")) {
		state.docDeleteNull = true
	} else if p.Version != nil && *p.Version == 0 {
		state.docSetHasZeroVersion = true
	}
	fs.sendJSON(req.ID, map[string]any{"version": 3})
}

func TestAllCoreClientRPCsAndPutAbortAndDocValidation(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	ctx := context.Background()

	// DocSet local validation must not touch wire.
	if _, err := client.DocSet(ctx, "layout", "", nil, 0); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("DocSet nil err = %v, want ErrInvalid", err)
	}
	if _, err := client.DocSet(ctx, "layout", "", json.RawMessage("null"), 0); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("DocSet null err = %v, want ErrInvalid", err)
	}
	bigDoc := strings.Repeat("x", MaxDocBytes+1)
	if _, err := client.DocSet(ctx, "layout", "", bigDoc, 0); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("DocSet >1MiB err = %v, want ErrInvalid", err)
	}
	if _, err := client.PutFile(ctx, "", "a.txt", []byte("hi")); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("PutFile empty terminal err = %v, want ErrInvalid", err)
	}
	if _, err := client.PutFile(ctx, "t1", "a.txt", make([]byte, MaxPutBytes+1)); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("PutFile >8MiB err = %v, want ErrInvalid", err)
	}

	doneSrv, state := startFakeRPCServer(fs)

	_, _, err := client.ListTerminals(ctx, true, map[string]string{"a": "b"})
	mustNoErr(t, "ListTerminals", err)
	_, err = client.GetTerminal(ctx, "t1")
	mustNoErr(t, "GetTerminal", err)
	_, err = client.RunTerminal(ctx, ship.RunRequest{Argv: []string{"sh"}})
	mustNoErr(t, "RunTerminal", err)
	_, err = client.ReadTerminal(ctx, "t1", 50)
	mustNoErr(t, "ReadTerminal", err)
	_, err = client.Send(ctx, ship.SendRequest{Terminal: "t1", Text: "echo hi"})
	mustNoErr(t, "Send", err)
	_, err = client.SendKeys(ctx, "t1", nil)
	mustNoErr(t, "SendKeys", err)
	_, _, err = client.Interrupt(ctx, "t1", nil)
	mustNoErr(t, "Interrupt", err)
	_, err = client.KillTerminal(ctx, "t1")
	mustNoErr(t, "KillTerminal", err)
	mustNoErr(t, "RemoveTerminal", client.RemoveTerminal(ctx, "t1"))
	_, err = client.SetKeep(ctx, "t1", false)
	mustNoErr(t, "SetKeep", err)
	_, err = client.SetLabels(ctx, "t1", map[string]string{"k": ""})
	mustNoErr(t, "SetLabels", err)
	_, err = client.PutFile(ctx, "t1", "/dir/a.txt", []byte("hi"))
	mustNoErr(t, "PutFile small", err)
	// Chunked >1 MiB failure must trigger terminal.put_abort.
	big := bytes.Repeat([]byte("z"), MaxPutChunkBytes+10)
	if _, err = client.PutFile(ctx, "t1", "big.bin", big); !ship.IsErrorKind(err, ship.ErrIO) {
		t.Fatalf("PutFile chunk fail = %v, want ErrIO", err)
	}
	_, err = client.ListTemplates(ctx)
	mustNoErr(t, "ListTemplates", err)
	_, err = client.ListMachines(ctx)
	mustNoErr(t, "ListMachines", err)
	_, err = client.AddMachine(ctx, ship.MachineAddRequest{Name: "m1", Target: "host1"})
	mustNoErr(t, "AddMachine", err)
	_, err = client.ConnectMachine(ctx, "m1")
	mustNoErr(t, "ConnectMachine", err)
	_, err = client.RenameMachine(ctx, "m1", "m2")
	mustNoErr(t, "RenameMachine", err)
	mustNoErr(t, "RemoveMachine", client.RemoveMachine(ctx, "m1"))
	_, err = client.DocGet(ctx, "layout", "")
	mustNoErr(t, "DocGet", err)
	_, err = client.DocSet(ctx, "layout", "", map[string]any{"x": 1}, 0)
	mustNoErr(t, "DocSet", err)
	_, err = client.DocDelete(ctx, "layout", "", 2)
	mustNoErr(t, "DocDelete", err)

	_ = client.Close()
	<-doneSrv

	if !state.abortSeen {
		t.Fatalf("expected terminal.put_abort after chunk failure")
	}
	if !state.docSetHasZeroVersion {
		t.Fatalf("expected doc.set to serialize version: 0")
	}
	if !state.docDeleteNull {
		t.Fatalf("expected doc.delete to send JSON null")
	}
}

func isValidTransferID(s string) bool {
	if len(s) < 16 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func TestRPCErrorKindAndFallbackCodes(t *testing.T) {
	client, fs := newFakePipe(t, nil)
	go func() {
		r1 := fs.readReq()
		fs.sendRPCError(r1.ID, -32000, "conflict", "conflict", "reload")
		r2 := fs.readReq()
		fs.sendRPCError(r2.ID, -32602, "bad params", "", "")
		r3 := fs.readReq()
		fs.sendRPCError(r3.ID, -32601, "missing method", "", "")
		r4 := fs.readReq()
		fs.sendRPCError(r4.ID, -32000, "boom", "", "")
		r5 := fs.readReq()
		fs.sendRPCError(r5.ID, -32601, "unknown", "unknown_method", "")
		r6 := fs.readReq()
		fs.sendRPCError(r6.ID, -32700, "parse", "parse_error", "")
		r7 := fs.readReq()
		fs.sendRPCError(r7.ID, -32600, "invalid req", "invalid_request", "")
		r8 := fs.readReq()
		fs.sendRPCError(r8.ID, -32602, "invalid params", "invalid_params", "")
	}()

	err := client.Call(context.Background(), "m1", nil, nil)
	if !ship.IsErrorKind(err, ship.ErrConflict) {
		t.Fatalf("r1 err = %v, want ErrConflict", err)
	}
	var se *ship.Error
	if !errors.As(err, &se) || se.Hint != "reload" {
		t.Fatalf("expected hint 'reload', got %+v", se)
	}

	checks := []struct {
		method string
		want   ship.ErrorKind
	}{
		{"m2", ship.ErrInvalid},
		{"m3", ship.ErrNeedsUpdate},
		{"m4", ship.ErrInternal},
		{"m5", ship.ErrNeedsUpdate},
		{"m6", ship.ErrInvalid},
		{"m7", ship.ErrInvalid},
		{"m8", ship.ErrInvalid},
	}
	for _, tc := range checks {
		if err = client.Call(context.Background(), tc.method, nil, nil); !ship.IsErrorKind(err, tc.want) {
			t.Fatalf("%s err = %v, want %s", tc.method, err, tc.want)
		}
	}

	// Sanity check base64 usage isn't accidentally empty in chunk tests.
	if base64.StdEncoding.EncodeToString([]byte("ok")) == "" {
		t.Fatal("unreachable")
	}
}

func mustNoErr(t *testing.T, name string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s failed: %v", name, err)
	}
}
