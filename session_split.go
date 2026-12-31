package ship

// SplitSpec identifies the destination tab and anchor pane for a targeted split or stack mount.
type SplitSpec struct {
	Machine        string
	SpaceID        string
	TabID          string
	TargetNodeID   string
	AnchorTerminal string
	Axis           NodeType
	NewTerminal    string
	Before         bool    // Insert before anchor (left/up splits)
	Weight         float64 // Optional new-leaf ratio in [0.2, 0.95]
}

const (
	msgNoActiveTab  = "no active tab"
	msgNoActivePane = "no active pane"
)

// SplitTarget mounts spec.NewTerminal beside spec.TargetNodeID (falling back to
// spec.AnchorTerminal if a remote reload replaced node IDs) along spec.Axis,
// relocating any misplaced pre-adopted mount of spec.NewTerminal.
func (s *Session) SplitTarget(spec *SplitSpec) (nodeID string, err error) {
	if spec == nil || !isSplitNode(spec.Axis) {
		return "", &Error{Kind: ErrInvalid, Op: opSplitFocused, Message: "axis must be row or column"}
	}
	md, spID, tb := s.resolveTargetTab(spec.Machine, spec.SpaceID, spec.TabID, spec.AnchorTerminal)
	if tb == nil {
		return "", &Error{Kind: ErrNotFound, Op: opSplitFocused, Message: msgNoActiveTab}
	}
	if existingID, reused := s.relocateOrReuseForTarget(md, spID, tb, spec); reused {
		return existingID, nil
	}
	md, spID, tb = s.resolveTargetTab(spec.Machine, spID, tb.ID, spec.AnchorTerminal)
	if tb == nil {
		return "", &Error{Kind: ErrNotFound, Op: opSplitFocused, Message: msgNoActiveTab}
	}
	nodeID = s.nextID("nd", &md.Doc)
	leaf := &Node{
		ID:      nodeID,
		Type:    NodeBlock,
		Content: &NodeContent{Terminal: spec.NewTerminal},
	}
	if mountErr := s.mountSplitAtAnchor(md, tb, spec, leaf); mountErr != nil {
		return "", mountErr
	}
	delete(s.zoomNodeByTab, zoomKey(md.Machine, tb.ID))
	s.activeMachine = md.Machine
	s.activeSpaceID = spID
	s.activeTabID = tb.ID
	s.activeNodeID = nodeID
	s.markDirty(md)
	return nodeID, nil
}

// StackTarget stacks spec.NewTerminal onto spec.TargetNodeID (falling back to
// spec.AnchorTerminal if node IDs changed across a reload), relocating any
// misplaced pre-adopted mount of spec.NewTerminal.
func (s *Session) StackTarget(spec *SplitSpec) (nodeID string, err error) {
	const opStack = "session.StackTarget"
	if spec == nil {
		return "", &Error{Kind: ErrNotFound, Op: opStack, Message: msgNoActivePane}
	}
	md, spID, tb := s.resolveTargetTab(spec.Machine, spec.SpaceID, spec.TabID, spec.AnchorTerminal)
	if tb == nil || tb.Root == nil {
		return "", &Error{Kind: ErrNotFound, Op: opStack, Message: msgNoActivePane}
	}
	var leaf *Node
	if spec.NewTerminal != "" {
		if existingID, reused := s.relocateOrReuseForTarget(md, spID, tb, spec); reused {
			return existingID, nil
		}
		md, spID, tb = s.resolveTargetTab(spec.Machine, spID, tb.ID, spec.AnchorTerminal)
		if tb == nil || tb.Root == nil {
			return "", &Error{Kind: ErrNotFound, Op: opStack, Message: msgNoActivePane}
		}
		nodeID = s.nextID("nd", &md.Doc)
		leaf = &Node{
			ID:      nodeID,
			Type:    NodeBlock,
			Content: &NodeContent{Terminal: spec.NewTerminal},
		}
	}
	anchorID := resolveAnchorNodeID(tb, spec, s.activeMachine == md.Machine && s.activeTabID == tb.ID, s.activeNodeID)
	if anchorID == "" {
		return "", &Error{Kind: ErrNotFound, Op: opStack, Message: msgNoActivePane}
	}
	newRoot, stackErr := StackNode(tb.Root, anchorID, s.nextID("nd", &md.Doc), leaf)
	if stackErr != nil {
		return "", stackErr
	}
	tb.Root = newRoot
	delete(s.zoomNodeByTab, zoomKey(md.Machine, tb.ID))
	s.activeMachine = md.Machine
	s.activeSpaceID = spID
	s.activeTabID = tb.ID
	if leaf != nil {
		s.activeNodeID = nodeID
	} else {
		nodeID = anchorID
		s.activeNodeID = anchorID
	}
	s.markDirty(md)
	return nodeID, nil
}

