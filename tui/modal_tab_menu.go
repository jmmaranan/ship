package tui

import (
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

type tabMenuRow struct {
	idx      int
	machine  string
	spaceID  string
	tabID    string
	label    string
	isActive bool
	working  bool
}

type tabMenuModal struct {
	app           *App
	spaceKey      string
	anchorRightX  int
	anchorY       int
	cursor        int
	scroll        int
	visible       int
	selectedTabID string
}

func (in *inputState) hasTabMenuModal() bool {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if in.modals[i].modal.ID() == modalTabMenuID {
			return true
		}
	}
	return false
}

func (in *inputState) toggleTabMenuModal(anchorRightX, anchorY int) {
	if in.popModalNow(modalTabMenuID) {
		return
	}
	a := in.app
	machine, spaceID, activeTabID, _ := a.session.ActiveCursor()
	m := &tabMenuModal{
		app:           a,
		spaceKey:      machine + "\x00" + spaceID,
		anchorRightX:  anchorRightX,
		anchorY:       anchorY,
		selectedTabID: activeTabID,
	}
	rows := m.rows()
	if len(rows) == 0 {
		return
	}
	for i := range rows {
		if rows[i].tabID == activeTabID {
			m.cursor = i
			break
		}
	}
	in.pushModalNow(m)
}

func (m *tabMenuModal) ID() string { return modalTabMenuID }

func (m *tabMenuModal) DimBackdrop() bool { return false }

func (m *tabMenuModal) rows() []tabMenuRow {
	a := m.app
	machine, spaceID, activeTabID, _ := a.session.ActiveCursor()
	if machine+"\x00"+spaceID != m.spaceKey {
		return nil
	}
	md, ok := a.session.Doc(machine)
	if !ok {
		return nil
	}
	sp := findSpaceByID(md.Doc.Spaces, spaceID)
	if sp == nil || len(sp.Tabs) == 0 {
		return nil
	}
	zoomed := a.session.IsZoomed()
	out := make([]tabMenuRow, len(sp.Tabs))
	for i := range sp.Tabs {
		tb := &sp.Tabs[i]
		isActive := tb.ID == activeTabID
		num := strconv.Itoa(i + 1)
		name := a.comp.resolvedTabName(machine, tb, num)
		if name == "" {
			name = num
		}
		label := name
		if name != num {
			label = num + ":" + name
		}
		if isActive && zoomed {
			label += " ⤢"
		}
		out[i] = tabMenuRow{
			idx:      i,
			machine:  machine,
			spaceID:  spaceID,
			tabID:    tb.ID,
			label:    label,
			isActive: isActive,
			working:  tabHasWorkingAgent(a.session, machine, tb),
		}
	}
	return out
}

func (m *tabMenuModal) availRect(full uv.Rectangle) uv.Rectangle {
	if full.Empty() {
		return full
	}
	avail := full
	if m.app.isMobile() {
		if bh := mobileBottomBarHeight(full.Dy()); bh > 0 && full.Dy() > bh {
			avail = uv.Rect(full.Min.X, full.Min.Y, full.Dx(), full.Dy()-bh)
		}
		return avail
	}
	if m.app.cfg.StatusBar && full.Dy() >= 4 {
		avail = uv.Rect(full.Min.X, full.Min.Y, full.Dx(), full.Dy()-1)
	}
	return avail
}

func (m *tabMenuModal) Bounds(full uv.Rectangle) uv.Rectangle {
	rows := m.rows()
	if len(rows) == 0 || full.Empty() {
		return uv.Rectangle{}
	}
	avail := m.availRect(full)
	if avail.Empty() {
		return uv.Rectangle{}
	}
	maxLabelW := 0
	for i := range rows {
		w := ansi.StringWidth(rows[i].label)
		if rows[i].working && m.app.cfg.IconStyle != iconStyleOff {
			w += 2
		}
		if w > maxLabelW {
			maxLabelW = w
		}
	}
	bordered := avail.Dx() >= 6 && avail.Dy() >= 4
	padChrome := 4
	if bordered {
		padChrome = 6
	}
	w := min(max(20, maxLabelW+padChrome), max(min(12, avail.Dx()), avail.Dx()))
	prefH := len(rows)
	if bordered {
		prefH += 2
	}
	anchorRightX, anchorY := m.anchorRightX, m.anchorY
	if m.app.comp.tabScroll.dropRightX > 0 {
		anchorRightX = m.app.comp.tabScroll.dropRightX
		anchorY = m.app.comp.tabScroll.dropAnchorY
	}
	y, h := computeTabMenuVertical(prefH, anchorY, avail)
	x := max(avail.Min.X, min(avail.Max.X-w, anchorRightX-w))
	return uv.Rect(x, y, w, h)
}

