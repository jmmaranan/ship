package vt_test

import (
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmmaranan/ship/vt"
)

func TestE1E2E3AndNitsRegressions(t *testing.T) {
	// E1: ESC c (RIS) must not wipe post-reset utf8Carry.
	p1 := vt.New(vt.Options{Cols: 20, Rows: 4})
	defer func() { _ = p1.Close() }()
	_, _ = p1.Write([]byte("stale\x1bcab\xe2\x94"))
	_, _ = p1.Write([]byte{0x80})
	if got := p1.LineText(0); got != "ab─" {
		t.Fatalf("E1 post-RIS utf8Carry = %q, want %q", got, "ab─")
	}

	// E2: cursor already sitting over same rune ('e' in "hello") must NOT overwrite col 1.
	p2 := vt.New(vt.Options{Cols: 20, Rows: 4})
	defer func() { _ = p2.Close() }()
	_, _ = p2.Write([]byte("hello"))
	_, _ = p2.Write([]byte("\x1b[He"))
	_, _ = p2.Write([]byte("\xcc\x81"))
	if got := p2.LineText(0); got != "e\u0301ello" {
		t.Fatalf("E2 combining accent = %q, want %q", got, "e\u0301ello")
	}

	// E2 right-edge case on 6-col screen.
	p2b := vt.New(vt.Options{Cols: 6, Rows: 4})
	defer func() { _ = p2b.Close() }()
	_, _ = p2b.Write([]byte("helloe"))
	_, _ = p2b.Write([]byte("\x1b[1;5He"))
	_, _ = p2b.Write([]byte("\xcc\x81"))
	if got := p2b.LineText(0); got != "helle\u0301e" {
		t.Fatalf("E2 edge accent = %q, want %q", got, "helle\u0301e")
	}

	// E3: Write starting inside unfinished OSC closing into ground text + incomplete UTF-8.
	p3 := vt.New(vt.Options{Cols: 20, Rows: 4})
	defer func() { _ = p3.Close() }()
	_, _ = p3.Write([]byte("\x1b]8"))
	_, _ = p3.Write([]byte(";;\x1b\\👍\xf0\x9f"))
	_, _ = p3.Write([]byte("\x91\x8d"))
	if got := p3.LineText(0); !strings.HasPrefix(got, "👍") {
		t.Fatalf("E3 split OSC->ground UTF-8 = %q, want 👍 prefix", got)
	}

	// REP nit: CSI Pn b after split emoji repeats the full joined cluster.
	p4 := vt.New(vt.Options{Cols: 20, Rows: 4})
	defer func() { _ = p4.Close() }()
	_, _ = p4.Write([]byte("e"))
	_, _ = p4.Write([]byte("\xcc\x81"))
	_, _ = p4.Write([]byte("\x1b[2b"))
	if got := p4.LineText(0); got != "e\u0301e\u0301e\u0301" {
		t.Fatalf("REP after split combining accent = %q, want %q", got, "e\u0301e\u0301e\u0301")
	}

	// Sync resize nit: held sync cluster is flushed before Resize clears sync.
	p5 := vt.New(vt.Options{Cols: 20, Rows: 4})
	defer func() { _ = p5.Close() }()
	_, _ = p5.Write([]byte("\x1b[?2026hhello─"))
	p5.Resize(25, 5)
	if got := p5.LineText(0); got != "hello─" {
		t.Fatalf("sync resize stranded cluster: got %q, want %q", got, "hello─")
	}

	// Tab right-edge nit: "\t e" landing at col cols-1 joins following combining accent at col cols-1.
	p6 := vt.New(vt.Options{Cols: 10, Rows: 4})
	defer func() { _ = p6.Close() }()
	_, _ = p6.Write([]byte("         X\r\t e"))
	_, _ = p6.Write([]byte("\xcc\x81"))
	if got := p6.LineText(0); !strings.HasSuffix(got, "e\u0301") {
		t.Fatalf("tab right-edge combining accent = %q, want trailing é", got)
	}

	// F1: bottom-row direct image survives single Write containing LF scroll + zsh prompt ED 0.
	sink := &recordingSink{nextID: 700}
	p7 := vt.New(vt.Options{Cols: 40, Rows: 24, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p7.Close() }()
	_, _ = p7.Write([]byte("\x1b[19;1H\x1b_Ga=T,f=100,i=1,c=10,r=6,C=1;AAAA\x1b\\"))
	_, _ = p7.Write([]byte("\x1b[24;1H\r\nprompt% \x1b[J"))
	if dps := p7.DirectPlacementsSnapshot(); len(dps) != 1 || dps[0].Row != 17 {
		t.Fatalf("F1 direct image lost or unshifted on LF+ED0: %+v", dps)
	}
}

func TestF2WordWrappedTranscriptNarrowingDragsSingleCopy(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: 80, Rows: 20, ScrollbackLines: 2000, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	for i := 0; i < 25; i++ {
		_, _ = fmt.Fprintf(p, "$ shell-line-%02d\r\n", i)
	}
	renderWrapped := func(width int) string {
		var b strings.Builder
		for i := 0; i < 60; i++ {
			line := fmt.Sprintf("agent-para-%02d alpha beta gamma delta epsilon zeta eta theta iota kappa", i)
			for len(line) > width {
				cut := strings.LastIndexByte(line[:width], ' ')
				if cut <= 0 {
					cut = width
				}
				b.WriteString(line[:cut] + "\r\n")
				line = strings.TrimLeft(line[cut:], " ")
			}
			b.WriteString(line + "\r\n")
		}
		return b.String()
	}
	_, _ = p.Write([]byte(renderWrapped(80)))
	for _, w := range []int{72, 64, 56, 48, 40, 50} {
		now = now.Add(20 * time.Millisecond)
		p.Resize(w, 20)
		_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + renderWrapped(w)))
	}
	all := p.DumpPlainText()
	for i := 0; i < 25; i++ {
		tok := fmt.Sprintf("$ shell-line-%02d", i)
		if c := strings.Count(all, tok); c != 1 {
			t.Fatalf("F2 shell line %q count = %d, want 1", tok, c)
		}
	}
	for i := 0; i < 60; i++ {
		tok := fmt.Sprintf("agent-para-%02d", i)
		if c := strings.Count(all, tok); c != 1 {
			t.Fatalf("F2 transcript entry %q count = %d, want 1", tok, c)
		}
	}
}

