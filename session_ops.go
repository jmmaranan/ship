package ship

import "slices"

// DocName returns the layout document key configured for this Session.
func (s *Session) DocName() string {
	return s.docName
}

// Seq returns the latest event sequence number applied to this Session.
func (s *Session) Seq() uint64 {
	return s.seq
}

// Terminal returns a deep clone of the terminal at addr, if present.
func (s *Session) Terminal(addr string) (Terminal, bool) {
	t, ok := s.terminals[addr]
	if !ok {
		return Terminal{}, false
	}
	return t.Clone(), true
}

// Terminals returns deep clones of all known terminals sorted by Address.
func (s *Session) Terminals() []Terminal {
	out := make([]Terminal, 0, len(s.terminals))
	for addr := range s.terminals {
		t := s.terminals[addr]
		out = append(out, t.Clone())
	}
	slices.SortFunc(out, func(a, b Terminal) int {
		if a.Address < b.Address {
			return -1
		}
		if a.Address > b.Address {
			return 1
		}
		return 0
	})
	return out
}

// Machines returns deep clones of all known peer machines sorted by Name.
func (s *Session) Machines() []Machine {
	out := make([]Machine, 0, len(s.machines))
	for name := range s.machines {
		m := s.machines[name]
		out = append(out, cloneMachine(&m))
	}
	slices.SortFunc(out, func(a, b Machine) int {
		if a.Name < b.Name {
			return -1
		}
		if a.Name > b.Name {
			return 1
		}
		return 0
	})
	return out
}

// Doc returns a snapshot copy of machine's MachineDoc if tracked.
func (s *Session) Doc(machine string) (MachineDoc, bool) {
	md, ok := s.docs[machine]
	if !ok {
		return MachineDoc{}, false
	}
	return MachineDoc{
		Machine:   md.Machine,
		MachineID: md.MachineID,
		Doc:       md.Doc.Clone(),
		Version:   md.Version,
		Loaded:    md.Loaded,
		Dirty:     md.Dirty,
	}, true
}

// SolveActiveTab projects the active tab's root onto viewport using SolveRects.
func (s *Session) SolveActiveTab(viewport Rect, dividerCells int) ([]TilePlacement, []SplitDivider) {
	_, tb := s.activeLocation()
	if tb == nil || tb.Root == nil {
		return nil, nil
	}
	return SolveRects(tb.Root, viewport, SolveOptions{
		Machine:      s.activeMachine,
		ZoomNodeID:   s.zoomNodeByTab[zoomKey(s.activeMachine, tb.ID)],
		DividerCells: dividerCells,
	})
}

// SolveActiveTabSeam projects the active tab's root onto viewport with zero
// empty gap cells and 2-cell border-straddling SeamDividers.
func (s *Session) SolveActiveTabSeam(viewport Rect) ([]TilePlacement, []SplitDivider) {
	_, tb := s.activeLocation()
	if tb == nil || tb.Root == nil {
		return nil, nil
	}
	return SolveRects(tb.Root, viewport, SolveOptions{
		Machine:      s.activeMachine,
		ZoomNodeID:   s.zoomNodeByTab[zoomKey(s.activeMachine, tb.ID)],
		DividerCells: -1,
		SeamDividers: true,
	})
}

func newTabRoot(tabID string, initialLeaf *Node) *Node {
	children := []*Node{}
	if initialLeaf != nil {
		children = []*Node{initialLeaf}
	}
	root := &Node{
		ID:       tabID,
		Type:     NodeRow,
		Children: children,
	}
	root.SyncFocusOrder()
	return root
}

// ReserveID allocates a unique ID with prefix against machine's current LayoutDoc.
func (s *Session) ReserveID(machine, prefix string) string {
	var doc *LayoutDoc
	if md, ok := s.docs[machine]; ok {
		doc = &md.Doc
	}
	return s.nextID(prefix, doc)
}

// CreateSpace appends a new workspace with an initial tab (Root NodeRow with ID == tabID)
// and optional terminal leaf, focusing it immediately.
func (s *Session) CreateSpace(machine, name, folder, initialTabName, initialTerminalLocalID string) (spaceID, tabID, nodeID string) {
	spaceID = s.ReserveID(machine, "sp")
	tabID = s.ReserveID(machine, "tb")
	nodeID = s.CreateSpaceWithIDs(machine, spaceID, name, folder, tabID, initialTabName, initialTerminalLocalID)
	return spaceID, tabID, nodeID
}

