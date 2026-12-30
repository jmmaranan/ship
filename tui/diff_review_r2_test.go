package tui

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

func TestDiffReviewR2MetaRefusalLandingRowGJumpAndCtrlD(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 18)
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open = true
	d.diff.repoRoot = dir
	d.diff.relPath = "big.go"
	d.diff.displayPath = "big.go"
	lines := make([]preview.DiffLine, 0, 82)
	lines = append(lines,
		preview.DiffLine{Kind: preview.DiffMeta, Spans: []preview.Span{{Text: "diff --git a/big.go b/big.go"}}, Raw: "diff --git a/big.go b/big.go"},
		preview.DiffLine{Kind: preview.DiffHunk, Spans: []preview.Span{{Text: "@@ -1,80 +1,80 @@"}}, Raw: "@@ -1,80 +1,80 @@"},
	)
	for i := 1; i <= 80; i++ {
		lines = append(lines, preview.DiffLine{Kind: preview.DiffAdd, NewLine: i, Spans: []preview.Span{{Text: fmt.Sprintf("line-%02d", i)}}, Raw: fmt.Sprintf("line-%02d", i)})
	}
	d.diff.gen++
	d.diff.applyLoadedDiff(d.diff.gen, &preview.DiffContent{RepoRoot: dir, RelPath: "big.go", DisplayPath: "big.go", Lines: lines})
	a.panels.focusPanel(panelDiffViewer)

	// Initial cursor lands on first add/del line (row 2), NOT meta header (0) or @@ hunk (1).
	if d.diff.cursor != 2 {
		t.Fatalf("expected initial cursor on first add/del row 2, got %d", d.diff.cursor)
	}
	// Pressing 'c' on @@ hunk header (row 1) automatically targets the next diff line (row 2).
	d.diff.cursor = 1
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	if !d.diff.commentStore().isEditing() || d.diff.cursor != 2 {
		t.Fatalf("'c' on @@ hunk row should target row 2 and open composer (editing=%v cursor=%d)", d.diff.commentStore().isEditing(), d.diff.cursor)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	// Refreshing same file preserves cursor row instead of jumping back to top.
	d.diff.cursor = 12
	d.diff.keepCursorOnLoad = true
	d.diff.gen++
	d.diff.applyLoadedDiff(d.diff.gen, &preview.DiffContent{RepoRoot: dir, RelPath: "big.go", DisplayPath: "big.go", Lines: lines})
	if d.diff.cursor != 12 {
		t.Fatalf("refresh should preserve cursor row 12, got %d", d.diff.cursor)
	}
	// Moving to meta row 0 and pressing 'c' refuses with toast and opens no composer.
	d.diff.cursor = 0
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	if d.diff.commentStore().isEditing() {
		t.Fatal("comment composer must not open on meta header row")
	}
	// Pressing 'G' shows the very last row (line-80) on screen.
	a.comp.renderFrame()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'g', Mod: uv.ModShift, ShiftedCode: 'G', Text: "G"})
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "line-80") {
		t.Fatalf("expected line-80 visible after G:\n%s", dumpScreen(a.comp.scr))
	}
	// Save a comment on line-80, then verify Ctrl+D scrolls/ignores instead of deleting it.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	typeKeys(a, "keep me")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if d.diff.commentStore().total() != 1 {
		t.Fatalf("expected 1 comment, got %d", d.diff.commentStore().total())
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'd', Mod: uv.ModCtrl})
	if d.diff.commentStore().total() != 1 {
		t.Fatal("Ctrl+D must not delete review comment")
	}
}

