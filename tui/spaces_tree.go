package tui

import (
	"slices"
	"strconv"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	spacesGrpPinned = "pinned"
	spacesGrpOthers = "others"
	spacesGrpPrefix = "grp:"
)

type spacesRowKind uint8

const (
	spacesRowGroup spacesRowKind = iota
	spacesRowSpace
	spacesRowTab
	spacesRowPane
)

type spacesRow struct {
	key       string
	parentKey string
	kind      spacesRowKind
	depth     int
	groupKey  string
	machine   string
	spaceID   string
	tabID     string
	nodeID    string
	addr      string
	label     string
	count     int
	collapsed bool
	expanded  bool
	isActive  bool
	working   bool
}

type spacesRowDraw struct {
	x, y, w, idx int
	row          *spacesRow
	isCursor     bool
}

type spacesTreeState struct {
	app            *App
	cursorKey      string
	groupCollapsed map[string]bool
	spaceExpanded  map[string]bool
	tabExpanded    map[string]bool
}

func newSpacesTreeState(app *App) spacesTreeState {
	return spacesTreeState{
		app:            app,
		groupCollapsed: make(map[string]bool),
		spaceExpanded:  make(map[string]bool),
		tabExpanded:    make(map[string]bool),
	}
}

func spacesGroupKey(groupKey string) string {
	return spacesGrpPrefix + groupKey
}

func spacesSpaceKey(machine, spaceID string) string {
	return "sp:" + machine + "\x00" + spaceID
}

func spacesTabKey(machine, spaceID, tabID string) string {
	return "tb:" + machine + "\x00" + spaceID + "\x00" + tabID
}

func spacesPaneKey(machine, spaceID, tabID, nodeID string) string {
	return "nd:" + machine + "\x00" + spaceID + "\x00" + tabID + "\x00" + nodeID
}

func (s *spacesTreeState) buildRows(items []sidebarSpaceItem) []spacesRow {
	if len(items) == 0 {
		return nil
	}
	var pinned, others []sidebarSpaceItem
	for i := range items {
		if items[i].space.Pinned {
			pinned = append(pinned, items[i])
		} else {
			others = append(others, items[i])
		}
	}
	activeM, activeS, activeT, activeN := s.app.session.ActiveCursor()
	cur := activeSpaceCursor{m: activeM, sp: activeS, tb: activeT, nd: activeN}
	if len(pinned) == 0 {
		rows := make([]spacesRow, 0, len(others))
		for i := range others {
			s.appendSpaceRows(&rows, &others[i], "", 0, cur)
		}
		return rows
	}
	rows := make([]spacesRow, 0, len(items)+2)
	s.appendGroupRows(&rows, spacesGrpPinned, "PINNED", pinned, cur)
	if len(others) > 0 {
		s.appendGroupRows(&rows, spacesGrpOthers, "OTHERS", others, cur)
	}
	return rows
}

type activeSpaceCursor struct {
	m, sp, tb, nd string
}

func (s *spacesTreeState) appendGroupRows(rows *[]spacesRow, grpKey, title string, items []sidebarSpaceItem, cur activeSpaceCursor) {
	key := spacesGroupKey(grpKey)
	collapsed := s.groupCollapsed[grpKey]
	hasActive := false
	for i := range items {
		if items[i].machine == cur.m && items[i].space.ID == cur.sp {
			hasActive = true
			break
		}
	}
	*rows = append(*rows, spacesRow{
		key:       key,
		kind:      spacesRowGroup,
		depth:     0,
		groupKey:  grpKey,
		label:     title,
		count:     len(items),
		collapsed: collapsed,
		isActive:  collapsed && hasActive,
	})
	if collapsed {
		return
	}
	for i := range items {
		s.appendSpaceRows(rows, &items[i], key, 1, cur)
	}
}

