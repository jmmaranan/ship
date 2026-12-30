package tui

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestPanelNavTabCycleFourPanelAndTwoPanelModes(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width = 120
	a.comp.height = 28

	// Both sidebars open: Tab cycles SPACES -> HERD -> FILES -> CHANGES -> SPACES.
	a.cfg.SidebarVisible = true
	a.panels.drawerOpen = true
	a.panels.focus = panelSpaces
	wantFwd := []panelID{panelHerd, panelFiles, panelChanges, panelSpaces}
	for _, want := range wantFwd {
		a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
		if a.panels.focus != want {
			t.Fatalf("Tab expected %v, got %v", want, a.panels.focus)
		}
	}
	// Shift+Tab cycles in reverse: SPACES -> CHANGES -> FILES -> HERD -> SPACES.
	wantRev := []panelID{panelChanges, panelFiles, panelHerd, panelSpaces}
	for _, want := range wantRev {
		a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab, Mod: uv.ModShift}))
		if a.panels.focus != want {
			t.Fatalf("Shift+Tab expected %v, got %v", want, a.panels.focus)
		}
	}

	// Only left sidebar open: SPACES <-> HERD.
	a.panels.drawerOpen = false
	a.panels.focus = panelSpaces
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panels.focus != panelHerd {
		t.Fatalf("2-panel left Tab expected panelHerd, got %v", a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panels.focus != panelSpaces {
		t.Fatalf("2-panel left Tab wrap expected panelSpaces, got %v", a.panels.focus)
	}

	// Only right drawer open: FILES <-> CHANGES.
	a.cfg.SidebarVisible = false
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panels.focus != panelChanges {
		t.Fatalf("2-panel right Tab expected panelChanges, got %v", a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab, Mod: uv.ModShift}))
	if a.panels.focus != panelFiles {
		t.Fatalf("2-panel right Shift+Tab expected panelFiles, got %v", a.panels.focus)
	}
}

func TestPanelNavFilesTreeHJKLAndArrowNavigation(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "pkg", "sub"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "pkg", "sub", "deep.go"), []byte("package sub\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "pkg", "leaf.go"), []byte("package pkg\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o600)

	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width = 120
	a.comp.height = 28
	initTestBG(t, &a.loop)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", dir, "tb1", "1", "t1")

	// focus_drawer opens drawer and focuses FILES.
	if _, err := a.dispatchAction("focus_drawer", nil); err != nil {
		t.Fatalf("focus_drawer: %v", err)
	}
	if !a.panels.drawerOpen || a.panels.focus != panelFiles {
		t.Fatalf("expected drawer open & panelFiles focused, open=%v focus=%v", a.panels.drawerOpen, a.panels.focus)
	}
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if len(a.panels.drawer.files) < 2 || a.panels.drawer.files[0].relPath != "pkg" {
		t.Fatalf("unexpected root files: %+v", a.panels.drawer.files)
	}

	assertCursorRel := func(want string) {
		t.Helper()
		if got := a.panels.drawer.files[a.panels.cursor[panelFiles]].relPath; got != want {
			t.Fatalf("cursor relPath = %q, want %q", got, want)
		}
	}

	// l expands collapsed folder "pkg" (async directory-only rescan).
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if !a.panels.drawer.expanded["pkg"] {
		t.Fatal("l must expand pkg")
	}
	assertCursorRel("pkg")

	// Right on already-expanded folder steps into first child ("pkg/sub").
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyRight}))
	assertCursorRel("pkg/sub")
	// j moves to "pkg/leaf.go"; Enter on file opens in-app file viewer.
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'j'}))
	assertCursorRel("pkg/leaf.go")
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if !a.panels.drawer.viewer.open || a.panels.drawer.viewer.relPath != "pkg/leaf.go" || a.panels.focus != panelFileViewer {
		t.Fatalf("Enter on file expected viewer open on pkg/leaf.go, got open=%v rel=%q focus=%v", a.panels.drawer.viewer.open, a.panels.drawer.viewer.relPath, a.panels.focus)
	}
	// h in viewer returns focus to FILES; second h on nested child jumps to parent dir ("pkg").
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if a.panels.focus != panelFiles {
		t.Fatalf("h in viewer expected panelFiles focus, got %v", a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	assertCursorRel("pkg")
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyLeft}))
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if a.panels.drawer.expanded["pkg"] {
		t.Fatal("Left on expanded pkg must collapse pkg")
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if !a.panels.filesFolded {
		t.Fatal("h on collapsed root entry must fold FILES")
	}
	// j unfolds folded FILES.
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'j'}))
	if a.panels.filesFolded {
		t.Fatal("j while FILES folded must unfold FILES")
	}
}

