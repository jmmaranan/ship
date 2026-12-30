package vt

import (
	"strings"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
)

const (
	postResizeWindow     = 1500 * time.Millisecond
	pendingResizeMaxWait = 250 * time.Millisecond
	denseRowThreshold    = 10
)

type freezeSnapshot struct {
	cols     int
	rows     int
	cells    []uv.Cell
	cursor   CursorState
	graphics *GraphicsSnapshot
}

type sbGuardState struct {
	// Post-resize CSI 3 J primary-screen scrollback preservation (#70).
	hasPreED2         bool
	preED2SBLen       int
	absorbNextED2     bool
	ed2BeforeLen      int
	sawED3            bool
	csi3JActive       bool
	preservedSBCount  int
	minGuardCols      int
	clearAt           time.Time
	preClearSB        int
	preClearScreen    int
	unClearedScreen   int
	origTotal         int
	tailMatched       bool
	checkedSig0       string
	lastCheckHasScr   bool
	lastCheckSBPushed int
	unprovenPushed    int
	sbTrimmed         uint64
}

type freezeState struct {
	active        bool
	snap          freezeSnapshot
	attachHold    bool
	pendingTarget bool
	pendingCols   int
	pendingRows   int
	pendingUntil  time.Time
	resizeUntil   time.Time
	sbGuardUntil  time.Time
	priorTextRows int
	collapseHold  bool
	inPaintState  bool
	sawPaintWrite bool
	syncOpenedAt  time.Time
	sb            sbGuardState
}

func (p *PaneVT) nowTime() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *PaneVT) isSyncActiveLocked() bool {
	if p.freeze.syncOpenedAt.IsZero() {
		return false
	}
	return p.nowTime().Sub(p.freeze.syncOpenedAt) < cvt.SyncTimeout
}

func (p *PaneVT) onSyncModeChangedLocked(on bool) {
	if on {
		if !p.isSyncActiveLocked() {
			p.freeze.syncOpenedAt = p.nowTime()
			p.gfx.beginSyncSnapshot()
		}
		return
	}
	p.freeze.syncOpenedAt = time.Time{}
	p.gfx.endSyncSnapshot()
}

// IsFrozen reports whether a viewport freeze snapshot or attach hold is active.
func (p *PaneVT) IsFrozen() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.freeze.active
}

// IsCollapseHolding reports whether post-resize Ink/React collapse protection is holding a snapshot.
func (p *PaneVT) IsCollapseHolding() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.freeze.collapseHold
}

// SyncActive reports whether a DEC Mode 2026 synchronized update is currently open.
func (p *PaneVT) SyncActive() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.isSyncActiveLocked()
}

// ExpireTimers closes timed-out DEC Mode 2026 sync state (>= cvt.SyncTimeout)
// and advances post-resize freeze evaluation without prematurely breaking an
// active 1500ms collapse hold. Returns true if visible state changed.
func (p *PaneVT) ExpireTimers() bool {
	p.mu.Lock()
	changed := false
	now := p.nowTime()
	if !p.freeze.syncOpenedAt.IsZero() && now.Sub(p.freeze.syncOpenedAt) >= cvt.SyncTimeout {
		p.freeze.syncOpenedAt = time.Time{}
		p.gfx.endSyncSnapshot()
		p.flushSyncClusterCarryLocked()
		_, _ = p.emu.WriteString("\x1b[?2026l")
		p.evaluateFreezeAfterWriteLocked()
		changed = true
	}
	if p.freeze.active && !p.freeze.attachHold && !p.freeze.resizeUntil.IsZero() && !now.Before(p.freeze.resizeUntil) {
		p.releaseFreezeLocked()
		changed = true
	}
	batches, replies := p.gfx.drainPending()
	sink := p.gfx.sink
	replyFn := p.gfx.replyFn
	if changed {
		p.renderGen.Add(1)
	}
	p.mu.Unlock()
	flushDeferredGraphics(sink, replyFn, batches, replies)
	return changed
}

// FreezeViewport snapshots the current non-empty visible grid.
func (p *PaneVT) FreezeViewport() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.captureFreezeLocked()
}

// FreezeForResize snapshots the visible grid and arms post-resize collapse protection.
func (p *PaneVT) FreezeForResize() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	ok := p.captureFreezeLocked()
	p.armPostResizeLocked(ok)
	return ok
}

// FreezeForPendingResize snapshots the visible grid while an outbound Stream.Resize is in flight.
func (p *PaneVT) FreezeForPendingResize(targetCols, targetRows int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	ok := p.captureFreezeLocked()
	if p.emu.Width() != targetCols || p.emu.Height() != targetRows {
		now := p.nowTime()
		p.freeze.pendingTarget = true
		p.freeze.pendingCols = targetCols
		p.freeze.pendingRows = targetRows
		p.freeze.pendingUntil = now.Add(pendingResizeMaxWait)
	} else {
		p.freeze.pendingTarget = false
	}
	p.armPostResizeLocked(ok)
	return ok
}

