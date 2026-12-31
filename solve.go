package ship

import (
	"math"
	"slices"
)

const (
	nominalColPx = 8.0
	nominalRowPx = 16.0
)

// SolveOptions configures viewport projection for SolveRects.
type SolveOptions struct {
	// Machine qualifies local NodeContent.Terminal IDs as "<machine>/<terminal-id>" when non-empty.
	Machine string
	// ZoomNodeID, when non-empty and matching a node in root, projects only that node's
	// active leaf across the entire viewport with zero SplitDividers.
	ZoomNodeID string
	// DividerCells is the split border thickness in cells (0 defaults to 1; negative clamped to 0).
	DividerCells int
	// SeamDividers, when true and effective DividerCells is 0, emits 2-cell-thick
	// border-straddling SplitDividers at each seam between touching split siblings.
	SeamDividers bool
}

type solveCfg struct {
	machine      string
	div          int
	seamDividers bool
}

type stackContext struct {
	nodeID   string
	members  []string
	activeID string
}

// SolveRects projects root onto viewport, returning visible leaf TilePlacements in spatial
// traversal order and 1-cell SplitDividers between adjacent row/column siblings.
// StackNodeID, StackMembers, and ActiveID are populated on every TilePlacement belonging
// to a NodeStack so callers can compute the header bar bounds as their union rect.
// SolveRects is strictly read-only and never mutates any Node, Size, or FocusOrder.
func SolveRects(root *Node, viewport Rect, opts SolveOptions) ([]TilePlacement, []SplitDivider) {
	if root == nil || viewport.Empty() {
		return nil, nil
	}
	if opts.ZoomNodeID != "" {
		if target := root.FindByID(opts.ZoomNodeID); target != nil {
			leaf := target.DescendFocus()
			if leaf == nil {
				return nil, nil
			}
			return []TilePlacement{buildTilePlacement(leaf, viewport, opts.Machine, stackContext{})}, nil
		}
	}
	div := 1
	if opts.DividerCells > 0 {
		div = opts.DividerCells
	} else if opts.DividerCells < 0 {
		div = 0
	}
	var tiles []TilePlacement
	var dividers []SplitDivider
	cfg := solveCfg{
		machine:      opts.Machine,
		div:          div,
		seamDividers: opts.SeamDividers,
	}
	solveNode(root, viewport, cfg, stackContext{}, &tiles, &dividers)
	return tiles, dividers
}

func solveNode(
	n *Node,
	rect Rect,
	cfg solveCfg,
	stack stackContext,
	tiles *[]TilePlacement,
	dividers *[]SplitDivider,
) {
	if n == nil || rect.Empty() {
		return
	}
	switch n.Type {
	case NodeBlock:
		*tiles = append(*tiles, buildTilePlacement(n, rect, cfg.machine, stack))
	case NodeStack:
		solveStack(n, rect, cfg, stack, tiles, dividers)
	case NodeRow, NodeColumn:
		solveSplit(n, rect, cfg, stack, tiles, dividers)
	}
}

func solveStack(
	n *Node,
	rect Rect,
	cfg solveCfg,
	stack stackContext,
	tiles *[]TilePlacement,
	dividers *[]SplitDivider,
) {
	active := n.ActiveChild()
	if active == nil {
		return
	}
	members := make([]string, 0, len(n.Children))
	for _, c := range n.Children {
		if c != nil {
			members = append(members, c.ID)
		}
	}
	// Preserve any enclosing stack context when this stack has <= 1 member so
	// standalone 1-child stacks carry empty stack metadata and nested 1-child
	// stacks inside a larger NodeStack do not shadow the outer stack header.
	ctx := stack
	if len(members) >= 2 {
		ctx = stackContext{
			nodeID:   n.ID,
			members:  members,
			activeID: active.ID,
		}
	}
	solveNode(active, rect, cfg, ctx, tiles, dividers)
}

func solveSplit(
	n *Node,
	rect Rect,
	cfg solveCfg,
	stack stackContext,
	tiles *[]TilePlacement,
	dividers *[]SplitDivider,
) {
	children := nonNilChildren(n.Children)
	count := len(children)
	if count == 0 {
		return
	}
	isRow := n.Type == NodeRow
	totalSpan := rect.H
	origin := rect.Y
	if isRow {
		totalSpan = rect.W
		origin = rect.X
	}
	if count == 1 {
		solveNode(children[0], rect, cfg, stack, tiles, dividers)
		return
	}
	effDiv := cfg.div
	if totalSpan < count+(count-1)*effDiv {
		effDiv = 0
	}
	if totalSpan < count {
		solveTightSplit(&tightSplitArgs{
			children: children, rect: rect, isRow: isRow, origin: origin,
			totalSpan: totalSpan, cfg: cfg, stack: stack, tiles: tiles, dividers: dividers,
		})
		return
	}
	avail := totalSpan - (count-1)*effDiv
	sizes := allocateSplitSizes(children, avail, isRow)
	pos := origin
	for i, child := range children {
		childRect := axisRect(rect, isRow, pos, sizes[i])
		solveNode(child, childRect, cfg, stack, tiles, dividers)
		pos += sizes[i]
		if i < count-1 {
			if effDiv > 0 {
				*dividers = append(*dividers, SplitDivider{ParentID: n.ID, Index: i, Axis: n.Type, Rect: axisRect(rect, isRow, pos, effDiv), SpanCells: avail})
				pos += effDiv
			} else if cfg.seamDividers {
				*dividers = append(*dividers, SplitDivider{ParentID: n.ID, Index: i, Axis: n.Type, Rect: seamDividerRect(rect, isRow, pos), SpanCells: avail})
			}
		}
	}
}

