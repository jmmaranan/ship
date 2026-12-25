package hc

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"sync/atomic"

	"github.com/jmmaranan/ship"
)

const (
	streamEventBufSize = 256
	maxControlQueue    = 4096
)

// Stream implements ship.Stream over a framed herdr-core PTY channel.
type Stream struct {
	client              *Client
	channel             uint32
	terminal            ship.Terminal
	resizeNotifications bool
	automaticInput      bool

	events chan ship.StreamEvent
	done   chan struct{}
	stopCh chan struct{}
	qWake  chan struct{}

	mu           sync.Mutex
	q            []ship.StreamEvent
	qClosed      bool
	remoteClosed bool
	localClosed  bool
	err          error

	stopOnce  sync.Once
	closeOnce sync.Once
}

var _ ship.Stream = (*Stream)(nil)

func newStream(client *Client, channel uint32, term *ship.Terminal, resizeNotes, autoInput bool) *Stream {
	return &Stream{
		client:              client,
		channel:             channel,
		terminal:            term.Clone(),
		resizeNotifications: resizeNotes,
		automaticInput:      autoInput,
		events:              make(chan ship.StreamEvent, streamEventBufSize),
		done:                make(chan struct{}),
		stopCh:              make(chan struct{}),
		qWake:               make(chan struct{}, 1),
	}
}

func (s *Stream) start() {
	go s.pumpLoop()
}

func (s *Stream) signalStop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
}

// ChannelID returns the multiplexed wire channel assigned to this stream.
func (s *Stream) ChannelID() uint32 { return s.channel }

// TerminalSnapshot returns a defensive copy of the attached terminal metadata.
func (s *Stream) TerminalSnapshot() ship.Terminal { return s.terminal.Clone() }

// SupportsResizeNotifications reports whether both server and stream negotiated resize notifications.
func (s *Stream) SupportsResizeNotifications() bool {
	return s.resizeNotifications && s.client.hasFeature("resize_notifications")
}

// SupportsAutomaticInput reports whether both server and stream negotiated FrameAutomaticInput.
func (s *Stream) SupportsAutomaticInput() bool {
	return s.automaticInput && s.client.hasFeature("automatic_input")
}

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

func (s *Stream) ensureOpen(op string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.localClosed || s.remoteClosed || s.qClosed {
		return wrapUnavailableErr(op, "stream closed", nil)
	}
	return nil
}

// SendInput implements ship.Stream.
func (s *Stream) SendInput(data []byte) error {
	if err := s.ensureOpen("hc.Stream.SendInput"); err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	return s.client.writeFrame(s.channel, ship.FrameData, data)
}

// SendAutomaticInput implements ship.Stream.
func (s *Stream) SendAutomaticInput(data []byte) error {
	if err := s.ensureOpen("hc.Stream.SendAutomaticInput"); err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	kind := ship.FrameData
	if s.SupportsAutomaticInput() {
		kind = ship.FrameAutomaticInput
	}
	return s.client.writeFrame(s.channel, kind, data)
}

// SendCredit implements ship.Stream.
func (s *Stream) SendCredit(n uint32) error {
	if err := s.ensureOpen("hc.Stream.SendCredit"); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	return s.client.writeCredit(s.channel, n)
}

// Resize implements ship.Stream.
func (s *Stream) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return invalidErr("hc.Stream.Resize", "cols and rows must be >= 1")
	}
	if err := s.ensureOpen("hc.Stream.Resize"); err != nil {
		return err
	}
	return s.client.writeResize(s.channel, cols, rows)
}

// Focus implements ship.Stream.
func (s *Stream) Focus(focused bool) error {
	if err := s.ensureOpen("hc.Stream.Focus"); err != nil {
		return err
	}
	return s.client.writeFocus(s.channel, focused)
}

// SendFacts implements ship.Stream.
func (s *Stream) SendFacts(d ship.Display) error {
	if err := s.ensureOpen("hc.Stream.SendFacts"); err != nil {
		return err
	}
	payload, err := json.Marshal(d)
	if err != nil {
		return invalidErr("hc.Stream.SendFacts", "marshal display facts")
	}
	return s.client.writeFrame(s.channel, ship.FrameFacts, payload)
}

