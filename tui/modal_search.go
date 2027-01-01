package tui

import (
	"fmt"
	"sort"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

type searchItemKind uint8

const (
	searchKindHeader searchItemKind = iota
	searchKindSpace
	searchKindTab
	searchKindPane
	searchKindAction
)

type hubSearchItem struct {
	kind     searchItemKind
	title    string
	subtitle string
	count    int
	indent   int
	score    int
	machine  string
	spaceID  string
	tabID    string
	addr     string
	action   string
}

type hubSearchTab struct {
	input         modalLineInput
	items         []hubSearchItem
	totalCount    int
	cursor        int
	scroll        int
	lastVisible   int
	keepTopHeader bool
}

type actionMeta struct {
	name     string
	category string
	desc     string
}

const (
	catModals  = "Modals"
	catRename  = "Rename"
	catSession = "Session"
	catPanels  = "Panels"
	catSpaces  = "Spaces"
	catTabs    = "Tabs"
	catPanes   = "Panes"
)

var actionCatalog = []actionMeta{
	{"command_palette", catModals, "Open Search & Commands"},
	{"open_help", catModals, "Open Keybinds editor"},
	{"open_settings", catModals, "Open Settings"},
	{"open_launcher", catModals, "Launch template or shell"},
	{"open_machines", catModals, "Manage peer machines"},
	{actToggleBoard, catModals, "Open Agent Board"},
	{actOpenNotifs, catModals, "Open Notifications"},
	{actOpenErrors, catModals, "Open Errors"},
	{"search_scrollback", catModals, "Search active pane scrollback"},
	{"rename_space", catRename, "Rename active space"},
	{"rename_tab", catRename, "Rename active tab"},
	{"rename_pane", catRename, "Rename active pane"},
	{"detach", catSession, "Detach from session"},
	{"reload_config", catSession, "Reload config.toml"},
	{"jump_attention", catSession, "Jump to next blocked/done agent"},
	{"toggle_sidebar", catPanels, "Toggle left sidebar"},
	{"focus_sidebar", catPanels, "Focus left sidebar"},
	{"toggle_spaces", catPanels, "Toggle SPACES panel"},
	{"toggle_herd", catPanels, "Toggle HERD panel"},
	{actToggleDrawer, catPanels, "Toggle right drawer"},
	{"toggle_drawer_zoom", catPanels, "Toggle desktop zoom on drawer and viewer"},
	{"focus_drawer", catPanels, "Focus right drawer"},
	{actToggleFiles, catPanels, "Toggle FILES panel"},
	{"toggle_changes", catPanels, "Toggle CHANGES panel"},
	{"set_layout_mode", catPanels, "Set responsive layout mode"},
	{actNewSpace, catSpaces, "Create new space"},
	{actPrevSpace, catSpaces, "Previous space"},
	{actNextSpace, catSpaces, "Next space"},
	{actSelectSpace, catSpaces, "Select space"},
	{actDeleteSpace, catSpaces, "Delete active space"},
	{actTogglePinSpace, catSpaces, "Pin or unpin active space"},
	{actNewTab, catTabs, "Create new tab"},
	{actNextTab, catTabs, "Next tab"},
	{actPrevTab, catTabs, "Previous tab"},
	{actSelectTab, catTabs, "Select tab by index"},
	{actCloseTab, catTabs, "Close active tab"},
	{actSplitRight, catPanes, "Split pane horizontally (side-by-side)"},
	{actSplitDown, catPanes, "Split pane vertically (stacked top/bottom)"},
	{"stack_pane", catPanes, "Stack pane"},
	{"unstack_pane", catPanes, "Unstack focused pane"},
	{"stack_next", catPanes, "Next pane in stack"},
	{"stack_prev", catPanes, "Previous pane in stack"},
	{actFocusLeft, catPanes, "Focus pane left"},
	{actFocusDown, catPanes, "Focus pane down"},
	{actFocusUp, catPanes, "Focus pane up"},
	{actFocusRight, catPanes, "Focus pane right"},
	{actFocusTerminal, catPanes, "Focus terminal by address"},
	{"swap_left", catPanes, "Swap pane left"},
	{"swap_down", catPanes, "Swap pane down"},
	{"swap_up", catPanes, "Swap pane up"},
	{"swap_right", catPanes, "Swap pane right"},
	{"toggle_zoom", catPanes, "Toggle pane zoom"},
	{"equalize_panes", catPanes, "Equalize pane sizes"},
	{"resize_mode", catPanes, "Enter pane resize mode"},
	{actClosePane, catPanes, "Close focused pane"},
	{"scroll_mode", catPanes, "Enter scrollback mode"},
	{"toggle_pin", "Triage", "Pin or unpin active terminal"},
	{"mark_seen", "Triage", "Mark active terminal seen"},
}

func actionMetaFor(name string) actionMeta {
	for _, m := range actionCatalog {
		if m.name == name {
			return m
		}
	}
	return actionMeta{name: name, category: "Other", desc: name}
}

func (s *hubSearchTab) init(a *App) {
	s.input = modalLineInput{maxRunes: maxModalQueryRunes}
	s.cursor = 0
	s.scroll = 0
	s.refresh(a)
}

func (s *hubSearchTab) refresh(a *App) {
	q := s.input.text
	sessions, actions := s.buildSections(a, q)
	if q == "" {
		s.totalCount = len(sessions) + len(actions)
	} else {
		allS, allA := s.buildSections(a, "")
		s.totalCount = len(allS) + len(allA)
	}
	out := make([]hubSearchItem, 0, len(sessions)+len(actions)+3)
	if len(sessions) > 0 {
		out = append(out, hubSearchItem{kind: searchKindHeader, title: "SESSIONS", count: len(sessions)})
		out = append(out, sessions...)
	}
	if len(sessions) > 0 && len(actions) > 0 {
		out = append(out, hubSearchItem{kind: searchKindHeader})
	}
	if len(actions) > 0 {
		out = append(out, hubSearchItem{kind: searchKindHeader, title: "ACTIONS", count: len(actions)})
		out = append(out, actions...)
	}
	s.items = out
	s.keepTopHeader = true
	s.snapCursor()
}

func (s *hubSearchTab) buildSections(a *App, q string) (sessions, actions []hubSearchItem) {
	if q == "" {
		sessions = s.buildSessionTree(a)
		actions = s.appendActionSearchItems(nil, a, "")
		return sessions, actions
	}
	sessions = s.appendSpaceAndTabItems(sessions, a, q)
	sessions = s.appendPaneSearchItems(sessions, a, q)
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].score != sessions[j].score {
			return sessions[i].score > sessions[j].score
		}
		return sessions[i].kind < sessions[j].kind
	})
	actions = s.appendActionSearchItems(actions, a, q)
	sort.SliceStable(actions, func(i, j int) bool {
		return actions[i].score > actions[j].score
	})
	return sessions, actions
}