func generateRandomFuzzStream(rng *rand.Rand) []byte {
	tokens := []string{
		"abc", "hello", "─", "界", "e\xcc\x81", "1\xef\xb8\x8f\xe2\x83\xa3",
		"🇺🇸", "👍🏽", "👨\u200d👩\u200d👧", "\U0010eeee\u0305\u030d",
		"\r\n", "\x1b[31m", "\x1b[0m", "\x1b[1;1H", "\x1b[2;3H", "\x1b[He",
		"\x1b]0;title\x07", "\x1b]8;;https://example.com\x1b\\lnk\x1b]8;;\x1b\\",
		"\x1b[2b", "\x1b[?2026h", "\x1b[?2026l",
		"\x1bc", "\x18\x1b[!p\x1b[2J\x1b[Hok\x1b[?9001l",
		"\x1b_Ga=T,f=100,i=1,c=2,r=2,C=1;AAAA\x1b\\",
	}
	var b strings.Builder
	n := 4 + rng.Intn(12)
	for i := 0; i < n; i++ {
		b.WriteString(tokens[rng.Intn(len(tokens))])
	}
	return []byte(b.String())
}

type fuzzSnap struct {
	text   string
	curX   int
	curY   int
	direct []vt.DirectPlacement
}

func runFuzzChunks(chunks [][]byte) fuzzSnap {
	sink := &recordingSink{nextID: 500}
	p := vt.New(vt.Options{Cols: 24, Rows: 8, ScrollbackLines: 200, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()
	for _, ch := range chunks {
		n, err := p.Write(ch)
		if err != nil || n != len(ch) {
			panic(fmt.Sprintf("Write(%d) = (%d,%v)", len(ch), n, err))
		}
	}
	_ = p.FlushSync()
	var s fuzzSnap
	s.text = p.DumpPlainText()
	p.WithViewportRead(func(v *vt.ViewportView) {
		s.curX = v.Cursor.X
		s.curY = v.Cursor.Y
	})
	s.direct = p.DirectPlacementsSnapshot()
	return s
}

func assertFuzzSnapEqual(t *testing.T, label string, got, want *fuzzSnap) {
	t.Helper()
	if got.text != want.text {
		t.Fatalf("%s text mismatch:\n got=%q\nwant=%q", label, got.text, want.text)
	}
	if got.curX != want.curX || got.curY != want.curY {
		t.Fatalf("%s cursor mismatch: got=(%d,%d) want=(%d,%d)", label, got.curX, got.curY, want.curX, want.curY)
	}
	if !reflect.DeepEqual(got.direct, want.direct) {
		t.Fatalf("%s direct mismatch:\n got=%+v\nwant=%+v", label, got.direct, want.direct)
	}
}

func TestRandomStreamTwoAndThreeWayCutsMatchUncut(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225)) //nolint:gosec // G404: deterministic test PRNG
	for sIdx := 0; sIdx < 500; sIdx++ {
		raw := generateRandomFuzzStream(rng)
		if len(raw) < 3 {
			continue
		}
		want := runFuzzChunks([][]byte{raw})
		// 10 random 2-way cuts.
		for k := 0; k < 10; k++ {
			c1 := 1 + rng.Intn(len(raw)-1)
			got := runFuzzChunks([][]byte{raw[:c1], raw[c1:]})
			assertFuzzSnapEqual(t, fmt.Sprintf("stream=%d 2way=%d raw=%q", sIdx, c1, string(raw)), &got, &want)
		}
		// 10 random 3-way cuts.
		for k := 0; k < 10; k++ {
			c1 := 1 + rng.Intn(len(raw)-2)
			c2 := c1 + 1 + rng.Intn(len(raw)-c1-1)
			got := runFuzzChunks([][]byte{raw[:c1], raw[c1:c2], raw[c2:]})
			assertFuzzSnapEqual(t, fmt.Sprintf("stream=%d 3way=(%d,%d) raw=%q", sIdx, c1, c2, string(raw)), &got, &want)
		}
		// 1-byte streaming on first 100 streams (keeps runtime crisp under -race).
		if sIdx < 100 {
			ones := make([][]byte, len(raw))
			for i := range raw {
				ones[i] = raw[i : i+1]
			}
			got1 := runFuzzChunks(ones)
			assertFuzzSnapEqual(t, fmt.Sprintf("stream=%d 1byte raw=%q", sIdx, string(raw)), &got1, &want)
		}
	}
}

