package tui

import (
	"context"
	"fmt"
	"image/color"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

func (m *boardModal) inkPole() color.Color {
	if m.app.theme.isLight {
		return color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 255}
	}
	return color.RGBA{R: 255, G: 255, B: 255, A: 255}
}

func (m *boardModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	mp := modalTextStyles(&m.app.pal, &m.app.theme)
	box := m.Bounds(full)
	drawModalFramedBox(scr, full, box, &mp, hits, func() {
		m.app.input.drag = dragLatch{}
		m.app.input.popModalNow(modalBoardID)
	})
	inner := modalFramedInnerRect(full, box)
	if inner.Dy() < 4 || inner.Dx() < 16 {
		return nil
	}
	mp.hlMinX, mp.hlMaxX = hubTabsSpan(inner)
	filterY := inner.Min.Y + 1
	if inner.Dy() >= 8 {
		filterY++
	}
	bodyY := filterY + 1
	if inner.Dy() >= 9 {
		bodyY++
	}
	areaH := modalListVisibleRows(inner.Max.Y, bodyY)
	area := modalContentRail(inner, bodyY, areaH)

	useAcc := m.app.isMobile() || (full.Dx() < 110 && area.Dy() < 5)
	m.lastAccordion = useAcc
	m.refresh()

	m.drawHeader(scr, uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), 1), &mp, hits)
	m.drawFilterBar(scr, uv.Rect(inner.Min.X+1, filterY, max(1, inner.Dx()-2), 1), &mp, hits)
	switch {
	case useAcc:
		m.drawMobileAccordion(scr, area, &mp, hits)
	case full.Dx() >= 110:
		m.drawKanban4Col(scr, area, &mp, hits)
	default:
		m.drawKanban2x2(scr, area, &mp, hits)
	}
	badge, hints := m.statusBar(inner.Dx())
	drawModalStatusBar(scr, inner, badge, hints, &mp)
	return nil
}

func (m *boardModal) drawHeader(scr uv.Screen, bar uv.Rectangle, mp *modalPalette, hits *HitMap) {
	fillRect(scr, bar, uv.Style{Fg: mp.primaryFg, Bg: mp.headerBg})
	title := "Agent Board "
	noun := "agents"
	if m.totalAgents == 1 {
		noun = "agent"
	}
	cnt := fmt.Sprintf("%d %s", m.totalAgents, noun)
	if m.filter.text != "" {
		cnt = fmt.Sprintf("%d/%d %s", m.matchCount, m.totalAgents, noun)
	}
	cx := bar.Min.X + 1 + drawTextAt(scr, bar.Min.X+1, bar.Min.Y, max(0, bar.Dx()-2), title, uv.Style{Fg: mp.headerAccentFg, Bg: mp.headerBg, Attrs: uv.AttrBold})
	if rem := bar.Max.X - cx - 7; rem > 0 {
		drawTextAt(scr, cx, bar.Min.Y, rem, cnt, uv.Style{Fg: mp.headerMutedFg, Bg: mp.headerBg})
	}
	if bar.Dx() >= 22 {
		closeLbl := " Esc "
		cw := ansi.StringWidth(closeLbl)
		closeX := bar.Max.X - cw - 1
		drawTextAt(scr, closeX, bar.Min.Y, cw, closeLbl, uv.Style{Fg: mp.headerMutedFg, Bg: mp.headerBg})
		if hits != nil {
			hits.OnClick(uv.Rect(closeX, bar.Min.Y, cw, 1), func(_, _ int) {
				m.app.input.drag = dragLatch{}
				m.app.input.popModalNow(modalBoardID)
			})
		}
	}
}

func (m *boardModal) drawFilterBar(scr uv.Screen, r uv.Rectangle, mp *modalPalette, hits *HitMap) {
	prefix := "Search: "
	placeholder := "/ to filter…"
	if m.filtering || m.filter.text != "" {
		prefix = "/ "
		placeholder = "filter agents…"
	}
	m.filter.drawWithState(scr, r, mp, hits, &modalFilterBarOpts{
		prefix:      prefix,
		placeholder: placeholder,
		active:      m.filtering,
		countText:   fmt.Sprintf("%d/%d", m.matchCount, m.totalAgents),
		onActivate: func() {
			m.prefixArmed = false
			m.filtering = true
			m.app.loop.markFrameDirty()
		},
		onClear: func() {
			m.filter.clear()
			m.filtering = false
			m.refresh()
			m.app.loop.markFrameDirty()
		},
	})
}

