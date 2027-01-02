package tui

import (
	"slices"
	"sort"
	"strconv"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	groupKeyPinned    = "pinned"
	groupKeyAgents    = "agents"
	groupKeyTerminals = "terminals"
	herdGroupPrefix   = "grp:"
	maxHerdNestDepth  = 4
)

type herdRow struct {
	key          string // "grp:<groupKey>" for headers, or terminal Address for rows
	isGroup      bool
	groupKey     string
	title        string
	count        int
	blockedCount int
	collapsed    bool
	hasActive    bool
	inPinned     bool
	treePrefix   string
	term         ship.Terminal
}

type herdMember struct {
	term       ship.Terminal
	treePrefix string
}

type herdRowDraw struct {
	x, y, w, idx int
	row          *herdRow
	isActive     bool
	isCursor     bool
}

type herdBadgeDraw struct {
	maxX, y  int
	rowBg    uvColor
	alertStr string
	rightW   int
}

func herdGroupKey(groupKey string) string {
	return herdGroupPrefix + groupKey
}

func herdTerminalGroupKey(t *ship.Terminal) string {
	switch {
	case t.IsPinned():
		return groupKeyPinned
	case isAgentTerminal(t):
		return groupKeyAgents
	default:
		return groupKeyTerminals
	}
}

func (p *panelState) buildHerdRows() []herdRow {
	terms := p.sortedHerdTerminals()
	if len(terms) == 0 {
		return nil
	}
	var pinned, agents, others []ship.Terminal
	for i := range terms {
		t := &terms[i]
		switch {
		case t.IsPinned():
			pinned = append(pinned, *t)
		case isAgentTerminal(t):
			agents = append(agents, *t)
		default:
			others = append(others, *t)
		}
	}
	groups := []struct {
		key   string
		title string
		items []ship.Terminal
	}{
		{groupKeyPinned, "PINNED", pinned},
		{groupKeyAgents, "AGENTS", agents},
		{groupKeyTerminals, "TERMINALS", others},
	}
	activeAddr := p.app.activeTerminalAddr()
	rows := make([]herdRow, 0, len(terms)+3)
	for _, g := range groups {
		if len(g.items) == 0 {
			continue
		}
		collapsed := p.herdGroupCollapsed[g.key]
		rows = append(rows, herdRow{
			key:          herdGroupKey(g.key),
			isGroup:      true,
			groupKey:     g.key,
			title:        g.title,
			count:        len(g.items),
			blockedCount: countBlockedTerminals(g.items),
			collapsed:    collapsed,
			hasActive:    containsTerminalAddr(g.items, activeAddr),
		})
		if collapsed {
			continue
		}
		ordered := orderGroupWithChildren(g.items)
		for i := range ordered {
			m := &ordered[i]
			rows = append(rows, herdRow{
				key:        m.term.Address,
				isGroup:    false,
				groupKey:   g.key,
				inPinned:   g.key == groupKeyPinned,
				treePrefix: m.treePrefix,
				term:       m.term,
			})
		}
	}
	return rows
}

func containsTerminalAddr(terms []ship.Terminal, addr string) bool {
	if addr == "" {
		return false
	}
	for i := range terms {
		if terms[i].Address == addr {
			return true
		}
	}
	return false
}

func countBlockedTerminals(terms []ship.Terminal) int {
	n := 0
	for i := range terms {
		if !terms[i].IsLive() {
			continue
		}
		if ts := terms[i].TriageState(); ts == triageBlocked || ts == triageError {
			n++
		}
	}
	return n
}

