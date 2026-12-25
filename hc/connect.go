package hc

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jmmaranan/ship"
)

const (
	maxStderrBytes   = 64 << 10
	bridgeWaitDelay  = 2 * time.Second
	bridgeGraceClose = 300 * time.Millisecond
)

// ConnectOptions configures how Connect reaches a herdr-core daemon.
type ConnectOptions struct {
	// Socket dials an explicit Unix domain socket path instead of spawning `hc connect`.
	Socket string
	// Session sets HC_SESSION when spawning `hc connect` (starting the session daemon if needed).
	Session string
	// HCBinary overrides the `hc` executable path or name (defaults to "hc").
	HCBinary string
	// ExtraEnv appends KEY=VALUE overrides when spawning `hc connect`.
	ExtraEnv []string
}

// ResolveBinary locates bin in PATH, falling back to standard user install locations
// when bin == "hc".
func ResolveBinary(bin string) (string, bool) {
	if bin == "" {
		bin = "hc"
	}
	if p, err := exec.LookPath(bin); err == nil {
		return p, true
	}
	if bin != "hc" {
		return "", false
	}
	var candidates []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "hc"))
	}
	candidates = append(candidates, "/opt/homebrew/bin/hc", "/usr/local/bin/hc")
	for _, cand := range candidates {
		if info, err := os.Stat(cand); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return cand, true
		}
	}
	return "", false
}

// Connect establishes a framed herdr-core Client over a direct Unix socket or via an
// `hc connect` bridge subprocess.
func Connect(ctx context.Context, opts ConnectOptions) (*Client, error) { //nolint:contextcheck // nil caller context defaults to background
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Socket != "" {
		return connectSocket(ctx, opts.Socket)
	}
	return connectSubprocess(ctx, &opts)
}

func connectSocket(ctx context.Context, socketPath string) (*Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		if ctx.Err() != nil {
			return nil, wrapContextErr("hc.Connect", ctx.Err())
		}
		return nil, wrapUnavailableErr("hc.Connect", "dial unix socket failed", err)
	}
	return NewClient(ctx, conn, conn, conn.Close)
}

func connectSubprocess(ctx context.Context, opts *ConnectOptions) (*Client, error) {
	bin, ok := ResolveBinary(opts.HCBinary)
	if !ok {
		return nil, &ship.Error{
			Kind:    ship.ErrHCMissing,
			Op:      "hc.Connect",
			Message: "hc executable not found",
			Hint:    "install herdr-core (hc) or add ~/.local/bin to PATH",
		}
	}
	args := []string{"connect"}
	if opts.Session != "" {
		args = append(args, "--session", opts.Session)
	}
	cmd := exec.Command(bin, args...) //nolint:gosec,noctx // G204/noctx: validated local hc binary; ctx bounds handshake only so bridge outlives dial
	cmd.Env = buildBridgeEnv(opts.Session, opts.ExtraEnv)
	cmd.WaitDelay = bridgeWaitDelay

	stderr := &cappedBuffer{max: maxStderrBytes}
	cmd.Stderr = stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, wrapIOErr("hc.Connect", "open hc stdin pipe", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, wrapIOErr("hc.Connect", "open hc stdout pipe", err)
	}
	if err = cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, wrapUnavailableErr("hc.Connect", "start hc connect subprocess", err)
	}

	closer := makeBridgeCloser(cmd, stdin, stdout)

	client, err := NewClient(ctx, stdout, stdin, closer)
	if err != nil {
		_ = closer()
		return nil, decorateConnectErr(err, stderr)
	}
	return client, nil
}

func makeBridgeCloser(cmd *exec.Cmd, stdin, stdout interface{ Close() error }) func() error {
	var closeOnce sync.Once
	return func() error {
		closeOnce.Do(func() {
			_ = stdin.Close()
			waitDone := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(waitDone)
			}()
			timer := time.NewTimer(bridgeGraceClose)
			defer timer.Stop()
			select {
			case <-waitDone:
				_ = stdout.Close()
			case <-timer.C:
				_ = stdout.Close()
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				<-waitDone
			}
		})
		return nil
	}
}

func decorateConnectErr(err error, stderr *cappedBuffer) error {
	detail := strings.TrimSpace(stderr.String())
	if detail == "" {
		return err
	}
	se := asShipError("hc.Connect", err)
	return &ship.Error{
		Kind:    se.Kind,
		Op:      se.Op,
		Code:    se.Code,
		Message: se.Message + ": " + detail,
		Hint:    se.Hint,
		Err:     se.Err,
	}
}

func buildBridgeEnv(targetSession string, extraEnv []string) []string {
	ambientSession := os.Getenv("HC_SESSION")
	crossSession := targetSession != "" && targetSession != ambientSession

	strip := make(map[string]bool)
	if targetSession != "" {
		strip["HC_SESSION"] = true
		strip["HC_SOCKET"] = true
	}
	if crossSession {
		strip["HC_TERMINAL_SOCKET"] = true
		strip["HC_TERMINAL_ID"] = true
		strip["HC_SCOPE"] = true
	}
	for _, kv := range extraEnv {
		if k, _, ok := strings.Cut(kv, "="); ok && k != "" {
			strip[k] = true
		}
	}

	base := os.Environ()
	out := make([]string, 0, len(base)+len(extraEnv)+1)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if strip[k] {
			continue
		}
		out = append(out, kv)
	}
	if targetSession != "" {
		out = append(out, "HC_SESSION="+targetSession)
	}
	out = append(out, extraEnv...)
	return out
}

type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.max - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
