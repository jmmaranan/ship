package vt

import (
	"bytes"
	"strconv"
	"testing"
)

func TestRepOversizedClusterIsDropped(t *testing.T) {
	t.Parallel()
	p := New(Options{Cols: 80, Rows: 24})
	t.Cleanup(func() { _ = p.Close() })

	// 1 base byte + 2000 combining acute marks (4001 bytes, > maxClusterBytes).
	oversized := append([]byte("e"), bytes.Repeat([]byte("\u0301"), 2000)...)
	if _, err := p.Write(oversized); err != nil {
		t.Fatalf("Write oversized cluster: %v", err)
	}
	if len(p.rep.lastCluster) != 0 || p.rep.hasUTF8 || !p.rep.suppress {
		t.Fatalf("oversized cluster should suppress REP: lastCluster=%d hasUTF8=%v suppress=%v",
			len(p.rep.lastCluster), p.rep.hasUTF8, p.rep.suppress)
	}
	if p.lastPrint.valid {
		t.Fatal("oversized cluster must not remain valid in lastPrint")
	}
	if out := p.rep.filter([]byte("\x1b[65535b")); len(out) != 0 {
		t.Fatalf("REP after oversized cluster must be dropped, got %d bytes", len(out))
	}
}

func TestRepPerChunkBudgetAndNormalBoxDrawing(t *testing.T) {
	t.Parallel()
	p := New(Options{Cols: 200, Rows: 60})
	t.Cleanup(func() { _ = p.Close() })

	// 63-byte valid cluster (< maxClusterBytes).
	cluster := append([]byte("e"), bytes.Repeat([]byte("\u0301"), 31)...)
	if _, err := p.Write(cluster); err != nil {
		t.Fatalf("Write valid 63-byte cluster: %v", err)
	}
	in := bytes.Repeat([]byte("\x1b[65535b"), 512)
	out := p.rep.filter(in)
	maxBudget := p.rep.byteBudgetCap()
	if maxBudget != 1572864 {
		t.Fatalf("200x60 byteBudgetCap = %d, want 1572864 (1.5 MiB)", maxBudget)
	}
	if len(out) > maxBudget {
		t.Fatalf("512x REP output %d exceeds burst budget %d", len(out), maxBudget)
	}
	// Once burst is spent, a repeated 8-byte write earns only 8*384 bytes (no burst reset).
	extraIn := []byte("\x1b[65535b")
	p.rep.creditInput(len(extraIn))
	extra := p.rep.filter(extraIn)
	if maxExtra := 63 + len(extraIn)*repBytesPerInputByte; len(extra) > maxExtra {
		t.Fatalf("post-burst 8-byte REP expanded to %d bytes, want <= %d", len(extra), maxExtra)
	}

	// Normal single full-screen box-drawing REP (U+2500) still expands completely.
	p2 := New(Options{Cols: 200, Rows: 60})
	t.Cleanup(func() { _ = p2.Close() })
	if _, err := p2.Write([]byte("\u2500")); err != nil {
		t.Fatalf("Write U+2500: %v", err)
	}
	const wantCount = 11999
	out2 := p2.rep.filter([]byte("\x1b[11999b"))
	if want := wantCount * 3; len(out2) != want {
		t.Fatalf("U+2500 REP 11999 expanded to %d bytes, want %d", len(out2), want)
	}
}

func TestRetroactiveGraphemeJoinCapsClusterBytes(t *testing.T) {
	t.Parallel()
	p := New(Options{Cols: 80, Rows: 24})
	t.Cleanup(func() { _ = p.Close() })

	if _, err := p.Write([]byte("e\u0301")); err != nil {
		t.Fatalf("Write base grapheme: %v", err)
	}
	marks := bytes.Repeat([]byte("\u0301"), 32) // 64 bytes of combining marks
	for range 200 {
		if _, err := p.Write(marks); err != nil {
			t.Fatalf("Write combining marks: %v", err)
		}
		if len(p.lastPrint.cluster) > maxClusterBytes {
			t.Fatalf("lastPrint.cluster grew to %d bytes (> %d)", len(p.lastPrint.cluster), maxClusterBytes)
		}
		if len(p.rep.lastCluster) > maxClusterBytes {
			t.Fatalf("rep.lastCluster grew to %d bytes (> %d)", len(p.rep.lastCluster), maxClusterBytes)
		}
	}
	if p.lastPrint.valid {
		t.Fatal("lastPrint should invalidate once joined cluster exceeds maxClusterBytes")
	}
}

