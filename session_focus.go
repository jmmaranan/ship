package ship

// ActiveCursor returns the currently focused machine, space, tab, and node IDs.
func (s *Session) ActiveCursor() (machine, spaceID, tabID, nodeID string) {
	return s.activeMachine, s.activeSpaceID, s.activeTabID, s.activeNodeID
}

// ActiveTerminalAddr returns the qualified terminal address of the currently
// focused leaf without cloning the layout document.
func (s *Session) ActiveTerminalAddr() string {
	if s.activeNodeID == "" {
		return ""
	}
	_, tb := s.activeLocation()
	if tb == nil || tb.Root == nil {
		return ""
	}
	n := tb.Root.FindByID(s.activeNodeID)
	if n == nil || n.Content == nil || n.Content.Terminal == "" {
		return ""
	}
	return QualifyAddr(n.Content.Terminal, s.activeMachine)
}

// IsZoomed reports whether the active tab currently has a zoomed node.
func (s *Session) IsZoomed() bool {
	if s.activeTabID == "" {
		return false
	}
	return s.zoomNodeByTab[zoomKey(s.activeMachine, s.activeTabID)] != ""
}

// IsTabZoomed reports whether tabID on machine currently has a zoomed node.
func (s *Session) IsTabZoomed(machine, tabID string) bool {
	if tabID == "" {
		return false
	}
	return s.zoomNodeByTab[zoomKey(machine, tabID)] != ""
}

// SelectSpace focuses spaceID on machine using its first tab and active leaf.
func (s *Session) SelectSpace(machine, spaceID string) bool {
	md, ok := s.docs[machine]
	if !ok {
		return false
	}
	idx := findSpaceIndex(&md.Doc, spaceID)
	if idx < 0 {
		return false
	}
	s.selectSpaceIndex(machine, &md.Doc, idx)
	return true
}

func (s *Session) selectSpaceIndex(machine string, doc *LayoutDoc, idx int) {
	sp := &doc.Spaces[idx]
	s.activeMachine = machine
	s.activeSpaceID = sp.ID
	s.activeTabID = ""
	s.activeNodeID = ""
	if len(sp.Tabs) > 0 {
		s.activeTabID = sp.Tabs[0].ID
		if leaf := sp.Tabs[0].Root.DescendFocus(); leaf != nil {
			s.activeNodeID = leaf.ID
		}
	}
}

// SelectTab focuses tabID inside spaceID on machine and resolves its active leaf.
func (s *Session) SelectTab(machine, spaceID, tabID string) bool {
	md, ok := s.docs[machine]
	if !ok {
		return false
	}
	spIdx := findSpaceIndex(&md.Doc, spaceID)
	if spIdx < 0 {
		return false
	}
	sp := &md.Doc.Spaces[spIdx]
	tbIdx := findTabIndex(sp, tabID)
	if tbIdx < 0 {
		return false
	}
	s.activeMachine = machine
	s.activeSpaceID = spaceID
	s.activeTabID = tabID
	if leaf := sp.Tabs[tbIdx].Root.DescendFocus(); leaf != nil {
		s.activeNodeID = leaf.ID
	} else {
		s.activeNodeID = ""
	}
	return true
}

func (s *Session) selectNeighborAfterTabClose(machine string, md *MachineDoc, spIdx, tbIdx int) {
	sp := &md.Doc.Spaces[spIdx]
	if len(sp.Tabs) > 0 {
		nextTab := &sp.Tabs[min(tbIdx, len(sp.Tabs)-1)]
		s.activeMachine = machine
		s.activeSpaceID = sp.ID
		s.activeTabID = nextTab.ID
		s.activeNodeID = ""
		if leaf := nextTab.Root.DescendFocus(); leaf != nil {
			s.activeNodeID = leaf.ID
		}
		return
	}
	for i := range md.Doc.Spaces {
		if i != spIdx && len(md.Doc.Spaces[i].Tabs) > 0 {
			s.selectSpaceIndex(machine, &md.Doc, i)
			return
		}
	}
	s.activeTabID = ""
	s.activeNodeID = ""
	s.repairActiveCursor()
}

// FocusNode validates (machine, spaceID, tabID, nodeID) before updating active cursor
// and moves tab zoom to follow if that tab is currently zoomed.
func (s *Session) FocusNode(machine, spaceID, tabID, nodeID string) bool {
	md, ok := s.docs[machine]
	if !ok {
		return false
	}
	spIdx := findSpaceIndex(&md.Doc, spaceID)
	if spIdx < 0 {
		return false
	}
	sp := &md.Doc.Spaces[spIdx]
	tbIdx := findTabIndex(sp, tabID)
	if tbIdx < 0 {
		return false
	}
	tb := &sp.Tabs[tbIdx]
	if tb.Root == nil || !tb.Root.RecordFocus(nodeID) {
		return false
	}
	leafID := nodeID
	if leaf := tb.Root.FindByID(nodeID).DescendFocus(); leaf != nil {
		leafID = leaf.ID
	}
	s.activeMachine = machine
	s.activeSpaceID = spaceID
	s.activeTabID = tabID
	s.activeNodeID = leafID
	s.followZoom(machine, tabID, leafID)
	return true
}