func (m *boardModal) statusBar(availW int) (badge modalBadgeKind, hints string) {
	switch {
	case m.filtering:
		return modalBadgeSearch, modalHintSearchLock
	case m.filter.text != "":
		full := "Enter focus · u seen · U all seen · * pin · / search · Esc clear"
		short := "Enter focus · u seen · U all · * pin · / search · Esc clear"
		if availW >= ansi.StringWidth(full)+14 {
			return modalBadgeFiltered, full
		}
		if availW >= ansi.StringWidth(short)+14 {
			return modalBadgeFiltered, short
		}
		return modalBadgeFiltered, "Enter · u · U · * · / · Esc clear"
	case m.isAccordionMode():
		full := "↑/↓ move · Enter open · u seen · U all seen · * pin · / search · Esc/q close"
		if availW >= ansi.StringWidth(full)+4 {
			return modalBadgeNone, full
		}
		return modalBadgeNone, "↑/↓ move · Enter open · u seen · * pin · / search · Esc/q close"
	default:
		full := "h/l col · j/k move · 1-4 jump · Enter focus · u seen · U all seen · * pin · / search · Esc/q close"
		mid := "Enter focus · u seen · U all seen · * pin · / search · Esc/q close"
		if availW >= ansi.StringWidth(full)+4 {
			return modalBadgeNone, full
		}
		if availW >= ansi.StringWidth(mid)+4 {
			return modalBadgeNone, mid
		}
		return modalBadgeNone, "h/l col · j/k move · 1-4 · Enter · u · U · * · / · Esc/q close"
	}
}

func (m *boardModal) bucketAccent(b boardBucket, bg color.Color, mp *modalPalette) color.Color {
	pole := m.inkPole()
	switch b {
	case boardBlocked:
		return ensureContrast(mp.errFg, bg, mp.primaryFg, pole, minModalTextContrast)
	case boardWorking:
		return ensureContrast(mp.accentFg, bg, mp.primaryFg, pole, minModalTextContrast)
	case boardDone:
		return ensureContrast(mp.okFg, bg, mp.primaryFg, pole, minModalTextContrast)
	default:
		return ensureContrast(mp.mutedFg, bg, mp.primaryFg, pole, minModalMutedContrast)
	}
}

func (m *boardModal) drawKanban4Col(scr uv.Screen, area uv.Rectangle, mp *modalPalette, hits *HitMap) {
	cols := int(boardBucketCount)
	gap := 1
	avail := max(cols, area.Dx()-gap*(cols-1))
	baseW := avail / cols
	extra := avail % cols
	x := area.Min.X
	for b := range boardBucketCount {
		w := baseW
		if int(b) < extra {
			w++
		}
		if x+w > area.Max.X {
			w = max(0, area.Max.X-x)
		}
		if w > 0 {
			m.drawKanbanColumn(scr, uv.Rect(x, area.Min.Y, w, area.Dy()), b, mp, hits)
		}
		x += w + gap
	}
}

func (m *boardModal) drawKanban2x2(scr uv.Screen, area uv.Rectangle, mp *modalPalette, hits *HitMap) {
	hGap, vGap := 1, 1
	colW := max(1, (area.Dx()-hGap)/2)
	rightW := max(1, area.Dx()-colW-hGap)
	topH := (area.Dy() - vGap) / 2
	botH := area.Dy() - topH - vGap
	if topH < 2 || botH < 2 {
		m.drawMobileAccordion(scr, area, mp, hits)
		return
	}
	quads := [boardBucketCount]uv.Rectangle{
		uv.Rect(area.Min.X, area.Min.Y, colW, topH),
		uv.Rect(area.Min.X+colW+hGap, area.Min.Y, rightW, topH),
		uv.Rect(area.Min.X, area.Min.Y+topH+vGap, colW, botH),
		uv.Rect(area.Min.X+colW+hGap, area.Min.Y+topH+vGap, rightW, botH),
	}
	for b := range boardBucketCount {
		m.drawKanbanColumn(scr, quads[b], b, mp, hits)
	}
}

