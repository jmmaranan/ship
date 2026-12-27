package vt

import (
	"bytes"
	"slices"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type lastPrintState struct {
	valid   bool
	cluster []byte
	col     int
	row     int
	width   int
}

func (p *PaneVT) inStringState() bool {
	switch p.escState {
	case escInApcG, escInApcEsc, escInOsc, escInOscEsc, escInOtherStr, escInOtherStrEsc:
		return true
	default:
		return false
	}
}

func (p *PaneVT) resetChunkStateLocked() {
	p.escState = escGround
	p.utf8Carry = nil
	p.csiCarry = nil
	p.syncClusterCarry = nil
	p.lastPrint = lastPrintState{}
	p.altPhantom = false
}

// prependCarriesLocked prepends any pending Mode 2026 cluster, UTF-8, or REP-CSI
// carries onto raw in exact stream order without stripping anything upfront.
func (p *PaneVT) prependCarriesLocked(raw []byte) []byte {
	if len(p.utf8Carry) == 0 && len(p.syncClusterCarry) == 0 && len(p.csiCarry) == 0 {
		return raw
	}
	total := len(p.syncClusterCarry) + len(p.utf8Carry) + len(p.csiCarry) + len(raw)
	buf := make([]byte, total)
	n := copy(buf, p.syncClusterCarry)
	n += copy(buf[n:], p.utf8Carry)
	n += copy(buf[n:], p.csiCarry)
	copy(buf[n:], raw)
	p.syncClusterCarry = p.syncClusterCarry[:0]
	p.utf8Carry = p.utf8Carry[:0]
	p.csiCarry = p.csiCarry[:0]
	return buf
}

func (p *PaneVT) flushSyncClusterCarryLocked() {
	if len(p.syncClusterCarry) == 0 {
		return
	}
	carry := p.syncClusterCarry
	p.syncClusterCarry = nil
	p.writeChunkedLocked(carry, false)
}

func (p *PaneVT) holdSyncTrailingClusterLocked(data []byte, startEsc escScanState) []byte {
	runStart := trailingGroundPrintStart(data, startEsc)
	if runStart < 0 || runStart >= len(data) {
		return data
	}
	c, _ := lastGraphemeCluster(data[runStart:])
	if len(c) == 0 || len(c) > 64 {
		return data
	}
	p.syncClusterCarry = append(p.syncClusterCarry[:0], c...)
	return data[:len(data)-len(c)]
}

// trailingGroundPrintStart returns the starting index of the maximal trailing run
// of printable bytes (0x20..0x7e or >= 0x80) genuinely emitted in escGround.
func trailingGroundPrintStart(data []byte, startEsc escScanState) int {
	st := startEsc
	runStart := -1
	for i := 0; i < len(data); i++ {
		b := data[i]
		if b == 0x18 || b == 0x1a {
			st = escGround
			runStart = -1
			continue
		}
		if st == escGround && b != 0x1b && b != 0x9b && b != 0x9c && (b >= 0x20 && b != 0x7f) {
			if runStart < 0 {
				runStart = i
			}
			continue
		}
		runStart = -1
		st = stepEscState(st, b)
	}
	if st != escGround {
		return -1
	}
	return runStart
}

func (p *PaneVT) tryRetroactiveGraphemeJoinLocked(data []byte) (rest []byte, joinedAny bool) {
	probeLen := min(len(data), 64)
	probe := make([]byte, len(p.lastPrint.cluster)+probeLen)
	copy(probe, p.lastPrint.cluster)
	copy(probe[len(p.lastPrint.cluster):], data[:probeLen])
	joined, newW := ansi.FirstGraphemeCluster(probe, ansi.GraphemeWidth)
	if len(joined) <= len(p.lastPrint.cluster) {
		p.lastPrint.valid = false
		return data, false
	}
	consumed := len(joined) - len(p.lastPrint.cluster)
	if consumed > len(data) {
		p.lastPrint.valid = false
		return data, false
	}
	p.applyRetroactiveJoinCellLocked(joined, max(newW, 1))
	p.rep.setLastCluster(joined)
	p.lastPrint.cluster = slices.Clone(joined)
	p.lastPrint.width = max(newW, 1)
	rest = data[consumed:]
	if len(rest) > 0 {
		p.lastPrint.valid = false
	}
	return rest, true
}

func (p *PaneVT) applyRetroactiveJoinCellLocked(joined []byte, newW int) {
	cols := p.emu.Width()
	if newW > p.lastPrint.width && p.lastPrint.col+newW >= cols && p.modes.hasBit(modeAutoWrap) {
		// Wide cluster reaches or overflows the right margin: clear and re-write so cvt wraps/sets phantom natively.
		empty := uv.EmptyCell
		p.emu.SetCell(p.lastPrint.col, p.lastPrint.row, &empty)
		_, _ = p.emu.WriteString("\x1b[" + itoa(p.lastPrint.row+1) + ";" + itoa(p.lastPrint.col+1) + "H")
		_, _ = p.emu.Write(joined)
		pos := p.emu.CursorPosition()
		if pos.X >= newW {
			p.lastPrint.col = pos.X - newW
			p.lastPrint.row = pos.Y
		}
		return
	}
	orig := p.emu.CellAt(p.lastPrint.col, p.lastPrint.row)
	var style uv.Style
	var link uv.Link
	if orig != nil {
		style = orig.Style
		link = orig.Link
	}
	cell := uv.Cell{Content: string(joined), Width: newW, Style: style, Link: link}
	p.emu.SetCell(p.lastPrint.col, p.lastPrint.row, &cell)
	if newW > p.lastPrint.width && p.lastPrint.col+newW < cols {
		_, _ = p.emu.WriteString("\x1b[" + itoa(newW-p.lastPrint.width) + "C")
	}
}

func trailingIncompleteUTF8(data []byte) int {
	for back := 1; back < utf8.UTFMax && back <= len(data); back++ {
		idx := len(data) - back
		if utf8.RuneStart(data[idx]) {
			if !utf8.FullRune(data[idx:]) {
				return back
			}
			return 0
		}
	}
	return 0
}

func lastGraphemeCluster(data []byte) (cluster []byte, width int) {
	pos := 0
	for pos < len(data) {
		c, w := ansi.FirstGraphemeCluster(data[pos:], ansi.GraphemeWidth)
		if len(c) == 0 {
			break
		}
		cluster = c
		width = w
		pos += len(c)
	}
	return cluster, max(width, 1)
}

func (p *PaneVT) findTrailingCellColLocked(want string, w int, hitEdge bool) (col, row int) {
	pos := p.emu.CursorPosition()
	cols := p.emu.Width()
	if hitEdge && pos.X == cols-w && pos.X >= 0 && pos.X < cols {
		if cell := p.emu.CellAt(pos.X, pos.Y); cell != nil && cell.Content == want {
			return pos.X, pos.Y
		}
	}
	if pos.X >= w && pos.X-w < cols {
		if cell := p.emu.CellAt(pos.X-w, pos.Y); cell != nil && cell.Content == want {
			return pos.X - w, pos.Y
		}
	}
	return -1, pos.Y
}

func chunkHitRightEdge(preX int, chunk []byte, cols int, st escScanState) bool {
	x := preX
	for i := 0; i < len(chunk); {
		if st != escGround || chunk[i] == 0x1b {
			st = stepEscState(st, chunk[i])
			i++
			continue
		}
		switch chunk[i] {
		case '\t':
			x = min(cols-1, ((x/8)+1)*8)
			i++
		case '\r':
			x = 0
			i++
		default:
			if chunk[i] < 0x20 || chunk[i] == 0x7f {
				i++
				continue
			}
			cw, step := altGroundCellWidth(chunk, i)
			x += cw
			i += step
		}
	}
	return x >= cols
}

func (p *PaneVT) updateLastPrintAfterChunkLocked(chunk []byte, startEsc escScanState, preX int) {
	if len(chunk) == 0 || p.escState != escGround || p.isSyncActiveLocked() {
		p.lastPrint.valid = false
		return
	}
	runStart := trailingGroundPrintStart(chunk, startEsc)
	if runStart < 0 || runStart >= len(chunk) {
		p.lastPrint.valid = false
		return
	}
	c, w := lastGraphemeCluster(chunk[runStart:])
	if len(c) == 0 {
		p.lastPrint.valid = false
		return
	}
	hitEdge := chunkHitRightEdge(preX, chunk, p.emu.Width(), startEsc)
	col, row := p.findTrailingCellColLocked(string(c), w, hitEdge)
	if col < 0 {
		p.lastPrint.valid = false
		return
	}
	p.lastPrint = lastPrintState{
		valid:   true,
		cluster: slices.Clone(c),
		col:     col,
		row:     row,
		width:   w,
	}
}

func trailingIncompleteRepCSI(data []byte) int {
	// Hold trailing incomplete ESC [ <digits> (<= 16 bytes) so repFilter sees full CSI Pn b.
	idx := bytes.LastIndex(data, []byte{0x1b, '['})
	if idx < 0 || len(data)-idx > 16 {
		return 0
	}
	for i := idx + 2; i < len(data); i++ {
		if data[i] < '0' || data[i] > '9' {
			return 0
		}
	}
	return len(data) - idx
}

func (p *PaneVT) stripFinalIncompleteCarryLocked(rawChunk []byte, endSt escScanState) []byte {
	switch endSt {
	case escGround:
		if tail := trailingIncompleteUTF8(rawChunk); tail > 0 {
			p.utf8Carry = append(p.utf8Carry[:0], rawChunk[len(rawChunk)-tail:]...)
			return rawChunk[:len(rawChunk)-tail]
		}
	case escInCsi:
		if tail := trailingIncompleteRepCSI(rawChunk); tail > 0 {
			p.csiCarry = append(p.csiCarry[:0], rawChunk[len(rawChunk)-tail:]...)
			return rawChunk[:len(rawChunk)-tail]
		}
	}
	return rawChunk
}

func (p *PaneVT) processChunkCarriesLocked(rawChunk []byte, startEsc escScanState, isFinal bool) (out []byte, joined bool) {
	holdCarry := isFinal && len(p.paint.carry) == 0
	if holdCarry {
		rawChunk = p.stripFinalIncompleteCarryLocked(rawChunk, endEscState(startEsc, rawChunk))
	}
	if len(rawChunk) == 0 {
		return nil, false
	}
	if p.lastPrint.valid && startEsc == escGround && !p.isSyncActiveLocked() && rawChunk[0] >= 0x80 {
		rawChunk, joined = p.tryRetroactiveGraphemeJoinLocked(rawChunk)
		if len(rawChunk) == 0 {
			return nil, joined
		}
	}
	if holdCarry && p.isSyncActiveLocked() && trailingGroundPrintStart(rawChunk, startEsc) >= 0 {
		rawChunk = p.holdSyncTrailingClusterLocked(rawChunk, startEsc)
	}
	if len(rawChunk) == 0 {
		return nil, joined
	}
	return rawChunk, joined
}

func (p *PaneVT) writeChunkedLocked(data []byte, isLastSeg bool) bool {
	mutated := false
	maxChunk := writeChunkBytes
	if !p.emu.IsAltScreen() && p.sbMax >= 4 {
		maxChunk = min(writeChunkBytes, max(p.sbMax-2, 1))
	}
	for off := 0; off < len(data); {
		wasInStr := p.inStringState()
		startEsc := p.escState
		hasDirect := len(p.gfx.direct) > 0
		splitLF := p.gfx.needsLineFeedSplit(p.emu)
		end, lfAfter := p.safeChunkEndVT(data, off, maxChunk, chunkSplitFlags{
			splitLF:   splitLF,
			hasDirect: hasDirect,
			splitED:   p.sbGuardActiveLocked(),
			tinySB:    p.sbMax < 4,
		})
		rawChunk, joined := p.processChunkCarriesLocked(data[off:end], startEsc, isLastSeg && end == len(data))
		if joined {
			mutated = true
		}
		if len(rawChunk) > 0 {
			preX := p.emu.CursorPosition().X
			p.advanceEscState(rawChunk)
			chunk := p.rep.filter(rawChunk)
			p.writeSingleChunkLocked(chunk, startEsc)
			mutated = true
			if len(p.paint.carry) == 0 {
				p.updateLastPrintAfterChunkLocked(chunk, startEsc, preX)
			} else {
				p.lastPrint.valid = false
			}
			if lfAfter && !wasInStr {
				p.altPhantom = false
				p.gfx.onLineFeed(p.emu)
			}
		}
		off = end
	}
	return mutated
}

func (p *PaneVT) findInProgressEscEnd(data []byte, off, limit int) (int, bool) {
	st := p.escState
	if st == escGround {
		return 0, false
	}
	for i := off; i < limit; i++ {
		b := data[i]
		if b == 0x18 || b == 0x1a {
			return i + 1, true
		}
		st = stepEscState(st, b)
		if st == escGround {
			return i + 1, true
		}
	}
	return limit, true
}

type chunkSplitFlags struct {
	splitLF   bool
	hasDirect bool
	splitED   bool
	tinySB    bool
}

func (p *PaneVT) safeChunkEndVT(data []byte, off, maxLen int, flags chunkSplitFlags) (end int, lfAfter bool) {
	limit := min(off+maxLen, len(data))
	// Always finish any in-progress ESC/CSI/OSC/DCS/APC in its own sub-chunk (E3).
	if p.escState != escGround {
		if e, ok := p.findInProgressEscEnd(data, off, limit); ok {
			return e, false
		}
	}
	if endIdx, ok := p.findApcGEnd(data[off:limit]); ok {
		return off + endIdx, false
	}
	if idx, lf := p.findSplitTrigger(data[off:limit], flags.splitLF || flags.tinySB, flags.hasDirect, flags.splitED); idx > 0 {
		return off + idx + boolToInt(flags.splitLF && lf), flags.splitLF && lf
	}
	if flags.splitLF && off < limit && isLineFeedByte(data[off]) {
		return off + 1, true
	}
	return trimGraphemeSafeEnd(data, off, limit), false
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (p *PaneVT) findApcGEnd(buf []byte) (int, bool) {
	var start int
	switch p.escState {
	case escInApcG, escInApcEsc:
		start = 0
	case escAfterUnderscore:
		if len(buf) == 0 || buf[0] != 'G' {
			return 0, false
		}
		start = 1
	case escAfterEsc:
		if !bytes.HasPrefix(buf, []byte("_G")) {
			return 0, false
		}
		start = 2
	default:
		if !bytes.HasPrefix(buf, []byte("\x1b_G")) {
			return 0, false
		}
		start = 3
	}
	prevEsc := p.escState == escInApcEsc
	for i := start; i < len(buf); i++ {
		b := buf[i]
		if b == 0x9c || b == 0x18 || b == 0x1a || (b == '\\' && prevEsc) {
			return i + 1, true
		}
		prevEsc = b == 0x1b
	}
	return 0, false
}

func (p *PaneVT) findSplitTrigger(buf []byte, splitLF, hasDirect, splitED bool) (idx int, isLF bool) {
	st := p.escState
	if st == escGround && !splitLF && !hasDirect && !splitED && bytes.IndexByte(buf, 0x1b) < 0 {
		return -1, false
	}
	splitCursor := true
	for i := 0; i < len(buf); i++ {
		b := buf[i]
		if b == 0x18 || b == 0x1a {
			st = escGround
			continue
		}
		if st != escGround {
			st = stepEscState(st, b)
			continue
		}
		if splitLF && isLineFeedByte(b) {
			return i, true
		}
		if b != 0x1b {
			continue
		}
		sIdx, nextSt := classifyEscSplit(buf, i, hasDirect, splitCursor, splitED)
		if sIdx > 0 {
			return sIdx, false
		}
		st = nextSt
	}
	return -1, false
}

func isLineFeedByte(b byte) bool {
	return b == '\n' || b == '\v' || b == '\f'
}

func trimGraphemeSafeEnd(data []byte, off, limit int) int {
	if limit >= len(data) {
		return limit
	}
	minBack := max(off, limit-128)
	for end := limit; end > minBack; end-- {
		b := data[end]
		if b >= 0x80 {
			continue
		}
		if b == '\n' && data[end-1] == '\r' {
			continue
		}
		if data[end-1] == 0x1b {
			continue
		}
		return end
	}
	pos := off
	for pos < limit {
		cluster, _ := ansi.FirstGraphemeCluster(data[pos:], ansi.GraphemeWidth)
		if len(cluster) == 0 || pos+len(cluster) > limit {
			break
		}
		pos += len(cluster)
	}
	if pos > off {
		return pos
	}
	return limit
}

func isDecModeToggle(b byte, params []byte, mode string) bool {
	return (b == 'h' || b == 'l') && bytes.Equal(params, []byte(mode))
}

type csiSplitFlags struct {
	margins bool
	cursor  bool
	ed      bool
}

func classifyCsiSplit(buf []byte, i int, splitMargins, splitCursor, splitED bool) int {
	if buf[i] != '[' {
		return -1
	}
	flags := csiSplitFlags{margins: splitMargins, cursor: splitCursor, ed: splitED}
	for j := i + 1; j < len(buf) && j-i <= 24; j++ {
		b := buf[j]
		if b < 0x40 || b > 0x7e {
			continue
		}
		return csiSplitAtFinal(i, j, b, buf[i+1:j], flags)
	}
	return -1
}

func csiSplitAtFinal(i, j int, b byte, params []byte, flags csiSplitFlags) int {
	if isDecModeToggle(b, params, "?2026") {
		if i > 1 {
			return i - 1
		}
		return j + 1
	}
	if flags.margins && b == 'J' && i > 1 {
		return i - 1
	}
	if flags.ed && b == 'J' {
		return j + 1
	}
	if flags.margins && (b == 'r' || b == 's' || isDecModeToggle(b, params, "?69")) {
		return j + 1
	}
	if flags.cursor && isCursorMoveFinal(b) {
		return j + 1
	}
	return -1
}

func isCursorMoveFinal(b byte) bool {
	switch b {
	case 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'f', 'd', '`':
		return true
	default:
		return false
	}
}

func classifyEscSplit(buf []byte, i int, splitMargins, splitCursor, splitED bool) (splitIdx int, nextSt escScanState) {
	if i+1 >= len(buf) {
		return -1, escAfterEsc
	}
	next := buf[i+1]
	if next == 'c' {
		if i == 0 {
			return 2, escGround
		}
		return i, escGround
	}
	isAPC := next == '_' && i+2 < len(buf) && buf[i+2] == 'G'
	if isAPC || isAltScreenToggle(buf[i:]) {
		return i, escGround
	}
	if next == '[' {
		if end := classifyCsiSplit(buf, i+1, splitMargins, splitCursor, splitED); end > 0 && end < len(buf) {
			return end, escGround
		}
		return -1, escInCsi
	}
	return -1, stepAfterEsc(next)
}

func isAltScreenToggle(s []byte) bool {
	return bytes.HasPrefix(s, []byte("\x1b[?1049")) ||
		bytes.HasPrefix(s, []byte("\x1b[?1047")) ||
		bytes.HasPrefix(s, []byte("\x1b[?47"))
}

func (p *PaneVT) writeAltScreenChunkLocked(chunk []byte, startEsc escScanState) {
	wraps := 0
	if len(p.gfx.direct) > 0 && p.modes.hasBit(modeAutoWrap) {
		wraps = p.countAltAutowrapScrollsLocked(chunk, startEsc)
	} else if !p.modes.hasBit(modeAutoWrap) {
		p.altPhantom = false
	}
	p.gfx.hookScrolledUp = 0
	_, _ = p.emu.Write(chunk)
	p.gfx.flushPendingCursor(p.emu)
	if wraps > 0 {
		top, bot, left, right := p.gfx.margins[1].bounds(p.emu.Width(), p.emu.Height())
		p.gfx.scrollDirectInRegion(1, top, bot, left, right, -wraps)
	}
}

type altWrapBounds struct {
	bot   int
	left  int
	right int
}

func advanceAltWrapCursor(x, y, cw int, bounds altWrapBounds, phantom bool) (nx, ny int, wrapped, nPhantom bool) {
	if phantom || x+cw > bounds.right {
		if y == bounds.bot-1 {
			return bounds.left + cw, y, true, false
		}
		if y < bounds.bot-1 {
			return bounds.left + cw, y + 1, false, false
		}
		return bounds.left + cw, y, false, false
	}
	nx = x + cw
	if nx == bounds.right {
		return bounds.right - 1, y, false, true
	}
	return nx, y, false, false
}

func stepAltNonGround(st escScanState, b byte, phantom bool) (escScanState, bool) {
	if st == escInCsi && b >= 0x40 && b <= 0x7e && isCursorMoveFinal(b) {
		phantom = false
	}
	return stepEscState(st, b), phantom
}

func isIgnoredAltControl(b byte) bool {
	return b < 0x20 || b == 0x7f || b == 0x9b || b == 0x9c
}

// countAltAutowrapScrollsLocked walks chunk using the full escape state machine
// so APC/OSC/DCS/CSI bodies are never miscounted as printed columns (D4).
func (p *PaneVT) countAltAutowrapScrollsLocked(chunk []byte, startEsc escScanState) int {
	_, bot, left, right := p.gfx.margins[1].bounds(p.emu.Width(), p.emu.Height())
	if len(chunk) == 0 || right <= left || bot <= 0 {
		return 0
	}
	pos := p.emu.CursorPosition()
	x, y, wraps := pos.X, pos.Y, 0
	phantom := p.altPhantom && pos.X == right-1
	st := startEsc
	for i := 0; i < len(chunk); {
		b := chunk[i]
		if b == 0x18 || b == 0x1a {
			st = escGround
			i++
			continue
		}
		if st != escGround {
			st, phantom = stepAltNonGround(st, b, phantom)
			i++
			continue
		}
		if b == 0x1b {
			st = escAfterEsc
			i++
			continue
		}
		if b == '\r' {
			x, phantom = left, false
			i++
			continue
		}
		if isIgnoredAltControl(b) {
			i++
			continue
		}
		cw, step := altGroundCellWidth(chunk, i)
		i += step
		var wrapped bool
		x, y, wrapped, phantom = advanceAltWrapCursor(x, y, cw, altWrapBounds{bot: bot, left: left, right: right}, phantom)
		if wrapped {
			wraps++
		}
	}
	p.altPhantom = phantom
	return wraps
}

func altGroundCellWidth(chunk []byte, i int) (cw, step int) {
	if chunk[i] < 0x80 {
		return 1, 1
	}
	cluster, width := ansi.FirstGraphemeCluster(chunk[i:], ansi.GraphemeWidth)
	if len(cluster) == 0 {
		return 1, 1
	}
	return max(width, 1), len(cluster)
}
