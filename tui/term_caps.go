package tui

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"unicode/utf8"

	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// startupModeSequences queries DEC ?1016 (SGR-Pixel mouse) and ?2027 (Unicode
// grapheme clustering) before enabling ?1004h and querying cell size. DEC
// ?2027 is enabled reactively only after the host explicitly reports ModeReset
// so early exits never leave ?2027 stuck on.
const startupModeSequences = "\x1b[?1016$p\x1b[?2027$p\x1b[?1004h\x1b[16t"

// outerCaps tracks DECRPM capability replies from the host terminal and
// drives host-safe mouse encoding, ?2027 teardown restoration, and cursor
// re-anchoring on non-?2027 terminals (e.g. Alacritty).
type outerCaps struct {
	pixelMouseReported  bool
	pixelMouseVal       ansi.ModeSetting
	graphemeReported    bool
	graphemeVal         ansi.ModeSetting
	graphemeEnabledByUs bool
	colorProfile        colorprofile.Profile
	colorProfileSet     bool
	reanchorSigs        []uint64
}

func (oc *outerCaps) effectiveColorProfile() colorprofile.Profile {
	if !oc.colorProfileSet {
		return colorprofile.TrueColor
	}
	return oc.colorProfile
}

func (oc *outerCaps) handleModeReport(ev *uv.ModeReportEvent) (pixelChanged, graphemeChanged, enableGrapheme bool) {
	switch ev.Mode {
	case ansi.DECMode(1016):
		prev := oc.pixelMouseSupported()
		oc.pixelMouseReported = true
		oc.pixelMouseVal = ev.Value
		return oc.pixelMouseSupported() != prev, false, false
	case ansi.ModeUnicodeCore:
		prev := oc.graphemeUnsupported()
		oc.graphemeReported = true
		oc.graphemeVal = ev.Value
		if oc.graphemeUnsupported() != prev {
			oc.reanchorSigs = nil
		}
		if ev.Value == ansi.ModeReset && !oc.graphemeEnabledByUs {
			oc.graphemeEnabledByUs = true
			enableGrapheme = true
		}
		return false, oc.graphemeUnsupported() != prev, enableGrapheme
	default:
		return false, false, false
	}
}

func (oc *outerCaps) pixelMouseSupported() bool {
	if !oc.pixelMouseReported {
		return false
	}
	return oc.pixelMouseVal.IsSet() || oc.pixelMouseVal == ansi.ModeReset
}

func (oc *outerCaps) graphemeUnsupported() bool {
	if !oc.graphemeReported {
		return false
	}
	return oc.graphemeVal.IsNotRecognized() || oc.graphemeVal.IsPermanentlyReset()
}

// teardownMode2027 returns the DEC ?2027 reset sequence only when ship itself
// enabled ?2027 after the host reported ModeReset. Terminals that started with
// ?2027 enabled (Ghostty, foot), do not recognize it (Alacritty), or never
// replied are left untouched.
func (oc *outerCaps) teardownMode2027() string {
	if oc.graphemeEnabledByUs {
		return "\x1b[?2027l"
	}
	return ""
}

func (oc *outerCaps) invalidateReanchor() {
	oc.reanchorSigs = nil
}

// buildNonGraphemeReanchor emits targeted CUP re-anchors after drift-prone
// emoji clusters on hosts that report DEC ?2027 unsupported. Rows without
// drift-prone clusters or unchanged since the previous frame emit zero bytes.
func (oc *outerCaps) buildNonGraphemeReanchor(scr *uv.TerminalScreen, w, h int, forceAll bool) []byte {
	if !oc.graphemeUnsupported() || scr == nil || w <= 0 || h <= 0 {
		return nil
	}
	maxW := min(w, scr.Width())
	maxH := min(h, scr.Height())
	if maxW <= 0 || maxH <= 0 {
		return nil
	}
	if len(oc.reanchorSigs) != maxH {
		oc.reanchorSigs = make([]uint64, maxH)
		forceAll = true
	}

	var buf bytes.Buffer
	for y := range maxH {
		firstDrift, sig := scanRowDrift(scr, y, maxW)
		if firstDrift < 0 {
			oc.reanchorSigs[y] = 0
			continue
		}
		if !forceAll && oc.reanchorSigs[y] == sig {
			continue
		}
		oc.reanchorSigs[y] = sig
		appendReanchoredRow(&buf, scr, y, maxW, firstDrift, oc.effectiveColorProfile())
	}
	if buf.Len() == 0 {
		return nil
	}
	var out bytes.Buffer
	out.WriteString("\x1b7\x1b[?7l")
	out.Write(buf.Bytes())
	out.WriteString("\x1b[?7h\x1b8")
	return out.Bytes()
}

