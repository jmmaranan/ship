package tui

import (
	"fmt"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	layoutModeAuto    = "auto"
	layoutModeDesktop = "desktop"
	layoutModeMobile  = "mobile"

	mobileBreakpointCols    = 80
	minMobileMenuRows       = 5
	minMobileMenuSpacerRows = 14
	minInactiveContrast     = 3.0
)

func mobileBottomBarHeight(fullH int) int {
	switch {
	case fullH >= minMobileMenuSpacerRows:
		return 2
	case fullH >= minMobileMenuRows:
		return 1
	default:
		return 0
	}
}

type mobileMenuItem struct {
	id         panelID
	fullLabel  string
	shortLabel string
}

var mobileMenuItems = [...]mobileMenuItem{
	{id: panelSpaces, fullLabel: "SPACES", shortLabel: "SPC"},
	{id: panelHerd, fullLabel: "AGENTS", shortLabel: "AGT"},
	{id: panelNone, fullLabel: "SEARCH", shortLabel: "SRC"},
	{id: panelFiles, fullLabel: "FILES", shortLabel: "FIL"},
	{id: panelChanges, fullLabel: "CHANGES", shortLabel: "CHG"},
}

func isMobileViewport(w, _ int, mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case layoutModeMobile:
		return true
	case layoutModeDesktop:
		return false
	default:
		return w > 0 && w < mobileBreakpointCols
	}
}

func (a *App) isMobile() bool {
	return isMobileViewport(a.comp.width, a.comp.height, a.cfg.LayoutMode)
}

func (a *App) actionSetLayoutMode(args map[string]any) (any, error) {
	raw := strings.ToLower(strings.TrimSpace(argString(args, "mode")))
	var next string
	if raw == "" {
		switch strings.ToLower(strings.TrimSpace(a.cfg.LayoutMode)) {
		case layoutModeMobile:
			next = layoutModeDesktop
		case layoutModeDesktop:
			next = layoutModeAuto
		default:
			next = layoutModeMobile
		}
	} else {
		switch raw {
		case layoutModeAuto, layoutModeDesktop, layoutModeMobile:
			next = raw
		default:
			return nil, &ship.Error{
				Kind:    ship.ErrInvalid,
				Op:      opTuiDo,
				Message: fmt.Sprintf("invalid layout_mode %q", raw),
				Hint:    `use "auto", "desktop", or "mobile"`,
			}
		}
	}
	a.cfg.LayoutMode = next
	if a.isMobile() {
		a.input.resizeMode = false
	}
	a.panels.reconcileFocus()
	a.syncPaneSizes()
	a.loop.markFrameDirty()
	return map[string]any{"layout_mode": a.cfg.LayoutMode}, nil
}

func (p *panelState) cycleMobileFocus(delta int) {
	p.closeOpenDrawerViewer()
	p.stopInlineEditing()
	if delta >= 0 {
		switch p.focus {
		case panelSpaces:
			p.resetToTerminalPane()
			p.app.input.openBoardModal()
		case panelHerd:
			p.resetToTerminalPane()
			p.app.input.openHubModal(hubTabSearch)
		case panelFiles, panelFileViewer:
			p.focusMobilePanel(panelChanges)
		case panelChanges, panelDiffViewer:
			p.focusMobilePanel(panelSpaces)
		default:
			p.focusMobilePanel(panelSpaces)
		}
		return
	}
	switch p.focus {
	case panelSpaces:
		p.focusMobilePanel(panelChanges)
	case panelHerd:
		p.focusMobilePanel(panelSpaces)
	case panelFiles, panelFileViewer:
		p.resetToTerminalPane()
		p.app.input.openHubModal(hubTabSettings)
	case panelChanges, panelDiffViewer:
		p.focusMobilePanel(panelFiles)
	default:
		p.focusMobilePanel(panelChanges)
	}
}

