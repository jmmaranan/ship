package tui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func openLiveDrawer(t *testing.T, dir string) *App {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	t.Cleanup(a.timers.stopAll)
	a.comp.width, a.comp.height = 160, 40
	a.comp.scr.Resize(160, 40)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	a.session.CreateSpaceWithIDs("", "sp1", "local", dir, "tb1", "1", "t1")
	a.session.SelectSpace("", "sp1")
	a.comp.outerFocused = true
	a.actionToggleDrawer()
	landDrawerRefresh(a)
	a.comp.renderFrame()
	return a
}

func landDrawerRefresh(a *App) {
	a.loop.wg.Wait()
	a.loop.drainPosts()
}

func writeDrawerFile(t *testing.T, elem ...string) {
	t.Helper()
	p := filepath.Join(elem...)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(p), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLiveDrawerRevealSurvivesBackgroundPoll(t *testing.T) {
	dir := t.TempDir()
	writeDrawerFile(t, dir, "a.go")
	writeDrawerFile(t, dir, "z.go")
	a := openLiveDrawer(t, dir)
	a.panels.focus = panelChanges
	a.panels.drawer.refreshFilesReveal("z.go", "miss")
	a.panels.drawer.pollRefresh(false)
	landDrawerRefresh(a)
	if a.panels.focus != panelFiles || a.panels.drawer.currentFileRelPath() != "z.go" {
		t.Fatalf("background poll discarded reveal: focus=%v selected=%q", a.panels.focus, a.panels.drawer.currentFileRelPath())
	}
}

func TestLiveDrawerNestedRepoPathsResolve(t *testing.T) {
	outer := initTempGitRepo(t)
	sub := filepath.Join(outer, "sub")
	writeDrawerFile(t, sub, "f.go")
	a := openLiveDrawer(t, sub)
	d := &a.panels.drawer
	check := func(step string) {
		t.Helper()
		if len(d.changes) != 1 {
			t.Fatalf("%s: changes=%+v, want 1", step, d.changes)
		}
		if _, err := os.Stat(filepath.Join(d.repoRoot, d.changes[0].path)); err != nil {
			t.Fatalf("%s: change does not exist under repoRoot: %v", step, err)
		}
	}
	check("outer repo")
	runGit(t, sub, "init")
	d.pollRefresh(false)
	landDrawerRefresh(a)
	check("after nested git init")
	if err := os.RemoveAll(filepath.Join(sub, ".git")); err != nil {
		t.Fatal(err)
	}
	d.pollRefresh(false)
	landDrawerRefresh(a)
	check("after nested repo removal")
}

func TestLiveDrawerSlowGitKeepsChanges(t *testing.T) {
	dir := initTempGitRepo(t)
	writeDrawerFile(t, dir, "new.go")
	a := openLiveDrawer(t, dir)
	d := &a.panels.drawer
	branch, root, changes := d.branch, d.repoRoot, slices.Clone(d.changes)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 5\n"), 0o700); err != nil { //nolint:gosec // G306: test stub must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeDrawerFile(t, dir, "later.go")
	d.pollRefresh(false)
	landDrawerRefresh(a)
	if d.branch != branch || d.repoRoot != root || d.gitErr != "" || !slices.Equal(d.changes, changes) {
		t.Fatalf("slow git wiped CHANGES: branch=%q root=%q err=%q changes=%+v", d.branch, d.repoRoot, d.gitErr, d.changes)
	}
	if findRelPathOrAncestor(d.files, "later.go") < 0 {
		t.Fatal("FILES must still update when git times out")
	}
	if wait := time.Until(d.nextPollAllowed); wait < drawerMaxBackoff-time.Second {
		t.Fatalf("next poll allowed in %v, want about %v", wait, drawerMaxBackoff)
	}
	d.scheduleAutoRefresh()
	if a.timers.drawerRefreshArmed {
		t.Fatal("event trigger must respect the timeout backoff")
	}
}

func TestLiveDrawerWheelPositionSurvivesInsertAbove(t *testing.T) {
	dir := initTempGitRepo(t)
	for i := range 90 {
		writeDrawerFile(t, dir, fmt.Sprintf("m%02d.go", i))
	}
	a := openLiveDrawer(t, dir)
	d := &a.panels.drawer
	d.filesScroll.offset, d.changesScroll.offset = 40, 40
	a.comp.renderFrame()
	if d.filesScroll.offset != 40 || d.changesScroll.offset != 40 {
		t.Fatalf("setup offsets=%d/%d, want 40/40", d.filesScroll.offset, d.changesScroll.offset)
	}
	writeDrawerFile(t, dir, "0first.go")
	d.pollRefresh(false)
	landDrawerRefresh(a)
	a.comp.renderFrame()
	if d.filesScroll.offset != 40 || d.changesScroll.offset != 40 {
		t.Fatalf("background insert moved wheel position: offsets=%d/%d, want 40/40", d.filesScroll.offset, d.changesScroll.offset)
	}
}

func TestBackgroundAgentAlertToastsAndRefreshesDrawer(t *testing.T) {
	a := openLiveDrawer(t, t.TempDir())
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: a.panels.drawer.cwd},
		{Address: "t2", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageError, Message: "quota\x1b[31m hit\nretry"}},
	})
	a.session.SelectSpace("", "sp1")
	a.timers.cancelDrawerRefresh()
	a.sync.checkAgentTransition("t2")
	if !a.toast.visible || !a.toast.isError || !strings.Contains(a.toast.text, "hit retry") || strings.ContainsAny(a.toast.text, "\x1b\n") {
		t.Fatalf("background error toast = %+v", a.toast)
	}
	if !a.timers.drawerRefreshArmed {
		t.Fatal("agent transition must arm a drawer refresh")
	}
}

