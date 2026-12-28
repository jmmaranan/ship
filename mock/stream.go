// Package mock provides deterministic, race-safe in-memory doubles for the
// ship.CoreClient, ship.Stream, ship.EventStream, and ship.Controller contracts.
// It depends solely on the Go standard library and package ship.
package mock

import (
	"context"
	"slices"
	"sync"

	"github.com/jmmaranan/ship"
)

const defaultEventBufSize = 256

// ResizeRecord captures one Resize call made on a mock Stream.
type ResizeRecord struct {
	Cols uint16
	Rows uint16
}

// Stream is an in-memory ship.Stream double matching hc.Stream lifecycle guarantees:
// Events() is always closed strictly before Done(), Err() is valid once Done() closes,
// TerminalSnapshot() returns a defensive clone, and Close() is non-blocking even when
// Events() is unread and full.
type Stream struct {
	channel             uint32
	terminal            ship.Terminal
	resizeNotifications bool
	automaticInput      bool

	events chan ship.StreamEvent
	done   chan struct{}
	stopCh chan struct{}
	qWake  chan struct{}

	mu             sync.Mutex
	q              []ship.StreamEvent
	qClosed        bool
	remoteClosed   bool
	localClosed    bool
	err            error
	sentInputs     [][]byte
	sentAutoInputs [][]byte
	credits        []uint32
	resizes        []ResizeRecord
	focused        []bool
	facts          []ship.Display
	onClose        func(uint32)
	onResize       func(cols, rows uint16)

	closeOnce sync.Once
}

var _ ship.Stream = (*Stream)(nil)

// NewStream creates a live mock Stream for the given channel and terminal snapshot.
func NewStream(channel uint32, term *ship.Terminal, resizeNotes, autoInput bool) *Stream {
	var snap ship.Terminal
	if term != nil {
		snap = term.Clone()
	}
	s := &Stream{
		channel:             channel,
		terminal:            snap,
		resizeNotifications: resizeNotes,
		automaticInput:      autoInput,
		events:              make(chan ship.StreamEvent, defaultEventBufSize),
		done:                make(chan struct{}),
		stopCh:              make(chan struct{}),
		qWake:               make(chan struct{}, 1),
	}
	go s.pumpLoop()
	return s
}

// ChannelID implements ship.Stream.
func (s *Stream) ChannelID() uint32 { return s.channel }

// TerminalSnapshot implements ship.Stream.
func (s *Stream) TerminalSnapshot() ship.Terminal { return s.terminal.Clone() }

// SupportsResizeNotifications implements ship.Stream.
func (s *Stream) SupportsResizeNotifications() bool { return s.resizeNotifications }

// SupportsAutomaticInput implements ship.Stream.
func (s *Stream) SupportsAutomaticInput() bool { return s.automaticInput }

// Events implements ship.Stream.
func (s *Stream) Events() <-chan ship.StreamEvent { return s.events }

// Done implements ship.Stream.
func (s *Stream) Done() <-chan struct{} { return s.done }

// Err implements ship.Stream.
func (s *Stream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *Stream) ensureOpenLocked(op string) error {
	if s.localClosed || s.remoteClosed || s.qClosed {
		return &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      op,
			Message: "stream closed",
		}
	}
	return nil
}

// SendInput implements ship.Stream.
func (s *Stream) SendInput(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpenLocked("mock.Stream.SendInput"); err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	s.sentInputs = append(s.sentInputs, slices.Clone(data))
	return nil
}

// SendAutomaticInput implements ship.Stream.
func (s *Stream) SendAutomaticInput(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpenLocked("mock.Stream.SendAutomaticInput"); err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	cp := slices.Clone(data)
	if s.automaticInput {
		s.sentAutoInputs = append(s.sentAutoInputs, cp)
	} else {
		s.sentInputs = append(s.sentInputs, cp)
	}
	return nil
}

// SendCredit implements ship.Stream.
func (s *Stream) SendCredit(n uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpenLocked("mock.Stream.SendCredit"); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	s.credits = append(s.credits, n)
	return nil
}

// Resize implements ship.Stream.
func (s *Stream) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      "mock.Stream.Resize",
			Message: "cols and rows must be >= 1",
		}
	}
	s.mu.Lock()
	if err := s.ensureOpenLocked("mock.Stream.Resize"); err != nil {
		s.mu.Unlock()
		return err
	}
	s.resizes = append(s.resizes, ResizeRecord{Cols: cols, Rows: rows})
	onResize := s.onResize
	s.mu.Unlock()
	if onResize != nil {
		onResize(cols, rows)
	}
	return nil
}

// Focus implements ship.Stream.
func (s *Stream) Focus(focused bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpenLocked("mock.Stream.Focus"); err != nil {
		return err
	}
	s.focused = append(s.focused, focused)
	return nil
}