func (p *panelState) resetToTerminalPane() {
	p.closeOpenDrawerViewer()
	p.stopInlineEditing()
	p.focus = panelNone
	p.app.syncPaneSizes()
}

func (p *panelState) handleMobileMenuTap(target panelID) {
	a := p.app
	if a.input.isHubCapturing() {
		return
	}
	switch target {
	case panelHerd:
		if a.input.hasBoardModal() {
			a.input.drag = dragLatch{}
			a.input.popModalNow(modalBoardID)
			p.resetToTerminalPane()
			a.loop.markFrameDirty()
			return
		}
		a.input.dismissNonHubModals()
		a.input.popModalNow(modalHubID)
		p.resetToTerminalPane()
		a.input.openBoardModal()
	case panelNone:
		if a.input.hasHubModal() {
			a.input.drag = dragLatch{}
			a.input.popModalNow(modalHubID)
			p.resetToTerminalPane()
			a.loop.markFrameDirty()
			return
		}
		a.input.dismissNonHubModals()
		p.resetToTerminalPane()
		a.input.openHubModal(hubTabSearch)
	default:
		hadModal := len(a.input.modals) > 0
		a.input.dismissNonHubModals()
		a.input.popModalNow(modalHubID)
		if hadModal {
			p.focusMobilePanel(target)
			return
		}
		p.toggleMobilePanel(target)
	}
}

func (p *panelState) toggleMobilePanel(target panelID) {
	a := p.app
	same := p.focus == target ||
		(target == panelFiles && p.focus == panelFileViewer) ||
		(target == panelChanges && p.focus == panelDiffViewer)
	if same {
		p.closeOpenDrawerViewer()
		p.stopInlineEditing()
		p.focus = panelNone
		a.syncPaneSizes()
		a.loop.markFrameDirty()
		return
	}
	p.focusMobilePanel(target)
}

func (p *panelState) focusMobilePanel(target panelID) {
	a := p.app
	if target == panelNone {
		p.focus = panelNone
		a.syncPaneSizes()
		a.loop.markFrameDirty()
		return
	}
	p.focus = target
	switch target {
	case panelSpaces, panelHerd:
		p.initCursorToActive(target)
	case panelFiles, panelChanges:
		p.drawer.loaded = false
		p.drawer.maybeRefresh()
	}
	p.clampCursor(target)
	a.loop.markFrameDirty()
}

func (a *App) activeTabLeaves() (leaves []ship.TilePlacement, activeIdx int) {
	machine, spaceID, tabID, activeNodeID := a.session.ActiveCursor()
	md, ok := a.session.Doc(machine)
	if !ok {
		return nil, 0
	}
	sp := findSpaceByID(md.Doc.Spaces, spaceID)
	if sp == nil {
		return nil, 0
	}
	var root *ship.Node
	for i := range sp.Tabs {
		if sp.Tabs[i].ID == tabID {
			root = sp.Tabs[i].Root
			break
		}
	}
	if root == nil {
		return nil, 0
	}
	collectLeafTiles(root, machine, &leaves)
	if len(leaves) == 0 {
		return nil, 0
	}
	for i := range leaves {
		if leaves[i].NodeID == activeNodeID {
			return leaves, i
		}
	}
	return leaves, 0
}

func collectLeafTiles(n *ship.Node, machine string, out *[]ship.TilePlacement) {
	if n == nil {
		return
	}
	if n.Type == ship.NodeBlock {
		if n.Content != nil && n.Content.Terminal != "" {
			*out = append(*out, ship.TilePlacement{
				NodeID:       n.ID,
				TerminalAddr: ship.QualifyAddr(n.Content.Terminal, machine),
			})
		}
		return
	}
	for _, ch := range n.Children {
		collectLeafTiles(ch, machine, out)
	}
}

