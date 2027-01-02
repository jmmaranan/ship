package tui

import (
	"fmt"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship/preview"
)

func buildDiffDisplayRows(content *preview.DiffContent, repoPath string, staged bool, comments *diffCommentStore, wrapOn bool, wrapWidth int) []diffDisplayRow {
	var out []diffDisplayRow
	for i := range content.Lines {
		ln := &content.Lines[i]
		if !wrapOn || wrapWidth <= 0 || len(ln.Spans) == 0 {
			out = append(out, diffDisplayRow{
				kind: ln.Kind, srcIdx: i, oldLine: ln.OldLine, newLine: ln.NewLine, spans: ln.Spans, raw: ln.Raw,
			})
		} else {
			wrapped := preview.WrapLines([]preview.StyledLine{{SourceLine: 1, OrigLine: 1, Spans: ln.Spans}}, wrapWidth)
			for wi := range wrapped {
				var raw strings.Builder
				for _, sp := range wrapped[wi].Spans {
					raw.WriteString(sp.Text)
				}
				out = append(out, diffDisplayRow{
					kind: ln.Kind, srcIdx: i, oldLine: ln.OldLine, newLine: ln.NewLine,
					isCont: wi > 0, spans: wrapped[wi].Spans, raw: raw.String(),
				})
			}
		}
		if comments != nil && (ln.OldLine > 0 || ln.NewLine > 0) {
			for _, cm := range comments.commentsForAnchor(repoPath, staged, ln.OldLine, ln.NewLine) {
				out = appendCommentCardRows(out, &cm, ln.OldLine, ln.NewLine, wrapWidth)
			}
		}
	}
	return out
}

func appendCommentCardRows(out []diffDisplayRow, cm *diffReviewComment, oldLn, newLn, wrapWidth int) []diffDisplayRow {
	cleanBody := preview.SanitizeControlAndTabs(cm.Body)
	cardW := max(12, wrapWidth-6)
	wrapped := preview.WrapLines([]preview.StyledLine{{
		SourceLine: 1,
		OrigLine:   1,
		Spans:      []preview.Span{{Text: cleanBody, Role: preview.RolePlain}},
	}}, cardW)
	if len(wrapped) == 0 {
		wrapped = []preview.StyledLine{{Spans: []preview.Span{{Text: cleanBody, Role: preview.RolePlain}}}}
	}
	for wi := range wrapped {
		var raw strings.Builder
		for _, sp := range wrapped[wi].Spans {
			raw.WriteString(sp.Text)
		}
		cmCopy := *cm
		out = append(out, diffDisplayRow{
			kind: preview.DiffMeta, oldLine: oldLn, newLine: newLn,
			isCont: wi > 0, isComment: true, commentID: cmCopy.ID, comment: &cmCopy,
			raw: raw.String(),
		})
	}
	return out
}

func (d *diffReviewState) drawBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 || box.Dx() < 10 {
		d.commentStore().stopEditing()
		return
	}
	a := d.app
	focused := a.panels.focus == panelDiffViewer
	borderFg := a.theme.Hairline
	if focused {
		borderFg = a.pal.Focus
	}
	drawStyledBox(scr, box, a.cfg.BorderStyle, uv.Style{Fg: borderFg, Bg: a.theme.CanvasBg}, uv.Style{Fg: a.pal.Text, Bg: a.theme.CanvasBg})
	hits.OnClick(box, func(_, _ int) {
		a.panels.focusPanel(panelDiffViewer)
		a.loop.markFrameDirty()
	})
	d.drawHeader(scr, uv.Rect(box.Min.X+1, box.Min.Y+1, box.Dx()-2, 1), focused, hits)
	if box.Dy() < 4 {
		d.commentStore().stopEditing()
		return
	}
	inner := uv.Rect(box.Min.X+1, box.Min.Y+2, box.Dx()-2, box.Dy()-3)
	d.lastRect = inner
	d.lastVisible = inner.Dy()

	mutedSt := uv.Style{Fg: ensureContrast(a.theme.CanvasMuted, a.theme.CanvasBg, a.pal.Subtext, contrastInk(a.theme.CanvasBg), minMutedContrast), Bg: a.theme.CanvasBg}
	switch {
	case d.loading:
		drawTextAt(scr, inner.Min.X+1, inner.Min.Y, max(1, inner.Dx()-2), "loading diff…", mutedSt)
	case d.content == nil:
		drawTextAt(scr, inner.Min.X+1, inner.Min.Y, max(1, inner.Dx()-2), "Select a changed file to review diff", mutedSt)
	case d.content.Err != "":
		drawTextAt(scr, inner.Min.X+1, inner.Min.Y, max(1, inner.Dx()-2), truncateText("Error: "+d.content.Err, max(1, inner.Dx()-2)), uv.Style{Fg: a.pal.Red, Bg: a.theme.CanvasBg})
	default:
		d.drawBody(scr, inner, focused, hits)
	}
}

