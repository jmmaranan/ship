package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestDrawerShouldAutoRefreshGate(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 40
	a.cfg.LayoutMode = "desktop"
	a.comp.outerFocused = true
	a.panels.drawerOpen = true
	a.panels.drawer.cwd = t.TempDir()

	if !a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("open, focused, local drawer should auto-refresh")
	}
	a.comp.outerFocused = false
	if a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("blurred window must pause auto-refresh")
	}
	a.comp.outerFocused = true
	a.panels.drawer.remote = true
	if a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("remote workspace must disable auto-refresh")
	}
	a.panels.drawer.remote = false
	a.panels.drawerOpen = false
	if a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("closed desktop drawer must pause auto-refresh")
	}
	a.panels.drawerOpen = true
	a.comp.height = 5
	if a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("tiny 5-row desktop viewport without rendered drawer must pause auto-refresh")
	}
	a.comp.height = 40
	a.panels.filesFolded, a.panels.changesFolded = true, true
	if a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("both boxes folded must pause auto-refresh")
	}
	a.panels.changesFolded = false
	if !a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("one unfolded box should keep auto-refresh active")
	}

	// Mobile gate follows active focus panel regardless of desktop drawerOpen.
	a.comp.width = 60
	a.cfg.LayoutMode = "mobile"
	a.panels.drawerOpen = false
	a.panels.focus = panelNone
	if a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("mobile panelNone must pause auto-refresh")
	}
	a.panels.focus = panelFiles
	if !a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("mobile panelFiles should auto-refresh")
	}
	a.panels.focus = panelChanges
	if !a.panels.drawer.shouldAutoRefresh() {
		t.Fatal("mobile panelChanges should auto-refresh")
	}
}

func TestDrawerSyncPollTickerAndStopAll(t *testing.T) {
	var tb timerBank
	t.Cleanup(tb.stopAll)

	tb.syncDrawerPoll(true)
	if !tb.drawerPollOn || tb.drawerPollTick == nil || tb.activeChans().drawerPoll == nil {
		t.Fatal("expected drawerPoll ticker active")
	}
	tb.armDrawerRefresh(time.Hour)
	if !tb.drawerRefreshArmed || tb.activeChans().drawerRefresh == nil {
		t.Fatal("expected drawerRefresh timer armed")
	}
	tb.syncDrawerPoll(false)
	if tb.drawerPollOn || tb.drawerPollTick != nil || tb.drawerRefreshArmed {
		t.Fatal("disabling drawer poll must stop ticker and cancel pending refresh")
	}
	tb.syncDrawerPoll(true)
	tb.armDrawerRefresh(time.Hour)
	tb.stopAll()
	if tb.drawerPollOn || tb.drawerPollTick != nil || tb.drawerRefreshArmed {
		t.Fatal("stopAll must clean up drawer poll ticker and refresh timer")
	}
}

func TestDrawerPollRefreshAndEventTriggers(t *testing.T) {
	dir := initTempGitRepo(t)
	a := newTestAppInternal(t, ship.DefaultConfig())
	_, runCancel, bgCancel := a.loop.beginRun(context.Background())
	t.Cleanup(func() {
		a.timers.stopAll()
		a.loop.closeAndCancelBG(bgCancel)
		a.loop.finishRun(runCancel)
	})
	a.comp.width, a.comp.height = 120, 40
	a.cfg.LayoutMode = "desktop"
	a.comp.outerFocused = true
	a.panels.drawerOpen = true
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", dir, "tb1", "1", "t1")
	a.session.FocusTerminal("t1")

	a.panels.drawer.maybeRefresh()
	waitForDrawerIdle(t, a)
	if len(a.panels.drawer.files) != 1 || len(a.panels.drawer.changes) != 0 {
		t.Fatalf("initial files=%d changes=%d, want 1/0", len(a.panels.drawer.files), len(a.panels.drawer.changes))
	}

	// Create new file and modify tracked file; background poll picks up both.
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.panels.drawer.nextPollAllowed = time.Time{}
	a.panels.drawer.pollRefresh(false)
	waitForDrawerIdle(t, a)
	if len(a.panels.drawer.files) != 2 || len(a.panels.drawer.changes) != 2 {
		t.Fatalf("after poll files=%d changes=%d, want 2/2", len(a.panels.drawer.files), len(a.panels.drawer.changes))
	}

	// Focus regain arms debounced fast refresh; blur disables poll ticker & timer.
	a.input.handleFocusChange(true)
	if !a.timers.drawerPollOn || !a.timers.drawerRefreshArmed {
		t.Fatalf("focus regain should enable poll=%v and arm refresh=%v", a.timers.drawerPollOn, a.timers.drawerRefreshArmed)
	}
	a.input.handleFocusChange(false)
	if a.timers.drawerPollOn || a.timers.drawerRefreshArmed {
		t.Fatalf("blur should disable poll=%v and cancel refresh=%v", a.timers.drawerPollOn, a.timers.drawerRefreshArmed)
	}

	// Unfolding FILES via keyboard arms debounced refresh.
	a.comp.outerFocused = true
	a.panels.filesFolded = true
	a.panels.focus = panelFiles
	a.panels.handleFoldedKey(uv.Key{Code: 'l'})
	if a.panels.filesFolded || !a.timers.drawerRefreshArmed {
		t.Fatalf("keyboard unfold should clear filesFolded=%v and arm refresh=%v", a.panels.filesFolded, a.timers.drawerRefreshArmed)
	}
}

