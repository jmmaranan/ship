package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type spawnKind uint8

const (
	spawnNewSpace spawnKind = iota + 1
	spawnNewTab
	spawnSplitRow
	spawnSplitCol
	spawnStack
	spawnRespawn
)

type spawnTarget struct {
	machine    string
	spaceID    string
	tabID      string
	nodeID     string
	anchorTerm string
	cwd        string
	spaceName  string
	tabName    string
	kind       spawnKind
	before     bool
	weight     float64
	noFocus    bool
	argv       []string
	line       string
}

type pendingSpawn struct {
	addr        string
	localID     string
	target      spawnTarget
	disposeAddr string
}

const (
	defaultSpaceName  = "space"
	disposeRPCTimeout = 2 * time.Second
)

func (s *coreSync) actionNewSpace() {
	a := s.app
	a.panels.focus = panelNone
	machine, _, _, _ := a.session.ActiveCursor()
	cwd := s.activeCwdOrDefault()
	name := filepath.Base(cwd)
	if name == "" || name == "." || name == "/" {
		name = defaultSpaceName
	}
	s.spawnTerminalForAction(&spawnTarget{
		machine:   machine,
		spaceID:   a.session.ReserveID(machine, "sp"),
		tabID:     a.session.ReserveID(machine, "tb"),
		cwd:       cwd,
		kind:      spawnNewSpace,
		spaceName: name,
		tabName:   "1",
	})
}

func (s *coreSync) actionNewTab() {
	a := s.app
	a.panels.focus = panelNone
	machine, spaceID, _, _ := a.session.ActiveCursor()
	if spaceID == "" {
		s.actionNewSpace()
		return
	}
	tabNum := 1
	if md, ok := a.session.Doc(machine); ok {
		for i := range md.Doc.Spaces {
			if md.Doc.Spaces[i].ID == spaceID {
				tabNum = len(md.Doc.Spaces[i].Tabs) + 1
				break
			}
		}
	}
	s.spawnTerminalForAction(&spawnTarget{
		machine: machine,
		spaceID: spaceID,
		tabID:   a.session.ReserveID(machine, "tb"),
		cwd:     s.activeCwdOrDefault(),
		kind:    spawnNewTab,
		tabName: strconv.Itoa(tabNum),
	})
}

func (s *coreSync) actionSplit(axis ship.NodeType) {
	a := s.app
	machine, spaceID, tabID, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		s.actionNewTab()
		return
	}
	kind := spawnSplitRow
	if axis == ship.NodeColumn {
		kind = spawnSplitCol
	}
	s.spawnTerminalForAction(&spawnTarget{
		machine:    machine,
		spaceID:    spaceID,
		tabID:      tabID,
		nodeID:     nodeID,
		anchorTerm: ship.LocalID(a.activeTerminalAddr(), machine),
		cwd:        s.activeCwdOrDefault(),
		kind:       kind,
	})
}

func (s *coreSync) actionStack() {
	a := s.app
	machine, spaceID, tabID, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		s.actionNewTab()
		return
	}
	s.spawnTerminalForAction(&spawnTarget{
		machine:    machine,
		spaceID:    spaceID,
		tabID:      tabID,
		nodeID:     nodeID,
		anchorTerm: ship.LocalID(a.activeTerminalAddr(), machine),
		cwd:        s.activeCwdOrDefault(),
		kind:       spawnStack,
	})
}

func (s *coreSync) respawnFocusedPane() {
	a := s.app
	machine, spaceID, tabID, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		return
	}
	s.spawnTerminalForAction(&spawnTarget{
		machine:    machine,
		spaceID:    spaceID,
		tabID:      tabID,
		nodeID:     nodeID,
		anchorTerm: ship.LocalID(a.activeTerminalAddr(), machine),
		cwd:        s.activeCwdOrDefault(),
		kind:       spawnRespawn,
	})
}

func (s *coreSync) initialSpawnSize(target *spawnTarget) (cols, rows int) {
	a := s.app
	full := uv.Rect(0, 0, max(20, a.comp.width), max(6, a.comp.height))
	layout := computeBentoLayout(full, a.cfg.SidebarVisible, a.cfg.SidebarWidth, a.panels.drawerOpen, a.panels.drawerWidth, a.cfg.StatusBar)
	hideTabBarIfDisabled(&layout, a.cfg.ShowTabBar)
	paneArea := layout.panes
	cols, rows = max(20, paneArea.Dx()-2), max(6, paneArea.Dy()-2)
	if addr := a.activeTerminalAddr(); addr != "" && (target.kind == spawnSplitRow || target.kind == spawnSplitCol || target.kind == spawnStack || target.kind == spawnRespawn) {
		curC, curR := a.desiredPaneSize(addr)
		cols, rows = max(20, curC), max(6, curR)
	}
	switch target.kind {
	case spawnSplitRow:
		cols = max(20, (cols+3)/2-2)
	case spawnSplitCol:
		rows = max(6, (rows+3)/2-2)
	}
	return cols, rows
}

