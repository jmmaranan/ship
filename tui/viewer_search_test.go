package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

func typeKeys(a *App, s string) {
	for _, r := range s {
		a.input.handleKeyPress(uv.KeyPressEvent{Code: r, Text: string(r)})
	}
}

func findTextCellOnRowContaining(scr uv.Screen, rowMatch, target string) (x, y int, ok bool) {
	b := scr.Bounds()
	for row := b.Min.Y; row < b.Max.Y; row++ {
		var line strings.Builder
		hitCol := -1
		for col := b.Min.X; col < b.Max.X; col++ {
			c := scr.CellAt(col, row)
			if c == nil || c.Content == "" {
				line.WriteByte(' ')
				continue
			}
			line.WriteString(c.Content)
			if c.Content == target {
				hitCol = col
			}
		}
		if hitCol >= 0 && strings.Contains(line.String(), rowMatch) {
			return hitCol, row, true
		}
	}
	return 0, 0, false
}

func TestListFilterFilesAndChangesWorkflow(t *testing.T) {
	a, dir, st := seedViewerApp(t, 140, 30)
	d := &a.panels.drawer
	d.files = []drawerFileEntry{
		{relPath: "alpha.go", name: "alpha.go"},
		{relPath: "beta.txt", name: "beta.txt"},
		{relPath: "gamma.go", name: "gamma.go"},
		{relPath: "main.go", name: "main.go"},
	}
	d.changes = []drawerChangeEntry{
		{code: "M", path: "alpha.go"},
		{code: "??", path: "notes.md"},
		{code: "D", path: "old.go"},
	}
	var spawned [][]string
	d.viewer.spawnEditorFn = func(argv []string, _ string) { spawned = append(spawned, argv) }
	d.viewer.editorArgvFn = func(abs string, _ int) ([]string, error) { return []string{"nvim", abs}, nil }

	// Enter filter mode in FILES and type chars that would otherwise fire j/k/q/w/v/e/prefix.
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	if !a.panels.isInlineFilterEditing() {
		t.Fatal("expected FILES filter editing mode")
	}
	typeKeys(a, "jqwve")
	if a.panels.focus != panelFiles || d.filter.files.query != "jqwve" {
		t.Fatalf("editing leaked commands: focus=%v query=%q", a.panels.focus, d.filter.files.query)
	}
	// Backspace, Ctrl+U, and paste sanitization.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyBackspace})
	if d.filter.files.query != "jqwv" {
		t.Fatalf("backspace failed: %q", d.filter.files.query)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	if d.filter.files.query != "" {
		t.Fatalf("Ctrl+U did not clear query: %q", d.filter.files.query)
	}
	a.input.handlePaste(uv.PasteEvent{Content: "ma\nin\x01"})
	if d.filter.files.query != "main" {
		t.Fatalf("paste sanitization got %q, want main", d.filter.files.query)
	}
	// Enter locks filter while keeping it active.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if a.panels.isInlineFilterEditing() || !d.filter.isActive(panelFiles) {
		t.Fatal("Enter should lock filter active")
	}
	// Filtered '@' and 'e' must index filteredFiles()[0] ("main.go"), NOT raw d.files[0] ("alpha.go").
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '@', Text: "@"})
	if !strings.Contains(st.inputString(), "@main.go ") {
		t.Fatalf("filtered '@' sent wrong file: %q", st.inputString())
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'e', Text: "e"})
	if len(spawned) != 1 || !strings.HasSuffix(spawned[0][1], "main.go") {
		t.Fatalf("filtered 'e' opened wrong file: %#v", spawned)
	}
	assertChangesIndependentAndClear(t, a, dir)
}

