package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

func TestPaneCardInnerHeightTiersAndBorderInvariance(t *testing.T) {
	cases := []struct {
		name           string
		tile           uv.Rectangle
		hasStackHeader bool
		wantCard       uv.Rectangle
		wantInner      uv.Rectangle
	}{
		{"empty", uv.Rectangle{}, false, uv.Rectangle{}, uv.Rectangle{}},
		{"tiny_width", uv.Rect(0, 0, 3, 8), false, uv.Rect(0, 0, 3, 8), uv.Rect(0, 0, 3, 8)},
		{"tiny_height", uv.Rect(0, 0, 20, 2), false, uv.Rect(0, 0, 20, 2), uv.Rect(0, 0, 20, 2)},
		{"dy_3_border_only", uv.Rect(0, 0, 20, 3), false, uv.Rect(0, 0, 20, 3), uv.Rect(1, 1, 18, 1)},
		{"dy_4_title_no_spacer", uv.Rect(0, 0, 20, 4), false, uv.Rect(0, 0, 20, 4), uv.Rect(1, 2, 18, 1)},
		{"dy_5_title_no_spacer", uv.Rect(0, 0, 20, 5), false, uv.Rect(0, 0, 20, 5), uv.Rect(1, 2, 18, 2)},
		{"dy_6_standard", uv.Rect(0, 0, 20, 6), false, uv.Rect(0, 0, 20, 6), uv.Rect(1, 3, 18, 2)},
		{"stack_standard", uv.Rect(0, 0, 20, 10), true, uv.Rect(0, 1, 20, 9), uv.Rect(1, 4, 18, 5)},
		{"stack_dy_2_tiny", uv.Rect(0, 0, 20, 2), true, uv.Rect(0, 1, 20, 1), uv.Rect(0, 1, 20, 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			card, inner := paneCardInner(tc.tile, tc.hasStackHeader)
			if card != tc.wantCard || inner != tc.wantInner {
				t.Fatalf("paneCardInner(%v, %v) = (%v, %v), want (%v, %v)", tc.tile, tc.hasStackHeader, card, inner, tc.wantCard, tc.wantInner)
			}
		})
	}
}

func TestInwardPaneTitleBarContinuousTopBorderAndStyles(t *testing.T) {
	name := "claude-pane"
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	cfg.StatusBar = false

	var refInner uv.Rectangle
	var refTitle string
	for _, style := range []string{borderStyleRounded, borderStyleSquare, borderStyleNone} {
		cfg.BorderStyle = style
		a := newTestAppInternal(t, cfg)
		a.session.ApplyInitial(0, []ship.Terminal{
			{Address: "t1", Name: &name, State: "live", Cwd: "/tmp", Argv: []string{"claude"}},
		})
		a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
		a.comp.width, a.comp.height = 60, 12
		a.comp.scr.Resize(60, 12)
		a.syncPaneSizes()

		card, inner := paneCardInner(a.currentBentoLayout().panes, false)
		if style == borderStyleRounded {
			refInner = inner
		} else if inner != refInner {
			t.Fatalf("border_style=%s changed inner: got %v want %v", style, inner, refInner)
		}

		var hits HitMap
		a.comp.drawPaneLayer(a.comp.scr, a.currentBentoLayout().panes, &hits)
		refTitle = assertInwardCardStyle(t, a, card, style, refTitle)
	}
}

func assertInwardCardStyle(t *testing.T, a *App, card uv.Rectangle, style, refTitle string) string {
	t.Helper()
	topRow := drawnRowSlice(a, card.Min.Y, 0, 60)
	titleRow := drawnRowSlice(a, card.Min.Y+1, 0, 60)
	spacerRow := drawnRowSlice(a, card.Min.Y+2, 0, 60)
	refTitle = assertTopBorderStyle(t, style, topRow, titleRow, refTitle)
	if !strings.Contains(titleRow, "claude-pane") || !strings.Contains(titleRow, "t1") || strings.Contains(titleRow, "─") {
		t.Fatalf("border_style=%s bad inward title row: %q", style, titleRow)
	}
	if strings.Trim(spacerRow, "│ ") != "" {
		t.Fatalf("border_style=%s spacer row not blank: %q", style, spacerRow)
	}
	return refTitle
}

