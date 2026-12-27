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
	a.width = 120
	a.height = 28

	// Both sidebars open: Tab cycles SPACES -> HERD -> FILES -> CHANGES -> SPACES.
	a.cfg.SidebarVisible = true
	a.drawerOpen = true
	a.panelFocus = panelSpaces
	wantFwd := []panelID{panelHerd, panelFiles, panelChanges, panelSpaces}
	for _, want := range wantFwd {
		a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
		if a.panelFocus != want {
			t.Fatalf("Tab expected %v, got %v", want, a.panelFocus)
		}
	}
	// Shift+Tab cycles in reverse: SPACES -> CHANGES -> FILES -> HERD -> SPACES.
	wantRev := []panelID{panelChanges, panelFiles, panelHerd, panelSpaces}
	for _, want := range wantRev {
		a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab, Mod: uv.ModShift}))
		if a.panelFocus != want {
			t.Fatalf("Shift+Tab expected %v, got %v", want, a.panelFocus)
		}
	}

	// Only left sidebar open: SPACES <-> HERD.
	a.drawerOpen = false
	a.panelFocus = panelSpaces
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panelFocus != panelHerd {
		t.Fatalf("2-panel left Tab expected panelHerd, got %v", a.panelFocus)
	}
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panelFocus != panelSpaces {
		t.Fatalf("2-panel left Tab wrap expected panelSpaces, got %v", a.panelFocus)
	}

	// Only right drawer open: FILES <-> CHANGES.
	a.cfg.SidebarVisible = false
	a.drawerOpen = true
	a.panelFocus = panelFiles
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panelFocus != panelChanges {
		t.Fatalf("2-panel right Tab expected panelChanges, got %v", a.panelFocus)
	}
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab, Mod: uv.ModShift}))
	if a.panelFocus != panelFiles {
		t.Fatalf("2-panel right Shift+Tab expected panelFiles, got %v", a.panelFocus)
	}
}

func TestPanelNavFilesTreeHJKLAndArrowNavigation(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "pkg", "sub"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "pkg", "sub", "deep.go"), []byte("package sub\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "pkg", "leaf.go"), []byte("package pkg\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o600)

	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width = 120
	a.height = 28
	a.bgCtx, a.bgCancel = context.WithCancel(context.Background())
	defer a.bgCancel()
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", dir, "tb1", "1", "t1")

	// focus_drawer opens drawer and focuses FILES.
	if _, err := a.dispatchAction("focus_drawer", nil); err != nil {
		t.Fatalf("focus_drawer: %v", err)
	}
	if !a.drawerOpen || a.panelFocus != panelFiles {
		t.Fatalf("expected drawer open & panelFiles focused, open=%v focus=%v", a.drawerOpen, a.panelFocus)
	}
	a.wg.Wait()
	a.drainPosts()
	if len(a.drawer.files) < 2 || a.drawer.files[0].relPath != "pkg" {
		t.Fatalf("unexpected root files: %+v", a.drawer.files)
	}

	assertCursorRel := func(want string) {
		t.Helper()
		if got := a.drawer.files[a.panelCursor[panelFiles]].relPath; got != want {
			t.Fatalf("cursor relPath = %q, want %q", got, want)
		}
	}

	// l expands collapsed folder "pkg" (async directory-only rescan).
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	a.wg.Wait()
	a.drainPosts()
	if !a.drawer.expanded["pkg"] {
		t.Fatal("l must expand pkg")
	}
	assertCursorRel("pkg")

	// Right on already-expanded folder steps into first child ("pkg/sub").
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyRight}))
	assertCursorRel("pkg/sub")
	// j moves to "pkg/leaf.go"; Enter on file shows non-error toast with relPath.
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'j'}))
	assertCursorRel("pkg/leaf.go")
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if a.toast.text != "pkg/leaf.go" || a.toast.isError {
		t.Fatalf("Enter on file expected non-error toast pkg/leaf.go, got %+v", a.toast)
	}

	// h on nested child jumps to parent dir ("pkg"), then Left collapses "pkg", then h at root folds FILES.
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	assertCursorRel("pkg")
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyLeft}))
	a.wg.Wait()
	a.drainPosts()
	if a.drawer.expanded["pkg"] {
		t.Fatal("Left on expanded pkg must collapse pkg")
	}
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if !a.filesFolded {
		t.Fatal("h on collapsed root entry must fold FILES")
	}
	// j unfolds folded FILES.
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'j'}))
	if a.filesFolded {
		t.Fatal("j while FILES folded must unfold FILES")
	}
}

