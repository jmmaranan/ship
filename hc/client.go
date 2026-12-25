package hc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmmaranan/ship"
)

const (
	jsonRPCVersion           = "2.0"
	helloGeneration          = 1
	maxHelloLineBytes        = 1 << 20
	maxEarlyFramesPerChannel = 4096
	maxEarlyBytesPerChannel  = 512 << 10
	maxEarlyChannels         = 256
	readBufSize              = 64 << 10
	closeFlushTimeout        = 100 * time.Millisecond
)

type helloResult struct {
	Generation uint32        `json:"generation"`
	Version    string        `json:"version"`
	Core       ship.CoreInfo `json:"core"`
	Framed     bool          `json:"framed"`
	Features   []string      `json:"features"`
	Methods    []string      `json:"methods"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      uint64 `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	ID     *uint64         `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type pendingCall struct {
	method string
	ch     chan rpcResponse
}

type channelSink interface {
	deliver(frame *Frame) (needClose bool)
	fail(err *ship.Error, abortPump bool)
	start()
}

type earlyBuffer struct {
	frames []Frame
	bytes  int
}

// Client is a multiplexed framed herdr-core JSON-RPC 2.0 client implementing ship.CoreClient.
type Client struct {
	w      io.Writer
	closer func() error
	hello  helloResult

	writeMu     sync.Mutex
	writeQ      []writeItem
	writeWake   chan struct{}
	writeStop   chan struct{}
	writeDone   chan struct{}
	writeClosed bool
	writeErr    *ship.Error

	nextID         atomic.Uint64
	mu             sync.Mutex
	pending        map[uint64]pendingCall
	abandonedOpen  map[uint64]struct{}
	closed         bool
	closeErr       *ship.Error
	closeRequested atomic.Bool

	streamsMu     sync.Mutex
	streams       map[uint32]channelSink
	earlyFrames   map[uint32]*earlyBuffer
	earlyOverflow map[uint32]bool
	closedCh      map[uint32]struct{}
	openInFlight  int

	done        chan struct{}
	closeStopCh chan struct{}
	readDone    chan struct{}
	closeOnce   sync.Once
}

var _ ship.CoreClient = (*Client)(nil)

// NewClient performs the plain-to-framed JSON hello upgrade on (r, w) and starts
// the background frame demultiplexer. r is wrapped in a single 64 KiB *bufio.Reader
// reused across handshake and framed reads so coalesced post-hello bytes are preserved.
func NewClient(ctx context.Context, r io.Reader, w io.Writer, closer func() error) (*Client, error) { //nolint:contextcheck // nil caller context defaults to background
	if ctx == nil {
		ctx = context.Background()
	}
	if closer == nil {
		closer = func() error { return nil }
	}
	br := bufio.NewReaderSize(r, readBufSize)
	hello, err := performHello(ctx, br, w, closer)
	if err != nil {
		return nil, err
	}
	c := &Client{
		w:             w,
		closer:        closer,
		hello:         hello,
		writeWake:     make(chan struct{}, 1),
		writeStop:     make(chan struct{}),
		writeDone:     make(chan struct{}),
		pending:       make(map[uint64]pendingCall),
		abandonedOpen: make(map[uint64]struct{}),
		streams:       make(map[uint32]channelSink),
		earlyFrames:   make(map[uint32]*earlyBuffer),
		earlyOverflow: make(map[uint32]bool),
		closedCh:      make(map[uint32]struct{}),
		done:          make(chan struct{}),
		closeStopCh:   make(chan struct{}),
		readDone:      make(chan struct{}),
	}
	go c.writeLoop()
	go c.readLoop(br)
	return c, nil
}

func performHello(ctx context.Context, br *bufio.Reader, w io.Writer, closer func() error) (helloResult, error) {
	stop := context.AfterFunc(ctx, func() {
		_ = closer()
	})

	req := rpcRequest{
		JSONRPC: jsonRPCVersion,
		ID:      0,
		Method:  "hello",
		Params: map[string]any{
			"generation": helloGeneration,
			"framed":     true,
			"features":   []string{"resize_notifications", "automatic_input"},
		},
	}
	line, err := json.Marshal(req)
	if err != nil {
		stop()
		return helloResult{}, invalidErr("hello", "marshal hello request")
	}
	line = append(line, '\n')
	if _, err = w.Write(line); err != nil {
		_ = closer()
		if !stop() {
			return helloResult{}, wrapContextErr("hello", ctx.Err())
		}
		return helloResult{}, wrapUnavailableErr("hello", "write hello request failed", err)
	}
	respLine, err := readLineCapped(br, maxHelloLineBytes)
	if !stop() {
		_ = closer()
		return helloResult{}, wrapContextErr("hello", ctx.Err())
	}
	if err != nil {
		_ = closer()
		return helloResult{}, err
	}
	res, err := parseHelloResponse(respLine)
	if err != nil {
		_ = closer()
		return helloResult{}, err
	}
	return res, nil
}

func parseHelloResponse(respLine []byte) (helloResult, error) {
	var resp rpcResponse
	if err := json.Unmarshal(respLine, &resp); err != nil {
		return helloResult{}, wrapIOErr("hello", "decode hello response", err)
	}
	if resp.Error != nil {
		return helloResult{}, translateRPCError("hello", resp.Error)
	}
	var res helloResult
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		return helloResult{}, wrapIOErr("hello", "decode hello result", err)
	}
	if !res.Framed {
		return helloResult{}, &ship.Error{
			Kind:    ship.ErrNeedsFramed,
			Op:      "hello",
			Message: "herdr-core refused framed mode",
		}
	}
	return res, nil
}

func readLineCapped(br *bufio.Reader, limit int) ([]byte, error) {
	var buf bytes.Buffer
	for {
		frag, err := br.ReadSlice('\n')
		if buf.Len()+len(frag) > limit {
			return nil, wrapIOErr("hello", "hello response line exceeds 1 MiB", nil)
		}
		buf.Write(frag)
		if err == nil {
			return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			return nil, wrapUnavailableErr("hello", "connection closed during hello", err)
		}
		return nil, wrapIOErr("hello", "read hello response line", err)
	}
}

// HelloInfo returns the server version, permanent core identity, and negotiated features.
func (c *Client) HelloInfo() (version string, core ship.CoreInfo, features []string) {
	return c.hello.Version, c.hello.Core, slices.Clone(c.hello.Features)
}

func (c *Client) hasFeature(name string) bool {
	return slices.Contains(c.hello.Features, name)
}

// Call executes a JSON-RPC 2.0 request on channel 0 and unmarshals result into out.
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	_, err := c.call(ctx, method, params, out, false)
	return err
}

func (c *Client) beginOpen() {
	c.streamsMu.Lock()
	c.openInFlight++
	c.streamsMu.Unlock()
}

func (c *Client) finishOpen() {
	c.streamsMu.Lock()
	c.finishOpenLocked()
	c.streamsMu.Unlock()
}

func (c *Client) finishOpenLocked() {
	if c.openInFlight > 0 {
		c.openInFlight--
	}
	if c.openInFlight == 0 {
		clear(c.earlyFrames)
		clear(c.earlyOverflow)
	}
}

func (c *Client) callOpen(ctx context.Context, method string, params, out any) error {
	c.beginOpen()
	keepOpen, err := c.call(ctx, method, params, out, true)
	if err != nil && !keepOpen {
		c.finishOpen()
	}
	return err
}

func (c *Client) call(ctx context.Context, method string, params, out any, opensChannel bool) (keepOpen bool, err error) { //nolint:contextcheck // nil caller context defaults to background
	if ctx == nil {
		ctx = context.Background()
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, wrapContextErr(method, ctxErr)
	}
	id := c.nextID.Add(1)
	req := rpcRequest{JSONRPC: jsonRPCVersion, ID: id, Method: method, Params: params}
	payload, mErr := json.Marshal(req)
	if mErr != nil {
		return false, invalidErr(method, "marshal rpc request")
	}
	respCh := make(chan rpcResponse, 1)
	c.mu.Lock()
	if c.closed {
		closeErr := c.closeErr
		c.mu.Unlock()
		return false, closeErr
	}
	c.pending[id] = pendingCall{method: method, ch: respCh}
	c.mu.Unlock()

	onDropped := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	onAccepted := func() {
		keepOpen = c.handleCallCancel(id, respCh, opensChannel)
	}
	_, wErr := c.writeRPC(ctx, method, payload, onAccepted, onDropped)
	if wErr != nil {
		return keepOpen, wErr
	}

	select {
	case resp := <-respCh:
		return false, decodeRPCResult(method, &resp, out)
	case <-c.done:
		// Prefer a final buffered reply sent just before transport EOF.
		select {
		case resp := <-respCh:
			return false, decodeRPCResult(method, &resp, out)
		default:
			return false, c.closedErr(method)
		}
	case <-ctx.Done():
		return c.handleCallCancel(id, respCh, opensChannel), wrapContextErr(method, ctx.Err())
	}
}

func (c *Client) handleCallCancel(id uint64, respCh <-chan rpcResponse, opensChannel bool) bool {
	c.mu.Lock()
	_, stillPending := c.pending[id]
	keepOpen := false
	if stillPending {
		delete(c.pending, id)
		if opensChannel && !c.closed {
			c.abandonedOpen[id] = struct{}{}
			keepOpen = true
		}
	}
	isClosed := c.closed
	c.mu.Unlock()
	if !stillPending {
		resp := <-respCh
		if opensChannel && resp.Error == nil {
			c.closeAbandonedChannel(resp.Result)
		}
		return false
	}
	if !isClosed {
		c.sendCancelRequest(id)
	}
	return keepOpen
}

func decodeRPCResult(method string, resp *rpcResponse, out any) error {
	if resp.Error != nil {
		return translateRPCError(method, resp.Error)
	}
	if out == nil || len(resp.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(resp.Result, out); err != nil {
		return wrapIOErr(method, "decode rpc result", err)
	}
	return nil
}

// Close closes the underlying transport idempotently and fails all pending RPCs/streams.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.closeRequested.Store(true)
		close(c.closeStopCh)
		c.shutdown(wrapUnavailableErr("hc.Close", "client closed", nil), true)
		c.setWriteClosed(wrapUnavailableErr("hc.Close", "client closed", nil))
		timer := time.NewTimer(closeFlushTimeout)
		select {
		case <-c.writeDone:
		case <-timer.C:
		}
		timer.Stop()
		close(c.writeStop)
		err = c.closer()
		<-c.readDone
		<-c.writeDone
	})
	if err != nil {
		return asShipError("hc.Close", err)
	}
	return nil
}

func (c *Client) shutdown(err *ship.Error, abortStreams bool) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.closeErr = err
	pending := c.pending
	c.pending = make(map[uint64]pendingCall)
	c.abandonedOpen = make(map[uint64]struct{})
	close(c.done)
	c.mu.Unlock()

	for _, p := range pending {
		p.ch <- rpcResponse{Error: &rpcError{Code: -32000, Message: err.Message, Data: mustMarshalKind(err.Kind)}}
	}

	c.streamsMu.Lock()
	sinks := make([]channelSink, 0, len(c.streams))
	for ch, s := range c.streams {
		sinks = append(sinks, s)
		delete(c.streams, ch)
	}
	if c.openInFlight == 0 {
		clear(c.earlyFrames)
		clear(c.earlyOverflow)
	}
	c.streamsMu.Unlock()

	for _, s := range sinks {
		s.fail(err, abortStreams)
	}
}

func mustMarshalKind(k ship.ErrorKind) json.RawMessage {
	b, _ := json.Marshal(struct {
		Kind string `json:"kind"`
	}{Kind: string(k)})
	return b
}

func (c *Client) closedErr(op string) *ship.Error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closeErr != nil {
		return c.closeErr
	}
	return wrapUnavailableErr(op, "client closed", nil)
}

func (c *Client) readLoop(br *bufio.Reader) {
	defer close(c.readDone)
	for {
		frame, err := ReadFrame(br)
		if err != nil {
			c.shutdown(asShipError("hc.ReadFrame", err), c.closeRequested.Load())
			_ = c.closer()
			return
		}
		if frame.Channel == 0 {
			if frame.Kind == ship.FrameData {
				c.handleControl(frame.Payload)
			}
			continue
		}
		c.dispatchChannelFrame(&frame)
	}
}

func (c *Client) handleControl(payload []byte) {
	var resp rpcResponse
	if err := json.Unmarshal(payload, &resp); err != nil || resp.ID == nil {
		return
	}
	id := *resp.ID
	c.mu.Lock()
	p, ok := c.pending[id]
	if ok {
		delete(c.pending, id)
		c.mu.Unlock()
		p.ch <- resp
		return
	}
	_, abandoned := c.abandonedOpen[id]
	if abandoned {
		delete(c.abandonedOpen, id)
	}
	c.mu.Unlock()
	if abandoned {
		if resp.Error == nil {
			c.closeAbandonedChannel(resp.Result)
		}
		c.finishOpen()
	}
}

func (c *Client) closeAbandonedChannel(raw json.RawMessage) {
	var res struct {
		Channel *uint32 `json:"channel"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.Channel == nil || *res.Channel == 0 {
		return
	}
	ch := *res.Channel
	c.streamsMu.Lock()
	delete(c.earlyFrames, ch)
	delete(c.earlyOverflow, ch)
	c.closedCh[ch] = struct{}{}
	c.streamsMu.Unlock()
	_ = c.writeEmptyClose(ch)
}