func (m *boardModal) drawKanbanColumn(scr uv.Screen, r uv.Rectangle, b boardBucket, mp *modalPalette, hits *HitMap) {
	if r.Empty() || r.Dy() < 2 {
		return
	}
	activeCol := int(b) == m.col
	pole := m.inkPole()
	hdrBg := mp.rowBg
	tFg := ensureContrast(mp.primaryFg, hdrBg, mp.primaryFg, pole, minModalTextContrast)
	if activeCol {
		hdrBg = mp.cursorBg
		tFg = ensureContrast(mp.cursorFg, hdrBg, mp.cursorFg, pole, minModalTextContrast)
	}
	hdr := uv.Rect(r.Min.X, r.Min.Y, r.Dx(), 1)
	fillRect(scr, hdr, uv.Style{Bg: hdrBg})
	glyph, title := boardBucketMeta(b)
	gFg := m.bucketAccent(b, hdrBg, mp)
	cFg := ensureContrast(mp.mutedFg, hdrBg, tFg, pole, minModalMutedContrast)
	cx := hdr.Min.X + 1
	cx += drawTextAt(scr, cx, hdr.Min.Y, max(0, hdr.Max.X-cx), glyph+" ", uv.Style{Fg: gFg, Bg: hdrBg, Attrs: uv.AttrBold})
	cx += drawTextAt(scr, cx, hdr.Min.Y, max(0, hdr.Max.X-cx), title, uv.Style{Fg: tFg, Bg: hdrBg, Attrs: uv.AttrBold})
	drawTextAt(scr, cx, hdr.Min.Y, max(0, hdr.Max.X-cx), fmt.Sprintf(" (%d)", len(m.buckets[b])), uv.Style{Fg: cFg, Bg: hdrBg})
	if hits != nil {
		bucketIdx := int(b)
		hits.OnClick(hdr, func(_, _ int) {
			m.col = bucketIdx
			m.syncSelectedFromCol()
			m.app.loop.markFrameDirty()
		})
	}
	body := uv.Rect(r.Min.X, r.Min.Y+1, r.Dx(), r.Dy()-1)
	m.drawKanbanColumnCards(scr, body, b, activeCol, mp, hits)
}

func (m *boardModal) drawKanbanColumnCards(scr uv.Screen, body uv.Rectangle, b boardBucket, activeCol bool, mp *modalPalette, hits *HitMap) {
	if body.Empty() {
		return
	}
	cards := m.buckets[b]
	cardH := 3
	if body.Dy() < 6 {
		cardH = 2
	}
	if body.Dy() < 2 {
		cardH = 1
	}
	visCards := max(1, body.Dy()/cardH)
	m.colVisible[b] = visCards
	content, vscroll, hasBar := splitModalListRect(body, len(cards), visCards)
	if hasBar {
		vscroll = uv.Rect(vscroll.Min.X, body.Min.Y, vscroll.Dx(), max(1, body.Dy()))
	}
	m.scroll[b] = clampListScroll(m.row[b], m.scroll[b], len(cards), visCards)

	if len(cards) == 0 {
		msgFg := ensureContrast(mp.mutedFg, mp.boxBg, mp.primaryFg, m.inkPole(), minModalMutedContrast)
		ex := cardTextStartX(content)
		drawTextAt(scr, ex, body.Min.Y, max(1, content.Max.X-ex-1), "— empty", uv.Style{Fg: msgFg, Bg: mp.boxBg})
	} else {
		for slot := range visCards {
			idx := m.scroll[b] + slot
			if idx >= len(cards) {
				break
			}
			y := body.Min.Y + slot*cardH
			if y+cardH > body.Max.Y {
				break
			}
			cr := uv.Rect(content.Min.X, y, content.Dx(), cardH)
			m.drawCard(scr, cr, &cards[idx], activeCol && idx == m.row[b], mp)
		}
	}
	m.registerColumnControls(scr, &boardColCtrl{
		body: body, content: content, vscroll: vscroll, hasBar: hasBar,
		bucket: b, visCards: visCards, cardH: cardH,
	}, mp, hits)
}

type boardColCtrl struct {
	body     uv.Rectangle
	content  uv.Rectangle
	vscroll  uv.Rectangle
	hasBar   bool
	bucket   boardBucket
	visCards int
	cardH    int
}

