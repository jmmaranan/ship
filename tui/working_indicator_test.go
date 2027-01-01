package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestWorkingIndicatorAgentsOnlyAndTabBarWidthAndCloseHit(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = true
	cfg.ShowTabBar = true
	cfg.AnimateSpinner = true
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = 120, 32
	a.comp.scr.Resize(120, 32)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"bash"}, Status: &ship.Status{State: "working"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"claude"}, Status: &ship.Status{State: "idle"}},
		{Address: "t4", State: "live", Cwd: "/tmp", Argv: []string{"claude"}, Status: &ship.Status{State: "done"}},
		{Address: "t5", State: "finished", Cwd: "/tmp", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "agents", "/tmp", "tb1", "work", "t1")
	a.session.CreateTabWithID("", "sp1", "tb2", "shell", "t2")
	a.session.CreateSpaceWithIDs("", "sp2", "idle", "/tmp", "tb3", "idle", "t3")
	a.session.CreateTabWithID("", "sp2", "tb4", "done", "t4")
	a.session.CreateTabWithID("", "sp2", "tb5", "dead", "t5")
	a.session.SelectSpace("", "sp1")
	a.panels.spaces.spaceExpanded[spacesSpaceKey("", "sp1")] = true

	// Only live working coding agent t1 triggers space/tab indicators.
	md, _ := a.session.Doc("")
	if !spaceHasWorkingAgent(a.session, "", &md.Doc.Spaces[0]) {
		t.Fatal("sp1 should report working agent")
	}
	if !tabHasWorkingAgent(a.session, "", &md.Doc.Spaces[0].Tabs[0]) {
		t.Fatal("tb1 should report working agent")
	}
	if tabHasWorkingAgent(a.session, "", &md.Doc.Spaces[0].Tabs[1]) {
		t.Fatal("plain bash shell tb2 must NOT report working agent")
	}
	if spaceHasWorkingAgent(a.session, "", &md.Doc.Spaces[1]) {
		t.Fatal("sp2 (idle/done/finished) must NOT report working agent")
	}

	// measureTabs adds +2 cols for working tab.
	items, _ := a.comp.measureTabs("", md.Doc.Spaces[0].Tabs, "tb1")
	wantActiveW := len([]rune(items[0].label)) + 5 + 2
	if !items[0].working || items[0].width != wantActiveW {
		t.Fatalf("tb1 measure = %+v, want working=true width=%d", items[0], wantActiveW)
	}
	if items[1].working {
		t.Fatalf("tb2 measure should not be working: %+v", items[1])
	}

	// icon_style=off still shows spinner; animate_spinner=false freezes on spinnerFrames[0].
	a.cfg.IconStyle = iconStyleOff
	a.cfg.AnimateSpinner = false
	a.panels.spinnerFrame = 4
	a.comp.renderFrame()
	scrTxt := dumpScreen(a.comp.scr)
	if !strings.Contains(scrTxt, spinnerFrames[0]) {
		t.Fatalf("expected frozen spinner %q with icon_style=off:\n%s", spinnerFrames[0], scrTxt)
	}

	// animate_spinner=true advances glyph with spinnerFrame.
	a.cfg.AnimateSpinner = true
	a.panels.spinnerFrame = 3
	a.comp.renderFrame()
	scrTxt2 := dumpScreen(a.comp.scr)
	if !strings.Contains(scrTxt2, spinnerFrames[3]) {
		t.Fatalf("expected animated spinner %q:\n%s", spinnerFrames[3], scrTxt2)
	}

	// Active working tab "×" click hitbox still closes tb1 cleanly.
	lines := strings.Split(scrTxt2, "\n")
	if len(lines) < 2 {
		t.Fatal("missing tabBar row")
	}
	idx := strings.Index(lines[1], "×")
	if idx < 0 {
		t.Fatalf("missing active tab close glyph on row 1: %q", lines[1])
	}
	closeX := len([]rune(lines[1][:idx]))
	a.input.handleMouseClick(uv.MouseClickEvent{X: closeX, Y: 1, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || a.input.modals[0].modal.ID() != modalConfirmID {
		t.Fatalf("clicking × on working active tab should open confirm modal, got %+v", a.input.modals)
	}
}

func TestWorkingSpinnerContrastAll13Themes(t *testing.T) {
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
		for _, bg := range []uvColor{th.RailBg, th.ActiveRowBg, th.CursorRowBg, th.BarBg} {
			fg := workingSpinnerFg(&pal, &th, bg)
			if r := contrastRatio(fg, bg); r < 4.5 {
				t.Fatalf("theme %s spinner contrast %.2f < 4.5", pal.Name, r)
			}
		}
		if r := contrastRatio(contrastInk(pal.Focus), pal.Focus); r < 4.5 {
			t.Fatalf("theme %s active tab spinner contrast %.2f < 4.5", pal.Name, r)
		}
	}
}