func TestDiffReviewR2GhosttyShiftSSubfolderRelPathAndTabletEditor(t *testing.T) {
	// Subfolder relative path produces ../other/c.go.
	if got := displayPathForRepo("other/c.go", "sub/"); got != "../other/c.go" {
		t.Fatalf("displayPathForRepo = %q, want ../other/c.go", got)
	}
	if got := displayPathForRepo("sub/a.go", "sub/"); got != "a.go" {
		t.Fatalf("displayPathForRepo = %q, want a.go", got)
	}

	// Ghostty Shift+S arrives as Code=='s' + ModShift and triggers Send (not staged toggle).
	a, dir, st := seedViewerApp(t, 96, 26)
	if _, err := a.runtimes["t1"].vt.Write([]byte("\x1b[?2004h")); err != nil {
		t.Fatal(err)
	}
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open = true
	d.diff.repoRoot = dir
	d.diff.relPath = "main.go"
	d.diff.displayPath = "main.go"
	d.diff.hasStaged, d.diff.hasUnstaged = true, true
	d.diff.content = &preview.DiffContent{
		RepoRoot: dir, RelPath: "main.go", DisplayPath: "main.go",
		Lines: []preview.DiffLine{{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: "ok"}}, Raw: "ok"}},
	}
	d.diff.commentStore().setRepo(dir)
	d.diff.commentStore().composer = diffCommentComposer{active: true, repoRoot: dir, repoPath: "main.go", displayPath: "main.go", newStart: 1, body: "ghostty send"}
	d.diff.commentStore().saveFromComposer()
	a.panels.focusPanel(panelDiffViewer)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 's', Mod: uv.ModShift, ShiftedCode: 'S', Text: "S"})
	if !strings.Contains(st.inputString(), "ghostty send") || d.diff.commentStore().total() != 0 || d.diff.staged {
		t.Fatalf("Ghostty Shift+S did not send comments: staged=%v total=%d got=%q", d.diff.staged, d.diff.commentStore().total(), st.inputString())
	}

	// Tablet 'e' closes diff viewer and moves focus to panelNone so editor tab is exposed.
	d.diff.open = true
	a.panels.focusPanel(panelDiffViewer)
	var spawned []string
	d.viewer.spawnEditorFn = func(argv []string, _ string) { spawned = argv }
	d.viewer.editorArgvFn = func(abs string, _ int) ([]string, error) { return []string{"nvim", abs}, nil }
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'e', Text: "e"})
	if d.diff.open || a.panels.focus != panelNone || len(spawned) == 0 {
		t.Fatalf("tablet 'e' should close diff & expose panes: diffOpen=%v focus=%v spawned=%v", d.diff.open, a.panels.focus, spawned)
	}
}

func TestDiffReviewR2DragSelectionNarrowHeaderAndAllThemesContrast(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 52, 18)
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open = true
	d.diff.repoRoot = dir
	d.diff.relPath = "a.go"
	d.diff.displayPath = "very/long/path/component/a.go"
	d.diff.content = &preview.DiffContent{
		RepoRoot: dir, RelPath: "a.go", DisplayPath: d.diff.displayPath,
		Lines: []preview.DiffLine{
			{Kind: preview.DiffHunk, Spans: []preview.Span{{Text: "@@ -1,2 +1,2 @@"}}, Raw: "@@ -1,2 +1,2 @@"},
			{Kind: preview.DiffDel, OldLine: 1, Spans: []preview.Span{{Text: "old line"}}, Raw: "old line"},
			{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: "new line"}}, Raw: "new line"},
		},
	}
	d.diff.commentStore().setRepo(dir)
	d.diff.commentStore().composer = diffCommentComposer{active: true, repoRoot: dir, repoPath: "a.go", displayPath: d.diff.displayPath, newStart: 1, body: "note"}
	d.diff.commentStore().saveFromComposer()
	a.panels.focusPanel(panelDiffViewer)
	// Desktop 52-col header renders FULL pills (Wrap/@Ref/+Comment/Clear); narrow 36-col steps down to compact.
	a.comp.handleWindowResize(52, 18)
	d.diff.displayPath = "a.go"
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "Send 1") {
		t.Fatalf("narrow 52-col header dropped [Send 1]:\n%s", dumpScreen(a.comp.scr))
	}
	a.comp.handleWindowResize(36, 18)
	a.comp.renderFrame()
	narrowTxt := dumpScreen(a.comp.scr)
	if !strings.Contains(narrowTxt, "Send 1") || strings.Contains(narrowTxt, "+Comment") {
		t.Fatalf("36-col header should use compact pills with Send 1:\n%s", narrowTxt)
	}
	a.comp.handleWindowResize(140, 24)
	a.panels.drawerOpen = true
	a.comp.renderFrame()
	wideTxt := dumpScreen(a.comp.scr)
	if !strings.Contains(wideTxt, "Wrap") || !strings.Contains(wideTxt, "@Ref") || !strings.Contains(wideTxt, "+Comment") || !strings.Contains(wideTxt, "Clear") {
		t.Fatalf("desktop wide viewer should render full pills:\n%s", wideTxt)
	}
	a.comp.handleWindowResize(52, 18)
	a.comp.renderFrame()

	// Drag selection across rows sets d.selecting & range.
	onMove, onEnd, ok := a.input.hitmap.dispatchDragStart(d.diff.lastRect.Min.X+2, d.diff.lastRect.Min.Y)
	if !ok || onMove == nil {
		t.Fatal("expected diff body drag handler registered")
	}
	onMove(d.diff.lastRect.Min.X+2, d.diff.lastRect.Min.Y+2)
	onEnd(d.diff.lastRect.Min.X+2, d.diff.lastRect.Min.Y+2)
	if !d.diff.selecting {
		t.Fatal("expected drag to enable visual selection")
	}

	// Every theme maintains readable drawn scr.CellAt cells (>= 3.0 footer) and distinct add/del rows.
	assertDrawnDiffThemeContrast(t, a, d)
}

