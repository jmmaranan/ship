package tui

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

const maxSentResizes = 16

type sentResize struct {
	cols, rows int
	seq        uint64
	at         time.Time
}

type paneRuntime struct {
	addr    string
	machine string
	vt      *vt.PaneVT
	app     *App

	mu              sync.Mutex
	stream          ship.Stream
	attaching       bool
	hadStreamData   bool
	reattachBackoff time.Duration
	reattachAt      time.Time
	closed          bool
	refused         bool
	lastCols        int
	lastRows        int
	sentResizes     []sentResize
	nextResizeSeq   uint64
	ownedByOther    bool
	visible         atomic.Bool
	syncTimer       *time.Timer
	freezeTimer     *time.Timer
	pendingAltTimer *time.Timer
	quietTimer      *time.Timer
	capTimer        *time.Timer
	attachHeld      bool
}

func newPaneRuntime(app *App, addr string, cols, rows int) *paneRuntime {
	machine, _ := ship.SplitAddr(addr)
	if cols <= 0 {
		cols = vt.DefaultCols
	}
	if rows <= 0 {
		rows = vt.DefaultRows
	}
	pxW, pxH := app.comp.cellPixels()
	disp := envDisplay(&app.pal, pxW, pxH)
	rt := &paneRuntime{
		addr:     addr,
		machine:  machine,
		app:      app,
		lastCols: cols,
		lastRows: rows,
	}
	// Construct with KittyGraphics=false until outer host t=d probe confirms support.
	gfxOn := app.cfg.KittyGraphics && app.comp.gfx.isConfirmed()
	paneVT := vt.New(vt.Options{
		Cols:            cols,
		Rows:            rows,
		ScrollbackLines: app.cfg.ScrollbackLines,
		KittyGraphics:   gfxOn,
		CellPxW:         pxW,
		CellPxH:         pxH,
		Palette:         &app.pal,
		Display:         &disp,
	})
	rt.vt = paneVT
	if gfxOn {
		paneVT.SetGraphicsConfig(true, paneGraphicsSink{hg: app.comp.gfx, addr: addr, pane: paneVT})
		if app.comp.gfx.isShmConfirmed() && machine == "" {
			paneVT.SetGraphicsShmEnabled(true)
		}
	}
	paneVT.BeginAttachHold()
	rt.attachHeld = true
	rt.armAttachTimers()
	return rt
}

type attachJob struct {
	client    ship.CoreClient
	rt        *paneRuntime
	addr      string
	cols      int
	rows      int
	attachSeq uint64
	req       ship.AttachRequest
}

func (a *App) attachTerminal(addr string, resumed bool) {
	cols, rows := a.desiredPaneSize(addr)
	yieldedUnfocused := !a.comp.outerFocused && a.sync.remoteSizeYielded
	if yieldedUnfocused {
		if term, ok := a.session.Terminal(addr); ok && term.Cols > 0 && term.Rows > 0 {
			cols, rows = int(term.Cols), int(term.Rows)
		}
	}
	rt, exists := a.runtimes[addr]
	if exists && rt.isRefused() {
		return
	}
	if !exists {
		rt = newPaneRuntime(a, addr, cols, rows)
		a.runtimes[addr] = rt
	}
	if !rt.beginAttach() {
		return
	}
	rt.sentResizes = rt.sentResizes[:0]
	attachSeq := rt.recordSentResize(cols, rows)
	rt.ownedByOther = yieldedUnfocused
	pxW, pxH := a.comp.cellPixels()
	disp := envDisplay(&a.pal, pxW, pxH)
	job := attachJob{
		client:    a.sync.client,
		rt:        rt,
		addr:      addr,
		cols:      cols,
		rows:      rows,
		attachSeq: attachSeq,
		req: ship.AttachRequest{
			Terminal:            addr,
			Caller:              a.opts.Caller,
			ResizeNotifications: true,
			History:             safeUint32(a.cfg.ScrollbackLines),
			Cols:                safeUint16(cols),
			Rows:                safeUint16(rows),
			Display:             &disp,
			Resumed:             resumed,
		},
	}
	a.loop.spawnBG(func(ctx context.Context) {
		a.runAttachStream(ctx, &job)
	})
}