func TestPanelNavChangesScrollAndRevealNestedFileInFiles(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "a", "b"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "a", "b", "target.go"), []byte("package b\n"), 0o600)

	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width = 120
	a.comp.height = 20
	initTestBG(t, &a.loop)
	a.panels.drawerOpen = true
	a.panels.drawer.cwd = dir
	a.panels.drawer.loaded = true
	a.panels.drawer.changes = make([]drawerChangeEntry, 0, 12)
	for i := range 11 {
		a.panels.drawer.changes = append(a.panels.drawer.changes, drawerChangeEntry{code: "M", path: "file-" + strconv.Itoa(i) + ".go"})
	}
	a.panels.drawer.changes = append(a.panels.drawer.changes, drawerChangeEntry{code: "M", path: "a/b/target.go"})

	// Focus CHANGES and press G (Shift+g) to jump to last row (dirs sorted first, then root files: 3+11=14 rows, last=13).
	a.panels.focusPanel(panelChanges)
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'g', Mod: uv.ModShift, ShiftedCode: 'G', Text: "G"}))
	if a.panels.cursor[panelChanges] != 13 {
		t.Fatalf("G in CHANGES expected cursor 13, got %d", a.panels.cursor[panelChanges])
	}
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 20)
	var hits HitMap
	a.panels.drawer.drawDrawer(&buf, layout.drawer, layout.drawerGap, &hits)
	if a.panels.drawer.changesScroll.offset == 0 || !strings.Contains(dumpBuf(&buf), "file-9.go") {
		t.Fatalf("expected CHANGES scrolled to show file-9.go (scroll=%d):\n%s", a.panels.drawer.changesScroll.offset, dumpBuf(&buf))
	}

	// Select a/b/target.go (row 2: [0:a, 1:a/b, 2:a/b/target.go]) and press 'f' while FILES is folded
	// -> unfolds FILES, expands a & a/b, focuses FILES on target.go.
	a.panels.setCursor(panelChanges, 2)
	a.panels.filesFolded = true
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'f', Text: "f"}))
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if a.panels.filesFolded || a.panels.focus != panelFiles {
		t.Fatalf("reveal must unfold FILES and focus panelFiles: folded=%v focus=%v", a.panels.filesFolded, a.panels.focus)
	}
	if !a.panels.drawer.expanded["a"] || !a.panels.drawer.expanded["a/b"] {
		t.Fatalf("reveal must expand ancestors a and a/b: %+v", a.panels.drawer.expanded)
	}
	cur := a.panels.cursor[panelFiles]
	if cur >= len(a.panels.drawer.files) || a.panels.drawer.files[cur].relPath != "a/b/target.go" {
		t.Fatalf("reveal expected cursor on a/b/target.go, got cur=%d files=%+v", cur, a.panels.drawer.files)
	}
	// Enter on CHANGES file opens diff viewer (panelDiffViewer).
	a.panels.focusPanel(panelChanges)
	a.panels.setCursor(panelChanges, 2)
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if a.panels.focus != panelDiffViewer || !a.panels.drawer.diff.open {
		t.Fatalf("Enter on CHANGES file expected panelDiffViewer + diff.open, got focus=%v open=%v", a.panels.focus, a.panels.drawer.diff.open)
	}
}