func assertTopBorderStyle(t *testing.T, style, topRow, titleRow, refTitle string) string {
	t.Helper()
	switch style {
	case borderStyleRounded:
		if !strings.HasPrefix(topRow, "╭") || !strings.HasSuffix(topRow, "╮") || strings.Contains(topRow, "claude") {
			t.Fatalf("rounded top border broken: %q", topRow)
		}
		return strings.Trim(titleRow, "│")
	case borderStyleSquare:
		if !strings.HasPrefix(topRow, "┌") || !strings.HasSuffix(topRow, "┐") || strings.Contains(topRow, "claude") {
			t.Fatalf("square top border broken: %q", topRow)
		}
		if got := strings.Trim(titleRow, "│"); got != refTitle {
			t.Fatalf("square inward title drifted: %q vs %q", got, refTitle)
		}
	case borderStyleNone:
		if strings.TrimSpace(topRow) != "" {
			t.Fatalf("borderless top row should be blank: %q", topRow)
		}
	}
	return refTitle
}

func TestInwardTitleFocusClicksMobileBadgeScrollBadgeAndSpawnSize(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	a.input.scrollMode = true
	a.comp.renderFrame()

	card, inner := paneCardInner(a.currentBentoLayout().panes, false)
	titleY := card.Min.Y + 1
	titleLine := drawnRowSlice(a, titleY, 0, 60)
	if !strings.Contains(titleLine, "SCROLL") || !strings.Contains(titleLine, "1/2") || !strings.Contains(titleLine, "t1") {
		t.Fatalf("expected SCROLL, 1/2, and t1 on inward title bar row %d: %q", titleY, titleLine)
	}
	// Verify scroll badge foreground uses modePillFg(pal.Accent) (>= 4.5).
	sx := strings.Index(titleLine, "SCROLL")
	col := ansi.StringWidth(titleLine[:sx])
	c := a.comp.scr.CellAt(col, titleY)
	if c == nil || contrastRatio(c.Style.Fg, c.Style.Bg) < 4.5 {
		t.Fatalf("scroll badge contrast below 4.5: %+v", c)
	}

	// Clicking top border, inward title bar, and spacer row focuses the pane and clears panel focus.
	for _, y := range []int{card.Min.Y, titleY, card.Min.Y + 2} {
		a.panels.focus = panelSpaces
		a.input.hitmap.dispatchClick(card.Min.X+3, y)
		if a.panels.focus != panelNone {
			t.Fatalf("click at chrome row y=%d did not clear panel focus: %v", y, a.panels.focus)
		}
	}
	// Clicking mobile 1/2 pill on titleY cycles panes.
	bx := strings.Index(titleLine, "1/2")
	bcol := ansi.StringWidth(titleLine[:bx])
	a.input.hitmap.dispatchClick(bcol, titleY)
	if a.activeTerminalAddr() != "t2" {
		t.Fatalf("tapping 1/2 badge focused %q, want t2", a.activeTerminalAddr())
	}

	if inner.Min.Y != card.Min.Y+3 {
		t.Fatalf("expected standard mobile card inner.Min.Y=%d, got %d", card.Min.Y+3, inner.Min.Y)
	}
	assertSpawnAndFallbackSizes(t, a)
}

func assertSpawnAndFallbackSizes(t *testing.T, a *App) {
	t.Helper()
	// initialSpawnSize & desiredPaneSize fallback match paneCardInner (including mobile 60x30!).
	a.comp.width, a.comp.height = 60, 30
	mc, mr := a.sync.initialSpawnSize(&spawnTarget{kind: spawnNewTab})
	_, mobWant := paneCardInner(a.currentBentoLayout().panes, false)
	if mc != max(20, mobWant.Dx()) || mr != max(6, mobWant.Dy()) {
		t.Fatalf("mobile initialSpawnSize(newTab) = (%d,%d), want (%d,%d)", mc, mr, mobWant.Dx(), mobWant.Dy())
	}
	a.comp.width, a.comp.height = 100, 24
	a.cfg.LayoutMode = layoutModeDesktop
	cols, rows := a.sync.initialSpawnSize(&spawnTarget{kind: spawnNewTab})
	_, wantInner := paneCardInner(a.currentBentoLayout().panes, false)
	if cols != max(20, wantInner.Dx()) || rows != max(6, wantInner.Dy()) {
		t.Fatalf("initialSpawnSize(newTab) = (%d,%d), want (%d,%d)", cols, rows, wantInner.Dx(), wantInner.Dy())
	}
	fc, fr := a.desiredPaneSize("missing-addr")
	if fc != max(1, wantInner.Dx()) || fr != max(1, wantInner.Dy()) {
		t.Fatalf("desiredPaneSize fallback = (%d,%d), want (%d,%d)", fc, fr, wantInner.Dx(), wantInner.Dy())
	}
}
