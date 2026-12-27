package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"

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
	machine   string
	spaceID   string
	tabID     string
	nodeID    string
	cwd       string
	spaceName string
	tabName   string
	kind      spawnKind
}

func (s *coreSync) actionNewSpace() {
	a := s.app
	a.panels.focus = panelNone
	machine, _, _, _ := a.session.ActiveCursor()
	cwd := s.activeCwdOrDefault()
	name := filepath.Base(cwd)
	if name == "" || name == "." || name == "/" {
		name = "space"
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
		machine: machine,
		spaceID: spaceID,
		tabID:   tabID,
		nodeID:  nodeID,
		cwd:     s.activeCwdOrDefault(),
		kind:    kind,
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
		machine: machine,
		spaceID: spaceID,
		tabID:   tabID,
		nodeID:  nodeID,
		cwd:     s.activeCwdOrDefault(),
		kind:    spawnStack,
	})
}

func (s *coreSync) respawnFocusedPane() {
	a := s.app
	machine, spaceID, tabID, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		return
	}
	s.spawnTerminalForAction(&spawnTarget{
		machine: machine,
		spaceID: spaceID,
		tabID:   tabID,
		nodeID:  nodeID,
		cwd:     s.activeCwdOrDefault(),
		kind:    spawnRespawn,
	})
}

func (s *coreSync) initialSpawnSize(target *spawnTarget) (cols, rows int) {
	a := s.app
	full := uv.Rect(0, 0, max(20, a.comp.width), max(6, a.comp.height))
	layout := computeBentoLayout(full, a.cfg.SidebarVisible, a.cfg.SidebarWidth, a.panels.drawerOpen, a.panels.drawerWidth, a.cfg.StatusBar)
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
	disp := envDisplay(&a.pal, 8, 16)
	cols, rows := s.initialSpawnSize(target)
	labels := map[string]string{}
	if target.spaceID != "" {
		labels[ship.LabelSpace] = target.spaceID
	}
	if target.tabID != "" {
		labels[ship.LabelTab] = target.tabID
	}
	if where := spawnWhereLabel(target); where != "" {
		labels[ship.LabelWhere] = where
	}
	req := ship.RunRequest{
		Cwd:     target.cwd,
		On:      target.machine,
		Caller:  a.opts.Caller,
		Size:    &ship.InitialSize{Cols: safeUint16(cols), Rows: safeUint16(rows)},
		Display: &disp,
		Labels:  labels,
		// R2: keep Rm false so daemon restarts preserve saved layouts;
		// mounted interactive shells are removed on "finished" in handleTerminalFinished.
		Rm: false,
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
				a.showToastNow(fmt.Sprintf("Spawn failed: %v", err), true)
				s.pruneEmptySpacesAndMaybeQuit()
				return
			}
			s.mountSpawnedTerminal(&tCopy, &term)
		})
	})
}

func spawnWhereLabel(target *spawnTarget) string {
	switch {
	case target.spaceID != "" && target.tabID != "":
		return target.spaceID + "/" + target.tabID
	case target.spaceID != "":
		return target.spaceID
	default:
		return ""
	}
}

func (s *coreSync) mountSpawnedTerminal(target *spawnTarget, term *ship.Terminal) {
	a := s.app
	localID := ship.LocalID(term.Address, target.machine)
	switch target.kind {
	case spawnNewSpace:
		a.session.CreateSpaceWithIDs(target.machine, target.spaceID, target.spaceName, target.cwd, target.tabID, target.tabName, localID)
	case spawnNewTab:
		a.session.CreateTabWithID(target.machine, target.spaceID, target.tabID, target.tabName, localID)
	case spawnSplitRow:
		_, _ = a.session.SplitFocused(ship.NodeRow, localID)
	case spawnSplitCol:
		_, _ = a.session.SplitFocused(ship.NodeColumn, localID)
	case spawnStack:
		_, _ = a.session.StackFocused(localID)
	case spawnRespawn:
		s.replaceLeafTerminal(target.machine, target.nodeID, localID)
	}
	if s.totalSpacesCount() > 0 {
		s.hadSpaces = true
	}
	s.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
	a.loop.markFrameDirty()
}

func (s *coreSync) replaceLeafTerminal(machine, nodeID, newLocalID string) {
	oldAddr, ok := s.app.session.ReplaceNodeTerminal(machine, nodeID, newLocalID)
	if ok && oldAddr != "" && oldAddr != ship.QualifyAddr(newLocalID, machine) {
		s.disposeTerminals([]string{oldAddr})
	}
}

func (s *coreSync) closeFocusedPane() {
	a := s.app
	machine, _, _, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		return
	}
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

func (s *coreSync) deleteActiveSpace() {
	a := s.app
	machine, spaceID, _, _ := a.session.ActiveCursor()
	if spaceID == "" {
		return
	}
	addrs, ok := a.session.DeleteSpace(machine, spaceID)
	if !ok {
		return
	}
	s.disposeTerminals(addrs)
	s.pruneEmptySpacesAndMaybeQuit()
	s.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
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

// disposeTerminals closes attached streams and kills only non-Caller, non-Keep
// terminals. Caller and Keep==true terminals have their placement labels cleared instead.
func (s *coreSync) disposeTerminals(addrs []string) {
	a := s.app
	client := s.client
	for _, addr := range addrs {
		if rt, ok := a.runtimes[addr]; ok {
			rt.close()
			delete(a.runtimes, addr)
		}
		term, exists := a.session.Terminal(addr)
		if !exists {
			continue
		}
		if (a.opts.Caller != "" && addr == a.opts.Caller) || term.Keep {
			clearLabels := map[string]string{
				ship.LabelSpace: "",
				ship.LabelTab:   "",
				ship.LabelWhere: "",
			}
			tAddr := addr
			a.loop.spawnBG(func(ctx context.Context) {
				_, _ = client.SetLabels(ctx, tAddr, clearLabels)
			})
			continue
		}
		tAddr := addr
		live := term.IsLive() && !term.IsLost()
		a.loop.spawnBG(func(ctx context.Context) {
			if live {
				_, _ = client.KillTerminal(ctx, tAddr)
			}
			_ = client.RemoveTerminal(ctx, tAddr)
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
