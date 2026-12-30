package tui

import (
	"path/filepath"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
)

func TestDiffMultiFileCommentsComposeEditDeletePersistAndSend(t *testing.T) {
	a, dir, st := seedViewerApp(t, 150, 32)
	// Enable bracketed paste (?2004h) on active terminal so multi-line comment Send is allowed.
	if _, err := a.runtimes["t1"].vt.Write([]byte("\x1b[?2004h")); err != nil {
		t.Fatal(err)
	}
	d := &a.panels.drawer
	d.cwd = dir
	d.repoRoot = dir
	d.loaded = true
	d.changes = []drawerChangeEntry{
		{code: "M", path: "a.go", hasUnstaged: true},
		{code: "M", path: "sub/b.go", hasUnstaged: true},
		{code: "D", path: "old.txt", hasUnstaged: true},
	}

	// Author comment on a.go line 12 via inline composer ('c' ... Enter).
	d.diff.open = true
	d.diff.relPath = "a.go"
	d.diff.displayPath = "a.go"
	d.diff.content = &preview.DiffContent{
		RelPath: "a.go", DisplayPath: "a.go",
		Lines: []preview.DiffLine{
			{Kind: preview.DiffAdd, NewLine: 12, Spans: []preview.Span{{Text: "return err", Role: preview.RoleKeyword}}, Raw: "return err"},
		},
	}
	a.panels.focusPanel(panelDiffViewer)
	d.diff.cursor = 0
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	if !a.panels.isInlineFilterEditing() {
		t.Fatal("expected composer captured by isInlineFilterEditing()")
	}
	typeKeys(a, "handle nil")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if d.diff.commentStore().total() != 1 {
		t.Fatalf("expected 1 saved comment, got %d", d.diff.commentStore().total())
	}

	// Editing existing comment via 'c' pre-fills body.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	if d.diff.commentStore().composer.body != "handle nil" {
		t.Fatalf("expected pre-filled body, got %q", d.diff.commentStore().composer.body)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "wrap err")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})

	// Second comment on deleted line (OldLine only -> never ':L0').
	d.diff.relPath = "old.txt"
	d.diff.displayPath = "old.txt"
	d.diff.content = &preview.DiffContent{
		RelPath: "old.txt", DisplayPath: "old.txt",
		Lines: []preview.DiffLine{
			{Kind: preview.DiffDel, OldLine: 5, Spans: []preview.Span{{Text: "gone()", Role: preview.RolePlain}}, Raw: "gone()"},
		},
	}
	d.diff.gen++
	d.diff.cursor = 0
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	a.input.handlePaste(uv.PasteEvent{Content: "why\nremoved?\x01"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})

	// Third comment inside folder sub/b.go -> verify folder aggregation badge & persistence across same-cwd refresh.
	d.diff.commentStore().composer = diffCommentComposer{
		active: true, repoPath: "sub/b.go", displayPath: "sub/b.go", newStart: 3, newEnd: 7, excerpt: "ok()", body: "check",
	}
	d.diff.commentStore().saveFromComposer()
	if d.diff.commentStore().countForDir("sub") != 1 || d.diff.commentStore().total() != 3 {
		t.Fatalf("unexpected comment counts: dir=%d total=%d", d.diff.commentStore().countForDir("sub"), d.diff.commentStore().total())
	}
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "Send 3") {
		t.Fatalf("expected [Send 3] header pill:\n%s", dumpScreen(a.comp.scr))
	}

	// Single-go Shift+S sends deterministic formatted prompt, clears store, and focuses panelNone.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'S', Mod: uv.ModShift, ShiftedCode: 'S', Text: "S"})
	got := st.inputString()
	for _, want := range []string{"Review comments (3):", "@a.go:L12", "wrap err", "@old.txt (deleted L5)", "why removed?", "@sub/b.go:L3-L7", "check"} {
		if !strings.Contains(got, want) {
			t.Fatalf("sent prompt missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, ":L0") {
		t.Fatalf("sent prompt leaked :L0:\n%s", got)
	}
	if d.diff.commentStore().total() != 0 || a.panels.focus != panelNone {
		t.Fatalf("expected store cleared & focus=panelNone after send (total=%d focus=%v)", d.diff.commentStore().total(), a.panels.focus)
	}

	// Delete comment with 'd' and verify repoRoot-keyed persistence.
	assertDeleteAndRepoRootPersistence(t, a, d, dir)
}

func assertDeleteAndRepoRootPersistence(t *testing.T, a *App, d *drawerState, dir string) {
	t.Helper()
	d.diff.relPath = "a.go"
	d.diff.displayPath = "a.go"
	d.diff.content = &preview.DiffContent{
		RelPath: "a.go", DisplayPath: "a.go",
		Lines: []preview.DiffLine{{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: "x"}}, Raw: "x"}},
	}
	d.diff.gen++
	d.diff.open = true
	a.panels.focus = panelDiffViewer
	d.diff.cursor = 0
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	typeKeys(a, "temp")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'd', Text: "d"})
	if d.diff.commentStore().total() != 0 {
		t.Fatal("d did not delete comment on cursor line")
	}

	// repoRoot-keyed comments persist across cwd change and temporary remote switch.
	d.diff.commentStore().setRepo(dir)
	d.diff.commentStore().composer = diffCommentComposer{active: true, repoRoot: dir, repoPath: "a.go", displayPath: "a.go", newStart: 1, body: "leftover"}
	d.diff.commentStore().saveFromComposer()
	d.cwd = filepath.Join(t.TempDir(), "other")
	d.maybeRefresh()
	d.diff.commentStore().setRepo(dir)
	if d.diff.commentStore().total() != 1 {
		t.Fatalf("repoRoot-keyed comment should survive cwd change, got %d", d.diff.commentStore().total())
	}
	d.resetRemoteState()
	d.diff.commentStore().setRepo(dir)
	if d.diff.commentStore().total() != 1 {
		t.Fatalf("repoRoot-keyed comment should survive remote switch, got %d", d.diff.commentStore().total())
	}
}
