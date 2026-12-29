package preview

import (
	"bytes"
	"context"
	"errors"
	"time"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
)

const (
	// DefaultRenderTimeout bounds glamour Markdown parsing so pathological inputs
	// cannot hang the viewer loader or block application shutdown.
	DefaultRenderTimeout = 2 * time.Second
	maxMDTableCols       = 200
	maxMDTableCells      = 20000
)

// ErrRenderTimeout is returned when glamour exceeds its render time budget.
var ErrRenderTimeout = errors.New("markdown render timed out")

// ErrRenderTooComplex is returned before invoking glamour when a Markdown table
// exceeds safe column or cell bounds.
var ErrRenderTooComplex = errors.New("markdown table too complex")

type mdRenderResult struct {
	lines []StyledLine
	err   error
}

// RenderMarkdown renders CommonMark + GFM Markdown via charm.land/glamour/v2
// using a default 80-column dark terminal style with emoji enabled.
func RenderMarkdown(src []byte) []StyledLine {
	return RenderMarkdownWithOptions(src, 80, true)
}

// RenderMarkdownWithOptions renders Markdown via charm.land/glamour/v2 at the
// requested display width and polarity (dark vs. light), falling back to plain
// text if rendering times out.
func RenderMarkdownWithOptions(src []byte, width int, dark bool) []StyledLine {
	lines, err := RenderMarkdownWithTimeout(context.Background(), src, width, dark, true, DefaultRenderTimeout)
	if err != nil {
		return plainStyledLines(string(src))
	}
	return lines
}

// RenderMarkdownWithTimeout runs glamour inside a decoupled goroutine (not
// tracked by any caller WaitGroup) and returns ErrRenderTimeout or ctx.Err()
// if the budget expires before rendering completes.
func RenderMarkdownWithTimeout(ctx context.Context, src []byte, width int, dark, emoji bool, timeout time.Duration) ([]StyledLine, error) {
	if len(src) == 0 {
		return nil, nil
	}
	if timeout <= 0 {
		timeout = DefaultRenderTimeout
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if hasExcessiveMarkdownTable(src) {
		return nil, ErrRenderTooComplex
	}
	done := make(chan mdRenderResult, 1)
	srcCopy := make([]byte, len(src))
	copy(srcCopy, src)
	go func() {
		lines, err := renderMarkdownSync(srcCopy, width, dark, emoji)
		done <- mdRenderResult{lines: lines, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-done:
		return res.lines, res.err
	case <-timer.C:
		return nil, ErrRenderTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func renderMarkdownSync(src []byte, width int, dark, emoji bool) ([]StyledLine, error) {
	cfg := styles.DarkStyleConfig
	if !dark {
		cfg = styles.LightStyleConfig
	}
	zero := uint(0)
	cfg.Document.Margin = &zero
	cfg.Document.BlockPrefix = ""
	cfg.Document.BlockSuffix = ""
	// Avoid raw '#' markdown markers in rendered headings; use crisp bar accents.
	cfg.H2.Prefix = "▌ "
	cfg.H3.Prefix = "┃ "
	cfg.H4.Prefix = "│ "
	cfg.H5.Prefix = "┆ "
	cfg.H6.Prefix = "┊ "

	wrapW := max(20, width)
	opts := []glamour.TermRendererOption{
		glamour.WithStyles(cfg),
		glamour.WithWordWrap(wrapW),
		glamour.WithTableWrap(true),
	}
	if emoji {
		opts = append(opts, glamour.WithEmoji())
	}
	tr, err := glamour.NewTermRenderer(opts...)
	if err != nil {
		return plainStyledLines(string(src)), nil
	}
	defer func() { _ = tr.Close() }()

	rendered, err := tr.RenderBytes(src)
	if err != nil {
		return plainStyledLines(string(src)), nil
	}
	return parseANSIToStyledLines(string(rendered)), nil
}

// hasExcessiveMarkdownTable performs a zero-allocation O(n) scan over src to
// reject GFM pipe tables exceeding maxMDTableCols or maxMDTableCells before
// invoking glamour.
func hasExcessiveMarkdownTable(src []byte) bool {
	var prevLine []byte
	inTable := false
	cols, rows := 0, 0
	for start := 0; start < len(src); {
		end := bytes.IndexByte(src[start:], '\n')
		var line []byte
		if end < 0 {
			line = src[start:]
			start = len(src)
		} else {
			line = src[start : start+end]
			start += end + 1
		}
		trimmed := bytes.TrimSpace(stripQuotePrefix(line))
		if !inTable {
			if isGFMDelimRow(trimmed) {
				inTable = true
				cols = max(countPipeCells(prevLine), countPipeCells(trimmed))
				rows = 1
				if cols > maxMDTableCols || cols*rows > maxMDTableCells {
					return true
				}
			}
			prevLine = trimmed
			continue
		}
		if len(trimmed) == 0 {
			inTable = false
			prevLine = trimmed
			continue
		}
		rows++
		cols = max(cols, countPipeCells(trimmed))
		if cols > maxMDTableCols || cols*rows > maxMDTableCells {
			return true
		}
	}
	return false
}

func stripQuotePrefix(b []byte) []byte {
	for len(b) > 0 && (b[0] == '>' || b[0] == ' ' || b[0] == '\t') {
		b = b[1:]
	}
	return b
}

func isGFMDelimRow(trimmed []byte) bool {
	if len(trimmed) == 0 || bytes.IndexByte(trimmed, '|') < 0 || bytes.IndexByte(trimmed, '-') < 0 {
		return false
	}
	for _, b := range trimmed {
		if b != '|' && b != '-' && b != ':' && b != ' ' && b != '\t' {
			return false
		}
	}
	return true
}

func countPipeCells(trimmed []byte) int {
	if len(trimmed) == 0 || bytes.IndexByte(trimmed, '|') < 0 {
		return 0
	}
	s := trimmed
	if s[0] == '|' {
		s = s[1:]
	}
	if len(s) > 0 && s[len(s)-1] == '|' {
		s = s[:len(s)-1]
	}
	if len(s) == 0 {
		return 0
	}
	return bytes.Count(s, []byte{'|'}) + 1
}
