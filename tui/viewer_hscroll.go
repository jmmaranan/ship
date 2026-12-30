package tui

import (
	"fmt"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

const hScrollStepCols = 4

type hScrollState struct {
	offset       int
	maxWidth     int
	viewWidth    int
	cacheGen     uint64
	cacheSource  bool
	cacheWrapOn  bool
	cacheRowsVer uint64
}

func (h *hScrollState) reset() {
	if h == nil {
		return
	}
	h.offset = 0
}

func (h *hScrollState) maxOffset() int {
	if h == nil || h.maxWidth <= h.viewWidth || h.viewWidth <= 0 {
		return 0
	}
	return h.maxWidth - h.viewWidth
}

func (h *hScrollState) active() bool {
	return h != nil && h.maxOffset() > 0
}

func (h *hScrollState) clamp() {
	if h == nil {
		return
	}
	mo := h.maxOffset()
	if mo <= 0 {
		h.offset = 0
		return
	}
	h.offset = max(0, min(h.offset, mo))
}

func (h *hScrollState) setOffset(next int) {
	if h == nil {
		return
	}
	h.offset = max(0, min(next, h.maxOffset()))
}

func (h *hScrollState) scrollBy(delta int) {
	if h == nil {
		return
	}
	h.setOffset(h.offset + delta)
}

func (h *hScrollState) ensureVisibleCols(startCol, endCol int) {
	if h == nil || h.viewWidth <= 0 || h.maxOffset() <= 0 {
		return
	}
	if endCol-startCol >= h.viewWidth || startCol < h.offset {
		h.setOffset(startCol)
	} else if endCol > h.offset+h.viewWidth {
		h.setOffset(endCol - h.viewWidth)
	}
}

func (h *hScrollState) footerTag() string {
	if h == nil || h.offset <= 0 {
		return ""
	}
	return fmt.Sprintf(" · col +%d", h.offset)
}

func (v *fileViewerState) hScrollState(create bool) *hScrollState {
	if v.cache == nil {
		if !create {
			return nil
		}
		v.ensureCache()
	}
	return &v.cache.hscroll
}

func (d *diffReviewState) hScrollState(create bool) *hScrollState {
	if d.cache == nil {
		if !create {
			return nil
		}
		d.ensureCache()
	}
	return &d.cache.hscroll
}

func (v *fileViewerState) canHScroll() bool {
	if v.content == nil || v.effectiveWrap() || v.isGlamourRendered() {
		return false
	}
	return v.content.Kind != preview.KindImage && v.content.Kind != preview.KindBinary
}

func (d *diffReviewState) canHScroll() bool {
	if d.content == nil || d.effectiveWrap() {
		return false
	}
	return !d.content.Binary && d.content.Err == ""
}

func spansDisplayWidth(spans []preview.Span) int {
	w := 0
	for i := range spans {
		s := spans[i].Text
		if isPrintableASCII(s) {
			w += len(s)
			continue
		}
		for pos := 0; pos < len(s); {
			cluster, cw := nextGraphemeFast(s, pos)
			if cluster == "" {
				break
			}
			w += max(0, cw)
			pos += len(cluster)
		}
	}
	return w
}

func isPrintableASCII(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func registerHWheelArea(hits *HitMap, inner uv.Rectangle, wheelRows int, hs *hScrollState, markDirty func()) {
	hits.OnHWheel(uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), wheelRows), func(_, _, delta int) {
		hs.scrollBy(delta)
		markDirty()
	})
}

func measureViewerMaxWidth(hs *hScrollState, v *fileViewerState, lines []preview.StyledLine, viewW int) {
	hs.viewWidth = max(1, viewW)
	wrapOn := v.effectiveWrap()
	if !v.canHScroll() {
		hs.maxWidth = 0
		hs.offset = 0
		return
	}
	if hs.cacheGen == v.gen && hs.cacheSource == v.sourceMode && hs.cacheWrapOn == wrapOn && hs.maxWidth > 0 {
		hs.clamp()
		return
	}
	mx := 0
	for i := range lines {
		if w := spansDisplayWidth(lines[i].Spans); w > mx {
			mx = w
		}
	}
	hs.maxWidth = mx
	hs.cacheGen, hs.cacheSource, hs.cacheWrapOn = v.gen, v.sourceMode, wrapOn
	hs.clamp()
}

func measureDiffMaxWidth(hs *hScrollState, d *diffReviewState, rows []diffDisplayRow, viewW int) {
	hs.viewWidth = max(1, viewW)
	wrapOn := d.effectiveWrap()
	ver := uint64(0)
	if d.cache != nil && d.cache.comments != nil {
		ver = d.cache.comments.version
	}
	if !d.canHScroll() {
		hs.maxWidth = 0
		hs.offset = 0
		return
	}
	if hs.cacheGen == d.gen && hs.cacheWrapOn == wrapOn && hs.cacheRowsVer == ver && hs.maxWidth > 0 {
		hs.clamp()
		return
	}
	mx := 0
	for i := range rows {
		if rows[i].isComment {
			continue
		}
		if w := spansDisplayWidth(rows[i].spans); w > mx {
			mx = w
		}
	}
	hs.maxWidth = mx
	hs.cacheGen, hs.cacheWrapOn, hs.cacheRowsVer = d.gen, wrapOn, ver
	hs.clamp()
}