func (a *App) runAttachStream(ctx context.Context, job *attachJob) {
	rt := job.rt
	stream, err := job.client.Attach(ctx, job.req)
	if err != nil {
		rt.endAttach(ship.IsErrorKind(err, ship.ErrRefused))
		a.loop.post(func() {
			rt.releaseAttachHold()
			if !ship.IsErrorKind(err, ship.ErrRefused) {
				a.sync.scheduleReattach(rt)
			}
			a.loop.markFrameDirty()
		})
		return
	}
	if !rt.setStream(stream) {
		_ = stream.Close()
		return
	}
	// B1/M7: clear stale scrollback only once a replacement stream is installed
	// so prior output stays visible across failed reattach attempts.
	if rt.hasPriorData() {
		rt.vt.Clear()
		rt.vt.BeginAttachHold()
		rt.resetAttachHold()
	}
	rt.wireReplies(stream)
	// B2/S1: reconcile size if tile dimensions changed while Attach was in flight.
	// Compare against the cols/rows sent in AttachRequest because the resize debounce
	// may already have updated rt.lastCols/rt.lastRows while rt.stream was nil.
	a.loop.post(func() {
		if rt.getStream() != stream {
			return
		}
		rt.refreshSentResizeAt(job.attachSeq)
		curCols, curRows := a.desiredPaneSize(job.addr)
		if curCols > 0 && curRows > 0 && (curCols != job.cols || curRows != job.rows) {
			rt.resizeIfNeeded(curCols, curRows, true)
		}
	})
	rt.pumpStream(ctx, stream)
	rt.clearStreamIf(stream)
	_ = stream.Close()
	if ctx.Err() == nil {
		a.loop.post(func() {
			a.sync.scheduleReattach(rt)
		})
	}
}

func (rt *paneRuntime) inReattachCooldown(now time.Time) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.reattachAt.After(now)
}

func (rt *paneRuntime) resetReattachBackoff() {
	rt.mu.Lock()
	rt.reattachAt = time.Time{}
	rt.reattachBackoff = 0
	rt.mu.Unlock()
}

func (rt *paneRuntime) hasPriorData() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.hadStreamData
}

func (rt *paneRuntime) resetAttachHold() {
	rt.mu.Lock()
	rt.attachHeld = true
	rt.mu.Unlock()
	rt.armAttachTimers()
}

func (rt *paneRuntime) clearStreamIf(s ship.Stream) {
	rt.mu.Lock()
	if rt.stream == s {
		rt.stream = nil
	}
	rt.mu.Unlock()
}

func (rt *paneRuntime) beginAttach() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed || rt.refused || rt.attaching || rt.stream != nil {
		return false
	}
	rt.attaching = true
	return true
}

func (rt *paneRuntime) endAttach(refused bool) {
	rt.mu.Lock()
	rt.attaching = false
	if refused {
		rt.refused = true
	}
	rt.mu.Unlock()
}

func (rt *paneRuntime) isAttachingOrAttached() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.attaching || rt.stream != nil
}

func (rt *paneRuntime) isRefused() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.refused
}

func (rt *paneRuntime) setStream(s ship.Stream) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.attaching = false
	if rt.closed || rt.stream != nil {
		return false
	}
	rt.stream = s
	return true
}

func (rt *paneRuntime) getStream() ship.Stream {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.stream
}

// detachStream closes only the wire Stream while preserving PaneVT scrollback.
func (rt *paneRuntime) detachStream() {
	rt.mu.Lock()
	s := rt.stream
	rt.stream = nil
	rt.mu.Unlock()
	if s != nil {
		_ = s.Close()
	}
}

func (rt *paneRuntime) wireReplies(s ship.Stream) {
	rt.vt.DrainReplies(func(reply []byte) {
		if len(reply) == 0 {
			return
		}
		if s.SupportsAutomaticInput() {
			_ = s.SendAutomaticInput(reply)
		}
	})
	rt.vt.SetGraphicsReplyHandler(func(reply []byte) {
		if len(reply) == 0 {
			return
		}
		if s.SupportsAutomaticInput() {
			_ = s.SendAutomaticInput(reply)
		} else {
			_ = s.SendInput(reply)
		}
	})
}

func (rt *paneRuntime) pumpStream(ctx context.Context, s ship.Stream) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-s.Events():
			if !ok {
				return
			}
			rt.handleStreamEvent(s, &ev) //nolint:contextcheck // handleStreamEvent posts UI updates onto App's single-writer loop
		}
	}
}

