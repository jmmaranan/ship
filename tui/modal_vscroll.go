package tui

import (
	"image/color"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type modalBadgeKind uint8

const (
	modalBadgeNone modalBadgeKind = iota
	modalBadgeSearch
	modalBadgeFiltered
	modalBadgeCapture
	modalBadgeConfirm
)

type modalFilterBarOpts struct {
	prefix      string
	placeholder string
	active      bool
	countText   string
	onActivate  func()
	onClear     func()
}

type modalVScrollSpec struct {
	rect     uv.Rectangle
	scroll   int
	total    int
	visible  int
	onScroll func(nextScroll int)
	onRedraw func()
}

type modalListDragSpec struct {
	rect     uv.Rectangle
	scroll   int
	total    func() int
	visible  int
	onScroll func(nextScroll int)
	onPress  func(rowIdx int) func()
	onRedraw func()
}

func splitModalListRect(listRect uv.Rectangle, total, visible int) (content, vscroll uv.Rectangle, hasBar bool) {
	if total <= visible || visible <= 0 || listRect.Dx() < 8 || listRect.Dy() <= 0 {
		return listRect, uv.Rectangle{}, false
	}
	content = uv.Rect(listRect.Min.X, listRect.Min.Y, listRect.Dx()-1, listRect.Dy())
	vscroll = uv.Rect(listRect.Max.X-1, listRect.Min.Y, 1, listRect.Dy())
	return content, vscroll, true
}

func modalVScrollGeometry(trackH, scroll, total, visible int) (thumbTop, thumbH, maxScroll int) {
	if trackH <= 0 || visible <= 0 || total <= visible {
		return 0, 0, 0
	}
	maxScroll = total - visible
	thumbH = max(2, min(trackH, (trackH*visible+total/2)/total))
	if trackH < 2 {
		thumbH = trackH
	}
	travel := max(0, trackH-thumbH)
	if travel > 0 && maxScroll > 0 {
		thumbTop = (max(0, min(maxScroll, scroll))*travel + maxScroll/2) / maxScroll
	}
	return thumbTop, thumbH, maxScroll
}

func modalListScrollCursor(cursor, nextScroll, total, visible int) int {
	if total <= 0 {
		return 0
	}
	if visible <= 0 {
		return max(0, min(total-1, cursor))
	}
	lo := max(0, min(total-1, nextScroll))
	hi := max(lo, min(total-1, nextScroll+visible-1))
	return max(lo, min(hi, cursor))
}

func modalPageNavKey(k uv.Key, cur, total, visible int, allowHomeEnd bool) (int, bool) {
	page := max(1, visible-1)
	switch {
	case k.Code == uv.KeyPgUp:
		return max(0, cur-page), true
	case k.Code == uv.KeyPgDown:
		return min(max(0, total-1), cur+page), true
	case allowHomeEnd && k.Code == uv.KeyHome:
		return 0, true
	case allowHomeEnd && k.Code == uv.KeyEnd:
		return max(0, total-1), true
	default:
		return cur, false
	}
}

func modalListVisibleRows(areaMaxY, listTop int) int {
	rem := areaMaxY - listTop
	if rem >= 3 {
		return rem - 2
	}
	return max(1, rem-1)
}

type modalSplitStyle struct {
	sel   bool
	hiMin int
	hiMax int
	onRow uv.Style
	onHL  uv.Style
}

func drawModalRowBG(scr uv.Screen, r uv.Rectangle, sel bool, mp *modalPalette) (hiMin, hiMax int) {
	fillRect(scr, r, uv.Style{Fg: mp.primaryFg, Bg: mp.rowBg})
	if !sel {
		return r.Min.X, r.Min.X
	}
	hiMin = r.Min.X
	hiMax = r.Max.X
	if mp.hlMaxX > mp.hlMinX {
		hiMin = max(r.Min.X, mp.hlMinX)
		hiMax = min(r.Max.X, mp.hlMaxX)
	}
	if hiMax > hiMin {
		fillRect(scr, uv.Rect(hiMin, r.Min.Y, hiMax-hiMin, 1), uv.Style{Fg: mp.cursorFg, Bg: mp.cursorBg})
	}
	return hiMin, hiMax
}

func (mp *modalPalette) splitStyle(sel bool, hiMin, hiMax int, rowFg, hlFg color.Color, attrs uint8) modalSplitStyle {
	return modalSplitStyle{
		sel:   sel,
		hiMin: hiMin,
		hiMax: hiMax,
		onRow: uv.Style{Fg: rowFg, Bg: mp.rowBg, Attrs: attrs},
		onHL:  uv.Style{Fg: hlFg, Bg: mp.cursorBg, Attrs: attrs},
	}
}

func drawSplitRowText(scr uv.Screen, r uv.Rectangle, x, maxW int, text string, st *modalSplitStyle) {
	if maxW <= 0 || text == "" {
		return
	}
	clipped := truncateText(text, maxW)
	drawTextAt(scr, x, r.Min.Y, maxW, clipped, st.onRow)
	limit := min(r.Max.X, x+maxW)
	for cx := x; cx < limit; {
		c := scr.CellAt(cx, r.Min.Y)
		if c == nil || c.Content == "" {
			cx++
			continue
		}
		w := max(1, c.Width)
		if st.sel && cx >= st.hiMin && cx < st.hiMax {
			c.Style = st.onHL
		} else {
			c.Style = st.onRow
		}
		scr.SetCell(cx, r.Min.Y, c)
		cx += w
	}
}

const (
	modalClearLabel     = " × "
	modalHintSearchLock = "Enter lock · Esc clear"
)

type modalListControls struct {
	full     uv.Rectangle
	content  uv.Rectangle
	vscroll  uv.Rectangle
	hasBar   bool
	scroll   int
	total    int
	totalFn  func() int
	visible  int
	onScroll func(next int)
	onPress  func(idx int) func()
	onWheel  func(delta int)
	onRedraw func()
}

func drawModalListControls(scr uv.Screen, hits *HitMap, mp *modalPalette, ctrl *modalListControls) {
	totalFn := ctrl.totalFn
	if totalFn == nil {
		n := ctrl.total
		totalFn = func() int { return n }
	}
	registerModalListDrag(hits, &modalListDragSpec{
		rect:     ctrl.content,
		scroll:   ctrl.scroll,
		total:    totalFn,
		visible:  ctrl.visible,
		onScroll: ctrl.onScroll,
		onPress:  ctrl.onPress,
		onRedraw: ctrl.onRedraw,
	})
	if ctrl.hasBar {
		drawModalVScroll(scr, hits, mp, &modalVScrollSpec{
			rect:     ctrl.vscroll,
			scroll:   ctrl.scroll,
			total:    ctrl.total,
			visible:  ctrl.visible,
			onScroll: ctrl.onScroll,
			onRedraw: ctrl.onRedraw,
		})
	}
	if hits != nil && ctrl.onWheel != nil {
		fn := ctrl.onWheel
		hits.OnWheel(ctrl.full, func(_, _, delta int) {
			fn(delta)
		})
	}
}

func drawModalVScroll(scr uv.Screen, hits *HitMap, mp *modalPalette, spec *modalVScrollSpec) {
	if spec.rect.Empty() || spec.total <= spec.visible || spec.visible <= 0 {
		return
	}
	trackH := spec.rect.Dy()
	thumbTop, thumbH, maxScroll := modalVScrollGeometry(trackH, spec.scroll, spec.total, spec.visible)
	trackFg := ensureContrast(mp.mutedFg, mp.boxBg, mp.primaryFg, mp.primaryFg, minModalMutedContrast)
	thumbFg := ensureContrast(mp.accentFg, mp.boxBg, mp.primaryFg, mp.primaryFg, minModalMutedContrast)
	trackSt := uv.Style{Fg: trackFg, Bg: mp.boxBg}
	thumbSt := uv.Style{Fg: thumbFg, Bg: mp.boxBg, Attrs: uv.AttrBold}
	for i := range trackH {
		ch, st := "│", trackSt
		if i >= thumbTop && i < thumbTop+thumbH {
			ch, st = "┃", thumbSt
		}
		drawTextAt(scr, spec.rect.Min.X, spec.rect.Min.Y+i, 1, ch, st)
	}
	registerModalVScrollDrag(hits, spec, thumbTop, thumbH, maxScroll)
}

func registerModalVScrollDrag(hits *HitMap, spec *modalVScrollSpec, thumbTop, thumbH, maxScroll int) {
	if hits == nil || spec.onScroll == nil {
		return
	}
	rect := spec.rect
	travel := max(0, rect.Dy()-thumbH)
	curScroll := spec.scroll
	page := max(1, spec.visible-1)
	onScroll, onRedraw := spec.onScroll, spec.onRedraw
	hits.OnDrag(rect, func(_, sy int) (onMove, onEnd func(x, y int)) {
		relY := sy - rect.Min.Y
		grabOff := thumbH / 2
		if relY >= thumbTop && relY < thumbTop+thumbH {
			grabOff = relY - thumbTop
		} else {
			pageModalVScroll(curScroll, page, maxScroll, relY < thumbTop, onScroll, onRedraw)
		}
		return makeVScrollMoveFn(spec, sy, grabOff, travel, maxScroll), nil
	})
}

func pageModalVScroll(curScroll, page, maxScroll int, up bool, onScroll func(int), onRedraw func()) {
	next := curScroll + page
	if up {
		next = curScroll - page
	}
	onScroll(max(0, min(maxScroll, next)))
	if onRedraw != nil {
		onRedraw()
	}
}

func makeVScrollMoveFn(spec *modalVScrollSpec, startY, grabOff, travel, maxScroll int) func(int, int) {
	started := false
	minY := spec.rect.Min.Y
	onScroll, onRedraw := spec.onScroll, spec.onRedraw
	return func(_, my int) {
		if travel <= 0 || (!started && my == startY) {
			return
		}
		started = true
		targetTop := max(0, min(travel, my-minY-grabOff))
		next := (targetTop*maxScroll + travel/2) / travel
		onScroll(max(0, min(maxScroll, next)))
		if onRedraw != nil {
			onRedraw()
		}
	}
}

func registerModalListDrag(hits *HitMap, spec *modalListDragSpec) {
	if hits == nil || spec.rect.Empty() {
		return
	}
	rect := spec.rect
	hits.OnDrag(rect, func(_, sy int) (onMove, onEnd func(x, y int)) {
		var tapFn func()
		if spec.onPress != nil && spec.total != nil {
			idx := spec.scroll + (sy - rect.Min.Y)
			if idx >= 0 && idx < spec.total() {
				tapFn = spec.onPress(idx)
			}
		}
		return makeListDragHandlers(spec, rect, sy, tapFn)
	})
}

func makeListDragHandlers(spec *modalListDragSpec, rect uv.Rectangle, startY int, tapFn func()) (onMove, onEnd func(int, int)) {
	startScroll := spec.scroll
	visible := spec.visible
	totalFn := spec.total
	dragged := false
	onMove = func(_, my int) {
		if my == startY && !dragged {
			return
		}
		dragged = true
		if spec.onScroll != nil && totalFn != nil {
			maxScroll := max(0, totalFn()-visible)
			spec.onScroll(max(0, min(maxScroll, startScroll+(startY-my))))
		}
		if spec.onRedraw != nil {
			spec.onRedraw()
		}
	}
	onEnd = func(ex, ey int) {
		if !dragged && tapFn != nil && uv.Pos(ex, ey).In(rect) {
			tapFn()
		}
	}
	return onMove, onEnd
}

func (in *modalLineInput) drawWithState(scr uv.Screen, rect uv.Rectangle, mp *modalPalette, hits *HitMap, opts *modalFilterBarOpts) {
	if rect.Empty() {
		return
	}
	fg, muted, accent := mp.inputFg, mp.inputMutedFg, mp.inputAccentFg
	fillRect(scr, rect, uv.Style{Fg: fg, Bg: mp.inputBg})
	rightEnd := in.drawFilterRightControls(scr, rect, mp, hits, opts)
	x := rect.Min.X + 1
	rem := max(0, rightEnd-x)
	if rem <= 0 {
		return
	}
	prefixFg := muted
	if opts.active {
		prefixFg = accent
	}
	if opts.prefix != "" {
		used := drawTextAt(scr, x, rect.Min.Y, rem, opts.prefix, uv.Style{Fg: prefixFg, Bg: mp.inputBg, Attrs: uv.AttrBold})
		x += used
		rem -= used
	}
	if rem <= 0 {
		return
	}
	if in.text == "" {
		drawEmptyFilterText(scr, x, rect.Min.Y, rem, mp, opts)
		return
	}
	textBudget := rem
	if opts.active {
		textBudget = max(1, rem-1)
	}
	shown := tailToWidth(in.text, textBudget)
	used := drawTextAt(scr, x, rect.Min.Y, textBudget, shown, uv.Style{Fg: fg, Bg: mp.inputBg})
	if opts.active && used < rem {
		drawTextAt(scr, x+used, rect.Min.Y, 1, "▏", uv.Style{Fg: accent, Bg: mp.inputBg})
	}
}

func (in *modalLineInput) drawFilterRightControls(scr uv.Screen, rect uv.Rectangle, mp *modalPalette, hits *HitMap, opts *modalFilterBarOpts) int {
	if hits != nil && opts.onActivate != nil {
		activate := opts.onActivate
		hits.OnClick(rect, func(_, _ int) {
			activate()
		})
	}
	rightEnd := rect.Max.X - 1
	if in.text != "" && opts.onClear != nil && rightEnd-rect.Min.X > 10 {
		clearLbl := modalClearLabel
		cw := ansi.StringWidth(clearLbl)
		cx := rightEnd - cw
		drawTextAt(scr, cx, rect.Min.Y, cw, clearLbl, uv.Style{Fg: mp.inputAccentFg, Bg: mp.inputBg, Attrs: uv.AttrBold})
		if hits != nil {
			clearFn := opts.onClear
			hits.OnClick(uv.Rect(cx, rect.Min.Y, cw, 1), func(_, _ int) {
				clearFn()
			})
		}
		rightEnd = cx
	}
	if opts.countText != "" && rightEnd-rect.Min.X > 12 {
		cw := ansi.StringWidth(opts.countText)
		if rightEnd-cw > rect.Min.X+8 {
			cx := rightEnd - cw
			drawTextAt(scr, cx, rect.Min.Y, cw, opts.countText, uv.Style{Fg: mp.inputMutedFg, Bg: mp.inputBg})
			rightEnd = cx - 1
		}
	}
	return rightEnd
}

func drawEmptyFilterText(scr uv.Screen, x, y, rem int, mp *modalPalette, opts *modalFilterBarOpts) {
	if !opts.active {
		if opts.placeholder != "" {
			drawTextAt(scr, x, y, rem, truncateText(opts.placeholder, rem), uv.Style{Fg: mp.inputMutedFg, Bg: mp.inputBg})
		}
		return
	}
	drawTextAt(scr, x, y, rem, "▏", uv.Style{Fg: mp.inputAccentFg, Bg: mp.inputBg})
	if rem > 1 && opts.placeholder != "" {
		drawTextAt(scr, x+1, y, rem-1, truncateText(opts.placeholder, rem-1), uv.Style{Fg: mp.inputMutedFg, Bg: mp.inputBg})
	}
}

func modalBadgeStyle(kind modalBadgeKind, mp *modalPalette) (label string, fg, bg color.Color) {
	switch kind {
	case modalBadgeSearch:
		return " SEARCH ", mp.activeFg, mp.activeBg
	case modalBadgeFiltered:
		return " FILTERED ", mp.inputAccentFg, mp.inputBg
	case modalBadgeCapture:
		return " CAPTURE ", mp.activeFg, mp.activeBg
	case modalBadgeConfirm:
		return " CONFIRM ", mp.inputErrFg, mp.inputBg
	default:
		return "", nil, nil
	}
}

func drawModalStatusBar(scr uv.Screen, inner uv.Rectangle, badge modalBadgeKind, hints string, mp *modalPalette) {
	if inner.Empty() || inner.Dx() < 4 {
		return
	}
	y := inner.Max.Y - 1
	fillRect(scr, uv.Rect(inner.Min.X, y, inner.Dx(), 1), uv.Style{Fg: mp.mutedFg, Bg: mp.boxBg})
	x := inner.Min.X + 1
	rem := inner.Dx() - 2
	if lbl, fg, bg := modalBadgeStyle(badge, mp); lbl != "" && rem >= ansi.StringWidth(lbl) {
		used := drawTextAt(scr, x, y, rem, lbl, uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
		x += used + 1
		rem -= used + 1
	}
	if rem > 0 && hints != "" {
		rendered := clipHintsOnDotBoundary(hints, rem)
		if strings.HasPrefix(hints, "Error: ") {
			rendered = truncateText(hints, rem)
		}
		drawTextAt(scr, x, y, rem, rendered, uv.Style{Fg: mp.mutedFg, Bg: mp.boxBg})
	}
}

func clipHintsOnDotBoundary(hints string, maxW int) string {
	if maxW <= 0 || hints == "" {
		return ""
	}
	if ansi.StringWidth(hints) <= maxW {
		return hints
	}
	parts := strings.Split(hints, hintSepDot)
	var b strings.Builder
	used := 0
	for i, part := range parts {
		need := ansi.StringWidth(part)
		sep := ""
		if i > 0 {
			sep = hintSepDot
			need += ansi.StringWidth(sep)
		}
		if used+need > maxW {
			if i == 0 {
				return truncateText(part, maxW)
			}
			break
		}
		b.WriteString(sep)
		b.WriteString(part)
		used += need
	}
	return b.String()
}