type spaceTabSpec struct {
	spaceID        string
	name           string
	folder         string
	tabID          string
	initialTabName string
	localID        string
}

// CreateSpaceWithIDs creates or updates spaceID/tabID with the requested name,
// folder, and initial tab name. If a concurrent 'created' event pre-adopted
// initialTerminalLocalID into spaceID/tabID with placeholder names, those names
// are updated in place and the leaf is focused.
//
//nolint:revive // argument-limit: exported 002 Session API signature
func (s *Session) CreateSpaceWithIDs(
	machine, spaceID, name, folder, tabID, initialTabName, initialTerminalLocalID string,
) (nodeID string) {
	md := s.ensureDoc(machine)
	md.Loaded = true
	if spaceID == "" {
		spaceID = s.nextID("sp", &md.Doc)
	}
	if tabID == "" {
		tabID = s.nextID("tb", &md.Doc)
	}
	spec := spaceTabSpec{
		spaceID:        spaceID,
		name:           name,
		folder:         folder,
		tabID:          tabID,
		initialTabName: initialTabName,
		localID:        initialTerminalLocalID,
	}
	if existingID, ok := s.focusPreAdoptedSpace(machine, md, &spec); ok {
		return existingID
	}
	var initialLeaf *Node
	if initialTerminalLocalID != "" {
		nodeID = s.nextID("nd", &md.Doc)
		initialLeaf = &Node{
			ID:      nodeID,
			Type:    NodeBlock,
			Content: &NodeContent{Terminal: initialTerminalLocalID},
		}
	}
	s.upsertSpaceTab(md, &spec, initialLeaf)
	s.activeMachine = machine
	s.activeSpaceID = spaceID
	s.activeTabID = tabID
	s.activeNodeID = nodeID
	s.markDirty(md)
	return nodeID
}

func (s *Session) focusPreAdoptedSpace(machine string, md *MachineDoc, spec *spaceTabSpec) (string, bool) {
	if spec.localID == "" {
		return "", false
	}
	delete(s.dismissed, QualifyAddr(spec.localID, machine))
	sp, tb, existing := md.Doc.FindTerminal(spec.localID)
	if existing == nil {
		return "", false
	}
	if sp.ID == spec.spaceID || findSpaceIndex(&md.Doc, spec.spaceID) < 0 {
		sp.Name = spec.name
		sp.Folder = spec.folder
	}
	if tb.ID == spec.tabID || findTabIndex(sp, spec.tabID) < 0 {
		tb.Name = spec.initialTabName
	}
	s.FocusNode(machine, sp.ID, tb.ID, existing.ID)
	s.markDirty(md)
	return existing.ID, true
}

func (s *Session) upsertSpaceTab(md *MachineDoc, spec *spaceTabSpec, initialLeaf *Node) {
	spIdx := findSpaceIndex(&md.Doc, spec.spaceID)
	if spIdx < 0 {
		md.Doc.Spaces = append(md.Doc.Spaces, Space{
			ID:     spec.spaceID,
			Name:   spec.name,
			Folder: spec.folder,
			Tabs:   []Tab{{ID: spec.tabID, Name: spec.initialTabName, Root: newTabRoot(spec.tabID, initialLeaf)}},
		})
		return
	}
	sp := &md.Doc.Spaces[spIdx]
	sp.Name = spec.name
	sp.Folder = spec.folder
	if tbIdx := findTabIndex(sp, spec.tabID); tbIdx >= 0 {
		sp.Tabs[tbIdx].Name = spec.initialTabName
		if initialLeaf != nil {
			sp.Tabs[tbIdx].Root = newTabRoot(spec.tabID, initialLeaf)
		}
		return
	}
	sp.Tabs = append(sp.Tabs, Tab{ID: spec.tabID, Name: spec.initialTabName, Root: newTabRoot(spec.tabID, initialLeaf)})
}

// RenameSpace updates a workspace's name and marks the machine doc dirty.
func (s *Session) RenameSpace(machine, spaceID, name string) bool {
	md, ok := s.docs[machine]
	if !ok {
		return false
	}
	idx := findSpaceIndex(&md.Doc, spaceID)
	if idx < 0 {
		return false
	}
	md.Doc.Spaces[idx].Name = name
	s.markDirty(md)
	return true
}

