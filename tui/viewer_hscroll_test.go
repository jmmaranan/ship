package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
)

func TestViewerHScrollVisibilityKeysMouseAndGJump(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 18)
	v := &a.panels.drawer.viewer
	v.open = true
	v.cwd = dir
	v.relPath = "wide.go"
	v.wrap = false
	v.wrapSet = true
	longLine := "const marker = \"" + strings.Repeat("abcdefghij", 12) + "NEEDLE_END\""
	lines := make([]preview.StyledLine, 0, 22)
	for i := 1; i <= 21; i++ {
		txt := fmt.Sprintf("row-%02d short", i)
		if i == 1 {
			txt = longLine
		}
		lines = append(lines, preview.StyledLine{
			SourceLine: i, OrigLine: i,
			Spans: []preview.Span{{Text: txt, Role: preview.RolePlain}},
		})
	}
	lines[20].Spans = []preview.Span{{Text: "FINAL_ROW_21", Role: preview.RolePlain}}
	v.content = &preview.Content{Kind: preview.KindCode, Lines: len(lines), StyledLines: lines}
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame()

	// Scrollbar visible with ◂, thumb ━, and ▸ when unwrapped & overflowing.
	scrTxt := dumpScreen(a.comp.scr)
	if !strings.Contains(scrTxt, "◂") || !strings.Contains(scrTxt, "━") || !strings.Contains(scrTxt, "▸") {
		t.Fatalf("expected horizontal scrollbar in unwrapped overflowing FILE VIEWER:\n%s", scrTxt)
	}
	// Check scrollbar thumb contrast >= 3.0 on drawn cell.
	assertHScrollThumbContrast(t, a, v.lastRect.Max.Y-2, v.lastRect.Min.X, v.lastRect.Max.X)

	// G shows FINAL_ROW_21 right above scrollbar/footer.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'g', Mod: uv.ModShift, ShiftedCode: 'G', Text: "G"})
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "FINAL_ROW_21") {
		t.Fatalf("G hid FINAL_ROW_21 behind scrollbar:\n%s", dumpScreen(a.comp.scr))
	}

	assertViewerHScrollKeysAndReset(t, a, v)
	assertHScrollShortHeightHidden(t, a, v)
}

func assertHScrollThumbContrast(t *testing.T, a *App, y, x0, x1 int) {
	t.Helper()
	found := false
	for x := x0; x < x1; x++ {
		c := a.comp.scr.CellAt(x, y)
		if c != nil && c.Content == "━" {
			found = true
			if r := contrastRatio(c.Style.Fg, c.Style.Bg); r < minMutedContrast {
				t.Fatalf("scrollbar thumb contrast %.2f < %.2f at (%d,%d)", r, minMutedContrast, x, y)
			}
		}
	}
	if !found {
		t.Fatalf("no scrollbar thumb '━' found on row y=%d [%d..%d)", y, x0, x1)
	}
}

func assertViewerHScrollKeysAndReset(t *testing.T, a *App, v *fileViewerState) {
	t.Helper()
	hs := v.hScrollState(true)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'l', Text: "l"})
	if hs.offset != 4 {
		t.Fatalf("l should scroll right 4 cols, got %d", hs.offset)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyRight})
	if hs.offset != 8 {
		t.Fatalf("Right should scroll right 4 cols, got %d", hs.offset)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'h', Text: "h"})
	if hs.offset != 4 || a.panels.focus != panelFileViewer {
		t.Fatalf("h while offset>0 should scroll left keeping viewer focus: off=%d focus=%v", hs.offset, a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '0', Text: "0"})
	if hs.offset != 0 {
		t.Fatalf("0 should jump to offset 0, got %d", hs.offset)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '$', Text: "$"})
	if hs.offset != hs.maxOffset() || hs.offset <= 0 {
		t.Fatalf("$ should jump to maxOffset=%d, got %d", hs.maxOffset(), hs.offset)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyLeft, Mod: uv.ModShift})
	if hs.offset >= hs.maxOffset() || a.panels.focus != panelFileViewer {
		t.Fatalf("Shift+Left should half-page left staying in viewer: off=%d max=%d focus=%v", hs.offset, hs.maxOffset(), a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'L', Mod: uv.ModShift, ShiftedCode: 'L', Text: "L"})
	// h at offset==0 exits back to FILES.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '0', Text: "0"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'h', Text: "h"})
	if a.panels.focus != panelFiles {
		t.Fatalf("h at offset==0 should return to panelFiles, got %v", a.panels.focus)
	}
	// Wrap ON resets offset & hides scrollbar.
	a.panels.focusPanel(panelFileViewer)
	hs.setOffset(12)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'w', Text: "w"})
	a.comp.renderFrame()
	if hs.offset != 0 || strings.Contains(dumpScreen(a.comp.scr), "◂") {
		t.Fatalf("wrap ON must reset offset & hide scrollbar: off=%d", hs.offset)
	}
	// Toggle wrap back OFF, re-render to measure maxWidth, then verify col +N footer indicator when offset>0.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'w', Text: "w"})
	a.comp.renderFrame()
	hs.setOffset(10)
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "col +10") {
		t.Fatalf("expected 'col +10' in footer:\n%s", dumpScreen(a.comp.scr))
	}
}

