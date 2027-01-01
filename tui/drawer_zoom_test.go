package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestComputeZoomedDesktopLayoutMatrix(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.StatusBar = true
	cfg.SidebarVisible = true
	cfg.SidebarWidth = 28

	cases := []struct {
		name       string
		w, h       int
		viewerOpen bool
		wantDrawer bool
		wantViewer bool
		wantBot    bool
	}{
		{"200x40 drawer only", 200, 40, false, true, false, true},
		{"200x40 with viewer", 200, 40, true, true, true, true},
		{"140x30 with viewer", 140, 30, true, true, true, true},
		{"110x24 with viewer", 110, 24, true, true, true, true},
		{"80x24 with viewer", 80, 24, true, true, true, true},
		{"48x20 narrow clamped list", 48, 20, true, true, true, true},
		{"40x20 viewer only", 40, 20, true, false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			full := uv.Rect(0, 0, tc.w, tc.h)
			out := computeZoomedDesktopLayout(full, &cfg, 28, tc.viewerOpen)
			if !out.side.Empty() || !out.sideGap.Empty() || !out.tabBar.Empty() || !out.panes.Empty() {
				t.Fatalf("zoomed layout must yield side/tab/panes: %+v", out)
			}
			if !out.drawer.Empty() != tc.wantDrawer {
				t.Fatalf("drawer empty=%v, want visible=%v", out.drawer.Empty(), tc.wantDrawer)
			}
			if !out.viewer.Empty() != tc.wantViewer {
				t.Fatalf("viewer empty=%v, want visible=%v", out.viewer.Empty(), tc.wantViewer)
			}
			if !out.bottom.Empty() != tc.wantBot {
				t.Fatalf("bottom empty=%v, want visible=%v", out.bottom.Empty(), tc.wantBot)
			}
			if tc.wantDrawer && tc.wantViewer && out.drawer.Max.X+1 != out.viewer.Min.X {
				t.Fatalf("expected 1-col gap between drawer=%v and viewer=%v", out.drawer, out.viewer)
			}
		})
	}
}

func assertZoomedFramePreservesPTY(t *testing.T, a *App, rt *paneRuntime, origCols, origRows int) {
	t.Helper()
	a.comp.renderFrame()
	if curCols, curRows := rt.vt.Size(); curCols != origCols || curRows != origRows {
		t.Fatalf("PTY resized while zoomed: got %dx%d, want %dx%d", curCols, curRows, origCols, origRows)
	}
	if rt.visible.Load() {
		t.Fatal("terminal runtime must be non-visible while drawer is zoomed")
	}
	if screen := dumpScreen(a.comp.scr); !strings.Contains(screen, "unzoom") {
		t.Fatalf("expected 'unzoom' hint in zoomed status bar:\n%s", screen)
	}
}

func TestDrawerZoomToggleAutoUnzoomAndPTYPreservation(t *testing.T) {
	a, _, _ := seedViewerApp(t, 140, 30)
	a.cfg.LayoutMode = "desktop"
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	a.syncPaneSizes()
	rt := a.runtimes["t1"]
	origCols, origRows := rt.vt.Size()

	a.panels.focus = panelNone
	res, err := a.dispatchAction(actToggleDrawerZoom, nil)
	if err != nil {
		t.Fatalf("toggle_drawer_zoom: %v", err)
	}
	if res.(map[string]any)[respDrawerZoomed] != true || !a.statusSnapshot().DrawerZoomed || a.panels.focus != panelFiles {
		t.Fatalf("unexpected zoom state: res=%v snap=%v focus=%v", res, a.statusSnapshot().DrawerZoomed, a.panels.focus)
	}

	assertZoomedFramePreservesPTY(t, a, rt, origCols, origRows)

	if _, err := a.dispatchAction("toggle_zoom", nil); err != nil {
		t.Fatal(err)
	}
	if a.panels.drawerZoomed || a.session.IsZoomed() {
		t.Fatalf("prefix+z in drawer must unzoom drawer only: drawerZoomed=%v paneZoomed=%v", a.panels.drawerZoomed, a.session.IsZoomed())
	}

	a.panels.handleFilesKey(uv.Key{Code: 'z'})
	if !a.panels.drawerZoomed {
		t.Fatal("expected 'z' in FILES to zoom drawer")
	}
	a.focusOrMountTerminal("t1")
	if a.panels.drawerZoomed || !a.comp.gfxNeedsRehydrate {
		t.Fatalf("focusOrMountTerminal must auto-unzoom and rehydrate gfx: zoomed=%v rehydrate=%v", a.panels.drawerZoomed, a.comp.gfxNeedsRehydrate)
	}

	a.comp.width = 60
	a.cfg.LayoutMode = "mobile"
	if a.panels.drawer.toggleZoom() || a.panels.drawerZoomed {
		t.Fatal("toggleZoom must be a no-op on mobile")
	}
}

