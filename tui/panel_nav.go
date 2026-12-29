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

// panelState owns 4-panel focus/cursor navigation, fold flags, HERD grouping,
// spinner frame index, and the right-hand FILES/CHANGES drawer.
type panelState struct {
	app                *App
	focus              panelID
	cursor             [panelCount]int
	spacesScroll       listScroll
	herdScroll         listScroll
	herdCursorKey      string
	herdGroupCollapsed map[string]bool
	spacesFolded       bool
	herdFolded         bool
	drawerOpen         bool
	drawerWidth        int
	filesFolded        bool
	changesFolded      bool
	lastMobile         bool
	spinnerFrame       int
	drawer             drawerState
}

func newPanelState(app *App) panelState {
	return panelState{
		app:                app,
		herdGroupCollapsed: make(map[string]bool),
		drawerWidth:        defaultDrawerWidth,
		drawer:             newDrawerState(app),
	}
}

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

func (p *panelState) isSidebarRendered() bool {
	return !p.app.currentBentoLayout().side.Empty()
}

func (p *panelState) isDrawerRendered() bool {
	return !p.app.currentBentoLayout().drawer.Empty()
}

func (p *panelState) visiblePanels() []panelID {
	layout := p.app.currentBentoLayout()
	if layout.mobile {
		return []panelID{panelSpaces, panelHerd, panelFiles, panelChanges}
	}
	vis := make([]panelID, 0, 4)
	if !layout.side.Empty() {
		vis = append(vis, panelSpaces, panelHerd)
	}
	if !layout.drawer.Empty() {
		vis = append(vis, panelFiles, panelChanges)
	}
	return vis
}

func (p *panelState) reconcileFocus() {
	layout := p.app.currentBentoLayout()
	wasMobile := p.lastMobile
	p.lastMobile = layout.mobile
	if p.focus == panelNone {
		return
	}
	if layout.mobile {
		p.clampCursor(p.focus)
		return
	}
	switch p.focus {
	case panelSpaces, panelHerd:
		if layout.side.Empty() {
			if !wasMobile && !layout.drawer.Empty() {
				p.focus = panelFiles
			} else {
				p.focus = panelNone
			}
		}
	case panelFiles, panelChanges:
		if layout.drawer.Empty() {
			if !wasMobile && !layout.side.Empty() {
				p.focus = panelSpaces
			} else {
				p.focus = panelNone
			}
		}
	}
	if p.focus != panelNone {
		p.clampCursor(p.focus)
	}
}

func (p *panelState) focusPanel(id panelID) {
	p.focus = id
	if id == panelNone {
		return
	}
	p.clampCursor(id)
}

func (p *panelState) focusPanelSyncActive(id panelID) {
	if p.focus != id {
		p.initCursorToActive(id)
	}
	p.focusPanel(id)
}

func (p *panelState) cycleFocus(delta int) {
	vis := p.visiblePanels()
	if len(vis) == 0 {
		p.focus = panelNone
		return
	}
	idx := slices.Index(vis, p.focus)
	if idx < 0 {
		if delta < 0 {
			p.focusPanelSyncActive(vis[len(vis)-1])
		} else {
			p.focusPanelSyncActive(vis[0])
		}
		return
	}
	next := vis[(idx+delta+len(vis))%len(vis)]
	p.focusPanelSyncActive(next)
}

func (p *panelState) actionTogglePanel(target panelID) {
	if p.app.isMobile() {
		p.toggleMobilePanel(target)
		return
	}
	switch target {
	case panelSpaces, panelHerd:
		p.toggleLeftSidebarPanel(target)
	case panelFiles, panelChanges:
		p.toggleRightDrawerPanel(target)
	}
}

func (p *panelState) toggleLeftSidebarPanel(target panelID) {
	a := p.app
	if p.focus == target && p.isSidebarRendered() {
		a.cfg.SidebarVisible = false
		p.focus = panelNone
		a.syncPaneSizes()
		a.loop.markFrameDirty()
		return
	}
	if !a.cfg.SidebarVisible {
		a.cfg.SidebarVisible = true
		a.syncPaneSizes()
	}
	if folded := p.foldedPtr(target); folded != nil && *folded {
		*folded = false
	}
	if p.isSidebarRendered() {
		p.initCursorToActive(target)
		p.focusPanel(target)
	} else {
		p.focus = panelNone
	}
	a.loop.markFrameDirty()
}

