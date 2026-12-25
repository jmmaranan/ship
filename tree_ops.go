package ship

import (
	"math"
	"slices"
)

// InsertOrWrapSplit splits targetID along axis (NodeRow or NodeColumn) by inserting
// newLeaf immediately after targetID, then records focus on newLeaf.ID.
func InsertOrWrapSplit(root *Node, targetID string, axis NodeType, wrapperID string, newLeaf *Node) (*Node, error) {
	if !isSplitNode(axis) || newLeaf == nil || root == nil || targetID == "" {
		return root, &Error{Kind: ErrInvalid, Op: "layout.InsertOrWrapSplit", Message: "invalid split arguments"}
	}
	path := findNodePath(root, targetID)
	if len(path) == 0 {
		return root, &Error{Kind: ErrNotFound, Op: "layout.InsertOrWrapSplit", Message: "target node not found"}
	}
	target := path[len(path)-1]
	var parent *Node
	if len(path) >= 2 {
		parent = path[len(path)-2]
	}
	if parent != nil && parent.Type == axis && len(parent.Extra) == 0 {
		newLeaf.Size = clearSizeKeepingExtra(newLeaf.Size)
		idx := childIndex(parent, target.ID)
		parent.Children = slices.Insert(parent.Children, idx+1, newLeaf)
		FixWeights(parent.Children)
		root.RecordFocus(newLeaf.ID)
		return root, nil
	}
	wrapper := &Node{
		ID:       wrapperID,
		Type:     axis,
		Size:     cloneNodeSize(target.Size),
		Children: []*Node{target, newLeaf},
	}
	setChildWeight(target, 0.5)
	setChildWeight(newLeaf, 0.5)
	root = replaceInParentOrRoot(root, parent, target.ID, wrapper)
	root.RecordFocus(newLeaf.ID)
	return root, nil
}

// StackNode stacks newLeaf onto targetID (or wraps targetID in a 1-child NodeStack
// when newLeaf is nil). Stacking a child already inside a NodeStack with nil newLeaf
// is a no-op; with non-nil newLeaf it inserts after targetID in the existing stack.
func StackNode(root *Node, targetID, stackID string, newLeaf *Node) (*Node, error) {
	if root == nil || targetID == "" {
		return root, &Error{Kind: ErrInvalid, Op: "layout.StackNode", Message: "invalid stack arguments"}
	}
	path := findNodePath(root, targetID)
	if len(path) == 0 {
		return root, &Error{Kind: ErrNotFound, Op: "layout.StackNode", Message: "target node not found"}
	}
	target := path[len(path)-1]
	var parent *Node
	if len(path) >= 2 {
		parent = path[len(path)-2]
	}
	if newLeaf == nil {
		if target.Type == NodeStack || (parent != nil && parent.Type == NodeStack) {
			return root, nil
		}
		wrapper := &Node{
			ID:       stackID,
			Type:     NodeStack,
			Size:     cloneNodeSize(target.Size),
			Children: []*Node{target},
		}
		target.Size = clearSizeKeepingExtra(target.Size)
		root = replaceInParentOrRoot(root, parent, target.ID, wrapper)
		root.RecordFocus(target.ID)
		return root, nil
	}
	newLeaf.Size = clearSizeKeepingExtra(newLeaf.Size)
	if parent != nil && parent.Type == NodeStack {
		idx := childIndex(parent, target.ID)
		parent.Children = slices.Insert(parent.Children, idx+1, newLeaf)
		root.RecordFocus(newLeaf.ID)
		return root, nil
	}
	wrapper := &Node{
		ID:       stackID,
		Type:     NodeStack,
		Size:     cloneNodeSize(target.Size),
		Children: []*Node{target, newLeaf},
	}
	target.Size = clearSizeKeepingExtra(target.Size)
	root = replaceInParentOrRoot(root, parent, target.ID, wrapper)
	root.RecordFocus(newLeaf.ID)
	return root, nil
}

