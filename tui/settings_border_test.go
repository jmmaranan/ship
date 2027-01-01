package tui

import (
	"context"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func seed010App(t *testing.T, cfg *ship.Config) *App {
	t.Helper()
	a := newTestAppInternal(t, *cfg)
	a.comp.width, a.comp.height = 120, 32
	a.comp.scr.Resize(120, 32)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "main", "/tmp", "tb1", "1", "t1")
	a.comp.renderFrame()
	return a
}

func TestBorderStyleRoundedSquareNonePreservesInnerGeometry(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = true
	cfg.StatusBar = true
	cfg.ShowTabBar = true
	cfg.BorderStyle = borderStyleRounded
	a := seed010App(t, &cfg)
	baseLayout := a.currentBentoLayout()

	// Rounded renders ╭╮╰╯.
	roundedScreen := dumpScreen(a.comp.scr)
	if !strings.ContainsRune(roundedScreen, '╭') || !strings.ContainsRune(roundedScreen, '╯') {
		t.Fatalf("expected rounded corners in screen:\n%s", roundedScreen)
	}

	// Square renders ┌┐└┘ with identical layout geometry.
	next := a.cfg.Clone()
	next.BorderStyle = borderStyleSquare
	pal := a.pal
	a.applyConfig(&next, &pal)
	a.comp.renderFrame()
	squareScreen := dumpScreen(a.comp.scr)
	if !strings.ContainsRune(squareScreen, '┌') || !strings.ContainsRune(squareScreen, '┘') {
		t.Fatalf("expected square corners in screen:\n%s", squareScreen)
	}
	if strings.ContainsRune(squareScreen, '╭') || strings.ContainsRune(squareScreen, '╯') {
		t.Fatalf("unexpected rounded corners in square mode:\n%s", squareScreen)
	}
	if a.currentBentoLayout() != baseLayout {
		t.Fatal("layout changed when switching border_style to square")
	}

	// None omits corner glyphs while keeping identical layout geometry.
	next.BorderStyle = borderStyleNone
	a.applyConfig(&next, &pal)
	a.comp.renderFrame()
	noneScreen := dumpScreen(a.comp.scr)
	for _, corner := range []rune{'╭', '╮', '╰', '╯', '┌', '┐', '└', '┘'} {
		if strings.ContainsRune(noneScreen, corner) {
			t.Fatalf("unexpected corner %q in border_style=none:\n%s", corner, noneScreen)
		}
	}
	if a.currentBentoLayout() != baseLayout {
		t.Fatal("layout changed when switching border_style to none")
	}
}

