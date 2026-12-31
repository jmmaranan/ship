package ship_test

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/jmmaranan/ship"
)

func leaf(id, term string) *ship.Node {
	return &ship.Node{
		ID:      id,
		Type:    ship.NodeBlock,
		Content: &ship.NodeContent{Terminal: term},
	}
}

func assertApprox(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %.12f, want %.12f", label, got, want)
	}
}

func assertWeightsSumToOne(t *testing.T, children []*ship.Node) {
	t.Helper()
	sum := 0.0
	for i, c := range children {
		if c.Size == nil || c.Size.Weight == nil {
			t.Fatalf("child[%d] %s missing Weight", i, c.ID)
		}
		if c.Size.Px != nil {
			t.Fatalf("child[%d] %s must clear Px after weight normalization", i, c.ID)
		}
		if err := c.Size.Validate(); err != nil {
			t.Fatalf("child[%d] %s invalid NodeSize: %v", i, c.ID, err)
		}
		sum += *c.Size.Weight
	}
	assertApprox(t, "weight sum", sum, 1.0)
}

func TestInsertOrWrapSplitValidation(t *testing.T) {
	t.Parallel()

	root := leaf("b1", "t1")
	if _, err := ship.InsertOrWrapSplit(nil, "b1", ship.NodeRow, "w", leaf("b2", "t2")); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("nil root err = %v, want ErrInvalid", err)
	}
	if _, err := ship.InsertOrWrapSplit(root, "b1", ship.NodeStack, "w", leaf("b2", "t2")); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("invalid axis err = %v, want ErrInvalid", err)
	}
	if _, err := ship.InsertOrWrapSplit(root, "missing", ship.NodeRow, "w", leaf("b2", "t2")); !ship.IsErrorKind(err, ship.ErrNotFound) {
		t.Fatalf("missing target err = %v, want ErrNotFound", err)
	}
}

func mustSplit(t *testing.T, root *ship.Node, targetID string, axis ship.NodeType, wrapperID string, newLeaf *ship.Node) *ship.Node {
	t.Helper()
	next, err := ship.InsertOrWrapSplit(root, targetID, axis, wrapperID, newLeaf)
	if err != nil {
		t.Fatalf("InsertOrWrapSplit(%s, %s): %v", targetID, axis, err)
	}
	return next
}

func TestInsertOrWrapSplitNaryAndPerpendicular(t *testing.T) {
	t.Parallel()

	root := mustSplit(t, leaf("b1", "t1"), "b1", ship.NodeRow, "r1", leaf("b2", "t2"))
	if root.ID != "r1" || root.Type != ship.NodeRow || len(root.Children) != 2 {
		t.Fatalf("unexpected root after first split: %+v", root)
	}
	assertWeightsSumToOne(t, root.Children)
	assertApprox(t, "b1", *root.Children[0].Size.Weight, 0.5)
	assertApprox(t, "b2", *root.Children[1].Size.Weight, 0.5)

	root = mustSplit(t, root, "b2", ship.NodeRow, "r-unused", leaf("b3", "t3"))
	if root.ID != "r1" || len(root.Children) != 3 {
		t.Fatalf("same-axis split should stay flat in r1, got id=%s len=%d", root.ID, len(root.Children))
	}
	assertWeightsSumToOne(t, root.Children)
	assertApprox(t, "1/3", *root.Children[0].Size.Weight, 1.0/3.0)

	root = mustSplit(t, root, "b3", ship.NodeRow, "r-unused2", leaf("b4", "t4"))
	if len(root.Children) != 4 {
		t.Fatalf("expected 4 flat children, got %d", len(root.Children))
	}
	assertWeightsSumToOne(t, root.Children)
	assertApprox(t, "1/4", *root.Children[3].Size.Weight, 0.25)

	// Perpendicular split wraps b2 inheriting its 0.25 slot weight.
	root = mustSplit(t, root, "b2", ship.NodeColumn, "c1", leaf("b5", "t5"))
	col := root.Children[1]
	if col.ID != "c1" || col.Type != ship.NodeColumn || len(col.Children) != 2 {
		t.Fatalf("expected wrapped column c1, got %+v", col)
	}
	assertApprox(t, "c1 inherited weight", *col.Size.Weight, 0.25)
	assertWeightsSumToOne(t, col.Children)
	if got := root.DescendFocus(); got == nil || got.ID != "b5" {
		t.Fatalf("DescendFocus = %+v, want b5", got)
	}
}

