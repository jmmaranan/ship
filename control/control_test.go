package control_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/control"
	"github.com/jmmaranan/ship/mock"
)

func shortSockDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "sh-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestSocketPathLengthOverrideAndCanonicalSession(t *testing.T) {
	if got := control.SocketPath("s", "", "/custom/ctl.sock"); got != "/custom/ctl.sock" {
		t.Fatalf("override path=%q, want /custom/ctl.sock", got)
	}
	p := control.SocketPath("very-long-session-name-exceeding-normal-limits-1234567890", "", "")
	if len(p) > control.MaxUnixSocketBytes {
		t.Fatalf("hashed socket path len=%d > %d: %q", len(p), control.MaxUnixSocketBytes, p)
	}
	// --session A, HC_SESSION=A, and --socket <default-hc-dir>/A.sock must resolve to the same socket path.
	xdg := "/run/user/1000"
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	s1, k1 := control.ResolveTarget("alpha", "", func(string) string { return "" })
	s2, k2 := control.ResolveTarget("", "", func(k string) string {
		if k == "HC_SESSION" {
			return "alpha"
		}
		return ""
	})
	hcSock := filepath.Join(xdg, "herdr-core", "alpha.sock")
	s3, k3 := control.ResolveTarget("", hcSock, func(string) string { return "" })
	p1 := control.SocketPath(s1, k1, "")
	p2 := control.SocketPath(s2, k2, "")
	p3 := control.SocketPath(s3, k3, "")
	if p1 != p2 || p1 != p3 {
		t.Fatalf("canonical session mismatch: --session=%q HC_SESSION=%q --socket=%q", p1, p2, p3)
	}
	// Custom non-standard dir socket must NOT collide with session "alpha", even when
	// HC_TERMINAL_SOCKET points into that custom directory.
	t.Setenv("HC_TERMINAL_SOCKET", "/x/cust/zed.sock")
	customPath := control.SocketPath("", "/tmp/other/alpha.sock", "")
	if customPath == p1 {
		t.Fatalf("custom socket dir collided with standard session: %q", customPath)
	}
	kOutside := control.NormalizeKey("", "/x/cust/zed.sock", func(string) string { return "" })
	kInside := control.NormalizeKey("", "/x/cust/zed.sock", func(k string) string {
		if k == "HC_TERMINAL_SOCKET" {
			return "/x/cust/zed.sock"
		}
		return ""
	})
	if kOutside != "socket:/x/cust/zed.sock" || kInside != kOutside {
		t.Fatalf("custom socket key diverged: outside=%q inside=%q", kOutside, kInside)
	}
}

func TestListenSecuritySymlinkLockAndDirPerms(t *testing.T) {
	dir := shortSockDir(t)
	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0o755); err != nil { //nolint:gosec // G301: test intentionally creates 0755 user dir to verify Listen does not chmod it
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	mc := &mock.Controller{ExecuteFunc: func(context.Context, ship.ControlRequest) (any, error) { return map[string]any{"ok": true}, nil }}

	// Symlinked socket directory MUST be refused.
	if _, err := control.Listen(filepath.Join(linkDir, "ctl.sock"), mc); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("symlinked dir err=%v, want ErrInvalid", err)
	}
	// /tmp MUST be refused and never chmodded.
	beforeTmp, err := os.Stat("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	if _, lErr := control.Listen("/tmp/ship-forbidden.sock", mc); !ship.IsErrorKind(lErr, ship.ErrInvalid) {
		t.Fatalf("/tmp err=%v, want ErrInvalid", lErr)
	}
	afterTmp, _ := os.Stat("/tmp")
	if beforeTmp.Mode() != afterTmp.Mode() {
		t.Fatalf("/tmp mode mutated: %v -> %v", beforeTmp.Mode(), afterTmp.Mode())
	}
	// Existing user-supplied directory (0755) MUST NOT be chmodded.
	userSock := filepath.Join(realDir, "ctl.sock")
	srv, err := control.Listen(userSock, mc)
	if err != nil {
		t.Fatalf("Listen user dir: %v", err)
	}
	_ = srv.Close()
	if fi, _ := os.Stat(realDir); fi.Mode().Perm() != 0o755 {
		t.Fatalf("user-supplied dir mode mutated to %o, want 0755", fi.Mode().Perm())
	}
	// Symlinked lock file MUST be refused via O_NOFOLLOW.
	lockTarget := filepath.Join(dir, "victim")
	_ = os.WriteFile(lockTarget, nil, 0o600)
	symSock := filepath.Join(dir, "symctl.sock")
	if err := os.Symlink(lockTarget, symSock+".lock"); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Listen(symSock, mc); err == nil {
		t.Fatal("expected symlinked lock file to be rejected via O_NOFOLLOW")
	}
}

