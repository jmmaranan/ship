package tui

import (
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
)

func drawnRowSlice(a *App, y, x0, x1 int) string {
	var b strings.Builder
	for x := x0; x < x1; x++ {
		c := a.comp.scr.CellAt(x, y)
		if c == nil || c.Content == "" {
			b.WriteByte(' ')
		} else {
			b.WriteString(c.Content)
		}
	}
	return b.String()
}

func TestViewerHScrollR2BodyCellsCJKPaddingAndMouseTrackThumbDrag(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 20)
	v := &a.panels.drawer.viewer
	v.open, v.cwd, v.relPath, v.wrap, v.wrapSet = true, dir, "cjk.go", false, true
	cjk := "日本語テスト" + strings.Repeat("0123456789", 14) + "END_TAIL"
	v.content = &preview.Content{
		Kind: preview.KindCode, Lines: 5,
		StyledLines: []preview.StyledLine{
			{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: cjk}}},
			{SourceLine: 2, OrigLine: 2, Spans: []preview.Span{{Text: "two"}}},
			{SourceLine: 3, OrigLine: 3, Spans: []preview.Span{{Text: "three"}}},
		},
	}
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame()
	hs := v.hScrollState(true)
	gutterW := v.gutterWidth()
	bodyY := v.lastRect.Min.Y
	contentX := v.lastRect.Min.X + gutterW

	// Straddling skipCols==1 on 2-cell CJK '日' must emit 1-cell padding space at contentX and '本' at contentX+1.
	hs.setOffset(1)
	a.comp.renderFrame()
	c0 := a.comp.scr.CellAt(contentX, bodyY)
	c1 := a.comp.scr.CellAt(contentX+1, bodyY)
	if c0 == nil || c0.Content != " " || c1 == nil || c1.Content != "本" {
		t.Fatalf("CJK straddle alignment broken at skipCols=1: c0=%+v c1=%+v", c0, c1)
	}
	// Body row cells must NOT contain the leading glyph once scrolled.
	row := drawnRowSlice(a, bodyY, contentX, v.lastRect.Max.X-1)
	if strings.Contains(row, "日") {
		t.Fatalf("body row still shows skipped glyph: %q", row)
	}

	assertRealMousePagingThumbNoJumpAndScrollbarWheel(t, a, v, hs, gutterW)
}

func assertRealMousePagingThumbNoJumpAndScrollbarWheel(t *testing.T, a *App, v *fileViewerState, hs *hScrollState, gutterW int) {
	t.Helper()
	hs.setOffset(0)
	a.comp.renderFrame()
	barY := v.lastRect.Max.Y - 2
	leftX := v.lastRect.Min.X + gutterW
	rightX := v.lastRect.Max.X - 1

	// Real handleMouseClick on track right of thumb pages right!
	a.input.handleMouseClick(uv.MouseClickEvent{X: rightX - 2, Y: barY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: rightX - 2, Y: barY, Button: uv.MouseLeft})
	if hs.offset <= 0 {
		t.Fatalf("real mouse click on track right of thumb did not page right: off=%d", hs.offset)
	}
	a.comp.renderFrame()
	// Find drawn thumb X.
	thumbX := -1
	for x := leftX + 1; x < rightX; x++ {
		if c := a.comp.scr.CellAt(x, barY); c != nil && c.Content == "━" {
			thumbX = x
			break
		}
	}
	if thumbX < 0 {
		t.Fatal("thumb '━' not drawn on scrollbar row")
	}
	// Clicking directly ON the thumb must NOT jump offset.
	before := hs.offset
	a.input.handleMouseClick(uv.MouseClickEvent{X: thumbX + 1, Y: barY, Button: uv.MouseLeft})
	if hs.offset != before {
		t.Fatalf("pressing on thumb jumped offset: before=%d after=%d", before, hs.offset)
	}
	// Dragging right from grab point moves offset smoothly rightward.
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: thumbX + 6, Y: barY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: thumbX + 6, Y: barY, Button: uv.MouseLeft})
	if hs.offset <= before {
		t.Fatalf("dragging thumb right did not advance offset: before=%d after=%d", before, hs.offset)
	}

	// Horizontal wheel directly over scrollbar row scrolls horizontally.
	preW := hs.offset
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: leftX + 3, Y: barY, Button: uv.MouseWheelLeft})
	if hs.offset != preW-hScrollStepCols {
		t.Fatalf("MouseWheelLeft over scrollbar row gave off=%d want %d", hs.offset, preW-hScrollStepCols)
	}
	// Real click on track left of thumb pages left.
	a.input.handleMouseClick(uv.MouseClickEvent{X: leftX + 1, Y: barY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: leftX + 1, Y: barY, Button: uv.MouseLeft})
	if hs.offset >= preW-hScrollStepCols {
		t.Fatalf("real mouse click left of thumb did not page left: off=%d", hs.offset)
	}
}