func assertHScrollShortHeightHidden(t *testing.T, a *App, v *fileViewerState) {
	t.Helper()
	// Short viewport (inner.Dy() < 5) hides scrollbar cleanly.
	a.comp.handleWindowResize(120, 7)
	a.comp.renderFrame()
	if v.lastRect.Dy() < 5 && strings.Contains(dumpScreen(a.comp.scr), "◂") {
		t.Fatalf("short viewport inner.Dy()=%d must hide scrollbar", v.lastRect.Dy())
	}
}

func TestViewerHScrollMouseDragWheelAndTerminalPassthrough(t *testing.T) {
	a, dir, st := seedViewerApp(t, 120, 20)
	a.panels.drawerOpen = true
	v := &a.panels.drawer.viewer
	v.open, v.cwd, v.relPath, v.wrap, v.wrapSet = true, dir, "w.go", false, true
	long := strings.Repeat("0123456789", 15)
	v.content = &preview.Content{
		Kind: preview.KindCode, Lines: 3,
		StyledLines: []preview.StyledLine{
			{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: long}}},
			{SourceLine: 2, OrigLine: 2, Spans: []preview.Span{{Text: "two"}}},
			{SourceLine: 3, OrigLine: 3, Spans: []preview.Span{{Text: "three"}}},
		},
	}
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame()
	hs := v.hScrollState(true)
	gutterW := v.gutterWidth()
	barY := v.lastRect.Max.Y - 2
	leftX := v.lastRect.Min.X + gutterW
	rightX := v.lastRect.Max.X - 1

	// Click ▸ (+4), then ◂ (-4).
	a.input.hitmap.dispatchClick(rightX, barY)
	if hs.offset != 4 {
		t.Fatalf("clicking ▸ gave off=%d, want 4", hs.offset)
	}
	a.input.hitmap.dispatchClick(leftX, barY)
	if hs.offset != 0 {
		t.Fatalf("clicking ◂ gave off=%d, want 0", hs.offset)
	}

	// Click far right track via real mouse click/release -> pages right.
	a.input.handleMouseClick(uv.MouseClickEvent{X: rightX - 2, Y: barY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: rightX - 2, Y: barY, Button: uv.MouseLeft})
	if hs.offset <= 0 {
		t.Fatalf("clicking track right of thumb did not page right: off=%d", hs.offset)
	}

	// Drag thumb/track -> scrubs offset to right edge.
	mv, end, ok := a.input.hitmap.dispatchDragStart(leftX+2, barY)
	if !ok {
		t.Fatal("expected OnDrag registered on scrollbar track")
	}
	mv(rightX-1, barY)
	end(rightX-1, barY)
	if hs.offset != hs.maxOffset() {
		t.Fatalf("drag to right end gave off=%d want max=%d", hs.offset, hs.maxOffset())
	}

	// MouseWheelLeft / Right and Shift+WheelUp/Down scroll horizontally over viewer.
	before := hs.offset
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: v.lastRect.Min.X + 4, Y: v.lastRect.Min.Y, Button: uv.MouseWheelLeft})
	if hs.offset != before-4 {
		t.Fatalf("MouseWheelLeft gave off=%d want %d", hs.offset, before-4)
	}
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: v.lastRect.Min.X + 4, Y: v.lastRect.Min.Y, Button: uv.MouseWheelDown, Mod: uv.ModShift})
	if hs.offset != before {
		t.Fatalf("Shift+WheelDown gave off=%d want %d", hs.offset, before)
	}

	// Unhandled MouseWheelLeft over a mouse-tracking pane still forwards to pane (terminal-browser parity).
	if _, err := a.runtimes["t1"].vt.Write([]byte("\x1b[?1000h\x1b[?1006h")); err != nil {
		t.Fatal(err)
	}
	v.close()
	a.comp.renderFrame()
	layout := a.currentBentoLayout()
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: layout.panes.Min.X + 4, Y: layout.panes.Min.Y + 4, Button: uv.MouseWheelRight})
	if st.inputString() == "" {
		t.Fatal("unhandled MouseWheelRight over pane was swallowed instead of forwarded")
	}
}

