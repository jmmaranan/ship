package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

func TestIsPaneLinkClickModifiers(t *testing.T) {
	cases := []struct {
		name string
		m    uv.Mouse
		want bool
	}{
		{"ctrl left", uv.Mouse{Button: uv.MouseLeft, Mod: uv.ModCtrl}, true},
		{"ctrl capslock numlock", uv.Mouse{Button: uv.MouseLeft, Mod: uv.ModCtrl | uv.ModCapsLock | uv.ModNumLock}, true},
		{"plain left", uv.Mouse{Button: uv.MouseLeft}, false},
		{"shift ctrl", uv.Mouse{Button: uv.MouseLeft, Mod: uv.ModCtrl | uv.ModShift}, false},
		{"super alone rejected", uv.Mouse{Button: uv.MouseLeft, Mod: uv.ModSuper}, false},
		{"alt ctrl rejected", uv.Mouse{Button: uv.MouseLeft, Mod: uv.ModCtrl | uv.ModAlt}, false},
		{"right ctrl", uv.Mouse{Button: uv.MouseRight, Mod: uv.ModCtrl}, false},
	}
	for _, tc := range cases {
		if got := isPaneLinkClick(tc.m); got != tc.want {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPaneLinkClickURLUnsafeSchemeAndZeroBytesOnBlurMotionRelease(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	a.comp.width, a.comp.height = 100, 24
	a.comp.scr.Resize(100, 24)
	t.Setenv("PATH", t.TempDir())
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "xdg-open"), []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // G306: executable test stub on PATH
		t.Fatal(err)
	}

	var opened []string
	a.panels.drawer.viewer.openExternalFn = func(name string, args []string) error {
		opened = append(opened, name+" "+strings.Join(args, " "))
		return nil
	}

	paneVT := vt.New(vt.Options{Cols: 60, Rows: 10})
	t.Cleanup(func() { _ = paneVT.Close() })
	_, _ = paneVT.Write([]byte("\x1b[?1002hhttps://example.com/hello\r\n\x1b]8;;javascript:alert(1)\x07bad\x1b]8;;\x07  v0.1.0\r\n"))

	st := &stubInputStream{}
	rt := &paneRuntime{addr: "t1", vt: paneVT, app: a}
	rt.setStream(st)
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "", "tb1", "1", "t1")
	paneRect := uv.Rect(0, 0, 60, 10)
	a.input.hitmap.Reset()
	a.input.hitmap.OnPaneBody(paneRect, "t1")

	// press -> motion -> release sends 0 bytes to mouse-tracking pane.
	a.input.handleMouseClick(uv.MouseClickEvent{X: 3, Y: 0, Button: uv.MouseLeft, Mod: uv.ModCtrl})
	if len(opened) != 1 || !strings.Contains(opened[0], "https://example.com/hello") {
		t.Fatalf("expected URL opener called, got %v", opened)
	}
	if !strings.Contains(a.toast.text, "example.com") {
		t.Fatalf("expected hostname in toast, got %q", a.toast.text)
	}
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: 6, Y: 0, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 6, Y: 0, Button: uv.MouseLeft})
	if len(st.written) != 0 {
		t.Fatalf("expected 0 bytes sent to pane on press->motion->release, got %q", st.written)
	}

	// press -> blur -> release also sends 0 bytes (opening browser blurs terminal before release).
	a.input.handleMouseClick(uv.MouseClickEvent{X: 3, Y: 0, Button: uv.MouseLeft, Mod: uv.ModCtrl})
	a.input.handleFocusChange(false)
	if !a.input.swallowLinkRelease {
		t.Fatal("BlurEvent must NOT clear swallowLinkRelease")
	}
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 3, Y: 0, Button: uv.MouseLeft})
	if a.input.swallowLinkRelease || len(st.written) != 0 {
		t.Fatalf("expected swallow cleared and 0 bytes on press->blur->release: swallow=%v inputs=%q", a.input.swallowLinkRelease, st.written)
	}

	// Unsafe OSC 8 scheme rejected with toast, never spawns opener.
	a.input.handleMouseClick(uv.MouseClickEvent{X: 1, Y: 1, Button: uv.MouseLeft, Mod: uv.ModCtrl})
	if len(opened) != 2 || !strings.Contains(a.toast.text, "Unsupported link scheme") {
		t.Fatalf("unsafe scheme should toast and not open: opened=%v toast=%q", opened, a.toast.text)
	}
	// Non-existent dotted token v0.1.0 falls through cleanly.
	a.input.handleMouseClick(uv.MouseClickEvent{X: 6, Y: 1, Button: uv.MouseLeft, Mod: uv.ModCtrl})
	if a.input.swallowLinkRelease {
		t.Fatal("non-existent token must fall through")
	}
}