func TestPanelNavChangesScrollAndRevealNestedFileInFiles(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "a", "b"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "a", "b", "target.go"), []byte("package b\n"), 0o600)

	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width = 120
	a.height = 20
	a.bgCtx, a.bgCancel = context.WithCancel(context.Background())
	defer a.bgCancel()
	a.drawerOpen = true
	a.drawer.cwd = dir
	a.drawer.loaded = true
	a.drawer.changes = make([]drawerChangeEntry, 0, 12)
	for i := range 11 {
		a.drawer.changes = append(a.drawer.changes, drawerChangeEntry{code: "M", path: "file-" + strconv.Itoa(i) + ".go"})
	}
	a.drawer.changes = append(a.drawer.changes, drawerChangeEntry{code: "M", path: "a/b/target.go"})

	// Focus CHANGES and press G (Shift+g) to jump to last item ("a/b/target.go") and sync scroll.
	a.focusPanel(panelChanges)
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'g', Mod: uv.ModShift, ShiftedCode: 'G', Text: "G"}))
	if a.panelCursor[panelChanges] != 11 {
		t.Fatalf("G in CHANGES expected cursor 11, got %d", a.panelCursor[panelChanges])
	}
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 20)
	var hits HitMap
	a.drawDrawer(&buf, layout.drawer, layout.drawerGap, &hits)
	if a.drawer.changesScroll == 0 || !strings.Contains(dumpBuf(&buf), "target.go") {
		t.Fatalf("expected CHANGES scrolled to show target.go (scroll=%d):\n%s", a.drawer.changesScroll, dumpBuf(&buf))
	}

	// Press Enter in CHANGES while FILES is folded -> unfolds FILES, expands a & a/b, focuses FILES on target.go.
	a.filesFolded = true
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	a.wg.Wait()
	a.drainPosts()
	if a.filesFolded || a.panelFocus != panelFiles {
		t.Fatalf("reveal must unfold FILES and focus panelFiles: folded=%v focus=%v", a.filesFolded, a.panelFocus)
	}
	if !a.drawer.expanded["a"] || !a.drawer.expanded["a/b"] {
		t.Fatalf("reveal must expand ancestors a and a/b: %+v", a.drawer.expanded)
	}
	cur := a.panelCursor[panelFiles]
	if cur >= len(a.drawer.files) || a.drawer.files[cur].relPath != "a/b/target.go" {
		t.Fatalf("reveal expected cursor on a/b/target.go, got cur=%d files=%+v", cur, a.drawer.files)
	}
}

