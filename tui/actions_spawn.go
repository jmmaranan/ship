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

func (a *App) actionNewSpace() {
	a.panelFocus = panelNone
	machine, _, _, _ := a.session.ActiveCursor()
	cwd := a.activeCwdOrDefault()
	name := filepath.Base(cwd)
	if name == "" || name == "." || name == "/" {
		name = "space"
	}
	a.spawnTerminalForAction(&spawnTarget{
		machine:   machine,
		spaceID:   a.session.ReserveID(machine, "sp"),
		tabID:     a.session.ReserveID(machine, "tb"),
		cwd:       cwd,
		kind:      spawnNewSpace,
		spaceName: name,
		tabName:   "1",
	})
}

func (a *App) actionNewTab() {
	a.panelFocus = panelNone
	machine, spaceID, _, _ := a.session.ActiveCursor()
	if spaceID == "" {
		a.actionNewSpace()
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
	a.spawnTerminalForAction(&spawnTarget{
		machine: machine,
		spaceID: spaceID,
		tabID:   a.session.ReserveID(machine, "tb"),
		cwd:     a.activeCwdOrDefault(),
		kind:    spawnNewTab,
		tabName: strconv.Itoa(tabNum),
	})
}

func (a *App) actionSplit(axis ship.NodeType) {
	machine, spaceID, tabID, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		a.actionNewTab()
		return
	}
	kind := spawnSplitRow
	if axis == ship.NodeColumn {
		kind = spawnSplitCol
	}
	a.spawnTerminalForAction(&spawnTarget{
		machine: machine,
		spaceID: spaceID,
		tabID:   tabID,
		nodeID:  nodeID,
		cwd:     a.activeCwdOrDefault(),
		kind:    kind,
	})
}

func (a *App) actionStack() {
	machine, spaceID, tabID, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		a.actionNewTab()
		return
	}
	a.spawnTerminalForAction(&spawnTarget{
		machine: machine,
		spaceID: spaceID,
		tabID:   tabID,
		nodeID:  nodeID,
		cwd:     a.activeCwdOrDefault(),
		kind:    spawnStack,
	})
}

func (a *App) respawnFocusedPane() {
	machine, spaceID, tabID, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		return
	}
	a.spawnTerminalForAction(&spawnTarget{
		machine: machine,
		spaceID: spaceID,
		tabID:   tabID,
		nodeID:  nodeID,
		cwd:     a.activeCwdOrDefault(),
		kind:    spawnRespawn,
	})
}