func orderGroupWithChildren(items []ship.Terminal) []herdMember {
	byAddr := make(map[string]int, len(items))
	for i := range items {
		byAddr[items[i].Address] = i
	}
	children := make(map[string][]int)
	hasParent := make([]bool, len(items))
	for i := range items {
		pAddr := parentAddrInGroup(&items[i], byAddr)
		if pAddr == "" {
			continue
		}
		hasParent[i] = true
		children[pAddr] = append(children[pAddr], i)
	}
	visited := make([]bool, len(items))
	out := make([]herdMember, 0, len(items))
	var visit func(idx, depth int, prefix string)
	visit = func(idx, depth int, prefix string) {
		if visited[idx] {
			return
		}
		visited[idx] = true
		out = append(out, herdMember{term: items[idx], treePrefix: prefix})
		if depth >= maxHerdNestDepth {
			return
		}
		kids := children[items[idx].Address]
		for k, kidIdx := range kids {
			conn := "├ "
			if k == len(kids)-1 {
				conn = "└ "
			}
			visit(kidIdx, depth+1, repeatChar(' ', depth*2)+conn)
		}
	}
	for i := range items {
		if !hasParent[i] {
			visit(i, 0, "")
		}
	}
	// Cycle-safe fallback: emit any unvisited cycle members as roots.
	for i := range items {
		if !visited[i] {
			visit(i, 0, "")
		}
	}
	return out
}

func parentAddrInGroup(t *ship.Terminal, byAddr map[string]int) string {
	if t.Parent == nil || *t.Parent == "" {
		return ""
	}
	machine, _ := ship.SplitAddr(t.Address)
	pAddr := ship.QualifyAddr(*t.Parent, machine)
	if pAddr == t.Address {
		return ""
	}
	if _, ok := byAddr[pAddr]; ok {
		return pAddr
	}
	return ""
}

