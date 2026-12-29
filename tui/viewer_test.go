package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

func seedViewerApp(t *testing.T, w, h int) (*App, string, *stubInputStream) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"main.go":   "package main\n\nfunc main() {\n\tprintln(\"hello world from a long line that wraps nicely\")\n}\n",
		"README.md": "# Ship\n\nHello **world**.\n\n```go\npackage main\n```\n",
		"page.html": "<html><head><title>Page</title></head><body><script>bad()</script><h1>Hi</h1><p>Body text</p></body></html>",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, filepath.Join(dir, "pic.png"), 32, 16, color.RGBA{R: 10, G: 220, B: 40, A: 255})

	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", dir, "tb1", "1", "t1")
	rt := newPaneRuntime(a, "t1", 40, 20)
	st := &stubInputStream{}
	rt.setStream(st)
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	a.panels.drawerOpen = true
	a.panels.drawer.cwd = dir
	a.panels.drawer.loaded = true
	a.panels.drawer.files = []drawerFileEntry{
		{relPath: "docs", name: "docs", isDir: true},
		{relPath: "README.md", name: "README.md"},
		{relPath: "main.go", name: "main.go"},
		{relPath: "page.html", name: "page.html"},
		{relPath: "pic.png", name: "pic.png"},
	}
	return a, dir, st
}

func writeTestPNG(t *testing.T, p string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitBG(a *App) {
	a.loop.wg.Wait()
	a.loop.drainPosts()
}

func TestViewerResponsiveThreeTierGeometry(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = true
	cfg.SidebarWidth = 24
	cfg.StatusBar = true

	cases := []struct {
		name       string
		w, h       int
		drawerOpen bool
		wantSide   bool
		wantPanes  bool
		wantDrawer bool
		wantViewer bool
		wantMobile bool
	}{
		{"desktop-150", 150, 30, true, true, true, true, true, false},
		{"desktop-120", 120, 30, true, false, true, true, true, false},
		{"tablet-96", 96, 30, true, false, false, true, true, false},
		{"mobile-60", 60, 24, false, false, true, false, true, true},
	}
	for _, tc := range cases {
		lay := computeLayoutWithViewer(uv.Rect(0, 0, tc.w, tc.h), &cfg, tc.drawerOpen, 26, true)
		if !lay.side.Empty() != tc.wantSide ||
			!lay.panes.Empty() != tc.wantPanes ||
			!lay.drawer.Empty() != tc.wantDrawer ||
			!lay.viewer.Empty() != tc.wantViewer ||
			lay.mobile != tc.wantMobile {
			t.Fatalf("%s unexpected layout: %+v", tc.name, lay)
		}
		if tc.wantMobile && (lay.viewer != lay.mobilePanel || lay.bottom.Empty()) {
			t.Fatalf("%s mobile viewer/bottom wrong: %+v", tc.name, lay)
		}
	}
	if !cfg.SidebarVisible {
		t.Fatal("auto-tucking rail must not mutate cfg.SidebarVisible")
	}
}

func TestViewerLivePreviewWrapSelectRefAndToggles(t *testing.T) {
	a, _, st := seedViewerApp(t, 150, 30)
	v := &a.panels.drawer.viewer

	// Enter on main.go opens viewer & loads async.
	a.panels.focus = panelFiles
	a.panels.cursor[panelFiles] = 2 // main.go
	a.panels.handleKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if !v.open || a.panels.focus != panelFileViewer || v.content == nil || v.content.RelPath != "main.go" {
		t.Fatalf("Enter did not open main.go in viewer: open=%v focus=%v content=%+v", v.open, a.panels.focus, v.content)
	}
	a.comp.renderFrame()

	// Enable wrap and visual select across line 4 (even if wrapped), then send '@'.
	v.handleKey(uv.Key{Code: 'w'})
	if !v.effectiveWrap() {
		t.Fatal("w did not enable wrap")
	}
	v.cursor = 2
	v.handleKey(uv.Key{Code: 'V', Text: "V"})
	v.handleKey(uv.Key{Code: 'j'})
	v.handleKey(uv.Key{Code: '@', Text: "@"})
	if got := st.inputString(); !strings.HasPrefix(got, "@main.go:L") || !strings.HasSuffix(got, " ") {
		t.Fatalf("expected @main.go:L... reference, got %q", got)
	}

	// Returning to FILES list (h) and moving j/k live-updates RHS viewer (dir shows summary).
	v.handleKey(uv.Key{Code: 'h'})
	if a.panels.focus != panelFiles || !v.open {
		t.Fatalf("h on desktop viewer should focus FILES keeping viewer open: focus=%v open=%v", a.panels.focus, v.open)
	}
	assertMarkdownToggleAndDirSummary(t, a, v)
}

func assertMarkdownToggleAndDirSummary(t *testing.T, a *App, v *fileViewerState) {
	t.Helper()
	a.panels.handleKey(uv.KeyPressEvent{Code: 'k'}) // README.md
	waitBG(a)
	if v.content == nil || v.content.RelPath != "README.md" {
		t.Fatalf("live RHS preview did not switch to README.md: %+v", v.content)
	}
	a.comp.renderFrame()
	mdScr := dumpScreen(a.comp.scr)
	if strings.Contains(mdScr, "# Ship") || strings.Contains(mdScr, "**world**") || strings.Contains(mdScr, "```") {
		t.Fatalf("rendered markdown mode leaked raw markdown syntax:\n%s", mdScr)
	}
	if !strings.Contains(mdScr, "Ship") || !strings.Contains(mdScr, "world") {
		t.Fatalf("rendered markdown mode missing content:\n%s", mdScr)
	}
	v.handleKey(uv.Key{Code: 'v'})
	if !v.sourceMode {
		t.Fatal("v did not toggle markdown to source mode")
	}
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "# Ship") {
		t.Fatalf("source mode should show raw '# Ship':\n%s", dumpScreen(a.comp.scr))
	}
	a.panels.handleKey(uv.KeyPressEvent{Code: 'k'}) // docs dir
	waitBG(a)
	if v.content == nil || v.content.Kind != preview.KindDir {
		t.Fatalf("live RHS preview on folder expected KindDir, got %+v", v.content)
	}
}

