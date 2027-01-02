package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

func findVScrollBarCol(scr uv.Screen, box uv.Rectangle) (col, topY, botY int, ok bool) {
	for x := box.Max.X - 1; x >= box.Min.X; x-- {
		first, last := -1, -1
		for y := box.Min.Y; y < box.Max.Y; y++ {
			c := scr.CellAt(x, y)
			if c != nil && (c.Content == "│" || c.Content == "┃") {
				if first < 0 {
					first = y
				}
				last = y
			}
		}
		if first >= 0 && last >= first {
			return x, first, last, true
		}
	}
	return 0, 0, 0, false
}

func TestVScrollPanelsDesktopAndMobile(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 18
	a.comp.scr.Resize(120, 18)
	a.cfg.SidebarVisible = true
	a.panels.drawerOpen = true
	a.panels.filesFolded = false
	a.panels.changesFolded = false
	a.panels.drawer.cwd = t.TempDir()
	a.panels.drawer.loaded = true

	// Seed overflowing spaces (with pinned group spacer) and terminals.
	terms := make([]ship.Terminal, 0, 10)
	for i := range 10 {
		addr := fmt.Sprintf("t%d", i+1)
		terms = append(terms, ship.Terminal{Address: addr, State: "live"})
		spID := fmt.Sprintf("sp-%d", i)
		a.session.CreateSpaceWithIDs("", spID, fmt.Sprintf("space-%d", i), "", fmt.Sprintf("tb-%d", i), "main", addr)
		if i < 2 {
			a.session.ToggleSpacePinned("", spID)
		}
	}
	a.session.ApplyInitial(0, terms)
	// Seed overflowing FILES and CHANGES lists.
	for i := range 20 {
		a.panels.drawer.files = append(a.panels.drawer.files, drawerFileEntry{
			name: fmt.Sprintf("file-%02d.go", i), relPath: fmt.Sprintf("file-%02d.go", i),
		})
		a.panels.drawer.changes = append(a.panels.drawer.changes, drawerChangeEntry{
			code: "M", xy: " M", path: fmt.Sprintf("mod-%02d.go", i),
		})
	}

	a.comp.renderFrame()
	layout := a.currentBentoLayout()
	spBox, herdBox := allocateSidebarBoxes(layout.side, 14, false, false)
	filesBox, changesBox := allocateDrawerBoxes(layout.drawer, false, false)

	for _, tc := range []struct {
		name string
		box  uv.Rectangle
		sc   *listScroll
	}{
		{"SPACES", spBox, &a.panels.spacesScroll},
		{"HERD", herdBox, &a.panels.herdScroll},
		{"FILES", filesBox, &a.panels.drawer.filesScroll},
		{"CHANGES", changesBox, &a.panels.drawer.changesScroll},
	} {
		col, topY, botY, ok := findVScrollBarCol(a.comp.scr, uv.Rect(tc.box.Min.X+1, tc.box.Min.Y+2, tc.box.Dx()-2, tc.box.Dy()-3))
		if !ok {
			t.Fatalf("%s missing vertical scrollbar in:\n%s", tc.name, dumpScreen(a.comp.scr))
		}
		// Dragging thumb to bottom moves scroll offset > 0 and does not click a row.
		onMove, _, ok := a.input.hitmap.dispatchDragStart(col, topY)
		if !ok {
			t.Fatalf("%s scrollbar column %d not draggable", tc.name, col)
		}
		if onMove != nil {
			onMove(col, botY)
		}
		if tc.sc.offset <= 0 {
			t.Fatalf("%s scrollbar drag to bottom did not advance offset (got %d)", tc.name, tc.sc.offset)
		}
	}

	// Verify SPACES scrollbar stays visible on mobile too.
	a.comp.width, a.comp.height = 60, 12
	a.comp.scr.Resize(60, 12)
	a.panels.focus = panelSpaces
	a.panels.spacesScroll.offset = 0
	a.comp.renderFrame()
	mLayout := a.currentBentoLayout()
	if _, _, _, ok := findVScrollBarCol(a.comp.scr, uv.Rect(mLayout.mobilePanel.Min.X+1, mLayout.mobilePanel.Min.Y+2, mLayout.mobilePanel.Dx()-2, mLayout.mobilePanel.Dy()-3)); !ok {
		t.Fatalf("mobile SPACES missing vertical scrollbar:\n%s", dumpScreen(a.comp.scr))
	}
}

