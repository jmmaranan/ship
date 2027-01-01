package tui

import (
	"image/color"
	"path/filepath"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func openZoomedDrawer(t *testing.T) (a *App, dir string) {
	t.Helper()
	a, dir, _ = seedViewerApp(t, 160, 40)
	t.Cleanup(a.timers.stopAll)
	a.cfg.LayoutMode = layoutModeDesktop
	a.panels.drawerOpen = true
	a.panels.focusPanel(panelFiles)
	a.comp.renderFrame()
	if !a.panels.drawer.toggleZoom() {
		t.Fatal("toggleZoom did not zoom an open drawer")
	}
	a.comp.renderFrame()
	return a, dir
}

func TestZoomReviewSidebarActionsUnzoomAndFocusTarget(t *testing.T) {
	cases := []struct {
		action string
		args   map[string]any
		want   panelID
	}{
		{"focus_sidebar", nil, panelSpaces},
		{"focus_sidebar", map[string]any{"panel": "spaces"}, panelSpaces},
		{"focus_sidebar", map[string]any{"panel": "herd"}, panelHerd},
		{"toggle_spaces", nil, panelSpaces},
		{"toggle_herd", nil, panelHerd},
	}
	for _, tc := range cases {
		a, _ := openZoomedDrawer(t)
		if _, err := a.dispatchAction(tc.action, tc.args); err != nil {
			t.Fatal(err)
		}
		a.comp.renderFrame()
		if a.panels.drawerZoomed || a.panels.focus != tc.want {
			t.Errorf("%s %v while zoomed: zoomed=%v focus=%q, want unzoomed with focus %q", tc.action, tc.args, a.panels.drawerZoomed, panelName(a.panels.focus), panelName(tc.want))
		}
	}
}

func TestZoomReviewToggleSidebarRevealsHiddenRail(t *testing.T) {
	a, _ := openZoomedDrawer(t)
	if _, err := a.dispatchAction("toggle_sidebar", nil); err != nil {
		t.Fatal(err)
	}
	a.comp.renderFrame()
	if a.panels.drawerZoomed || a.currentBentoLayout().side.Empty() {
		t.Fatalf("toggle_sidebar while zoom hides the rail must reveal it: zoomed=%v sidebarVisible=%v", a.panels.drawerZoomed, a.cfg.SidebarVisible)
	}
}

func TestZoomReviewViewerImageRefitsToZoomedWidth(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 160, 40)
	t.Cleanup(a.timers.stopAll)
	writeTestPNG(t, filepath.Join(dir, "wide.png"), 3000, 1000, color.RGBA{G: 255, A: 255})
	a.panels.drawerOpen = true
	v := &a.panels.drawer.viewer
	v.openPath(dir, "wide.png", true)
	landDrawerRefresh(a)
	a.comp.renderFrame()
	before := v.content.Image.ScaledW
	a.panels.drawer.toggleZoom()
	a.comp.renderFrame()
	landDrawerRefresh(a)
	a.comp.renderFrame()
	if after := v.content.Image.ScaledW; after <= before {
		t.Fatalf("image decoded for the narrow viewer stays %d px wide after zoom (viewer is %d cols)", after, a.currentBentoLayout().viewer.Dx())
	}
}

func TestZoomReviewNarrowDesktopViewerOnlyKeepsZoom(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 44, 20)
	t.Cleanup(a.timers.stopAll)
	a.cfg.LayoutMode = layoutModeDesktop
	a.panels.drawerOpen = true
	a.panels.drawer.viewer.openPath(dir, "main.go", true)
	landDrawerRefresh(a)
	a.panels.focusPanel(panelFiles)
	a.comp.renderFrame()
	a.panels.drawer.toggleZoom()
	a.comp.renderFrame()
	a.comp.renderFrame()
	if !a.panels.drawerZoomed || a.panels.focus != panelFileViewer {
		t.Fatalf("zooming from FILES into the viewer-only layout cancelled itself: zoomed=%v focus=%q", a.panels.drawerZoomed, panelName(a.panels.focus))
	}
}

func TestZoomReviewAutoUnzoomRepaintsSameFrame(t *testing.T) {
	for _, action := range []string{"focus_left", "scroll_mode", "stack_next"} {
		a, _ := openZoomedDrawer(t)
		if _, err := a.dispatchAction(action, nil); err != nil {
			t.Fatal(err)
		}
		a.comp.renderFrame()
		if a.panels.drawerZoomed || !strings.Contains(dumpScreen(a.comp.scr), "SPACES") {
			t.Errorf("%s left the zoomed frame on screen (zoomed=%v)", action, a.panels.drawerZoomed)
		}
	}
}

func TestZoomReviewPaneSizingIgnoresZoom(t *testing.T) {
	a, _ := openZoomedDrawer(t)
	tab, split := spawnTarget{kind: spawnNewTab}, spawnTarget{kind: spawnSplitRow}
	sizes := func() [6]int {
		var s [6]int
		s[0], s[1] = a.desiredPaneSize("t1")
		s[2], s[3] = a.sync.initialSpawnSize(&tab)
		s[4], s[5] = a.sync.initialSpawnSize(&split)
		return s
	}
	zoomed := sizes()
	a.panels.drawer.toggleZoom()
	if plain := sizes(); zoomed != plain {
		t.Fatalf("sizes while zoomed = %v, want the unzoomed %v", zoomed, plain)
	}
	a.panels.drawer.toggleZoom()

	// A window resize while zoomed, followed by a raw focus change, must leave
	// the PTY at the size its unzoomed tile needs.
	a.comp.handleWindowResize(130, 30)
	a.panels.focus = panelNone
	a.comp.renderFrame()
	cols, rows := a.runtimes["t1"].vt.Size()
	if wantC, wantR := a.desiredPaneSize("t1"); cols != wantC || rows != wantR {
		t.Fatalf("pane after resize and auto-unzoom = %dx%d, want %dx%d", cols, rows, wantC, wantR)
	}
}

func TestZoomReviewLeftEdgeDragKeepsDrawerWidth(t *testing.T) {
	a, _ := openZoomedDrawer(t)
	before := a.cfg.DrawerWidth
	a.input.handleMouseClick(uv.MouseClickEvent{X: 0, Y: 10, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: 1, Y: 10, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 1, Y: 10, Button: uv.MouseLeft})
	if a.cfg.DrawerWidth != before {
		t.Fatalf("dragging the zoomed drawer edge changed DrawerWidth %d -> %d", before, a.cfg.DrawerWidth)
	}
}

func TestZoomReviewHTMLHeaderKeepsViewerPills(t *testing.T) {
	for _, w := range []int{110, 140} {
		a, dir, _ := seedViewerApp(t, w, 30)
		t.Cleanup(a.timers.stopAll)
		a.panels.drawerOpen = true
		a.panels.drawer.viewer.openPath(dir, "page.html", true)
		landDrawerRefresh(a)
		a.comp.renderFrame()
		box := a.currentBentoLayout().viewer
		hdr := drawnRowSlice(a, box.Min.Y+1, box.Min.X, box.Max.X)
		if !strings.Contains(hdr, "Wrap") || !strings.Contains(hdr, "@Ref") || !strings.Contains(hdr, "⤢") {
			t.Errorf("width %d: viewer header dropped pills that fit: %q", w, hdr)
		}
	}
}
