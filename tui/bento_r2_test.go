package tui

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestBentoR2B1B2DrawerLifecycle(t *testing.T) {
	emptyDir := t.TempDir()
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.bgCtx, a.bgCancel = context.WithCancel(context.Background())
	defer a.bgCancel()
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: emptyDir}})
	a.session.CreateSpaceWithIDs("", "sp1", "local", emptyDir, "tb1", "1", "t1")
	a.session.SelectSpace("", "sp1")

	// B1: open drawer on empty directory -> triggers exactly one refresh; while in-flight
	// or once loaded (even with 0 files), subsequent maybeRefreshDrawer calls are no-ops.
	a.actionToggleDrawer()
	if !a.drawerOpen || a.drawer.gen != 1 {
		t.Fatalf("expected drawer open with gen=1, open=%v gen=%d", a.drawerOpen, a.drawer.gen)
	}
	a.maybeRefreshDrawer()
	if a.drawer.gen != 1 {
		t.Fatalf("in-flight refresh must not retrigger: gen=%d", a.drawer.gen)
	}
	a.wg.Wait()
	a.drainPosts()
	if !a.drawer.loaded || a.drawer.inFlight || len(a.drawer.files) != 0 {
		t.Fatalf("expected loaded empty dir snapshot, got loaded=%v inFlight=%v files=%d", a.drawer.loaded, a.drawer.inFlight, len(a.drawer.files))
	}
	for range 5 {
		a.maybeRefreshDrawer()
	}
	if a.drawer.gen != 1 {
		t.Fatalf("empty dir with loaded=true must not refresh storm: gen=%d", a.drawer.gen)
	}

	// B2: close and reopen resets loaded=false and fetches fresh snapshot once.
	a.actionToggleDrawer()
	if a.drawerOpen {
		t.Fatal("expected drawer closed")
	}
	a.actionToggleDrawer()
	if !a.drawerOpen || a.drawer.gen != 2 {
		t.Fatalf("reopening drawer must refresh once: open=%v gen=%d", a.drawerOpen, a.drawer.gen)
	}
	a.wg.Wait()
	a.drainPosts()
}

func TestBentoR2B10RemoteDrawerReset(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "peer/t2", State: "live", Cwd: "/srv/remote"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "local", "/tmp", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("peer", "sp2", "remote", "/srv/remote", "tb2", "2", "peer/t2")
	a.drawerOpen = true
	a.drawer.cwd = "/tmp"
	a.drawer.loaded = true
	a.drawer.branch = "feat/local-branch"
	a.drawer.files = []drawerFileEntry{{relPath: "a.go", name: "a.go"}}
	a.drawer.changes = []drawerChangeEntry{{code: "M", path: "a.go"}}
	genBefore := a.drawer.gen

	a.session.SelectSpace("peer", "sp2")
	a.maybeRefreshDrawer()
	if !a.drawer.remote || a.drawer.branch != "" || a.drawer.cwd != "" {
		t.Fatalf("remote switch must clear remote/branch/cwd: %+v", a.drawer)
	}
	if len(a.drawer.files) != 0 || len(a.drawer.changes) != 0 || a.drawer.loaded || a.drawer.gen != genBefore+1 {
		t.Fatalf("remote switch must clear files/changes/loaded and bump gen: %+v", a.drawer)
	}
}

