package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

func TestMobileBottomBarHeightAndSpacerSync(t *testing.T) {
	if got := mobileBottomBarHeight(4); got != 0 {
		t.Fatalf("h=4: got %d want 0", got)
	}
	for _, h := range []int{5, 6, 7, 13} {
		if got := mobileBottomBarHeight(h); got != 1 {
			t.Fatalf("h=%d: got %d want 1", h, got)
		}
	}
	for _, h := range []int{14, 20, 40} {
		if got := mobileBottomBarHeight(h); got != 3 {
			t.Fatalf("h=%d: got %d want 3", h, got)
		}
	}

	cfg := ship.DefaultConfig()
	cfg.LayoutMode = layoutModeMobile
	full := uv.Rect(0, 0, 60, 24)
	lay := computeResponsiveLayout(full, &cfg, false, 28)
	if lay.bottom != uv.Rect(0, 21, 60, 3) {
		t.Fatalf("mobile layout.bottom = %v, want (0,21)-(60,24)", lay.bottom)
	}
	mb := modalBounds(full, true, 0, 0)
	if mb != uv.Rect(0, 0, 60, 21) || !isEdgeToEdgeModal(full, mb) {
		t.Fatalf("modalBounds=%v edgeToEdge=%v", mb, isEdgeToEdgeModal(full, mb))
	}
	a := seedMobileTwoPaneApp(t, 60, 24)
	cm := &confirmModal{app: a, title: "Close?", summary: "Confirm action"}
	if cb := cm.Bounds(full); cb.Max.Y > lay.bottom.Min.Y {
		t.Fatalf("confirmModal overlaps mobile bottom bar: %v vs bottom %v", cb, lay.bottom)
	}

	// Verify both top (y=21) and bottom (y=23) spacers are painted BarBg; side margins absorb no-op,
	// and tapping directly above (y=21) or below (y=23) a pill activates it.
	assertMobileSpacerRowsAndHits(t, a)
}

func assertMobileSpacerRowsAndHits(t *testing.T, a *App) {
	t.Helper()
	a.panels.focus = panelSpaces
	a.comp.renderFrame()
	for _, sy := range []int{21, 23} {
		if c := a.comp.scr.CellAt(0, sy); c == nil || c.Style.Bg != a.theme.BarBg {
			t.Fatalf("mobile spacer row y=%d bg=%+v, want BarBg=%v", sy, c, a.theme.BarBg)
		}
		_, _, handled := a.input.hitmap.dispatchClick(0, sy)
		if !handled || a.panels.focus != panelSpaces {
			t.Fatalf("side margin spacer y=%d click handled=%v focus=%v", sy, handled, a.panels.focus)
		}
	}
	fx := findColInRow(drawnRowSlice(a, 22, 0, 60), "FILES")
	a.input.hitmap.dispatchClick(fx+1, 21)
	if a.panels.focus != panelFiles {
		t.Fatalf("tapping top spacer directly above [FILES] got focus=%v, want panelFiles", a.panels.focus)
	}
	a.panels.focus = panelSpaces
	a.comp.renderFrame()
	a.input.hitmap.dispatchClick(fx+1, 23)
	if a.panels.focus != panelFiles {
		t.Fatalf("tapping bottom spacer directly below [FILES] got focus=%v, want panelFiles", a.panels.focus)
	}
}