// UnstackNode converts the nearest enclosing NodeStack of targetID (or targetID itself)
// back into tiled panes.
func UnstackNode(root *Node, targetID string) (*Node, bool) {
	path := findNodePath(root, targetID)
	if len(path) == 0 {
		return root, false
	}
	stackIdxInPath := findNearestStackIndex(path)
	if stackIdxInPath < 0 {
		return root, false
	}
	stack := path[stackIdxInPath]
	if stackIdxInPath == 0 {
		stack.Type = NodeRow
		stack.Active = ""
		if len(stack.Children) > 1 {
			FixWeights(stack.Children)
		}
		return Flatten(root), true
	}
	parent := path[stackIdxInPath-1]
	idx := childIndex(parent, stack.ID)
	if isSplitNode(parent.Type) && !isFixedPxChild(stack) {
		scaleChildrenByShare(stack.Children, shareOfWeightedChild(parent.Children, idx))
	}
	parent.Children = spliceChildren(parent.Children, idx, stack.Children)
	replaceFocusID(parent, stack.ID, stack.FocusOrder)
	if isSplitNode(parent.Type) {
		FixWeights(parent.Children)
	}
	parent.SyncFocusOrder()
	return Flatten(root), true
}

// RemoveNode removes targetID from root, preserving currentFocusID (or the tab's prior
// DescendFocus leaf when currentFocusID is empty) whenever it remains valid in the
// resulting tree. Returns newRoot == nil when the last leaf in the tab is removed.
func RemoveNode(root *Node, targetID, currentFocusID string) (newRoot *Node, nextFocusID string, removed bool) {
	if currentFocusID == "" {
		currentFocusID = activeLeafID(root)
	}
	path := findNodePath(root, targetID)
	if len(path) == 0 {
		return root, currentFocusID, false
	}
	if len(path) == 1 {
		return nil, "", true
	}
	parent := path[len(path)-2]
	idx := childIndex(parent, targetID)
	parent.Children = slices.Delete(parent.Children, idx, idx+1)
	parent.SyncFocusOrder()
	if isSplitNode(parent.Type) && len(parent.Children) > 0 {
		FixWeights(parent.Children)
	}
	fallbackID := pickRemovalFallback(path, parent, targetID)
	newRoot = Flatten(root)
	if newRoot == nil {
		return nil, "", true
	}
	if currentFocusID != "" && currentFocusID != targetID && newRoot.FindByID(currentFocusID) != nil {
		return newRoot, currentFocusID, true
	}
	nextFocusID = resolveRemovalFocus(newRoot, fallbackID)
	if nextFocusID != "" {
		newRoot.RecordFocus(nextFocusID)
	}
	return newRoot, nextFocusID, true
}

func activeLeafID(n *Node) string {
	if leaf := n.DescendFocus(); leaf != nil {
		return leaf.ID
	}
	return ""
}

func resolveRemovalFocus(newRoot *Node, fallbackID string) string {
	if fallbackID != "" && newRoot.FindByID(fallbackID) != nil {
		return fallbackID
	}
	return activeLeafID(newRoot)
}

func pickRemovalFallback(path []*Node, parent *Node, targetID string) string {
	if next := parent.DescendFocus(); next != nil {
		return next.ID
	}
	for i := len(path) - 3; i >= 0; i-- {
		if alt := path[i].DescendFocus(); alt != nil && alt.ID != targetID {
			return alt.ID
		}
	}
	return ""
}

// SwapNodes exchanges the positions of two distinct leaf NodeBlocks while preserving
// each slot's Size and swapping IDs in-place inside parent FocusOrder and Active.
func SwapNodes(root *Node, idA, idB string) bool {
	if root == nil || idA == "" || idB == "" || idA == idB {
		return false
	}
	pathA := findNodePath(root, idA)
	pathB := findNodePath(root, idB)
	if len(pathA) < 2 || len(pathB) < 2 {
		return false
	}
	nodeA := pathA[len(pathA)-1]
	nodeB := pathB[len(pathB)-1]
	if nodeA.Type != NodeBlock || nodeB.Type != NodeBlock {
		return false
	}
	parA := pathA[len(pathA)-2]
	parB := pathB[len(pathB)-2]
	idxA := childIndex(parA, idA)
	idxB := childIndex(parB, idB)
	sizeA := cloneNodeSize(nodeA.Size)
	sizeB := cloneNodeSize(nodeB.Size)
	parA.Children[idxA] = nodeB
	parB.Children[idxB] = nodeA
	nodeB.Size = sizeA
	nodeA.Size = sizeB
	swapFocusOrderIDs(parA, parB, idA, idB)
	return true
}