// Close implements ship.Stream.
func (s *Stream) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		sendClose := !s.remoteClosed
		s.localClosed = true
		s.qClosed = true
		s.signalStop()
		s.mu.Unlock()

		s.client.unregisterStream(s.channel, sendClose)
		if sendClose {
			_ = s.client.writeEmptyClose(s.channel)
		}
		<-s.done
	})
	return nil
}

func (s *Stream) deliver(frame *Frame) bool {
	ev, ok, closeErr := decodeStreamFrame(frame)
	if !ok {
		if closeErr != nil {
			s.fail(closeErr, false)
			return true
		}
		return false
	}
	s.mu.Lock()
	if s.qClosed {
		s.mu.Unlock()
		return false
	}
	if ev.Kind == ship.FrameClose {
		s.remoteClosed = true
		s.qClosed = true
		s.q = append(s.q, ev)
	} else if ev.Kind == ship.FrameData || len(s.q) < maxControlQueue {
		s.q = append(s.q, ev)
	}
	s.mu.Unlock()
	wake(s.qWake)
	return false
}

func decodeStreamFrame(frame *Frame) (ship.StreamEvent, bool, *ship.Error) {
	switch frame.Kind {
	case ship.FrameData:
		return ship.StreamEvent{Kind: ship.FrameData, Data: frame.Payload}, true, nil
	case ship.FrameResize:
		cols, rows, err := DecodeResizePayload(frame.Payload)
		if err != nil {
			return ship.StreamEvent{}, false, wrapIOErr("hc.Stream", "invalid resize frame payload", err)
		}
		return ship.StreamEvent{Kind: ship.FrameResize, Cols: cols, Rows: rows}, true, nil
	case ship.FrameClose:
		ev := ship.StreamEvent{Kind: ship.FrameClose}
		if len(frame.Payload) > 0 {
			var info struct {
				Reason   string `json:"reason"`
				ExitCode *int32 `json:"exit_code"`
				Signal   *int32 `json:"signal"`
			}
			if json.Unmarshal(frame.Payload, &info) == nil {
				ev.Reason = info.Reason
				ev.ExitCode = info.ExitCode
				ev.Signal = info.Signal
			}
		}
		return ev, true, nil
	default:
		return ship.StreamEvent{}, false, nil
	}
}

func (s *Stream) fail(err *ship.Error, abortPump bool) {
	s.mu.Lock()
	if s.err == nil && !s.remoteClosed && !s.localClosed {
		s.err = err
	}
	s.qClosed = true
	if abortPump {
		s.signalStop()
	}
	s.mu.Unlock()
	wake(s.qWake)
}

func (s *Stream) pumpLoop() {
	defer func() {
		s.client.unregisterStream(s.channel, false)
		close(s.events)
		close(s.done)
	}()
	for {
		ev, ok := s.popNext()
		if !ok {
			return
		}
		select {
		case s.events <- ev:
		case <-s.stopCh:
			return
		case <-s.client.closeStopCh:
			return
		}
	}
}

func (s *Stream) popNext() (ship.StreamEvent, bool) {
	for {
		s.mu.Lock()
		select {
		case <-s.stopCh:
			s.mu.Unlock()
			return ship.StreamEvent{}, false
		case <-s.client.closeStopCh:
			s.mu.Unlock()
			return ship.StreamEvent{}, false
		default:
		}
		if len(s.q) > 0 {
			ev := s.q[0]
			s.q[0] = ship.StreamEvent{}
			s.q = s.q[1:]
			if len(s.q) == 0 {
				s.q = nil
			}
			s.mu.Unlock()
			return ev, true
		}
		if s.qClosed {
			s.mu.Unlock()
			return ship.StreamEvent{}, false
		}
		s.mu.Unlock()

		select {
		case <-s.qWake:
		case <-s.stopCh:
			return ship.StreamEvent{}, false
		case <-s.client.closeStopCh:
			return ship.StreamEvent{}, false
		}
	}
}