func (rt *paneRuntime) handleStreamEvent(s ship.Stream, ev *ship.StreamEvent) {
	switch ev.Kind {
	case ship.FrameData:
		if len(ev.Data) == 0 {
			return
		}
		rt.mu.Lock()
		rt.hadStreamData = true
		rt.reattachBackoff = 0
		rt.reattachAt = time.Time{}
		rt.mu.Unlock()
		_, _ = rt.vt.Write(ev.Data)
		_ = s.SendCredit(safeUint32(len(ev.Data)))
		rt.bumpAttachQuiet()
		rt.armSyncWatchdogIfNeeded()
		if rt.visible.Load() || rt.vt.ConsumeBell() {
			rt.app.loop.markFrameDirty()
		}
	case ship.FrameResize:
		cols, rows := ev.Cols, ev.Rows
		if cols == 0 || rows == 0 {
			return
		}
		rt.app.loop.post(func() {
			rt.syncRemoteSize(cols, rows)
		})
	case ship.FrameClose:
		reason := ev.Reason
		rt.app.loop.post(func() {
			rt.releaseAttachHold()
			if reason == "" && rt.machine != "" {
				rt.app.sync.fetchMachines()
			}
			rt.app.loop.markFrameDirty()
		})
	}
}

func (rt *paneRuntime) pruneSentResizes(now time.Time) {
	kept := rt.sentResizes[:0]
	for _, ent := range rt.sentResizes {
		if now.Sub(ent.at) <= ownResizeEchoWindow {
			kept = append(kept, ent)
		}
	}
	rt.sentResizes = kept
}

func (rt *paneRuntime) recordSentResize(cols, rows int) uint64 {
	now := time.Now()
	rt.pruneSentResizes(now)
	rt.nextResizeSeq++
	seq := rt.nextResizeSeq
	rt.sentResizes = append(rt.sentResizes, sentResize{cols: cols, rows: rows, seq: seq, at: now})
	if len(rt.sentResizes) > maxSentResizes {
		rt.sentResizes = rt.sentResizes[len(rt.sentResizes)-maxSentResizes:]
	}
	return seq
}

func (rt *paneRuntime) refreshSentResizeAt(seq uint64) {
	now := time.Now()
	for i := len(rt.sentResizes) - 1; i >= 0; i-- {
		if rt.sentResizes[i].seq == seq {
			rt.sentResizes[i].at = now
			return
		}
	}
}

func (rt *paneRuntime) latestSentResize() (cols, rows int, ok bool) {
	if len(rt.sentResizes) == 0 {
		return 0, 0, false
	}
	last := rt.sentResizes[len(rt.sentResizes)-1]
	return last.cols, last.rows, true
}

func (rt *paneRuntime) consumeSentResize(cols, rows int, now time.Time) (sentResize, bool) {
	for idx := range rt.sentResizes {
		ent := rt.sentResizes[idx]
		if now.Sub(ent.at) > ownResizeEchoWindow {
			continue
		}
		if ent.cols == cols && ent.rows == rows {
			if idx < len(rt.sentResizes)-1 {
				rt.sentResizes = append(rt.sentResizes[:0], rt.sentResizes[idx+1:]...)
			} else {
				rt.sentResizes = append(rt.sentResizes[:0], rt.sentResizes[idx:]...)
			}
			return ent, true
		}
	}
	return sentResize{}, false
}

// syncRemoteSize aligns PaneVT to an authoritative size reported by a 'size'
// event or FrameResize without echoing s.Resize back (which would loop).
func (rt *paneRuntime) syncRemoteSize(cols, rows uint16) {
	ic, ir := int(cols), int(rows)
	if ic <= 0 || ir <= 0 {
		return
	}
	if ent, ok := rt.consumeSentResize(ic, ir, time.Now()); ok {
		if ent.seq < rt.nextResizeSeq {
			// Stale echo for an earlier step while a newer resize is already in flight.
			return
		}
		rt.stopPendingAltTimer()
		rt.applyAuthoritativeSize(ic, ir)
		return
	}
	rt.stopPendingAltTimer()
	rt.ownedByOther = true
	rt.sentResizes = rt.sentResizes[:0]
	rt.app.sync.remoteSizeYielded = true
	rt.applyAuthoritativeSize(ic, ir)
}

func (rt *paneRuntime) applyAuthoritativeSize(ic, ir int) {
	if curW, curH := rt.vt.Size(); curW != ic || curH != ir {
		rt.vt.FreezeForResize()
		rt.vt.ResizeWithFreeze(ic, ir)
		rt.armFreezeWatchdog()
		if rt.visible.Load() {
			rt.app.loop.markFrameDirty()
		}
	}
	rt.lastCols = ic
	rt.lastRows = ir
}

func (rt *paneRuntime) stopPendingAltTimer() {
	rt.mu.Lock()
	stopTimer(rt.pendingAltTimer)
	rt.pendingAltTimer = nil
	rt.mu.Unlock()
}

