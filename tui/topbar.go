package tui

import (
	"image/color"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

func themeInkPole(th *themeTokens) color.Color {
	if th != nil && th.isLight {
		return color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 255}
	}
	return color.RGBA{R: 255, G: 255, B: 255, A: 255}
}

const sidebarToggleW = 4 // " << " or " >> "

type tabScrollState struct {
	spaceKey     string
	lastActiveID string
	manual       bool
	startIdx     int
	dropRightX   int
	dropAnchorY  int
	lastSpans    []tabHitSpan
}

type tabBarFrame struct {
	minX    int
	maxX    int
	y       int
	anchorY int
}

type tabHitSpan struct {
	machine   string
	spaceID   string
	tabID     string
	bodyMinX  int
	bodyMaxX  int
	closeMinX int
	closeMaxX int
}

type tabRangeDraw struct {
	x, y, tabMaxX int
	machine       string
	spaceID       string
	items         []tabMeasure
	startIdx      int
	endIdx        int
	spans         *[]tabHitSpan
}

type tabSegDraw struct {
	x, y, w int
	label   string
	fg      uvColor
	machine string
	spaceID string
	tabID   string
	working bool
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
		drawStyledBox(scr, area, a.cfg.BorderStyle, borderSt, fillSt)
	} else {
		fillRect(scr, area, fillSt)
	}

	frame := tabBarFrame{
		minX:    area.Min.X,
		maxX:    area.Max.X,
		y:       area.Min.Y,
		anchorY: area.Max.Y,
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
	c.drawSegmentedTabs(scr, &tabBarDrawReq{
		span:    uv.Rect(frame.minX, frame.y, max(0, leftMax-frame.minX), 1),
		anchorY: frame.anchorY,
		machine: activeMachine,
		spaceID: activeSpaceID,
		tabID:   activeTabID,
	}, hits)
}

