package tui

import (
	"image/color"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestOptionAR3R1ForegroundTitleGuardAndPathWords(t *testing.T) {
	pal := normalizePalette(&ship.Palette{})
	th := deriveTheme(&pal)

	// Foreground bash with repo path title containing "claude" must stay bash.
	bash := &ship.Terminal{
		Address:    "t1",
		Argv:       []string{"-bash"},
		Foreground: &ship.Foreground{Name: "bash", Argv: []string{"-bash"}},
		Title:      "user@host:~/workspace/claude",
	}
	if ic, _, nm := detectProgram(bash, iconStyleUnicode, &th, &pal); ic != "❯" || nm != "bash" {
		t.Fatalf("R1: bash with claude path title = (%q, %q), want (❯, bash)", ic, nm)
	}

	// Linux /proc/pid/comm strips "-mainthread" suffix (N1).
	mt := &ship.Terminal{
		Address:    "t1m",
		Argv:       []string{"-bash"},
		Foreground: &ship.Foreground{Name: "claude-mainthread"},
	}
	if ic, _, nm := detectProgram(mt, iconStyleUnicode, &th, &pal); ic != "✦" || nm != progClaude {
		t.Fatalf("N1: claude-mainthread = (%q, %q), want (✦, claude)", ic, nm)
	}

	// Runtime wrapper node DOES consult Title.
	node := &ship.Terminal{
		Address:    "t2",
		Argv:       []string{"node"},
		Foreground: &ship.Foreground{Name: "node", Argv: []string{"node"}},
		Title:      "Claude Code",
	}
	if ic, _, nm := detectProgram(node, iconStyleUnicode, &th, &pal); ic != "✦" || nm != progClaude {
		t.Fatalf("R1: node wrapper with Claude Code title = (%q, %q), want (✦, claude)", ic, nm)
	}

	// Path/host words are stripped even when Foreground is nil.
	for _, title := range []string{"user@host:~/workspace/pi-persona", "dev:claude/repo", `C:\Users\me\codex`} {
		if _, nm := matchHint(title); nm != "" {
			t.Fatalf("R1: matchHint(%q) = %q, want empty", title, nm)
		}
	}
}

func TestOptionAR3StackSplitCardsAndSeamDrag(t *testing.T) {
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"nvim"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "ship", "/tmp", "tb1", "1", "t1")
	_, _ = a.session.StackFocused("t2")
	_, _ = a.session.SplitFocused(ship.NodeColumn, "t3")

	full := uv.Rect(0, 0, 100, 24)
	layout := computeBentoLayout(full, true, 26, false, 28, true)
	buf := uv.NewScreenBuffer(100, 24)
	var hits HitMap
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &hits)
	a.comp.drawPaneLayer(&buf, layout.panes, &hits)

	tiles, divs := a.session.SolveActiveTabSeam(toShipRect(layout.panes))
	if len(divs) != 1 || len(tiles) < 2 {
		t.Fatalf("expected 1 horizontal seam inside stack, got %d tiles / %d divs", len(tiles), len(divs))
	}
	lowerTopY := divs[0].Rect.Y + 1
	lowerTitleLine := lineText(&buf, lowerTopY+1)
	if !strings.Contains(lowerTitleLine, "t3") || !strings.Contains(lowerTitleLine, "zsh") {
		t.Fatalf("lower split card inside stack missing inward title on row %d: %q", lowerTopY+1, lowerTitleLine)
	}

	origH := tiles[0].Rect.H
	mv, _, ok := hits.dispatchDragStart(layout.panes.Min.X+3, lowerTopY)
	if !ok || mv == nil {
		t.Fatal("expected horizontal seam drag handler on lower card top border")
	}
	if got := a.session.ActiveTerminalAddr(); got != "t3" {
		t.Fatalf("pressing lower card top border focused %q, want t3", got)
	}
	mv(layout.panes.Min.X+3, lowerTopY+2)
	tilesAfter, _ := a.session.SolveActiveTabSeam(toShipRect(layout.panes))
	if tilesAfter[0].Rect.H == origH {
		t.Fatalf("dragging horizontal seam did not resize split (height stayed %d)", origH)
	}
}

