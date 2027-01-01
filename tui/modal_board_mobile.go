package tui

import (
	"fmt"

	uv "github.com/charmbracelet/ultraviolet"
)

type drawnMobSpan struct {
	minY   int
	maxY   int
	target *boardAccRow
	addr   string
}

type boardMobileCtrl struct {
	area    uv.Rectangle
	content uv.Rectangle
	vscroll uv.Rectangle
	hasBar  bool
	acc     []boardAccRow
	layout  boardVisualLayout
	drawn   []drawnMobSpan
}

type boardMobDragSpec struct {
	rect        uv.Rectangle
	startY      int
	startScroll int
	totalLines  int
	viewH       int
	target      *boardAccRow
	addr        string
	onScroll    func(int)
}

func accordionCardHeight(_ int) int {
	return 1
}

// topBoardBucket returns the active bucket and whether it is expanded when
// boardModal is the topmost modal.
func (in *inputState) topBoardBucket() (bucket boardBucket, expanded, ok bool) {
	if len(in.modals) == 0 {
		return 0, false, false
	}
	bm, isBoard := in.modals[len(in.modals)-1].modal.(*boardModal)
	if !isBoard {
		return 0, false, false
	}
	col := max(0, min(int(boardBucketCount)-1, bm.col))
	b := boardBucket(col)
	return b, bm.expanded[b], true
}

func (in *inputState) activeBoardBucket() (boardBucket, bool) {
	b, _, ok := in.topBoardBucket()
	return b, ok
}

// popModalsAboveBoard dismisses any modals sitting on top of boardModal without
// closing boardModal itself. Reports whether a boardModal was present.
func (in *inputState) popModalsAboveBoard() bool {
	boardIdx := -1
	for i := len(in.modals) - 1; i >= 0; i-- {
		if _, ok := in.modals[i].modal.(*boardModal); ok {
			boardIdx = i
			break
		}
	}
	if boardIdx < 0 {
		return false
	}
	for len(in.modals)-1 > boardIdx {
		top := in.modals[len(in.modals)-1]
		if sm, isScroll := top.modal.(*scrollSearchModal); isScroll && !sm.locked {
			sm.restoreOffset()
		}
		in.popModalBySeq(top.seq)
	}
	return true
}

func (in *inputState) openBoardBucket(b boardBucket) {
	for i := len(in.modals) - 1; i >= 0; i-- {
		existing, ok := in.modals[i].modal.(*boardModal)
		if !ok {
			continue
		}
		existing.filtering = false
		existing.prefixArmed = false
		existing.filter.clear()
		existing.refresh()
		existing.jumpToBucket(int(b))
		in.app.loop.markFrameDirty()
		return
	}
	in.popModalNow(modalBoardID)
	m := &boardModal{
		app:            in.app,
		filter:         modalLineInput{maxRunes: maxModalQueryRunes},
		selectedHeader: -1,
	}
	m.refresh()
	m.jumpToBucket(int(b))
	in.pushModalNow(m)
}

func (m *boardModal) drawMobileAccordion(scr uv.Screen, area uv.Rectangle, mp *modalPalette, hits *HitMap) {
	acc := m.accordionRows()
	viewH := max(1, area.Dy())
	cardH := accordionCardHeight(viewH)
	lay := buildAccordionLayoutOpts(acc, cardH, showBoardWsHeaders(viewH, cardH))
	content, vscroll, hasBar := splitModalListRect(area, lay.totalLines, viewH)
	m.accScroll = clampBoardScroll(m.accCursor, m.accScroll, &lay, viewH)
	m.accVisible = boardPageVisibleCount(&lay, viewH)

	drawn := m.renderAccordionEntries(scr, content, acc, &lay, mp)
	m.registerMobileControls(scr, &boardMobileCtrl{
		area: area, content: content, vscroll: vscroll, hasBar: hasBar,
		acc: acc, layout: lay, drawn: drawn,
	}, mp, hits)
}

func (m *boardModal) renderAccordionEntries(
	scr uv.Screen,
	content uv.Rectangle,
	acc []boardAccRow,
	lay *boardVisualLayout,
	mp *modalPalette,
) []drawnMobSpan {
	pole := m.inkPole()
	wsX := content.Min.X + 3
	if content.Dx() <= 6 {
		wsX = content.Min.X + 1
	}
	for i := range lay.headers {
		y := content.Min.Y + (lay.headers[i].line - m.accScroll)
		if y < content.Min.Y || y >= content.Max.Y {
			continue
		}
		drawWorkspaceSubheader(scr, uv.Rect(content.Min.X, y, content.Dx(), 1), wsX, &lay.headers[i], mp, pole)
	}
	drawn := make([]drawnMobSpan, 0, len(acc))
	for i := range acc {
		sp := lay.spans[i]
		top := content.Min.Y + (sp.startLine - m.accScroll)
		if top < content.Min.Y || top >= content.Max.Y {
			continue
		}
		visBot := min(content.Max.Y, top+sp.height)
		sel := i == m.accCursor
		cp := acc[i]
		ds := drawnMobSpan{minY: top, maxY: visBot, target: &cp}
		if cp.isHeader {
			m.drawAccordionHeader(scr, uv.Rect(content.Min.X, top, content.Dx(), 1), cp.bucket, sel, mp)
		} else if cp.cardIdx < len(m.buckets[cp.bucket]) {
			card := &m.buckets[cp.bucket][cp.cardIdx]
			ds.addr = card.addr
			showSpace := sp.headerLine < 0 || sp.headerLine < m.accScroll || sp.headerLine >= m.accScroll+content.Dy()
			m.drawCard(scr, uv.Rect(content.Min.X, top, content.Dx(), visBot-top), card, sel, &boardCardOpt{mp: mp, showSpace: showSpace})
		}
		drawn = append(drawn, ds)
	}
	return drawn
}