type eventItem struct {
	ev          ship.Event
	creditBytes uint32
}

// EventStream implements ship.EventStream over a framed events.subscribe channel.
type EventStream struct {
	client           *Client
	channel          uint32
	initialSeq       uint64
	initialTerminals []ship.Terminal

	events        chan ship.Event
	done          chan struct{}
	stopCh        chan struct{}
	creditStop    chan struct{}
	creditWake    chan struct{}
	pendingCredit atomic.Uint32
	qWake         chan struct{}

	mu            sync.Mutex
	lineBuf       bytes.Buffer
	creditedBytes int
	q             []eventItem
	qClosed       bool
	remoteClosed  bool
	localClosed   bool
	err           error

	stopOnce  sync.Once
	closeOnce sync.Once
}

var _ ship.EventStream = (*EventStream)(nil)

func newEventStream(client *Client, channel uint32, seq uint64, terminals []ship.Terminal) *EventStream {
	cloned := make([]ship.Terminal, len(terminals))
	for i := range terminals {
		cloned[i] = terminals[i].Clone()
	}
	return &EventStream{
		client:           client,
		channel:          channel,
		initialSeq:       seq,
		initialTerminals: cloned,
		events:           make(chan ship.Event, streamEventBufSize),
		done:             make(chan struct{}),
		stopCh:           make(chan struct{}),
		creditStop:       make(chan struct{}),
		creditWake:       make(chan struct{}, 1),
		qWake:            make(chan struct{}, 1),
	}
}

func (es *EventStream) start() {
	go es.creditLoop()
	go es.pumpLoop()
}

func (es *EventStream) signalStop() {
	es.stopOnce.Do(func() {
		close(es.stopCh)
	})
}

func (es *EventStream) addCredit(n uint32) {
	if n == 0 {
		return
	}
	es.pendingCredit.Add(n)
	wake(es.creditWake)
}

func (es *EventStream) creditLoop() {
	for {
		n := es.pendingCredit.Swap(0)
		if n > 0 {
			select {
			case <-es.stopCh:
				return
			case <-es.client.done:
				return
			default:
				_ = es.client.writeCredit(es.channel, n)
			}
			continue
		}
		select {
		case <-es.creditWake:
		case <-es.creditStop:
			if rem := es.pendingCredit.Swap(0); rem > 0 {
				select {
				case <-es.stopCh:
				case <-es.client.closeStopCh:
				case <-es.client.done:
				default:
					_ = es.client.writeCredit(es.channel, rem)
				}
			}
			return
		case <-es.stopCh:
			return
		case <-es.client.closeStopCh:
			return
		case <-es.client.done:
			return
		}
	}
}

// InitialSeq implements ship.EventStream.
func (es *EventStream) InitialSeq() uint64 { return es.initialSeq }

// InitialTerminals implements ship.EventStream.
func (es *EventStream) InitialTerminals() []ship.Terminal {
	out := make([]ship.Terminal, len(es.initialTerminals))
	for i := range es.initialTerminals {
		out[i] = es.initialTerminals[i].Clone()
	}
	return out
}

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
		sendClose := !es.remoteClosed
		es.localClosed = true
		es.qClosed = true
		es.signalStop()
		es.mu.Unlock()

		es.client.unregisterStream(es.channel, sendClose)
		if sendClose {
			_ = es.client.writeEmptyClose(es.channel)
		}
		<-es.done
	})
	return nil
}

func (es *EventStream) deliver(frame *Frame) bool {
	if frame.Kind == ship.FrameClose {
		es.mu.Lock()
		es.remoteClosed = true
		es.qClosed = true
		es.mu.Unlock()
		wake(es.qWake)
		return false
	}
	if frame.Kind != ship.FrameData {
		return false
	}
	immediateCredit, needClose := es.ingestEventData(frame.Payload)
	es.addCredit(immediateCredit)
	return needClose
}