func TestPanelNavSpacesHerdLivePreviewVsEnterAndPrefixKey(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width = 120
	a.height = 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "one", "/tmp", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("", "sp2", "two", "/tmp", "tb2", "2", "t2")
	a.session.SelectSpace("", "sp1")

	// focus_sidebar enters SPACES; j + l previews sp2 while keeping panelSpaces focus.
	_, _ = a.dispatchAction("focus_sidebar", nil)
	if a.panelFocus != panelSpaces {
		t.Fatalf("focus_sidebar expected panelSpaces, got %v", a.panelFocus)
	}
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'j'}))
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	if _, spID, _, _ := a.session.ActiveCursor(); spID != "sp2" || a.panelFocus != panelSpaces {
		t.Fatalf("l in SPACES must preview sp2 while staying in panelSpaces: sp=%q focus=%v", spID, a.panelFocus)
	}
	// k + Enter switches back to sp1 AND exits to panelNone.
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'k'}))
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if _, spID, _, _ := a.session.ActiveCursor(); spID != "sp1" || a.panelFocus != panelNone {
		t.Fatalf("Enter in SPACES must select sp1 and exit panel focus: sp=%q focus=%v", spID, a.panelFocus)
	}

	// HERD: row 0 is TERMINALS group header, row 1 is t1, row 2 is t2.
	// Right previews t2 keeping panelHerd; k + Enter focuses t1 and exits panelHerd.
	a.focusPanel(panelHerd)
	a.setPanelCursor(panelHerd, 2) // t2
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyRight}))
	if a.activeTerminalAddr() != "t2" || a.panelFocus != panelHerd {
		t.Fatalf("Right in HERD must preview t2 while staying in panelHerd: addr=%q focus=%v", a.activeTerminalAddr(), a.panelFocus)
	}
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'k'})) // up -> t1
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if a.activeTerminalAddr() != "t1" || a.panelFocus != panelNone {
		t.Fatalf("Enter in HERD must focus t1 and exit panel focus: addr=%q focus=%v", a.activeTerminalAddr(), a.panelFocus)
	}

	// PrefixKey (Ctrl+B) must still arm prefixArmed while any panel is focused!
	a.focusPanel(panelSpaces)
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'b', Mod: uv.ModCtrl}))
	if !a.prefixArmed {
		t.Fatal("Ctrl+B must arm prefix mode even when a panel is focused")
	}
}

