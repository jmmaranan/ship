package vt_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship/vt"
)

func newGuardPane(cols, rows, sb int) (pane *vt.PaneVT, advance func(time.Duration)) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	p := vt.New(vt.Options{Cols: cols, Rows: rows, ScrollbackLines: sb, Now: func() time.Time { return now }})
	p.DrainReplies(func([]byte) {})
	return p, func(d time.Duration) { now = now.Add(d) }
}

func collectPaneLines(p *vt.PaneVT) []string {
	total := p.TotalLines()
	out := make([]string, total)
	for i := 0; i < total; i++ {
		out[i] = p.LineText(i)
	}
	return out
}

func countLinesContaining(lines []string, needle string) int {
	n := 0
	for _, ln := range lines {
		if strings.Contains(ln, needle) {
			n++
		}
	}
	return n
}

func populateConv(p *vt.PaneVT, turns int) {
	var b strings.Builder
	for i := 1; i <= turns; i++ {
		fmt.Fprintf(&b, "turn-%03d conversation line with payload alpha-%03d\r\n", i, i)
	}
	b.WriteString("prompt-line-1: > \r\nprompt-line-2: model=kiro-default")
	_, _ = p.Write([]byte(b.String()))
}

func buildConvRedraw(turns int, prefix string) string {
	var b strings.Builder
	for i := 1; i <= turns; i++ {
		fmt.Fprintf(&b, "%sturn-%03d conversation line with payload alpha-%03d\r\n", prefix, i, i)
	}
	b.WriteString("prompt-line-1: > \r\nprompt-line-2: model=agy")
	return b.String()
}

func TestV1GuardED3ClippedRedrawMatrix(t *testing.T) {
	cases := []struct {
		name             string
		ic, ir, nc, nr   int
		clearSeq, redraw string
		splitED          bool
		wantTurns        []int
	}{
		{"width_shrink_2J_3J", 80, 20, 55, 20, "\x1b[2J\x1b[3J\x1b[H", "prompt-line-1: > \r\nprompt-line-2: model=kiro-default", false, []int{1, 20, 50, 60}},
		{"width_grow_2J_3J", 55, 20, 100, 20, "\x1b[2J\x1b[3J\x1b[H", "prompt-line-1: > \r\nprompt-line-2: model=kiro-default", false, []int{1, 20, 50, 60}},
		{"height_shrink_clipped_tail", 80, 20, 80, 10, "\x1b[2J\x1b[3J\x1b[H", "turn-058 conversation line with payload alpha-058\r\nturn-059 conversation line with payload alpha-059\r\nturn-060 conversation line with payload alpha-060\r\nprompt-line-1: > \r\nprompt-line-2: model=kiro-default", false, []int{1, 20, 57, 58, 59, 60}},
		{"height_grow_2J_3J", 80, 12, 80, 30, "\x1b[2J\x1b[3J\x1b[H", "prompt-line-1: > \r\nprompt-line-2: model=kiro-default", false, []int{1, 20, 50, 60}},
		{"reversed_3J_2J", 80, 20, 60, 20, "\x1b[3J\x1b[2J\x1b[H", "prompt-line-1: > \r\nprompt-line-2: model=kiro-default", false, []int{1, 20, 50, 60}},
		{"split_2J_then_3J", 80, 20, 60, 20, "", "prompt-line-1: > \r\nprompt-line-2: model=kiro-default", true, []int{1, 20, 50, 60}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, adv := newGuardPane(tc.ic, tc.ir, 500)
			defer func() { _ = p.Close() }()
			populateConv(p, 60)
			p.Resize(tc.nc, tc.nr)
			adv(15 * time.Millisecond)
			if tc.splitED {
				_, _ = p.Write([]byte("\x1b[2J"))
				adv(5 * time.Millisecond)
				_, _ = p.Write([]byte("\x1b[3J\x1b[H" + tc.redraw))
			} else {
				_, _ = p.Write([]byte(tc.clearSeq + tc.redraw))
			}
			all := collectPaneLines(p)
			for _, turn := range tc.wantTurns {
				m := fmt.Sprintf("turn-%03d", turn)
				if c := countLinesContaining(all, m); c != 1 {
					t.Fatalf("%q count=%d, want 1", m, c)
				}
			}
			if c := countLinesContaining(all, "prompt-line-1:"); c != 1 {
				t.Fatalf("prompt-line-1 count=%d, want 1", c)
			}
		})
	}
}

