package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type linkReviewApp struct {
	*App
	other  string
	opened []string
}

// newLinkReviewApp splits a tab between t1 (active) and t2, which runs in a
// different folder and fills the clickable area.
func newLinkReviewApp(t *testing.T, output string) *linkReviewApp {
	t.Helper()
	a, dir, _ := seedViewerApp(t, 200, 40)
	r := &linkReviewApp{App: a, other: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(r.other, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.other, "sub", "b.txt"), []byte(strings.Repeat("l\n", 50)), 0o600); err != nil {
		t.Fatal(err)
	}
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}, {Address: "t2", State: "live", Cwd: r.other}})
	if _, err := a.session.SplitFocused(ship.NodeRow, "t2"); err != nil {
		t.Fatal(err)
	}
	if !a.session.FocusTerminal("t1") {
		t.Fatal("could not focus t1")
	}
	rt := newPaneRuntime(a, "t2", 60, 20)
	rt.setStream(&stubInputStream{})
	t.Cleanup(rt.close)
	a.runtimes["t2"] = rt
	_, _ = rt.vt.Write([]byte(output))
	a.panels.drawer.viewer.openExternalFn = func(_ string, args []string) error {
		r.opened = append(r.opened, args[len(args)-1])
		return nil
	}
	a.input.hitmap.Reset()
	a.input.hitmap.OnPaneBody(uv.Rect(0, 0, 60, 20), "t2")
	return r
}

// ctrlClick clicks the link at the start of the first output line in t2.
func (r *linkReviewApp) ctrlClick() {
	r.input.handleMouseClick(uv.MouseClickEvent{X: 3, Y: 0, Button: uv.MouseLeft, Mod: uv.ModCtrl})
	r.input.handleMouseRelease(uv.MouseReleaseEvent{X: 3, Y: 0, Button: uv.MouseLeft, Mod: uv.ModCtrl})
}

func pumpUntil(t *testing.T, a *App, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for background work")
		}
		a.loop.drainPosts()
		time.Sleep(time.Millisecond)
	}
}

