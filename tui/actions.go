package tui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jmmaranan/ship"
)

const (
	actToggleSidebar   = "toggle_sidebar"
	actToggleSpaces    = "toggle_spaces"
	actToggleDrawer    = "toggle_drawer"
	actToggleFiles     = "toggle_files"
	actNewSpace        = "new_space"
	actPrevSpace       = "prev_space"
	actNextSpace       = "next_space"
	actSelectSpace     = "select_space"
	actDeleteSpace     = "delete_space"
	actTogglePinSpace  = "toggle_pin_space"
	actNewTab          = "new_tab"
	actNextTab         = "next_tab"
	actPrevTab         = "prev_tab"
	actSelectTab       = "select_tab"
	actCloseTab        = "close_tab"
	actSplitRight      = "split_right"
	actFocusLeft       = "focus_left"
	actFocusDown       = "focus_down"
	actFocusUp         = "focus_up"
	actFocusRight      = "focus_right"
	actFocusTerminal   = "focus_terminal"
	respSidebarVisible = "sidebar_visible"
	respDrawerOpen     = "drawer_open"
	opTuiDo            = "tui.do"
)

func (a *App) dispatchAction(action string, args map[string]any) (any, error) {
	if action == "set_layout_mode" {
		return a.actionSetLayoutMode(args)
	}
	if res, ok := a.input.dispatchModalAction(action, args); ok {
		return res, nil
	}
	if res, ok := a.dispatchPanelAction(action, args); ok {
		return res, nil
	}
	switch action {
	case hintLabelDetach:
		a.loop.requestQuit(nil)
		return map[string]any{"ok": true}, nil
	case "reload_config":
		return a.actionReloadConfig()
	case "jump_attention":
		a.panels.focus = panelNone
		a.actionJumpAttention()
		return map[string]any{"ok": true}, nil
	case actToast:
		msg := argString(args, "message")
		isErr := argString(args, "error") == "true"
		if isErr {
			a.activity.recordErrorAndToast("toast", msg, nil, "", a.showToastNow)
		} else {
			a.showToastNow(msg, false)
			if msg != "" {
				a.activity.recordNotification(activityEntry{Level: activityLevelInfo, Message: msg})
				a.comp.emitHostNotification("ship", msg, "", false)
			}
		}
		return map[string]any{"ok": true}, nil
	default:
		return a.dispatchLayoutAction(action, args)
	}
}

func (a *App) dispatchPanelAction(action string, args map[string]any) (any, bool) {
	switch action {
	case actToggleSidebar:
		a.actionToggleSidebar()
		return map[string]any{respSidebarVisible: a.cfg.SidebarVisible}, true
	case "focus_sidebar":
		a.panels.actionFocusSidebar(args)
		return map[string]any{"ok": true}, true
	case actToggleDrawer:
		a.actionToggleDrawer()
		return map[string]any{respDrawerOpen: a.panels.drawerOpen}, true
	case actToggleDrawerZoom:
		return map[string]any{respDrawerZoomed: a.panels.drawer.toggleZoom()}, true
	case "focus_drawer":
		a.panels.actionFocusDrawer(args)
		return map[string]any{"ok": true}, true
	case actToggleSpaces:
		a.panels.actionTogglePanel(panelSpaces)
		return map[string]any{respSidebarVisible: a.cfg.SidebarVisible}, true
	case "toggle_herd":
		a.panels.actionTogglePanel(panelHerd)
		return map[string]any{respSidebarVisible: a.cfg.SidebarVisible}, true
	case actToggleFiles:
		a.panels.actionTogglePanel(panelFiles)
		return map[string]any{respDrawerOpen: a.panels.drawerOpen}, true
	case "toggle_changes":
		a.panels.actionTogglePanel(panelChanges)
		return map[string]any{respDrawerOpen: a.panels.drawerOpen}, true
	default:
		return nil, false
	}
}