func TestFixWeightsSkipsFixedPxSiblings(t *testing.T) {
	t.Parallel()

	pxNode := leaf("px", "t0")
	pxNode.Size = ship.PxSize(200)
	b1 := leaf("b1", "t1")
	b1.Size = ship.WeightSize(0.6)
	b2 := leaf("b2", "t2")
	children := []*ship.Node{pxNode, b1, b2}

	ship.FixWeights(children)
	if pxNode.Size.Px == nil || *pxNode.Size.Px != 200 || pxNode.Size.Weight != nil {
		t.Fatalf("FixWeights must leave fixed-Px sibling untouched: %+v", pxNode.Size)
	}
	assertApprox(t, "b1", *b1.Size.Weight, 0.5)
	assertApprox(t, "b2", *b2.Size.Weight, 0.5)
}

func TestFlattenRootPreservedAndMetadataMerged(t *testing.T) {
	t.Parallel()

	// Top-level 1-child NodeRow (herdr-app Tab.Root) must NOT unwrap.
	tabRoot := &ship.Node{
		ID:       "tb-1",
		Type:     ship.NodeRow,
		Children: []*ship.Node{leaf("only", "t1")},
	}
	if flat := ship.Flatten(tabRoot); flat == nil || flat.ID != "tb-1" || flat.Type != ship.NodeRow {
		t.Fatalf("Flatten must retain top-level 1-child NodeRow, got %+v", flat)
	}

	// Empty root returns nil so caller can close the tab.
	emptyRoot := &ship.Node{ID: "tb-empty", Type: ship.NodeRow}
	if flat := ship.Flatten(emptyRoot); flat != nil {
		t.Fatalf("Flatten empty root = %+v, want nil", flat)
	}

	// Interior 1-child wrapper with Title stays; plain interior wrapper unwraps merging Size.Extra.
	titled := &ship.Node{
		ID:       "w-titled",
		Type:     ship.NodeColumn,
		Title:    "sidebar",
		Children: []*ship.Node{leaf("b1", "t1")},
	}
	childWithExtra := leaf("b2", "t2")
	childWithExtra.Size = &ship.NodeSize{Extra: map[string]json.RawMessage{"min": json.RawMessage(`10`)}}
	plainWrap := &ship.Node{
		ID:       "w-plain",
		Type:     ship.NodeColumn,
		Size:     &ship.NodeSize{Weight: ship.WeightSize(0.4).Weight, Extra: map[string]json.RawMessage{"max": json.RawMessage(`90`)}},
		Children: []*ship.Node{childWithExtra},
	}
	root := &ship.Node{
		ID:       "root",
		Type:     ship.NodeRow,
		Children: []*ship.Node{titled, plainWrap},
	}
	flat := ship.Flatten(root)
	if flat.Children[0].ID != "w-titled" || flat.Children[1].ID != "b2" {
		t.Fatalf("unexpected Flatten children: %s, %s", flat.Children[0].ID, flat.Children[1].ID)
	}
	if string(flat.Children[1].Size.Extra["min"]) != `10` || string(flat.Children[1].Size.Extra["max"]) != `90` {
		t.Fatalf("merged Size.Extra lost: %+v", flat.Children[1].Size.Extra)
	}
}

