package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

func TestDiffCommentsR2BracketedPasteGuardAndLiveStreamGuard(t *testing.T) {
	a, dir, st := seedViewerApp(t, 120, 24)
	d := &a.panels.drawer
	d.repoRoot = dir
	d.diff.repoRoot = dir
	d.diff.commentStore().setRepo(dir)
	d.diff.commentStore().composer = diffCommentComposer{
		active: true, repoRoot: dir, repoPath: "a.go", displayPath: "a.go", newStart: 1, body: "do not lose",
	}
	d.diff.commentStore().saveFromComposer()

	// Without bracketed paste (?2004h), Send must refuse and keep comments intact.
	d.sendAllReviewComments()
	if d.diff.commentStore().total() != 1 || st.inputString() != "" {
		t.Fatalf("expected refusal without ?2004h: total=%d sent=%q", d.diff.commentStore().total(), st.inputString())
	}

	// With ?2004h enabled but stream nil, Send must still refuse and keep comments.
	rt := a.runtimes["t1"]
	if _, err := rt.vt.Write([]byte("\x1b[?2004h")); err != nil {
		t.Fatal(err)
	}
	origStream := rt.getStream()
	rt.mu.Lock()
	rt.stream = nil
	rt.mu.Unlock()
	d.sendAllReviewComments()
	if d.diff.commentStore().total() != 1 || st.inputString() != "" {
		t.Fatalf("expected refusal with nil stream: total=%d sent=%q", d.diff.commentStore().total(), st.inputString())
	}

	// Restoring live stream allows Send via bracketed paste.
	rt.mu.Lock()
	rt.stream = origStream
	rt.mu.Unlock()
	d.sendAllReviewComments()
	if d.diff.commentStore().total() != 0 {
		t.Fatalf("expected cleared store after valid send, got %d", d.diff.commentStore().total())
	}
	if !strings.HasPrefix(st.inputString(), "\x1b[200~") || !strings.Contains(st.inputString(), "do not lose") {
		t.Fatalf("expected bracketed paste delivery, got %q", st.inputString())
	}
}

func TestDiffCommentsR2DraftSafetyWrappedCardsTailScrollAndSearchInvalidation(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 64, 16)
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.diff.open = true
	d.diff.repoRoot = dir
	d.diff.relPath = "wrap.go"
	d.diff.displayPath = "wrap.go"
	d.diff.content = &preview.DiffContent{
		RepoRoot: dir, RelPath: "wrap.go", DisplayPath: "wrap.go",
		Lines: []preview.DiffLine{
			{Kind: preview.DiffAdd, NewLine: 1, Spans: []preview.Span{{Text: "needle one"}}, Raw: "needle one"},
			{Kind: preview.DiffAdd, NewLine: 2, Spans: []preview.Span{{Text: "needle two"}}, Raw: "needle two"},
		},
	}
	a.panels.focusPanel(panelDiffViewer)
	a.comp.renderFrame()

	// Start typing comment, click away -> draft survives and restores on 'c'.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	longTail := "prefix-text-0123456789-abcdefghijklmnopqrstuvwxyz-TAILEND"
	a.input.handlePaste(uv.PasteEvent{Content: longTail})
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "TAILEND") {
		t.Fatalf("composer bar did not scroll horizontally to show typing tail:\n%s", dumpScreen(a.comp.scr))
	}
	a.panels.focusPanel(panelChanges)
	a.panels.reconcileInlineEditing()
	a.panels.focusPanel(panelDiffViewer)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	if !strings.Contains(d.diff.commentStore().composer.body, "TAILEND") {
		t.Fatalf("expected unfinished draft restored after click-away, got %q", d.diff.commentStore().composer.body)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})

	// Wrapped comment card spans multiple display rows & search cache invalidates cleanly.
	rows := d.diff.displayRows(30)
	commentRows := 0
	for i := range rows {
		if rows[i].isComment {
			commentRows++
		}
	}
	if commentRows < 2 {
		t.Fatalf("expected wrapped comment card >= 2 rows at width 30, got %d", commentRows)
	}
	s := d.diff.searchState(true)
	s.query = "needle"
	m := d.diff.ensureSearchMatches(rows, 30)
	if len(m) != 2 {
		t.Fatalf("expected 2 matches for 'needle', got %d", len(m))
	}
	beforeSecond := m[1].visIdx
	// Delete comment -> rows shift up -> ensureSearchMatches MUST recompute!
	d.diff.commentStore().deleteByID("wrap.go", rows[1].commentID)
	d.diff.invalidateRows()
	rowsAfter := d.diff.displayRows(30)
	mAfter := d.diff.ensureSearchMatches(rowsAfter, 30)
	if len(mAfter) != 2 || mAfter[1].visIdx >= beforeSecond {
		t.Fatalf("search cache not invalidated after comment delete: before=%d after=%d", beforeSecond, mAfter[1].visIdx)
	}

	// Short height (<= 6) refuses opening composer cleanly.
	a.comp.handleWindowResize(64, 5)
	a.comp.renderFrame()
	if d.diff.commentStore().isEditing() {
		t.Fatal("composer must auto-stop when viewer height cannot render footer")
	}
}