func runSingleMixedDragTrial(t *testing.T, rng *rand.Rand, trial int) {
	t.Helper()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{
		Cols:            30 + rng.Intn(60),
		Rows:            8 + rng.Intn(20),
		ScrollbackLines: 2000,
		Now:             func() time.Time { return now },
	})
	defer func() { _ = p.Close() }()

	const nLines = 48
	uniq := make([]string, nLines)
	tokens := make([]string, nLines)
	var full strings.Builder
	var rewrap strings.Builder
	for i := 0; i < nLines; i++ {
		tok := fmt.Sprintf("UNIQ_%04d_%02d", trial, i)
		tokens[i] = tok
		if i%3 == 0 {
			uniq[i] = fmt.Sprintf("2026-12-25 18:00:%02d %s %s", i%60, tok, strings.Repeat("w", 30+rng.Intn(40)))
		} else {
			uniq[i] = fmt.Sprintf("2026-12-25 18:00:%02d %s", i%60, tok)
		}
		full.WriteString(uniq[i] + "\r\n")
		rewrap.WriteString("[rewrapped] " + uniq[i] + "\r\n")
	}
	full.WriteString("prompt> ")
	rewrap.WriteString("prompt> ")
	_, _ = p.Write([]byte(full.String()))

	steps := 2 + rng.Intn(6)
	for s := 0; s < steps; s++ {
		now = now.Add(time.Duration(10+rng.Intn(60)) * time.Millisecond)
		p.Resize(25+rng.Intn(76), 8+rng.Intn(23))
		applyMixedDragRedraw(rng, p, uniq, full.String(), rewrap.String())
	}
	p.Resize(120, 30)
	all := p.DumpPlainText()
	for i, tok := range tokens {
		if !strings.Contains(all, tok) {
			t.Fatalf("trial %d lost unique token %d (%s); search=%d", trial, i, tok, len(p.Search(tok)))
		}
	}
}