func TestV1GuardFullHistoryAndShortWidened(t *testing.T) {
	t.Run("mode2026_full_redraw", func(t *testing.T) {
		assertFullRedrawTurns(t, 80, 20, 65, 20, false, "")
	})
	t.Run("two_stage_collapse_then_full_redraw", func(t *testing.T) {
		assertFullRedrawTurns(t, 80, 20, 65, 20, true, "")
	})
	t.Run("reformatted_full_redraw", func(t *testing.T) {
		assertFullRedrawTurns(t, 80, 20, 70, 20, false, "[rewrapped] ")
	})
	t.Run("short_session_widened_3J_2J", func(t *testing.T) {
		p, adv := newGuardPane(40, 12, 500)
		defer func() { _ = p.Close() }()
		populateConv(p, 14)
		p.Resize(100, 30)
		if p.ScrollbackLen() != 0 {
			t.Fatalf("expected all rows pulled onto tall screen, got %d", p.ScrollbackLen())
		}
		adv(10 * time.Millisecond)
		_, _ = p.Write([]byte("\x1b[3J\x1b[2J\x1b[H" + buildConvRedraw(14, "")))
		if p.ScrollbackLen() != 0 {
			t.Fatalf("expected ScrollbackLen()==0 after widened 3J+2J full redraw, got %d", p.ScrollbackLen())
		}
		if c := countLinesContaining(collectPaneLines(p), "turn-001"); c != 1 {
			t.Fatalf("turn-001 count=%d, want 1", c)
		}
	})
}

func assertFullRedrawTurns(t *testing.T, ic, ir, nc, nr int, twoStage bool, prefix string) {
	t.Helper()
	p, adv := newGuardPane(ic, ir, 500)
	defer func() { _ = p.Close() }()
	populateConv(p, 60)
	p.ResizeWithFreeze(nc, nr)
	adv(15 * time.Millisecond)
	if twoStage {
		_, _ = p.Write([]byte("\x1b[?2026h\x1b[H\x1b[0Jprompt-line-1: > \r\nprompt-line-2: model=agy\x1b[?2026l"))
		adv(935 * time.Millisecond)
	}
	_, _ = p.Write([]byte("\x1b[?2026h\x1b[2J\x1b[3J\x1b[H" + buildConvRedraw(60, prefix) + "\x1b[?2026l"))
	all := collectPaneLines(p)
	for _, turn := range []int{1, 20, 40, 60} {
		if c := countLinesContaining(all, fmt.Sprintf("turn-%03d", turn)); c != 1 {
			t.Fatalf("turn-%03d count=%d, want 1", turn, c)
		}
	}
}

func TestV1GuardCUPHomeED0AndCursorUpAndShell(t *testing.T) {
	t.Run("cup_home_ed0_after_grow", func(t *testing.T) {
		p, adv := newGuardPane(80, 10, 500)
		defer func() { _ = p.Close() }()
		populateConv(p, 20)
		p.Resize(80, 30)
		adv(10 * time.Millisecond)
		_, _ = p.Write([]byte("\x1b[1;1H\x1b[0Jprompt-line-1: > \r\nprompt-line-2: model=kiro-default"))
		if p.ScrollbackLen() < 20 {
			t.Fatalf("expected 20 preserved turns after H+0J, got %d", p.ScrollbackLen())
		}
		all := collectPaneLines(p)
		for _, turn := range []int{1, 10, 20} {
			if c := countLinesContaining(all, fmt.Sprintf("turn-%03d", turn)); c != 1 {
				t.Fatalf("turn-%03d count=%d, want 1", turn, c)
			}
		}
	})

	t.Run("cursor_up_ed0_after_shrink", func(t *testing.T) {
		p, adv := newGuardPane(80, 20, 500)
		defer func() { _ = p.Close() }()
		populateConv(p, 40)
		p.Resize(80, 8)
		adv(10 * time.Millisecond)
		_, _ = p.Write([]byte("\x1b[12A\r\x1b[0Jprompt-line-1: > \r\nprompt-line-2: model=kiro-default"))
		all := collectPaneLines(p)
		for _, turn := range []int{1, 35, 40} {
			if c := countLinesContaining(all, fmt.Sprintf("turn-%03d", turn)); c != 1 {
				t.Fatalf("turn-%03d count=%d, want 1", turn, c)
			}
		}
	})

	t.Run("mid_screen_shell_ed0_untouched", func(t *testing.T) {
		p, adv := newGuardPane(80, 12, 500)
		defer func() { _ = p.Close() }()
		populateConv(p, 20)
		p.Resize(70, 12)
		sbBefore := p.ScrollbackLen()
		adv(10 * time.Millisecond)
		_, _ = p.Write([]byte("\x1b[1A\r\x1b[0Jprompt-line-1: > \r\nprompt-line-2: model=zsh"))
		if p.ScrollbackLen() != sbBefore {
			t.Fatalf("mid-screen shell ED 0 modified scrollback: got %d, want %d", p.ScrollbackLen(), sbBefore)
		}
	})
}

