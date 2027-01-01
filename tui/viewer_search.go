package tui

import (
	"fmt"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship/preview"
)

type viewerSearchMatch struct {
	visIdx   int
	startCol int // display column relative to line text (excluding gutter)
	endCol   int // exclusive display column
}

type matchRange struct {
	start int
	end   int
}

type viewerSearchState struct {
	query         string
	editing       bool
	originRow     int
	originScroll  int
	originHOffset int
	current       int
	matches       []viewerSearchMatch
	rowSpans      []matchRange
	cacheGen      uint64
	cacheWrapW    int
	cacheWrapOn   bool
	cacheSource   bool
	cacheQuery    string
}

func (s *viewerSearchState) isEditing() bool {
	return s != nil && s.editing
}

func (s *viewerSearchState) isActive() bool {
	return s != nil && s.query != ""
}

func (s *viewerSearchState) clear() {
	if s != nil {
		*s = viewerSearchState{}
	}
}

func (s *viewerSearchState) begin(v *fileViewerState) {
	if !v.loading {
		if v.content == nil {
			return
		}
		if v.content.Kind == preview.KindImage || v.content.Kind == preview.KindBinary {
			v.app.showToastNow("Search unavailable for this file", false)
			return
		}
		if v.isRenderedMode() {
			v.app.showToastNow("Press v for Source mode to search", false)
			return
		}
	}
	if !v.loading && (v.lastRect.Dy() < 4 || v.lastRect.Dx() < 8) {
		v.app.showToastNow("Viewer too short to search", false)
		return
	}
	s.editing = true
	s.originRow = v.cursor
	s.originScroll = v.scroll
	s.originHOffset = v.hScrollState(true).offset
	if !v.loading && s.query != "" {
		wrapW := v.contentWrapWidth()
		s.ensureMatches(v, v.activeLines(wrapW), wrapW)
	}
	v.app.loop.markFrameDirty()
}

func (s *viewerSearchState) afterContentLoaded(v *fileViewerState) {
	if s == nil || (!s.editing && s.query == "") || v.content == nil {
		return
	}
	if v.content.Kind == preview.KindImage || v.content.Kind == preview.KindBinary {
		s.clear()
		v.app.showToastNow("Search unavailable for this file", false)
		return
	}
	if v.isRenderedMode() {
		s.clear()
		v.app.showToastNow("Press v for Source mode to search", false)
		return
	}
	if s.query == "" {
		return
	}
	lines := v.content.StyledLines
	if v.content.HasRendered && v.sourceMode {
		lines = v.content.SourceLines
	}
	wrapW := v.contentWrapWidth()
	if v.effectiveWrap() && wrapW > 0 {
		lines = preview.WrapLines(lines, wrapW)
	}
	s.cacheQuery = ""
	matches := s.ensureMatches(v, lines, wrapW)
	if len(matches) == 0 {
		s.current = 0
		return
	}
	s.current = firstMatchAtOrAfter(matches, s.originRow)
	v.cursor = matches[s.current].visIdx
	v.ensureVisible(len(lines))
	if v.canHScroll() {
		hs := v.hScrollState(true)
		measureViewerMaxWidth(hs, v, lines, max(1, v.lastRect.Dx()-v.gutterWidth()-2))
		hs.ensureVisibleCols(matches[s.current].startCol, matches[s.current].endCol)
	}
}

func firstMatchAtOrAfter(matches []viewerSearchMatch, origin int) int {
	for i := range matches {
		if matches[i].visIdx >= origin {
			return i
		}
	}
	return 0
}

func (s *viewerSearchState) handleEditKey(v *fileViewerState, k uv.Key) {
	if k.Code == uv.KeyEscape {
		v.cursor = s.originRow
		v.scroll = s.originScroll
		hOff := s.originHOffset
		s.clear()
		if v.content != nil {
			lines := v.activeLines(v.contentWrapWidth())
			v.cursor = max(0, min(v.cursor, max(0, len(lines)-1)))
			v.scroll = clampScroll(v.scroll, len(lines), max(1, v.lastVisible))
		}
		if v.canHScroll() {
			v.hScrollState(true).setOffset(hOff)
		}
		v.app.loop.markFrameDirty()
		return
	}
	next, changed, done := applyInlineEditKey(s.query, k)
	s.query = next
	if done {
		s.editing = false
		if s.query == "" {
			s.clear()
		}
	}
	if changed {
		s.onQueryChanged(v)
	}
	v.app.loop.markFrameDirty()
}

func (s *viewerSearchState) handlePaste(v *fileViewerState, raw string) {
	next := appendInlineQuery(s.query, raw)
	if next == s.query {
		return
	}
	s.query = next
	s.onQueryChanged(v)
	v.app.loop.markFrameDirty()
}

