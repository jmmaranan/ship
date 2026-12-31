package control

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jmmaranan/ship"
)

const (
	maxLineBytes   = 1 << 20 // 1 MiB
	maxWorkers     = 64
	readDeadline   = 5 * time.Second
	writeDeadline  = 15 * time.Second
	nestedPingTime = 1500 * time.Millisecond
)

// ErrAlreadyServing indicates another live ship process holds the session lock.
var ErrAlreadyServing = errors.New("another ship instance is already serving this session")

type wireError struct {
	Kind    ship.ErrorKind `json:"kind"`
	Op      string         `json:"op,omitempty"`
	Message string         `json:"message"`
	Hint    string         `json:"hint,omitempty"`
}

type wireResponse struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error *wireError      `json:"error,omitempty"`
}

// Server serves a ship.Controller over a private per-session Unix domain socket.
type Server struct {
	path     string
	listener net.Listener
	lockFile *os.File
	ctrl     ship.Controller
	sem      chan struct{}
	connsMu  sync.Mutex
	conns    map[net.Conn]struct{}
	wg       sync.WaitGroup
	ctx      context.Context
	cancel   context.CancelFunc
	once     sync.Once
}

// Listen acquires the session lock, atomically binds a 0600 Unix socket, and starts serving ctrl.
func Listen(sockPath string, ctrl ship.Controller) (*Server, error) {
	if ctrl == nil {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opListen, Message: "controller must not be nil"}
	}
	clean := filepath.Clean(sockPath)
	dir := filepath.Dir(clean)
	if err := ensureSocketDir(dir, false); err != nil {
		return nil, err
	}
	lockFile, err := acquireLock(clean + ".lock")
	if err != nil {
		return nil, err
	}
	ln, err := bindAtomicUnix(clean)
	if err != nil {
		_ = lockFile.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		path:     clean,
		listener: ln,
		lockFile: lockFile,
		ctrl:     ctrl,
		sem:      make(chan struct{}, maxWorkers),
		conns:    make(map[net.Conn]struct{}),
		ctx:      ctx,
		cancel:   cancel,
	}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

func bindAtomicUnix(clean string) (net.Listener, error) {
	tmp := fmt.Sprintf("%s.tmp-%d", clean, os.Getpid())
	_ = os.Remove(tmp)
	ln, err := net.Listen("unix", tmp) //nolint:noctx // local Unix socket bind completes synchronously
	if err != nil {
		return nil, &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      opListen,
			Message: fmt.Sprintf("bind control socket %q: %v", tmp, err),
			Err:     err,
		}
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(tmp)
		return nil, &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      opListen,
			Message: fmt.Sprintf("chmod control socket %q: %v", tmp, err),
			Err:     err,
		}
	}
	if err := os.Rename(tmp, clean); err != nil {
		_ = ln.Close()
		_ = os.Remove(tmp)
		return nil, &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      opListen,
			Message: fmt.Sprintf("rename control socket %q -> %q: %v", tmp, clean, err),
			Err:     err,
		}
	}
	return ln, nil
}

// Path returns the bound Unix socket path.
func (s *Server) Path() string { return s.path }

// Close stops accepting new connections, closes active/idle connections immediately,
// waits for handlers, removes the socket, and unlocks.
func (s *Server) Close() error {
	var closeErr error
	s.once.Do(func() {
		s.cancel()
		if s.listener != nil {
			closeErr = s.listener.Close()
		}
		s.closeAllConns()
		s.wg.Wait()
		_ = os.Remove(s.path)
		if s.lockFile != nil {
			_ = s.lockFile.Close()
		}
	})
	return closeErr
}

func (s *Server) trackConn(conn net.Conn) bool {
	s.connsMu.Lock()
	defer s.connsMu.Unlock()
	if s.ctx.Err() != nil {
		return false
	}
	s.conns[conn] = struct{}{}
	return true
}

func (s *Server) untrackConn(conn net.Conn) {
	s.connsMu.Lock()
	delete(s.conns, conn)
	s.connsMu.Unlock()
}

func (s *Server) closeAllConns() {
	s.connsMu.Lock()
	list := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		list = append(list, c)
	}
	s.connsMu.Unlock()
	for _, c := range list {
		_ = c.Close()
	}
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		if !s.trackConn(conn) {
			_ = conn.Close()
			return
		}
		select {
		case s.sem <- struct{}{}:
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() { <-s.sem }()
				s.serveConn(conn)
			}()
		default:
			_ = writeJSONLine(conn, errorResponse(&ship.Error{
				Kind:    ship.ErrUnavailable,
				Op:      opServer,
				Message: "control server busy",
			}))
			s.untrackConn(conn)
			_ = conn.Close()
		}
	}
}

