package tui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func (m *activityModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	mp := modalTextStyles(&m.app.pal, &m.app.theme)
	mp.borderStyle = m.app.cfg.BorderStyle
	box := m.Bounds(full)
	drawModalFramedBox(scr, full, box, &mp, hits, func() {
		m.app.input.popModalNow(modalActivityID)
	})
	inner := modalFramedInnerRect(full, box)
	if inner.Dy() < 4 || inner.Dx() < 16 {
		return nil
	}
	m.refresh(m.tab)
	m.drawHeaderTabs(scr, inner, &mp, hits)
	mp.hlMinX, mp.hlMaxX = hubTabsSpan(inner)

	bodyY := inner.Min.Y + 1
	if inner.Dy() >= 7 {
		bodyY = inner.Min.Y + 2
	}
	body := uv.Rect(inner.Min.X, bodyY, inner.Dx(), max(1, inner.Max.Y-bodyY))
	m.drawBody(scr, body, &mp, hits)
	return nil
}

func (m *activityModal) drawHeaderTabs(scr uv.Screen, inner uv.Rectangle, mp *modalPalette, hits *HitMap) {
	bar := uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), 1)
	fillRect(scr, bar, uv.Style{Fg: mp.primaryFg, Bg: mp.headerBg})

	unread := m.app.activity.unreadCount()
	errN := m.app.activity.errorCount()
	notifLbl := " Notifications "
	if unread > 0 {
		notifLbl = fmt.Sprintf(" Notifications (%d) ", unread)
	}
	errLbl := " Errors "
	if errN > 0 {
		errLbl = fmt.Sprintf(" Errors (%d) ", errN)
	}
	labels := [activityTabCount]string{notifLbl, errLbl}

	x := bar.Min.X + 1
	for i := range activityTabCount {
		label := labels[i]
		w := ansi.StringWidth(label)
		if x+w > bar.Max.X {
			break
		}
		st := uv.Style{Fg: mp.headerMutedFg, Bg: mp.headerBg}
		if i == m.tab {
			st = uv.Style{Fg: mp.activeFg, Bg: mp.activeBg, Attrs: uv.AttrBold}
		}
		drawTextAt(scr, x, bar.Min.Y, w, label, st)
		if hits != nil {
			target := i
			hits.OnClick(uv.Rect(x, bar.Min.Y, w, 1), func(_, _ int) {
				m.switchTab(target)
				m.app.loop.markFrameDirty()
			})
		}
		x += w + 1
	}
	if bar.Max.X-x >= 10 {
		drawModalClosePill(scr, bar, mp, hits, func() {
			m.app.input.popModalNow(modalActivityID)
		})
	}
}

func (m *activityModal) drawBody(scr uv.Screen, body uv.Rectangle, mp *modalPalette, hits *HitMap) {
	st := m.activeState()
	top := body.Min.Y
	placeholder := "filter notifications…"
	if m.tab == activityTabErrors {
		placeholder = "filter errors…"
	}
	filterRect := uv.Rect(body.Min.X+1, top, max(1, body.Dx()-2), 1)
	st.filter.drawWithState(scr, filterRect, mp, hits, &modalFilterBarOpts{
		prefix:      "/ ",
		placeholder: placeholder,
		active:      st.filtering,
		countText:   fmt.Sprintf("%d/%d", len(st.rows), st.totalRaw),
		onActivate: func() {
			st.filtering = true
			m.app.loop.markFrameDirty()
		},
		onClear: func() {
			st.filter.clear()
			st.filtering = false
			st.cursor = 0
			st.selectedID = ""
			m.refresh(m.tab)
			m.app.loop.markFrameDirty()
		},
	})

	listTop := top + 2
	if body.Dy() <= 3 {
		listTop = top + 1
	}
	availRows := modalListVisibleRows(body.Max.Y, listTop)
	detailH, detailEntry := m.expandedDetailHeight(availRows)
	listH := max(1, availRows-detailH)

	m.drawList(scr, uv.Rect(body.Min.X, listTop, body.Dx(), listH), st, mp, hits)
	if detailH > 0 && detailEntry != nil {
		m.drawErrorDetailPane(scr, uv.Rect(body.Min.X+1, listTop+listH, max(1, body.Dx()-2), detailH), detailEntry, mp)
	}
	badge, hints := m.statusBar(st)
	drawModalStatusBar(scr, body, badge, hints, mp)
}