type boardMobileCtrl struct {
	area    uv.Rectangle
	content uv.Rectangle
	vscroll uv.Rectangle
	hasBar  bool
	acc     []boardAccRow
	rowH    int
}

type boardDragSpec struct {
	rect        uv.Rectangle
	startY      int
	startScroll int
	rowH        int
	bucket      boardBucket
	target      *boardAccRow
	addr        string
	onScroll    func(int)
}

func (m *boardModal) registerColumnControls(scr uv.Screen, c *boardColCtrl, mp *modalPalette, hits *HitMap) {
	b, visCards, cardH := c.bucket, c.visCards, max(1, c.cardH)
	onScroll := func(next int) {
		m.scroll[b] = next
		m.col = int(b)
		m.row[b] = modalListScrollCursor(m.row[b], next, len(m.buckets[b]), visCards)
		m.syncSelectedFromCol()
	}
	drawnAddrs := make([]string, visCards)
	for slot := range visCards {
		idx := m.scroll[b] + slot
		if idx >= 0 && idx < len(m.buckets[b]) {
			drawnAddrs[slot] = m.buckets[b][idx].addr
		}
	}
	if hits != nil && !c.content.Empty() {
		rect := c.content
		hits.OnDrag(rect, func(_, sy int) (onMove, onEnd func(x, y int)) {
			startScroll := m.scroll[b]
			slot := (sy - rect.Min.Y) / cardH
			var addr string
			if slot >= 0 && slot < len(drawnAddrs) {
				addr = drawnAddrs[slot]
			}
			return m.makeColDragHandlers(&boardDragSpec{
				rect: rect, startY: sy, startScroll: startScroll,
				rowH: cardH, bucket: b, addr: addr, onScroll: onScroll,
			})
		})
	}
	if c.hasBar {
		drawModalVScroll(scr, hits, mp, &modalVScrollSpec{
			rect: c.vscroll, scroll: m.scroll[b], total: len(m.buckets[b]), visible: visCards,
			onScroll: onScroll, onRedraw: m.app.loop.markFrameDirty,
		})
	}
	if hits != nil {
		hits.OnWheel(c.body, func(_, _, delta int) {
			m.col = int(b)
			if delta > 0 {
				m.row[b] = max(0, m.row[b]-1)
			} else {
				m.row[b] = min(max(0, len(m.buckets[b])-1), m.row[b]+1)
			}
			m.syncSelectedFromCol()
			m.app.loop.markFrameDirty()
		})
	}
}

func (m *boardModal) makeColDragHandlers(sp *boardDragSpec) (onMove, onEnd func(int, int)) {
	dragged := false
	onMove = func(_, my int) {
		if my == sp.startY && !dragged {
			return
		}
		dragged = true
		maxScroll := max(0, len(m.buckets[sp.bucket])-m.colVisible[sp.bucket])
		deltaCards := (sp.startY - my) / sp.rowH
		sp.onScroll(max(0, min(maxScroll, sp.startScroll+deltaCards)))
		m.app.loop.markFrameDirty()
	}
	onEnd = func(ex, ey int) {
		if dragged || sp.addr == "" || !uv.Pos(ex, ey).In(sp.rect) {
			return
		}
		term, live := m.app.session.Terminal(sp.addr)
		if !live || !term.IsLive() {
			return
		}
		if b, idx, ok := m.findCardAddr(sp.addr); ok {
			m.col = int(b)
			m.row[b] = idx
			m.selectedAddr = sp.addr
			m.hasSelected = true
			m.focusCardAndClose(sp.addr)
		}
	}
	return onMove, onEnd
}

func fillBoardRow(scr uv.Screen, r uv.Rectangle, sel bool, mp *modalPalette, useSpan bool) color.Color {
	fillRect(scr, r, uv.Style{Bg: mp.rowBg})
	if !sel {
		return mp.rowBg
	}
	hl := r
	if useSpan && mp.hlMaxX > mp.hlMinX {
		hl.Min.X = max(r.Min.X, mp.hlMinX)
		hl.Max.X = min(r.Max.X, mp.hlMaxX)
	}
	if !hl.Empty() {
		fillRect(scr, hl, uv.Style{Bg: mp.cursorBg})
	}
	return mp.cursorBg
}

