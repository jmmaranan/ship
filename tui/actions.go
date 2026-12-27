package tui

import (
	"fmt"
	"strconv"

	"github.com/jmmaranan/ship"
)

const (
	actToggleSidebar   = "toggle_sidebar"
	actToggleSpaces    = "toggle_spaces"
	actNewTab          = "new_tab"
	respSidebarVisible = "sidebar_visible"
	respDrawerOpen     = "drawer_open"
)

func (a *App) dispatchAction(action string, args map[string]any) (any, error) {
	if res, ok := a.dispatchPanelAction(action, args); ok {
		return res, nil
	}
	switch action {
	case hintLabelDetach:
		a.requestQuit(nil)
		return map[string]any{"ok": true}, nil
	case "reload_config":
		return a.actionReloadConfig()
	case "jump_attention":
		a.panelFocus = panelNone
		a.actionJumpAttention()
		return map[string]any{"ok": true}, nil
	case "toast":
		msg := argString(args, "message")
		isErr := argString(args, "error") == "true"
		a.showToastNow(msg, isErr)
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
		a.actionFocusSidebar(args)
		return map[string]any{"ok": true}, true
	case "toggle_drawer":
		a.actionToggleDrawer()
		return map[string]any{respDrawerOpen: a.drawerOpen}, true
	case "focus_drawer":
		a.actionFocusDrawer(args)
		return map[string]any{"ok": true}, true
	case actToggleSpaces:
		a.actionTogglePanel(panelSpaces)
		return map[string]any{respSidebarVisible: a.cfg.SidebarVisible}, true
	case "toggle_herd":
		a.actionTogglePanel(panelHerd)
		return map[string]any{respSidebarVisible: a.cfg.SidebarVisible}, true
	case "toggle_files":
		a.actionTogglePanel(panelFiles)
		return map[string]any{respDrawerOpen: a.drawerOpen}, true
	case "toggle_changes":
		a.actionTogglePanel(panelChanges)
		return map[string]any{respDrawerOpen: a.drawerOpen}, true
	default:
		return nil, false
	}
}

func (a *App) dispatchLayoutAction(action string, args map[string]any) (any, error) {
	switch action {
	case "new_space", "prev_space", "next_space", "select_space", "delete_space":
		a.handleSpaceAction(action, args)
	case actNewTab, "next_tab", "prev_tab", "select_tab", "close_tab":
		a.handleTabAction(action, args)
	case "split_right":
		a.panelFocus = panelNone
		a.actionSplit(ship.NodeRow)
	case "split_down":
		a.panelFocus = panelNone
		a.actionSplit(ship.NodeColumn)
	case "stack_pane":
		a.panelFocus = panelNone
		a.actionStack()
	case "unstack_pane":
		a.panelFocus = panelNone
		a.session.UnstackFocused()
		a.syncPaneSizes()
	case "stack_next":
		a.panelFocus = panelNone
		a.session.CycleFocusedStack(1)
		a.syncPaneSizes()
	case "stack_prev":
		a.panelFocus = panelNone
		a.session.CycleFocusedStack(-1)
		a.syncPaneSizes()
	default:
		return a.dispatchFocusAndPaneAction(action, args)
	}
	a.markFrameDirty()
	return map[string]any{"ok": true}, nil
}

func (a *App) handleSpaceAction(action string, args map[string]any) {
	switch action {
	case "new_space":
		a.actionNewSpace()
	case "prev_space":
		a.panelFocus = panelNone
		a.cycleSpace(-1)
	case "next_space":
		a.panelFocus = panelNone
		a.cycleSpace(1)
	case "select_space":
		a.panelFocus = panelNone
		a.actionSelectSpace(argString(args, "machine"), argString(args, "space_id"))
	case "delete_space":
		a.deleteActiveSpace()
	}
}

func (a *App) handleTabAction(action string, args map[string]any) {
	switch action {
	case actNewTab:
		a.actionNewTab()
	case "next_tab":
		a.panelFocus = panelNone
		a.cycleTab(1)
	case "prev_tab":
		a.panelFocus = panelNone
		a.cycleTab(-1)
	case "select_tab":
		a.panelFocus = panelNone
		a.actionSelectTabByArg(args)
	case "close_tab":
		a.closeActiveTab()
	}
}

func (a *App) dispatchFocusAndPaneAction(action string, args map[string]any) (any, error) {
	if handled, err := a.handleFocusOrSwapAction(action, args); handled || err != nil {
		if err != nil {
			return nil, err
		}
		a.markFrameDirty()
		return map[string]any{"ok": true}, nil
	}
	switch action {
	case "toggle_zoom":
		a.session.ToggleZoom()
		a.syncPaneSizes()
	case "equalize_panes":
		a.session.EqualizeActiveTab()
		a.syncPaneSizes()
	case "resize_mode":
		a.resizeMode = !a.resizeMode
	case "scroll_mode":
		a.scrollMode = !a.scrollMode
	case "close_pane":
		a.closeFocusedPane()
	case "toggle_pin":
		if addr := a.activeTerminalAddr(); addr != "" {
			a.togglePinTerminal(addr)
		}
	case "mark_seen":
		if addr := a.activeTerminalAddr(); addr != "" {
			a.maybeAdvanceSeen(addr)
		}
	default:
		return nil, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      "tui.do",
			Message: fmt.Sprintf("unknown action %q", action),
		}
	}
	a.markFrameDirty()
	return map[string]any{"ok": true}, nil
}