func computeTabMenuVertical(prefH, anchorY int, avail uv.Rectangle) (y, h int) {
	belowH := avail.Max.Y - anchorY
	if belowH >= min(prefH, 4) && belowH > 0 {
		return anchorY, min(prefH, belowH)
	}
	minH := min(3, avail.Dy())
	h = min(prefH, max(minH, avail.Dy()))
	y = anchorY
	if y+h > avail.Max.Y {
		if aboveY := y - h - 1; aboveY >= avail.Min.Y {
			y = aboveY
		} else {
			y = max(avail.Min.Y, avail.Max.Y-h)
		}
	}
	y = max(avail.Min.Y, min(avail.Max.Y-h, y))
	return y, h
}

func (m *tabMenuModal) syncSelection(rows []tabMenuRow) {
	if len(rows) == 0 {
		m.cursor = 0
		m.scroll = 0
		m.selectedTabID = ""
		return
	}
	if m.selectedTabID != "" {
		for i := range rows {
			if rows[i].tabID == m.selectedTabID {
				m.cursor = i
				return
			}
		}
	}
	m.cursor = max(0, min(len(rows)-1, m.cursor))
	m.selectedTabID = rows[m.cursor].tabID
}

func (m *tabMenuModal) setCursor(rows []tabMenuRow, idx int) {
	if len(rows) == 0 {
		m.cursor = 0
		m.selectedTabID = ""
		return
	}
	m.cursor = max(0, min(len(rows)-1, idx))
	m.selectedTabID = rows[m.cursor].tabID
	ensureScrollShowsCursor(&m.scroll, m.cursor, len(rows), max(1, m.visible))
}