func (s *hubSearchTab) buildSessionTree(a *App) []hubSearchItem {
	var out []hubSearchItem
	mounted := make(map[string]bool)
	termMap := make(map[string]*ship.Terminal)
	terms := a.panels.sortedHerdTerminals()
	for i := range terms {
		if terms[i].IsLive() {
			termMap[terms[i].Address] = &terms[i]
		}
	}
	for _, it := range a.panels.sidebarSpacesList() {
		out = appendSpaceTreeRows(out, &a.comp, &it, termMap, mounted)
	}
	for i := range terms {
		t := &terms[i]
		if t.IsLive() && !mounted[t.Address] {
			out = append(out, makePaneSearchItem(t, 1, 0))
		}
	}
	return out
}

func spaceSearchSubtitle(it *sidebarSpaceItem) string {
	cnt := strconv.Itoa(len(it.space.Tabs))
	if it.machine != "" {
		return it.machine + " · " + cnt
	}
	return cnt
}

func appendSpaceTreeRows(out []hubSearchItem, comp *outerCompositor, it *sidebarSpaceItem, termMap map[string]*ship.Terminal, mounted map[string]bool) []hubSearchItem {
	name := spaceDisplayName(&it.space)
	out = append(out, hubSearchItem{
		kind: searchKindSpace, title: name, subtitle: spaceSearchSubtitle(it), indent: 1,
		machine: it.machine, spaceID: it.space.ID,
	})
	for i := range it.space.Tabs {
		tb := &it.space.Tabs[i]
		num := strconv.Itoa(i + 1)
		tn := comp.resolvedTabName(it.machine, tb, num)
		var leaves []ship.TilePlacement
		collectLeafTiles(tb.Root, it.machine, &leaves)
		tabSub := ""
		if len(leaves) > 1 {
			tabSub = strconv.Itoa(len(leaves))
		}
		out = append(out, hubSearchItem{
			kind: searchKindTab, title: tn, subtitle: tabSub, indent: 2,
			machine: it.machine, spaceID: it.space.ID, tabID: tb.ID,
		})
		for _, lf := range leaves {
			mounted[lf.TerminalAddr] = true
			if t, ok := termMap[lf.TerminalAddr]; ok {
				out = append(out, makePaneSearchItem(t, 3, 0))
			}
		}
	}
	return out
}