func (a *App) dispatchLayoutAction(action string, args map[string]any) (any, error) {
	switch action {
	case actNewSpace, actPrevSpace, actNextSpace, actSelectSpace, actDeleteSpace, actTogglePinSpace:
		a.handleSpaceAction(action, args)
	case actNewTab, actNextTab, actPrevTab, actSelectTab, actCloseTab:
		a.handleTabAction(action, args)
	case actSplitRight:
		a.panels.focus = panelNone
		a.sync.actionSplit(ship.NodeRow)
	case actSplitDown:
		a.panels.focus = panelNone
		a.sync.actionSplit(ship.NodeColumn)
	case "stack_pane":
		a.panels.focus = panelNone
		a.sync.actionStack()
	case "unstack_pane":
		a.panels.focus = panelNone
		a.session.UnstackFocused()
		a.syncPaneSizes()
	case "stack_next":
		a.panels.focus = panelNone
		a.session.CycleFocusedStack(1)
		a.syncPaneSizes()
	case "stack_prev":
		a.panels.focus = panelNone
		a.session.CycleFocusedStack(-1)
		a.syncPaneSizes()
	default:
		return a.dispatchFocusAndPaneAction(action, args)
	}
	a.loop.markFrameDirty()
	return map[string]any{"ok": true}, nil
}

func (a *App) handleSpaceAction(action string, args map[string]any) {
	switch action {
	case actNewSpace:
		a.sync.actionNewSpace()
	case actPrevSpace:
		a.panels.focus = panelNone
		a.panels.drawer.clearZoom()
		a.cycleSpace(-1)
	case actNextSpace:
		a.panels.focus = panelNone
		a.panels.drawer.clearZoom()
		a.cycleSpace(1)
	case actSelectSpace:
		a.panels.focus = panelNone
		a.panels.drawer.clearZoom()
		a.actionSelectSpace(argString(args, "machine"), argString(args, "space_id"))
	case actDeleteSpace:
		a.input.requestDeleteActiveSpace()
	case actTogglePinSpace:
		m, sID, _, _ := a.session.ActiveCursor()
		if argS := argString(args, "space_id"); argS != "" {
			sID = argS
			if _, hasM := args["machine"]; hasM {
				m = argString(args, "machine")
			}
		}
		if sID != "" {
			a.session.ToggleSpacePinned(m, sID)
		}
	}
}

func (a *App) handleTabAction(action string, args map[string]any) {
	switch action {
	case actNewTab:
		a.sync.actionNewTab()
	case actNextTab:
		a.panels.focus = panelNone
		a.panels.drawer.clearZoom()
		a.cycleTab(1)
	case actPrevTab:
		a.panels.focus = panelNone
		a.panels.drawer.clearZoom()
		a.cycleTab(-1)
	case actSelectTab:
		a.panels.focus = panelNone
		a.panels.drawer.clearZoom()
		a.actionSelectTabByArg(args)
	case actCloseTab:
		if a.isMobile() && a.panels.focus != panelNone {
			a.panels.focus = panelNone
			a.syncPaneSizes()
			return
		}
		a.input.requestCloseActiveTab()
	}
}

func (a *App) dispatchFocusAndPaneAction(action string, args map[string]any) (any, error) {
	if handled, err := a.handleFocusOrSwapAction(action, args); handled || err != nil {
		if err != nil {
			return nil, err
		}
		a.loop.markFrameDirty()
		return map[string]any{"ok": true}, nil
	}
	switch action {
	case "toggle_zoom":
		a.panels.drawer.handleToggleZoomAction()
	case "equalize_panes":
		a.session.EqualizeActiveTab()
		a.syncPaneSizes()
	case "resize_mode":
		if !a.isMobile() {
			a.input.resizeMode = !a.input.resizeMode
		}
	case "scroll_mode":
		a.input.toggleScrollMode()
	case actClosePane:
		handleClosePaneAction(a)
	case "toggle_pin":
		if addr := a.activeTerminalAddr(); addr != "" {
			a.sync.togglePinTerminal(addr)
		}
	case "mark_seen":
		if addr := a.activeTerminalAddr(); addr != "" {
			a.sync.maybeAdvanceSeen(addr)
		}
	default:
		return nil, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opTuiDo,
			Message: fmt.Sprintf("unknown action %q", action),
		}
	}
	a.loop.markFrameDirty()
	return map[string]any{"ok": true}, nil
}