func TestVScrollFileViewerAndEmpty(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 16)
	v := &a.panels.drawer.viewer
	v.open, v.cwd, v.relPath, v.wrap, v.wrapSet = true, dir, "long.go", false, true
	lines := make([]preview.StyledLine, 30)
	for i := range lines {
		txt := fmt.Sprintf("line-%02d ", i+1)
		if i == 0 {
			txt += strings.Repeat("abcdefghij", 14)
		}
		lines[i] = preview.StyledLine{SourceLine: i + 1, OrigLine: i + 1, Spans: []preview.Span{{Text: txt, Role: preview.RolePlain}}}
	}
	v.content = &preview.Content{Kind: preview.KindCode, Lines: len(lines), StyledLines: lines}
	a.panels.focusPanel(panelFileViewer)
	a.comp.renderFrame()

	vBarX, hBarY := v.lastRect.Max.X-1, v.lastRect.Max.Y-2
	assertVScrollCornerClear(t, a.comp.scr, vBarX, v.lastRect.Min.Y, hBarY)
	origCur := v.cursor
	assertVScrollDragOnlyScrolls(t, &a.input.hitmap, vBarX, v.lastRect.Min.Y, hBarY-1, func() int { return v.scroll })
	if v.cursor != origCur || v.selecting {
		t.Fatalf("FILE VIEWER vscroll drag mutated selection: cur=%d (want %d) sel=%v", v.cursor, origCur, v.selecting)
	}
	v.wrap, v.scroll = true, 0
	a.comp.renderFrame()
	if c := a.comp.scr.CellAt(vBarX, v.lastRect.Min.Y); c == nil || (c.Content != "┃" && c.Content != "│") {
		t.Fatalf("wrapped FILE VIEWER missing vertical scrollbar at (%d,%d)", vBarX, v.lastRect.Min.Y)
	}
	if strings.Contains(dumpScreen(a.comp.scr), "◂") {
		t.Fatalf("wrapped FILE VIEWER should not render horizontal scrollbar")
	}
	v.content = &preview.Content{Kind: preview.KindText, Lines: 0, StyledLines: nil}
	a.comp.renderFrame()
	if c := a.comp.scr.CellAt(v.lastRect.Max.X-1, v.lastRect.Min.Y); c != nil && (c.Content == "┃" || c.Content == "│") {
		t.Fatalf("empty FILE VIEWER must hide vertical scrollbar")
	}
}

func TestVScrollDiffViewerDualScrollbars(t *testing.T) {
	a, _, _ := seedViewerApp(t, 120, 16)
	d := &a.panels.drawer.diff
	d.open, d.displayPath, d.wrap, d.wrapSet = true, "diff.go", false, true
	dLines := make([]preview.DiffLine, 30)
	for i := range dLines {
		txt := fmt.Sprintf("diff-%02d ", i+1)
		if i == 0 {
			txt += strings.Repeat("xyzw", 35)
		}
		dLines[i] = preview.DiffLine{Kind: preview.DiffAdd, NewLine: i + 1, Raw: txt, Spans: []preview.Span{{Text: txt, Role: preview.RolePlain}}}
	}
	d.content = &preview.DiffContent{Lines: dLines}
	a.panels.focusPanel(panelDiffViewer)
	a.comp.renderFrame()

	dBarX, dHBarY := d.lastRect.Max.X-1, d.lastRect.Max.Y-2
	assertVScrollCornerClear(t, a.comp.scr, dBarX, d.lastRect.Min.Y, dHBarY)
	origCur := d.cursor
	assertVScrollDragOnlyScrolls(t, &a.input.hitmap, dBarX, d.lastRect.Min.Y, dHBarY-1, func() int { return d.scroll })
	if d.cursor != origCur || d.selecting {
		t.Fatalf("DIFF VIEWER vscroll drag mutated selection: cur=%d (want %d) sel=%v", d.cursor, origCur, d.selecting)
	}
}

func assertVScrollCornerClear(t *testing.T, scr uv.Screen, barX, topY, hBarY int) {
	t.Helper()
	if c := scr.CellAt(barX, topY); c == nil || (c.Content != "┃" && c.Content != "│") {
		t.Fatalf("missing vertical scrollbar at (%d,%d), got %+v", barX, topY, c)
	}
	if c := scr.CellAt(barX, hBarY); c != nil && c.Content == "▸" {
		t.Fatalf("horizontal scrollbar overlapped vertical scrollbar corner (%d,%d)", barX, hBarY)
	}
}

func assertVScrollDragOnlyScrolls(t *testing.T, hits *HitMap, x, startY, endY int, getScroll func() int) {
	t.Helper()
	onMove, _, ok := hits.dispatchDragStart(x, startY)
	if !ok {
		t.Fatalf("vertical scrollbar at (%d,%d) not draggable", x, startY)
	}
	if onMove != nil {
		onMove(x, endY)
	}
	if getScroll() <= 0 {
		t.Fatalf("vertical scrollbar drag did not advance scroll offset")
	}
}

