package tui

import (
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const sidebarToggleW = 4 // " << " or " >> "

type tabBarFrame struct {
	box      uv.Rectangle
	minX     int
	maxX     int
	y        int
	boxed    bool
	borderSt uv.Style
}

type tabRangeDraw struct {
	x, y, tabMaxX int
	machine       string
	spaceID       string
	items         []tabMeasure
	startIdx      int
	endIdx        int
}

type tabSegDraw struct {
	x, y, w int
	label   string
	fg      uvColor
	machine string
	spaceID string
	tabID   string
}

func sidebarToggleLabel(collapseLeft bool) string {
	if collapseLeft {
		return " << "
	}
	return " >> "
}

func (c *outerCompositor) drawTabBar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 4 {
		return
	}
	a := c.app
	boxed := area.Dy() >= 3
	borderSt := uv.Style{Fg: a.theme.Hairline, Bg: a.theme.BarBg}
	fillSt := uv.Style{Fg: a.pal.Text, Bg: a.theme.BarBg}
	if boxed {
		drawRoundedBox(scr, area, borderSt, fillSt)
	} else {
		fillRect(scr, area, fillSt)
	}

	frame := tabBarFrame{
		box:      area,
		minX:     area.Min.X,
		maxX:     area.Max.X,
		y:        area.Min.Y,
		boxed:    boxed,
		borderSt: borderSt,
	}
	if boxed {
		frame.y = area.Min.Y + 1
		frame.minX = area.Min.X + 1
		frame.maxX = area.Max.X - 1
	}

	frame.minX = c.drawTabBarLeftToggle(scr, &frame, hits)
	rightReserved := c.drawTabBarRight(scr, &frame, hits)
	leftMax := frame.maxX - rightReserved

	activeMachine, activeSpaceID, activeTabID, _ := a.session.ActiveCursor()
	c.drawSegmentedTabs(scr, uv.Rect(frame.minX, frame.y, max(0, leftMax-frame.minX), 1), activeMachine, activeSpaceID, activeTabID, hits)
}

func (c *outerCompositor) drawTabBarLeftToggle(scr uv.Screen, f *tabBarFrame, hits *HitMap) int {
	if f.maxX-f.minX < 14 {
		return f.minX
	}
	a := c.app
	rendered := a.panels.isSidebarRendered()
	lbl := sidebarToggleLabel(rendered)
	drawTextAt(scr, f.minX, f.y, sidebarToggleW, lbl, uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})
	hits.OnClick(uv.Rect(f.minX, f.y, sidebarToggleW, 1), func(_, _ int) {
		a.cfg.SidebarVisible = !rendered
		a.panels.reconcileFocus()
		a.syncPaneSizes()
		a.loop.markFrameDirty()
	})
	drawTabSeparator(scr, f.box, f.minX+sidebarToggleW, f.y, f.boxed, f.borderSt)
	return f.minX + sidebarToggleW + 1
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