func diffPillsWidth(pills []viewerPill) int {
	w := 0
	for i := range pills {
		w += ansi.StringWidth(pills[i].label) + 1
	}
	return w
}

type diffPillMode uint8

const (
	pillFull diffPillMode = iota
	pillTight
	pillCompact
)

func (d *diffReviewState) drawHeader(scr uv.Screen, hdr uv.Rectangle, focused bool, hits *HitMap) {
	const minTitleCols = 8
	a := d.app
	fillRect(scr, hdr, uv.Style{Bg: a.theme.CanvasBg})
	x, y, maxX := hdr.Min.X+1, hdr.Min.Y, hdr.Max.X-1
	avail := maxX - x
	useCompactBack := false
	if a.isMobile() {
		backLbl := " ← Back "
		bw := ansi.StringWidth(backLbl)
		if avail-bw-diffPillsWidth(d.headerPills(pillCompact)) < minTitleCols {
			backLbl = " ← "
			bw = ansi.StringWidth(backLbl)
			useCompactBack = true
		}
		if x+bw < maxX {
			drawTextAt(scr, x, y, bw, backLbl, uv.Style{Fg: modePillFg(a.pal.Focus), Bg: a.pal.Focus, Attrs: uv.AttrBold})
			hits.OnClick(uv.Rect(x, y, bw, 1), func(_, _ int) { d.close() })
			x += bw + 1
		}
	}
	avail = maxX - x
	pills, rightW := d.pickFittingPills(avail, minTitleCols, useCompactBack)
	title := d.displayPath
	if title == "" {
		title = "DIFF"
	}
	titleFg := a.pal.Text
	if focused {
		titleFg = focusTextFg(a.pal.Focus, a.theme.CanvasBg, a.pal.Text)
	}
	titleMax := max(1, avail-rightW)
	drawTextAt(scr, x, y, titleMax, truncateText(title, titleMax), uv.Style{Fg: titleFg, Bg: a.theme.CanvasBg, Attrs: uv.AttrBold})
	if rightW == 0 {
		return
	}
	d.drawHeaderPills(scr, pills, maxX-rightW+1, y, hits)
}

func (d *diffReviewState) pickFittingPills(avail, minTitleCols int, compactOnly bool) (pills []viewerPill, width int) {
	if !compactOnly {
		for _, mode := range []diffPillMode{pillFull, pillTight} {
			p := d.headerPills(mode)
			if w := diffPillsWidth(p); avail-w >= minTitleCols {
				return p, w
			}
		}
	}
	p := d.headerPills(pillCompact)
	w := diffPillsWidth(p)
	if w > avail {
		return nil, 0
	}
	return p, w
}