func (a *App) handleFocusOrSwapAction(action string, args map[string]any) (bool, error) {
	switch action {
	case "focus_left":
		a.panelFocus = panelNone
		a.moveFocusDir(ship.NavLeft)
	case "focus_down":
		a.panelFocus = panelNone
		a.moveFocusDir(ship.NavDown)
	case "focus_up":
		a.panelFocus = panelNone
		a.moveFocusDir(ship.NavUp)
	case "focus_right":
		a.panelFocus = panelNone
		a.moveFocusDir(ship.NavRight)
	case "focus_terminal":
		addr := argString(args, "terminal")
		if addr == "" {
			return false, &ship.Error{Kind: ship.ErrInvalid, Op: "tui.do", Message: "terminal arg is required"}
		}
		a.panelFocus = panelNone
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
		a.showToastNow(fmt.Sprintf("Reload failed: %v", err), true)
		return nil, err
	}
	a.applyConfig(&cfg, &pal)
	a.showToastNow("Config reloaded", false)
	a.markFrameDirty()
	return map[string]any{"ok": true}, nil
}

func (a *App) isSidebarRendered() bool {
	return !a.currentBentoLayout().side.Empty()
}

func (a *App) isDrawerRendered() bool {
	return !a.currentBentoLayout().drawer.Empty()
}

func (a *App) actionToggleSidebar() {
	a.cfg.SidebarVisible = !a.cfg.SidebarVisible
	a.reconcilePanelFocus()
	a.syncPaneSizes()
	a.markFrameDirty()
}

func (a *App) actionToggleDrawer() {
	a.drawerOpen = !a.drawerOpen
	if a.drawerOpen {
		a.drawer.loaded = false // always show a fresh listing on open
		a.maybeRefreshDrawer()
	}
	a.reconcilePanelFocus()
	a.syncPaneSizes()
	a.markFrameDirty()
}

func (a *App) moveFocusDir(dir ship.NavDir) {
	if _, addr, ok := a.session.FocusDir(dir); ok && addr != "" {
		a.maybeAdvanceSeen(addr)
		if a.session.IsZoomed() {
			a.syncPaneSizes()
		}
	}
	a.updateOuterMouseMode()
	a.updateOuterKeyboardMode()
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
	items := a.sidebarSpacesList()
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
	a.session.SelectSpace(items[next].machine, items[next].space.ID)
	a.reconcileAttachments()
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
		a.reconcileAttachments()
		a.syncPaneSizes()
		return
	}
}

func (a *App) actionSelectSpace(machine, spaceID string) {
	if spaceID == "" {
		return
	}
	a.session.SelectSpace(machine, spaceID)
	a.reconcileAttachments()
	a.syncPaneSizes()
}

func (a *App) actionSelectTabByArg(args map[string]any) {
	machine, spaceID, _, _ := a.session.ActiveCursor()
	if tabID := argString(args, "tab_id"); tabID != "" {
		a.session.SelectTab(machine, spaceID, tabID)
		a.reconcileAttachments()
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
			a.reconcileAttachments()
			a.syncPaneSizes()
			return
		}
	}
}

func (a *App) actionJumpAttention() {
	terms := a.sortedHerdTerminals()
	for i := range terms {
		if !terms[i].IsLive() {
			continue
		}
		switch terms[i].TriageState() {
		case triageBlocked, triageError, triageDone:
			a.panelFocus = panelNone
			a.focusOrMountTerminal(terms[i].Address)
			return
		}
	}
}

func (a *App) focusOrMountTerminal(addr string) {
	if a.session.FocusTerminal(addr) {
		a.maybeAdvanceSeen(addr)
		a.reconcileAttachments()
		a.syncPaneSizes()
		a.markFrameDirty()
		return
	}
	term, ok := a.session.Terminal(addr)
	if !ok || !term.IsLive() {
		return
	}
	machine, localID := ship.SplitAddr(addr)
	md, hasDoc := a.session.Doc(machine)
	if !hasDoc || len(md.Doc.Spaces) == 0 {
		a.session.CreateSpace(machine, "herd", term.EffectiveCwd(), term.DisplayName(), localID)
	} else {
		a.session.CreateTab(machine, md.Doc.Spaces[0].ID, term.DisplayName(), localID)
	}
	a.maybeAdvanceSeen(addr)
	a.reconcileAttachments()
	a.syncPaneSizes()
	a.markFrameDirty()
}

func (a *App) focusNodeByID(machine, nodeID string) {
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
					a.maybeAdvanceSeen(addr)
				}
				a.reconcileAttachments()
				a.syncPaneSizes()
				a.markFrameDirty()
				return
			}
		}
	}
}
