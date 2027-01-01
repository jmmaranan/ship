package tui

import (
	"image/color"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestOptionAR2V1ForegroundAndWholeTokenDetection(t *testing.T) {
	pal := normalizePalette(&ship.Palette{})
	th := deriveTheme(&pal)

	// Foreground process overrides outer bash shell.
	fgTerm := &ship.Terminal{
		Address:    "t1",
		Argv:       []string{"-bash"},
		Foreground: &ship.Foreground{Name: "claude", Argv: []string{"claude"}},
	}
	icon, _, name := detectProgram(fgTerm, iconStyleUnicode, &th, &pal)
	if icon != "✦" || name != progClaude {
		t.Fatalf("foreground claude in bash = (%q, %q), want (✦, claude)", icon, name)
	}

	// Substring traps must NOT false-match amp or tig.
	for _, title := range []string{"~/workspace/example-app", "investigate-crash"} {
		shell := &ship.Terminal{Address: "t2", Argv: []string{"bash"}, Title: title}
		ic, _, nm := detectProgram(shell, iconStyleUnicode, &th, &pal)
		if ic != "❯" || nm != "bash" {
			t.Fatalf("title %q falsely matched (%q, %q), want (❯, bash)", title, ic, nm)
		}
	}
	// Exact hyphenated pair claude-code still matches.
	cc := &ship.Terminal{Address: "t3", Argv: []string{"bash"}, Title: "running claude-code session"}
	if ic, _, nm := detectProgram(cc, iconStyleUnicode, &th, &pal); ic != "✦" || nm != progClaude {
		t.Fatalf("claude-code title = (%q, %q), want (✦, claude)", ic, nm)
	}
}

func TestOptionAR2V2AndS2SlidingTabWindowAndAllDigitNames(t *testing.T) {
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	var terms []ship.Terminal
	for i := 1; i <= 9; i++ {
		terms = append(terms, ship.Terminal{
			Address: "t" + string(rune('0'+i)),
			State:   "live",
			Argv:    []string{"claude"},
		})
	}
	a.session.ApplyInitial(0, terms)
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "2", "t1")
	for i := 2; i <= 9; i++ {
		a.session.CreateTabWithID("", "sp1", "tb"+string(rune('0'+i)), string(rune('0'+i)), "t"+string(rune('0'+i)))
	}
	// S2: all-digit tab name "2" at index 0 resolves to "claude".
	a.session.SelectTab("", "sp1", "tb1")
	buf := uv.NewScreenBuffer(80, 3)
	var hits HitMap
	a.comp.drawTabBar(&buf, uv.Rect(0, 0, 80, 3), &hits)
	if line := lineText(&buf, 1); !strings.Contains(line, "1:claude") {
		t.Fatalf("S2: all-digit tab name '2' at idx 0 did not resolve to '1:claude': %q", line)
	}

	// V2: with tab 9 active at 60 cols, both active tab ('×') AND '+' remain visible with left overflow '‹'.
	a.session.SelectTab("", "sp1", "tb9")
	buf = uv.NewScreenBuffer(60, 3)
	hits.Reset()
	a.comp.drawTabBar(&buf, uv.Rect(0, 0, 60, 3), &hits)
	line := lineText(&buf, 1)
	if !strings.Contains(line, "claude") || !strings.Contains(line, "×") {
		t.Fatalf("V2: active tab 9 clipped off-screen at 60 cols: %q", line)
	}
	if !strings.Contains(line, "+") {
		t.Fatalf("V2: '+' new-tab button clipped off-screen at 60 cols: %q", line)
	}
	if !strings.Contains(line, " < ") {
		t.Fatalf("V2: expected left overflow marker '< ': %q", line)
	}
}