func (a *App) activeMobileTiles(area uv.Rectangle) (tiles []ship.TilePlacement, totalPanes, activeIdx int) {
	leaves, idx := a.activeTabLeaves()
	if len(leaves) == 0 {
		return nil, 0, 0
	}
	active := leaves[idx]
	active.Rect = toShipRect(area)
	return []ship.TilePlacement{active}, len(leaves), idx
}

func (c *outerCompositor) cycleMobilePane(delta int) {
	a := c.app
	leaves, idx := a.activeTabLeaves()
	if len(leaves) <= 1 {
		return
	}
	machine, _, _, _ := a.session.ActiveCursor()
	next := leaves[(idx+delta+len(leaves))%len(leaves)]
	a.panels.focus = panelNone
	a.focusNodeByID(machine, next.NodeID)
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func (c *outerCompositor) drawMobileView(scr uv.Screen, layout *bentoLayout, hits *HitMap) (visPanes []visiblePanePlacement, cur *uv.Cursor) {
	a := c.app
	p := &a.panels
	if p.focus != panelFileViewer && p.drawer.viewer.imgHostID != 0 {
		p.drawer.viewer.clearKittyImage()
	}
	switch p.focus {
	case panelSpaces:
		updateRuntimeVisibility(a.runtimes, nil)
		items := p.sidebarSpacesList()
		p.drawSpacesBox(scr, layout.mobilePanel, items, hits)
		return nil, nil
	case panelHerd:
		updateRuntimeVisibility(a.runtimes, nil)
		p.drawHerdBox(scr, layout.mobilePanel, hits)
		return nil, nil
	case panelFiles:
		updateRuntimeVisibility(a.runtimes, nil)
		p.drawer.maybeRefresh()
		p.drawer.drawFilesBox(scr, layout.mobilePanel, hits)
		return nil, nil
	case panelChanges:
		updateRuntimeVisibility(a.runtimes, nil)
		p.drawer.maybeRefresh()
		p.drawer.drawChangesBox(scr, layout.mobilePanel, hits)
		return nil, nil
	case panelFileViewer:
		updateRuntimeVisibility(a.runtimes, nil)
		p.drawer.viewer.drawBox(scr, layout.mobilePanel, hits)
		return nil, nil
	case panelDiffViewer:
		updateRuntimeVisibility(a.runtimes, nil)
		p.drawer.diff.drawBox(scr, layout.mobilePanel, hits)
		return nil, nil
	default:
		c.drawTabBar(scr, layout.tabBar, hits)
		return c.drawPaneLayer(scr, layout.panes, hits)
	}
}

func (p *panelState) countBlockedAgents() int {
	terms := p.app.session.Terminals()
	agents := terms[:0]
	for i := range terms {
		if isAgentTerminal(&terms[i]) {
			agents = append(agents, terms[i])
		}
	}
	return countBlockedTerminals(agents)
}

type mobileBtnRender struct {
	id      panelID
	label   string
	width   int
	active  bool
	alerted bool
}

func mobileButtonLabel(item mobileMenuItem, availW, blocked int, boardOpen, pad, allowAlert bool) string {
	lbl := item.fullLabel
	if !pad && availW < 34 {
		lbl = item.shortLabel
	}
	if allowAlert && blocked > 0 && item.id == panelHerd && !boardOpen {
		lbl += " !" + strconv.Itoa(blocked)
	}
	if pad {
		return " " + lbl + " "
	}
	return lbl
}

func isMobileMenuActive(id, focus panelID, hubOpen, boardOpen bool) bool {
	if boardOpen {
		return id == panelHerd
	}
	if hubOpen {
		return id == panelNone
	}
	switch id {
	case panelHerd, panelNone:
		return false
	case panelFiles:
		return focus == panelFiles || focus == panelFileViewer
	case panelChanges:
		return focus == panelChanges || focus == panelDiffViewer
	default:
		return focus == id
	}
}

func buildMobileButtons(availW int, focus panelID, blocked int) (btns []mobileBtnRender, gap int) {
	return buildMobileButtonsWithState(availW, focus, blocked, false, false)
}

func buildMobileButtonsWithHub(availW int, focus panelID, blocked int, hubOpen bool) (btns []mobileBtnRender, gap int) {
	return buildMobileButtonsWithState(availW, focus, blocked, hubOpen, false)
}

func buildMobileButtonsWithState(availW int, focus panelID, blocked int, hubOpen, boardOpen bool) (btns []mobileBtnRender, gap int) {
	btns = make([]mobileBtnRender, len(mobileMenuItems))
	gap = 1
	pad := availW >= 44
	allowAlert := availW >= 48 && blocked > 0 && !boardOpen
	total := fillMobileButtons(btns, availW, blocked, boardOpen, pad, allowAlert)
	if allowAlert && total > availW {
		total = fillMobileButtons(btns, availW, blocked, boardOpen, pad, false)
	}
	if !pad && total > availW {
		gap = 0
	}
	for i := range btns {
		btns[i].active = isMobileMenuActive(mobileMenuItems[i].id, focus, hubOpen, boardOpen)
		btns[i].alerted = blocked > 0 && mobileMenuItems[i].id == panelHerd && !btns[i].active
	}
	return btns, gap
}

func mobileButtonsTotalWidth(btns []mobileBtnRender, gap int) int {
	total := 0
	for i := range btns {
		total += btns[i].width
		if i > 0 {
			total += gap
		}
	}
	return total
}

func fillMobileButtons(btns []mobileBtnRender, availW, blocked int, boardOpen, pad, allowAlert bool) int {
	total := 0
	for i, item := range mobileMenuItems {
		lbl := mobileButtonLabel(item, availW, blocked, boardOpen, pad, allowAlert)
		w := ansi.StringWidth(lbl)
		btns[i] = mobileBtnRender{id: item.id, label: lbl, width: w}
		total += w
		if i > 0 {
			total++
		}
	}
	return total
}

func (c *outerCompositor) drawMobileMenuBar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 5 {
		return
	}
	a := c.app
	fillRect(scr, area, uv.Style{Bg: a.theme.BarBg})
	// Absorb clicks on side margins and gaps so they never fall through to a modal backdrop.
	hits.OnClick(area, func(_, _ int) {})

	blocked := a.panels.countBlockedAgents()
	btns, gap := buildMobileButtonsWithState(area.Dx(), a.panels.focus, blocked, a.input.hasHubModal(), a.input.hasBoardModal())
	x := area.Min.X
	if totalW := mobileButtonsTotalWidth(btns, gap); totalW < area.Dx() {
		x += (area.Dx() - totalW) / 2
	}
	y := area.Min.Y

	activeBg := a.pal.Focus
	activeFg := modePillFg(activeBg)
	inactiveBg := a.theme.ChipBg
	inactiveFg := ensureContrast(a.pal.Subtext, inactiveBg, a.pal.Text, contrastInk(inactiveBg), minInactiveContrast)

	for i := range btns {
		b := &btns[i]
		rem := area.Max.X - x
		if rem <= 0 {
			break
		}
		w := min(b.width, rem)
		fg, bg, bold := inactiveFg, inactiveBg, false
		switch {
		case b.active:
			fg, bg, bold = activeFg, activeBg, true
		case b.alerted:
			fg, bg, bold = a.theme.RedOnSubtle, a.theme.RedSubtle, true
		}
		st := uv.Style{Fg: fg, Bg: bg}
		if bold {
			st.Attrs |= uv.AttrBold
		}
		btnRect := uv.Rect(x, y, w, 1)
		fillRect(scr, btnRect, st)
		drawTextAt(scr, x, y, w, truncateText(b.label, w), st)

		target := b.id
		hits.OnClick(uv.Rect(x, y, w, area.Dy()), func(_, _ int) {
			a.panels.handleMobileMenuTap(target)
		})
		x += w + gap
	}
}
