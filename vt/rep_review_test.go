package vt

import (
	"fmt"
	"strings"
	"testing"
)

// A small pane that receives a long burst of repeated rules in one write must
// still show whole lines. The burst spans several internal chunks.
func TestRepeatedRulesFillSmallPanes(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{20, 5}, {40, 10}, {80, 10}, {120, 15}, {200, 10}} {
		cols, rows := size[0], size[1]
		for lines := 100; lines <= 900; lines += 200 {
			p := New(Options{Cols: cols, Rows: rows})
			if _, err := p.Write([]byte(strings.Repeat(fmt.Sprintf("\u2500\x1b[%db\r\n", cols-1), lines))); err != nil {
				t.Fatal(err)
			}
			for y := range rows - 1 {
				if c := p.emu.CellAt(cols-1, y); c == nil || c.Content != "\u2500" {
					t.Errorf("%dx%d, %d lines: row %d is cut short", cols, rows, lines, y)
				}
			}
			_ = p.Close()
		}
	}
}

// The limit counts bytes: a character of exactly maxClusterBytes still repeats, a
// longer one does not, and the next ordinary character works again.
func TestRepeatAtClusterLimit(t *testing.T) {
	t.Parallel()
	const mark = "\u0301" // 2 bytes
	longest := "\u00e9" + strings.Repeat(mark, maxClusterBytes/2-1)
	f := newRepFilter(80 * 24)
	for _, c := range []struct{ print, want string }{
		{longest, strings.Repeat(longest, 3)},
		{longest + mark, ""},
		{"\u2500", strings.Repeat("\u2500", 3)},
	} {
		f.filter([]byte(c.print))
		if got := string(f.filter([]byte("\x1b[3b"))); got != c.want {
			t.Errorf("repeat after a %d-byte character gave %d bytes, want %d", len(c.print), len(got), len(c.want))
		}
	}
}