func seamDividerRect(rect Rect, isRow bool, pos int) Rect {
	if isRow {
		start := max(rect.X, pos-1)
		w := min(2, rect.X+rect.W-start)
		return Rect{X: start, Y: rect.Y, W: max(0, w), H: rect.H}
	}
	start := max(rect.Y, pos-1)
	h := min(2, rect.Y+rect.H-start)
	return Rect{X: rect.X, Y: start, W: rect.W, H: max(0, h)}
}

type tightSplitArgs struct {
	children  []*Node
	rect      Rect
	isRow     bool
	origin    int
	totalSpan int
	cfg       solveCfg
	stack     stackContext
	tiles     *[]TilePlacement
	dividers  *[]SplitDivider
}

func solveTightSplit(a *tightSplitArgs) {
	for i := range a.totalSpan {
		childRect := axisRect(a.rect, a.isRow, a.origin+i, 1)
		solveNode(a.children[i], childRect, a.cfg, a.stack, a.tiles, a.dividers)
	}
}

// allocateSplitSizes allocates fixed-Px siblings first (leaving >= 1 cell for every
// weighted sibling), then distributes remaining cells across weighted siblings using
// 1-cell reservation and cumulative fixed-point rounding.
func allocateSplitSizes(children []*Node, avail int, isRow bool) []int {
	count := len(children)
	cellPx := nominalRowPx
	if isRow {
		cellPx = nominalColPx
	}
	sizes := make([]int, count)
	pxIdx := make([]int, 0, count)
	wtIdx := make([]int, 0, count)
	pxVals := make([]float64, 0, count)
	for i, c := range children {
		if isFixedPxChild(c) {
			pxIdx = append(pxIdx, i)
			pxVals = append(pxVals, *c.Size.Px)
		} else {
			wtIdx = append(wtIdx, i)
		}
	}
	if len(wtIdx) == 0 {
		pxSizes := distributeCells(avail, normalizePositive(pxVals))
		for k, idx := range pxIdx {
			sizes[idx] = pxSizes[k]
		}
		return sizes
	}
	pxCells := allocateFixedPx(pxVals, cellPx, avail-len(wtIdx))
	usedPx := 0
	for k, idx := range pxIdx {
		sizes[idx] = pxCells[k]
		usedPx += pxCells[k]
	}
	wtWeights := weightedSiblingShares(children, wtIdx)
	wtSizes := distributeCells(avail-usedPx, wtWeights)
	for k, idx := range wtIdx {
		sizes[idx] = wtSizes[k]
	}
	return sizes
}

func allocateFixedPx(pxVals []float64, cellPx float64, budget int) []int {
	n := len(pxVals)
	if n == 0 {
		return nil
	}
	out := make([]int, n)
	sum := 0
	for i, px := range pxVals {
		cells := max(1, int(math.Round(px/cellPx)))
		out[i] = cells
		sum += cells
	}
	if sum <= budget {
		return out
	}
	return distributeCells(budget, normalizePositive(pxVals))
}

func normalizePositive(vals []float64) []float64 {
	out := make([]float64, len(vals))
	sum := 0.0
	for _, v := range vals {
		if v > 0 {
			sum += v
		}
	}
	if sum <= 0 {
		return uniformWeights(out)
	}
	for i, v := range vals {
		out[i] = v / sum
	}
	return out
}

func weightedSiblingShares(children []*Node, indices []int) []float64 {
	count := len(indices)
	out := make([]float64, count)
	raw := make([]float64, count)
	weightedCount := 0
	sumPos := 0.0
	for k, idx := range indices {
		c := children[idx]
		if c.Size != nil && c.Size.Weight != nil && *c.Size.Weight > 0 {
			raw[k] = *c.Size.Weight
			weightedCount++
			sumPos += raw[k]
		}
	}
	if weightedCount == 0 || sumPos <= 0 {
		return uniformWeights(out)
	}
	newcomer := 1.0 / float64(count)
	scale := float64(weightedCount) / float64(count)
	for k := range count {
		if raw[k] <= 0 {
			out[k] = newcomer
		} else {
			out[k] = (raw[k] / sumPos) * scale
		}
	}
	return out
}

func distributeCells(avail int, weights []float64) []int {
	count := len(weights)
	rem := avail - count
	sizes := make([]int, count)
	cumW := 0.0
	prevExtra := 0
	for i, w := range weights {
		cumW += w
		if i == count-1 {
			cumW = 1.0
		}
		extraEnd := int(math.Round(cumW * float64(rem)))
		sizes[i] = 1 + (extraEnd - prevExtra)
		prevExtra = extraEnd
	}
	return sizes
}

func uniformWeights(out []float64) []float64 {
	eq := 1.0 / float64(len(out))
	for i := range out {
		out[i] = eq
	}
	return out
}

func nonNilChildren(children []*Node) []*Node {
	out := make([]*Node, 0, len(children))
	for _, c := range children {
		if c != nil {
			out = append(out, c)
		}
	}
	return out
}

func axisRect(parent Rect, isRow bool, pos, span int) Rect {
	if isRow {
		return Rect{X: pos, Y: parent.Y, W: span, H: parent.H}
	}
	return Rect{X: parent.X, Y: pos, W: parent.W, H: span}
}

func buildTilePlacement(leaf *Node, rect Rect, machine string, stack stackContext) TilePlacement {
	termID := ""
	if leaf.Content != nil {
		termID = leaf.Content.Terminal
	}
	return TilePlacement{
		NodeID:       leaf.ID,
		TerminalAddr: QualifyAddr(termID, machine),
		Rect:         rect,
		StackNodeID:  stack.nodeID,
		StackMembers: slices.Clone(stack.members),
		ActiveID:     stack.activeID,
	}
}
