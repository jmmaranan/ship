package tui

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

// One tab has nothing to scroll to or pick from: no arrows, no menu button, and
// "+" directly behind the tab, however long its label is.
func TestSingleTabShowsOnlyPlus(t *testing.T) {
	for w := 20; w <= 100; w++ {
		a := seedManyTabsApp(t, w, 20, 1)
		a.session.RenameTab("", "tb1", "a-rather-long-label")
		a.comp.renderFrame()
		row := drawnRowSlice(a, 1, 0, w)
		_, left := findTabArrowCol(a.comp.scr, "<")
		_, right := findTabArrowCol(a.comp.scr, ">")
		if left || right || strings.Contains(row, "▾") || !strings.Contains(row, "×  +") {
			t.Fatalf("%d columns, one tab: want only the tab and +, got %q", w, row)
		}
	}
}

// Clicking one spot again and again walks through the tabs one by one, stops at
// the end, and never reaches the buttons beside the arrow.
func TestRepeatedArrowClicksStepThroughTabs(t *testing.T) {
	for _, w := range []int{28, 44, 60, 92, 124} {
		t.Run(strconv.Itoa(w), func(t *testing.T) {
			const tabs = 9
			a := seedManyTabsApp(t, w, 24, tabs)
			a.comp.renderFrame()
			walkTabs(t, a, ">", tabs, func(i int) int { return min(tabs, 1+i) })
			walkTabs(t, a, "<", tabs, func(i int) int { return max(1, tabs-i) })
		})
	}
}

// walkTabs clicks arrow a few times more than there are tabs. want gives the
// number of the tab that is active after each click.
func walkTabs(t *testing.T, a *App, arrow string, tabs int, want func(click int) int) {
	t.Helper()
	x, ok := findTabArrowCol(a.comp.scr, arrow)
	if !ok {
		t.Fatalf("no %s although tabs overflow", arrow)
	}
	for i := 1; i < tabs+3; i++ {
		clickArrow(a, x)
		a.comp.renderFrame()
		id := fmt.Sprintf("tb%d", want(i))
		assertActiveAndTabs(t, a, fmt.Sprintf("%s, click %d", arrow, i), id, tabs)
		if _, drawn := findTabHitSpanByID(a.comp.tabScroll.lastSpans, "", "sp1", id); !drawn {
			t.Fatalf("%s, click %d: the active tab is not on screen", arrow, i)
		}
		if now, _ := findTabArrowCol(a.comp.scr, arrow); now != x {
			t.Fatalf("%s moved from column %d to %d", arrow, x, now)
		}
	}
}

func clickArrow(a *App, x int) {
	mouseClickTab(a, x)
	mouseReleaseTab(a, x)
}

// The zoom mark widens a tab only while it is active. Stepping off that tab must
// not take the arrows away, or the next click lands on a tab's close button.
func TestArrowsStayWhenLeavingZoomedTab(t *testing.T) {
	const tabs = 5
	with, without := 0, 0
	for w := 96; w <= 116; w++ {
		a := seedManyTabsApp(t, w, 20, tabs)
		a.session.SelectTab("", "sp1", "tb3")
		a.session.ToggleZoom()
		a.comp.renderFrame()
		x, arrows := findTabArrowCol(a.comp.scr, ">")
		if !arrows {
			without++
			a.session.SelectTab("", "sp1", "tb1")
			a.comp.renderFrame()
			if _, appeared := findTabArrowCol(a.comp.scr, ">"); appeared {
				t.Fatalf("%d columns: arrows appear only away from the zoomed tab", w)
			}
			continue
		}
		with++
		for _, want := range []string{"tb4", "tb5", "tb5", "tb5"} {
			clickArrow(a, x)
			a.comp.renderFrame()
			assertActiveAndTabs(t, a, fmt.Sprintf("%d columns, clicking >", w), want, tabs)
		}
	}
	if with == 0 || without == 0 {
		t.Fatalf("widths no longer cross the point where tabs fit: %d with arrows, %d without", with, without)
	}
}