func (a *App) initialSpawnSize(target *spawnTarget) (cols, rows int) {
	full := uv.Rect(0, 0, max(20, a.width), max(6, a.height))
	layout := computeBentoLayout(full, a.cfg.SidebarVisible, a.cfg.SidebarWidth, a.drawerOpen, a.drawerWidth, a.cfg.StatusBar)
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

func (a *App) spawnTerminalForAction(target *spawnTarget) {
	disp := envDisplay(&a.pal, 8, 16)
	cols, rows := a.initialSpawnSize(target)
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
		a.inFlightSpaceSpawns[target.spaceID]++
		a.hadSpaces = true
	}
	tCopy := *target
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		term, err := client.RunTerminal(ctx, req)
		a.post(func() { //nolint:contextcheck // single-writer loop attaches streams on App's bgCtx
			if tCopy.spaceID != "" {
				if a.inFlightSpaceSpawns[tCopy.spaceID] <= 1 {
					delete(a.inFlightSpaceSpawns, tCopy.spaceID)
				} else {
					a.inFlightSpaceSpawns[tCopy.spaceID]--
				}
			}
			if err != nil {
				a.showToastNow(fmt.Sprintf("Spawn failed: %v", err), true)
				a.pruneEmptySpacesAndMaybeQuit()
				return
			}
			a.mountSpawnedTerminal(&tCopy, &term)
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

func (a *App) mountSpawnedTerminal(target *spawnTarget, term *ship.Terminal) {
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
		a.replaceLeafTerminal(target.machine, target.nodeID, localID)
	}
	if a.totalSpacesCount() > 0 {
		a.hadSpaces = true
	}
	a.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
	a.markFrameDirty()
}

func (a *App) replaceLeafTerminal(machine, nodeID, newLocalID string) {
	oldAddr, ok := a.session.ReplaceNodeTerminal(machine, nodeID, newLocalID)
	if ok && oldAddr != "" && oldAddr != ship.QualifyAddr(newLocalID, machine) {
		a.disposeTerminals([]string{oldAddr})
	}
}

func (a *App) closeFocusedPane() {
	machine, _, _, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		return
	}
	addr, ok := a.session.CloseNode(machine, nodeID)
	if !ok {
		return
	}
	if addr != "" {
		a.disposeTerminals([]string{addr})
	}
	a.pruneEmptySpacesAndMaybeQuit()
	a.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
}

func (a *App) closeActiveTab() {
	machine, _, tabID, _ := a.session.ActiveCursor()
	a.closeTabByID(machine, tabID)
}

func (a *App) closeTabByID(machine, tabID string) {
	if tabID == "" {
		return
	}
	addrs, ok := a.session.CloseTab(machine, tabID)
	if !ok {
		return
	}
	a.disposeTerminals(addrs)
	a.pruneEmptySpacesAndMaybeQuit()
	a.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
	a.markFrameDirty()
}

func (a *App) deleteActiveSpace() {
	machine, spaceID, _, _ := a.session.ActiveCursor()
	if spaceID == "" {
		return
	}
	addrs, ok := a.session.DeleteSpace(machine, spaceID)
	if !ok {
		return
	}
	a.disposeTerminals(addrs)
	a.pruneEmptySpacesAndMaybeQuit()
	a.reconcileAttachments()
	a.syncPaneSizes()
	a.syncTimers()
}

func (a *App) totalSpacesCount() int {
	total := 0
	if md, ok := a.session.Doc(""); ok {
		total += len(md.Doc.Spaces)
	}
	machines := a.session.Machines()
	for i := range machines {
		if md, ok := a.session.Doc(machines[i].Name); ok {
			total += len(md.Doc.Spaces)
		}
	}
	return total
}

func (a *App) pruneEmptySpacesAndMaybeQuit() {
	if a.totalSpacesCount() > 0 {
		a.hadSpaces = true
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
			if len(sp.Tabs) == 0 && a.inFlightSpaceSpawns[sp.ID] == 0 {
				emptyIDs = append(emptyIDs, sp.ID)
			}
		}
		for _, spID := range emptyIDs {
			addrs, deleted := a.session.DeleteSpace(m, spID)
			if deleted && len(addrs) > 0 {
				a.disposeTerminals(addrs)
			}
		}
	}
	if a.hadSpaces && a.totalSpacesCount() == 0 && len(a.inFlightSpaceSpawns) == 0 {
		a.requestQuit(nil)
	}
}

// disposeTerminals closes attached streams and kills only non-Caller, non-Keep
// terminals. Caller and Keep==true terminals have their placement labels cleared instead.
func (a *App) disposeTerminals(addrs []string) {
	client := a.client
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
			a.spawnBG(func(ctx context.Context) {
				_, _ = client.SetLabels(ctx, tAddr, clearLabels)
			})
			continue
		}
		tAddr := addr
		live := term.IsLive() && !term.IsLost()
		a.spawnBG(func(ctx context.Context) {
			if live {
				_, _ = client.KillTerminal(ctx, tAddr)
			}
			_ = client.RemoveTerminal(ctx, tAddr)
		})
	}
}

func (a *App) togglePinTerminal(addr string) {
	term, ok := a.session.Terminal(addr)
	if !ok {
		return
	}
	val := "1"
	if term.IsPinned() {
		val = ""
	}
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		_, _ = client.SetLabels(ctx, addr, map[string]string{ship.LabelPinned: val})
	})
}

func (a *App) activeCwdOrDefault() string {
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
