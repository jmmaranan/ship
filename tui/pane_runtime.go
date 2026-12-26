package tui

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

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
	visible         atomic.Bool
	syncTimer       *time.Timer
	freezeTimer     *time.Timer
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
	disp := envDisplay(&app.pal, 8, 16)
	rt := &paneRuntime{
		addr:     addr,
		machine:  machine,
		app:      app,
		lastCols: cols,
		lastRows: rows,
	}
	// Construct with KittyGraphics=false until outer host t=d probe confirms support.
	gfxOn := app.cfg.KittyGraphics && app.gfx.isConfirmed()
	paneVT := vt.New(vt.Options{
		Cols:            cols,
		Rows:            rows,
		ScrollbackLines: app.cfg.ScrollbackLines,
		KittyGraphics:   gfxOn,
		CellPxW:         8,
		CellPxH:         16,
		Palette:         &app.pal,
		Display:         &disp,
	})
	rt.vt = paneVT
	if gfxOn {
		paneVT.SetGraphicsConfig(true, paneGraphicsSink{hg: app.gfx, addr: addr, pane: paneVT})
		if app.gfx.isShmConfirmed() && machine == "" {
			paneVT.SetGraphicsShmEnabled(true)
		}
	}
	paneVT.BeginAttachHold()
	rt.attachHeld = true
	rt.armAttachTimers()
	return rt
}

func (a *App) attachTerminal(addr string, resumed bool) {
	cols, rows := a.desiredPaneSize(addr)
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
	disp := envDisplay(&a.pal, 8, 16)
	req := ship.AttachRequest{
		Terminal:            addr,
		Caller:              a.opts.Caller,
		ResizeNotifications: true,
		History:             safeUint32(a.cfg.ScrollbackLines),
		Cols:                safeUint16(cols),
		Rows:                safeUint16(rows),
		Display:             &disp,
		Resumed:             resumed,
	}
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		a.runAttachStream(ctx, client, rt, addr, cols, rows, &req)
	})
}

func (a *App) runAttachStream(
	ctx context.Context,
	client ship.CoreClient,
	rt *paneRuntime,
	addr string,
	cols, rows int,
	req *ship.AttachRequest,
) {
	stream, err := client.Attach(ctx, *req)
	if err != nil {
		rt.endAttach(ship.IsErrorKind(err, ship.ErrRefused))
		a.post(func() {
			rt.releaseAttachHold()
			if !ship.IsErrorKind(err, ship.ErrRefused) {
				a.scheduleReattach(rt)
			}
			a.markFrameDirty()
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
	a.post(func() {
		if !a.outerFocused || rt.getStream() != stream {
			return
		}
		curCols, curRows := a.desiredPaneSize(addr)
		if curCols > 0 && curRows > 0 && (curCols != cols || curRows != rows) {
			_ = stream.Resize(safeUint16(curCols), safeUint16(curRows))
			rt.resizeIfNeeded(curCols, curRows, false)
		}
	})
	rt.pumpStream(ctx, stream)
	rt.clearStreamIf(stream)
	if ctx.Err() == nil {
		a.post(func() {
			a.scheduleReattach(rt)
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
			rt.app.markFrameDirty()
		}
	case ship.FrameResize:
		cols, rows := ev.Cols, ev.Rows
		if cols == 0 || rows == 0 {
			return
		}
		rt.app.post(func() {
			rt.syncRemoteSize(cols, rows)
		})
	case ship.FrameClose:
		reason := ev.Reason
		rt.app.post(func() {
			rt.releaseAttachHold()
			if reason == "" && rt.machine != "" {
				rt.app.fetchMachines()
			}
			rt.app.markFrameDirty()
		})
	}
}

// syncRemoteSize aligns PaneVT to an authoritative size reported by a 'size'
// event or FrameResize without echoing s.Resize back (which would loop).
func (rt *paneRuntime) syncRemoteSize(cols, rows uint16) {
	ic, ir := int(cols), int(rows)
	if ic <= 0 || ir <= 0 {
		return
	}
	curW, curH := rt.vt.Size()
	if curW == ic && curH == ir {
		return
	}
	rt.vt.FreezeForResize()
	rt.vt.ResizeWithFreeze(ic, ir)
	rt.lastCols = ic
	rt.lastRows = ir
	rt.app.remoteSizeYielded = true
	rt.armFreezeWatchdog()
	if rt.visible.Load() {
		rt.app.markFrameDirty()
	}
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
		rt.app.markFrameDirty()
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
			rt.app.markFrameDirty()
		}
	})
}

func (rt *paneRuntime) armFreezeWatchdog() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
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
			rt.app.markFrameDirty()
		}
	})
}

func (rt *paneRuntime) resizeIfNeeded(cols, rows int, sendRemote bool) {
	if cols <= 0 || rows <= 0 || (cols == rt.lastCols && rows == rt.lastRows) {
		return
	}
	rt.lastCols = cols
	rt.lastRows = rows
	rt.vt.FreezeForPendingResize(cols, rows)
	rt.vt.ResizeWithFreeze(cols, rows)
	rt.armFreezeWatchdog()
	if sendRemote {
		if s := rt.getStream(); s != nil {
			_ = s.Resize(safeUint16(cols), safeUint16(rows))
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
	stopTimer(rt.quietTimer)
	rt.quietTimer = nil
	stopTimer(rt.capTimer)
	rt.capTimer = nil
	rt.mu.Unlock()

	if s != nil {
		_ = s.Close()
	}
	_ = rt.vt.Close()
	rt.app.gfx.releaseOwner(rt.vt)
}

func (a *App) syncPaneSizes() {
	if !a.outerFocused {
		return
	}
	full := uv.Rect(0, 0, a.width, a.height)
	_, _, paneArea := splitOuterViewport(full, a.cfg.SidebarVisible, a.cfg.SidebarWidth)
	tiles, _ := a.session.SolveActiveTab(toShipRect(paneArea), 1)
	_, stackHeaders := buildStackGroups(tiles)
	for _, tp := range tiles {
		rt := a.runtimes[tp.TerminalAddr]
		if rt == nil || rt.isRefused() {
			continue
		}
		_, inner := paneHeaderAndInner(toUVRect(tp.Rect), stackHeaders[tp.NodeID])
		rt.resizeIfNeeded(inner.Dx(), inner.Dy(), a.outerFocused)
	}
}

func (a *App) desiredPaneSize(addr string) (cols, rows int) {
	full := uv.Rect(0, 0, a.width, a.height)
	_, _, paneArea := splitOuterViewport(full, a.cfg.SidebarVisible, a.cfg.SidebarWidth)
	tiles, _ := a.session.SolveActiveTab(toShipRect(paneArea), 1)
	_, stackHeaders := buildStackGroups(tiles)
	for _, tp := range tiles {
		if tp.TerminalAddr == addr {
			_, inner := paneHeaderAndInner(toUVRect(tp.Rect), stackHeaders[tp.NodeID])
			return max(1, inner.Dx()), max(1, inner.Dy())
		}
	}
	return max(1, paneArea.Dx()), max(1, paneArea.Dy()-1)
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
