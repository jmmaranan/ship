package vt

import (
	"io"
	"sync"
	"sync/atomic"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	// DefaultCols is the fallback pane width when Options.Cols <= 0.
	DefaultCols = 80
	// DefaultRows is the fallback pane height when Options.Rows <= 0.
	DefaultRows = 24
	// DefaultScrollbackLines is the fallback scrollback history length.
	DefaultScrollbackLines = 10000
	// DefaultCellPxW is the fallback cell pixel width.
	DefaultCellPxW uint32 = 8
	// DefaultCellPxH is the fallback cell pixel height.
	DefaultCellPxH uint32 = 16

	writeChunkBytes = 4096
)

// Options configures a new PaneVT instance.
type Options struct {
	Cols            int
	Rows            int
	ScrollbackLines int
	KittyGraphics   bool
	CellPxW         uint32
	CellPxH         uint32
	GraphicsSink    GraphicsSink
	Palette         *ship.Palette
	Display         *ship.Display
	Now             func() time.Time
}

// PaneVT wraps charm.land/cvt's Emulator directly under mu with eager reply
// draining, viewport freeze guards, multi-byte UTF-8 REP filtering, link/search
// scanning, and Kitty graphics virtualization.
type PaneVT struct {
	mu  sync.RWMutex
	emu *cvt.Emulator
	now func() time.Time

	modes   *inputModes
	rep     repFilter
	gfx     *kittyGraphics
	freeze  freezeState
	paint   paintScanner
	replies *replyQueue
	sbMax   int

	cellPxW atomic.Uint32
	cellPxH atomic.Uint32

	contentGen atomic.Uint64
	renderGen  atomic.Uint64
	bellFlag   atomic.Bool
	altScreen  atomic.Bool

	title string
	cwd   string

	sel              selectionState
	search           searchCache
	escState         escScanState
	utf8Carry        []byte
	csiCarry         []byte
	syncClusterCarry []byte
	lastPrint        lastPrintState
	altPhantom       bool
	sbTrimmedInChunk bool

	closed    atomic.Bool
	closeOnce sync.Once
}

// New constructs a PaneVT configured with opts.
func New(opts Options) *PaneVT { //nolint:gocritic // hugeParam: public constructor signature specified in specs/004-vt-engine/spec.md
	cols := max(opts.Cols, 1)
	if opts.Cols <= 0 {
		cols = DefaultCols
	}
	rows := max(opts.Rows, 1)
	if opts.Rows <= 0 {
		rows = DefaultRows
	}
	sbLines := opts.ScrollbackLines
	if sbLines <= 0 {
		sbLines = DefaultScrollbackLines
	}
	pxW := opts.CellPxW
	if pxW == 0 {
		pxW = DefaultCellPxW
	}
	pxH := opts.CellPxH
	if pxH == 0 {
		pxH = DefaultCellPxH
	}

	emu := cvt.NewEmulator(cols, rows)
	emu.SetScrollbackSize(sbLines)
	emu.SetCellSize(int(pxW), int(pxH))

	p := &PaneVT{
		emu:     emu,
		now:     opts.Now,
		modes:   newInputModes(),
		rep:     newRepFilter(cols * rows),
		replies: newReplyQueue(),
		sbMax:   sbLines,
	}
	p.cellPxW.Store(pxW)
	p.cellPxH.Store(pxH)
	p.gfx = newKittyGraphics(opts.KittyGraphics, opts.GraphicsSink, p.cellPxW.Load, p.cellPxH.Load)
	p.gfx.margins[0].reset(cols, rows)
	p.gfx.margins[1].reset(cols, rows)

	p.registerCallbacks()
	p.modes.registerHooks(emu)
	p.gfx.registerDirectHooks(emu)
	emu.RegisterCsiHandler('J', func(params ansi.Params) bool {
		mode, _, _ := params.Param(0, 0)
		return p.handleEDLocked(mode)
	})
	emu.RegisterCsiHandler('b', func(params ansi.Params) bool { return p.rep.limitRepeat(params) })
	emu.RegisterApcHandler(func(data []byte) bool {
		return p.gfx.handleApc(emu, data)
	})

	if opts.Palette != nil {
		p.ApplyPalette(opts.Palette)
	}
	if opts.Display != nil {
		p.ApplyDisplay(*opts.Display)
	}
	p.startPipeReader()
	return p
}

