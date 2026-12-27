package tui

import (
	"path"
	"slices"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
)

type panelID uint8

const (
	panelNone panelID = iota
	panelSpaces
	panelHerd
	panelFiles
	panelChanges
	panelCount
)

func panelName(p panelID) string {
	switch p {
	case panelSpaces:
		return "SPACES"
	case panelHerd:
		return "HERD"
	case panelFiles:
		return "FILES"
	case panelChanges:
		return "CHANGES"
	default:
		return ""
	}
}

func parsePanelArg(raw string) (panelID, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none":
		return panelNone, true
	case "spaces":
		return panelSpaces, true
	case "herd":
		return panelHerd, true
	case "files":
		return panelFiles, true
	case "changes":
		return panelChanges, true
	default:
		return panelNone, false
	}
}

func (a *App) visiblePanels() []panelID {
	layout := a.currentBentoLayout()
	vis := make([]panelID, 0, 4)
	if !layout.side.Empty() {
		vis = append(vis, panelSpaces, panelHerd)
	}
	if !layout.drawer.Empty() {
		vis = append(vis, panelFiles, panelChanges)
	}
	return vis
}

func (a *App) reconcilePanelFocus() {
	if a.panelFocus == panelNone {
		return
	}
	layout := a.currentBentoLayout()
	switch a.panelFocus {
	case panelSpaces, panelHerd:
		if layout.side.Empty() {
			if !layout.drawer.Empty() {
				a.panelFocus = panelFiles
			} else {
				a.panelFocus = panelNone
			}
		}
	case panelFiles, panelChanges:
		if layout.drawer.Empty() {
			if !layout.side.Empty() {
				a.panelFocus = panelSpaces
			} else {
				a.panelFocus = panelNone
			}
		}
	}
	if a.panelFocus != panelNone {
		a.clampPanelCursor(a.panelFocus)
	}
}

func (a *App) focusPanel(p panelID) {
	a.panelFocus = p
	if p == panelNone {
		return
	}
	a.clampPanelCursor(p)
}

func (a *App) focusPanelSyncActive(p panelID) {
	if a.panelFocus != p {
		a.initPanelCursorToActive(p)
	}
	a.focusPanel(p)
}

func (a *App) cyclePanelFocus(delta int) {
	vis := a.visiblePanels()
	if len(vis) == 0 {
		a.panelFocus = panelNone
		return
	}
	idx := slices.Index(vis, a.panelFocus)
	if idx < 0 {
		if delta < 0 {
			a.focusPanelSyncActive(vis[len(vis)-1])
		} else {
			a.focusPanelSyncActive(vis[0])
		}
		return
	}
	next := vis[(idx+delta+len(vis))%len(vis)]
	a.focusPanelSyncActive(next)
}

func (a *App) actionTogglePanel(target panelID) {
	switch target {
	case panelSpaces, panelHerd:
		a.toggleLeftSidebarPanel(target)
	case panelFiles, panelChanges:
		a.toggleRightDrawerPanel(target)
	}
}

func (a *App) toggleLeftSidebarPanel(target panelID) {
	if a.panelFocus == target && a.isSidebarRendered() {
		a.cfg.SidebarVisible = false
		a.panelFocus = panelNone
		a.syncPaneSizes()
		a.markFrameDirty()
		return
	}
	if !a.cfg.SidebarVisible {
		a.cfg.SidebarVisible = true
		a.syncPaneSizes()
	}
	if folded := a.panelFoldedPtr(target); folded != nil && *folded {
		*folded = false
	}
	if a.isSidebarRendered() {
		a.initPanelCursorToActive(target)
		a.focusPanel(target)
	} else {
		a.panelFocus = panelNone
	}
	a.markFrameDirty()
}

