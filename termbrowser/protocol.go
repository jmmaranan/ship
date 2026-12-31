package termbrowser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jmmaranan/ship"
)

const (
	protocolVersion = 1
	maxLineBytes    = 1 << 20 // 1 MiB
	maxWorkers      = 64
	readDeadline    = 5 * time.Second
	requestTimeout  = 7 * time.Second // Safely inside terminal-browser's 8s client timeout
)

var supportedMethods = []string{
	"getCurrentPane",
	"split",
	"listPanes",
	"neighbor",
	"sendText",
	"pasteKey",
	"focusPane",
}

type callerInfo struct {
	PID int    `json:"pid"`
	Cwd string `json:"cwd"`
}

type request struct {
	ID     string         `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
	Caller *callerInfo    `json:"caller"`
}

type replyError struct {
	Message string `json:"message"`
}

type reply struct {
	ID     string      `json:"id"`
	Result any         `json:"result,omitempty"`
	Error  *replyError `json:"error,omitempty"`
}

// Server serves the terminal-browser v1 host protocol over a Unix domain socket.
type Server struct {
	path     string
	listener net.Listener
	ctrl     ship.Controller
	sem      chan struct{}
	connsMu  sync.Mutex
	conns    map[net.Conn]struct{}
	wg       sync.WaitGroup
	ctx      context.Context
	cancel   context.CancelFunc
	once     sync.Once
}

const opTBListen = "termbrowser.Listen"

// Listen atomically binds a 0600 Unix socket and serves terminal-browser host requests via ctrl.
func Listen(sockPath string, ctrl ship.Controller) (*Server, error) {
	if ctrl == nil {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opTBListen, Message: "controller must not be nil"}
	}
	clean := filepath.Clean(sockPath)
	if err := ensurePrivateDir(filepath.Dir(clean)); err != nil {
		return nil, err
	}
	ln, err := bindAtomicUnix(clean)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		path:     clean,
		listener: ln,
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
	ln, err := net.Listen("unix", tmp) //nolint:noctx // local Unix bind is synchronous
	if err != nil {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opTBListen, Message: err.Error(), Err: err}
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(tmp)
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opTBListen, Message: err.Error(), Err: err}
	}
	if err := os.Rename(tmp, clean); err != nil {
		_ = ln.Close()
		_ = os.Remove(tmp)
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opTBListen, Message: err.Error(), Err: err}
	}
	return ln, nil
}

// Path returns the bound Unix socket path.
func (s *Server) Path() string { return s.path }

// Close stops accepting connections, closes active/idle connections immediately,
// waits for handlers, and removes the socket file.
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
			_ = writeReply(conn, reply{Error: &replyError{Message: "host bridge busy"}})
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
		_ = conn.SetWriteDeadline(time.Now().Add(readDeadline))
		_ = writeReply(conn, reply{Error: &replyError{Message: err.Error()}})
		return
	}
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(readDeadline))
		_ = writeReply(conn, reply{Error: &replyError{Message: fmt.Sprintf("invalid JSON: %v", err)}})
		return
	}
	resp := s.dispatch(&req)
	_ = conn.SetWriteDeadline(time.Now().Add(readDeadline))
	_ = writeReply(conn, resp)
}

func (s *Server) dispatch(req *request) reply {
	if req.Method == "hello" {
		return handleHello(req)
	}
	if !isSupportedMethod(req.Method) {
		return reply{ID: req.ID, Error: &replyError{Message: fmt.Sprintf("unsupported method %q", req.Method)}}
	}
	args := make(map[string]any, len(req.Params)+3)
	maps.Copy(args, req.Params)
	populateCallerArgs(args, req.Caller)
	rCtx, cancel := context.WithTimeout(s.ctx, requestTimeout)
	defer cancel()
	res, err := s.ctrl.Execute(rCtx, ship.ControlRequest{
		Op:   "tb." + req.Method,
		Args: args,
	})
	if err != nil {
		return reply{ID: req.ID, Error: &replyError{Message: err.Error()}}
	}
	if res == nil {
		res = map[string]any{}
	}
	return reply{ID: req.ID, Result: res}
}

func populateCallerArgs(args map[string]any, caller *callerInfo) {
	if caller == nil {
		return
	}
	if caller.PID > 0 {
		args["caller_pid"] = caller.PID
		args["ancestor_pids"] = AncestorPIDs(caller.PID)
		if tty := ProcessTTY(caller.PID); tty != "" {
			args["caller_tty"] = tty
		}
	}
	if caller.Cwd != "" {
		args["caller_cwd"] = caller.Cwd
	}
}

func handleHello(req *request) reply {
	proto := float64(0)
	if v, ok := req.Params["protocol"].(float64); ok {
		proto = v
	}
	if int(proto) != protocolVersion {
		return reply{
			ID:    req.ID,
			Error: &replyError{Message: fmt.Sprintf("unsupported protocol version %v (want %d)", req.Params["protocol"], protocolVersion)},
		}
	}
	methods := make([]string, len(supportedMethods))
	copy(methods, supportedMethods)
	return reply{
		ID: req.ID,
		Result: map[string]any{
			"name":    "ship",
			"methods": methods,
		},
	}
}

func isSupportedMethod(method string) bool {
	for _, m := range supportedMethods {
		if m == method {
			return true
		}
	}
	return false
}

func readBoundedLine(r io.Reader, limit int64) ([]byte, error) {
	br := bufio.NewReader(io.LimitReader(r, limit+1))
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

func writeReply(w io.Writer, r reply) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}