func (s *viewerSearchState) onQueryChanged(v *fileViewerState) {
	if s.query == "" {
		s.matches = nil
		s.rowSpans = nil
		s.current = 0
		s.cacheQuery = ""
		return
	}
	wrapW := v.contentWrapWidth()
	lines := v.activeLines(wrapW)
	matches := s.ensureMatches(v, lines, wrapW)
	if len(matches) == 0 {
		s.current = 0
		return
	}
	idx := 0
	for i := range matches {
		if matches[i].visIdx >= s.originRow {
			idx = i
			break
		}
	}
	s.current = idx
	v.cursor = matches[idx].visIdx
	v.ensureVisible(len(lines))
	if v.canHScroll() {
		v.hScrollState(true).ensureVisibleCols(matches[idx].startCol, matches[idx].endCol)
	}
}

func (s *viewerSearchState) jumpMatch(v *fileViewerState, delta int) {
	if s == nil || s.query == "" {
		return
	}
	wrapW := v.contentWrapWidth()
	lines := v.activeLines(wrapW)
	matches := s.ensureMatches(v, lines, wrapW)
	if len(matches) == 0 {
		return
	}
	n := len(matches)
	if v.cursor != matches[s.current].visIdx {
		s.current = pickMatchFromCursor(matches, v.cursor, delta)
	} else {
		s.current = ((s.current+delta)%n + n) % n
	}
	v.cursor = matches[s.current].visIdx
	v.ensureVisible(len(lines))
	if v.canHScroll() {
		hs := v.hScrollState(true)
		measureViewerMaxWidth(hs, v, lines, max(1, v.lastRect.Dx()-v.gutterWidth()-2))
		hs.ensureVisibleCols(matches[s.current].startCol, matches[s.current].endCol)
	}
	v.app.loop.markFrameDirty()
}

func pickMatchFromCursor(matches []viewerSearchMatch, cursor, delta int) int {
	if delta > 0 {
		for i := range matches {
			if matches[i].visIdx > cursor {
				return i
			}
		}
		return 0
	}
	for i := len(matches) - 1; i >= 0; i-- {
		if matches[i].visIdx < cursor {
			return i
		}
	}
	return len(matches) - 1
}

func (s *viewerSearchState) ensureMatches(v *fileViewerState, lines []preview.StyledLine, wrapW int) []viewerSearchMatch {
	if s == nil || s.query == "" || v.isRenderedMode() {
		return nil
	}
	wrapOn := v.effectiveWrap()
	if s.cacheGen == v.gen && s.cacheWrapW == wrapW && s.cacheWrapOn == wrapOn && s.cacheSource == v.sourceMode && s.cacheQuery == s.query {
		return s.matches
	}
	lowerQ := strings.ToLower(s.query)
	var out []viewerSearchMatch
	rowSpans := make([]matchRange, len(lines))
	for idx := range lines {
		start := len(out)
		out = append(out, findLineSearchMatches(idx, &lines[idx], lowerQ)...)
		rowSpans[idx] = matchRange{start: start, end: len(out)}
	}
	s.matches = out
	s.rowSpans = rowSpans
	s.cacheGen, s.cacheWrapW, s.cacheWrapOn, s.cacheSource, s.cacheQuery = v.gen, wrapW, wrapOn, v.sourceMode, s.query
	if s.current >= len(out) {
		s.current = max(0, len(out)-1)
	}
	return out
}

func findLineSearchMatches(visIdx int, ln *preview.StyledLine, lowerQ string) []viewerSearchMatch {
	if lowerQ == "" || len(ln.Spans) == 0 {
		return nil
	}
	var folded strings.Builder
	var colStart, colEnd, byteEnd []int
	col := 0
	for _, sp := range ln.Spans {
		col = appendFoldedClusters(&folded, sp.Text, col, &colStart, &colEnd, &byteEnd)
	}
	text := folded.String()
	if text == "" || len(text) < len(lowerQ) {
		return nil
	}
	var matches []viewerSearchMatch
	byteOff, clusterOff := 0, 0
	for {
		rel := strings.Index(text[byteOff:], lowerQ)
		if rel < 0 {
			break
		}
		matchStart := byteOff + rel
		matchEnd := matchStart + len(lowerQ)
		startIdx := advanceClusterIdx(byteEnd, clusterOff, matchStart+1)
		endIdx := advanceClusterIdx(byteEnd, startIdx, matchEnd)
		if startIdx < len(colStart) && endIdx < len(colEnd) {
			matches = append(matches, viewerSearchMatch{
				visIdx:   visIdx,
				startCol: colStart[startIdx],
				endCol:   colEnd[endIdx],
			})
		}
		clusterOff = endIdx + 1
		byteOff = matchEnd
	}
	return matches
}

func appendFoldedClusters(folded *strings.Builder, s string, col int, colStart, colEnd, byteEnd *[]int) int {
	for i := 0; i < len(s); {
		ch := s[i]
		if ch < 0x80 && (i+1 >= len(s) || s[i+1] < 0x80) {
			if ch >= 'A' && ch <= 'Z' {
				ch += 'a' - 'A'
			}
			folded.WriteByte(ch)
			w := 1
			if ch < 0x20 || ch == 0x7f {
				w = 0
			}
			*colStart = append(*colStart, col)
			*colEnd = append(*colEnd, col+w)
			*byteEnd = append(*byteEnd, folded.Len())
			col += w
			i++
			continue
		}
		cluster, w := ansi.FirstGraphemeCluster(s[i:], ansi.GraphemeWidth)
		if cluster == "" {
			break
		}
		folded.WriteString(strings.ToLower(cluster))
		*colStart = append(*colStart, col)
		*colEnd = append(*colEnd, col+max(0, w))
		*byteEnd = append(*byteEnd, folded.Len())
		col += max(0, w)
		i += len(cluster)
	}
	return col
}