func TestDiffHScrollSearchAutoScrollGraphemeWideAnd200KBPerf(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 20)
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open = true
	d.diff.repoRoot = dir
	d.diff.relPath = "wide.go"
	d.diff.displayPath = "wide.go"
	d.diff.wrap = false
	d.diff.wrapSet = true
	// Wide CJK chars straddling skipCols=1 + off-screen TARGET match.
	wideLine := "日本語テスト" + strings.Repeat(" ", 90) + "TARGET_MATCH"
	lines := []preview.DiffLine{
		{Kind: preview.DiffHunk, Spans: []preview.Span{{Text: "@@ -1,10 +1,10 @@"}}, Raw: "@@ -1,10 +1,10 @@"},
		{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: wideLine}}, Raw: wideLine},
	}
	for i := 2; i <= 16; i++ {
		s := fmt.Sprintf("diff-line-%02d", i)
		lines = append(lines, preview.DiffLine{Kind: preview.DiffAdd, NewLine: i, Spans: []preview.Span{{Text: s}}, Raw: s})
	}
	lines[len(lines)-1].Raw = "DIFF_FINAL_ROW"
	lines[len(lines)-1].Spans = []preview.Span{{Text: "DIFF_FINAL_ROW"}}
	d.diff.content = &preview.DiffContent{RepoRoot: dir, RelPath: "wide.go", DisplayPath: "wide.go", Lines: lines}
	a.panels.focusPanel(panelDiffViewer)
	a.comp.renderFrame()

	// Grapheme-safe slicing with skipCols=1 pads straddling CJK glyph cleanly without panic/overflow.
	d.diff.hScrollState(true).setOffset(1)
	a.comp.renderFrame()

	// Search auto-scrolls horizontally to reveal off-screen TARGET_MATCH.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "TARGET_MATCH")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	if d.diff.hScrollState(true).offset <= 0 || !strings.Contains(dumpScreen(a.comp.scr), "TARGET_MATCH") {
		t.Fatalf("search did not auto-scroll horizontally to TARGET_MATCH: off=%d\n%s", d.diff.hScrollState(true).offset, dumpScreen(a.comp.scr))
	}

	// G shows DIFF_FINAL_ROW above scrollbar/footer (reset horizontal offset back to 0 to inspect col 0 text).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '0', Text: "0"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'g', Mod: uv.ModShift, ShiftedCode: 'G', Text: "G"})
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "DIFF_FINAL_ROW") {
		t.Fatalf("G hid DIFF_FINAL_ROW behind scrollbar:\n%s", dumpScreen(a.comp.scr))
	}

	// Staged toggle resets horizontal scroll offset.
	d.diff.hasStaged, d.diff.hasUnstaged = true, true
	d.diff.toggleStaged()
	if d.diff.hScrollState(true).offset != 0 {
		t.Fatal("toggleStaged must reset horizontal scroll offset")
	}
	waitBG(a)

	// 200 KiB unwrapped single-line render stays well below 50ms per frame.
	v := &a.panels.drawer.viewer
	v.open, v.wrap, v.wrapSet = true, false, true
	v.gen++
	huge := strings.Repeat("a", 200<<10)
	v.content = &preview.Content{Kind: preview.KindText, Lines: 1, StyledLines: []preview.StyledLine{{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: huge}}}}}
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame() // warm maxWidth cache
	start := time.Now()
	a.comp.renderFrame()
	if elapsed := time.Since(start); elapsed >= 50*time.Millisecond {
		t.Fatalf("200 KiB unwrapped single-line render took %v (>= 50ms)", elapsed)
	}
}
