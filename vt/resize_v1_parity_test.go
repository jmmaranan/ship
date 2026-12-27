package vt

import (
	"fmt"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

func renderPaneToString(p *PaneVT, w, h int) string {
	buf := uv.NewScreenBuffer(w, h)
	p.Blit(&buf, uv.Rect(0, 0, w, h), BlitOptions{})
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := buf.CellAt(x, y)
			if c == nil || c.IsZero() {
				b.WriteByte(' ')
				continue
			}
			if c.Width == 0 {
				continue
			}
			b.WriteString(c.Content)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestResizeV1PendingTargetUnfreezesImmediatelyAtTargetSize(t *testing.T) {
	now := time.Date(2026, 12, 26, 22, 0, 0, 0, time.UTC)
	p := New(Options{Cols: 80, Rows: 24, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	for i := 1; i <= 20; i++ {
		_, _ = fmt.Fprintf(p, "initial-line-%02d\r\n", i)
	}

	// Same-size FreezeForPendingResize must not arm pendingTarget.
	p.FreezeForPendingResize(80, 24)
	if p.freeze.pendingTarget {
		t.Fatal("same-size FreezeForPendingResize must not arm pendingTarget")
	}
	p.UnfreezeViewport()

	// Different target size arms pendingTarget, then ResizeWithFreeze clears it and
	// post-resize Write unfreezes immediately (t+1ms, well before 250ms!).
	p.FreezeForPendingResize(60, 24)
	if !p.IsFrozen() || !p.freeze.pendingTarget {
		t.Fatalf("expected frozen pendingTarget, frozen=%v pending=%v", p.IsFrozen(), p.freeze.pendingTarget)
	}
	p.ResizeWithFreeze(60, 24)
	if p.freeze.pendingTarget {
		t.Fatal("ResizeWithFreeze at target size must clear pendingTarget")
	}
	now = now.Add(time.Millisecond)
	var b strings.Builder
	for i := 1; i <= 15; i++ {
		fmt.Fprintf(&b, "post-resize-line-%02d\r\n", i)
	}
	_, _ = p.Write([]byte(b.String()))
	if p.IsFrozen() {
		t.Fatal("pendingTarget stalled after reaching target size + receiving dense post-resize output")
	}
}

func TestResizeV1MultiStepDragPreservesCollapseHoldSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 26, 22, 0, 0, 0, time.UTC)
	p := New(Options{Cols: 80, Rows: 24, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	for i := 1; i <= 20; i++ {
		_, _ = fmt.Fprintf(p, "transcript-row-%02d-dense-content\r\n", i)
	}

	// Step 1: resize to 70 cols, then Ink/React clears screen and prints 1-line prompt.
	p.FreezeForResize()
	p.ResizeWithFreeze(70, 24)
	now = now.Add(20 * time.Millisecond)
	_, _ = p.Write([]byte("\x1b[2J\x1b[H> "))
	if !p.IsCollapseHolding() {
		t.Fatal("expected collapseHold after CSI 2J + 1-line prompt")
	}
	snap1 := renderPaneToString(p, 70, 24)
	if !strings.Contains(snap1, "transcript-row-10") {
		t.Fatalf("step 1 collapseHold must preserve pre-collapse snapshot:\n%s", snap1)
	}

	// Step 2 & 3: continued window drag while live screen is still collapsed must NOT overwrite snapshot.
	for _, cols := range []int{60, 50} {
		now = now.Add(20 * time.Millisecond)
		p.FreezeForResize()
		p.ResizeWithFreeze(cols, 24)
		if !p.IsCollapseHolding() {
			t.Fatalf("step cols=%d dropped collapseHold prematurely", cols)
		}
		if p.freeze.priorTextRows < denseRowThreshold {
			t.Fatalf("step cols=%d clobbered priorTextRows=%d", cols, p.freeze.priorTextRows)
		}
		got := renderPaneToString(p, cols, 24)
		if !strings.Contains(got, "transcript-row-10") {
			t.Fatalf("step cols=%d overwrote good pre-collapse snapshot:\n%s", cols, got)
		}
	}

	// Final full re-wrapped transcript arrives -> releases collapseHold cleanly.
	now = now.Add(40 * time.Millisecond)
	var full strings.Builder
	full.WriteString("\x1b[H")
	for i := 1; i <= 15; i++ {
		fmt.Fprintf(&full, "rewrapped-row-%02d\r\n", i)
	}
	_, _ = p.Write([]byte(full.String()))
	if p.IsFrozen() || p.IsCollapseHolding() {
		t.Fatalf("expected freeze released after dense rewrap: frozen=%v collapse=%v", p.IsFrozen(), p.IsCollapseHolding())
	}
	final := renderPaneToString(p, 50, 24)
	if !strings.Contains(final, "rewrapped-row-10") {
		t.Fatalf("final render missing rewrapped transcript:\n%s", final)
	}
}

func TestResizeV1PrimaryScreenSoftWrapReflowAndScrollOffsetAnchor(t *testing.T) {
	p := New(Options{Cols: 80, Rows: 10})
	defer func() { _ = p.Close() }()

	for i := 1; i <= 20; i++ {
		_, _ = fmt.Fprintf(p, "LINE-%02d-%s\r\n", i, strings.Repeat("x", 60))
	}
	p.ScrollBy(5)
	if p.ScrollOffset() == 0 {
		t.Fatal("expected non-zero scroll offset before resize")
	}

	// Narrow -> wide -> narrow reflow preserves all lines and maintains anchored scrollback.
	for _, cols := range []int{40, 80, 50} {
		p.Resize(cols, 10)
		if p.ScrollOffset() == 0 {
			t.Fatalf("scroll offset lost after resize to %d cols", cols)
		}
		dump := p.DumpPlainText()
		for _, marker := range []string{"LINE-01-", "LINE-10-", "LINE-20-"} {
			if !strings.Contains(dump, marker) {
				t.Fatalf("missing %q after resize to %d cols", marker, cols)
			}
		}
	}
}

func TestResizeV1S1ShortPaneNotMisclassifiedAsCollapsed(t *testing.T) {
	now := time.Date(2026, 12, 26, 23, 0, 0, 0, time.UTC)
	p := New(Options{Cols: 80, Rows: 40, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	for i := 1; i <= 35; i++ {
		_, _ = fmt.Fprintf(p, "history-row-%02d\r\n", i)
	}
	_, _ = fmt.Fprintf(p, "BOTTOM-PROMPT> ")

	p.FreezeForResize()
	p.ResizeWithFreeze(80, 5)
	if p.IsCollapseHolding() {
		t.Fatal("S1: full 5-row pane must not enter collapseHold")
	}
	got := renderPaneToString(p, 80, 5)
	if !strings.Contains(got, "BOTTOM-PROMPT>") {
		t.Fatalf("S1: shrinking 40->5 rows must show bottom prompt immediately:\n%s", got)
	}
}

func TestResizeV1M6CollapseHoldDeadlineCappedAcrossContinuousDrags(t *testing.T) {
	now := time.Date(2026, 12, 26, 23, 0, 0, 0, time.UTC)
	p := New(Options{Cols: 80, Rows: 24, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	for i := 1; i <= 20; i++ {
		_, _ = fmt.Fprintf(p, "dense-row-%02d\r\n", i)
	}
	p.FreezeForResize()
	p.ResizeWithFreeze(75, 24)
	_, _ = p.Write([]byte("\x1b[2J\x1b[H> "))
	if !p.IsCollapseHolding() {
		t.Fatal("expected collapseHold after CSI 2J + prompt")
	}

	// Drag continuously every 300ms for 1.5s (5 steps) — deadline must NOT stretch past original 1.5s.
	for step := 1; step <= 5; step++ {
		now = now.Add(300 * time.Millisecond)
		p.FreezeForResize()
		p.ResizeWithFreeze(75-step*2, 24)
		p.ExpireTimers()
	}
	if p.IsCollapseHolding() || strings.Contains(renderPaneToString(p, 65, 24), "dense-row-10") {
		t.Fatalf("M6: collapseHold must expire at 1.5s deadline despite continuous drags: collapse=%v", p.IsCollapseHolding())
	}
	if p.freeze.priorTextRows >= denseRowThreshold {
		t.Fatalf("M6: stale priorTextRows must not persist past 1.5s deadline, got %d", p.freeze.priorTextRows)
	}
	// Once timers expire after dragging stops, freeze releases completely and resets priorTextRows=0.
	now = now.Add(postResizeWindow)
	p.ExpireTimers()
	if p.IsFrozen() || p.freeze.priorTextRows != 0 {
		t.Fatalf("M6: ExpireTimers after drag must release freeze and reset priorTextRows=0: frozen=%v prior=%d", p.IsFrozen(), p.freeze.priorTextRows)
	}
}

func TestResizeV1R3ContinuousDragExpiresWithoutExpireTimersGap(t *testing.T) {
	now := time.Date(2026, 12, 26, 23, 30, 0, 0, time.UTC)
	p := New(Options{Cols: 80, Rows: 24, Now: func() time.Time { return now }})
	defer func() { _ = p.Close() }()

	for i := 1; i <= 20; i++ {
		_, _ = fmt.Fprintf(p, "old-dense-line-%02d\r\n", i)
	}
	p.FreezeForResize()
	p.ResizeWithFreeze(78, 24)
	_, _ = p.Write([]byte("\x1b[2J\x1b[H$ "))
	if !p.IsCollapseHolding() {
		t.Fatal("expected collapseHold after clear + prompt")
	}

	// Step every 40ms across 0..1600ms WITHOUT calling ExpireTimers() in between
	// (reproducing the 1500ms..1550ms watchdog race window).
	for step := 1; step <= 40; step++ {
		now = now.Add(40 * time.Millisecond)
		cols := 78 - (step % 10)
		p.FreezeForResize()
		p.ResizeWithFreeze(cols, 24)
	}
	if p.IsCollapseHolding() {
		t.Fatal("R3: collapseHold must release at >=1500ms during continuous drag without ExpireTimers")
	}
	got := renderPaneToString(p, 78, 24)
	if !strings.Contains(got, "$ ") || strings.Contains(got, "old-dense-line-10") {
		t.Fatalf("R3: expected live '$ ' prompt after 1600ms continuous drag:\n%s", got)
	}
}