func (a *App) toggleRightDrawerPanel(target panelID) {
	if a.panelFocus == target && a.isDrawerRendered() {
		a.drawerOpen = false
		a.panelFocus = panelNone
		a.syncPaneSizes()
		a.markFrameDirty()
		return
	}
	if !a.drawerOpen {
		a.drawerOpen = true
		a.drawer.loaded = false
		a.maybeRefreshDrawer()
		a.syncPaneSizes()
	}
	if folded := a.panelFoldedPtr(target); folded != nil && *folded {
		*folded = false
	}
	if a.isDrawerRendered() {
		a.focusPanel(target)
	} else {
		a.panelFocus = panelNone
	}
	a.markFrameDirty()
}

func (a *App) actionFocusSidebar(args map[string]any) {
	if p, ok := parsePanelArg(argString(args, "panel")); ok {
		a.focusExplicitPanel(p)
		return
	}
	if !a.cfg.SidebarVisible {
		a.cfg.SidebarVisible = true
		a.syncPaneSizes()
	}
	if !a.isSidebarRendered() {
		a.reconcilePanelFocus()
		return
	}
	if a.panelFocus == panelSpaces {
		a.initPanelCursorToActive(panelHerd)
		a.focusPanel(panelHerd)
		return
	}
	a.initPanelCursorToActive(panelSpaces)
	a.focusPanel(panelSpaces)
}

func (a *App) actionFocusDrawer(args map[string]any) {
	if p, ok := parsePanelArg(argString(args, "panel")); ok {
		a.focusExplicitPanel(p)
		return
	}
	if !a.drawerOpen {
		a.drawerOpen = true
		a.drawer.loaded = false
		a.maybeRefreshDrawer()
		a.syncPaneSizes()
	}
	if !a.isDrawerRendered() {
		a.reconcilePanelFocus()
		return
	}
	if a.panelFocus == panelFiles {
		a.focusPanel(panelChanges)
		return
	}
	a.focusPanel(panelFiles)
}

func (a *App) focusExplicitPanel(p panelID) {
	switch p {
	case panelNone:
		a.panelFocus = panelNone
	case panelSpaces, panelHerd:
		if !a.cfg.SidebarVisible {
			a.cfg.SidebarVisible = true
			a.syncPaneSizes()
		}
		if a.isSidebarRendered() {
			a.initPanelCursorToActive(p)
			a.focusPanel(p)
		} else {
			a.reconcilePanelFocus()
		}
	case panelFiles, panelChanges:
		if !a.drawerOpen {
			a.drawerOpen = true
			a.drawer.loaded = false
			a.maybeRefreshDrawer()
			a.syncPaneSizes()
		}
		if a.isDrawerRendered() {
			a.focusPanel(p)
		} else {
			a.reconcilePanelFocus()
		}
	}
}

func (a *App) initPanelCursorToActive(p panelID) {
	switch p {
	case panelSpaces:
		items := a.sidebarSpacesList()
		activeM, activeS, _, _ := a.session.ActiveCursor()
		if idx := slices.IndexFunc(items, func(it sidebarSpaceItem) bool {
			return it.machine == activeM && it.space.ID == activeS
		}); idx >= 0 {
			a.panelCursor[panelSpaces] = idx
			a.syncSpacesScroll = true
		}
	case panelHerd:
		rows := a.buildHerdRows()
		if activeAddr := a.activeTerminalAddr(); activeAddr != "" {
			a.herdCursorKey = activeAddr
		}
		a.syncHerdCursor(rows)
		a.syncHerdScroll = true
	}
}

func (a *App) syncHerdCursor(rows []herdRow) int {
	if len(rows) == 0 {
		a.panelCursor[panelHerd] = 0
		a.herdCursorKey = ""
		return 0
	}
	if idx, key, ok := a.findHerdRowByKey(rows, a.herdCursorKey); ok {
		a.panelCursor[panelHerd] = idx
		a.herdCursorKey = key
		return idx
	}
	cur := max(0, min(a.panelCursor[panelHerd], len(rows)-1))
	a.panelCursor[panelHerd] = cur
	a.herdCursorKey = rows[cur].key
	return cur
}