// FocusTerminal clears dismissed state, locates addr in its machine's LayoutDoc,
// and focuses that pane.
func (s *Session) FocusTerminal(addr string) bool {
	delete(s.dismissed, addr)
	machine, localID := SplitAddr(addr)
	md, ok := s.docs[machine]
	if !ok || !md.Loaded {
		return false
	}
	sp, tb, node := md.Doc.FindTerminal(localID)
	if node == nil {
		return false
	}
	return s.FocusNode(machine, sp.ID, tb.ID, node.ID)
}

// FocusDir moves focus cardinally in the active tab, moving tab zoom if active.
func (s *Session) FocusDir(dir NavDir) (nodeID, terminalAddr string, ok bool) {
	_, tb := s.activeLocation()
	if tb == nil || tb.Root == nil || s.activeNodeID == "" {
		return "", "", false
	}
	nextID := Navigate(tb.Root, s.activeNodeID, dir)
	if nextID == "" {
		return "", "", false
	}
	tb.Root.RecordFocus(nextID)
	s.activeNodeID = nextID
	s.followZoom(s.activeMachine, tb.ID, nextID)
	return nextID, s.nodeTerminalAddr(s.activeMachine, tb.Root.FindByID(nextID)), true
}

// CycleFocusedStack cycles delta positions within the active pane's enclosing NodeStack,
// moving tab zoom if active.
func (s *Session) CycleFocusedStack(delta int) (nodeID, terminalAddr string, ok bool) {
	_, tb := s.activeLocation()
	if tb == nil || tb.Root == nil || s.activeNodeID == "" {
		return "", "", false
	}
	nextID := CycleStack(tb.Root, s.activeNodeID, delta)
	if nextID == "" {
		return "", "", false
	}
	s.activeNodeID = nextID
	s.followZoom(s.activeMachine, tb.ID, nextID)
	return nextID, s.nodeTerminalAddr(s.activeMachine, tb.Root.FindByID(nextID)), true
}

// ToggleZoom toggles zoom for the active pane in the active tab, returning the new zoom state.
func (s *Session) ToggleZoom() bool {
	_, tb := s.activeLocation()
	if tb == nil || tb.Root == nil || s.activeNodeID == "" {
		return false
	}
	key := zoomKey(s.activeMachine, tb.ID)
	if s.zoomNodeByTab[key] != "" {
		delete(s.zoomNodeByTab, key)
		return false
	}
	s.zoomNodeByTab[key] = s.activeNodeID
	return true
}

func (s *Session) followZoom(machine, tabID, leafID string) {
	key := zoomKey(machine, tabID)
	if s.zoomNodeByTab[key] != "" {
		s.zoomNodeByTab[key] = leafID
	}
}

func (s *Session) repairActiveCursor() {
	if _, tb := s.activeLocation(); tb != nil {
		if tb.Root != nil && tb.Root.RecordFocus(s.activeNodeID) {
			return
		}
		if leaf := tb.Root.DescendFocus(); leaf != nil {
			s.activeNodeID = leaf.ID
		} else {
			s.activeNodeID = ""
		}
		return
	}
	// Prefer active space on active machine before other spaces or machines.
	if md, ok := s.docs[s.activeMachine]; ok && md.Loaded {
		if s.repairWithinMachine(s.activeMachine, md) {
			return
		}
	}
	for _, machine := range s.sortedLoadedMachines() {
		if s.repairWithinMachine(machine, s.docs[machine]) {
			return
		}
	}
	s.activeMachine = ""
	s.activeSpaceID = ""
	s.activeTabID = ""
	s.activeNodeID = ""
}

func (s *Session) repairWithinMachine(machine string, md *MachineDoc) bool {
	if len(md.Doc.Spaces) == 0 {
		return false
	}
	if spIdx := findSpaceIndex(&md.Doc, s.activeSpaceID); spIdx >= 0 && len(md.Doc.Spaces[spIdx].Tabs) > 0 {
		s.selectSpaceIndex(machine, &md.Doc, spIdx)
		return true
	}
	for i := range md.Doc.Spaces {
		if len(md.Doc.Spaces[i].Tabs) > 0 {
			s.selectSpaceIndex(machine, &md.Doc, i)
			return true
		}
	}
	s.selectSpaceIndex(machine, &md.Doc, 0)
	return true
}

func (s *Session) activeLocation() (*MachineDoc, *Tab) {
	md, ok := s.docs[s.activeMachine]
	if !ok {
		return nil, nil
	}
	spIdx := findSpaceIndex(&md.Doc, s.activeSpaceID)
	if spIdx < 0 {
		return md, nil
	}
	sp := &md.Doc.Spaces[spIdx]
	tbIdx := findTabIndex(sp, s.activeTabID)
	if tbIdx < 0 {
		return md, nil
	}
	return md, &sp.Tabs[tbIdx]
}

func (s *Session) nodeTerminalAddr(machine string, n *Node) string {
	if n == nil || n.Content == nil || n.Content.Terminal == "" {
		return ""
	}
	return QualifyAddr(n.Content.Terminal, machine)
}