// shouldShowHScroll returns true only when unwrapped content overflows viewWidth
// and the viewport has room for >= 3 body rows + 1 scrollbar + 1 footer.
func shouldShowHScroll(canScroll bool, hs *hScrollState, innerH int) bool {
	return canScroll && innerH >= 5 && hs.active()
}

func (v *fileViewerState) handleHScrollKey(k uv.Key) bool {
	hs := v.hScrollState(true)
	can := v.canHScroll() && hs.active()
	return handleHScrollKey(k, hs, can, func() {
		if v.app.isMobile() {
			v.close()
			return
		}
		v.app.panels.focus = panelFiles
	}, v.app.loop.markFrameDirty)
}

func (d *diffReviewState) handleHScrollKey(k uv.Key) bool {
	hs := d.hScrollState(true)
	can := d.canHScroll() && hs.active()
	return handleHScrollKey(k, hs, can, d.handleLeftKey, d.app.loop.markFrameDirty)
}

func hScrollKeyDelta(k uv.Key, page int) (delta int, ok bool) {
	switch {
	case isKeyRune(k, 'L') || (k.Code == uv.KeyRight && k.Mod.Contains(uv.ModShift)):
		return page, true
	case isKeyRune(k, 'H') || (k.Code == uv.KeyLeft && k.Mod.Contains(uv.ModShift)):
		return -page, true
	case (k.Code == 'l' || k.Code == uv.KeyRight) && !k.Mod.Contains(uv.ModShift):
		return hScrollStepCols, true
	default:
		return 0, false
	}
}

func handleHScrollKey(k uv.Key, hs *hScrollState, canScroll bool, onExitLeft, markDirty func()) bool {
	if hasNonShiftMod(k) {
		return false
	}
	page := max(hScrollStepCols, hs.viewWidth/2)
	if delta, ok := hScrollKeyDelta(k, page); ok {
		return applyHScrollDelta(canScroll, hs, delta, markDirty)
	}
	switch {
	case (k.Code == 'h' || k.Code == uv.KeyLeft) && !k.Mod.Contains(uv.ModShift):
		if canScroll && hs.offset > 0 {
			hs.scrollBy(-hScrollStepCols)
			markDirty()
			return true
		}
		onExitLeft()
		return true
	case k.Code == '0' && !k.Mod.Contains(uv.ModShift) && canScroll:
		hs.setOffset(0)
		markDirty()
		return true
	case isKeyRune(k, '$') && canScroll:
		hs.setOffset(hs.maxOffset())
		markDirty()
		return true
	default:
		return false
	}
}

func applyHScrollDelta(canScroll bool, hs *hScrollState, delta int, markDirty func()) bool {
	if !canScroll {
		return false
	}
	hs.scrollBy(delta)
	markDirty()
	return true
}

type hScrollBarGeom struct {
	x0         int
	y          int
	barW       int
	trackX     int
	trackW     int
	thumbStart int
	thumbW     int
}

func (h *hScrollState) drawBar(pal *ship.Palette, th *themeTokens, scr uv.Screen, rect uv.Rectangle, hits *HitMap, markDirty func()) {
	if rect.Empty() || rect.Dx() < 5 || !h.active() {
		return
	}
	bg := th.CanvasBg
	trackFg := ensureContrast(th.CanvasMuted, bg, pal.Subtext, contrastInk(bg), minMutedContrast)
	arrowFg := ensureContrast(pal.Subtext, bg, pal.Text, contrastInk(bg), minMutedContrast)
	thumbFg := ensureContrast(pal.Focus, bg, pal.Text, contrastInk(bg), minMutedContrast)
	fillRect(scr, rect, uv.Style{Bg: bg})

	x0, y := rect.Min.X, rect.Min.Y
	barW := rect.Dx()
	trackX, trackW := x0+1, barW-2
	maxOff := h.maxOffset()
	thumbW := max(2, min(trackW-1, (h.viewWidth*trackW)/max(1, h.maxWidth)))
	if trackW <= 2 {
		thumbW = 1
	}
	thumbStart := trackX
	if maxOff > 0 && trackW > thumbW {
		thumbStart = trackX + (h.offset*(trackW-thumbW))/maxOff
	}

	drawTextAt(scr, x0, y, 1, "◂", uv.Style{Fg: arrowFg, Bg: bg})
	drawTextAt(scr, x0+barW-1, y, 1, "▸", uv.Style{Fg: arrowFg, Bg: bg})
	for x := trackX; x < trackX+trackW; x++ {
		if x >= thumbStart && x < thumbStart+thumbW {
			drawTextAt(scr, x, y, 1, "━", uv.Style{Fg: thumbFg, Bg: bg, Attrs: uv.AttrBold})
		} else {
			drawTextAt(scr, x, y, 1, "─", uv.Style{Fg: trackFg, Bg: bg})
		}
	}

	h.registerHits(&hScrollBarGeom{
		x0: x0, y: y, barW: barW, trackX: trackX, trackW: trackW, thumbStart: thumbStart, thumbW: thumbW,
	}, hits, markDirty)
}