func TestMobileBoardAccordionVariableSpacingAndTap(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.LayoutMode = layoutModeMobile
	a.comp.width, a.comp.height = 60, 24
	a.comp.scr.Resize(60, 24)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "w1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking, Message: "run 1"}},
		{Address: "w2", State: "live", Cwd: "/tmp", Argv: []string{"codex"}, Status: &ship.Status{State: triageWorking, Message: "run 2"}},
		{Address: "d1", State: "live", Cwd: "/tmp", Argv: []string{"agy"}, Status: &ship.Status{State: triageDone}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "dev", "/tmp", "tb1", "1", "w1")
	a.input.openBoardModal()
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// Layout (1-row pane items):
	//   header BLOCKED (0)     -> y = bodyY+0 (0 blank rows after header)
	//   header WORKING (2)     -> y = bodyY+1
	//   ws header "dev"        -> y = bodyY+2
	//   card w1 (1 row)        -> y = bodyY+3
	//   spacer (1 row)         -> y = bodyY+4 (between workspace groups)
	//   ws header "unmounted"  -> y = bodyY+5
	//   card w2 (1 row)        -> y = bodyY+6
	//   spacer (1 row)         -> y = bodyY+7 (between status sections)
	//   header DONE (1)        -> y = bodyY+8
	blockedY := findRowContaining(a, 22, "BLOCKED (0)")
	workingY := findRowContaining(a, 22, "WORKING (2)")
	doneY := findRowContaining(a, 22, "DONE (1)")
	if blockedY < 0 || workingY != blockedY+1 || doneY != workingY+7 {
		t.Fatalf("unexpected accordion spacing: blocked=%d working=%d done=%d\n%s", blockedY, workingY, doneY, dumpScreen(a.comp.scr))
	}
	if row := strings.Trim(drawnRowSlice(a, workingY+3, 1, 59), " "); row != "" {
		t.Fatalf("expected blank spacer between workspace groups at y=%d, got %q", workingY+3, row)
	}
	if row := strings.Trim(drawnRowSlice(a, workingY+6, 1, 59), " "); row != "" {
		t.Fatalf("expected blank spacer before DONE header at y=%d, got %q", workingY+6, row)
	}
	// Tapping a workspace subheader or spacer row is a clean no-op (keeps Board open, same expanded).
	prevExpanded := bm.expanded
	tapAt(a, 10, workingY+1)
	tapAt(a, 10, workingY+3)
	tapAt(a, 10, workingY+6)
	if !a.input.hasBoardModal() || bm.expanded != prevExpanded {
		t.Fatalf("tapping subheader/spacer row mutated board: open=%v exp=%+v", a.input.hasBoardModal(), bm.expanded)
	}
	// Compact mode (area.Dy() < 10): cards use height 1.
	lay := buildAccordionLayout(bm.accordionRows(), accordionCardHeight(8))
	if lay.spans[2].height != 1 {
		t.Fatalf("expected card height 1 when area.Dy()<10, got %d", lay.spans[2].height)
	}
}

func TestMobileBoardAccordionScrollAndDrag(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.LayoutMode = layoutModeMobile
	a.comp.width, a.comp.height = 60, 18
	a.comp.scr.Resize(60, 18)
	terms := make([]ship.Terminal, 0, 10)
	for i := range 10 {
		terms = append(terms, ship.Terminal{
			Address: fmt.Sprintf("w%d", i), State: "live", Cwd: "/tmp", Argv: []string{"claude"},
			Status: &ship.Status{State: triageWorking, Message: "busy"},
		})
	}
	a.session.ApplyInitial(0, terms)
	a.session.CreateSpaceWithIDs("", "sp1", "dev", "/tmp", "tb1", "1", "w0")
	a.input.openBoardModal()
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()
	if bm.accScroll != 0 {
		t.Fatalf("expected initial accScroll=0, got %d", bm.accScroll)
	}
	// Drag upward inside content area scrolls and snaps to an entry start with a fully visible cursor.
	mv, end, ok := a.input.hitmap.dispatchDragStart(15, 10)
	if !ok || mv == nil {
		t.Fatal("expected drag handler on mobile accordion content")
	}
	mv(15, 7)
	end(15, 7)
	if bm.accScroll <= 0 {
		t.Fatalf("expected visual-line drag accScroll>0, got %d", bm.accScroll)
	}
	lay := buildAccordionLayout(bm.accordionRows(), accordionCardHeight(18))
	if bm.accCursor >= 0 && bm.accCursor < len(lay.spans) {
		sp := lay.spans[bm.accCursor]
		if sp.startLine < bm.accScroll {
			t.Fatalf("drag left cursor partially above viewport: cursor=%d start=%d scroll=%d", bm.accCursor, sp.startLine, bm.accScroll)
		}
	}
}

