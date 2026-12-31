package tui

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func sendMobileTab(a *App, mod uv.KeyMod) {
	ev := uv.KeyPressEvent{Code: uv.KeyTab, Mod: mod}
	if len(a.input.modals) > 0 {
		a.input.handleKeyPress(ev)
		return
	}
	a.panels.handleKey(ev)
}

func assertMobileTabRingRotation(t *testing.T, a *App) {
	t.Helper()
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	a.panels.focusMobilePanel(panelSpaces)

	// Forward full ring: SPACES -> AGENTS -> Search -> Keybinds -> Settings -> FILES -> CHANGES -> SPACES.
	sendMobileTab(a, 0)
	if !a.input.hasBoardModal() {
		t.Fatal("Tab from SPACES did not open AGENTS")
	}
	sendMobileTab(a, 0)
	if !a.input.hasHubModal() || a.input.modals[0].modal.(*hubModal).tab != hubTabSearch {
		t.Fatal("Tab from AGENTS did not open SEARCH (Search)")
	}
	sendMobileTab(a, 0)
	if a.input.modals[0].modal.(*hubModal).tab != hubTabKeybinds {
		t.Fatal("Tab from Search did not switch to Keybinds")
	}
	sendMobileTab(a, 0)
	if a.input.modals[0].modal.(*hubModal).tab != hubTabSettings {
		t.Fatal("Tab from Keybinds did not switch to Settings")
	}
	sendMobileTab(a, 0)
	if a.input.hasHubModal() || a.panels.focus != panelFiles {
		t.Fatalf("Tab from Settings did not move to FILES: hub=%v focus=%v", a.input.hasHubModal(), a.panels.focus)
	}
	sendMobileTab(a, 0)
	if a.panels.focus != panelChanges {
		t.Fatalf("Tab from FILES did not move to CHANGES: focus=%v", a.panels.focus)
	}
	sendMobileTab(a, 0)
	if a.panels.focus != panelSpaces {
		t.Fatalf("Tab from CHANGES did not wrap to SPACES: focus=%v", a.panels.focus)
	}

	assertMobileReverseTabRing(t, a)
}

func assertMobileReverseTabRing(t *testing.T, a *App) {
	t.Helper()
	// Reverse full ring: SPACES -> CHANGES -> FILES -> Settings -> Keybinds -> Search -> AGENTS -> SPACES.
	sendMobileTab(a, uv.ModShift)
	if a.panels.focus != panelChanges {
		t.Fatalf("Shift+Tab from SPACES got %v, want CHANGES", a.panels.focus)
	}
	sendMobileTab(a, uv.ModShift)
	if a.panels.focus != panelFiles {
		t.Fatalf("Shift+Tab from CHANGES got %v, want FILES", a.panels.focus)
	}
	sendMobileTab(a, uv.ModShift)
	if !a.input.hasHubModal() || a.input.modals[0].modal.(*hubModal).tab != hubTabSettings {
		t.Fatal("Shift+Tab from FILES did not open SEARCH (Settings)")
	}
	sendMobileTab(a, uv.ModShift)
	if a.input.modals[0].modal.(*hubModal).tab != hubTabKeybinds {
		t.Fatal("Shift+Tab from Settings did not switch to Keybinds")
	}
	sendMobileTab(a, uv.ModShift)
	if a.input.modals[0].modal.(*hubModal).tab != hubTabSearch {
		t.Fatal("Shift+Tab from Keybinds did not switch to Search")
	}
	sendMobileTab(a, uv.ModShift)
	if !a.input.hasBoardModal() {
		t.Fatal("Shift+Tab from Search did not open AGENTS")
	}
	sendMobileTab(a, uv.ModShift)
	if a.input.hasBoardModal() || a.panels.focus != panelSpaces {
		t.Fatalf("Shift+Tab from AGENTS did not return to SPACES: board=%v focus=%v", a.input.hasBoardModal(), a.panels.focus)
	}
}

func TestMobileTabRingViewersCtrlTabCaptureAndDesktopUnchanged(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}

	// From panelFileViewer: Tab -> CHANGES, Shift+Tab -> SEARCH (Settings).
	a.panels.focus = panelFileViewer
	sendMobileTab(a, 0)
	if a.panels.focus != panelChanges {
		t.Fatalf("Tab from panelFileViewer got %v, want CHANGES", a.panels.focus)
	}
	a.panels.focus = panelFileViewer
	sendMobileTab(a, uv.ModShift)
	if !a.input.hasHubModal() || a.input.modals[0].modal.(*hubModal).tab != hubTabSettings {
		t.Fatal("Shift+Tab from panelFileViewer did not open SEARCH (Settings)")
	}

	// Ctrl+Tab stays strictly inside the 3 hub tabs on mobile.
	sendMobileTab(a, uv.ModCtrl)
	hm := a.input.modals[0].modal.(*hubModal)
	if !a.input.hasHubModal() || hm.tab != hubTabSearch {
		t.Fatalf("Ctrl+Tab from Settings did not wrap inside hub to Search: tab=%v", hm.tab)
	}
	sendMobileTab(a, uv.ModCtrl|uv.ModShift)
	if !a.input.hasHubModal() || hm.tab != hubTabSettings {
		t.Fatalf("Ctrl+Shift+Tab from Search did not wrap inside hub to Settings: tab=%v", hm.tab)
	}

	// Capture guard blocks Tab inside hub.
	hm.keybinds.capturing = true
	sendMobileTab(a, 0)
	if !a.input.hasHubModal() || hm.tab != hubTabSettings || !hm.isCapturing() {
		t.Fatal("Tab during hub capture escaped or changed tab")
	}
	hm.keybinds.capturing = false
	a.input.popModalNow(modalHubID)

	// From panelDiffViewer: Tab -> SPACES, Shift+Tab -> FILES.
	a.panels.focus = panelDiffViewer
	sendMobileTab(a, 0)
	if a.panels.focus != panelSpaces {
		t.Fatalf("Tab from panelDiffViewer got %v, want SPACES", a.panels.focus)
	}
	a.panels.focus = panelDiffViewer
	sendMobileTab(a, uv.ModShift)
	if a.panels.focus != panelFiles {
		t.Fatalf("Shift+Tab from panelDiffViewer got %v, want FILES", a.panels.focus)
	}

	assertDesktopTabUnchanged(t, a)
}

func assertDesktopTabUnchanged(t *testing.T, a *App) {
	t.Helper()
	// Desktop Tab stays strictly inside visible panels (SPACES -> HERD) and inside hub.
	a.comp.width, a.comp.height = 128, 36
	a.comp.scr.Resize(128, 36)
	a.cfg.SidebarVisible = true
	a.panels.focus = panelSpaces
	a.panels.handleKey(uv.KeyPressEvent{Code: uv.KeyTab})
	if a.panels.focus != panelHerd {
		t.Fatalf("desktop Tab from SPACES got %v, want panelHerd", a.panels.focus)
	}
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"bash"}}})
	a.input.openHubModal(hubTabSettings)
	sendMobileTab(a, 0)
	if !a.input.hasHubModal() || a.input.modals[0].modal.(*hubModal).tab != hubTabSearch {
		t.Fatal("desktop Tab from hub Settings did not wrap inside hub to Search")
	}
}