func TestDrawerBackgroundPollUnchangedNoFlickerOrScrollJump(t *testing.T) {
	emptyDir := t.TempDir()
	a := newTestAppInternal(t, ship.DefaultConfig())
	_, runCancel, bgCancel := a.loop.beginRun(context.Background())
	t.Cleanup(func() {
		a.timers.stopAll()
		a.loop.closeAndCancelBG(bgCancel)
		a.loop.finishRun(runCancel)
	})
	a.comp.width, a.comp.height = 120, 40
	a.cfg.LayoutMode = "desktop"
	a.comp.outerFocused = true
	a.panels.drawerOpen = true
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: emptyDir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", emptyDir, "tb1", "1", "t1")
	a.session.FocusTerminal("t1")

	a.panels.drawer.maybeRefresh()
	waitForDrawerIdle(t, a)
	a.loop.frameDirty.Store(false)
	a.panels.drawer.filesScroll = listScroll{offset: 4, manual: true}
	a.panels.drawer.changesScroll = listScroll{offset: 2, manual: true}

	a.panels.drawer.pollRefresh(true)
	if a.panels.drawer.loading {
		t.Fatal("background poll on loaded empty dir must NOT flicker loading=true")
	}
	waitForDrawerIdle(t, a)
	if a.loop.frameDirty.Load() {
		t.Fatal("unchanged background poll must NOT mark frame dirty")
	}
	if a.panels.drawer.filesScroll.syncNext || a.panels.drawer.changesScroll.syncNext {
		t.Fatal("unchanged background poll must NOT set syncNext")
	}
	if a.panels.drawer.filesScroll.offset != 4 || a.panels.drawer.changesScroll.offset != 2 {
		t.Fatal("unchanged background poll disturbed manual scroll offsets")
	}
}

func assertGitSnap(t *testing.T, label string, got *drawerGitSnapshot, wantErr, wantRoot string, checkPrefix func(string) bool) {
	t.Helper()
	if got.errMsg != wantErr {
		t.Fatalf("%s: errMsg=%q, want %q (snap=%+v)", label, got.errMsg, wantErr, *got)
	}
	if wantRoot != "" && got.repoRoot != wantRoot {
		t.Fatalf("%s: repoRoot=%q, want %q", label, got.repoRoot, wantRoot)
	}
	if wantRoot == "" && wantErr != "" && (got.repoRoot != "" || got.prefix != "") {
		t.Fatalf("%s: expected cleared root/prefix, got %+v", label, *got)
	}
	if checkPrefix != nil && !checkPrefix(got.prefix) {
		t.Fatalf("%s: unexpected prefix=%q", label, got.prefix)
	}
}