func (p *PaneVT) armPostResizeLocked(captured bool) {
	now := p.nowTime()
	continuing := !p.freeze.resizeUntil.IsZero() && !now.After(p.freeze.resizeUntil)
	until := now.Add(postResizeWindow)
	if !p.freeze.collapseHold || !continuing {
		p.freeze.resizeUntil = until
	}
	p.freeze.sbGuardUntil = until
	if p.freeze.sb.minGuardCols == 0 {
		p.freeze.sb.minGuardCols = p.emu.Width()
	} else {
		p.freeze.sb.minGuardCols = min(p.freeze.sb.minGuardCols, p.emu.Width())
	}
	if captured {
		rows := countTextRows(p.freeze.snap.cells, p.freeze.snap.cols, p.freeze.snap.rows)
		if continuing {
			p.freeze.priorTextRows = max(p.freeze.priorTextRows, rows)
		} else {
			p.freeze.priorTextRows = rows
		}
	}
}

// BeginAttachHold holds the viewport blank while initial attach history replays.
func (p *PaneVT) BeginAttachHold() {
	p.mu.Lock()
	defer p.mu.Unlock()
	w, h := p.emu.Width(), p.emu.Height()
	p.freeze.active = true
	p.freeze.attachHold = true
	p.freeze.collapseHold = false
	p.freeze.snap = freezeSnapshot{cols: w, rows: h, cells: make([]uv.Cell, w*h)}
}

// FlushSync releases any active freeze/hold snapshot, closes timed-out Mode 2026
// sync state, and advances RenderGen.
func (p *PaneVT) FlushSync() bool {
	p.mu.Lock()
	hadFreeze := p.freeze.active || p.freeze.attachHold || p.freeze.collapseHold || p.freeze.pendingTarget
	syncTimedOut := false
	if !p.freeze.syncOpenedAt.IsZero() && p.nowTime().Sub(p.freeze.syncOpenedAt) >= cvt.SyncTimeout {
		syncTimedOut = true
		p.freeze.syncOpenedAt = time.Time{}
		p.gfx.endSyncSnapshot()
		p.flushSyncClusterCarryLocked()
		_, _ = p.emu.WriteString("\x1b[?2026l")
		p.evaluateFreezeAfterWriteLocked()
	}
	changed := p.unfreezeLocked()
	batches, replies := p.gfx.drainPending()
	sink := p.gfx.sink
	replyFn := p.gfx.replyFn
	if (hadFreeze || syncTimedOut) && !changed {
		p.renderGen.Add(1)
		p.mu.Unlock()
		flushDeferredGraphics(sink, replyFn, batches, replies)
		return true
	}
	p.mu.Unlock()
	flushDeferredGraphics(sink, replyFn, batches, replies)
	return changed
}

// UnfreezeViewport clears any active freeze, attach hold, or collapse hold.
func (p *PaneVT) UnfreezeViewport() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.isSyncActiveLocked() {
		p.flushSyncClusterCarryLocked()
	}
	return p.unfreezeLocked()
}

func (p *PaneVT) unfreezeLocked() bool {
	changed := p.freeze.active || p.freeze.attachHold || p.freeze.collapseHold || p.freeze.pendingTarget
	p.freeze.active = false
	p.freeze.attachHold = false
	p.freeze.collapseHold = false
	p.freeze.pendingTarget = false
	p.freeze.priorTextRows = 0
	p.freeze.snap.cells = nil
	p.freeze.snap.graphics = nil
	if changed {
		p.renderGen.Add(1)
	}
	return changed
}

func (p *PaneVT) captureFreezeLocked() bool {
	if p.freeze.active && !p.freeze.attachHold && !p.freeze.resizeUntil.IsZero() && !p.nowTime().Before(p.freeze.resizeUntil) {
		p.releaseFreezeLocked()
	}
	// Never overwrite a good pre-collapse snapshot with an intermediate collapsed prompt
	// during multi-step window drags.
	if p.freeze.active && !p.freeze.attachHold && p.freeze.snap.cells != nil {
		if p.freeze.collapseHold || p.isCollapsedRedraw(p.countLiveTextRowsLocked()) {
			return true
		}
	}
	return p.refreshFreezeSnapFromLiveLocked()
}