func TestPanelNavSpacesHerdLivePreviewVsEnterAndPrefixKey(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width = 120
	a.comp.height = 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "one", "/tmp", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("", "sp2", "two", "/tmp", "tb2", "2", "t2")
	a.session.SelectSpace("", "sp1")

	// focus_sidebar enters SPACES; j moves to sp2, first l expands sp2, second l enters its tab (keeping panelSpaces focus).
	_, _ = a.dispatchAction("focus_sidebar", nil)
	if a.panels.focus != panelSpaces {
		t.Fatalf("focus_sidebar expected panelSpaces, got %v", a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'j'}))
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	sp2Key := spacesSpaceKey("", "sp2")
	if !a.panels.spaces.spaceExpanded[sp2Key] || a.panels.focus != panelSpaces {
		t.Fatalf("l in SPACES must expand sp2 while staying in panelSpaces: expanded=%v focus=%v", a.panels.spaces.spaceExpanded[sp2Key], a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	if a.panels.spaces.cursorKey != spacesTabKey("", "sp2", "tb2") || a.panels.focus != panelSpaces {
		t.Fatalf("second l in SPACES must step into sp2's first tab: cursor=%q focus=%v", a.panels.spaces.cursorKey, a.panels.focus)
	}
	// h jumps back to sp2, h collapses sp2, k moves to sp1, Enter switches back to sp1 AND exits to panelNone.
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if a.panels.spaces.spaceExpanded[sp2Key] {
		t.Fatal("h on expanded sp2 must collapse it")
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'k'}))
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if _, spID, _, _ := a.session.ActiveCursor(); spID != "sp1" || a.panels.focus != panelNone {
		t.Fatalf("Enter in SPACES must select sp1 and exit panel focus: sp=%q focus=%v", spID, a.panels.focus)
	}

	// HERD: row 0 is TERMINALS group header, row 1 is t1, row 2 is t2.
	// Right previews t2 keeping panelHerd; k + Enter focuses t1 and exits panelHerd.
	a.panels.focusPanel(panelHerd)
	a.panels.setCursor(panelHerd, 2) // t2
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyRight}))
	if a.activeTerminalAddr() != "t2" || a.panels.focus != panelHerd {
		t.Fatalf("Right in HERD must preview t2 while staying in panelHerd: addr=%q focus=%v", a.activeTerminalAddr(), a.panels.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'k'})) // up -> t1
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if a.activeTerminalAddr() != "t1" || a.panels.focus != panelNone {
		t.Fatalf("Enter in HERD must focus t1 and exit panel focus: addr=%q focus=%v", a.activeTerminalAddr(), a.panels.focus)
	}

	// PrefixKey (Ctrl+B) must still arm prefixArmed while any panel is focused!
	a.panels.focusPanel(panelSpaces)
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'b', Mod: uv.ModCtrl}))
	if !a.input.prefixArmed {
		t.Fatal("Ctrl+B must arm prefix mode even when a panel is focused")
	}
}