func TestBentoR2B3GitPorcelainZAndCappedBuffer(t *testing.T) {
	raw := []byte(
		"## main...origin/main\x00" +
			" M 日本語ファイル.txt\x00" +
			"R  new-name.go\x00old-name.go\x00" +
			"C  copy-dst.go\x00copy-src.go\x00" +
			"?? untrack space.md\x00",
	)
	branch, changes, errMsg := parseGitPorcelain(raw)
	if errMsg != "" || branch != "main" {
		t.Fatalf("parseGitPorcelain header = (%q, %q)", branch, errMsg)
	}
	want := []drawerChangeEntry{
		{code: "M", path: "日本語ファイル.txt"},
		{code: "R", path: "new-name.go"},
		{code: "C", path: "copy-dst.go"},
		{code: "??", path: "untrack space.md"},
	}
	if len(changes) != len(want) {
		t.Fatalf("changes len=%d want=%d (%+v)", len(changes), len(want), changes)
	}
	for i := range want {
		if changes[i] != want[i] {
			t.Fatalf("changes[%d] = %+v, want %+v", i, changes[i], want[i])
		}
	}

	// cappedBuffer trims half-written trailing record when cut, without blocking writers.
	cb := &cappedBuffer{limit: 32}
	n, err := cb.Write([]byte("## dev\x00 M a.go\x00 M truncated-really-long-path.go\x00"))
	if err != nil || n == 0 || !cb.cut {
		t.Fatalf("cappedBuffer.Write = (%d, %v, cut=%v)", n, err, cb.cut)
	}
	b2, ch2, _ := parseGitPorcelain(cb.whole())
	if b2 != "dev" || len(ch2) != 1 || ch2[0].path != "a.go" {
		t.Fatalf("truncated whole() parsed as (%q, %+v)", b2, ch2)
	}

	// Single oversized record with no NUL must safely yield empty slice.
	cbNoNul := &cappedBuffer{limit: 8}
	_, _ = cbNoNul.Write([]byte("0123456789abcdef"))
	if len(cbNoNul.whole()) != 0 {
		t.Fatalf("expected empty whole() when cut without NUL, got %q", cbNoNul.whole())
	}
}

func TestBentoR2B4LocalReportedCwdURLDecoding(t *testing.T) {
	host, _ := os.Hostname()
	shortHost, _, _ := strings.Cut(host, ".")
	cases := []struct {
		raw  string
		want string
	}{
		{"/tmp/plain", "/tmp/plain"},
		{"file://localhost/tmp/work", "/tmp/work"},
		{"file:///tmp/nohost", "/tmp/nohost"},
		{"file://" + host + "/tmp/a%20b", "/tmp/a b"},
		{"file://" + strings.ToUpper(shortHost) + "/tmp/short", "/tmp/short"},
		{"kitty-shell-cwd://" + host + "/tmp/kitty%20dir", "/tmp/kitty dir"},
		{"file://foreign-ssh-box.example/tmp/remote", ""},
		{"https://localhost/tmp/notfile", ""},
		{"relative/path", ""},
	}
	for _, tc := range cases {
		if got := localReportedCwd(tc.raw); got != tc.want {
			t.Errorf("localReportedCwd(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// Verify activeCwdOrDefault, activeDrawerContext, and statusbar decode OSC 7 URLs and ignore foreign hosts.
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/fallback"}})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/fallback", "tb1", "1", "t1")
	rt := newPaneRuntime(a, "t1", 80, 24)
	a.runtimes["t1"] = rt

	_, _ = rt.vt.Write([]byte("\x1b]7;file://localhost/tmp/decoded%20dir\x07"))
	if got := a.activeCwdOrDefault(); got != "/tmp/decoded dir" {
		t.Fatalf("activeCwdOrDefault = %q, want /tmp/decoded dir", got)
	}
	if _, got := a.activeDrawerContext(); got != "/tmp/decoded dir" {
		t.Fatalf("activeDrawerContext = %q, want /tmp/decoded dir", got)
	}
	buf := uv.NewScreenBuffer(100, 1)
	var hits HitMap
	a.drawStatusBar(&buf, uv.Rect(0, 0, 100, 1), &hits)
	if !strings.Contains(dumpBuf(&buf), "decoded dir") {
		t.Fatalf("statusbar missing decoded OSC 7 cwd: %q", dumpBuf(&buf))
	}

	_, _ = rt.vt.Write([]byte("\x1b]7;file://other-ssh-host/etc\x07"))
	if got := a.activeCwdOrDefault(); got != "/fallback" {
		t.Fatalf("foreign OSC 7 must fall back to core cwd, got %q", got)
	}
}

func TestBentoR2B5StackHeaderBelowSplitWinsOverSeamDrag(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	a := newTestAppInternal(t, cfg)
	a.width = 100
	a.height = 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"-bash"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"-zsh"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"nvim"}},
	})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID:   "sp1",
			Name: "work",
			Tabs: []ship.Tab{{
				ID:   "tb1",
				Name: "1",
				Root: &ship.Node{
					ID:   "col1",
					Type: ship.NodeColumn,
					Children: []*ship.Node{
						{ID: "p1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}, Size: ship.WeightSize(1)},
						{
							ID:     "st1",
							Type:   ship.NodeStack,
							Active: "p2",
							Size:   ship.WeightSize(1),
							Children: []*ship.Node{
								{ID: "p2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
								{ID: "p3", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3"}},
							},
						},
					},
				},
			}},
		}},
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	if applied, err := a.session.ApplyRemoteDoc("", ship.DocSnapshot{Value: rawDoc, Version: 1}); err != nil || !applied {
		t.Fatalf("ApplyRemoteDoc = (%v, %v)", applied, err)
	}
	a.session.FocusNode("", "sp1", "tb1", "p2")

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(100, 28)
	a.hitmap.Reset()
	a.drawPaneLayer(&buf, layout.panes, &a.hitmap)

	// Find the stack header row containing "2:" and click it with MouseLeft.
	tabX, tabY := -1, -1
	for y := layout.panes.Min.Y; y < layout.panes.Max.Y; y++ {
		line := lineText(&buf, y)
		if idx := strings.Index(line, "2:"); idx >= 0 {
			tabX = len([]rune(line[:idx])) + 1
			tabY = y
			break
		}
	}
	if tabY < 0 {
		t.Fatalf("stack header row with 2: tab not found:\n%s", dumpBuf(&buf))
	}
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: tabX, Y: tabY, Button: uv.MouseLeft}))
	if _, _, _, activeNode := a.session.ActiveCursor(); activeNode != "p3" {
		t.Fatalf("clicking stack tab below upper pane must focus p3 (not start seam drag), got %q", activeNode)
	}
}