func TestPaneLinkClickWorkspaceFileJumpAndMobilePrefs(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	a.comp.width, a.comp.height = 120, 24
	a.comp.scr.Resize(120, 24)
	wsDir := t.TempDir()
	subDir := filepath.Join(wsDir, "sub")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var content strings.Builder
	for range 25 {
		content.WriteString("line content\n")
	}
	if err := os.WriteFile(filepath.Join(subDir, "note.txt"), []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "other.txt"), []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	paneVT := vt.New(vt.Options{Cols: 80, Rows: 10})
	t.Cleanup(func() { _ = paneVT.Close() })
	_, _ = paneVT.Write([]byte("sub/note.txt:15\r\n"))
	rt := &paneRuntime{addr: "t1", vt: paneVT, app: a}
	rt.setStream(&stubInputStream{})
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: wsDir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", wsDir, "tb1", "1", "t1")

	if !tryOpenPaneLink(rt, 0, 2) {
		t.Fatal("expected workspace-local file link intercepted")
	}
	if !a.panels.drawerOpen || a.panels.filesFolded || !a.panels.drawer.viewer.open || a.panels.focus != panelFileViewer {
		t.Fatalf("unexpected drawer/viewer state: open=%v folded=%v vOpen=%v focus=%v", a.panels.drawerOpen, a.panels.filesFolded, a.panels.drawer.viewer.open, a.panels.focus)
	}
	waitViewerLoaded(t, a)
	if a.panels.drawer.viewer.cursor != 14 {
		t.Fatalf("expected FILE VIEWER cursor at line 15 (idx 14), got %d", a.panels.drawer.viewer.cursor)
	}

	// Opening a second file clears stale pendingLine.
	a.panels.drawer.viewer.ensureCache().pendingLine = 20
	a.panels.drawer.viewer.openPath(wsDir, "sub/other.txt", true)
	waitViewerLoaded(t, a)
	if a.panels.drawer.viewer.cursor != 0 {
		t.Fatalf("expected stale pendingLine cleared on second open, got cursor=%d", a.panels.drawer.viewer.cursor)
	}

	// Mobile workspace file open does NOT mutate desktop drawerOpen/filesFolded.
	a.comp.width, a.comp.height = 60, 20
	a.comp.scr.Resize(60, 20)
	a.panels.drawerOpen, a.panels.filesFolded = false, true
	openWorkspaceFileLink(&a.panels, wsDir, "sub/note.txt", 10, true)
	if a.panels.drawerOpen || !a.panels.filesFolded {
		t.Fatalf("mobile link open mutated desktop prefs: drawerOpen=%v filesFolded=%v", a.panels.drawerOpen, a.panels.filesFolded)
	}
	waitViewerLoaded(t, a)
}

func waitViewerLoaded(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for a.panels.drawer.viewer.loading && time.Now().Before(deadline) {
		a.loop.drainPosts()
		time.Sleep(5 * time.Millisecond)
	}
	a.loop.drainPosts()
}

func TestPaneLinkExternalExecutableOpensParentAndRemoteRules(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	a.comp.width, a.comp.height = 120, 24
	a.comp.scr.Resize(120, 24)
	wsDir, extDir := t.TempDir(), t.TempDir()
	extExec := filepath.Join(extDir, "tool.sh")
	if err := os.WriteFile(extExec, []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // G306: executable test fixture
		t.Fatal(err)
	}
	var opened []string
	a.panels.drawer.viewer.openExternalFn = func(name string, args []string) error {
		opened = append(opened, name+" "+strings.Join(args, " "))
		return nil
	}
	t.Setenv("PATH", t.TempDir())
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "xdg-open"), []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // G306: executable test stub on PATH
		t.Fatal(err)
	}
	paneVT := vt.New(vt.Options{Cols: 80, Rows: 4})
	t.Cleanup(func() { _ = paneVT.Close() })
	_, _ = paneVT.Write([]byte(extExec + "\r\n"))
	rt := &paneRuntime{addr: "t1", vt: paneVT, app: a}
	rt.setStream(&stubInputStream{})
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: wsDir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", wsDir, "tb1", "1", "t1")

	if !tryOpenPaneLink(rt, 0, 2) || len(opened) != 1 || !strings.HasSuffix(opened[0], " "+extDir) {
		t.Fatalf("external executable must open parent dir %q, got %v", extDir, opened)
	}
	if !strings.Contains(a.toast.text, "tool.sh") {
		t.Fatalf("expected executable basename in toast, got %q", a.toast.text)
	}

	// Remote pane: plain-text path falls through; explicit file:// OSC 8 shows toast.
	remVT := vt.New(vt.Options{Cols: 80, Rows: 4})
	t.Cleanup(func() { _ = remVT.Close() })
	_, _ = remVT.Write([]byte("sub/note.txt:15\r\n\x1b]8;;file:///etc/hosts\x07hosts\x1b]8;;\x07\r\n"))
	remRT := &paneRuntime{addr: "box/t2", machine: "box", vt: remVT, app: a}
	if tryOpenPaneLink(remRT, 0, 2) {
		t.Fatal("remote plain-text file token must fall through")
	}
	if !tryOpenPaneLink(remRT, 1, 1) || !strings.Contains(a.toast.text, "Cannot open remote file path locally") {
		t.Fatalf("remote explicit file:// OSC 8 should toast: %q", a.toast.text)
	}
}

func TestShmProbeNameFitsDarwinLimit(t *testing.T) {
	var hg hostGraphics
	_ = hg.startProbes()
	t.Cleanup(hg.cleanupShmProbe)
	hg.mu.Lock()
	name := hg.shmProbeName
	hg.mu.Unlock()
	if name == "" {
		t.Skip("local /dev/shm unavailable")
	}
	if len(name) > 30 {
		t.Fatalf("SHM probe name %q length %d exceeds macOS 30-byte limit", name, len(name))
	}
	if !strings.HasPrefix(name, "ship-p-") {
		t.Fatalf("expected compact ship-p- prefix, got %q", name)
	}
}