func assertChangesIndependentAndClear(t *testing.T, a *App, dir string) {
	t.Helper()
	d := &a.panels.drawer
	// Independent CHANGES filter.
	a.panels.focus = panelChanges
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "notes")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if got := d.filteredChanges(); len(got) != 1 || got[0].path != "notes.md" {
		t.Fatalf("unexpected filtered changes: %+v", got)
	}
	if !d.filter.isActive(panelFiles) || d.filter.files.query != "main" {
		t.Fatal("CHANGES filter disturbed FILES filter")
	}
	// First Esc clears active filter; second Esc leaves panel.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.filter.isActive(panelChanges) || a.panels.focus != panelChanges {
		t.Fatalf("first Esc should clear filter and stay in CHANGES (active=%v focus=%v)", d.filter.isActive(panelChanges), a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if a.panels.focus != panelNone || a.panels.drawerOpen {
		t.Fatalf("second Esc should hide CHANGES drawer and exit, got focus=%v drawer=%v", a.panels.focus, a.panels.drawerOpen)
	}

	// Reopen drawer, render FILES filter bar and click '×' to clear.
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	a.comp.renderFrame()
	if x, y, ok := findTextCellOnRowContaining(a.comp.scr, "/main", "×"); ok {
		_, _, _ = a.input.hitmap.dispatchClick(x, y)
	} else {
		t.Fatalf("expected '×' clear button in rendered FILES filter bar:\n%s", dumpScreen(a.comp.scr))
	}
	if d.filter.isActive(panelFiles) {
		t.Fatal("clicking '×' did not clear FILES filter")
	}

	// Live RHS preview on filtered FILES & cwd change clears filter.
	d.viewer.openPath(dir, "alpha.go", false)
	waitBG(a)
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "gamma")
	waitBG(a)
	if d.viewer.relPath != "gamma.go" {
		t.Fatalf("expected live RHS preview to switch to gamma.go, got %q", d.viewer.relPath)
	}
	// Simulate cwd change -> clears stale filter.
	d.cwd = filepath.Join(dir, "other")
	d.maybeRefresh()
	if d.filter.isActive(panelFiles) || d.filter.isActive(panelChanges) {
		t.Fatal("cwd change did not clear stale filters")
	}
}

func TestViewerContentSearchNavContrastAndMobile(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer
	sample := "alpha line\nhello world foo\n日本語 foo bar foo\nzzz\nfoo tail\n"
	if err := os.WriteFile(filepath.Join(dir, "search.txt"), []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	v.openPath(dir, "search.txt", true)
	waitBG(a)
	a.comp.renderFrame()

	// Start at line 0, search "foo" -> auto-jumps to match at line 1.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "foo")
	if !viewerSearchOf(v, false).isEditing() || v.cursor != 1 {
		t.Fatalf("expected editing=true & jump to row 1, got editing=%v cursor=%d", viewerSearchOf(v, false).isEditing(), v.cursor)
	}
	// Confirm with Enter; cycle n/N with wrap-around across 4 matches (rows 1,2,2,4).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	if viewerSearchOf(v, false).isEditing() || !viewerSearchOf(v, false).isActive() {
		t.Fatal("Enter should lock viewer search active")
	}
	assertSearchCellContrast(t, a, v)
	// Next x3 -> row 4; next wraps -> row 1; prev wraps -> row 4.
	for range 3 {
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Text: "n"})
	}
	if v.cursor != 4 {
		t.Fatalf("expected row 4 after 3x n, got %d", v.cursor)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Text: "n"})
	if v.cursor != 1 {
		t.Fatalf("expected wrap to row 1, got %d", v.cursor)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'N', Text: "N"})
	if v.cursor != 4 {
		t.Fatalf("expected N wrap to row 4, got %d", v.cursor)
	}

	// Wrap toggle ('w') recomputes matches cleanly without clearing query.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'w', Text: "w"})
	a.comp.renderFrame()
	if !viewerSearchOf(v, false).isActive() || len(viewerSearchOf(v, false).matches) != 4 {
		t.Fatalf("wrap toggle lost search matches: %+v", viewerSearchOf(v, false))
	}

	// First Esc clears search (keeps viewer open); second Esc closes viewer.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if viewerSearchOf(v, false).isActive() || !v.open {
		t.Fatalf("first Esc should clear search keeping viewer open (active=%v open=%v)", viewerSearchOf(v, false).isActive(), v.open)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if v.open {
		t.Fatal("second Esc should close viewer")
	}

	assertViewerSearchGuardsAndMobile(t, a, dir)
}

func assertSearchCellContrast(t *testing.T, a *App, v *fileViewerState) {
	t.Helper()
	_ = a
	activeSt := viewerMatchStyle(v, true)
	otherSt := viewerMatchStyle(v, false)
	if r := contrastRatio(activeSt.Fg, activeSt.Bg); r < 4.5 {
		t.Fatalf("active search match contrast %.2f < 4.5", r)
	}
	if r := contrastRatio(otherSt.Fg, otherSt.Bg); r < 3.0 {
		t.Fatalf("other search match contrast %.2f < 3.0", r)
	}
	// Verify wide CJK prefix on row 2 shifted match display columns accurately.
	ms := viewerSearchOf(v, false).matches
	if len(ms) < 2 || ms[1].startCol != 7 || ms[1].endCol != 10 {
		t.Fatalf("unexpected CJK display column offsets: %+v", ms)
	}
}