func (p *PaneVT) startPipeReader() {
	go func() {
		defer close(p.replies.pipeDone)
		buf := make([]byte, 4096)
		for {
			n, err := p.emu.Read(buf)
			if n > 0 {
				cp := make([]byte, n)
				copy(cp, buf[:n])
				p.replies.push(cp)
			}
			if err != nil {
				return
			}
		}
	}()
}

func (p *PaneVT) registerCallbacks() {
	p.emu.RegisterEscHandler('c', func() bool {
		// Only clear lastPrint/altPhantom; never wipe post-reset utf8Carry or syncClusterCarry (E1).
		p.lastPrint = lastPrintState{}
		p.altPhantom = false
		return false
	})
	p.emu.SetCallbacks(cvt.Callbacks{
		Bell: func() {
			p.bellFlag.Store(true)
		},
		Title: func(title string) {
			p.title = title
		},
		WorkingDirectory: func(cwd string) {
			p.cwd = cwd
		},
		AltScreen: func(on bool) {
			p.altScreen.Store(on)
			p.modes.setAltScreen(on)
			p.altPhantom = false
			p.lastPrint.valid = false
			if on {
				p.gfx.liveCur[1] = uv.Position{}
			} else {
				p.gfx.clearDirectOnScreen(1)
			}
		},
		CursorPosition: func(_, next uv.Position) {
			p.gfx.liveCur[activeScreenIdx(p.emu)] = next
		},
		EnableMode: func(mode ansi.Mode) {
			p.modes.setDECMode(mode, true)
			p.handleModeHookLocked(mode, true)
		},
		DisableMode: func(mode ansi.Mode) {
			p.modes.setDECMode(mode, false)
			p.handleModeHookLocked(mode, false)
		},
	})
}

func (p *PaneVT) handleModeHookLocked(mode ansi.Mode, on bool) {
	dm, ok := mode.(ansi.DECMode)
	if !ok {
		return
	}
	scr := activeScreenIdx(p.emu)
	switch dm {
	case ansi.ModeSynchronizedOutput:
		p.onSyncModeChangedLocked(on)
	case ansi.ModeLeftRightMargin:
		p.gfx.margins[scr].declrm = on
		if !on {
			p.gfx.margins[scr].left = 0
			p.gfx.margins[scr].right = p.emu.Width()
		}
	case ansi.ModeOrigin:
		p.gfx.margins[scr].origin = on
	}
}

// DisplayFromPalette converts a ship.Palette and cell pixel dimensions into ship.Display.
func DisplayFromPalette(pal *ship.Palette, cellPxW, cellPxH uint32) ship.Display {
	var d ship.Display
	if pal != nil {
		if s := colorToHex(pal.Text); s != "" {
			d.Fg = &s
		}
		if s := colorToHex(pal.Bg); s != "" {
			d.Bg = &s
		}
		if s := colorToHex(pal.Accent); s != "" {
			d.Cursor = &s
		}
	}
	if cellPxW > 0 && cellPxH > 0 {
		cell := [2]uint32{cellPxW, cellPxH}
		d.Cell = &cell
	}
	return d
}

// ApplyPalette updates default Fg/Bg/Cursor colors from pal.
func (p *PaneVT) ApplyPalette(pal *ship.Palette) {
	if pal == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if pal.Text != nil {
		p.emu.SetDefaultForegroundColor(pal.Text)
	}
	if pal.Bg != nil {
		p.emu.SetDefaultBackgroundColor(pal.Bg)
	}
	if pal.Accent != nil {
		p.emu.SetDefaultCursorColor(pal.Accent)
	}
}

