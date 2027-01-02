package vt

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// LinkKind classifies a detected terminal link.
type LinkKind uint8

const (
	// LinkOSC8 is an explicit OSC 8 hyperlink attached to uv.Cell.Link.URL.
	LinkOSC8 LinkKind = iota + 1
	// LinkURL is an inline http:// or https:// URL.
	LinkURL
	// LinkFileLine is a path/to/file.ext:line[:col] or #L<line> reference.
	LinkFileLine
	// LinkFilePath is a plain file path without line/column suffix.
	LinkFilePath
)

const maxLinkWrapBytes = 8192

// DetectedLink describes one clickable link span in inclusive cell columns.
type DetectedLink struct {
	Kind     LinkKind
	Target   string
	StartCol int
	EndCol   int
}

// SearchMatch identifies a case-insensitive search match in absRow/col coordinates.
// For matches spanning soft-wrap boundaries, EndAbsRow > AbsRow.
type SearchMatch struct {
	AbsRow    int
	EndAbsRow int
	StartCol  int
	EndCol    int
}

func (m SearchMatch) endRow() int {
	if m.EndAbsRow > m.AbsRow {
		return m.EndAbsRow
	}
	return m.AbsRow
}

func (m SearchMatch) contains(absRow, col int) bool {
	endRow := m.endRow()
	if absRow < m.AbsRow || absRow > endRow {
		return false
	}
	if m.AbsRow == endRow {
		return col >= m.StartCol && col <= m.EndCol
	}
	if absRow == m.AbsRow {
		return col >= m.StartCol
	}
	if absRow == endRow {
		return col <= m.EndCol
	}
	return true
}

type searchCache struct {
	gen     uint64
	query   string
	matches []SearchMatch
}

var (
	urlRe      = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)
	fileLineRe = regexp.MustCompile(`(?:\.{0,2}/|~/)?[A-Za-z0-9._/@+\[\]\-][A-Za-z0-9._/@+\[\]()\-]*\.[A-Za-z0-9]{1,12}(?::[0-9]+(?::[0-9]+)?|#L[0-9]+(?:-L[0-9]+)?)`)
	filePathRe = regexp.MustCompile(`(?:\.{0,2}/|~/)?[A-Za-z0-9._@+\[\]\-][A-Za-z0-9._@+\[\]()\-]*(?:/[A-Za-z0-9._@+\[\]()\-]+)*\.[A-Za-z0-9]{1,12}|(?:\.{0,2}/|~/)[A-Za-z0-9._@+\[\]\-][A-Za-z0-9._@+\[\]()\-]*(?:/[A-Za-z0-9._@+\[\]()\-]+)+`)
)

// LinksOnRow returns all detected links on absRow with OSC 8 taking precedence over
// inline URLs, file:line[:col]/#L<line> references, and plain file paths.
func (p *PaneVT) LinksOnRow(absRow int) []DetectedLink {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if absRow < 0 || absRow >= p.totalLinesLocked() {
		return nil
	}
	w := p.emu.Width()
	oscLinks := p.scanOSC8RowLocked(absRow, w)
	text := strings.TrimRight(p.sliceRowTextLocked(absRow, w-1), " ")
	plainLinks := ScanLineLinks(text)
	if len(oscLinks) == 0 {
		return plainLinks
	}
	out := make([]DetectedLink, 0, len(oscLinks)+len(plainLinks))
	out = append(out, oscLinks...)
	for _, pl := range plainLinks {
		if !overlapsAnyLink(oscLinks, pl.StartCol, pl.EndCol) {
			out = append(out, pl)
		}
	}
	return out
}

// LinkAt returns the link covering (absRow, col), joining contiguous soft-wrapped
// rows (up to maxLinkWrapRows) so wrapped URLs and paths resolve intact.
func (p *PaneVT) LinkAt(absRow, col int) (DetectedLink, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	total := p.totalLinesLocked()
	w := p.emu.Width()
	if absRow < 0 || absRow >= total || col < 0 || col >= w {
		return DetectedLink{}, false
	}
	if osc, ok := findOSC8AtLocked(p, absRow, col, w); ok {
		return osc, true
	}
	startRow, endRow, overflow := softWrapSpanLocked(p, absRow, total, w)
	if overflow {
		return DetectedLink{}, false
	}
	if startRow == endRow {
		text := strings.TrimRight(p.sliceRowTextLocked(absRow, w-1), " ")
		for _, l := range ScanLineLinks(text) {
			if col >= l.StartCol && col <= l.EndCol {
				return l, true
			}
		}
		return DetectedLink{}, false
	}
	return findWrappedLinkAtLocked(p, startRow, endRow, absRow, col, w)
}

