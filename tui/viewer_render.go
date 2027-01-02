package tui

import (
	"fmt"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship/preview"
)

func (v *fileViewerState) drawBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 || box.Dx() < 10 {
		v.clearKittyImage()
		return
	}
	a := v.app
	focused := a.panels.focus == panelFileViewer
	borderFg := a.theme.Hairline
	if focused {
		borderFg = a.pal.Focus
	}
	drawStyledBox(scr, box, a.cfg.BorderStyle, uv.Style{Fg: borderFg, Bg: a.theme.CanvasBg}, uv.Style{Fg: a.pal.Text, Bg: a.theme.CanvasBg})
	hits.OnClick(box, func(_, _ int) {
		a.panels.focusPanel(panelFileViewer)
		a.loop.markFrameDirty()
	})

	v.drawHeader(scr, uv.Rect(box.Min.X+1, box.Min.Y+1, box.Dx()-2, 1), focused, hits)
	if box.Dy() < 4 {
		v.clearKittyImage()
		return
	}
	inner := uv.Rect(box.Min.X+1, box.Min.Y+2, box.Dx()-2, box.Dy()-3)
	v.lastRect = inner
	v.lastVisible = inner.Dy()

	mutedSt := uv.Style{Fg: a.theme.CanvasMuted, Bg: a.theme.CanvasBg}
	switch {
	case v.loading:
		v.clearKittyImage()
		drawTextAt(scr, inner.Min.X+1, inner.Min.Y, max(1, inner.Dx()-2), "loading…", mutedSt)
	case v.content == nil:
		v.clearKittyImage()
		drawTextAt(scr, inner.Min.X+1, inner.Min.Y, max(1, inner.Dx()-2), "Select a file to preview", mutedSt)
	case v.content.Err != "":
		v.clearKittyImage()
		drawTextAt(scr, inner.Min.X+1, inner.Min.Y, max(1, inner.Dx()-2), truncateText("Error: "+v.content.Err, max(1, inner.Dx()-2)), uv.Style{Fg: a.pal.Red, Bg: a.theme.CanvasBg})
	case v.content.Kind == preview.KindImage:
		v.drawImageBody(scr, inner)
	default:
		v.clearKittyImage()
		v.drawTextBody(scr, inner, focused, hits)
	}
}

type viewerPill struct {
	label   string
	active  bool
	onClick func(int, int)
}

func (v *fileViewerState) drawHeader(scr uv.Screen, hdr uv.Rectangle, focused bool, hits *HitMap) {
	a := v.app
	fillRect(scr, hdr, uv.Style{Bg: a.theme.CanvasBg})
	x, y, maxX := hdr.Min.X+1, hdr.Min.Y, hdr.Max.X-1

	if a.isMobile() {
		backLbl := " ← Back "
		bw := ansi.StringWidth(backLbl)
		if x+bw < maxX {
			st := uv.Style{Fg: modePillFg(a.pal.Focus), Bg: a.pal.Focus, Attrs: uv.AttrBold}
			drawTextAt(scr, x, y, bw, backLbl, st)
			hits.OnClick(uv.Rect(x, y, bw, 1), func(_, _ int) { v.close() })
			x += bw + 1
		}
	}

	pills := v.headerPills()
	title := v.relPath
	if v.content != nil && v.content.Name != "" {
		title = v.content.Name
	}
	if title == "" {
		title = "VIEWER"
	}
	// Drop lower-priority pills from the left while preserving the zoom pill last.
	rightW := viewerPillsWidth(pills)
	for len(pills) > 0 && maxX-x-rightW < 6 {
		pills = pills[1:]
		rightW = viewerPillsWidth(pills)
	}
	titleFg := a.pal.Text
	if focused {
		titleFg = focusTextFg(a.pal.Focus, a.theme.CanvasBg, a.pal.Text)
	}
	titleMax := max(1, maxX-x-rightW)
	drawTextAt(scr, x, y, titleMax, truncateText(title, titleMax), uv.Style{Fg: titleFg, Bg: a.theme.CanvasBg, Attrs: uv.AttrBold})

	if rightW == 0 {
		return
	}
	v.drawHeaderPills(scr, pills, maxX-rightW+1, y, hits)
}

func viewerPillsWidth(pills []viewerPill) int {
	w := 0
	for i := range pills {
		w += ansi.StringWidth(pills[i].label) + 1
	}
	return w
}

