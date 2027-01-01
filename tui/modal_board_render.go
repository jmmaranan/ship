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
	mp.borderStyle = m.app.cfg.BorderStyle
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
	if rem := bar.Max.X - cx - 5; rem > 0 {
		drawTextAt(scr, cx, bar.Min.Y, rem, cnt, uv.Style{Fg: mp.headerMutedFg, Bg: mp.headerBg})
	}
	if bar.Dx() >= 22 {
		drawModalClosePill(scr, bar, mp, hits, func() {
			m.app.input.drag = dragLatch{}
			m.app.input.popModalNow(modalBoardID)
		})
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
	viewH := max(1, body.Dy())
	cardH := columnCardHeight(viewH)
	showHeaders := showBoardWsHeaders(viewH, cardH)
	lay := buildColumnLayout(cards, cardH, showHeaders)
	content, vscroll, hasBar := splitModalListRect(body, lay.totalLines, viewH)
	if hasBar {
		vscroll = uv.Rect(vscroll.Min.X, body.Min.Y, vscroll.Dx(), viewH)
	}
	m.scroll[b] = clampBoardScroll(m.row[b], m.scroll[b], &lay, viewH)
	m.colVisible[b] = boardPageVisibleCount(&lay, viewH)

	var drawn []drawnColSpan
	if len(cards) == 0 {
		msgFg := ensureContrast(mp.mutedFg, mp.boxBg, mp.primaryFg, m.inkPole(), minModalMutedContrast)
		ex := cardTextStartX(content, false)
		drawTextAt(scr, ex, body.Min.Y, max(1, content.Max.X-ex-1), "— empty", uv.Style{Fg: msgFg, Bg: mp.boxBg})
	} else {
		drawn = m.renderColumnEntries(scr, content, b, activeCol, &lay, mp)
	}
	m.registerColumnControls(scr, &boardColCtrl{
		body: body, content: content, vscroll: vscroll, hasBar: hasBar,
		bucket: b, layout: lay, drawn: drawn,
	}, mp, hits)
}

func (m *boardModal) renderColumnEntries(
	scr uv.Screen,
	content uv.Rectangle,
	b boardBucket,
	activeCol bool,
	lay *boardVisualLayout,
	mp *modalPalette,
) []drawnColSpan {
	pole := m.inkPole()
	for i := range lay.headers {
		y := content.Min.Y + (lay.headers[i].line - m.scroll[b])
		if y < content.Min.Y || y >= content.Max.Y {
			continue
		}
		drawWorkspaceSubheader(scr, uv.Rect(content.Min.X, y, content.Dx(), 1), content.Min.X+1, &lay.headers[i], mp, pole)
	}
	cards := m.buckets[b]
	drawn := make([]drawnColSpan, 0, len(cards))
	viewH := content.Dy()
	for i := range cards {
		sp := lay.spans[i]
		top := content.Min.Y + (sp.startLine - m.scroll[b])
		if top < content.Min.Y || top >= content.Max.Y {
			continue
		}
		visBot := min(content.Max.Y, top+sp.height)
		showSpace := sp.headerLine < 0 || sp.headerLine < m.scroll[b] || sp.headerLine >= m.scroll[b]+viewH
		m.drawCard(scr, uv.Rect(content.Min.X, top, content.Dx(), visBot-top), &cards[i], activeCol && i == m.row[b], &boardCardOpt{mp: mp, showSpace: showSpace})
		drawn = append(drawn, drawnColSpan{minY: top, maxY: visBot, addr: cards[i].addr})
	}
	return drawn
}

type drawnColSpan struct {
	minY int
	maxY int
	addr string
}

type boardColCtrl struct {
	body    uv.Rectangle
	content uv.Rectangle
	vscroll uv.Rectangle
	hasBar  bool
	bucket  boardBucket
	layout  boardVisualLayout
	drawn   []drawnColSpan
}

