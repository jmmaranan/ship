package vt

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
)

const postResizeFullRedrawBurst = 350 * time.Millisecond

func (p *PaneVT) shiftPreservedSBOnEvictLocked(evicted int) {
	if evicted <= 0 || !p.freeze.csi3JActive {
		return
	}
	p.freeze.preservedSBCount = max(0, p.freeze.preservedSBCount-evicted)
	p.freeze.preED2SBLen = max(0, p.freeze.preED2SBLen-evicted)
}

func (p *PaneVT) handleEDLocked(mode int) bool {
	switch mode {
	case 0:
		p.gfx.eraseDirectInDisplay(p.emu, 0)
		p.onPostResizeED0Locked()
		return false
	case 1:
		p.gfx.eraseDirectInDisplay(p.emu, 1)
		return false
	case 2:
		p.gfx.eraseDirectInDisplay(p.emu, 2)
		p.onPostResizeED2Locked()
		return false
	case 3:
		return p.handleCSI3JLocked()
	default:
		return false
	}
}

func (p *PaneVT) onPostResizeED2Locked() {
	p.freeze.ed2Pushed = true
	if p.emu.IsAltScreen() || p.freeze.inPaintState || p.freeze.sawPaintWrite || !p.sbGuardActiveLocked() {
		return
	}
	sbLen := p.emu.ScrollbackLen()
	if (p.freeze.csi3JActive || p.freeze.sawED3) && p.freeze.preClearScreen == 0 && sbLen == p.freeze.preservedSBCount {
		// Reversed CSI 3 J followed immediately by CSI 2 J: absorb the visible rows ED 2 pushes.
		p.freeze.absorbNextED2 = true
		p.freeze.ed2BeforeLen = sbLen
		return
	}
	if !p.freeze.csi3JActive {
		p.freeze.preED2SBLen = sbLen
		p.freeze.hasPreED2 = true
	}
}

func (p *PaneVT) finishAbsorbED2Locked(afterLen int) {
	p.freeze.absorbNextED2 = false
	pushedED2 := max(0, afterLen-p.freeze.ed2BeforeLen)
	p.freeze.preservedSBCount += pushedED2
	p.freeze.preClearScreen += pushedED2
	p.freeze.preClearSB = p.freeze.ed2BeforeLen
	p.freeze.hasPreED2 = pushedED2 > 0
	p.freeze.preED2SBLen = p.freeze.ed2BeforeLen
	p.freeze.unClearedScreen = 0
	p.freeze.origTotal = p.freeze.preservedSBCount
	p.freeze.checkedSig0 = ""
	p.freeze.lastCheckHasScr = false
}

func (p *PaneVT) onPostResizeED0Locked() {
	if p.emu.IsAltScreen() || p.freeze.inPaintState || p.freeze.sawPaintWrite || !p.sbGuardActiveLocked() {
		return
	}
	pos := p.emu.CursorPosition()
	if !p.cellsAboveAndLeftEmptyLocked(pos.X, pos.Y) {
		return
	}
	// If already guarded with pushed rows or a prior screen clear, trim duplicates past preservedSBCount.
	if p.freeze.csi3JActive && (p.freeze.preClearScreen > 0 || p.emu.ScrollbackLen() > p.freeze.preservedSBCount) {
		if p.emu.ScrollbackLen() > p.freeze.preservedSBCount {
			p.trimScrollbackSuffixLocked(p.freeze.preservedSBCount)
		}
		p.freeze.clearAt = p.nowTime()
		p.freeze.checkedSig0 = ""
		p.freeze.lastCheckHasScr = false
		return
	}
	h := p.emu.Height()
	w := p.emu.Width()
	lastNonEmpty := -1
	for y := h - 1; y >= pos.Y; y-- {
		if p.rowHasTextLocked(w, y) {
			lastNonEmpty = y
			break
		}
	}
	if lastNonEmpty < pos.Y {
		return
	}
	preSB := p.emu.ScrollbackLen()
	p.appendLiveRangeToSBLocked(pos.Y, lastNonEmpty, w)
	p.freeze.csi3JActive = true
	p.freeze.hasPreED2 = true
	p.freeze.preED2SBLen = preSB
	p.freeze.preservedSBCount = p.emu.ScrollbackLen()
	p.freeze.preClearSB = preSB
	p.freeze.preClearScreen = p.freeze.preservedSBCount - preSB
	p.freeze.unClearedScreen = 0
	p.freeze.origTotal = p.freeze.preservedSBCount
	p.freeze.clearAt = p.nowTime()
	p.freeze.tailMatched = false
	p.freeze.checkedSig0 = ""
	p.freeze.lastCheckHasScr = false
	p.contentGen.Add(1)
}

