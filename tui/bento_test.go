package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func assertContainsAll(t *testing.T, label, haystack string, needles ...string) {
	t.Helper()
	for _, want := range needles {
		if !strings.Contains(haystack, want) {
			t.Fatalf("%s missing %q:\n%s", label, want, haystack)
		}
	}
}

func assertTabBarNoBleedOrTabWalls(t *testing.T, row0, row1, row2 string) {
	t.Helper()
	if strings.ContainsAny(row0, "▄▗▖") || strings.ContainsAny(row2, "▀▝▘") {
		t.Fatalf("active tab must only fill label background, not top/bottom box border:\n%s\n%s", row0, row2)
	}
	if strings.Contains(row1, "│ claude") || strings.Contains(row1, "claude  × │") {
		t.Fatalf("tabs must not have │ dividers around them: %q", row1)
	}
	if strings.Contains(row1, "> FILES") || strings.Contains(row1, ">  FILES") {
		t.Fatalf("FILES header must not have leading '>': %q", row1)
	}
}

func TestBentoY0To2HeaderAlignmentAndAccordionFolding(t *testing.T) {
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	a.comp.width = 120
	a.comp.height = 28
	a.panels.drawerOpen = true
	a.panels.drawer.files = []drawerFileEntry{{relPath: "src", name: "src", isDir: true}, {relPath: "README.md", name: "README.md"}}
	a.panels.drawer.branch = "main"
	a.panels.drawer.changes = []drawerChangeEntry{{code: "M", path: "README.md"}}
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"-bash"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")
	a.session.CreateTabWithID("", "sp1", "tb2", "2", "t2")
	a.session.SelectTab("", "sp1", "tb2")

	layout := a.currentBentoLayout()
	if layout.side.Min.Y != 0 || layout.tabBar.Min.Y != 0 || layout.drawer.Min.Y != 0 {
		t.Fatalf("all 3 bento columns must start at Y=0: side=%v tabBar=%v drawer=%v", layout.side, layout.tabBar, layout.drawer)
	}
	buf := uv.NewScreenBuffer(120, 28)
	var hits HitMap
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &hits)
	a.comp.drawTabBar(&buf, layout.tabBar, &hits)
	a.comp.drawPaneLayer(&buf, layout.panes, &hits)
	a.panels.drawer.drawDrawer(&buf, layout.drawer, layout.drawerGap, &hits)
	a.comp.drawStatusBar(&buf, layout.bottom, &hits)

	row0, row1, row2 := lineText(&buf, 0), lineText(&buf, 1), lineText(&buf, 2)
	if strings.Count(row0, "╭") < 3 {
		t.Fatalf("row 0 missing 3 aligned top card corners: %q", row0)
	}
	assertContainsAll(t, "row 1", row1, "SPACES", " <<  ", " 2:claude  × ", " >> ", "FILES")
	if strings.Contains(row1, "<< │") || strings.Contains(row1, "│ >>") {
		t.Fatalf("TabBar toggles must not have │ vertical borders: %q", row1)
	}
	assertTabBarNoBleedOrTabWalls(t, row0, row1, row2)
	assertContainsAll(t, "row 2", row2, "╰")
	if strings.ContainsAny(row2, "├┤┴") {
		t.Fatalf("row 2 must omit sidebar header dividers and tab toggle joints: %q", row2)
	}

	// Active tab segment has Focus background fill; clicking '×' closes tb2.
	claudeIdx := strings.Index(row1, "claude")
	claudeCell := buf.CellAt(len([]rune(row1[:claudeIdx])), 1)
	if claudeCell == nil || !sameColor(claudeCell.Style.Bg, a.pal.Focus) {
		t.Fatalf("active tab must be filled with Focus color, got %+v", claudeCell)
	}
	xIdx := strings.Index(row1, "×")
	assertConfirmAndCloseTab(t, a, &hits, len([]rune(row1[:xIdx])), 1)

	// Accordion folding on SPACES '<'.
	hits.dispatchClick(layout.side.Max.X-3, 1)
	if !a.panels.spacesFolded {
		t.Fatal("clicking SPACES '<' did not fold SPACES box")
	}
	if spBox, herdBox := allocateSidebarBoxes(layout.side, 1, a.panels.spacesFolded, a.panels.herdFolded); spBox.Dy() != 3 || herdBox.Min.Y != 3 {
		t.Fatalf("folded SPACES box should be 3 rows, got sp=%v herd=%v", spBox, herdBox)
	}
}