func TestPanelNavOffScreenFallbackSingleFocusRingAndMouseFocus(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width = 120
	a.height = 28
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	a.cfg.SidebarVisible = true
	a.drawerOpen = true
	a.drawer.loaded = true
	a.drawer.files = []drawerFileEntry{{relPath: "a.go", name: "a.go"}}
	a.drawer.changes = []drawerChangeEntry{{code: "M", path: "a.go"}}

	// Single Focus ring: when panelFiles is focused, FILES border is Focus and active pane border is Accent.
	a.focusPanel(panelFiles)
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.hitmap.Reset()
	a.drawSidebar(&buf, layout.side, layout.sideGap, &a.hitmap)
	a.drawPaneLayer(&buf, layout.panes, &a.hitmap)
	a.drawDrawer(&buf, layout.drawer, layout.drawerGap, &a.hitmap)

	filesCorner := buf.CellAt(layout.drawer.Min.X, layout.drawer.Min.Y)
	paneCorner := buf.CellAt(layout.panes.Min.X, layout.panes.Min.Y)
	if filesCorner == nil || !sameColor(filesCorner.Style.Fg, a.pal.Focus) {
		t.Fatalf("focused FILES box must use Focus border, got %+v", filesCorner)
	}
	if paneCorner == nil || !sameColor(paneCorner.Style.Fg, a.pal.Accent) {
		t.Fatalf("active pane card while panel is focused must use Accent border, got %+v", paneCorner)
	}

	// Clicking inside pane clears panelFocus; clicking CHANGES header focuses panelChanges.
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: layout.panes.Min.X + 2, Y: layout.panes.Min.Y + 2, Button: uv.MouseLeft}))
	if a.panelFocus != panelNone {
		t.Fatalf("clicking inside pane must clear panelFocus, got %v", a.panelFocus)
	}
	_, changesBox := allocateDrawerBoxes(layout.drawer, false, false)
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: changesBox.Min.X + 3, Y: changesBox.Min.Y + 1, Button: uv.MouseLeft}))
	if a.panelFocus != panelChanges {
		t.Fatalf("clicking CHANGES header must focus panelChanges, got %v", a.panelFocus)
	}

	// Off-screen fallback: closing drawer while CHANGES is focused falls back to SPACES;
	// hiding left sidebar while HERD is focused falls back to FILES (if open) or panelNone.
	a.actionToggleDrawer()
	if a.panelFocus != panelSpaces {
		t.Fatalf("closing drawer with sidebar open must fall back to panelSpaces, got %v", a.panelFocus)
	}
	a.drawerOpen = true
	a.focusPanel(panelHerd)
	a.actionToggleSidebar()
	if a.panelFocus != panelFiles {
		t.Fatalf("hiding sidebar with drawer open must fall back to panelFiles, got %v", a.panelFocus)
	}
	a.actionToggleDrawer()
	if a.panelFocus != panelNone {
		t.Fatalf("closing last open panel column must fall back to panelNone, got %v", a.panelFocus)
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
	a.width, a.height = 120, 28
	a.bgCtx, a.bgCancel = context.WithCancel(context.Background())
	defer a.bgCancel()
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: alphaDir}})
	a.session.CreateSpaceWithIDs("", "sp1", "sub", alphaDir, "tb1", "1", "t1")

	_, _ = a.dispatchAction("focus_drawer", nil)
	a.wg.Wait()
	a.drainPosts()
	if a.drawer.gitPrefix != "alpha/" {
		t.Fatalf("expected gitPrefix=alpha/, got %q", a.drawer.gitPrefix)
	}

	// Reveal alpha/two/deep.txt -> strips "alpha/" and lands on "two/deep.txt" in FILES.
	a.drawer.changes = []drawerChangeEntry{
		{code: "??", path: "alpha/two/deep.txt"},
		{code: "??", path: "beta/b.txt"},
		{code: "??", path: "root.txt"},
		{code: "D", path: "alpha/zeta.txt"},
	}
	a.focusPanel(panelChanges)
	a.setPanelCursor(panelChanges, 0)
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	a.wg.Wait()
	a.drainPosts()
	if a.panelFocus != panelFiles || a.currentFileRelPath() != "two/deep.txt" {
		t.Fatalf("subfolder reveal expected panelFiles on two/deep.txt, got focus=%v rel=%q", a.panelFocus, a.currentFileRelPath())
	}

	// Reveal beta/b.txt & root.txt (outside alpha/) -> toast and stay in panelChanges.
	for _, idx := range []int{1, 2} {
		a.focusPanel(panelChanges)
		a.setPanelCursor(panelChanges, idx)
		a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
		if a.panelFocus != panelChanges || !strings.Contains(a.toast.text, "outside current folder") {
			t.Fatalf("outside reveal idx=%d expected panelChanges + outside toast, got focus=%v toast=%q", idx, a.panelFocus, a.toast.text)
		}
	}

	// Reveal deleted alpha/zeta.txt with no surviving parent -> toast "(deleted)" and stay in panelChanges.
	a.focusPanel(panelChanges)
	a.setPanelCursor(panelChanges, 3)
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	a.wg.Wait()
	a.drainPosts()
	if a.panelFocus != panelChanges || !strings.Contains(a.toast.text, "deleted") {
		t.Fatalf("deleted reveal expected panelChanges + deleted toast, got focus=%v toast=%q", a.panelFocus, a.toast.text)
	}
}

