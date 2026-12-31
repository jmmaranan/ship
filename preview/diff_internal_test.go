package preview

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func gitTestEnv() []string {
	return append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
}

func runGitInternal(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G204: test repo
	cmd.Env = gitTestEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func TestBuildGitDiffArgsSecurityFlags(t *testing.T) {
	args := buildGitDiffArgs(&DiffContent{RepoRoot: "/repo", RelPath: "[id].tsx", Staged: true})
	for _, want := range []string{"--literal-pathspecs", "--no-optional-locks", "core.fsmonitor=false", "--no-ext-diff", "--no-textconv", "--no-color", "--cached", "--", "[id].tsx"} {
		if !slices.Contains(args, want) {
			t.Fatalf("missing required git flag %q in %v", want, args)
		}
	}
}

func TestSanitizeControlAndTabsNoSplicedC1AndInvalidUTF8(t *testing.T) {
	got := SanitizeControlAndTabs("ok\xc2\x07\x9b!\x9b\x00\x7f\u0085\tend")
	if strings.ContainsRune(got, 0x9b) || strings.ContainsRune(got, 0x85) || strings.ContainsRune(got, 0x07) || strings.ContainsRune(got, 0x00) {
		t.Fatalf("control byte/rune survived sanitization: %q", got)
	}
	if !strings.Contains(got, "    end") {
		t.Fatalf("expected tab expansion in %q", got)
	}
	for _, r := range got {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			t.Fatalf("disallowed rune %U in %q", r, got)
		}
	}
}

func TestParseUnifiedDiffBareCRNoPhantomBlankBinaryBodyAndMultiFile(t *testing.T) {
	raw := "diff --git a/a.txt b/a.txt\n" +
		"@@ -1,2 +1,2 @@\n" +
		"-hello\r@@ -900 +900 @@ fake\n" +
		"+Binary files a/x and b/x differ\n" +
		"diff --git a/b.txt b/b.txt\n" +
		"old mode 100644\n" +
		"new mode 100755\n"
	out := DiffContent{RelPath: "a.txt"}
	parseUnifiedDiff(&out, raw)
	if out.Binary {
		t.Fatal("hunk body text 'Binary files ... differ' must not classify diff as binary")
	}
	if len(out.HunkIndices) != 1 {
		t.Fatalf("bare CR injected fake hunk header: hunks=%v lines=%+v", out.HunkIndices, out.Lines)
	}
	// Ensure no phantom blank trailing line and second file header reset inHunk cleanly.
	last := out.Lines[len(out.Lines)-1]
	if last.Kind != DiffMeta || !strings.Contains(last.Raw, "new mode 100755") {
		t.Fatalf("expected mode-only second file meta line, got %+v", last)
	}
	for _, ln := range out.Lines {
		if ln.Kind == DiffAdd && ln.NewLine != 1 {
			t.Fatalf("unexpected line number after bare CR: %+v", ln)
		}
	}
	if out.Lines[2].Kind == DiffDel && strings.ContainsRune(out.Lines[2].Raw, '\r') {
		t.Fatalf("raw CR leaked into line: %q", out.Lines[2].Raw)
	}
}

func TestParseCombinedDiffAndCRLFIndicator(t *testing.T) {
	raw := "diff --cc conflict.txt\n" +
		"@@@ -1,2 -1,2 +1,5 @@@\n" +
		" base\n" +
		"++<<<<<<< HEAD\n" +
		"++ours\n" +
		"++=======\n" +
		"++theirs\n"
	out := DiffContent{RelPath: "conflict.txt"}
	parseUnifiedDiff(&out, raw)
	if len(out.HunkIndices) != 1 {
		t.Fatalf("expected combined hunk index, got %+v", out)
	}
	adds := 0
	for _, ln := range out.Lines {
		if ln.Kind == DiffAdd {
			adds++
		}
	}
	if adds != 4 {
		t.Fatalf("expected 4 combined add lines, got %d (%+v)", adds, out.Lines)
	}

	crlfOut := DiffContent{RelPath: "win.txt"}
	parseUnifiedDiff(&crlfOut, "diff --git a/win.txt b/win.txt\n@@ -1,1 +1,1 @@\n-line\n+line\r\n")
	if !strings.Contains(crlfOut.Lines[0].Raw, "CRLF") {
		t.Fatalf("expected CRLF note when old LF != new CRLF, got %+v", crlfOut.Lines)
	}
	if !strings.Contains(crlfOut.Lines[len(crlfOut.Lines)-1].Raw, "␍") {
		t.Fatalf("expected ␍ indicator on CRLF line, got %+v", crlfOut.Lines[len(crlfOut.Lines)-1])
	}

	// Ordinary word edit inside an all-CRLF file must NOT emit a bogus CRLF note.
	sameCRLF := DiffContent{RelPath: "allcrlf.txt"}
	parseUnifiedDiff(&sameCRLF, "diff --git a/allcrlf.txt b/allcrlf.txt\n@@ -1,1 +1,1 @@\n-old\r\n+new\r\n")
	for _, ln := range sameCRLF.Lines {
		if strings.Contains(ln.Raw, "CRLF") {
			t.Fatalf("unexpected CRLF note for all-CRLF word edit: %+v", sameCRLF.Lines)
		}
	}

	// Combined diff " +" advances oldNum & newNum; " -" (removed from theirs only) advances neither.
	assertCombinedOldNumbering(t)
}