func TestOptionAR2BentoCardsAndSeamDrags(t *testing.T) {
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	name1, name2 := "ship-dev", "ship-cli"
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", Name: &name1, State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
		{Address: "t2", Name: &name2, State: "live", Cwd: "/tmp", Argv: []string{"agy"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")

	full := uv.Rect(0, 0, 100, 24)
	layout := computeBentoLayout(full, true, 26, false, 28, true)
	buf := uv.NewScreenBuffer(100, 24)
	var hits HitMap
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &hits)
	a.comp.drawTabBar(&buf, layout.tabBar, &hits)
	a.comp.drawPaneLayer(&buf, layout.panes, &hits)

	// Side-by-side 4-sided rounded cards keep continuous top borders and inward titles.
	topCardLine := lineText(&buf, layout.panes.Min.Y)
	if !strings.Contains(topCardLine, "╮╭") {
		t.Fatalf("expected touching continuous top borders on card top row: %q", topCardLine)
	}
	titleCardLine := lineText(&buf, layout.panes.Min.Y+1)
	for _, want := range []string{"ship-dev", "t1", "ship-cli", "t2"} {
		if !strings.Contains(titleCardLine, want) {
			t.Fatalf("expected %q on inward card title row: %q", want, titleCardLine)
		}
	}

	// Vertical seam drag resizes the horizontal split.
	tiles, divs := a.session.SolveActiveTabSeam(toShipRect(layout.panes))
	if len(divs) != 1 || divs[0].Rect.W != 2 {
		t.Fatalf("expected 2-col vertical seam divider, got %+v", divs)
	}
	origW := tiles[0].Rect.W
	mv, _, ok := hits.dispatchDragStart(divs[0].Rect.X, divs[0].Rect.Y+2)
	if !ok || mv == nil {
		t.Fatal("vertical seam drag did not start")
	}
	mv(divs[0].Rect.X+4, divs[0].Rect.Y+2)
	tilesAfter, _ := a.session.SolveActiveTabSeam(toShipRect(layout.panes))
	if tilesAfter[0].Rect.W == origW {
		t.Fatalf("vertical seam drag did not resize left pane (stayed %d)", origW)
	}

	// Top/bottom split: pressing on lower card top border focuses t2 AND resizes vertically.
	a2 := newTestAppInternal(t, cfg)
	a2.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
	})
	a2.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")
	_, _ = a2.session.SplitFocused(ship.NodeColumn, "t2")
	a2.session.FocusTerminal("t1")

	buf2 := uv.NewScreenBuffer(100, 24)
	var hits2 HitMap
	a2.comp.drawPaneLayer(&buf2, layout.panes, &hits2)
	tiles2, divs2 := a2.session.SolveActiveTabSeam(toShipRect(layout.panes))
	if len(divs2) != 1 || divs2[0].Rect.H != 2 {
		t.Fatalf("expected 2-row horizontal seam divider, got %+v", divs2)
	}
	origH := tiles2[0].Rect.H
	lowerTopY := divs2[0].Rect.Y + 1
	mv2, _, ok2 := hits2.dispatchDragStart(layout.panes.Min.X+4, lowerTopY)
	if !ok2 || mv2 == nil {
		t.Fatal("horizontal seam drag on lower card top border did not start")
	}
	if got := a2.session.ActiveTerminalAddr(); got != "t2" {
		t.Fatalf("pressing lower card top border focused %q, want t2", got)
	}
	mv2(layout.panes.Min.X+4, lowerTopY+2)
	tiles2After, _ := a2.session.SolveActiveTabSeam(toShipRect(layout.panes))
	if tiles2After[0].Rect.H == origH {
		t.Fatalf("horizontal seam drag did not resize top pane (stayed %d)", origH)
	}
}

func lineText(buf *uv.ScreenBuffer, y int) string {
	var b strings.Builder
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
	return b.String()
}

func TestOptionAR2V4V5StatusBarBindingsAndNarrowSidebar(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+e", Action: "split_right"},
		{Key: "prefix+c", Action: "new_tab"},
		{Key: "prefix+q", Action: "detach"},
		{Key: "prefix+w", Action: "toggle_sidebar"},
		{Key: "prefix+z", Action: "toggle_zoom"},
	}
	a := newTestAppInternal(t, cfg)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")

	a.input.prefixArmed = true
	buf := uv.NewScreenBuffer(120, 1)
	var hits HitMap
	a.comp.drawStatusBar(&buf, uv.Rect(0, 0, 120, 1), &hits)
	pfxLine := dumpBuf(&buf)
	if !strings.Contains(pfxLine, "e split") || !strings.Contains(pfxLine, "q detach") {
		t.Fatalf("V4: 120-col PREFIX bar missing dynamic 'e split' or 'q detach': %q", pfxLine)
	}
	a.input.prefixArmed = false
	a.input.resizeMode = true
	buf = uv.NewScreenBuffer(100, 1)
	a.comp.drawStatusBar(&buf, uv.Rect(0, 0, 100, 1), &hits)
	if !strings.Contains(dumpBuf(&buf), "resize (2, Shift 6)") {
		t.Fatalf("V4: RESIZE bar missing '(2, Shift 6)'")
	}

	// V5: narrow 42-col desktop viewport must not allow focus_sidebar.
	a.input.resizeMode = false
	a.cfg.LayoutMode = "desktop"
	a.comp.width = 42
	a.comp.height = 24
	_, _ = a.dispatchAction("focus_sidebar", nil)
	if a.panels.focus != panelNone {
		t.Fatal("V5: focus_sidebar at 42 cols must not set panelFocus")
	}
}