func spaceDisplayName(sp *ship.Space) string {
	if sp.Name != "" {
		return sp.Name
	}
	return sp.ID
}

func makePaneSearchItem(t *ship.Terminal, indent, score int) hubSearchItem {
	sub := t.Address
	if ts := t.TriageState(); ts != "" && ts != "idle" {
		sub += " · " + ts
	}
	return hubSearchItem{
		kind:     searchKindPane,
		title:    t.DisplayName(),
		subtitle: sub,
		indent:   indent,
		score:    score,
		addr:     t.Address,
	}
}

func (s *hubSearchTab) appendSpaceAndTabItems(out []hubSearchItem, a *App, q string) []hubSearchItem {
	for _, it := range a.panels.sidebarSpacesList() {
		name := spaceDisplayName(&it.space)
		if sc, ok := fuzzyMatch(q, name+" "+it.machine+" space"); ok {
			out = append(out, hubSearchItem{
				kind:     searchKindSpace,
				title:    name,
				subtitle: spaceSearchSubtitle(&it),
				indent:   1,
				score:    sc + 12,
				machine:  it.machine,
				spaceID:  it.space.ID,
			})
		}
		for i := range it.space.Tabs {
			tb := &it.space.Tabs[i]
			num := strconv.Itoa(i + 1)
			tn := a.comp.resolvedTabName(it.machine, tb, num)
			if sc, ok := fuzzyMatch(q, tn+" "+num+" "+name+" "+it.machine+" tab"); ok {
				out = append(out, hubSearchItem{
					kind:     searchKindTab,
					title:    tn,
					subtitle: name,
					indent:   2,
					score:    sc + 8,
					machine:  it.machine,
					spaceID:  it.space.ID,
					tabID:    tb.ID,
				})
			}
		}
	}
	return out
}

func (s *hubSearchTab) mountedTerminalAddrs(a *App) map[string]bool {
	mounted := make(map[string]bool)
	for _, it := range a.panels.sidebarSpacesList() {
		for i := range it.space.Tabs {
			var leaves []ship.TilePlacement
			collectLeafTiles(it.space.Tabs[i].Root, it.machine, &leaves)
			for _, lf := range leaves {
				mounted[lf.TerminalAddr] = true
			}
		}
	}
	return mounted
}

func (s *hubSearchTab) appendPaneSearchItems(out []hubSearchItem, a *App, q string) []hubSearchItem {
	mounted := s.mountedTerminalAddrs(a)
	terms := a.panels.sortedHerdTerminals()
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() {
			continue
		}
		name := t.DisplayName()
		_, _, prog := detectProgram(t, a.cfg.IconStyle, &a.theme, &a.pal)
		hay := name + " " + t.Address + " " + prog + " " + t.TriageState() + " pane agent"
		if sc, ok := fuzzyMatch(q, hay); ok {
			ind := 1
			if mounted[t.Address] {
				ind = 3
			}
			out = append(out, makePaneSearchItem(t, ind, sc+10))
		}
	}
	return out
}

func isSearchableAction(name string) bool {
	switch name {
	case "", actionNone, actFocusTerminal, actToast, actSelectSpace, actSelectTab:
		return false
	default:
		return true
	}
}

