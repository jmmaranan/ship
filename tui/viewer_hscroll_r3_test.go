package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
)

func TestHScrollR3KeycapCombiningAndDiffSearchWhileLoading(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 20)
	v := &a.panels.drawer.viewer
	v.open, v.cwd, v.relPath, v.wrap, v.wrapSet = true, dir, "emoji.txt", false, true
	// R1(a): ASCII-base keycap emoji sequences must not split inside skipASCIICols early return.
	keycap := "1️⃣2️⃣3️⃣MARKER" + strings.Repeat("x", 90)
	v.content = &preview.Content{
		Kind: preview.KindText, Lines: 2,
		StyledLines: []preview.StyledLine{
			{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: keycap}}},
			{SourceLine: 2, OrigLine: 2, Spans: []preview.Span{{Text: "abcde\u0301FGHIJ" + strings.Repeat("y", 90)}}},
		},
	}
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame()
	hs := v.hScrollState(true)
	cx := v.lastRect.Min.X + v.gutterWidth()
	// Offset 6 lands cleanly on 'MARKER' (3 keycap emojis × 2 display cells = 6).
	hs.setOffset(6)
	a.comp.renderFrame()
	row0 := drawnRowSlice(a, v.lastRect.Min.Y, cx, v.lastRect.Max.X-1)
	if !strings.HasPrefix(row0, "MARKER") {
		t.Fatalf("keycap emoji offset=6 misaligned: %q", row0)
	}
	// R1(b): combining mark right at skipCols limit boundary (after "abcd" at col 4, 'e\u0301' occupies col 4..5).
	hs.setOffset(4)
	a.comp.renderFrame()
	row1 := drawnRowSlice(a, v.lastRect.Min.Y+1, cx, v.lastRect.Max.X-1)
	if !strings.HasPrefix(row1, "e\u0301FGHIJ") {
		t.Fatalf("combining mark at limit=4 split cluster: %q", row1)
	}

	// Nit: DIFF search typed while loading refreshes hscroll maxWidth & auto-scrolls immediately.
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open, d.diff.repoRoot, d.diff.relPath, d.diff.displayPath = true, dir, "load.go", "load.go"
	d.diff.wrap, d.diff.wrapSet, d.diff.loading = false, true, true
	d.diff.lastRect = v.lastRect
	d.diff.gen++
	a.panels.focusPanel(panelDiffViewer)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "FAR_RIGHT")
	farLine := "HEAD_" + strings.Repeat("q", 120) + "FAR_RIGHT"
	d.diff.applyLoadedDiff(d.diff.gen, &preview.DiffContent{
		RepoRoot: dir, RelPath: "load.go", DisplayPath: "load.go",
		Lines: []preview.DiffLine{{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: farLine}}, Raw: farLine}},
	})
	a.comp.renderFrame()
	drow := drawnRowSlice(a, d.diff.lastRect.Min.Y, d.diff.lastRect.Min.X+d.diff.gutterWidth(), d.diff.lastRect.Max.X-1)
	if d.diff.hScrollState(true).offset <= 0 || !strings.Contains(drow, "FAR_RIGHT") {
		t.Fatalf("DIFF search while loading did not auto-scroll to FAR_RIGHT: off=%d row=%q", d.diff.hScrollState(true).offset, drow)
	}
}

func TestHScrollR3B4RevertClosuresDistinctDiffNNResizeCacheAndExactMouse(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 20)
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open, d.diff.repoRoot, d.diff.relPath, d.diff.displayPath = true, dir, "b4.go", "b4.go"
	d.diff.wrap, d.diff.wrapSet = false, true
	// Distinct left/right markers (no repeated 'z').
	line := "LEFT_EDGE_" + strings.Repeat("0123456789", 12) + "RIGHT_EDGE"
	d.diff.content = &preview.DiffContent{
		RepoRoot: dir, RelPath: "b4.go", DisplayPath: "b4.go",
		Lines: []preview.DiffLine{{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: line}}, Raw: line}},
	}
	a.panels.focusPanel(panelDiffViewer)
	a.comp.renderFrame()
	dhs := d.diff.hScrollState(true)
	dcx := d.diff.lastRect.Min.X + d.diff.gutterWidth()

	// Reverting skipCols=0 in DIFF fails immediately because LEFT_EDGE_ disappears at offset=10.
	dhs.setOffset(10)
	a.comp.renderFrame()
	drow := drawnRowSlice(a, d.diff.lastRect.Min.Y, dcx, d.diff.lastRect.Max.X-1)
	if strings.Contains(drow, "LEFT_EDGE") || !strings.HasPrefix(drow, "0123456789") {
		t.Fatalf("DIFF slicing failed at offset=10: %q", drow)
	}

	// Exact resize clamp: '$' -> widen -> assert offset == newMaxOffset < oldMaxOffset.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '$', Text: "$"})
	oldMax := dhs.maxOffset()
	a.comp.handleWindowResize(160, 20)
	a.comp.renderFrame()
	if newMax := dhs.maxOffset(); newMax >= oldMax || dhs.offset != newMax {
		t.Fatalf("DIFF widen clamp failed: oldMax=%d newMax=%d off=%d", oldMax, newMax, dhs.offset)
	}

	// Width cache invalidation when switching to a narrower diff.
	d.diff.gen++
	d.diff.content = &preview.DiffContent{
		RepoRoot: dir, RelPath: "short.go", DisplayPath: "short.go",
		Lines: []preview.DiffLine{{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: "short"}}, Raw: "short"}},
	}
	a.comp.renderFrame()
	if dhs.active() || dhs.offset != 0 {
		t.Fatalf("width cache stale after narrowing diff: max=%d off=%d", dhs.maxWidth, dhs.offset)
	}

	// openChange resets non-zero diff hscroll offset.
	d.diff.gen++
	d.diff.content = &preview.DiffContent{
		RepoRoot: dir, RelPath: "b4.go", DisplayPath: "b4.go",
		Lines: []preview.DiffLine{{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: line}}, Raw: line}},
	}
	a.comp.renderFrame()
	dhs.setOffset(14)
	d.diff.openChange(&drawerChangeEntry{xy: " M", code: "M", path: "other.go", hasUnstaged: true}, dir, "", true)
	if dhs.offset != 0 {
		t.Fatalf("openChange did not reset diff hscroll offset: %d", dhs.offset)
	}
	waitBG(a)

	assertHScrollNNAndExactMouse(t, a, dir)
}

