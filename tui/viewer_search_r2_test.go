package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestSearchRound3EscOriginRestoreAndLockedKeep(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 140, 30)
	d := &a.panels.drawer
	d.files = []drawerFileEntry{
		{relPath: "alpha.txt", name: "alpha.txt"},
		{relPath: "docs", name: "docs", isDir: true},
		{relPath: "main.go", name: "main.go"},
		{relPath: "pic.png", name: "pic.png"},
	}
	d.changes = []drawerChangeEntry{
		{code: "M", path: "alpha.txt"},
		{code: "M", path: "main.go"},
		{code: "??", path: "pic.png"},
	}
	d.viewer.openPath(dir, "main.go", false)
	waitBG(a)
	a.comp.renderFrame()

	// FILES: Esc while typing "/png" restores cursor to main.go AND viewer preview to main.go.
	a.panels.focus = panelFiles
	a.panels.cursor[panelFiles] = 2 // main.go
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "png")
	waitBG(a)
	if d.viewer.relPath != "pic.png" {
		t.Fatalf("expected live preview pic.png while typing, got %q", d.viewer.relPath)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	waitBG(a)
	if d.filter.isActive(panelFiles) || d.filter.isEditing(panelFiles) {
		t.Fatal("Esc while typing should clear & exit editing")
	}
	if got := d.files[a.panels.cursor[panelFiles]].relPath; got != "main.go" {
		t.Fatalf("Esc while typing lost FILES origin: got %q, want main.go", got)
	}
	if d.viewer.relPath != "main.go" {
		t.Fatalf("Esc while typing lost viewer preview: got %q, want main.go", d.viewer.relPath)
	}

	// FILES: Enter locks filter, moving to chosen filtered row + Esc keeps chosen row.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "png")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if got := d.files[a.panels.cursor[panelFiles]].relPath; got != "pic.png" {
		t.Fatalf("locked Enter+Esc lost chosen FILES row: got %q, want pic.png", got)
	}

	// CHANGES: Esc while typing restores originPath; Enter+Esc keeps chosen filtered row.
	a.panels.focus = panelChanges
	a.panels.cursor[panelChanges] = 1 // main.go
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "png")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if got := d.changes[a.panels.cursor[panelChanges]].path; got != "main.go" {
		t.Fatalf("Esc while typing lost CHANGES origin: got %q, want main.go", got)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "png")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if got := d.changes[a.panels.cursor[panelChanges]].path; got != "pic.png" {
		t.Fatalf("locked Enter+Esc lost chosen CHANGES row: got %q, want pic.png", got)
	}
}

func TestSearchRound3FilteredRefreshAllThreePathsMiddleMatch(t *testing.T) {
	a, _, _ := seedViewerApp(t, 140, 30)
	d := &a.panels.drawer
	// Non-matching entries before AND extra matching entries after target (middle of matches).
	d.files = []drawerFileEntry{
		{relPath: "0_skip.txt", name: "0_skip.txt"},
		{relPath: "a_match.go", name: "a_match.go"},
		{relPath: "b_target.go", name: "b_target.go"},
		{relPath: "c_match.go", name: "c_match.go"},
		{relPath: "z_skip.txt", name: "z_skip.txt"},
	}
	d.changes = []drawerChangeEntry{
		{code: "M", path: "0_skip.txt"},
		{code: "??", path: "a_match.go"},
		{code: "??", path: "b_target.go"},
		{code: "??", path: "c_match.go"},
		{code: "M", path: "z_skip.txt"},
	}
	d.filter.files.query = ".go"
	d.filter.changes.query = "??"
	a.panels.cursor[panelFiles] = 1   // b_target.go (middle of 3 matches)
	a.panels.cursor[panelChanges] = 1 // b_target.go (middle of 3 matches)

	prependedFiles := append([]drawerFileEntry{
		{relPath: "00_other.txt", name: "00_other.txt"},
		{relPath: "00_first.go", name: "00_first.go"},
	}, d.files...)
	prependedChanges := append([]drawerChangeEntry{
		{code: "M", path: "00_other.txt"},
		{code: "??", path: "00_first.go"},
	}, d.changes...)

	// 1. applyFilesRetention (FILES) via applyFullSnapshot + 2. applyFullSnapshot (CHANGES).
	d.applyFullSnapshot(&drawerFullSnapshot{
		filesGen:       d.filesGen,
		sameCwd:        true,
		prevFileRel:    d.currentFileRelPath(),
		prevChangePath: d.currentChangePath(),
		files:          prependedFiles,
		gitSnap:        drawerGitSnapshot{changes: prependedChanges},
	})
	if got := d.currentFileRelPath(); got != "b_target.go" {
		t.Fatalf("applyFilesRetention got %q, want b_target.go", got)
	}
	if got := d.currentChangePath(); got != "b_target.go" {
		t.Fatalf("applyFullSnapshot CHANGES got %q, want b_target.go", got)
	}

	// 3. applyFilesOnlySnapshot (non-reveal refresh / dir expand while filtered).
	morePrepended := append([]drawerFileEntry{{relPath: "000_top.go", name: "000_top.go"}}, prependedFiles...)
	d.applyFilesOnlySnapshot(&drawerFilesSnapshot{
		startRel:  "b_target.go",
		targetRel: "b_target.go",
		isReveal:  false,
		files:     morePrepended,
	})
	if got := d.currentFileRelPath(); got != "b_target.go" {
		t.Fatalf("applyFilesOnlySnapshot non-reveal got %q, want b_target.go", got)
	}
}