func TestPanelNavOffScreenFallbackSingleFocusRingAndMouseFocus(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width = 120
	a.comp.height = 28
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	a.cfg.SidebarVisible = true
	a.panels.drawerOpen = true
	a.panels.drawer.loaded = true
	a.panels.drawer.files = []drawerFileEntry{{relPath: "a.go", name: "a.go"}}
	a.panels.drawer.changes = []drawerChangeEntry{{code: "M", path: "a.go"}}

	// Single Focus ring: when panelFiles is focused, FILES border is Focus and active pane border is Accent.
	a.panels.focusPanel(panelFiles)
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	a.comp.drawPaneLayer(&buf, layout.panes, &a.input.hitmap)
	a.panels.drawer.drawDrawer(&buf, layout.drawer, layout.drawerGap, &a.input.hitmap)

	filesCorner := buf.CellAt(layout.drawer.Min.X, layout.drawer.Min.Y)
	paneCorner := buf.CellAt(layout.panes.Min.X, layout.panes.Min.Y)
	if filesCorner == nil || !sameColor(filesCorner.Style.Fg, a.pal.Focus) {
		t.Fatalf("focused FILES box must use Focus border, got %+v", filesCorner)
	}
	if paneCorner == nil || !sameColor(paneCorner.Style.Fg, a.pal.Accent) {
		t.Fatalf("active pane card while panel is focused must use Accent border, got %+v", paneCorner)
	}

	// Clicking inside pane clears panelFocus; clicking CHANGES header focuses panelChanges.
	a.input.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: layout.panes.Min.X + 2, Y: layout.panes.Min.Y + 2, Button: uv.MouseLeft}))
	if a.panels.focus != panelNone {
		t.Fatalf("clicking inside pane must clear panelFocus, got %v", a.panels.focus)
	}
	_, changesBox := allocateDrawerBoxes(layout.drawer, false, false)
	a.input.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: changesBox.Min.X + 3, Y: changesBox.Min.Y + 1, Button: uv.MouseLeft}))
	if a.panels.focus != panelChanges {
		t.Fatalf("clicking CHANGES header must focus panelChanges, got %v", a.panels.focus)
	}

	// Off-screen fallback: closing drawer while CHANGES is focused falls back to SPACES;
	// hiding left sidebar while HERD is focused falls back to FILES (if open) or panelNone.
	a.actionToggleDrawer()
	if a.panels.focus != panelSpaces {
		t.Fatalf("closing drawer with sidebar open must fall back to panelSpaces, got %v", a.panels.focus)
	}
	a.panels.drawerOpen = true
	a.panels.focusPanel(panelHerd)
	a.actionToggleSidebar()
	if a.panels.focus != panelFiles {
		t.Fatalf("hiding sidebar with drawer open must fall back to panelFiles, got %v", a.panels.focus)
	}
	a.actionToggleDrawer()
	if a.panels.focus != panelNone {
		t.Fatalf("closing last open panel column must fall back to panelNone, got %v", a.panels.focus)
	}
}