func TestV1GuardSixDrags(t *testing.T) {
	p, adv := newGuardPane(100, 20, 1000)
	defer func() { _ = p.Close() }()
	populateConv(p, 50)
	for _, w := range []int{88, 76, 64, 52, 70, 96} {
		p.Resize(w, 20)
		adv(40 * time.Millisecond)
		_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[Hprompt-line-1: > \r\nprompt-line-2: model=kiro-default"))
	}
	all := collectPaneLines(p)
	for _, turn := range []int{1, 10, 25, 40, 50} {
		if c := countLinesContaining(all, fmt.Sprintf("turn-%03d", turn)); c != 1 {
			t.Fatalf("after 6 drags turn-%03d count=%d, want 1", turn, c)
		}
	}
}

func TestV1GuardChangedPromptBorders(t *testing.T) {
	p, adv := newGuardPane(80, 16, 500)
	defer func() { _ = p.Close() }()
	var init strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&init, "turn-%03d conversation text\r\n", i)
	}
	init.WriteString("╭──────────────────────────────╮\r\n│ > ask kiro                   │\r\n╰──────────────────────────────╯")
	_, _ = p.Write([]byte(init.String()))
	p.Resize(55, 16)
	adv(15 * time.Millisecond)
	var redraw strings.Builder
	redraw.WriteString("\x1b[2J\x1b[3J\x1b[H")
	for i := 36; i <= 40; i++ {
		fmt.Fprintf(&redraw, "turn-%03d conversation text\r\n", i)
	}
	redraw.WriteString("╭──────────────────╮\r\n│ > ask kiro       │\r\n╰──────────────────╯")
	_, _ = p.Write([]byte(redraw.String()))
	all := collectPaneLines(p)
	for _, turn := range []int{1, 20, 35, 36, 40} {
		if c := countLinesContaining(all, fmt.Sprintf("turn-%03d", turn)); c != 1 {
			t.Fatalf("changed border turn-%03d count=%d, want 1", turn, c)
		}
	}
}

func TestV1GuardCascadeBypassAndFlushSync(t *testing.T) {
	p, adv := newGuardPane(80, 20, 500)
	defer func() { _ = p.Close() }()
	var init strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&init, "unique-header-%02d\r\n", i)
	}
	const retry = "retrying connection to upstream server"
	for i := 0; i < 80; i++ {
		init.WriteString(retry + "\r\n")
	}
	init.WriteString("prompt> ")
	_, _ = p.Write([]byte(init.String()))
	p.Resize(70, 20)
	adv(10 * time.Millisecond)
	_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[H" + strings.Repeat(retry+"\r\n", 19) + "prompt> "))
	if got := countLinesContaining(collectPaneLines(p), retry); got != 80 {
		t.Fatalf("after clipped redraw retry count=%d, want 80", got)
	}
	for i := 0; i < 6; i++ {
		adv(100 * time.Millisecond)
		_, _ = p.Write([]byte("."))
		if got := countLinesContaining(collectPaneLines(p), retry); got != 80 {
			t.Fatalf("tick %d retry count=%d, want 80", i+1, got)
		}
	}

	p2, adv2 := newGuardPane(80, 12, 200)
	defer func() { _ = p2.Close() }()
	populateConv(p2, 40)
	p2.Resize(60, 12)
	adv2(10 * time.Millisecond)
	_, _ = p2.Write([]byte("\x18\x1b[!p\x1b[2J\x1b[3J\x1b[HREPLACED_FRESH\x1b[?9001l"))
	if p2.ScrollbackLen() != 0 {
		t.Fatalf("replacement paint should clear scrollback, got %d", p2.ScrollbackLen())
	}
	populateConv(p2, 40)
	_ = p2.CountMatches("turn-001")
	cgBefore := p2.ContentGen()
	p2.Resize(65, 12)
	adv2(10 * time.Millisecond)
	_, _ = p2.Write([]byte("\x1b[?2026h\x1b[2J\x1b[3J\x1b[Hprompt-line-1: > \r\nprompt-line-2: model=kiro-default"))
	adv2(1100 * time.Millisecond)
	if !p2.FlushSync() || p2.ContentGen() <= cgBefore {
		t.Fatalf("expected FlushSync() == true and ContentGen bumped")
	}
	if c := p2.CountMatches("prompt-line-1:"); c != 1 {
		t.Fatalf("after FlushSync search prompt-line-1 count=%d, want 1", c)
	}
}

