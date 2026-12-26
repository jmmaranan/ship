package vt

import (
	"bytes"
	"sync"
)

const (
	maxReplyQueueBytes = 1 << 20
	maxPaintStateBytes = 4 << 20
)

var (
	paintStartSeqBytes = []byte("\x18\x1b[!p")
	paintStartEmit     = []byte("\x18\x1bc\x1b[!p")
	win32OnSeq         = []byte("\x1b[?9001h")
	win32OffSeq        = []byte("\x1b[?9001l")
)

// replyQueue buffers automatic terminal query replies read eagerly from cvt.Emulator's
// unbuffered io.Pipe so emu.Write/Resize never deadlock even when DrainReplies is not
// yet attached or the caller's onReply callback is slow.
type replyQueue struct {
	mu           sync.Mutex
	chunks       [][]byte
	totalBytes   int
	onReply      func([]byte)
	wakeCh       chan struct{}
	stopCh       chan struct{}
	closed       bool
	dispatchOnce sync.Once
	pipeDone     chan struct{}
}

func newReplyQueue() *replyQueue {
	return &replyQueue{
		wakeCh:   make(chan struct{}, 1),
		stopCh:   make(chan struct{}),
		pipeDone: make(chan struct{}),
	}
}

func (rq *replyQueue) push(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	rq.mu.Lock()
	if rq.closed {
		rq.mu.Unlock()
		return
	}
	for rq.totalBytes+len(chunk) > maxReplyQueueBytes && len(rq.chunks) > 0 {
		rq.totalBytes -= len(rq.chunks[0])
		rq.chunks[0] = nil
		rq.chunks = rq.chunks[1:]
	}
	if rq.totalBytes+len(chunk) <= maxReplyQueueBytes {
		rq.chunks = append(rq.chunks, chunk)
		rq.totalBytes += len(chunk)
	}
	rq.mu.Unlock()
	select {
	case rq.wakeCh <- struct{}{}:
	default:
	}
}

func (rq *replyQueue) attach(onReply func([]byte)) {
	if onReply == nil {
		return
	}
	rq.mu.Lock()
	if rq.closed {
		rq.mu.Unlock()
		return
	}
	rq.onReply = onReply
	rq.mu.Unlock()
	select {
	case rq.wakeCh <- struct{}{}:
	default:
	}
	rq.dispatchOnce.Do(func() {
		go rq.dispatchLoop()
	})
}

func (rq *replyQueue) dispatchLoop() {
	for {
		chunk, fn, ok := rq.popNext()
		if !ok {
			return
		}
		if fn != nil && len(chunk) > 0 {
			fn(chunk)
		}
	}
}

func (rq *replyQueue) popNext() (chunk []byte, fn func([]byte), ok bool) {
	for {
		rq.mu.Lock()
		if rq.closed {
			rq.mu.Unlock()
			return nil, nil, false
		}
		if len(rq.chunks) > 0 && rq.onReply != nil {
			chunk = rq.chunks[0]
			rq.chunks[0] = nil
			rq.chunks = rq.chunks[1:]
			if len(rq.chunks) == 0 {
				rq.chunks = nil
			}
			rq.totalBytes -= len(chunk)
			fn = rq.onReply
			rq.mu.Unlock()
			return chunk, fn, true
		}
		rq.mu.Unlock()

		select {
		case <-rq.wakeCh:
		case <-rq.stopCh:
			return nil, nil, false
		}
	}
}

func (rq *replyQueue) stop() {
	rq.mu.Lock()
	if rq.closed {
		rq.mu.Unlock()
		return
	}
	rq.closed = true
	rq.onReply = nil
	rq.chunks = nil
	rq.totalBytes = 0
	close(rq.stopCh)
	rq.mu.Unlock()
}

// paintScanner is a streaming byte-carry scanner for herdr-core replacement-paint
// brackets ("\x18\x1b[!p" ... "\x1b[?9001h|l") and win32-input-mode toggles.
type paintScanner struct {
	carry          []byte
	inPaint        bool
	paintBytes     int
	sawPaint       bool
	savedOffset    int
	hasSavedOffset bool
}