func TestRepSmallPaneMultiLineRulesNotDropped(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cols, rows int
		lines      int
	}{
		{20, 5, 200},
		{40, 10, 200},
		{80, 10, 200},
	} {
		p := New(Options{Cols: tc.cols, Rows: tc.rows})
		t.Cleanup(func() { _ = p.Close() })
		var buf bytes.Buffer
		for range tc.lines {
			buf.WriteString("\u2500\x1b[")
			buf.WriteString(strconv.Itoa(tc.cols - 1))
			buf.WriteString("b\r\n")
		}
		out := p.rep.filter(buf.Bytes())
		wantLineLen := tc.cols*3 + 2 // cols * 3-byte U+2500 + "\r\n"
		if want := tc.lines * wantLineLen; len(out) != want {
			t.Fatalf("%dx%d: %d rule lines expanded to %d bytes, want %d (dropped rules)",
				tc.cols, tc.rows, tc.lines, len(out), want)
		}
	}
}

func TestASCIIPassthroughRepClamp(t *testing.T) {
	t.Parallel()
	const (
		cols, rows = 80, 24
		maxCells   = cols * rows
	)
	// Hostile 512x ESC[65535b through PaneVT.Write exhausts cellBudget and completes fast.
	p := New(Options{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = p.Close() })
	if _, err := p.Write(append([]byte("x"), bytes.Repeat([]byte("\x1b[65535b"), 512)...)); err != nil {
		t.Fatalf("Write hostile 512x REP: %v", err)
	}
	if p.rep.cellBudget != 0 {
		t.Fatalf("expected exhausted cellBudget=0 after hostile burst, got %d", p.rep.cellBudget)
	}
	if c := p.emu.CellAt(0, rows-1); c == nil || c.Content != "x" {
		t.Fatalf("expected bottom row to contain 'x', got %v", c)
	}

	// In-range ASCII REP fills the row properly via PaneVT.Write.
	p2 := New(Options{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = p2.Close() })
	if _, err := p2.Write([]byte("-\x1b[79b")); err != nil {
		t.Fatalf("Write in-range REP: %v", err)
	}
	for x := range cols {
		if c := p2.emu.CellAt(x, 0); c == nil || c.Content != "-" {
			t.Fatalf("col %d: got %v, want '-'", x, c)
		}
	}
	wantLeft := p2.rep.cellBudgetCap() - 79
	if p2.rep.cellBudget != wantLeft {
		t.Fatalf("cellBudget after REP 79 = %d, want %d", p2.rep.cellBudget, wantLeft)
	}

	// Oversized positive int64 param clamps safely to maxRepeat inside cvt.
	p3 := New(Options{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = p3.Close() })
	bigDigits := append([]byte("x\x1b["), bytes.Repeat([]byte("9"), 18)...)
	bigDigits = append(bigDigits, 'b')
	if _, err := p3.Write(bigDigits); err != nil {
		t.Fatalf("Write oversized digit REP: %v", err)
	}
	if got := p3.rep.cellBudgetCap() - p3.rep.cellBudget; got != maxCells {
		t.Fatalf("oversized digit REP consumed %d cells, want %d", got, maxCells)
	}
	// Overflowing 35-digit param wraps in x/ansi and remains strictly bounded (<= maxCells).
	p4 := New(Options{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = p4.Close() })
	hugeDigits := append([]byte("x\x1b["), bytes.Repeat([]byte("9"), 35)...)
	hugeDigits = append(hugeDigits, 'b')
	if _, err := p4.Write(hugeDigits); err != nil {
		t.Fatalf("Write overflowing digit REP: %v", err)
	}
	if got := p4.rep.cellBudgetCap() - p4.rep.cellBudget; got < 1 || got > maxCells {
		t.Fatalf("overflowing digit REP consumed %d cells, want 1..%d", got, maxCells)
	}
}