func (in *inputState) toggleScrollMode() {
	a := in.app
	if in.scrollMode {
		in.scrollMode = false
		return
	}
	a.panels.focus = panelNone
	rt := a.activeRuntime()
	if rt == nil || rt.vt.IsAltScreen() {
		a.showToastNow("Scrollback unavailable in alternate screen", true)
		return
	}
	in.scrollMode = true
}

func handleClosePaneAction(a *App) {
	if a.isMobile() && a.panels.focus != panelNone {
		a.panels.focus = panelNone
		a.syncPaneSizes()
		return
	}
	a.input.requestCloseFocusedPane()
}

func (a *App) handleFocusOrSwapAction(action string, args map[string]any) (bool, error) {
	switch action {
	case actFocusLeft:
		a.panels.focus = panelNone
		if a.isMobile() {
			a.comp.cycleMobilePane(-1)
		} else {
			a.moveFocusDir(ship.NavLeft)
		}
	case actFocusDown:
		a.panels.focus = panelNone
		if a.isMobile() {
			a.comp.cycleMobilePane(1)
		} else {
			a.moveFocusDir(ship.NavDown)
		}
	case actFocusUp:
		a.panels.focus = panelNone
		if a.isMobile() {
			a.comp.cycleMobilePane(-1)
		} else {
			a.moveFocusDir(ship.NavUp)
		}
	case actFocusRight:
		a.panels.focus = panelNone
		if a.isMobile() {
			a.comp.cycleMobilePane(1)
		} else {
			a.moveFocusDir(ship.NavRight)
		}
	case actFocusTerminal:
		addr := argString(args, "terminal")
		if addr == "" {
			return false, &ship.Error{Kind: ship.ErrInvalid, Op: opTuiDo, Message: "terminal arg is required"}
		}
		a.panels.focus = panelNone
		a.focusOrMountTerminal(addr)
	case "swap_left":
		a.swapFocusedDir(ship.NavLeft)
	case "swap_down":
		a.swapFocusedDir(ship.NavDown)
	case "swap_up":
		a.swapFocusedDir(ship.NavUp)
	case "swap_right":
		a.swapFocusedDir(ship.NavRight)
	default:
		return false, nil
	}
	return true, nil
}

func (a *App) actionReloadConfig() (any, error) {
	if a.opts.OnReload == nil {
		return map[string]any{"ok": false}, nil
	}
	cfg, pal, err := a.opts.OnReload()
	if err != nil {
		a.activity.recordErrorAndToast("config.reload", fmt.Sprintf("Reload failed: %v", err), err, "", a.showToastNow)
		return nil, err
	}
	a.applyConfig(&cfg, &pal)
	a.showToastNow("Config reloaded", false)
	a.loop.markFrameDirty()
	return map[string]any{"ok": true}, nil
}