func TestReadDrawerGitStatusWithCache(t *testing.T) {
	repoDir := initTempGitRepo(t)
	subDir := filepath.Join(repoDir, "sub")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	rootSnap := readDrawerGitStatusWithCache(ctx, repoDir, "", "")
	assertGitSnap(t, "root", &rootSnap, "", "", func(p string) bool { return p == "" })
	if rootSnap.repoRoot == "" {
		t.Fatalf("expected non-empty repoRoot: %+v", rootSnap)
	}
	subSnap := readDrawerGitStatusWithCache(ctx, subDir, "", "")
	assertGitSnap(t, "sub", &subSnap, "", rootSnap.repoRoot, func(p string) bool { return strings.HasPrefix(p, "sub") })
	cachedSnap := readDrawerGitStatusWithCache(ctx, subDir, rootSnap.repoRoot, subSnap.prefix)
	assertGitSnap(t, "cached", &cachedSnap, "", rootSnap.repoRoot, func(p string) bool { return p == subSnap.prefix })

	if err := os.RemoveAll(filepath.Join(repoDir, ".git")); err != nil {
		t.Fatal(err)
	}
	goneSnap := readDrawerGitStatusWithCache(ctx, repoDir, rootSnap.repoRoot, "")
	assertGitSnap(t, "removed .git", &goneSnap, "(not a git repository)", "", nil)

	runGit(t, repoDir, "init")
	recSnap := readDrawerGitStatusWithCache(ctx, repoDir, "", "")
	assertGitSnap(t, "re-init", &recSnap, "", rootSnap.repoRoot, nil)
}

func TestDrawerRefreshBackoffAndOverlapGuard(t *testing.T) {
	if got := drawerRefreshBackoff(10*time.Millisecond, false); got != 0 {
		t.Fatalf("fast backoff = %v, want 0", got)
	}
	if got := drawerRefreshBackoff(500*time.Millisecond, false); got != 0 {
		t.Fatalf("boundary backoff = %v, want 0", got)
	}
	if got := drawerRefreshBackoff(time.Second, false); got != 4*time.Second {
		t.Fatalf("1s backoff = %v, want 4s", got)
	}
	if got := drawerRefreshBackoff(10*time.Second, false); got != drawerMaxBackoff {
		t.Fatalf("capped backoff = %v, want %v", got, drawerMaxBackoff)
	}
	if got := drawerRefreshBackoff(10*time.Millisecond, true); got != drawerMaxBackoff {
		t.Fatalf("timeout backoff = %v, want %v", got, drawerMaxBackoff)
	}

	dir := t.TempDir()
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 40
	a.cfg.LayoutMode = "desktop"
	a.comp.outerFocused = true
	a.panels.drawerOpen = true
	a.panels.drawer.cwd = dir
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", dir, "tb1", "1", "t1")
	a.session.FocusTerminal("t1")

	a.panels.drawer.inFlight = true
	prevGen := a.panels.drawer.gen
	a.panels.drawer.pollRefresh(true)
	a.panels.drawer.pollRefresh(false)
	if a.panels.drawer.gen != prevGen {
		t.Fatal("inFlight guard failed to suppress overlapping poll")
	}

	a.panels.drawer.inFlight = false
	a.panels.drawer.lastTimedOut = true
	a.panels.drawer.nextPollAllowed = time.Now().Add(time.Minute)
	a.panels.drawer.pollRefresh(true)
	if a.panels.drawer.gen != prevGen {
		t.Fatal("timeout backoff must suppress even fast poll")
	}
}

func TestDrawerAutoInFlightAllowsSend(t *testing.T) {
	a, dir, st := seedViewerApp(t, 120, 24)
	if _, err := a.runtimes["t1"].vt.Write([]byte("\x1b[?2004h")); err != nil {
		t.Fatal(err)
	}
	d := &a.panels.drawer
	d.repoRoot, d.diff.repoRoot = dir, dir
	d.diff.commentStore().setRepo(dir)
	d.diff.commentStore().composer = diffCommentComposer{
		active: true, repoRoot: dir, repoPath: "a.go", displayPath: "a.go", newStart: 1, body: "note",
	}
	d.diff.commentStore().saveFromComposer()
	d.inFlight, d.autoInFlight = true, true
	if _, ok := d.canPasteToActivePane("remote"); !ok {
		t.Fatal("automatic background poll must not block Send review comments")
	}
	d.autoInFlight = false
	if _, ok := d.canPasteToActivePane("remote"); ok || st.inputString() != "" {
		t.Fatal("manual inFlight refresh must still block Send")
	}
}