func (p *PaneVT) refreshFreezeSnapFromLiveLocked() bool {
	w, h := p.emu.Width(), p.emu.Height()
	if w <= 0 || h <= 0 {
		return false
	}
	cells := make([]uv.Cell, w*h)
	offset := p.emu.ScrollOffset()
	sbLen := p.emu.ScrollbackLen()
	sb := p.emu.Scrollback()
	nonEmpty := false
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c, hasText := p.captureCellLocked(sb, sbLen, offset, x, y)
			cells[y*w+x] = c
			if hasText {
				nonEmpty = true
			}
		}
	}
	if !nonEmpty {
		return false
	}
	p.freeze.active = true
	p.freeze.attachHold = false
	p.freeze.snap = freezeSnapshot{
		cols:     w,
		rows:     h,
		cells:    cells,
		cursor:   p.projectLiveCursorLocked(),
		graphics: p.graphicsSnapshotLocked(),
	}
	return true
}

func (p *PaneVT) captureCellLocked(sb *cvt.Scrollback, sbLen, offset, x, y int) (uv.Cell, bool) {
	row := y - offset
	var c uv.Cell
	if row < 0 {
		line := sb.Line(sbLen + row)
		if x < len(line) {
			c = line[x]
		}
	} else if lc := p.emu.CellAt(x, row); lc != nil {
		c = *lc
	}
	return c, strings.TrimSpace(c.Content) != ""
}

func (p *PaneVT) evaluateFreezeAfterWriteLocked() {
	if p.isSyncActiveLocked() {
		return
	}
	p.reconcilePreservedScrollbackLocked()
	if !p.freeze.active {
		return
	}
	if p.freeze.attachHold || p.freeze.inPaintState || p.freeze.sawPaintWrite {
		return
	}
	now := p.nowTime()
	if p.freeze.pendingTarget {
		if now.Before(p.freeze.pendingUntil) &&
			(p.emu.Width() != p.freeze.pendingCols || p.emu.Height() != p.freeze.pendingRows) {
			return
		}
		p.freeze.pendingTarget = false
	}
	if p.freeze.resizeUntil.IsZero() {
		return
	}
	if now.After(p.freeze.resizeUntil) {
		p.releaseFreezeLocked()
		return
	}
	liveRows := p.countLiveTextRowsLocked()
	if p.isCollapsedRedraw(liveRows) {
		p.freeze.collapseHold = true
		return
	}
	p.releaseFreezeLocked()
}

func (p *PaneVT) releaseFreezeLocked() {
	p.freeze.active = false
	p.freeze.collapseHold = false
	p.freeze.pendingTarget = false
	p.freeze.priorTextRows = 0
	p.freeze.resizeUntil = time.Time{}
	p.freeze.snap.cells = nil
	p.freeze.snap.graphics = nil
}

func (p *PaneVT) isCollapsedRedraw(liveRows int) bool {
	if p.freeze.priorTextRows < denseRowThreshold {
		return false
	}
	h := p.emu.Height()
	if h < 12 || liveRows >= h-1 {
		return false
	}
	tinyCap := max(8, h/5)
	ratioCap := max(1, p.freeze.priorTextRows/5)
	return liveRows <= min(tinyCap, ratioCap) || liveRows == 0
}

func (p *PaneVT) countLiveTextRowsLocked() int {
	w, h := p.emu.Width(), p.emu.Height()
	count := 0
	for y := 0; y < h; y++ {
		if p.rowHasTextLocked(w, y) {
			count++
		}
	}
	return count
}

func (p *PaneVT) rowHasTextLocked(w, y int) bool {
	for x := 0; x < w; x++ {
		if c := p.emu.CellAt(x, y); c != nil && strings.TrimSpace(c.Content) != "" {
			return true
		}
	}
	return false
}

func countTextRows(cells []uv.Cell, cols, rows int) int {
	count := 0
	for y := 0; y < rows; y++ {
		row := cells[y*cols : (y+1)*cols]
		for x := range row {
			if strings.TrimSpace(row[x].Content) != "" {
				count++
				break
			}
		}
	}
	return count
}

func (p *PaneVT) projectLiveCursorLocked() CursorState {
	pos := p.emu.CursorPosition()
	style, blink := p.emu.CursorStyle()
	offset := p.emu.ScrollOffset()
	vis := !p.emu.CursorHidden() && offset == 0
	return CursorState{
		X:       pos.X,
		Y:       pos.Y + offset,
		Visible: vis,
		Shape:   mapCursorStyle(style),
		Blink:   blink,
		Color:   p.emu.CursorColor(),
	}
}

func mapCursorStyle(s cvt.CursorStyle) uv.CursorShape {
	switch s {
	case cvt.CursorUnderline:
		return uv.CursorUnderline
	case cvt.CursorBar:
		return uv.CursorBar
	default:
		return uv.CursorBlock
	}
}