// SendFacts implements ship.Stream.
func (s *Stream) SendFacts(d ship.Display) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpenLocked("mock.Stream.SendFacts"); err != nil {
		return err
	}
	s.facts = append(s.facts, cloneDisplay(d))
	return nil
}

// Close implements ship.Stream.
func (s *Stream) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.localClosed = true
		s.qClosed = true
		onClose := s.onClose
		close(s.stopCh)
		s.mu.Unlock()

		if onClose != nil {
			onClose(s.channel)
		}
		<-s.done
	})
	return nil
}

// PushData enqueues a FrameData event with a cloned payload.
func (s *Stream) PushData(data []byte) {
	s.push(ship.StreamEvent{Kind: ship.FrameData, Data: slices.Clone(data)})
}

// PushResize enqueues a FrameResize event.
func (s *Stream) PushResize(cols, rows uint16) {
	s.push(ship.StreamEvent{Kind: ship.FrameResize, Cols: cols, Rows: rows})
}

// PushRemoteClose enqueues a FrameClose event and closes the stream cleanly.
func (s *Stream) PushRemoteClose(reason string, exitCode, signal *int32) {
	s.mu.Lock()
	if s.qClosed {
		s.mu.Unlock()
		return
	}
	s.remoteClosed = true
	s.qClosed = true
	s.q = append(s.q, ship.StreamEvent{
		Kind:     ship.FrameClose,
		Reason:   reason,
		ExitCode: clonePtr(exitCode),
		Signal:   clonePtr(signal),
	})
	s.mu.Unlock()
	wake(s.qWake)
}

// Fail terminates the stream with err without emitting a FrameClose event.
func (s *Stream) Fail(err error) {
	s.mu.Lock()
	if s.err == nil && !s.remoteClosed && !s.localClosed {
		s.err = err
	}
	s.qClosed = true
	s.mu.Unlock()
	wake(s.qWake)
}

// SentInputs returns cloned payloads recorded by SendInput (and fallback SendAutomaticInput).
func (s *Stream) SentInputs() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]byte, len(s.sentInputs))
	for i, b := range s.sentInputs {
		out[i] = slices.Clone(b)
	}
	return out
}

// SentAutoInputs returns cloned payloads recorded via FrameAutomaticInput.
func (s *Stream) SentAutoInputs() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]byte, len(s.sentAutoInputs))
	for i, b := range s.sentAutoInputs {
		out[i] = slices.Clone(b)
	}
	return out
}

// Credits returns a copy of all SendCredit grants.
func (s *Stream) Credits() []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.credits)
}

// Resizes returns a copy of all Resize calls.
func (s *Stream) Resizes() []ResizeRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.resizes)
}

// Focused returns a copy of all Focus state transitions.
func (s *Stream) Focused() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.focused)
}

// Facts returns deep copies of all SendFacts displays.
func (s *Stream) Facts() []ship.Display {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ship.Display, len(s.facts))
	for i, d := range s.facts {
		out[i] = cloneDisplay(d)
	}
	return out
}

func (s *Stream) push(ev ship.StreamEvent) {
	s.mu.Lock()
	if s.qClosed {
		s.mu.Unlock()
		return
	}
	s.q = append(s.q, ev)
	s.mu.Unlock()
	wake(s.qWake)
}

func (s *Stream) pumpLoop() {
	defer func() {
		s.mu.Lock()
		onClose := s.onClose
		s.mu.Unlock()
		if onClose != nil {
			onClose(s.channel)
		}
		close(s.events)
		close(s.done)
	}()
	for {
		ev, ok := popQueue(&s.mu, &s.q, &s.qClosed, s.stopCh, s.qWake)
		if !ok {
			return
		}
		select {
		case s.events <- ev:
		case <-s.stopCh:
			return
		}
	}
}

// EventStream is an in-memory ship.EventStream double with identical teardown guarantees.
type EventStream struct {
	initialSeq       uint64
	initialTerminals []ship.Terminal

	events chan ship.Event
	done   chan struct{}
	stopCh chan struct{}
	qWake  chan struct{}

	mu           sync.Mutex
	q            []ship.Event
	qClosed      bool
	remoteClosed bool
	localClosed  bool
	err          error
	onClose      func(*EventStream)

	closeOnce sync.Once
}

var _ ship.EventStream = (*EventStream)(nil)

// NewEventStream creates a live mock EventStream initialized with seq and cloned terminals.
func NewEventStream(seq uint64, terminals []ship.Terminal) *EventStream {
	es := &EventStream{
		initialSeq:       seq,
		initialTerminals: cloneTerminals(terminals),
		events:           make(chan ship.Event, defaultEventBufSize),
		done:             make(chan struct{}),
		stopCh:           make(chan struct{}),
		qWake:            make(chan struct{}, 1),
	}
	go es.pumpLoop()
	return es
}

// InitialSeq implements ship.EventStream.
func (es *EventStream) InitialSeq() uint64 { return es.initialSeq }

