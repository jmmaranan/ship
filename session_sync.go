package ship

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// ApplyRemoteDoc replaces machine's LayoutDoc from a DocSnapshot when newer and safe.
// Returns (false, nil) when stale (Version <= md.Version) or when local edits / an
// in-flight save are pending (recording deferredVersion so MarkSaved/AbortSave can refetch).
func (s *Session) ApplyRemoteDoc(machine string, snap DocSnapshot) (applied bool, err error) {
	if s.shouldDeferRemoteDoc(machine, snap.Version) {
		return false, nil
	}
	if loadErr := s.loadRemoteDoc(machine, snap); loadErr != nil {
		return false, loadErr
	}
	return true, nil
}

func (s *Session) shouldDeferRemoteDoc(machine string, version uint64) bool {
	md, ok := s.docs[machine]
	if !ok || !md.Loaded {
		return false
	}
	if version <= md.Version {
		return true
	}
	if md.Dirty || md.inFlightGen != 0 {
		if version > md.deferredVersion {
			md.deferredVersion = version
		}
		return true
	}
	return false
}

// ForceApplyRemoteDoc unconditionally replaces machine's LayoutDoc with the authoritative
// server snapshot (used for CAS ErrConflict recovery), clearing in-flight save state.
// Dirty remains true only if orphan adoption mutates the reloaded document.
func (s *Session) ForceApplyRemoteDoc(machine string, snap DocSnapshot) error {
	return s.loadRemoteDoc(machine, snap)
}

func (s *Session) loadRemoteDoc(machine string, snap DocSnapshot) error {
	var doc LayoutDoc
	if len(snap.Value) > 0 {
		if err := json.Unmarshal(snap.Value, &doc); err != nil {
			return &Error{Kind: ErrInvalid, Op: "session.ApplyRemoteDoc", Err: err}
		}
	}
	md := s.ensureDoc(machine)
	newTerms := collectDocLocalTerminals(&doc)
	if md.Loaded {
		for prevID := range md.remoteTerminals {
			if !newTerms[prevID] {
				s.dismissed[QualifyAddr(prevID, machine)] = true
			}
		}
	}
	focusedTerm := s.focusedLocalTerminal(machine)
	prevRoots := collectTabRoots(&md.Doc)
	for i := range doc.Spaces {
		for j := range doc.Spaces[i].Tabs {
			tb := &doc.Spaces[i].Tabs[j]
			if prev := prevRoots[tb.ID]; prev != nil {
				CarryFocusOrder(tb.Root, prev)
			}
			tb.Root = FlattenTabRoot(tb.Root, tb.ID)
		}
	}
	md.Doc = doc
	md.remoteTerminals = newTerms
	md.Version = snap.Version
	if snap.Version > md.knownRemoteVersion {
		md.knownRemoteVersion = snap.Version
	}
	md.Loaded = true
	md.Dirty = false
	md.inFlightGen = 0
	md.inFlightTerminals = nil
	md.deferredVersion = 0
	md.gen++
	s.pruneStaleZoom(machine, &md.Doc)
	if machine == "" && s.initialApplied {
		s.pruneVanishedLocalTerminals()
	}
	s.adoptOrphansForMachine(machine)
	s.refocusLocalTerminal(focusedTerm)
	s.repairActiveCursor()
	return nil
}

// focusedLocalTerminal returns the local terminal ID mounted in the focused
// node when machine is the active machine, or "".
func (s *Session) focusedLocalTerminal(machine string) string {
	if machine != s.activeMachine {
		return ""
	}
	_, tb := s.activeLocation()
	if tb == nil || tb.Root == nil {
		return ""
	}
	if n := tb.Root.FindByID(s.activeNodeID); n != nil && n.Content != nil {
		return n.Content.Terminal
	}
	return ""
}

// refocusLocalTerminal keeps focus on localID when a reloaded document mounts it
// under a different node ID (another client adopted the same terminal first).
func (s *Session) refocusLocalTerminal(localID string) {
	if localID == "" {
		return
	}
	_, tb := s.activeLocation()
	if tb == nil || tb.Root == nil || tb.Root.FindByID(s.activeNodeID) != nil {
		return
	}
	if n := tb.Root.findTerminal(localID); n != nil {
		s.activeNodeID = n.ID
	}
}

