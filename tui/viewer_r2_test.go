package tui

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

func TestViewerR2RenderedModeRefEditorAndFocusReturn(t *testing.T) {
	a, dir, st := seedViewerApp(t, 150, 30)
	v := &a.panels.drawer.viewer

	var spawned [][]string
	v.spawnEditorFn = func(argv []string, _ string) { spawned = append(spawned, argv) }
	v.editorArgvFn = func(abs string, line int) ([]string, error) {
		return preview.BuildEditorArgv([]string{"nvim"}, abs, line)
	}
	v.lookupBrowserFn = func(p string) (string, []string, bool) {
		return "/usr/bin/terminal-browser", []string{"open", p}, true
	}

	// #2: In Rendered Markdown mode, '@' sends plain @README.md (no :L) and 'e' omits +line.
	v.openPath(dir, "README.md", true)
	waitBG(a)
	a.comp.renderFrame()
	if strings.Contains(dumpScreen(a.comp.scr), "L1/") {
		t.Fatalf("Rendered mode must hide misleading L<cur>/<total> footer:\n%s", dumpScreen(a.comp.scr))
	}
	if !strings.Contains(dumpScreen(a.comp.scr), "Rendered ·") {
		t.Fatalf("Rendered mode footer missing scroll indicator:\n%s", dumpScreen(a.comp.scr))
	}
	v.handleKey(uv.Key{Code: 'V', Text: "V"})
	v.handleKey(uv.Key{Code: 'j'})
	v.handleKey(uv.Key{Code: '@', Text: "@"})
	if got := st.inputString(); got != "@README.md " {
		t.Fatalf("Rendered mode '@' got %q, want %q", got, "@README.md ")
	}
	// #3: 'e' on desktop moves focus to panelNone AND omits +line in Rendered mode.
	v.handleKey(uv.Key{Code: 'e'})
	if a.panels.focus != panelNone || len(spawned) != 1 || len(spawned[0]) != 2 {
		t.Fatalf("desktop 'e' in Rendered mode got focus=%v spawned=%#v", a.panels.focus, spawned)
	}

	// #3: 'b' on desktop HTML moves focus to panelNone and validates path via ConfinedPath.
	v.openPath(dir, "page.html", true)
	waitBG(a)
	v.handleKey(uv.Key{Code: 'b'})
	if a.panels.focus != panelNone || len(spawned) != 2 || spawned[1][0] != "/usr/bin/terminal-browser" {
		t.Fatalf("desktop 'b' got focus=%v spawned=%#v", a.panels.focus, spawned)
	}
}

