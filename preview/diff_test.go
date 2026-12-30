package preview_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmmaranan/ship/preview"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G204: test git repo
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func TestReadGitDiffTrackedStagedUnbornRenameDeleteBinaryAndUntracked(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")

	// Unborn HEAD staged file.
	mustWrite(t, filepath.Join(repo, "first.go"), []byte("package main\nfunc a() {}\n"))
	runGit(t, repo, "add", "first.go")
	unborn := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{
		RepoRoot: repo, RelPath: "first.go", Code: "A", Staged: true,
	})
	if unborn.Err != "" || len(unborn.HunkIndices) == 0 || !hasDiffKind(unborn.Lines, preview.DiffAdd) {
		t.Fatalf("unborn staged diff unexpected: %+v", unborn)
	}
	runGit(t, repo, "commit", "-m", "init")

	// Both staged & unstaged (MM).
	mustWrite(t, filepath.Join(repo, "first.go"), []byte("package main\nfunc a() { /* staged */ }\n"))
	runGit(t, repo, "add", "first.go")
	mustWrite(t, filepath.Join(repo, "first.go"), []byte("package main\nfunc a() { /* staged */ }\nfunc b() {}\n"))
	staged := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{RepoRoot: repo, RelPath: "first.go", Code: "MM", Staged: true})
	unstaged := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{RepoRoot: repo, RelPath: "first.go", Code: "MM", Staged: false})
	if !strings.Contains(flattenDiff(&staged), "staged") || !strings.Contains(flattenDiff(&unstaged), "func b()") {
		t.Fatalf("MM staged/unstaged mismatch:\nstaged=%s\nunstaged=%s", flattenDiff(&staged), flattenDiff(&unstaged))
	}

	// Rename & delete.
	mustWrite(t, filepath.Join(repo, "old.go"), []byte("package main\n// old\n"))
	mustWrite(t, filepath.Join(repo, "del.txt"), []byte("bye\n"))
	runGit(t, repo, "add", "old.go", "del.txt")
	runGit(t, repo, "commit", "-m", "more")
	runGit(t, repo, "mv", "old.go", "new.go")
	ren := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{RepoRoot: repo, RelPath: "new.go", OldPath: "old.go", Code: "R", Staged: true})
	if ren.Err != "" || !strings.Contains(flattenDiff(&ren), "rename") {
		t.Fatalf("rename diff unexpected: %+v", ren)
	}
	if err := os.Remove(filepath.Join(repo, "del.txt")); err != nil {
		t.Fatal(err)
	}
	del := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{RepoRoot: repo, RelPath: "del.txt", Code: "D"})
	if del.Err != "" || !hasDiffKind(del.Lines, preview.DiffDel) {
		t.Fatalf("deleted diff unexpected: %+v", del)
	}

	assertUntrackedAndSanitization(t, repo)
	assertSymlinkBinaryAndDir(t, repo)
}

func assertUntrackedAndSanitization(t *testing.T, repo string) {
	t.Helper()
	// Untracked regular text file (inside new folder) with control chars & tabs.
	if err := os.MkdirAll(filepath.Join(repo, "newdir"), 0o750); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(repo, "newdir", "u.go"), []byte("package newdir\n\tvar x = \"ok\x01\x7f\u0085\"\n"))
	u := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{RepoRoot: repo, RelPath: "newdir/u.go", Code: "??"})
	if u.Err != "" || !hasDiffKind(u.Lines, preview.DiffAdd) || len(u.HunkIndices) != 1 {
		t.Fatalf("untracked diff unexpected: %+v", u)
	}
	for _, ln := range u.Lines {
		for _, r := range ln.Raw {
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
				t.Fatalf("control rune %U leaked in diff Raw: %q", r, ln.Raw)
			}
		}
	}
}

func assertSymlinkBinaryAndDir(t *testing.T, repo string) {
	t.Helper()
	// Untracked symlink refused safely without following.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	mustWrite(t, outside, []byte("SECRET"))
	if err := os.Symlink(outside, filepath.Join(repo, "link.txt")); err != nil {
		t.Fatal(err)
	}
	sym := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{RepoRoot: repo, RelPath: "link.txt", Code: "??"})
	if !strings.Contains(sym.Summary, "Symlink") || strings.Contains(flattenDiff(&sym), "SECRET") {
		t.Fatalf("symlink was not safely refused: %+v", sym)
	}

	// Binary untracked file detected cleanly.
	mustWrite(t, filepath.Join(repo, "blob.bin"), []byte{0x89, 'P', 'N', 'G', 0x00, 0x01})
	bin := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{RepoRoot: repo, RelPath: "blob.bin", Code: "??"})
	if !bin.Binary || !strings.Contains(bin.Summary, "Binary") {
		t.Fatalf("binary untracked file not detected: %+v", bin)
	}

	// Directory summary.
	dir := preview.ReadGitDiff(context.Background(), &preview.DiffRequest{
		RepoRoot: repo, RelPath: "newdir", IsDir: true, DirFiles: []string{"newdir/u.go"},
	})
	if !dir.IsDir || !strings.Contains(flattenDiff(&dir), "newdir/u.go") || !strings.Contains(flattenDiff(&dir), "Shift+O") {
		t.Fatalf("dir summary unexpected: %+v", dir)
	}
}

func hasDiffKind(lines []preview.DiffLine, want preview.DiffLineKind) bool {
	for i := range lines {
		if lines[i].Kind == want {
			return true
		}
	}
	return false
}

func flattenDiff(d *preview.DiffContent) string {
	var b strings.Builder
	for i := range d.Lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(d.Lines[i].Raw)
	}
	return b.String()
}
