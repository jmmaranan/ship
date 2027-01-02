package tui

import (
	"fmt"
	"slices"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

// seedScrollReviewApp overflows all four list panels; SPACES and HERD contain
// group headers, whose blank spacer rows make their scroll range uneven.
func seedScrollReviewApp(t *testing.T, w, h int) *App {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	a.cfg.SidebarVisible = true
	a.panels.drawerOpen = true
	d := &a.panels.drawer
	d.cwd, d.loaded = t.TempDir(), true
	states := []string{"blocked", "working", "done", "idle"}
	terms := make([]ship.Terminal, 0, 60)
	for i := range 60 {
		addr := fmt.Sprintf("t%d", i+1)
		terms = append(terms, ship.Terminal{Address: addr, State: "live", Cwd: "/tmp", Argv: []string{"agy"}, Status: &ship.Status{State: states[i%4]}})
		d.files = append(d.files, drawerFileEntry{name: addr + ".go", relPath: addr + ".go"})
		d.changes = append(d.changes, drawerChangeEntry{code: "M", xy: " M", path: addr + ".go"})
	}
	a.session.ApplyInitial(0, terms)
	for i := range 60 {
		id := fmt.Sprintf("sp%d", i+1)
		a.session.CreateSpaceWithIDs("", id, "space-"+id, "/tmp", "tb"+id, "1", fmt.Sprintf("t%d", i+1))
		if i%5 == 0 {
			a.session.ToggleSpacePinned("", id)
		}
	}
	return a
}

// scrollReviewBars returns the unbroken one-column bars on screen that accept a drag.
func scrollReviewBars(a *App) []uv.Rectangle {
	var bars []uv.Rectangle
	for _, r := range a.input.hitmap.regions {
		if r.kind != hitDrag || r.rect.Dx() != 1 || r.rect.Dy() < 2 {
			continue
		}
		whole, thumb := true, false
		for y := r.rect.Min.Y; y < r.rect.Max.Y; y++ {
			c := a.comp.scr.CellAt(r.rect.Min.X, y)
			whole = whole && c != nil && (c.Content == "│" || c.Content == "┃")
			thumb = thumb || (c != nil && c.Content == "┃")
		}
		if whole && thumb {
			bars = append(bars, r.rect)
		}
	}
	return bars
}

func (p *panelState) scrollReviewList(id panelID) *listScroll {
	switch id {
	case panelSpaces:
		return &p.spacesScroll
	case panelHerd:
		return &p.herdScroll
	case panelFiles:
		return &p.drawer.filesScroll
	default:
		return &p.drawer.changesScroll
	}
}

// TestVScrollReviewDragReachesBothEnds drags every panel bar to its ends with
// real mouse events at many heights. The wheel is the reference for the range.
func TestVScrollReviewDragReachesBothEnds(t *testing.T) {
	for _, width := range []int{160, 60} {
		for _, h := range []int{16, 19, 23, 30, 41} {
			a := seedScrollReviewApp(t, width, h)
			for _, id := range []panelID{panelSpaces, panelHerd, panelFiles, panelChanges} {
				if a.isMobile() {
					a.panels.focus = id
				}
				t.Run(fmt.Sprintf("%dx%d %s", width, h, panelName(id)), func(t *testing.T) { checkScrollReviewPanel(t, a, id) })
			}
		}
	}
}

func checkScrollReviewPanel(t *testing.T, a *App, id panelID) {
	t.Helper()
	a.comp.renderFrame()
	bars, want := scrollReviewBars(a), 4
	if a.isMobile() {
		want = 1
	}
	if len(bars) != want {
		t.Fatalf("%d whole scrollbars on screen, want %d", len(bars), want)
	}
	sc := a.panels.scrollReviewList(id)
	sc.offset, sc.manual, sc.syncNext = 0, true, false
	a.comp.renderFrame()
	i := slices.IndexFunc(bars, func(b uv.Rectangle) bool {
		dragScrollReviewBar(a, b, b.Min.Y, b.Max.Y+5)
		return sc.offset > 0
	})
	if i < 0 {
		if slices.ContainsFunc(bars, func(b uv.Rectangle) bool { return b.Dy() < 3 }) {
			t.Skip("the two-row minimum thumb fills such a short track")
		}
		t.Fatal("no scrollbar moves this list")
	}
	bar, bottom := bars[i], sc.offset
	for range 80 {
		a.input.handleMouseWheel(uv.MouseWheelEvent{X: bar.Min.X, Y: bar.Min.Y, Button: uv.MouseWheelDown})
	}
	a.comp.renderFrame()
	if sc.offset != bottom {
		t.Errorf("drag to the bottom stops at %d, the list ends at %d", bottom, sc.offset)
	}
	dragScrollReviewBar(a, bar, bar.Max.Y-1, 0)
	if sc.offset != 0 {
		t.Errorf("drag to the top stops at %d", sc.offset)
	}
}

func dragScrollReviewBar(a *App, bar uv.Rectangle, fromY, toY int) {
	x := bar.Min.X
	a.input.handleMouseClick(uv.MouseClickEvent{X: x, Y: fromY, Button: uv.MouseLeft})
	for _, y := range []int{(fromY + toY) / 2, toY} {
		a.input.handleMouseMotion(uv.MouseMotionEvent{X: x, Y: y, Button: uv.MouseLeft})
		a.comp.renderFrame()
	}
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: x, Y: toY, Button: uv.MouseLeft})
	a.comp.renderFrame()
}