func TestBentoR2B6SidebarKeyboardFoldAndB7RightClickGuard(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width = 120
	a.height = 28
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp"},
		{Address: "t2", State: "live", Cwd: "/tmp"},
		{Address: "t3", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "alpha", "/tmp", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("", "sp2", "beta", "/tmp", "tb2", "2", "t2")
	a.session.CreateTabWithID("", "sp2", "tb3", "3", "t3")
	a.session.SelectSpace("", "sp1")

	// B6: SPACES h folds, k while folded does not move cursor, Enter unfolds without activating hidden row.
	a.panelFocus = panelSpaces
	a.panelCursor[panelSpaces] = 1 // points at sp2 ("beta")
	a.handlePanelKey(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if !a.spacesFolded {
		t.Fatal("h in SPACES must fold SPACES")
	}
	a.handlePanelKey(uv.KeyPressEvent(uv.Key{Code: 'k'}))
	if a.panelCursor[panelSpaces] != 1 {
		t.Fatalf("k while folded must be ignored, cursor=%d", a.panelCursor[panelSpaces])
	}
	a.handlePanelKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if a.spacesFolded {
		t.Fatal("Enter while folded must unfold SPACES")
	}
	if _, spID, _, _ := a.session.ActiveCursor(); spID != "sp1" {
		t.Fatalf("Enter while folded must NOT activate hidden space sp2, got %q", spID)
	}
	// Tab switches to HERD and syncs cursor to active t1; first Left jumps to TERMINALS header, second Left collapses group, third Left folds HERD; l unfolds HERD.
	a.handlePanelKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyTab}))
	if a.panelFocus != panelHerd {
		t.Fatalf("Tab from SPACES expected panelHerd, got %v", a.panelFocus)
	}
	a.handlePanelKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyLeft}))
	a.handlePanelKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyLeft}))
	if !a.herdGroupCollapsed[groupKeyTerminals] {
		t.Fatal("Left on expanded HERD group header must collapse group")
	}
	a.handlePanelKey(uv.KeyPressEvent(uv.Key{Code: uv.KeyLeft}))
	if !a.herdFolded {
		t.Fatal("Left on collapsed HERD group header must fold HERD")
	}
	a.handlePanelKey(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	if a.herdFolded {
		t.Fatal("l in HERD must unfold HERD")
	}

	// B7: MouseRight on active tab's '×' must NOT close the tab; MouseLeft DOES close it.
	a.session.SelectSpace("", "sp2")
	a.session.SelectTab("", "sp2", "tb3")
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 28)
	a.hitmap.Reset()
	a.drawTabBar(&buf, layout.tabBar, &a.hitmap)
	row1 := lineText(&buf, 1)
	xIdx := strings.Index(row1, "×")
	if xIdx < 0 {
		t.Fatalf("active tab '×' not found in %q", row1)
	}
	xCol := len([]rune(row1[:xIdx]))
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: xCol, Y: 1, Button: uv.MouseRight}))
	if md, _ := a.session.Doc(""); len(md.Doc.Spaces[1].Tabs) != 2 {
		t.Fatal("MouseRight on tab '×' must NOT close the tab")
	}
	a.handleMouseClick(uv.MouseClickEvent(uv.Mouse{X: xCol, Y: 1, Button: uv.MouseLeft}))
	if md, _ := a.session.Doc(""); len(md.Doc.Spaces[1].Tabs) != 1 {
		t.Fatal("MouseLeft on tab '×' must close the tab")
	}
}