func findOSC8AtLocked(p *PaneVT, absRow, col, w int) (DetectedLink, bool) {
	c := col
	for c > 0 && p.rowCellAtLocked(absRow, c).Width == 0 {
		c--
	}
	url := p.rowCellAtLocked(absRow, c).Link.URL
	if url == "" {
		return DetectedLink{}, false
	}
	for _, l := range p.scanOSC8RowLocked(absRow, w) {
		if c >= l.StartCol && c <= l.EndCol {
			return l, true
		}
	}
	return DetectedLink{Kind: LinkOSC8, Target: url, StartCol: c, EndCol: c}, true
}

func softWrapSpanLocked(p *PaneVT, absRow, total, w int) (startRow, endRow int, overflow bool) {
	base := 0
	if !p.emu.IsAltScreen() {
		base = p.emu.ScrollbackLen()
	}
	startRow, endRow = absRow, absRow
	totalBytes := rowByteLenLocked(p, absRow, w)
	if totalBytes > maxLinkWrapBytes {
		return absRow, absRow, true
	}
	for startRow > 0 && isRowSoftWrappedLocked(p, startRow-1, total, w, base) {
		totalBytes += rowByteLenLocked(p, startRow-1, w)
		if totalBytes > maxLinkWrapBytes {
			return absRow, absRow, true
		}
		startRow--
	}
	for endRow < total-1 && isRowSoftWrappedLocked(p, endRow, total, w, base) {
		totalBytes += rowByteLenLocked(p, endRow+1, w)
		if totalBytes > maxLinkWrapBytes {
			return absRow, absRow, true
		}
		endRow++
	}
	return startRow, endRow, false
}

func rowByteLenLocked(p *PaneVT, r, w int) int {
	lastCol := lastNonEmptyColLocked(p, r, w)
	n := 0
	for c := 0; c <= lastCol; {
		cell := p.rowCellAtLocked(r, c)
		if cell.Content != "" && cell.Width == 0 {
			c++
			continue
		}
		if cell.Content == "" {
			n++
		} else {
			n += len(cell.Content)
		}
		c += max(cell.Width, 1)
	}
	return n
}

func isRowSoftWrappedLocked(p *PaneVT, r, total, w, base int) bool {
	if r < 0 || r >= total-1 || w <= 0 {
		return false
	}
	hasContent := false
	for x := range w {
		if p.rowCellAtLocked(r, x).Content != "" {
			hasContent = true
			break
		}
	}
	if !hasContent {
		return false
	}
	txt := p.emu.Text(uv.Pos(0, r-base), uv.Pos(w-1, r+1-base))
	return !strings.Contains(txt, "\n")
}

type wrappedCellByte struct {
	absRow    int
	startCol  int
	endCol    int
	startByte int
	endByte   int
}

func findWrappedLinkAtLocked(p *PaneVT, startRow, endRow, targetRow, targetCol, w int) (DetectedLink, bool) {
	var b strings.Builder
	var cells []wrappedCellByte
	targetByte := -1
	for r := startRow; r <= endRow; r++ {
		if tb := appendWrappedRowCells(&b, &cells, p, r, w, targetRow, targetCol); tb >= 0 {
			targetByte = tb
		}
		// Skip the trailing blank filler cell left when a wide char wraps to row r+1.
		if n := len(cells); r < endRow && n > 0 && p.rowCellAtLocked(r+1, 0).Width > 1 && strings.TrimSpace(b.String()[cells[n-1].startByte:]) == "" {
			joined := b.String()[:cells[n-1].startByte]
			cells = cells[:n-1]
			b.Reset()
			b.WriteString(joined)
		}
	}
	if targetByte < 0 {
		return DetectedLink{}, false
	}
	for _, m := range scanLineLinksByteRanges(b.String()) {
		if targetByte >= m.startByte && targetByte < m.endByte {
			sc, ec := linkColsOnRow(cells, targetRow, m.startByte, m.endByte)
			return DetectedLink{Kind: m.kind, Target: m.target, StartCol: sc, EndCol: ec}, true
		}
	}
	return DetectedLink{}, false
}