func (m *activityModal) expandedDetailHeight(availRows int) (int, *activityEntry) {
	if m.tab != activityTabErrors || m.expandedErrID == "" || availRows < 5 {
		return 0, nil
	}
	for i := range m.errs.rows {
		if m.errs.rows[i].ID == m.expandedErrID {
			want := min(7, max(4, availRows/2))
			return want, &m.errs.rows[i]
		}
	}
	return 0, nil
}

func (m *activityModal) drawList(scr uv.Screen, fullList uv.Rectangle, st *activityTabState, mp *modalPalette, hits *HitMap) {
	visible := fullList.Dy()
	st.lastVisible = visible
	contentRect, vscrollRect, hasBar := splitModalListRect(fullList, len(st.rows), visible)
	st.scroll = clampListScroll(st.cursor, st.scroll, len(st.rows), visible)
	m.drawListRows(scr, contentRect, fullList.Min.Y, st, visible, mp)
	m.registerListControls(scr, hits, mp, &activityListGeom{
		full: fullList, content: contentRect, vscroll: vscrollRect, hasBar: hasBar,
		st: st, visible: visible,
	})
}

func (m *activityModal) drawListRows(scr uv.Screen, contentRect uv.Rectangle, topY int, st *activityTabState, visible int, mp *modalPalette) {
	if len(st.rows) == 0 {
		emptyMsg := "No notifications recorded."
		if m.tab == activityTabErrors {
			emptyMsg = "No errors recorded."
		}
		if st.filter.text != "" {
			emptyMsg = "No matching entries."
		}
		drawTextAt(scr, contentRect.Min.X+2, topY, max(1, contentRect.Dx()-4), emptyMsg, uv.Style{Fg: mp.mutedFg, Bg: mp.boxBg})
		return
	}
	now := time.Now()
	for row := range visible {
		idx := st.scroll + row
		if idx >= len(st.rows) {
			break
		}
		r := uv.Rect(contentRect.Min.X, topY+row, contentRect.Dx(), 1)
		if m.tab == activityTabErrors {
			m.drawErrorRow(scr, r, &st.rows[idx], idx == st.cursor, now, mp)
		} else {
			m.drawNotifRow(scr, r, &st.rows[idx], idx == st.cursor, now, mp)
		}
	}
}

type activityListGeom struct {
	full    uv.Rectangle
	content uv.Rectangle
	vscroll uv.Rectangle
	hasBar  bool
	st      *activityTabState
	visible int
}

func (m *activityModal) registerListControls(scr uv.Screen, hits *HitMap, mp *modalPalette, g *activityListGeom) {
	st := g.st
	drawModalListControls(scr, hits, mp, &modalListControls{
		full: g.full, content: g.content, vscroll: g.vscroll, hasBar: g.hasBar,
		scroll: st.scroll, total: len(st.rows), totalFn: func() int { return len(st.rows) }, visible: g.visible,
		onScroll: func(next int) {
			st.scroll = next
			m.setCursor(st, modalListScrollCursor(st.cursor, next, len(st.rows), g.visible))
		},
		onPress: func(idx int) func() {
			id := st.rows[idx].ID
			tab := m.tab
			return func() {
				if tab != m.tab {
					return
				}
				m.refresh(tab)
				target := m.activeState()
				for i := range target.rows {
					if target.rows[i].ID != id {
						continue
					}
					target.filtering = false
					m.setCursor(target, i)
					if tab == activityTabErrors {
						m.toggleErrorDetail(id)
					} else {
						m.activateNotification(id)
					}
					m.app.loop.markFrameDirty()
					return
				}
			}
		},
		onWheel: func(delta int) {
			if delta > 0 {
				m.setCursor(st, st.cursor-1)
			} else {
				m.setCursor(st, st.cursor+1)
			}
			m.app.loop.markFrameDirty()
		},
		onRedraw: m.app.loop.markFrameDirty,
	})
}