func TestShowTabBarFalseReclaimsRowsAndDrawerWidthAndKeep(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.ShowTabBar = false
	cfg.DrawerWidth = 36
	cfg.ToastDurationMs = 1500
	cfg.KeepTerminals = true
	a := seed010App(t, &cfg)

	layout := a.currentBentoLayout()
	if !layout.tabBar.Empty() {
		t.Fatalf("expected empty tabBar when show_tab_bar=false, got %v", layout.tabBar)
	}
	if layout.panes.Min.Y != 0 {
		t.Fatalf("expected panes to reclaim top rows, got Min.Y=%d", layout.panes.Min.Y)
	}
	if a.panels.drawerWidth != 36 {
		t.Fatalf("drawerWidth = %d, want 36", a.panels.drawerWidth)
	}

	// Mobile also reclaims tabBar rows when show_tab_bar=false.
	mCfg := cfg.Clone()
	mCfg.LayoutMode = "mobile"
	mLayout := computeLayoutWithViewer(uv.Rect(0, 0, 50, 24), &mCfg, false, 28, false)
	if !mLayout.tabBar.Empty() || mLayout.panes.Min.Y != 0 {
		t.Fatalf("mobile show_tab_bar=false should reclaim rows: tabBar=%v panes=%v", mLayout.tabBar, mLayout.panes)
	}

	// Settings updates drawerWidth live and cycles all 6 new settings.
	var saved ship.Config
	a.opts.OnSaveConfig = func(c ship.Config) error { saved = c; return nil }
	st := &hubSettingsTab{}
	st.init(a)
	st.adjust(a, setBorderStyle, 1)
	if saved.BorderStyle != borderStyleSquare {
		t.Fatalf("setBorderStyle saved %q, want square", saved.BorderStyle)
	}
	st.adjust(a, setFocusColor, 1)
	if saved.FocusColor != "peach" {
		t.Fatalf("setFocusColor saved %q, want peach", saved.FocusColor)
	}
	st.adjust(a, setShowTabBar, 1)
	if !saved.ShowTabBar {
		t.Fatal("setShowTabBar did not toggle true")
	}
	st.adjust(a, setDrawerWidth, 1)
	if saved.DrawerWidth != 38 || a.panels.drawerWidth != 38 {
		t.Fatalf("setDrawerWidth saved=%d panel=%d, want 38", saved.DrawerWidth, a.panels.drawerWidth)
	}
	st.adjust(a, setToastDuration, 1)
	if saved.ToastDurationMs != 2500 {
		t.Fatalf("setToastDuration saved %d, want 2500", saved.ToastDurationMs)
	}
	st.adjust(a, setKeepTerminals, 1)
	if saved.KeepTerminals {
		t.Fatal("setKeepTerminals did not toggle false")
	}

	// Dynamic theme label shows resolved palette name.
	if got := formatThemeValue("omarchy", "tokyo-night"); got != "omarchy (tokyo-night)" {
		t.Fatalf("formatThemeValue = %q, want omarchy (tokyo-night)", got)
	}

	// Restoring focus_color="theme" after unrelated setting toggle restores exact BaseFocus (even with ResolveTheme==nil).
	origFocus := a.theme.BaseFocus
	a.opts.ResolveTheme = nil
	st.adjust(a, setFocusColor, 1) // peach
	st.adjust(a, setBorderStyle, 1)
	st.adjust(a, setFocusColor, -1) // back to theme
	if !sameColor(a.pal.Focus, origFocus) {
		t.Fatalf("focus_color round-trip did not restore BaseFocus: got=%v want=%v", a.pal.Focus, origFocus)
	}
	_ = context.Background()
}

func TestFocusColorOverridesAndContrastAll13Themes(t *testing.T) {
	lightAndDark := []ship.Palette{
		{Name: "catppuccin", Bg: rgbC(0x1e1e2e), Surface: rgbC(0x181825), SurfaceHi: rgbC(0x313244), Border: rgbC(0x45475a), Focus: rgbC(0xfab387), Accent: rgbC(0x89b4fa), Text: rgbC(0xcdd6f4), Subtext: rgbC(0xbac2de), Muted: rgbC(0x6c7086), Green: rgbC(0xa6e3a1), Yellow: rgbC(0xf9e2af), Red: rgbC(0xf38ba8), Blue: rgbC(0x89b4fa)},
		{Name: "catppuccin_latte", Bg: rgbC(0xeff1f5), Surface: rgbC(0xe6e9ef), SurfaceHi: rgbC(0xdce0e8), Border: rgbC(0xbcc0cc), Focus: rgbC(0xfe640b), Accent: rgbC(0x1e66f5), Text: rgbC(0x4c4f69), Subtext: rgbC(0x5c5f77), Muted: rgbC(0x8c8fa1), Green: rgbC(0x40a02b), Yellow: rgbC(0xdf8e1d), Red: rgbC(0xd20f39), Blue: rgbC(0x1e66f5)},
		{Name: "tokyo_night_day", Bg: rgbC(0xe1e2e7), Surface: rgbC(0xd5d6db), SurfaceHi: rgbC(0xc8c9ce), Border: rgbC(0xa8aecb), Focus: rgbC(0xb15c00), Accent: rgbC(0x2e7de9), Text: rgbC(0x3760bf), Subtext: rgbC(0x6172b0), Muted: rgbC(0x848cb5), Green: rgbC(0x587539), Yellow: rgbC(0x8c6c3e), Red: rgbC(0xf52a65), Blue: rgbC(0x2e7de9)},
		{Name: "gruvbox_light", Bg: rgbC(0xfbf1c7), Surface: rgbC(0xf2e5bc), SurfaceHi: rgbC(0xebdbb2), Border: rgbC(0xd5c4a1), Focus: rgbC(0xaf3a03), Accent: rgbC(0x076678), Text: rgbC(0x3c3836), Subtext: rgbC(0x504945), Muted: rgbC(0x7c6f64), Green: rgbC(0x79740e), Yellow: rgbC(0xb57614), Red: rgbC(0x9d0006), Blue: rgbC(0x076678)},
	}
	for i := range lightAndDark {
		base := normalizePalette(&lightAndDark[i])
		assertFocusPresetsForPalette(t, &base)
	}
}