// Clicks that arrive before the next frame each count, and still stop at the end.
func TestArrowClicksWithinOneFrame(t *testing.T) {
	const tabs = 6
	a := seedManyTabsApp(t, 60, 20, tabs)
	a.comp.renderFrame()
	right, _ := findTabArrowCol(a.comp.scr, ">")
	clickArrow(a, right)
	clickArrow(a, right)
	assertActiveAndTabs(t, a, "two clicks on >", "tb3", tabs)
	for range tabs {
		clickArrow(a, right)
	}
	assertActiveAndTabs(t, a, "more clicks than tabs", "tb6", tabs)
}

// At either end the arrow has no tab left to step to. After the strip was dragged
// away it brings the active tab back instead.
func TestArrowBringsActiveTabBackAfterDrag(t *testing.T) {
	const tabs = 9
	for _, c := range []struct {
		arrow, active string
		dragBy        int
	}{{"<", "tb1", -20}, {">", "tb9", 20}} {
		a := seedManyTabsApp(t, 60, 20, tabs)
		a.session.SelectTab("", "sp1", c.active)
		a.comp.renderFrame()
		x := a.comp.tabScroll.lastSpans[0].bodyMinX + 1
		mouseClickTab(a, x)
		mouseMoveTab(a, x+c.dragBy)
		mouseReleaseTab(a, x+c.dragBy)
		a.comp.renderFrame()
		onScreen := func() bool {
			_, ok := findTabHitSpanByID(a.comp.tabScroll.lastSpans, "", "sp1", c.active)
			return ok
		}
		if onScreen() {
			t.Fatalf("%s: the drag did not move the active tab off screen", c.arrow)
		}
		col, _ := findTabArrowCol(a.comp.scr, c.arrow)
		assertTabArrowBold(t, a.comp.scr, col, true, c.arrow+" after the drag")
		clickArrow(a, col)
		a.comp.renderFrame()
		assertActiveAndTabs(t, a, c.arrow+" after a drag", c.active, tabs)
		if !onScreen() {
			t.Fatalf("%s did not bring the active tab back", c.arrow)
		}
		assertTabArrowBold(t, a.comp.scr, col, false, c.arrow+" at the end")
	}
}

// Random presses, moves and releases on an overflowing strip: a tab is chosen
// only by a press and release on that same tab without a drag in between.
func TestTabStripGesturesNeverActByAccident(t *testing.T) {
	for _, w := range []int{30, 60, 110} {
		t.Run(strconv.Itoa(w), func(t *testing.T) {
			const tabs = 9
			rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: fixed seed keeps the gestures repeatable
			a := seedManyTabsApp(t, w, 20, tabs)
			taps, drags := 0, 0
			for range 80 {
				_, _, want, _ := a.session.ActiveCursor()
				g := randomTabGesture(a, rng)
				switch {
				case g.dragged:
					drags++
				case g.tapped != "":
					taps++
					want = g.tapped
				}
				assertActiveAndTabs(t, a, fmt.Sprintf("press %d, release %d, dragged=%v", g.press, g.release, g.dragged), want, tabs)
			}
			if taps < 10 || drags < 10 {
				t.Fatalf("weak run: %d taps, %d drags", taps, drags)
			}
		})
	}
}

type tabGesture struct {
	press, release int
	dragged        bool
	tapped         string // tab pressed and released on, "" when there is none
}

// randomTabGesture presses somewhere on a tab label, wiggles and releases. It
// stays off the close button, which has its own test.
func randomTabGesture(a *App, rng *rand.Rand) tabGesture {
	a.comp.renderFrame()
	spans := a.comp.tabScroll.lastSpans
	pressed := spans[rng.IntN(len(spans))]
	g := tabGesture{press: pressed.bodyMinX + rng.IntN(pressed.bodyMaxX-pressed.bodyMinX)}
	g.release = g.press
	mouseClickTab(a, g.press)
	for range rng.IntN(4) {
		g.release = g.press + rng.IntN(13) - 6
		g.dragged = g.dragged || max(g.release-g.press, g.press-g.release) >= 3
		mouseMoveTab(a, g.release)
		a.comp.renderFrame()
	}
	mouseReleaseTab(a, g.release)
	if !g.dragged && g.release >= pressed.bodyMinX && g.release < pressed.bodyMaxX {
		g.tapped = pressed.tabID
	}
	return g
}