func TestPanelNavR2N2LowerSeamTitleClickClearsPanelFocus(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width, a.height = 120, 28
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
	a.focusPanel(panelSpaces)

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.hitmap.Reset()
	a.drawPaneLayer(&buf, layout.panes, &a.hitmap)

	_, divs := a.session.SolveActiveTabSeam(toShipRect(layout.panes))
	if len(divs) != 1 {
		t.Fatalf("expected 1 horizontal seam divider, got %d", len(divs))
	}
	lowerY := divs[0].Rect.Y + 1
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: divs[0].Rect.X + 4, Y: lowerY, Button: uv.MouseLeft}))
	if a.panelFocus != panelNone {
		t.Fatalf("N2: clicking lower seam card title must clear panelFocus, got %v", a.panelFocus)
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
	a.width, a.height = 120, 28
	a.bgCtx, a.bgCancel = context.WithCancel(context.Background())
	defer a.bgCancel()
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", dir, "tb1", "1", "t1")

	_, _ = a.dispatchAction("focus_drawer", nil)
	a.wg.Wait()
	a.drainPosts()

	// Folder cursor row must render with a.pal.Text (not Accent) on CursorRowBg for WCAG contrast.
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	var hits HitMap
	a.drawDrawer(&buf, layout.drawer, layout.drawerGap, &hits)
	filesBox, _ := allocateDrawerBoxes(layout.drawer, false, false)
	dirCell := buf.CellAt(filesBox.Min.X+5, filesBox.Min.Y+4)
	if dirCell == nil || !sameColor(dirCell.Style.Fg, a.pal.Text) {
		t.Fatalf("FILES cursor folder row must use a.pal.Text fg, got %+v", dirCell)
	}

	// N3(a): l (expand pkg) immediately followed by j (move to zeta.txt) before drainPosts keeps cursor on zeta.txt.
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'j'}))
	a.wg.Wait()
	a.drainPosts()
	if got := a.currentFileRelPath(); got != "zeta.txt" {
		t.Fatalf("N3(a): l then j before drainPosts must keep cursor on zeta.txt, got %q", got)
	}

	// N3(b): adding 000-new.txt above zeta.txt and pressing 'r' keeps cursor on zeta.txt.
	_ = os.WriteFile(filepath.Join(dir, "000-new.txt"), []byte("new\n"), 0o600)
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'r'}))
	a.wg.Wait()
	a.drainPosts()
	if got := a.currentFileRelPath(); got != "zeta.txt" {
		t.Fatalf("N3(b): r refresh after inserting 000-new.txt must keep cursor on zeta.txt, got %q", got)
	}
}

func TestPanelNavR2S1S2S3FocusReleaseAndHerdSortTracking(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width, a.height = 120, 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
		{Address: "t4", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	a.drawerOpen = true

	// S1: prefix+c (new_tab) while panelFiles is focused releases panelFocus.
	a.focusPanel(panelFiles)
	_, _ = a.dispatchAction("new_tab", nil)
	if a.panelFocus != panelNone {
		t.Fatalf("S1: new_tab from panelFiles must release panelFocus, got %v", a.panelFocus)
	}

	// S2: HERD cursor on t2 tracks t2 when t4 becomes blocked and resorts to index 0 (and promotes to AGENTS).
	a.focusPanel(panelHerd)
	a.setPanelCursor(panelHerd, 2) // row 0 = TERMINALS header, row 1 = t1, row 2 = t2
	if a.herdCursorKey != "t2" {
		t.Fatalf("expected herdCursorKey=t2, got %q", a.herdCursorKey)
	}
	a.session.ApplyInitial(1, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
		{Address: "t4", State: "live", Cwd: "/tmp", Status: &ship.Status{State: "blocked"}},
	})
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if a.activeTerminalAddr() != "t2" || a.panelFocus != panelNone {
		t.Fatalf("S2: HERD Enter after t4 resorted to index 0 must still open t2, got addr=%q focus=%v", a.activeTerminalAddr(), a.panelFocus)
	}

	// Clicking a HERD row while panelSpaces is focused switches keyboard focus to panelHerd.
	a.focusPanel(panelSpaces)
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.hitmap.Reset()
	a.drawSidebar(&buf, layout.side, layout.sideGap, &a.hitmap)
	_, herdBox := allocateSidebarBoxes(layout.side, 1, false, false)
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: herdBox.Min.X + 3, Y: herdBox.Min.Y + 4, Button: uv.MouseLeft}))
	if a.panelFocus != panelHerd {
		t.Fatalf("clicking HERD row must focus panelHerd, got %v", a.panelFocus)
	}
}