type boardDragSpec struct {
	rect        uv.Rectangle
	startY      int
	startScroll int
	totalLines  int
	viewH       int
	bucket      boardBucket
	addr        string
	onScroll    func(int)
}

func findDrawnColSpan(spans []drawnColSpan, sy int) string {
	for i := range spans {
		if sy >= spans[i].minY && sy < spans[i].maxY {
			return spans[i].addr
		}
	}
	return ""
}

func (m *boardModal) registerColumnControls(scr uv.Screen, c *boardColCtrl, mp *modalPalette, hits *HitMap) {
	b := c.bucket
	viewH := max(1, c.body.Dy())
	effTotal := boardMaxScroll(&c.layout, viewH) + viewH
	onScroll := func(next int) {
		cardH := columnCardHeight(viewH)
		lay := buildColumnLayout(m.buckets[b], cardH, showBoardWsHeaders(viewH, cardH))
		maxScroll := boardMaxScroll(&lay, viewH)
		snapped := snapBoardScroll(max(0, min(maxScroll, next)), &lay, -1, maxScroll)
		m.scroll[b] = snapped
		m.col = int(b)
		m.colVisible[b] = boardPageVisibleCount(&lay, viewH)
		m.row[b] = boardCursorForScroll(m.row[b], snapped, &lay, viewH)
		m.syncSelectedFromCol()
	}
	if hits != nil && !c.content.Empty() {
		rect := c.content
		drawn := c.drawn
		hits.OnDrag(rect, func(_, sy int) (onMove, onEnd func(x, y int)) {
			addr := findDrawnColSpan(drawn, sy)
			return m.makeColDragHandlers(&boardDragSpec{
				rect: rect, startY: sy, startScroll: m.scroll[b],
				totalLines: effTotal, viewH: viewH,
				bucket: b, addr: addr, onScroll: onScroll,
			})
		})
	}
	if c.hasBar {
		drawModalVScroll(scr, hits, mp, &modalVScrollSpec{
			rect: c.vscroll, scroll: m.scroll[b], total: effTotal, visible: viewH,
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
		maxScroll := max(0, sp.totalLines-sp.viewH)
		sp.onScroll(max(0, min(maxScroll, sp.startScroll+(sp.startY-my))))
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

type boardCardOpt struct {
	mp        *modalPalette
	showSpace bool
}

func boardCardRightID(c *boardCard, showSpace bool, avail int) string {
	if avail <= 4 {
		return ""
	}
	minNameCols := min(8, max(1, ansi.StringWidth(c.name)))
	maxRight := max(0, avail-minNameCols-1)
	if maxRight < ansi.StringWidth(c.localAddr) {
		maxRight = max(0, avail-2)
	}
	unmountedRemote := c.spaceKey == "" && c.machine != ""
	if showSpace && c.spaceLabel != "" {
		if full := hiddenSpaceRightLabel(c, unmountedRemote, maxRight); full != "" {
			return full
		}
	}
	if unmountedRemote {
		// Prefer "<addr> ◦ <machine>" over truncating "unmounted" or dropping the ID.
		if short := fitAddrWithMachine(c.localAddr, c.machine, maxRight); short != "" {
			return short
		}
	}
	if ansi.StringWidth(c.localAddr) <= avail-2 {
		return c.localAddr
	}
	return ""
}

func hiddenSpaceRightLabel(c *boardCard, unmountedRemote bool, maxRight int) string {
	if unmountedRemote {
		full := c.spaceName + " ◦ " + c.machine + " · " + c.localAddr
		if ansi.StringWidth(full) <= maxRight {
			return full
		}
		return ""
	}
	return formatHiddenSpaceRight(c, maxRight)
}

func fitAddrWithMachine(localAddr, machine string, maxW int) string {
	const sep = " ◦ "
	if maxW <= 0 {
		return ""
	}
	full := localAddr + sep + machine
	if ansi.StringWidth(full) <= maxW {
		return full
	}
	machBudget := maxW - ansi.StringWidth(localAddr) - ansi.StringWidth(sep)
	if machBudget >= 2 {
		return localAddr + sep + truncateText(machine, machBudget)
	}
	return ""
}

func formatHiddenSpaceRight(c *boardCard, maxW int) string {
	addrPart := " · " + c.localAddr
	wsBudget := maxW - ansi.StringWidth(addrPart)
	if wsBudget < 2 {
		return ""
	}
	name := c.spaceName
	if name == "" {
		name = c.spaceLabel
	}
	return formatWithHostSuffix(name, c.machine, wsBudget) + addrPart
}

type boardCardRightStyle struct {
	badgeFg color.Color
	mutedFg color.Color
	bg      color.Color
}

func drawBoardCardRight(scr uv.Screen, span uv.Rectangle, c *boardCard, opt *boardCardOpt, st *boardCardRightStyle) int {
	avail := span.Dx()
	starW := 0
	if c.pinned && avail > 3 {
		starW = 1
	}
	idAvail := avail - starW
	if starW > 0 {
		idAvail--
	}
	idText := boardCardRightID(c, opt.showSpace, idAvail)
	idW := ansi.StringWidth(idText)
	rightW := idW
	if starW > 0 {
		rightW += starW
		if idW > 0 {
			rightW++
		}
	}
	if rightW == 0 {
		return 0
	}
	rx := span.Max.X - rightW
	if starW > 0 {
		rx += drawTextAt(scr, rx, span.Min.Y, 1, "★", uv.Style{Fg: st.badgeFg, Bg: st.bg, Attrs: uv.AttrBold})
		if idW > 0 {
			rx++
		}
	}
	if idW > 0 {
		drawTextAt(scr, rx, span.Min.Y, idW, idText, uv.Style{Fg: st.mutedFg, Bg: st.bg})
	}
	return rightW
}

func (m *boardModal) drawCard(scr uv.Screen, r uv.Rectangle, c *boardCard, sel bool, opt *boardCardOpt) {
	mp := opt.mp
	pole := m.inkPole()
	bg := fillBoardRow(scr, r, sel, mp, m.isAccordionMode())
	nameFg := ensureContrast(mp.primaryFg, bg, mp.primaryFg, pole, minModalTextContrast)
	if sel {
		nameFg = ensureContrast(mp.cursorFg, bg, mp.cursorFg, pole, minModalTextContrast)
	}
	x, maxX := cardTextStartX(r, m.isAccordionMode()), r.Max.X-1
	if maxX <= x {
		return
	}
	mutedFg := ensureContrast(mp.mutedFg, bg, nameFg, pole, minModalMutedContrast)
	cx := x
	if c.icon != "" && maxX-cx > 6 {
		iFg := ensureContrast(c.iconColor, bg, nameFg, pole, minModalMutedContrast)
		cx += drawTextAt(scr, cx, r.Min.Y, maxX-cx, c.icon+" ", uv.Style{Fg: iFg, Bg: bg})
	}
	badgeFg := ensureContrast(mp.warnFg, bg, nameFg, pole, minModalMutedContrast)
	rightW := drawBoardCardRight(scr, uv.Rect(cx, r.Min.Y, maxX-cx, 1), c, opt, &boardCardRightStyle{
		badgeFg: badgeFg, mutedFg: mutedFg, bg: bg,
	})
	nameMax := max(1, maxX-cx-rightW)
	if rightW > 0 {
		nameMax = max(1, maxX-cx-rightW-1)
	}
	var nameAttrs uint8
	if sel {
		nameAttrs = uv.AttrBold
	}
	drawTextAt(scr, cx, r.Min.Y, nameMax, truncateText(c.name, nameMax), uv.Style{Fg: nameFg, Bg: bg, Attrs: nameAttrs})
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
		a.activity.recordErrorAndToast("label.set", fmt.Sprintf("%s failed: %v", call.opName, err), err, call.addr, a.showToastNow)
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