func (d *diffReviewState) drawHeaderPills(scr uv.Screen, pills []viewerPill, rx, y int, hits *HitMap) {
	a := d.app
	for i := range pills {
		p := &pills[i]
		pw := ansi.StringWidth(p.label)
		bg := a.theme.ChipBg
		fg := ensureContrast(a.pal.Subtext, bg, a.pal.Text, contrastInk(bg), minInactiveContrast)
		if p.active {
			bg = a.pal.Focus
			fg = modePillFg(bg)
		}
		drawTextAt(scr, rx, y, pw, p.label, uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
		if p.onClick != nil {
			hits.OnClick(uv.Rect(rx, y, pw, 1), p.onClick)
		}
		rx += pw + 1
	}
}

func stagedToggleLabel(staged bool, mode diffPillMode) string {
	switch {
	case staged && mode == pillCompact:
		return " S "
	case staged && mode == pillTight:
		return "Staged"
	case staged:
		return " Staged "
	case mode == pillCompact:
		return " U "
	case mode == pillTight:
		return "Unstaged"
	default:
		return " Unstaged "
	}
}

func pillLabel(full, tight string, mode diffPillMode) string {
	if mode == pillTight {
		return tight
	}
	return full
}

func (d *diffReviewState) headerPills(mode diffPillMode) []viewerPill {
	var pills []viewerPill
	if d.hasStaged && d.hasUnstaged {
		pills = append(pills, viewerPill{label: stagedToggleLabel(d.staged, mode), active: true, onClick: func(_, _ int) { d.toggleStaged() }})
	}
	if !d.isDir && d.content != nil && !d.content.Binary && d.content.Err == "" {
		if mode == pillCompact {
			pills = append(pills, viewerPill{label: " + ", onClick: func(_, _ int) { d.beginComment() }})
		} else {
			pills = append(pills,
				viewerPill{label: pillLabel(" Wrap ", "Wrap", mode), active: d.effectiveWrap(), onClick: func(_, _ int) { d.toggleWrap() }},
				viewerPill{label: pillLabel(" @Ref ", "@Ref", mode), onClick: func(_, _ int) { d.sendLineRef() }},
				viewerPill{label: pillLabel(" +Comment ", "+Comment", mode), onClick: func(_, _ int) { d.beginComment() }},
			)
		}
	}
	if total := d.commentStore().total(); total > 0 {
		sendLbl := fmt.Sprintf(" Send %d ", total)
		if mode == pillTight {
			sendLbl = fmt.Sprintf("Send %d", total)
		}
		pills = append(pills, viewerPill{label: sendLbl, active: true, onClick: func(_, _ int) { d.app.panels.drawer.sendAllReviewComments() }})
		if mode != pillCompact {
			pills = append(pills, viewerPill{label: pillLabel(" Clear ", "Clear", mode), onClick: func(_, _ int) { d.app.panels.drawer.clearAllReviewComments() }})
		}
	}
	if !d.app.isMobile() {
		pills = append(pills, viewerPill{
			label:   drawerZoomPillLabel(d.app.cfg.IconStyle, mode == pillCompact),
			active:  d.app.panels.drawerZoomed,
			onClick: func(_, _ int) { d.app.panels.drawer.toggleZoom() },
		})
	}
	return pills
}

func (d *diffReviewState) drawBody(scr uv.Screen, inner uv.Rectangle, focused bool, hits *HitMap) {
	gutterW := d.gutterWidth()
	viewW := max(1, inner.Dx()-gutterW-2)
	wrapW := max(10, viewW)
	rows := d.displayRows(wrapW)
	total := len(rows)
	if total == 0 {
		d.hScrollState(false).reset()
		mutedFg := ensureContrast(d.app.theme.CanvasMuted, d.app.theme.CanvasBg, d.app.pal.Subtext, contrastInk(d.app.theme.CanvasBg), minMutedContrast)
		drawTextAt(scr, inner.Min.X+1, inner.Min.Y, max(1, inner.Dx()-2), "(empty diff)", uv.Style{Fg: mutedFg, Bg: d.app.theme.CanvasBg})
		return
	}
	hs := d.hScrollState(true)
	measureDiffMaxWidth(hs, d, rows, viewW)
	showFooter := inner.Dy() >= 4
	showHScroll := shouldShowHScroll(d.canHScroll(), hs, inner.Dy())
	bodyRows := inner.Dy() - btoi(showFooter) - btoi(showHScroll)
	if !showFooter {
		d.commentStore().stopEditing()
		if s := d.searchState(false); s != nil {
			s.editing = false
		}
	}
	d.lastVisible = max(1, bodyRows)
	d.cursor = max(0, min(d.cursor, total-1))
	d.scroll = clampScroll(d.scroll, total, d.lastVisible)
	d.ensureSearchMatches(rows, wrapW)
	showVScroll := total > bodyRows && inner.Dx() >= 10 && bodyRows > 0
	contentRect, vscrollRect := splitSurfaceVScrollRect(uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), bodyRows), showVScroll, 10)
	d.registerDiffBodyMouse(contentRect, total, hits)
	if d.canHScroll() && hs.active() {
		registerHWheelArea(hits, inner, bodyRows+btoi(showHScroll), hs, d.app.loop.markFrameDirty)
	}
	for row := range bodyRows {
		if idx := d.scroll + row; idx < total {
			d.drawRow(scr, uv.Rect(inner.Min.X, inner.Min.Y+row, inner.Dx(), 1), &rows[idx], idx, gutterW, focused)
		}
	}
	drawCodeVScroll(scr, hits, &codeVScrollOpts{
		rect: vscrollRect, scroll: d.scroll, total: total, visible: d.lastVisible, pal: &d.app.pal, th: &d.app.theme,
		current:  func() int { return d.scroll },
		onScroll: func(next int) { d.scroll = clampScroll(next, total, d.lastVisible) }, onRedraw: d.app.loop.markFrameDirty,
	})
	if showHScroll {
		hs.drawBar(&d.app.pal, &d.app.theme, scr, uv.Rect(inner.Min.X+gutterW, inner.Max.Y-2, max(1, inner.Dx()-gutterW-btoi(showVScroll)), 1), hits, d.app.loop.markFrameDirty)
	}
	if showFooter {
		d.drawFooter(scr, inner, wrapW, rows, hits)
	}
}