func (s *Session) resolveTargetTab(machine, spaceID, tabID, anchorTerm string) (*MachineDoc, string, *Tab) {
	if tabID != "" {
		if md, sp, idx := s.findTabIndex(machine, tabID); md != nil {
			return md, sp.ID, &sp.Tabs[idx]
		}
	}
	if anchorTerm != "" {
		if md, ok := s.docs[machine]; ok {
			if sp, tb, existing := md.Doc.FindTerminal(anchorTerm); existing != nil && sp != nil && tb != nil {
				return md, sp.ID, tb
			}
		}
	}
	if spaceID != "" {
		if md, ok := s.docs[machine]; ok {
			if spIdx := findSpaceIndex(&md.Doc, spaceID); spIdx >= 0 && len(md.Doc.Spaces[spIdx].Tabs) > 0 {
				sp := &md.Doc.Spaces[spIdx]
				return md, sp.ID, &sp.Tabs[0]
			}
		}
	}
	md, tb := s.activeLocation()
	if tb == nil || md.Machine != machine {
		return md, "", nil
	}
	return md, s.activeSpaceID, tb
}

func (s *Session) relocateOrReuseForTarget(md *MachineDoc, spID string, tb *Tab, spec *SplitSpec) (string, bool) {
	if spec.NewTerminal == "" {
		return "", false
	}
	delete(s.dismissed, QualifyAddr(spec.NewTerminal, md.Machine))
	_, existingTb, existing := md.Doc.FindTerminal(spec.NewTerminal)
	if existing == nil {
		return "", false
	}
	sameAsAnchor := (spec.TargetNodeID != "" && existing.ID == spec.TargetNodeID) ||
		(spec.AnchorTerminal != "" && spec.NewTerminal == spec.AnchorTerminal)
	soleInTargetTab := existingTb != nil && existingTb.ID == tb.ID && countTerminalLeaves(tb.Root) == 1
	if sameAsAnchor || soleInTargetTab {
		s.FocusNode(md.Machine, spID, tb.ID, existing.ID)
		return existing.ID, true
	}
	s.removeNodeWithoutDismiss(md.Machine, md, existing.ID)
	return "", false
}

func (s *Session) mountSplitAtAnchor(md *MachineDoc, tb *Tab, spec *SplitSpec, leaf *Node) error {
	if tb.Root == nil || len(tb.Root.Children) == 0 {
		tb.Root = newTabRoot(tb.ID, leaf)
		return nil
	}
	anchorID := resolveAnchorNodeID(tb, spec, s.activeMachine == md.Machine && s.activeTabID == tb.ID, s.activeNodeID)
	if anchorID == "" {
		tb.Root = newTabRoot(tb.ID, leaf)
		return nil
	}
	newRoot, splitErr := InsertOrWrapSplit(tb.Root, anchorID, spec.Axis, s.nextID("nd", &md.Doc), leaf)
	if splitErr != nil {
		return splitErr
	}
	applySplitBeforeAndWeight(newRoot, anchorID, leaf.ID, spec.Before, spec.Weight)
	tb.Root = newRoot
	return nil
}

func applySplitBeforeAndWeight(root *Node, anchorID, leafID string, before bool, weight float64) {
	path := findNodePath(root, leafID)
	if len(path) < 2 {
		return
	}
	parent := path[len(path)-2]
	if before {
		aIdx := childIndex(parent, anchorID)
		lIdx := childIndex(parent, leafID)
		if aIdx >= 0 && lIdx == aIdx+1 {
			parent.Children[aIdx], parent.Children[lIdx] = parent.Children[lIdx], parent.Children[aIdx]
		}
	}
	if weight < 0.2 || weight > 0.95 || len(parent.Children) < 2 {
		return
	}
	rebalanceSiblingWeights(parent.Children, leafID, weight)
}

func rebalanceSiblingWeights(children []*Node, leafID string, weight float64) {
	rest := 1.0 - weight
	sibSum := 0.0
	for _, ch := range children {
		if ch.ID != leafID {
			sibSum += nodeWeightOrOne(ch)
		}
	}
	for _, ch := range children {
		if ch.ID == leafID {
			setChildWeight(ch, weight)
			continue
		}
		setChildWeight(ch, rest*(nodeWeightOrOne(ch)/sibSum))
	}
	FixWeights(children)
}

func nodeWeightOrOne(n *Node) float64 {
	if n.Size != nil && n.Size.Weight != nil && *n.Size.Weight > 0 {
		return *n.Size.Weight
	}
	return 1.0
}

func resolveAnchorNodeID(tb *Tab, spec *SplitSpec, activeTabMatch bool, activeNodeID string) string {
	if tb == nil || tb.Root == nil {
		return ""
	}
	if spec.TargetNodeID != "" && tb.Root.FindByID(spec.TargetNodeID) != nil {
		return spec.TargetNodeID
	}
	if spec.AnchorTerminal != "" {
		if n := tb.Root.findTerminal(spec.AnchorTerminal); n != nil {
			return n.ID
		}
	}
	if activeTabMatch && activeNodeID != "" {
		if tb.Root.FindByID(activeNodeID) != nil {
			return activeNodeID
		}
	}
	if leaf := tb.Root.DescendFocus(); leaf != nil {
		return leaf.ID
	}
	return ""
}

func countTerminalLeaves(n *Node) int {
	if n == nil {
		return 0
	}
	if n.Type == NodeBlock {
		return 1
	}
	total := 0
	for _, c := range n.Children {
		total += countTerminalLeaves(c)
	}
	return total
}