func (p *PaneVT) cellsAboveAndLeftEmptyLocked(curX, curY int) bool {
	w := p.emu.Width()
	for y := 0; y < curY; y++ {
		if p.rowHasTextLocked(w, y) {
			return false
		}
	}
	for x := 0; x < curX && x < w; x++ {
		if c := p.emu.CellAt(x, curY); c != nil && strings.TrimSpace(c.Content) != "" {
			return false
		}
	}
	return true
}

func (p *PaneVT) appendLiveRangeToSBLocked(startY, endY, w int) {
	rows := make([]uv.Line, 0, endY-startY+1)
	wrapped := make([]bool, 0, endY-startY+1)
	anyWrapped := false
	for y := startY; y <= endY; y++ {
		line := make(uv.Line, w)
		for x := 0; x < w; x++ {
			if c := p.emu.CellAt(x, y); c != nil {
				line[x] = *c
			} else {
				line[x] = uv.EmptyCell
			}
		}
		isWrap := false
		if y < endY {
			txt := p.emu.Text(uv.Pos(0, y), uv.Pos(max(w-1, 0), y+1))
			isWrap = !strings.Contains(txt, "\n") && p.rowHasTextLocked(w, y)
		}
		if isWrap {
			anyWrapped = true
		}
		rows = append(rows, line)
		wrapped = append(wrapped, isWrap)
	}
	p.sbTrimmedInChunk = true
	if !anyWrapped {
		sb := p.emu.Scrollback()
		for _, l := range rows {
			sb.Push(l)
		}
		return
	}
	tmp := cvt.NewEmulator(max(w, 1), 2)
	tmp.SetScrollbackSize(p.sbMax)
	defer func() { _ = tmp.Close() }()
	sbLines := p.emu.Scrollback().Lines()
	sbLen := len(sbLines)
	for i := 0; i < sbLen; i++ {
		keepWrap := i < sbLen-1 || len(rows) > 0
		isW := keepWrap && p.isSBRowWrappedLocked(sbLines, sbLen, w, i)
		pushSBRowToTemp(tmp, sbLines[i], max(w, 1), isW)
	}
	for i, l := range rows {
		pushSBRowToTemp(tmp, l, max(w, 1), wrapped[i])
	}
	*p.emu.Scrollback() = *tmp.Scrollback()
}

func (p *PaneVT) sbGuardActiveLocked() bool {
	return !p.freeze.sbGuardUntil.IsZero() && !p.nowTime().After(p.freeze.sbGuardUntil)
}

func (p *PaneVT) handleCSI3JLocked() bool {
	if p.emu.IsAltScreen() || p.freeze.inPaintState || p.freeze.sawPaintWrite || p.freeze.sbGuardUntil.IsZero() {
		return false
	}
	if p.nowTime().After(p.freeze.sbGuardUntil) {
		p.freeze.sbGuardUntil = time.Time{}
		p.clearPreservedSBLocked()
		return false
	}
	sbLen := p.emu.ScrollbackLen()
	if !p.freeze.csi3JActive {
		p.activateSBGuardLocked(sbLen)
		return true
	}
	// Second CSI 3 J inside window: trim post-collapse duplicates while preserving [0..preservedSBCount).
	if sbLen > p.freeze.preservedSBCount {
		p.trimScrollbackSuffixLocked(p.freeze.preservedSBCount)
	}
	return true
}

func (p *PaneVT) activateSBGuardLocked(sbLen int) {
	p.freeze.csi3JActive = true
	p.freeze.sawED3 = true
	p.freeze.preservedSBCount = sbLen
	p.freeze.clearAt = p.nowTime()
	p.freeze.tailMatched = false
	p.freeze.checkedSig0 = ""
	p.freeze.lastCheckHasScr = false
	p.freeze.lastCheckSBPushed = 0
	p.freeze.unprovenPushed = 0
	if p.freeze.hasPreED2 && p.freeze.preED2SBLen <= sbLen {
		p.freeze.preClearSB = p.freeze.preED2SBLen
		p.freeze.preClearScreen = sbLen - p.freeze.preED2SBLen
		p.freeze.unClearedScreen = 0
	} else {
		p.freeze.preClearSB = sbLen
		p.freeze.preClearScreen = 0
		p.freeze.unClearedScreen = len(p.liveNonEmptyRowsLocked())
	}
	p.freeze.origTotal = p.freeze.preClearSB + p.freeze.preClearScreen + p.freeze.unClearedScreen
	p.freeze.ed2Pushed = false
}

