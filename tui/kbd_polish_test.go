package tui

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
)

func TestKbdPolishFilesEscChainAndKittyCleanup(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 150, 30)
	d := &a.panels.drawer
	d.cwd, d.loaded = dir, true
	a.panels.drawerOpen = true
	a.syncPaneSizes()
	basePaneW, _ := a.runtimes["t1"].vt.Size()

	// Open file viewer with simulated Kitty image host ID, then focus FILES.
	d.viewer.openPath(dir, "main.go", false)
	waitBG(a)
	d.viewer.imgHostID = 42
	a.panels.focusPanel(panelFiles)
	a.syncPaneSizes()
	viewerOpenPaneW, _ := a.runtimes["t1"].vt.Size()
	if viewerOpenPaneW >= basePaneW {
		t.Fatalf("expected viewer to narrow pane: viewer=%d base=%d", viewerOpenPaneW, basePaneW)
	}
	assertLastPanelHint(t, a, panelFiles, "Esc", "close")

	// Start '/' filter, type "main", press Esc -> Layer 1 cancels edit keeping viewer & drawer open.
	assertFilesFilterEscLayers(t, a, d)

	// Layer 3: Esc closes open file viewer, cleans Kitty image, reclaims pane width, KEEPS focus in FILES.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.viewer.open || d.viewer.imgHostID != 0 || !a.panels.drawerOpen || a.panels.focus != panelFiles {
		t.Fatalf("Layer 3 Esc failed: viewer=%v kitty=%d drawer=%v focus=%v", d.viewer.open, d.viewer.imgHostID, a.panels.drawerOpen, a.panels.focus)
	}
	if got, _ := a.runtimes["t1"].vt.Size(); got <= viewerOpenPaneW {
		t.Fatalf("Layer 3 Esc did not reclaim pane width: got=%d prev=%d", got, viewerOpenPaneW)
	}
	assertLastPanelHint(t, a, panelFiles, "Esc/q", "hide")

	// Layer 4: Esc hides right drawer, focuses panelNone, gives full width back to pane, marks frame dirty.
	a.loop.frameDirty.Store(false)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if a.panels.drawerOpen || a.panels.focus != panelNone || !a.loop.frameDirty.Load() {
		t.Fatalf("Layer 4 Esc failed: drawer=%v focus=%v dirty=%v", a.panels.drawerOpen, a.panels.focus, a.loop.frameDirty.Load())
	}
	if got, _ := a.runtimes["t1"].vt.Size(); got <= basePaneW {
		t.Fatalf("Layer 4 Esc did not expand pane width after hiding drawer: got=%d base=%d", got, basePaneW)
	}
}

func assertFilesFilterEscLayers(t *testing.T, a *App, d *drawerState) {
	t.Helper()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "main")
	assertLastPanelHint(t, a, panelFiles, "Esc", "clear")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.filter.isActive(panelFiles) || !d.viewer.open || !a.panels.drawerOpen || a.panels.focus != panelFiles {
		t.Fatalf("Layer 1 Esc failed: active=%v viewer=%v drawer=%v focus=%v", d.filter.isActive(panelFiles), d.viewer.open, a.panels.drawerOpen, a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "main")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.filter.isActive(panelFiles) || !d.viewer.open || !a.panels.drawerOpen || a.panels.focus != panelFiles {
		t.Fatalf("Layer 2 Esc failed: active=%v viewer=%v drawer=%v focus=%v", d.filter.isActive(panelFiles), d.viewer.open, a.panels.drawerOpen, a.panels.focus)
	}
}

func assertLastPanelHint(t *testing.T, a *App, id panelID, wantKey, wantDesc string) {
	t.Helper()
	hints := a.panels.modeHints(id)
	if len(hints) == 0 {
		t.Fatalf("empty modeHints for panel %v", id)
	}
	got := hints[len(hints)-1]
	if got.key != wantKey || got.desc != wantDesc {
		t.Fatalf("panel %v last hint = %+v, want {%q %q}", id, got, wantKey, wantDesc)
	}
}