// DeleteSpace removes a workspace, marking its mounted terminals dismissed so they
// are not re-adopted while still alive, and focusing a neighbor space on the same machine.
func (s *Session) DeleteSpace(machine, spaceID string) (terminalAddrs []string, ok bool) {
	md, exists := s.docs[machine]
	if !exists {
		return nil, false
	}
	idx := findSpaceIndex(&md.Doc, spaceID)
	if idx < 0 {
		return nil, false
	}
	sp := &md.Doc.Spaces[idx]
	for i := range sp.Tabs {
		collectTabTerminals(machine, sp.Tabs[i].Root, &terminalAddrs)
		delete(s.zoomNodeByTab, zoomKey(machine, sp.Tabs[i].ID))
	}
	s.dismissAddrs(terminalAddrs)
	wasActive := s.activeMachine == machine && s.activeSpaceID == spaceID
	md.Doc.Spaces = slices.Delete(md.Doc.Spaces, idx, idx+1)
	s.markDirty(md)
	if wasActive && len(md.Doc.Spaces) > 0 {
		s.selectSpaceIndex(machine, &md.Doc, min(idx, len(md.Doc.Spaces)-1))
	} else {
		s.repairActiveCursor()
	}
	return terminalAddrs, true
}

// CreateTab appends a new tab (Root NodeRow with ID == tabID) to spaceID on machine and focuses it.
func (s *Session) CreateTab(machine, spaceID, name, initialTerminalLocalID string) (tabID, nodeID string, ok bool) {
	tabID = s.ReserveID(machine, "tb")
	return s.CreateTabWithID(machine, spaceID, tabID, name, initialTerminalLocalID)
}

// CreateTabWithID creates or updates tabID inside spaceID with name. If a
// concurrent 'created' event pre-adopted initialTerminalLocalID into tabID with
// a placeholder name, that name is updated in place and the leaf is focused.
func (s *Session) CreateTabWithID(
	machine, spaceID, tabID, name, initialTerminalLocalID string,
) (outTabID, nodeID string, ok bool) {
	md, exists := s.docs[machine]
	if !exists {
		return "", "", false
	}
	spIdx := findSpaceIndex(&md.Doc, spaceID)
	if spIdx < 0 {
		return "", "", false
	}
	if tabID == "" {
		tabID = s.nextID("tb", &md.Doc)
	}
	if initialTerminalLocalID != "" {
		delete(s.dismissed, QualifyAddr(initialTerminalLocalID, machine))
		if sp, tb, existing := md.Doc.FindTerminal(initialTerminalLocalID); existing != nil {
			if tb.ID == tabID || findTabIndex(sp, tabID) < 0 {
				tb.Name = name
			}
			s.FocusNode(machine, sp.ID, tb.ID, existing.ID)
			s.markDirty(md)
			return tb.ID, existing.ID, true
		}
	}
	var initialLeaf *Node
	if initialTerminalLocalID != "" {
		nodeID = s.nextID("nd", &md.Doc)
		initialLeaf = &Node{
			ID:      nodeID,
			Type:    NodeBlock,
			Content: &NodeContent{Terminal: initialTerminalLocalID},
		}
	}
	sp := &md.Doc.Spaces[spIdx]
	if tbIdx := findTabIndex(sp, tabID); tbIdx >= 0 {
		tb := &sp.Tabs[tbIdx]
		tb.Name = name
		if initialLeaf != nil {
			tb.Root = newTabRoot(tabID, initialLeaf)
		}
	} else {
		sp.Tabs = append(sp.Tabs, Tab{
			ID:   tabID,
			Name: name,
			Root: newTabRoot(tabID, initialLeaf),
		})
	}
	s.activeMachine = machine
	s.activeSpaceID = spaceID
	s.activeTabID = tabID
	s.activeNodeID = nodeID
	s.markDirty(md)
	return tabID, nodeID, true
}

// RenameTab updates a tab's name on machine and marks the doc dirty.
func (s *Session) RenameTab(machine, tabID, name string) bool {
	md, tb := s.findTab(machine, tabID)
	if tb == nil {
		return false
	}
	tb.Name = name
	s.markDirty(md)
	return true
}