func advanceClusterIdx(byteEnd []int, from, targetByte int) int {
	i := from
	for i < len(byteEnd) && byteEnd[i] < targetByte {
		i++
	}
	return i
}

func (s *viewerSearchState) drawFooter(v *fileViewerState, scr uv.Screen, inner uv.Rectangle, wrapW int, lines []preview.StyledLine, hits *HitMap) bool {
	if s == nil || (!s.editing && s.query == "") {
		return false
	}
	a := v.app
	matches := s.ensureMatches(v, lines, wrapW)
	row := uv.Rect(inner.Min.X, inner.Max.Y-1, inner.Dx(), 1)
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
		leftMax := max(1, row.Dx()-rightW-2)
		drawTextAt(scr, row.Min.X+1, row.Min.Y, leftMax, truncateText(left, leftMax), uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
		if row.Dx() > rightW {
			drawTextAt(scr, row.Max.X-rightW, row.Min.Y, ansi.StringWidth(countTxt), countTxt, uv.Style{Fg: mutedFg, Bg: bg})
		}
		return true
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
	return true
}

func (s *viewerSearchState) rowMatches(visIdx int) (slice []viewerSearchMatch, activeOffset int) {
	if s == nil || s.query == "" || visIdx < 0 || visIdx >= len(s.rowSpans) {
		return nil, -1
	}
	r := s.rowSpans[visIdx]
	if r.start >= r.end || r.end > len(s.matches) {
		return nil, -1
	}
	return s.matches[r.start:r.end], s.current - r.start
}

func viewerMatchStyle(v *fileViewerState, active bool) uv.Style {
	a := v.app
	if active {
		bg := a.pal.Focus
		return uv.Style{Fg: modePillFg(bg), Bg: bg, Attrs: uv.AttrBold}
	}
	bg := a.theme.YellowSubtle
	fg := ensureContrast(a.pal.Text, bg, contrastInk(bg), contrastInk(bg), minMutedContrast)
	return uv.Style{Fg: fg, Bg: bg, Underline: uv.UnderlineSingle}
}

type hlSpanCursor struct {
	scr       uv.Screen
	x         int
	y         int
	maxX      int
	col       int
	mIdx      int
	activeOff int
	matches   []viewerSearchMatch
}

func (hc *hlSpanCursor) classify(col, endCol int) int {
	for hc.mIdx < len(hc.matches) && hc.matches[hc.mIdx].endCol <= col {
		hc.mIdx++
	}
	if hc.mIdx >= len(hc.matches) {
		return 0
	}
	m := hc.matches[hc.mIdx]
	if col < m.endCol && endCol > m.startCol {
		if hc.mIdx == hc.activeOff {
			return 2
		}
		return 1
	}
	return 0
}

func nextGraphemeFast(s string, i int) (cluster string, width int) {
	if s[i] < 0x80 && (i+1 >= len(s) || s[i+1] < 0x80) {
		if s[i] < 0x20 || s[i] == 0x7f {
			return s[i : i+1], 0
		}
		return s[i : i+1], 1
	}
	cluster, width = ansi.FirstGraphemeCluster(s[i:], ansi.GraphemeWidth)
	return cluster, width
}

func viewerSearchOf(v *fileViewerState, create bool) *viewerSearchState {
	if v.cache == nil {
		if !create {
			return nil
		}
		v.ensureCache()
	}
	if v.cache.search == nil && create {
		v.cache.search = &viewerSearchState{}
	}
	return v.cache.search
}

func viewerScrollDelta(k uv.Key, page int) (delta int, ok bool) {
	switch k.Code {
	case 'j', uv.KeyDown:
		return 1, true
	case 'k', uv.KeyUp:
		return -1, true
	case 'd', uv.KeyPgDown:
		return page, true
	case 'u', uv.KeyPgUp:
		return -page, true
	default:
		return 0, false
	}
}

func isEndOrUpperG(k uv.Key) bool {
	return k.Code == uv.KeyEnd || k.Text == "G" || (k.Mod.Contains(uv.ModShift) && k.ShiftedCode == 'G') || k.Code == 'G' || (k.Code == 'g' && k.Mod.Contains(uv.ModShift))
}

func isKeyRune(k uv.Key, ch rune) bool {
	s := string(ch)
	return k.Text == s || (k.Mod.Contains(uv.ModShift) && k.ShiftedCode == ch) || k.Code == ch
}

func isSlashTriggerKey(k uv.Key) bool {
	mods := k.Mod &^ (uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock)
	if mods&^uv.ModShift != 0 || k.Text == "?" {
		return false
	}
	return k.Text == "/" || (k.Code == '/' && !mods.Contains(uv.ModShift))
}