func (s *Server) serveConn(conn net.Conn) {
	defer func() {
		s.untrackConn(conn)
		_ = conn.Close()
	}()
	_ = conn.SetReadDeadline(time.Now().Add(readDeadline))
	line, err := readBoundedLine(conn, maxLineBytes)
	if err != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(writeDeadline))
		_ = writeJSONLine(conn, errorResponse(&ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opServer,
			Message: err.Error(),
		}))
		return
	}
	var req ship.ControlRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(writeDeadline))
		_ = writeJSONLine(conn, errorResponse(&ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opServer,
			Message: fmt.Sprintf("invalid JSON request: %v", err),
		}))
		return
	}
	val, execErr := s.ctrl.Execute(s.ctx, req)
	var resp wireResponse
	if execErr != nil {
		resp = errorResponse(execErr)
	} else {
		raw, mErr := json.Marshal(val)
		if mErr != nil {
			resp = errorResponse(&ship.Error{Kind: ship.ErrInternal, Op: opServer, Message: mErr.Error()})
		} else {
			resp = wireResponse{OK: true, Data: raw}
		}
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeDeadline))
	_ = writeJSONLine(conn, resp)
}

func readBoundedLine(r io.Reader, limit int64) ([]byte, error) {
	lr := io.LimitReader(r, limit+1)
	br := bufio.NewReader(lr)
	line, err := br.ReadBytes('\n')
	if int64(len(line)) > limit {
		return nil, errors.New("request line exceeds 1 MiB limit")
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(line) == 0 {
		return nil, errors.New("empty request")
	}
	return line, nil
}

func writeJSONLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

func errorResponse(err error) wireResponse {
	var se *ship.Error
	if errors.As(err, &se) {
		return wireResponse{
			OK: false,
			Error: &wireError{
				Kind:    se.Kind,
				Op:      se.Op,
				Message: se.Message,
				Hint:    se.Hint,
			},
		}
	}
	return wireResponse{
		OK: false,
		Error: &wireError{
			Kind:    ship.ErrInternal,
			Op:      opServer,
			Message: err.Error(),
		},
	}
}

// Client implements ship.Controller over a Unix domain control socket.
type Client struct {
	path string
}

// NewClient returns a Client targeting sockPath.
func NewClient(sockPath string) *Client {
	return &Client{path: filepath.Clean(sockPath)}
}

// Path returns the target socket path.
func (c *Client) Path() string { return c.path }

// Execute sends one ControlRequest over the Unix socket and reconstructs any typed *ship.Error.
func (c *Client) Execute(ctx context.Context, req ship.ControlRequest) (any, error) {
	d := net.Dialer{Timeout: readDeadline}
	conn, err := d.DialContext(ctx, "unix", c.path)
	if err != nil {
		return nil, &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      opClient,
			Message: fmt.Sprintf("connect to control socket %q: %v", c.path, err),
			Hint:    "is a ship TUI running for this session?",
			Err:     err,
		}
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(writeDeadline))
	}
	if wErr := writeJSONLine(conn, req); wErr != nil {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opClient, Message: wErr.Error(), Err: wErr}
	}
	line, err := readBoundedLine(conn, maxLineBytes)
	if err != nil {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opClient, Message: err.Error(), Err: err}
	}
	var resp wireResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, &ship.Error{Kind: ship.ErrInternal, Op: opClient, Message: fmt.Sprintf("invalid response JSON: %v", err), Err: err}
	}
	if !resp.OK {
		if resp.Error == nil {
			return nil, &ship.Error{Kind: ship.ErrInternal, Op: opClient, Message: "unknown control error"}
		}
		return nil, &ship.Error{
			Kind:    resp.Error.Kind,
			Op:      resp.Error.Op,
			Message: resp.Error.Message,
			Hint:    resp.Error.Hint,
		}
	}
	if len(resp.Data) == 0 {
		return nil, nil
	}
	var out any
	if err := json.Unmarshal(resp.Data, &out); err != nil {
		return nil, &ship.Error{Kind: ship.ErrInternal, Op: opClient, Message: err.Error(), Err: err}
	}
	return out, nil
}

// CheckNested returns an ErrConflict error when caller is already mounted inside a live
// ship TUI listening on sockPath. Returns nil if no live TUI is attached or caller is empty.
func CheckNested(ctx context.Context, sockPath, caller string) error {
	if caller == "" || sockPath == "" {
		return nil
	}
	pCtx, cancel := context.WithTimeout(ctx, nestedPingTime)
	defer cancel()
	res, err := NewClient(sockPath).Execute(pCtx, ship.ControlRequest{Op: "ping", Caller: caller})
	if err != nil {
		return nil
	}
	m, ok := res.(map[string]any)
	if !ok {
		return nil
	}
	if has, _ := m["has_terminal"].(bool); has {
		return &ship.Error{
			Kind:    ship.ErrConflict,
			Op:      "control.CheckNested",
			Message: fmt.Sprintf("refusing to nest ship TUI inside mounted pane %s", caller),
			Hint:    "use ship ls, ship split, ship tab, or launch a separate session with --session <other>",
		}
	}
	return nil
}