func TestRepTokenBucketBoundsForcedSplitsAndSmallWrites(t *testing.T) {
	t.Parallel()
	const (
		cols, rows = 200, 60
		maxCells   = cols * rows
	)
	// Forced chunk splits (REP + ESC[C pairs) cannot reset the ASCII cell bucket.
	p := New(Options{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = p.Close() })
	pair := []byte("\x1b[65535b\x1b[C")
	data := append([]byte("x"), bytes.Repeat(pair, 4096/len(pair))...)
	if _, err := p.Write(data); err != nil {
		t.Fatalf("Write forced-split ASCII REP: %v", err)
	}
	if p.rep.cellBudget > maxCells {
		t.Fatalf("forced-split ASCII burst should deplete bucket, left=%d", p.rep.cellBudget)
	}
	// Once depleted, repeated 8-byte writes earn only 8*128 cells each (cannot hit maxCells).
	seq := []byte("\x1b[65535b")
	for range 20 {
		before := p.rep.cellBudget
		if _, err := p.Write(seq); err != nil {
			t.Fatalf("Write 8-byte ASCII REP: %v", err)
		}
		if p.rep.cellBudget > before+len(seq)*repCellsPerInputByte {
			t.Fatalf("8-byte write over-credited cellBudget: before=%d after=%d", before, p.rep.cellBudget)
		}
	}

	// Same check for forced-split multi-byte UTF-8 REP expansion.
	pu := New(Options{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = pu.Close() })
	cluster := append([]byte("e"), bytes.Repeat([]byte("\u0301"), 31)...)
	if _, err := pu.Write(cluster); err != nil {
		t.Fatalf("Write 63-byte cluster: %v", err)
	}
	totalOut := 0
	for range 20 {
		pu.rep.creditInput(len(pair))
		totalOut += len(pu.rep.filter(pair))
	}
	wantCap := pu.rep.byteBudgetCap() + 20*len(pair)*repBytesPerInputByte
	if totalOut > wantCap {
		t.Fatalf("forced-split UTF-8 expanded %d bytes, want <= %d", totalOut, wantCap)
	}

	// Carried bytes prepended across Writes are never double-credited.
	pc := New(Options{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = pc.Close() })
	pc.rep.cellBudget = 0
	if _, err := pc.Write([]byte("x\x1b[99")); err != nil {
		t.Fatalf("Write split prefix: %v", err)
	}
	if _, err := pc.Write([]byte("9b")); err != nil {
		t.Fatalf("Write split suffix: %v", err)
	}
	// Total raw input = 5 + 2 = 7 bytes -> 7*128 = 896 cells credited, minus 896 spent = 0.
	if pc.rep.cellBudget != 0 {
		t.Fatalf("split write should spend exact 7-byte credit (896 <= 999), left=%d", pc.rep.cellBudget)
	}
}

func TestRepLargeWriteKeepsCapsAndRulesIntact(t *testing.T) {
	t.Parallel()
	const cols, rows = 200, 60
	// A large 64 KiB write stays bounded by the burst cap per chunk while completing ordinary rules.
	pl := New(Options{Cols: cols, Rows: rows})
	t.Cleanup(func() { _ = pl.Close() })
	hostile := append([]byte("x"), bytes.Repeat([]byte("\x1b[65535b"), 65536/8)...)
	if _, err := pl.Write(hostile); err != nil {
		t.Fatalf("Write 64 KiB hostile burst: %v", err)
	}
	if pl.rep.cellBudget > pl.rep.cellBudgetCap() {
		t.Fatalf("64 KiB hostile write exceeded cellBudgetCap: %d > %d", pl.rep.cellBudget, pl.rep.cellBudgetCap())
	}
	if pl.rep.budget > pl.rep.byteBudgetCap() {
		t.Fatalf("64 KiB hostile write exceeded byteBudgetCap: %d > %d", pl.rep.budget, pl.rep.byteBudgetCap())
	}
	pl2 := New(Options{Cols: 80, Rows: 24})
	t.Cleanup(func() { _ = pl2.Close() })
	ruleLine := "-\x1b[79b\r\n"
	if _, err := pl2.Write(bytes.Repeat([]byte(ruleLine), 65536/len(ruleLine))); err != nil {
		t.Fatalf("Write 64 KiB ASCII rules: %v", err)
	}
	for y := range 23 {
		if c := pl2.emu.CellAt(79, y); c == nil || c.Content != "-" {
			t.Fatalf("64 KiB rules row %d cut short: got %v, want '-'", y, c)
		}
	}

	// Credit helper never overflows on extreme input sizes, and resize clamps downward.
	if got := creditBudget(100, int(^uint(0)>>1), 384, 500); got != 500 {
		t.Fatalf("creditBudget overflow check got %d, want 500", got)
	}
	f := newRepFilter(500 * 200)
	f.setMaxRepeat(80 * 24)
	if f.budget > f.byteBudgetCap() || f.cellBudget > f.cellBudgetCap() {
		t.Fatalf("setMaxRepeat failed to clamp budgets: byte=%d/%d cell=%d/%d",
			f.budget, f.byteBudgetCap(), f.cellBudget, f.cellBudgetCap())
	}
}