func appendWrappedRowCells(b *strings.Builder, cells *[]wrappedCellByte, p *PaneVT, r, w, targetRow, targetCol int) int { //nolint:revive // internal VT helper
	lastCol := lastNonEmptyColLocked(p, r, w)
	targetByte := -1
	for c := 0; c <= lastCol; {
		cell := p.rowCellAtLocked(r, c)
		if cell.Content != "" && cell.Width == 0 {
			c++
			continue
		}
		cw := max(cell.Width, 1)
		sb := b.Len()
		if cell.Content == "" {
			b.WriteByte(' ')
		} else {
			b.WriteString(cell.Content)
		}
		eb := b.Len()
		*cells = append(*cells, wrappedCellByte{absRow: r, startCol: c, endCol: c + cw - 1, startByte: sb, endByte: eb})
		if r == targetRow && targetCol >= c && targetCol <= c+cw-1 {
			targetByte = sb
		}
		c += cw
	}
	return targetByte
}

func lastNonEmptyColLocked(p *PaneVT, r, w int) int {
	for c := w - 1; c >= 0; c-- {
		if p.rowCellAtLocked(r, c).Content != "" {
			return c
		}
	}
	return -1
}

func linkColsOnRow(cells []wrappedCellByte, targetRow, startByte, endByte int) (startCol, endCol int) {
	found := false
	for i := range cells {
		cb := &cells[i]
		if cb.absRow != targetRow || cb.endByte <= startByte || cb.startByte >= endByte {
			continue
		}
		if !found {
			startCol = cb.startCol
			found = true
		}
		endCol = cb.endCol
	}
	return startCol, endCol
}

func (p *PaneVT) scanOSC8RowLocked(absRow, width int) []DetectedLink {
	var out []DetectedLink
	curURL := ""
	start := 0
	end := 0
	flush := func() {
		if curURL != "" {
			out = append(out, DetectedLink{Kind: LinkOSC8, Target: curURL, StartCol: start, EndCol: end})
			curURL = ""
		}
	}
	for col := 0; col < width; {
		cell := p.rowCellAtLocked(absRow, col)
		cw := max(cell.Width, 1)
		url := cell.Link.URL
		if url != curURL {
			flush()
			if url != "" {
				curURL = url
				start = col
				end = col + cw - 1
			}
		} else if curURL != "" {
			end = col + cw - 1
		}
		col += cw
	}
	flush()
	return out
}

type byteLinkSpan struct {
	kind      LinkKind
	target    string
	startByte int
	endByte   int
}

func scanLineLinksByteRanges(line string) []byteLinkSpan {
	if line == "" {
		return nil
	}
	var out []byteLinkSpan
	for _, loc := range urlRe.FindAllStringIndex(line, -1) {
		raw := trimURLTail(line[loc[0]:loc[1]])
		if raw == "" {
			continue
		}
		out = append(out, byteLinkSpan{kind: LinkURL, target: raw, startByte: loc[0], endByte: loc[0] + len(raw)})
	}
	for _, loc := range fileLineRe.FindAllStringIndex(line, -1) {
		s, e, ok := trimFilePathBounds(line[loc[0]:loc[1]])
		if !ok || startsInsidePath(line, loc[0]) || overlapsByteSpan(out, loc[0]+s, loc[0]+e) {
			continue
		}
		out = append(out, byteLinkSpan{kind: LinkFileLine, target: line[loc[0]+s : loc[0]+e], startByte: loc[0] + s, endByte: loc[0] + e})
	}
	for _, loc := range filePathRe.FindAllStringIndex(line, -1) {
		s, e, ok := trimFilePathBounds(line[loc[0]:loc[1]])
		if !ok || startsInsidePath(line, loc[0]) {
			continue
		}
		raw := trimFilePathTail(line[loc[0]+s : loc[0]+e])
		if raw == "" || overlapsByteSpan(out, loc[0]+s, loc[0]+s+len(raw)) {
			continue
		}
		out = append(out, byteLinkSpan{kind: LinkFilePath, target: raw, startByte: loc[0] + s, endByte: loc[0] + s + len(raw)})
	}
	return out
}

// ScanLineLinks detects inline URLs, file:line[:col]/#L<line> references, and plain
// file paths in line, returning exact inclusive cell columns using
// ansi.FirstGraphemeCluster with GraphemeWidth.
func ScanLineLinks(line string) []DetectedLink {
	spans := scanLineLinksByteRanges(line)
	if len(spans) == 0 {
		return nil
	}
	out := make([]DetectedLink, 0, len(spans))
	for _, sp := range spans {
		startCol, endCol := byteRangeToCols(line, sp.startByte, sp.endByte)
		out = append(out, DetectedLink{Kind: sp.kind, Target: sp.target, StartCol: startCol, EndCol: endCol})
	}
	return out
}