func (h *hScrollState) registerHits(g *hScrollBarGeom, hits *HitMap, markDirty func()) {
	hits.OnClick(uv.Rect(g.x0, g.y, 1, 1), func(_, _ int) {
		h.scrollBy(-hScrollStepCols)
		markDirty()
	})
	hits.OnClick(uv.Rect(g.x0+g.barW-1, g.y, 1, 1), func(_, _ int) {
		h.scrollBy(hScrollStepCols)
		markDirty()
	})
	page := max(hScrollStepCols, h.viewWidth/2)
	trackRect := uv.Rect(g.trackX, g.y, g.trackW, 1)
	// Handle both track paging and thumb drag in OnDrag (handleMouseClick dispatches OnDrag first).
	hits.OnDrag(trackRect, func(sx, _ int) (onMove, onEnd func(int, int)) {
		maxOff := h.maxOffset()
		denom := max(1, g.trackW-g.thumbW)
		onThumb := sx >= g.thumbStart && sx < g.thumbStart+g.thumbW
		grabOff := g.thumbW / 2
		switch {
		case onThumb:
			grabOff = sx - g.thumbStart
		case sx < g.thumbStart:
			h.scrollBy(-page)
			markDirty()
		default:
			h.scrollBy(page)
			markDirty()
		}
		moved := false
		return func(mx, _ int) {
			if mx == sx && !moved {
				return
			}
			moved = true
			rel := max(0, min(denom, mx-grabOff-g.trackX))
			h.setOffset((rel * maxOff) / denom)
			markDirty()
		}, func(_, _ int) {}
	})
}

func skipASCIICols(s string, hc *hlSpanCursor, skipCols int) int {
	if hc.col >= skipCols {
		return 0
	}
	limit := min(len(s), skipCols-hc.col)
	for i := range limit {
		if s[i] < 0x20 || s[i] >= 0x7f {
			if s[i] >= 0x80 && i > 0 {
				i--
			}
			hc.col += i
			return i
		}
	}
	// If the byte right at limit is part of a combining sequence, back up one ASCII byte.
	if limit > 0 && limit < len(s) && s[limit] >= 0x80 {
		limit--
	}
	hc.col += limit
	return limit
}

func flushStyledSeg(v *fileViewerState, hc *hlSpanCursor, seg *strings.Builder, baseSt uv.Style, kind int) {
	if seg.Len() == 0 || hc.x >= hc.maxX {
		seg.Reset()
		return
	}
	st := baseSt
	if kind > 0 {
		st = viewerMatchStyle(v, kind == 2)
	}
	hc.x += drawTextAt(hc.scr, hc.x, hc.y, hc.maxX-hc.x, seg.String(), st)
	seg.Reset()
}

func drawViewerSpanSliced(v *fileViewerState, hc *hlSpanCursor, sp *preview.Span, baseSt uv.Style, skipCols int, hasMatches bool) {
	s := sp.Text
	if s == "" || hc.x >= hc.maxX {
		return
	}
	if skipCols <= 0 && !hasMatches {
		w := drawTextAt(hc.scr, hc.x, hc.y, hc.maxX-hc.x, s, baseSt)
		hc.x += w
		hc.col += w
		return
	}
	i := skipASCIICols(s, hc, skipCols)
	var seg strings.Builder
	curKind := 0
	for i < len(s) && hc.x < hc.maxX {
		cluster, cw := nextGraphemeFast(s, i)
		if cluster == "" {
			break
		}
		endCol := hc.col + max(0, cw)
		if endCol <= skipCols {
			hc.col = endCol
			i += len(cluster)
			continue
		}
		kind := 0
		if hasMatches {
			kind = hc.classify(hc.col, max(hc.col+1, endCol))
		}
		if kind != curKind {
			flushStyledSeg(v, hc, &seg, baseSt, curKind)
			curKind = kind
		}
		// Pad a wide 2-cell glyph straddling skipCols so following columns stay aligned.
		if hc.col < skipCols {
			seg.WriteByte(' ')
		} else {
			seg.WriteString(cluster)
		}
		hc.col = endCol
		i += len(cluster)
	}
	flushStyledSeg(v, hc, &seg, baseSt, curKind)
}