func TestPanelNavR2N1SubfolderGitPrefixAndDeletedReveal(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	alphaDir := filepath.Join(repo, "alpha")
	_ = os.MkdirAll(filepath.Join(alphaDir, "two"), 0o700)
	_ = os.MkdirAll(filepath.Join(repo, "beta"), 0o700)
	_ = os.WriteFile(filepath.Join(alphaDir, "two", "deep.txt"), []byte("deep\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "beta", "b.txt"), []byte("b\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "root.txt"), []byte("root\n"), 0o600)
	if err := exec.CommandContext(context.Background(), "git", "-C", repo, "init", "-b", "main").Run(); err != nil { //nolint:gosec // G204: test temp dir git init
		t.Fatalf("git init: %v", err)
	}

	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 28
	initTestBG(t, &a.loop)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: alphaDir}})
	a.session.CreateSpaceWithIDs("", "sp1", "sub", alphaDir, "tb1", "1", "t1")

	_, _ = a.dispatchAction("focus_drawer", nil)
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if a.panels.drawer.gitPrefix != "alpha/" {
		t.Fatalf("expected gitPrefix=alpha/, got %q", a.panels.drawer.gitPrefix)
	}

	// Reveal alpha/two/deep.txt -> strips "alpha/" and lands on "two/deep.txt" in FILES.
	a.panels.drawer.changes = []drawerChangeEntry{
		{code: "??", path: "alpha/two/deep.txt"},
		{code: "??", path: "beta/b.txt"},
		{code: "??", path: "root.txt"},
		{code: "D", path: "alpha/zeta.txt"},
	}
	// Sorted tree rows: [0:alpha, 1:alpha/two, 2:alpha/two/deep.txt, 3:alpha/zeta.txt, 4:beta, 5:beta/b.txt, 6:root.txt].
	a.panels.focusPanel(panelChanges)
	a.panels.setCursor(panelChanges, 2)
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'f', Text: "f"}))
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if a.panels.focus != panelFiles || a.panels.drawer.currentFileRelPath() != "two/deep.txt" {
		t.Fatalf("subfolder reveal expected panelFiles on two/deep.txt, got focus=%v rel=%q", a.panels.focus, a.panels.drawer.currentFileRelPath())
	}

	// Reveal beta/b.txt (row 5) & root.txt (row 6) (outside alpha/) -> toast and stay in panelChanges.
	for _, idx := range []int{5, 6} {
		a.panels.focusPanel(panelChanges)
		a.panels.setCursor(panelChanges, idx)
		a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'f', Text: "f"}))
		if a.panels.focus != panelChanges || !strings.Contains(a.toast.text, "outside current folder") {
			t.Fatalf("outside reveal idx=%d expected panelChanges + outside toast, got focus=%v toast=%q", idx, a.panels.focus, a.toast.text)
		}
	}

	// Reveal deleted alpha/zeta.txt (row 3) with no surviving parent -> toast "(deleted)" and stay in panelChanges.
	a.panels.focusPanel(panelChanges)
	a.panels.setCursor(panelChanges, 3)
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'f', Text: "f"}))
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if a.panels.focus != panelChanges || !strings.Contains(a.toast.text, "deleted") {
		t.Fatalf("deleted reveal expected panelChanges + deleted toast, got focus=%v toast=%q", a.panels.focus, a.toast.text)
	}
}

func TestPanelNavR2N2LowerSeamTitleClickClearsPanelFocus(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
	})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "sp1", Name: "work",
			Tabs: []ship.Tab{{
				ID: "tb1", Name: "1",
				Root: &ship.Node{
					ID: "col1", Type: ship.NodeColumn,
					Children: []*ship.Node{
						{ID: "p1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}, Size: ship.WeightSize(1)},
						{ID: "p2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}, Size: ship.WeightSize(1)},
					},
				},
			}},
		}},
	}
	raw, _ := json.Marshal(doc)
	_, _ = a.session.ApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 1})
	a.session.FocusNode("", "sp1", "tb1", "p1")
	a.panels.focusPanel(panelSpaces)

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.input.hitmap.Reset()
	a.comp.drawPaneLayer(&buf, layout.panes, &a.input.hitmap)

	_, divs := a.session.SolveActiveTabSeam(toShipRect(layout.panes))
	if len(divs) != 1 {
		t.Fatalf("expected 1 horizontal seam divider, got %d", len(divs))
	}
	lowerY := divs[0].Rect.Y + 1
	a.input.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: divs[0].Rect.X + 4, Y: lowerY, Button: uv.MouseLeft}))
	if a.panels.focus != panelNone {
		t.Fatalf("N2: clicking lower seam card title must clear panelFocus, got %v", a.panels.focus)
	}
	if _, _, _, nodeID := a.session.ActiveCursor(); nodeID != "p2" {
		t.Fatalf("N2: clicking lower seam card title must focus p2, got %q", nodeID)
	}
}