func (a *App) findHerdRowByKey(rows []herdRow, key string) (idx int, resolved string, ok bool) {
	if key == "" {
		return 0, "", false
	}
	if i := slices.IndexFunc(rows, func(r herdRow) bool { return r.key == key }); i >= 0 {
		return i, key, true
	}
	t, exists := a.session.Terminal(key)
	if !exists {
		return 0, "", false
	}
	grpKey := herdGroupKey(herdTerminalGroupKey(&t))
	if i := slices.IndexFunc(rows, func(r herdRow) bool { return r.key == grpKey }); i >= 0 {
		return i, grpKey, true
	}
	return 0, "", false
}

func (a *App) panelFoldedPtr(p panelID) *bool {
	switch p {
	case panelSpaces:
		return &a.spacesFolded
	case panelHerd:
		return &a.herdFolded
	case panelFiles:
		return &a.filesFolded
	case panelChanges:
		return &a.changesFolded
	default:
		return nil
	}
}

func (a *App) panelItemCount(p panelID) int {
	switch p {
	case panelSpaces:
		return len(a.sidebarSpacesList())
	case panelHerd:
		return len(a.buildHerdRows())
	case panelFiles:
		return len(a.drawer.files)
	case panelChanges:
		return len(a.drawer.changes)
	default:
		return 0
	}
}

func (a *App) clampPanelCursor(p panelID) int {
	if p == panelNone || p >= panelCount {
		return 0
	}
	n := a.panelItemCount(p)
	if n == 0 {
		a.panelCursor[p] = 0
		return 0
	}
	a.panelCursor[p] = max(0, min(a.panelCursor[p], n-1))
	return a.panelCursor[p]
}

func (a *App) setPanelCursor(p panelID, idx int) {
	if p == panelHerd {
		rows := a.buildHerdRows()
		if len(rows) == 0 {
			a.panelCursor[panelHerd] = 0
			a.herdCursorKey = ""
			return
		}
		cur := max(0, min(idx, len(rows)-1))
		a.panelCursor[panelHerd] = cur
		a.herdCursorKey = rows[cur].key
		a.syncHerdScroll = true
		return
	}
	n := a.panelItemCount(p)
	if n == 0 {
		a.panelCursor[p] = 0
		return
	}
	a.panelCursor[p] = max(0, min(idx, n-1))
	if p == panelSpaces {
		a.syncSpacesScroll = true
	}
	a.markDrawerScrollSync(p)
}

func (a *App) markDrawerScrollSync(p panelID) {
	switch p {
	case panelFiles:
		a.drawer.syncFilesScroll = true
	case panelChanges:
		a.drawer.syncChangesScroll = true
	}
}

func (a *App) refreshDrawerForce() {
	a.drawer.loaded = false
	a.maybeRefreshDrawer()
}

func (a *App) handlePanelKey(ev uv.KeyPressEvent) {
	k := ev.Key()
	if k.Code == uv.KeyTab {
		if k.Mod.Contains(uv.ModShift) {
			a.cyclePanelFocus(-1)
		} else {
			a.cyclePanelFocus(1)
		}
		return
	}
	if k.Code == uv.KeyEscape || k.Code == 'q' {
		a.panelFocus = panelNone
		return
	}
	if a.handlePanelFoldedKey(k) {
		return
	}
	if a.handlePanelMotionKey(k) {
		return
	}
	switch a.panelFocus {
	case panelSpaces:
		a.handleSpacesPanelKey(k)
	case panelHerd:
		a.handleHerdPanelKey(k)
	case panelFiles:
		a.handleFilesPanelKey(k)
	case panelChanges:
		a.handleChangesPanelKey(k)
	}
}

func (a *App) handlePanelFoldedKey(k uv.Key) bool {
	folded := a.panelFoldedPtr(a.panelFocus)
	if folded == nil || !*folded {
		return false
	}
	switch k.Code {
	case 'l', uv.KeyRight, 'j', uv.KeyDown, uv.KeyEnter:
		*folded = false
	case 'n':
		if a.panelFocus == panelSpaces {
			a.actionNewSpace()
		}
	case 'r':
		if a.panelFocus == panelFiles || a.panelFocus == panelChanges {
			a.refreshDrawerForce()
		}
	}
	return true
}

