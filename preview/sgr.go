package preview

import (
	"image/color"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

type sgrState struct {
	fg        color.Color
	bg        color.Color
	bold      bool
	italic    bool
	strike    bool
	underline bool
}

func (st *sgrState) apply(params string) {
	if params == "" || params == "0" {
		*st = sgrState{}
		return
	}
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			continue
		}
		if consumed := st.applyExtendedColor(n, parts[i:]); consumed > 0 {
			i += consumed
			continue
		}
		st.applyBasicCode(n)
	}
}

func (st *sgrState) applyBasicCode(n int) {
	if st.applyBasicColor(n) {
		return
	}
	switch n {
	case 0:
		*st = sgrState{}
	case 1:
		st.bold = true
	case 3:
		st.italic = true
	case 4:
		st.underline = true
	case 9:
		st.strike = true
	case 22:
		st.bold = false
	case 23:
		st.italic = false
	case 24:
		st.underline = false
	case 29:
		st.strike = false
	}
}

func (st *sgrState) applyBasicColor(n int) bool {
	switch {
	case n == 39:
		st.fg = nil
	case n == 49:
		st.bg = nil
	case n >= 30 && n <= 37:
		st.fg = ansi.BasicColor(n - 30)
	case n >= 90 && n <= 97:
		st.fg = ansi.BasicColor(n - 90 + 8)
	case n >= 40 && n <= 47:
		st.bg = ansi.BasicColor(n - 40)
	case n >= 100 && n <= 107:
		st.bg = ansi.BasicColor(n - 100 + 8)
	default:
		return false
	}
	return true
}

func (st *sgrState) applyExtendedColor(code int, rest []string) int {
	if code != 38 && code != 48 {
		return 0
	}
	if len(rest) < 3 {
		return 0
	}
	mode, err := strconv.Atoi(rest[1])
	if err != nil {
		return 0
	}
	var clr color.Color
	var consumed int
	switch mode {
	case 5:
		idx, err := strconv.Atoi(rest[2])
		if err != nil || idx < 0 || idx > 255 {
			return 0
		}
		clr = ansi.IndexedColor(idx)
		consumed = 2
	case 2:
		if len(rest) < 5 {
			return 0
		}
		r, er := strconv.Atoi(rest[2])
		g, eg := strconv.Atoi(rest[3])
		b, eb := strconv.Atoi(rest[4])
		if er != nil || eg != nil || eb != nil {
			return 0
		}
		clr = color.RGBA{R: clampByte(r), G: clampByte(g), B: clampByte(b), A: 255}
		consumed = 4
	default:
		return 0
	}
	if code == 38 {
		st.fg = clr
	} else {
		st.bg = clr
	}
	return consumed
}

// clampByte saturates n to the 0..255 range of a color channel.
func clampByte(n int) uint8 {
	if n < 0 {
		return 0
	}
	if n > math.MaxUint8 {
		return math.MaxUint8
	}
	return uint8(n)
}

func parseANSIToStyledLines(raw string) []StyledLine {
	var out []StyledLine
	var cur []Span
	var st sgrState
	lineNum := 1
	flush := func() {
		out = append(out, StyledLine{SourceLine: lineNum, OrigLine: lineNum, Spans: cur})
		cur = nil
		lineNum++
	}

	var textBuf strings.Builder
	emitText := func() {
		if textBuf.Len() == 0 {
			return
		}
		sp := Span{
			Text:      textBuf.String(),
			Role:      RolePlain,
			Fg:        st.fg,
			Bg:        st.bg,
			Bold:      st.bold,
			Italic:    st.italic,
			Strike:    st.strike,
			Underline: st.underline,
		}
		textBuf.Reset()
		cur = appendANSISpan(cur, sp)
	}

	for i := 0; i < len(raw); {
		ch := raw[i]
		if ch == '\x1b' {
			emitText()
			i = skipOrApplyANSI(raw, i, &st)
			continue
		}
		if ch == '\n' {
			emitText()
			flush()
			i++
			continue
		}
		i = appendSanitizedByteOrRune(&textBuf, raw, i)
	}
	emitText()
	if len(cur) > 0 {
		flush()
	}
	for len(out) > 0 && len(out[len(out)-1].Spans) == 0 {
		out = out[:len(out)-1]
	}
	return out
}

func appendSanitizedByteOrRune(buf *strings.Builder, raw string, i int) int {
	ch := raw[i]
	if ch == '\t' {
		buf.WriteString("    ")
		return i + 1
	}
	if ch == '\r' || ch < 0x20 || ch == 0x7f {
		return i + 1
	}
	if ch >= 0x80 {
		r, size := utf8.DecodeRuneInString(raw[i:])
		if r < 0x80 || r > 0x9f {
			buf.WriteString(raw[i : i+size])
		}
		return i + size
	}
	buf.WriteByte(ch)
	return i + 1
}

func skipOrApplyANSI(raw string, i int, st *sgrState) int {
	if i+1 >= len(raw) {
		return len(raw)
	}
	switch raw[i+1] {
	case '[':
		j := i + 2
		for j < len(raw) && (raw[j] < 0x40 || raw[j] > 0x7e) {
			j++
		}
		if j < len(raw) && raw[j] == 'm' {
			st.apply(raw[i+2 : j])
		}
		return min(j+1, len(raw))
	case ']':
		j := i + 2
		for j < len(raw) {
			if raw[j] == '\x07' {
				return j + 1
			}
			if raw[j] == '\x1b' && j+1 < len(raw) && raw[j+1] == '\\' {
				return j + 2
			}
			j++
		}
		return len(raw)
	default:
		return min(i+2, len(raw))
	}
}

func appendANSISpan(cur []Span, next Span) []Span {
	if n := len(cur); n > 0 {
		prev := &cur[n-1]
		if prev.Fg == next.Fg && prev.Bg == next.Bg &&
			prev.Bold == next.Bold && prev.Italic == next.Italic &&
			prev.Strike == next.Strike && prev.Underline == next.Underline {
			prev.Text += next.Text
			return cur
		}
	}
	return append(cur, next)
}