func (p *panelState) toggleRightDrawerPanel(target panelID) {
	a := p.app
	if p.focus == target && p.isDrawerRendered() {
		p.drawerOpen = false
		p.focus = panelNone
		a.syncPaneSizes()
		a.loop.markFrameDirty()
		return
	}
	if !p.drawerOpen {
		p.drawerOpen = true
		p.drawer.loaded = false
		p.drawer.maybeRefresh()
		a.syncPaneSizes()
	}
	if folded := p.foldedPtr(target); folded != nil && *folded {
		*folded = false
	}
	if p.isDrawerRendered() {
		p.focusPanel(target)
	} else {
		p.focus = panelNone
	}
	a.loop.markFrameDirty()
}

func (p *panelState) actionFocusSidebar(args map[string]any) {
	if target, ok := parsePanelArg(argString(args, "panel")); ok {
		p.focusExplicitPanel(target)
		return
	}
	if p.app.isMobile() {
		if p.focus == panelSpaces {
			p.focusMobilePanel(panelHerd)
			return
		}
		p.focusMobilePanel(panelSpaces)
		return
	}
	if !p.app.cfg.SidebarVisible {
		p.app.cfg.SidebarVisible = true
		p.app.syncPaneSizes()
	}
	if !p.isSidebarRendered() {
		p.reconcileFocus()
		return
	}
	if p.focus == panelSpaces {
		p.initCursorToActive(panelHerd)
		p.focusPanel(panelHerd)
		return
	}
	p.initCursorToActive(panelSpaces)
	p.focusPanel(panelSpaces)
}

func (p *panelState) actionFocusDrawer(args map[string]any) {
	if target, ok := parsePanelArg(argString(args, "panel")); ok {
		p.focusExplicitPanel(target)
		return
	}
	if p.app.isMobile() {
		if p.focus == panelFiles {
			p.focusMobilePanel(panelChanges)
			return
		}
		p.focusMobilePanel(panelFiles)
		return
	}
	if !p.drawerOpen {
		p.drawerOpen = true
		p.drawer.loaded = false
		p.drawer.maybeRefresh()
		p.app.syncPaneSizes()
	}
	if !p.isDrawerRendered() {
		p.reconcileFocus()
		return
	}
	if p.focus == panelFiles {
		p.focusPanel(panelChanges)
		return
	}
	p.focusPanel(panelFiles)
}

func (p *panelState) focusExplicitPanel(target panelID) {
	if p.app.isMobile() {
		p.focusMobilePanel(target)
		return
	}
	switch target {
	case panelNone:
		p.focus = panelNone
	case panelSpaces, panelHerd:
		if !p.app.cfg.SidebarVisible {
			p.app.cfg.SidebarVisible = true
			p.app.syncPaneSizes()
		}
		if p.isSidebarRendered() {
			p.initCursorToActive(target)
			p.focusPanel(target)
		} else {
			p.reconcileFocus()
		}
	case panelFiles, panelChanges:
		if !p.drawerOpen {
			p.drawerOpen = true
			p.drawer.loaded = false
			p.drawer.maybeRefresh()
			p.app.syncPaneSizes()
		}
		if p.isDrawerRendered() {
			p.focusPanel(target)
		} else {
			p.reconcileFocus()
		}
	}
}

func (p *panelState) initCursorToActive(id panelID) {
	switch id {
	case panelSpaces:
		items := p.sidebarSpacesList()
		activeM, activeS, _, _ := p.app.session.ActiveCursor()
		if idx := slices.IndexFunc(items, func(it sidebarSpaceItem) bool {
			return it.machine == activeM && it.space.ID == activeS
		}); idx >= 0 {
			p.cursor[panelSpaces] = idx
			p.spacesScroll.syncNext = true
		}
	case panelHerd:
		rows := p.buildHerdRows()
		if activeAddr := p.app.activeTerminalAddr(); activeAddr != "" {
			p.herdCursorKey = activeAddr
		}
		p.syncHerdCursor(rows)
		p.herdScroll.syncNext = true
	}
}