func (c *Client) sendCancelRequest(id uint64) {
	payload, err := json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  struct {
			ID uint64 `json:"id"`
		} `json:"params"`
	}{
		JSONRPC: jsonRPCVersion,
		Method:  "$/cancelRequest",
		Params: struct {
			ID uint64 `json:"id"`
		}{ID: id},
	})
	if err != nil {
		return
	}
	_ = c.enqueueAsyncFrame(0, ship.FrameData, payload)
}

func (c *Client) dispatchChannelFrame(frame *Frame) {
	switch frame.Kind {
	case ship.FrameData, ship.FrameResize, ship.FrameClose:
	default:
		// Ignore unknown future frame kinds (e.g. 7 = SIZE_CONTROL).
		return
	}
	c.streamsMu.Lock()
	if sink, ok := c.streams[frame.Channel]; ok {
		c.streamsMu.Unlock()
		if sink.deliver(frame) {
			c.markClientClosed(frame.Channel)
			_ = c.writeEmptyClose(frame.Channel)
		}
		return
	}
	if _, wasClosed := c.closedCh[frame.Channel]; wasClosed {
		if frame.Kind == ship.FrameClose {
			delete(c.closedCh, frame.Channel)
		}
		c.streamsMu.Unlock()
		return
	}
	c.bufferEarlyFrameLocked(frame)
	c.streamsMu.Unlock()
}