func (m *activityModal) drawNotifRow(scr uv.Screen, r uv.Rectangle, e *activityEntry, sel bool, now time.Time, mp *modalPalette) {
	hiMin, hiMax := drawModalRowBG(scr, r, sel, mp)
	x := r.Min.X + 2
	maxX := r.Max.X - 2

	glyph, glyphFg := "○", mp.mutedFg
	if !e.Read {
		glyph, glyphFg = "●", m.levelColor(e.Level, mp)
	}
	gSt := mp.splitStyle(sel, hiMin, hiMax,
		ensureContrast(glyphFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalMutedContrast),
		ensureContrast(glyphFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalMutedContrast), 0)
	drawSplitRowText(scr, r, x, 1, glyph, &gSt)
	x += 2

	maxX = drawRowRightAgeSpan(scr, r, &rowAgeSpec{minX: x, maxX: maxX, age: formatRelativeAge(e.TS, now), sel: sel, hiMin: hiMin, hiMax: hiMax}, mp)

	tag := strings.ToUpper(e.Level)
	tagW := ansi.StringWidth(tag)
	if tagW > 0 && x+tagW < maxX {
		tSt := mp.splitStyle(sel, hiMin, hiMax,
			ensureContrast(m.levelColor(e.Level, mp), mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast),
			ensureContrast(m.levelColor(e.Level, mp), mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast), uv.AttrBold)
		drawSplitRowText(scr, r, x, tagW, tag, &tSt)
		x += tagW + 1
	}

	crumb := formatNotifBreadcrumb(e)
	text := e.Message
	if crumb != "" && maxX-x > ansi.StringWidth(crumb)+16 {
		text = crumb + " · " + text
	}
	rowFg := ensureContrast(mp.primaryFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast)
	var attrs uint8 = uv.AttrBold
	if e.Read {
		rowFg = ensureContrast(mp.mutedFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalMutedContrast)
		attrs = 0
	}
	hlFg := ensureContrast(mp.cursorFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast)
	mSt := mp.splitStyle(sel, hiMin, hiMax, rowFg, hlFg, attrs)
	drawSplitRowText(scr, r, x, max(1, maxX-x), text, &mSt)
}

type rowAgeSpec struct {
	minX  int
	maxX  int
	age   string
	sel   bool
	hiMin int
	hiMax int
}

func drawRowRightAgeSpan(scr uv.Screen, r uv.Rectangle, sp *rowAgeSpec, mp *modalPalette) int {
	ageW := ansi.StringWidth(sp.age)
	if ageW == 0 || sp.maxX-ageW <= sp.minX+4 {
		return sp.maxX
	}
	aSt := mp.splitStyle(sp.sel, sp.hiMin, sp.hiMax,
		ensureContrast(mp.mutedFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalMutedContrast),
		ensureContrast(mp.cursorFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalMutedContrast), 0)
	drawSplitRowText(scr, r, sp.maxX-ageW, ageW, sp.age, &aSt)
	return sp.maxX - ageW - 1
}

func formatNotifBreadcrumb(e *activityEntry) string {
	var parts []string
	switch {
	case e.Program != "" && e.Terminal != "":
		parts = append(parts, e.Program+" ("+e.Terminal+")")
	case e.Terminal != "":
		parts = append(parts, e.Terminal)
	case e.Program != "":
		parts = append(parts, e.Program)
	}
	switch {
	case e.Space != "" && e.Tab != "":
		parts = append(parts, e.Space+"/"+e.Tab)
	case e.Space != "":
		parts = append(parts, e.Space)
	}
	return strings.Join(parts, " ")
}