func (s *hubSearchTab) appendActionSearchItems(out []hubSearchItem, a *App, q string) []hubSearchItem {
	names := a.input.allKnownActions()
	for _, name := range names {
		if !isSearchableAction(name) {
			continue
		}
		meta := actionMetaFor(name)
		chord := firstKeybindForAction(a.cfg.Keybinds, name)
		hay := meta.name + " " + meta.desc + " " + meta.category + " " + chord + " action command"
		if sc, ok := fuzzyMatch(q, hay); ok {
			out = append(out, hubSearchItem{
				kind:     searchKindAction,
				title:    meta.name,
				subtitle: chord,
				indent:   1,
				score:    sc,
				action:   meta.name,
			})
		}
	}
	return out
}

func (in *inputState) allKnownActions() []string {
	a := in.app
	if a.opts.ValidActions != nil {
		if list := a.opts.ValidActions(); len(list) > 0 {
			return list
		}
	}
	seen := make(map[string]bool, len(actionCatalog)+len(a.cfg.Keybinds))
	out := make([]string, 0, len(actionCatalog))
	for _, m := range actionCatalog {
		if !seen[m.name] {
			seen[m.name] = true
			out = append(out, m.name)
		}
	}
	for _, kb := range a.cfg.Keybinds {
		if kb.Action != "" && kb.Action != actionNone && !seen[kb.Action] {
			seen[kb.Action] = true
			out = append(out, kb.Action)
		}
	}
	sort.Strings(out)
	return out
}

func (s *hubSearchTab) snapCursor() {
	if len(s.items) == 0 {
		s.cursor = 0
		return
	}
	if s.cursor < 0 {
		s.cursor = 0
	} else if s.cursor >= len(s.items) {
		s.cursor = len(s.items) - 1
	}
	if s.items[s.cursor].kind != searchKindHeader {
		return
	}
	for i := s.cursor + 1; i < len(s.items); i++ {
		if s.items[i].kind != searchKindHeader {
			s.cursor = i
			return
		}
	}
	for i := s.cursor - 1; i >= 0; i-- {
		if s.items[i].kind != searchKindHeader {
			s.cursor = i
			return
		}
	}
}

func (s *hubSearchTab) moveCursor(delta int) {
	if len(s.items) == 0 || delta == 0 {
		return
	}
	step, steps := 1, delta
	if delta < 0 {
		step, steps = -1, -delta
	}
	cur := s.cursor
	for range steps {
		next := s.nextSelectable(cur, step)
		if next == cur {
			break
		}
		cur = next
	}
	s.cursor = cur
	s.keepTopHeader = cur == 1
}

func (s *hubSearchTab) nextSelectable(from, step int) int {
	for i := from + step; i >= 0 && i < len(s.items); i += step {
		if s.items[i].kind != searchKindHeader {
			return i
		}
	}
	return from
}

func (s *hubSearchTab) ensureScroll(visible int) {
	if s.keepTopHeader && visible > 1 && s.cursor == 1 && len(s.items) > 0 && s.items[0].kind == searchKindHeader {
		s.scroll = 0
		return
	}
	s.scroll = clampListScroll(s.cursor, s.scroll, len(s.items), visible)
}

func (s *hubSearchTab) draw(scr uv.Screen, body uv.Rectangle, mp *modalPalette, a *App, hits *HitMap) {
	if body.Empty() {
		return
	}
	inputRect := uv.Rect(body.Min.X+1, body.Min.Y, max(1, body.Dx()-2), 1)
	s.input.drawWithState(scr, inputRect, mp, hits, &modalFilterBarOpts{
		prefix:      "Search: ",
		placeholder: "spaces, tabs, panes, commands…",
		active:      true,
		countText:   fmt.Sprintf("%d/%d", s.selectableCount(), s.totalCount),
		onClear: func() {
			s.input.clear()
			s.cursor = 0
			s.refresh(a)
			a.loop.markFrameDirty()
		},
	})

	listTop := body.Min.Y + 2
	if body.Dy() <= 3 {
		listTop = body.Min.Y + 1
	}
	visible := modalListVisibleRows(body.Max.Y, listTop)
	s.drawList(scr, uv.Rect(body.Min.X, listTop, body.Dx(), visible), mp, a, hits)
	drawModalStatusBar(scr, body, modalBadgeSearch, "↑/↓ move · Enter run/jump · Esc clear/close", mp)
}

func (s *hubSearchTab) selectableCount() int {
	n := 0
	for i := range s.items {
		if s.items[i].kind != searchKindHeader {
			n++
		}
	}
	return n
}