func TestDrawerAutoPollPreservesFilesGenAndPendingAuto(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 24)
	a.comp.outerFocused = true
	a.panels.drawerOpen = true
	d := &a.panels.drawer
	d.cwd = dir
	d.filesGen = 7
	d.startRefresh(dir, true)
	if d.filesGen != 7 {
		t.Fatalf("auto refresh must not bump filesGen: got %d, want 7", d.filesGen)
	}
	d.scheduleAutoRefresh()
	if !d.pendingAuto {
		t.Fatal("trigger arriving while inFlight must set pendingAuto")
	}
	waitForDrawerIdle(t, a)
	if d.pendingAuto || !a.timers.drawerRefreshArmed {
		t.Fatalf("applyFullSnapshot must clear pendingAuto=%v and arm refresh=%v", d.pendingAuto, a.timers.drawerRefreshArmed)
	}
	if !d.nextPollAllowed.IsZero() {
		t.Fatalf("fast auto poll must leave nextPollAllowed zero (got %v)", d.nextPollAllowed)
	}
}

func TestDrawerAutoTimeoutPreservesGitState(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 24)
	d := &a.panels.drawer
	d.cwd, d.loaded = dir, true
	d.branch, d.repoRoot, d.gitPrefix = "main", dir, "sub/"
	d.changes = []drawerChangeEntry{{xy: " M", code: "M", path: "a.go", hasUnstaged: true}}
	d.applyFullSnapshot(&drawerFullSnapshot{
		filesGen: d.filesGen,
		sameCwd:  true,
		isAuto:   true,
		gitSnap:  drawerGitSnapshot{errMsg: "(git status timed out)"},
	})
	if !d.lastTimedOut || d.gitErr != "" || len(d.changes) != 1 || d.repoRoot != dir || d.branch != "main" {
		t.Fatalf("auto timeout must preserve git state: branch=%q root=%q err=%q changes=%d timedOut=%v",
			d.branch, d.repoRoot, d.gitErr, len(d.changes), d.lastTimedOut)
	}
}

func TestDrawerNestedGitInitInvalidatesCache(t *testing.T) {
	outer := initTempGitRepo(t)
	inner := filepath.Join(outer, "nested")
	deep := filepath.Join(inner, "deep")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(t.TempDir(), "link-to-deep")
	if err := os.Symlink(deep, linkDir); err != nil {
		t.Fatal(err)
	}
	if !canReuseGitRoot(inner, outer) {
		t.Fatal("expected outer root reusable before nested git init")
	}
	if !canReuseGitRoot(linkDir, outer) {
		t.Fatal("expected symlinked cwd inside outer repo to reuse outer root before nested git init")
	}
	runGit(t, inner, "init")
	if canReuseGitRoot(inner, outer) {
		t.Fatal("nested .git must invalidate cached outer root")
	}
	if canReuseGitRoot(linkDir, outer) {
		t.Fatal("nested .git in real parent of symlinked cwd must invalidate cached outer root")
	}
}

func TestDrawerAutoRefreshOffscreenCursorNoSync(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 24)
	d := &a.panels.drawer
	d.cwd, d.loaded = dir, true
	d.files = []drawerFileEntry{{relPath: "b.go", name: "b.go"}}
	a.panels.cursor[panelFiles] = 0
	d.filesScroll = listScroll{offset: 10, manual: true, lastVisible: 5}
	d.applyFullSnapshot(&drawerFullSnapshot{
		filesGen:    d.filesGen,
		sameCwd:     true,
		isAuto:      true,
		prevFileRel: "b.go",
		files: []drawerFileEntry{
			{relPath: "a.go", name: "a.go"},
			{relPath: "b.go", name: "b.go"},
		},
	})
	if a.panels.cursor[panelFiles] != 1 {
		t.Fatalf("expected retained cursor index 1, got %d", a.panels.cursor[panelFiles])
	}
	if d.filesScroll.syncNext {
		t.Fatal("offscreen cursor retained during auto poll must NOT set syncNext")
	}
	d.filesScroll = listScroll{offset: 0, manual: true, lastVisible: 5}
	d.applyFullSnapshot(&drawerFullSnapshot{
		filesGen:    d.filesGen,
		sameCwd:     true,
		isAuto:      true,
		prevFileRel: "b.go",
		files: []drawerFileEntry{
			{relPath: "0.go", name: "0.go"},
			{relPath: "a.go", name: "a.go"},
			{relPath: "b.go", name: "b.go"},
		},
	})
	if !d.filesScroll.syncNext {
		t.Fatal("visible cursor shifted during auto poll should set syncNext")
	}
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("init"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "a.txt")
	runGit(t, dir, "commit", "-m", "init")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G204: test helper running fixed git
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func waitForDrawerIdle(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.loop.drainPosts()
		if !a.panels.drawer.inFlight && a.panels.drawer.loaded {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for drawer refresh")
}