func (d *diffReviewState) registerDiffBodyMouse(body uv.Rectangle, total int, hits *HitMap) {
	a := d.app
	hits.OnWheel(body, func(_, _, delta int) {
		d.scroll = clampScroll(d.scroll-wheelScrollDelta(delta, max(1, d.lastVisible)), total, max(1, d.lastVisible))
		a.loop.markFrameDirty()
	})
	hits.OnDrag(body, func(_, sy int) (func(int, int), func(int, int)) {
		a.panels.focusPanel(panelDiffViewer)
		idx := max(0, min(total-1, d.scroll+(sy-body.Min.Y)))
		d.cursor = idx
		d.selAnchor = idx
		d.selecting = false
		d.dragging = false
		a.loop.markFrameDirty()
		onMove := func(_, my int) {
			next := max(0, min(total-1, d.scroll+(my-body.Min.Y)))
			if next != idx {
				d.dragging = true
				d.selecting = true
			}
			d.cursor = next
			a.loop.markFrameDirty()
		}
		onEnd := func(_, _ int) {
			d.dragging = false
		}
		return onMove, onEnd
	})
}

func (d *diffReviewState) drawRow(scr uv.Screen, row uv.Rectangle, r *diffDisplayRow, visIdx, gutterW int, focused bool) {
	lo, hi := d.selectedRowRange()
	isSel := d.selecting && visIdx >= lo && visIdx <= hi
	isCur := focused && visIdx == d.cursor
	bg := d.rowBg(r.kind, isCur, isSel)
	fillRect(scr, row, uv.Style{Bg: bg})

	if r.isComment && r.comment != nil {
		d.drawCommentCardRow(scr, row, r, isCur)
		return
	}
	x := row.Min.X
	if gutterW > 0 {
		gText := d.formatDualGutter(r, gutterW)
		gFg := d.gutterColor(r.kind, bg)
		x += drawTextAt(scr, x, row.Min.Y, gutterW, gText, uv.Style{Fg: gFg, Bg: bg})
	} else {
		x++
	}
	maxX := row.Max.X - 1
	skipCols := 0
	if d.canHScroll() {
		skipCols = d.hScrollState(false).offset
	}
	rowMatches, activeOff := d.searchState(false).rowMatches(visIdx)
	hc := hlSpanCursor{scr: scr, x: x, y: row.Min.Y, maxX: maxX, activeOff: activeOff, matches: rowMatches}
	for i := range r.spans {
		if hc.x >= maxX {
			break
		}
		d.drawDiffSpan(&hc, &r.spans[i], r.kind, bg, skipCols)
	}
}

func (d *diffReviewState) gutterColor(kind preview.DiffLineKind, bg uvColor) uvColor {
	a := d.app
	switch kind {
	case preview.DiffAdd:
		return ensureContrast(a.pal.Green, bg, a.pal.Text, contrastInk(bg), minPillContrast)
	case preview.DiffDel:
		return ensureContrast(a.pal.Red, bg, a.pal.Text, contrastInk(bg), minPillContrast)
	default:
		return ensureContrast(a.theme.CanvasMuted, bg, a.pal.Subtext, contrastInk(bg), minMutedContrast)
	}
}