func (es *EventStream) ingestEventData(payload []byte) (immediateCredit uint32, needClose bool) {
	es.mu.Lock()
	defer es.mu.Unlock()
	if es.qClosed {
		return 0, false
	}
	es.lineBuf.Write(payload)
	extracted := 0
	for {
		data := es.lineBuf.Bytes()
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			break
		}
		rawLen := nl + 1
		line := bytes.TrimSpace(data[:nl])
		creditForLine := rawLen - es.creditedBytes
		es.creditedBytes = 0
		if len(line) == 0 {
			immediateCredit += safeUint32(creditForLine)
			es.lineBuf.Next(rawLen)
			continue
		}
		ev, enqueue, err := parseEventLine(line)
		if err != nil {
			es.err = wrapIOErr("hc.EventStream", "invalid event json", err)
			es.qClosed = true
			wake(es.qWake)
			return 0, true
		}
		if enqueue {
			es.q = append(es.q, eventItem{ev: ev, creditBytes: safeUint32(creditForLine)})
			extracted++
		} else {
			immediateCredit += safeUint32(creditForLine)
		}
		es.lineBuf.Next(rawLen)
	}
	if es.lineBuf.Len() > MaxEventLineBytes {
		es.err = wrapIOErr("hc.EventStream", "event line exceeds 8 MiB limit", nil)
		es.qClosed = true
		wake(es.qWake)
		return 0, true
	}
	if extracted == 0 && es.lineBuf.Len() > es.creditedBytes {
		immediateCredit += safeUint32(es.lineBuf.Len() - es.creditedBytes)
		es.creditedBytes = es.lineBuf.Len()
	}
	if extracted > 0 {
		wake(es.qWake)
	}
	return immediateCredit, false
}

func (es *EventStream) fail(err *ship.Error, abortPump bool) {
	es.mu.Lock()
	if es.err == nil && !es.remoteClosed && !es.localClosed {
		es.err = err
	}
	es.qClosed = true
	if abortPump {
		es.signalStop()
	}
	es.mu.Unlock()
	wake(es.qWake)
}

func (es *EventStream) pumpLoop() {
	defer func() {
		close(es.creditStop)
		es.client.unregisterStream(es.channel, false)
		close(es.events)
		close(es.done)
	}()
	for {
		item, ok := es.popNext()
		if !ok {
			return
		}
		select {
		case es.events <- item.ev:
		case <-es.stopCh:
			return
		case <-es.client.closeStopCh:
			return
		}
		es.addCredit(item.creditBytes)
	}
}

func (es *EventStream) popNext() (eventItem, bool) {
	for {
		es.mu.Lock()
		select {
		case <-es.stopCh:
			es.mu.Unlock()
			return eventItem{}, false
		case <-es.client.closeStopCh:
			es.mu.Unlock()
			return eventItem{}, false
		default:
		}
		if len(es.q) > 0 {
			item := es.q[0]
			es.q[0] = eventItem{}
			es.q = es.q[1:]
			if len(es.q) == 0 {
				es.q = nil
			}
			es.mu.Unlock()
			return item, true
		}
		if es.qClosed {
			es.mu.Unlock()
			return eventItem{}, false
		}
		es.mu.Unlock()

		select {
		case <-es.qWake:
		case <-es.stopCh:
			return eventItem{}, false
		case <-es.client.closeStopCh:
			return eventItem{}, false
		}
	}
}

func parseEventLine(line []byte) (ev ship.Event, enqueue bool, err error) {
	var env struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if uErr := json.Unmarshal(line, &env); uErr != nil {
		return ship.Event{}, false, uErr
	}
	if env.Method == "" {
		return ship.Event{}, false, errors.New("missing notification method")
	}
	switch env.Method {
	case "event", "missed", "heartbeat":
		if len(env.Params) == 0 {
			return ship.Event{}, false, errors.New("missing notification params")
		}
		if uErr := json.Unmarshal(env.Params, &ev); uErr != nil {
			return ship.Event{}, false, uErr
		}
		ev.Method = env.Method
		return ev, true, nil
	default:
		// Ignore unknown future notification methods forward-compatibly.
		return ship.Event{}, false, nil
	}
}

func safeUint32(n int) uint32 {
	if n <= 0 {
		return 0
	}
	if n > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(n)
}

func wake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