func TestBentoTabBarDoubleChevronSidebarToggles(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.LayoutMode = "desktop"
	a.comp.width, a.comp.height = 120, 28
	a.panels.drawerOpen = true
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"-bash"}}})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	var hits HitMap
	a.panels.focus = panelHerd
	a.input.prefixArmed = true
	a.comp.drawTabBar(&buf, layout.tabBar, &hits)
	openLine := lineText(&buf, 1)
	assertContainsAll(t, "open sidebars row 1", openLine, " <<  ", " >> ")
	if strings.Contains(openLine, "<< │") || strings.Contains(openLine, "│ >>") {
		t.Fatalf("open TabBar must not draw │ toggle separators: %q", openLine)
	}
	for _, unwanted := range []string{"HERD", "PREFIX", "SPACES", "FILES", "CHANGES"} {
		if strings.Contains(openLine, unwanted) {
			t.Fatalf("TabBar must not pop up mode pill %q: %q", unwanted, openLine)
		}
	}

	hits.dispatchClick(layout.tabBar.Min.X+2, 1)
	if a.cfg.SidebarVisible {
		t.Fatal("clicking TabBar left '<<' did not hide SPACES/HERD sidebar")
	}
	hits.dispatchClick(layout.tabBar.Max.X-3, 1)
	if a.panels.drawerOpen {
		t.Fatal("clicking TabBar right '>>' did not close FILES/CHANGES drawer")
	}

	layoutClosed := a.currentBentoLayout()
	bufClosed := uv.NewScreenBuffer(120, 28)
	var hitsClosed HitMap
	a.comp.drawTabBar(&bufClosed, layoutClosed.tabBar, &hitsClosed)
	assertContainsAll(t, "closed sidebars row 1", lineText(&bufClosed, 1), " >>  ", " << ")

	hitsClosed.dispatchClick(layoutClosed.tabBar.Min.X+2, 1)
	if !a.cfg.SidebarVisible {
		t.Fatal("clicking TabBar left '>>' did not restore SPACES/HERD sidebar")
	}
	hitsClosed.dispatchClick(layoutClosed.tabBar.Max.X-3, 1)
	if !a.panels.drawerOpen {
		t.Fatal("clicking TabBar right '<<' did not reopen FILES/CHANGES drawer")
	}
}

func TestBentoDrawerOpenRootFilesAndGitChanges(t *testing.T) {
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "alpha.go"), []byte("package a\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "sub", "nested.txt"), []byte("hi\n"), 0o600)

	files, fErr := readDrawerFiles(dir, map[string]bool{"sub": true})
	if fErr != "" {
		t.Fatalf("readDrawerFiles err: %s", fErr)
	}
	if len(files) < 3 || !files[0].isDir || files[0].name != "sub" || files[1].relPath != "sub/nested.txt" || files[2].name != "alpha.go" {
		t.Fatalf("unexpected drawer files: %+v", files)
	}

	if snap := readDrawerGitStatus(context.Background(), dir); snap.errMsg == "" {
		t.Fatal("expected non-git fallback message for temp dir")
	}
	if _, err := exec.LookPath("git"); err == nil {
		cmd := exec.CommandContext(context.Background(), "git", "-C", dir, "init", "-b", "main") //nolint:gosec // G204: test temp dir git init
		if err := cmd.Run(); err == nil {
			snap := readDrawerGitStatus(context.Background(), dir)
			if snap.errMsg != "" || !strings.Contains(snap.branch, "main") || len(snap.changes) == 0 {
				t.Fatalf("readDrawerGitStatus on git repo = %+v", snap)
			}
		}
	}

	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.LayoutMode = "desktop"
	a.panels.drawerOpen = true
	a.panels.drawer.remote = true
	buf := uv.NewScreenBuffer(30, 20)
	var hits HitMap
	a.panels.drawer.drawDrawer(&buf, uv.Rect(0, 0, 30, 20), uv.Rectangle{}, &hits)
	assertContainsAll(t, "remote drawer", dumpBuf(&buf), "(remote workspace)")
}