func TestPanelNavR2N3AsyncRefreshPathRetentionAndFolderCursorContrast(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "pkg"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "pkg", "a.go"), []byte("package pkg\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "zeta.txt"), []byte("z\n"), 0o600)

	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 28
	initTestBG(t, &a.loop)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", dir, "tb1", "1", "t1")

	_, _ = a.dispatchAction("focus_drawer", nil)
	a.loop.wg.Wait()
	a.loop.drainPosts()

	// Folder cursor row must render with a.pal.Text (not Accent) on CursorRowBg for WCAG contrast.
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	var hits HitMap
	a.panels.drawer.drawDrawer(&buf, layout.drawer, layout.drawerGap, &hits)
	filesBox, _ := allocateDrawerBoxes(layout.drawer, false, false)
	dirCell := buf.CellAt(filesBox.Min.X+5, filesBox.Min.Y+3)
	if dirCell == nil || !sameColor(dirCell.Style.Fg, a.pal.Text) {
		t.Fatalf("FILES cursor folder row must use a.pal.Text fg, got %+v", dirCell)
	}

	// N3(a): l (expand pkg) immediately followed by j (move to zeta.txt) before drainPosts keeps cursor on zeta.txt.
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'j'}))
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if got := a.panels.drawer.currentFileRelPath(); got != "zeta.txt" {
		t.Fatalf("N3(a): l then j before drainPosts must keep cursor on zeta.txt, got %q", got)
	}

	// N3(b): adding 000-new.txt above zeta.txt and pressing 'r' keeps cursor on zeta.txt.
	_ = os.WriteFile(filepath.Join(dir, "000-new.txt"), []byte("new\n"), 0o600)
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'r'}))
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if got := a.panels.drawer.currentFileRelPath(); got != "zeta.txt" {
		t.Fatalf("N3(b): r refresh after inserting 000-new.txt must keep cursor on zeta.txt, got %q", got)
	}
}

func TestPanelNavR2S1S2S3FocusReleaseAndHerdSortTracking(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
		{Address: "t4", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	a.panels.drawerOpen = true

	// S1: prefix+c (new_tab) while panelFiles is focused releases panelFocus.
	a.panels.focusPanel(panelFiles)
	_, _ = a.dispatchAction("new_tab", nil)
	if a.panels.focus != panelNone {
		t.Fatalf("S1: new_tab from panelFiles must release panelFocus, got %v", a.panels.focus)
	}

	// S2: HERD cursor on t2 tracks t2 when t4 becomes blocked and resorts to index 0 (and promotes to AGENTS).
	a.panels.focusPanel(panelHerd)
	a.panels.setCursor(panelHerd, 2) // row 0 = TERMINALS header, row 1 = t1, row 2 = t2
	if a.panels.herdCursorKey != "t2" {
		t.Fatalf("expected herdCursorKey=t2, got %q", a.panels.herdCursorKey)
	}
	a.session.ApplyInitial(1, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
		{Address: "t4", State: "live", Cwd: "/tmp", Status: &ship.Status{State: "blocked"}},
	})
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if a.activeTerminalAddr() != "t2" || a.panels.focus != panelNone {
		t.Fatalf("S2: HERD Enter after t4 resorted to index 0 must still open t2, got addr=%q focus=%v", a.activeTerminalAddr(), a.panels.focus)
	}

	// Clicking a HERD row while panelSpaces is focused switches keyboard focus to panelHerd.
	a.panels.focusPanel(panelSpaces)
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	_, herdBox := allocateSidebarBoxes(layout.side, 1, false, false)
	a.input.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: herdBox.Min.X + 3, Y: herdBox.Min.Y + 3, Button: uv.MouseLeft}))
	if a.panels.focus != panelHerd {
		t.Fatalf("clicking HERD row must focus panelHerd, got %v", a.panels.focus)
	}
}