func TestV1GuardExplicitAndAltED3(t *testing.T) {
	p, adv := newGuardPane(80, 16, 500)
	defer func() { _ = p.Close() }()
	populateConv(p, 50)
	p.Resize(60, 16)
	adv(15 * time.Millisecond)
	_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[Hprompt-line-1: > \r\nprompt-line-2: model=kiro-default"))
	adv(1600 * time.Millisecond)
	p.ScrollBy(10)
	_, _ = p.Write([]byte("\x1b[3J"))
	if p.ScrollbackLen() != 0 || p.ScrollOffset() != 0 {
		t.Fatalf("explicit 3J after window: sb=%d offset=%d, want 0/0", p.ScrollbackLen(), p.ScrollOffset())
	}
	populateConv(p, 50)
	p.Resize(60, 16)
	adv(10 * time.Millisecond)
	_, _ = p.Write([]byte("\x1b[?1049h\x1b[3J\x1b[?1049l"))
	if p.ScrollbackLen() != 0 {
		t.Fatalf("alt-screen 3J should clear scrollback, got %d", p.ScrollbackLen())
	}
}

func TestV1GuardClippedPlus90AndFullRing(t *testing.T) {
	p, adv := newGuardPane(80, 20, 500)
	defer func() { _ = p.Close() }()
	populateConv(p, 60)
	p.ScrollBy(20)
	p.Resize(65, 20)
	adv(10 * time.Millisecond)
	_, _ = p.Write([]byte("\x1b[2J\x1b[3J\x1b[Hprompt-line-1: > \r\nprompt-line-2: model=kiro-default"))
	if p.ScrollOffset() <= 0 || p.ScrollOffset() > p.ScrollbackLen() {
		t.Fatalf("invalid scroll offset %d / %d", p.ScrollOffset(), p.ScrollbackLen())
	}
	adv(150 * time.Millisecond)
	var resp strings.Builder
	resp.WriteString("\r\n")
	for i := 1; i <= 90; i++ {
		fmt.Fprintf(&resp, "new-response-line-%03d generated after resize\r\n", i)
	}
	_, _ = p.Write([]byte(resp.String()))
	all := collectPaneLines(p)
	for _, want := range []string{"turn-001", "turn-030", "turn-060", "new-response-line-001", "new-response-line-090"} {
		if c := countLinesContaining(all, want); c != 1 {
			t.Fatalf("%q count=%d, want 1", want, c)
		}
	}

	pFull, advFull := newGuardPane(80, 12, 40)
	defer func() { _ = pFull.Close() }()
	populateConv(pFull, 80)
	pFull.Resize(70, 12)
	advFull(10 * time.Millisecond)
	_, _ = pFull.Write([]byte("\x1b[?2026h\x1b[H\x1b[0Jprompt-line-1: > \r\nprompt-line-2: model=agy\x1b[?2026l"))
	advFull(500 * time.Millisecond)
	_, _ = pFull.Write([]byte("\x1b[?2026h\x1b[2J\x1b[3J\x1b[H" + buildConvRedraw(80, "") + "\x1b[?2026l"))
	if c := countLinesContaining(collectPaneLines(pFull), "turn-080"); c != 1 {
		t.Fatalf("full-capacity turn-080 count=%d, want 1", c)
	}
}

func TestV1GuardBareED3AndSoftWrapRoundTrip(t *testing.T) {
	p2, adv2 := newGuardPane(80, 16, 500)
	defer func() { _ = p2.Close() }()
	populateConv(p2, 24)
	p2.Resize(70, 16)
	adv2(10 * time.Millisecond)
	_, _ = p2.Write([]byte("\x1b[3J"))
	adv2(40 * time.Millisecond)
	_, _ = p2.Write([]byte("\r\nnew-1\r\nnew-2\r\nnew-3\r\nnew-4\r\nnew-5\r\nnew-6\r\nnew-7\r\nnew-8"))
	for _, want := range []string{"turn-001", "turn-024", "new-8"} {
		if c := countLinesContaining(collectPaneLines(p2), want); c != 1 {
			t.Fatalf("bare ED 3 %q count=%d, want 1", want, c)
		}
	}

	p3, adv3 := newGuardPane(60, 10, 500)
	defer func() { _ = p3.Close() }()
	longLine := "LONG_WRAPPED_ENTRY alpha beta gamma delta epsilon zeta eta theta iota kappa lambda"
	_, _ = p3.Write([]byte(longLine + "\r\n"))
	populateConv(p3, 20)
	p3.Resize(40, 10)
	adv3(15 * time.Millisecond)
	_, _ = p3.Write([]byte("\x1b[2J\x1b[3J\x1b[Hprompt-line-1: > \r\nprompt-line-2: model=kiro-default"))
	adv3(50 * time.Millisecond)
	p3.Resize(120, 10)
	if !strings.Contains(p3.DumpPlainText(), longLine) {
		t.Fatalf("soft-wrapped line lost unwrap fidelity across widen")
	}
}