func (c *Client) markClientClosed(ch uint32) {
	c.streamsMu.Lock()
	c.closedCh[ch] = struct{}{}
	c.streamsMu.Unlock()
}

func (c *Client) bufferEarlyFrameLocked(frame *Frame) {
	if c.openInFlight == 0 {
		return
	}
	if c.earlyOverflow[frame.Channel] {
		return
	}
	buf := c.earlyFrames[frame.Channel]
	if buf == nil {
		if len(c.earlyFrames) >= maxEarlyChannels {
			if len(c.earlyOverflow) < maxEarlyChannels {
				c.earlyOverflow[frame.Channel] = true
			}
			return
		}
		buf = &earlyBuffer{}
		c.earlyFrames[frame.Channel] = buf
	}
	if len(buf.frames) < maxEarlyFramesPerChannel && buf.bytes+len(frame.Payload) <= maxEarlyBytesPerChannel {
		buf.frames = append(buf.frames, *frame)
		buf.bytes += len(frame.Payload)
		return
	}
	delete(c.earlyFrames, frame.Channel)
	c.earlyOverflow[frame.Channel] = true
}

func (c *Client) registerStream(ch uint32, sink channelSink) {
	c.streamsMu.Lock()
	eb := c.earlyFrames[ch]
	overflow := c.earlyOverflow[ch]
	delete(c.earlyFrames, ch)
	delete(c.earlyOverflow, ch)

	clientClosed := false
	select {
	case <-c.done:
		clientClosed = true
	default:
	}

	var needClose bool
	if overflow {
		sink.fail(wrapIOErr("hc.registerStream", "early frame buffer overflow", nil), false)
		c.closedCh[ch] = struct{}{}
		needClose = true
	} else {
		needClose = replayEarlyFrames(sink, eb)
		c.finalizeStreamRegistrationLocked(ch, sink, clientClosed)
	}
	c.finishOpenLocked()
	sink.start()
	c.streamsMu.Unlock()
	if needClose {
		_ = c.writeEmptyClose(ch)
	}
}

func replayEarlyFrames(sink channelSink, eb *earlyBuffer) bool {
	if eb == nil {
		return false
	}
	for i := range eb.frames {
		if sink.deliver(&eb.frames[i]) {
			return true
		}
	}
	return false
}

func (c *Client) finalizeStreamRegistrationLocked(ch uint32, sink channelSink, clientClosed bool) {
	if clientClosed {
		sink.fail(c.closeErr, c.closeRequested.Load())
		return
	}
	c.streams[ch] = sink
}

func (c *Client) unregisterStream(ch uint32, awaitEcho bool) {
	c.streamsMu.Lock()
	delete(c.streams, ch)
	delete(c.earlyFrames, ch)
	delete(c.earlyOverflow, ch)
	if awaitEcho {
		c.closedCh[ch] = struct{}{}
	}
	c.streamsMu.Unlock()
}
