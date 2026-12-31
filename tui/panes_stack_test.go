package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jmmaranan/ship"
)

func seedStackDocApp(t *testing.T, doc *ship.LayoutDoc, terms []ship.Terminal) *App {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.SidebarVisible = false
	a.cfg.StatusBar = false
	a.comp.width, a.comp.height = 100, 30
	a.comp.scr.Resize(100, 30)
	a.session.ApplyInitial(0, terms)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.session.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2}); err != nil {
		t.Fatal(err)
	}
	for i := range terms {
		addr := terms[i].Address
		rt := newPaneRuntime(a, addr, 40, 12)
		t.Cleanup(rt.close)
		a.runtimes[addr] = rt
	}
	a.syncPaneSizes()
	a.comp.renderFrame()
	return a
}

func TestSingleAndNestedOneChildStackOmitHeaderStrip(t *testing.T) {
	// (a) Single-child NodeStack: no "1:t1" pill and PTY gets full card inner height.
	singleDoc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID:   "sp1",
		Name: "work",
		Tabs: []ship.Tab{{
			ID:   "tb1",
			Name: "1",
			Root: &ship.Node{
				ID:     "st1",
				Type:   ship.NodeStack,
				Active: "n1",
				Children: []*ship.Node{
					{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
				},
			},
		}},
	}}}
	a := seedStackDocApp(t, &singleDoc, []ship.Terminal{{Address: "t1", State: "live", Argv: []string{"bash"}}})
	screen := dumpScreen(a.comp.scr)
	if strings.Contains(screen, "1:t1") {
		t.Fatalf("1-child NodeStack rendered orphan header strip:\n%s", screen)
	}
	paneArea := a.currentBentoLayout().panes
	tiles, _ := a.session.SolveActiveTabSeam(toShipRect(paneArea))
	groups, hdrOwned := buildStackGroups(tiles)
	if len(groups) != 0 || hdrOwned["n1"] {
		t.Fatalf("1-child NodeStack emitted group=%+v hdrOwned=%v", groups, hdrOwned)
	}
	_, wantInner := paneCardInner(toUVRect(tiles[0].Rect), false)
	if dc, dr := a.desiredPaneSize("t1"); dc != wantInner.Dx() || dr != wantInner.Dy() {
		t.Fatalf("1-child stack PTY size=(%d,%d), want full card inner=(%d,%d)", dc, dr, wantInner.Dx(), wantInner.Dy())
	}

	// (b) Nested 1-child NodeStack wrapping NodeRow([Column(t3x, t3y), innerStack(t4n)]): zero "1:t4n" pills.
	nestedDoc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID:   "sp1",
		Name: "work",
		Tabs: []ship.Tab{{
			ID:   "tb1",
			Name: "1",
			Root: &ship.Node{
				ID:     "outer_st",
				Type:   ship.NodeStack,
				Active: "row1",
				Children: []*ship.Node{{
					ID:   "row1",
					Type: ship.NodeRow,
					Children: []*ship.Node{
						{
							ID:   "col1",
							Type: ship.NodeColumn,
							Children: []*ship.Node{
								{ID: "n3x", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3x"}},
								{ID: "n3y", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3y"}},
							},
						},
						{
							ID:     "inner_st",
							Type:   ship.NodeStack,
							Active: "n4n",
							Children: []*ship.Node{
								{ID: "n4n", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t4n"}},
							},
						},
					},
				}},
			},
		}},
	}}}
	a2 := seedStackDocApp(t, &nestedDoc, []ship.Terminal{
		{Address: "t3x", State: "live", Argv: []string{"bash"}},
		{Address: "t3y", State: "live", Argv: []string{"bash"}},
		{Address: "t4n", State: "live", Argv: []string{"bash"}},
	})
	if got := dumpScreen(a2.comp.scr); strings.Contains(got, "1:t4n") {
		t.Fatalf("nested 1-child NodeStack rendered duplicate/orphan 1:t4n pill:\n%s", got)
	}
	nestedTiles, _ := a2.session.SolveActiveTabSeam(toShipRect(a2.currentBentoLayout().panes))
	if ng, nh := buildStackGroups(nestedTiles); len(ng) != 0 || len(nh) != 0 {
		t.Fatalf("nested 1-child stacks emitted groups=%+v hdrOwned=%v", ng, nh)
	}
}