func assertCombinedOldNumbering(t *testing.T) {
	t.Helper()
	combOld := DiffContent{RelPath: "uu.txt"}
	parseUnifiedDiff(&combOld, "diff --cc uu.txt\n@@@ -10,3 -10,3 +10,4 @@@\n  ctx\n +from_theirs\n -theirs_only\n  after\n")
	if len(combOld.Lines) != 6 {
		t.Fatalf("unexpected combined lines: %+v", combOld.Lines)
	}
	if combOld.Lines[3].OldLine != 11 || combOld.Lines[3].NewLine != 11 {
		t.Fatalf("combined ' +' must advance oldNum & newNum: %+v", combOld.Lines[3])
	}
	if combOld.Lines[4].OldLine != 0 || combOld.Lines[4].NewLine != 0 {
		t.Fatalf("combined ' -' must not advance oldNum or newNum: %+v", combOld.Lines[4])
	}
	if combOld.Lines[5].OldLine != 12 || combOld.Lines[5].NewLine != 12 {
		t.Fatalf("line after ' -' must match oldNum=12 & newNum=12: %+v", combOld.Lines[5])
	}
}

func TestReadGitDiffLiteralPathspecsNestedRepoAndMergeConflict(t *testing.T) {
	repo := t.TempDir()
	runGitInternal(t, repo, "init", "-b", "main")
	// Filename with pathspec glob/bracket characters.
	special := "[id].tsx"
	if err := os.WriteFile(filepath.Join(repo, special), []byte("export const a = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitInternal(t, repo, "add", "--", special)
	runGitInternal(t, repo, "commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(repo, special), []byte("export const a = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := ReadGitDiff(context.Background(), &DiffRequest{RepoRoot: repo, RelPath: special, Code: "M"})
	if got.Err != "" || len(got.HunkIndices) != 1 {
		t.Fatalf("literal pathspec [id].tsx failed: %+v", got)
	}

	// Nested repo trailing-slash untracked entry handled cleanly without error.
	nested := ReadGitDiff(context.Background(), &DiffRequest{RepoRoot: repo, RelPath: "subrepo/", Code: "??"})
	if nested.Err != "" || !strings.Contains(nested.Summary, "Nested") {
		t.Fatalf("nested repo entry unexpected: %+v", nested)
	}

	// Real UU merge conflict renders combined diff with hunks and add lines.
	cPath := filepath.Join(repo, "c.txt")
	if err := os.WriteFile(cPath, []byte("start\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitInternal(t, repo, "add", "c.txt")
	runGitInternal(t, repo, "commit", "-m", "base")
	runGitInternal(t, repo, "checkout", "-b", "feat")
	if err := os.WriteFile(cPath, []byte("feat\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitInternal(t, repo, "commit", "-am", "feat")
	runGitInternal(t, repo, "checkout", "main")
	if err := os.WriteFile(cPath, []byte("main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitInternal(t, repo, "commit", "-am", "main")
	mergeCmd := exec.CommandContext(context.Background(), "git", "-C", repo, "merge", "feat") //nolint:gosec // G204: expected conflict
	mergeCmd.Env = gitTestEnv()
	_ = mergeCmd.Run()
	statusOut, sErr := exec.CommandContext(context.Background(), "git", "-C", repo, "status", "--porcelain").Output() //nolint:gosec // G204: test repo
	if sErr != nil || !strings.Contains(string(statusOut), "UU c.txt") {
		t.Fatalf("expected UU merge conflict in c.txt, got status=%q err=%v", string(statusOut), sErr)
	}
	conflict := ReadGitDiff(context.Background(), &DiffRequest{RepoRoot: repo, RelPath: "c.txt", Code: "UU"})
	if conflict.Err != "" || len(conflict.HunkIndices) == 0 {
		t.Fatalf("UU merge conflict diff failed: %+v", conflict)
	}
}