func (s *Session) pruneStaleZoom(machine string, doc *LayoutDoc) {
	prefix := machine + "\x00"
	for k, nodeID := range s.zoomNodeByTab {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		tabID := strings.TrimPrefix(k, prefix)
		found := false
		for i := range doc.Spaces {
			if idx := findTabIndex(&doc.Spaces[i], tabID); idx >= 0 {
				if doc.Spaces[i].Tabs[idx].Root.FindByID(nodeID) != nil {
					found = true
				}
				break
			}
		}
		if !found {
			delete(s.zoomNodeByTab, k)
		}
	}
}

// DirtyMachines returns a sorted list of machines ("" first) with Loaded && Dirty.
func (s *Session) DirtyMachines() []string {
	var out []string
	for name, md := range s.docs {
		if md.Loaded && md.Dirty {
			out = append(out, name)
		}
	}
	sortMachines(out)
	return out
}

// SnapshotForSave returns a deep clone of machine's LayoutDoc, its CAS version,
// and its current mutation generation when Loaded && Dirty and no save is already in flight.
func (s *Session) SnapshotForSave(machine string) (doc LayoutDoc, version, saveGen uint64, ok bool) {
	md, exists := s.docs[machine]
	if !exists || !md.Loaded || !md.Dirty || md.inFlightGen != 0 {
		return LayoutDoc{}, 0, 0, false
	}
	md.inFlightGen = md.gen
	md.inFlightTerminals = collectDocLocalTerminals(&md.Doc)
	return md.Doc.Clone(), md.Version, md.gen, true
}

// AbortSave clears the in-flight save marker for saveGen after a non-conflict transport
// error and returns a deferred DocNotice if the doc is clean and a newer version arrived.
func (s *Session) AbortSave(machine string, saveGen uint64) *DocNotice {
	md, ok := s.docs[machine]
	if !ok {
		return nil
	}
	if md.inFlightGen == saveGen {
		md.inFlightGen = 0
		md.inFlightTerminals = nil
	}
	return s.popDeferredNotice(md)
}

// AbortConflictCap clears the in-flight save marker for saveGen after hitting
// the CAS conflict retry cap and clears Dirty when no newer local edit bumped
// md.gen, allowing subsequent remote docs to apply instead of looping blindly.
func (s *Session) AbortConflictCap(machine string, saveGen uint64) *DocNotice {
	md, ok := s.docs[machine]
	if !ok {
		return nil
	}
	if md.inFlightGen == saveGen {
		md.inFlightGen = 0
		md.inFlightTerminals = nil
	}
	if md.gen == saveGen {
		md.Dirty = false
	}
	return s.popDeferredNotice(md)
}

// MarkSaved always advances Version when newVersion > md.Version, commits inFlightTerminals
// into remoteTerminals (even if newer local edits kept Dirty true), clears in-flight state
// for saveGen, clears Dirty only if md.gen == saveGen, and returns a deferred DocNotice.
func (s *Session) MarkSaved(machine string, saveGen, newVersion uint64) *DocNotice {
	md, ok := s.docs[machine]
	if !ok {
		return nil
	}
	if newVersion > md.Version {
		md.Version = newVersion
	}
	if newVersion > md.knownRemoteVersion {
		md.knownRemoteVersion = newVersion
	}
	if md.inFlightGen == saveGen {
		if md.inFlightTerminals != nil {
			md.remoteTerminals = md.inFlightTerminals
		}
		md.inFlightGen = 0
		md.inFlightTerminals = nil
	}
	if md.gen == saveGen {
		md.Dirty = false
		if md.remoteTerminals == nil {
			md.remoteTerminals = collectDocLocalTerminals(&md.Doc)
		}
	}
	notice := s.popDeferredNotice(md)
	if notice == nil && md.Version >= md.knownRemoteVersion {
		// Orphans that arrived between our own "doc" event and this DocSet reply were deferred.
		s.adoptOrphansForMachine(machine)
	}
	return notice
}

func (s *Session) popDeferredNotice(md *MachineDoc) *DocNotice {
	if !md.Dirty && md.inFlightGen == 0 && md.deferredVersion > md.Version {
		v := md.deferredVersion
		md.deferredVersion = 0
		return &DocNotice{Machine: md.Machine, Name: s.docName, Version: v}
	}
	return nil
}