func assertDrawnDiffThemeContrast(t *testing.T, a *App, d *drawerState) {
	t.Helper()
	origPal, origTheme := a.pal, a.theme
	defer func() { a.pal, a.theme = origPal, origTheme }()
	a.comp.handleWindowResize(120, 24)
	pals := testBuiltInPalettes()
	for name := range pals {
		pal := pals[name]
		a.pal = pal
		a.theme = deriveTheme(&pal)
		a.comp.renderFrame()
		fy := d.diff.lastRect.Max.Y - 1
		for fx := d.diff.lastRect.Min.X + 1; fx < d.diff.lastRect.Max.X-1; fx++ {
			cell := a.comp.scr.CellAt(fx, fy)
			if cell == nil || cell.Content == "" || cell.Content == " " {
				continue
			}
			if r := contrastRatio(cell.Style.Fg, cell.Style.Bg); r < minMutedContrast {
				t.Fatalf("theme %s drawn footer cell (%d,%d)=%q contrast %.2f < %.2f", name, fx, fy, cell.Content, r, minMutedContrast)
			}
		}
		if dist := rgbDistance(d.diff.rowBg(preview.DiffDel, false, false), a.theme.CanvasBg); dist < 12 {
			t.Fatalf("theme %s deleted row bg too close to CanvasBg (dist=%.2f)", name, dist)
		}
		if dist := rgbDistance(d.diff.rowBg(preview.DiffAdd, false, false), a.theme.CanvasBg); dist < 12 {
			t.Fatalf("theme %s added row bg too close to CanvasBg (dist=%.2f)", name, dist)
		}
	}
}