// ApplyDisplay updates default Fg/Bg/Cursor colors and cell pixel size from d.
func (p *PaneVT) ApplyDisplay(d ship.Display) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d.Fg != nil {
		if c, ok := parseHexColor(*d.Fg); ok {
			p.emu.SetDefaultForegroundColor(c)
		}
	}
	if d.Bg != nil {
		if c, ok := parseHexColor(*d.Bg); ok {
			p.emu.SetDefaultBackgroundColor(c)
		}
	}
	if d.Cursor != nil {
		if c, ok := parseHexColor(*d.Cursor); ok {
			p.emu.SetDefaultCursorColor(c)
		}
	}
	if d.Cell != nil && d.Cell[0] > 0 && d.Cell[1] > 0 {
		p.cellPxW.Store(d.Cell[0])
		p.cellPxH.Store(d.Cell[1])
		p.emu.SetCellSize(int(d.Cell[0]), int(d.Cell[1]))
	}
}

// SetCellPixels updates the cell pixel dimensions reported to programs.
func (p *PaneVT) SetCellPixels(w, h uint32) {
	if w == 0 || h == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cellPxW.Store(w)
	p.cellPxH.Store(h)
	p.emu.SetCellSize(int(w), int(h))
}

// DrainReplies installs onReply to receive buffered and future automatic terminal
// query replies on a decoupled dispatcher goroutine (with zero locks held).
func (p *PaneVT) DrainReplies(onReply func([]byte)) {
	if onReply == nil || p.closed.Load() {
		return
	}
	p.replies.attach(onReply)
}

// Write processes PTY output bytes, running the streaming replacement-paint scanner,
// UTF-8 REP filter, exact scrollback/ring-eviction tracking, and deferred Kitty
// graphics/reply flushes outside p.mu.
func (p *PaneVT) Write(data []byte) (int, error) {
	origLen := len(data)
	if origLen == 0 {
		return 0, nil
	}
	if p.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	p.mu.Lock()
	input := p.prependCarriesLocked(data)
	segs := p.paint.process(input)
	p.freeze.inPaintState = p.paint.inPaint
	p.freeze.sawPaintWrite = p.paint.sawPaint
	mutated := false
	for idx := range segs {
		if p.applyPaintSegmentLocked(&segs[idx], idx == len(segs)-1) {
			mutated = true
		}
	}
	if mutated {
		p.contentGen.Add(1)
		p.evaluateFreezeAfterWriteLocked()
		if !p.freeze.active && !p.isSyncActiveLocked() {
			p.renderGen.Add(1)
		}
	}
	p.freeze.sawPaintWrite = false
	batches, replies := p.gfx.drainPending()
	sink := p.gfx.sink
	replyFn := p.gfx.replyFn
	p.mu.Unlock()

	flushDeferredGraphics(sink, replyFn, batches, replies)
	return origLen, nil
}

// WriteSyncStatus writes data and reports whether RenderGen changed.
func (p *PaneVT) WriteSyncStatus(data []byte) bool {
	before := p.renderGen.Load()
	_, _ = p.Write(data)
	return p.renderGen.Load() != before
}

func (p *PaneVT) applyPaintSegmentLocked(seg *paintSegment, isLastSeg bool) bool {
	mutated := false
	if seg.startPaint {
		p.paint.savedOffset = p.emu.ScrollOffset()
		p.paint.hasSavedOffset = true
		p.gfx.upload = kittyUploadState{}
		p.gfx.direct = nil
		p.gfx.endSyncSnapshot()
		p.clearPreservedSBLocked()
		p.resetChunkStateLocked()
	}
	if len(seg.data) > 0 {
		if seg.startPaint {
			p.gfx.inInternalReset = true
			mutated = p.writeChunkedLocked(seg.data, isLastSeg)
			p.gfx.inInternalReset = false
		} else {
			mutated = p.writeChunkedLocked(seg.data, isLastSeg)
		}
	}
	if seg.endPaint && p.paint.hasSavedOffset {
		p.paint.hasSavedOffset = false
		p.emu.SetScrollOffset(min(p.paint.savedOffset, p.emu.ScrollbackLen()))
	}
	return mutated
}

