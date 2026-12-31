package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(repo); err == nil {
		repo = resolved
	}
	run := func(args ...string) {
		cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", repo}, args...)...) //nolint:gosec // G204: test git repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "app.go")
	run("commit", "-m", "init")
	// Staged + unstaged edit on app.go (MM), plus nested untracked folder.
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"staged\")\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "app.go")
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"staged\")\n\tprintln(\"unstaged\")\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "newpkg"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "newpkg", "helper.go"), []byte("package newpkg\nfunc Help() int { return 42 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestChangesTreeUncommittedFoldersAndDiffReviewLifecycle(t *testing.T) {
	repo := initTestGitRepo(t)
	a, _, st := seedViewerApp(t, 150, 32)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: repo}})
	d := &a.panels.drawer
	d.cwd = repo
	d.repoRoot = repo
	d.loaded = true
	snap := readDrawerGitStatus(context.Background(), repo)
	if snap.errMsg != "" || snap.repoRoot != repo {
		t.Fatalf("readDrawerGitStatus failed: %+v", snap)
	}
	d.branch, d.repoRoot, d.gitPrefix, d.changes = snap.branch, snap.repoRoot, snap.prefix, snap.changes

	// Tree puts folder row "newpkg" (allUntracked=true, fileCount=1) before root "app.go".
	rows := d.filteredChangeRows()
	if len(rows) != 3 || !rows[0].isDir || rows[0].name != "newpkg" || !rows[0].allUntracked || rows[1].path != "newpkg/helper.go" || rows[2].path != "app.go" {
		t.Fatalf("unexpected CHANGES tree rows: %+v", rows)
	}

	// Collapse folder with Enter / h, reopen with l.
	a.panels.focusPanel(panelChanges)
	a.panels.setCursor(panelChanges, 0)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'h', Text: "h"})
	if !d.diff.changesCollapsed["newpkg"] || len(d.filteredChangeRows()) != 2 {
		t.Fatalf("h did not collapse newpkg: collapsed=%+v rows=%+v", d.diff.changesCollapsed, d.filteredChangeRows())
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'l', Text: "l"})
	if d.diff.changesCollapsed["newpkg"] || len(d.filteredChangeRows()) != 3 {
		t.Fatal("l did not expand newpkg")
	}

	assertDiffReviewInteractions(t, a, st)
}

func assertDiffReviewInteractions(t *testing.T, a *App, st *stubInputStream) {
	t.Helper()
	d := &a.panels.drawer
	// Open MM app.go in diff viewer -> defaults to Unstaged, 's' toggles to Staged.
	a.panels.setCursor(panelChanges, 2)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	a.comp.renderFrame()
	if a.panels.focus != panelDiffViewer || !d.diff.open || d.diff.staged {
		t.Fatalf("expected panelDiffViewer unstaged, focus=%v open=%v staged=%v", a.panels.focus, d.diff.open, d.diff.staged)
	}
	if !strings.Contains(dumpScreen(a.comp.scr), "unstaged") {
		t.Fatalf("expected 'unstaged' in diff viewer:\n%s", dumpScreen(a.comp.scr))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 's', Text: "s"})
	waitBG(a)
	a.comp.renderFrame()
	if !d.diff.staged || !strings.Contains(dumpScreen(a.comp.scr), "staged") {
		t.Fatalf("expected 'staged' after 's' toggle:\n%s", dumpScreen(a.comp.scr))
	}

	// Jump hunk, send @ line ref (requires ?2004h bracketed paste), search with '/', Esc clears search then closes diff viewer.
	_, _ = a.activeRuntime().vt.Write([]byte("\x1b[?2004h"))
	a.input.handleKeyPress(uv.KeyPressEvent{Code: ']', Text: "]"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'j', Text: "j"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '@', Text: "@"})
	if !strings.Contains(st.inputString(), "\x1b[200~@app.go") {
		t.Fatalf("expected bracketed-pasted @app.go line ref, got %q", st.inputString())
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "staged")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	if !d.diff.searchState(false).isActive() {
		t.Fatal("expected diff search active")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.diff.searchState(false).isActive() || !d.diff.open {
		t.Fatal("first Esc should clear diff search keeping viewer open")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.diff.open {
		t.Fatal("second Esc should close diff viewer")
	}
}

func TestDiffViewerContrastMobileAndMutualExclusion(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 150, 32)
	d := &a.panels.drawer
	d.diff.open = true
	d.diff.relPath = "app.go"
	d.diff.displayPath = "app.go"
	d.diff.content = &preview.DiffContent{
		RelPath: "app.go", DisplayPath: "app.go",
		Lines: []preview.DiffLine{
			{Kind: preview.DiffHunk, Spans: []preview.Span{{Text: "@@ -1,2 +1,2 @@", Role: preview.RoleHeading}}, Raw: "@@ -1,2 +1,2 @@"},
			{Kind: preview.DiffDel, OldLine: 1, Spans: []preview.Span{{Text: "old()", Role: preview.RoleFunc}}, Raw: "old()"},
			{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: "new()", Role: preview.RoleFunc}}, Raw: "new()"},
		},
	}
	a.panels.focus = panelDiffViewer
	a.comp.renderFrame()

	// Verify drawn add/del cells maintain >= 4.5 contrast.
	for _, kind := range []preview.DiffLineKind{preview.DiffAdd, preview.DiffDel} {
		bg := d.diff.rowBg(kind, false, false)
		fg := ensureContrast(a.pal.Text, bg, a.pal.Text, contrastInk(bg), minPillContrast)
		if r := contrastRatio(fg, bg); r < minPillContrast {
			t.Fatalf("diff kind %v contrast %.2f < %.2f", kind, r, minPillContrast)
		}
	}

	// Mobile renders compact [←] and [+] in diff viewer and closes back to panelChanges.
	a.comp.handleWindowResize(60, 24)
	a.comp.renderFrame()
	mobScr := dumpScreen(a.comp.scr)
	if !strings.Contains(mobScr, "←") || !strings.Contains(mobScr, " + ") {
		t.Fatalf("mobile diff viewer missing compact [←] / [+]:\n%s", mobScr)
	}

	// Opening a file in FILES closes the diff viewer (mutual exclusion).
	d.viewer.openPath(dir, "main.go", true)
	waitBG(a)
	if d.diff.open || !d.viewer.open {
		t.Fatalf("mutual exclusion failed: diff.open=%v viewer.open=%v", d.diff.open, d.viewer.open)
	}
}