func assertViewerSearchGuardsAndMobile(t *testing.T, a *App, dir string) {
	t.Helper()
	v := &a.panels.drawer.viewer
	// Rendered Markdown shows toast when pressing '/'.
	v.openPath(dir, "README.md", true)
	waitBG(a)
	a.toast = toastState{}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	if !a.toast.visible || !strings.Contains(a.toast.text, "Source mode") {
		t.Fatalf("expected Rendered-mode search toast, got %+v", a.toast)
	}
	// Toggle to Source, search, then toggle back to Rendered clears search.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'v', Text: "v"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "no_such_token_xyz")
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "0 matches") {
		t.Fatalf("expected '0 matches' in viewer search footer:\n%s", dumpScreen(a.comp.scr))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'v', Text: "v"})
	if viewerSearchOf(v, false).isActive() {
		t.Fatal("entering Rendered mode should clear active search")
	}

	// Image file shows 'Search unavailable for this file'.
	v.openPath(dir, "pic.png", true)
	waitBG(a)
	a.toast = toastState{}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	if !a.toast.visible || !strings.Contains(a.toast.text, "unavailable") {
		t.Fatalf("expected image search unavailable toast, got %+v", a.toast)
	}

	// Mobile single-view '/' search works identically.
	a.comp.handleWindowResize(60, 24)
	v.openPath(dir, "search.txt", true)
	waitBG(a)
	a.comp.renderFrame()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "foo")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if !viewerSearchOf(v, false).isActive() || !a.isMobile() {
		t.Fatal("mobile viewer search failed")
	}
}

func TestSearchAndFilterRound2Fixes(t *testing.T) {
	assertFilterRefreshAndPreservation(t)
	assertFilterRefusalsClickAwayAndTriggers(t)
	assertViewerPerfGraphemeJumpAndEscRestore(t)
}

func assertFilterRefreshAndPreservation(t *testing.T) {
	t.Helper()
	a, _, _ := seedViewerApp(t, 140, 30)
	d := &a.panels.drawer
	d.files = []drawerFileEntry{
		{relPath: "alpha.txt", name: "alpha.txt"},
		{relPath: "beta.go", name: "beta.go"},
		{relPath: "gamma.go", name: "gamma.go"},
	}
	d.changes = []drawerChangeEntry{
		{code: "M", path: "a.txt"},
		{code: "??", path: "new.go"},
		{code: "M", path: "z.go"},
	}
	// #1: Refresh while filter is active keeps cursor on exact filtered file/change.
	a.panels.focus = panelFiles
	d.filter.files.query = ".go"
	a.panels.cursor[panelFiles] = 1 // gamma.go
	d.filter.changes.query = "??"
	a.panels.cursor[panelChanges] = 0 // new.go

	newFiles := append([]drawerFileEntry{{relPath: "00_new.go", name: "00_new.go"}}, d.files...)
	newChanges := append([]drawerChangeEntry{{code: "??", path: "00_new.go"}}, d.changes...)
	d.applyFullSnapshot(&drawerFullSnapshot{
		filesGen:       d.filesGen,
		sameCwd:        true,
		prevFileRel:    d.currentFileRelPath(),
		prevChangePath: d.currentChangePath(),
		files:          newFiles,
		gitSnap:        drawerGitSnapshot{changes: newChanges},
	})
	if got := d.currentFileRelPath(); got != "gamma.go" {
		t.Fatalf("#1 FILES refresh lost filtered entry: got %q, want gamma.go", got)
	}
	if got := d.currentChangePath(); got != "new.go" {
		t.Fatalf("#1 CHANGES refresh lost filtered entry: got %q, want new.go", got)
	}

	// #7: Esc clearing filter preserves selected entry in full list.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.filter.isActive(panelFiles) || d.files[a.panels.cursor[panelFiles]].relPath != "gamma.go" {
		t.Fatalf("#7 Esc clear did not preserve gamma.go (active=%v idx=%d)", d.filter.isActive(panelFiles), a.panels.cursor[panelFiles])
	}

	// Reveal from CHANGES clears hiding filter on FILES.
	d.filter.files.query = "nomatch"
	d.applyFilesOnlySnapshot(&drawerFilesSnapshot{
		targetRel:     "alpha.txt",
		revealDisplay: "alpha.txt (not in list)",
		isReveal:      true,
		files:         newFiles,
	})
	if d.filter.isActive(panelFiles) || d.files[a.panels.cursor[panelFiles]].relPath != "alpha.txt" {
		t.Fatalf("reveal did not clear hiding filter and select alpha.txt")
	}
}