func stubOpenerOnPath(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // G306: executable test stub
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestLinkReviewClickFocusesClickedPane(t *testing.T) {
	stubOpenerOnPath(t)
	r := newLinkReviewApp(t, "https://example.com/x\r\n")
	r.panels.focus = panelFiles
	r.panels.drawer.filter.files.editing = true
	r.ctrlClick()
	if len(r.opened) != 1 {
		t.Fatalf("opened %q, want one URL", r.opened)
	}
	if got := r.activeTerminalAddr(); got != "t2" {
		t.Errorf("active pane %q after clicking a link in t2", got)
	}
	if r.panels.focus != panelNone || r.panels.drawer.filter.files.editing {
		t.Errorf("keys still go to FILES after clicking a pane link: focus=%q editing=%v", panelName(r.panels.focus), r.panels.drawer.filter.files.editing)
	}
}

func TestLinkReviewFileFromOtherPaneUsesItsFolder(t *testing.T) {
	r := newLinkReviewApp(t, "sub/b.txt:30\r\n")
	r.ctrlClick()
	v, d := &r.panels.drawer.viewer, &r.panels.drawer
	pumpUntil(t, r.App, func() bool { return !v.loading && !d.loading && !d.inFlight })
	pumpUntil(t, r.App, func() bool {
		return d.currentFileRelPath() == "sub/b.txt" || strings.Contains(r.toast.text, "not in list")
	})
	if d.cwd != r.other {
		t.Errorf("FILES shows %q, want the clicked pane's folder %q (toast %q)", d.cwd, r.other, r.toast.text)
	}
	if got := d.currentFileRelPath(); got != "sub/b.txt" {
		t.Errorf("FILES cursor on %q, want sub/b.txt", got)
	}
	if !v.open || v.relPath != "sub/b.txt" || v.currentSourceLine() != 30 || r.panels.focus != panelFileViewer {
		t.Errorf("viewer open=%v path=%q line=%d focus=%q", v.open, v.relPath, v.currentSourceLine(), panelName(r.panels.focus))
	}
	if v.isRemoteOrStale() {
		t.Errorf("file just opened is already refused for @ref and edit: %q", r.toast.text)
	}
}

// TestLinkReviewOutsideLaunchersNeverOpen checks every route by which a link
// outside the workspace could start a program. A macOS .app is a folder, so a
// rule that only looks at files misses it.
func TestLinkReviewOutsideLaunchersNeverOpen(t *testing.T) {
	stubOpenerOnPath(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Evil.app"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Evil.app/run.sh", "evil.desktop", "evil.tool", "plain.pdf"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"notes.txt": "evil.desktop", "photos": "Evil.app"} {
		if err := os.Symlink(filepath.Join(root, target), filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Evil.app", "Evil.app/run.sh", "evil.desktop", "evil.tool", "notes.txt", "photos"} {
		r := newLinkReviewApp(t, "\x1b]8;;file://"+filepath.Join(root, name)+"\x07README.md\x1b]8;;\x07\r\n")
		r.ctrlClick()
		if len(r.opened) != 1 || r.opened[0] != root {
			t.Errorf("%s: opened %q, want only its parent folder", name, r.opened)
		}
	}

	r := newLinkReviewApp(t, "\x1b]8;;file://"+filepath.Join(root, "plain.pdf")+"\x07README.md\x1b]8;;\x07\r\n")
	r.ctrlClick()
	if want := filepath.Join(root, "plain.pdf"); len(r.opened) != 1 || r.opened[0] != want {
		t.Errorf("plain document: opened %q, want %q", r.opened, want)
	}
}

// TestLinkReviewOutsideToastNamesFullPath matters because OSC 8 text can claim
// to be a different file with the same base name.
func TestLinkReviewOutsideToastNamesFullPath(t *testing.T) {
	stubOpenerOnPath(t)
	root := t.TempDir()
	for _, name := range []string{"README.md", "run.sh"} {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		r := newLinkReviewApp(t, "\x1b]8;;file://"+p+"\x07README.md\x1b]8;;\x07\r\n")
		r.ctrlClick()
		if !strings.Contains(r.toast.text, p) {
			t.Errorf("toast %q does not name %q", r.toast.text, p)
		}
	}
}

func TestLinkReviewMissingOpenerIsNotAnUnsafeLink(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	r := newLinkReviewApp(t, "https://example.com/x\r\n")
	r.ctrlClick()
	if strings.Contains(r.toast.text, "scheme") {
		t.Errorf("no opener installed, but the toast blames the link: %q", r.toast.text)
	}
}

// TestLinkReviewHoverEndsSwallow: motion with no button held proves the press
// is over, so a lost release must not mute hover events until the next click.
func TestLinkReviewHoverEndsSwallow(t *testing.T) {
	stubOpenerOnPath(t)
	r := newLinkReviewApp(t, "\x1b[?1003h\x1b[?1006hhttps://example.com/x\r\n")
	r.input.handleMouseClick(uv.MouseClickEvent{X: 3, Y: 0, Button: uv.MouseLeft, Mod: uv.ModCtrl})
	r.input.handleMouseMotion(uv.MouseMotionEvent{X: 5, Y: 2, Button: uv.MouseNone})
	r.input.handleMouseMotion(uv.MouseMotionEvent{X: 6, Y: 2, Button: uv.MouseNone})
	st, ok := r.runtimes["t2"].getStream().(*stubInputStream)
	if !ok || st.inputString() == "" {
		t.Error("hover stays muted after a lost release")
	}
}

func TestVScrollReviewWheelOverBarMatchesBody(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 160, 30)
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat("l\n", 500)), 0o600); err != nil {
		t.Fatal(err)
	}
	v := &a.panels.drawer.viewer
	v.openPath(dir, "big.txt", true)
	pumpUntil(t, a, func() bool { return !v.loading })
	a.comp.renderFrame()
	wheel := func(x int) int {
		v.scroll = 0
		a.comp.renderFrame()
		for range 4 {
			a.input.hitmap.dispatchWheel(x, v.lastRect.Min.Y+2, -3)
		}
		return v.scroll
	}
	if body, bar := wheel(v.lastRect.Min.X+5), wheel(v.lastRect.Max.X-1); bar != body {
		t.Errorf("four wheel steps before a redraw scroll %d rows over the bar, %d over the text", bar, body)
	}
}