// CloseTab removes tabID from machine, dismissing its mounted terminals and falling back
// to a neighbor tab in the same space, then a neighbor space on the same machine.
func (s *Session) CloseTab(machine, tabID string) (terminalAddrs []string, ok bool) {
	md, sp, tbIdx := s.findTabIndex(machine, tabID)
	if md == nil {
		return nil, false
	}
	spIdx := findSpaceIndex(&md.Doc, sp.ID)
	wasActive := s.activeMachine == machine && s.activeSpaceID == sp.ID && s.activeTabID == tabID
	collectTabTerminals(machine, sp.Tabs[tbIdx].Root, &terminalAddrs)
	s.dismissAddrs(terminalAddrs)
	delete(s.zoomNodeByTab, zoomKey(machine, tabID))
	sp.Tabs = slices.Delete(sp.Tabs, tbIdx, tbIdx+1)
	s.markDirty(md)
	if wasActive {
		s.selectNeighborAfterTabClose(machine, md, spIdx, tbIdx)
	} else {
		s.repairActiveCursor()
	}
	return terminalAddrs, true
}

const opSplitFocused = "session.SplitFocused"

// SplitFocused splits the active pane along axis, mounting newTerminalLocalID
// (relocating a pre-adopted mount if it sits elsewhere), clearing tab zoom, and
// focusing the new leaf.
func (s *Session) SplitFocused(axis NodeType, newTerminalLocalID string) (nodeID string, err error) {
	md, tb := s.activeLocation()
	if tb == nil {
		return "", &Error{Kind: ErrNotFound, Op: opSplitFocused, Message: "no active tab"}
	}
	if !isSplitNode(axis) {
		return "", &Error{Kind: ErrInvalid, Op: opSplitFocused, Message: "axis must be row or column"}
	}
	if existingID, reused := s.relocateOrReuseExisting(md, newTerminalLocalID); reused {
		return existingID, nil
	}
	_, tb = s.activeLocation()
	if tb == nil {
		return "", &Error{Kind: ErrNotFound, Op: opSplitFocused, Message: "no active tab"}
	}
	nodeID = s.nextID("nd", &md.Doc)
	leaf := &Node{
		ID:      nodeID,
		Type:    NodeBlock,
		Content: &NodeContent{Terminal: newTerminalLocalID},
	}
	if mountErr := s.mountSplitLeaf(md, tb, axis, leaf); mountErr != nil {
		return "", mountErr
	}
	delete(s.zoomNodeByTab, zoomKey(s.activeMachine, tb.ID))
	s.activeNodeID = nodeID
	s.markDirty(md)
	return nodeID, nil
}

func (s *Session) relocateOrReuseExisting(md *MachineDoc, localID string) (string, bool) {
	if localID == "" {
		return "", false
	}
	delete(s.dismissed, QualifyAddr(localID, s.activeMachine))
	_, _, existing := md.Doc.FindTerminal(localID)
	if existing == nil {
		return "", false
	}
	if existing.ID == s.activeNodeID {
		return existing.ID, true
	}
	s.removeNodeWithoutDismiss(s.activeMachine, md, existing.ID)
	return "", false
}

func (s *Session) removeNodeWithoutDismiss(machine string, md *MachineDoc, nodeID string) {
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		for j := range sp.Tabs {
			if _, removed := s.removeNodeFromTab(machine, sp, j, &sp.Tabs[j], nodeID); removed {
				return
			}
		}
	}
}

func (s *Session) mountSplitLeaf(md *MachineDoc, tb *Tab, axis NodeType, leaf *Node) error {
	if tb.Root == nil || len(tb.Root.Children) == 0 {
		tb.Root = newTabRoot(tb.ID, leaf)
		return nil
	}
	targetID := s.activeNodeID
	if targetID == "" {
		if activeLeaf := tb.Root.DescendFocus(); activeLeaf != nil {
			targetID = activeLeaf.ID
		}
	}
	newRoot, splitErr := InsertOrWrapSplit(tb.Root, targetID, axis, s.nextID("nd", &md.Doc), leaf)
	if splitErr != nil {
		return splitErr
	}
	tb.Root = newRoot
	return nil
}