func (s *hubSearchTab) drawList(scr uv.Screen, fullList uv.Rectangle, mp *modalPalette, a *App, hits *HitMap) {
	visible := fullList.Dy()
	s.lastVisible = visible
	contentRect, vscrollRect, hasBar := splitModalListRect(fullList, len(s.items), visible)
	s.ensureScroll(visible)
	if len(s.items) == 0 {
		drawTextAt(scr, contentRect.Min.X+2, fullList.Min.Y, max(1, contentRect.Dx()-4), "No matching spaces, tabs, panes, or commands.", uv.Style{Fg: mp.mutedFg, Bg: mp.boxBg})
	} else {
		for row := range visible {
			idx := s.scroll + row
			if idx >= len(s.items) {
				break
			}
			s.drawItemRow(scr, uv.Rect(contentRect.Min.X, fullList.Min.Y+row, contentRect.Dx(), 1), idx, mp)
		}
	}
	drawModalListControls(scr, hits, mp, &modalListControls{
		full: fullList, content: contentRect, vscroll: vscrollRect, hasBar: hasBar,
		scroll: s.scroll, total: len(s.items), totalFn: func() int { return len(s.items) }, visible: visible,
		onScroll: func(next int) {
			s.keepTopHeader = false
			s.scroll = next
			s.cursor = modalListScrollCursor(s.cursor, next, len(s.items), visible)
			s.snapCursor()
		},
		onPress:  func(idx int) func() { return s.pressItem(a, idx) },
		onWheel:  func(delta int) { s.wheelCursor(a, delta) },
		onRedraw: a.loop.markFrameDirty,
	})
}

func (s *hubSearchTab) pressItem(a *App, idx int) func() {
	if idx < 0 || idx >= len(s.items) || s.items[idx].kind == searchKindHeader {
		return nil
	}
	target := s.items[idx]
	return func() {
		for i := range s.items {
			it := &s.items[i]
			if it.kind == target.kind && it.machine == target.machine &&
				it.spaceID == target.spaceID && it.tabID == target.tabID &&
				it.addr == target.addr && it.action == target.action {
				item := *it
				a.input.popModalNow(modalHubID)
				s.executeSearchItem(a, &item)
				return
			}
		}
	}
}

func (s *hubSearchTab) wheelCursor(a *App, delta int) {
	if delta > 0 {
		s.moveCursor(-1)
	} else {
		s.moveCursor(1)
	}
	a.loop.markFrameDirty()
}

func (s *hubSearchTab) drawItemRow(scr uv.Screen, r uv.Rectangle, idx int, mp *modalPalette) {
	it := &s.items[idx]
	if it.kind == searchKindHeader {
		fillRect(scr, r, uv.Style{Bg: mp.boxBg})
		if it.title == "" {
			return
		}
		titleFg := ensureContrast(mp.headerAccentFg, mp.boxBg, mp.primaryFg, mp.primaryFg, minModalTextContrast)
		cntFg := ensureContrast(mp.mutedFg, mp.boxBg, mp.primaryFg, mp.primaryFg, minModalMutedContrast)
		used := drawTextAt(scr, r.Min.X+2, r.Min.Y, max(1, r.Dx()-4), it.title, uv.Style{Fg: titleFg, Bg: mp.boxBg, Attrs: uv.AttrBold})
		cntTxt := fmt.Sprintf(" (%d)", it.count)
		if rem := r.Dx() - 4 - used; rem > 0 {
			drawTextAt(scr, r.Min.X+2+used, r.Min.Y, rem, cntTxt, uv.Style{Fg: cntFg, Bg: mp.boxBg})
		}
		return
	}
	sel := idx == s.cursor
	hiMin, hiMax := drawModalRowBG(scr, r, sel, mp)
	x := r.Min.X + 2 + it.indent*2
	maxX := r.Max.X - 2
	if it.subtitle != "" && maxX-x > 14 {
		subTxt := truncateText(it.subtitle, max(6, min(28, (maxX-x)/2)))
		sw := ansi.StringWidth(subTxt)
		sx := maxX - sw
		rowSubBase, hlSubBase := mp.mutedFg, mp.mutedFg
		if it.kind == searchKindAction {
			rowSubBase, hlSubBase = mp.accentFg, mp.accentFg
		}
		rowSubFg := ensureContrast(rowSubBase, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalMutedContrast)
		hlSubFg := ensureContrast(hlSubBase, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalMutedContrast)
		subSt := mp.splitStyle(sel, hiMin, hiMax, rowSubFg, hlSubFg, 0)
		drawSplitRowText(scr, r, sx, sw, subTxt, &subSt)
		maxX = sx - 2
	}
	var attrs uint8
	if it.kind == searchKindSpace {
		attrs = uv.AttrBold
	}
	rowFg := ensureContrast(mp.primaryFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast)
	hlFg := ensureContrast(mp.cursorFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast)
	titleSt := mp.splitStyle(sel, hiMin, hiMax, rowFg, hlFg, attrs)
	drawSplitRowText(scr, r, x, max(1, maxX-x), it.title, &titleSt)
}