func TestCloseWithIdleOpenConnFast(t *testing.T) {
	dir := shortSockDir(t)
	sock := filepath.Join(dir, "ctl.sock")
	mc := &mock.Controller{ExecuteFunc: func(context.Context, ship.ControlRequest) (any, error) { return map[string]any{"ok": true}, nil }}
	srv, err := control.Listen(sock, mc)
	if err != nil {
		t.Fatal(err)
	}
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(context.Background(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	// Send 1 partial byte (no newline) and wait so the handler goroutine is definitely
	// accepted, tracked, and blocked in Read; Close must NOT wait for the 5s read deadline.
	_, _ = conn.Write([]byte("{"))
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Fatalf("Close blocked %v with idle open connection (want < 500ms)", elapsed)
	}
}

func TestReadDeadlineClosesStalledClient(t *testing.T) {
	dir := shortSockDir(t)
	sock := filepath.Join(dir, "ctl.sock")
	mc := &mock.Controller{ExecuteFunc: func(context.Context, ship.ControlRequest) (any, error) { return map[string]any{"ok": true}, nil }}
	srv, err := control.Listen(sock, mc)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(context.Background(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(7 * time.Second))
	buf := make([]byte, 512)
	n, rErr := conn.Read(buf)
	if n == 0 && rErr != nil {
		t.Fatalf("stalled client closed without deadline error reply: %v", rErr)
	}
}

func TestListenLockContentionStaleReclaimAndTypedErrors(t *testing.T) {
	dir := shortSockDir(t)
	sock := filepath.Join(dir, "ctl.sock")
	mc := &mock.Controller{
		ExecuteFunc: func(_ context.Context, req ship.ControlRequest) (any, error) {
			if req.Op == "fail" {
				return nil, &ship.Error{Kind: ship.ErrNotFound, Op: "test", Message: "nope", Hint: "try again"}
			}
			return map[string]any{"op": req.Op, "caller": req.Caller}, nil
		},
	}
	srv, err := control.Listen(sock, mc)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	if fi, sErr := os.Stat(sock); sErr != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket perms=%v err=%v, want 0600", fi.Mode().Perm(), sErr)
	}

	// Second Listen on same path must fail with ErrConflict / ErrAlreadyServing.
	if _, lErr := control.Listen(sock, mc); !ship.IsErrorKind(lErr, ship.ErrConflict) {
		t.Fatalf("second Listen err=%v, want ErrConflict", lErr)
	}

	// Successful round-trip & typed *ship.Error round-trip.
	cli := control.NewClient(sock)
	res, err := cli.Execute(context.Background(), ship.ControlRequest{Op: "ping", Caller: "t7"})
	if err != nil {
		t.Fatalf("ping Execute: %v", err)
	}
	if m, ok := res.(map[string]any); !ok || m["caller"] != "t7" {
		t.Fatalf("unexpected ping reply: %#v", res)
	}
	_, err = cli.Execute(context.Background(), ship.ControlRequest{Op: "fail"})
	var se *ship.Error
	if !ship.IsErrorKind(err, ship.ErrNotFound) || !errors.As(err, &se) || se.Hint != "try again" {
		t.Fatalf("expected typed ErrNotFound with hint, got %#v", err)
	}

	// Close releases socket & lock; stale leftover socket file is reclaimed cleanly.
	if cErr := srv.Close(); cErr != nil {
		t.Fatalf("Close: %v", cErr)
	}
	if wErr := os.WriteFile(sock, []byte("stale"), 0o600); wErr != nil {
		t.Fatal(wErr)
	}
	srv2, err := control.Listen(sock, mc)
	if err != nil {
		t.Fatalf("stale reclaim Listen failed: %v", err)
	}
	_ = srv2.Close()
}

func TestOversizeLineAndCheckNested(t *testing.T) {
	dir := shortSockDir(t)
	sock := filepath.Join(dir, "ctl.sock")
	mc := &mock.Controller{
		ExecuteFunc: func(_ context.Context, req ship.ControlRequest) (any, error) {
			return map[string]any{"ok": true, "has_terminal": req.Caller == "t9m"}, nil
		},
	}
	srv, err := control.Listen(sock, mc)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()

	if nErr := control.CheckNested(context.Background(), sock, "t9m"); !ship.IsErrorKind(nErr, ship.ErrConflict) {
		t.Fatalf("CheckNested mounted err=%v, want ErrConflict", nErr)
	}
	if nErr := control.CheckNested(context.Background(), sock, "t_other"); nErr != nil {
		t.Fatalf("CheckNested unmounted err=%v, want nil", nErr)
	}
	if nErr := control.CheckNested(context.Background(), filepath.Join(dir, "missing.sock"), "t9m"); nErr != nil {
		t.Fatalf("CheckNested missing socket err=%v, want nil", nErr)
	}

	// Oversize >1 MiB line rejected cleanly.
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(context.Background(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	huge := bytes.Repeat([]byte("a"), (1<<20)+16)
	huge = append(huge, '\n')
	_, _ = conn.Write(huge)
	buf := make([]byte, 4096)
	n, _ := conn.Read(buf)
	var resp struct {
		OK    bool `json:"ok"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(buf[:n], &resp); err != nil || resp.OK || resp.Error == nil || !strings.Contains(resp.Error.Message, "1 MiB") {
		t.Fatalf("expected oversize error reply, got %q (err=%v)", string(buf[:n]), err)
	}
}