func (c *outerCompositor) drawTabBarLeftToggle(scr uv.Screen, f *tabBarFrame, hits *HitMap) int {
	if c.app.isMobile() || f.maxX-f.minX < 14 {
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
	return f.minX + sidebarToggleW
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

func (c *outerCompositor) resolvePaneShortLabel(machine, termAddr string) string {
	if termAddr == "" {
		return ""
	}
	a := c.app
	addr := ship.QualifyAddr(termAddr, machine)
	term, ok := a.session.Terminal(addr)
	if !ok {
		return ""
	}
	if term.Labels != nil {
		if title := strings.TrimSpace(term.Labels[ship.LabelTitle]); title != "" {
			return title
		}
	}
	if term.Name != nil {
		if name := strings.TrimSpace(*term.Name); name != "" {
			return name
		}
	}
	if _, _, shortName := detectProgram(&term, a.cfg.IconStyle, &a.theme, &a.pal); shortName != "" {
		return shortName
	}
	if d := term.DisplayName(); d != "" {
		return d
	}
	return ""
}

func (c *outerCompositor) resolvedTabName(machine string, tb *ship.Tab, num string) string {
	if tb.Name != "" && !isAllDigits(tb.Name) {
		return tb.Name
	}
	leaf := tb.Root.DescendFocus()
	if leaf == nil || leaf.Content == nil || leaf.Content.Terminal == "" {
		return num
	}
	if lbl := c.resolvePaneShortLabel(machine, leaf.Content.Terminal); lbl != "" {
		return lbl
	}
	return num
}

func (c *outerCompositor) segmentedTabLabel(machine string, tb *ship.Tab, idx int, isActive, zoomed bool) string {
	num := strconv.Itoa(idx + 1)
	name := truncateText(c.resolvedTabName(machine, tb, num), 14)
	if name == "" {
		name = num
	}
	label := name
	if idx < 9 && name != num {
		label = num + ":" + name
	}
	if isActive && zoomed {
		label += " ⤢"
	}
	return label
}

type tabMeasure struct {
	idx      int
	tabID    string
	label    string
	width    int // interior cell width (not counting trailing │ wall)
	isActive bool
	working  bool
	zoomed   bool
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
		working := tabHasWorkingAgent(c.app.session, machine, tb)
		// Active tab: " " + label + "  × " (len+5); inactive tab: "  " + label + "  " (len+4).
		w := ansi.StringWidth(label) + 4
		if isActive {
			w = ansi.StringWidth(label) + 5
		}
		if working {
			w += 2
		}
		items[idx] = tabMeasure{
			idx:      idx,
			tabID:    tb.ID,
			label:    label,
			width:    w,
			isActive: isActive,
			working:  working,
			zoomed:   c.app.session.IsTabZoomed(machine, tb.ID),
		}
	}
	return items, activePos
}

func (c *outerCompositor) syncTabScroll(spaceKey, activeTabID string) {
	if c.tabScroll.spaceKey != spaceKey || c.tabScroll.lastActiveID != activeTabID {
		c.tabScroll.spaceKey = spaceKey
		c.tabScroll.lastActiveID = activeTabID
		c.tabScroll.manual = false
		c.tabScroll.startIdx = 0
	}
}

type tabBarDrawReq struct {
	span    uv.Rectangle
	anchorY int
	machine string
	spaceID string
	tabID   string
}

func (c *outerCompositor) drawSegmentedTabs(scr uv.Screen, req *tabBarDrawReq, hits *HitMap) {
	a := c.app
	x, leftMax, y := req.span.Min.X, req.span.Max.X, req.span.Min.Y
	md, ok := a.session.Doc(req.machine)
	if !ok || x >= leftMax {
		return
	}
	activeSpace := findSpaceByID(md.Doc.Spaces, req.spaceID)
	if activeSpace == nil {
		return
	}
	if x < leftMax {
		x++ // 1-col breathing gap after left " << " toggle so " <<  [agy]" has 2 spaces
	}
	c.syncTabScroll(req.machine+"\x00"+req.spaceID, req.tabID)
	items, activePos := c.measureTabs(req.machine, activeSpace.Tabs, req.tabID)
	const plusW, dropW, arrowW = 3, 3, 2
	plan := planTabStrip(items, x, leftMax, a.isMobile())
	ovFg := ensureContrast(a.pal.Subtext, a.theme.BarBg, a.pal.Text, themeInkPole(&a.theme), minModalMutedContrast)
	var dragSpans []tabHitSpan
	var spansPtr *[]tabHitSpan
	if plan.overflows {
		spansPtr = &dragSpans
	}
	startIdx, endIdx := c.resolveTabWindow(items, activePos, plan.tabBudget, plan.overflows)
	if plan.overflows {
		c.drawTabOverflowArrow(scr, &tabArrowDraw{
			x: x, y: y, maxX: leftMax, glyph: "< ", fg: ovFg, enabled: activePos > 0 || startIdx > 0,
			onClick: c.tabFocusOrSnap(req.machine, req.spaceID, -1),
		}, hits)
	}
	x = c.drawVisibleSegmentedRange(scr, &tabRangeDraw{
		x: plan.tabsStartX, y: y, tabMaxX: max(plan.tabsStartX, plan.tabMaxX),
		machine: req.machine, spaceID: req.spaceID, items: items,
		startIdx: startIdx, endIdx: endIdx, spans: spansPtr,
	}, hits)
	if plan.overflows {
		c.tabScroll.lastSpans = dragSpans
		c.tabScroll.bindOverflowStrip(y, &plan, &tabStripDragReq{
			items: items, tabBudget: max(1, plan.tabBudget), spans: dragSpans,
			onSelect:  func(sp *tabHitSpan) { c.selectTabAndSync(sp.machine, sp.spaceID, sp.tabID) },
			onClose:   func(sp *tabHitSpan) { a.input.requestCloseTab(sp.machine, sp.tabID) },
			markDirty: a.loop.markFrameDirty,
		}, hits)
		if rightX := leftMax - plan.reservedTail - arrowW; rightX >= x {
			x = rightX
		}
		x = c.drawTabOverflowArrow(scr, &tabArrowDraw{
			x: x, y: y, maxX: leftMax, glyph: " >", fg: ovFg, enabled: activePos < len(items)-1 || endIdx < len(items)-1,
			onClick: c.tabFocusOrSnap(req.machine, req.spaceID, 1),
		}, hits)
	} else {
		c.tabScroll.lastSpans = nil
	}
	if plan.reserveDrop && x+dropW <= leftMax {
		x += c.drawTabDropdownButton(scr, x, y, req.anchorY, ovFg, hits)
	}
	if plan.reservePlus && x+plusW <= leftMax {
		c.drawTabPlusButton(scr, x, y, leftMax-x, hits)
	}
}

func (c *outerCompositor) selectTabAndSync(machine, spaceID, tabID string) {
	a := c.app
	a.panels.focus = panelNone
	c.tabScroll.manual = false
	a.session.SelectTab(machine, spaceID, tabID)
	a.sync.reconcileAttachments()
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func (c *outerCompositor) drawTabPlusButton(scr uv.Screen, x, y, maxW int, hits *HitMap) {
	a := c.app
	w := drawTextAt(scr, x, y, maxW, " + ", uv.Style{Fg: a.theme.GreenOnSubtle, Bg: a.theme.BarBg, Attrs: uv.AttrBold})
	if w > 0 {
		hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) { a.sync.actionNewTab() })
	}
}