func (d *diffReviewState) drawDiffSpan(hc *hlSpanCursor, sp *preview.Span, kind preview.DiffLineKind, bg uvColor, skipCols int) {
	a := d.app
	fg := d.app.panels.drawer.viewer.roleColor(sp.Role)
	if sp.Fg != nil {
		fg = sp.Fg
	}
	fg = ensureContrast(fg, bg, a.pal.Text, contrastInk(bg), minPillContrast)
	st := uv.Style{Fg: fg, Bg: bg}
	if sp.Bold || kind == preview.DiffHunk {
		st.Attrs |= uv.AttrBold
	}
	if sp.Italic {
		st.Attrs |= uv.AttrItalic
	}
	drawViewerSpanSliced(&d.app.panels.drawer.viewer, hc, sp, st, skipCols, len(hc.matches) > 0)
}

func (d *diffReviewState) rowBg(kind preview.DiffLineKind, isCur, isSel bool) uvColor {
	a := d.app
	switch {
	case isSel:
		return a.pal.SurfaceHi
	case kind == preview.DiffAdd:
		bg := a.theme.GreenSubtle
		if rgbDistance(bg, a.theme.CanvasBg) < 12 {
			bg = mixRGB(a.theme.CanvasBg, a.pal.Green, 0.24)
		}
		if isCur {
			return mixRGB(bg, a.pal.Focus, 0.16)
		}
		return bg
	case kind == preview.DiffDel:
		bg := a.theme.RedSubtle
		if rgbDistance(bg, a.theme.CanvasBg) < 12 {
			bg = mixRGB(a.theme.CanvasBg, a.pal.Red, 0.26)
		}
		if isCur {
			return mixRGB(bg, a.pal.Focus, 0.16)
		}
		return bg
	case kind == preview.DiffHunk:
		if isCur {
			return a.theme.CursorRowBg
		}
		return a.theme.FocusSubtle
	case isCur:
		return a.theme.CursorRowBg
	default:
		return a.theme.CanvasBg
	}
}

func (d *diffReviewState) formatDualGutter(r *diffDisplayRow, gutterW int) string {
	if r.isCont || r.kind == preview.DiffHunk || r.kind == preview.DiffMeta {
		return repeatChar(' ', max(0, gutterW-2)) + "│ "
	}
	maxOld, maxNew := 1, 1
	if d.content != nil {
		for i := range d.content.Lines {
			maxOld = max(maxOld, d.content.Lines[i].OldLine)
			maxNew = max(maxNew, d.content.Lines[i].NewLine)
		}
	}
	ow, nw := digitWidth(maxOld), digitWidth(maxNew)
	oldS, newS := "", ""
	if r.oldLine > 0 {
		oldS = strconv.Itoa(r.oldLine)
	}
	if r.newLine > 0 {
		newS = strconv.Itoa(r.newLine)
	}
	sep := "│"
	switch r.kind {
	case preview.DiffAdd:
		sep = "+"
	case preview.DiffDel:
		sep = "-"
	}
	return repeatChar(' ', max(0, ow-len(oldS))) + oldS + " " + repeatChar(' ', max(0, nw-len(newS))) + newS + " " + sep + " "
}

func (d *diffReviewState) drawCommentCardRow(scr uv.Screen, row uv.Rectangle, r *diffDisplayRow, isCur bool) {
	a := d.app
	bg := a.theme.FocusSubtle
	if isCur {
		bg = mixRGB(a.theme.FocusSubtle, a.pal.Focus, 0.22)
	}
	fillRect(scr, row, uv.Style{Bg: bg})
	fg := ensureContrast(a.pal.Text, bg, contrastInk(bg), contrastInk(bg), minPillContrast)
	tagFg := ensureContrast(a.pal.Focus, bg, a.pal.Text, contrastInk(bg), minPillContrast)
	x := row.Min.X + 2
	if !r.isCont {
		prefix := fmt.Sprintf("◈ [%s] ", commentLineLabel(r.comment))
		if a.cfg.IconStyle == iconStyleOff {
			prefix = fmt.Sprintf("c [%s] ", commentLineLabel(r.comment))
		}
		x += drawTextAt(scr, x, row.Min.Y, max(1, row.Max.X-x-1), prefix, uv.Style{Fg: tagFg, Bg: bg, Attrs: uv.AttrBold})
	} else {
		x += drawTextAt(scr, x, row.Min.Y, 2, "  ", uv.Style{Fg: tagFg, Bg: bg})
	}
	if x < row.Max.X-1 {
		drawTextAt(scr, x, row.Min.Y, row.Max.X-x-1, r.raw, uv.Style{Fg: fg, Bg: bg})
	}
}