func (m *activityModal) drawErrorRow(scr uv.Screen, r uv.Rectangle, e *activityEntry, sel bool, now time.Time, mp *modalPalette) {
	hiMin, hiMax := drawModalRowBG(scr, r, sel, mp)
	x := r.Min.X + 2
	maxX := drawRowRightAgeSpan(scr, r, &rowAgeSpec{minX: x, maxX: r.Max.X - 2, age: formatRelativeAge(e.TS, now), sel: sel, hiMin: hiMin, hiMax: hiMax}, mp)
	if e.Count > 1 {
		countLbl := fmt.Sprintf("×%d", e.Count)
		cw := ansi.StringWidth(countLbl)
		if maxX-cw > x+4 {
			cSt := mp.splitStyle(sel, hiMin, hiMax,
				ensureContrast(mp.warnFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast),
				ensureContrast(mp.warnFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast), uv.AttrBold)
			drawSplitRowText(scr, r, maxX-cw, cw, countLbl, &cSt)
			maxX -= cw + 1
		}
	}

	op := e.Op
	if op == "" {
		op = errOpTUI
	}
	tag := "[" + op + "]"
	if e.ErrKind != "" {
		tag += " " + e.ErrKind
	}
	tagW := ansi.StringWidth(tag)
	if tagW > 0 && x+tagW < maxX {
		tSt := mp.splitStyle(sel, hiMin, hiMax,
			ensureContrast(mp.errFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast),
			ensureContrast(mp.errFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast), uv.AttrBold)
		drawSplitRowText(scr, r, x, tagW, tag, &tSt)
		x += tagW + 1
	}

	mSt := mp.splitStyle(sel, hiMin, hiMax,
		ensureContrast(mp.primaryFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast),
		ensureContrast(mp.cursorFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast), 0)
	drawSplitRowText(scr, r, x, max(1, maxX-x), e.Message, &mSt)
}

func (m *activityModal) drawErrorDetailPane(scr uv.Screen, r uv.Rectangle, e *activityEntry, mp *modalPalette) {
	if r.Empty() {
		return
	}
	fillRect(scr, r, uv.Style{Fg: mp.primaryFg, Bg: mp.inputBg})
	lines := strings.Split(formatDiagnosticSnippet(e), "\n")
	maxW := max(1, r.Dx()-2)
	x := r.Min.X + 1
	row := 0
	for i := 0; i < len(lines) && row < r.Dy(); i++ {
		wrapped := wrapWordsWidth(lines[i], maxW)
		if len(wrapped) == 0 {
			continue
		}
		for _, wl := range wrapped {
			if row >= r.Dy() {
				break
			}
			st := uv.Style{Fg: mp.inputFg, Bg: mp.inputBg}
			if i == 0 {
				st = uv.Style{Fg: mp.inputAccentFg, Bg: mp.inputBg, Attrs: uv.AttrBold}
			}
			drawTextAt(scr, x, r.Min.Y+row, maxW, truncateText(wl, maxW), st)
			row++
		}
	}
}

func (m *activityModal) levelColor(level string, mp *modalPalette) color.Color {
	switch level {
	case activityLevelBlocked, activityLevelError:
		return mp.errFg
	case activityLevelDone:
		return mp.okFg
	default:
		return mp.accentFg
	}
}

func (m *activityModal) statusBar(st *activityTabState) (badge modalBadgeKind, hints string) {
	switch {
	case st.filtering:
		return modalBadgeSearch, modalHintSearchLock
	case st.filter.text != "":
		if m.tab == activityTabErrors {
			return modalBadgeFiltered, "Enter detail · y copy · c clear · / search · Esc clear"
		}
		return modalBadgeFiltered, "Enter jump · u read · U all · c read · C all · Esc clear"
	case m.tab == activityTabErrors:
		return modalBadgeNone, "↑/↓ move · Enter detail · y copy · c clear · Tab switch · Esc/q close"
	default:
		return modalBadgeNone, "Enter jump · u read · U all · c read · C all · Tab switch · Esc/q close"
	}
}