// InitialTerminals implements ship.EventStream.
func (es *EventStream) InitialTerminals() []ship.Terminal { return cloneTerminals(es.initialTerminals) }

// Events implements ship.EventStream.
func (es *EventStream) Events() <-chan ship.Event { return es.events }

// Done implements ship.EventStream.
func (es *EventStream) Done() <-chan struct{} { return es.done }

// Err implements ship.EventStream.
func (es *EventStream) Err() error {
	es.mu.Lock()
	defer es.mu.Unlock()
	return es.err
}

// Close implements ship.EventStream.
func (es *EventStream) Close() error {
	es.closeOnce.Do(func() {
		es.mu.Lock()
		es.localClosed = true
		es.qClosed = true
		onClose := es.onClose
		close(es.stopCh)
		es.mu.Unlock()

		if onClose != nil {
			onClose(es)
		}
		<-es.done
	})
	return nil
}

// PushEvent enqueues a defensive clone of ev if the stream is still open.
func (es *EventStream) PushEvent(ev *ship.Event) {
	cp := *ev
	cp.Data = slices.Clone(ev.Data)
	cp.Terminals = cloneTerminals(ev.Terminals)
	es.mu.Lock()
	if es.qClosed {
		es.mu.Unlock()
		return
	}
	es.q = append(es.q, cp)
	es.mu.Unlock()
	wake(es.qWake)
}

// Fail closes the event stream with err. Passing nil produces a clean remote close.
func (es *EventStream) Fail(err error) {
	es.mu.Lock()
	if err == nil {
		es.remoteClosed = true
	} else if es.err == nil && !es.remoteClosed && !es.localClosed {
		es.err = err
	}
	es.qClosed = true
	es.mu.Unlock()
	wake(es.qWake)
}

func (es *EventStream) pumpLoop() {
	defer func() {
		es.mu.Lock()
		onClose := es.onClose
		es.mu.Unlock()
		if onClose != nil {
			onClose(es)
		}
		close(es.events)
		close(es.done)
	}()
	for {
		ev, ok := popQueue(&es.mu, &es.q, &es.qClosed, es.stopCh, es.qWake)
		if !ok {
			return
		}
		select {
		case es.events <- ev:
		case <-es.stopCh:
			return
		}
	}
}

// Controller is a thread-safe ship.Controller double that records incoming requests.
type Controller struct {
	ExecuteFunc func(ctx context.Context, req ship.ControlRequest) (any, error)

	mu       sync.Mutex
	requests []ship.ControlRequest
}

var _ ship.Controller = (*Controller)(nil)

// Execute implements ship.Controller.
func (c *Controller) Execute(ctx context.Context, req ship.ControlRequest) (any, error) {
	c.mu.Lock()
	cp := req
	if req.Args != nil {
		cp.Args = make(map[string]any, len(req.Args))
		for k, v := range req.Args {
			cp.Args[k] = v
		}
	}
	c.requests = append(c.requests, cp)
	fn := c.ExecuteFunc
	c.mu.Unlock()

	if fn != nil {
		return fn(ctx, cp)
	}
	return nil, nil
}

// Requests returns a copy of all recorded ControlRequests.
func (c *Controller) Requests() []ship.ControlRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ship.ControlRequest, len(c.requests))
	for i, req := range c.requests {
		cp := req
		if req.Args != nil {
			cp.Args = make(map[string]any, len(req.Args))
			for k, v := range req.Args {
				cp.Args[k] = v
			}
		}
		out[i] = cp
	}
	return out
}

func popQueue[T any](mu *sync.Mutex, q *[]T, closed *bool, stopCh, wakeCh chan struct{}) (T, bool) {
	var zero T
	for {
		mu.Lock()
		select {
		case <-stopCh:
			mu.Unlock()
			return zero, false
		default:
		}
		if len(*q) > 0 {
			item := (*q)[0]
			(*q)[0] = zero
			*q = (*q)[1:]
			if len(*q) == 0 {
				*q = nil
			}
			mu.Unlock()
			return item, true
		}
		if *closed {
			mu.Unlock()
			return zero, false
		}
		mu.Unlock()

		select {
		case <-wakeCh:
		case <-stopCh:
			return zero, false
		}
	}
}

func wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneDisplay(d ship.Display) ship.Display {
	cp := d
	cp.Fg = clonePtr(d.Fg)
	cp.Bg = clonePtr(d.Bg)
	cp.Cursor = clonePtr(d.Cursor)
	cp.Cell = clonePtr(d.Cell)
	return cp
}

func cloneTerminals(src []ship.Terminal) []ship.Terminal {
	if src == nil {
		return []ship.Terminal{}
	}
	out := make([]ship.Terminal, len(src))
	for i := range src {
		out[i] = src[i].Clone()
	}
	return out
}