func (p *PaneVT) tryPreED2TailDedupLocked(keepStart, sbLen int, live []string) bool {
	if p.freeze.tailMatched || !p.freeze.hasPreED2 || sbLen != keepStart || p.freeze.preED2SBLen >= keepStart || len(live) == 0 {
		return false
	}
	k, ok := p.findPreED2DuplicateTailLocked(p.freeze.preED2SBLen, keepStart, live)
	if !ok {
		return false
	}
	p.freeze.tailMatched = true
	p.trimScrollbackSuffixLocked(k)
	p.clearPreservedSBLocked()
	return true
}

func (p *PaneVT) reconcilePreservedScrollbackLocked() {
	if !p.freeze.csi3JActive {
		return
	}
	if p.freeze.sbGuardUntil.IsZero() || p.nowTime().After(p.freeze.sbGuardUntil) {
		p.freeze.sbGuardUntil = time.Time{}
		p.clearPreservedSBLocked()
		return
	}
	sbLen := p.emu.ScrollbackLen()
	keepStart := p.freeze.preservedSBCount
	live := p.liveNonEmptyRowsLocked()
	newSBPushed := max(0, sbLen-keepStart)
	newTotal := newSBPushed + len(live)

	if p.freeze.lastCheckHasScr && newSBPushed == p.freeze.lastCheckSBPushed && p.nowTime().Sub(p.freeze.clearAt) > postResizeFullRedrawBurst {
		p.clearPreservedSBLocked()
		return
	}
	p.freeze.lastCheckHasScr = len(live) > 0
	p.freeze.lastCheckSBPushed = newSBPushed

	if (newSBPushed > 0 && p.trySubHistoryAnchorDedupLocked(keepStart, sbLen, live, newSBPushed)) ||
		p.tryBurstFullRedrawFallbackLocked(keepStart, sbLen, live, newSBPushed, newTotal) ||
		p.tryPreED2TailDedupLocked(keepStart, sbLen, live) {
		p.contentGen.Add(1)
	}
}

func (p *PaneVT) trySubHistoryAnchorDedupLocked(keepStart, sbLen int, live []string, newSBPushed int) bool {
	sb := p.emu.Scrollback()
	if p.tryAnchorFromLocked(sb, keepStart, keepStart, sbLen, live, newSBPushed) {
		return true
	}
	if p.freeze.unClearedScreen > 0 && sbLen > keepStart+p.freeze.unClearedScreen {
		return p.tryAnchorFromLocked(sb, keepStart, keepStart+p.freeze.unClearedScreen, sbLen, live, newSBPushed)
	}
	return false
}

func (p *PaneVT) tryAnchorFromLocked(sb *cvt.Scrollback, keepStart, scanStart, sbLen int, live []string, newSBPushed int) bool {
	sigs, newAnchorSBIdx := collectSignificantNewLines(sb, scanStart, sbLen, live)
	if len(sigs) == 0 || newAnchorSBIdx < keepStart {
		return false
	}
	// Avoid re-scanning 10k scrollback rows on repeated 1-byte writes when sig0 is unchanged.
	if p.freeze.checkedSig0 == sigs[0] {
		return false
	}
	// Unconfirmed match: rescan only once more rows have been pushed.
	if p.freeze.unprovenPushed == newSBPushed && newSBPushed > 0 {
		return false
	}
	r, keepFrom, found := p.findProvenRedrawLocked(sb, keepStart, newAnchorSBIdx, sbLen, sigs, live)
	if !found {
		p.freeze.checkedSig0 = sigs[0]
		return false
	}
	if r < 0 {
		p.freeze.unprovenPushed = newSBPushed
		return false
	}
	p.sbTrimmedInChunk = true
	p.rebuildScrollbackRangesLocked([2]int{0, r}, [2]int{keepFrom, keepStart}, [2]int{newAnchorSBIdx, sbLen})
	p.clearPreservedSBLocked()
	return true
}

func alnumRunes(s string) []rune {
	var out []rune
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, r)
		}
	}
	return out
}

