// Package vt implements a multiplexer virtual terminal engine built on
// charm.land/cvt, github.com/charmbracelet/ultraviolet, and
// github.com/charmbracelet/x/ansi.
package vt

import (
	"bytes"
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

const (
	repGround = iota
	repEsc
	repCsi
	repStr
	repStrEsc
)

const (
	maxRepCount = 65535
	maxSeqBuf   = 64
	// maxClusterBytes bounds a grapheme cluster tracked for REP expansion or
	// retroactive joins; longer clusters are never repeated or extended.
	maxClusterBytes = 64
	// Persistent token-bucket rates and burst floors for REP expansion.
	// Splitting input into smaller writes earns no extra budget beyond the burst.
	repBytesPerInputByte = 384
	repCellsPerInputByte = 128
	minRepByteBurst      = writeChunkBytes * repBytesPerInputByte // 1,572,864 bytes (1.5 MiB)
	minRepCellBurst      = writeChunkBytes * repCellsPerInputByte // 524,288 cells
)

// repFilter is a streaming state machine that expands CSI Pn b (REP) when the
// preceding printed graphic character is a single multi-byte UTF-8 rune or
// multi-rune grapheme cluster (working around cvt v1.1.0 updating lastChar only
// for single-byte ASCII). Plain ASCII / non-REP chunks take a zero-alloc fast path.
type repFilter struct {
	state       int
	lastCluster []byte
	hasUTF8     bool
	suppress    bool
	csiBuf      []byte
	seqBuf      []byte // holds in-flight ESC/CSI prefix across chunk boundaries
	maxRepeat   int
	budget      int // persistent UTF-8 REP expansion byte tokens
	cellBudget  int // persistent ASCII/passthrough REP cell tokens
	utf8Buf     [utf8.UTFMax]byte
	utf8Len     int
	clusterBuf  []byte
}

func newRepFilter(maxRepeat int) repFilter {
	if maxRepeat <= 0 {
		maxRepeat = 80 * 24
	}
	f := repFilter{maxRepeat: min(maxRepeat, maxRepCount)}
	f.budget = f.byteBudgetCap()
	f.cellBudget = f.cellBudgetCap()
	return f
}

func (f *repFilter) setMaxRepeat(n int) {
	if n <= 0 {
		n = 80 * 24
	}
	f.maxRepeat = min(n, maxRepCount)
	f.budget = min(f.budget, f.byteBudgetCap())
	f.cellBudget = min(f.cellBudget, f.cellBudgetCap())
}

func (f *repFilter) byteBudgetCap() int {
	return max(f.maxRepeat*maxClusterBytes, minRepByteBurst)
}

func (f *repFilter) cellBudgetCap() int {
	return max(f.maxRepeat, minRepCellBurst)
}

// creditInput credits both persistent REP budgets in proportion to the emitted
// raw chunk bytes inside writeChunkedLocked (after carries are stripped, so
// carried bytes are credited exactly once on the write where they enter filter).
// Large writes earn full credit chunk-by-chunk while never exceeding burst caps.
func (f *repFilter) creditInput(n int) {
	f.budget = creditBudget(f.budget, n, repBytesPerInputByte, f.byteBudgetCap())
	f.cellBudget = creditBudget(f.cellBudget, n, repCellsPerInputByte, f.cellBudgetCap())
}

// creditBudget returns min(capVal, cur+n*perByte) without overflowing.
func creditBudget(cur, n, perByte, capVal int) int {
	if cur >= capVal {
		return capVal
	}
	if n <= 0 || perByte <= 0 {
		return cur
	}
	if n > (capVal-cur)/perByte {
		return capVal
	}
	return cur + n*perByte
}

func (f *repFilter) setLastCluster(cluster []byte) {
	f.recordCluster(cluster)
}

// filter processes data in streaming mode. When no rewrite is needed, it returns
// data itself with zero heap allocations.
func (f *repFilter) filter(data []byte) []byte {
	if len(data) == 0 {
		return data
	}
	// Fast path: ground state, no pending UTF-8/cluster bytes, no ESC/8-bit CSI/CAN/SUB.
	if f.state == repGround && f.utf8Len == 0 && len(f.clusterBuf) == 0 &&
		!bytes.ContainsAny(data, "\x1b\x9b\x18\x1a") {
		f.scanGroundOnly(data)
		return data
	}
	var out []byte
	copiedUpTo := 0
	for i := 0; i < len(data); i++ {
		b := data[i]
		if b == 0x18 || b == 0x1a { // CAN / SUB abort any ESC/CSI/string sequence.
			f.abortSequence()
			continue
		}
		rewrite, startIdx, replace := f.step(i, b)
		if !rewrite {
			continue
		}
		replace = cancelSplitDrop(startIdx, replace)
		if out == nil {
			out = make([]byte, 0, len(data))
		}
		if startIdx >= copiedUpTo {
			out = append(out, data[copiedUpTo:startIdx]...)
		} else {
			// Sequence started in a previous chunk; remove its prefix already emitted.
			trim := copiedUpTo - startIdx
			if trim <= len(out) {
				out = out[:len(out)-trim]
			}
		}
		out = append(out, replace...)
		copiedUpTo = i + 1
	}
	if out == nil {
		return data
	}
	out = append(out, data[copiedUpTo:]...)
	return out
}

// cancelSplitDrop replaces an empty drop with CAN when the sequence started in
// a prior chunk whose prefix was already emitted, preventing swallowed bytes.
func cancelSplitDrop(startIdx int, replace []byte) []byte {
	if startIdx < 0 && len(replace) == 0 {
		return []byte{0x18}
	}
	return replace
}

func (f *repFilter) abortSequence() {
	f.state = repGround
	f.csiBuf = f.csiBuf[:0]
	f.seqBuf = f.seqBuf[:0]
}

func (f *repFilter) scanASCIIByte(data []byte, i int) int {
	b := data[i]
	if b < 0x20 || b > 0x7e {
		return 1
	}
	if i+1 < len(data) && data[i+1] >= 0x80 {
		if cluster, _ := ansi.FirstGraphemeCluster(data[i:], ansi.GraphemeWidth); len(cluster) > 1 && utf8.FullRune(cluster) {
			f.recordCluster(cluster)
			return len(cluster)
		}
	}
	f.lastCluster = append(f.lastCluster[:0], b)
	f.hasUTF8 = false
	f.suppress = false
	return 1
}

func (f *repFilter) scanGroundOnly(data []byte) {
	for i := 0; i < len(data); {
		if data[i] < 0x80 {
			i += f.scanASCIIByte(data, i)
			continue
		}
		cluster, _ := ansi.FirstGraphemeCluster(data[i:], ansi.GraphemeWidth)
		if len(cluster) == 0 {
			i++
			continue
		}
		if !utf8.FullRune(cluster) {
			f.utf8Len = copy(f.utf8Buf[:], cluster)
			return
		}
		f.recordCluster(cluster)
		i += len(cluster)
	}
}

func (f *repFilter) step(i int, b byte) (rewrite bool, startIdx int, replace []byte) {
	switch f.state {
	case repGround:
		f.stepGround(b)
		return false, 0, nil
	case repEsc:
		return f.stepEsc(b)
	case repCsi:
		return f.stepCsi(i, b)
	case repStr:
		switch b {
		case 0x07, 0x9c:
			f.state = repGround
		case 0x1b:
			f.state = repStrEsc
		}
		return false, 0, nil
	case repStrEsc:
		if b == '\\' {
			f.state = repGround
		} else if b != 0x1b {
			f.state = repStr
		}
		return false, 0, nil
	}
	return false, 0, nil
}

func (f *repFilter) stepGround(b byte) {
	if f.utf8Len > 0 {
		f.stepPendingUTF8(b)
		return
	}
	switch b {
	case 0x1b:
		f.state = repEsc
		f.seqBuf = append(f.seqBuf[:0], b)
		return
	case 0x9b:
		f.state = repCsi
		f.csiBuf = f.csiBuf[:0]
		f.seqBuf = append(f.seqBuf[:0], b)
		return
	}
	if b < 0x80 {
		if b >= 0x20 && b <= 0x7e {
			f.lastCluster = append(f.lastCluster[:0], b)
			f.hasUTF8 = false
			f.suppress = false
			f.clusterBuf = f.clusterBuf[:0]
		}
		return
	}
	if b >= 0xC2 && b <= 0xF4 {
		f.utf8Buf[0] = b
		f.utf8Len = 1
		return
	}
	f.suppress = true
}

func (f *repFilter) stepPendingUTF8(b byte) {
	f.utf8Buf[f.utf8Len] = b
	f.utf8Len++
	if utf8.FullRune(f.utf8Buf[:f.utf8Len]) {
		r, sz := utf8.DecodeRune(f.utf8Buf[:f.utf8Len])
		raw := f.utf8Buf[:f.utf8Len]
		f.utf8Len = 0
		if r == utf8.RuneError && sz == 1 {
			f.suppress = true
			return
		}
		f.appendRuneToCluster(r, raw)
		return
	}
	if f.utf8Len == utf8.UTFMax {
		f.utf8Len = 0
		f.suppress = true
	}
}

func (f *repFilter) appendRuneToCluster(r rune, raw []byte) {
	if canExtendCluster(f.lastCluster, r) && len(f.lastCluster)+len(raw) <= maxClusterBytes {
		f.lastCluster = append(f.lastCluster, raw...)
		f.hasUTF8 = true
		f.suppress = false
		return
	}
	f.recordCluster(raw)
}

func (f *repFilter) stepEsc(b byte) (rewrite bool, startIdx int, replace []byte) {
	if len(f.seqBuf) < maxSeqBuf {
		f.seqBuf = append(f.seqBuf, b)
	}
	switch b {
	case '[':
		f.state = repCsi
		f.csiBuf = f.csiBuf[:0]
	case ']', 'P', 'X', '^', '_':
		f.state = repStr
		f.seqBuf = f.seqBuf[:0]
	case 'c': // RIS full reset
		f.lastCluster = f.lastCluster[:0]
		f.hasUTF8 = false
		f.suppress = true
		f.abortSequence()
	default:
		if b >= 0x20 && b <= 0x2f {
			return false, 0, nil
		}
		f.abortSequence()
	}
	return false, 0, nil
}

func (f *repFilter) stepCsi(i int, b byte) (rewrite bool, startIdx int, replace []byte) {
	if len(f.seqBuf) < maxSeqBuf {
		f.seqBuf = append(f.seqBuf, b)
	}
	if b < 0x40 || b > 0x7e {
		if len(f.csiBuf) < 32 {
			f.csiBuf = append(f.csiBuf, b)
		}
		return false, 0, nil
	}
	seqLen := len(f.seqBuf)
	f.state = repGround
	f.seqBuf = f.seqBuf[:0]
	if b == 'p' && bytes.Equal(f.csiBuf, []byte("!")) {
		f.lastCluster = f.lastCluster[:0]
		f.hasUTF8 = false
		f.suppress = true
		return false, 0, nil
	}
	if b != 'b' || !isDigitsOnly(f.csiBuf) {
		return false, 0, nil
	}
	startIdx = i - seqLen + 1
	if f.suppress {
		return true, startIdx, nil
	}
	if !f.hasUTF8 || len(f.lastCluster) == 0 {
		return false, 0, nil
	}
	count := min(parseRepCount(f.csiBuf, f.maxRepeat), f.budget/len(f.lastCluster), f.cellBudget)
	f.budget -= count * len(f.lastCluster)
	f.cellBudget -= count
	return true, startIdx, bytes.Repeat(f.lastCluster, count)
}

// limitRepeat runs inside the emulator for every CSI b it executes, however the
// sequence was spelled. It lowers the count to what remains in the persistent
// cell budget and reports true when the repeat must be skipped.
func (f *repFilter) limitRepeat(params ansi.Params) (skip bool) {
	want, _, _ := params.Param(0, 1)
	want = max(want, 1)
	allowed := min(want, f.maxRepeat, f.cellBudget)
	f.cellBudget -= allowed
	if allowed > 0 && allowed < want {
		params[0] = ansi.Param(allowed)
	}
	return allowed == 0
}

func (f *repFilter) recordCluster(cluster []byte) {
	if len(cluster) > maxClusterBytes {
		// Too long to repeat: drop a following REP instead of expanding it.
		f.lastCluster = f.lastCluster[:0]
		f.hasUTF8 = false
		f.suppress = true
		return
	}
	f.lastCluster = append(f.lastCluster[:0], cluster...)
	f.hasUTF8 = len(cluster) > 1 || (len(cluster) == 1 && cluster[0] >= 0x80)
	f.suppress = false
}

func isDigitsOnly(buf []byte) bool {
	for _, b := range buf {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}

func isClusterExtenderRune(r rune) bool {
	return r == 0x200d || (r >= 0xfe00 && r <= 0xfe0f) || (r >= 0xe0100 && r <= 0xe01ef) ||
		(r >= 0x1f3fb && r <= 0x1f3ff) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r)
}

func canExtendCluster(prev []byte, r rune) bool {
	if len(prev) == 0 {
		return false
	}
	if last, _ := utf8.DecodeLastRune(prev); last == 0x200d {
		return true
	}
	if r >= 0x1f1e6 && r <= 0x1f1ff {
		count := 0
		for i := len(prev); i > 0; {
			pr, sz := utf8.DecodeLastRune(prev[:i])
			if pr < 0x1f1e6 || pr > 0x1f1ff {
				break
			}
			count++
			i -= sz
		}
		return count%2 == 1
	}
	return isClusterExtenderRune(r)
}

func parseRepCount(buf []byte, maxRepeat int) int {
	if len(buf) == 0 {
		return 1
	}
	n, err := strconv.Atoi(string(buf))
	if err != nil || n <= 0 {
		return 1
	}
	if n > maxRepeat {
		return maxRepeat
	}
	return n
}