func swapFocusOrderIDs(parA, parB *Node, idA, idB string) {
	if parA == parB {
		for i, id := range parA.FocusOrder {
			switch id {
			case idA:
				parA.FocusOrder[i] = idB
			case idB:
				parA.FocusOrder[i] = idA
			}
		}
		parA.SyncFocusOrder()
		return
	}
	replaceSingleFocusID(parA, idA, idB)
	replaceSingleFocusID(parB, idB, idA)
	parA.SyncFocusOrder()
	parB.SyncFocusOrder()
}

func replaceSingleFocusID(parent *Node, oldID, newID string) {
	for i, id := range parent.FocusOrder {
		if id == oldID {
			parent.FocusOrder[i] = newID
		}
	}
	if parent.Active == oldID {
		parent.Active = newID
	}
}

// ResizeAdjacent shifts deltaWeight from Children[index+1] to Children[index] on a
// split container, clamped to effMin = min(minWeight, 0.5/numWeighted).
// Returns false without mutating weights when w[i]+w[i+1] <= 2*effMin, when the clamped
// delta is negligible, or when either neighbor uses fixed Px.
func ResizeAdjacent(parent *Node, index int, deltaWeight, minWeight float64) bool {
	if !validResizePair(parent, index) {
		return false
	}
	a := parent.Children[index]
	b := parent.Children[index+1]
	if isFixedPxChild(a) || isFixedPxChild(b) {
		return false
	}
	if minWeight <= 0 {
		minWeight = defaultMinWeight
	}
	weights, numWeighted := previewNormalizedWeights(parent.Children)
	effMin := min(minWeight, 0.5/float64(numWeighted))
	wA := weights[index]
	wB := weights[index+1]
	if wA+wB <= 2*effMin {
		return false
	}
	delta := math.Max(-(wA - effMin), math.Min(deltaWeight, wB-effMin))
	if math.Abs(delta) <= 1e-12 {
		return false
	}
	FixWeights(parent.Children)
	setChildWeight(a, wA+delta)
	setChildWeight(b, wB-delta)
	return true
}

func previewNormalizedWeights(children []*Node) (weights []float64, numWeighted int) {
	weights = make([]float64, len(children))
	sumPos, posCount := collectRawPositiveWeights(children, weights)
	for _, c := range children {
		if c != nil && !isFixedPxChild(c) {
			numWeighted++
		}
	}
	if numWeighted == 0 {
		return weights, 0
	}
	scaleNormalizedWeights(children, weights, numWeighted, posCount, sumPos)
	return weights, numWeighted
}

func collectRawPositiveWeights(children []*Node, weights []float64) (sumPos float64, posCount int) {
	for i, c := range children {
		if c == nil || isFixedPxChild(c) {
			continue
		}
		if w, ok := positiveWeightValue(c); ok {
			weights[i] = w
			sumPos += w
			posCount++
		}
	}
	return sumPos, posCount
}

func scaleNormalizedWeights(children []*Node, weights []float64, numWeighted, posCount int, sumPos float64) {
	if posCount == 0 || sumPos <= 0 {
		eq := 1.0 / float64(numWeighted)
		for i, c := range children {
			if c != nil && !isFixedPxChild(c) {
				weights[i] = eq
			}
		}
		return
	}
	newcomer := 1.0 / float64(numWeighted)
	scale := float64(posCount) / float64(numWeighted)
	for i, c := range children {
		if c == nil || isFixedPxChild(c) {
			continue
		}
		if weights[i] <= 0 {
			weights[i] = newcomer
		} else {
			weights[i] = (weights[i] / sumPos) * scale
		}
	}
}