func collectFreshAlnum(sb *cvt.Scrollback, newStart, sbLen int, live []string) []rune {
	var fresh []rune
	for i := newStart; i < sbLen; i++ {
		fresh = append(fresh, alnumRunes(linePlainText(sb.Line(i)))...)
	}
	for _, l := range live {
		fresh = append(fresh, alnumRunes(l)...)
	}
	return fresh
}

func collectOldAlnum(sb *cvt.Scrollback, keepStart int) (rows [][]rune, total int) {
	rows = make([][]rune, keepStart)
	for i := range rows {
		rows[i] = alnumRunes(linePlainText(sb.Line(i)))
		total += len(rows[i])
	}
	return rows, total
}

func matchProvenRun(old [][]rune, c, keepStart, rest int, fresh []rune) (keepFrom int, ok bool) {
	n, end := 0, c
	for end < keepStart && n+len(old[end]) <= len(fresh) && slices.Equal(old[end], fresh[n:n+len(old[end])]) {
		n += len(old[end])
		end++
	}
	return end, n > 0 && n*10 >= rest*9
}

// findProvenRedrawLocked returns the preserved rows [r, keepFrom) whose text is re-emitted,
// in order, at the start of the redraw. found reports whether any anchor candidate exists;
// r is -1 while no candidate has at least 90% of its remaining text confirmed.
func (p *PaneVT) findProvenRedrawLocked(sb *cvt.Scrollback, keepStart, newStart, sbLen int, sigs, live []string) (r, keepFrom int, found bool) {
	fresh := collectFreshAlnum(sb, newStart, sbLen, live)
	old, total := collectOldAlnum(sb, keepStart)
	for c := 0; c < keepStart; c++ {
		rest := total
		total -= len(old[c])
		if !linesMatchAnchor(strings.TrimSpace(linePlainText(sb.Line(c))), sigs[0], p.freeze.minGuardCols) {
			continue
		}
		found = true
		if rest*9 > len(fresh)*10 {
			continue
		}
		if end, ok := matchProvenRun(old, c, keepStart, rest, fresh); ok {
			return c, end, true
		}
	}
	return -1, 0, found
}

func collectSignificantNewLines(sb *cvt.Scrollback, scanStart, sbLen int, live []string) (sigs []string, anchorSBIdx int) {
	anchorSBIdx = -1
	seen := 0
	for i := scanStart; i < sbLen && seen < 16 && len(sigs) < 3; i++ {
		seen++
		s := strings.TrimSpace(linePlainText(sb.Line(i)))
		if !isSignificantAnchorLine(s) {
			continue
		}
		if len(sigs) == 0 {
			anchorSBIdx = i
		}
		sigs = append(sigs, s)
	}
	for i := 0; i < len(live) && seen < 16 && len(sigs) < 3; i++ {
		seen++
		if !isSignificantAnchorLine(live[i]) {
			continue
		}
		if len(sigs) == 0 {
			return nil, -1
		}
		sigs = append(sigs, live[i])
	}
	return sigs, anchorSBIdx
}

func extractDistinctiveTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() >= 5 {
			tokens = append(tokens, cur.String())
		}
		cur.Reset()
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func (p *PaneVT) hasBurstHeadTokenOverlapLocked(keepStart, sbLen int, live []string) bool {
	sb := p.emu.Scrollback()
	var headTokens []string
	headEnd := min(6, keepStart)
	for i := 0; i < headEnd; i++ {
		s := strings.TrimSpace(linePlainText(sb.Line(i)))
		if isSignificantAnchorLine(s) {
			headTokens = extractDistinctiveTokens(s)
			headEnd = i + 1
			break
		}
	}
	if len(headTokens) == 0 {
		return false
	}
	var newLines []string
	for i := keepStart; i < sbLen && len(newLines) < 8; i++ {
		if s := strings.TrimSpace(linePlainText(sb.Line(i))); s != "" {
			newLines = append(newLines, s)
		}
	}
	for i := 0; i < len(live) && len(newLines) < 8; i++ {
		newLines = append(newLines, live[i])
	}
	for _, ln := range newLines {
		for _, tok := range headTokens {
			if strings.Contains(ln, tok) && !laterRowBetterTokenMatch(sb, headEnd, keepStart, tok, ln) {
				return true
			}
		}
	}
	return false
}