func (m *boardModal) drawCard(scr uv.Screen, r uv.Rectangle, c *boardCard, sel bool, mp *modalPalette) {
	pole := m.inkPole()
	bg := fillBoardRow(scr, r, sel, mp, m.isAccordionMode())
	nameFg := ensureContrast(mp.primaryFg, bg, mp.primaryFg, pole, minModalTextContrast)
	if sel {
		nameFg = ensureContrast(mp.cursorFg, bg, mp.cursorFg, pole, minModalTextContrast)
	}
	x, maxX := cardTextStartX(r), r.Max.X-1
	if maxX <= x {
		return
	}
	mutedFg := ensureContrast(mp.mutedFg, bg, nameFg, pole, minModalMutedContrast)
	right := ""
	if c.pinned {
		right += "★"
	}
	if c.unseenDone {
		right += "•"
	}
	rw := ansi.StringWidth(right)
	cx := x
	if c.icon != "" && maxX-cx > 6 {
		iFg := ensureContrast(c.iconColor, bg, nameFg, pole, minModalMutedContrast)
		cx += drawTextAt(scr, cx, r.Min.Y, maxX-cx, c.icon+" ", uv.Style{Fg: iFg, Bg: bg})
	}
	var nameAttrs uint8
	if sel {
		nameAttrs = uv.AttrBold
	}
	drawTextAt(scr, cx, r.Min.Y, max(1, maxX-cx-rw), truncateText(c.name, max(1, maxX-cx-rw)), uv.Style{Fg: nameFg, Bg: bg, Attrs: nameAttrs})
	if rw > 0 {
		badgeFg := ensureContrast(mp.warnFg, bg, nameFg, pole, minModalMutedContrast)
		drawTextAt(scr, maxX-rw, r.Min.Y, rw, right, uv.Style{Fg: badgeFg, Bg: bg, Attrs: uv.AttrBold})
	}
	if r.Dy() < 2 {
		return
	}
	m.drawCardMetaRows(scr, r, c, x, maxX, uv.Style{Fg: mutedFg, Bg: bg})
}

func (m *boardModal) drawCardMetaRows(scr uv.Screen, r uv.Rectangle, c *boardCard, x, maxX int, st uv.Style) {
	metaR := c.localAddr + " " + c.ageText
	mrw := min(max(0, maxX-x-4), ansi.StringWidth(metaR))
	if mrw > 0 {
		drawTextAt(scr, maxX-mrw, r.Min.Y+1, mrw, truncateText(metaR, mrw), st)
	}
	avail := max(1, maxX-x-mrw-1)
	crumb := c.breadcrumb
	if c.machine != "" {
		host := " ◦ " + c.machine
		if hw := ansi.StringWidth(host); avail > hw+3 {
			crumb = truncateText(crumb, avail-hw) + host
		} else {
			crumb += host
		}
	}
	drawTextAt(scr, x, r.Min.Y+1, avail, truncateText(crumb, avail), st)
	showStatus := c.triage == triageBlocked || c.triage == triageError || c.triage == triageWorking
	if r.Dy() >= 3 && showStatus && c.statusText != "" {
		drawTextAt(scr, x, r.Min.Y+2, max(1, maxX-x), truncateText(c.statusText, max(1, maxX-x)), st)
	}
}