func TestPanelNavClickAnywhereOnAllFourPanels(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width, a.height = 120, 28
	a.drawerOpen = true
	a.drawer.loaded = true
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "one", "/tmp", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("", "sp2", "two", "/tmp", "tb2", "2", "t2")
	a.drawer.files = []drawerFileEntry{
		{relPath: "pkg", name: "pkg", isDir: true},
		{relPath: "README.md", name: "README.md", isDir: false},
	}
	a.drawer.changes = []drawerChangeEntry{
		{code: "M", path: "README.md"},
		{code: "??", path: "new.go"},
	}

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.hitmap.Reset()
	a.drawSidebar(&buf, layout.side, layout.sideGap, &a.hitmap)
	a.drawDrawer(&buf, layout.drawer, layout.drawerGap, &a.hitmap)

	spBox, herdBox := allocateSidebarBoxes(layout.side, 2, false, false)
	filesBox, changesBox := allocateDrawerBoxes(layout.drawer, false, false)

	click := func(x, y int) {
		a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: x, Y: y, Button: uv.MouseLeft}))
		a.handleMouseRelease(uv.MouseReleaseEvent(uv.Mouse{X: x, Y: y, Button: uv.MouseLeft}))
	}
	assertFocus := func(label string, want panelID) {
		t.Helper()
		if a.panelFocus != want {
			t.Fatalf("%s: panelFocus = %v, want %v", label, a.panelFocus, want)
		}
	}

	// Empty interior + inner border clicks without drag on all 4 boxes.
	click(spBox.Min.X+2, spBox.Max.Y-2)
	assertFocus("SPACES interior", panelSpaces)
	click(herdBox.Max.X-1, herdBox.Min.Y+4)
	assertFocus("HERD right border no-drag", panelHerd)
	click(filesBox.Min.X, filesBox.Max.Y-2)
	assertFocus("FILES left border no-drag", panelFiles)
	click(changesBox.Min.X+2, changesBox.Max.Y-2)
	assertFocus("CHANGES interior", panelChanges)

	// Row clicks on SPACES, HERD, FILES (non-dir file row!), and CHANGES focus & update cursor.
	click(spBox.Min.X+3, spBox.Min.Y+5) // sp2
	assertFocus("SPACES row", panelSpaces)
	if a.panelCursor[panelSpaces] != 1 {
		t.Fatalf("SPACES row click cursor = %d, want 1", a.panelCursor[panelSpaces])
	}
	click(filesBox.Min.X+3, filesBox.Min.Y+5) // README.md (non-dir)
	assertFocus("FILES file row", panelFiles)
	if a.panelCursor[panelFiles] != 1 {
		t.Fatalf("FILES file row click cursor = %d, want 1", a.panelCursor[panelFiles])
	}
	click(changesBox.Min.X+3, changesBox.Min.Y+5) // new.go
	assertFocus("CHANGES row", panelChanges)
	if a.panelCursor[panelChanges] != 1 {
		t.Fatalf("CHANGES row click cursor = %d, want 1", a.panelCursor[panelChanges])
	}
}