func laterRowBetterTokenMatch(sb *cvt.Scrollback, start, end int, tok, newLine string) bool {
	for r := start; r < end; r++ {
		s := strings.TrimSpace(linePlainText(sb.Line(r)))
		if s == newLine {
			return true
		}
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

func (p *PaneVT) tryBurstFullRedrawFallbackLocked(keepStart, sbLen int, live []string, newSBPushed, newTotal int) bool {
	if p.freeze.tailMatched || p.nowTime().Sub(p.freeze.clearAt) > postResizeFullRedrawBurst {
		return false
	}
	f := &p.freeze
	if f.origTotal <= 0 || keepStart <= 0 {
		return false
	}
	var matched bool
	switch {
	case f.unClearedScreen > 0:
		matched = newSBPushed >= f.preClearSB+f.unClearedScreen
	case f.preClearSB > 0:
		matched = newSBPushed >= max(1, (f.preClearSB*6)/10) && newTotal >= (f.origTotal*6)/10
	case f.origTotal <= 4:
		matched = newTotal >= f.origTotal
	default:
		matched = newTotal >= (f.origTotal*7)/10
	}
	if !matched || !p.hasBurstHeadTokenOverlapLocked(keepStart, sbLen, live) {
		return false
	}
	p.trimScrollbackPrefixLocked(keepStart)
	p.clearPreservedSBLocked()
	return true
}

func isSignificantAnchorLine(s string) bool {
	alnum := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			alnum++
			if alnum >= 4 {
				return true
			}
		}
	}
	return false
}

// linesMatchAnchor enforces exact matching when neither line reached the wrap edge
// max(24, minCols-4) so timestamped log lines sharing a prefix never false-match (D3),
// while allowing word-wrapped vs char-wrapped lines near minCols to match.
func linesMatchAnchor(a, b string, minCols int) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	wrapEdge := max(24, minCols-4)
	la, lb := utf8.RuneCountInString(a), utf8.RuneCountInString(b)
	if la < wrapEdge && lb < wrapEdge {
		return false
	}
	prefix := min(min(la, lb), wrapEdge)
	if prefix < max(24, minCols/2) {
		return false
	}
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < prefix; i++ {
		if ra[i] != rb[i] {
			return false
		}
	}
	return true
}

// findPreED2DuplicateTailLocked matches the longest suffix of the preserved ED2 tail
// against the prefix of live, falling back to a 2-row bottom-up match to strip stale
// resized box-drawing prompt borders.
func (p *PaneVT) findPreED2DuplicateTailLocked(start, end int, live []string) (int, bool) {
	if len(live) == 0 {
		return 0, false
	}
	sb := p.emu.Scrollback()
	maxK := min(end-start, len(live))
	for k := maxK; k >= 1; k-- {
		if k == 1 && len(live) > 1 && !isSignificantAnchorLine(live[0]) {
			continue
		}
		if p.sbTailMatchesLive(sb, end-k, end, live) {
			return end - k, true
		}
	}
	if end-start >= 2 && len(live) >= 2 && (isSignificantAnchorLine(live[0]) || isSignificantAnchorLine(live[1])) {
		for r := end - 2; r >= start; r-- {
			a := strings.TrimSpace(linePlainText(sb.Line(r)))
			b := strings.TrimSpace(linePlainText(sb.Line(r + 1)))
			if a == live[0] && b == live[1] {
				return r, true
			}
		}
	}
	return 0, false
}

func (p *PaneVT) sbTailMatchesLive(sb *cvt.Scrollback, k, end int, live []string) bool {
	if end-k > len(live) {
		return false
	}
	for i := 0; i < end-k; i++ {
		if strings.TrimSpace(linePlainText(sb.Line(k+i))) != live[i] {
			return false
		}
	}
	return true
}

func (p *PaneVT) liveNonEmptyRowsLocked() []string {
	w, h := p.emu.Width(), p.emu.Height()
	var rows []string
	var b strings.Builder
	for y := 0; y < h; y++ {
		b.Reset()
		for x := 0; x < w; x++ {
			c := p.emu.CellAt(x, y)
			if c == nil || c.Width == 0 {
				continue
			}
			if c.Content == "" {
				b.WriteByte(' ')
				continue
			}
			b.WriteString(c.Content)
		}
		if s := strings.TrimSpace(b.String()); s != "" {
			rows = append(rows, s)
		}
	}
	return rows
}