func assertHScrollNNAndExactMouse(t *testing.T, a *App, dir string) {
	t.Helper()
	a.panels.drawer.diff.close()
	a.comp.handleWindowResize(120, 20)
	v := &a.panels.drawer.viewer
	v.open, v.cwd, v.relPath, v.wrap, v.wrapSet, v.sourceMode = true, dir, "nn.go", false, true, true
	v.gen++
	twoMatches := "ab TARGET " + strings.Repeat("m", 120) + " TARGET end"
	v.content = &preview.Content{
		Kind: preview.KindCode, Lines: 1,
		StyledLines: []preview.StyledLine{{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: twoMatches}}}},
	}
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame()
	hs := v.hScrollState(true)
	cx := v.lastRect.Min.X + v.gutterWidth()

	// Search 'TARGET' -> 1st match near col 3; 'n' jumps to col ~130; 'N' returns to col ~3.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "TARGET")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	if hs.offset != 0 {
		t.Fatalf("1st TARGET match should stay at offset 0, got %d", hs.offset)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Text: "n"})
	a.comp.renderFrame()
	rowRight := drawnRowSlice(a, v.lastRect.Min.Y, cx, v.lastRect.Max.X-1)
	if hs.offset <= 0 || !strings.Contains(rowRight, "TARGET") || strings.Contains(rowRight, "ab TARGET") {
		t.Fatalf("'n' did not auto-scroll right to 2nd TARGET: off=%d row=%q", hs.offset, rowRight)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Mod: uv.ModShift, ShiftedCode: 'N', Text: "N"})
	a.comp.renderFrame()
	rowLeft := drawnRowSlice(a, v.lastRect.Min.Y, cx, v.lastRect.Max.X-1)
	if hs.offset != 3 || !strings.HasPrefix(rowLeft, "TARGET ") {
		t.Fatalf("'N' did not auto-scroll back to 1st TARGET: off=%d row=%q", hs.offset, rowLeft)
	}

	assertHScrollExactMouse(t, a, v, hs)
}

func assertHScrollExactMouse(t *testing.T, a *App, v *fileViewerState, hs *hScrollState) {
	t.Helper()
	// Exact track page size: max(4, viewW/2).
	hs.setOffset(0)
	a.comp.renderFrame()
	barY := v.lastRect.Max.Y - 2
	leftX := v.lastRect.Min.X + v.gutterWidth()
	rightX := v.lastRect.Max.X - 1
	wantPage := max(hScrollStepCols, hs.viewWidth/2)
	a.input.handleMouseClick(uv.MouseClickEvent{X: rightX - 2, Y: barY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: rightX - 2, Y: barY, Button: uv.MouseLeft})
	if hs.offset != wantPage {
		t.Fatalf("exact track page right = %d, want %d", hs.offset, wantPage)
	}
	a.comp.renderFrame()
	// Exact thumb grab point: find thumb right end, press without jump, drag 1 cell right.
	thumbStart, thumbEnd := -1, -1
	for x := leftX + 1; x < rightX; x++ {
		if c := a.comp.scr.CellAt(x, barY); c != nil && c.Content == "━" {
			if thumbStart < 0 {
				thumbStart = x
			}
			thumbEnd = x
		}
	}
	if thumbStart < 0 || thumbEnd <= thumbStart {
		t.Fatalf("invalid thumb range [%d..%d]", thumbStart, thumbEnd)
	}
	before := hs.offset
	trackW := rightX - (leftX + 1)
	thumbW := thumbEnd - thumbStart + 1
	grabOff := thumbEnd - thumbStart
	denom := max(1, trackW-thumbW)
	a.input.handleMouseClick(uv.MouseClickEvent{X: thumbEnd, Y: barY, Button: uv.MouseLeft})
	if hs.offset != before {
		t.Fatalf("grabbing right end of thumb jumped offset: %d -> %d", before, hs.offset)
	}
	mx := thumbEnd + 1
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: mx, Y: barY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: mx, Y: barY, Button: uv.MouseLeft})
	rel := max(0, min(denom, mx-grabOff-(leftX+1)))
	wantDrag := (rel * hs.maxOffset()) / denom
	if hs.offset != wantDrag {
		t.Fatalf("1-cell thumb drag gave off=%d, want exact %d", hs.offset, wantDrag)
	}
}