func applyMixedDragRedraw(rng *rand.Rand, p *vt.PaneVT, uniq []string, full, rewrap string) {
	switch rng.Intn(6) {
	case 0:
		_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[Hprompt> "))
	case 1:
		_, _ = p.Write([]byte("\x1b[3J\x1b[2J\x1b[Hprompt> "))
	case 2:
		_, _ = p.Write([]byte("\x1b[H\x1b[0Jprompt> "))
	case 3:
		// Partial viewport-tail redraw (including 60%-85% of history!).
		k := 5 + rng.Intn(len(uniq)-5)
		var vp strings.Builder
		vp.WriteString("\x1b[2J\x1b[3J\x1b[H")
		for i := len(uniq) - k; i < len(uniq); i++ {
			vp.WriteString(uniq[i] + "\r\n")
		}
		vp.WriteString("prompt> ")
		_, _ = p.Write([]byte(vp.String()))
	case 4:
		_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + full))
	case 5:
		_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + rewrap))
	}
}

func TestMixedRedrawWrappedDragsZeroLineLoss(t *testing.T) {
	const (
		trials   = 1000
		baseSeed = int64(998877)
	)
	workers := min(runtime.GOMAXPROCS(0), 8)
	if workers < 1 {
		workers = 1
	}
	jobs := make(chan int, trials)
	for trial := 0; trial < trials; trial++ {
		jobs <- trial
	}
	close(jobs)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for trial := range jobs {
				rng := rand.New(rand.NewSource(baseSeed + int64(trial)*7919)) //nolint:gosec // G404: deterministic test PRNG
				runSingleMixedDragTrial(t, rng, trial)
			}
		}()
	}
	wg.Wait()
}

func runColoredEdgeState(cols int, parts ...string) string {
	p := vt.New(vt.Options{Cols: cols, Rows: 4})
	defer func() { _ = p.Close() }()
	for _, x := range parts {
		_, _ = p.Write([]byte(x))
	}
	var cur string
	p.WithViewportRead(func(v *vt.ViewportView) {
		cur = fmt.Sprintf("(%d,%d)", v.Cursor.X, v.Cursor.Y)
	})
	return p.DumpPlainText() + cur
}

func TestG2ColoredRightEdgeSplitClusters(t *testing.T) {
	clusters := []string{"e\u0301", "\U0001F44D\U0001F3FD", "\U0001F1FA\U0001F1F8", "\u26a0\ufe0f", "\U0010EEEE\u0305\u030d"}
	prefixes := map[string]string{
		"plain":         "%s",
		"colour_first":  "\x1b[31m%s",
		"colour_mid":    "ab\x1b[31m%s",
		"cursor_colour": "\x1b[2;1H\x1b[31m%s",
		"link_first":    "\x1b]8;;http://x\x1b\\%s",
		"cr":            "zzzzzz\r%s",
		"tab":           "\t%s",
	}
	for _, c := range clusters {
		for n := 0; n <= 12; n++ {
			pad := strings.Repeat("x", n)
			for name, pre := range prefixes {
				s := fmt.Sprintf(pre, pad)
				want := runColoredEdgeState(12, s+c+"Z")
				for i := 1; i < len(c); i++ {
					if got := runColoredEdgeState(12, s+c[:i], c[i:]+"Z"); got != want {
						t.Fatalf("G2 %s n=%d cluster=%x cut=%d:\n got=%q\nwant=%q", name, n, []rune(c), i, got, want)
					}
				}
			}
		}
	}
}

