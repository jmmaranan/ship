package vt

import (
	"slices"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type marginState struct {
	top    int
	bot    int
	left   int
	right  int
	declrm bool
	origin bool
}

func (m *marginState) reset(w, h int) {
	m.top = 0
	m.bot = h
	m.left = 0
	m.right = w
	m.declrm = false
	m.origin = false
}

func (m *marginState) isNarrow(w, h int) bool {
	return m.top > 0 || (m.bot > 0 && m.bot < h) || (m.declrm && (m.left > 0 || (m.right > 0 && m.right < w)))
}

func (m *marginState) bounds(w, h int) (top, bot, left, right int) {
	top = max(0, min(m.top, max(h-1, 0)))
	bot = m.bot
	if bot <= top || bot > h {
		bot = h
	}
	left, right = 0, w
	if m.declrm {
		left = max(0, min(m.left, max(w-1, 0)))
		if m.right > left && m.right <= w {
			right = m.right
		}
	}
	return top, bot, left, right
}

func (g *kittyGraphics) beginSyncSnapshot() {
	g.sync.held = true
	if !g.sync.directActive {
		g.sync.direct = slices.Clone(g.direct)
		g.sync.directActive = true
	}
}

func (g *kittyGraphics) endSyncSnapshot() {
	g.sync.held = false
	if len(g.sync.batches) > 0 {
		g.pendingBatches = append(g.pendingBatches, g.sync.batches...)
		g.sync.batches = nil
	}
	if len(g.sync.droppedShm) > 0 {
		g.droppedShm = append(g.droppedShm, g.sync.droppedShm...)
		g.sync.droppedShm = nil
	}
	g.sync.direct = nil
	g.sync.directActive = false
}

func (g *kittyGraphics) registerDirectHooks(emu *cvt.Emulator) {
	emu.RegisterCsiHandler('r', func(params ansi.Params) bool {
		// DECSTBM: set top/bottom scroll margins.
		h := emu.Height()
		top, _, _ := params.Param(0, 1)
		bot, _, _ := params.Param(1, h)
		if top < 1 {
			top = 1
		}
		if bot < 1 || bot > h {
			bot = h
		}
		if top < bot {
			g.margins[activeScreenIdx(emu)].top = top - 1
			g.margins[activeScreenIdx(emu)].bot = bot
		}
		return false
	})
	emu.RegisterCsiHandler('s', func(params ansi.Params) bool {
		// DECSLRM (when ?69h DECLRMM is set) vs SCOSC.
		scr := activeScreenIdx(emu)
		if !g.margins[scr].declrm {
			return false
		}
		w := emu.Width()
		left, _, _ := params.Param(0, 1)
		right, _, _ := params.Param(1, w)
		if left < 1 {
			left = 1
		}
		if right < 1 || right > w {
			right = w
		}
		if left < right {
			g.margins[scr].left = left - 1
			g.margins[scr].right = right
		}
		return false
	})
	emu.RegisterCsiHandler('S', func(params ansi.Params) bool {
		n, _, _ := params.Param(0, 1)
		g.scrollRegion(emu, -max(n, 1))
		return false
	})
	emu.RegisterCsiHandler('T', func(params ansi.Params) bool {
		n, _, _ := params.Param(0, 1)
		g.scrollRegion(emu, max(n, 1))
		return false
	})
	emu.RegisterCsiHandler('L', func(params ansi.Params) bool {
		n, _, _ := params.Param(0, 1)
		g.insertDeleteLines(emu, max(n, 1), true)
		return false
	})
	emu.RegisterCsiHandler('M', func(params ansi.Params) bool {
		n, _, _ := params.Param(0, 1)
		g.insertDeleteLines(emu, max(n, 1), false)
		return false
	})
	g.registerDirectEscHooks(emu)
}

func (g *kittyGraphics) registerDirectEscHooks(emu *cvt.Emulator) {
	emu.RegisterEscHandler('D', func() bool {
		// IND: index down; scrolls region up if cursor at bottom margin.
		g.onVerticalStep(emu, 1)
		return false
	})
	emu.RegisterEscHandler('E', func() bool {
		// NEL: next line; scrolls region up if cursor at bottom margin.
		g.onVerticalStep(emu, 1)
		return false
	})
	emu.RegisterEscHandler('M', func() bool {
		// RI: reverse index; scrolls region down if cursor at top margin.
		g.onVerticalStep(emu, -1)
		return false
	})
	emu.RegisterEscHandler('c', func() bool {
		// RIS: internal repaint preserves retained images/virtual IDs; genuine app RIS releases all.
		g.endSyncSnapshot()
		if g.inInternalReset {
			g.upload = kittyUploadState{}
			g.direct = nil
		} else {
			g.pendingBatches = append(g.pendingBatches, g.releaseAll()...)
		}
		w, h := emu.Width(), emu.Height()
		g.margins[0].reset(w, h)
		g.margins[1].reset(w, h)
		g.liveCur[0] = uv.Position{}
		g.liveCur[1] = uv.Position{}
		return false
	})
}

func (g *kittyGraphics) onVerticalStep(emu *cvt.Emulator, dir int) {
	if len(g.direct) == 0 {
		return
	}
	scr := activeScreenIdx(emu)
	top, bot, left, right := g.margins[scr].bounds(emu.Width(), emu.Height())
	pos := g.liveCursor(emu)
	if pos.X < left || pos.X >= right {
		return
	}
	if dir > 0 && pos.Y == bot-1 {
		g.scrollDirectInRegion(scr, top, bot, left, right, -1)
		if scr == 0 && !g.margins[0].isNarrow(emu.Width(), emu.Height()) {
			g.hookScrolledUp++
		}
	} else if dir < 0 && pos.Y == top {
		g.scrollDirectInRegion(scr, top, bot, left, right, 1)
	}
}

func (g *kittyGraphics) onLineFeed(emu *cvt.Emulator) {
	g.onVerticalStep(emu, 1)
}

func (g *kittyGraphics) scrollRegion(emu *cvt.Emulator, deltaRows int) {
	if len(g.direct) == 0 {
		return
	}
	scr := activeScreenIdx(emu)
	top, bot, left, right := g.margins[scr].bounds(emu.Width(), emu.Height())
	g.scrollDirectInRegion(scr, top, bot, left, right, deltaRows)
	if deltaRows < 0 && scr == 0 && !g.margins[0].isNarrow(emu.Width(), emu.Height()) {
		g.hookScrolledUp += -deltaRows
	}
}

func (g *kittyGraphics) insertDeleteLines(emu *cvt.Emulator, n int, insert bool) {
	if len(g.direct) == 0 {
		return
	}
	scr := activeScreenIdx(emu)
	top, bot, left, right := g.margins[scr].bounds(emu.Width(), emu.Height())
	pos := g.liveCursor(emu)
	if pos.Y < top || pos.Y >= bot {
		return
	}
	delta := -n
	if insert {
		delta = n
	}
	g.scrollDirectInRegion(scr, pos.Y, bot, left, right, delta)
}

func (g *kittyGraphics) scrollDirectInRegion(screen, top, bot, left, right, deltaRows int) {
	if deltaRows == 0 || len(g.direct) == 0 {
		return
	}
	kept := g.direct[:0]
	for i := range g.direct {
		dp := g.direct[i]
		if dp.Screen != screen {
			kept = append(kept, dp)
			continue
		}
		dpRight := dp.Col + max(dp.Cols, 1)
		dpBot := dp.Row + max(dp.Rows, 1)
		if dpRight <= left || dp.Col >= right || dpBot <= top || dp.Row >= bot {
			kept = append(kept, dp)
			continue
		}
		dp.Row += deltaRows
		newBot := dp.Row + max(dp.Rows, 1)
		if newBot <= top || dp.Row >= bot {
			continue
		}
		kept = append(kept, dp)
	}
	g.direct = kept
}

func (g *kittyGraphics) eraseDirectInDisplay(emu *cvt.Emulator, mode int) {
	if len(g.direct) == 0 {
		return
	}
	scr := activeScreenIdx(emu)
	if mode == 2 {
		g.clearDirectOnScreen(scr)
		return
	}
	pos := g.liveCursor(emu)
	kept := g.direct[:0]
	for i := range g.direct {
		dp := g.direct[i]
		if dp.Screen != scr {
			kept = append(kept, dp)
			continue
		}
		dpBot := dp.Row + max(dp.Rows, 1)
		if mode == 0 && dpBot > pos.Y && (dp.Row > pos.Y || dp.Col >= pos.X) {
			continue
		}
		if mode == 1 && dp.Row <= pos.Y && (dpBot <= pos.Y || dp.Col <= pos.X) {
			continue
		}
		kept = append(kept, dp)
	}
	g.direct = kept
}

func (g *kittyGraphics) needsLineFeedSplit(emu *cvt.Emulator) bool {
	if len(g.direct) == 0 {
		return false
	}
	scr := activeScreenIdx(emu)
	return emu.IsAltScreen() || g.margins[scr].isNarrow(emu.Width(), emu.Height())
}

func (g *kittyGraphics) resolvePlacementCells(kp *kittyParams, img *retainedImage, cellPxW, cellPxH uint32) (cols, rows int) {
	cols, rows = kp.cols, kp.rows
	if cols > 0 && rows > 0 {
		return cols, rows
	}
	pxW := max(int(cellPxW), 1)
	pxH := max(int(cellPxH), 1)
	w := img.width
	h := img.height
	if kp.srcW > 0 {
		w = kp.srcW
	}
	if kp.srcH > 0 {
		h = kp.srcH
	}
	if cols == 0 && w > 0 {
		cols = (kp.offsetX + w + pxW - 1) / pxW
	}
	if rows == 0 && h > 0 {
		rows = (kp.offsetY + h + pxH - 1) / pxH
	}
	return max(cols, 1), max(rows, 1)
}

func (g *kittyGraphics) queueCursorAdvance(cols, rows int) {
	if cols <= 0 && rows <= 0 {
		return
	}
	g.pendingCursor = append(g.pendingCursor, cursorAdvance{cols: cols, rows: rows})
}

func (g *kittyGraphics) flushPendingCursor(emu *cvt.Emulator) {
	if len(g.pendingCursor) == 0 {
		return
	}
	ops := g.pendingCursor
	g.pendingCursor = nil
	for _, op := range ops {
		g.advanceCursorAfterPut(emu, op.cols, op.rows)
	}
}

func (g *kittyGraphics) advanceCursorAfterPut(emu *cvt.Emulator, cols, rows int) {
	if cols <= 0 && rows <= 0 {
		return
	}
	scr := activeScreenIdx(emu)
	top, bot, _, right := g.margins[scr].bounds(emu.Width(), emu.Height())
	_ = top
	pos := g.liveCursor(emu)
	newX := min(pos.X+max(cols, 0), max(right-1, 0))
	newY := pos.Y + max(rows-1, 0)
	if newY >= bot {
		scroll := newY - (bot - 1)
		g.scrollRegion(emu, -scroll)
		newY = bot - 1
	}
	_, _ = emu.WriteString("\x1b[" + itoa(newY+1) + ";" + itoa(newX+1) + "H")
}

func activeScreenIdx(emu *cvt.Emulator) int {
	if emu.IsAltScreen() {
		return 1
	}
	return 0
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