func (v *fileViewerState) drawHeaderPills(scr uv.Screen, pills []viewerPill, rx, y int, hits *HitMap) {
	a := v.app
	for i := range pills {
		p := &pills[i]
		pw := ansi.StringWidth(p.label)
		bg := a.theme.ChipBg
		fg := ensureContrast(a.pal.Subtext, bg, a.pal.Text, contrastInk(bg), minInactiveContrast)
		if p.active {
			bg = a.pal.Focus
			fg = modePillFg(bg)
		}
		st := uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold}
		drawTextAt(scr, rx, y, pw, p.label, st)
		if p.onClick != nil {
			hits.OnClick(uv.Rect(rx, y, pw, 1), p.onClick)
		}
		rx += pw + 1
	}
}

func (v *fileViewerState) headerPills() []viewerPill {
	var pills []viewerPill
	if v.content != nil && v.content.HasRendered {
		lbl := " Rendered "
		if v.sourceMode {
			lbl = " Source "
		}
		pills = append(pills, viewerPill{
			label:   lbl,
			active:  true,
			onClick: func(_, _ int) { v.toggleSourceMode() },
		})
	}
	if v.hasBrowserOption() {
		pills = append(pills, viewerPill{
			label:   " Browser ",
			onClick: func(_, _ int) { v.openInBrowser() },
		})
	}
	if v.content != nil && v.content.Kind != preview.KindImage && v.content.Kind != preview.KindBinary {
		pills = append(pills,
			viewerPill{label: " Wrap ", active: v.effectiveWrap(), onClick: func(_, _ int) { v.toggleWrap() }},
			viewerPill{label: " @Ref ", onClick: func(_, _ int) { v.sendReference() }},
		)
	}
	if !v.app.isMobile() {
		pills = append(pills, viewerPill{
			label:   drawerZoomPillLabel(v.app.cfg.IconStyle, false),
			active:  v.app.panels.drawerZoomed,
			onClick: func(_, _ int) { v.app.panels.drawer.toggleZoom() },
		})
	}
	return pills
}

func (v *fileViewerState) drawTextBody(scr uv.Screen, inner uv.Rectangle, focused bool, hits *HitMap) {
	a := v.app
	gutterW := v.gutterWidth()
	viewW := max(1, inner.Dx()-gutterW-2)
	wrapW := max(10, viewW)
	lines := v.activeLines(wrapW)
	total := len(lines)
	if total == 0 {
		v.hScrollState(false).reset()
		drawTextAt(scr, inner.Min.X+1, inner.Min.Y, max(1, inner.Dx()-2), "(empty file)", uv.Style{Fg: a.theme.CanvasMuted, Bg: a.theme.CanvasBg})
		return
	}
	hs := v.hScrollState(true)
	measureViewerMaxWidth(hs, v, lines, viewW)
	showFooter := inner.Dy() >= 4
	showHScroll := shouldShowHScroll(v.canHScroll(), hs, inner.Dy())
	bodyRows := inner.Dy() - btoi(showFooter) - btoi(showHScroll)
	if !showFooter {
		if s := viewerSearchOf(v, false); s != nil {
			s.editing = false
		}
	}
	v.lastVisible = max(1, bodyRows)
	v.cursor = max(0, min(v.cursor, total-1))
	v.scroll = clampScroll(v.scroll, total, v.lastVisible)
	showVScroll := total > bodyRows && inner.Dx() >= 10 && bodyRows > 0
	contentRect, vscrollRect := splitSurfaceVScrollRect(uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), bodyRows), showVScroll, 10)
	v.registerViewerBodyMouse(contentRect, total, hits)
	if v.canHScroll() && hs.active() {
		registerHWheelArea(hits, inner, bodyRows+btoi(showHScroll), hs, a.loop.markFrameDirty)
	}
	vs := viewerSearchOf(v, false)
	vs.ensureMatches(v, lines, wrapW)
	for row := range bodyRows {
		if idx := v.scroll + row; idx < total {
			v.drawStyledLine(scr, uv.Rect(inner.Min.X, inner.Min.Y+row, inner.Dx(), 1), &lines[idx], idx, gutterW, focused)
		}
	}
	drawCodeVScroll(scr, hits, &codeVScrollOpts{
		rect: vscrollRect, scroll: v.scroll, total: total, visible: v.lastVisible, pal: &a.pal, th: &a.theme,
		current:  func() int { return v.scroll },
		onScroll: func(next int) { v.scroll = clampScroll(next, total, v.lastVisible) }, onRedraw: a.loop.markFrameDirty,
	})
	if showHScroll {
		hs.drawBar(&a.pal, &a.theme, scr, uv.Rect(inner.Min.X+gutterW, inner.Max.Y-2, max(1, inner.Dx()-gutterW-btoi(showVScroll)), 1), hits, a.loop.markFrameDirty)
	}
	if showFooter && !vs.drawFooter(v, scr, inner, wrapW, lines, hits) {
		v.drawViewerFooter(scr, inner, total)
	}
}