func TestChangesTreeR2DuplicateDAndUntrackedAndNestedRepo(t *testing.T) {
	changes := []drawerChangeEntry{
		{xy: "D ", code: "D", path: "dup.go", hasStaged: true},
		{xy: "??", code: "??", path: "dup.go", hasUnstaged: true},
		{xy: "??", code: "??", path: "subrepo/", hasUnstaged: true},
	}
	rows := buildChangesTree(changes, nil, nil)
	if len(rows) != 3 {
		t.Fatalf("expected 3 distinct rows (D, ??, subrepo/), got %+v", rows)
	}
	if rows[0].key == rows[1].key {
		t.Fatalf("duplicate keys for staged-delete + untracked: %+v", rows)
	}
	if rows[2].isDir || rows[2].name != "subrepo/" {
		t.Fatalf("nested repo trailing-slash should stay single leaf row: %+v", rows[2])
	}
}

func TestDiffCommentsR3DynamicPathRemoteIsolationAndPerAnchorDrafts(t *testing.T) {
	store := newDiffCommentStore()
	store.setRepo("/repo")
	// (a) Authored in repo/ on other/c.go, sent while cwd is repo/sub/ => @../other/c.go
	store.composer = diffCommentComposer{active: true, repoRoot: "/repo", repoPath: "other/c.go", displayPath: "other/c.go", newStart: 4, body: "check c"}
	store.saveFromComposer()
	pSub, _, err := store.formatPrompt("sub/")
	if err != nil || !strings.Contains(pSub, "@../other/c.go:L4") {
		t.Fatalf("expected @../other/c.go:L4 when gitPrefix=sub/, got err=%v prompt=%q", err, pSub)
	}
	// (b) Authored in repo/sub/ on sub/b.go, sent while cwd is repo/ => @sub/b.go
	store.composer = diffCommentComposer{active: true, repoRoot: "/repo", repoPath: "sub/b.go", displayPath: "b.go", newStart: 9, body: "check b"}
	store.saveFromComposer()
	pRoot, _, err := store.formatPrompt("")
	if err != nil || !strings.Contains(pRoot, "@sub/b.go:L9") || !strings.Contains(pRoot, "@other/c.go:L4") {
		t.Fatalf("expected @sub/b.go:L9 & @other/c.go:L4 at root, got err=%v prompt=%q", err, pRoot)
	}

	// Remote isolation: activeRepo="" shows 0 comments while local comments stay intact.
	store.setRepo("")
	if store.total() != 0 {
		t.Fatalf("remote activeRepo must show 0 comments, got %d", store.total())
	}
	store.setRepo("/repo")
	if store.total() != 2 {
		t.Fatalf("local comments must survive remote switch, got %d", store.total())
	}

	// Per-anchor draft survives saving on line B AND survives clear() (Send).
	cpA := diffCommentComposer{active: true, repoRoot: "/repo", repoPath: "a.go", newStart: 1, body: "draft A"}
	store.composer = cpA
	store.stopEditing()
	store.composer = diffCommentComposer{active: true, repoRoot: "/repo", repoPath: "a.go", newStart: 2, body: "saved B"}
	store.saveFromComposer()
	store.clear()
	if body, ok := store.restoreDraftFor(&cpA); !ok || body != "draft A" {
		t.Fatalf("draft A should survive save on line B and Send clear(), got (%q, %v)", body, ok)
	}
	// Send clearing only its own repo leaves otherRepo untouched.
	store.setRepo("/other")
	store.composer = diffCommentComposer{active: true, repoRoot: "/other", repoPath: "x.go", newStart: 1, body: "keep other"}
	store.saveFromComposer()
	store.setRepo("/repo")
	store.clear()
	store.setRepo("/other")
	if store.total() != 1 {
		t.Fatalf("clearing /repo must not wipe /other comments, got %d", store.total())
	}
}

