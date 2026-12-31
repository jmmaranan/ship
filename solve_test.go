package ship_test

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/jmmaranan/ship"
)

func TestSolveRectsDeterministic120x40(t *testing.T) {
	t.Parallel()

	root := &ship.Node{
		ID:   "r1",
		Type: ship.NodeRow,
		Children: []*ship.Node{
			{
				ID:   "c1",
				Type: ship.NodeColumn,
				Size: ship.WeightSize(0.6),
				Children: []*ship.Node{
					{ID: "b1", Type: ship.NodeBlock, Size: ship.WeightSize(0.5), Content: &ship.NodeContent{Terminal: "t1"}},
					{ID: "b2", Type: ship.NodeBlock, Size: ship.WeightSize(0.25), Content: &ship.NodeContent{Terminal: "t2"}},
					{ID: "b3", Type: ship.NodeBlock, Size: ship.WeightSize(0.25), Content: &ship.NodeContent{Terminal: "t3"}},
				},
			},
			{
				ID:      "b4",
				Type:    ship.NodeBlock,
				Size:    ship.WeightSize(0.4),
				Content: &ship.NodeContent{Terminal: "t4"},
			},
		},
	}

	viewport := ship.Rect{X: 0, Y: 0, W: 120, H: 40}
	tiles, divs := ship.SolveRects(root, viewport, ship.SolveOptions{Machine: "rohan"})
	if len(tiles) != 4 || len(divs) != 3 {
		t.Fatalf("got %d tiles, %d dividers; want 4, 3", len(tiles), len(divs))
	}
	// Exact 120x40 arithmetic: 71 + 1 + 48 = 120; 19 + 1 + 9 + 1 + 10 = 40.
	wantTiles := []ship.Rect{
		{X: 0, Y: 0, W: 71, H: 19},
		{X: 0, Y: 20, W: 71, H: 9},
		{X: 0, Y: 30, W: 71, H: 10},
		{X: 72, Y: 0, W: 48, H: 40},
	}
	for i, want := range wantTiles {
		if tiles[i].Rect != want {
			t.Errorf("tile[%d] = %+v, want %+v", i, tiles[i].Rect, want)
		}
	}
	if tiles[0].TerminalAddr != "rohan/t1" {
		t.Fatalf("expected qualified addr rohan/t1, got %q", tiles[0].TerminalAddr)
	}
	if divs[0].Rect.Y != 19 || divs[1].Rect.Y != 29 || divs[2].Rect.X != 71 {
		t.Fatalf("unexpected divider positions: %+v", divs)
	}
	assertExactPartition(t, viewport, tiles, divs)
}