func (d *diffReviewState) drawFooter(scr uv.Screen, inner uv.Rectangle, wrapW int, rows []diffDisplayRow, hits *HitMap) {
	row := uv.Rect(inner.Min.X, inner.Max.Y-1, inner.Dx(), 1)
	if d.commentStore().isEditing() {
		drawDiffComposerBar(d, scr, row)
		return
	}
	if s := d.searchState(false); s != nil && (s.editing || s.query != "") {
		d.drawSearchFooter(scr, row, wrapW, rows, hits)
		return
	}
	a := d.app
	side := "unstaged"
	if d.staged {
		side = "staged"
	}
	info := fmt.Sprintf("%s · %d/%d", side, min(d.cursor+1, max(1, len(rows))), len(rows))
	if d.content != nil && d.content.Truncated {
		info += " · truncated"
	}
	if total := d.commentStore().total(); total > 0 {
		info += fmt.Sprintf(" · %d comment(s)", total)
	}
	info += d.hScrollState(false).footerTag()
	footerFg := ensureContrast(a.theme.CanvasMuted, a.theme.CanvasBg, a.pal.Subtext, contrastInk(a.theme.CanvasBg), minMutedContrast)
	drawTextAt(scr, row.Min.X+1, row.Min.Y, max(1, row.Dx()-2), truncateText(info, max(1, row.Dx()-2)), uv.Style{Fg: footerFg, Bg: a.theme.CanvasBg})
}

func (d *diffReviewState) drawSearchFooter(scr uv.Screen, row uv.Rectangle, wrapW int, rows []diffDisplayRow, hits *HitMap) {
	a := d.app
	s := d.searchState(false)
	matches := d.ensureSearchMatches(rows, wrapW)
	bg := a.theme.ChipBg
	if s.editing {
		bg = a.theme.CursorRowBg
	}
	fg := ensureContrast(a.pal.Text, bg, contrastInk(bg), contrastInk(bg), minMutedContrast)
	mutedFg := ensureContrast(a.pal.Subtext, bg, a.pal.Text, contrastInk(bg), minMutedContrast)
	fillRect(scr, row, uv.Style{Fg: fg, Bg: bg})

	countTxt := "0 matches"
	if len(matches) > 0 {
		countTxt = fmt.Sprintf("%d/%d", s.current+1, len(matches))
	}
	if s.editing {
		left := "/ " + s.query + "▏"
		rightW := ansi.StringWidth(countTxt) + 1
		drawTextAt(scr, row.Min.X+1, row.Min.Y, max(1, row.Dx()-rightW-2), truncateText(left, max(1, row.Dx()-rightW-2)), uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
		if row.Dx() > rightW {
			drawTextAt(scr, row.Max.X-rightW, row.Min.Y, ansi.StringWidth(countTxt), countTxt, uv.Style{Fg: mutedFg, Bg: bg})
		}
		return
	}
	clearLbl := modalClearLabel
	clearW := ansi.StringWidth(clearLbl)
	info := "/" + s.query + "  " + countTxt + " · n/N · Esc clear"
	drawTextAt(scr, row.Min.X+1, row.Min.Y, max(1, row.Dx()-clearW-2), truncateText(info, max(1, row.Dx()-clearW-2)), uv.Style{Fg: fg, Bg: bg})
	cx := row.Max.X - clearW
	drawTextAt(scr, cx, row.Min.Y, clearW, clearLbl, uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
	hits.OnClick(uv.Rect(cx, row.Min.Y, clearW, 1), func(_, _ int) {
		s.clear()
		a.loop.markFrameDirty()
	})
}