// StackFocused stacks newTerminalLocalID onto the active pane (relocating a pre-adopted
// mount if it sits elsewhere, or converting the active pane into a 1-child NodeStack
// when newTerminalLocalID is empty).
func (s *Session) StackFocused(newTerminalLocalID string) (nodeID string, err error) {
	md, tb := s.activeLocation()
	if tb == nil || tb.Root == nil || s.activeNodeID == "" {
		return "", &Error{Kind: ErrNotFound, Op: "session.StackFocused", Message: "no active pane"}
	}
	var leaf *Node
	if newTerminalLocalID != "" {
		if existingID, reused := s.relocateOrReuseExisting(md, newTerminalLocalID); reused {
			return existingID, nil
		}
		_, tb = s.activeLocation()
		if tb == nil || tb.Root == nil || s.activeNodeID == "" {
			return "", &Error{Kind: ErrNotFound, Op: "session.StackFocused", Message: "no active pane"}
		}
		nodeID = s.nextID("nd", &md.Doc)
		leaf = &Node{
			ID:      nodeID,
			Type:    NodeBlock,
			Content: &NodeContent{Terminal: newTerminalLocalID},
		}
	}
	newRoot, stackErr := StackNode(tb.Root, s.activeNodeID, s.nextID("nd", &md.Doc), leaf)
	if stackErr != nil {
		return "", stackErr
	}
	tb.Root = newRoot
	delete(s.zoomNodeByTab, zoomKey(s.activeMachine, tb.ID))
	if leaf != nil {
		s.activeNodeID = nodeID
	} else {
		nodeID = s.activeNodeID
	}
	s.markDirty(md)
	return nodeID, nil
}

// UnstackFocused converts the active pane's enclosing NodeStack back into tiled panes.
func (s *Session) UnstackFocused() bool {
	md, tb := s.activeLocation()
	if tb == nil || tb.Root == nil || s.activeNodeID == "" {
		return false
	}
	newRoot, ok := UnstackNode(tb.Root, s.activeNodeID)
	if !ok {
		return false
	}
	tb.Root = newRoot
	delete(s.zoomNodeByTab, zoomKey(s.activeMachine, tb.ID))
	s.markDirty(md)
	return true
}

// ReplaceNodeTerminal swaps nodeID's terminal in place to newTerminalLocalID,
// removing any pre-adopted duplicate mount of newTerminalLocalID, dismissing
// oldAddr, and marking the machine doc dirty without changing tree topology.
func (s *Session) ReplaceNodeTerminal(machine, nodeID, newTerminalLocalID string) (oldAddr string, ok bool) {
	md, exists := s.docs[machine]
	if !exists || nodeID == "" || newTerminalLocalID == "" {
		return "", false
	}
	delete(s.dismissed, QualifyAddr(newTerminalLocalID, machine))
	if _, _, existing := md.Doc.FindTerminal(newTerminalLocalID); existing != nil && existing.ID != nodeID {
		s.removeNodeWithoutDismiss(machine, md, existing.ID)
	}
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		for j := range sp.Tabs {
			tb := &sp.Tabs[j]
			target := tb.Root.FindByID(nodeID)
			if target == nil || target.Type != NodeBlock {
				continue
			}
			oldAddr = s.nodeTerminalAddr(machine, target)
			if oldAddr != "" && oldAddr != QualifyAddr(newTerminalLocalID, machine) {
				s.dismissed[oldAddr] = true
			}
			target.Content = &NodeContent{Terminal: newTerminalLocalID}
			s.activeMachine = machine
			s.activeSpaceID = sp.ID
			s.activeTabID = tb.ID
			s.activeNodeID = target.ID
			s.markDirty(md)
			return oldAddr, true
		}
	}
	return "", false
}

// SwapFocused swaps the active leaf with its neighbor in dir inside the real
// machine LayoutDoc and marks the document dirty.
func (s *Session) SwapFocused(dir NavDir) bool {
	md, tb := s.activeLocation()
	if tb == nil || tb.Root == nil || s.activeNodeID == "" {
		return false
	}
	target := Navigate(tb.Root, s.activeNodeID, dir)
	if target == "" || target == s.activeNodeID {
		return false
	}
	if !SwapNodes(tb.Root, s.activeNodeID, target) {
		return false
	}
	s.markDirty(md)
	return true
}

// CloseNode removes nodeID from machine's LayoutDoc, dismissing its terminal address
// and closing the tab if its last pane was removed (staying in the same Space).
func (s *Session) CloseNode(machine, nodeID string) (terminalAddr string, ok bool) {
	md, exists := s.docs[machine]
	if !exists || nodeID == "" {
		return "", false
	}
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		for j := range sp.Tabs {
			tb := &sp.Tabs[j]
			wasActive := s.activeMachine == machine && s.activeSpaceID == sp.ID && s.activeTabID == tb.ID
			prevTabs := len(sp.Tabs)
			addr, removed := s.removeNodeFromTab(machine, sp, j, tb, nodeID)
			if !removed {
				continue
			}
			if addr != "" {
				s.dismissed[addr] = true
			}
			s.markDirty(md)
			if wasActive && len(sp.Tabs) < prevTabs {
				s.selectNeighborAfterTabClose(machine, md, i, j)
			} else {
				s.repairActiveCursor()
			}
			return addr, true
		}
	}
	return "", false
}