func (s *hubSearchTab) pageCursor(delta int) {
	if len(s.items) == 0 || delta == 0 {
		return
	}
	target := max(0, min(len(s.items)-1, s.cursor+delta))
	step := 1
	if delta < 0 {
		step = -1
	}
	cur := target
	for cur != s.cursor && s.items[cur].kind == searchKindHeader {
		cur -= step
	}
	if cur == s.cursor || s.items[cur].kind == searchKindHeader {
		cur = s.nextSelectable(s.cursor, step)
	}
	if s.items[cur].kind != searchKindHeader {
		s.cursor = cur
		s.keepTopHeader = cur == 1
	}
}

func searchNavDelta(k uv.Key, page int) (delta int, isPage bool) {
	switch {
	case k.Code == uv.KeyUp || (k.Code == 'p' && k.Mod.Contains(uv.ModCtrl)):
		return -1, false
	case k.Code == uv.KeyDown || (k.Code == 'n' && k.Mod.Contains(uv.ModCtrl)):
		return 1, false
	case k.Code == uv.KeyPgUp:
		return -max(1, page), true
	case k.Code == uv.KeyPgDown:
		return max(1, page), true
	default:
		return 0, false
	}
}

func (s *hubSearchTab) handleKey(a *App, ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	if delta, isPage := searchNavDelta(k, s.lastVisible-1); delta != 0 {
		if isPage {
			s.pageCursor(delta)
		} else {
			s.moveCursor(delta)
		}
		return true, false
	}
	if s.input.text == "" && k.Code == uv.KeyHome {
		s.cursor = 0
		s.snapCursor()
		s.keepTopHeader = s.cursor == 1
		return true, false
	}
	if s.input.text == "" && k.Code == uv.KeyEnd {
		s.cursor = max(0, len(s.items)-1)
		s.snapCursor()
		s.keepTopHeader = false
		return true, false
	}
	changed, isEnter, isEsc := s.input.handleKey(k)
	if isEsc {
		if s.input.text != "" {
			s.input.clear()
			s.cursor = 0
			s.refresh(a)
			return true, false
		}
		return true, true
	}
	if isEnter {
		if s.cursor >= 0 && s.cursor < len(s.items) && s.items[s.cursor].kind != searchKindHeader {
			item := s.items[s.cursor]
			a.input.popModalNow(modalHubID)
			s.executeSearchItem(a, &item)
			return true, false
		}
		return true, false
	}
	if changed {
		s.cursor = 0
		s.refresh(a)
	}
	return true, false
}

func (s *hubSearchTab) handlePaste(a *App, raw string) bool {
	if s.input.handlePaste(raw) {
		s.cursor = 0
		s.refresh(a)
	}
	return true
}

func (s *hubSearchTab) executeSearchItem(a *App, it *hubSearchItem) {
	switch it.kind {
	case searchKindSpace:
		a.panels.focus = panelNone
		a.actionSelectSpace(it.machine, it.spaceID)
	case searchKindTab:
		a.panels.focus = panelNone
		a.session.SelectTab(it.machine, it.spaceID, it.tabID)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
	case searchKindPane:
		a.panels.focus = panelNone
		a.focusOrMountTerminal(it.addr)
	case searchKindAction:
		if _, err := a.dispatchAction(it.action, nil); err != nil {
			a.showToastNow(err.Error(), true)
		}
	}
	a.loop.markFrameDirty()
}
