package tui

import (
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const sidebarToggleW = 4 // " << " or " >> "

func sidebarToggleLabel(collapseLeft bool) string {
	if collapseLeft {
		return " << "
	}
	return " >> "
}

func (a *App) drawTabBar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 4 {
		return
	}
	boxed := area.Dy() >= 3
	borderSt := uv.Style{Fg: a.theme.Hairline, Bg: a.theme.BarBg}
	fillSt := uv.Style{Fg: a.pal.Text, Bg: a.theme.BarBg}
	if boxed {
		drawRoundedBox(scr, area, borderSt, fillSt)
	} else {
		fillRect(scr, area, fillSt)
	}

	rowY := area.Min.Y
	minX := area.Min.X
	maxX := area.Max.X
	if boxed {
		rowY = area.Min.Y + 1
		minX = area.Min.X + 1
		maxX = area.Max.X - 1
	}

	minX = a.drawTabBarLeftToggle(scr, area, minX, maxX, rowY, boxed, borderSt, hits)
	rightReserved := a.drawTabBarRight(scr, area, minX, maxX, rowY, boxed, borderSt, hits)
	leftMax := maxX - rightReserved

	activeMachine, activeSpaceID, activeTabID, _ := a.session.ActiveCursor()
	a.drawSegmentedTabs(scr, minX, leftMax, rowY, activeMachine, activeSpaceID, activeTabID, hits)
}

func (a *App) drawTabBarLeftToggle(
	scr uv.Screen,
	box uv.Rectangle,
	minX, maxX, y int,
	boxed bool,
	borderSt uv.Style,
	hits *HitMap,
) int {
	if maxX-minX < 14 {
		return minX
	}
	rendered := a.isSidebarRendered()
	lbl := sidebarToggleLabel(rendered)
	drawTextAt(scr, minX, y, sidebarToggleW, lbl, uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})
	hits.OnClick(uv.Rect(minX, y, sidebarToggleW, 1), func(_, _ int) {
		a.cfg.SidebarVisible = !rendered
		a.reconcilePanelFocus()
		a.syncPaneSizes()
		a.markFrameDirty()
	})
	drawTabSeparator(scr, box, minX+sidebarToggleW, y, boxed, borderSt)
	return minX + sidebarToggleW + 1
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (a *App) resolvedTabName(machine string, tb *ship.Tab, num string) string {
	if tb.Name != "" && !isAllDigits(tb.Name) {
		return tb.Name
	}
	leaf := tb.Root.DescendFocus()
	if leaf == nil || leaf.Content == nil || leaf.Content.Terminal == "" {
		return num
	}
	addr := ship.QualifyAddr(leaf.Content.Terminal, machine)
	term, ok := a.session.Terminal(addr)
	if !ok {
		return num
	}
	if _, _, shortName := detectProgram(&term, a.cfg.IconStyle, &a.theme, &a.pal); shortName != "" {
		return shortName
	}
	if d := term.DisplayName(); d != "" {
		return d
	}
	return num
}

func (a *App) segmentedTabLabel(machine string, tb *ship.Tab, idx int, isActive, zoomed bool) string {
	num := strconv.Itoa(idx + 1)
	name := truncateText(a.resolvedTabName(machine, tb, num), 14)
	if name == "" {
		name = num
	}
	if isActive && zoomed {
		name += " ⤢"
	}
	return name
}

type tabMeasure struct {
	idx      int
	tabID    string
	label    string
	width    int // interior cell width (not counting trailing │ wall)
	isActive bool
}

func windowNeeds(used, s, e, total int) int {
	need := used
	if s > 0 {
		need += 2
	}
	if e < total-1 {
		need += 2
	}
	return need
}