func TestFlattenPreservesStackAndExtra(t *testing.T) {
	t.Parallel()

	modBlock := &ship.Node{
		ID:      "mod1",
		Type:    ship.NodeBlock,
		Content: &ship.NodeContent{Extra: map[string]json.RawMessage{"Mod": json.RawMessage(`"files"`)}},
	}
	singleStack := &ship.Node{
		ID:       "st1",
		Type:     ship.NodeStack,
		Children: []*ship.Node{leaf("b1", "t1")},
	}
	emptyStack := &ship.Node{ID: "st-empty", Type: ship.NodeStack}
	extraRow := &ship.Node{
		ID:       "r-extra",
		Type:     ship.NodeRow,
		Extra:    map[string]json.RawMessage{"cloned_from": json.RawMessage(`"r0"`)},
		Size:     ship.WeightSize(0.5),
		Children: []*ship.Node{leaf("b2", "t2"), leaf("b3", "t3")},
	}
	plainRow := &ship.Node{
		ID:       "r-plain",
		Type:     ship.NodeRow,
		Size:     ship.WeightSize(0.5),
		Children: []*ship.Node{leaf("b4", "t4"), leaf("b5", "t5")},
	}

	root := &ship.Node{
		ID:       "root",
		Type:     ship.NodeRow,
		Children: []*ship.Node{modBlock, singleStack, emptyStack, extraRow, plainRow},
	}
	flat := ship.Flatten(root)
	gotIDs := make([]string, len(flat.Children))
	for i, c := range flat.Children {
		gotIDs[i] = c.ID
	}
	wantIDs := []string{"mod1", "st1", "r-extra", "b4", "b5"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("Flatten children = %v, want %v", gotIDs, wantIDs)
	}
	assertWeightsSumToOne(t, flat.Children)
}

func TestStackActiveSyncAndFallbackScan(t *testing.T) {
	t.Parallel()

	st := &ship.Node{
		ID:       "st1",
		Type:     ship.NodeStack,
		Active:   "b2",
		Children: []*ship.Node{leaf("b1", "t1"), leaf("b2", "t2"), leaf("b3", "t3")},
	}
	st.SyncFocusOrder()
	if !reflect.DeepEqual(st.FocusOrder, []string{"b2", "b1", "b3"}) || st.Active != "b2" {
		t.Fatalf("SyncFocusOrder should seed from Active: order=%v active=%q", st.FocusOrder, st.Active)
	}
	// ActiveChild scans past stale FocusOrder[0].
	st.FocusOrder = []string{"gone", "b3", "b1"}
	if got := st.ActiveChild(); got == nil || got.ID != "b3" {
		t.Fatalf("ActiveChild fallback scan = %+v, want b3", got)
	}
}

func mustStack(t *testing.T, root *ship.Node, targetID, stackID string, newLeaf *ship.Node) *ship.Node {
	t.Helper()
	next, err := ship.StackNode(root, targetID, stackID, newLeaf)
	if err != nil {
		t.Fatalf("StackNode(%s): %v", targetID, err)
	}
	return next
}

func TestStackUnstackAndCycle(t *testing.T) {
	t.Parallel()

	root := mustStack(t, leaf("b1", "t1"), "b1", "st1", nil)
	if root.Type != ship.NodeStack || len(root.Children) != 1 || root.Active != "b1" {
		t.Fatalf("1-child StackNode = %+v", root)
	}
	root = mustStack(t, root, "b1", "st2", nil)
	if root.ID != "st1" {
		t.Fatalf("expected idempotent 1-child stack, got %+v", root)
	}
	root = mustStack(t, root, "b1", "st-unused", leaf("b2", "t2"))
	if len(root.Children) != 2 || root.Active != "b2" {
		t.Fatalf("expected stack join with Active=b2, got %+v", root)
	}
	root = mustStack(t, root, "b2", "st-unused", leaf("b3", "t3"))
	if len(root.Children) != 3 {
		t.Fatalf("expected 3 children in stack, got %+v", root)
	}
	if got := ship.CycleStack(root, "b3", 1); got != "b1" || root.Active != "b1" {
		t.Fatalf("CycleStack(+1) wrap = (%q, active=%q), want b1", got, root.Active)
	}
	if got := ship.CycleStack(root, "b1", -1); got != "b3" || root.Active != "b3" {
		t.Fatalf("CycleStack(-1) wrap = (%q, active=%q), want b3", got, root.Active)
	}
}