func (p *PaneVT) applyMainScreenScrollDeltasLocked(beforeLen, afterLen, userOffset, hookScrolled int, fullRegion bool) {
	pushed := afterLen
	if beforeLen > 0 {
		pushed = max(0, p.emu.ScrollOffset()-1)
	}
	var evicted int
	if !p.sbTrimmedInChunk && afterLen >= p.sbMax && beforeLen+pushed > p.sbMax {
		evicted = beforeLen + pushed - p.sbMax
	}
	p.freeze.sb.recordEviction(p.sbTrimmedInChunk, beforeLen, afterLen, hookScrolled, evicted)
	if userOffset == 0 {
		p.emu.SetScrollOffset(0)
	} else {
		p.emu.SetScrollOffset(min(userOffset+pushed, afterLen))
	}
	p.shiftPreservedSBOnEvictLocked(evicted)
	if p.sel.active && evicted > 0 {
		p.sel.r0 -= evicted
		p.sel.r1 -= evicted
		if p.sel.r1 < 0 {
			p.sel = selectionState{}
		} else if p.sel.r0 < 0 {
			p.sel.r0 = 0
		}
	}
	if extra := pushed - hookScrolled; extra > 0 && fullRegion && len(p.gfx.direct) > 0 {
		p.gfx.scrollDirectInRegion(0, 0, p.emu.Height(), 0, p.emu.Width(), -extra)
	}
}

func (sb *sbGuardState) recordEviction(trimmedInChunk bool, beforeLen, afterLen, hookScrolled, evicted int) {
	if !trimmedInChunk && hookScrolled > 0 && beforeLen+hookScrolled > afterLen {
		sb.sbTrimmed += uint64(beforeLen + hookScrolled - afterLen) //nolint:gosec // positive by guard
	} else if evicted > 0 {
		sb.sbTrimmed += uint64(evicted)
	}
}

func (p *PaneVT) writeSingleChunkLocked(chunk []byte, startEsc escScanState) {
	if len(chunk) == 0 {
		return
	}
	if p.emu.IsAltScreen() {
		p.writeAltScreenChunkLocked(chunk, startEsc)
		return
	}
	fullRegion := !p.gfx.margins[0].isNarrow(p.emu.Width(), p.emu.Height())
	userOffset := p.emu.ScrollOffset()
	beforeLen := p.emu.ScrollbackLen()
	if beforeLen > 0 {
		p.emu.SetScrollOffset(1)
	}
	p.gfx.hookScrolledUp = 0
	p.sbTrimmedInChunk = false
	_, _ = p.emu.Write(chunk)
	hookScrolled := p.gfx.hookScrolledUp
	p.gfx.hookScrolledUp = 0
	p.gfx.flushPendingCursor(p.emu)
	afterLen := p.emu.ScrollbackLen()
	if p.freeze.sb.absorbNextED2 {
		p.finishAbsorbED2Locked(afterLen)
	}
	p.applyMainScreenScrollDeltasLocked(beforeLen, afterLen, userOffset, hookScrolled, fullRegion)
}

// Resize resizes the emulator with text-anchored ScrollOffset preservation on the
// primary screen and clears any active selection when dimensions change.
func (p *PaneVT) Resize(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resizeLocked(cols, rows)
}

// ResizeWithFreeze resizes the emulator while keeping collapse protection armed.
func (p *PaneVT) ResizeWithFreeze(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	wasAlt := p.emu.IsAltScreen()
	p.resizeLocked(cols, rows)
	if !wasAlt && p.freeze.active && !p.freeze.attachHold && !p.freeze.collapseHold {
		if liveRows := p.countLiveTextRowsLocked(); liveRows > 0 && !p.isCollapsedRedraw(liveRows) {
			p.refreshFreezeSnapFromLiveLocked()
		}
	}
}

func (p *PaneVT) liveCursorLocked() uv.Position {
	scr := activeScreenIdx(p.emu)
	if !p.isSyncActiveLocked() {
		pos := p.emu.CursorPosition()
		p.gfx.liveCur[scr] = pos
		return pos
	}
	return p.gfx.liveCur[scr]
}