func (s *coreSync) spawnTerminalForAction(target *spawnTarget) {
	a := s.app
	pxW, pxH := a.comp.cellPixels()
	disp := envDisplay(&a.pal, pxW, pxH)
	cols, rows := s.initialSpawnSize(target)
	req := ship.RunRequest{
		Cwd:     target.cwd,
		On:      target.machine,
		Caller:  a.opts.Caller,
		Size:    &ship.InitialSize{Cols: safeUint16(cols), Rows: safeUint16(rows)},
		Display: &disp,
		// Omit placement labels at spawn time so passive viewers do not pre-adopt
		// 'created' into a wrong pane/axis before our authoritative LayoutDoc saves;
		// dispatchLabelSyncs pushes herdr.space/herdr.tab/where once DocSet commits.
		// R2: keep Rm false so daemon restarts preserve saved layouts;
		// mounted interactive shells are removed on "finished" in handleTerminalFinished.
		Rm:   false,
		Keep: a.cfg.KeepTerminals,
	}
	if len(target.argv) > 0 {
		req.Argv = append([]string(nil), target.argv...)
	}
	if target.line != "" {
		req.Line = target.line
	}
	if target.machine == "" && a.opts.TerminalBrowserSocket != "" {
		req.Env = map[string]string{
			"TERMINAL_BROWSER_TERMINAL_SOCKET": a.opts.TerminalBrowserSocket,
		}
	}
	if target.spaceID != "" {
		s.inFlightSpaceSpawns[target.spaceID]++
		s.hadSpaces = true
	}
	tCopy := *target
	client := s.client
	a.loop.spawnBG(func(ctx context.Context) {
		term, err := client.RunTerminal(ctx, req)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop attaches streams on App's bgCtx
			if tCopy.spaceID != "" {
				if s.inFlightSpaceSpawns[tCopy.spaceID] <= 1 {
					delete(s.inFlightSpaceSpawns, tCopy.spaceID)
				} else {
					s.inFlightSpaceSpawns[tCopy.spaceID]--
				}
			}
			if err != nil {
				a.activity.recordErrorAndToast("terminal.run", fmt.Sprintf("Spawn failed: %v", err), err, "", a.showToastNow)
				s.pruneEmptySpacesAndMaybeQuit()
				return
			}
			s.mountSpawnedTerminal(&tCopy, &term)
		})
	})
}

func (s *coreSync) mountSpawnedTerminal(target *spawnTarget, term *ship.Terminal) {
	a := s.app
	checkTerm := term
	if latest, ok := a.session.Terminal(term.Address); ok {
		checkTerm = &latest
	}
	if !checkTerm.IsLive() && shouldAutoCloseFinished(checkTerm) {
		if isInteractiveShell(checkTerm) {
			tAddr := term.Address
			client := s.client
			a.loop.spawnBG(func(ctx context.Context) {
				_ = client.RemoveTerminal(ctx, tAddr)
			})
		}
		s.pruneEmptySpacesAndMaybeQuit()
		return
	}
	prevM, prevS, prevT, prevN := a.session.ActiveCursor()
	localID := ship.LocalID(term.Address, target.machine)
	delete(s.pendingCloses, term.Address)
	s.recordPendingSpawn(term.Address, localID, target)
	s.applySpawnTarget(target, localID)
	if target.noFocus && prevN != "" {
		a.session.FocusNode(prevM, prevS, prevT, prevN)
	}
	if s.totalSpacesCount() > 0 {
		s.hadSpaces = true
	}
	s.reconcileAttachments()
	a.syncPaneSizes()
	s.flushDirtyDocs()
	a.syncTimers()
	a.loop.markFrameDirty()
}