func (a *App) actionToggleSidebar() {
	if a.isMobile() {
		a.panels.toggleMobilePanel(panelSpaces)
		return
	}
	a.cfg.SidebarVisible = a.panels.drawerZoomed || !a.cfg.SidebarVisible
	if a.panels.drawerZoomed {
		a.panels.drawerZoomed = false
		a.comp.gfxNeedsRehydrate = true
	}
	a.panels.reconcileFocus()
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func (a *App) actionToggleDrawer() {
	if a.isMobile() {
		a.panels.toggleMobilePanel(panelFiles)
		return
	}
	a.panels.drawerOpen = !a.panels.drawerOpen
	if a.panels.drawerOpen {
		a.panels.drawer.loaded = false // always show a fresh listing on open
		a.panels.drawer.maybeRefresh()
	} else {
		a.panels.drawerZoomed = false
		a.comp.gfxNeedsRehydrate = true
	}
	a.panels.reconcileFocus()
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func (a *App) moveFocusDir(dir ship.NavDir) {
	if _, addr, ok := a.session.FocusDir(dir); ok && addr != "" {
		a.sync.maybeAdvanceSeen(addr)
		if a.session.IsZoomed() || a.isMobile() {
			a.syncPaneSizes()
		}
	}
	a.comp.updateMouseMode()
	a.comp.updateKeyboardMode()
}

func (a *App) swapFocusedDir(dir ship.NavDir) {
	if a.session.SwapFocused(dir) {
		a.syncPaneSizes()
	}
}

func (a *App) resizeFocusedPane(axis ship.NodeType, delta int) {
	machine, _, tabID, activeID := a.session.ActiveCursor()
	if activeID == "" || delta == 0 {
		return
	}
	md, ok := a.session.Doc(machine)
	if !ok {
		return
	}
	parentID, divIdx, found := findAdjacentDivider(md.Doc.Spaces, tabID, activeID, axis)
	if !found {
		return
	}
	paneArea := a.currentBentoLayout().panes
	_, divs := a.session.SolveActiveTabSeam(toShipRect(paneArea))
	spanCells := 0
	for _, d := range divs {
		if d.ParentID == parentID && d.Index == divIdx {
			spanCells = d.SpanCells
			break
		}
	}
	if spanCells <= 0 {
		return
	}
	if a.session.ResizeDivider(machine, tabID, parentID, divIdx, delta, spanCells) {
		a.syncPaneSizes()
	}
}

func findAdjacentDivider(spaces []ship.Space, tabID, activeID string, axis ship.NodeType) (parentID string, divIdx int, ok bool) {
	for i := range spaces {
		for j := range spaces[i].Tabs {
			tb := &spaces[i].Tabs[j]
			if tb.ID != tabID || tb.Root == nil {
				continue
			}
			var best *ship.Node
			bestChild := -1
			walkFindAxisAncestor(tb.Root, activeID, axis, &best, &bestChild)
			if best == nil || len(best.Children) < 2 || bestChild < 0 {
				return "", 0, false
			}
			if bestChild < len(best.Children)-1 {
				return best.ID, bestChild, true
			}
			return best.ID, bestChild - 1, true
		}
	}
	return "", 0, false
}

func walkFindAxisAncestor(n *ship.Node, activeID string, axis ship.NodeType, best **ship.Node, bestChild *int) bool {
	if n == nil {
		return false
	}
	if n.ID == activeID {
		return true
	}
	for i, child := range n.Children {
		if walkFindAxisAncestor(child, activeID, axis, best, bestChild) {
			if *best == nil && n.Type == axis && len(n.Children) >= 2 {
				*best = n
				*bestChild = i
			}
			return true
		}
	}
	return false
}

func (a *App) cycleSpace(delta int) {
	items := a.panels.sidebarSpacesList()
	if len(items) == 0 {
		return
	}
	curM, curS, _, _ := a.session.ActiveCursor()
	idx := 0
	for i, it := range items {
		if it.machine == curM && it.space.ID == curS {
			idx = i
			break
		}
	}
	next := (idx + delta + len(items)) % len(items)
	a.stateStore.selectSpace(a.session, items[next].machine, items[next].space.ID)
	a.sync.reconcileAttachments()
	a.syncPaneSizes()
}

func (a *App) cycleTab(delta int) {
	machine, spaceID, tabID, _ := a.session.ActiveCursor()
	md, ok := a.session.Doc(machine)
	if !ok {
		return
	}
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		if sp.ID != spaceID || len(sp.Tabs) == 0 {
			continue
		}
		idx := 0
		for j := range sp.Tabs {
			if sp.Tabs[j].ID == tabID {
				idx = j
				break
			}
		}
		next := (idx + delta + len(sp.Tabs)) % len(sp.Tabs)
		a.session.SelectTab(machine, spaceID, sp.Tabs[next].ID)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
		return
	}
}

func (a *App) actionSelectSpace(machine, spaceID string) {
	if spaceID == "" {
		return
	}
	a.stateStore.selectSpace(a.session, machine, spaceID)
	a.sync.reconcileAttachments()
	a.syncPaneSizes()
}

func (a *App) actionSelectTabByArg(args map[string]any) {
	machine, spaceID, _, _ := a.session.ActiveCursor()
	if tabID := argString(args, "tab_id"); tabID != "" {
		a.session.SelectTab(machine, spaceID, tabID)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
		return
	}
	idxStr := argString(args, "index")
	n, err := strconv.Atoi(idxStr)
	if err != nil || n < 1 {
		return
	}
	md, ok := a.session.Doc(machine)
	if !ok {
		return
	}
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		if sp.ID == spaceID && n <= len(sp.Tabs) {
			a.session.SelectTab(machine, spaceID, sp.Tabs[n-1].ID)
			a.sync.reconcileAttachments()
			a.syncPaneSizes()
			return
		}
	}
}