func TestSearchRound3FilteredListActionsToastsAndSuperSlash(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 140, 30)
	d := &a.panels.drawer
	d.files = []drawerFileEntry{
		{relPath: "skip.txt", name: "skip.txt"},
		{relPath: "main.go", name: "main.go"},
		{relPath: "sub", name: "sub", isDir: true},
	}
	d.changes = []drawerChangeEntry{
		{code: "M", path: "skip.txt"},
		{code: "M", path: "main.go"},
	}
	var opened []string
	d.viewer.openExternalFn = func(name string, args []string) error {
		opened = append(opened, name+":"+strings.Join(args, " "))
		return nil
	}

	// Super+/ must NOT open filter editing.
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Mod: uv.ModSuper})
	if d.filter.isEditing(panelFiles) {
		t.Fatal("Super+/ opened filter editing")
	}

	// Case-insensitive filter renders N/M count & drawn rows; Shift+O, l, Enter act on filtered slice.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "MAIN")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	scr := dumpScreen(a.comp.scr)
	if !strings.Contains(scr, "1/3") || !strings.Contains(scr, "main.go") {
		t.Fatalf("expected 1/3 count and main.go in filtered FILES:\n%s", scr)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'O', Text: "O"})
	if len(opened) != 1 || !strings.Contains(opened[0], filepath.Join(dir, "main.go")) {
		t.Fatalf("filtered Shift+O unexpected opened: %#v", opened)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if d.viewer.relPath != "main.go" || a.panels.focus != panelFileViewer {
		t.Fatalf("filtered Enter did not open main.go in viewer (rel=%q focus=%v)", d.viewer.relPath, a.panels.focus)
	}
	// 'h' returns to FILES; 'l' re-opens main.go in viewer.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'h', Text: "h"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'l', Text: "l"})
	if d.viewer.relPath != "main.go" || a.panels.focus != panelFileViewer {
		t.Fatalf("filtered 'l' did not open main.go (rel=%q focus=%v)", d.viewer.relPath, a.panels.focus)
	}

	// Paste 128-rune cap.
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	a.input.handlePaste(uv.PasteEvent{Content: strings.Repeat("x", 200)})
	if len([]rune(d.filter.files.query)) != maxInlineQueryRunes {
		t.Fatalf("paste exceeded 128-rune cap: %d", len([]rune(d.filter.files.query)))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})

	// Refused '/' shows toast on clean CHANGES, error FILES, and short box.
	d.changes = nil
	a.panels.focus = panelChanges
	a.toast = toastState{}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	if !a.toast.visible {
		t.Fatal("expected toast when '/' refused on clean CHANGES")
	}
	d.fileErr = "boom"
	a.panels.focus = panelFiles
	a.toast = toastState{}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	if !a.toast.visible {
		t.Fatal("expected toast when '/' refused on error FILES")
	}
}