func TestCycleStackSkipsNestedSingleChildStack(t *testing.T) {
	t.Parallel()

	// stack[stack[B], X] (repro from GitHub issue #4).
	root := &ship.Node{
		ID:         "st-outer",
		Type:       ship.NodeStack,
		Active:     "st-inner",
		FocusOrder: []string{"st-inner", "nx"},
		Children: []*ship.Node{
			{
				ID:         "st-inner",
				Type:       ship.NodeStack,
				Active:     "nb",
				FocusOrder: []string{"nb"},
				Children:   []*ship.Node{leaf("nb", "tb")},
			},
			leaf("nx", "tx"),
		},
	}
	if got := ship.CycleStack(root, "nb", 1); got != "nx" || root.Active != "nx" {
		t.Fatalf("CycleStack(+1) from nested 1-child stack = (%q, active=%q), want nx", got, root.Active)
	}
	if got := ship.CycleStack(root, "nx", 1); got != "nb" || root.Active != "st-inner" {
		t.Fatalf("CycleStack(+1) wrap back into nested stack = (%q, active=%q), want (nb, st-inner)", got, root.Active)
	}
	if got := ship.CycleStack(root, "nb", -1); got != "nx" || root.Active != "nx" {
		t.Fatalf("CycleStack(-1) from nested 1-child stack = (%q, active=%q), want nx", got, root.Active)
	}
}

func TestStackAndUnstackOnNestedSingleChildStacks(t *testing.T) {
	t.Parallel()

	// (a) stack[stack[B], X] + focus B + StackNode(new) inserts into outer stack after inner wrapper.
	root := &ship.Node{
		ID:         "st-outer",
		Type:       ship.NodeStack,
		Active:     "st-inner",
		FocusOrder: []string{"st-inner", "nx"},
		Children: []*ship.Node{
			{
				ID:         "st-inner",
				Type:       ship.NodeStack,
				Active:     "nb",
				FocusOrder: []string{"nb"},
				Children:   []*ship.Node{leaf("nb", "tb")},
			},
			leaf("nx", "tx"),
		},
	}
	root = mustStack(t, root, "nb", "st-unused", leaf("nnew", "tnew"))
	if len(root.Children) != 3 || root.Children[0].ID != "st-inner" || root.Children[1].ID != "nnew" || root.Children[2].ID != "nx" {
		t.Fatalf("StackNode on nested 1-child stack misplaced new leaf: %+v", root.Children)
	}
	if root.Active != "nnew" {
		t.Fatalf("outer stack active = %q, want nnew", root.Active)
	}
	if got := ship.CycleStack(root, "nb", 1); got != "nnew" {
		t.Fatalf("CycleStack(+1) from nb = %q, want nnew", got)
	}
	if got := ship.CycleStack(root, "nnew", 1); got != "nx" {
		t.Fatalf("CycleStack(+1) from nnew = %q, want nx", got)
	}
	if got := ship.CycleStack(root, "nx", 1); got != "nb" {
		t.Fatalf("CycleStack(+1) wrap from nx = %q, want nb", got)
	}

	// (b) stack[stack[B], X] + UnstackNode(B) unstacks outer stack in one press and unwraps 1-child wrapper.
	assertUnstackNestedOuter(t)

	// (c) Standalone stack[B] keeps working for both StackNode(new) and UnstackNode.
	assertStandaloneSingleChildStackOps(t)

	// (d) Deeper nesting stack[stack[stack[B]], X] with nil entries.
	assertDeepNestedSingleChildStackOps(t)

	// (e) Split boundary stops contiguous walk: stOuter[row[stSolo[B], C], X] targets stSolo.
	assertSplitStopsStackWalk(t)
}

func assertUnstackNestedOuter(t *testing.T) {
	t.Helper()
	nested := &ship.Node{
		ID:         "st-outer",
		Type:       ship.NodeStack,
		Active:     "st-inner",
		FocusOrder: []string{"st-inner", "nx"},
		Children: []*ship.Node{
			{
				ID:         "st-inner",
				Type:       ship.NodeStack,
				Active:     "nb",
				FocusOrder: []string{"nb"},
				Children:   []*ship.Node{leaf("nb", "tb")},
			},
			leaf("nx", "tx"),
		},
	}
	unstacked, ok := ship.UnstackNode(nested, "nb")
	if !ok || unstacked.Type != ship.NodeRow || len(unstacked.Children) != 2 {
		t.Fatalf("UnstackNode on nested 1-child stack = (%+v, %v), want NodeRow with 2 children", unstacked, ok)
	}
	if unstacked.Children[0].ID != "nb" || unstacked.Children[1].ID != "nx" {
		t.Fatalf("UnstackNode left 1-child wrapper behind: [%s, %s], want [nb, nx]", unstacked.Children[0].ID, unstacked.Children[1].ID)
	}
	if unstacked.FocusOrder[0] != "nb" {
		t.Fatalf("UnstackNode lost focus on nb: FocusOrder=%v", unstacked.FocusOrder)
	}
}