func TestPanelNavClickAnywhereOnAllFourPanels(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 28
	a.panels.drawerOpen = true
	a.panels.drawer.loaded = true
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "one", "/tmp", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("", "sp2", "two", "/tmp", "tb2", "2", "t2")
	a.panels.drawer.files = []drawerFileEntry{
		{relPath: "pkg", name: "pkg", isDir: true},
		{relPath: "README.md", name: "README.md", isDir: false},
	}
	a.panels.drawer.changes = []drawerChangeEntry{
		{code: "M", path: "README.md"},
		{code: "??", path: "new.go"},
	}

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	a.panels.drawer.drawDrawer(&buf, layout.drawer, layout.drawerGap, &a.input.hitmap)

	spBox, herdBox := allocateSidebarBoxes(layout.side, 2, false, false)
	filesBox, changesBox := allocateDrawerBoxes(layout.drawer, false, false)

	click := func(x, y int) {
		a.input.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: x, Y: y, Button: uv.MouseLeft}))
		a.input.handleMouseRelease(uv.MouseReleaseEvent(uv.Mouse{X: x, Y: y, Button: uv.MouseLeft}))
	}
	assertFocus := func(label string, want panelID) {
		t.Helper()
		if a.panels.focus != want {
			t.Fatalf("%s: panelFocus = %v, want %v", label, a.panels.focus, want)
		}
	}

	// Empty interior + inner border clicks without drag on all 4 boxes.
	click(spBox.Min.X+2, spBox.Max.Y-2)
	assertFocus("SPACES interior", panelSpaces)
	click(herdBox.Max.X-1, herdBox.Min.Y+3)
	assertFocus("HERD right border no-drag", panelHerd)
	click(filesBox.Min.X, filesBox.Max.Y-2)
	assertFocus("FILES left border no-drag", panelFiles)
	click(changesBox.Min.X+2, changesBox.Max.Y-2)
	assertFocus("CHANGES interior", panelChanges)

	// Row clicks on SPACES, HERD, FILES (non-dir file row!), and CHANGES focus & update cursor.
	click(spBox.Min.X+3, spBox.Min.Y+4) // sp2
	assertFocus("SPACES row", panelSpaces)
	if a.panels.cursor[panelSpaces] != 1 {
		t.Fatalf("SPACES row click cursor = %d, want 1", a.panels.cursor[panelSpaces])
	}
	click(filesBox.Min.X+3, filesBox.Min.Y+4) // README.md (non-dir)
	assertFocus("FILES file row", panelFiles)
	if a.panels.cursor[panelFiles] != 1 {
		t.Fatalf("FILES file row click cursor = %d, want 1", a.panels.cursor[panelFiles])
	}
	click(changesBox.Min.X+3, changesBox.Min.Y+4) // new.go
	assertFocus("CHANGES row", panelChanges)
	if a.panels.cursor[panelChanges] != 1 {
		t.Fatalf("CHANGES row click cursor = %d, want 1", a.panels.cursor[panelChanges])
	}
}