func TestDiffCommentsR4StaleSendGuardGitPrefixAndRemoteMaybeRefresh(t *testing.T) {
	a, dir, st := seedViewerApp(t, 120, 24)
	if _, err := a.runtimes["t1"].vt.Write([]byte("\x1b[?2004h")); err != nil {
		t.Fatal(err)
	}
	d := &a.panels.drawer
	d.repoRoot = dir
	d.gitPrefix = "sub/"
	d.diff.repoRoot = dir
	d.diff.commentStore().setRepo(dir)
	d.diff.commentStore().composer = diffCommentComposer{
		active: true, repoRoot: dir, repoPath: "other/c.go", displayPath: "other/c.go", newStart: 4, body: "wiring check",
	}
	d.diff.commentStore().saveFromComposer()

	// Stale Send guard 1: inFlight blocks send without clearing comments.
	d.inFlight = true
	d.sendAllReviewComments()
	if d.diff.commentStore().total() != 1 || st.inputString() != "" {
		t.Fatalf("inFlight Send must refuse and preserve comments: total=%d sent=%q", d.diff.commentStore().total(), st.inputString())
	}
	d.inFlight = false

	// Stale Send guard 2: active pane cwd changed before refresh completes.
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: t.TempDir()}})
	d.sendAllReviewComments()
	if d.diff.commentStore().total() != 1 || st.inputString() != "" {
		t.Fatalf("cwd-mismatch Send must refuse and preserve comments: total=%d sent=%q", d.diff.commentStore().total(), st.inputString())
	}
	waitBG(a)

	// Restore matching cwd & loaded state -> sendAllReviewComments uses real d.gitPrefix="sub/".
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	d.cwd, d.repoRoot, d.gitPrefix, d.loaded, d.loading, d.inFlight = dir, dir, "sub/", true, false, false
	d.diff.commentStore().setRepo(dir)
	d.sendAllReviewComments()
	if !strings.Contains(st.inputString(), "@../other/c.go:L4") || d.diff.commentStore().total() != 0 {
		t.Fatalf("sendAllReviewComments did not compute dynamic ../ path: %q total=%d", st.inputString(), d.diff.commentStore().total())
	}

	// Real drawer.maybeRefresh() switching to remote clears activeRepo to "" while preserving local byRepo.
	d.diff.commentStore().setRepo(dir)
	d.diff.commentStore().composer = diffCommentComposer{
		active: true, repoRoot: dir, repoPath: "a.go", displayPath: "a.go", newStart: 1, body: "local kept",
	}
	d.diff.commentStore().saveFromComposer()
	a.session.UpsertMachine(&ship.Machine{Name: "peer", State: "connected"})
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: dir},
		{Address: "peer:t9", State: "live", Cwd: "/remote"},
	})
	a.session.CreateSpaceWithIDs("peer", "rsp1", "remote", "/remote", "rtb1", "1", "peer:t9")
	a.session.SelectSpace("peer", "rsp1")
	d.maybeRefresh()
	if !d.remote || d.diff.commentStore().total() != 0 {
		t.Fatalf("remote maybeRefresh must isolate comments (remote=%v total=%d)", d.remote, d.diff.commentStore().total())
	}
	d.diff.commentStore().setRepo(dir)
	if d.diff.commentStore().total() != 1 {
		t.Fatalf("local comments must survive remote maybeRefresh, got %d", d.diff.commentStore().total())
	}
}