func TestMultiMemberStackStillRendersHeaderStrip(t *testing.T) {
	doc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID:   "sp1",
		Name: "work",
		Tabs: []ship.Tab{{
			ID:   "tb1",
			Name: "1",
			Root: &ship.Node{
				ID:     "st2",
				Type:   ship.NodeStack,
				Active: "n1",
				Children: []*ship.Node{
					{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
					{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
				},
			},
		}},
	}}}
	a := seedStackDocApp(t, &doc, []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"bash"}},
		{Address: "t2", State: "live", Argv: []string{"zsh"}},
	})
	paneArea := a.currentBentoLayout().panes
	tiles, _ := a.session.SolveActiveTabSeam(toShipRect(paneArea))
	groups, hdrOwned := buildStackGroups(tiles)
	if len(groups) != 1 || !hdrOwned["n1"] {
		t.Fatalf("2-member NodeStack missing header group: groups=%+v hdrOwned=%v", groups, hdrOwned)
	}
	_, wantInner := paneCardInner(toUVRect(tiles[0].Rect), true)
	if dc, dr := a.desiredPaneSize("t1"); dc != wantInner.Dx() || dr != wantInner.Dy() {
		t.Fatalf("2-member stack PTY size=(%d,%d), want header-adjusted inner=(%d,%d)", dc, dr, wantInner.Dx(), wantInner.Dy())
	}
	hdrRow := drawnRowSlice(a, paneArea.Min.Y, paneArea.Min.X, paneArea.Max.X)
	if !strings.Contains(hdrRow, "s1:") || !strings.Contains(hdrRow, "s2:") {
		t.Fatalf("2-member stack header missing member pills: %q", hdrRow)
	}
}

func TestNestedOneChildStackInsideOuterStackHeaderAndCycle(t *testing.T) {
	// Issue #4: stack[stack[B], X] must preserve the outer stack header and CycleStack.
	doc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID:   "sp1",
		Name: "work",
		Tabs: []ship.Tab{{
			ID:   "tb1",
			Name: "1",
			Root: &ship.Node{
				ID:         "st_outer",
				Type:       ship.NodeStack,
				Active:     "st_inner",
				FocusOrder: []string{"st_inner", "nx"},
				Children: []*ship.Node{
					{
						ID:         "st_inner",
						Type:       ship.NodeStack,
						Active:     "nb",
						FocusOrder: []string{"nb"},
						Children: []*ship.Node{
							{ID: "nb", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "tb"}},
						},
					},
					{ID: "nx", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "tx"}},
				},
			},
		}},
	}}}
	a := seedStackDocApp(t, &doc, []ship.Terminal{
		{Address: "tb", State: "live", Argv: []string{"bash"}},
		{Address: "tx", State: "live", Argv: []string{"zsh"}},
	})
	paneArea := a.currentBentoLayout().panes
	tiles, _ := a.session.SolveActiveTabSeam(toShipRect(paneArea))
	if len(tiles) != 1 || tiles[0].StackNodeID != "st_outer" {
		t.Fatalf("nested 1-child stack lost outer StackNodeID: %+v", tiles)
	}
	groups, hdrOwned := buildStackGroups(tiles)
	if len(groups) != 1 || !hdrOwned["nb"] {
		t.Fatalf("expected outer stack header owning nb: groups=%+v hdrOwned=%v", groups, hdrOwned)
	}
	hdrRow := drawnRowSlice(a, paneArea.Min.Y, paneArea.Min.X, paneArea.Max.X)
	if !strings.Contains(hdrRow, "s1:") || !strings.Contains(hdrRow, "s2:") {
		t.Fatalf("outer stack header missing s1/s2 pills for stack[stack[B], X]: %q", hdrRow)
	}
	if _, err := a.dispatchAction("stack_next", nil); err != nil {
		t.Fatalf("stack_next error: %v", err)
	}
	if got := a.activeTerminalAddr(); got != "tx" {
		t.Fatalf("stack_next from nested 1-child stack focused %q, want tx", got)
	}
	if _, err := a.dispatchAction("stack_next", nil); err != nil {
		t.Fatalf("stack_next wrap error: %v", err)
	}
	if got := a.activeTerminalAddr(); got != "tb" {
		t.Fatalf("stack_next wrap focused %q, want tb", got)
	}
}

func TestSingleChildStackScrollSearchPaneInnerMatchesCard(t *testing.T) {
	doc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID:   "sp1",
		Name: "work",
		Tabs: []ship.Tab{{
			ID:   "tb1",
			Name: "1",
			Root: &ship.Node{
				ID:     "st1",
				Type:   ship.NodeStack,
				Active: "n1",
				Children: []*ship.Node{
					{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
				},
			},
		}},
	}}}
	a := seedStackDocApp(t, &doc, []ship.Terminal{{Address: "t1", State: "live", Argv: []string{"bash"}}})
	paneArea := a.currentBentoLayout().panes
	tiles, _ := a.session.SolveActiveTabSeam(toShipRect(paneArea))
	_, wantInner := paneCardInner(toUVRect(tiles[0].Rect), false)
	m := &scrollSearchModal{app: a, addr: "t1"}
	gotInner, ok := m.paneInner()
	if !ok || gotInner != wantInner {
		t.Fatalf("scrollSearchModal.paneInner() = (%v, %v), want (%v, true)", gotInner, ok, wantInner)
	}
}