func (a *App) handlePanelMotionKey(k uv.Key) bool {
	p := a.panelFocus
	if p == panelHerd {
		a.syncHerdCursor(a.buildHerdRows())
	}
	if k.Text == "G" || k.ShiftedCode == 'G' || k.Code == 'G' || (k.Code == 'g' && k.Mod.Contains(uv.ModShift)) || k.Code == uv.KeyEnd {
		a.setPanelCursor(p, max(0, a.panelItemCount(p)-1))
		return true
	}
	switch k.Code {
	case 'j', uv.KeyDown:
		a.setPanelCursor(p, a.clampPanelCursor(p)+1)
		return true
	case 'k', uv.KeyUp:
		a.setPanelCursor(p, a.clampPanelCursor(p)-1)
		return true
	case 'g', uv.KeyHome:
		a.setPanelCursor(p, 0)
		return true
	default:
		return false
	}
}

func (a *App) handleSpacesPanelKey(k uv.Key) {
	switch k.Code {
	case 'h', uv.KeyLeft:
		a.spacesFolded = true
	case 'l', uv.KeyRight:
		a.selectHighlightedSpace(false)
	case uv.KeyEnter:
		a.selectHighlightedSpace(true)
	case 'n':
		a.actionNewSpace()
	}
}

func (a *App) selectHighlightedSpace(exitPanel bool) {
	items := a.sidebarSpacesList()
	if len(items) == 0 {
		return
	}
	it := items[a.clampPanelCursor(panelSpaces)]
	a.session.SelectSpace(it.machine, it.space.ID)
	if exitPanel {
		a.panelFocus = panelNone
	}
	a.reconcileAttachments()
	a.syncPaneSizes()
	a.maybeRefreshDrawer()
}

func (a *App) handleHerdPanelKey(k uv.Key) {
	rows := a.buildHerdRows()
	if len(rows) == 0 {
		if k.Code == 'h' || k.Code == uv.KeyLeft {
			a.herdFolded = true
		}
		return
	}
	cur := a.syncHerdCursor(rows)
	row := &rows[cur]
	if row.isGroup {
		a.handleHerdGroupKey(k, rows, cur)
		return
	}
	if k.Text == "*" || k.ShiftedCode == '*' || k.Code == '*' {
		a.togglePinHerdRow(rows, row)
		return
	}
	switch k.Code {
	case 'h', uv.KeyLeft:
		parentKey := herdGroupKey(row.groupKey)
		if idx := slices.IndexFunc(rows, func(r herdRow) bool { return r.key == parentKey }); idx >= 0 {
			a.setPanelCursor(panelHerd, idx)
		}
	case 'l', uv.KeyRight:
		a.focusOrMountTerminal(row.term.Address)
	case uv.KeyEnter:
		a.panelFocus = panelNone
		a.focusOrMountTerminal(row.term.Address)
	case 'u':
		a.maybeAdvanceSeen(row.term.Address)
	}
}

func (a *App) togglePinHerdRow(rows []herdRow, row *herdRow) {
	a.herdCursorKey = row.term.Address
	if !row.term.IsPinned() && a.herdGroupCollapsed[groupKeyPinned] {
		pinKey := herdGroupKey(groupKeyPinned)
		if idx := slices.IndexFunc(rows, func(r herdRow) bool { return r.key == pinKey }); idx >= 0 {
			a.panelCursor[panelHerd] = idx
			a.herdCursorKey = pinKey
		}
	}
	a.togglePinTerminal(row.term.Address)
}

func (a *App) handleHerdGroupKey(k uv.Key, rows []herdRow, cur int) {
	row := &rows[cur]
	switch k.Code {
	case uv.KeyEnter, uv.KeySpace:
		a.herdGroupCollapsed[row.groupKey] = !a.herdGroupCollapsed[row.groupKey]
	case 'l', uv.KeyRight:
		if a.herdGroupCollapsed[row.groupKey] {
			a.herdGroupCollapsed[row.groupKey] = false
			return
		}
		if cur+1 < len(rows) && !rows[cur+1].isGroup && rows[cur+1].groupKey == row.groupKey {
			a.setPanelCursor(panelHerd, cur+1)
		}
	case 'h', uv.KeyLeft:
		if !a.herdGroupCollapsed[row.groupKey] {
			a.herdGroupCollapsed[row.groupKey] = true
			return
		}
		a.herdFolded = true
	}
}