func TestBentoR2B8B9ViewportClampDrawerWheelAndSidebarScroll(t *testing.T) {
	// B8: 5-row window hides side & drawer and clears panelFocus.
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.width = 100
	a.height = 5
	a.panelFocus = panelSpaces
	a.drawerOpen = true
	layout5 := a.currentBentoLayout()
	if !layout5.side.Empty() || !layout5.drawer.Empty() {
		t.Fatalf("5-row window must hide side & drawer: side=%v drawer=%v", layout5.side, layout5.drawer)
	}
	a.renderFrame()
	if a.panelFocus != panelNone {
		t.Fatal("renderFrame on 5-row window must clear panelFocus when side is hidden")
	}

	// B9: 80-col window with sidebar visible (22) still opens a clamped 20+-col drawer.
	layout80 := computeBentoLayout(uv.Rect(0, 0, 80, 24), true, 22, true, 28, true)
	if layout80.drawer.Empty() || layout80.drawer.Dx() < minDrawerWidth {
		t.Fatalf("80-col window with sidebar must open clamped >=20-col drawer, got %v", layout80.drawer)
	}

	// Drawer wheel scrolling + overflow indicator for FILES and CHANGES.
	a.width = 120
	a.height = 24
	a.drawerOpen = true
	a.drawer.files = nil
	a.drawer.changes = nil
	for i := range 20 {
		name := "file-" + strconv.Itoa(i) + ".go"
		a.drawer.files = append(a.drawer.files, drawerFileEntry{relPath: name, name: name})
		a.drawer.changes = append(a.drawer.changes, drawerChangeEntry{code: "M", path: name})
	}
	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 24)
	a.hitmap.Reset()
	a.drawDrawer(&buf, layout.drawer, layout.drawerGap, &a.hitmap)
	if !strings.Contains(dumpBuf(&buf), "↓ +") {
		t.Fatalf("expected overflow indicator in drawer:\n%s", dumpBuf(&buf))
	}
	filesBox, changesBox := allocateDrawerBoxes(layout.drawer, false, false)
	a.handleMouseWheel(uv.MouseWheelEvent(uv.Mouse{X: filesBox.Min.X + 2, Y: filesBox.Min.Y + 4, Button: uv.MouseWheelDown}))
	if a.drawer.filesScroll != 3 {
		t.Fatalf("FILES wheel down expected filesScroll=3, got %d", a.drawer.filesScroll)
	}
	a.handleMouseWheel(uv.MouseWheelEvent(uv.Mouse{X: changesBox.Min.X + 2, Y: changesBox.Min.Y + 4, Button: uv.MouseWheelDown}))
	if a.drawer.changesScroll != 3 {
		t.Fatalf("CHANGES wheel down expected changesScroll=3, got %d", a.drawer.changesScroll)
	}

	// Sidebar active-row scroll (listStart) + Subtext right ID on active HERD row.
	terms := make([]ship.Terminal, 0, 15)
	for i := range 15 {
		id := "t" + strconv.Itoa(i+1)
		terms = append(terms, ship.Terminal{Address: id, State: "live", Cwd: "/tmp", Argv: []string{"claude"}})
	}
	a.session.ApplyInitial(0, terms)
	for i := range 10 {
		spID := "sp" + strconv.Itoa(i+1)
		a.session.CreateSpaceWithIDs("", spID, "space-"+strconv.Itoa(i+1), "/tmp", "tb"+strconv.Itoa(i+1), "1", "t"+strconv.Itoa(i+1))
	}
	a.session.SelectSpace("", "sp10")
	buf = uv.NewScreenBuffer(120, 24)
	var hits HitMap
	a.drawSidebar(&buf, layout.side, layout.sideGap, &hits)
	rendered := dumpBuf(&buf)
	assertContainsAll(t, "scrolled sidebar", rendered, "space-10", "t10")
}