func TestViewerR2ShiftGReopenDiskRefreshAndClickResize(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer

	longPath := filepath.Join(dir, "long.txt")
	var sb strings.Builder
	for i := range 80 {
		sb.WriteString("line ")
		sb.WriteString(strings.Repeat("x", i%5))
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(longPath, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	// #6: Mouse click opening file on desktop (focusViewer=false) MUST trigger PTY resize.
	rt := a.runtimes["t1"]
	stResize := &stubResizeStream{}
	rt.setStream(stResize)
	a.panels.drawer.files = append(a.panels.drawer.files, drawerFileEntry{relPath: "long.txt", name: "long.txt"})
	beforeW, _ := rt.vt.Size()
	v.openPath(dir, "long.txt", false)
	waitBG(a)
	afterW, _ := rt.vt.Size()
	if afterW >= beforeW {
		t.Fatalf("click-opening viewer on desktop did not shrink pane PTY (before=%d after=%d)", beforeW, afterW)
	}

	// #4: Shift+G (Code=='g', Mod==ModShift) jumps to bottom, NOT top.
	a.panels.focus = panelFileViewer
	a.comp.renderFrame()
	v.handleKey(uv.Key{Code: 'g', Mod: uv.ModShift})
	if v.cursor != 79 {
		t.Fatalf("Shift+G got cursor=%d, want 79", v.cursor)
	}
	v.handleKey(uv.Key{Code: 'g'})
	if v.cursor != 0 {
		t.Fatalf("g got cursor=%d, want 0", v.cursor)
	}
	v.handleKey(uv.Key{Code: uv.KeyEnd})
	if v.cursor != 79 {
		t.Fatalf("End got cursor=%d, want 79", v.cursor)
	}

	// #5: External file edit MUST appear on reopen (and on 'r' refresh).
	if err := os.WriteFile(longPath, []byte("EDITED_MARKER\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v.openPath(dir, "long.txt", true)
	waitBG(a)
	if v.content == nil || v.content.Lines != 1 {
		t.Fatalf("reopen did not re-read edited file from disk: %+v", v.content)
	}
	if err := os.WriteFile(longPath, []byte("REFRESH_A\nREFRESH_B\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v.handleKey(uv.Key{Code: 'r'})
	waitBG(a)
	if v.content == nil || v.content.Lines != 2 {
		t.Fatalf("'r' refresh did not reload file: %+v", v.content)
	}
}

func TestViewerR2ControlCharRefSymlinkFIFOAndRemoteClose(t *testing.T) {
	a, dir, st := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer

	// #7: Refuse '@' on filenames containing newline, ESC, DEL, or C1 control chars.
	for _, bad := range []string{"foo\nrm -rf /", "bar\x1b[2J", "baz\x7f", "c1\u0085x"} {
		v.cwd, v.relPath = dir, bad
		v.sendReference()
		v.sendFileRefFromList(bad)
	}
	if got := st.inputString(); got != "" {
		t.Fatalf("control-char @ref leaked bytes to pane: %q", got)
	}

	// #1: FIFO / symlink rejected by e, b, Shift+O.
	fifo := filepath.Join(dir, "pipe.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "main.go"), filepath.Join(dir, "sym.go")); err != nil {
		t.Fatal(err)
	}
	called := false
	v.openExternalFn = func(_ string, _ []string) error { called = true; return nil }
	v.spawnEditorFn = func(_ []string, _ string) { called = true }
	for _, bad := range []string{"pipe.fifo", "sym.go"} {
		v.openFileInEditor(dir, bad, 1)
		v.openExternal(dir, bad, false)
	}
	if called {
		t.Fatal("e/Shift+O allowed FIFO or symlink")
	}

	// #11: Switching to a remote workspace or new cwd closes stale viewer.
	v.openPath(dir, "main.go", true)
	waitBG(a)
	a.session.ApplyMachines([]ship.Machine{{Name: "box", ID: "m1", State: "connected"}})
	a.session.ApplyInitial(1, []ship.Terminal{{Address: "box/r1", State: "live", Cwd: "/remote"}})
	a.session.CreateSpaceWithIDs("box", "rsp1", "remote", "/remote", "rtb1", "1", "r1")
	a.panels.drawer.maybeRefresh()
	if v.open {
		t.Fatal("switching to remote workspace did not close stale viewer")
	}
}

func TestViewerR2ContrastAspectRatioAndTabOrder(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 150, 30)
	v := &a.panels.drawer.viewer
	v.openPath(dir, "README.md", true)
	waitBG(a)

	// #10: Tab from FILES -> FILE VIEWER; Shift+Tab from FILE VIEWER -> FILES.
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panels.focus != panelFileViewer {
		t.Fatalf("Tab from FILES got focus=%v, want panelFileViewer", a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab, Mod: uv.ModShift}))
	if a.panels.focus != panelFiles {
		t.Fatalf("Shift+Tab from FILE VIEWER got focus=%v, want panelFiles", a.panels.focus)
	}

	// #8: Low-contrast span Fg is nudged to >= 3.0 against actual row Bg (including cursor row).
	st := v.spanStyle(&preview.Span{Text: "low", Fg: a.theme.CursorRowBg}, a.theme.CursorRowBg, true)
	if r := contrastRatio(st.Fg, st.Bg); r < minMutedContrast {
		t.Fatalf("spanStyle contrast %.2f < %.1f on CursorRowBg", r, minMutedContrast)
	}

	// #9: Uniform aspect-ratio cell fit (200x100 px with 10x20 cells -> 4:1 cell ratio -> 20x5, never squished).
	cols, rows := fitCellsPreserveAspect(200, 100, 10, 20, 40, 20)
	if cols != 20 || rows != 5 {
		t.Fatalf("fitCellsPreserveAspect(200,100,10,20,40,20) = (%d,%d), want (20,5)", cols, rows)
	}
	cols2, rows2 := fitCellsPreserveAspect(400, 200, 10, 20, 20, 20)
	if cols2 != 20 || rows2 != 5 {
		t.Fatalf("fitCellsPreserveAspect shrunk width got (%d,%d), want (20,5)", cols2, rows2)
	}

	// #12: Wrap cache reuses slice for identical (gen, width, wrap, sourceMode).
	v.openPath(dir, "main.go", true)
	waitBG(a)
	v.wrap = true
	v.wrapSet = true
	w1 := v.activeLines(20)
	w2 := v.activeLines(20)
	if len(w1) == 0 || &w1[0] != &w2[0] {
		t.Fatal("expected wrap cache hit on identical (gen, width, wrap, sourceMode)")
	}

	// #13 & Kitty modal occlusion / delete check.
	a.comp.gfx.confirmDirect()
	v.openPath(dir, "pic.png", true)
	waitBG(a)
	a.comp.renderFrame()
	if a.comp.gfx.viewerPlace == nil {
		t.Fatal("expected viewer Kitty placement")
	}
	// Light-polarity check: dark background returns true, white returns false.
	if !isDarkColor(color.RGBA{R: 20, G: 20, B: 30, A: 255}) || isDarkColor(color.RGBA{R: 245, G: 245, B: 250, A: 255}) {
		t.Fatal("isDarkColor polarity inverted")
	}
	v.close()
	if !bytes.Contains(a.comp.gfx.takeDelBytes(), []byte("a=d,d=I")) {
		t.Fatal("closing viewer did not emit d=I delete")
	}
}

func TestViewerR3EmptyMarkdownNoSpinAndSingleFlightSem(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer

	// Must-Fix A: comment-only and blank-only .md files must render ONCE with 0 re-renders across idle frames.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"comment.md", "<!-- hidden note -->\n"},
		{"blank.md", "   \n\n\t\n"},
	} {
		if err := os.WriteFile(filepath.Join(dir, tc.name), []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		v.openPath(dir, tc.name, true)
		waitBG(a)
		// First frame establishes the real v.lastRect viewer width (settling any initial width-fallback render).
		a.comp.renderFrame()
		waitBG(a)
		if v.cache == nil || !v.cache.mdReady {
			t.Fatalf("%s did not set mdReady=true", tc.name)
		}
		rendersBefore := v.cache.mdRenders
		for range 5 {
			a.comp.renderFrame()
			waitBG(a)
		}
		if v.cache.mdRenders != rendersBefore {
			t.Fatalf("%s spun on idle frames: renders before=%d after=%d", tc.name, rendersBefore, v.cache.mdRenders)
		}
	}

	// Must-Fix B: cancelled waiting load exits cleanly while a prior decode holds the 1-slot loadSem.
	c := v.ensureCache()
	c.loadSem <- struct{}{}
	v.loadPath(dir, "main.go")
	v.loadPath(dir, "README.md") // cancels main.go load while blocked on sem
	if !v.loading || v.relPath != "README.md" {
		t.Fatalf("expected README.md waiting on sem, got loading=%v rel=%q", v.loading, v.relPath)
	}
	<-c.loadSem
	waitBG(a)
	if v.content == nil || v.content.RelPath != "README.md" {
		t.Fatalf("expected README.md to complete after sem release, got %+v", v.content)
	}
}

func TestViewerR3RangeListActionsKittySwitchPTYRestoreAndRemoteToast(t *testing.T) {
	a, dir, st := seedViewerApp(t, 150, 30)
	v := &a.panels.drawer.viewer
	rt := a.runtimes["t1"]
	a.syncPaneSizes()
	origW, _ := rt.vt.Size()

	// PTY shrinks on viewer open and restores on close.
	v.openPath(dir, "main.go", false)
	waitBG(a)
	if openW, _ := rt.vt.Size(); openW >= origW {
		t.Fatalf("expected PTY shrink on open (orig=%d open=%d)", origW, openW)
	}
	// Exact visual range end line in Source/Code mode (@main.go:L2-L4 ).
	a.panels.focus = panelFileViewer
	v.cursor = 1
	v.handleKey(uv.Key{Code: 'V', Text: "V"})
	v.handleKey(uv.Key{Code: 'j'})
	v.handleKey(uv.Key{Code: 'j'})
	v.handleKey(uv.Key{Code: '@', Text: "@"})
	if got := st.inputString(); got != "@main.go:L2-L4 " {
		t.Fatalf("range ref got %q, want %q", got, "@main.go:L2-L4 ")
	}
	// Kitty image clears on file switch (pic.png -> main.go).
	a.comp.gfx.confirmDirect()
	v.openPath(dir, "pic.png", true)
	waitBG(a)
	a.comp.renderFrame()
	if v.imgHostID == 0 || a.comp.gfx.viewerPlace == nil {
		t.Fatal("expected pic.png Kitty placement")
	}
	v.openPath(dir, "main.go", true)
	waitBG(a)
	if v.imgHostID != 0 || a.comp.gfx.viewerPlace != nil || !bytes.Contains(a.comp.gfx.takeDelBytes(), []byte("a=d,d=I")) {
		t.Fatal("switching away from pic.png did not clear Kitty image")
	}
	v.close()
	if closedW, _ := rt.vt.Size(); closedW != origW {
		t.Fatalf("closing viewer did not restore PTY width (got=%d want=%d)", closedW, origW)
	}

	assertFilesListActionsAndRemoteToast(t, a, dir, st)
}

func assertFilesListActionsAndRemoteToast(t *testing.T, a *App, dir string, st *stubInputStream) {
	t.Helper()
	v := &a.panels.drawer.viewer
	var spawned [][]string
	var opened []string
	v.spawnEditorFn = func(argv []string, _ string) { spawned = append(spawned, argv) }
	v.editorArgvFn = func(abs string, line int) ([]string, error) {
		return preview.BuildEditorArgv([]string{"nvim"}, abs, line)
	}
	v.openExternalFn = func(name string, args []string) error {
		opened = append(opened, name+":"+strings.Join(args, " "))
		return nil
	}

	// @, e, Shift+O triggered directly from FILES list.
	a.panels.focus = panelFiles
	a.panels.cursor[panelFiles] = 2 // main.go
	a.panels.handleKey(uv.KeyPressEvent{Code: '@', Text: "@"})
	if !strings.Contains(st.inputString(), "@main.go ") {
		t.Fatalf("FILES '@' did not send @main.go: %q", st.inputString())
	}
	a.panels.handleKey(uv.KeyPressEvent{Code: 'e'})
	if len(spawned) != 1 || !strings.HasSuffix(spawned[0][len(spawned[0])-1], "main.go") {
		t.Fatalf("FILES 'e' unexpected spawned: %#v", spawned)
	}
	if a.panels.focus != panelNone {
		t.Fatalf("FILES 'e' did not return focus to panelNone, got %v", a.panels.focus)
	}
	a.panels.focus = panelFiles
	a.panels.handleKey(uv.KeyPressEvent{Code: 'O', Text: "O"})
	if len(opened) != 1 || !strings.Contains(opened[0], filepath.Join(dir, "main.go")) {
		t.Fatalf("FILES 'O' unexpected opened: %#v", opened)
	}

	// Polish D: stale cwd shows toast instead of silent return.
	v.cwd = filepath.Join(dir, "other")
	v.relPath = "main.go"
	a.toast = toastState{}
	v.sendReference()
	if !a.toast.visible || !a.toast.isError {
		t.Fatalf("expected error toast on stale cwd @ref, got %+v", a.toast)
	}
}

func TestViewerHTMLGlamourRenderedSourceToggleNoSpinAndContrast(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer

	richHTML := "<html><head><title>Spec</title></head><body><h1>Heading</h1><table><tr><th>A</th><th>B</th></tr><tr><td>1</td><td>2</td></tr></table></body></html>"
	emptyHTML := "<!-- hidden comment only -->\n   \n"
	if err := os.WriteFile(filepath.Join(dir, "rich.html"), []byte(richHTML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "empty.html"), []byte(emptyHTML), 0o600); err != nil {
		t.Fatal(err)
	}

	v.openPath(dir, "rich.html", true)
	waitBG(a)
	a.comp.renderFrame()
	waitBG(a)
	if !v.isGlamourRendered() || v.gutterWidth() != 0 {
		t.Fatalf("HTML should open gutterless in glamour rendered mode (glamour=%v gutter=%d)", v.isGlamourRendered(), v.gutterWidth())
	}
	if v.cache == nil || !v.cache.mdReady {
		t.Fatal("expected mdReady=true for rendered HTML")
	}
	rendered := dumpScreen(a.comp.scr)
	if strings.Contains(rendered, "# Heading") || strings.Contains(rendered, "<h1>") {
		t.Fatalf("HTML rendered view leaked raw heading/tag:\n%s", rendered)
	}
	if !strings.Contains(rendered, "Heading") {
		t.Fatalf("HTML rendered view missing Heading:\n%s", rendered)
	}
	assertHTMLContrastAtLeast3(t, a, v)

	// Toggle v -> syntax-highlighted line-numbered HTML source.
	v.handleKey(uv.Key{Code: 'v'})
	if v.isGlamourRendered() || v.gutterWidth() == 0 {
		t.Fatalf("HTML source mode should enable gutter (glamour=%v gutter=%d)", v.isGlamourRendered(), v.gutterWidth())
	}

	// Comment-only HTML must not spin on idle frames.
	assertEmptyHTMLNoSpin(t, a, dir)
}

func assertEmptyHTMLNoSpin(t *testing.T, a *App, dir string) {
	t.Helper()
	v := &a.panels.drawer.viewer
	v.openPath(dir, "empty.html", true)
	waitBG(a)
	a.comp.renderFrame()
	waitBG(a)
	if v.cache == nil || !v.cache.mdReady {
		t.Fatal("expected mdReady=true for empty.html")
	}
	rendersBefore := v.cache.mdRenders
	for range 5 {
		a.comp.renderFrame()
		waitBG(a)
	}
	if v.cache.mdRenders != rendersBefore {
		t.Fatalf("empty.html spun on idle frames: before=%d after=%d", rendersBefore, v.cache.mdRenders)
	}
}

func TestViewerRenderTimeoutFallbackAndSemRelease(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 120, 30)
	v := &a.panels.drawer.viewer
	bad := strings.Repeat("*a_", 40000) // ~120 KB pathological Markdown
	if err := os.WriteFile(filepath.Join(dir, "slow.md"), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	v.openPath(dir, "slow.md", true)
	waitBG(a)
	if !v.sourceMode {
		t.Fatal("expected timeout to fall back to sourceMode=true")
	}
	if !a.toast.visible || !strings.Contains(a.toast.text, "timed out") {
		t.Fatalf("expected timeout toast, got %+v", a.toast)
	}
	if v.cache == nil || len(v.cache.loadSem) != 0 {
		t.Fatalf("expected loadSem released after timeout, len=%d", len(v.cache.loadSem))
	}
	assertRepeatedVAndWideMD(t, a, v, dir)
}

func assertRepeatedVAndWideMD(t *testing.T, a *App, v *fileViewerState, dir string) {
	t.Helper()
	// Repeated 'v' presses must stay in source mode without launching new renders.
	before := v.cache.mdRenders
	v.handleKey(uv.Key{Code: 'v'})
	a.comp.renderFrame()
	if v.cache.mdInFlight {
		t.Fatal("first 'v' after timeout launched a render")
	}
	v.handleKey(uv.Key{Code: 'v'})
	a.comp.renderFrame()
	if v.cache.mdInFlight {
		t.Fatal("second 'v' after timeout launched a render")
	}
	waitBG(a)
	if !v.sourceMode || v.cache.mdInFlight || v.cache.mdRenders != before {
		t.Fatalf("repeated 'v' after timeout escaped sourceMode or launched render (src=%v inFlight=%v renders=%d->%d)", v.sourceMode, v.cache.mdInFlight, before, v.cache.mdRenders)
	}

	// Wide .md table rejected pre-Glamour in Source mode with toast.
	wide := "|" + strings.Repeat("a|", 250) + "\n|" + strings.Repeat("---|", 250) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "wide.md"), []byte(wide), 0o600); err != nil {
		t.Fatal(err)
	}
	a.toast = toastState{}
	v.openPath(dir, "wide.md", true)
	waitBG(a)
	if !v.sourceMode || !a.toast.visible || !strings.Contains(a.toast.text, "too complex") {
		t.Fatalf("expected wide.md pre-glamour rejection fallback, src=%v toast=%+v", v.sourceMode, a.toast)
	}
}

func assertHTMLContrastAtLeast3(t *testing.T, a *App, v *fileViewerState) {
	t.Helper()
	for _, cursorRow := range []bool{false, true} {
		bg := a.theme.RailBg
		if cursorRow {
			bg = a.theme.CursorRowBg
		}
		for _, ln := range v.content.StyledLines {
			for _, sp := range ln.Spans {
				if strings.TrimSpace(sp.Text) == "" {
					continue
				}
				st := v.spanStyle(&sp, bg, cursorRow)
				if ratio := contrastRatio(st.Fg, st.Bg); ratio < 3.0 {
					t.Fatalf("HTML span %q contrast %.2f < 3.0 (cursorRow=%v)", sp.Text, ratio, cursorRow)
				}
			}
		}
	}
}