func TestDrawerZoomFilterAndViewerHeaderPill(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 140, 30)
	a.cfg.LayoutMode = "desktop"
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	a.panels.drawer.filter.begin(panelFiles, "")
	a.panels.handleInlineEditKey(uv.KeyPressEvent{Code: 'z', Text: "z"})
	if a.panels.drawerZoomed || a.panels.drawer.filter.files.query != "z" {
		t.Fatalf("typing 'z' in filter bar must insert 'z', not zoom: zoomed=%v q=%q", a.panels.drawerZoomed, a.panels.drawer.filter.files.query)
	}
	a.panels.drawer.filter.clearAll()

	// File viewer header zoom pill honors icon_style == "off".
	filePath := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(filePath, []byte("hello world\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.cfg.IconStyle = iconStyleOff
	if got := drawerZoomPillLabel(a.cfg.IconStyle, false); got != " Z " {
		t.Fatalf("icon_style=off zoom pill = %q, want %q", got, " Z ")
	}
	if got := drawerZoomPillLabel("unicode", false); got != " ⤢ " {
		t.Fatalf("icon_style=unicode zoom pill = %q, want %q", got, " ⤢ ")
	}
	a.panels.drawer.viewer.openPath(dir, "sample.txt", false)
	a.panels.focus = panelFileViewer
	a.panels.drawer.viewer.handleKey(uv.Key{Code: 'z'})
	if !a.panels.drawerZoomed {
		t.Fatal("expected 'z' in FILE VIEWER to zoom drawer")
	}
	a.panels.drawer.viewer.handleKey(uv.Key{Code: 'z'})
	if a.panels.drawerZoomed {
		t.Fatal("expected second 'z' in FILE VIEWER to unzoom drawer")
	}
	// Ctrl+Z in FILE VIEWER must NOT toggle zoom.
	a.panels.drawer.viewer.handleKey(uv.Key{Code: 'z', Mod: uv.ModCtrl})
	if a.panels.drawerZoomed {
		t.Fatal("Ctrl+Z in FILE VIEWER must not toggle zoom")
	}
}

func TestDrawerZoomAddendumResizeAndFocus(t *testing.T) {
	a, _, _ := seedViewerApp(t, 140, 30)
	a.cfg.LayoutMode = "desktop"
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	unzoomedArea := a.panels.drawer.unzoomedPaneArea()
	a.panels.drawer.toggleZoom()

	a.comp.handleWindowResize(160, 36)
	wantC, wantR := a.desiredPaneSize("t1")
	if wantC <= 20 || wantR <= 6 || (wantC == unzoomedArea.Dx() && wantR == unzoomedArea.Dy()) {
		t.Fatalf("unexpected desiredPaneSize after resize while zoomed: %dx%d", wantC, wantR)
	}
	if sc, sr := a.sync.initialSpawnSize(&spawnTarget{kind: spawnNewTab}); sc <= 20 || sr <= 6 {
		t.Fatalf("unexpected initialSpawnSize while zoomed: %dx%d", sc, sr)
	}

	a.panels.filesFolded = true
	a.panels.handleFoldedKey(uv.Key{Code: 'z'})
	if a.panels.drawerZoomed {
		t.Fatal("expected 'z' on folded FILES to unzoom")
	}
	a.panels.handleFoldedKey(uv.Key{Code: 'z'})
	if !a.panels.drawerZoomed {
		t.Fatal("expected 'z' on folded FILES to re-zoom")
	}
	a.panels.filesFolded = false

	a.panels.focus = panelNone
	a.comp.gfxNeedsRehydrate = false
	a.comp.renderFrame()
	if a.panels.drawerZoomed || !a.comp.gfxNeedsRehydrate {
		t.Fatalf("renderFrame must auto-unzoom and rehydrate: zoomed=%v rehydrate=%v", a.panels.drawerZoomed, a.comp.gfxNeedsRehydrate)
	}

	a.panels.drawer.toggleZoom()
	a.panels.actionFocusSidebar(nil)
	if a.panels.drawerZoomed {
		t.Fatal("focus_sidebar must clear drawerZoomed")
	}
	a.cfg.SidebarVisible = false
	a.panels.drawer.toggleZoom()
	a.actionToggleSidebar()
	if a.panels.drawerZoomed {
		t.Fatal("toggle_sidebar showing sidebar must clear drawerZoomed")
	}
}

func TestDrawerZoomHiddenAlertAndNarrowHTMLHeader(t *testing.T) {
	a, dir, _ := seedViewerApp(t, 110, 30)
	a.cfg.LayoutMode = "desktop"
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	a.comp.outerFocused = true
	a.panels.drawer.toggleZoom()
	a.toast.visible = false
	a.cfg.Notifications = "osc"
	a.comp.emitHostNotification("ship", "hidden-active-alert", "t1", false)
	if !a.toast.visible || !strings.Contains(a.toast.text, "hidden-active-alert") {
		t.Fatalf("active pane alert hidden behind zoomed drawer must show toast: visible=%v text=%q", a.toast.visible, a.toast.text)
	}

	filePath := filepath.Join(dir, "index.html")
	if err := os.WriteFile(filePath, []byte("<h1>hi</h1>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.panels.drawer.viewer.openPath(dir, "index.html", false)
	a.panels.drawerZoomed = false
	a.comp.renderFrame()
	screen := dumpScreen(a.comp.scr)
	if !strings.Contains(screen, "⤢") && !strings.Contains(screen, " Z ") {
		t.Fatalf("expected zoom pill preserved in narrow viewer header:\n%s", screen)
	}
}