func TestSolveRectsZoomAndNestedStacks(t *testing.T) {
	t.Parallel()

	root := &ship.Node{
		ID:   "r1",
		Type: ship.NodeRow,
		Children: []*ship.Node{
			{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
			{
				ID:         "st1",
				Type:       ship.NodeStack,
				FocusOrder: []string{"c-inner", "b4"},
				Children: []*ship.Node{
					{
						ID:   "c-inner",
						Type: ship.NodeColumn,
						Children: []*ship.Node{
							{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
							{ID: "b3", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3"}},
						},
					},
					{ID: "b4", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t4"}},
				},
			},
		},
	}

	vp := ship.Rect{X: 2, Y: 1, W: 80, H: 24}
	tiles, divs := ship.SolveRects(root, vp, ship.SolveOptions{})
	if len(tiles) != 3 || len(divs) != 2 {
		t.Fatalf("got %d tiles, %d divs; want 3, 2", len(tiles), len(divs))
	}
	// Stack context is propagated to every TilePlacement belonging to st1.
	for _, idx := range []int{1, 2} {
		if tiles[idx].StackNodeID != "st1" || tiles[idx].ActiveID != "c-inner" || !reflect.DeepEqual(tiles[idx].StackMembers, []string{"c-inner", "b4"}) {
			t.Fatalf("stack context missing on tile[%d]: %+v", idx, tiles[idx])
		}
	}
	assertExactPartition(t, vp, tiles, divs)

	zoomTiles, zoomDivs := ship.SolveRects(root, vp, ship.SolveOptions{ZoomNodeID: "st1", Machine: "m1"})
	if len(zoomTiles) != 1 || len(zoomDivs) != 0 {
		t.Fatalf("zoomed got %d tiles, %d divs; want 1, 0", len(zoomTiles), len(zoomDivs))
	}
	if zoomTiles[0].Rect != vp || zoomTiles[0].TerminalAddr != "m1/t2" {
		t.Fatalf("zoomed tile = %+v", zoomTiles[0])
	}
}

func TestSolveRectsNestedAndStandaloneSingleChildStack(t *testing.T) {
	t.Parallel()

	vp := ship.Rect{X: 0, Y: 0, W: 80, H: 24}

	// Standalone 1-child NodeStack leaves StackNodeID empty (no orphan header).
	standalone := &ship.Node{
		ID:     "st-solo",
		Type:   ship.NodeStack,
		Active: "b1",
		Children: []*ship.Node{
			{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
		},
	}
	soloTiles, _ := ship.SolveRects(standalone, vp, ship.SolveOptions{})
	if len(soloTiles) != 1 || soloTiles[0].StackNodeID != "" || len(soloTiles[0].StackMembers) != 0 {
		t.Fatalf("standalone 1-child stack leaked stack metadata: %+v", soloTiles)
	}

	// Nested 1-child NodeStack inside a 2-child NodeStack: stack[stack[B], X].
	// Inner 1-child stack must NOT shadow the outer stack context.
	nested := &ship.Node{
		ID:     "st-outer",
		Type:   ship.NodeStack,
		Active: "st-inner",
		Children: []*ship.Node{
			{
				ID:     "st-inner",
				Type:   ship.NodeStack,
				Active: "nb",
				Children: []*ship.Node{
					{ID: "nb", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "tb"}},
				},
			},
			{ID: "nx", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "tx"}},
		},
	}
	tiles, divs := ship.SolveRects(nested, vp, ship.SolveOptions{})
	if len(tiles) != 1 || len(divs) != 0 {
		t.Fatalf("nested stack got %d tiles, %d divs; want 1, 0", len(tiles), len(divs))
	}
	wantMembers := []string{"st-inner", "nx"}
	if tiles[0].StackNodeID != "st-outer" || tiles[0].ActiveID != "st-inner" || !reflect.DeepEqual(tiles[0].StackMembers, wantMembers) {
		t.Fatalf("nested 1-child stack shadowed outer stack: %+v", tiles[0])
	}
}

func TestSolveRectsFixedPxFirstAndTightViewports(t *testing.T) {
	t.Parallel()

	// Fixed-Px sibling takes 200/8 = 25 cols FIRST; remaining 74 cols go to weighted sibling.
	mixedRoot := &ship.Node{
		ID:   "r-mix",
		Type: ship.NodeRow,
		Children: []*ship.Node{
			{ID: "sidebar", Type: ship.NodeBlock, Size: ship.PxSize(200)},
			{ID: "main", Type: ship.NodeBlock, Size: ship.WeightSize(1.0), Content: &ship.NodeContent{Terminal: "t1"}},
		},
	}
	vp100 := ship.Rect{W: 100, H: 20}
	mixTiles, mixDivs := ship.SolveRects(mixedRoot, vp100, ship.SolveOptions{})
	if mixTiles[0].Rect.W != 25 || mixTiles[1].Rect.W != 74 {
		t.Fatalf("fixed-Px first widths = (%d, %d), want (25, 74)", mixTiles[0].Rect.W, mixTiles[1].Rect.W)
	}
	assertExactPartition(t, vp100, mixTiles, mixDivs)

	// Px-only split distributes proportionally with exact sum.
	pxRoot := &ship.Node{
		ID:   "r-px",
		Type: ship.NodeRow,
		Children: []*ship.Node{
			{ID: "b1", Type: ship.NodeBlock, Size: ship.PxSize(100), Content: &ship.NodeContent{Terminal: "t1"}},
			{ID: "b2", Type: ship.NodeBlock, Size: ship.PxSize(300), Content: &ship.NodeContent{Terminal: "t2"}},
		},
	}
	vp81 := ship.Rect{W: 81, H: 20}
	tiles, divs := ship.SolveRects(pxRoot, vp81, ship.SolveOptions{})
	if tiles[0].Rect.W != 21 || tiles[1].Rect.W != 59 {
		t.Fatalf("Px-only split widths = (%d, %d), want (21, 59)", tiles[0].Rect.W, tiles[1].Rect.W)
	}
	assertExactPartition(t, vp81, tiles, divs)

	// Tight viewport: 2 cols for 5 panes drops dividers and emits first 2 panes at 1 col each.
	five := &ship.Node{
		ID:       "r5",
		Type:     ship.NodeRow,
		Children: []*ship.Node{leaf("a", "1"), leaf("b", "2"), leaf("c", "3"), leaf("d", "4"), leaf("e", "5")},
	}
	tightTiles, tightDivs := ship.SolveRects(five, ship.Rect{W: 2, H: 2}, ship.SolveOptions{})
	if len(tightTiles) != 2 || len(tightDivs) != 0 {
		t.Fatalf("tight 2x2 for 5 panes = %d tiles, %d divs; want 2, 0", len(tightTiles), len(tightDivs))
	}
	assertExactPartition(t, ship.Rect{W: 2, H: 2}, tightTiles, tightDivs)
	if emptyT, emptyD := ship.SolveRects(five, ship.Rect{W: 0, H: 10}, ship.SolveOptions{}); emptyT != nil || emptyD != nil {
		t.Fatal("empty viewport must return nil, nil")
	}
}

func TestSolveRectsProperty2000Iterations(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewPCG(117, 343)) //nolint:gosec // G404: deterministic seeded PRNG for reproducible property tests
	for iter := range 2000 {
		seq := 0
		root := genRandomTree(rng, &seq, 0)
		before := root.Clone()

		vp := ship.Rect{
			X: rng.IntN(5),
			Y: rng.IntN(5),
			W: 1 + rng.IntN(200),
			H: 1 + rng.IntN(80),
		}
		divCells := rng.IntN(3) - 1 // -1 (0), 0 (default 1), 1 (1)
		tiles, divs := ship.SolveRects(root, vp, ship.SolveOptions{DividerCells: divCells})

		if !reflect.DeepEqual(root, before) {
			t.Fatalf("iter %d: SolveRects mutated input tree", iter)
		}
		assertNoOverlapAndBounds(t, iter, vp, tiles, divs)
		assertAreaEquals(t, iter, vp, tiles, divs)
	}
}

func genRandomTree(rng *rand.Rand, seq *int, depth int) *ship.Node {
	*seq++
	id := fmt.Sprintf("n%d", *seq)
	if depth >= 3 || (depth > 0 && rng.IntN(3) == 0) {
		return &ship.Node{
			ID:      id,
			Type:    ship.NodeBlock,
			Size:    genRandomSize(rng),
			Content: &ship.NodeContent{Terminal: fmt.Sprintf("t%d", *seq)},
		}
	}
	types := []ship.NodeType{ship.NodeRow, ship.NodeColumn, ship.NodeStack}
	n := &ship.Node{
		ID:   id,
		Type: types[rng.IntN(len(types))],
		Size: genRandomSize(rng),
	}
	childCount := 1 + rng.IntN(4)
	n.Children = make([]*ship.Node, childCount)
	for i := range childCount {
		n.Children[i] = genRandomTree(rng, seq, depth+1)
	}
	if rng.IntN(2) == 0 {
		n.FocusOrder = []string{n.Children[rng.IntN(childCount)].ID}
	}
	return n
}

func genRandomSize(rng *rand.Rand) *ship.NodeSize {
	switch rng.IntN(4) {
	case 0:
		return nil
	case 1:
		return ship.WeightSize(0.1 + rng.Float64()*5.0)
	case 2:
		return ship.PxSize(8 + rng.Float64()*200.0)
	default:
		return &ship.NodeSize{}
	}
}

func assertExactPartition(t *testing.T, vp ship.Rect, tiles []ship.TilePlacement, divs []ship.SplitDivider) {
	t.Helper()
	assertNoOverlapAndBounds(t, 0, vp, tiles, divs)
	assertAreaEquals(t, 0, vp, tiles, divs)
}

func assertNoOverlapAndBounds(t *testing.T, iter int, vp ship.Rect, tiles []ship.TilePlacement, divs []ship.SplitDivider) {
	t.Helper()
	rects := make([]ship.Rect, 0, len(tiles)+len(divs))
	for _, tile := range tiles {
		if tile.Rect.Empty() || !inBounds(vp, tile.Rect) {
			t.Fatalf("iter %d: tile %+v out of bounds %+v", iter, tile, vp)
		}
		rects = append(rects, tile.Rect)
	}
	for _, div := range divs {
		if div.Rect.Empty() || !inBounds(vp, div.Rect) {
			t.Fatalf("iter %d: divider %+v out of bounds %+v", iter, div, vp)
		}
		rects = append(rects, div.Rect)
	}
	for i := range rects {
		for j := i + 1; j < len(rects); j++ {
			if rectsOverlap(rects[i], rects[j]) {
				t.Fatalf("iter %d: rects overlap: %+v vs %+v", iter, rects[i], rects[j])
			}
		}
	}
}

func assertAreaEquals(t *testing.T, iter int, vp ship.Rect, tiles []ship.TilePlacement, divs []ship.SplitDivider) {
	t.Helper()
	area := 0
	for _, tile := range tiles {
		area += tile.Rect.W * tile.Rect.H
	}
	for _, div := range divs {
		area += div.Rect.W * div.Rect.H
	}
	if area != vp.W*vp.H {
		t.Fatalf("iter %d: covered area %d != viewport area %d", iter, area, vp.W*vp.H)
	}
}

func inBounds(outer, inner ship.Rect) bool {
	return inner.X >= outer.X &&
		inner.Y >= outer.Y &&
		inner.X+inner.W <= outer.X+outer.W &&
		inner.Y+inner.H <= outer.Y+outer.H
}

func rectsOverlap(a, b ship.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func TestSolveRectsSeamDividersAndSessionHelper(t *testing.T) {
	s := ship.NewSession(ship.SessionOptions{DocName: ship.DocHerdrApp})
	s.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live"},
		{Address: "t2", State: "live"},
		{Address: "t3", State: "live"},
	})
	s.CreateSpaceWithIDs("", "sp1", "main", "/tmp", "tb1", "1", "t1")
	_, _ = s.SplitFocused(ship.NodeRow, "t2")
	_, _ = s.SplitFocused(ship.NodeColumn, "t3")

	vp := ship.Rect{X: 0, Y: 0, W: 80, H: 24}
	tiles, divs := s.SolveActiveTabSeam(vp)
	if len(tiles) != 3 || len(divs) != 2 {
		t.Fatalf("SolveActiveTabSeam = (%d tiles, %d divs), want (3, 2)", len(tiles), len(divs))
	}
	// Adjacent tiles touch with zero gap cells; total tile area == full viewport area.
	area := 0
	for _, tp := range tiles {
		area += tp.Rect.W * tp.Rect.H
	}
	if area != vp.W*vp.H {
		t.Fatalf("seam tile area = %d, want full viewport %d", area, vp.W*vp.H)
	}
	// Vertical seam divider is 2 cols wide straddling right edge of tile 0 and left edge of tile 1.
	if divs[0].Axis != ship.NodeRow || divs[0].Rect.W != 2 || divs[0].Rect.X != tiles[0].Rect.X+tiles[0].Rect.W-1 {
		t.Fatalf("unexpected vertical seam divider: %+v (t0=%+v)", divs[0], tiles[0].Rect)
	}
	// Horizontal seam divider is 2 rows tall straddling bottom edge of tile 1 and top edge of tile 2.
	if divs[1].Axis != ship.NodeColumn || divs[1].Rect.H != 2 || divs[1].Rect.Y != tiles[1].Rect.Y+tiles[1].Rect.H-1 {
		t.Fatalf("unexpected horizontal seam divider: %+v (t1=%+v)", divs[1], tiles[1].Rect)
	}
}