func hardWrapWithIndent(ls []string, w int) string {
	var b strings.Builder
	for _, x := range ls {
		for len(x) > w-2 {
			cut := strings.LastIndex(x[:w-2], " ")
			if cut <= 2 {
				break
			}
			b.WriteString(x[:cut] + "\r\n")
			x = "  " + x[cut+1:]
		}
		b.WriteString(x + "\r\n")
	}
	return b.String()
}

func TestG1ServiceLogSharedPrefixDragsZeroLoss(t *testing.T) {
	styles := []struct {
		name string
		mk   func(*rand.Rand, int) string
	}{
		{"shared_long_prefix", func(_ *rand.Rand, i int) string {
			return fmt.Sprintf("INFO com.example.service.Handler request processed ok id=ln%03dq", i)
		}},
		{"shared_prefix_tail", func(r *rand.Rand, i int) string {
			return fmt.Sprintf("INFO com.example.service.Handler request processed ok id=ln%03dq took %d ms on worker %d", i, r.Intn(900), r.Intn(9))
		}},
		{"prefix_of_longer", func(_ *rand.Rand, i int) string {
			return "agent finished step and wrote the output file" + strings.Repeat(" then more", i%4) + fmt.Sprintf(" ln%03dq", i)
		}},
	}
	for _, st := range styles {
		t.Run(st.name, func(t *testing.T) {
			rng := rand.New(rand.NewSource(4242)) //nolint:gosec // G404: deterministic test PRNG
			for k := 0; k < 250; k++ {
				runServiceLogDragTrial(t, rng, st.mk, k)
			}
		})
	}
}

func runServiceLogDragTrial(t *testing.T, rng *rand.Rand, mk func(*rand.Rand, int) string, trial int) {
	t.Helper()
	now := time.Unix(1000, 0)
	n := 20 + rng.Intn(70)
	p := vt.New(vt.Options{Cols: 50 + rng.Intn(60), Rows: 12 + rng.Intn(20), ScrollbackLines: 10000, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()
	ls := make([]string, n)
	for i := range ls {
		ls[i] = mk(rng, i)
	}
	join := func(rows []string) string { return strings.Join(rows, "\r\n") + "\r\n" }
	_, _ = p.Write([]byte(join(ls) + "> "))
	for s := 0; s < 1+rng.Intn(5); s++ {
		w := 40 + rng.Intn(75)
		p.ResizeWithFreeze(w, 8+rng.Intn(28))
		now = now.Add(time.Duration(10+rng.Intn(80)) * time.Millisecond)
		tail := ls[max(0, n-10-rng.Intn(40)):]
		switch rng.Intn(6) {
		case 0:
			_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H> "))
		case 1:
			_, _ = p.Write([]byte("\x1b[3J\x1b[2J\x1b[H> "))
		case 2:
			_, _ = p.Write([]byte("\x1b[H\x1b[J> "))
		case 3:
			_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + join(tail) + "> "))
		case 4:
			_, _ = p.Write([]byte("\x1b[?2026h\x1b[2J\x1b[3J\x1b[H" + hardWrapWithIndent(tail, w) + "> \x1b[?2026l"))
		case 5:
			_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + hardWrapWithIndent(ls, w) + "> "))
		}
	}
	var b strings.Builder
	for i := 0; i < p.TotalLines(); i++ {
		b.WriteString(p.LineText(i))
	}
	all := strings.ReplaceAll(b.String(), " ", "")
	for i := 0; i < n; i++ {
		if !strings.Contains(all, fmt.Sprintf("ln%03dq", i)) {
			t.Fatalf("G1 trial %d lost ln%03dq", trial, i)
		}
	}
}