func (c *outerCompositor) resolveTabWindow(items []tabMeasure, activePos, tabBudget int, overflows bool) (startIdx, endIdx int) {
	if !overflows {
		c.tabScroll.manual = false
		c.tabScroll.startIdx = 0
		return 0, len(items) - 1
	}
	eff := max(1, tabBudget)
	if c.tabScroll.manual {
		startIdx, endIdx = selectTabWindowFromFixed(items, c.tabScroll.startIdx, eff)
	} else {
		startIdx, endIdx = selectTabWindowFixed(items, activePos, eff)
	}
	if startIdx == 0 && endIdx == len(items)-1 {
		c.tabScroll.manual = false
	}
	c.tabScroll.startIdx = startIdx
	return startIdx, endIdx
}

type tabArrowDraw struct {
	x, y, maxX int
	glyph      string
	fg         uvColor
	enabled    bool
	onClick    func()
}

func (c *outerCompositor) tabFocusOrSnap(machine, spaceID string, dir int) func() {
	return func() {
		a := c.app
		curM, curS, curTabID, _ := a.session.ActiveCursor()
		if curM != machine || curS != spaceID {
			return
		}
		md, ok := a.session.Doc(curM)
		if !ok {
			return
		}
		sp := findSpaceByID(md.Doc.Spaces, curS)
		if sp == nil || len(sp.Tabs) == 0 {
			return
		}
		idx := 0
		for i := range sp.Tabs {
			if sp.Tabs[i].ID == curTabID {
				idx = i
				break
			}
		}
		if next := idx + dir; next >= 0 && next < len(sp.Tabs) {
			c.selectTabAndSync(curM, curS, sp.Tabs[next].ID)
			return
		}
		c.tabScroll.manual = false
		if dir < 0 {
			c.tabScroll.startIdx = 0
		}
		a.loop.markFrameDirty()
	}
}

func (c *outerCompositor) drawTabOverflowArrow(scr uv.Screen, d *tabArrowDraw, hits *HitMap) int {
	if d.x+2 > d.maxX {
		return d.x
	}
	a := c.app
	st := uv.Style{Fg: a.theme.BarMuted, Bg: a.theme.BarBg}
	if d.enabled {
		st = uv.Style{Fg: d.fg, Bg: a.theme.BarBg, Attrs: uv.AttrBold}
	}
	nx := d.x + drawTextAt(scr, d.x, d.y, 2, d.glyph, st)
	if d.enabled && d.onClick != nil {
		fn := d.onClick
		hits.OnClick(uv.Rect(d.x, d.y, 2, 1), func(_, _ int) { fn() })
	} else {
		hits.OnClick(uv.Rect(d.x, d.y, 2, 1), func(_, _ int) {})
	}
	return nx
}

func (c *outerCompositor) drawTabDropdownButton(scr uv.Screen, x, y, anchorY int, ovFg uvColor, hits *HitMap) int {
	a := c.app
	open := a.input.hasTabMenuModal()
	label := " ▾ "
	st := uv.Style{Fg: ovFg, Bg: a.theme.BarBg}
	if open {
		label = " ▴ "
		st = uv.Style{Fg: modePillFg(a.pal.Focus), Bg: a.pal.Focus, Attrs: uv.AttrBold}
	}
	w := drawTextAt(scr, x, y, 3, label, st)
	if w > 0 {
		anchorRightX := x + w
		c.tabScroll.dropRightX = anchorRightX
		c.tabScroll.dropAnchorY = anchorY
		hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
			a.input.toggleTabMenuModal(anchorRightX, anchorY)
		})
	}
	return w
}

func (c *outerCompositor) drawVisibleSegmentedRange(scr uv.Screen, r *tabRangeDraw, hits *HitMap) int {
	activeFg := modePillFg(c.app.pal.Focus)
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
			working: it.working,
		}
		if it.isActive {
			c.drawActiveTabSegment(scr, &seg, r.spans, hits)
		} else {
			c.drawInactiveTabSegment(scr, &seg, r.spans, hits)
		}
		x += segW
		if i < r.endIdx && x < r.tabMaxX {
			x++ // 1-col BarBg gap between tabs (no │ wall around tabs)
		}
	}
	return x
}