// ResizeAdjacentPx adjusts pixel sizes between Children[index] and Children[index+1]
// when at least one neighbor uses fixed Px sizing.
func ResizeAdjacentPx(parent *Node, index int, deltaPx float64) bool {
	if !validResizePair(parent, index) || math.Abs(deltaPx) < 1e-12 {
		return false
	}
	a := parent.Children[index]
	b := parent.Children[index+1]
	aPx := isFixedPxChild(a)
	bPx := isFixedPxChild(b)
	if !aPx && !bPx {
		return false
	}
	changed := false
	if aPx {
		next := max(defaultMinPx, *a.Size.Px+deltaPx)
		if math.Abs(next-*a.Size.Px) >= 1e-12 {
			v := next
			a.Size.Px = &v
			changed = true
		}
	}
	if bPx {
		next := max(defaultMinPx, *b.Size.Px-deltaPx)
		if math.Abs(next-*b.Size.Px) >= 1e-12 {
			v := next
			b.Size.Px = &v
			changed = true
		}
	}
	return changed
}

func validResizePair(parent *Node, index int) bool {
	if parent == nil || !isSplitNode(parent.Type) || index < 0 || index+1 >= len(parent.Children) {
		return false
	}
	return parent.Children[index] != nil && parent.Children[index+1] != nil
}

// Navigate moves focus cardinally from focusedID along dir and returns the next leaf ID,
// or "" when at the boundary.
func Navigate(root *Node, focusedID string, dir NavDir) string {
	path := findNodePath(root, focusedID)
	if len(path) < 2 {
		return ""
	}
	wantAxis := NodeRow
	step := 1
	switch dir {
	case NavLeft:
		step = -1
	case NavRight:
		step = 1
	case NavUp:
		wantAxis = NodeColumn
		step = -1
	case NavDown:
		wantAxis = NodeColumn
		step = 1
	}
	for i := len(path) - 2; i >= 0; i-- {
		anc := path[i]
		if anc.Type != wantAxis {
			continue
		}
		nextIdx := childIndex(anc, path[i+1].ID) + step
		if nextIdx >= 0 && nextIdx < len(anc.Children) {
			if leaf := anc.Children[nextIdx].DescendFocus(); leaf != nil {
				return leaf.ID
			}
		}
	}
	return ""
}

// CycleStack steps delta across the spatial Children of the nearest enclosing NodeStack
// of focusedID, records focus on root, and returns the newly active leaf ID.
func CycleStack(root *Node, focusedID string, delta int) string {
	if delta == 0 {
		return ""
	}
	path := findNodePath(root, focusedID)
	if len(path) < 2 {
		return ""
	}
	for i := len(path) - 2; i >= 0; i-- {
		anc := path[i]
		if anc.Type != NodeStack || len(anc.Children) == 0 {
			continue
		}
		curIdx := childIndex(anc, path[i+1].ID)
		n := len(anc.Children)
		nextIdx := ((curIdx+delta)%n + n) % n
		leaf := anc.Children[nextIdx].DescendFocus()
		if leaf == nil {
			return ""
		}
		root.RecordFocus(leaf.ID)
		return leaf.ID
	}
	return ""
}

func findNearestStackIndex(path []*Node) int {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i].Type == NodeStack {
			return i
		}
	}
	return -1
}

func replaceInParentOrRoot(root, parent *Node, oldID string, replacement *Node) *Node {
	if parent == nil {
		return replacement
	}
	if idx := childIndex(parent, oldID); idx >= 0 {
		parent.Children[idx] = replacement
	}
	return root
}

func spliceChildren(dst []*Node, idx int, insert []*Node) []*Node {
	out := make([]*Node, 0, len(dst)-1+len(insert))
	out = append(out, dst[:idx]...)
	out = append(out, insert...)
	out = append(out, dst[idx+1:]...)
	return out
}