func selectTabWindow(items []tabMeasure, activePos, budget int) (startIdx, endIdx int) {
	if len(items) == 0 {
		return 0, -1
	}
	if activePos < 0 || activePos >= len(items) {
		activePos = 0
	}
	startIdx, endIdx = activePos, activePos
	used := items[activePos].width + 1 // +1 for trailing │ separator
	for {
		expanded := false
		if endIdx+1 < len(items) {
			nextW := items[endIdx+1].width + 1
			if windowNeeds(used+nextW, startIdx, endIdx+1, len(items)) <= budget {
				used += nextW
				endIdx++
				expanded = true
			}
		}
		if startIdx > 0 {
			prevW := items[startIdx-1].width + 1
			if windowNeeds(used+prevW, startIdx-1, endIdx, len(items)) <= budget {
				used += prevW
				startIdx--
				expanded = true
			}
		}
		if !expanded {
			break
		}
	}
	return startIdx, endIdx
}

func (a *App) measureTabs(machine string, tabs []ship.Tab, activeTabID string) (items []tabMeasure, activePos int) {
	zoomed := a.session.IsZoomed()
	items = make([]tabMeasure, len(tabs))
	for idx := range tabs {
		tb := &tabs[idx]
		isActive := tb.ID == activeTabID
		if isActive {
			activePos = idx
		}
		label := a.segmentedTabLabel(machine, tb, idx, isActive, zoomed)
		// Active tab: " " + label + "  × " (len+5); inactive tab: "  " + label + "  " (len+4).
		w := ansi.StringWidth(label) + 4
		if isActive {
			w = ansi.StringWidth(label) + 5
		}
		items[idx] = tabMeasure{
			idx:      idx,
			tabID:    tb.ID,
			label:    label,
			width:    w,
			isActive: isActive,
		}
	}
	return items, activePos
}

func (a *App) drawSegmentedTabs(
	scr uv.Screen,
	x, leftMax, y int,
	machine, spaceID, activeTabID string,
	hits *HitMap,
) {
	md, ok := a.session.Doc(machine)
	if !ok || x >= leftMax {
		return
	}
	activeSpace := findSpaceByID(md.Doc.Spaces, spaceID)
	if activeSpace == nil {
		return
	}
	if x < leftMax {
		x++ // 1-col breathing gap after left " << │" toggle so tabs don't touch │
	}
	items, activePos := a.measureTabs(machine, activeSpace.Tabs, activeTabID)
	const plusW = 3 // " + "
	reservePlus := leftMax-x >= 10
	tabBudget := leftMax - x
	if reservePlus {
		tabBudget -= plusW
	}
	startIdx, endIdx := selectTabWindow(items, activePos, max(4, tabBudget))
	tabMaxX := x + max(0, tabBudget)

	ovSt := uv.Style{Fg: a.theme.BarMuted, Bg: a.theme.BarBg}
	if startIdx > 0 && x+2 <= tabMaxX {
		x += drawTextAt(scr, x, y, 2, "‹ ", ovSt)
	}
	x = a.drawVisibleSegmentedRange(scr, x, y, tabMaxX, machine, spaceID, items, startIdx, endIdx, hits)
	if endIdx < len(items)-1 && x+2 <= tabMaxX {
		x += drawTextAt(scr, x, y, 2, " ›", ovSt)
	}
	if reservePlus && x+plusW <= leftMax {
		w := drawTextAt(scr, x, y, leftMax-x, " + ", uv.Style{Fg: a.theme.GreenOnSubtle, Bg: a.theme.BarBg, Attrs: uv.AttrBold})
		if w > 0 {
			hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) { a.actionNewTab() })
		}
	}
}

func (a *App) drawVisibleSegmentedRange(
	scr uv.Screen,
	x, y, tabMaxX int,
	machine, spaceID string,
	items []tabMeasure,
	startIdx, endIdx int,
	hits *HitMap,
) int {
	activeFg := contrastInk(a.pal.Focus)
	for i := startIdx; i <= endIdx && x < tabMaxX; i++ {
		it := &items[i]
		segW := min(it.width, tabMaxX-x)
		if segW <= 0 {
			break
		}
		startX := x
		if it.isActive {
			a.drawActiveTabSegment(scr, startX, y, segW, it.label, activeFg, machine, spaceID, it.tabID, hits)
		} else {
			a.drawInactiveTabSegment(scr, startX, y, segW, it.label, machine, spaceID, it.tabID, hits)
		}
		x += segW
		if i < endIdx && x < tabMaxX {
			x++ // 1-col BarBg gap between tabs (no │ wall around tabs)
		}
	}
	return x
}