func (p *panelState) syncHerdCursor(rows []herdRow) int {
	if len(rows) == 0 {
		p.cursor[panelHerd] = 0
		p.herdCursorKey = ""
		return 0
	}
	if idx, key, ok := p.findHerdRowByKey(rows, p.herdCursorKey); ok {
		p.cursor[panelHerd] = idx
		p.herdCursorKey = key
		return idx
	}
	cur := max(0, min(p.cursor[panelHerd], len(rows)-1))
	p.cursor[panelHerd] = cur
	p.herdCursorKey = rows[cur].key
	return cur
}

func (p *panelState) findHerdRowByKey(rows []herdRow, key string) (idx int, resolved string, ok bool) {
	if key == "" {
		return 0, "", false
	}
	if i := slices.IndexFunc(rows, func(r herdRow) bool { return r.key == key }); i >= 0 {
		return i, key, true
	}
	t, exists := p.app.session.Terminal(key)
	if !exists {
		return 0, "", false
	}
	grpKey := herdGroupKey(herdTerminalGroupKey(&t))
	if i := slices.IndexFunc(rows, func(r herdRow) bool { return r.key == grpKey }); i >= 0 {
		return i, grpKey, true
	}
	return 0, "", false
}

func (p *panelState) foldedPtr(id panelID) *bool {
	switch id {
	case panelSpaces:
		return &p.spacesFolded
	case panelHerd:
		return &p.herdFolded
	case panelFiles:
		return &p.filesFolded
	case panelChanges:
		return &p.changesFolded
	default:
		return nil
	}
}

func (p *panelState) itemCount(id panelID) int {
	switch id {
	case panelSpaces:
		return len(p.sidebarSpacesList())
	case panelHerd:
		return len(p.buildHerdRows())
	case panelFiles:
		return len(p.drawer.files)
	case panelChanges:
		return len(p.drawer.changes)
	default:
		return 0
	}
}

func (p *panelState) clampCursor(id panelID) int {
	if id == panelNone || id >= panelCount {
		return 0
	}
	n := p.itemCount(id)
	if n == 0 {
		p.cursor[id] = 0
		return 0
	}
	p.cursor[id] = max(0, min(p.cursor[id], n-1))
	return p.cursor[id]
}

func (p *panelState) setCursor(id panelID, idx int) {
	if id == panelHerd {
		rows := p.buildHerdRows()
		if len(rows) == 0 {
			p.cursor[panelHerd] = 0
			p.herdCursorKey = ""
			return
		}
		cur := max(0, min(idx, len(rows)-1))
		p.cursor[panelHerd] = cur
		p.herdCursorKey = rows[cur].key
		p.herdScroll.syncNext = true
		return
	}
	n := p.itemCount(id)
	if n == 0 {
		p.cursor[id] = 0
		return
	}
	p.cursor[id] = max(0, min(idx, n-1))
	switch id {
	case panelSpaces:
		p.spacesScroll.syncNext = true
	case panelFiles:
		p.drawer.filesScroll.syncNext = true
	case panelChanges:
		p.drawer.changesScroll.syncNext = true
	}
}

func (p *panelState) refreshDrawerForce() {
	p.drawer.loaded = false
	p.drawer.maybeRefresh()
}

func (p *panelState) handleKey(ev uv.KeyPressEvent) {
	k := ev.Key()
	if k.Code == uv.KeyTab {
		if k.Mod.Contains(uv.ModShift) {
			p.cycleFocus(-1)
		} else {
			p.cycleFocus(1)
		}
		return
	}
	if k.Code == uv.KeyEscape || k.Code == 'q' {
		p.focus = panelNone
		return
	}
	if p.handleFoldedKey(k) {
		return
	}
	if p.handleMotionKey(k) {
		return
	}
	switch p.focus {
	case panelSpaces:
		p.handleSpacesKey(k)
	case panelHerd:
		p.handleHerdKey(k)
	case panelFiles:
		p.handleFilesKey(k)
	case panelChanges:
		p.handleChangesKey(k)
	}
}

func (p *panelState) handleFoldedKey(k uv.Key) bool {
	if p.app.isMobile() {
		return false
	}
	folded := p.foldedPtr(p.focus)
	if folded == nil || !*folded {
		return false
	}
	switch k.Code {
	case 'l', uv.KeyRight, 'j', uv.KeyDown, uv.KeyEnter:
		*folded = false
	case 'n':
		if p.focus == panelSpaces {
			p.app.sync.actionNewSpace()
		}
	case 'r':
		if p.focus == panelFiles || p.focus == panelChanges {
			p.refreshDrawerForce()
		}
	}
	return true
}

