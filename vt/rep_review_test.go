package vt

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// A small pane that receives a long burst of repeated rules in one write must
// still show whole lines. The burst spans several internal chunks. ASCII and
// multi-byte characters take different paths.
func TestRepeatedRulesFillSmallPanes(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{20, 5}, {40, 10}, {80, 10}, {120, 15}, {200, 10}} {
		cols, rows := size[0], size[1]
		for _, rule := range []string{"\u2500", "-"} {
			for lines := 100; lines <= 900; lines += 200 {
				p := New(Options{Cols: cols, Rows: rows})
				if _, err := p.Write([]byte(strings.Repeat(fmt.Sprintf("%s\x1b[%db\r\n", rule, cols-1), lines))); err != nil {
					t.Fatal(err)
				}
				for y := range rows - 1 {
					if c := p.emu.CellAt(cols-1, y); c == nil || c.Content != rule {
						t.Errorf("%dx%d, %d lines of %q: row %d is cut short", cols, rows, lines, rule, y)
					}
				}
				_ = p.Close()
			}
		}
	}
}

// One large write, such as replayed output, earns as much as the same bytes in
// small writes: the lines that end up on screen must be whole.
func TestRepeatedRulesInOneLargeWrite(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{80, 24}, {300, 100}} {
		cols, rows := size[0], size[1]
		for _, rule := range []string{"\u2500", "-"} {
			line := fmt.Sprintf("%s\x1b[%db\r\n", rule, cols-1)
			p := New(Options{Cols: cols, Rows: rows})
			if _, err := p.Write([]byte(strings.Repeat(line, 64<<10/len(line)))); err != nil {
				t.Fatal(err)
			}
			for y := range rows - 1 {
				if c := p.emu.CellAt(cols-1, y); c == nil || c.Content != rule {
					t.Errorf("%dx%d, 64 KB of %q lines: row %d is cut short", cols, rows, rule, y)
					break
				}
			}
			_ = p.Close()
		}
	}
}

// The repeat allowance available at any moment bounds the memory one chunk can
// take, so a large write must not have all of its allowance up front.
func TestLargeWriteKeepsAllowanceWithinBurst(t *testing.T) {
	t.Parallel()
	p := New(Options{Cols: 80, Rows: 24})
	t.Cleanup(func() { _ = p.Close() })
	probes, peakBytes, peakCells := 0, 0, 0
	p.emu.RegisterCsiHandler('z', func(ansi.Params) bool {
		probes++
		peakBytes, peakCells = max(peakBytes, p.rep.budget), max(peakCells, p.rep.cellBudget)
		return true
	})
	if _, err := p.Write([]byte(strings.Repeat("\x1b[z", 64<<10/3))); err != nil {
		t.Fatal(err)
	}
	if probes == 0 || peakBytes > p.rep.byteBudgetCap() || peakCells > p.rep.cellBudgetCap() {
		t.Errorf("%d probes: allowance reached %d bytes (cap %d) and %d cells (cap %d)",
			probes, peakBytes, p.rep.byteBudgetCap(), peakCells, p.rep.cellBudgetCap())
	}
}

// Whatever surrounds or interrupts a huge repeat, the emulator must not print
// more than about a screenful for it. The scrollback shows what was printed.
func TestNoDisguisedRepeatExceedsTheLimit(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // G404: fixed seed keeps the inputs repeatable
	noise := []string{
		"\x1b", "\x1b[", "\x9b", "\x1b(", "\x1b]0;t", "\x1bP", "\x1bX", "\x1b_", "\x9d", "\xe2", "\xe2\x94", "\xff", "\u2500",
		"\x1b\\", "\x9c", "\a", ";", ":1", ";1", "\x00", "\x7f", "<", "?", "!", " ", "\n", "\x18", "1", strings.Repeat("0", 35),
	}
	some := func() (out string) {
		for range rng.IntN(3) {
			out += noise[rng.IntN(len(noise))]
		}
		return out
	}
	for range 1000 {
		in := "q" + some() + []string{"\x1b[", "\x9b"}[rng.IntN(2)] + some() + "65535" + some() + "b"
		cut := 1 + rng.IntN(len(in))
		p := New(Options{Cols: 10, Rows: 4, ScrollbackLines: 7000})
		_, _ = p.Write([]byte(in[:cut]))
		_, _ = p.Write([]byte(in[cut:]))
		if n := p.ScrollbackLen(); n > 60 {
			t.Errorf("%q split at %d printed %d lines", in, cut, n)
		}
		_ = p.Close()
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

// Multi-byte repeats use up the cell allowance too, so alternating them with
// ASCII repeats does not give an attacker two separate allowances.
func TestMultiByteRepeatUsesCellAllowance(t *testing.T) {
	t.Parallel()
	p := New(Options{Cols: 80, Rows: 24})
	t.Cleanup(func() { _ = p.Close() })
	if _, err := p.Write([]byte("\u00e9\x1b[79b")); err != nil {
		t.Fatal(err)
	}
	if used := p.rep.cellBudgetCap() - p.rep.cellBudget; used != 79 {
		t.Errorf("79 repeats of a 2-byte character used %d cells of the allowance", used)
	}
}