func TestKbdPolishChangesEscChainAndCrossViewer(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 150, 30)
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = dir, dir, true
	d.changes = []drawerChangeEntry{{xy: " M", code: "M", path: "main.go", hasUnstaged: true}}
	a.panels.drawerOpen = true
	a.panels.focusPanel(panelChanges)

	d.diff.open = true
	d.diff.repoRoot = dir
	d.diff.relPath = "main.go"
	d.diff.content = &preview.DiffContent{RelPath: "main.go", DisplayPath: "main.go"}
	assertLastPanelHint(t, a, panelChanges, "Esc", "close")

	// Filter edit -> Enter locks -> Esc clears filter keeping diff & CHANGES focus.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "main")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.filter.isActive(panelChanges) || !d.diff.open || a.panels.focus != panelChanges {
		t.Fatalf("CHANGES Layer 2 Esc failed: filter=%v diff=%v focus=%v", d.filter.isActive(panelChanges), d.diff.open, a.panels.focus)
	}

	// Layer 3: Esc closes diff keeping focus in CHANGES.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.diff.open || !a.panels.drawerOpen || a.panels.focus != panelChanges {
		t.Fatalf("CHANGES Layer 3 Esc failed: diff=%v drawer=%v focus=%v", d.diff.open, a.panels.drawerOpen, a.panels.focus)
	}

	// Cross-viewer: FILES focused while diff open -> Esc closes diff keeping FILES focus.
	d.diff.open = true
	a.panels.focusPanel(panelFiles)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.diff.open || !a.panels.drawerOpen || a.panels.focus != panelFiles {
		t.Fatalf("cross-viewer FILES+diff Esc failed: diff=%v drawer=%v focus=%v", d.diff.open, a.panels.drawerOpen, a.panels.focus)
	}

	// Cross-viewer: CHANGES focused while file viewer open -> Esc closes file viewer keeping CHANGES focus.
	d.viewer.open = true
	a.panels.focusPanel(panelChanges)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.viewer.open || !a.panels.drawerOpen || a.panels.focus != panelChanges {
		t.Fatalf("cross-viewer CHANGES+viewer Esc failed: viewer=%v drawer=%v focus=%v", d.viewer.open, a.panels.drawerOpen, a.panels.focus)
	}

	// Layer 4: Esc hides drawer and focuses panelNone.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if a.panels.drawerOpen || a.panels.focus != panelNone {
		t.Fatalf("CHANGES Layer 4 Esc failed: drawer=%v focus=%v", a.panels.drawerOpen, a.panels.focus)
	}
}

func TestKbdPolishTabletSpacesHerdQFoldedMobileAndMods(t *testing.T) {
	a, dir, st := seedViewerApp(t, 150, 30)
	d := &a.panels.drawer
	d.cwd, d.loaded = dir, true

	// Plain 'q' on FILES with viewer + Kitty image + locked filter hides drawer & closes viewer in ONE PTY resize.
	a.panels.drawerOpen = true
	d.viewer.openPath(dir, "main.go", false)
	waitBG(a)
	d.viewer.imgHostID = 99
	d.filter.begin(panelFiles, "main.go")
	d.filter.files.query = "main"
	d.filter.files.editing = false
	a.panels.focusPanel(panelFiles)
	a.syncPaneSizes()
	st.mu.Lock()
	resizesBefore := len(st.resizes)
	st.mu.Unlock()
	a.loop.frameDirty.Store(false)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Text: "q"})
	st.mu.Lock()
	resizeDelta := len(st.resizes) - resizesBefore
	st.mu.Unlock()
	if a.panels.drawerOpen || d.viewer.open || d.viewer.imgHostID != 0 || a.panels.focus != panelNone || !a.loop.frameDirty.Load() {
		t.Fatalf("plain q in FILES failed: drawer=%v viewer=%v kitty=%d focus=%v dirty=%v",
			a.panels.drawerOpen, d.viewer.open, d.viewer.imgHostID, a.panels.focus, a.loop.frameDirty.Load())
	}
	if resizeDelta > 1 {
		t.Fatalf("plain q with viewer open caused %d PTY resizes, want <= 1", resizeDelta)
	}

	// Plain 'q' on CHANGES closes open diff viewer and hides drawer.
	d.filter.clearAll()
	a.panels.drawerOpen = true
	d.diff.open = true
	a.panels.focusPanel(panelChanges)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Text: "q"})
	if a.panels.drawerOpen || d.diff.open || a.panels.focus != panelNone {
		t.Fatalf("plain q in CHANGES with diff failed: drawer=%v diff=%v focus=%v", a.panels.drawerOpen, d.diff.open, a.panels.focus)
	}

	assertTabletEscRestore(t, a, dir)
	assertLeftSidebarDismiss(t, a, panelSpaces, uv.KeyPressEvent{Code: uv.KeyEscape}, false)
	assertLeftSidebarDismiss(t, a, panelHerd, uv.KeyPressEvent{Code: 'q', Text: "q"}, true)
	assertModifiedQIgnored(t, a, dir)
	assertMobileOnePressDismiss(t, a)
}