func (s *coreSync) applySpawnTarget(target *spawnTarget, localID string) {
	a := s.app
	switch target.kind {
	case spawnNewSpace:
		a.session.CreateSpaceWithIDs(target.machine, target.spaceID, target.spaceName, target.cwd, target.tabID, target.tabName, localID)
	case spawnNewTab:
		a.session.CreateTabWithID(target.machine, target.spaceID, target.tabID, target.tabName, localID)
	case spawnSplitRow:
		_, _ = a.session.SplitTarget(&ship.SplitSpec{
			Machine:        target.machine,
			SpaceID:        target.spaceID,
			TabID:          target.tabID,
			TargetNodeID:   target.nodeID,
			AnchorTerminal: target.anchorTerm,
			Axis:           ship.NodeRow,
			NewTerminal:    localID,
			Before:         target.before,
			Weight:         target.weight,
		})
	case spawnSplitCol:
		_, _ = a.session.SplitTarget(&ship.SplitSpec{
			Machine:        target.machine,
			SpaceID:        target.spaceID,
			TabID:          target.tabID,
			TargetNodeID:   target.nodeID,
			AnchorTerminal: target.anchorTerm,
			Axis:           ship.NodeColumn,
			NewTerminal:    localID,
			Before:         target.before,
			Weight:         target.weight,
		})
	case spawnStack:
		_, _ = a.session.StackTarget(&ship.SplitSpec{
			Machine:        target.machine,
			SpaceID:        target.spaceID,
			TabID:          target.tabID,
			TargetNodeID:   target.nodeID,
			AnchorTerminal: target.anchorTerm,
			NewTerminal:    localID,
		})
	case spawnRespawn:
		s.replaceLeafTerminal(target, localID)
	}
	if isTerminalMounted(a.session, target.machine, localID) {
		return
	}
	// The target tab or space vanished while RunTerminal was in flight:
	// fall back to a fresh tab, or a fresh space, so the shell is never lost.
	a.session.CreateTabWithID(target.machine, target.spaceID, target.tabID, fallbackTabName(a.session, target), localID)
	if isTerminalMounted(a.session, target.machine, localID) {
		return
	}
	a.session.CreateSpaceWithIDs(target.machine, target.spaceID, fallbackSpaceName(target), target.cwd, target.tabID, fallbackTabName(a.session, target), localID)
}

func isTerminalMounted(sess *ship.Session, machine, localID string) bool {
	md, ok := sess.Doc(machine)
	if !ok {
		return false
	}
	_, _, n := md.Doc.FindTerminal(localID)
	return n != nil
}

func fallbackSpaceName(target *spawnTarget) string {
	if target.spaceName != "" {
		return target.spaceName
	}
	name := filepath.Base(target.cwd)
	if name == "" || name == "." || name == "/" {
		return defaultSpaceName
	}
	return name
}

func fallbackTabName(sess *ship.Session, target *spawnTarget) string {
	if target.tabName != "" {
		return target.tabName
	}
	if md, ok := sess.Doc(target.machine); ok {
		for i := range md.Doc.Spaces {
			if md.Doc.Spaces[i].ID == target.spaceID {
				return strconv.Itoa(len(md.Doc.Spaces[i].Tabs) + 1)
			}
		}
	}
	return "1"
}

func (s *coreSync) recordPendingSpawn(addr, localID string, target *spawnTarget) {
	for i := range s.pendingSpawns {
		if s.pendingSpawns[i].addr == addr {
			s.pendingSpawns[i].localID = localID
			s.pendingSpawns[i].target = *target
			return
		}
	}
	s.pendingSpawns = append(s.pendingSpawns, pendingSpawn{
		addr:    addr,
		localID: localID,
		target:  *target,
	})
}

func (s *coreSync) dropPendingSpawn(addr string) {
	out := s.pendingSpawns[:0]
	for i := range s.pendingSpawns {
		if s.pendingSpawns[i].addr != addr {
			out = append(out, s.pendingSpawns[i])
		}
	}
	s.pendingSpawns = out
}

func (s *coreSync) clearCommittedPendingSpawns(machine string, savedDoc *ship.LayoutDoc) {
	var toDispose []string
	out := s.pendingSpawns[:0]
	for i := range s.pendingSpawns {
		ps := &s.pendingSpawns[i]
		if ps.target.machine == machine {
			if _, _, n := savedDoc.FindTerminal(ps.localID); n != nil {
				if ps.disposeAddr != "" {
					toDispose = append(toDispose, ps.disposeAddr)
				}
				continue
			}
		}
		out = append(out, *ps)
	}
	s.pendingSpawns = out
	if len(toDispose) > 0 {
		s.disposeTerminals(toDispose)
	}
}

func (s *coreSync) hasPendingSpawnsForMachine(machine string) bool {
	for i := range s.pendingSpawns {
		if s.pendingSpawns[i].target.machine == machine {
			return true
		}
	}
	return false
}

