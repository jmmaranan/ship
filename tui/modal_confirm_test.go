package tui

import (
	"encoding/json"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func seedConfirmApp(t *testing.T, mode string, terms []ship.Terminal, doc *ship.LayoutDoc) *App {
	t.Helper()
	cfg := ship.DefaultConfig()
	cfg.ConfirmClose = mode
	cfg.SidebarVisible = false
	cfg.StatusBar = true
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = 100, 30
	a.comp.scr.Resize(100, 30)
	a.session.ApplyInitial(0, terms)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.session.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2}); err != nil {
		t.Fatal(err)
	}
	a.comp.renderFrame()
	return a
}

func TestConfirmSmartAlwaysNeverMatrix(t *testing.T) {
	mkDoc := func(singleTab bool) *ship.LayoutDoc {
		tabs := []ship.Tab{{
			ID: "tb1", Name: "work",
			Root: &ship.Node{
				ID: "r1", Type: ship.NodeRow,
				Children: []*ship.Node{
					{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
				},
			},
		}}
		if !singleTab {
			tabs = append(tabs, ship.Tab{
				ID: "tb2", Name: "idle",
				Root: &ship.Node{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
			})
		}
		return &ship.LayoutDoc{Spaces: []ship.Space{{ID: "sp1", Name: "main", Tabs: tabs}}}
	}

	// Smart: idle shell pane closes immediately (when another tab exists).
	terms := []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"bash"}},
		{Address: "t2", State: "live", Argv: []string{"bash"}},
	}
	a := seedConfirmApp(t, "smart", terms, mkDoc(false))
	a.input.requestCloseFocusedPane()
	if len(a.input.modals) != 0 {
		t.Fatalf("smart mode should not prompt for idle shell pane, got modal %+v", a.input.modals)
	}

	// Smart: live agent pane prompts.
	agentTerms := []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}},
		{Address: "t2", State: "live", Argv: []string{"bash"}},
	}
	a2 := seedConfirmApp(t, "smart", agentTerms, mkDoc(false))
	a2.input.requestCloseFocusedPane()
	if len(a2.input.modals) != 1 || a2.input.modals[0].modal.ID() != modalConfirmID {
		t.Fatal("smart mode should prompt for live agent pane")
	}

	// Smart: non-shell foreground program (nvim) prompts.
	nvimTerms := []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"nvim"}},
		{Address: "t2", State: "live", Argv: []string{"bash"}},
	}
	a3 := seedConfirmApp(t, "smart", nvimTerms, mkDoc(false))
	a3.input.requestCloseFocusedPane()
	if len(a3.input.modals) != 1 || a3.input.modals[0].modal.ID() != modalConfirmID {
		t.Fatal("smart mode should prompt for live nvim pane")
	}

	// Always: idle shell pane prompts; dead pane does NOT.
	deadTerms := []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"bash"}},
		{Address: "t2", State: "finished", Argv: []string{"bash"}},
	}
	a4 := seedConfirmApp(t, "always", deadTerms, mkDoc(false))
	a4.input.requestCloseFocusedPane()
	if len(a4.input.modals) != 1 {
		t.Fatal("always mode should prompt for live idle shell")
	}
	a4.input.popModalNow(modalConfirmID)
	a4.session.FocusTerminal("t2")
	a4.input.requestCloseFocusedPane()
	if len(a4.input.modals) != 0 {
		t.Fatal("dead pane should never prompt even under always")
	}

	// Smart: last remaining tab of last remaining space prompts even for idle shell.
	a5 := seedConfirmApp(t, "smart", []ship.Terminal{{Address: "t1", State: "live", Argv: []string{"bash"}}}, mkDoc(true))
	a5.input.requestCloseActiveTab()
	if len(a5.input.modals) != 1 {
		t.Fatal("smart mode should prompt when closing last remaining tab of last space")
	}

	// Never: delete_space executes immediately.
	a6 := seedConfirmApp(t, "never", agentTerms, mkDoc(false))
	a6.input.requestDeleteActiveSpace()
	if len(a6.input.modals) != 0 || a6.sync.totalSpacesCount() != 0 {
		t.Fatalf("never mode should delete space immediately: modals=%d spaces=%d", len(a6.input.modals), a6.sync.totalSpacesCount())
	}
}

