package preview

import "github.com/charmbracelet/x/ansi"

// WrapLines soft-wraps StyledLines to width display columns using grapheme
// cluster widths. Continuation rows emit SourceLine: 0 (blank gutter) while
// preserving OrigLine for accurate line-range referencing.
func WrapLines(lines []StyledLine, width int) []StyledLine {
	if width <= 0 || len(lines) == 0 {
		return lines
	}
	out := make([]StyledLine, 0, len(lines))
	for i := range lines {
		out = append(out, wrapSingleLine(&lines[i], width)...)
	}
	return out
}

func wrapSingleLine(src *StyledLine, width int) []StyledLine {
	if len(src.Spans) == 0 {
		return []StyledLine{*src}
	}
	var out []StyledLine
	var cur []Span
	col := 0
	rowIdx := 0

	flush := func() {
		srcLine := src.SourceLine
		if rowIdx > 0 {
			srcLine = 0
		}
		out = append(out, StyledLine{SourceLine: srcLine, OrigLine: src.OrigLine, Spans: cur})
		cur = nil
		col = 0
		rowIdx++
	}

	for _, sp := range src.Spans {
		rem := sp.Text
		for rem != "" {
			cluster, w := ansi.FirstGraphemeCluster(rem, ansi.GraphemeWidth)
			rem = rem[len(cluster):]
			if w <= 0 {
				continue
			}
			if col > 0 && col+w > width {
				flush()
			}
			cur = appendStyledChunk(cur, sp, cluster)
			col += w
		}
	}
	if len(cur) > 0 || rowIdx == 0 {
		flush()
	}
	return out
}

func appendStyledChunk(cur []Span, tmpl Span, text string) []Span {
	if n := len(cur); n > 0 && sameSpanStyle(&cur[n-1], &tmpl) {
		cur[n-1].Text += text
		return cur
	}
	next := tmpl
	next.Text = text
	return append(cur, next)
}

func sameSpanStyle(a, b *Span) bool {
	return a.Role == b.Role && a.Fg == b.Fg && a.Bg == b.Bg && a.Bold == b.Bold && a.Italic == b.Italic && a.Strike == b.Strike && a.Underline == b.Underline
}
