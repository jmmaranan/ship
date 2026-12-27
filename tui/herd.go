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

func (a *App) buildHerdRows() []herdRow {
	terms := a.sortedHerdTerminals()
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
	activeAddr := a.activeTerminalAddr()
	rows := make([]herdRow, 0, len(terms)+3)
	for _, g := range groups {
		if len(g.items) == 0 {
			continue
		}
		collapsed := a.herdGroupCollapsed[g.key]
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

func (a *App) drawHerdBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	hits.OnClick(box, func(_, _ int) {
		a.focusPanelSyncActive(panelHerd)
		a.markFrameDirty()
	})
	focused := a.panelFocus == panelHerd
	borderFg := a.theme.Hairline
	if focused {
		borderFg = a.pal.Focus
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})

	rows := a.buildHerdRows()
	a.drawHerdHeader(scr, box, countLiveTerminals(a.sortedHerdTerminals()), focused, hits)
	if a.herdFolded || box.Dy() < 5 {
		return
	}
	drawBoxDivider(scr, box, box.Min.Y+2, borderSt)
	innerX, y, innerW, visible := panelContentRect(box, a.height < 20)
	if visible <= 0 {
		return
	}
	activeAddr := a.activeTerminalAddr()
	cur := a.syncHerdCursor(rows)
	activeIdx := herdActiveRowIndex(rows, activeAddr)
	syncListScroll(&a.herdScroll, &a.herdScrollManual, &a.syncHerdScroll, &a.lastHerdActive, activeAddr, activeIdx, cur, len(rows), visible, focused)
	start, itemRows, more := drawerListWindow(&a.herdScroll, len(rows), visible)
	for i := start; i < len(rows) && i < start+itemRows; i++ {
		r := &rows[i]
		isCur := focused && i == cur
		if r.isGroup {
			a.drawHerdGroupRow(scr, innerX, y, innerW, i, r, isCur, hits)
		} else {
			a.drawHerdTermRow(scr, innerX, y, innerW, i, r, r.term.Address == activeAddr, isCur, hits)
		}
		y++
	}
	if more > 0 {
		drawTextAt(scr, innerX+1, y, max(1, innerW-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, innerW-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	hits.OnWheel(box, func(_, _, delta int) {
		a.herdScrollManual = true
		a.herdScroll = clampScroll(a.herdScroll-wheelScrollDelta(delta, visible), len(rows), visible)
		a.markFrameDirty()
	})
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

func (a *App) drawHerdHeader(scr uv.Screen, box uv.Rectangle, liveCount int, focused bool, hits *HitMap) {
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1
	hdrFg := a.pal.Text
	if focused {
		hdrFg = a.pal.Focus
	}
	cx := innerX + 1
	cx += drawTextAt(scr, cx, hdrY, max(1, innerW-6), "HERD", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	drawTextAt(scr, cx, hdrY, max(0, innerX+innerW-3-cx), " "+strconv.Itoa(liveCount), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	chevX := innerX + innerW - 3
	drawTextAt(scr, chevX, hdrY, 3, foldChevron(a.herdFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
	hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) {
		a.herdFolded = !a.herdFolded
		a.markFrameDirty()
	})
}

func (a *App) herdGroupCategoryIcon(groupKey string, rowBg uvColor) (glyph string, fg uvColor) {
	if a.cfg.IconStyle == iconStyleOff {
		return "", a.pal.Subtext
	}
	nerd := a.cfg.IconStyle == iconStyleNerd
	switch groupKey {
	case groupKeyPinned:
		if nerd {
			return "\uf005 ", a.theme.YellowOnSubtle
		}
		return "★ ", a.theme.YellowOnSubtle
	case groupKeyAgents:
		accentFg := ensureContrast(a.pal.Accent, rowBg, a.pal.Text, contrastInk(rowBg), minMutedContrast)
		if nerd {
			return "\uf135 ", accentFg
		}
		return "◈ ", accentFg
	default:
		if nerd {
			return "\uf120 ", a.theme.GreenOnSubtle
		}
		return "❯ ", a.theme.GreenOnSubtle
	}
}

func drawLipglossText(scr uv.Screen, x, y, maxW int, text string, st *lipgloss.Style) int {
	uvSt := uv.Style{Fg: st.GetForeground(), Bg: st.GetBackground()}
	if st.GetBold() {
		uvSt.Attrs |= uv.AttrBold
	}
	return drawTextAt(scr, x, y, maxW, text, uvSt)
}

func (a *App) drawHerdGroupRow(scr uv.Screen, x, y, w, idx int, r *herdRow, isCursor bool, hits *HitMap) {
	isGroupActive := r.collapsed && r.hasActive && !isCursor
	rowBg := a.theme.RailBg
	switch {
	case isCursor:
		rowBg = a.theme.CursorRowBg
	case isGroupActive:
		rowBg = a.theme.ActiveRowBg
	}
	fillRect(scr, uv.Rect(x, y, w, 1), uv.Style{Bg: rowBg})
	chev, chevFg := "▾ ", uvColor(a.pal.Subtext)
	if r.collapsed {
		chev = "▸ "
	}
	switch {
	case isCursor:
		chevFg = a.theme.FocusOnCursor
	case isGroupActive:
		chevFg = a.theme.ActiveMuted
	}
	cx := x + 1
	cx += drawTextAt(scr, cx, y, max(0, x+w-cx), chev, uv.Style{Fg: chevFg, Bg: rowBg})
	if icon, iconFg := a.herdGroupCategoryIcon(r.groupKey, rowBg); icon != "" && cx < x+w-2 {
		cx += drawTextAt(scr, cx, y, max(0, x+w-cx), icon, uv.Style{Fg: iconFg, Bg: rowBg})
	}

	titleFg := a.pal.Text
	if r.collapsed && !isCursor && !isGroupActive {
		titleFg = a.pal.Subtext
	}
	titleStyle := lipgloss.NewStyle().Foreground(titleFg).Background(rowBg).Bold(true)
	alertStr, countStr, rightW := herdGroupRightStrings(r)
	titleMax := max(1, x+w-cx-rightW)
	cx += drawLipglossText(scr, cx, y, titleMax, truncateText(r.title, titleMax), &titleStyle)
	a.drawHerdGroupRightBadge(scr, cx, x+w, y, rowBg, isCursor, isGroupActive, alertStr, countStr, rightW)

	gk, key := r.groupKey, r.key
	hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
		a.herdCursorKey = key
		a.clickSidebarItem(panelHerd, idx)
		a.herdGroupCollapsed[gk] = !a.herdGroupCollapsed[gk]
		a.markFrameDirty()
	})
}

func herdGroupRightStrings(r *herdRow) (alertStr, countStr string, rightW int) {
	countStr = " " + strconv.Itoa(r.count) + " "
	if r.collapsed && r.blockedCount > 0 {
		alertStr = "! " + strconv.Itoa(r.blockedCount) + " "
	}
	return alertStr, countStr, ansi.StringWidth(alertStr) + ansi.StringWidth(countStr)
}

func (a *App) drawHerdGroupRightBadge(scr uv.Screen, cx, maxX, y int, rowBg uvColor, isCursor, isGroupActive bool, alertStr, countStr string, rightW int) {
	rightX := maxX - rightW
	if ruleStart := cx + 1; ruleStart < rightX-1 {
		ruleLen := rightX - 1 - ruleStart
		drawTextAt(scr, ruleStart, y, ruleLen, repeatChar('─', ruleLen), uv.Style{Fg: a.theme.Hairline, Bg: rowBg})
	}
	rx := rightX
	if alertStr != "" {
		alertStyle := lipgloss.NewStyle().Foreground(a.theme.RailRedFg).Background(rowBg).Bold(true)
		rx += drawLipglossText(scr, rx, y, max(0, maxX-rx), alertStr, &alertStyle)
	}
	countFg := a.theme.RailMuted
	switch {
	case isCursor:
		countFg = a.theme.CursorMuted
	case isGroupActive:
		countFg = a.theme.ActiveMuted
	}
	countStyle := lipgloss.NewStyle().Foreground(countFg).Background(rowBg)
	drawLipglossText(scr, rx, y, max(0, maxX-rx), countStr, &countStyle)
}

func (a *App) herdRowStyle(isActive, isCursor, isBlocked bool) (bg uvColor, bold bool) {
	switch {
	case isCursor:
		return a.theme.CursorRowBg, true
	case isActive:
		return a.theme.ActiveRowBg, true
	case isBlocked:
		return a.theme.RailRedSubtle, false
	default:
		return a.theme.RailBg, false
	}
}

func (a *App) drawHerdTermRow(scr uv.Screen, x, y, w, idx int, r *herdRow, isActive, isCursor bool, hits *HitMap) {
	t := &r.term
	ts := t.TriageState()
	isBlocked := t.IsLive() && (ts == triageBlocked || ts == triageError)
	rowBg, bold := a.herdRowStyle(isActive, isCursor, isBlocked)
	rowSt := uv.Style{Fg: a.pal.Text, Bg: rowBg}
	if bold {
		rowSt.Attrs |= uv.AttrBold
	}
	fillRect(scr, uv.Rect(x, y, w, 1), rowSt)

	treeFg := a.herdMutedFg(isActive, isCursor, isBlocked)
	// Start item status icon at x+3 so it aligns vertically under the group header's category icon (x+1 "▾ " + x+3 "★ ").
	cx := a.drawHerdTermLead(scr, x+3, y, x+w, r, rowBg, treeFg, rowSt)
	rightTag, rightFg, rightBold := herdRightTag(t, isBlocked, w, &a.theme)
	if (isActive || isCursor) && !isBlocked && rightFg == a.theme.RailMuted {
		rightFg = treeFg
	}
	rightW := ansi.StringWidth(rightTag)
	nameMax := max(1, x+w-cx-rightW-1)
	drawTextAt(scr, cx, y, nameMax, truncateText(t.DisplayName(), nameMax), rowSt)
	if rightW > 0 {
		rst := uv.Style{Fg: rightFg, Bg: rowBg}
		if rightBold {
			rst.Attrs |= uv.AttrBold
		}
		drawTextAt(scr, x+w-rightW-1, y, rightW, rightTag, rst)
	}
	addr := t.Address
	hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
		a.herdCursorKey = addr
		a.clickSidebarItem(panelHerd, idx)
		a.focusOrMountTerminal(addr)
	})
}

func (a *App) herdMutedFg(isActive, isCursor, isBlocked bool) uvColor {
	switch {
	case isCursor:
		return a.theme.CursorMuted
	case isActive:
		return a.theme.ActiveMuted
	case isBlocked:
		return a.theme.RailRedFg
	default:
		return a.theme.RailMuted
	}
}

func (a *App) drawHerdTermLead(scr uv.Screen, cx, y, maxX int, r *herdRow, rowBg, treeFg uvColor, rowSt uv.Style) int {
	t := &r.term
	if r.treePrefix != "" && cx < maxX-2 {
		cx += drawTextAt(scr, cx, y, max(0, maxX-cx-2), r.treePrefix, uv.Style{Fg: treeFg, Bg: rowBg})
	}
	glyph, gColor := a.triageGlyphFor(t, true)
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

func (a *App) triageGlyphFor(t *ship.Terminal, onRail bool) (glyph string, clr uvColor) {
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
			frame = spinnerFrames[a.spinnerFrame%len(spinnerFrames)]
		}
		return frame, a.theme.BlueOnSubtle
	default:
		return "○", muted
	}
}

func (a *App) sortedHerdTerminals() []ship.Terminal {
	mountedAll, _ := a.mountedAddrSets()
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
