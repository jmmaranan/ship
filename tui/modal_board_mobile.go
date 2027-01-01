package tui

import (
	"fmt"

	uv "github.com/charmbracelet/ultraviolet"
)

type accEntrySpan struct {
	startLine int
	height    int
}

type accVisualLayout struct {
	spans      []accEntrySpan
	totalLines int
}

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
	layout  accVisualLayout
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

func buildAccordionLayout(acc []boardAccRow, cardH int) accVisualLayout {
	spans := make([]accEntrySpan, len(acc))
	line := 0
	for i := range acc {
		h := 1
		if !acc[i].isHeader {
			h = max(1, cardH)
		}
		spans[i] = accEntrySpan{startLine: line, height: h}
		line += h
		if !acc[i].isHeader && i+1 < len(acc) && acc[i+1].isHeader {
			line++ // 1 non-selectable trailing spacer between expanded section and next header
		}
	}
	return accVisualLayout{spans: spans, totalLines: line}
}

func accMaxScroll(lay *accVisualLayout, viewH int) int {
	raw := lay.totalLines - max(1, viewH)
	if raw <= 0 {
		return 0
	}
	for _, sp := range lay.spans {
		if sp.startLine >= raw {
			return sp.startLine
		}
	}
	return raw
}

func snapAccScrollToEntryStart(scroll int, lay *accVisualLayout, cursor, maxScroll int) int {
	for i, sp := range lay.spans {
		if sp.startLine < scroll && scroll < sp.startLine+sp.height {
			next := sp.startLine + sp.height
			if i+1 < len(lay.spans) && lay.spans[i+1].startLine > next {
				next = lay.spans[i+1].startLine
			}
			if next <= maxScroll && (cursor < 0 || cursor >= len(lay.spans) || lay.spans[cursor].startLine >= next) {
				return next
			}
			return sp.startLine
		}
	}
	return scroll
}

func clampAccScroll(cursor, scroll int, lay *accVisualLayout, viewH int) int {
	viewH = max(1, viewH)
	maxScroll := accMaxScroll(lay, viewH)
	scroll = max(0, min(maxScroll, scroll))
	if cursor >= 0 && cursor < len(lay.spans) {
		sp := lay.spans[cursor]
		if sp.startLine < scroll {
			scroll = sp.startLine
		} else if sp.startLine+sp.height > scroll+viewH {
			scroll = sp.startLine + sp.height - viewH
		}
	}
	scroll = snapAccScrollToEntryStart(scroll, lay, cursor, maxScroll)
	return max(0, min(maxScroll, scroll))
}

func accVisibleCount(lay *accVisualLayout, scroll, viewH int) int {
	end := scroll + max(1, viewH)
	n := 0
	for _, sp := range lay.spans {
		if sp.startLine+sp.height > scroll && sp.startLine < end {
			n++
		}
	}
	return max(1, n)
}

func accCursorForScroll(cursor, scroll int, lay *accVisualLayout, viewH int) int {
	if len(lay.spans) == 0 {
		return 0
	}
	end := scroll + max(1, viewH)
	if cursor >= 0 && cursor < len(lay.spans) {
		sp := lay.spans[cursor]
		if sp.startLine >= scroll && sp.startLine+sp.height <= end {
			return cursor
		}
	}
	for i, sp := range lay.spans {
		if sp.startLine >= scroll && sp.startLine+sp.height <= end {
			return i
		}
	}
	for i, sp := range lay.spans {
		if sp.startLine+sp.height > scroll {
			return i
		}
	}
	return len(lay.spans) - 1
}

func accordionCardHeight(areaH int) int {
	if areaH >= 10 {
		return 2
	}
	return 1
}

func (m *boardModal) drawMobileAccordion(scr uv.Screen, area uv.Rectangle, mp *modalPalette, hits *HitMap) {
	acc := m.accordionRows()
	cardH := accordionCardHeight(area.Dy())
	lay := buildAccordionLayout(acc, cardH)
	content, vscroll, hasBar := splitModalListRect(area, lay.totalLines, area.Dy())
	m.accScroll = clampAccScroll(m.accCursor, m.accScroll, &lay, area.Dy())
	m.accVisible = accVisibleCount(&lay, m.accScroll, area.Dy())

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
	lay *accVisualLayout,
	mp *modalPalette,
) []drawnMobSpan {
	drawn := make([]drawnMobSpan, 0, len(acc))
	for i := range acc {
		sp := lay.spans[i]
		top := content.Min.Y + (sp.startLine - m.accScroll)
		bot := top + sp.height
		if top < content.Min.Y || top >= content.Max.Y {
			continue
		}
		visBot := min(content.Max.Y, bot)
		sel := i == m.accCursor
		cp := acc[i]
		ds := drawnMobSpan{minY: top, maxY: visBot, target: &cp}
		if cp.isHeader {
			m.drawAccordionHeader(scr, uv.Rect(content.Min.X, top, content.Dx(), 1), cp.bucket, sel, mp)
		} else if cp.cardIdx < len(m.buckets[cp.bucket]) {
			card := &m.buckets[cp.bucket][cp.cardIdx]
			ds.addr = card.addr
			m.drawCard(scr, uv.Rect(content.Min.X, top, content.Dx(), visBot-top), card, sel, mp)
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
	effTotal := accMaxScroll(&c.layout, viewH) + viewH
	onScroll := func(next int) {
		cur := m.accordionRows()
		lay := buildAccordionLayout(cur, accordionCardHeight(viewH))
		maxScroll := accMaxScroll(&lay, viewH)
		snapped := snapAccScrollToEntryStart(max(0, min(maxScroll, next)), &lay, -1, maxScroll)
		m.accScroll = snapped
		m.accVisible = accVisibleCount(&lay, snapped, viewH)
		m.accCursor = accCursorForScroll(m.accCursor, snapped, &lay, viewH)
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