func (m *tabMenuModal) selectTabRow(row *tabMenuRow) {
	a := m.app
	a.input.popModalNow(modalTabMenuID)
	md, ok := a.session.Doc(row.machine)
	if !ok {
		return
	}
	sp := findSpaceByID(md.Doc.Spaces, row.spaceID)
	if sp == nil || m.findTabIndexSafe(sp, row.tabID) < 0 {
		return
	}
	a.panels.focus = panelNone
	a.comp.tabScroll.manual = false
	a.session.SelectTab(row.machine, row.spaceID, row.tabID)
	a.sync.reconcileAttachments()
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func (m *tabMenuModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	rows := m.rows()
	if !m.app.isMobile() || len(rows) <= 1 {
		m.app.input.popModalNow(modalTabMenuID)
		return nil
	}
	box := m.Bounds(full)
	if box.Empty() {
		return nil
	}
	m.syncSelection(rows)
	a := m.app
	mp := modalTextStyles(&a.pal, &a.theme)
	mp.borderStyle = a.cfg.BorderStyle
	if hits != nil {
		hits.OnClick(full, func(_, _ int) { a.input.popModalNow(modalTabMenuID) })
		hits.OnClick(box, func(_, _ int) {})
	}
	bordered := box.Dx() >= 6 && box.Dy() >= 4
	fillSt := uv.Style{Fg: mp.primaryFg, Bg: mp.boxBg}
	inner := box
	if bordered {
		drawStyledBox(scr, box, mp.borderStyle, uv.Style{Fg: mp.borderFg, Bg: mp.boxBg}, fillSt)
		inner = uv.Rect(box.Min.X+1, box.Min.Y+1, box.Dx()-2, box.Dy()-2)
	} else {
		fillRect(scr, box, fillSt)
	}
	m.visible = max(1, inner.Dy())
	ensureScrollShowsCursor(&m.scroll, m.cursor, len(rows), m.visible)
	content, vscroll, hasBar := splitModalListRect(inner, len(rows), m.visible)
	for i := 0; i < m.visible && m.scroll+i < len(rows); i++ {
		row := rows[m.scroll+i]
		m.drawRow(scr, uv.Rect(content.Min.X, content.Min.Y+i, content.Dx(), 1), &row, m.scroll+i == m.cursor, &mp, hits)
	}
	if hasBar {
		drawModalVScroll(scr, hits, &mp, &modalVScrollSpec{
			rect:    vscroll,
			scroll:  m.scroll,
			total:   len(rows),
			visible: m.visible,
			onScroll: func(next int) {
				m.scroll = next
				curRows := m.rows()
				m.cursor = modalListScrollCursor(m.cursor, next, len(curRows), m.visible)
				if m.cursor >= 0 && m.cursor < len(curRows) {
					m.selectedTabID = curRows[m.cursor].tabID
				}
			},
			onRedraw: a.loop.markFrameDirty,
		})
	}
	m.registerWheel(box, hits)
	return nil
}

func (m *tabMenuModal) registerWheel(box uv.Rectangle, hits *HitMap) {
	if hits == nil {
		return
	}
	// Register wheel AFTER row OnClick / scrollbar hits so HitMap.dispatchWheel
	// routes wheel events over menu rows to the menu instead of stopping at hitClick.
	hits.OnWheel(box, func(_, _, delta int) {
		if delta == 0 {
			return
		}
		curRows := m.rows()
		m.scroll = clampScroll(m.scroll-delta, len(curRows), max(1, m.visible))
		m.cursor = modalListScrollCursor(m.cursor, m.scroll, len(curRows), max(1, m.visible))
		if m.cursor >= 0 && m.cursor < len(curRows) {
			m.selectedTabID = curRows[m.cursor].tabID
		}
		m.app.loop.markFrameDirty()
	})
}

func (m *tabMenuModal) drawRow(scr uv.Screen, r uv.Rectangle, row *tabMenuRow, sel bool, mp *modalPalette, hits *HitMap) {
	a := m.app
	st := uv.Style{Fg: mp.primaryFg, Bg: mp.rowBg}
	if sel {
		st = uv.Style{Fg: mp.cursorFg, Bg: mp.cursorBg, Attrs: uv.AttrBold}
	}
	fillRect(scr, r, st)
	cx := r.Min.X
	if r.Dx() >= 6 {
		cx++
	}
	if row.isActive {
		markerFg := ensureContrast(mp.activeBg, st.Bg, mp.primaryFg, themeInkPole(&a.theme), minModalTextContrast)
		cx += drawTextAt(scr, cx, r.Min.Y, 2, "● ", uv.Style{Fg: markerFg, Bg: st.Bg, Attrs: uv.AttrBold})
	} else if r.Max.X-cx >= 4 {
		cx += 2
	}
	if row.working && a.cfg.IconStyle != iconStyleOff && r.Max.X-cx >= 4 {
		glyph := workingSpinnerGlyph(a.cfg.AnimateSpinner, a.panels.spinnerFrame)
		spinFg := workingSpinnerFg(&a.pal, &a.theme, st.Bg)
		cx += drawTextAt(scr, cx, r.Min.Y, 2, glyph+" ", uv.Style{Fg: spinFg, Bg: st.Bg, Attrs: uv.AttrBold})
	}
	availW := max(1, r.Max.X-cx)
	drawTextAt(scr, cx, r.Min.Y, availW, truncateText(row.label, availW), st)
	if hits != nil {
		captured := *row
		hits.OnClick(r, func(_, _ int) {
			m.selectTabRow(&captured)
		})
	}
}

func (m *tabMenuModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	rows := m.rows()
	if !m.app.isMobile() || len(rows) <= 1 {
		return true, true
	}
	m.syncSelection(rows)
	if k.Code == uv.KeyEscape || isLockFreePlain(k, 'q') {
		return true, true
	}
	if k.Code == uv.KeyEnter || k.Code == uv.KeySpace {
		m.selectTabRow(&rows[m.cursor])
		return true, false
	}
	if next, ok := modalPageNavKey(k, m.cursor, len(rows), max(1, m.visible), true); ok {
		m.setCursor(rows, next)
		m.app.loop.markFrameDirty()
		return true, false
	}
	if idx, ok := tabMenuDigitKey(k); ok {
		if idx < len(rows) {
			m.selectTabRow(&rows[idx])
		}
		return true, false
	}
	switch {
	case k.Code == uv.KeyDown || isLockFreePlain(k, 'j'):
		m.setCursor(rows, m.cursor+1)
	case k.Code == uv.KeyUp || isLockFreePlain(k, 'k'):
		m.setCursor(rows, m.cursor-1)
	default:
		return true, false
	}
	m.app.loop.markFrameDirty()
	return true, false
}

func (m *tabMenuModal) HandlePaste(_ uv.PasteEvent) bool { return true }

func tabMenuDigitKey(k uv.Key) (int, bool) {
	for ch := '1'; ch <= '9'; ch++ {
		if isLockFreePlain(k, ch) {
			return int(ch - '1'), true
		}
	}
	return 0, false
}

func (m *tabMenuModal) findTabIndexSafe(space *ship.Space, tabID string) int {
	for i := range space.Tabs {
		if space.Tabs[i].ID == tabID {
			return i
		}
	}
	return -1
}

var _ Modal = (*tabMenuModal)(nil)