func TestVScrollContrastAllBuiltInPalettes(t *testing.T) {
	pals := testBuiltInPalettes()
	for name := range pals {
		pal := pals[name]
		th := deriveTheme(&pal)
		for _, surf := range []struct {
			label string
			bg    uvColor
			muted uvColor
		}{
			{"RailBg", th.RailBg, th.RailMuted},
			{"CanvasBg", th.CanvasBg, th.CanvasMuted},
		} {
			scr := uv.NewScreenBuffer(1, 10)
			drawSurfaceVScroll(scr, nil, &surfaceVScrollSpec{
				rect:    uv.Rect(0, 0, 1, 10),
				scroll:  0,
				total:   40,
				visible: 10,
				colors:  panelVScrollColors(&pal, surf.bg, surf.muted),
			})
			for y := range 10 {
				c := scr.CellAt(0, y)
				if c == nil || (c.Content != "│" && c.Content != "┃") {
					t.Fatalf("theme %s %s missing glyph at y=%d", name, surf.label, y)
				}
				if r := contrastRatio(c.Style.Fg, c.Style.Bg); r < minModalMutedContrast {
					t.Fatalf("theme %s %s %q contrast %.2f < %.1f", name, surf.label, c.Content, r, minModalMutedContrast)
				}
			}
		}
	}
}

func TestVScrollWrappedMarkdownNoRenderLoopAndDiffLineParity(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 16)
	v := &a.panels.drawer.viewer
	v.open, v.cwd, v.relPath, v.wrap, v.wrapSet = true, dir, "README.md", true, true
	var md strings.Builder
	for i := range 25 {
		fmt.Fprintf(&md, "Paragraph %d with enough text to wrap cleanly inside the preview column.\n\n", i+1)
	}
	v.content = &preview.Content{
		Kind: preview.KindMarkdown, HasRendered: true, RawMarkdown: md.String(),
		StyledLines: []preview.StyledLine{{SourceLine: 1, OrigLine: 1, Spans: []preview.Span{{Text: "init", Role: preview.RolePlain}}}},
	}
	c := v.ensureCache()
	c.mdGen, c.mdWidth, c.mdDark, c.mdReady, c.mdRenders = v.gen, v.contentWrapWidth(), isDarkColor(a.pal.Bg), true, 1
	c.mdLines = make([]preview.StyledLine, 30)
	for i := range c.mdLines {
		c.mdLines[i] = preview.StyledLine{SourceLine: i + 1, OrigLine: i + 1, Spans: []preview.Span{{Text: "rendered line", Role: preview.RolePlain}}}
	}
	a.panels.focusPanel(panelFileViewer)
	for range 5 {
		a.comp.renderFrame()
	}
	if c.mdRenders != 1 {
		t.Fatalf("wrapped Markdown with vscroll triggered re-render loop: mdRenders=%d (want 1)", c.mdRenders)
	}
	// Mobile wrapped Markdown stays flat too.
	a.comp.width, a.comp.height = 60, 14
	a.comp.scr.Resize(60, 14)
	a.comp.renderFrame()
	c.mdWidth, c.mdRenders = v.contentWrapWidth(), 1
	for range 5 {
		a.comp.renderFrame()
	}
	if c.mdRenders != 1 {
		t.Fatalf("mobile wrapped Markdown with vscroll triggered re-render loop: mdRenders=%d (want 1)", c.mdRenders)
	}

	// Verify DIFF VIEWER wrap width stays identical to displayRows(contentWrapWidth) with vscroll visible.
	a.comp.width, a.comp.height = 120, 16
	a.comp.scr.Resize(120, 16)
	v.close()
	d := &a.panels.drawer.diff
	d.open, d.displayPath, d.wrap, d.wrapSet = true, "wrap.go", true, true
	dLines := make([]preview.DiffLine, 30)
	for i := range dLines {
		txt := fmt.Sprintf("row-%02d ", i+1) + strings.Repeat("word ", 12)
		dLines[i] = preview.DiffLine{Kind: preview.DiffAdd, NewLine: i + 1, Raw: txt, Spans: []preview.Span{{Text: txt, Role: preview.RolePlain}}}
	}
	d.content = &preview.DiffContent{Lines: dLines}
	a.panels.focusPanel(panelDiffViewer)
	a.comp.renderFrame()
	wantRows := len(d.displayRows(max(10, d.lastRect.Dx()-d.gutterWidth()-2)))
	if wantRows <= d.lastVisible {
		t.Fatalf("expected overflowing wrapped diff rows (%d > %d)", wantRows, d.lastVisible)
	}
	if c := a.comp.scr.CellAt(d.lastRect.Max.X-1, d.lastRect.Min.Y); c == nil || (c.Content != "┃" && c.Content != "│") {
		t.Fatalf("missing wrapped DIFF VIEWER vertical scrollbar")
	}
}