func (a *App) actionJumpAttention() {
	terms := a.panels.sortedHerdTerminals()
	for i := range terms {
		if !terms[i].IsLive() {
			continue
		}
		switch terms[i].TriageState() {
		case triageBlocked, triageError, triageDone:
			a.panels.focus = panelNone
			a.focusOrMountTerminal(terms[i].Address)
			return
		}
	}
}

func (a *App) focusOrMountTerminal(addr string) {
	a.panels.drawer.clearZoom()
	if a.session.FocusTerminal(addr) {
		delete(a.sync.pendingCloses, addr)
		a.sync.maybeAdvanceSeen(addr)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
		a.loop.markFrameDirty()
		return
	}
	term, ok := a.session.Terminal(addr)
	if !ok || !term.IsLive() {
		return
	}
	delete(a.sync.pendingCloses, addr)
	machine, localID := ship.SplitAddr(addr)
	activeM, activeSpaceID, _, _ := a.session.ActiveCursor()
	md, hasDoc := a.session.Doc(machine)
	var spaceID string
	if hasDoc {
		spaceID = selectMountSpaceID(&md.Doc, activeM, activeSpaceID, machine, term.EffectiveCwd())
	}
	if spaceID == "" {
		a.session.CreateSpace(machine, "herd", term.EffectiveCwd(), term.DisplayName(), localID)
	} else {
		a.session.CreateTab(machine, spaceID, term.DisplayName(), localID)
	}
	a.sync.maybeAdvanceSeen(addr)
	a.sync.reconcileAttachments()
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func selectMountSpaceID(doc *ship.LayoutDoc, activeMachine, activeSpaceID, targetMachine, cwd string) string {
	if doc == nil || len(doc.Spaces) == 0 {
		return ""
	}
	cleanCwd := ""
	if strings.TrimSpace(cwd) != "" {
		cleanCwd = filepath.Clean(cwd)
	}
	activeExists := false
	firstFolderMatch := ""
	for i := range doc.Spaces {
		sp := &doc.Spaces[i]
		isActive := activeMachine == targetMachine && activeSpaceID != "" && sp.ID == activeSpaceID
		if isActive {
			activeExists = true
		}
		if cleanCwd != "" && strings.TrimSpace(sp.Folder) != "" && filepath.Clean(sp.Folder) == cleanCwd {
			if isActive {
				return sp.ID
			}
			if firstFolderMatch == "" {
				firstFolderMatch = sp.ID
			}
		}
	}
	if firstFolderMatch != "" {
		return firstFolderMatch
	}
	if activeExists {
		return activeSpaceID
	}
	return doc.Spaces[0].ID
}

func (a *App) focusNodeByID(machine, nodeID string) {
	a.panels.drawer.clearZoom()
	md, ok := a.session.Doc(machine)
	if !ok {
		return
	}
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		for j := range sp.Tabs {
			tb := &sp.Tabs[j]
			if tb.Root.FindByID(nodeID) != nil {
				a.session.FocusNode(machine, sp.ID, tb.ID, nodeID)
				if addr := a.activeTerminalAddr(); addr != "" {
					a.sync.maybeAdvanceSeen(addr)
				}
				a.sync.reconcileAttachments()
				a.syncPaneSizes()
				a.loop.markFrameDirty()
				return
			}
		}
	}
}