func byteRangeToCols(line string, startByte, endByte int) (startCol, endCol int) {
	col := 0
	pos := 0
	foundStart := false
	for pos < len(line) {
		cluster, w := ansi.FirstGraphemeCluster(line[pos:], ansi.GraphemeWidth)
		if cluster == "" {
			break
		}
		cw := max(w, 1)
		nextPos := pos + len(cluster)
		if !foundStart && startByte < nextPos {
			startCol = col
			foundStart = true
		}
		if foundStart && endByte <= nextPos {
			return startCol, col + cw - 1
		}
		col += cw
		pos = nextPos
	}
	return startCol, max(startCol, col-1)
}

// WordBoundsAt returns inclusive cell column bounds for the word at (absRow, col).
func (p *PaneVT) WordBoundsAt(absRow, col int) (startCol, endCol int, ok bool) {
	text := p.LineText(absRow)
	if text == "" || col < 0 {
		return 0, 0, false
	}
	spans := graphemeSpans(text)
	idx := findSpanAtCol(spans, col)
	if idx < 0 || !isWordCluster(spans[idx].text) {
		return 0, 0, false
	}
	lo, hi := idx, idx
	for lo > 0 && isWordCluster(spans[lo-1].text) {
		lo--
	}
	for hi+1 < len(spans) && isWordCluster(spans[hi+1].text) {
		hi++
	}
	return spans[lo].startCol, spans[hi].endCol, true
}

// LineBoundsAt returns inclusive cell column bounds for non-empty text on absRow.
func (p *PaneVT) LineBoundsAt(absRow int) (startCol, endCol int, ok bool) {
	text := p.LineText(absRow)
	if text == "" {
		return 0, 0, false
	}
	spans := graphemeSpans(text)
	if len(spans) == 0 {
		return 0, 0, false
	}
	return 0, spans[len(spans)-1].endCol, true
}

type gSpan struct {
	text     string
	startCol int
	endCol   int
}

func graphemeSpans(line string) []gSpan {
	var out []gSpan
	col := 0
	pos := 0
	for pos < len(line) {
		cluster, w := ansi.FirstGraphemeCluster(line[pos:], ansi.GraphemeWidth)
		if cluster == "" {
			break
		}
		cw := max(w, 1)
		out = append(out, gSpan{text: cluster, startCol: col, endCol: col + cw - 1})
		col += cw
		pos += len(cluster)
	}
	return out
}

func findSpanAtCol(spans []gSpan, col int) int {
	for i := range spans {
		if col >= spans[i].startCol && col <= spans[i].endCol {
			return i
		}
	}
	return -1
}

func isWordCluster(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			return true
		}
	}
	return false
}

// Search returns all case-insensitive matches for query (cached by contentGen).
func (p *PaneVT) Search(query string) []SearchMatch {
	if query == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	matches := p.ensureSearchCacheLocked(query)
	out := make([]SearchMatch, len(matches))
	copy(out, matches)
	return out
}

// FindRowMatches returns cached case-insensitive matches for query on absRow.
func (p *PaneVT) FindRowMatches(absRow int, query string) []SearchMatch {
	if query == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	matches := p.ensureSearchCacheLocked(query)
	var out []SearchMatch
	for _, m := range matches {
		if absRow >= m.AbsRow && absRow <= m.endRow() {
			out = append(out, m)
		}
	}
	return out
}

// CountMatches returns the number of cached case-insensitive matches for query.
func (p *PaneVT) CountMatches(query string) int {
	if query == "" {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.ensureSearchCacheLocked(query))
}

