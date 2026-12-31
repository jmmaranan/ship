package termbrowser_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/termbrowser"
)

func shortTBDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "sh-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func sendTB(t *testing.T, sock string, payload any) map[string]any {
	t.Helper()
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(context.Background(), "unix", sock)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if _, wErr := conn.Write(b); wErr != nil {
		t.Fatal(wErr)
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(line, &out); err != nil {
		t.Fatalf("unmarshal reply %q: %v", string(line), err)
	}
	return out
}

func TestTermBrowserProtocolAllMethods(t *testing.T) {
	dir := shortTBDir(t)
	sock := filepath.Join(dir, "tb.sock")
	if len(termbrowser.SocketPath("long-session-name-1234567890", "", "")) > termbrowser.MaxUnixSocketBytes {
		t.Fatal("hashed tb socket path exceeds 96 bytes")
	}

	mc := &mock.Controller{
		ExecuteFunc: func(_ context.Context, req ship.ControlRequest) (any, error) {
			switch req.Op {
			case "tb.getCurrentPane":
				return map[string]any{"pane": map[string]any{"id": "t1", "tab": "tb1"}}, nil
			case "tb.listPanes":
				return map[string]any{"panes": []map[string]any{{"id": "t1", "tab": "tb1", "tty": nil, "command": "bash"}}}, nil
			case "tb.neighbor":
				return map[string]any{"pane": map[string]any{"id": "t2", "tab": "tb1"}}, nil
			default:
				return map[string]any{}, nil
			}
		},
	}
	srv, err := termbrowser.Listen(sock, mc)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = srv.Close() }()

	assertTBHelloAndErrors(t, sock)
	// All 7 host methods round-trip cleanly.
	for _, m := range []string{"getCurrentPane", "split", "listPanes", "neighbor", "sendText", "pasteKey", "focusPane"} {
		r := sendTB(t, sock, map[string]any{
			"id":     "id-" + m,
			"method": m,
			"params": map[string]any{"from": map[string]any{"id": "t1", "tab": "tb1"}},
			"caller": map[string]any{"pid": os.Getpid(), "cwd": "/tmp"},
		})
		if r["id"] != "id-"+m || r["error"] != nil {
			t.Fatalf("method %s failed: %#v", m, r)
		}
	}
	reqs := mc.Requests()
	if len(reqs) != 7 {
		t.Fatalf("got %d controller requests, want 7", len(reqs))
	}
	if anc, ok := reqs[0].Args["ancestor_pids"].([]int); !ok || len(anc) == 0 {
		t.Fatalf("expected ancestor_pids populated for caller pid: %#v", reqs[0].Args)
	}
}

func TestTermBrowserSocketIsolationDirPermsAndFastClose(t *testing.T) {
	// Custom --control-socket derives an isolated sibling tb socket.
	defTB := termbrowser.SocketPath("alpha", "", "")
	ovTB := termbrowser.SocketPathForControl("/tmp/custom-dir/ctl.sock", "alpha", "")
	if ovTB == defTB || ovTB != "/tmp/custom-dir/ctl.tb.sock" {
		t.Fatalf("SocketPathForControl=%q, want /tmp/custom-dir/ctl.tb.sock (def=%q)", ovTB, defTB)
	}
	// Canonical --socket <default-hc-dir>/alpha.sock matches --session alpha,
	// while custom socket /x/cust/zed.sock stays isolated even when HC_TERMINAL_SOCKET is set.
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	t.Setenv("HC_TERMINAL_SOCKET", "/x/cust/zed.sock")
	if a, b := termbrowser.SocketPath("alpha", "", ""), termbrowser.SocketPath("", "/run/user/1000/herdr-core/alpha.sock", ""); a != b {
		t.Fatalf("canonical tb socket mismatch: %q vs %q", a, b)
	}
	if a, b := termbrowser.SocketPath("zed", "", ""), termbrowser.SocketPath("", "/x/cust/zed.sock", ""); a == b {
		t.Fatalf("custom socket /x/cust/zed.sock collided with session zed: %q", a)
	}
	// Existing user dir (0755) is NOT chmodded; symlinked dir is refused.
	dir := shortTBDir(t)
	userDir := filepath.Join(dir, "u")
	if err := os.Mkdir(userDir, 0o755); err != nil { //nolint:gosec // G301: test intentionally creates 0755 user dir to verify Listen does not chmod it
		t.Fatal(err)
	}
	symDir := filepath.Join(dir, "sym")
	if err := os.Symlink(userDir, symDir); err != nil {
		t.Fatal(err)
	}
	mc := &mock.Controller{ExecuteFunc: func(context.Context, ship.ControlRequest) (any, error) { return map[string]any{}, nil }}
	if _, err := termbrowser.Listen(filepath.Join(symDir, "tb.sock"), mc); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("expected symlinked dir refused, got %v", err)
	}
	sock := filepath.Join(userDir, "tb.sock")
	srv, err := termbrowser.Listen(sock, mc)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(userDir); fi.Mode().Perm() != 0o755 {
		t.Fatalf("user dir chmodded to %o, want 0755", fi.Mode().Perm())
	}
	// Send 1 partial byte (no newline) and wait so the handler goroutine is definitely
	// accepted, tracked, and blocked in Read; Close must NOT wait for the 5s read deadline.
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(context.Background(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte("{"))
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	_ = srv.Close()
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Fatalf("Close blocked %v with idle open conn (want < 500ms)", elapsed)
	}
	// ProcessTTY is safe for invalid PIDs.
	if got := termbrowser.ProcessTTY(0); got != "" {
		t.Fatalf("ProcessTTY(0) = %q, want empty", got)
	}
}

func assertTBHelloAndErrors(t *testing.T, sock string) {
	t.Helper()
	h := sendTB(t, sock, map[string]any{"id": "1", "method": "hello", "params": map[string]any{"protocol": 1}})
	if h["id"] != "1" || h["error"] != nil {
		t.Fatalf("hello v1 failed: %#v", h)
	}
	res := h["result"].(map[string]any)
	if res["name"] != "ship" || len(res["methods"].([]any)) != 7 {
		t.Fatalf("unexpected hello result: %#v", res)
	}
	bad := sendTB(t, sock, map[string]any{"id": "2", "method": "hello", "params": map[string]any{"protocol": 2}})
	if bad["id"] != "2" || bad["error"] == nil {
		t.Fatalf("expected protocol:2 error: %#v", bad)
	}
	unk := sendTB(t, sock, map[string]any{"id": "3", "method": "bogus", "params": map[string]any{}})
	if unk["id"] != "3" || unk["error"] == nil {
		t.Fatalf("expected unknown method error: %#v", unk)
	}
}