func assertStandaloneSingleChildStackOps(t *testing.T) {
	t.Helper()
	solo := mustStack(t, leaf("nb", "tb"), "nb", "st-solo", nil)
	solo, err := ship.StackNode(solo, "nb", "st-unused", nil)
	if err != nil || solo.ID != "st-solo" || len(solo.Children) != 1 {
		t.Fatalf("StackNode(nil) on standalone 1-child stack = (%+v, %v), want idempotent no-op", solo, err)
	}
	// Standalone root stack[B]: UnstackNode converts the root stack to NodeRow[B]
	// (preserving Flatten's root container invariant, with zero NodeStack left).
	soloUnstacked, ok := ship.UnstackNode(solo, "nb")
	if !ok || soloUnstacked.Type != ship.NodeRow || len(soloUnstacked.Children) != 1 || soloUnstacked.Children[0].ID != "nb" {
		t.Fatalf("UnstackNode on standalone stack[B] = (%+v, %v), want NodeRow[nb]", soloUnstacked, ok)
	}
	if _, again := ship.UnstackNode(soloUnstacked, "nb"); again {
		t.Fatal("second UnstackNode on standalone row[nb] should be a no-op")
	}
	solo2 := mustStack(t, leaf("nb", "tb"), "nb", "st-solo2", nil)
	solo2 = mustStack(t, solo2, "nb", "st-unused", leaf("nnew", "tnew"))
	if solo2.ID != "st-solo2" || len(solo2.Children) != 2 {
		t.Fatalf("StackNode(new) on standalone stack[B] = %+v, want [nb, nnew] in st-solo2", solo2)
	}
}

func assertDeepNestedSingleChildStackOps(t *testing.T) {
	t.Helper()
	deep := &ship.Node{
		ID:         "st-outer",
		Type:       ship.NodeStack,
		Active:     "st-mid",
		FocusOrder: []string{"st-mid", "nx"},
		Children: []*ship.Node{
			nil,
			{
				ID:         "st-mid",
				Type:       ship.NodeStack,
				Active:     "st-in",
				FocusOrder: []string{"st-in"},
				Children: []*ship.Node{
					nil,
					{
						ID:         "st-in",
						Type:       ship.NodeStack,
						Active:     "nb",
						FocusOrder: []string{"nb"},
						Children:   []*ship.Node{leaf("nb", "tb")},
					},
				},
			},
			leaf("nx", "tx"),
		},
	}
	deep = mustStack(t, deep, "nb", "st-unused", leaf("nnew", "tnew"))
	if deep.ID != "st-outer" || deep.Active != "nnew" || deep.Children[2].ID != "nnew" {
		t.Fatalf("StackNode on deep nested 1-child stack failed: %+v", deep)
	}
	deepUn, ok := ship.UnstackNode(deep, "nb")
	if !ok || deepUn.Type != ship.NodeRow || len(deepUn.Children) != 3 {
		t.Fatalf("UnstackNode on deep nested stack = (%+v, %v), want NodeRow with 3 non-nil children", deepUn, ok)
	}
	if deepUn.Children[0].ID != "nb" || deepUn.Children[1].ID != "nnew" || deepUn.Children[2].ID != "nx" {
		t.Fatalf("UnstackNode deep left wrapper: [%s, %s, %s]", deepUn.Children[0].ID, deepUn.Children[1].ID, deepUn.Children[2].ID)
	}
}