func (p *panelState) drawHerdBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	a := p.app
	hits.OnClick(box, func(_, _ int) {
		p.focusPanelSyncActive(panelHerd)
		a.loop.markFrameDirty()
	})
	focused := p.focus == panelHerd
	borderFg := a.theme.Hairline
	if focused {
		borderFg = a.pal.Focus
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawStyledBox(scr, box, a.cfg.BorderStyle, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})

	rows := p.buildHerdRows()
	p.drawHerdHeader(scr, box, countLiveTerminals(p.sortedHerdTerminals()), focused, hits)
	if (!a.isMobile() && p.herdFolded) || box.Dy() < 4 {
		return
	}
	innerX, y, innerW, visible := panelContentRect(box, a.comp.height < 20)
	if visible <= 0 {
		return
	}
	activeAddr := a.activeTerminalAddr()
	cur := p.syncHerdCursor(rows)
	activeIdx := herdActiveRowIndex(rows, activeAddr)
	isGrp := func(i int) bool { return rows[i].isGroup }
	p.herdScroll.syncWithSpacers(listScrollSync{
		activeKey: activeAddr,
		activeIdx: activeIdx,
		cursor:    cur,
		total:     len(rows),
		visible:   visible,
		focused:   focused,
	}, isGrp)
	maxStart := panelMaxStart(len(rows), visible, isGrp)
	content, vbar := splitSurfaceVScrollRect(uv.Rect(innerX, y, innerW, visible), maxStart > 0, 8)
	rowW := content.Dx()
	start, budget, more := panelVisualWindow(&p.herdScroll, len(rows), visible, isGrp)
	y = p.drawHerdWindow(scr, &herdWindowDraw{
		rect: uv.Rect(innerX, y, rowW, budget), rows: rows,
		start: start, cur: cur, activeAddr: activeAddr, focused: focused,
	}, hits)
	if more > 0 {
		drawTextAt(scr, innerX+1, y, max(1, rowW-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, rowW-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	drawPanelListVScroll(scr, hits, &panelVScrollOpts{
		wheelBox: box, bar: vbar, scroll: &p.herdScroll, maxStart: maxStart, visible: visible,
		markManual: true, pal: &a.pal, th: &a.theme, onRedraw: a.loop.markFrameDirty,
		onWheel: func(delta int) { p.herdScroll.wheelWithSpacers(delta, len(rows), visible, isGrp) },
	})
}

type herdWindowDraw struct {
	rect       uv.Rectangle
	rows       []herdRow
	start, cur int
	activeAddr string
	focused    bool
}

func (p *panelState) drawHerdWindow(scr uv.Screen, w *herdWindowDraw, hits *HitMap) int {
	y := w.rect.Min.Y
	for i := w.start; i < len(w.rows) && y < w.rect.Max.Y; i++ {
		if i > w.start && w.rows[i].isGroup {
			if y+1 >= w.rect.Max.Y {
				break
			}
			p.drawSidebarSpacer(scr, w.rect.Min.X, y, w.rect.Dx(), hits)
			y++
		}
		draw := herdRowDraw{x: w.rect.Min.X, y: y, w: w.rect.Dx(), idx: i, row: &w.rows[i], isActive: w.rows[i].term.Address == w.activeAddr, isCursor: w.focused && i == w.cur}
		if w.rows[i].isGroup {
			p.drawHerdGroupRow(scr, draw, hits)
		} else {
			p.drawHerdTermRow(scr, draw, hits)
		}
		y++
	}
	return y
}

func herdActiveRowIndex(rows []herdRow, activeAddr string) int {
	return slices.IndexFunc(rows, func(r herdRow) bool {
		if r.isGroup {
			return r.collapsed && r.hasActive
		}
		return r.term.Address == activeAddr
	})
}

func countLiveTerminals(terms []ship.Terminal) int {
	n := 0
	for i := range terms {
		if terms[i].IsLive() {
			n++
		}
	}
	return n
}

func (p *panelState) drawHerdHeader(scr uv.Screen, box uv.Rectangle, liveCount int, focused bool, hits *HitMap) {
	a := p.app
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1
	hdrFg := a.pal.Text
	if focused {
		hdrFg = focusTextFg(a.pal.Focus, a.theme.RailBg, a.pal.Text)
	}
	cx := innerX + 1
	cx += drawTextAt(scr, cx, hdrY, max(1, innerW-6), "HERD", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	drawTextAt(scr, cx, hdrY, max(0, innerX+innerW-3-cx), " "+strconv.Itoa(liveCount), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	if !a.isMobile() {
		chevX := innerX + innerW - 3
		drawTextAt(scr, chevX, hdrY, 3, foldChevron(p.herdFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
		hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) {
			p.herdFolded = !p.herdFolded
			a.loop.markFrameDirty()
		})
	}
}

func herdGroupCategoryIcon(iconStyle, groupKey string, rowBg uvColor, th *themeTokens, pal *ship.Palette) (glyph string, fg uvColor) {
	if iconStyle == iconStyleOff {
		return "", pal.Subtext
	}
	nerd := iconStyle == iconStyleNerd
	switch groupKey {
	case groupKeyPinned:
		if nerd {
			return "\uf005 ", th.YellowOnSubtle
		}
		return "★ ", th.YellowOnSubtle
	case groupKeyAgents:
		accentFg := ensureContrast(pal.Accent, rowBg, pal.Text, contrastInk(rowBg), minMutedContrast)
		if nerd {
			return "\uf135 ", accentFg
		}
		return "◈ ", accentFg
	default:
		if nerd {
			return "\uf120 ", th.GreenOnSubtle
		}
		return "❯ ", th.GreenOnSubtle
	}
}

func drawLipglossText(scr uv.Screen, x, y, maxW int, text string, st *lipgloss.Style) int {
	uvSt := uv.Style{Fg: st.GetForeground(), Bg: st.GetBackground()}
	if st.GetBold() {
		uvSt.Attrs |= uv.AttrBold
	}
	return drawTextAt(scr, x, y, maxW, text, uvSt)
}

func (p *panelState) drawHerdGroupRow(scr uv.Screen, d herdRowDraw, hits *HitMap) {
	a := p.app
	r := d.row
	isGroupActive := r.collapsed && r.hasActive && !d.isCursor
	rowBg := a.theme.RailBg
	switch {
	case d.isCursor:
		rowBg = a.theme.CursorRowBg
	case isGroupActive:
		rowBg = a.theme.ActiveRowBg
	}
	fillRect(scr, uv.Rect(d.x, d.y, d.w, 1), uv.Style{Bg: rowBg})
	chev, chevFg := "▾ ", uvColor(a.pal.Subtext)
	if r.collapsed {
		chev = "▸ "
	}
	switch {
	case d.isCursor:
		chevFg = a.theme.FocusOnCursor
	case isGroupActive:
		chevFg = a.theme.ActiveMuted
	}
	cx := d.x + 1
	cx += drawTextAt(scr, cx, d.y, max(0, d.x+d.w-cx), chev, uv.Style{Fg: chevFg, Bg: rowBg})
	if icon, iconFg := herdGroupCategoryIcon(a.cfg.IconStyle, r.groupKey, rowBg, &a.theme, &a.pal); icon != "" && cx < d.x+d.w-2 {
		cx += drawTextAt(scr, cx, d.y, max(0, d.x+d.w-cx), icon, uv.Style{Fg: iconFg, Bg: rowBg})
	}

	titleFg := a.pal.Text
	if d.isCursor {
		titleFg = cursorTextFg(titleFg, rowBg)
	} else if r.collapsed && !isGroupActive {
		titleFg = a.pal.Subtext
	}
	countFg := herdMutedFg(&a.theme, isGroupActive, d.isCursor, false)
	alertStr, rightW := herdGroupAlertRight(r)
	drawHerdGroupTitleAndCount(scr, uv.Rect(cx, d.y, max(0, d.x+d.w-cx-rightW), 1), r, titleFg, countFg, rowBg)
	drawHerdGroupRightBadge(scr, &a.theme, &herdBadgeDraw{
		maxX:     d.x + d.w,
		y:        d.y,
		rowBg:    rowBg,
		alertStr: alertStr,
		rightW:   rightW,
	})

	p.registerHerdGroupHits(&d, hits)
}

func (p *panelState) registerHerdGroupHits(d *herdRowDraw, hits *HitMap) {
	a := p.app
	r := d.row
	gk, key, idx := r.groupKey, r.key, d.idx
	if gk == groupKeyAgents {
		chevW := min(3, d.w)
		hits.OnClick(uv.Rect(d.x, d.y, chevW, 1), func(_, _ int) {
			p.herdCursorKey = key
			p.clickSidebarItem(panelHerd, idx)
			p.herdGroupCollapsed[gk] = !p.herdGroupCollapsed[gk]
			a.loop.markFrameDirty()
		})
		if d.w > chevW {
			hits.OnClick(uv.Rect(d.x+chevW, d.y, d.w-chevW, 1), func(_, _ int) {
				p.herdCursorKey = key
				a.input.openBoardModal()
				a.loop.markFrameDirty()
			})
		}
		return
	}
	hits.OnClick(uv.Rect(d.x, d.y, d.w, 1), func(_, _ int) {
		p.herdCursorKey = key
		p.clickSidebarItem(panelHerd, idx)
		p.herdGroupCollapsed[gk] = !p.herdGroupCollapsed[gk]
		a.loop.markFrameDirty()
	})
}

func drawHerdGroupTitleAndCount(scr uv.Screen, span uv.Rectangle, r *herdRow, titleFg, countFg, rowBg uvColor) {
	rem := span.Dx()
	countStr := " (" + strconv.Itoa(r.count) + ")"
	countW := ansi.StringWidth(countStr)
	titleMax := max(1, rem-countW)
	if rem <= countW {
		titleMax = rem
	}
	titleStyle := lipgloss.NewStyle().Foreground(titleFg).Background(rowBg).Bold(true)
	cx := span.Min.X + drawLipglossText(scr, span.Min.X, span.Min.Y, titleMax, truncateText(r.title, titleMax), &titleStyle)
	if avail := max(0, span.Max.X-cx); avail >= countW {
		countStyle := lipgloss.NewStyle().Foreground(countFg).Background(rowBg)
		drawLipglossText(scr, cx, span.Min.Y, avail, countStr, &countStyle)
	}
}

func herdGroupAlertRight(r *herdRow) (alertStr string, rightW int) {
	if r.collapsed && r.blockedCount > 0 {
		alertStr = "! " + strconv.Itoa(r.blockedCount) + " "
		return alertStr, ansi.StringWidth(alertStr)
	}
	return "", 0
}

func drawHerdGroupRightBadge(scr uv.Screen, th *themeTokens, b *herdBadgeDraw) {
	if b.alertStr == "" {
		return
	}
	rx := b.maxX - b.rightW
	alertStyle := lipgloss.NewStyle().Foreground(th.RailRedFg).Background(b.rowBg).Bold(true)
	drawLipglossText(scr, rx, b.y, max(0, b.maxX-rx), b.alertStr, &alertStyle)
}

func herdRowStyle(th *themeTokens, isActive, isCursor, isBlocked bool) (bg uvColor, bold bool) {
	switch {
	case isCursor:
		return th.CursorRowBg, true
	case isActive:
		return th.ActiveRowBg, true
	case isBlocked:
		return th.RailRedSubtle, false
	default:
		return th.RailBg, false
	}
}

func (p *panelState) drawHerdTermRow(scr uv.Screen, d herdRowDraw, hits *HitMap) {
	a := p.app
	r := d.row
	t := &r.term
	ts := t.TriageState()
	isBlocked := t.IsLive() && (ts == triageBlocked || ts == triageError)
	rowBg, bold := herdRowStyle(&a.theme, d.isActive, d.isCursor, isBlocked)
	fg := a.pal.Text
	if d.isCursor {
		fg = cursorTextFg(fg, rowBg)
	}
	rowSt := uv.Style{Fg: fg, Bg: rowBg}
	if bold {
		rowSt.Attrs |= uv.AttrBold
	}
	fillRect(scr, uv.Rect(d.x, d.y, d.w, 1), rowSt)

	treeFg := herdMutedFg(&a.theme, d.isActive, d.isCursor, isBlocked)
	// Start item status icon at x+3 so it aligns vertically under the group header's category icon (x+1 "▾ " + x+3 "★ ").
	cx := p.drawHerdTermLead(scr, uv.Rect(d.x+3, d.y, max(0, d.w-3), 1), r, treeFg, rowSt)
	rightTag, rightFg, rightBold := herdRightTag(t, isBlocked, d.w, &a.theme)
	if (d.isActive || d.isCursor) && !isBlocked && rightFg == a.theme.RailMuted {
		rightFg = treeFg
	}
	rightW := ansi.StringWidth(rightTag)
	nameMax := max(1, d.x+d.w-cx-rightW-1)
	drawTextAt(scr, cx, d.y, nameMax, truncateText(t.DisplayName(), nameMax), rowSt)
	if rightW > 0 {
		rst := uv.Style{Fg: rightFg, Bg: rowBg}
		if rightBold {
			rst.Attrs |= uv.AttrBold
		}
		drawTextAt(scr, d.x+d.w-rightW-1, d.y, rightW, rightTag, rst)
	}
	addr, idx := t.Address, d.idx
	hits.OnClick(uv.Rect(d.x, d.y, d.w, 1), func(_, _ int) {
		p.herdCursorKey = addr
		p.clickSidebarItem(panelHerd, idx)
		if a.isMobile() {
			p.focus = panelNone
		}
		a.focusOrMountTerminal(addr)
		if a.isMobile() {
			a.syncPaneSizes()
		}
	})
}

func herdMutedFg(th *themeTokens, isActive, isCursor, isBlocked bool) uvColor {
	switch {
	case isCursor:
		return th.CursorMuted
	case isActive:
		return th.ActiveMuted
	case isBlocked:
		return th.RailRedFg
	default:
		return th.RailMuted
	}
}

func (p *panelState) drawHerdTermLead(scr uv.Screen, span uv.Rectangle, r *herdRow, treeFg uvColor, rowSt uv.Style) int {
	a := p.app
	t := &r.term
	cx, y, maxX := span.Min.X, span.Min.Y, span.Max.X
	rowBg := rowSt.Bg
	if r.treePrefix != "" && cx < maxX-2 {
		cx += drawTextAt(scr, cx, y, max(0, maxX-cx-2), r.treePrefix, uv.Style{Fg: treeFg, Bg: rowBg})
	}
	glyph, gColor := p.triageGlyphFor(t, true)
	if sameColor(gColor, a.theme.RailMuted) {
		gColor = treeFg
	}
	cx += drawTextAt(scr, cx, y, 2, glyph, uv.Style{Fg: gColor, Bg: rowBg})
	if cx < maxX {
		cx += drawTextAt(scr, cx, y, 1, " ", rowSt)
	}
	icon, brand, _ := detectProgram(t, a.cfg.IconStyle, &a.theme, &a.pal)
	if icon != "" && cx+2 < maxX {
		cx += drawTextAt(scr, cx, y, 2, icon, uv.Style{Fg: brand, Bg: rowBg})
		cx += drawTextAt(scr, cx, y, 1, " ", rowSt)
	}
	if t.IsPinned() && !r.inPinned && cx+2 < maxX {
		cx += drawTextAt(scr, cx, y, 1, "★", uv.Style{Fg: a.pal.Yellow, Bg: rowBg})
	}
	return cx
}

func herdRightTag(t *ship.Terminal, isBlocked bool, rowW int, th *themeTokens) (tag string, fg uvColor, bold bool) {
	if isBlocked && rowW >= 20 {
		return " wait", th.RailRedFg, true
	}
	if t.IsLive() && t.TriageState() == triageWorking && t.Status != nil && t.Status.Progress != nil && rowW >= 18 {
		return " " + strconv.Itoa(int(*t.Status.Progress)) + "%", th.BlueOnSubtle, false
	}
	if rowW >= 18 {
		_, localID := ship.SplitAddr(t.Address)
		if localID != "" && localID != t.DisplayName() {
			return " " + localID, th.RailMuted, false
		}
	}
	return "", th.RailMuted, false
}

func (p *panelState) triageGlyphFor(t *ship.Terminal, onRail bool) (glyph string, clr uvColor) {
	a := p.app
	muted := a.theme.CanvasMuted
	red := a.theme.RedOnSubtle
	if onRail {
		muted = a.theme.RailMuted
		red = a.theme.RailRedFg
	}
	if !t.IsLive() {
		return "×", muted
	}
	if t.IsLost() {
		return "?", a.theme.YellowOnSubtle
	}
	switch t.TriageState() {
	case triageBlocked, triageError:
		return "!", red
	case triageDone:
		return "●", a.theme.GreenOnSubtle
	case triageWorking:
		frame := spinnerFrames[0]
		if a.cfg.AnimateSpinner {
			frame = spinnerFrames[p.spinnerFrame%len(spinnerFrames)]
		}
		return frame, a.theme.BlueOnSubtle
	default:
		return "○", muted
	}
}

func (p *panelState) sortedHerdTerminals() []ship.Terminal {
	a := p.app
	mountedAll, _ := a.sync.mountedAddrSets()
	raw := a.session.Terminals()
	terms := make([]ship.Terminal, 0, len(raw))
	for i := range raw {
		if !raw[i].IsLive() && !mountedAll[raw[i].Address] {
			continue
		}
		terms = append(terms, raw[i])
	}
	sort.SliceStable(terms, func(i, j int) bool {
		ri := herdPriority(&terms[i])
		rj := herdPriority(&terms[j])
		if ri != rj {
			return ri < rj
		}
		if terms[i].IsPinned() != terms[j].IsPinned() {
			return terms[i].IsPinned()
		}
		return terms[i].Address < terms[j].Address
	})
	return terms
}

func herdPriority(t *ship.Terminal) int {
	if !t.IsLive() {
		return 60
	}
	if t.IsLost() {
		return 40
	}
	pinBoost := 0
	if t.IsPinned() {
		pinBoost = -1
	}
	switch t.TriageState() {
	case triageBlocked, triageError:
		return 10 + pinBoost
	case triageDone:
		return 20 + pinBoost
	case triageWorking:
		return 30 + pinBoost
	default:
		return 50 + pinBoost
	}
}