func (s *Session) removeNodeFromTab(machine string, sp *Space, tabIdx int, tb *Tab, nodeID string) (string, bool) {
	target := tb.Root.FindByID(nodeID)
	if target == nil {
		return "", false
	}
	terminalAddr := s.nodeTerminalAddr(machine, target)
	curFocus := ""
	if s.activeMachine == machine && s.activeSpaceID == sp.ID && s.activeTabID == tb.ID {
		curFocus = s.activeNodeID
	}
	newRoot, nextFocus, removed := RemoveNode(tb.Root, nodeID, curFocus)
	if !removed {
		return "", false
	}
	tb.Root = newRoot
	zKey := zoomKey(machine, tb.ID)
	if tb.Root == nil {
		delete(s.zoomNodeByTab, zKey)
		sp.Tabs = slices.Delete(sp.Tabs, tabIdx, tabIdx+1)
		return terminalAddr, true
	}
	if zID := s.zoomNodeByTab[zKey]; zID == nodeID || tb.Root.FindByID(zID) == nil {
		delete(s.zoomNodeByTab, zKey)
	}
	if curFocus != "" {
		s.activeNodeID = nextFocus
	}
	return terminalAddr, true
}

// ResizeDivider shifts a split divider on parentID by deltaCells relative to spanCells.
// Weighted neighbors divide deltaCells by (spanCells - sumPxCells - numWeighted).
func (s *Session) ResizeDivider(machine, tabID, parentID string, index, deltaCells, spanCells int) bool {
	if spanCells <= 0 || deltaCells == 0 {
		return false
	}
	md, tb := s.findTab(machine, tabID)
	if tb == nil || tb.Root == nil {
		return false
	}
	parent := tb.Root.FindByID(parentID)
	if !validResizePair(parent, index) {
		return false
	}
	cellPx := nominalRowPx
	if parent.Type == NodeRow {
		cellPx = nominalColPx
	}
	if isFixedPxChild(parent.Children[index]) || isFixedPxChild(parent.Children[index+1]) {
		if !ResizeAdjacentPx(parent, index, float64(deltaCells)*cellPx) {
			return false
		}
		s.markDirty(md)
		return true
	}
	denom := weightedResizeDenom(parent.Children, spanCells, cellPx)
	if !ResizeAdjacent(parent, index, float64(deltaCells)/float64(denom), defaultMinWeight) {
		return false
	}
	s.markDirty(md)
	return true
}

func weightedResizeDenom(children []*Node, spanCells int, cellPx float64) int {
	var pxVals []float64
	numWeighted := 0
	for _, c := range children {
		if c == nil {
			continue
		}
		if isFixedPxChild(c) {
			pxVals = append(pxVals, *c.Size.Px)
		} else {
			numWeighted++
		}
	}
	usedPx := 0
	if len(pxVals) > 0 && spanCells > numWeighted {
		for _, n := range allocateFixedPx(pxVals, cellPx, spanCells-numWeighted) {
			usedPx += n
		}
	}
	if denom := spanCells - usedPx - numWeighted; denom > 0 {
		return denom
	}
	if denom := spanCells - numWeighted; denom > 0 {
		return denom
	}
	return spanCells
}

// EqualizeActiveTab sets equal weights on every split container in the active tab.
func (s *Session) EqualizeActiveTab() bool {
	md, tb := s.activeLocation()
	if tb == nil || tb.Root == nil {
		return false
	}
	if !EqualizeWeights(tb.Root, "") {
		return false
	}
	s.markDirty(md)
	return true
}

func (s *Session) dismissAddrs(addrs []string) {
	for _, addr := range addrs {
		s.dismissed[addr] = true
	}
}

func (s *Session) findTab(machine, tabID string) (*MachineDoc, *Tab) {
	md, sp, idx := s.findTabIndex(machine, tabID)
	if md == nil {
		return nil, nil
	}
	return md, &sp.Tabs[idx]
}

func (s *Session) findTabIndex(machine, tabID string) (*MachineDoc, *Space, int) {
	md, ok := s.docs[machine]
	if !ok {
		return nil, nil, -1
	}
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		if idx := findTabIndex(sp, tabID); idx >= 0 {
			return md, sp, idx
		}
	}
	return nil, nil, -1
}
