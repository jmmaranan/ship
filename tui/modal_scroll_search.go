package tui

import (
	"fmt"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

const scrollSearchRescanInterval = 150 * time.Millisecond

type scrollSearchModal struct {
	app           *App
	addr          string
	input         modalLineInput
	locked        bool
	originOffset  int
	curMonoRow    uint64
	curStartCol   int
	curIdx        int
	hasCur        bool
	cachedQuery   string
	cachedTrimmed uint64
	cachedList    []vt.SearchMatch
	lastScanAt    time.Time
	rescanArmed   bool
	lastCols      int
	lastRows      int
}

func (in *inputState) openScrollSearchModal() {
	rt := in.app.activeRuntime()
	if rt == nil {
		in.app.showToastNow("No active pane to search", true)
		return
	}
	in.popModalNow(modalScrollSearchID)
	m := &scrollSearchModal{
		app:          in.app,
		addr:         rt.addr,
		input:        modalLineInput{maxRunes: maxModalQueryRunes},
		originOffset: rt.vt.ScrollOffset(),
		curIdx:       -1,
	}
	in.pushModalNow(m)
}

func (m *scrollSearchModal) ID() string { return modalScrollSearchID }

func (m *scrollSearchModal) DimBackdrop() bool { return false }

func (m *scrollSearchModal) isAlive() bool {
	return m.addr != "" && m.addr == m.app.activeTerminalAddr() && m.app.runtimes[m.addr] != nil
}

func (m *scrollSearchModal) paneInner() (uv.Rectangle, bool) {
	if !m.isAlive() {
		return uv.Rectangle{}, false
	}
	layout := m.app.currentBentoLayout()
	if layout.panes.Empty() {
		return uv.Rectangle{}, false
	}
	tiles, _, _ := m.app.solvePaneLayer(layout.panes)
	var stackHeaders map[string]bool
	if !m.app.isMobile() {
		_, stackHeaders = buildStackGroups(tiles)
	}
	for _, tp := range tiles {
		if tp.TerminalAddr == m.addr {
			_, inner := paneCardInner(toUVRect(tp.Rect), stackHeaders[tp.NodeID])
			if !inner.Empty() {
				return inner, true
			}
		}
	}
	return uv.Rectangle{}, false
}

func (m *scrollSearchModal) trimDelta() int {
	rt := m.runtime()
	if rt == nil {
		return 0
	}
	now := rt.vt.ScrollbackTrimmed()
	if now <= m.cachedTrimmed {
		return 0
	}
	return int(now - m.cachedTrimmed) //nolint:gosec // bounded by practical scrollback eviction count
}

func (m *scrollSearchModal) curAbsRow() (int, bool) {
	if !m.hasCur || m.curIdx < 0 || m.curIdx >= len(m.cachedList) {
		return 0, false
	}
	row := m.cachedList[m.curIdx].AbsRow - m.trimDelta()
	if row < 0 {
		return 0, false
	}
	return row, true
}

func (m *scrollSearchModal) Bounds(_ uv.Rectangle) uv.Rectangle {
	inner, ok := m.paneInner()
	if !ok || inner.Empty() {
		return uv.Rectangle{}
	}
	w := min(inner.Dx(), max(20, min(52, inner.Dx())))
	x := inner.Max.X - w
	y := inner.Min.Y
	// Flip search bar to the bottom row when the active match sits on the top row.
	if absRow, ok := m.curAbsRow(); ok && inner.Dy() >= 2 {
		if rt := m.runtime(); rt != nil && absRow == rt.vt.ViewportTopAbsRow() {
			y = inner.Max.Y - 1
		}
	}
	return uv.Rect(x, y, w, 1)
}

func (m *scrollSearchModal) runtime() *paneRuntime {
	return m.app.runtimes[m.addr]
}

func (m *scrollSearchModal) setCur(mt vt.SearchMatch, idx int, trimmed uint64) {
	m.curMonoRow = uint64(max(0, mt.AbsRow)) + trimmed
	m.curStartCol = mt.StartCol
	m.curIdx = idx
	m.hasCur = true
}

func (m *scrollSearchModal) currentMatches(force bool) (matches []vt.SearchMatch, curIdx int) {
	rt := m.runtime()
	if rt == nil || m.input.text == "" {
		m.cachedQuery = ""
		m.cachedList = nil
		m.curIdx = -1
		return nil, -1
	}
	now := time.Now()
	elapsed := now.Sub(m.lastScanAt)
	if force || m.cachedQuery != m.input.text || m.lastScanAt.IsZero() || elapsed >= scrollSearchRescanInterval {
		m.cachedQuery = m.input.text
		m.cachedTrimmed = rt.vt.ScrollbackTrimmed()
		m.cachedList = rt.vt.Search(m.input.text)
		m.lastScanAt = now
	} else {
		m.armTrailingRescan(max(time.Millisecond, scrollSearchRescanInterval-elapsed))
	}
	matches = m.cachedList
	if len(matches) == 0 {
		m.curIdx = -1
		return nil, -1
	}
	if m.hasCur {
		for i, mt := range matches {
			if uint64(max(0, mt.AbsRow))+m.cachedTrimmed == m.curMonoRow && mt.StartCol == m.curStartCol {
				m.curIdx = i
				return matches, i
			}
		}
	}
	m.curIdx = -1
	return matches, -1
}

func (m *scrollSearchModal) armTrailingRescan(delay time.Duration) {
	if m.rescanArmed {
		return
	}
	m.rescanArmed = true
	a := m.app
	time.AfterFunc(delay, func() {
		select {
		case <-a.loop.done:
			return
		default:
		}
		a.loop.post(func() {
			m.rescanArmed = false
			if m.isAlive() {
				a.loop.markFrameDirty()
			}
		})
	})
}

func (m *scrollSearchModal) ensureMatchVisible(rt *paneRuntime, absRow int) {
	rt.vt.EnsureRowVisible(absRow)
	// Keep 1 row of headroom below the top search bar whenever history allows.
	if absRow == rt.vt.ViewportTopAbsRow() && rt.vt.ScrollOffset() < rt.vt.ScrollbackLen() {
		rt.vt.ScrollBy(1)
	}
}

//nolint:unparam // keeps jumpNearest toggle contract for callers and tests
func (m *scrollSearchModal) refreshMatches(jumpNearest bool) {
	rt := m.runtime()
	if rt == nil {
		m.hasCur = false
		m.curIdx = -1
		return
	}
	if m.input.text == "" {
		m.hasCur = false
		m.curIdx = -1
		m.cachedQuery = ""
		m.cachedList = nil
		m.restoreOffset()
		return
	}
	matches, idx := m.currentMatches(true)
	if len(matches) == 0 {
		m.hasCur = false
		m.curIdx = -1
		return
	}
	if jumpNearest {
		idx = pickNearestMatch(rt, matches)
		m.setCur(matches[idx], idx, m.cachedTrimmed)
		m.ensureMatchVisible(rt, matches[idx].AbsRow)
		return
	}
	if idx < 0 {
		m.setCur(matches[0], 0, m.cachedTrimmed)
		idx = 0
	}
	m.ensureMatchVisible(rt, matches[idx].AbsRow)
}

func pickNearestMatch(rt *paneRuntime, matches []vt.SearchMatch) int {
	topRow := rt.vt.ViewportTopAbsRow()
	_, rows := rt.vt.Size()
	bottomRow := topRow + max(1, rows) - 1
	atBottom := rt.vt.ScrollOffset() == 0

	visIdx := -1
	for i, mt := range matches {
		if mt.AbsRow >= topRow && mt.AbsRow <= bottomRow {
			if atBottom || visIdx < 0 {
				visIdx = i
			}
		}
	}
	if visIdx >= 0 {
		return visIdx
	}
	bestIdx := 0
	bestDist := rowDistToRange(matches[0].AbsRow, topRow, bottomRow)
	for i := 1; i < len(matches); i++ {
		d := rowDistToRange(matches[i].AbsRow, topRow, bottomRow)
		if d <= bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return bestIdx
}

func rowDistToRange(row, lo, hi int) int {
	if row < lo {
		return lo - row
	}
	if row > hi {
		return row - hi
	}
	return 0
}

func (m *scrollSearchModal) stepMatch(forward bool) {
	rt := m.runtime()
	if rt == nil || m.input.text == "" {
		return
	}
	matches, _ := m.currentMatches(true)
	if len(matches) == 0 {
		m.hasCur = false
		m.curIdx = -1
		return
	}
	next := 0
	if m.hasCur {
		next = findMonoStepIndex(matches, m.cachedTrimmed, m.curMonoRow, m.curStartCol, forward)
	}
	m.setCur(matches[next], next, m.cachedTrimmed)
	m.ensureMatchVisible(rt, matches[next].AbsRow)
}

func findMonoStepIndex(matches []vt.SearchMatch, trimmed, curMonoRow uint64, curCol int, forward bool) int {
	if forward {
		for i, mt := range matches {
			mr := uint64(max(0, mt.AbsRow)) + trimmed
			if mr > curMonoRow || (mr == curMonoRow && mt.StartCol > curCol) {
				return i
			}
		}
		return 0
	}
	for i := len(matches) - 1; i >= 0; i-- {
		mt := matches[i]
		mr := uint64(max(0, mt.AbsRow)) + trimmed
		if mr < curMonoRow || (mr == curMonoRow && mt.StartCol < curCol) {
			return i
		}
	}
	return len(matches) - 1
}

func (m *scrollSearchModal) restoreOffset() {
	rt := m.runtime()
	if rt == nil {
		return
	}
	delta := m.originOffset - rt.vt.ScrollOffset()
	if delta != 0 {
		rt.vt.ScrollBy(delta)
	}
}

func (m *scrollSearchModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	if !m.isAlive() {
		m.app.input.popModalNow(m.ID())
		return nil
	}
	mp := modalTextStyles(&m.app.pal, &m.app.theme)
	inner, visible := m.paneInner()
	if !visible {
		return nil
	}
	resized := (m.lastCols != 0 || m.lastRows != 0) && (inner.Dx() != m.lastCols || inner.Dy() != m.lastRows)
	m.lastCols, m.lastRows = inner.Dx(), inner.Dy()
	if resized && m.input.text != "" {
		m.refreshMatches(true)
	}
	matches, curIdx := m.currentMatches(false)
	bar := m.Bounds(full)
	m.drawHighlights(scr, inner, bar, curIdx, matches, &mp)
	if bar.Empty() {
		return nil
	}
	if hits != nil {
		hits.OnClick(full, func(_, _ int) {
			m.app.input.popModalNow(modalScrollSearchID)
		})
		hits.OnClick(bar, func(_, _ int) {})
		hits.OnWheel(inner, func(_, _, delta int) {
			if rt := m.runtime(); rt != nil {
				rt.vt.ScrollBy(delta)
				m.app.loop.markFrameDirty()
			}
		})
	}
	m.drawBar(scr, bar, curIdx, len(matches), &mp)
	return nil
}

func (m *scrollSearchModal) drawBar(scr uv.Screen, bar uv.Rectangle, curIdx, total int, mp *modalPalette) {
	counter := ""
	if m.input.text != "" {
		if total > 0 && curIdx >= 0 {
			counter = fmt.Sprintf(" %d/%d ", curIdx+1, total)
		} else {
			counter = fmt.Sprintf(" 0/%d ", total)
		}
	}
	fillRect(scr, bar, uv.Style{Fg: mp.inputFg, Bg: mp.inputBg})
	counterW := len([]rune(counter))
	inpW := max(4, bar.Dx()-counterW)
	inpRect := uv.Rect(bar.Min.X, bar.Min.Y, inpW, 1)
	if m.locked {
		drawTextAt(scr, inpRect.Min.X+1, inpRect.Min.Y, max(1, inpRect.Dx()-2), truncateText("/"+m.input.text, max(1, inpRect.Dx()-2)), uv.Style{Fg: mp.inputFg, Bg: mp.inputBg, Attrs: uv.AttrBold})
	} else {
		m.input.draw(scr, inpRect, "/", mp, "search scrollback…")
	}
	if counterW > 0 {
		cBg, cFg := mp.inputBg, mp.inputErrFg
		var attrs uint8
		if total > 0 {
			cBg, cFg = mp.activeBg, mp.activeFg
			attrs = uv.AttrBold
		}
		cRect := uv.Rect(bar.Max.X-counterW, bar.Min.Y, counterW, 1)
		fillRect(scr, cRect, uv.Style{Fg: cFg, Bg: cBg})
		drawTextAt(scr, cRect.Min.X, cRect.Min.Y, counterW, counter, uv.Style{Fg: cFg, Bg: cBg, Attrs: attrs})
	}
}

type scrollHLSpec struct {
	inner    uv.Rectangle
	bar      uv.Rectangle
	y        int
	absRow   int
	hasCur   bool
	curMatch vt.SearchMatch
	mp       *modalPalette
}

// drawHighlights iterates the throttled cached matches slice directly so streaming
// panes never trigger a full scrollback rescan per frame.
func (m *scrollSearchModal) drawHighlights(scr uv.Screen, inner, bar uv.Rectangle, curIdx int, matches []vt.SearchMatch, mp *modalPalette) {
	rt := m.runtime()
	if rt == nil || m.input.text == "" || inner.Empty() || len(matches) == 0 {
		return
	}
	topAbs := rt.vt.ViewportTopAbsRow()
	botAbs := topAbs + inner.Dy() - 1
	delta := m.trimDelta()
	spec := scrollHLSpec{inner: inner, bar: bar, mp: mp}
	if curIdx >= 0 && curIdx < len(matches) {
		spec.hasCur = true
		spec.curMatch = matches[curIdx]
	}
	for _, mt := range matches {
		adjStart := mt.AbsRow - delta
		adjEnd := max(mt.AbsRow, mt.EndAbsRow) - delta
		if adjEnd < 0 || adjEnd < topAbs {
			continue
		}
		if adjStart > botAbs {
			break
		}
		lo := max(0, max(adjStart, topAbs))
		hi := min(adjEnd, botAbs)
		for absRow := lo; absRow <= hi; absRow++ {
			spec.absRow = absRow
			spec.y = inner.Min.Y + (absRow - topAbs)
			m.highlightSingleMatch(scr, &spec, mt, delta)
		}
	}
}

func (m *scrollSearchModal) highlightSingleMatch(scr uv.Screen, spec *scrollHLSpec, match vt.SearchMatch, delta int) {
	bg, fg := spec.mp.cursorBg, spec.mp.cursorFg
	if spec.hasCur && spec.curMatch == match {
		bg, fg = spec.mp.activeBg, spec.mp.activeFg
	}
	shifted := match
	shifted.AbsRow -= delta
	shifted.EndAbsRow -= delta
	startCol, endCol := matchRowSpan(shifted, spec.absRow, spec.inner.Dx())
	for col := startCol; col <= endCol; col++ {
		x := spec.inner.Min.X + col
		if uv.Pos(x, spec.y).In(spec.bar) {
			continue
		}
		c := scr.CellAt(x, spec.y)
		if c == nil || c.Width == 0 {
			continue
		}
		cp := *c
		cp.Style.Fg = fg
		cp.Style.Bg = bg
		cp.Style.Attrs |= uv.AttrBold
		scr.SetCell(x, spec.y, &cp)
	}
}

func matchRowSpan(match vt.SearchMatch, absRow, width int) (startCol, endCol int) {
	if width <= 0 {
		return 0, -1
	}
	startCol = max(0, match.StartCol)
	if match.AbsRow < absRow {
		startCol = 0
	}
	endCol = min(width-1, match.EndCol)
	if match.EndAbsRow > absRow {
		endCol = width - 1
	}
	return startCol, endCol
}

func (m *scrollSearchModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	if !m.isAlive() {
		return false, true
	}
	k := ev.Key()
	if m.locked {
		switch {
		case k.Code == uv.KeyEscape:
			return true, true
		case isLockFreePlain(k, 'n'):
			m.stepMatch(true)
			return true, false
		case isKeyRune(k, 'N') || (k.Code == 'n' && k.Mod.Contains(uv.ModShift)):
			m.stepMatch(false)
			return true, false
		case isLockFreePlain(k, '/'):
			m.locked = false
			return true, false
		}
		return true, false
	}
	changed, isEnter, isEsc := m.input.handleKey(k)
	if isEsc {
		m.restoreOffset()
		return true, true
	}
	if isEnter {
		if m.input.text == "" {
			return true, true
		}
		m.locked = true
		return true, false
	}
	if changed {
		m.refreshMatches(true)
	}
	return true, false
}

func (m *scrollSearchModal) HandlePaste(ev uv.PasteEvent) bool {
	if !m.isAlive() {
		m.app.input.popModalNow(m.ID())
		return false
	}
	if m.locked {
		return true
	}
	if m.input.handlePaste(ev.Content) {
		m.refreshMatches(true)
	}
	return true
}