func TestConfirmIdentitySafetyCancelKeysPasteAndCLIBypass(t *testing.T) {
	doc := &ship.LayoutDoc{Spaces: []ship.Space{{
		ID: "sp1", Name: "main",
		Tabs: []ship.Tab{
			{ID: "tb1", Name: "agents", Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
			{ID: "tb2", Name: "other", Root: &ship.Node{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}}},
		},
	}}}
	terms := []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}},
		{Address: "t2", State: "live", Argv: []string{"bash"}},
	}
	a := seedConfirmApp(t, "smart", terms, doc)
	a.input.requestCloseFocusedPane()
	if len(a.input.modals) != 1 {
		t.Fatal("expected confirm modal")
	}

	// Paste swallowed.
	m := a.input.modals[0].modal
	if !m.HandlePaste(uv.PasteEvent{Content: "y\r\n"}) || len(a.input.modals) != 1 {
		t.Fatal("paste must be swallowed and not confirm")
	}

	// Lock-bit-safe 'q' cancels.
	m.HandleKey(uv.KeyPressEvent{Code: 'q', Mod: uv.ModNumLock})
	if len(a.input.modals) != 0 {
		t.Fatal("lock-bit plain q should cancel confirm modal")
	}

	// Identity safety: switch focus to t2 while confirm modal for t1 is open; confirm closes t1, NOT t2!
	a.input.requestCloseFocusedPane()
	a.session.FocusTerminal("t2")
	a.input.modals[0].modal.HandleKey(uv.KeyPressEvent{Code: 'y', Mod: uv.ModCapsLock})
	if _, ok := a.session.Terminal("t2"); !ok {
		t.Fatal("t2 should still exist")
	}
	md, _ := a.session.Doc("")
	if _, _, nd := md.Doc.FindTerminal("t1"); nd != nil {
		t.Fatal("captured target t1 should have been closed")
	}
	if _, _, nd := md.Doc.FindTerminal("t2"); nd == nil {
		t.Fatal("focused t2 must NOT have been closed")
	}

	// CLI / IPC bypasses confirmation completely.
	a2 := seedConfirmApp(t, "always", terms, &ship.LayoutDoc{Spaces: []ship.Space{{
		ID: "sp1", Name: "main",
		Tabs: []ship.Tab{
			{ID: "tb1", Name: "a", Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
			{ID: "tb2", Name: "b", Root: &ship.Node{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}}},
		},
	}}})
	if _, err := (controlOps{app: a2}).execute(&ship.ControlRequest{Op: "do", Action: "close_pane"}); err != nil {
		t.Fatalf("CLI close_pane failed: %v", err)
	}
	if len(a2.input.modals) != 0 {
		t.Fatal("CLI close_pane must bypass confirm modal")
	}
	if _, err := (controlOps{app: a2}).execute(&ship.ControlRequest{Op: "do", Action: "delete_space", Args: map[string]any{"space_id": "sp1"}}); err != nil {
		t.Fatalf("CLI delete_space failed: %v", err)
	}
	if len(a2.input.modals) != 0 || a2.sync.totalSpacesCount() != 0 {
		t.Fatal("CLI delete_space must bypass confirm modal")
	}
}