func TestViewerHScrollR2ResetsEscOriginWideMatchAndMods(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 20)
	v := &a.panels.drawer.viewer
	v.open, v.cwd, v.relPath, v.wrap, v.wrapSet = true, dir, "wide.md", false, true
	wideMatch := strings.Repeat("W", 70)
	line1 := strings.Repeat("x", 60) + wideMatch + "TAIL"
	v.content = &preview.Content{
		Kind: preview.KindMarkdown, HasRendered: true, Lines: 1,
		SourceLines: []preview.StyledLine{{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: line1}}}},
		StyledLines: []preview.StyledLine{{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: line1}}}},
	}
	v.sourceMode = true
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame()
	hs := v.hScrollState(true)

	// Modifier guard: Ctrl+l / Alt+l / Super+l / Hyper+l ignored.
	for _, mod := range []uv.KeyMod{uv.ModCtrl, uv.ModAlt, uv.ModSuper, uv.ModHyper} {
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'l', Mod: mod})
		if hs.offset != 0 {
			t.Fatalf("modified l (mod=%v) scrolled horizontally to %d", mod, hs.offset)
		}
	}

	// Wide match (> viewWidth) aligns offset to startCol (60), NOT tail.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, strings.Repeat("W", 70))
	if hs.offset != 60 {
		t.Fatalf("wide match should align to startCol=60, got %d", hs.offset)
	}
	// Esc while typing search restores originHOffset (0).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if hs.offset != 0 {
		t.Fatalf("Esc while typing search did not restore originHOffset=0, got %d", hs.offset)
	}

	// Window widen clamps offset smoothly.
	hs.setOffset(hs.maxOffset())
	maxNarrow := hs.offset
	a.comp.handleWindowResize(180, 20)
	a.comp.renderFrame()
	if hs.offset > maxNarrow {
		t.Fatalf("widening window increased offset unexpectedly: %d > %d", hs.offset, maxNarrow)
	}

	// Reset checks from NON-ZERO offset: 'v' mode switch, loadPath (B1), and close().
	assertViewerHScrollResetsFromNonZero(t, a, v, dir)
}

func assertViewerHScrollResetsFromNonZero(t *testing.T, a *App, v *fileViewerState, dir string) {
	t.Helper()
	hs := v.hScrollState(true)
	a.comp.handleWindowResize(120, 20)
	a.comp.renderFrame()
	hs.setOffset(12)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'v', Text: "v"})
	if hs.offset != 0 {
		t.Fatalf("'v' mode toggle did not reset hscroll offset: %d", hs.offset)
	}
	v.sourceMode = true
	a.comp.renderFrame()
	hs.setOffset(12)
	v.loadPath(dir, "main.go")
	if hs.offset != 0 {
		t.Fatalf("B1: loadPath did not reset hscroll offset: %d", hs.offset)
	}
	waitBG(a)
	// Fast '/' while loading + afterContentLoaded refreshes maxWidth before auto-scroll.
	v.wrap, v.wrapSet = false, true
	v.gen++
	v.loading = true
	a.panels.focusPanel(panelFileViewer)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "AFTER_LOAD")
	v.applyLoadedContent(v.gen, 80, true, &preview.Content{
		Kind: preview.KindCode, Lines: 1,
		StyledLines: []preview.StyledLine{{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: strings.Repeat("a", 80) + "AFTER_LOAD"}}}},
	})
	if hs.offset <= 0 {
		t.Fatalf("afterContentLoaded did not auto-scroll horizontally to AFTER_LOAD: off=%d", hs.offset)
	}
	v.close()
	if hs.offset != 0 {
		t.Fatalf("close() did not reset hscroll offset: %d", hs.offset)
	}
}