type paintSegment struct {
	data       []byte
	startPaint bool
	endPaint   bool
}

func (ps *paintScanner) process(data []byte) []paintSegment {
	ps.sawPaint = false
	var input []byte
	if len(ps.carry) > 0 {
		input = make([]byte, 0, len(ps.carry)+len(data))
		input = append(input, ps.carry...)
		input = append(input, data...)
		ps.carry = ps.carry[:0]
	} else {
		input = data
	}

	// Fast path: not in paint and no ESC/CAN present.
	if !ps.inPaint && bytes.IndexByte(input, 0x1b) < 0 && bytes.IndexByte(input, 0x18) < 0 {
		return []paintSegment{{data: input}}
	}

	var segs []paintSegment
	pos := 0
	for pos < len(input) {
		idx, kind, matchLen := findNextPaintToken(input[pos:], ps.inPaint)
		if kind == tokNone {
			emit, carry := splitTrailingPrefix(input[pos:])
			if len(emit) > 0 {
				segs = append(segs, paintSegment{data: emit})
				ps.trackPaintBytes(len(emit), &segs)
			}
			if len(carry) > 0 {
				ps.carry = append(ps.carry[:0], carry...)
			}
			break
		}
		if idx > 0 {
			chunk := input[pos : pos+idx]
			segs = append(segs, paintSegment{data: chunk})
			ps.trackPaintBytes(len(chunk), &segs)
		}
		switch kind {
		case tokPaintStart:
			ps.inPaint = true
			ps.paintBytes = 0
			ps.sawPaint = true
			segs = append(segs, paintSegment{data: paintStartEmit, startPaint: true})
		case tokWin32:
			if ps.inPaint {
				ps.inPaint = false
				ps.paintBytes = 0
				segs = append(segs, paintSegment{endPaint: true})
			}
		}
		pos += idx + matchLen
	}
	return segs
}

func (ps *paintScanner) trackPaintBytes(n int, segs *[]paintSegment) {
	if !ps.inPaint {
		return
	}
	ps.paintBytes += n
	if ps.paintBytes >= maxPaintStateBytes {
		ps.inPaint = false
		ps.paintBytes = 0
		*segs = append(*segs, paintSegment{endPaint: true})
	}
}

const (
	tokNone = iota
	tokPaintStart
	tokWin32
)

func findNextPaintToken(buf []byte, _ bool) (idx, kind, matchLen int) {
	pIdx := bytes.Index(buf, paintStartSeqBytes)
	wOn := bytes.Index(buf, win32OnSeq)
	wOff := bytes.Index(buf, win32OffSeq)

	best := len(buf) + 1
	kind = tokNone
	if pIdx >= 0 && pIdx < best {
		best, kind, matchLen = pIdx, tokPaintStart, len(paintStartSeqBytes)
	}
	if wOn >= 0 && wOn < best {
		best, kind, matchLen = wOn, tokWin32, len(win32OnSeq)
	}
	if wOff >= 0 && wOff < best {
		best, kind, matchLen = wOff, tokWin32, len(win32OffSeq)
	}
	if kind == tokNone {
		return -1, tokNone, 0
	}
	return best, kind, matchLen
}

func splitTrailingPrefix(buf []byte) (emit, carry []byte) {
	maxPref := 0
	for _, tok := range [][]byte{paintStartSeqBytes, win32OnSeq, win32OffSeq} {
		limit := min(len(tok)-1, len(buf))
		for n := limit; n > maxPref; n-- {
			if bytes.Equal(buf[len(buf)-n:], tok[:n]) {
				maxPref = n
				break
			}
		}
	}
	if maxPref == 0 {
		return buf, nil
	}
	return buf[:len(buf)-maxPref], buf[len(buf)-maxPref:]
}

func flushDeferredGraphics(sink GraphicsSink, replyFn func([]byte), batches []HostGraphicBatch, replies [][]byte) {
	if sink != nil {
		for _, b := range batches {
			sink.SendGraphics(b)
		}
	}
	if replyFn != nil {
		for _, r := range replies {
			replyFn(r)
		}
	}
}