func testBuiltInPalettes() map[string]ship.Palette {
	hex := func(r, g, b uint8) color.RGBA { return color.RGBA{R: r, G: g, B: b, A: 0xff} }
	return map[string]ship.Palette{
		"catppuccin_latte": normalizePalette(&ship.Palette{
			Name: "catppuccin_latte",
			Bg:   hex(0xef, 0xf1, 0xf5), Text: hex(0x4c, 0x4f, 0x69), Subtext: hex(0x6c, 0x6f, 0x85), Muted: hex(0x9c, 0xa0, 0xb0),
			Focus: hex(0x1e, 0x66, 0xf5), Accent: hex(0x88, 0x39, 0xef), Green: hex(0x40, 0xa0, 0x2b), Red: hex(0xd2, 0x0f, 0x39),
			Blue: hex(0x1e, 0x66, 0xf5), Yellow: hex(0xdf, 0x8e, 0x1d), Border: hex(0xbc, 0xc0, 0xcc), SurfaceHi: hex(0xcc, 0xd0, 0xda),
		}),
		"nord": normalizePalette(&ship.Palette{
			Name: "nord",
			Bg:   hex(0x2e, 0x34, 0x40), Text: hex(0xec, 0xef, 0xf4), Subtext: hex(0xd8, 0xde, 0xe9), Muted: hex(0x4c, 0x56, 0x6a),
			Focus: hex(0x88, 0xc0, 0xd0), Accent: hex(0x81, 0xa1, 0xc1), Green: hex(0xa3, 0xbe, 0x8c), Red: hex(0xbf, 0x61, 0x6a),
			Blue: hex(0x5e, 0x81, 0xac), Yellow: hex(0xeb, 0xcb, 0x8b), Border: hex(0x43, 0x4c, 0x5e), SurfaceHi: hex(0x3b, 0x42, 0x52),
		}),
		"vantablack": normalizePalette(&ship.Palette{
			Name: "vantablack",
			Bg:   hex(0x05, 0x05, 0x05), Muted: hex(0x22, 0x22, 0x22), Red: hex(0x66, 0x11, 0x11),
		}),
	}
}

func TestDiffReviewR4WrappedCommentLandingAndKeepCursorReset(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 80, 20)
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open = true
	d.diff.repoRoot = dir
	d.diff.relPath = "wrap.go"
	d.diff.displayPath = "wrap.go"
	d.diff.wrap = true
	d.diff.wrapSet = true
	d.diff.lastRect = uv.Rect(0, 0, 32, 16)
	longCtx := "this is a long unchanged context line that wraps into multiple visual rows above the change"
	d.diff.commentStore().setRepo(dir)
	d.diff.commentStore().composer = diffCommentComposer{
		active: true, repoRoot: dir, repoPath: "wrap.go", displayPath: "wrap.go", newStart: 1, body: "saved above change",
	}
	d.diff.commentStore().saveFromComposer()
	loaded := &preview.DiffContent{
		RepoRoot: dir, RelPath: "wrap.go", DisplayPath: "wrap.go",
		Lines: []preview.DiffLine{
			{Kind: preview.DiffHunk, Spans: []preview.Span{{Text: "@@ -1,2 +1,2 @@"}}, Raw: "@@ -1,2 +1,2 @@"},
			{Kind: preview.DiffContext, OldLine: 1, NewLine: 1, Spans: []preview.Span{{Text: longCtx}}, Raw: longCtx},
			{Kind: preview.DiffAdd, NewLine: 2, Spans: []preview.Span{{Text: "FIRST_CHANGE"}}, Raw: "FIRST_CHANGE"},
		},
	}
	d.diff.gen++
	d.diff.applyLoadedDiff(d.diff.gen, loaded)
	rows := d.diff.displayRows(d.diff.contentWrapWidth())
	if d.diff.cursor >= len(rows) || rows[d.diff.cursor].kind != preview.DiffAdd || rows[d.diff.cursor].raw != "FIRST_CHANGE" {
		t.Fatalf("landing cursor missed wrapped/comment-offset FIRST_CHANGE: cursor=%d row=%+v", d.diff.cursor, rows[d.diff.cursor])
	}

	// Pressing 'r' sets keepCursorOnLoad; opening a different file resets it immediately.
	a.panels.focusPanel(panelDiffViewer)
	d.diff.cursor = len(rows) - 1
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Text: "r"})
	if !d.diff.keepCursorOnLoad {
		t.Fatal("'r' key in DIFF must set keepCursorOnLoad")
	}
	d.diff.openChange(&drawerChangeEntry{xy: " M", code: "M", path: "second.go", hasUnstaged: true}, dir, "", true)
	if d.diff.keepCursorOnLoad {
		t.Fatal("openChange must reset keepCursorOnLoad")
	}
	waitBG(a)
}