// SearchFrom returns the next (forward=true) or previous match relative to (absRow, col).
func (p *PaneVT) SearchFrom(query string, absRow, col int, forward bool) (SearchMatch, bool) {
	if query == "" {
		return SearchMatch{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	matches := p.ensureSearchCacheLocked(query)
	if len(matches) == 0 {
		return SearchMatch{}, false
	}
	if forward {
		for _, m := range matches {
			if m.AbsRow > absRow || (m.AbsRow == absRow && m.StartCol > col) {
				return m, true
			}
		}
		return matches[0], true
	}
	for i := len(matches) - 1; i >= 0; i-- {
		m := matches[i]
		if m.AbsRow < absRow || (m.AbsRow == absRow && m.StartCol < col) {
			return m, true
		}
	}
	return matches[len(matches)-1], true
}

// SearchMatchIndex returns the 0-based index of target within cached matches, or -1.
func (p *PaneVT) SearchMatchIndex(query string, target SearchMatch) int {
	if query == "" {
		return -1
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, m := range p.ensureSearchCacheLocked(query) {
		if m == target {
			return i
		}
	}
	return -1
}

func (p *PaneVT) ensureSearchCacheLocked(query string) []SearchMatch {
	gen := p.contentGen.Load()
	lower := strings.ToLower(query)
	if p.search.gen == gen && p.search.query == lower {
		return p.search.matches
	}
	if !emuMaybeContainsASCIIFold(p.emu, lower) {
		p.search = searchCache{gen: gen, query: lower, matches: nil}
		return nil
	}
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(query))
	if err != nil {
		return nil
	}
	base := 0
	if !p.emu.IsAltScreen() {
		base = p.emu.ScrollbackLen()
	}
	raw := p.emu.Search(re)
	matches := make([]SearchMatch, 0, len(raw))
	for _, m := range raw {
		matches = append(matches, SearchMatch{
			AbsRow:    m.Start.Y + base,
			EndAbsRow: m.End.Y + base,
			StartCol:  m.Start.X,
			EndCol:    m.End.X,
		})
	}
	p.search = searchCache{gen: gen, query: lower, matches: matches}
	return matches
}

type asciiFoldScan struct {
	needle          []byte
	needUnicodeFold bool
	rowBuf          []byte
	overlap         []byte
}

// emuMaybeContainsASCIIFold performs a fast zero-regex pre-check over
// scrollback and screen rows so large non-matching histories avoid regexp work.
// It returns true conservatively whenever non-ASCII or long wrapped queries
// could cross multiple rows.
func emuMaybeContainsASCIIFold(emu *cvt.Emulator, lower string) bool {
	if lower == "" || len(lower) > 64 || len(lower) >= max(1, emu.Width()) {
		return true
	}
	for i := 0; i < len(lower); i++ {
		if lower[i] >= 0x80 {
			return true
		}
	}
	sc := asciiFoldScan{
		needle:          []byte(lower),
		needUnicodeFold: strings.ContainsAny(lower, "ks"),
	}
	if !emu.IsAltScreen() {
		sb := emu.Scrollback()
		sbLen := sb.Len()
		for y := range sbLen {
			if sc.matchLine(sb.Line(y)) {
				return true
			}
		}
	}
	h := emu.Height()
	w := emu.Width()
	for y := range h {
		if sc.matchScreenRow(emu, y, w) {
			return true
		}
	}
	return false
}

func (sc *asciiFoldScan) matchScreenRow(emu *cvt.Emulator, y, w int) bool {
	buf := sc.rowBuf[:0]
	buf = append(buf, sc.overlap...)
	for x := range w {
		c := emu.CellAt(x, y)
		if c == nil || c.Content == "" {
			continue
		}
		if sc.needUnicodeFold && hasNonASCIIByte(c.Content) {
			return true
		}
		buf = appendLowerASCII(buf, c.Content)
	}
	sc.rowBuf = buf
	if bytes.Contains(buf, sc.needle) {
		return true
	}
	sc.overlap = keepTail(sc.overlap[:0], buf, len(sc.needle)-1)
	return false
}

func hasNonASCIIByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

func (sc *asciiFoldScan) matchLine(line uv.Line) bool {
	buf := sc.rowBuf[:0]
	buf = append(buf, sc.overlap...)
	for i := range line {
		if line[i].Content != "" {
			if sc.needUnicodeFold && hasNonASCIIByte(line[i].Content) {
				return true
			}
			buf = appendLowerASCII(buf, line[i].Content)
		}
	}
	sc.rowBuf = buf
	if bytes.Contains(buf, sc.needle) {
		return true
	}
	sc.overlap = keepTail(sc.overlap[:0], buf, len(sc.needle)-1)
	return false
}

func appendLowerASCII(dst []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		dst = append(dst, b)
	}
	return dst
}

func keepTail(dst, src []byte, n int) []byte {
	if n <= 0 || len(src) == 0 {
		return dst[:0]
	}
	if len(src) > n {
		src = src[len(src)-n:]
	}
	return append(dst[:0], src...)
}