func (s *spacesTreeState) appendSpaceRows(rows *[]spacesRow, it *sidebarSpaceItem, parentKey string, depth int, cur activeSpaceCursor) {
	spKey := spacesSpaceKey(it.machine, it.space.ID)
	expanded := s.spaceExpanded[spKey]
	hasActiveSp := it.machine == cur.m && it.space.ID == cur.sp
	label := it.space.Name
	if it.machine != "" {
		label = "◦ " + label
	}
	*rows = append(*rows, spacesRow{
		key:       spKey,
		parentKey: parentKey,
		kind:      spacesRowSpace,
		depth:     depth,
		machine:   it.machine,
		spaceID:   it.space.ID,
		label:     label,
		count:     len(it.space.Tabs),
		expanded:  expanded,
		isActive:  hasActiveSp && !expanded,
		working:   spaceHasWorkingAgent(s.app.session, it.machine, &it.space),
	})
	if !expanded {
		return
	}
	for ti := range it.space.Tabs {
		tb := &it.space.Tabs[ti]
		s.appendTabRows(rows, it.machine, it.space.ID, spKey, depth+1, ti, tb, cur)
	}
}

//nolint:revive // argument-limit: internal tree builder helper
func (s *spacesTreeState) appendTabRows(
	rows *[]spacesRow,
	machine, spaceID, spKey string,
	depth, tabIdx int,
	tb *ship.Tab,
	cur activeSpaceCursor,
) {
	tbKey := spacesTabKey(machine, spaceID, tb.ID)
	expanded := s.tabExpanded[tbKey]
	var leaves []ship.TilePlacement
	collectLeafTiles(tb.Root, machine, &leaves)
	hasActiveTb := machine == cur.m && spaceID == cur.sp && tb.ID == cur.tb
	tabName := s.app.comp.resolvedTabName(machine, tb, strconv.Itoa(tabIdx+1))
	*rows = append(*rows, spacesRow{
		key:       tbKey,
		parentKey: spKey,
		kind:      spacesRowTab,
		depth:     depth,
		machine:   machine,
		spaceID:   spaceID,
		tabID:     tb.ID,
		label:     tabName,
		count:     len(leaves),
		expanded:  expanded,
		isActive:  hasActiveTb && !expanded,
		working:   tabHasWorkingAgent(s.app.session, machine, tb),
	})
	if !expanded {
		return
	}
	for li := range leaves {
		leaf := &leaves[li]
		*rows = append(*rows, spacesRow{
			key:       spacesPaneKey(machine, spaceID, tb.ID, leaf.NodeID),
			parentKey: tbKey,
			kind:      spacesRowPane,
			depth:     depth + 1,
			machine:   machine,
			spaceID:   spaceID,
			tabID:     tb.ID,
			nodeID:    leaf.NodeID,
			addr:      leaf.TerminalAddr,
			isActive:  hasActiveTb && leaf.NodeID == cur.nd,
		})
	}
}

func (s *spacesTreeState) syncCursor(rows []spacesRow) int {
	p := &s.app.panels
	if len(rows) == 0 {
		p.cursor[panelSpaces] = 0
		s.cursorKey = ""
		return 0
	}
	if idx, key, ok := s.findRowByKey(rows, s.cursorKey); ok {
		p.cursor[panelSpaces] = idx
		s.cursorKey = key
		return idx
	}
	cur := max(0, min(p.cursor[panelSpaces], len(rows)-1))
	p.cursor[panelSpaces] = cur
	s.cursorKey = rows[cur].key
	return cur
}

func (s *spacesTreeState) findRowByKey(rows []spacesRow, key string) (idx int, resolved string, ok bool) {
	if key == "" {
		return 0, "", false
	}
	if i := indexSpacesRowKey(rows, key); i >= 0 {
		return i, key, true
	}
	pk, parsed := parseSpacesKey(key)
	if !parsed {
		return 0, "", false
	}
	candidates := s.ancestorKeysFor(pk)
	for _, ck := range candidates {
		if i := indexSpacesRowKey(rows, ck); i >= 0 {
			return i, ck, true
		}
	}
	return 0, "", false
}

func indexSpacesRowKey(rows []spacesRow, key string) int {
	return slices.IndexFunc(rows, func(r spacesRow) bool { return r.key == key })
}

func (s *spacesTreeState) ancestorKeysFor(pk parsedSpacesKey) []string {
	var keys []string
	if pk.kind == spacesRowPane {
		keys = append(keys, spacesTabKey(pk.machine, pk.spaceID, pk.tabID))
	}
	keys = append(keys, spacesSpaceKey(pk.machine, pk.spaceID))
	if md, hasDoc := s.app.session.Doc(pk.machine); hasDoc {
		if sp := findSpaceByID(md.Doc.Spaces, pk.spaceID); sp != nil {
			gk := spacesGrpOthers
			if sp.Pinned {
				gk = spacesGrpPinned
			}
			keys = append(keys, spacesGroupKey(gk))
		}
	}
	return keys
}