// PendingLabelSyncs computes desired herdr.space / herdr.tab / where label updates
// for mounted terminals whose current labels differ from their layout location.
func (s *Session) PendingLabelSyncs() []LabelSync {
	var syncs []LabelSync
	for _, machine := range s.sortedLoadedMachines() {
		md := s.docs[machine]
		if md.Dirty || md.inFlightGen != 0 || md.knownRemoteVersion > md.Version {
			continue
		}
		for i := range md.Doc.Spaces {
			sp := &md.Doc.Spaces[i]
			spName := spaceDisplayName(sp)
			for j := range sp.Tabs {
				tb := &sp.Tabs[j]
				where := spName + " / " + tabDisplayName(tb, j)
				s.collectTabLabelSyncs(machine, sp.ID, tb.ID, where, tb.Root, &syncs)
			}
		}
	}
	return syncs
}

func spaceDisplayName(sp *Space) string {
	if name := strings.TrimSpace(sp.Name); name != "" {
		return name
	}
	if folder := strings.TrimSpace(sp.Folder); folder != "" {
		if base := filepath.Base(folder); base != "." && base != "/" {
			return base
		}
	}
	return sp.ID
}

func tabDisplayName(tb *Tab, idx int) string {
	if name := strings.TrimSpace(tb.Name); name != "" {
		return name
	}
	return strconv.Itoa(idx + 1)
}

func (s *Session) collectTabLabelSyncs(machine, spaceID, tabID, where string, n *Node, out *[]LabelSync) {
	if n == nil {
		return
	}
	if n.Type == NodeBlock && n.Content != nil && n.Content.Terminal != "" {
		addr := QualifyAddr(n.Content.Terminal, machine)
		if term, ok := s.terminals[addr]; ok {
			if diff := diffLabels(term.Labels, spaceID, tabID, where); len(diff) > 0 {
				*out = append(*out, LabelSync{Terminal: addr, Labels: diff})
			}
		}
		return
	}
	for _, c := range n.Children {
		s.collectTabLabelSyncs(machine, spaceID, tabID, where, c, out)
	}
}

func diffLabels(cur map[string]string, spaceID, tabID, where string) map[string]string {
	var diff map[string]string
	check := func(key, want string) {
		if cur[key] != want {
			if diff == nil {
				diff = make(map[string]string)
			}
			diff[key] = want
		}
	}
	check(LabelSpace, spaceID)
	check(LabelTab, tabID)
	check(LabelWhere, where)
	return diff
}