func TestConfirmBoundsTinyViewportsAndSettingsAndContrast(t *testing.T) {
	doc := &ship.LayoutDoc{Spaces: []ship.Space{{
		ID: "sp1", Name: "ship2",
		Tabs: []ship.Tab{{ID: "tb1", Name: "1", Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}}},
	}}}
	terms := []ship.Terminal{{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}}}
	a := seedConfirmApp(t, "smart", terms, doc)
	a.input.requestDeleteActiveSpace()
	m := a.input.modals[0].modal.(*confirmModal)

	// Mobile stays a compact centered card above the bottom menu bar (never full-height).
	a.cfg.LayoutMode = "mobile"
	a.comp.width, a.comp.height = 59, 27
	a.comp.scr.Resize(59, 27)
	mb := m.Bounds(uv.Rect(0, 0, 59, 27))
	if mb.Dx() > 58 || mb.Dy() > 8 || mb.Max.Y >= 26 || mb.Min.Y <= 0 {
		t.Fatalf("mobile confirm bounds should be compact centered above bottom bar, got %v", mb)
	}
	a.cfg.LayoutMode = "desktop"

	// Tiny viewports panic-free.
	for _, sz := range [][2]int{{40, 5}, {60, 6}, {80, 24}} {
		a.comp.width, a.comp.height = sz[0], sz[1]
		a.comp.scr.Resize(sz[0], sz[1])
		a.comp.renderFrame()
		if b := m.Bounds(uv.Rect(0, 0, sz[0], sz[1])); b.Empty() {
			t.Fatalf("empty Bounds at %dx%d", sz[0], sz[1])
		}
	}

	// Screen renders title, " x " close pill, Cancel, Confirm/y, summary, and NO bottom CONFIRM status bar.
	screen := dumpScreen(a.comp.scr)
	for _, want := range []string{"Delete Space", " x ", "Cancel", "Confirm/y", "ship2"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("confirm modal missing %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "CONFIRM") || strings.Contains(screen, "Enter/y confirm") {
		t.Fatalf("confirm modal should not render bottom status bar:\n%s", screen)
	}

	// Clicking header " x " pill dismisses confirm modal without deleting space.
	box := m.Bounds(uv.Rect(0, 0, 80, 24))
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Max.X - 4, Y: box.Min.Y + 1, Button: uv.MouseLeft})
	if len(a.input.modals) != 0 || a.sync.totalSpacesCount() != 1 {
		t.Fatalf("header x pill click failed to cancel cleanly: modals=%d spaces=%d", len(a.input.modals), a.sync.totalSpacesCount())
	}

	assertConfirmThemesContrast(t)
	assertConfirmSettingsTab(t, a)
}

func assertConfirmSettingsTab(t *testing.T, a *App) {
	t.Helper()
	var saved ship.Config
	a.opts.OnSaveConfig = func(c ship.Config) error { saved = c; return nil }
	st := &hubSettingsTab{}
	st.init(a)
	st.adjust(a, setConfirmClose, 1)
	if saved.ConfirmClose != "always" {
		t.Fatalf("setConfirmClose saved %q, want always", saved.ConfirmClose)
	}
	st.adjust(a, setNotifications, 1)
	if saved.Notifications != "osc" {
		t.Fatalf("setNotifications saved %q, want osc", saved.Notifications)
	}
	st.adjust(a, setBellOnAlert, 1)
	if !saved.BellOnAlert {
		t.Fatal("setBellOnAlert did not toggle true")
	}
}