func TestSearchRound3ViewerHighlightsGraphemesFooterXAndLoadingSlash(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer
	sample := "FOO first\ncafe\u0301 👨‍👩‍👧‍👦 ❤️ foo\nplain\nFoo last\n"
	if err := os.WriteFile(filepath.Join(dir, "hl.txt"), []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	v.openPath(dir, "hl.txt", true)
	waitBG(a)
	a.comp.renderFrame()

	// Search starting from cursor row 1 picks row 1 first (case-insensitive "foo").
	v.cursor = 1
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "foo")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	if v.cursor != 1 {
		t.Fatalf("expected search from cursor 1 to land on row 1, got %d", v.cursor)
	}
	assertDrawnSearchCells(t, a, v)

	// Grapheme clusters intact on row 1 when highlighting "cafe\u0301" and ZWJ emoji.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "cafe\u0301")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	assertGraphemeCellExists(t, a.comp.scr, "e\u0301")
	assertGraphemeCellExists(t, a.comp.scr, "👨‍👩‍👧‍👦")
	assertGraphemeCellExists(t, a.comp.scr, "❤️")

	// Clickable '×' in viewer footer clears active search.
	if x, y, ok := findTextCellOnRowContaining(a.comp.scr, "Esc clear", "×"); ok {
		_, _, _ = a.input.hitmap.dispatchClick(x, y)
	} else {
		t.Fatalf("expected '×' button in viewer search footer:\n%s", dumpScreen(a.comp.scr))
	}
	if viewerSearchOf(v, false).isActive() {
		t.Fatal("clicking viewer footer '×' did not clear search")
	}

	// File switch clears active search.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "foo")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	v.openPath(dir, "main.go", true)
	waitBG(a)
	if viewerSearchOf(v, false).isActive() {
		t.Fatal("file switch did not clear viewer search")
	}

	// Fast '/' while viewer is still loading captures query without leaking 'e'.
	var spawned int
	v.spawnEditorFn = func(_ []string, _ string) { spawned++ }
	v.openPath(dir, "hl.txt", true) // loading == true right now
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "cafe")
	if spawned != 0 || !viewerSearchOf(v, false).isEditing() {
		t.Fatalf("fast '/' while loading leaked 'e' (spawned=%d editing=%v)", spawned, viewerSearchOf(v, false).isEditing())
	}
	waitBG(a)
	if s := viewerSearchOf(v, false); s == nil || len(s.matches) != 1 || v.cursor != 1 {
		t.Fatalf("fast '/' while loading did not recompute matches after load: %+v cursor=%d", s, v.cursor)
	}

	// Fast '/' while loading a non-searchable image cancels editing and shows toast.
	a.toast = toastState{}
	v.openPath(dir, "pic.png", true)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "e")
	waitBG(a)
	if spawned != 0 || viewerSearchOf(v, false).isEditing() || !a.toast.visible {
		t.Fatalf("non-searchable load did not cancel search with toast (spawned=%d editing=%v toast=%+v)", spawned, viewerSearchOf(v, false).isEditing(), a.toast)
	}
}

func assertDrawnSearchCells(t *testing.T, a *App, v *fileViewerState) {
	t.Helper()
	wantActiveBg := a.pal.Focus
	wantOtherBg := a.theme.YellowSubtle
	foundActive, foundOther := false, false
	b := a.comp.scr.Bounds()
	for row := b.Min.Y; row < b.Max.Y; row++ {
		for col := b.Min.X; col < b.Max.X; col++ {
			c := a.comp.scr.CellAt(col, row)
			if c == nil || c.Content == "" {
				continue
			}
			if c.Style.Bg == wantActiveBg && c.Style.Attrs&uv.AttrBold != 0 {
				foundActive = true
			}
			if c.Style.Bg == wantOtherBg && c.Style.Underline == uv.UnderlineSingle {
				foundOther = true
			}
		}
	}
	if !foundActive || !foundOther {
		t.Fatalf("expected drawn active+other match styles (active=%v other=%v)\n%s", foundActive, foundOther, dumpScreen(a.comp.scr))
	}
	_ = v
}

func assertGraphemeCellExists(t *testing.T, scr uv.Screen, want string) {
	t.Helper()
	b := scr.Bounds()
	for row := b.Min.Y; row < b.Max.Y; row++ {
		for col := b.Min.X; col < b.Max.X; col++ {
			if c := scr.CellAt(col, row); c != nil && c.Content == want {
				return
			}
		}
	}
	t.Fatalf("grapheme cell %q not found intact on screen:\n%s", want, dumpScreen(scr))
}