func (a *App) handleFilesPanelKey(k uv.Key) {
	switch k.Code {
	case 'l', uv.KeyRight:
		a.filesStepRight()
	case 'h', uv.KeyLeft:
		a.filesStepLeft()
	case uv.KeyEnter:
		a.filesToggleOrToast()
	case 'r':
		a.refreshDrawerForce()
	}
}

func (a *App) filesStepRight() {
	if len(a.drawer.files) == 0 {
		return
	}
	cur := a.clampPanelCursor(panelFiles)
	ent := a.drawer.files[cur]
	switch {
	case ent.isDir && !a.drawer.expanded[ent.relPath]:
		a.drawer.expanded[ent.relPath] = true
		a.refreshDrawerFilesOnly(ent.relPath)
	case ent.isDir && cur+1 < len(a.drawer.files) && a.drawer.files[cur+1].depth > ent.depth:
		a.setPanelCursor(panelFiles, cur+1)
	case !ent.isDir:
		a.showToastNow(ent.relPath, false)
	}
}

func (a *App) filesStepLeft() {
	if len(a.drawer.files) == 0 {
		a.filesFolded = true
		return
	}
	cur := a.clampPanelCursor(panelFiles)
	ent := a.drawer.files[cur]
	if ent.isDir && a.drawer.expanded[ent.relPath] {
		a.drawer.expanded[ent.relPath] = false
		a.refreshDrawerFilesOnly(ent.relPath)
		return
	}
	if ent.depth > 0 {
		for i := cur - 1; i >= 0; i-- {
			if a.drawer.files[i].isDir && a.drawer.files[i].depth == ent.depth-1 {
				a.setPanelCursor(panelFiles, i)
				return
			}
		}
	}
	a.filesFolded = true
}

func (a *App) filesToggleOrToast() {
	if len(a.drawer.files) == 0 {
		return
	}
	ent := a.drawer.files[a.clampPanelCursor(panelFiles)]
	if ent.isDir {
		a.drawer.expanded[ent.relPath] = !a.drawer.expanded[ent.relPath]
		a.refreshDrawerFilesOnly(ent.relPath)
		return
	}
	a.showToastNow(ent.relPath, false)
}

func (a *App) handleChangesPanelKey(k uv.Key) {
	switch k.Code {
	case 'h', uv.KeyLeft:
		a.changesFolded = true
	case 'l', uv.KeyRight, uv.KeyEnter:
		a.revealHighlightedChangeInFiles()
	case 'r':
		a.refreshDrawerForce()
	}
}

func (a *App) revealHighlightedChangeInFiles() {
	if len(a.drawer.changes) == 0 {
		return
	}
	ch := a.drawer.changes[a.clampPanelCursor(panelChanges)]
	repoPath := path.Clean(strings.TrimPrefix(ch.path, "./"))
	if repoPath == "." || repoPath == "" {
		return
	}
	rel := repoPath
	if a.drawer.gitPrefix != "" {
		if !strings.HasPrefix(repoPath, a.drawer.gitPrefix) {
			a.showToastNow(repoPath+" (outside current folder)", false)
			return
		}
		rel = path.Clean(strings.TrimPrefix(repoPath, a.drawer.gitPrefix))
		if rel == "." || rel == "" {
			return
		}
	}
	if a.drawer.expanded == nil {
		a.drawer.expanded = make(map[string]bool)
	}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		a.drawer.expanded[strings.Join(parts[:i], "/")] = true
	}
	missMsg := ch.path + " (not in list)"
	if strings.Contains(ch.code, "D") {
		missMsg = ch.path + " (deleted)"
	}
	a.refreshDrawerFilesReveal(rel, missMsg)
}