func TestRepLargeUTF8HostileWriteCapsPerChunk(t *testing.T) {
	t.Parallel()
	// Every 4 KiB chunk of a 64 KiB hostile UTF-8 write with a 63-byte cluster stays <= byteBudgetCap().
	pu := New(Options{Cols: 300, Rows: 100})
	t.Cleanup(func() { _ = pu.Close() })
	cluster := append([]byte("e"), bytes.Repeat([]byte("\u0301"), 31)...)
	pu.rep.creditInput(len(cluster))
	pu.rep.filter(cluster)
	rawUTF8 := bytes.Repeat([]byte("\x1b[65535b"), 65536/8)
	for off := 0; off < len(rawUTF8); off += writeChunkBytes {
		end := min(off+writeChunkBytes, len(rawUTF8))
		chunk := rawUTF8[off:end]
		pu.rep.creditInput(len(chunk))
		if out := pu.rep.filter(chunk); len(out) > pu.rep.byteBudgetCap() {
			t.Fatalf("chunk [%d:%d] expanded to %d bytes, want <= %d", off, end, len(out), pu.rep.byteBudgetCap())
		}
	}
}

func TestASCIIRuleBurstsFillSmallAndWidePanes(t *testing.T) {
	t.Parallel()
	// Dense 4 KiB bursts of 1-/3-/4-byte horizontal rules up to 640+ cols lose zero chars.
	for _, tc := range []struct {
		cols, rows int
	}{
		{20, 5},
		{80, 24},
		{300, 5},
		{640, 5},
		{700, 5},
	} {
		for _, rule := range []struct {
			name string
			text string
		}{
			{"1B", "-"},
			{"3B", "\u2500"},
			{"4B", "\U0001fb00"},
		} {
			line := rule.text + "\x1b[" + strconv.Itoa(tc.cols-1) + "b\r\n"
			raw := bytes.Repeat([]byte(line), 4096/len(line))
			f := newRepFilter(tc.cols * tc.rows)
			out := f.filter(raw)
			wantLineLen := tc.cols*len(rule.text) + 2
			wantLen := (4096 / len(line)) * wantLineLen
			if rule.name == "1B" {
				if !bytes.Equal(out, raw) {
					t.Fatalf("%dx%d %s burst rewritten: in=%d out=%d", tc.cols, tc.rows, rule.name, len(raw), len(out))
				}
			} else if len(out) != wantLen {
				t.Fatalf("%dx%d %s burst expanded to %d bytes, want %d", tc.cols, tc.rows, rule.name, len(out), wantLen)
			}
		}
		// Also verify end-to-end through PaneVT.Write for ASCII '-'.
		pr := New(Options{Cols: tc.cols, Rows: tc.rows})
		t.Cleanup(func() { _ = pr.Close() })
		line := "-\x1b[" + strconv.Itoa(tc.cols-1) + "b\r\n"
		if _, err := pr.Write(bytes.Repeat([]byte(line), 4096/len(line))); err != nil {
			t.Fatalf("%dx%d: Write ASCII rule burst: %v", tc.cols, tc.rows, err)
		}
		for y := range tc.rows - 1 {
			if c := pr.emu.CellAt(tc.cols-1, y); c == nil || c.Content != "-" {
				t.Fatalf("%dx%d row %d cut short: got %v, want '-'", tc.cols, tc.rows, y, c)
			}
		}
	}
}

