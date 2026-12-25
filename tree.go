package ship

import (
	"encoding/json"
	"slices"
)

const (
	defaultMinWeight = 0.05
	defaultMinPx     = 16.0
)

// SyncFocusOrder normalizes FocusOrder and Active on n: nil/empty on NodeBlock leaves,
// and on containers deduplicates IDs, drops entries absent from Children, seeds from
// Active on NodeStack when FocusOrder is empty, and appends missing child IDs in spatial order.
func (n *Node) SyncFocusOrder() {
	if n == nil {
		return
	}
	if n.Type == NodeBlock || len(n.Children) == 0 {
		n.FocusOrder = nil
		n.Active = ""
		return
	}
	if n.Type == NodeStack && len(n.FocusOrder) == 0 && n.Active != "" {
		n.FocusOrder = []string{n.Active}
	}
	next := dedupChildOrder(n.Children, n.FocusOrder)
	n.FocusOrder = next
	if n.Type == NodeStack && len(next) > 0 {
		n.Active = next[0]
	} else {
		n.Active = ""
	}
}

func dedupChildOrder(children []*Node, cur []string) []string {
	valid := make(map[string]struct{}, len(children))
	for _, c := range children {
		if c != nil {
			valid[c.ID] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(valid))
	next := make([]string, 0, len(valid))
	appendUnique := func(id string) {
		if _, ok := valid[id]; !ok {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		next = append(next, id)
	}
	for _, id := range cur {
		appendUnique(id)
	}
	for _, c := range children {
		if c != nil {
			appendUnique(c.ID)
		}
	}
	return next
}

// ActiveChild returns the first child matching an ID in FocusOrder (in MRU order),
// or the first non-nil child when none match.
func (n *Node) ActiveChild() *Node {
	if n == nil || len(n.Children) == 0 {
		return nil
	}
	for _, activeID := range n.FocusOrder {
		for _, c := range n.Children {
			if c != nil && c.ID == activeID {
				return c
			}
		}
	}
	if n.Type == NodeStack && n.Active != "" {
		for _, c := range n.Children {
			if c != nil && c.ID == n.Active {
				return c
			}
		}
	}
	for _, c := range n.Children {
		if c != nil {
			return c
		}
	}
	return nil
}

// DescendFocus follows ActiveChild recursively until reaching a NodeBlock leaf.
func (n *Node) DescendFocus() *Node {
	cur := n
	for cur != nil && cur.Type != NodeBlock {
		next := cur.ActiveChild()
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

// RecordFocus promotes each ancestor path child toward targetID to FocusOrder[0]
// and keeps NodeStack.Active in sync.
func (n *Node) RecordFocus(targetID string) bool {
	path := findNodePath(n, targetID)
	if len(path) == 0 {
		return false
	}
	for i := range len(path) - 1 {
		promoteFocusID(path[i], path[i+1].ID)
	}
	return true
}

// CarryFocusOrder copies container FocusOrder slices from prev onto dst matched by Node.ID,
// then syncs every container's FocusOrder and Active against its current Children.
func CarryFocusOrder(dst, prev *Node) {
	if dst == nil {
		return
	}
	orders := make(map[string][]string)
	collectFocusOrders(prev, orders)
	applyFocusOrders(dst, orders)
}

func collectFocusOrders(n *Node, out map[string][]string) {
	if n == nil {
		return
	}
	if isContainerNode(n.Type) && len(n.FocusOrder) > 0 {
		out[n.ID] = slices.Clone(n.FocusOrder)
	}
	for _, c := range n.Children {
		collectFocusOrders(c, out)
	}
}

func applyFocusOrders(n *Node, orders map[string][]string) {
	if n == nil {
		return
	}
	if isContainerNode(n.Type) {
		if prevOrder, ok := orders[n.ID]; ok {
			n.FocusOrder = slices.Clone(prevOrder)
		}
		n.SyncFocusOrder()
	} else {
		n.FocusOrder = nil
		n.Active = ""
	}
	for _, c := range n.Children {
		applyFocusOrders(c, orders)
	}
}

// FixWeights normalizes non-Px children weights to sum to 1.0 (i3 con_fix_percent).
// Fixed-Px siblings (Size.Px != nil && *Size.Px > 0) are left completely untouched.
// Unweighted siblings receive 1/M while existing positive weights scale to (M-k)/M,
// preserving Size.Extra on every node.
func FixWeights(children []*Node) {
	weighted := make([]*Node, 0, len(children))
	for _, c := range children {
		if c == nil || isFixedPxChild(c) {
			continue
		}
		weighted = append(weighted, c)
	}
	n := len(weighted)
	if n == 0 {
		return
	}
	raw := make([]float64, n)
	hasWeight := make([]bool, n)
	weightedCount := 0
	sumPos := 0.0
	for i, c := range weighted {
		if c.Size != nil && c.Size.Weight != nil && *c.Size.Weight > 0 {
			raw[i] = *c.Size.Weight
			hasWeight[i] = true
			weightedCount++
			sumPos += raw[i]
		}
	}
	if weightedCount == 0 || sumPos <= 0 {
		assignEqualWeights(weighted)
		return
	}
	newcomer := 1.0 / float64(n)
	scale := float64(weightedCount) / float64(n)
	for i, c := range weighted {
		if !hasWeight[i] {
			setChildWeight(c, newcomer)
		} else {
			setChildWeight(c, (raw[i]/sumPos)*scale)
		}
	}
}

// EqualizeWeights assigns equal 1/N weights to direct children of scopeID,
// or across all split containers under root when scopeID is empty.
func EqualizeWeights(root *Node, scopeID string) bool {
	if root == nil {
		return false
	}
	if scopeID != "" {
		target := root.FindByID(scopeID)
		if target == nil || !isSplitNode(target.Type) || len(target.Children) == 0 {
			return false
		}
		assignEqualWeights(target.Children)
		return true
	}
	return equalizeAllSplits(root)
}

func equalizeAllSplits(n *Node) bool {
	if n == nil {
		return false
	}
	changed := false
	if isSplitNode(n.Type) && len(n.Children) > 0 {
		assignEqualWeights(n.Children)
		changed = true
	}
	for _, c := range n.Children {
		if equalizeAllSplits(c) {
			changed = true
		}
	}
	return changed
}

func assignEqualWeights(children []*Node) {
	count := 0
	for _, c := range children {
		if c != nil && !isFixedPxChild(c) {
			count++
		}
	}
	if count == 0 {
		return
	}
	eq := 1.0 / float64(count)
	for _, c := range children {
		if c != nil && !isFixedPxChild(c) {
			setChildWeight(c, eq)
		}
	}
}

// FlattenTabRoot normalizes a Tab.Root while preserving single-child and already-empty
// split containers, and never returns nil so no loaded tab can serialize "root": null.
func FlattenTabRoot(root *Node, tabID string) *Node {
	if root == nil {
		return &Node{ID: tabID, Type: NodeRow, Children: []*Node{}}
	}
	var extra map[string]json.RawMessage
	if len(root.Extra) > 0 {
		extra = cloneExtra(root.Extra)
	}
	id := tabID
	if id == "" {
		id = root.ID
	}
	if isSplitNode(root.Type) && len(root.Children) == 0 {
		return &Node{
			ID:       root.ID,
			Type:     root.Type,
			Title:    root.Title,
			Size:     cloneNodeSize(root.Size),
			Content:  cloneNodeContent(root.Content),
			Children: []*Node{},
			Extra:    extra,
		}
	}
	if flat := Flatten(root); flat != nil {
		return flat
	}
	return &Node{ID: id, Type: NodeRow, Children: []*Node{}, Extra: extra}
}

func cloneNodeContent(c *NodeContent) *NodeContent {
	if c == nil {
		return nil
	}
	return &NodeContent{Terminal: c.Terminal, Extra: cloneExtra(c.Extra)}
}

// Flatten normalizes root bottom-up while preserving the top-level split container
// (herdr-app Tab.Root keeps NodeRow/NodeColumn even with 1 child). Returns nil when
// root has 0 children after flattening.
func Flatten(root *Node) *Node {
	if root == nil {
		return nil
	}
	if root.Type == NodeBlock {
		root.FocusOrder = nil
		root.Active = ""
		return root
	}
	nextChildren, changed := flattenChildren(root)
	root.Children = nextChildren
	if len(root.Children) == 0 {
		return nil
	}
	if changed && isSplitNode(root.Type) {
		FixWeights(root.Children)
	}
	root.SyncFocusOrder()
	return root
}

func flattenInterior(n *Node) *Node {
	if n == nil {
		return nil
	}
	if n.Type == NodeBlock {
		n.FocusOrder = nil
		n.Active = ""
		return n
	}
	nextChildren, changed := flattenChildren(n)
	n.Children = nextChildren
	if len(n.Children) == 0 {
		return nil
	}
	if changed && isSplitNode(n.Type) {
		FixWeights(n.Children)
	}
	n.SyncFocusOrder()
	if isSplitNode(n.Type) && len(n.Children) == 1 && canUnwrapWrapper(n) {
		only := n.Children[0]
		only.Size = mergeUnwrappedSize(n.Size, only.Size)
		return only
	}
	return n
}

func canUnwrapWrapper(n *Node) bool {
	return len(n.Extra) == 0 && n.Title == "" && n.Content.IsZero()
}

func mergeUnwrappedSize(wrapperSize, childSize *NodeSize) *NodeSize {
	merged := cloneNodeSize(wrapperSize)
	if childSize != nil && len(childSize.Extra) > 0 {
		if merged == nil {
			merged = &NodeSize{}
		}
		if merged.Extra == nil {
			merged.Extra = make(map[string]json.RawMessage, len(childSize.Extra))
		}
		for k, v := range childSize.Extra {
			merged.Extra[k] = slices.Clone(v)
		}
	}
	return merged
}

func flattenChildren(parent *Node) (children []*Node, changed bool) {
	flattened := make([]*Node, 0, len(parent.Children))
	willSplice := false
	for _, raw := range parent.Children {
		flat := flattenInterior(raw)
		if flat == nil {
			changed = true
			continue
		}
		if flat != raw {
			changed = true
		}
		if flat.ID != raw.ID {
			replaceFocusID(parent, raw.ID, []string{flat.ID})
			if parent.Active == raw.ID {
				parent.Active = flat.ID
			}
			changed = true
		}
		if canSpliceIntoParent(parent.Type, flat) {
			willSplice = true
		}
		flattened = append(flattened, flat)
	}
	if !willSplice {
		return flattened, changed
	}
	// Materialize effective shares before splicing so unweighted siblings keep their pre-splice ratios.
	FixWeights(flattened)
	out := make([]*Node, 0, len(flattened))
	for _, flat := range flattened {
		if !canSpliceIntoParent(parent.Type, flat) {
			out = append(out, flat)
			continue
		}
		share := 0.0
		if w, ok := positiveWeightValue(flat); ok {
			share = w
		}
		scaleChildrenByShare(flat.Children, share)
		out = append(out, flat.Children...)
		replaceFocusID(parent, flat.ID, flat.FocusOrder)
		changed = true
	}
	return out, changed
}

func canSpliceIntoParent(parentType NodeType, flat *Node) bool {
	return isSplitNode(parentType) && flat.Type == parentType && canUnwrapWrapper(flat) && !isFixedPxChild(flat)
}

func isSplitNode(t NodeType) bool {
	return t == NodeRow || t == NodeColumn
}

func isFixedPxChild(c *Node) bool {
	return c != nil && c.Size != nil && c.Size.Px != nil && *c.Size.Px > 0
}

func findNodePath(root *Node, targetID string) []*Node {
	if root == nil || targetID == "" {
		return nil
	}
	var path []*Node
	if dfsPath(root, targetID, &path) {
		return path
	}
	return nil
}

func dfsPath(cur *Node, targetID string, path *[]*Node) bool {
	if cur == nil {
		return false
	}
	*path = append(*path, cur)
	if cur.ID == targetID {
		return true
	}
	for _, c := range cur.Children {
		if dfsPath(c, targetID, path) {
			return true
		}
	}
	*path = (*path)[:len(*path)-1]
	return false
}

func childIndex(parent *Node, childID string) int {
	for i, c := range parent.Children {
		if c != nil && c.ID == childID {
			return i
		}
	}
	return -1
}

func promoteFocusID(parent *Node, childID string) {
	parent.SyncFocusOrder()
	idx := slices.Index(parent.FocusOrder, childID)
	if idx <= 0 {
		return
	}
	copy(parent.FocusOrder[1:idx+1], parent.FocusOrder[0:idx])
	parent.FocusOrder[0] = childID
	if parent.Type == NodeStack {
		parent.Active = childID
	}
}

func replaceFocusID(parent *Node, oldID string, insert []string) {
	idx := slices.Index(parent.FocusOrder, oldID)
	if idx < 0 {
		return
	}
	next := make([]string, 0, len(parent.FocusOrder)-1+len(insert))
	next = append(next, parent.FocusOrder[:idx]...)
	next = append(next, insert...)
	next = append(next, parent.FocusOrder[idx+1:]...)
	parent.FocusOrder = next
}

func shareOfWeightedChild(siblings []*Node, idx int) float64 {
	if len(siblings) == 0 || idx < 0 || idx >= len(siblings) {
		return 0
	}
	sum, weighted, total := 0.0, 0, 0
	for _, s := range siblings {
		if s == nil || isFixedPxChild(s) {
			continue
		}
		total++
		if w, ok := positiveWeightValue(s); ok {
			sum += w
			weighted++
		}
	}
	if total == 0 {
		return 0
	}
	if weighted == 0 || sum <= 0 {
		return 1.0 / float64(total)
	}
	if w, ok := positiveWeightValue(siblings[idx]); ok {
		return (w / sum) * (float64(weighted) / float64(total))
	}
	return 1.0 / float64(total)
}

func positiveWeightValue(n *Node) (float64, bool) {
	if n == nil || n.Size == nil || n.Size.Weight == nil || *n.Size.Weight <= 0 {
		return 0, false
	}
	return *n.Size.Weight, true
}

func scaleChildrenByShare(children []*Node, share float64) {
	if len(children) == 0 {
		return
	}
	FixWeights(children)
	for _, c := range children {
		if c != nil && !isFixedPxChild(c) && c.Size != nil && c.Size.Weight != nil {
			setChildWeight(c, (*c.Size.Weight)*share)
		}
	}
}

func cloneNodeSize(s *NodeSize) *NodeSize {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Weight = clonePtr(s.Weight)
	cp.Px = clonePtr(s.Px)
	cp.Extra = cloneExtra(s.Extra)
	return &cp
}

func clearSizeKeepingExtra(s *NodeSize) *NodeSize {
	if s == nil || len(s.Extra) == 0 {
		return nil
	}
	return &NodeSize{Extra: cloneExtra(s.Extra)}
}

func setChildWeight(c *Node, w float64) {
	if c.Size == nil {
		c.Size = &NodeSize{}
	}
	v := w
	c.Size.Weight = &v
	c.Size.Px = nil
}