func assertConfirmThemesContrast(t *testing.T) {
	t.Helper()
	palettes := []ship.Palette{
		{Name: "catppuccin", Bg: rgbC(0x1e1e2e), Surface: rgbC(0x181825), SurfaceHi: rgbC(0x313244), Border: rgbC(0x45475a), Focus: rgbC(0xfab387), Accent: rgbC(0x89b4fa), Text: rgbC(0xcdd6f4), Subtext: rgbC(0xbac2de), Muted: rgbC(0x6c7086), Green: rgbC(0xa6e3a1), Yellow: rgbC(0xf9e2af), Red: rgbC(0xf38ba8), Blue: rgbC(0x89b4fa)},
		{Name: "catppuccin_latte", Bg: rgbC(0xeff1f5), Surface: rgbC(0xe6e9ef), SurfaceHi: rgbC(0xdce0e8), Border: rgbC(0xbcc0cc), Focus: rgbC(0xfe640b), Accent: rgbC(0x1e66f5), Text: rgbC(0x4c4f69), Subtext: rgbC(0x5c5f77), Muted: rgbC(0x8c8fa1), Green: rgbC(0x40a02b), Yellow: rgbC(0xdf8e1d), Red: rgbC(0xd20f39), Blue: rgbC(0x1e66f5)},
		{Name: "tokyo_night", Bg: rgbC(0x1a1b26), Surface: rgbC(0x24283b), SurfaceHi: rgbC(0x2f3549), Border: rgbC(0x3b4261), Focus: rgbC(0xff9e64), Accent: rgbC(0x7aa2f7), Text: rgbC(0xc0caf5), Subtext: rgbC(0xa9b1d6), Muted: rgbC(0x565f89), Green: rgbC(0x9ece6a), Yellow: rgbC(0xe0af68), Red: rgbC(0xf7768e), Blue: rgbC(0x7aa2f7)},
		{Name: "tokyo_night_day", Bg: rgbC(0xe1e2e7), Surface: rgbC(0xd5d6db), SurfaceHi: rgbC(0xc8c9ce), Border: rgbC(0xa8aecb), Focus: rgbC(0xb15c00), Accent: rgbC(0x2e7de9), Text: rgbC(0x3760bf), Subtext: rgbC(0x6172b0), Muted: rgbC(0x848cb5), Green: rgbC(0x587539), Yellow: rgbC(0x8c6c3e), Red: rgbC(0xf52a65), Blue: rgbC(0x2e7de9)},
		{Name: "dracula", Bg: rgbC(0x282a36), Surface: rgbC(0x343746), SurfaceHi: rgbC(0x44475a), Border: rgbC(0x4f5266), Focus: rgbC(0xffb86c), Accent: rgbC(0xbd93f9), Text: rgbC(0xf8f8f2), Subtext: rgbC(0xd6d8e3), Muted: rgbC(0x6272a4), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x8be9fd)},
		{Name: "nord", Bg: rgbC(0x2e3440), Surface: rgbC(0x3b4252), SurfaceHi: rgbC(0x434c5e), Border: rgbC(0x4c566a), Focus: rgbC(0xd08770), Accent: rgbC(0x88c0d0), Text: rgbC(0xeceff4), Subtext: rgbC(0xd8dee9), Muted: rgbC(0x616e88), Green: rgbC(0xa3be8c), Yellow: rgbC(0xebcb8b), Red: rgbC(0xbf616a), Blue: rgbC(0x81a1c1)},
		{Name: "gruvbox", Bg: rgbC(0x282828), Surface: rgbC(0x32302f), SurfaceHi: rgbC(0x3c3836), Border: rgbC(0x504945), Focus: rgbC(0xfe8019), Accent: rgbC(0x83a598), Text: rgbC(0xebdbb2), Subtext: rgbC(0xd5c4a1), Muted: rgbC(0x928374), Green: rgbC(0xb8bb26), Yellow: rgbC(0xfabd2f), Red: rgbC(0xfb4934), Blue: rgbC(0x83a598)},
		{Name: "gruvbox_light", Bg: rgbC(0xfbf1c7), Surface: rgbC(0xf2e5bc), SurfaceHi: rgbC(0xebdbb2), Border: rgbC(0xd5c4a1), Focus: rgbC(0xaf3a03), Accent: rgbC(0x076678), Text: rgbC(0x3c3836), Subtext: rgbC(0x504945), Muted: rgbC(0x7c6f64), Green: rgbC(0x79740e), Yellow: rgbC(0xb57614), Red: rgbC(0x9d0006), Blue: rgbC(0x076678)},
		{Name: "one_dark", Bg: rgbC(0x282c34), Surface: rgbC(0x2c313c), SurfaceHi: rgbC(0x3e4451), Border: rgbC(0x4b5263), Focus: rgbC(0xd19a66), Accent: rgbC(0x61afef), Text: rgbC(0xabb2bf), Subtext: rgbC(0x9da5b4), Muted: rgbC(0x5c6370), Green: rgbC(0x98c379), Yellow: rgbC(0xe5c07b), Red: rgbC(0xe06c75), Blue: rgbC(0x61afef)},
		{Name: "solarized", Bg: rgbC(0x002b36), Surface: rgbC(0x073642), SurfaceHi: rgbC(0x0b4351), Border: rgbC(0x586e75), Focus: rgbC(0xcb4b16), Accent: rgbC(0x268bd2), Text: rgbC(0xeee8d5), Subtext: rgbC(0x93a1a1), Muted: rgbC(0x657b83), Green: rgbC(0x859900), Yellow: rgbC(0xb58900), Red: rgbC(0xdc322f), Blue: rgbC(0x268bd2)},
		{Name: "vantablack", Bg: rgbC(0x050505), Surface: rgbC(0x0c0c0c), SurfaceHi: rgbC(0x181818), Border: rgbC(0x2a2a2a), Focus: rgbC(0x5e9eff), Accent: rgbC(0x7ab4ff), Text: rgbC(0xe6e6e6), Subtext: rgbC(0x9e9e9e), Muted: rgbC(0x5c5c5c), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x7ab4ff)},
		{Name: "everforest", Bg: rgbC(0x2d353b), Surface: rgbC(0x343f44), SurfaceHi: rgbC(0x3d484d), Border: rgbC(0x4f585e), Focus: rgbC(0xe69875), Accent: rgbC(0x7fbbb3), Text: rgbC(0xd3c6aa), Subtext: rgbC(0x9da9a0), Muted: rgbC(0x7a8478), Green: rgbC(0xa7c080), Yellow: rgbC(0xdbbc7f), Red: rgbC(0xe67e80), Blue: rgbC(0x7fbbb3)},
		{Name: "rose_pine", Bg: rgbC(0x191724), Surface: rgbC(0x1f1d2e), SurfaceHi: rgbC(0x26233a), Border: rgbC(0x403d52), Focus: rgbC(0xebbcba), Accent: rgbC(0xc4a7e7), Text: rgbC(0xe0def4), Subtext: rgbC(0x908caa), Muted: rgbC(0x6e6a86), Green: rgbC(0x31748f), Yellow: rgbC(0xf6c177), Red: rgbC(0xeb6f92), Blue: rgbC(0x9ccfd8)},
	}
	for i := range palettes {
		pal := normalizePalette(&palettes[i])
		th := deriveTheme(&pal)
		mp := modalTextStyles(&pal, &th)
		if r := contrastRatio(mp.closeFg, mp.closeBg); r < 4.5 {
			t.Fatalf("theme %s close pill contrast %.2f < 4.5", pal.Name, r)
		}
		pole := rgbC(0xffffff)
		if th.isLight {
			pole = rgbC(0x11111b)
		}
		cancelBg := mp.inputBg
		cancelFg := ensureContrast(mp.inputFg, cancelBg, mp.primaryFg, pole, minModalTextContrast)
		if r := contrastRatio(cancelFg, cancelBg); r < 4.5 {
			t.Fatalf("theme %s Cancel button contrast %.2f < 4.5", pal.Name, r)
		}
		confirmBg := firstColor(pal.Red, mp.inputBg)
		confirmFg := confirmButtonFg(confirmBg)
		if r := contrastRatio(confirmFg, confirmBg); r < 4.5 {
			t.Fatalf("theme %s Confirm/y button contrast %.2f < 4.5", pal.Name, r)
		}
	}
}