func TestRepNonCanonicalAndDesyncBypassClamped(t *testing.T) {
	t.Parallel()
	const (
		cols, rows = 80, 24
		maxCells   = cols * rows
	)
	fullBudget := max(maxCells, minRepCellBurst)
	// C-1 non-canonical spellings executed as REP 65535 by cvt, plus C0 cmd-reset variants.
	bypassForms := []string{
		"\x1b[65535;b",
		"\x1b[65535;1b",
		"\x1b[65535;;b",
		"\x1b[65535;65535b",
		"\x1b[65535:b",
		"\x1b[65535:1b",
		"\x1b[65535\x00b",
		"\x1b[6\x005535b",
		"\x1b[65535\x7fb",
		"\x1b[65535<b",
		"\x9b65535;1b",
		"\x1b[?65535\x00b", // NUL clears '?' prefix in x/ansi
		"\x1b[65535 \x00b", // NUL clears ' ' intermediate in x/ansi
		"\x1b[65535\x02b",  // 0x02 | 'b' == 'b' in x/ansi
		"\x1b[" + string(make([]byte, 40)) + "65535b",
	}
	for _, form := range bypassForms {
		p := New(Options{Cols: cols, Rows: rows})
		t.Cleanup(func() { _ = p.Close() })
		if _, err := p.Write([]byte("x" + form)); err != nil {
			t.Fatalf("Write %q: %v", form, err)
		}
		if consumed := fullBudget - p.rep.cellBudget; consumed != maxCells {
			t.Fatalf("form %q consumed %d cells, want %d", form, consumed, maxCells)
		}
		// Repeated hostile burst drains cellBudget to 0 whenever input earns less than maxCells per REP.
		if _, err := p.Write(append([]byte("x"), bytes.Repeat([]byte(form), 500)...)); err != nil {
			t.Fatalf("Write burst %q: %v", form, err)
		}
		if len(form)*repCellsPerInputByte < maxCells && p.rep.cellBudget != 0 {
			t.Fatalf("burst %q left cellBudget=%d, want 0", form, p.rep.cellBudget)
		}
	}

	// Parser-desync prefixes immediately preceding plain ESC[65535b must still clamp inside cvt.
	for _, prefix := range []string{"\x1b", "\x1b(", "\x1b[", "\x1b[1", "\x1b]0;t", "\x1b_"} {
		p := New(Options{Cols: cols, Rows: rows})
		t.Cleanup(func() { _ = p.Close() })
		seq := prefix + "\x1b[65535b"
		if _, err := p.Write([]byte("x" + seq)); err != nil {
			t.Fatalf("Write desync %q: %v", prefix, err)
		}
		if consumed := fullBudget - p.rep.cellBudget; consumed != maxCells {
			t.Fatalf("desync prefix %q consumed %d cells, want %d", prefix, consumed, maxCells)
		}
	}
}

func TestDroppedSplitRepDoesNotSwallowNextChar(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup string
		part1 string
		part2 string
	}{
		{"8-bit CSI after RIS", "x\x1bc", "\x9b", "3bZ"},
		{"8-bit CSI after oversized cluster", "e" + string(bytes.Repeat([]byte("\u0301"), 40)), "\x9b", "3bZ"},
		{">16-byte CSI after RIS", "x\x1bc", "\x1b[" + string(bytes.Repeat([]byte("0"), 20)), "3bZ"},
		{">16-byte CSI after oversized cluster", "e" + string(bytes.Repeat([]byte("\u0301"), 40)), "\x1b[" + string(bytes.Repeat([]byte("0"), 20)), "3bZ"},
	}
	for _, tc := range cases {
		p := New(Options{Cols: 40, Rows: 10})
		t.Cleanup(func() { _ = p.Close() })
		for _, chunk := range []string{tc.setup, tc.part1, tc.part2} {
			if _, err := p.Write([]byte(chunk)); err != nil {
				t.Fatalf("%s: Write %q: %v", tc.name, chunk, err)
			}
		}
		found := false
		for y := range 10 {
			for x := range 40 {
				if c := p.emu.CellAt(x, y); c != nil && c.Content == "Z" {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("%s: trailing 'Z' was swallowed after split dropped REP", tc.name)
		}
	}
}
