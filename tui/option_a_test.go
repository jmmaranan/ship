package tui

import (
	"image/color"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func dumpBuf(buf *uv.ScreenBuffer) string {
	var b strings.Builder
	for y := 0; y < buf.Height(); y++ {
		for x := 0; x < buf.Width(); x++ {
			c := buf.CellAt(x, y)
			if c == nil || c.IsZero() {
				b.WriteByte(' ')
				continue
			}
			if c.Width == 0 {
				continue
			}
			b.WriteString(c.Content)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func newTestAppInternal(t *testing.T, cfg ship.Config) *App { //nolint:gocritic // hugeParam: test helper matches config value passing
	t.Helper()
	scr := uv.NewTerminalScreen(&strings.Builder{}, uv.Environ{"TERM=xterm-256color"})
	a, err := New(Options{
		Client:  &noopCoreClient{},
		Config:  cfg,
		Backend: &stubBackend{scr: scr},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.comp.width = 100
	a.comp.height = 24
	return a
}

type noopCoreClient struct{ ship.CoreClient }

type stubBackend struct{ scr *uv.TerminalScreen }

func (b *stubBackend) Screen() *uv.TerminalScreen       { return b.scr }
func (b *stubBackend) Events() <-chan uv.Event          { return nil }
func (b *stubBackend) GetWinsize() (*uv.Winsize, error) { return &uv.Winsize{Col: 100, Row: 24}, nil }
func (b *stubBackend) Start() error                     { return nil }
func (b *stubBackend) Stop() error                      { return nil }

func TestOptionADeriveThemeDarkAndLight(t *testing.T) {
	darkPal := normalizePalette(&ship.Palette{
		Name:   "dark",
		Bg:     color.RGBA{R: 0x1e, G: 0x1e, B: 0x2e, A: 0xff},
		Border: color.RGBA{R: 0x45, G: 0x47, B: 0x5a, A: 0xff},
		Focus:  color.RGBA{R: 0xfa, G: 0xb3, B: 0x87, A: 0xff},
		Accent: color.RGBA{R: 0x89, G: 0xb4, B: 0xfa, A: 0xff},
		Text:   color.RGBA{R: 0xcd, G: 0xd6, B: 0xf4, A: 0xff},
	})
	dt := deriveTheme(&darkPal)
	if dt.isLight {
		t.Fatal("dark palette misclassified as light")
	}
	if luminance(dt.BarBg) >= luminance(dt.RailBg) || luminance(dt.RailBg) >= luminance(dt.CanvasBg) {
		t.Fatalf("expected dark elevation BarBg < RailBg < CanvasBg, got %.1f %.1f %.1f", luminance(dt.BarBg), luminance(dt.RailBg), luminance(dt.CanvasBg))
	}

	lightPal := normalizePalette(&ship.Palette{
		Name:   "light",
		Bg:     color.RGBA{R: 0xef, G: 0xf1, B: 0xf5, A: 0xff},
		Border: color.RGBA{R: 0xbc, G: 0xc0, B: 0xcc, A: 0xff},
		Focus:  color.RGBA{R: 0xfe, G: 0x64, B: 0x0b, A: 0xff},
		Accent: color.RGBA{R: 0x1e, G: 0x66, B: 0xf5, A: 0xff},
		Text:   color.RGBA{R: 0x4c, G: 0x4f, B: 0x69, A: 0xff},
	})
	lt := deriveTheme(&lightPal)
	if !lt.isLight {
		t.Fatal("light palette misclassified as dark")
	}
	if luminance(lt.BarBg) >= luminance(lt.CanvasBg) {
		t.Fatalf("expected light BarBg darker than CanvasBg, got %.1f vs %.1f", luminance(lt.BarBg), luminance(lt.CanvasBg))
	}
}

func TestOptionAProgramIdentityAndIconStyles(t *testing.T) {
	pal := normalizePalette(&ship.Palette{})
	th := deriveTheme(&pal)
	cases := []struct {
		argv    []string
		wantUni string
		wantNrd string
		wantNm  string
	}{
		{[]string{"claude"}, "✦", "\uf0e7", "claude"},
		{[]string{"agy"}, "◈", "\uf135", "agy"},
		{[]string{"codex"}, "⬢", "\uf121", "codex"},
		{[]string{"gemini"}, "❖", "\uf005", "gemini"},
		{[]string{"nvim"}, "✎", "\ue62b", "nvim"},
		{[]string{"-zsh"}, "❯", "\uf120", "zsh"},
	}
	for _, tc := range cases {
		term := &ship.Terminal{Address: "t1", Argv: tc.argv}
		uni, _, name := detectProgram(term, iconStyleUnicode, &th, &pal)
		if uni != tc.wantUni || name != tc.wantNm {
			t.Fatalf("%v unicode = (%q, %q), want (%q, %q)", tc.argv, uni, name, tc.wantUni, tc.wantNm)
		}
		nrd, _, _ := detectProgram(term, iconStyleNerd, &th, &pal)
		if nrd != tc.wantNrd {
			t.Fatalf("%v nerd = %q, want %q", tc.argv, nrd, tc.wantNrd)
		}
		off, _, _ := detectProgram(term, iconStyleOff, &th, &pal)
		if off != "" {
			t.Fatalf("%v off = %q, want empty", tc.argv, off)
		}
	}
}

func assertPillCaps(t *testing.T, style, line string) {
	t.Helper()
	switch style {
	case pillStyleTonal:
		if !strings.Contains(line, "▐") || !strings.Contains(line, "▌") {
			t.Fatalf("tonal pill missing ▐/▌ caps in %q", line)
		}
	case pillStyleNerd:
		if !strings.Contains(line, "\ue0b6") || !strings.Contains(line, "\ue0b4") {
			t.Fatalf("nerd pill missing powerline caps in %q", line)
		}
	case pillStylePlain:
		if strings.Contains(line, "▐") || strings.Contains(line, "\ue0b6") {
			t.Fatalf("plain pill should not emit end caps in %q", line)
		}
	}
}

func TestOptionABoxedSegmentedTabsAndClickableBlockedBadge(t *testing.T) {
	cfg := ship.DefaultConfig()
	for _, style := range []string{pillStyleTonal, pillStyleNerd, pillStylePlain} {
		cfg.PillStyle = style
		a := newTestAppInternal(t, cfg)
		a.session.ApplyInitial(0, []ship.Terminal{
			{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "blocked"}},
			{Address: "t2", State: "live", Argv: []string{"nvim"}},
		})
		a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
		a.session.CreateTabWithID("", "sp1", "tb2", "api", "t2")
		a.session.SelectTab("", "sp1", "tb1")

		buf := uv.NewScreenBuffer(100, 3)
		var hits HitMap
		a.comp.drawTabBar(&buf, uv.Rect(0, 0, 100, 3), &hits)
		topLine := lineText(&buf, 0)
		midLine := lineText(&buf, 1)
		botLine := lineText(&buf, 2)
		if strings.Contains(topLine, "┬") || strings.Contains(botLine, "┴") {
			t.Fatalf("style %s: boxed tab bar must omit ┬/┴ toggle joints:\n%s\n%s", style, topLine, botLine)
		}
		if !strings.Contains(midLine, "claude") || !strings.Contains(midLine, "api") || !strings.Contains(midLine, "×") {
			t.Fatalf("style %s: unexpected tab bar %q", style, midLine)
		}
		if strings.Contains(midLine, "! 1") {
			t.Fatalf("style %s: TabBar must not pop up right-hand triage badge: %q", style, midLine)
		}

		// StatusBar shows the '! 1' triage badge respecting PillStyle, and clicking it jumps to t1.
		sbBuf := uv.NewScreenBuffer(100, 1)
		var sbHits HitMap
		a.comp.drawStatusBar(&sbBuf, uv.Rect(0, 0, 100, 1), &sbHits)
		sbLine := lineText(&sbBuf, 0)
		if !strings.Contains(sbLine, "! 1") {
			t.Fatalf("style %s: status bar missing '! 1': %q", style, sbLine)
		}
		assertPillCaps(t, style, sbLine)

		a.session.SelectTab("", "sp1", "tb2")
		idx := strings.Index(sbLine, "! 1")
		sbHits.dispatchClick(len([]rune(sbLine[:idx])), 0)
		if got := a.session.ActiveTerminalAddr(); got != "t1" {
			t.Fatalf("style %s: clicking '! 1' focused %q, want t1", style, got)
		}
	}
}

func TestOptionABentoLayoutSplitAndCards(t *testing.T) {
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"nvim"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")

	full := uv.Rect(0, 0, 100, 24)
	layout := computeBentoLayout(full, true, 26, false, 28, true)
	if layout.tabBar.Dy() != 3 || layout.bottom.Dy() != 1 || layout.side.Dx() != 26 || layout.sideGap.Dx() != 1 {
		t.Fatalf("unexpected bento layout: %+v", layout)
	}
	card, inner := paneCardInner(layout.panes, false)
	if card != layout.panes || inner.Dx() != card.Dx()-2 || inner.Dy() != card.Dy()-2 {
		t.Fatalf("single-pane card must reserve 1-cell border all around: card=%v inner=%v", card, inner)
	}

	// Hide status bar when StatusBar == false or compact viewport (< 12 rows).
	noBot := computeBentoLayout(full, true, 26, false, 28, false)
	if !noBot.bottom.Empty() {
		t.Fatalf("StatusBar:false must return empty bottom rect, got %v", noBot.bottom)
	}
	shortBot := computeBentoLayout(uv.Rect(0, 0, 100, 10), true, 26, false, 28, true)
	if !shortBot.bottom.Empty() {
		t.Fatalf("compact height<12 must hide bottom status bar, got %v", shortBot.bottom)
	}

	// Split into 2 horizontal cards: both draw 4-sided rounded boxes with terminal IDs.
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")
	buf := uv.NewScreenBuffer(100, 24)
	var hits HitMap
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &hits)
	a.comp.drawTabBar(&buf, layout.tabBar, &hits)
	a.comp.drawPaneLayer(&buf, layout.panes, &hits)

	txt := dumpBuf(&buf)
	for _, want := range []string{"SPACES", "HERD", "t1", "t2", "╭", "╮", "╰", "╯"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("expected %q in Bento layout:\n%s", want, txt)
		}
	}
}

func TestOptionAContextualStatusBarModesAndReloadConfig(t *testing.T) {
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}}})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")

	area := uv.Rect(0, 0, 100, 1)
	check := func(setup func(), want string) {
		t.Helper()
		a.input.prefixArmed, a.input.resizeMode, a.input.scrollMode, a.panels.focus = false, false, false, panelNone
		setup()
		buf := uv.NewScreenBuffer(100, 1)
		var hits HitMap
		a.comp.drawStatusBar(&buf, area, &hits)
		got := dumpBuf(&buf)
		if !strings.Contains(got, want) {
			t.Fatalf("status bar missing %q in %q", want, got)
		}
	}
	check(func() {}, "◆ ship")
	check(func() {}, "^B prefix")
	check(func() { a.input.prefixArmed = true }, "PREFIX")
	check(func() { a.input.resizeMode = true }, "RESIZE")
	check(func() { a.input.scrollMode = true }, "SCROLL")
	check(func() { a.panels.focus = panelSpaces }, "SPACES")
	check(func() { a.panels.focus = panelHerd }, "HERD")
	check(func() { a.panels.focus = panelFiles }, "FILES")
	check(func() { a.panels.focus = panelChanges }, "CHANGES")

	// Live applyConfig updates IconStyle, PillStyle, StatusBar, and theme cleanly.
	cfg2 := ship.DefaultConfig()
	cfg2.IconStyle = iconStyleNerd
	cfg2.PillStyle = pillStyleNerd
	cfg2.StatusBar = false
	pal2 := normalizePalette(&ship.Palette{Bg: color.RGBA{R: 0xef, G: 0xf1, B: 0xf5, A: 0xff}})
	a.applyConfig(&cfg2, &pal2)
	if !a.theme.isLight || a.cfg.PillStyle != pillStyleNerd || a.cfg.IconStyle != iconStyleNerd || a.cfg.StatusBar {
		t.Fatalf("applyConfig did not update Option A visual config/theme: light=%v cfg=%+v", a.theme.isLight, a.cfg)
	}
}