func (m *boardModal) drawAccordionHeader(scr uv.Screen, r uv.Rectangle, b boardBucket, sel bool, mp *modalPalette) {
	pole := m.inkPole()
	bg := fillBoardRow(scr, r, sel, mp, true)
	tFg := ensureContrast(mp.primaryFg, bg, mp.primaryFg, pole, minModalTextContrast)
	if sel {
		tFg = ensureContrast(mp.cursorFg, bg, mp.cursorFg, pole, minModalTextContrast)
	}
	chev := "▸ "
	if m.expanded[b] || (m.filter.text != "" && len(m.buckets[b]) > 0) {
		chev = "▾ "
	}
	glyph, title := boardBucketMeta(b)
	gFg := m.bucketAccent(b, bg, mp)
	cFg := ensureContrast(mp.mutedFg, bg, tFg, pole, minModalMutedContrast)
	cx := r.Min.X + 1
	cx += drawTextAt(scr, cx, r.Min.Y, max(0, r.Max.X-cx), chev, uv.Style{Fg: tFg, Bg: bg})
	cx += drawTextAt(scr, cx, r.Min.Y, max(0, r.Max.X-cx), glyph+" ", uv.Style{Fg: gFg, Bg: bg, Attrs: uv.AttrBold})
	cx += drawTextAt(scr, cx, r.Min.Y, max(0, r.Max.X-cx), title, uv.Style{Fg: tFg, Bg: bg, Attrs: uv.AttrBold})
	drawTextAt(scr, cx, r.Min.Y, max(0, r.Max.X-cx), fmt.Sprintf(" (%d)", len(m.buckets[b])), uv.Style{Fg: cFg, Bg: bg})
}

func findDrawnMobSpan(spans []drawnMobSpan, sy int) (target *boardAccRow, addr string) {
	for i := range spans {
		if sy >= spans[i].minY && sy < spans[i].maxY {
			return spans[i].target, spans[i].addr
		}
	}
	return nil, ""
}

func (m *boardModal) registerMobileControls(scr uv.Screen, c *boardMobileCtrl, mp *modalPalette, hits *HitMap) {
	viewH := max(1, c.area.Dy())
	effTotal := boardMaxScroll(&c.layout, viewH) + viewH
	onScroll := func(next int) {
		cur := m.accordionRows()
		cardH := accordionCardHeight(viewH)
		lay := buildAccordionLayoutOpts(cur, cardH, showBoardWsHeaders(viewH, cardH))
		maxScroll := boardMaxScroll(&lay, viewH)
		snapped := snapBoardScroll(max(0, min(maxScroll, next)), &lay, -1, maxScroll)
		m.accScroll = snapped
		m.accVisible = boardPageVisibleCount(&lay, viewH)
		m.accCursor = boardCursorForScroll(m.accCursor, snapped, &lay, viewH)
		m.syncSelectedFromAcc(cur)
	}
	if hits != nil && !c.content.Empty() {
		rect := c.content
		drawn := c.drawn
		hits.OnDrag(rect, func(_, sy int) (onMove, onEnd func(x, y int)) {
			target, addr := findDrawnMobSpan(drawn, sy)
			return m.makeMobileDragHandlers(&boardMobDragSpec{
				rect: rect, startY: sy, startScroll: m.accScroll,
				totalLines: effTotal, viewH: viewH,
				target: target, addr: addr, onScroll: onScroll,
			})
		})
	}
	if c.hasBar {
		drawModalVScroll(scr, hits, mp, &modalVScrollSpec{
			rect: c.vscroll, scroll: m.accScroll, total: effTotal, visible: viewH,
			onScroll: onScroll, onRedraw: m.app.loop.markFrameDirty,
		})
	}
	if hits != nil {
		hits.OnWheel(c.area, func(_, _, delta int) {
			cur := m.accordionRows()
			if delta > 0 {
				m.accCursor = max(0, m.accCursor-1)
			} else {
				m.accCursor = min(max(0, len(cur)-1), m.accCursor+1)
			}
			m.syncSelectedFromAcc(cur)
			m.app.loop.markFrameDirty()
		})
	}
}

func (m *boardModal) makeMobileDragHandlers(sp *boardMobDragSpec) (onMove, onEnd func(int, int)) {
	dragged := false
	onMove = func(_, my int) {
		if my == sp.startY && !dragged {
			return
		}
		dragged = true
		maxScroll := max(0, sp.totalLines-sp.viewH)
		sp.onScroll(max(0, min(maxScroll, sp.startScroll+(sp.startY-my))))
		m.app.loop.markFrameDirty()
	}
	onEnd = func(ex, ey int) {
		if dragged || sp.target == nil || !uv.Pos(ex, ey).In(sp.rect) {
			return
		}
		if sp.target.isHeader {
			m.expanded[sp.target.bucket] = !m.expanded[sp.target.bucket]
			m.selectedAddr = ""
			m.selectedHeader = int(sp.target.bucket)
			m.hasSelected = true
			m.app.loop.markFrameDirty()
			return
		}
		if sp.addr != "" {
			term, live := m.app.session.Terminal(sp.addr)
			if !live || !term.IsLive() {
				return
			}
			if _, _, ok := m.findCardAddr(sp.addr); ok {
				m.focusCardAndClose(sp.addr)
			}
		}
	}
	return onMove, onEnd
}