func (rt *paneRuntime) armPendingAltResize(cols, rows int) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
		return
	}
	stopTimer(rt.pendingAltTimer)
	rt.pendingAltTimer = time.AfterFunc(altResizeFallbackDelay, func() {
		rt.mu.Lock()
		rt.pendingAltTimer = nil
		closed := rt.closed
		rt.mu.Unlock()
		if closed {
			return
		}
		rt.app.loop.post(func() {
			if rt.isClosed() || rt.lastCols != cols || rt.lastRows != rows {
				return
			}
			if w, h := rt.vt.Size(); w != cols || h != rows {
				rt.vt.ResizeWithFreeze(cols, rows)
				if rt.visible.Load() {
					rt.app.loop.markFrameDirty()
				}
			}
		})
	})
}

func (rt *paneRuntime) isClosed() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.closed
}

func (rt *paneRuntime) armAttachTimers() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
		return
	}
	rt.quietTimer = time.AfterFunc(attachQuietDelay, rt.releaseAttachHold)
	rt.capTimer = time.AfterFunc(attachCapDelay, rt.releaseAttachHold)
}

func (rt *paneRuntime) bumpAttachQuiet() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.attachHeld || rt.closed {
		return
	}
	if rt.quietTimer != nil {
		rt.quietTimer.Reset(attachQuietDelay)
	}
}

func (rt *paneRuntime) releaseAttachHold() {
	rt.mu.Lock()
	if !rt.attachHeld {
		rt.mu.Unlock()
		return
	}
	rt.attachHeld = false
	stopTimer(rt.quietTimer)
	rt.quietTimer = nil
	stopTimer(rt.capTimer)
	rt.capTimer = nil
	rt.mu.Unlock()
	rt.vt.UnfreezeViewport()
	if rt.visible.Load() {
		rt.app.loop.markFrameDirty()
	}
}

func (rt *paneRuntime) armSyncWatchdogIfNeeded() {
	if !rt.vt.SyncActive() {
		rt.mu.Lock()
		stopTimer(rt.syncTimer)
		rt.syncTimer = nil
		rt.mu.Unlock()
		return
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed || rt.syncTimer != nil {
		return
	}
	rt.syncTimer = time.AfterFunc(syncTimeoutDelay, func() {
		rt.mu.Lock()
		rt.syncTimer = nil
		closed := rt.closed
		rt.mu.Unlock()
		if closed {
			return
		}
		if rt.vt.ExpireTimers() {
			rt.app.loop.markFrameDirty()
		}
	})
}

func (rt *paneRuntime) armFreezeWatchdog() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
		return
	}
	if rt.vt.IsCollapseHolding() && rt.freezeTimer != nil {
		return
	}
	stopTimer(rt.freezeTimer)
	rt.freezeTimer = time.AfterFunc(freezeWatchdogDelay, func() {
		rt.mu.Lock()
		rt.freezeTimer = nil
		closed := rt.closed
		rt.mu.Unlock()
		if closed {
			return
		}
		if rt.vt.ExpireTimers() {
			rt.app.loop.markFrameDirty()
		}
		if rt.vt.IsFrozen() {
			rt.armFreezeWatchdog()
		}
	})
}

func (rt *paneRuntime) resizeIfNeeded(cols, rows int, sendRemote bool) {
	if cols <= 0 || rows <= 0 {
		return
	}
	canOwnSize := rt.app.comp.outerFocused || (!rt.ownedByOther && !rt.app.sync.remoteSizeYielded)
	if !canOwnSize {
		return
	}
	isAlt := rt.vt.IsAltScreen()
	if !isAlt {
		w, h := rt.vt.Size()
		if cols != rt.lastCols || rows != rt.lastRows || w != cols || h != rows {
			rt.lastCols = cols
			rt.lastRows = rows
			rt.stopPendingAltTimer()
			rt.vt.FreezeForResize()
			rt.vt.ResizeWithFreeze(cols, rows)
			rt.armFreezeWatchdog()
		}
	} else if cols != rt.lastCols || rows != rt.lastRows {
		rt.lastCols = cols
		rt.lastRows = rows
		rt.vt.FreezeForPendingResize(cols, rows)
		rt.armFreezeWatchdog()
	}
	if !sendRemote {
		return
	}
	rt.sendRemoteResizeIfNeeded(cols, rows, isAlt)
}