func (p *panelState) handleMotionKey(k uv.Key) bool {
	id := p.focus
	if id == panelHerd {
		p.syncHerdCursor(p.buildHerdRows())
	}
	if k.Text == "G" || k.ShiftedCode == 'G' || k.Code == 'G' || (k.Code == 'g' && k.Mod.Contains(uv.ModShift)) || k.Code == uv.KeyEnd {
		p.setCursor(id, max(0, p.itemCount(id)-1))
		return true
	}
	switch k.Code {
	case 'j', uv.KeyDown:
		p.setCursor(id, p.clampCursor(id)+1)
		return true
	case 'k', uv.KeyUp:
		p.setCursor(id, p.clampCursor(id)-1)
		return true
	case 'g', uv.KeyHome:
		p.setCursor(id, 0)
		return true
	default:
		return false
	}
}

func (p *panelState) handleSpacesKey(k uv.Key) {
	switch k.Code {
	case 'h', uv.KeyLeft:
		if !p.app.isMobile() {
			p.spacesFolded = true
		}
	case 'l', uv.KeyRight:
		p.selectHighlightedSpace(false)
	case uv.KeyEnter:
		p.selectHighlightedSpace(true)
	case 'n':
		p.app.sync.actionNewSpace()
	}
}

func (p *panelState) selectHighlightedSpace(exitPanel bool) {
	items := p.sidebarSpacesList()
	if len(items) == 0 {
		return
	}
	it := items[p.clampCursor(panelSpaces)]
	p.app.session.SelectSpace(it.machine, it.space.ID)
	if exitPanel {
		p.focus = panelNone
	}
	p.app.sync.reconcileAttachments()
	p.app.syncPaneSizes()
	p.drawer.maybeRefresh()
}

func (p *panelState) handleHerdKey(k uv.Key) {
	rows := p.buildHerdRows()
	if len(rows) == 0 {
		if !p.app.isMobile() && (k.Code == 'h' || k.Code == uv.KeyLeft) {
			p.herdFolded = true
		}
		return
	}
	cur := p.syncHerdCursor(rows)
	row := &rows[cur]
	if row.isGroup {
		p.handleHerdGroupKey(k, rows, cur)
		return
	}
	if k.Text == "*" || k.ShiftedCode == '*' || k.Code == '*' {
		p.togglePinHerdRow(rows, row)
		return
	}
	switch k.Code {
	case 'h', uv.KeyLeft:
		parentKey := herdGroupKey(row.groupKey)
		if idx := slices.IndexFunc(rows, func(r herdRow) bool { return r.key == parentKey }); idx >= 0 {
			p.setCursor(panelHerd, idx)
		}
	case 'l', uv.KeyRight:
		p.app.focusOrMountTerminal(row.term.Address)
	case uv.KeyEnter:
		p.focus = panelNone
		p.app.focusOrMountTerminal(row.term.Address)
	case 'u':
		p.app.sync.maybeAdvanceSeen(row.term.Address)
	}
}

func (p *panelState) togglePinHerdRow(rows []herdRow, row *herdRow) {
	p.herdCursorKey = row.term.Address
	if !row.term.IsPinned() && p.herdGroupCollapsed[groupKeyPinned] {
		pinKey := herdGroupKey(groupKeyPinned)
		if idx := slices.IndexFunc(rows, func(r herdRow) bool { return r.key == pinKey }); idx >= 0 {
			p.cursor[panelHerd] = idx
			p.herdCursorKey = pinKey
		}
	}
	p.app.sync.togglePinTerminal(row.term.Address)
}