func TestMobileTapReliabilityFixes(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	a.comp.renderFrame()

	// 1. Toast anchors directly above 3-row bottom menu bar (y=16) and never swallows pill taps (y=18).
	a.showToastNow("SYNC_OK", false)
	a.comp.renderFrame()
	row, _ := findBadgePos(dumpScreen(a.comp.scr), "SYNC_OK")
	if row != 16 {
		t.Fatalf("expected mobile toast at y=16, got y=%d", row)
	}
	fx := findColInRow(drawnRowSlice(a, 18, 0, 60), "FILES")
	tapAt(a, fx+1, 18)
	if a.panels.focus != panelFiles {
		t.Fatalf("tapping FILES while toast visible got focus=%v", a.panels.focus)
	}

	// 2. ?1016h stays enabled across modal/panel open (no mid-flight mode churn)
	// and uses exact winPxW/winPxH ratio (clamped only when outerMousePixel is true).
	a.comp.caps.pixelMouseReported = true
	a.comp.caps.pixelMouseVal = ansi.ModeReset
	_, _ = a.runtimes["t1"].vt.Write([]byte("\x1b[?1003h\x1b[?1016h"))
	a.comp.updateMouseMode()
	if !a.comp.outerMousePixel {
		t.Fatal("outerMousePixel should stay true when panel opens")
	}
	// Fractional pixel height (47 rows x 1000 px): cellPxH truncated would be 21 (46*21=966 -> drifts at y=980).
	// Exact ratio 980*47/1000 = 46 (last row, no out-of-bounds drift).
	a.comp.width, a.comp.height = 80, 47
	a.comp.winPxW, a.comp.winPxH = 800, 1000
	a.comp.cellPxW, a.comp.cellPxH = 10, 21
	if mp := a.input.mouseCoords(uv.Mouse{X: 350, Y: 980}); mp.cellX != 35 || mp.cellY != 46 {
		t.Fatalf("winPx ratio got (%d,%d), want (35,46)", mp.cellX, mp.cellY)
	}
	if mp := a.input.mouseCoords(uv.Mouse{X: 9999, Y: 9999}); mp.cellX != 79 || mp.cellY != 46 {
		t.Fatalf("pixel clamp got (%d,%d), want (79,46)", mp.cellX, mp.cellY)
	}
	// Cell-mode events are NEVER clamped.
	a.comp.outerMousePixel = false
	if mp := a.input.mouseCoords(uv.Mouse{X: 99, Y: 88}); mp.cellX != 99 || mp.cellY != 88 {
		t.Fatalf("cell mode should not clamp: got (%d,%d), want (99,88)", mp.cellX, mp.cellY)
	}
	a.comp.width, a.comp.height = 60, 20
	a.input.openActivityModal(activityTabNotifications)

	// 3. Tapping [SPACES] while activityModal is open over panelSpaces dismisses modal and keeps SPACES focused.
	a.panels.focus = panelSpaces
	a.comp.renderFrame()
	a.panels.handleMobileMenuTap(panelSpaces)
	if len(a.input.modals) != 0 || a.panels.focus != panelSpaces {
		t.Fatalf("first tap [SPACES] over activityModal got modals=%d focus=%v", len(a.input.modals), a.panels.focus)
	}

	// 4. Stale drag latch cleared on BlurEvent and on non-drag left click.
	ended := 0
	a.input.drag = dragLatch{active: true, onEnd: func(_, _ int) { ended++ }}
	a.input.sel.active = true
	a.input.handleFocusChange(false)
	if a.input.drag.active || a.input.sel.active {
		t.Fatal("BlurEvent did not clear drag and sel latches")
	}
	a.input.drag = dragLatch{active: true, onEnd: func(_, _ int) { ended++ }}
	a.input.hitmap.Reset()
	a.input.handleMouseClick(uv.MouseClickEvent{X: 0, Y: 0, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 0, Y: 0, Button: uv.MouseLeft})
	if ended != 0 {
		t.Fatalf("stale drag onEnd fired %d times after non-drag click", ended)
	}
}
