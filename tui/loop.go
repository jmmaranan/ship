package tui

import (
	"bytes"
	"context"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
)

// loopQueue owns the unbounded single-writer FIFO post queue, background
// goroutine tracking, and lifecycle synchronization for App.Run.
type loopQueue struct {
	postMu     sync.Mutex
	postQueue  []func()
	postWake   chan struct{}
	frameWake  chan struct{}
	frameDirty atomic.Bool
	started    atomic.Bool
	loopGID    atomic.Uint64
	done       chan struct{}
	doneOnce   sync.Once
	runCancel  context.CancelFunc
	bgCtx      context.Context
	bgCancel   context.CancelFunc
	mu         sync.Mutex
	closed     bool
	quitReq    bool
	lastErr    error
	wg         sync.WaitGroup
}

func newLoopQueue() loopQueue {
	return loopQueue{
		postWake:  make(chan struct{}, 1),
		frameWake: make(chan struct{}, 1),
		done:      make(chan struct{}),
	}
}

func (q *loopQueue) beginRun(ctx context.Context) (runCtx context.Context, runCancel, bgCancel context.CancelFunc) {
	runCtx, runCancel = context.WithCancel(ctx)
	var bgCtx context.Context
	bgCtx, bgCancel = context.WithCancel(context.Background())
	q.mu.Lock()
	q.runCancel = runCancel
	q.bgCtx = bgCtx
	q.bgCancel = bgCancel
	q.closed = false
	q.loopGID.Store(currentGoroutineID())
	q.started.Store(true)
	q.mu.Unlock()
	return runCtx, runCancel, bgCancel
}

func (q *loopQueue) closeAndCancelBG(bgCancel context.CancelFunc) {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	if bgCancel != nil {
		bgCancel()
	}
}

func (q *loopQueue) finishRun(runCancel context.CancelFunc) {
	runCancel()
	q.wg.Wait()
	q.loopGID.Store(0)
	q.doneOnce.Do(func() { close(q.done) })
}

// post enqueues fn onto the unbounded single-writer FIFO queue so callers never
// block or self-deadlock on channel backpressure.
func (q *loopQueue) post(fn func()) {
	if fn == nil {
		return
	}
	q.mu.Lock()
	closed := q.closed
	q.mu.Unlock()
	if closed {
		return
	}
	q.postMu.Lock()
	q.postQueue = append(q.postQueue, fn)
	q.postMu.Unlock()
	select {
	case q.postWake <- struct{}{}:
	default:
	}
}

func (q *loopQueue) drainPosts() {
	for {
		q.postMu.Lock()
		if len(q.postQueue) == 0 {
			q.postMu.Unlock()
			return
		}
		batch := q.postQueue
		q.postQueue = nil
		q.postMu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
}

func (q *loopQueue) markFrameDirty() {
	q.frameDirty.Store(true)
	select {
	case q.frameWake <- struct{}{}:
	default:
	}
}

func (q *loopQueue) runIfFrameDirty(fn func()) {
	if q.frameDirty.Load() {
		fn()
	}
}

func (q *loopQueue) spawnBG(fn func(ctx context.Context)) {
	q.mu.Lock()
	ctx := q.bgCtx
	if q.closed || ctx == nil {
		q.mu.Unlock()
		return
	}
	q.wg.Add(1)
	q.mu.Unlock()
	go func() {
		defer q.wg.Done()
		fn(ctx)
	}()
}

func (q *loopQueue) onLoop() bool {
	gid := q.loopGID.Load()
	return gid != 0 && gid == currentGoroutineID()
}

func (q *loopQueue) isDone() bool {
	select {
	case <-q.done:
		return true
	default:
		return false
	}
}

func (q *loopQueue) requestQuit(err error) {
	q.lastErr = err
	q.quitReq = true
}

func currentGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	fields := bytes.Fields(buf[:n])
	if len(fields) < 2 {
		return 0
	}
	id, err := strconv.ParseUint(string(fields[1]), 10, 64)
	if err != nil {
		return 0
	}
	return id
}