func assertTabletEscRestore(t *testing.T, a *App, dir string) {
	t.Helper()
	d := &a.panels.drawer
	a.comp.handleWindowResize(96, 26)
	a.panels.drawerOpen = true
	d.viewer.openPath(dir, "main.go", false)
	waitBG(a)
	a.panels.focusPanel(panelFiles)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if d.viewer.open || !a.panels.drawerOpen || a.panels.focus != panelFiles || a.currentBentoLayout().panes.Empty() {
		t.Fatalf("tablet 1st Esc failed: viewer=%v drawer=%v focus=%v", d.viewer.open, a.panels.drawerOpen, a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if a.panels.drawerOpen || a.panels.focus != panelNone {
		t.Fatalf("tablet 2nd Esc failed: drawer=%v focus=%v", a.panels.drawerOpen, a.panels.focus)
	}
}

func assertLeftSidebarDismiss(t *testing.T, a *App, panel panelID, ev uv.KeyPressEvent, fold bool) {
	t.Helper()
	a.cfg.SidebarVisible = true
	a.panels.spacesFolded = fold && panel == panelSpaces
	a.panels.herdFolded = fold && panel == panelHerd
	a.panels.focusPanel(panel)
	assertLastPanelHint(t, a, panel, "Esc/q", "hide")
	a.input.handleKeyPress(ev)
	if a.cfg.SidebarVisible || a.panels.focus != panelNone {
		t.Fatalf("panel %v fold=%v ev=%+v failed to hide left sidebar: visible=%v focus=%v", panel, fold, ev, a.cfg.SidebarVisible, a.panels.focus)
	}
}

func assertModifiedQIgnored(t *testing.T, a *App, dir string) {
	t.Helper()
	d := &a.panels.drawer
	for _, mod := range []uv.KeyMod{uv.ModShift, uv.ModCtrl, uv.ModAlt, uv.ModSuper, uv.ModHyper, uv.ModCtrl | uv.ModNumLock} {
		a.panels.drawerOpen = true
		a.panels.focusPanel(panelFiles)
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Mod: mod})
		if !a.panels.drawerOpen || a.panels.focus != panelFiles {
			t.Fatalf("modified q (mod=%v) must not hide FILES drawer", mod)
		}
		d.viewer.openPath(dir, "main.go", true)
		waitBG(a)
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Mod: mod})
		if !d.viewer.open || a.panels.focus != panelFileViewer {
			t.Fatalf("modified q (mod=%v) must not close file viewer", mod)
		}
		d.viewer.close()
		d.diff.open = true
		a.panels.focusPanel(panelDiffViewer)
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Mod: mod})
		if !d.diff.open || a.panels.focus != panelDiffViewer {
			t.Fatalf("modified q (mod=%v) must not close diff viewer", mod)
		}
		d.diff.close()
	}
	// NumLock alone (Kitty report-all-keys lock bit) must still allow plain 'q' dismiss/close.
	a.panels.drawerOpen = true
	a.panels.focusPanel(panelFiles)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Mod: uv.ModNumLock})
	if a.panels.drawerOpen || a.panels.focus != panelNone {
		t.Fatalf("q+NumLock must hide FILES drawer: drawer=%v focus=%v", a.panels.drawerOpen, a.panels.focus)
	}
	d.viewer.openPath(dir, "main.go", true)
	waitBG(a)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Mod: uv.ModNumLock})
	if d.viewer.open {
		t.Fatal("q+NumLock must close file viewer")
	}
	d.diff.open = true
	a.panels.focusPanel(panelDiffViewer)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Mod: uv.ModNumLock})
	if d.diff.open {
		t.Fatal("q+NumLock must close diff viewer")
	}
}

func assertMobileOnePressDismiss(t *testing.T, a *App) {
	t.Helper()
	a.comp.handleWindowResize(60, 24)
	a.panels.drawer.filter.clearAll()
	a.cfg.SidebarVisible = true
	a.panels.drawerOpen = true
	for _, p := range []panelID{panelSpaces, panelHerd, panelFiles, panelChanges} {
		for _, ev := range []uv.KeyPressEvent{{Code: uv.KeyEscape}, {Code: 'q', Text: "q"}} {
			a.panels.focusPanel(p)
			a.panels.drawer.viewer.open = true
			a.panels.drawer.diff.open = false
			a.input.handleKeyPress(ev)
			if a.panels.focus != panelNone || !a.cfg.SidebarVisible || !a.panels.drawerOpen || a.panels.drawer.viewer.open || a.panels.drawer.diff.open {
				t.Fatalf("mobile 1-press dismiss panel=%v ev=%+v failed: focus=%v side=%v drawer=%v viewer=%v diff=%v",
					p, ev, a.panels.focus, a.cfg.SidebarVisible, a.panels.drawerOpen, a.panels.drawer.viewer.open, a.panels.drawer.diff.open)
			}
		}
	}
	// Widening back to 150 cols must NOT resurrect a stale viewer.
	a.comp.handleWindowResize(150, 30)
	if a.panels.drawer.viewer.open || a.panels.drawer.diff.open {
		t.Fatal("widening to desktop resurrected hidden viewer after mobile dismiss")
	}
}