func TestBentoPTYSizeParityAcrossViewportAndSplits(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.LayoutMode = "desktop"
	a := newTestAppInternal(t, cfg)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"nvim"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")
	_, _ = a.session.SplitFocused(ship.NodeColumn, "t3")
	for _, addr := range []string{"t1", "t2", "t3"} {
		rt := newPaneRuntime(a, addr, 20, 10)
		t.Cleanup(rt.close)
		a.runtimes[addr] = rt
	}

	combos := []struct {
		w, h    int
		sidebar bool
		drawer  bool
		status  bool
	}{
		{120, 36, true, false, true},
		{140, 40, true, true, true},
		{90, 24, false, true, true},
		{80, 20, false, false, false},
		{60, 14, true, true, true},
	}
	for _, tc := range combos {
		a.comp.width, a.comp.height = tc.w, tc.h
		a.cfg.SidebarVisible = tc.sidebar
		a.panels.drawerOpen = tc.drawer
		a.cfg.StatusBar = tc.status
		a.syncPaneSizes()

		paneArea := a.currentBentoLayout().panes
		tiles, _ := a.session.SolveActiveTabSeam(toShipRect(paneArea))
		_, stackHdr := buildStackGroups(tiles)
		for _, tp := range tiles {
			_, inner := paneCardInner(toUVRect(tp.Rect), stackHdr[tp.NodeID])
			dc, dr := a.desiredPaneSize(tp.TerminalAddr)
			vc, vr := a.runtimes[tp.TerminalAddr].vt.Size()
			if inner.Dx() != dc || inner.Dy() != dr || vc != dc || vr != dr {
				t.Fatalf("%+v pane %s mismatch: inner=(%d,%d) desired=(%d,%d) vt=(%d,%d)", tc, tp.TerminalAddr, inner.Dx(), inner.Dy(), dc, dr, vc, vr)
			}
		}
	}
}

func TestBentoDrawerInteractionsFoldingAndChangesColors(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.LayoutMode = "desktop"
	a.comp.width, a.comp.height = 120, 28
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "pkg"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o600)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir, Argv: []string{"claude"}}})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", dir, "tb1", "1", "t1")

	if _, err := a.dispatchAction("toggle_drawer", nil); err != nil || !a.panels.drawerOpen {
		t.Fatalf("toggle_drawer failed: err=%v open=%v", err, a.panels.drawerOpen)
	}
	layout := a.currentBentoLayout()
	for _, tc := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		fb, cb := allocateDrawerBoxes(layout.drawer, tc[0], tc[1])
		sb, hb := allocateSidebarBoxes(layout.side, 2, tc[0], tc[1])
		if fb.Empty() || cb.Empty() || sb.Empty() || hb.Empty() {
			t.Fatalf("accordion(%v) returned empty box", tc)
		}
	}

	a.panels.drawer.cwd, a.panels.drawer.loading = dir, false
	a.panels.drawer.files = []drawerFileEntry{{relPath: "pkg", name: "pkg", isDir: true}, {relPath: "main.go", name: "main.go"}}
	a.panels.drawer.branch = "feat/bento"
	a.panels.drawer.changes = []drawerChangeEntry{
		{code: "M", path: "main.go"},
		{code: "A", path: "added.go"},
		{code: "D", path: "old.go"},
		{code: "??", path: "untracked.txt"},
	}

	buf := uv.NewScreenBuffer(120, 28)
	var hits HitMap
	a.panels.drawer.drawDrawer(&buf, layout.drawer, layout.drawerGap, &hits)
	assertContainsAll(t, "drawer", dumpBuf(&buf), "FILES", "pkg", "main.go", "CHANGES", "feat/bento", "added.go", "old.go")

	hits.dispatchClick(layout.drawer.Min.X+3, 3)
	if !a.panels.drawer.expanded["pkg"] {
		t.Fatal("clicking directory row did not expand pkg")
	}
	hits.dispatchClick(layout.drawer.Max.X-3, 1)
	if !a.panels.filesFolded {
		t.Fatal("clicking FILES '<' did not fold FILES box")
	}
	origDW := a.panels.drawerWidth
	if mv, _, ok := hits.dispatchDragStart(layout.drawerGap.Min.X, 5); !ok || mv == nil {
		t.Fatal("drawer left gutter drag did not start")
	} else {
		mv(layout.drawerGap.Min.X-4, 5)
	}
	if a.panels.drawerWidth <= origDW {
		t.Fatalf("dragging drawer gutter left did not widen drawer: before=%d after=%d", origDW, a.panels.drawerWidth)
	}
}

func assertConfirmAndCloseTab(t *testing.T, a *App, hits *HitMap, x, y int) {
	t.Helper()
	hits.dispatchClick(x, y)
	if len(a.input.modals) != 1 || a.input.modals[0].modal.ID() != modalConfirmID {
		t.Fatalf("clicking active agent tab '×' must open confirm modal under smart policy, got %+v", a.input.modals)
	}
	a.input.modals[0].modal.HandleKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	if md, ok := a.session.Doc(""); !ok || len(md.Doc.Spaces[0].Tabs) != 1 {
		t.Fatal("confirming active tab '×' did not close tab")
	}
}