func assertFocusPresetsForPalette(t *testing.T, base *ship.Palette) {
	t.Helper()
	for _, fc := range append(append([]string(nil), focusColorOptions...), "#11aa77") {
		p := *base
		applyFocusColorOverride(&p, fc)
		if fc == "accent" && base.Name == "catppuccin" && !sameColor(p.Focus, p.Accent) {
			t.Fatalf("focus_color=accent did not copy pal.Accent")
		}
		if fc == "#11aa77" && base.Name == "catppuccin" && !sameColor(p.Focus, rgbC(0x11aa77)) {
			t.Fatalf("focus_color=#11aa77 did not parse hex")
		}
		assertFocusContrastFloors(t, base.Name, fc, &p)
	}
}

func assertFocusContrastFloors(t *testing.T, name, fc string, p *ship.Palette) {
	t.Helper()
	th := deriveTheme(p)
	if fc != "theme" {
		if r := contrastRatio(p.Focus, p.Bg); r < 3.0 {
			t.Fatalf("theme %s focus_color=%s border contrast %.2f < 3.0", name, fc, r)
		}
		if r := contrastRatio(p.Focus, th.RailBg); r < 3.0 {
			t.Fatalf("theme %s focus_color=%s rail border contrast %.2f < 3.0", name, fc, r)
		}
	}
	for _, chk := range []struct {
		label string
		fg    uvColor
		bg    uvColor
	}{
		{"canvas header", focusTextFg(p.Focus, th.CanvasBg, p.Text), th.CanvasBg},
		{"rail header", focusTextFg(p.Focus, th.RailBg, p.Text), th.RailBg},
		{"statusbar key", focusTextFg(p.Focus, th.BarBg, p.Text), th.BarBg},
		{"active pill", modePillFg(p.Focus), p.Focus},
		{"cursor row text", cursorTextFg(p.Text, th.CursorRowBg), th.CursorRowBg},
	} {
		if r := contrastRatio(chk.fg, chk.bg); r < 4.5 {
			t.Fatalf("theme %s focus_color=%s %s contrast %.2f < 4.5", name, fc, chk.label, r)
		}
	}
	mp := modalTextStyles(p, &th)
	if r := contrastRatio(mp.activeFg, mp.activeBg); r < 4.5 {
		t.Fatalf("theme %s focus_color=%s activeFg contrast %.2f < 4.5", name, fc, r)
	}
	if r := contrastRatio(mp.cursorFg, mp.cursorBg); r < 4.5 {
		t.Fatalf("theme %s focus_color=%s modal cursorFg contrast %.2f < 4.5", name, fc, r)
	}
}

func TestKeepTerminalsCleanExitAutoClosesAndCrashStaysMounted(t *testing.T) {
	exited := "exited"
	signaled := "signaled"
	zero, one := int32(0), int32(1)
	sigTerm := int32(15)

	cleanKept := &ship.Terminal{State: "finished", Argv: []string{"bash"}, Keep: true, Reason: &exited, ExitCode: &zero}
	if !shouldAutoCloseFinished(cleanKept) {
		t.Fatal("clean exit 0 on kept interactive shell must auto-close")
	}
	nonzeroKept := &ship.Terminal{State: "finished", Argv: []string{"bash"}, Keep: true, Reason: &exited, ExitCode: &one}
	if !shouldAutoCloseFinished(nonzeroKept) {
		t.Fatal("interactive kept shell exiting after failed command (Ctrl+D) must auto-close")
	}
	sigKept := &ship.Terminal{State: "finished", Argv: []string{"bash"}, Keep: true, Reason: &signaled, Signal: &sigTerm}
	if shouldAutoCloseFinished(sigKept) {
		t.Fatal("signaled kept shell must stay mounted")
	}
	nonShellKept := &ship.Terminal{State: "finished", Argv: []string{"nvim"}, Keep: true, Reason: &exited, ExitCode: &zero}
	if shouldAutoCloseFinished(nonShellKept) {
		t.Fatal("non-shell kept terminal must stay mounted")
	}
}
