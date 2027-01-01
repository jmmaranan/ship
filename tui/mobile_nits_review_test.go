package tui

import (
	"fmt"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

// reviewAccordion builds four sections holding the given number of cards each.
func reviewAccordion(cards [4]int) []boardAccRow {
	var acc []boardAccRow
	for b, n := range cards {
		acc = append(acc, boardAccRow{isHeader: true, bucket: boardBucket(b)})
		for c := range n {
			acc = append(acc, boardAccRow{bucket: boardBucket(b), cardIdx: c})
		}
	}
	return acc
}

// checkAccordionScroll scrolls to entry cur from every position and reports the
// first view that cuts the selected entry, or any entry at the top edge.
func checkAccordionScroll(lay *accVisualLayout, cur, viewH int) error {
	sel := lay.spans[cur]
	for from := 0; from <= lay.totalLines; from++ {
		got := clampAccScroll(cur, from, lay, viewH)
		if sel.startLine < got || sel.startLine+sel.height > got+viewH {
			return fmt.Errorf("selected lines [%d,%d) outside view [%d,%d)", sel.startLine, sel.startLine+sel.height, got, got+viewH)
		}
		for _, sp := range lay.spans {
			if sp.startLine < got && got < sp.startLine+sp.height {
				return fmt.Errorf("scroll %d cuts the entry at line %d", got, sp.startLine)
			}
		}
	}
	return nil
}

// The selected entry must be drawn in full, including the last card when the
// last page does not start on an entry boundary.
func TestAccordionSelectedEntryIsAlwaysFullyVisible(t *testing.T) {
	for _, cards := range [][4]int{{0, 1, 0, 1}, {0, 3, 0, 1}, {1, 2, 3, 4}, {0, 0, 0, 9}, {5, 5, 0, 0}} {
		acc := reviewAccordion(cards)
		for viewH := 2; viewH <= 24; viewH++ {
			lay := buildAccordionLayout(acc, accordionCardHeight(viewH))
			for cur := range lay.spans {
				if err := checkAccordionScroll(&lay, cur, viewH); err != nil {
					t.Fatalf("cards=%v height=%d entry=%d: %v", cards, viewH, cur, err)
				}
			}
		}
	}
}

func TestAccordionDragReachesEndOfLastCard(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.LayoutMode = layoutModeMobile
	a.comp.width, a.comp.height = 60, 30
	a.comp.scr.Resize(60, 30)
	terms := make([]ship.Terminal, 0, 12)
	for i := range 12 {
		terms = append(terms, ship.Terminal{
			Address: fmt.Sprintf("w%d", i), State: "live", Cwd: "/tmp", Argv: []string{"claude"},
			Status: &ship.Status{State: "idle"},
		})
	}
	a.session.ApplyInitial(0, terms)
	a.session.CreateSpaceWithIDs("", "sp1", "dev", "/tmp", "tb1", "1", "w0")
	a.input.openBoardModal()
	bm := a.input.modals[0].modal.(*boardModal)
	for b := range bm.buckets {
		bm.expanded[boardBucket(b)] = true
	}
	a.comp.renderFrame()
	mp := modalTextStyles(&a.pal, &a.theme)
	for _, viewH := range []int{10, 11, 12, 13} {
		bm.accCursor, bm.accScroll = 0, 0
		buf := uv.NewScreenBuffer(60, viewH)
		var hits HitMap
		bm.drawMobileAccordion(&buf, uv.Rect(0, 0, 60, viewH), &mp, &hits)
		move, end, ok := hits.dispatchDragStart(15, viewH-1)
		if !ok || move == nil {
			t.Fatalf("height %d: no drag handler on the accordion", viewH)
		}
		move(15, -100)
		end(15, -100)
		lay := buildAccordionLayout(bm.accordionRows(), accordionCardHeight(viewH))
		if bm.accScroll+viewH < lay.totalLines {
			t.Errorf("height %d: dragged to the end, view stops at line %d of %d", viewH, bm.accScroll+viewH, lay.totalLines)
		}
	}
}

// Mobile shows one pane at a time, so a split mounts at full size there.
func TestSplitSpawnSizeMatchesMountedPane(t *testing.T) {
	for _, tc := range []struct {
		mode string
		w, h int
	}{{layoutModeMobile, 60, 30}, {layoutModeMobile, 45, 20}, {layoutModeDesktop, 160, 45}, {layoutModeDesktop, 121, 45}} {
		for name, kind := range map[string]spawnKind{"row": spawnSplitRow, "column": spawnSplitCol} {
			cfg := ship.DefaultConfig()
			cfg.LayoutMode = tc.mode
			a := newTestAppInternal(t, cfg)
			a.comp.width, a.comp.height = tc.w, tc.h
			a.comp.scr.Resize(tc.w, tc.h)
			a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live"}, {Address: "t2", State: "live"}})
			a.session.CreateSpaceWithIDs("", "sp1", "dev", "/tmp", "tb1", "1", "t1")
			machine, space, tab, node := a.session.ActiveCursor()
			target := &spawnTarget{machine: machine, spaceID: space, tabID: tab, nodeID: node, anchorTerm: "t1", kind: kind}
			cols, rows := a.sync.initialSpawnSize(target)
			a.sync.applySpawnTarget(target, "t2")
			wantC, wantR := a.desiredPaneSize("t2")
			if cols != wantC || rows != wantR {
				t.Errorf("%s %dx%d %s split spawns %dx%d, pane is %dx%d", tc.mode, tc.w, tc.h, name, cols, rows, wantC, wantR)
			}
		}
	}
}