func scanRowDrift(scr *uv.TerminalScreen, y, maxW int) (firstDrift int, sig uint64) {
	firstDrift = -1
	for x := range maxW {
		c := scr.CellAt(x, y)
		if c != nil && cellNeedsGraphemeReanchor(c) {
			firstDrift = x
			break
		}
	}
	if firstDrift < 0 {
		return -1, 0
	}
	// Hash the entire row so edits to the left of firstDrift (which cause
	// TerminalRenderer.repaintLine to redraw the emoji and drift the tail)
	// invalidate the cached signature too.
	h := fnv.New64a()
	var scratch [8]byte
	for x := range maxW {
		c := scr.CellAt(x, y)
		if c == nil {
			continue
		}
		hashCell(h, &scratch, x, c)
	}
	return firstDrift, h.Sum64()
}

func (oc *outerCaps) writeReanchor(scr *uv.TerminalScreen, w, h int, forceAll bool) {
	if fix := oc.buildNonGraphemeReanchor(scr, w, h, forceAll); len(fix) > 0 {
		_, _ = scr.Write(fix)
	}
}

func hashCell(h interface{ Write([]byte) (int, error) }, scratch *[8]byte, x int, c *uv.Cell) {
	scratch[0] = byte(x)       //nolint:gosec // G115: hash mixing only
	scratch[1] = byte(x >> 8)  //nolint:gosec // G115: hash mixing only
	scratch[2] = byte(c.Width) //nolint:gosec // G115: hash mixing only
	_, _ = h.Write(scratch[:3])
	_, _ = h.Write([]byte(c.Content))
	_, _ = h.Write([]byte(c.Style.String()))
	if !c.Link.IsZero() {
		_, _ = h.Write([]byte(c.Link.URL))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(c.Link.Params))
	}
	_, _ = h.Write([]byte{0xff})
}

func writeReanchorReset(buf *bytes.Buffer, profile colorprofile.Profile) {
	if profile != colorprofile.NoTTY {
		buf.WriteString(ansi.ResetStyle)
	}
}

func appendReanchoredRow(buf *bytes.Buffer, scr *uv.TerminalScreen, y, maxW, firstDrift int, profile colorprofile.Profile) {
	if firstDrift >= maxW {
		return
	}
	_, _ = fmt.Fprintf(buf, "\x1b[%d;%dH", y+1, firstDrift+1)
	writeReanchorReset(buf, profile)
	var prevStyle uv.Style
	var prevLink uv.Link
	needMove := false
	for x := firstDrift; x < maxW; x++ {
		c := scr.CellAt(x, y)
		if c == nil || c.Width == 0 {
			continue
		}
		if needMove {
			_, _ = fmt.Fprintf(buf, "\x1b[%d;%dH", y+1, x+1)
			needMove = false
		}
		curLink := uv.ConvertLink(c.Link, profile)
		if curLink != prevLink {
			writeOSCLink(buf, curLink)
			prevLink = curLink
		}
		curStyle := uv.ConvertStyle(c.Style, profile)
		if !curStyle.Equal(&prevStyle) {
			buf.WriteString(uv.StyleDiff(&prevStyle, &curStyle))
			prevStyle = curStyle
		}
		if cellNeedsGraphemeReanchor(c) {
			writeReanchoredCluster(buf, y, x, maxW, c)
			needMove = true
			continue
		}
		writeCellText(buf, c)
	}
	if !prevLink.IsZero() {
		buf.WriteString(ansi.ResetHyperlink())
	}
	writeReanchorReset(buf, profile)
}

func writeReanchoredCluster(buf *bytes.Buffer, y, x, maxW int, c *uv.Cell) {
	// Clear the full cell slot first so glyphs rendered narrower than
	// c.Width (e.g. VS16/keycaps on Alacritty) cannot leave stray tail text.
	for range min(max(1, c.Width), maxW-x) {
		buf.WriteByte(' ')
	}
	_, _ = fmt.Fprintf(buf, "\x1b[%d;%dH", y+1, x+1)
	buf.WriteString(c.Content)
}

func writeCellText(buf *bytes.Buffer, c *uv.Cell) {
	if c.Content == "" {
		buf.WriteByte(' ')
		return
	}
	buf.WriteString(c.Content)
}

func writeOSCLink(buf *bytes.Buffer, link uv.Link) {
	if link.IsZero() {
		buf.WriteString(ansi.ResetHyperlink())
		return
	}
	buf.WriteString(ansi.SetHyperlink(link.URL, link.Params))
}

func cellNeedsGraphemeReanchor(c *uv.Cell) bool {
	if c == nil || c.Width <= 0 || len(c.Content) <= 1 {
		return false
	}
	if hasDriftProneEmojiRune(c.Content) {
		return true
	}
	return ansi.WcWidth.StringWidth(c.Content) != c.Width
}

func hasDriftProneEmojiRune(s string) bool {
	riCount := 0
	for s != "" {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		switch {
		case r == '\u200d' || r == '\ufe0f' || r == '\u20e3':
			return true
		case r >= 0x1F3FB && r <= 0x1F3FF:
			return true
		case r >= 0x1F1E6 && r <= 0x1F1FF:
			riCount++
			if riCount >= 2 {
				return true
			}
		}
	}
	return false
}