func (p *PaneVT) trimScrollbackPrefixLocked(dropCount int) {
	p.sbTrimmedInChunk = true
	sbLen := p.emu.ScrollbackLen()
	keep := sbLen - dropCount
	if keep <= 0 {
		p.emu.ClearScrollback()
		p.emu.SetScrollOffset(0)
		return
	}
	prevOffset := p.emu.ScrollOffset()
	p.emu.SetScrollbackSize(keep)
	p.emu.SetScrollbackSize(p.sbMax)
	if prevOffset > 0 {
		p.emu.SetScrollOffset(min(prevOffset, p.emu.ScrollbackLen()))
	}
}

func (p *PaneVT) trimScrollbackSuffixLocked(keepEnd int) {
	p.sbTrimmedInChunk = true
	sbLen := p.emu.ScrollbackLen()
	if keepEnd <= 0 {
		p.emu.ClearScrollback()
		p.emu.SetScrollOffset(0)
		return
	}
	if keepEnd >= sbLen {
		return
	}
	p.rebuildScrollbackRangesLocked([2]int{0, keepEnd})
}

func (p *PaneVT) rebuildScrollbackRangesLocked(ranges ...[2]int) {
	w := max(p.emu.Width(), 1)
	sb := p.emu.Scrollback()
	lines := sb.Lines()
	sbLen := len(lines)
	prevOffset := p.emu.ScrollOffset()

	tmp := cvt.NewEmulator(w, 2)
	tmp.SetScrollbackSize(p.sbMax)
	defer func() { _ = tmp.Close() }()

	for _, rg := range ranges {
		start, end := max(0, rg[0]), min(sbLen, rg[1])
		for i := start; i < end; i++ {
			keepWrap := i < end-1 || (end == sbLen && i == sbLen-1 && p.emu.Height() > 0)
			isWrapped := keepWrap && p.isSBRowWrappedLocked(lines, sbLen, w, i)
			pushSBRowToTemp(tmp, lines[i], w, isWrapped)
		}
	}
	tmp.SetScrollOffset(min(prevOffset, tmp.ScrollbackLen()))
	*p.emu.Scrollback() = *tmp.Scrollback()
}

func (p *PaneVT) isSBRowWrappedLocked(lines []uv.Line, sbLen, w, i int) bool {
	if len(lines[i]) == 0 {
		return false
	}
	txt := p.emu.Text(uv.Pos(0, i-sbLen), uv.Pos(max(w-1, 0), i+1-sbLen))
	return !strings.Contains(txt, "\n")
}

func pushSBRowToTemp(tmp *cvt.Emulator, line uv.Line, w int, isWrapped bool) {
	if !isWrapped {
		tmp.Scrollback().Push(line)
		return
	}
	if len(line) < w {
		_, _ = tmp.WriteString(strings.Repeat("x", max(w-1, 0)) + "界")
	} else {
		_, _ = tmp.WriteString(strings.Repeat("x", w+1))
	}
	for x := 0; x < w; {
		if x >= len(line) {
			empty := uv.EmptyCell
			tmp.SetCell(x, 0, &empty)
			x++
			continue
		}
		c := line[x]
		if c.Width == 0 {
			x++
			continue
		}
		tmp.SetCell(x, 0, &c)
		x += max(c.Width, 1)
	}
	_, _ = tmp.WriteString("\x1b[2;1H\n\x1b[1;1H\x1b[0J")
}

func (p *PaneVT) clearPreservedSBLocked() {
	p.freeze.csi3JActive = false
	p.freeze.preservedSBCount = 0
	p.freeze.ed2Pushed = false
	p.freeze.hasPreED2 = false
	p.freeze.preED2SBLen = 0
	p.freeze.absorbNextED2 = false
	p.freeze.ed2BeforeLen = 0
	p.freeze.sawED3 = false
	p.freeze.minGuardCols = 0
	p.freeze.clearAt = time.Time{}
	p.freeze.preClearSB = 0
	p.freeze.preClearScreen = 0
	p.freeze.unClearedScreen = 0
	p.freeze.origTotal = 0
	p.freeze.tailMatched = false
	p.freeze.checkedSig0 = ""
	p.freeze.lastCheckHasScr = false
	p.freeze.lastCheckSBPushed = 0
	p.freeze.unprovenPushed = 0
}

func linePlainText(line uv.Line) string {
	var b strings.Builder
	for i := range line {
		if line[i].Width == 0 {
			continue
		}
		if line[i].Content == "" {
			b.WriteByte(' ')
		} else {
			b.WriteString(line[i].Content)
		}
	}
	return b.String()
}