func (rt *paneRuntime) sendRemoteResizeIfNeeded(cols, rows int, isAlt bool) {
	lastC, lastR, hasLast := rt.latestSentResize()
	if !hasLast || cols != lastC || rows != lastR || rt.ownedByOther {
		if s := rt.getStream(); s != nil {
			_ = s.Resize(safeUint16(cols), safeUint16(rows))
			rt.recordSentResize(cols, rows)
			rt.ownedByOther = false
			if rt.app.comp.outerFocused {
				rt.app.sync.remoteSizeYielded = false
			}
		}
	}
	if isAlt {
		if w, h := rt.vt.Size(); w != cols || h != rows {
			rt.vt.FreezeForPendingResize(cols, rows)
			rt.armFreezeWatchdog()
			rt.armPendingAltResize(cols, rows)
		}
	}
}

func (rt *paneRuntime) sendInput(data []byte) {
	if len(data) == 0 {
		return
	}
	if s := rt.getStream(); s != nil {
		_ = s.SendInput(data)
	}
}

func (rt *paneRuntime) close() {
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		return
	}
	rt.closed = true
	s := rt.stream
	rt.stream = nil
	stopTimer(rt.syncTimer)
	rt.syncTimer = nil
	stopTimer(rt.freezeTimer)
	rt.freezeTimer = nil
	stopTimer(rt.pendingAltTimer)
	rt.pendingAltTimer = nil
	stopTimer(rt.quietTimer)
	rt.quietTimer = nil
	stopTimer(rt.capTimer)
	rt.capTimer = nil
	rt.mu.Unlock()

	if s != nil {
		_ = s.Close()
	}
	_ = rt.vt.Close()
	rt.app.comp.gfx.releaseOwner(rt.vt)
}

func (a *App) syncPaneSizes() {
	a.syncPaneSizesMode(true)
}

func (a *App) syncPaneSizesMode(sendRemoteNow bool) {
	paneArea := a.panels.drawer.unzoomedPaneArea()
	if paneArea.Empty() {
		return
	}
	if a.isMobile() {
		tiles, _, _ := a.activeMobileTiles(paneArea)
		for _, tp := range tiles {
			rt := a.runtimes[tp.TerminalAddr]
			if rt == nil || rt.isRefused() {
				continue
			}
			_, inner := paneCardInner(toUVRect(tp.Rect), false)
			rt.resizeIfNeeded(inner.Dx(), inner.Dy(), sendRemoteNow)
		}
		return
	}
	tiles, _ := a.session.SolveActiveTabSeam(toShipRect(paneArea))
	_, stackHeaders := buildStackGroups(tiles)
	for _, tp := range tiles {
		rt := a.runtimes[tp.TerminalAddr]
		if rt == nil || rt.isRefused() {
			continue
		}
		_, inner := paneCardInner(toUVRect(tp.Rect), stackHeaders[tp.NodeID])
		rt.resizeIfNeeded(inner.Dx(), inner.Dy(), sendRemoteNow)
	}
}

func (a *App) reclaimOwnedSizes() {
	a.sync.remoteSizeYielded = false
	for _, rt := range a.runtimes {
		rt.ownedByOther = false
	}
}

func (a *App) desiredPaneSize(addr string) (cols, rows int) {
	paneArea := a.panels.drawer.unzoomedPaneArea()
	if a.isMobile() {
		tiles, _, _ := a.activeMobileTiles(paneArea)
		for _, tp := range tiles {
			if tp.TerminalAddr == addr {
				_, inner := paneCardInner(toUVRect(tp.Rect), false)
				return max(1, inner.Dx()), max(1, inner.Dy())
			}
		}
		_, inner := paneCardInner(paneArea, false)
		return max(1, inner.Dx()), max(1, inner.Dy())
	}
	tiles, _ := a.session.SolveActiveTabSeam(toShipRect(paneArea))
	_, stackHeaders := buildStackGroups(tiles)
	for _, tp := range tiles {
		if tp.TerminalAddr == addr {
			_, inner := paneCardInner(toUVRect(tp.Rect), stackHeaders[tp.NodeID])
			return max(1, inner.Dx()), max(1, inner.Dy())
		}
	}
	_, inner := paneCardInner(paneArea, false)
	return max(1, inner.Dx()), max(1, inner.Dy())
}

func safeUint16(v int) uint16 {
	if v <= 0 {
		return 0
	}
	if v > 0xffff {
		return 0xffff
	}
	return uint16(v)
}

func safeUint32(v int) uint32 {
	if v <= 0 {
		return 0
	}
	if uint64(v) > 0xffffffff {
		return 0xffffffff
	}
	return uint32(v)
}