// Sliding off the pressed tab, or off its close button, by less than a drag
// cancels the press.
func TestReleaseBesidePressedTabDoesNothing(t *testing.T) {
	const tabs = 9
	a := seedManyTabsApp(t, 80, 20, tabs)
	a.comp.renderFrame()
	spans := a.comp.tabScroll.lastSpans
	active, next := spans[0], spans[1]
	for _, c := range []struct {
		what           string
		press, release int
	}{
		{"tab to the gap after it", next.bodyMaxX - 1, next.bodyMaxX},
		{"tab to the tab after it", next.bodyMaxX - 1, next.bodyMaxX + 1},
		{"tab to the tab before it", next.bodyMinX, next.bodyMinX - 2},
		{"close button to its own tab", active.closeMinX, active.closeMinX - 1},
		{"close button to the next tab", active.closeMaxX - 1, next.bodyMinX},
	} {
		mouseClickTab(a, c.press)
		mouseReleaseTab(a, c.release)
		a.comp.renderFrame()
		assertActiveAndTabs(t, a, c.what, "tb1", tabs)
	}
}

// The menu button is for mobile: either a narrow terminal or the forced layout
// mode. Elsewhere "+" follows the last tab without a gap.
func TestTabMenuButtonOnlyOnMobile(t *testing.T) {
	for _, c := range []struct {
		width int
		mode  string
		want  string
	}{
		{79, layoutModeAuto, "×  ▾  +"},
		{80, layoutModeAuto, "×  +"},
		{60, layoutModeDesktop, "×  +"},
		{120, layoutModeMobile, "×  ▾  +"},
	} {
		a := seedManyTabsApp(t, c.width, 20, 2)
		a.cfg.LayoutMode = c.mode
		a.session.SelectTab("", "sp1", "tb2")
		a.comp.renderFrame()
		if row := drawnRowSlice(a, 1, 0, c.width); !strings.Contains(row, c.want) {
			t.Errorf("%d columns, %s layout: want %q, got %q", c.width, c.mode, c.want, row)
		}
	}
}

// The menu closes when it has nothing left to offer or the layout is no longer
// mobile, on the next frame or on a key that arrives before it.
func TestTabMenuClosesWhenNoLongerUseful(t *testing.T) {
	for what, change := range map[string]func(a *App){
		"one tab left":   func(a *App) { a.session.CloseTab("", "tb2") },
		"desktop layout": func(a *App) { a.cfg.LayoutMode = layoutModeDesktop },
		"wider terminal": func(a *App) { a.comp.handleWindowResize(100, 20) },
	} {
		for how, next := range map[string]func(a *App){
			"next frame": func(a *App) { a.comp.renderFrame() },
			"key":        func(a *App) { a.input.handleKeyPress(uv.KeyPressEvent{Code: 'j', Text: "j"}) },
		} {
			a := seedManyTabsApp(t, 60, 20, 2)
			a.comp.renderFrame()
			x, _ := findRuneColOnRow(a.comp.scr, 1, "▾")
			clickArrow(a, x)
			if !a.input.hasTabMenuModal() {
				t.Fatal("clicking the button did not open the menu")
			}
			change(a)
			next(a)
			if a.input.hasTabMenuModal() {
				t.Errorf("%s, then %s: the menu is still open", what, how)
			}
		}
	}
}

func assertActiveAndTabs(t *testing.T, a *App, what, active string, tabs int) {
	t.Helper()
	_, _, got, _ := a.session.ActiveCursor()
	md, _ := a.session.Doc("")
	if n := len(md.Doc.Spaces[0].Tabs); got != active || n != tabs || len(a.input.modals) != 0 {
		t.Fatalf("%s: active tab %s, want %s; %d tabs, want %d; %d dialogs open", what, got, active, n, tabs, len(a.input.modals))
	}
}

// A close that is applied again on a newer layout must take its emptied
// workspace along, like the first close did.
func TestReappliedCloseRemovesEmptyWorkspace(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	closePanesAfter(t, a)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live"}, {Address: "t2", State: "live"}})
	a.sync.applyFetchedDoc("", twoSpaceSnapshot(t, 1))
	a.sync.pendingCloses = map[string]bool{"t2": false}
	a.sync.applyFetchedDoc("", twoSpaceSnapshot(t, 2))
	md, _ := a.session.Doc("")
	if len(md.Doc.Spaces) != 1 || md.Doc.Spaces[0].ID != "sp1" {
		t.Fatalf("got %d workspaces after the close was applied again, want only sp1", len(md.Doc.Spaces))
	}
}