func (a *App) drawActiveTabSegment(
	scr uv.Screen,
	x, y, w int,
	label string,
	fg uvColor,
	machine, spaceID, tabID string,
	hits *HitMap,
) {
	st := uv.Style{Fg: fg, Bg: a.pal.Focus, Attrs: uv.AttrBold}
	fillRect(scr, uv.Rect(x, y, w, 1), st)
	closeW := 0
	if w >= 5 {
		closeW = 2
	}
	titleMax := max(1, w-closeW-1)
	drawTextAt(scr, x+1, y, titleMax, truncateText(label, titleMax), st)
	mCopy, sCopy, tCopy := machine, spaceID, tabID
	hits.OnClick(uv.Rect(x, y, max(1, w-closeW), 1), func(_, _ int) {
		a.panelFocus = panelNone
		a.session.SelectTab(mCopy, sCopy, tCopy)
		a.reconcileAttachments()
		a.syncPaneSizes()
		a.markFrameDirty()
	})
	if closeW > 0 {
		closeX := x + w - closeW
		drawTextAt(scr, closeX, y, closeW, "× ", st)
		hits.OnClick(uv.Rect(closeX, y, closeW, 1), func(_, _ int) {
			a.closeTabByID(mCopy, tCopy)
		})
	}
}

func (a *App) drawInactiveTabSegment(
	scr uv.Screen,
	x, y, w int,
	label, machine, spaceID, tabID string,
	hits *HitMap,
) {
	st := uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg}
	fillRect(scr, uv.Rect(x, y, w, 1), st)
	pad := 2
	if w < 5 {
		pad = 1
	}
	drawTextAt(scr, x+pad, y, max(1, w-pad), truncateText(label, max(1, w-pad)), st)
	mCopy, sCopy, tCopy := machine, spaceID, tabID
	hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
		a.panelFocus = panelNone
		a.session.SelectTab(mCopy, sCopy, tCopy)
		a.reconcileAttachments()
		a.syncPaneSizes()
		a.markFrameDirty()
	})
}

func drawTabSeparator(scr uv.Screen, box uv.Rectangle, x, y int, boxed bool, borderSt uv.Style) {
	drawTextAt(scr, x, y, 1, "│", borderSt)
	if boxed {
		drawTextAt(scr, x, box.Min.Y, 1, "┬", borderSt)
		drawTextAt(scr, x, box.Max.Y-1, 1, "┴", borderSt)
	}
}

func (a *App) drawTabBarRight(
	scr uv.Screen,
	box uv.Rectangle,
	minX, maxX, y int,
	boxed bool,
	borderSt uv.Style,
	hits *HitMap,
) int {
	avail := maxX - minX
	if avail < sidebarToggleW+1 {
		return 0
	}
	// Far-right drawer toggle (" << " when closed, " >> " when open) framed by │.
	drawerShown := a.isDrawerRendered()
	chevX := maxX - sidebarToggleW
	drawTextAt(scr, chevX, y, sidebarToggleW, sidebarToggleLabel(!drawerShown), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})
	hits.OnClick(uv.Rect(chevX, y, sidebarToggleW, 1), func(_, _ int) {
		if drawerShown {
			a.drawerOpen = false
			a.reconcilePanelFocus()
			a.syncPaneSizes()
			a.markFrameDirty()
			return
		}
		a.drawerOpen = true
		a.drawer.loaded = false
		a.maybeRefreshDrawer()
		a.syncPaneSizes()
		a.markFrameDirty()
	})
	if avail >= sidebarToggleW+5 {
		drawTabSeparator(scr, box, chevX-1, y, boxed, borderSt)
		return sidebarToggleW + 1
	}
	return sidebarToggleW
}

func findSpaceByID(spaces []ship.Space, spaceID string) *ship.Space {
	for i := range spaces {
		if spaces[i].ID == spaceID {
			return &spaces[i]
		}
	}
	return nil
}