func (p *panelState) handleHerdGroupKey(k uv.Key, rows []herdRow, cur int) {
	row := &rows[cur]
	switch k.Code {
	case uv.KeyEnter, uv.KeySpace:
		p.herdGroupCollapsed[row.groupKey] = !p.herdGroupCollapsed[row.groupKey]
	case 'l', uv.KeyRight:
		if p.herdGroupCollapsed[row.groupKey] {
			p.herdGroupCollapsed[row.groupKey] = false
			return
		}
		if cur+1 < len(rows) && !rows[cur+1].isGroup && rows[cur+1].groupKey == row.groupKey {
			p.setCursor(panelHerd, cur+1)
		}
	case 'h', uv.KeyLeft:
		if !p.herdGroupCollapsed[row.groupKey] {
			p.herdGroupCollapsed[row.groupKey] = true
			return
		}
		if !p.app.isMobile() {
			p.herdFolded = true
		}
	}
}

func (p *panelState) handleFilesKey(k uv.Key) {
	switch k.Code {
	case 'l', uv.KeyRight:
		p.filesStepRight()
	case 'h', uv.KeyLeft:
		p.filesStepLeft()
	case uv.KeyEnter:
		p.filesToggleOrToast()
	case 'r':
		p.refreshDrawerForce()
	}
}

func (p *panelState) filesStepRight() {
	if len(p.drawer.files) == 0 {
		return
	}
	cur := p.clampCursor(panelFiles)
	ent := p.drawer.files[cur]
	switch {
	case ent.isDir && !p.drawer.expanded[ent.relPath]:
		p.drawer.expanded[ent.relPath] = true
		p.drawer.refreshFilesOnly(ent.relPath)
	case ent.isDir && cur+1 < len(p.drawer.files) && p.drawer.files[cur+1].depth > ent.depth:
		p.setCursor(panelFiles, cur+1)
	case !ent.isDir:
		p.app.showToastNow(ent.relPath, false)
	}
}

func (p *panelState) filesStepLeft() {
	if len(p.drawer.files) == 0 {
		if !p.app.isMobile() {
			p.filesFolded = true
		}
		return
	}
	cur := p.clampCursor(panelFiles)
	ent := p.drawer.files[cur]
	if ent.isDir && p.drawer.expanded[ent.relPath] {
		p.drawer.expanded[ent.relPath] = false
		p.drawer.refreshFilesOnly(ent.relPath)
		return
	}
	if ent.depth > 0 {
		for i := cur - 1; i >= 0; i-- {
			if p.drawer.files[i].isDir && p.drawer.files[i].depth == ent.depth-1 {
				p.setCursor(panelFiles, i)
				return
			}
		}
	}
	if !p.app.isMobile() {
		p.filesFolded = true
	}
}

func (p *panelState) filesToggleOrToast() {
	if len(p.drawer.files) == 0 {
		return
	}
	ent := p.drawer.files[p.clampCursor(panelFiles)]
	if ent.isDir {
		p.drawer.expanded[ent.relPath] = !p.drawer.expanded[ent.relPath]
		p.drawer.refreshFilesOnly(ent.relPath)
		return
	}
	p.app.showToastNow(ent.relPath, false)
}

func (p *panelState) handleChangesKey(k uv.Key) {
	switch k.Code {
	case 'h', uv.KeyLeft:
		if !p.app.isMobile() {
			p.changesFolded = true
		}
	case 'l', uv.KeyRight, uv.KeyEnter:
		p.revealHighlightedChangeInFiles()
	case 'r':
		p.refreshDrawerForce()
	}
}

func (p *panelState) revealHighlightedChangeInFiles() {
	if len(p.drawer.changes) == 0 {
		return
	}
	ch := p.drawer.changes[p.clampCursor(panelChanges)]
	repoPath := path.Clean(strings.TrimPrefix(ch.path, "./"))
	if repoPath == "." || repoPath == "" {
		return
	}
	rel := repoPath
	if p.drawer.gitPrefix != "" {
		if !strings.HasPrefix(repoPath, p.drawer.gitPrefix) {
			p.app.showToastNow(repoPath+" (outside current folder)", false)
			return
		}
		rel = path.Clean(strings.TrimPrefix(repoPath, p.drawer.gitPrefix))
		if rel == "." || rel == "" {
			return
		}
	}
	if p.drawer.expanded == nil {
		p.drawer.expanded = make(map[string]bool)
	}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		p.drawer.expanded[strings.Join(parts[:i], "/")] = true
	}
	missMsg := ch.path + " (not in list)"
	if strings.Contains(ch.code, "D") {
		missMsg = ch.path + " (deleted)"
	}
	p.drawer.refreshFilesReveal(rel, missMsg)
}