func (c *outerCompositor) resolvedTabName(machine string, tb *ship.Tab, num string) string {
	a := c.app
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

func (c *outerCompositor) segmentedTabLabel(machine string, tb *ship.Tab, idx int, isActive, zoomed bool) string {
	num := strconv.Itoa(idx + 1)
	name := truncateText(c.resolvedTabName(machine, tb, num), 14)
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

func (c *outerCompositor) measureTabs(machine string, tabs []ship.Tab, activeTabID string) (items []tabMeasure, activePos int) {
	zoomed := c.app.session.IsZoomed()
	items = make([]tabMeasure, len(tabs))
	for idx := range tabs {
		tb := &tabs[idx]
		isActive := tb.ID == activeTabID
		if isActive {
			activePos = idx
		}
		label := c.segmentedTabLabel(machine, tb, idx, isActive, zoomed)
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

func (c *outerCompositor) drawSegmentedTabs(
	scr uv.Screen,
	span uv.Rectangle,
	machine, spaceID, activeTabID string,
	hits *HitMap,
) {
	a := c.app
	x, leftMax, y := span.Min.X, span.Max.X, span.Min.Y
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
	items, activePos := c.measureTabs(machine, activeSpace.Tabs, activeTabID)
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
	x = c.drawVisibleSegmentedRange(scr, &tabRangeDraw{
		x:        x,
		y:        y,
		tabMaxX:  tabMaxX,
		machine:  machine,
		spaceID:  spaceID,
		items:    items,
		startIdx: startIdx,
		endIdx:   endIdx,
	}, hits)
	if endIdx < len(items)-1 && x+2 <= tabMaxX {
		x += drawTextAt(scr, x, y, 2, " ›", ovSt)
	}
	if reservePlus && x+plusW <= leftMax {
		w := drawTextAt(scr, x, y, leftMax-x, " + ", uv.Style{Fg: a.theme.GreenOnSubtle, Bg: a.theme.BarBg, Attrs: uv.AttrBold})
		if w > 0 {
			hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) { a.sync.actionNewTab() })
		}
	}
}

func (c *outerCompositor) drawVisibleSegmentedRange(scr uv.Screen, r *tabRangeDraw, hits *HitMap) int {
	activeFg := contrastInk(c.app.pal.Focus)
	x := r.x
	for i := r.startIdx; i <= r.endIdx && x < r.tabMaxX; i++ {
		it := &r.items[i]
		segW := min(it.width, r.tabMaxX-x)
		if segW <= 0 {
			break
		}
		seg := tabSegDraw{
			x:       x,
			y:       r.y,
			w:       segW,
			label:   it.label,
			fg:      activeFg,
			machine: r.machine,
			spaceID: r.spaceID,
			tabID:   it.tabID,
		}
		if it.isActive {
			c.drawActiveTabSegment(scr, &seg, hits)
		} else {
			c.drawInactiveTabSegment(scr, &seg, hits)
		}
		x += segW
		if i < r.endIdx && x < r.tabMaxX {
			x++ // 1-col BarBg gap between tabs (no │ wall around tabs)
		}
	}
	return x
}

func (c *outerCompositor) drawActiveTabSegment(scr uv.Screen, seg *tabSegDraw, hits *HitMap) {
	a := c.app
	st := uv.Style{Fg: seg.fg, Bg: a.pal.Focus, Attrs: uv.AttrBold}
	fillRect(scr, uv.Rect(seg.x, seg.y, seg.w, 1), st)
	closeW := 0
	if seg.w >= 5 {
		closeW = 2
	}
	titleMax := max(1, seg.w-closeW-1)
	drawTextAt(scr, seg.x+1, seg.y, titleMax, truncateText(seg.label, titleMax), st)
	mCopy, sCopy, tCopy := seg.machine, seg.spaceID, seg.tabID
	hits.OnClick(uv.Rect(seg.x, seg.y, max(1, seg.w-closeW), 1), func(_, _ int) {
		a.panels.focus = panelNone
		a.session.SelectTab(mCopy, sCopy, tCopy)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
		a.loop.markFrameDirty()
	})
	if closeW > 0 {
		closeX := seg.x + seg.w - closeW
		drawTextAt(scr, closeX, seg.y, closeW, "× ", st)
		hits.OnClick(uv.Rect(closeX, seg.y, closeW, 1), func(_, _ int) {
			a.sync.closeTabByID(mCopy, tCopy)
		})
	}
}

func (c *outerCompositor) drawInactiveTabSegment(scr uv.Screen, seg *tabSegDraw, hits *HitMap) {
	a := c.app
	st := uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg}
	fillRect(scr, uv.Rect(seg.x, seg.y, seg.w, 1), st)
	pad := 2
	if seg.w < 5 {
		pad = 1
	}
	drawTextAt(scr, seg.x+pad, seg.y, max(1, seg.w-pad), truncateText(seg.label, max(1, seg.w-pad)), st)
	mCopy, sCopy, tCopy := seg.machine, seg.spaceID, seg.tabID
	hits.OnClick(uv.Rect(seg.x, seg.y, seg.w, 1), func(_, _ int) {
		a.panels.focus = panelNone
		a.session.SelectTab(mCopy, sCopy, tCopy)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
		a.loop.markFrameDirty()
	})
}

func drawTabSeparator(scr uv.Screen, box uv.Rectangle, x, y int, boxed bool, borderSt uv.Style) {
	drawTextAt(scr, x, y, 1, "│", borderSt)
	if boxed {
		drawTextAt(scr, x, box.Min.Y, 1, "┬", borderSt)
		drawTextAt(scr, x, box.Max.Y-1, 1, "┴", borderSt)
	}
}

func (c *outerCompositor) drawTabBarRight(scr uv.Screen, f *tabBarFrame, hits *HitMap) int {
	avail := f.maxX - f.minX
	if avail < sidebarToggleW+1 {
		return 0
	}
	a := c.app
	// Far-right drawer toggle (" << " when closed, " >> " when open) framed by │.
	drawerShown := a.panels.isDrawerRendered()
	chevX := f.maxX - sidebarToggleW
	drawTextAt(scr, chevX, f.y, sidebarToggleW, sidebarToggleLabel(!drawerShown), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})
	hits.OnClick(uv.Rect(chevX, f.y, sidebarToggleW, 1), func(_, _ int) {
		if drawerShown {
			a.panels.drawerOpen = false
			a.panels.reconcileFocus()
			a.syncPaneSizes()
			a.loop.markFrameDirty()
			return
		}
		a.panels.drawerOpen = true
		a.panels.drawer.loaded = false
		a.panels.drawer.maybeRefresh()
		a.syncPaneSizes()
		a.loop.markFrameDirty()
	})
	if avail >= sidebarToggleW+5 {
		drawTabSeparator(scr, f.box, chevX-1, f.y, f.boxed, f.borderSt)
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