func TestPanelNavPrefixWAFDFocusFirstToggles(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width, a.height = 120, 28
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")

	assertState := func(label string, sideOpen, drawerOpen bool, wantFocus panelID) {
		t.Helper()
		if a.cfg.SidebarVisible != sideOpen || a.drawerOpen != drawerOpen || a.panelFocus != wantFocus {
			t.Fatalf("%s: got (side=%v drawer=%v focus=%v), want (%v %v %v)",
				label, a.cfg.SidebarVisible, a.drawerOpen, a.panelFocus, sideOpen, drawerOpen, wantFocus)
		}
	}

	// 1. Closed + folded -> prefix+w opens sidebar, unfolds SPACES, focuses SPACES.
	a.cfg.SidebarVisible = false
	a.spacesFolded = true
	a.drawerOpen = true // opposite drawer open to verify second press does NOT jump to FILES
	_, _ = a.dispatchAction("toggle_spaces", nil)
	assertState("toggle_spaces open", true, true, panelSpaces)
	if a.spacesFolded {
		t.Fatal("toggle_spaces must unfold SPACES")
	}

	// 2. Sibling switch: while SPACES focused, prefix+a unfolds HERD and focuses HERD (keeps sidebar open).
	a.herdFolded = true
	_, _ = a.dispatchAction("toggle_herd", nil)
	assertState("toggle_herd from SPACES", true, true, panelHerd)
	if a.herdFolded {
		t.Fatal("toggle_herd must unfold HERD")
	}

	// 3. Pressing toggle_herd again while HERD already focused hides left sidebar & returns to panelNone (NOT panelFiles!).
	_, _ = a.dispatchAction("toggle_herd", nil)
	assertState("toggle_herd close", false, true, panelNone)

	// 4. Right drawer: closed + folded -> toggle_files opens drawer, unfolds FILES, focuses FILES.
	a.cfg.SidebarVisible = true // opposite sidebar open to verify second press does NOT jump to SPACES
	a.drawerOpen = false
	a.filesFolded = true
	_, _ = a.dispatchAction("toggle_files", nil)
	assertState("toggle_files open", true, true, panelFiles)
	if a.filesFolded {
		t.Fatal("toggle_files must unfold FILES")
	}

	// 5. Sibling switch: toggle_changes from FILES unfolds CHANGES and focuses CHANGES.
	a.changesFolded = true
	_, _ = a.dispatchAction("toggle_changes", nil)
	assertState("toggle_changes from FILES", true, true, panelChanges)
	if a.changesFolded {
		t.Fatal("toggle_changes must unfold CHANGES")
	}

	// 6. Pressing toggle_changes again while CHANGES focused hides drawer & returns directly to panelNone!
	_, _ = a.dispatchAction("toggle_changes", nil)
	assertState("toggle_changes close", true, false, panelNone)

	// 7. Narrow 42-col viewport never traps keyboard focus.
	a.width = 42
	_, _ = a.dispatchAction("toggle_spaces", nil)
	if a.panelFocus != panelNone {
		t.Fatalf("narrow toggle_spaces must leave panelNone, got %v", a.panelFocus)
	}
	_, _ = a.dispatchAction("toggle_files", nil)
	if a.panelFocus != panelNone {
		t.Fatalf("narrow toggle_files must leave panelNone, got %v", a.panelFocus)
	}
}

func TestPanelNavBoxClickSyncsCursorToActiveSpaceAndPane(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width, a.height = 120, 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"agy"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")
	a.session.CreateSpaceWithIDs("", "sp2", "other", "/tmp", "tb2", "1", "t3")

	// Leave stale cursors pointing at sp2 (idx 1) and t3, then activate sp1 + t2 from panes.
	a.panelCursor[panelSpaces] = 1
	a.herdCursorKey = "t3"
	a.session.SelectSpace("", "sp1")
	a.session.FocusTerminal("t2")
	a.panelFocus = panelNone

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.hitmap.Reset()
	a.drawSidebar(&buf, layout.side, layout.sideGap, &a.hitmap)
	spBox, herdBox := allocateSidebarBoxes(layout.side, 2, false, false)

	// Clicking empty area of HERD syncs cursor to active pane t2 (not stale t3).
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: herdBox.Min.X + 2, Y: herdBox.Max.Y - 2, Button: uv.MouseLeft}))
	if a.panelFocus != panelHerd || a.herdCursorKey != "t2" {
		t.Fatalf("HERD box click expected panelHerd on active t2, got focus=%v key=%q", a.panelFocus, a.herdCursorKey)
	}

	// Clicking empty area of SPACES syncs cursor to active space sp1 (idx 0, not stale idx 1).
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: spBox.Min.X + 2, Y: spBox.Max.Y - 2, Button: uv.MouseLeft}))
	if a.panelFocus != panelSpaces || a.panelCursor[panelSpaces] != 0 {
		t.Fatalf("SPACES box click expected panelSpaces on active sp1 (idx 0), got focus=%v cur=%d", a.panelFocus, a.panelCursor[panelSpaces])
	}

	// Tab from SPACES to HERD also syncs cursor to active pane t2 after pane focus changes to t1.
	a.session.FocusTerminal("t1")
	a.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panelFocus != panelHerd || a.herdCursorKey != "t1" {
		t.Fatalf("Tab into HERD expected cursor on active t1, got focus=%v key=%q", a.panelFocus, a.herdCursorKey)
	}
}
