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
	// LinkFileLine is a path/to/file.ext:line[:col] reference.
	LinkFileLine
)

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
	fileLineRe = regexp.MustCompile(`(?:\.{0,2}/|~/)?[A-Za-z0-9._/\-]+\.[A-Za-z0-9]{1,12}:[0-9]+(?::[0-9]+)?`)
)

// LinksOnRow returns all detected links on absRow with OSC 8 taking precedence over
// inline URLs and file:line[:col] references.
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

// LinkAt returns the link covering (absRow, col), if any.
func (p *PaneVT) LinkAt(absRow, col int) (DetectedLink, bool) {
	for _, l := range p.LinksOnRow(absRow) {
		if col >= l.StartCol && col <= l.EndCol {
			return l, true
		}
	}
	return DetectedLink{}, false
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

// ScanLineLinks detects inline URLs and file:line[:col] spans in line, returning
// exact inclusive cell columns using ansi.FirstGraphemeCluster with GraphemeWidth.
func ScanLineLinks(line string) []DetectedLink {
	if line == "" {
		return nil
	}
	var out []DetectedLink
	for _, loc := range urlRe.FindAllStringIndex(line, -1) {
		raw := trimURLTail(line[loc[0]:loc[1]])
		if raw == "" {
			continue
		}
		startCol, endCol := byteRangeToCols(line, loc[0], loc[0]+len(raw))
		out = append(out, DetectedLink{Kind: LinkURL, Target: raw, StartCol: startCol, EndCol: endCol})
	}
	for _, loc := range fileLineRe.FindAllStringIndex(line, -1) {
		startCol, endCol := byteRangeToCols(line, loc[0], loc[1])
		if overlapsAnyLink(out, startCol, endCol) {
			continue
		}
		out = append(out, DetectedLink{
			Kind:     LinkFileLine,
			Target:   line[loc[0]:loc[1]],
			StartCol: startCol,
			EndCol:   endCol,
		})
	}
	return out
}

func trimURLTail(raw string) string {
	for raw != "" {
		last := raw[len(raw)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?':
			raw = raw[:len(raw)-1]
		case ')':
			if strings.Count(raw, ")") > strings.Count(raw, "(") {
				raw = raw[:len(raw)-1]
				continue
			}
			return raw
		default:
			return raw
		}
	}
	return ""
}

func overlapsAnyLink(links []DetectedLink, startCol, endCol int) bool {
	for _, l := range links {
		if startCol <= l.EndCol && endCol >= l.StartCol {
			return true
		}
	}
	return false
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