func (p *PaneVT) resizeLocked(cols, rows int) {
	oldW, oldH := p.emu.Width(), p.emu.Height()
	prevOffset := p.emu.ScrollOffset()
	wasAlt := p.emu.IsAltScreen()
	var targetTailLen int
	if !wasAlt && prevOffset > 0 {
		targetTailLen = len(p.emu.Text(uv.Pos(0, -prevOffset), uv.Pos(max(oldW-1, 0), max(oldH-1, 0))))
	}
	p.flushSyncClusterCarryLocked()
	p.onSyncModeChangedLocked(false)
	p.emu.Resize(cols, rows)
	active := activeScreenIdx(p.emu)
	p.gfx.liveCur[active] = p.emu.CursorPosition()
	inactive := 1 - active
	p.gfx.liveCur[inactive].X = max(0, min(p.gfx.liveCur[inactive].X, max(cols-1, 0)))
	p.gfx.liveCur[inactive].Y = max(0, min(p.gfx.liveCur[inactive].Y, max(rows-1, 0)))
	if p.freeze.pendingTarget && cols == p.freeze.pendingCols && rows == p.freeze.pendingRows {
		p.freeze.pendingTarget = false
	}
	p.rep.setMaxRepeat(cols * rows)
	p.lastPrint.valid = false
	p.altPhantom = false
	if cols != oldW || rows != oldH {
		p.sel = selectionState{}
		p.gfx.margins[0].reset(cols, rows)
		p.gfx.margins[1].reset(cols, rows)
	}
	if !wasAlt {
		// Clear preserved SB counts on Resize (pull-up reflow) while keeping sbGuardUntil armed (E4).
		p.clearPreservedSBLocked()
		p.armPostResizeLocked(false)
		if prevOffset > 0 {
			p.restoreAnchoredScrollOffsetLocked(targetTailLen, cols, rows)
		}
	}
	p.contentGen.Add(1)
	p.renderGen.Add(1)
}

func (p *PaneVT) restoreAnchoredScrollOffsetLocked(targetLen, cols, rows int) {
	sbLen := p.emu.ScrollbackLen()
	if sbLen <= 0 || targetLen <= 0 {
		return
	}
	lo, hi := 1, sbLen
	best := sbLen
	for lo <= hi {
		mid := lo + (hi-lo)/2
		curLen := len(p.emu.Text(uv.Pos(0, -mid), uv.Pos(max(cols-1, 0), max(rows-1, 0))))
		if curLen >= targetLen {
			best = mid
			hi = mid - 1
		} else {
			lo = mid + 1
		}
	}
	p.emu.SetScrollOffset(best)
}

// Close idempotently stops reply dispatching, closes cvt.Emulator before locking
// p.mu (preventing pipe-write deadlocks), waits for the internal pipe reader, and
// releases owned host Kitty graphics IDs outside p.mu.
func (p *PaneVT) Close() error {
	var err error
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		p.replies.stop()
		err = p.emu.Close()
		<-p.replies.pipeDone

		p.mu.Lock()
		p.gfx.replyFn = nil
		sink := p.gfx.sink
		p.gfx.endSyncSnapshot()
		deletes := p.gfx.releaseAll()
		p.freeze = freezeState{}
		p.resetChunkStateLocked()
		p.emu.ClearScrollback()
		p.modes.resetAll()
		p.mu.Unlock()

		flushDeferredGraphics(sink, nil, deletes, nil)
	})
	return err
}

// RenderGen returns the monotonically increasing viewport render generation.
func (p *PaneVT) RenderGen() uint64 { return p.renderGen.Load() }

// ContentGen returns the monotonically increasing terminal content generation.
func (p *PaneVT) ContentGen() uint64 { return p.contentGen.Load() }

// Size returns the current (cols, rows) of the terminal.
func (p *PaneVT) Size() (cols, rows int) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.emu.Width(), p.emu.Height()
}

// IsAltScreen reports whether the alternate screen is active.
func (p *PaneVT) IsAltScreen() bool { return p.altScreen.Load() }

// Title returns the latest terminal title reported via OSC 0/2.
func (p *PaneVT) Title() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.title
}

// ReportedCwd returns the latest working directory reported via OSC 7.
func (p *PaneVT) ReportedCwd() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cwd
}

// ConsumeBell reports and clears whether a BEL character was received.
func (p *PaneVT) ConsumeBell() bool {
	return p.bellFlag.Swap(false)
}