func TestConfirmSmartShellScriptsAndCLIMobilePanelOpen(t *testing.T) {
	// Bare interactive/login shells close immediately under smart; script/command shells prompt.
	cases := []struct {
		name string
		argv []string
		want bool
	}{
		{"bare bash", []string{"bash"}, false},
		{"login -zsh", []string{"-zsh"}, false},
		{"bash -l", []string{"bash", "-l"}, false},
		{"bare fish", []string{"fish"}, false},
		{"bash script", []string{"bash", "deploy.sh"}, true},
		{"sh -c", []string{"sh", "-c", "sleep 60"}, true},
		{"bash -lc", []string{"bash", "-lc", "npm run dev"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &ship.LayoutDoc{Spaces: []ship.Space{{
				ID: "sp1", Name: "main",
				Tabs: []ship.Tab{
					{ID: "tb1", Name: "a", Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
					{ID: "tb2", Name: "b", Root: &ship.Node{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}}},
				},
			}}}
			terms := []ship.Terminal{
				{Address: "t1", State: "live", Argv: []string{"bash"}, Foreground: &ship.Foreground{Name: "bash", Argv: tc.argv}},
				{Address: "t2", State: "live", Argv: []string{"bash"}},
			}
			a := seedConfirmApp(t, "smart", terms, doc)
			a.input.requestCloseFocusedPane()
			got := len(a.input.modals) == 1 && a.input.modals[0].modal.ID() == modalConfirmID
			if got != tc.want {
				t.Fatalf("argv=%v prompted=%v, want %v", tc.argv, got, tc.want)
			}
		})
	}

	// CLI close_pane / close_tab on mobile with panel overlay open acts directly on the pane/tab.
	doc := &ship.LayoutDoc{Spaces: []ship.Space{{
		ID: "sp1", Name: "main",
		Tabs: []ship.Tab{
			{ID: "tb1", Name: "a", Root: &ship.Node{
				ID: "r1", Type: ship.NodeRow,
				Children: []*ship.Node{
					{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
					{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
				},
			}},
			{ID: "tb2", Name: "b", Root: &ship.Node{ID: "n3", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3"}}},
		},
	}}}
	terms := []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}},
		{Address: "t2", State: "live", Argv: []string{"bash"}},
		{Address: "t3", State: "live", Argv: []string{"bash"}},
	}
	a := seedConfirmApp(t, "always", terms, doc)
	a.cfg.LayoutMode = "mobile"
	a.panels.focus = panelFiles
	a.session.FocusTerminal("t1")
	if _, err := (controlOps{app: a}).execute(&ship.ControlRequest{Op: "do", Action: "close_pane"}); err != nil {
		t.Fatalf("CLI close_pane on mobile: %v", err)
	}
	md, _ := a.session.Doc("")
	if _, _, nd := md.Doc.FindTerminal("t1"); nd != nil {
		t.Fatal("CLI close_pane on mobile with panel open should close t1, not dismiss panel")
	}
	a.panels.focus = panelChanges
	if _, err := (controlOps{app: a}).execute(&ship.ControlRequest{Op: "do", Action: "close_tab"}); err != nil {
		t.Fatalf("CLI close_tab on mobile: %v", err)
	}
	md, _ = a.session.Doc("")
	if len(md.Doc.Spaces[0].Tabs) != 1 {
		t.Fatalf("CLI close_tab on mobile with panel open should close tab, got %d tabs", len(md.Doc.Spaces[0].Tabs))
	}
}

func TestConfirmSmartKeptIdleShell(t *testing.T) {
	mkDoc := func() *ship.LayoutDoc {
		return &ship.LayoutDoc{Spaces: []ship.Space{{
			ID: "sp1", Name: "main",
			Tabs: []ship.Tab{
				{ID: "tb1", Name: "a", Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
				{ID: "tb2", Name: "b", Root: &ship.Node{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}}},
			},
		}}}
	}

	// Live idle keep=true shell prompts under smart with "kept pane" summary.
	a := seedConfirmApp(t, "smart", []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"bash"}, Keep: true},
		{Address: "t2", State: "live", Argv: []string{"bash"}, Keep: false},
	}, mkDoc())
	a.session.FocusTerminal("t1")
	a.input.requestCloseFocusedPane()
	if len(a.input.modals) != 1 || a.input.modals[0].modal.ID() != modalConfirmID {
		t.Fatal("smart mode must prompt for live idle keep=true shell")
	}
	cm := a.input.modals[0].modal.(*confirmModal)
	if !strings.Contains(cm.summary, "kept pane") {
		t.Fatalf("expected kept pane summary, got %q", cm.summary)
	}
	cm.cancel()

	// Non-kept idle shell closes immediately under smart.
	a.session.FocusTerminal("t2")
	a.input.requestCloseFocusedPane()
	if len(a.input.modals) != 0 {
		t.Fatal("smart mode must not prompt for non-kept idle shell")
	}

	// Dead keep=true pane closes immediately under smart.
	a2 := seedConfirmApp(t, "smart", []ship.Terminal{
		{Address: "t1", State: "finished", Argv: []string{"bash"}, Keep: true},
		{Address: "t2", State: "live", Argv: []string{"bash"}},
	}, mkDoc())
	a2.session.FocusTerminal("t1")
	a2.input.requestCloseFocusedPane()
	if len(a2.input.modals) != 0 {
		t.Fatal("smart mode must not prompt for finished keep=true pane")
	}
}