func TestPanelNavPrefixWAFDFocusFirstToggles(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 28
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")

	assertState := func(label string, sideOpen, drawerOpen bool, wantFocus panelID) {
		t.Helper()
		if a.cfg.SidebarVisible != sideOpen || a.panels.drawerOpen != drawerOpen || a.panels.focus != wantFocus {
			t.Fatalf("%s: got (side=%v drawer=%v focus=%v), want (%v %v %v)",
				label, a.cfg.SidebarVisible, a.panels.drawerOpen, a.panels.focus, sideOpen, drawerOpen, wantFocus)
		}
	}

	// 1. Closed + folded -> prefix+w opens sidebar, unfolds SPACES, focuses SPACES.
	a.cfg.SidebarVisible = false
	a.panels.spacesFolded = true
	a.panels.drawerOpen = true // opposite drawer open to verify second press does NOT jump to FILES
	_, _ = a.dispatchAction("toggle_spaces", nil)
	assertState("toggle_spaces open", true, true, panelSpaces)
	if a.panels.spacesFolded {
		t.Fatal("toggle_spaces must unfold SPACES")
	}

	// 2. Sibling switch: while SPACES focused, prefix+a unfolds HERD and focuses HERD (keeps sidebar open).
	a.panels.herdFolded = true
	_, _ = a.dispatchAction("toggle_herd", nil)
	assertState("toggle_herd from SPACES", true, true, panelHerd)
	if a.panels.herdFolded {
		t.Fatal("toggle_herd must unfold HERD")
	}

	// 3. Pressing toggle_herd again while HERD already focused hides left sidebar & returns to panelNone (NOT panelFiles!).
	_, _ = a.dispatchAction("toggle_herd", nil)
	assertState("toggle_herd close", false, true, panelNone)

	// 4. Right drawer: closed + folded -> toggle_files opens drawer, unfolds FILES, focuses FILES.
	a.cfg.SidebarVisible = true // opposite sidebar open to verify second press does NOT jump to SPACES
	a.panels.drawerOpen = false
	a.panels.filesFolded = true
	_, _ = a.dispatchAction("toggle_files", nil)
	assertState("toggle_files open", true, true, panelFiles)
	if a.panels.filesFolded {
		t.Fatal("toggle_files must unfold FILES")
	}

	// 5. Sibling switch: toggle_changes from FILES unfolds CHANGES and focuses CHANGES.
	a.panels.changesFolded = true
	_, _ = a.dispatchAction("toggle_changes", nil)
	assertState("toggle_changes from FILES", true, true, panelChanges)
	if a.panels.changesFolded {
		t.Fatal("toggle_changes must unfold CHANGES")
	}

	// 6. Pressing toggle_changes again while CHANGES focused hides drawer & returns directly to panelNone!
	_, _ = a.dispatchAction("toggle_changes", nil)
	assertState("toggle_changes close", true, false, panelNone)

	// 7. Narrow 42-col desktop viewport never traps keyboard focus.
	a.cfg.LayoutMode = "desktop"
	a.comp.width = 42
	_, _ = a.dispatchAction("toggle_spaces", nil)
	if a.panels.focus != panelNone {
		t.Fatalf("narrow toggle_spaces must leave panelNone, got %v", a.panels.focus)
	}
	_, _ = a.dispatchAction("toggle_files", nil)
	if a.panels.focus != panelNone {
		t.Fatalf("narrow toggle_files must leave panelNone, got %v", a.panels.focus)
	}
}

func TestPanelNavBoxClickSyncsCursorToActiveSpaceAndPane(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"agy"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")
	a.session.CreateSpaceWithIDs("", "sp2", "other", "/tmp", "tb2", "1", "t3")

	// Leave stale cursors pointing at sp2 (idx 1) and t3, then activate sp1 + t2 from panes.
	a.panels.cursor[panelSpaces] = 1
	a.panels.herdCursorKey = "t3"
	a.session.SelectSpace("", "sp1")
	a.session.FocusTerminal("t2")
	a.panels.focus = panelNone

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	spBox, herdBox := allocateSidebarBoxes(layout.side, 2, false, false)

	// Clicking empty area of HERD syncs cursor to active pane t2 (not stale t3).
	a.input.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: herdBox.Min.X + 2, Y: herdBox.Max.Y - 2, Button: uv.MouseLeft}))
	if a.panels.focus != panelHerd || a.panels.herdCursorKey != "t2" {
		t.Fatalf("HERD box click expected panelHerd on active t2, got focus=%v key=%q", a.panels.focus, a.panels.herdCursorKey)
	}

	// Clicking empty area of SPACES syncs cursor to active space sp1 (idx 0, not stale idx 1).
	a.input.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: spBox.Min.X + 2, Y: spBox.Max.Y - 2, Button: uv.MouseLeft}))
	if a.panels.focus != panelSpaces || a.panels.cursor[panelSpaces] != 0 {
		t.Fatalf("SPACES box click expected panelSpaces on active sp1 (idx 0), got focus=%v cur=%d", a.panels.focus, a.panels.cursor[panelSpaces])
	}

	// Tab from SPACES to HERD also syncs cursor to active pane t2 after pane focus changes to t1.
	a.session.FocusTerminal("t1")
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panels.focus != panelHerd || a.panels.herdCursorKey != "t1" {
		t.Fatalf("Tab into HERD expected cursor on active t1, got focus=%v key=%q", a.panels.focus, a.panels.herdCursorKey)
	}
}