func (c *outerCompositor) drawActiveTabSegment(scr uv.Screen, seg *tabSegDraw, spans *[]tabHitSpan, hits *HitMap) {
	a := c.app
	st := uv.Style{Fg: seg.fg, Bg: a.pal.Focus, Attrs: uv.AttrBold}
	fillRect(scr, uv.Rect(seg.x, seg.y, seg.w, 1), st)
	closeW := 0
	if seg.w >= 5 {
		closeW = 2
	}
	labelX := seg.x + 1
	if seg.working && seg.w >= 7 {
		glyph := workingSpinnerGlyph(a.cfg.AnimateSpinner, a.panels.spinnerFrame)
		labelX += drawTextAt(scr, labelX, seg.y, 2, glyph+" ", st)
	}
	titleMax := max(1, seg.x+seg.w-closeW-labelX)
	drawTextAt(scr, labelX, seg.y, titleMax, truncateText(seg.label, titleMax), st)
	bodyW := max(1, seg.w-closeW)
	closeX := seg.x + seg.w - closeW
	if closeW > 0 {
		drawTextAt(scr, closeX, seg.y, closeW, "× ", st)
	}
	if spans != nil {
		sp := tabHitSpan{
			machine:  seg.machine,
			spaceID:  seg.spaceID,
			tabID:    seg.tabID,
			bodyMinX: seg.x,
			bodyMaxX: seg.x + bodyW,
		}
		if closeW > 0 {
			sp.closeMinX = closeX
			sp.closeMaxX = closeX + closeW
		}
		*spans = append(*spans, sp)
		return
	}
	mCopy, sCopy, tCopy := seg.machine, seg.spaceID, seg.tabID
	hits.OnClick(uv.Rect(seg.x, seg.y, bodyW, 1), func(_, _ int) {
		a.panels.focus = panelNone
		a.comp.tabScroll.manual = false
		a.session.SelectTab(mCopy, sCopy, tCopy)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
		a.loop.markFrameDirty()
	})
	if closeW > 0 {
		hits.OnClick(uv.Rect(closeX, seg.y, closeW, 1), func(_, _ int) {
			a.input.requestCloseTab(mCopy, tCopy)
		})
	}
}

func (c *outerCompositor) drawInactiveTabSegment(scr uv.Screen, seg *tabSegDraw, spans *[]tabHitSpan, hits *HitMap) {
	a := c.app
	fg := ensureContrast(a.pal.Subtext, a.theme.BarBg, a.pal.Text, contrastInk(a.theme.BarBg), minInactiveContrast)
	st := uv.Style{Fg: fg, Bg: a.theme.BarBg}
	fillRect(scr, uv.Rect(seg.x, seg.y, seg.w, 1), st)
	pad := 2
	if seg.w < 5 {
		pad = 1
	}
	labelX := seg.x + pad
	if seg.working && seg.w >= 6 {
		glyph := workingSpinnerGlyph(a.cfg.AnimateSpinner, a.panels.spinnerFrame)
		spinFg := workingSpinnerFg(&a.pal, &a.theme, a.theme.BarBg)
		labelX += drawTextAt(scr, labelX, seg.y, 2, glyph+" ", uv.Style{Fg: spinFg, Bg: a.theme.BarBg, Attrs: uv.AttrBold})
	}
	drawTextAt(scr, labelX, seg.y, max(1, seg.x+seg.w-labelX), truncateText(seg.label, max(1, seg.x+seg.w-labelX)), st)
	if spans != nil {
		*spans = append(*spans, tabHitSpan{
			machine:  seg.machine,
			spaceID:  seg.spaceID,
			tabID:    seg.tabID,
			bodyMinX: seg.x,
			bodyMaxX: seg.x + seg.w,
		})
		return
	}
	mCopy, sCopy, tCopy := seg.machine, seg.spaceID, seg.tabID
	hits.OnClick(uv.Rect(seg.x, seg.y, seg.w, 1), func(_, _ int) {
		a.panels.focus = panelNone
		a.comp.tabScroll.manual = false
		a.session.SelectTab(mCopy, sCopy, tCopy)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
		a.loop.markFrameDirty()
	})
}

func (c *outerCompositor) drawTabBarRight(scr uv.Screen, f *tabBarFrame, hits *HitMap) int {
	if c.app.isMobile() {
		return 0
	}
	avail := f.maxX - f.minX
	if avail < sidebarToggleW+1 {
		return 0
	}
	a := c.app
	// Far-right drawer toggle (" << " when closed, " >> " when open) without vertical separator.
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
