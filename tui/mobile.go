package tui

import (
	"fmt"
	"image/color"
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
	mobileMenuPadX          = 1
	minInactiveContrast     = 3.0
)

func mobileBottomBarHeight(fullH int) int {
	switch {
	case fullH >= minMobileMenuSpacerRows:
		return 3
	case fullH >= minMobileMenuRows:
		return 1
	default:
		return 0
	}
}

type mobileMenuAction uint8

const (
	mobileActWorking mobileMenuAction = iota
	mobileActBlocked
	mobileActDone
	mobileActSearch
	mobileActFiles
	mobileActChanges
)

type mobileTriageCounts struct {
	working int
	blocked int
	done    int
}

type mobileBarState struct {
	focus       panelID
	counts      mobileTriageCounts
	spinner     string
	hubOpen     bool
	boardOpen   bool
	boardBucket boardBucket
}

type mobileBtnRender struct {
	act     mobileMenuAction
	label   string
	width   int
	active  bool
	count   int
	compact bool
}

var mobilePanelLabels = [...]struct {
	act   mobileMenuAction
	full  string
	short string
}{
	{mobileActSearch, "SEARCH", "SRC"},
	{mobileActFiles, "FILES", "FIL"},
	{mobileActChanges, "CHANGES", "CHG"},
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

func (p *panelState) handleMobileBarTap(act mobileMenuAction) {
	switch act {
	case mobileActWorking:
		p.handleMobileTriageTap(boardWorking)
	case mobileActBlocked:
		p.handleMobileTriageTap(boardBlocked)
	case mobileActDone:
		p.handleMobileTriageTap(boardDone)
	case mobileActSearch:
		p.handleMobileMenuTap(panelNone)
	case mobileActFiles:
		p.handleMobileMenuTap(panelFiles)
	case mobileActChanges:
		p.handleMobileMenuTap(panelChanges)
	}
}

func (p *panelState) handleMobileTriageTap(target boardBucket) {
	a := p.app
	if a.input.isHubCapturing() {
		return
	}
	a.input.drag = dragLatch{}
	if cur, expanded, top := a.input.topBoardBucket(); top && cur == target && expanded {
		a.input.popModalNow(modalBoardID)
		p.resetToTerminalPane()
		a.loop.markFrameDirty()
		return
	}
	if !a.input.popModalsAboveBoard() {
		a.input.dismissNonHubModals()
		a.input.popModalNow(modalHubID)
	}
	p.resetToTerminalPane()
	a.input.openBoardBucket(target)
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

// mobileAgentTriageCounts counts live coding-agent terminals using the exact
// same classification rules as boardModal (1:1 parity with WORKING/BLOCKED/DONE).
func mobileAgentTriageCounts(sess *ship.Session) mobileTriageCounts {
	if sess == nil {
		return mobileTriageCounts{}
	}
	var counts mobileTriageCounts
	terms := sess.Terminals()
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() || !isAgentTerminal(t) {
			continue
		}
		switch classifyBoardBucket(t.TriageState()) {
		case boardWorking:
			counts.working++
		case boardBlocked:
			counts.blocked++
		case boardDone:
			counts.done++
		}
	}
	return counts
}

func isMobileBarActionActive(act mobileMenuAction, st *mobileBarState) bool {
	if st.boardOpen {
		switch act {
		case mobileActWorking:
			return st.boardBucket == boardWorking
		case mobileActBlocked:
			return st.boardBucket == boardBlocked
		case mobileActDone:
			return st.boardBucket == boardDone
		default:
			return false
		}
	}
	if st.hubOpen {
		return act == mobileActSearch
	}
	switch act {
	case mobileActFiles:
		return st.focus == panelFiles || st.focus == panelFileViewer
	case mobileActChanges:
		return st.focus == panelChanges || st.focus == panelDiffViewer
	default:
		return false
	}
}

func buildMobileMenuButtons(availW int, st *mobileBarState) (btns []mobileBtnRender, gap int) {
	btns = make([]mobileBtnRender, 6)
	spinner := st.spinner
	if spinner == "" {
		spinner = spinnerFrames[0]
	}
	// 4-tier responsive compaction cascade (richest tier that fits availW wins).
	for tier := range 4 {
		fillMobileTier(btns, st.counts, spinner, tier)
		if mobileButtonsTotalWidth(btns, 1) <= availW {
			gap = 1
			break
		}
		if tier == 3 {
			gap = 0
		}
	}
	for i := range btns {
		btns[i].active = isMobileBarActionActive(btns[i].act, st)
	}
	return btns, gap
}

func fillMobileTier(btns []mobileBtnRender, counts mobileTriageCounts, spinner string, tier int) {
	triage := [3]struct {
		act   mobileMenuAction
		glyph string
		count int
	}{
		{mobileActWorking, spinner, counts.working},
		{mobileActBlocked, "!", counts.blocked},
		{mobileActDone, "●", counts.done},
	}
	compact := tier >= 2
	padded := tier == 0 || tier == 2
	for i, tr := range triage {
		lbl := strconv.Itoa(tr.count)
		if !compact {
			lbl = tr.glyph + " " + lbl
		}
		if padded {
			lbl = " " + lbl + " "
		}
		btns[i] = mobileBtnRender{
			act:     tr.act,
			label:   lbl,
			width:   ansi.StringWidth(lbl),
			count:   tr.count,
			compact: compact,
		}
	}
	for i, pn := range mobilePanelLabels {
		lbl := pn.full
		if compact {
			lbl = pn.short
		} else if padded {
			lbl = " " + lbl + " "
		}
		btns[3+i] = mobileBtnRender{
			act:   pn.act,
			label: lbl,
			width: ansi.StringWidth(lbl),
		}
	}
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

func mobileBtnStyle(b *mobileBtnRender, pal *ship.Palette, th *themeTokens) uv.Style {
	if b.active {
		bg := pal.Focus
		return uv.Style{Fg: modePillFg(bg), Bg: bg, Attrs: uv.AttrBold}
	}
	if b.act == mobileActWorking || b.act == mobileActBlocked || b.act == mobileActDone {
		return mobileTriageBtnStyle(b, pal, th)
	}
	bg := th.ChipBg
	fg := ensureContrast(pal.Subtext, bg, pal.Text, contrastInk(bg), minInactiveContrast)
	return uv.Style{Fg: fg, Bg: bg}
}

func mobileTriageBtnStyle(b *mobileBtnRender, pal *ship.Palette, th *themeTokens) uv.Style {
	var fgBase, zeroBase, subtleBg color.Color
	switch b.act {
	case mobileActWorking:
		fgBase, zeroBase, subtleBg = th.BlueOnSubtle, pal.Blue, th.BlueSubtle
	case mobileActBlocked:
		fgBase, zeroBase, subtleBg = th.RedOnSubtle, pal.Red, th.RedSubtle
	case mobileActDone:
		fgBase, zeroBase, subtleBg = th.GreenOnSubtle, pal.Green, th.GreenSubtle
	}
	if b.count > 0 {
		fg := ensureContrast(fgBase, subtleBg, pal.Text, contrastInk(subtleBg), minPillContrast)
		return uv.Style{Fg: fg, Bg: subtleBg, Attrs: uv.AttrBold}
	}
	bg := th.ChipBg
	minReq := minInactiveContrast
	var attrs uint8
	if b.compact {
		minReq = minPillContrast
		attrs = uv.AttrBold
	}
	fg := ensureContrast(zeroBase, bg, pal.Text, contrastInk(bg), minReq)
	return uv.Style{Fg: fg, Bg: bg, Attrs: attrs}
}

func (c *outerCompositor) drawMobileMenuBar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 5 {
		return
	}
	a := c.app
	fillRect(scr, area, uv.Style{Bg: a.theme.BarBg})
	// Absorb clicks on side margins and gaps so they never fall through to a modal backdrop.
	hits.OnClick(area, func(_, _ int) {})

	counts := mobileAgentTriageCounts(a.session)
	bucket, boardOpen := a.input.activeBoardBucket()
	st := mobileBarState{
		focus:       a.panels.focus,
		counts:      counts,
		spinner:     workingSpinnerGlyph(a.cfg.AnimateSpinner && counts.working > 0, a.panels.spinnerFrame),
		hubOpen:     a.input.hasHubModal(),
		boardOpen:   boardOpen,
		boardBucket: bucket,
	}
	innerMinX := area.Min.X + mobileMenuPadX
	innerMaxX := area.Max.X - mobileMenuPadX
	innerW := innerMaxX - innerMinX
	btns, gap := buildMobileMenuButtons(innerW, &st)
	x := innerMinX
	if totalW := mobileButtonsTotalWidth(btns, gap); totalW < innerW {
		x += (innerW - totalW) / 2
	}
	y := area.Min.Y
	if area.Dy() >= 3 {
		y = area.Min.Y + 1
	}

	for i := range btns {
		b := &btns[i]
		rem := innerMaxX - x
		if rem <= 0 {
			break
		}
		w := min(b.width, rem)
		style := mobileBtnStyle(b, &a.pal, &a.theme)
		fillRect(scr, uv.Rect(x, y, w, 1), style)
		drawTextAt(scr, x, y, w, truncateText(b.label, w), style)

		act := b.act
		hits.OnClick(uv.Rect(x, area.Min.Y, w, area.Dy()), func(_, _ int) {
			a.panels.handleMobileBarTap(act)
		})
		x += w + gap
	}
}