func (s *coreSync) reapplyPendingSpawns(machine string) bool {
	a := s.app
	var toApply []int
	out := s.pendingSpawns[:0]
	for i := range s.pendingSpawns {
		ps := s.pendingSpawns[i]
		if ps.target.machine != machine {
			out = append(out, ps)
			continue
		}
		if term, ok := a.session.Terminal(ps.addr); ok && !term.IsLive() && shouldAutoCloseFinished(&term) {
			continue
		}
		toApply = append(toApply, len(out))
		out = append(out, ps)
	}
	s.pendingSpawns = out
	for _, idx := range toApply {
		ps := s.pendingSpawns[idx]
		s.applySpawnTarget(&ps.target, ps.localID)
	}
	return len(toApply) > 0
}

func (s *coreSync) replaceLeafTerminal(target *spawnTarget, newLocalID string) {
	oldAddr, ok := s.app.session.ReplaceNodeTerminal(target.machine, target.nodeID, newLocalID)
	if !ok && target.anchorTerm != "" {
		if md, exists := s.app.session.Doc(target.machine); exists {
			if _, _, existing := md.Doc.FindTerminal(target.anchorTerm); existing != nil {
				oldAddr, ok = s.app.session.ReplaceNodeTerminal(target.machine, existing.ID, newLocalID)
			}
		}
	}
	if !ok {
		_, _ = s.app.session.SplitTarget(&ship.SplitSpec{
			Machine:     target.machine,
			SpaceID:     target.spaceID,
			TabID:       target.tabID,
			Axis:        ship.NodeRow,
			NewTerminal: newLocalID,
		})
		return
	}
	newAddr := ship.QualifyAddr(newLocalID, target.machine)
	if oldAddr == "" || oldAddr == newAddr {
		return
	}
	// Defer disposing the replaced terminal until DocSet commits so a CAS
	// conflict refetch cannot prune the anchor leaf before reapplyPendingSpawns.
	for i := range s.pendingSpawns {
		if s.pendingSpawns[i].addr == newAddr {
			s.pendingSpawns[i].disposeAddr = oldAddr
			return
		}
	}
	s.disposeTerminals([]string{oldAddr})
}

func (s *coreSync) closeFocusedPane() {
	machine, _, _, nodeID := s.app.session.ActiveCursor()
	s.closeNodeByID(machine, nodeID)
}

func (s *coreSync) closeNodeByID(machine, nodeID string) {
	if nodeID == "" {
		return
	}
	a := s.app
	addr, ok := a.session.CloseNode(machine, nodeID)
	if !ok {
		return
	}
	if addr != "" {
		s.disposeTerminals([]string{addr})
	}
	s.pruneEmptySpacesAndMaybeQuit()
	s.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
}

func (s *coreSync) closeActiveTab() {
	machine, _, tabID, _ := s.app.session.ActiveCursor()
	s.closeTabByID(machine, tabID)
}

func (s *coreSync) closeTabByID(machine, tabID string) {
	if tabID == "" {
		return
	}
	a := s.app
	addrs, ok := a.session.CloseTab(machine, tabID)
	if !ok {
		return
	}
	s.disposeTerminals(addrs)
	s.pruneEmptySpacesAndMaybeQuit()
	s.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
	a.loop.markFrameDirty()
}

func (s *coreSync) deleteSpaceByID(machine, spaceID string) bool {
	if spaceID == "" {
		return false
	}
	a := s.app
	addrs, ok := a.session.DeleteSpace(machine, spaceID)
	if !ok {
		return false
	}
	s.disposeTerminals(addrs)
	s.pruneEmptySpacesAndMaybeQuit()
	s.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
	return true
}

func (s *coreSync) totalSpacesCount() int {
	sess := s.app.session
	total := 0
	if md, ok := sess.Doc(""); ok {
		total += len(md.Doc.Spaces)
	}
	machines := sess.Machines()
	for i := range machines {
		if md, ok := sess.Doc(machines[i].Name); ok {
			total += len(md.Doc.Spaces)
		}
	}
	return total
}

func (s *coreSync) pruneEmptySpacesAndMaybeQuit() {
	a := s.app
	if s.totalSpacesCount() > 0 {
		s.hadSpaces = true
	}
	peers := a.session.Machines()
	machines := make([]string, 1, 1+len(peers))
	for i := range peers {
		machines = append(machines, peers[i].Name)
	}
	for _, m := range machines {
		md, ok := a.session.Doc(m)
		if !ok || !md.Loaded {
			continue
		}
		var emptyIDs []string
		for i := range md.Doc.Spaces {
			sp := &md.Doc.Spaces[i]
			if len(sp.Tabs) == 0 && s.inFlightSpaceSpawns[sp.ID] == 0 {
				emptyIDs = append(emptyIDs, sp.ID)
			}
		}
		for _, spID := range emptyIDs {
			addrs, deleted := a.session.DeleteSpace(m, spID)
			if deleted && len(addrs) > 0 {
				s.disposeTerminals(addrs)
			}
		}
	}
	if s.hadSpaces && s.totalSpacesCount() == 0 && len(s.inFlightSpaceSpawns) == 0 {
		a.loop.requestQuit(nil)
	}
}