func TestViewerHTMLBrowserEditorExternalAndMobileBack(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 100, 28) // Tablet tier
	v := &a.panels.drawer.viewer

	var spawned [][]string
	var opened []string
	v.lookupBrowserFn = func(p string) (string, []string, bool) {
		return "/usr/bin/terminal-browser", []string{"open", p}, true
	}
	v.spawnEditorFn = func(argv []string, _ string) {
		spawned = append(spawned, argv)
	}
	v.editorArgvFn = func(abs string, line int) ([]string, error) {
		return preview.BuildEditorArgv([]string{"nvim"}, abs, line)
	}
	v.openExternalFn = func(name string, args []string) error {
		opened = append(opened, name+":"+strings.Join(args, " "))
		return nil
	}

	v.openPath(dir, "page.html", true)
	waitBG(a)
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "Browser") {
		t.Fatalf("expected [Browser] pill for HTML:\n%s", dumpScreen(a.comp.scr))
	}
	// b opens terminal-browser and closes viewer on tablet.
	v.handleKey(uv.Key{Code: 'b'})
	if len(spawned) != 1 || spawned[0][0] != "/usr/bin/terminal-browser" || v.open {
		t.Fatalf("b browser spawn failed: spawned=%#v open=%v", spawned, v.open)
	}

	// e opens editor at +line on main.go.
	v.openPath(dir, "main.go", true)
	waitBG(a)
	v.cursor = 2
	v.handleKey(uv.Key{Code: 'e'})
	wantEd := []string{"nvim", "+3", filepath.Join(dir, "main.go")}
	if len(spawned) != 2 || !reflect.DeepEqual(spawned[1], wantEd) {
		t.Fatalf("e editor argv got %#v, want %#v", spawned, wantEd)
	}

	// Shift+O opens folder / file externally.
	v.openPath(dir, "docs", true)
	waitBG(a)
	v.handleKey(uv.Key{Code: 'O', Text: "O"})
	if len(opened) != 1 || !strings.Contains(opened[0], filepath.Join(dir, "docs")) {
		t.Fatalf("Shift+O external opener got %#v", opened)
	}

	// Mobile [← Back] button returns to FILES list.
	a.comp.width, a.comp.height = 60, 24
	a.comp.scr.Resize(60, 24)
	v.openPath(dir, "main.go", true)
	waitBG(a)
	a.comp.renderFrame()
	scr := dumpScreen(a.comp.scr)
	r, c := findBadgePos(scr, "← Back")
	if r < 0 {
		t.Fatalf("mobile [← Back] pill not found:\n%s", scr)
	}
	a.input.hitmap.dispatchClick(c+1, r)
	if v.open || a.panels.focus != panelFiles {
		t.Fatalf("mobile Back click got open=%v focus=%v", v.open, a.panels.focus)
	}
}

func TestViewerKittyImageAndHalfBlockFallback(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer

	// Non-Kitty fallback: renders half-block '▀' glyphs.
	v.openPath(dir, "pic.png", true)
	waitBG(a)
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "▀") {
		t.Fatalf("expected half-block '▀' fallback on non-Kitty host:\n%s", dumpScreen(a.comp.scr))
	}

	// Kitty-confirmed host: uploads PNG, emits placement, rehydrates, and deletes on close.
	a.comp.gfx.confirmDirect()
	a.comp.renderFrame()
	if v.imgHostID == 0 || !v.imgUploaded || a.comp.gfx.viewerPlace == nil {
		t.Fatalf("expected Kitty viewer image uploaded & placed: id=%d up=%v place=%v", v.imgHostID, v.imgUploaded, a.comp.gfx.viewerPlace)
	}
	oldID := v.imgHostID
	v.rehydrateKittyImage()
	if v.imgHostID == oldID || !v.imgUploaded {
		t.Fatalf("expected rehydrateKittyImage to re-upload PNG (old=%d new=%d)", oldID, v.imgHostID)
	}
	v.close()
	if v.imgHostID != 0 || a.comp.gfx.viewerPlace != nil {
		t.Fatalf("expected viewer close to clear Kitty image: id=%d place=%v", v.imgHostID, a.comp.gfx.viewerPlace)
	}
	delBytes := a.comp.gfx.takeDelBytes()
	if !bytes.Contains(delBytes, []byte("a=d,d=I")) {
		t.Fatalf("expected d=I delete APC on viewer close, got %q", delBytes)
	}
}