func TestOptionAR2S1NearBlackElevationAndWCAGContrast(t *testing.T) {
	palettes := []ship.Palette{
		normalizePalette(&ship.Palette{Name: "dark", Bg: color.RGBA{R: 0x1e, G: 0x1e, B: 0x2e, A: 0xff}}),
		normalizePalette(&ship.Palette{Name: "light", Bg: color.RGBA{R: 0xef, G: 0xf1, B: 0xf5, A: 0xff}, Text: color.RGBA{R: 0x4c, G: 0x4f, B: 0x69, A: 0xff}, Muted: color.RGBA{R: 0x9c, G: 0xa0, B: 0xb0, A: 0xff}, Red: color.RGBA{R: 0xd2, G: 0x0f, B: 0x39, A: 0xff}}),
		normalizePalette(&ship.Palette{Name: "vantablack", Bg: color.RGBA{R: 0x05, G: 0x05, B: 0x05, A: 0xff}, Muted: color.RGBA{R: 0x22, G: 0x22, B: 0x22, A: 0xff}, Red: color.RGBA{R: 0x66, G: 0x11, B: 0x11, A: 0xff}}),
		normalizePalette(&ship.Palette{Name: "lowcontrast", Bg: color.RGBA{R: 0x20, G: 0x20, B: 0x20, A: 0xff}, Muted: color.RGBA{R: 0x2a, G: 0x2a, B: 0x2a, A: 0xff}, Green: color.RGBA{R: 0x30, G: 0x40, B: 0x30, A: 0xff}, Blue: color.RGBA{R: 0x30, G: 0x30, B: 0x50, A: 0xff}}),
	}
	for _, pal := range palettes {
		th := deriveTheme(&pal)
		if pal.Name == "vantablack" {
			if luminance(th.RailBg) <= luminance(th.CanvasBg) || luminance(th.BarBg) <= luminance(th.RailBg) {
				t.Fatalf("near-black %s must elevate upward: canvas=%.1f rail=%.1f bar=%.1f", pal.Name, luminance(th.CanvasBg), luminance(th.RailBg), luminance(th.BarBg))
			}
		}
		if r := contrastRatio(th.RedOnSubtle, th.RedSubtle); r < minPillContrast {
			t.Fatalf("%s RedOnSubtle contrast = %.2f < %.2f", pal.Name, r, minPillContrast)
		}
		if r := contrastRatio(th.GreenOnSubtle, th.GreenSubtle); r < minPillContrast {
			t.Fatalf("%s GreenOnSubtle contrast = %.2f < %.2f", pal.Name, r, minPillContrast)
		}
		if r := contrastRatio(th.BlueOnSubtle, th.BlueSubtle); r < minPillContrast {
			t.Fatalf("%s BlueOnSubtle contrast = %.2f < %.2f", pal.Name, r, minPillContrast)
		}
		if r := contrastRatio(th.RailRedFg, th.RailRedSubtle); r < minPillContrast {
			t.Fatalf("%s RailRedFg contrast = %.2f < %.2f", pal.Name, r, minPillContrast)
		}
		if r := contrastRatio(th.BarMuted, th.BarBg); r < 3.0 {
			t.Fatalf("%s BarMuted contrast = %.2f < 3.0", pal.Name, r)
		}
		if r := contrastRatio(th.RailMuted, th.RailBg); r < 3.0 {
			t.Fatalf("%s RailMuted contrast = %.2f < 3.0", pal.Name, r)
		}
	}
}