func assertSplitStopsStackWalk(t *testing.T) {
	t.Helper()
	withSplit := &ship.Node{
		ID:     "st-outer",
		Type:   ship.NodeStack,
		Active: "row1",
		Children: []*ship.Node{
			{
				ID:   "row1",
				Type: ship.NodeRow,
				Children: []*ship.Node{
					{
						ID:       "st-solo",
						Type:     ship.NodeStack,
						Active:   "nb",
						Children: []*ship.Node{leaf("nb", "tb")},
					},
					leaf("nc", "tc"),
				},
			},
			leaf("nx", "tx"),
		},
	}
	withSplit = mustStack(t, withSplit, "nb", "st-unused", leaf("nnew", "tnew"))
	soloBranch := withSplit.Children[0].Children[0]
	if soloBranch.ID != "st-solo" || len(soloBranch.Children) != 2 {
		t.Fatalf("StackNode crossed NodeRow boundary: outer=%+v solo=%+v", withSplit.Children, soloBranch)
	}
}

func TestRemoveBackgroundDoesNotStealFocus(t *testing.T) {
	t.Parallel()

	root := &ship.Node{
		ID:       "r1",
		Type:     ship.NodeRow,
		Children: []*ship.Node{leaf("b1", "t1"), leaf("b2", "t2"), leaf("b3", "t3")},
	}
	ship.FixWeights(root.Children)
	root.RecordFocus("b1")
	root.RecordFocus("b2")

	var next string
	var removed bool
	root, next, removed = ship.RemoveNode(root, "b3", "b2")
	if !removed || next != "b2" {
		t.Fatalf("removing unfocused b3 stole focus: next=%q removed=%v", next, removed)
	}
	if root.FocusOrder[0] != "b2" {
		t.Fatalf("FocusOrder[0] changed from b2 to %q", root.FocusOrder[0])
	}

	// Removing focused b2 falls back to MRU b1.
	root, next, removed = ship.RemoveNode(root, "b2", "b2")
	if !removed || next != "b1" || root.ID != "r1" || len(root.Children) != 1 {
		t.Fatalf("removing focused b2 = (%+v, %q, %v)", root, next, removed)
	}
}

func TestSwapResizeAndCarryFocusOrder(t *testing.T) {
	t.Parallel()

	root := &ship.Node{
		ID:         "st1",
		Type:       ship.NodeStack,
		FocusOrder: []string{"b2", "b1", "b3"},
		Active:     "b2",
		Children:   []*ship.Node{leaf("b1", "t1"), leaf("b2", "t2"), leaf("b3", "t3")},
	}
	if !ship.SwapNodes(root, "b1", "b3") {
		t.Fatal("SwapNodes failed")
	}
	if !reflect.DeepEqual(root.FocusOrder, []string{"b2", "b3", "b1"}) || root.Active != "b2" {
		t.Fatalf("SwapNodes must swap FocusOrder in-place without changing Active: order=%v active=%q", root.FocusOrder, root.Active)
	}

	// Small-sum ResizeAdjacent (3 siblings, 0.02 + 0.02 <= 2*0.05) returns false without mutating.
	small := &ship.Node{
		ID:       "r-small",
		Type:     ship.NodeRow,
		Children: []*ship.Node{leaf("a", "1"), leaf("b", "2"), leaf("c", "3")},
	}
	aW, bW, cW := 0.02, 0.02, 0.96
	small.Children[0].Size = &ship.NodeSize{Weight: &aW}
	small.Children[1].Size = &ship.NodeSize{Weight: &bW}
	small.Children[2].Size = &ship.NodeSize{Weight: &cW}
	if ship.ResizeAdjacent(small, 0, 0.01, 0.05) {
		t.Fatal("ResizeAdjacent with w[i]+w[i+1] <= 2*effMin must return false")
	}
	assertApprox(t, "a unchanged", *small.Children[0].Size.Weight, 0.02)

	// 20-pane container scales effMin to 0.5/20 = 0.025 so resizing still works.
	twenty := &ship.Node{ID: "r-20", Type: ship.NodeRow, Children: make([]*ship.Node, 20)}
	for i := range 20 {
		twenty.Children[i] = leaf("p"+string(rune('a'+i)), "t")
	}
	ship.FixWeights(twenty.Children)
	if !ship.ResizeAdjacent(twenty, 0, 0.02, 0.05) {
		t.Fatal("20-pane container should allow resize using scaled effMin")
	}

	// CarryFocusOrder preserves active stack tab across reload.
	prev := &ship.Node{
		ID:         "r1",
		Type:       ship.NodeRow,
		FocusOrder: []string{"st1", "b1"},
		Children: []*ship.Node{
			leaf("b1", "t1"),
			{ID: "st1", Type: ship.NodeStack, FocusOrder: []string{"b3", "b2"}, Active: "b3", Children: []*ship.Node{leaf("b2", "t2"), leaf("b3", "t3")}},
		},
	}
	dst := &ship.Node{
		ID:   "r1",
		Type: ship.NodeRow,
		Children: []*ship.Node{
			leaf("b1", "t1"),
			{ID: "st1", Type: ship.NodeStack, Children: []*ship.Node{leaf("b2", "t2"), leaf("b3", "t3"), leaf("b4", "t4")}},
		},
	}
	ship.CarryFocusOrder(dst, prev)
	if !reflect.DeepEqual(dst.Children[1].FocusOrder, []string{"b3", "b2", "b4"}) || dst.Children[1].Active != "b3" {
		t.Fatalf("CarryFocusOrder mismatch: order=%v active=%q", dst.Children[1].FocusOrder, dst.Children[1].Active)
	}
}