func (v *fileViewerState) drawViewerFooter(scr uv.Screen, inner uv.Rectangle, total int) {
	info := v.activeCursorLineLabel(total)
	if v.content != nil && v.content.Truncated {
		info += " · truncated"
	}
	if !v.isRenderedMode() {
		if start, end, ok := v.selectedLineRange(); ok {
			info += fmt.Sprintf(" · sel L%d-L%d", start, end)
		}
	}
	info += v.hScrollState(false).footerTag()
	drawTextAt(scr, inner.Min.X+1, inner.Max.Y-1, max(1, inner.Dx()-2), truncateText(info, max(1, inner.Dx()-2)), uv.Style{Fg: v.app.theme.CanvasMuted, Bg: v.app.theme.CanvasBg})
}

func (v *fileViewerState) drawStyledLine(scr uv.Screen, row uv.Rectangle, ln *preview.StyledLine, visIdx, gutterW int, focused bool) {
	a := v.app
	isCur := focused && visIdx == v.cursor
	isSel := v.isLineSelected(visIdx)
	bg := a.theme.CanvasBg
	switch {
	case isSel:
		bg = a.pal.SurfaceHi
	case isCur:
		bg = a.theme.CursorRowBg
	}
	fillRect(scr, row, uv.Style{Bg: bg})

	x := row.Min.X
	if gutterW > 0 {
		numStr := ""
		if ln.SourceLine > 0 {
			numStr = strconv.Itoa(ln.SourceLine)
		}
		pad := max(0, gutterW-1-len(numStr))
		gSt := uv.Style{Fg: a.theme.CanvasMuted, Bg: bg}
		if isCur || isSel {
			gSt.Fg = a.pal.Subtext
		}
		x += drawTextAt(scr, x, row.Min.Y, gutterW, repeatChar(' ', pad)+numStr+" ", gSt)
	} else {
		x++
	}
	maxX := row.Max.X - 1
	skipCols := 0
	if v.canHScroll() {
		skipCols = v.hScrollState(false).offset
	}
	rowMatches, activeOff := viewerSearchOf(v, false).rowMatches(visIdx)
	hc := hlSpanCursor{scr: scr, x: x, y: row.Min.Y, maxX: maxX, activeOff: activeOff, matches: rowMatches}
	for _, sp := range ln.Spans {
		if hc.x >= maxX {
			break
		}
		st := v.spanStyle(&sp, bg, isSel || isCur)
		drawViewerSpanSliced(v, &hc, &sp, st, skipCols, len(rowMatches) > 0)
	}
}

func (v *fileViewerState) spanStyle(sp *preview.Span, bg uvColor, keepRowBg bool) uv.Style {
	fg := v.roleColor(sp.Role)
	if sp.Fg != nil {
		fg = sp.Fg
	}
	cellBg := bg
	if !keepRowBg && sp.Bg != nil {
		cellBg = sp.Bg
	}
	fg = ensureContrast(fg, cellBg, v.app.pal.Text, contrastInk(cellBg), minMutedContrast)
	st := uv.Style{Fg: fg, Bg: cellBg}
	if sp.Bold {
		st.Attrs |= uv.AttrBold
	}
	if sp.Italic {
		st.Attrs |= uv.AttrItalic
	}
	if sp.Strike {
		st.Attrs |= uv.AttrStrikethrough
	}
	if sp.Underline {
		st.Underline = uv.UnderlineSingle
	}
	return st
}

func (v *fileViewerState) roleColor(role preview.Role) uvColor {
	pal := &v.app.pal
	switch role {
	case preview.RoleMuted, preview.RoleComment:
		return v.app.theme.CanvasMuted
	case preview.RoleHeading, preview.RoleKeyword:
		return pal.Accent
	case preview.RoleCode, preview.RoleString:
		return pal.Green
	case preview.RoleCodeBlock:
		return pal.Text
	case preview.RoleLink, preview.RoleFunc:
		return pal.Blue
	case preview.RoleQuote, preview.RoleBorder:
		return pal.Subtext
	case preview.RoleTaskDone:
		return pal.Green
	case preview.RoleTaskOpen, preview.RoleNumber:
		return pal.Yellow
	case preview.RoleType, preview.RoleTag:
		return pal.Focus
	case preview.RoleAttr:
		return pal.Yellow
	case preview.RoleOperator:
		return pal.Subtext
	case preview.RoleError:
		return pal.Red
	default:
		return pal.Text
	}
}