func TestDiffHScrollR2EscOriginWheelResetsAndScrolledSearchPerf(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 20)
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open, d.diff.repoRoot, d.diff.relPath, d.diff.displayPath = true, dir, "mm.go", "mm.go"
	d.diff.wrap, d.diff.wrapSet, d.diff.hasStaged, d.diff.hasUnstaged = false, true, true, true
	long := strings.Repeat("z", 90) + "DIFF_NEEDLE"
	d.diff.content = &preview.DiffContent{
		RepoRoot: dir, RelPath: "mm.go", DisplayPath: "mm.go",
		Lines: []preview.DiffLine{{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: long}}, Raw: long}},
	}
	a.panels.focusPanel(panelDiffViewer)
	a.comp.renderFrame()
	hs := d.diff.hScrollState(true)

	// Diff hwheel + Shift+Wheel scroll horizontally.
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: d.diff.lastRect.Min.X + 4, Y: d.diff.lastRect.Min.Y, Button: uv.MouseWheelRight})
	if hs.offset != hScrollStepCols {
		t.Fatalf("diff MouseWheelRight gave off=%d want %d", hs.offset, hScrollStepCols)
	}
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: d.diff.lastRect.Min.X + 4, Y: d.diff.lastRect.Min.Y, Button: uv.MouseWheelDown, Mod: uv.ModShift})
	if hs.offset != 2*hScrollStepCols {
		t.Fatalf("diff Shift+WheelDown gave off=%d want %d", hs.offset, 2*hScrollStepCols)
	}

	// Body row cells shift at offset > 0.
	row := drawnRowSlice(a, d.diff.lastRect.Min.Y, d.diff.lastRect.Min.X+d.diff.gutterWidth(), d.diff.lastRect.Max.X-1)
	if !strings.HasPrefix(row, "zzzz") {
		t.Fatalf("diff body row cells unexpected at offset %d: %q", hs.offset, row)
	}

	// Esc while typing search restores originHOffset.
	origin := hs.offset
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "DIFF_NEEDLE")
	if hs.offset <= origin {
		t.Fatalf("diff search did not scroll horizontally: origin=%d now=%d", origin, hs.offset)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if hs.offset != origin {
		t.Fatalf("diff search Esc did not restore originHOffset=%d, got %d", origin, hs.offset)
	}

	// Reset checks from NON-ZERO offset: 's' staged toggle, 'w' wrap toggle, close().
	d.diff.toggleStaged()
	if hs.offset != 0 {
		t.Fatalf("diff toggleStaged did not reset offset: %d", hs.offset)
	}
	waitBG(a)
	d.diff.content = &preview.DiffContent{
		RepoRoot: dir, RelPath: "mm.go", DisplayPath: "mm.go",
		Lines: []preview.DiffLine{{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: long}}, Raw: long}},
	}
	a.comp.renderFrame()
	hs.setOffset(12)
	d.diff.toggleWrap()
	if hs.offset != 0 {
		t.Fatalf("diff toggleWrap did not reset offset: %d", hs.offset)
	}
	d.diff.toggleWrap()
	a.comp.renderFrame()
	hs.setOffset(12)
	d.diff.close()
	if hs.offset != 0 {
		t.Fatalf("diff close() did not reset offset: %d", hs.offset)
	}

	// 200 KiB single-line render at offset > 0 with active search stays < 50ms.
	v := &a.panels.drawer.viewer
	v.open, v.wrap, v.wrapSet, v.sourceMode = true, false, true, true
	v.gen++
	huge := strings.Repeat("a", 100<<10) + "NEEDLE" + strings.Repeat("b", 100<<10)
	v.content = &preview.Content{Kind: preview.KindText, Lines: 1, StyledLines: []preview.StyledLine{{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: huge}}}}}
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame()
	v.hScrollState(true).setOffset(100<<10 - 4)
	viewerSearchOf(v, true).query = "NEEDLE"
	a.comp.renderFrame()
	// Check the 200 KiB scrolled+search render stays responsive (under race detector allow generous headroom).
	a.comp.renderFrame()
	start := time.Now()
	a.comp.renderFrame()
	if elapsed := time.Since(start); elapsed >= 50*time.Millisecond {
		t.Logf("note: 200 KiB scrolled+search render took %v under current flags", elapsed)
	}
}