func TestUnstackPxEqualizeSpliceAndBackgroundRemove(t *testing.T) {
	t.Parallel()

	// Unstack root stack and nested stack inside row.
	rootStack := &ship.Node{
		ID:       "st-root",
		Type:     ship.NodeStack,
		Children: []*ship.Node{leaf("a", "t1"), leaf("b", "t2")},
	}
	unstacked, ok := ship.UnstackNode(rootStack, "a")
	if !ok || unstacked.Type != ship.NodeRow || len(unstacked.Children) != 2 {
		t.Fatalf("UnstackNode root = (%+v, %v)", unstacked, ok)
	}
	assertWeightsSumToOne(t, unstacked.Children)

	nested := &ship.Node{
		ID:   "r-top",
		Type: ship.NodeRow,
		Children: []*ship.Node{
			{ID: "px", Type: ship.NodeBlock, Size: ship.PxSize(160)},
			{ID: "st-in", Type: ship.NodeStack, Size: ship.WeightSize(0.5), FocusOrder: []string{"s2", "s1"}, Children: []*ship.Node{leaf("s1", "1"), leaf("s2", "2")}},
			{ID: "other", Type: ship.NodeBlock, Size: ship.WeightSize(0.5)},
		},
	}
	nested, ok = ship.UnstackNode(nested, "s2")
	if !ok || len(nested.Children) != 4 {
		t.Fatalf("UnstackNode nested = (%+v, %v)", nested, ok)
	}
	if !ship.EqualizeWeights(nested, "") || *nested.Children[0].Size.Px != 160 {
		t.Fatalf("EqualizeWeights must preserve fixed Px sibling: %+v", nested.Children[0].Size)
	}
	if !ship.EqualizeWeights(nested, "r-top") || ship.EqualizeWeights(nested, "missing") {
		t.Fatal("EqualizeWeights scoped check failed")
	}
	assertResizeAdjacentPx(t, nested)
}

func assertResizeAdjacentPx(t *testing.T, nested *ship.Node) {
	t.Helper()
	if !ship.ResizeAdjacentPx(nested, 0, 16) || *nested.Children[0].Size.Px != 176 {
		t.Fatalf("ResizeAdjacentPx failed: %+v", nested.Children[0].Size)
	}
	dualPx := &ship.Node{
		ID:       "r-dual",
		Type:     ship.NodeRow,
		Children: []*ship.Node{{ID: "x", Type: ship.NodeBlock, Size: ship.PxSize(100)}, {ID: "y", Type: ship.NodeBlock, Size: ship.PxSize(100)}},
	}
	if !ship.ResizeAdjacentPx(dualPx, 0, 20) || *dualPx.Children[0].Size.Px != 120 || *dualPx.Children[1].Size.Px != 80 {
		t.Fatalf("dual ResizeAdjacentPx mismatch: %v, %v", *dualPx.Children[0].Size.Px, *dualPx.Children[1].Size.Px)
	}
	if ship.ResizeAdjacentPx(dualPx, 0, 0) {
		t.Fatal("zero deltaPx should return false")
	}
}