// disposeTerminals closes attached streams and terminates closed terminals.
// Only ship's own host terminal (opts.Caller) stays unmount-only, deferring
// placement-label clearing until DocSet commits so peer viewers do not race.
// Explicit closes of keep==true terminals clear keep before killing/removing.
func (s *coreSync) disposeTerminals(addrs []string) {
	a := s.app
	client := s.client
	hasUnmountClear := false
	for _, addr := range addrs {
		s.dropPendingSpawn(addr)
		if rt, ok := a.runtimes[addr]; ok {
			rt.close()
			delete(a.runtimes, addr)
		}
		term, exists := a.session.Terminal(addr)
		if !exists {
			continue
		}
		isCaller := a.opts.Caller != "" && addr == a.opts.Caller
		if s.pendingCloses == nil {
			s.pendingCloses = make(map[string]bool)
		}
		s.pendingCloses[addr] = isCaller
		if isCaller {
			delete(s.labelSyncSent, addr)
			hasUnmountClear = true
			continue
		}
		tAddr := addr
		live := term.IsLive() && !term.IsLost()
		keep := term.Keep
		a.loop.spawnBG(func(ctx context.Context) {
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), disposeRPCTimeout)
			defer cancel()
			if keep && live {
				_, _ = client.SetKeep(dctx, tAddr, false)
			}
			if live {
				_, _ = client.KillTerminal(dctx, tAddr)
			}
			_ = client.RemoveTerminal(dctx, tAddr)
		})
	}
	if hasUnmountClear {
		s.flushDirtyDocs()
	}
}

func (s *coreSync) reapplyPendingCloses(machine string) bool {
	if len(s.pendingCloses) == 0 {
		return false
	}
	a := s.app
	md, ok := a.session.Doc(machine)
	if !ok {
		return false
	}
	changed := false
	for addr := range s.pendingCloses {
		m, localID := ship.SplitAddr(addr)
		if m != machine {
			continue
		}
		for {
			_, _, n := md.Doc.FindTerminal(localID)
			if n == nil {
				break
			}
			if _, closed := a.session.CloseNode(machine, n.ID); !closed {
				break
			}
			changed = true
		}
	}
	return changed
}

func (s *coreSync) flushPendingCloses(machine string, savedDoc *ship.LayoutDoc) {
	if len(s.pendingCloses) == 0 {
		return
	}
	a := s.app
	client := s.client
	curDoc, hasCur := a.session.Doc(machine)
	for addr, clearLabelsNeeded := range s.pendingCloses {
		m, localID := ship.SplitAddr(addr)
		if m != machine {
			continue
		}
		if hasCur {
			if _, _, n := curDoc.Doc.FindTerminal(localID); n != nil {
				delete(s.pendingCloses, addr)
				continue
			}
		}
		if _, _, n := savedDoc.FindTerminal(localID); n != nil {
			continue
		}
		delete(s.pendingCloses, addr)
		if !clearLabelsNeeded {
			continue
		}
		delete(s.labelSyncSent, addr)
		clearLabels := map[string]string{
			ship.LabelSpace: "",
			ship.LabelTab:   "",
			ship.LabelWhere: "",
		}
		tAddr := addr
		a.loop.spawnBG(func(ctx context.Context) {
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), disposeRPCTimeout)
			defer cancel()
			_, _ = client.SetLabels(dctx, tAddr, clearLabels)
		})
	}
}

func (s *coreSync) togglePinTerminal(addr string) {
	a := s.app
	term, ok := a.session.Terminal(addr)
	if !ok {
		return
	}
	val := "1"
	if term.IsPinned() {
		val = ""
	}
	client := s.client
	a.loop.spawnBG(func(ctx context.Context) {
		_, _ = client.SetLabels(ctx, addr, map[string]string{ship.LabelPinned: val})
	})
}

func (s *coreSync) activeCwdOrDefault() string {
	a := s.app
	if rt := a.activeRuntime(); rt != nil {
		if cwd := localReportedCwd(rt.vt.ReportedCwd()); cwd != "" {
			return cwd
		}
		if t, ok := a.session.Terminal(rt.addr); ok && t.EffectiveCwd() != "" {
			return t.EffectiveCwd()
		}
	}
	return defaultWorkingDir()
}