func (m *boardModal) drawMobileAccordion(scr uv.Screen, area uv.Rectangle, mp *modalPalette, hits *HitMap) {
	acc := m.accordionRows()
	rowH := 1
	if area.Dy() >= 10 {
		rowH = 2
	}
	visible := max(1, area.Dy()/rowH)
	m.accVisible = visible
	content, vscroll, hasBar := splitModalListRect(area, len(acc), visible)
	m.accScroll = clampListScroll(m.accCursor, m.accScroll, len(acc), visible)

	for slot := range visible {
		idx := m.accScroll + slot
		if idx >= len(acc) {
			break
		}
		y := area.Min.Y + slot*rowH
		if y >= area.Max.Y {
			break
		}
		sel := idx == m.accCursor
		if acc[idx].isHeader {
			m.drawAccordionHeader(scr, uv.Rect(content.Min.X, y, content.Dx(), 1), acc[idx].bucket, sel, mp)
		} else if acc[idx].cardIdx < len(m.buckets[acc[idx].bucket]) {
			ch := min(rowH, area.Max.Y-y)
			m.drawCard(scr, uv.Rect(content.Min.X, y, content.Dx(), ch), &m.buckets[acc[idx].bucket][acc[idx].cardIdx], sel, mp)
		}
	}
	m.registerMobileControls(scr, &boardMobileCtrl{
		area: area, content: content, vscroll: vscroll, hasBar: hasBar, acc: acc, rowH: rowH,
	}, mp, hits)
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

func (m *boardModal) registerMobileControls(scr uv.Screen, c *boardMobileCtrl, mp *modalPalette, hits *HitMap) {
	acc, rowH := c.acc, max(1, c.rowH)
	onScroll := func(next int) {
		m.accScroll = next
		cur := m.accordionRows()
		m.accCursor = modalListScrollCursor(m.accCursor, next, len(cur), m.accVisible)
		m.syncSelectedFromAcc(cur)
	}
	type drawnMobSlot struct {
		target *boardAccRow
		addr   string
	}
	drawnSlots := make([]drawnMobSlot, m.accVisible)
	for slot := range m.accVisible {
		idx := m.accScroll + slot
		if idx < 0 || idx >= len(acc) {
			break
		}
		cp := acc[idx]
		ds := drawnMobSlot{target: &cp}
		if !cp.isHeader && cp.cardIdx < len(m.buckets[cp.bucket]) {
			ds.addr = m.buckets[cp.bucket][cp.cardIdx].addr
		}
		drawnSlots[slot] = ds
	}
	if hits != nil && !c.content.Empty() {
		rect := c.content
		hits.OnDrag(rect, func(_, sy int) (onMove, onEnd func(x, y int)) {
			startScroll := m.accScroll
			slot := (sy - rect.Min.Y) / rowH
			var target *boardAccRow
			var addr string
			if slot >= 0 && slot < len(drawnSlots) {
				target = drawnSlots[slot].target
				addr = drawnSlots[slot].addr
			}
			return m.makeMobileDragHandlers(&boardDragSpec{
				rect: rect, startY: sy, startScroll: startScroll,
				rowH: rowH, target: target, addr: addr, onScroll: onScroll,
			})
		})
	}
	if c.hasBar {
		drawModalVScroll(scr, hits, mp, &modalVScrollSpec{
			rect: c.vscroll, scroll: m.accScroll, total: len(acc), visible: m.accVisible,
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

func (m *boardModal) makeMobileDragHandlers(sp *boardDragSpec) (onMove, onEnd func(int, int)) {
	dragged := false
	onMove = func(_, my int) {
		if my == sp.startY && !dragged {
			return
		}
		dragged = true
		maxScroll := max(0, len(m.accordionRows())-m.accVisible)
		sp.onScroll(max(0, min(maxScroll, sp.startScroll+(sp.startY-my)/sp.rowH)))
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

func (m *boardModal) focusCardAndClose(addr string) {
	a := m.app
	a.input.drag = dragLatch{}
	a.input.popModalNow(modalBoardID)
	a.panels.focus = panelNone
	a.focusOrMountTerminal(addr)
	a.loop.markFrameDirty()
}

func (m *boardModal) toggleSelectedSeen() {
	card, ok := m.activeCard()
	if !ok {
		return
	}
	term, exists := m.app.session.Terminal(card.addr)
	if !exists {
		return
	}
	if ts := term.TriageState(); ts == triageBlocked || ts == triageError || ts == triageWorking {
		m.app.showToastNow("Only Done/Idle agents toggle seen", false)
		return
	}
	if term.HasUnseenDone() {
		m.sendSeenForAddr(card.addr)
		return
	}
	m.markSelectedUnseen(card.addr, &term)
}

func (m *boardModal) markSelectedUnseen(addr string, term *ship.Terminal) {
	switch {
	case term.Turn > 0:
		delete(m.app.sync.seenSentTurn, addr)
		m.applyOptimisticLabel(addr, ship.LabelSeen, strconv.FormatUint(term.Turn-1, 10), "Unseen")
	case term.Status != nil && term.Status.State == triageDone:
		delete(m.app.sync.seenSentTurn, addr)
		m.applyOptimisticLabel(addr, ship.LabelSeen, "", "Unseen")
	default:
		m.app.showToastNow("No completed turn to mark unseen", false)
	}
}

func (m *boardModal) markAllDoneSeen() {
	done := m.buckets[boardDone]
	count := 0
	for i := range done {
		if m.sendSeenForAddr(done[i].addr) {
			count++
		}
	}
	if count == 0 {
		m.app.showToastNow("No unseen done agents", false)
		return
	}
	m.app.showToastNow(fmt.Sprintf("Marked %d done agent(s) seen", count), false)
}

func (m *boardModal) sendSeenForAddr(addr string) bool {
	term, ok := m.app.session.Terminal(addr)
	if !ok || !term.ShouldAdvanceSeen(term.Turn) {
		return false
	}
	m.applyOptimisticLabel(addr, ship.LabelSeen, strconv.FormatUint(term.Turn, 10), "Seen")
	return true
}

func (m *boardModal) toggleSelectedPin() {
	card, ok := m.activeCard()
	if !ok {
		return
	}
	term, exists := m.app.session.Terminal(card.addr)
	if !exists {
		return
	}
	val := "1"
	if term.IsPinned() {
		val = ""
	}
	m.applyOptimisticLabel(card.addr, ship.LabelPinned, val, "Pin")
}

func (m *boardModal) applyOptimisticLabel(addr, labelKey, val, opName string) {
	a := m.app
	if a.input.renameTracks == nil {
		a.input.renameTracks = make(map[string]*paneRenameTrack)
	}
	trackKey := addr + "\x00" + labelKey
	tr := a.input.renameTracks[trackKey]
	if tr == nil || tr.inFlight == 0 {
		var baseVal string
		var hasBase bool
		if term, ok := a.session.Terminal(addr); ok && term.Labels != nil {
			baseVal, hasBase = term.Labels[labelKey]
		}
		tr = &paneRenameTrack{baseVal: baseVal, hasBase: hasBase}
		a.input.renameTracks[trackKey] = tr
	}
	tr.seq++
	tr.inFlight++
	tr.lastWrittenVal = val
	tr.lastWrittenHas = val != ""
	call := boardLabelCall{
		trackKey: trackKey, addr: addr, labelKey: labelKey,
		val: val, seq: tr.seq, opName: opName,
	}
	setSingleTerminalLabel(a.session, addr, labelKey, val, val != "")
	m.refresh()
	a.loop.markFrameDirty()

	client := a.sync.client
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, modalRPCTimeout)
		defer cancel()
		_, err := client.SetLabels(ctx, addr, map[string]string{labelKey: val})
		a.loop.post(func() {
			m.finishOptimisticLabel(&call, err)
		})
	})
}

func (m *boardModal) finishOptimisticLabel(call *boardLabelCall, err error) {
	a := m.app
	tr := a.input.renameTracks[call.trackKey]
	if tr != nil {
		tr.inFlight--
	}
	if err != nil {
		m.rollbackOptimisticLabel(tr, call)
		a.showToastNow(fmt.Sprintf("%s failed: %v", call.opName, err), true)
	} else if tr != nil && call.seq > tr.lastAcceptedSeq {
		tr.lastAcceptedSeq = call.seq
		tr.baseVal = call.val
		tr.hasBase = call.val != ""
		if tr.inFlight == 0 && call.seq < tr.seq {
			setSingleTerminalLabel(a.session, call.addr, call.labelKey, call.val, call.val != "")
			tr.lastWrittenVal = call.val
			tr.lastWrittenHas = call.val != ""
		}
	}
	m.refresh()
	a.loop.markFrameDirty()
}

func (m *boardModal) rollbackOptimisticLabel(tr *paneRenameTrack, call *boardLabelCall) {
	if tr == nil {
		return
	}
	cur, ok := m.app.session.Terminal(call.addr)
	if !ok {
		return
	}
	curVal, curHas := cur.Labels[call.labelKey]
	if curHas != tr.lastWrittenHas || curVal != tr.lastWrittenVal {
		return
	}
	if (tr.inFlight == 0 && tr.lastAcceptedSeq < tr.seq) || tr.seq == call.seq {
		setSingleTerminalLabel(m.app.session, call.addr, call.labelKey, tr.baseVal, tr.hasBase)
		tr.lastWrittenVal = tr.baseVal
		tr.lastWrittenHas = tr.hasBase
	}
}