// liveDrawerUser drives the drawer the way a user and a busy agent do at once.
type liveDrawerUser struct {
	t   *testing.T
	a   *App
	dir string
	rng *rand.Rand
}

func (u *liveDrawerUser) randomFile() string {
	dirs := []string{"", "pkg", "pkg/deep", "docs"}
	return filepath.Join(u.dir, dirs[u.rng.IntN(len(dirs))], fmt.Sprintf("f%02d.go", u.rng.IntN(40)))
}

func (u *liveDrawerUser) agentStep() {
	switch u.rng.IntN(5) {
	case 0:
		_ = os.Remove(u.randomFile())
	case 1:
		runGit(u.t, u.dir, "add", "-A")
	case 2:
		runGit(u.t, u.dir, "commit", "-qm", "step", "--allow-empty")
	default:
		writeDrawerFile(u.t, u.randomFile())
	}
}

func (u *liveDrawerUser) userStep() {
	p, d := &u.a.panels, &u.a.panels.drawer
	switch u.rng.IntN(7) {
	case 0:
		p.cursor[panelFiles] = u.rng.IntN(len(d.files) + 1)
		p.clampCursor(panelFiles)
	case 1:
		p.cursor[panelChanges] = u.rng.IntN(len(d.changes) + 1)
		p.clampCursor(panelChanges)
	case 2:
		d.expanded["pkg"] = !d.expanded["pkg"]
		d.refreshFilesOnly("pkg")
	case 3:
		p.filesFolded = !p.filesFolded
		d.scheduleAutoRefresh()
	case 4:
		p.refreshDrawerForce()
	default:
		d.pollRefresh(u.rng.IntN(2) == 0)
	}
}

func (u *liveDrawerUser) assertMatchesDisk(step int) {
	u.t.Helper()
	d := &u.a.panels.drawer
	u.a.panels.filesFolded = false
	landDrawerRefresh(u.a)
	d.nextPollAllowed = time.Time{}
	selected := d.currentFileRelPath()
	d.pollRefresh(false)
	landDrawerRefresh(u.a)
	files, _ := readDrawerFiles(u.dir, d.copyExpanded())
	git := readDrawerGitStatus(context.Background(), u.dir)
	if d.inFlight || d.autoInFlight || d.pendingAuto || d.loading || !d.loaded {
		u.t.Fatalf("step %d: refresh left stuck: inFlight=%v auto=%v pending=%v loading=%v loaded=%v", step, d.inFlight, d.autoInFlight, d.pendingAuto, d.loading, d.loaded)
	}
	if !slices.Equal(d.files, files) {
		u.t.Fatalf("step %d: FILES differ from disk\n got %v\nwant %v", step, d.files, files)
	}
	if d.repoRoot != git.repoRoot || d.gitPrefix != git.prefix || d.branch != git.branch || !slices.Equal(d.changes, git.changes) {
		u.t.Fatalf("step %d: CHANGES differ from git\n got %v\nwant %v", step, d.changes, git.changes)
	}
	stillThere := slices.ContainsFunc(files, func(f drawerFileEntry) bool { return f.relPath == selected })
	if stillThere && d.currentFileRelPath() != selected {
		u.t.Fatalf("step %d: selection jumped from %q to %q", step, selected, d.currentFileRelPath())
	}
}

func TestLiveDrawerRandomUseMatchesDisk(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := initTempGitRepo(t)
	writeDrawerFile(t, dir, "pkg", "deep", "x.go")
	u := &liveDrawerUser{t: t, a: openLiveDrawer(t, dir), dir: dir, rng: rand.New(rand.NewPCG(18, 20))} //nolint:gosec // G404: seeded for a repeatable test
	for step := range 120 {
		u.agentStep()
		u.userStep()
		if u.rng.IntN(3) == 0 {
			u.a.loop.drainPosts()
			u.a.comp.renderFrame()
		}
		if step%8 == 7 {
			u.assertMatchesDisk(step)
		}
	}
}