func (s *Session) missedDocNotices() []DocNotice {
	seen := make(map[string]bool)
	seen[""] = true
	for name, md := range s.docs {
		md.knownRemoteVersion = md.Version
		if md.Loaded {
			seen[name] = true
		}
	}
	for name := range s.machines {
		if s.machines[name].State == machineConnected {
			seen[name] = true
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sortMachines(names)
	out := make([]DocNotice, len(names))
	for i, name := range names {
		out[i] = DocNotice{Machine: name, Name: s.docName, Version: 0}
	}
	return out
}

func (s *Session) flushPendingRemotePrunes(machine string) {
	queued := s.pendingRemotePrunes[machine]
	if len(queued) == 0 {
		return
	}
	m, ok := s.machines[machine]
	if !ok || m.State != machineConnected {
		return
	}
	md, docOK := s.docs[machine]
	if !docOK || !md.Loaded || md.MachineID == "" || md.MachineID != m.ID {
		return
	}
	var ids []string
	for localID := range queued {
		if _, alive := s.terminals[QualifyAddr(localID, machine)]; !alive {
			ids = append(ids, localID)
		}
	}
	delete(s.pendingRemotePrunes, machine)
	if len(ids) > 0 {
		sort.Strings(ids)
		s.pruneLocalIDs(machine, ids)
	}
}

func (s *Session) pruneVanishedLocalTerminals() {
	md, ok := s.docs[""]
	if !ok || !md.Loaded {
		return
	}
	present := collectDocLocalTerminals(&md.Doc)
	var vanished []string
	for localID := range present {
		if _, exists := s.terminals[localID]; !exists {
			vanished = append(vanished, localID)
		}
	}
	if len(vanished) > 0 {
		sort.Strings(vanished)
		s.pruneLocalIDs("", vanished)
	}
}

func (s *Session) pruneLocalIDs(machine string, localIDs []string) {
	md, ok := s.docs[machine]
	if !ok || !md.Loaded {
		return
	}
	removed := false
	closedActive := false
	closedSpIdx, closedTbIdx := -1, -1
	for _, localID := range localIDs {
		didRemove, didCloseActive, spIdx, tbIdx := s.pruneOneLocalID(machine, md, localID)
		if didRemove {
			removed = true
		}
		if didCloseActive {
			closedActive = true
			closedSpIdx, closedTbIdx = spIdx, tbIdx
		}
	}
	if !removed {
		return
	}
	s.markDirty(md)
	if closedActive && closedSpIdx < len(md.Doc.Spaces) {
		s.selectNeighborAfterTabClose(machine, md, closedSpIdx, closedTbIdx)
		return
	}
	s.repairActiveCursor()
}

func (s *Session) pruneOneLocalID(machine string, md *MachineDoc, localID string) (removed, closedActive bool, spIdx, tbIdx int) {
	spIdx, tbIdx = -1, -1
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		for j := len(sp.Tabs) - 1; j >= 0; j-- {
			tb := &sp.Tabs[j]
			wasActive := s.activeMachine == machine && s.activeSpaceID == sp.ID && s.activeTabID == tb.ID
			if !s.pruneTerminalFromTab(machine, sp.ID, tb, localID) {
				continue
			}
			removed = true
			if tb.Root == nil {
				delete(s.zoomNodeByTab, zoomKey(machine, tb.ID))
				sp.Tabs = slices.Delete(sp.Tabs, j, j+1)
				if wasActive {
					closedActive = true
					spIdx, tbIdx = i, j
				}
			}
		}
	}
	return removed, closedActive, spIdx, tbIdx
}

func (s *Session) pruneTerminalFromTab(machine, spaceID string, tb *Tab, localID string) bool {
	changed := false
	for tb.Root != nil {
		node := tb.Root.findTerminal(localID)
		if node == nil {
			break
		}
		targetID := node.ID
		curFocus := ""
		if s.activeMachine == machine && s.activeSpaceID == spaceID && s.activeTabID == tb.ID {
			curFocus = s.activeNodeID
		}
		newRoot, nextFocus, ok := RemoveNode(tb.Root, targetID, curFocus)
		if !ok {
			break
		}
		tb.Root = newRoot
		zKey := zoomKey(machine, tb.ID)
		if zID := s.zoomNodeByTab[zKey]; zID == targetID || tb.Root == nil || tb.Root.FindByID(zID) == nil {
			delete(s.zoomNodeByTab, zKey)
		}
		if curFocus != "" {
			s.activeNodeID = nextFocus
		}
		changed = true
	}
	return changed
}

func (s *Session) reconcileAllDocs() {
	s.pruneVanishedLocalTerminals()
	for _, machine := range s.sortedLoadedMachines() {
		s.adoptOrphansForMachine(machine)
	}
	s.repairActiveCursor()
}

func (s *Session) adoptOrphansForMachine(machine string) {
	addrs := make([]string, 0, len(s.terminals))
	for addr := range s.terminals {
		if m, _ := SplitAddr(addr); m == machine {
			addrs = append(addrs, addr)
		}
	}
	sort.Strings(addrs)
	for _, addr := range addrs {
		term := s.terminals[addr]
		if term.IsLive() {
			s.adoptTerminal(&term)
		}
	}
}

func (s *Session) adoptTerminal(term *Terminal) {
	if term == nil || !term.IsLive() || s.dismissed[term.Address] {
		return
	}
	spaceID := strings.TrimSpace(term.Labels[LabelSpace])
	if spaceID == "" {
		return
	}
	machine, localID := SplitAddr(term.Address)
	md, ok := s.docs[machine]
	if !ok || !md.Loaded || localID == "" || md.knownRemoteVersion > md.Version {
		return
	}
	if _, _, existing := md.Doc.FindTerminal(localID); existing != nil {
		return
	}
	sp := s.ensureAdoptionSpace(&md.Doc, spaceID, term.EffectiveCwd())
	leaf := &Node{
		ID:      s.nextID("nd", &md.Doc),
		Type:    NodeBlock,
		Content: &NodeContent{Terminal: localID},
	}
	tb := s.ensureAdoptionTab(&md.Doc, sp, strings.TrimSpace(term.Labels[LabelTab]), leaf)
	if tb.Root != leaf && !s.mountAdoptedLeaf(&md.Doc, tb, leaf) {
		return
	}
	s.markDirty(md)
}

func (s *Session) ensureAdoptionSpace(doc *LayoutDoc, spaceID, cwd string) *Space {
	if idx := findSpaceIndex(doc, spaceID); idx >= 0 {
		return &doc.Spaces[idx]
	}
	name := spaceID
	if cwd != "" {
		if base := filepath.Base(cwd); base != "." && base != "/" {
			name = base
		}
	}
	doc.Spaces = append(doc.Spaces, Space{
		ID:     spaceID,
		Name:   name,
		Folder: cwd,
		Tabs:   []Tab{},
	})
	return &doc.Spaces[len(doc.Spaces)-1]
}

func (s *Session) ensureAdoptionTab(doc *LayoutDoc, sp *Space, wantTabID string, initialLeaf *Node) *Tab {
	if wantTabID != "" {
		if idx := findTabIndex(sp, wantTabID); idx >= 0 {
			return &sp.Tabs[idx]
		}
	}
	tabID := wantTabID
	if tabID == "" {
		tabID = s.nextID("tb", doc)
	}
	root := &Node{
		ID:       tabID,
		Type:     NodeRow,
		Children: []*Node{initialLeaf},
	}
	root.SyncFocusOrder()
	sp.Tabs = append(sp.Tabs, Tab{
		ID:   tabID,
		Name: "",
		Root: root,
	})
	return &sp.Tabs[len(sp.Tabs)-1]
}

func (s *Session) mountAdoptedLeaf(doc *LayoutDoc, tb *Tab, leaf *Node) bool {
	if tb.Root == nil {
		tb.Root = &Node{ID: tb.ID, Type: NodeRow, Children: []*Node{leaf}}
		tb.Root.SyncFocusOrder()
		return true
	}
	if tb.Root.FindByID(leaf.ID) != nil {
		return true
	}
	target := tb.Root.DescendFocus()
	if target == nil {
		tb.Root.Children = append(tb.Root.Children, leaf)
		FixWeights(tb.Root.Children)
		tb.Root.SyncFocusOrder()
		return true
	}
	newRoot, err := InsertOrWrapSplit(tb.Root, target.ID, NodeRow, s.nextID("nd", doc), leaf)
	if err != nil {
		return false
	}
	tb.Root = newRoot
	return true
}

func (s *Session) sortedLoadedMachines() []string {
	var out []string
	for name, md := range s.docs {
		if md.Loaded {
			out = append(out, name)
		}
	}
	sortMachines(out)
	return out
}

func sortMachines(names []string) {
	sort.Slice(names, func(i, j int) bool {
		if names[i] == "" {
			return names[j] != ""
		}
		if names[j] == "" {
			return false
		}
		return names[i] < names[j]
	})
}

func collectTabRoots(doc *LayoutDoc) map[string]*Node {
	roots := make(map[string]*Node)
	for i := range doc.Spaces {
		for j := range doc.Spaces[i].Tabs {
			tb := &doc.Spaces[i].Tabs[j]
			if tb.Root != nil {
				roots[tb.ID] = tb.Root
			}
		}
	}
	return roots
}

func collectDocLocalTerminals(doc *LayoutDoc) map[string]bool {
	out := make(map[string]bool)
	for i := range doc.Spaces {
		for j := range doc.Spaces[i].Tabs {
			collectNodeLocalTerminals(doc.Spaces[i].Tabs[j].Root, out)
		}
	}
	return out
}

func collectNodeLocalTerminals(n *Node, out map[string]bool) {
	if n == nil {
		return
	}
	if n.Type == NodeBlock && n.Content != nil && n.Content.Terminal != "" {
		out[n.Content.Terminal] = true
		return
	}
	for _, c := range n.Children {
		collectNodeLocalTerminals(c, out)
	}
}

func collectTabTerminals(machine string, n *Node, out *[]string) {
	if n == nil {
		return
	}
	if n.Type == NodeBlock && n.Content != nil && n.Content.Terminal != "" {
		addr := QualifyAddr(n.Content.Terminal, machine)
		if !slices.Contains(*out, addr) {
			*out = append(*out, addr)
		}
		return
	}
	for _, c := range n.Children {
		collectTabTerminals(machine, c, out)
	}
}