func TestOptionAR3R3Prefix120ColFitNoPartialHintsAndDynamicFocus(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+v", Action: "split_right"},
		{Key: "prefix+minus", Action: "split_down"},
		{Key: "prefix+c", Action: "new_tab"},
		{Key: "prefix+n", Action: "next_tab"},
		{Key: "prefix+p", Action: "prev_tab"},
		{Key: "prefix+h", Action: "focus_left"},
		{Key: "prefix+j", Action: "focus_down"},
		{Key: "prefix+k", Action: "focus_up"},
		{Key: "prefix+l", Action: "focus_right"},
		{Key: "prefix+z", Action: "toggle_zoom"},
		{Key: "prefix+w", Action: "toggle_sidebar"},
		{Key: "prefix+r", Action: "resize_mode"},
		{Key: "prefix+bracketleft", Action: "scroll_mode"},
		{Key: "prefix+x", Action: "close_pane"},
		{Key: "prefix+q", Action: "detach"},
	}
	a := newTestAppInternal(t, cfg)
	a.input.prefixArmed = true

	buf := uv.NewScreenBuffer(120, 1)
	var hits HitMap
	a.comp.drawStatusBar(&buf, uv.Rect(0, 0, 120, 1), &hits)
	line120 := dumpBuf(&buf)
	for _, want := range []string{"hjkl focus", "n/p tabs", "x close", "q detach"} {
		if !strings.Contains(line120, want) {
			t.Fatalf("R3: 120-col PREFIX bar missing %q: %q", want, line120)
		}
	}

	buf75 := uv.NewScreenBuffer(75, 1)
	a.comp.drawStatusBar(&buf75, uv.Rect(0, 0, 75, 1), &hits)
	trimmed := strings.TrimRight(dumpBuf(&buf75), " \n")
	if strings.HasSuffix(trimmed, "·") || strings.HasSuffix(trimmed, "· q") || strings.HasSuffix(trimmed, "[ s") {
		t.Fatalf("R3: partial hint rendered at 75 cols: %q", trimmed)
	}

	cfg.Keybinds[5].Key = "prefix+a"
	cfg.Keybinds[6].Key = "prefix+s"
	cfg.Keybinds[7].Key = "prefix+w"
	cfg.Keybinds[8].Key = "prefix+d"
	a.cfg = cfg
	bufRebind := uv.NewScreenBuffer(120, 1)
	a.comp.drawStatusBar(&bufRebind, uv.Rect(0, 0, 120, 1), &hits)
	if got := dumpBuf(&bufRebind); !strings.Contains(got, "aswd focus") {
		t.Fatalf("R3: expected rebound 'aswd focus' in %q", got)
	}
}

func TestOptionAR3R5SidebarFocusResetAndNearBlackMasterChiefAndTriageContrast(t *testing.T) {
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	a.panels.focus = panelSpaces

	cfgHidden := cfg.Clone()
	cfgHidden.SidebarVisible = false
	pal := normalizePalette(&ship.Palette{Name: "master-chief", Bg: color.RGBA{R: 0x14, G: 0x14, B: 0x18, A: 0xff}, Muted: color.RGBA{R: 0x38, G: 0x38, B: 0x42, A: 0xff}, Red: color.RGBA{R: 0x77, G: 0x18, B: 0x18, A: 0xff}})
	a.applyConfig(&cfgHidden, &pal)
	if a.panels.focus != panelNone {
		t.Fatal("R5: applyConfig with SidebarVisible=false must clear panelFocus")
	}

	a.cfg.LayoutMode = "desktop"
	a.cfg.SidebarVisible = true
	a.panels.focus = panelSpaces
	a.comp.width = 40
	a.comp.height = 20
	a.comp.scr.Resize(40, 20)
	a.comp.renderFrame()
	if a.panels.focus != panelNone {
		t.Fatal("R5: renderFrame on narrow viewport must clear panelFocus")
	}

	th := deriveTheme(&pal)
	if luminance(th.RailBg) <= luminance(th.CanvasBg) || luminance(th.BarBg) <= luminance(th.RailBg) {
		t.Fatalf("master-chief must elevate upward (< 24): canvas=%.1f rail=%.1f bar=%.1f", luminance(th.CanvasBg), luminance(th.RailBg), luminance(th.BarBg))
	}
	a.theme = th
	a.pal = pal
	blockedTerm := &ship.Terminal{Address: "t1", State: "live", Status: &ship.Status{State: "blocked"}}
	idleTerm := &ship.Terminal{Address: "t2", State: "live"}
	_, railRed := a.panels.triageGlyphFor(blockedTerm, true)
	_, railMuted := a.panels.triageGlyphFor(idleTerm, true)
	if r := contrastRatio(railRed, th.RailRedSubtle); r < minPillContrast {
		t.Fatalf("triageGlyphFor blocked rail contrast = %.2f < %.2f", r, minPillContrast)
	}
	if r := contrastRatio(railMuted, th.RailBg); r < 3.0 {
		t.Fatalf("triageGlyphFor idle rail contrast = %.2f < 3.0", r)
	}
}