func TestFlattenSpliceCrossSwapAndBackgroundRemove(t *testing.T) {
	t.Parallel()

	// Flatten materializes unweighted sibling shares before same-axis splice (0.50 stays 0.50).
	spliceRoot := &ship.Node{
		ID:   "r-sp",
		Type: ship.NodeRow,
		Children: []*ship.Node{
			leaf("left", "1"),
			{ID: "wrap", Type: ship.NodeRow, Children: []*ship.Node{leaf("m1", "2"), leaf("m2", "3")}},
		},
	}
	spliced := ship.Flatten(spliceRoot)
	assertApprox(t, "left kept 0.50", *spliced.Children[0].Size.Weight, 0.5)
	assertApprox(t, "m1 got 0.25", *spliced.Children[1].Size.Weight, 0.25)
	assertApprox(t, "m2 got 0.25", *spliced.Children[2].Size.Weight, 0.25)

	// FlattenTabRoot preserves already-empty split root and converts nil/empty nested roots to non-nil NodeRow.
	assertFlattenTabRootEmptyCases(t)

	// Cross-parent SwapNodes updates parent FocusOrder and Active in-place.
	colRoot := &ship.Node{
		ID:   "c-swap",
		Type: ship.NodeColumn,
		Children: []*ship.Node{
			{ID: "stA", Type: ship.NodeStack, FocusOrder: []string{"la"}, Active: "la", Children: []*ship.Node{leaf("la", "1")}},
			{ID: "stB", Type: ship.NodeStack, FocusOrder: []string{"lb"}, Active: "lb", Children: []*ship.Node{leaf("lb", "2")}},
		},
	}
	if !ship.SwapNodes(colRoot, "la", "lb") || colRoot.Children[0].Active != "lb" || colRoot.Children[1].Active != "la" {
		t.Fatalf("cross-parent SwapNodes failed: %+v / %+v", colRoot.Children[0], colRoot.Children[1])
	}
	if got := ship.Navigate(colRoot, "lb", ship.NavDown); got != "la" {
		t.Fatalf("Navigate down = %q, want la", got)
	}
	if got := ship.Navigate(colRoot, "la", ship.NavUp); got != "lb" {
		t.Fatalf("Navigate up = %q, want lb", got)
	}

	// RemoveNode with empty currentFocusID preserves background tab's remembered DescendFocus leaf.
	bg := &ship.Node{
		ID:         "st-bg",
		Type:       ship.NodeStack,
		FocusOrder: []string{"x2", "x1", "x3"},
		Active:     "x2",
		Children:   []*ship.Node{leaf("x1", "1"), leaf("x2", "2"), leaf("x3", "3")},
	}
	bg, next, removed := ship.RemoveNode(bg, "x3", "")
	if !removed || next != "x2" || bg.Active != "x2" {
		t.Fatalf("RemoveNode background tab stole focus: next=%q active=%q", next, bg.Active)
	}
}

func assertFlattenTabRootEmptyCases(t *testing.T) {
	t.Helper()
	empty := ship.FlattenTabRoot(&ship.Node{ID: "tb-1", Type: ship.NodeRow, Children: []*ship.Node{}}, "tb-1")
	if empty == nil || empty.ID != "tb-1" || len(empty.Children) != 0 {
		t.Fatalf("FlattenTabRoot empty = %+v", empty)
	}
	nestedEmpty := ship.FlattenTabRoot(&ship.Node{ID: "tb-2", Type: ship.NodeRow, Children: []*ship.Node{{ID: "c", Type: ship.NodeColumn}}}, "tb-2")
	if nestedEmpty == nil || nestedEmpty.ID != "tb-2" || nestedEmpty.Type != ship.NodeRow {
		t.Fatalf("FlattenTabRoot nested empty = %+v", nestedEmpty)
	}
	emptyStack := ship.FlattenTabRoot(&ship.Node{ID: "st", Type: ship.NodeStack}, "tb-3")
	if emptyStack == nil || emptyStack.ID != "tb-3" || emptyStack.Type != ship.NodeRow {
		t.Fatalf("FlattenTabRoot empty stack = %+v", emptyStack)
	}
}