type parsedSpacesKey struct {
	machine string
	spaceID string
	tabID   string
	kind    spacesRowKind
}

func parseSpacesKey(key string) (parsedSpacesKey, bool) {
	switch {
	case len(key) > 3 && key[:3] == "nd:":
		parts := splitNul(key[3:], 4)
		if len(parts) == 4 {
			return parsedSpacesKey{machine: parts[0], spaceID: parts[1], tabID: parts[2], kind: spacesRowPane}, true
		}
	case len(key) > 3 && key[:3] == "tb:":
		parts := splitNul(key[3:], 3)
		if len(parts) == 3 {
			return parsedSpacesKey{machine: parts[0], spaceID: parts[1], tabID: parts[2], kind: spacesRowTab}, true
		}
	case len(key) > 3 && key[:3] == "sp:":
		parts := splitNul(key[3:], 2)
		if len(parts) == 2 {
			return parsedSpacesKey{machine: parts[0], spaceID: parts[1], kind: spacesRowSpace}, true
		}
	}
	return parsedSpacesKey{}, false
}

func splitNul(s string, maxParts int) []string {
	out := make([]string, 0, maxParts)
	start := 0
	for i := range len(s) {
		if s[i] == 0 {
			out = append(out, s[start:i])
			start = i + 1
			if len(out) == maxParts-1 {
				break
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func (s *spacesTreeState) initCursorToActive() {
	p := &s.app.panels
	rows := s.buildRows(p.sidebarSpacesList())
	if idx := slices.IndexFunc(rows, func(r spacesRow) bool { return r.isActive }); idx >= 0 {
		p.cursor[panelSpaces] = idx
		s.cursorKey = rows[idx].key
		p.spacesScroll.syncNext = true
		return
	}
	s.syncCursor(rows)
	p.spacesScroll.syncNext = true
}

func (s *spacesTreeState) setCursor(rows []spacesRow, idx int) {
	p := &s.app.panels
	if len(rows) == 0 {
		p.cursor[panelSpaces] = 0
		s.cursorKey = ""
		return
	}
	cur := max(0, min(idx, len(rows)-1))
	p.cursor[panelSpaces] = cur
	s.cursorKey = rows[cur].key
	p.spacesScroll.syncNext = true
}

func (s *spacesTreeState) drawBox(scr uv.Screen, box uv.Rectangle, items []sidebarSpaceItem, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	a := s.app
	p := &a.panels
	hits.OnClick(box, func(_, _ int) { p.focusPanelSyncActive(panelSpaces); a.loop.markFrameDirty() })
	focused, borderFg := p.focus == panelSpaces, a.theme.Hairline
	if focused {
		borderFg = a.pal.Focus
	}
	drawStyledBox(scr, box, a.cfg.BorderStyle, uv.Style{Fg: borderFg, Bg: a.theme.RailBg}, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	activeM, activeS, activeT, activeN := a.session.ActiveCursor()
	p.drawSpacesHeader(scr, box, items, activeSpaceName(items, activeM, activeS), focused, hits)
	if (!a.isMobile() && p.spacesFolded) || box.Dy() < 4 {
		return
	}
	innerX, y, innerW, visible := panelContentRect(box, a.comp.height < 20)
	if visible <= 0 {
		return
	}
	rows := s.buildRows(items)
	cur := s.syncCursor(rows)
	activeIdx := slices.IndexFunc(rows, func(r spacesRow) bool { return r.isActive })
	isGrp := func(i int) bool { return rows[i].kind == spacesRowGroup }
	p.spacesScroll.syncWithSpacers(listScrollSync{
		activeKey: activeM + "/" + activeS + "/" + activeT + "/" + activeN,
		activeIdx: activeIdx, cursor: cur, total: len(rows), visible: visible, focused: focused,
	}, isGrp)
	maxStart := panelMaxStart(len(rows), visible, isGrp)
	content, vbar := splitSurfaceVScrollRect(uv.Rect(innerX, y, innerW, visible), maxStart > 0, 8)
	rowW := content.Dx()
	start, budget, more := panelVisualWindow(&p.spacesScroll, len(rows), visible, isGrp)
	for i, endY := start, y+budget; i < len(rows) && y < endY; i++ {
		if i > start && isGrp(i) {
			if y+1 >= endY {
				break
			}
			p.drawSidebarSpacer(scr, innerX, y, rowW, hits)
			y++
		}
		s.drawRow(scr, spacesRowDraw{x: innerX, y: y, w: rowW, idx: i, row: &rows[i], isCursor: focused && i == cur}, hits)
		y++
	}
	if more > 0 {
		drawTextAt(scr, innerX+1, y, max(1, rowW-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, rowW-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	drawPanelListVScroll(scr, hits, &panelVScrollOpts{
		wheelBox: box, bar: vbar, scroll: &p.spacesScroll, maxStart: maxStart, visible: visible,
		markManual: true, pal: &a.pal, th: &a.theme, onRedraw: a.loop.markFrameDirty,
		onWheel: func(delta int) { p.spacesScroll.wheelWithSpacers(delta, len(rows), visible, isGrp) },
	})
}

func (s *spacesTreeState) drawRow(scr uv.Screen, d spacesRowDraw, hits *HitMap) {
	switch d.row.kind {
	case spacesRowGroup:
		s.drawGroupRow(scr, d, hits)
	case spacesRowSpace:
		s.drawSpaceRow(scr, d, hits)
	case spacesRowTab:
		s.drawTabRow(scr, d, hits)
	case spacesRowPane:
		s.drawPaneRow(scr, d, hits)
	}
}

func (s *spacesTreeState) spacesRowStyle(isActive, isCursor bool) (bg, fg, muted uvColor, bold bool) {
	a := s.app
	bg, fg, muted = a.theme.RailBg, a.pal.Subtext, a.theme.RailMuted
	if isActive {
		bg, fg, muted, bold = a.theme.ActiveRowBg, a.pal.Text, a.theme.ActiveMuted, true
	}
	if isCursor {
		bg, fg, muted, bold = a.theme.CursorRowBg, cursorTextFg(a.pal.Text, a.theme.CursorRowBg), a.theme.CursorMuted, true
	}
	return bg, fg, muted, bold
}

func (s *spacesTreeState) drawGroupRow(scr uv.Screen, d spacesRowDraw, hits *HitMap) {
	a := s.app
	r := d.row
	rowBg, _, countFg, _ := s.spacesRowStyle(r.isActive, d.isCursor)
	fillRect(scr, uv.Rect(d.x, d.y, d.w, 1), uv.Style{Bg: rowBg})

	chev, chevFg := "▾ ", uvColor(a.pal.Subtext)
	if r.collapsed {
		chev = "▸ "
	}
	switch {
	case d.isCursor:
		chevFg = a.theme.FocusOnCursor
	case r.isActive:
		chevFg = a.theme.ActiveMuted
	}
	cx := d.x + 1
	cx += drawTextAt(scr, cx, d.y, max(0, d.x+d.w-cx), chev, uv.Style{Fg: chevFg, Bg: rowBg})
	if r.groupKey == spacesGrpPinned && a.cfg.IconStyle != iconStyleOff && cx < d.x+d.w-2 {
		star := "★ "
		if a.cfg.IconStyle == iconStyleNerd {
			star = "\uf005 "
		}
		cx += drawTextAt(scr, cx, d.y, max(0, d.x+d.w-cx), star, uv.Style{Fg: a.theme.YellowOnSubtle, Bg: rowBg})
	}
	titleFg := a.pal.Text
	if r.collapsed && !d.isCursor && !r.isActive {
		titleFg = a.pal.Subtext
	}
	countStr := " (" + strconv.Itoa(r.count) + ")"
	countW := ansi.StringWidth(countStr)
	rem := max(0, d.x+d.w-cx)
	titleMax := max(1, rem-countW)
	if rem <= countW {
		titleMax = rem
	}
	titleStyle := lipgloss.NewStyle().Foreground(titleFg).Background(rowBg).Bold(true)
	cx += drawLipglossText(scr, cx, d.y, titleMax, truncateText(r.label, titleMax), &titleStyle)
	if avail := max(0, d.x+d.w-cx); avail >= countW {
		countStyle := lipgloss.NewStyle().Foreground(countFg).Background(rowBg)
		drawLipglossText(scr, cx, d.y, avail, countStr, &countStyle)
	}

	gk, key, idx := r.groupKey, r.key, d.idx
	hits.OnClick(uv.Rect(d.x, d.y, d.w, 1), func(_, _ int) {
		s.cursorKey = key
		a.panels.clickSidebarItem(panelSpaces, idx)
		s.groupCollapsed[gk] = !s.groupCollapsed[gk]
		a.loop.markFrameDirty()
	})
}

func (s *spacesTreeState) drawSpaceRow(scr uv.Screen, d spacesRowDraw, hits *HitMap) {
	a := s.app
	r := d.row
	rowBg, rowFg, countFg, bold := s.spacesRowStyle(r.isActive, d.isCursor)
	rowSt := uv.Style{Fg: rowFg, Bg: rowBg}
	if bold {
		rowSt.Attrs |= uv.AttrBold
	}
	fillRect(scr, uv.Rect(d.x, d.y, d.w, 1), rowSt)

	chevX := d.x + 1 + r.depth*2
	chev, chevFg := "▸ ", countFg
	if r.expanded {
		chev = "▾ "
	}
	if d.isCursor {
		chevFg = a.theme.FocusOnCursor
	}
	rightW := drawWorkingCountRight(scr, s, &workingCountOpts{
		rect: uv.Rect(d.x, d.y, d.w, 1), count: r.count, showCount: true,
		working: r.working, labelStartX: chevX + 2, rowBg: rowBg, countFg: countFg,
	})
	cx := chevX + drawTextAt(scr, chevX, d.y, max(0, d.x+d.w-rightW-chevX), chev, uv.Style{Fg: chevFg, Bg: rowBg})
	labelMax := max(1, d.x+d.w-rightW-cx)
	drawTextAt(scr, cx, d.y, labelMax, truncateText(r.label, labelMax), rowSt)

	rc, idx := *r, d.idx
	hits.OnClick(uv.Rect(d.x, d.y, d.w, 1), func(_, _ int) {
		s.cursorKey = rc.key
		a.panels.clickSidebarItem(panelSpaces, idx)
		s.activateRow(&rc, a.isMobile())
	})
	chevEnd := min(cx, d.x+d.w-rightW)
	if chevEnd > chevX {
		hits.OnClick(uv.Rect(chevX, d.y, chevEnd-chevX, 1), func(_, _ int) {
			s.cursorKey = rc.key
			a.panels.clickSidebarItem(panelSpaces, idx)
			s.spaceExpanded[rc.key] = !s.spaceExpanded[rc.key]
			a.loop.markFrameDirty()
		})
	}
}

func (s *spacesTreeState) drawTabRow(scr uv.Screen, d spacesRowDraw, hits *HitMap) {
	a := s.app
	r := d.row
	rowBg, rowFg, countFg, bold := s.spacesRowStyle(r.isActive, d.isCursor)
	rowSt := uv.Style{Fg: rowFg, Bg: rowBg}
	if bold {
		rowSt.Attrs |= uv.AttrBold
	}
	fillRect(scr, uv.Rect(d.x, d.y, d.w, 1), rowSt)

	chevX := d.x + 1 + r.depth*2
	chev, chevFg := "▸ ", countFg
	if r.expanded {
		chev = "▾ "
	}
	if d.isCursor {
		chevFg = a.theme.FocusOnCursor
	}
	rightW := drawWorkingCountRight(scr, s, &workingCountOpts{
		rect: uv.Rect(d.x, d.y, d.w, 1), count: r.count, showCount: r.count > 1,
		working: r.working, labelStartX: chevX + 2, rowBg: rowBg, countFg: countFg,
	})
	cx := chevX + drawTextAt(scr, chevX, d.y, max(0, d.x+d.w-rightW-chevX), chev, uv.Style{Fg: chevFg, Bg: rowBg})
	labelMax := max(1, d.x+d.w-rightW-cx)
	drawTextAt(scr, cx, d.y, labelMax, truncateText(r.label, labelMax), rowSt)

	rc, idx := *r, d.idx
	hits.OnClick(uv.Rect(d.x, d.y, d.w, 1), func(_, _ int) {
		s.cursorKey = rc.key
		a.panels.clickSidebarItem(panelSpaces, idx)
		s.activateRow(&rc, a.isMobile())
	})
	chevEnd := min(cx, d.x+d.w-rightW)
	if chevEnd > chevX {
		hits.OnClick(uv.Rect(chevX, d.y, chevEnd-chevX, 1), func(_, _ int) {
			s.cursorKey = rc.key
			a.panels.clickSidebarItem(panelSpaces, idx)
			s.tabExpanded[rc.key] = !s.tabExpanded[rc.key]
			a.loop.markFrameDirty()
		})
	}
}

func (s *spacesTreeState) drawPaneRow(scr uv.Screen, d spacesRowDraw, hits *HitMap) {
	a := s.app
	r := d.row
	rowBg, rowFg, mutedFg, bold := s.spacesRowStyle(r.isActive, d.isCursor)
	rowSt := uv.Style{Fg: rowFg, Bg: rowBg}
	if bold {
		rowSt.Attrs |= uv.AttrBold
	}
	fillRect(scr, uv.Rect(d.x, d.y, d.w, 1), rowSt)

	_, localID := ship.SplitAddr(r.addr)
	addrW := 0
	if localID != "" && d.w >= 16 {
		addrStr := " " + localID + " "
		addrW = ansi.StringWidth(addrStr)
		drawTextAt(scr, d.x+d.w-addrW, d.y, addrW, addrStr, uv.Style{Fg: mutedFg, Bg: rowBg})
	}
	cx := d.x + 1 + r.depth*2
	maxX := d.x + d.w - addrW
	name := localID
	if term, ok := a.session.Terminal(r.addr); ok {
		cx = s.drawPaneLead(scr, uv.Rect(cx, d.y, max(0, maxX-cx), 1), &term, mutedFg, rowSt)
		if dName := term.DisplayName(); dName != "" {
			name = dName
		}
	}
	if nameMax := max(1, maxX-cx); cx < maxX {
		drawTextAt(scr, cx, d.y, nameMax, truncateText(name, nameMax), rowSt)
	}

	rc, idx := *r, d.idx
	hits.OnClick(uv.Rect(d.x, d.y, d.w, 1), func(_, _ int) {
		s.cursorKey = rc.key
		a.panels.clickSidebarItem(panelSpaces, idx)
		s.activateRow(&rc, a.isMobile())
	})
}

func (s *spacesTreeState) drawPaneLead(scr uv.Screen, span uv.Rectangle, term *ship.Terminal, mutedFg uvColor, rowSt uv.Style) int {
	a := s.app
	cx, y, maxX, rowBg := span.Min.X, span.Min.Y, span.Max.X, rowSt.Bg
	glyph, gColor := a.panels.triageGlyphFor(term, true)
	if sameColor(gColor, a.theme.RailMuted) {
		gColor = mutedFg
	}
	if cx+2 < maxX {
		cx += drawTextAt(scr, cx, y, 2, glyph, uv.Style{Fg: gColor, Bg: rowBg})
		cx += drawTextAt(scr, cx, y, 1, " ", rowSt)
	}
	if icon, brand, _ := detectProgram(term, a.cfg.IconStyle, &a.theme, &a.pal); icon != "" && cx+2 < maxX {
		cx += drawTextAt(scr, cx, y, 2, icon, uv.Style{Fg: brand, Bg: rowBg})
		cx += drawTextAt(scr, cx, y, 1, " ", rowSt)
	}
	return cx
}

func (s *spacesTreeState) handleKey(k uv.Key) {
	p := &s.app.panels
	rows := s.buildRows(p.sidebarSpacesList())
	if len(rows) == 0 {
		switch k.Code {
		case 'h', uv.KeyLeft:
			if !s.app.isMobile() {
				p.spacesFolded = true
			}
		case 'n':
			s.app.sync.actionNewSpace()
		}
		return
	}
	cur := s.syncCursor(rows)
	row := &rows[cur]
	if k.Text == "*" || (k.Mod.Contains(uv.ModShift) && k.ShiftedCode == '*') || k.Code == '*' {
		s.togglePinRow(rows, row)
		return
	}
	switch k.Code {
	case 'h', uv.KeyLeft:
		s.stepLeft(rows, row)
	case 'l', uv.KeyRight:
		s.stepRight(rows, cur, row)
	case uv.KeyEnter:
		s.activateRow(row, true)
	case 'n':
		s.app.sync.actionNewSpace()
	}
}

func (s *spacesTreeState) togglePinRow(rows []spacesRow, row *spacesRow) {
	if row.kind == spacesRowGroup {
		return
	}
	md, ok := s.app.session.Doc(row.machine)
	if !ok {
		return
	}
	sp := findSpaceByID(md.Doc.Spaces, row.spaceID)
	if sp == nil {
		return
	}
	s.cursorKey = row.key
	if !sp.Pinned && s.groupCollapsed[spacesGrpPinned] {
		pinKey := spacesGroupKey(spacesGrpPinned)
		if idx := slices.IndexFunc(rows, func(r spacesRow) bool { return r.key == pinKey }); idx >= 0 {
			s.app.panels.cursor[panelSpaces] = idx
			s.cursorKey = pinKey
		}
	}
	s.app.session.ToggleSpacePinned(row.machine, row.spaceID)
	s.app.loop.markFrameDirty()
}

func (s *spacesTreeState) stepRight(rows []spacesRow, cur int, row *spacesRow) {
	switch row.kind {
	case spacesRowGroup:
		if s.groupCollapsed[row.groupKey] {
			s.groupCollapsed[row.groupKey] = false
			return
		}
		if cur+1 < len(rows) && rows[cur+1].parentKey == row.key {
			s.setCursor(rows, cur+1)
		}
	case spacesRowSpace:
		if !s.spaceExpanded[row.key] {
			s.spaceExpanded[row.key] = true
			return
		}
		if cur+1 < len(rows) && rows[cur+1].parentKey == row.key {
			s.setCursor(rows, cur+1)
			return
		}
		s.activateRow(row, false)
	case spacesRowTab:
		if !s.tabExpanded[row.key] {
			s.tabExpanded[row.key] = true
			return
		}
		if cur+1 < len(rows) && rows[cur+1].parentKey == row.key {
			s.setCursor(rows, cur+1)
			return
		}
		s.activateRow(row, false)
	case spacesRowPane:
		s.activateRow(row, false)
	}
}

func (s *spacesTreeState) stepLeft(rows []spacesRow, row *spacesRow) {
	p := &s.app.panels
	switch row.kind {
	case spacesRowGroup:
		if !s.groupCollapsed[row.groupKey] {
			s.groupCollapsed[row.groupKey] = true
			return
		}
		if !s.app.isMobile() {
			p.spacesFolded = true
		}
	case spacesRowSpace:
		if s.spaceExpanded[row.key] {
			s.spaceExpanded[row.key] = false
			return
		}
		if row.parentKey != "" {
			if idx := slices.IndexFunc(rows, func(r spacesRow) bool { return r.key == row.parentKey }); idx >= 0 {
				s.setCursor(rows, idx)
				return
			}
		}
		if !s.app.isMobile() {
			p.spacesFolded = true
		}
	case spacesRowTab:
		if s.tabExpanded[row.key] {
			s.tabExpanded[row.key] = false
			return
		}
		if idx := slices.IndexFunc(rows, func(r spacesRow) bool { return r.key == row.parentKey }); idx >= 0 {
			s.setCursor(rows, idx)
		}
	case spacesRowPane:
		if idx := slices.IndexFunc(rows, func(r spacesRow) bool { return r.key == row.parentKey }); idx >= 0 {
			s.setCursor(rows, idx)
		}
	}
}

func (s *spacesTreeState) activateRow(row *spacesRow, exitPanel bool) {
	a := s.app
	switch row.kind {
	case spacesRowGroup:
		s.groupCollapsed[row.groupKey] = !s.groupCollapsed[row.groupKey]
		return
	case spacesRowSpace:
		if curM, curS, _, _ := a.session.ActiveCursor(); curM != row.machine || curS != row.spaceID {
			a.stateStore.selectSpace(a.session, row.machine, row.spaceID)
		}
	case spacesRowTab:
		a.session.SelectTab(row.machine, row.spaceID, row.tabID)
	case spacesRowPane:
		a.session.FocusNode(row.machine, row.spaceID, row.tabID, row.nodeID)
		if addr := a.activeTerminalAddr(); addr != "" {
			a.sync.maybeAdvanceSeen(addr)
		}
	}
	if exitPanel {
		a.panels.focus = panelNone
	}
	a.sync.reconcileAttachments()
	a.syncPaneSizes()
	a.panels.drawer.maybeRefresh()
	a.loop.markFrameDirty()
}