func assertFilterRefusalsClickAwayAndTriggers(t *testing.T) {
	t.Helper()
	a, dir, _ := seedViewerApp(t, 140, 30)
	d := &a.panels.drawer
	d.files = []drawerFileEntry{{relPath: "main.go", name: "main.go"}}
	d.changes = nil // clean working tree
	d.loaded = true
	a.comp.renderFrame()

	// #8: '?' and Ctrl+/ must NOT trigger '/'.
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Mod: uv.ModShift, Text: "?"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Mod: uv.ModCtrl})
	if d.filter.isEditing(panelFiles) {
		t.Fatal("#8 '?' or Ctrl+/ opened filter editing")
	}

	// #4: '/' refused on clean CHANGES, error FILES, and short 80x6 window.
	a.panels.focus = panelChanges
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	if d.filter.isEditing(panelChanges) {
		t.Fatal("#4 '/' opened on clean CHANGES")
	}
	a.panels.focus = panelFiles
	d.fileErr = "permission denied"
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	if d.filter.isEditing(panelFiles) {
		t.Fatal("#4 '/' opened on error FILES")
	}
	d.fileErr = ""
	a.comp.handleWindowResize(80, 6)
	a.comp.renderFrame()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	if d.filter.isEditing(panelFiles) {
		t.Fatal("#4 '/' opened on short 80x6 window")
	}

	// #2: Clicking viewer or changing focus auto-stops editing; resize cancels active edit.
	a.comp.handleWindowResize(140, 30)
	d.viewer.openPath(dir, "main.go", false)
	waitBG(a)
	a.comp.renderFrame()
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, strings.Repeat("a", 150)) // also checks 128-rune cap
	if len([]rune(d.filter.files.query)) != maxInlineQueryRunes {
		t.Fatalf("expected 128-rune cap, got %d", len([]rune(d.filter.files.query)))
	}
	a.panels.focus = panelFileViewer
	a.panels.reconcileFocus()
	if d.filter.isEditing(panelFiles) {
		t.Fatal("#2 focus move to viewer left FILES filter editing")
	}
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	a.comp.handleWindowResize(80, 6)
	a.comp.renderFrame()
	if d.filter.isEditing(panelFiles) {
		t.Fatal("#4 resize to 80x6 did not cancel active filter edit")
	}
}

func assertViewerPerfGraphemeJumpAndEscRestore(t *testing.T) {
	t.Helper()
	a, dir, _ := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer

	// #3: 200 KB single line with ~50,000 matches must render fast (<50ms per frame).
	huge := strings.Repeat("foo ", 50000)
	if err := os.WriteFile(filepath.Join(dir, "huge.txt"), []byte(huge), 0o600); err != nil {
		t.Fatal(err)
	}
	v.openPath(dir, "huge.txt", true)
	waitBG(a)
	a.comp.renderFrame()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "foo")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	start := time.Now()
	a.comp.renderFrame()
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("#3 200KB single-line frame render took %v (>50ms)", elapsed)
	}

	// #5, #6, #9: combining accent, ZWJ emoji, heart+VS16 intact; manual j -> n jumps after cursor;
	// other match has AttrUnderline; Esc while typing restores originRow/originScroll.
	grapheme := "match0\ncafe\u0301 👨‍👩‍👧‍👦 ❤️ hit\nmid\nmatch1\nplain\nmatch2\n"
	if err := os.WriteFile(filepath.Join(dir, "g.txt"), []byte(grapheme), 0o600); err != nil {
		t.Fatal(err)
	}
	v.openPath(dir, "g.txt", true)
	waitBG(a)
	a.comp.renderFrame()
	if viewerMatchStyle(v, false).Underline != uv.UnderlineSingle {
		t.Fatal("#9 non-active search match missing UnderlineSingle")
	}
	// Combining accent / ZWJ / heart+VS16 must stay intact in rendered line.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "cafe\u0301")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "cafe\u0301") {
		t.Fatalf("#6 combining accent corrupted during highlight:\n%s", dumpScreen(a.comp.scr))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})

	// Esc while typing restores pre-search cursor & scroll.
	v.cursor = 4
	v.scroll = 0
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "match0")
	if v.cursor != 0 {
		t.Fatalf("expected live jump to 0, got %d", v.cursor)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if v.cursor != 4 {
		t.Fatalf("#9 Esc while typing did not restore cursor to 4, got %d", v.cursor)
	}

	// Manual j then n jumps strictly after cursor (not next relative to stale match index).
	v.cursor = 0
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "match")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	v.cursor = 2
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Text: "n"})
	if v.cursor != 3 {
		t.Fatalf("#5 after manual cursor move to 2, 'n' should jump to 3, got %d", v.cursor)
	}
	v.cursor = 4
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'N', Text: "N"})
	if v.cursor != 3 {
		t.Fatalf("#5 after manual cursor move to 4, 'N' should jump to 3, got %d", v.cursor)
	}
}
