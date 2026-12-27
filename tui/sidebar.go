package tui

import (
	"slices"
	"sort"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type sidebarSpaceItem struct {
	machine string
	space   ship.Space
	isLocal bool
}

func (a *App) drawSidebar(scr uv.Screen, area, gap uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 6 || area.Dy() < 6 {
		return
	}
	items := a.sidebarSpacesList()
	spRect, herdRect := allocateSidebarBoxes(area, len(items), a.spacesFolded, a.herdFolded)
	a.drawSpacesBox(scr, spRect, items, hits)
	a.drawHerdBox(scr, herdRect, hits)

	// 2-col drag-resize zone across right border of sidebar + 1-col breathing gutter.
	dragW := 1
	if !gap.Empty() {
		dragW = 2
	}
	dragRect := uv.Rect(area.Max.X-1, area.Min.Y, dragW, area.Dy())
	hits.OnDrag(dragRect, func(startX, startY int) (func(int, int), func(int, int)) {
		origW := a.cfg.SidebarWidth
		moved := false
		onMove := func(x, _ int) {
			if x != startX {
				moved = true
			}
			nextW := max(18, min(60, a.width-25, origW+(x-startX)))
			if nextW != a.cfg.SidebarWidth {
				a.cfg.SidebarWidth = nextW
				a.reconcilePanelFocus()
				a.syncPaneSizes()
				a.markFrameDirty()
			}
		}
		onEnd := func(_, _ int) {
			if moved {
				return
			}
			pos := uv.Pos(startX, startY)
			switch {
			case pos.In(spRect):
				a.focusPanel(panelSpaces)
				a.markFrameDirty()
			case pos.In(herdRect):
				a.focusPanel(panelHerd)
				a.markFrameDirty()
			}
		}
		return onMove, onEnd
	})
}

func allocateSidebarBoxes(area uv.Rectangle, spaceCount int, spacesFolded, herdFolded bool) (spRect, herdRect uv.Rectangle) {
	h := area.Dy()
	const foldedH = 3
	if h < foldedH*2 {
		return uv.Rect(area.Min.X, area.Min.Y, area.Dx(), h), uv.Rectangle{}
	}
	switch {
	case spacesFolded && herdFolded:
		spRect = uv.Rect(area.Min.X, area.Min.Y, area.Dx(), foldedH)
		herdRect = uv.Rect(area.Min.X, area.Min.Y+foldedH, area.Dx(), foldedH)
	case spacesFolded:
		spRect = uv.Rect(area.Min.X, area.Min.Y, area.Dx(), foldedH)
		herdRect = uv.Rect(area.Min.X, area.Min.Y+foldedH, area.Dx(), h-foldedH)
	case herdFolded:
		spH := max(foldedH, h-foldedH)
		spRect = uv.Rect(area.Min.X, area.Min.Y, area.Dx(), spH)
		herdRect = uv.Rect(area.Min.X, area.Min.Y+spH, area.Dx(), h-spH)
	default:
		maxSp := max(5, h*2/5)
		spH := max(5, min(maxSp, spaceCount+4))
		if h-spH < 5 {
			spH = max(foldedH, h-5)
		}
		spRect = uv.Rect(area.Min.X, area.Min.Y, area.Dx(), spH)
		herdRect = uv.Rect(area.Min.X, area.Min.Y+spH, area.Dx(), h-spH)
	}
	return spRect, herdRect
}

// listStart returns the first row to draw so that row sel stays visible in a list of n rows.
func listStart(n, rows, sel int) int {
	return max(0, min(sel-rows+1, n-rows))
}

func (a *App) drawSpacesBox(scr uv.Screen, box uv.Rectangle, items []sidebarSpaceItem, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	hits.OnClick(box, func(_, _ int) {
		a.focusPanel(panelSpaces)
		a.markFrameDirty()
	})
	focused := a.panelFocus == panelSpaces
	borderFg := a.theme.Hairline
	if focused {
		borderFg = a.pal.Focus
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})

	activeM, activeS, _, _ := a.session.ActiveCursor()
	a.drawSpacesHeader(scr, box, items, activeM, activeS, focused, hits)
	if a.spacesFolded || box.Dy() < 5 {
		return
	}
	// Row 2 aligns horizontally with Tab Bar bottom border.
	drawBoxDivider(scr, box, box.Min.Y+2, borderSt)
	innerX, innerW := box.Min.X+1, box.Dx()-2
	cur := a.clampPanelCursor(panelSpaces)
	sel := slices.IndexFunc(items, func(it sidebarSpaceItem) bool { return it.machine == activeM && it.space.ID == activeS })
	if focused {
		sel = cur
	}
	for i, y := listStart(len(items), box.Dy()-4, sel), box.Min.Y+3; i < len(items) && y < box.Max.Y-1; i, y = i+1, y+1 {
		isActive := items[i].machine == activeM && items[i].space.ID == activeS
		a.drawSpaceRow(scr, innerX, y, innerW, i, &items[i], isActive, focused && i == cur, hits)
	}
}

func (a *App) drawSpacesHeader(
	scr uv.Screen,
	box uv.Rectangle,
	items []sidebarSpaceItem,
	activeM, activeS string,
	focused bool,
	hits *HitMap,
) {
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1
	hdrFg := a.pal.Text
	if focused {
		hdrFg = a.pal.Focus
	}
	cx := innerX + 1
	cx += drawTextAt(scr, cx, hdrY, max(1, innerW-6), "SPACES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	if cx+4 < innerX+innerW-3 {
		pw := drawTextAt(scr, cx+1, hdrY, 3, " + ", uv.Style{Fg: a.theme.GreenOnSubtle, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
		if pw > 0 {
			hits.OnClick(uv.Rect(cx+1, hdrY, pw, 1), func(_, _ int) { a.actionNewSpace() })
		}
		cx += 1 + pw
	}
	if a.spacesFolded && cx+2 < innerX+innerW-3 {
		if name := activeSpaceName(items, activeM, activeS); name != "" {
			rem := innerX + innerW - 3 - cx - 1
			drawTextAt(scr, cx+1, hdrY, max(0, rem), truncateText(name, max(0, rem)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
		}
	}
	chevX := innerX + innerW - 3
	drawTextAt(scr, chevX, hdrY, 3, foldChevron(a.spacesFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
	hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) {
		a.spacesFolded = !a.spacesFolded
		a.markFrameDirty()
	})
}

func activeSpaceName(items []sidebarSpaceItem, activeM, activeS string) string {
	for i := range items {
		if items[i].machine == activeM && items[i].space.ID == activeS {
			return items[i].space.Name
		}
	}
	return ""
}

func (a *App) drawSpaceRow(scr uv.Screen, x, y, w, idx int, it *sidebarSpaceItem, isActive, isCursor bool, hits *HitMap) {
	rowBg, rowFg, bold := a.theme.RailBg, a.pal.Subtext, false
	marker := ""
	var markerFg uvColor = a.pal.Accent
	if isActive {
		rowBg, rowFg, bold, marker = a.theme.ActiveRowBg, a.pal.Text, true, "▎"
	}
	if isCursor {
		rowBg, rowFg, bold, marker, markerFg = a.theme.CursorRowBg, a.pal.Text, true, "▎", a.pal.Focus
	}
	rowSt := uv.Style{Fg: rowFg, Bg: rowBg}
	if bold {
		rowSt.Attrs |= uv.AttrBold
	}
	fillRect(scr, uv.Rect(x, y, w, 1), rowSt)

	countStr := " " + strconv.Itoa(len(it.space.Tabs)) + " "
	countW := ansi.StringWidth(countStr)
	countFg := a.theme.RailMuted
	if isActive || isCursor {
		countFg = a.pal.Subtext
	}
	drawTextAt(scr, x+w-countW, y, countW, countStr, uv.Style{Fg: countFg, Bg: rowBg})
	if marker != "" {
		drawTextAt(scr, x, y, 1, marker, uv.Style{Fg: markerFg, Bg: rowBg})
	}
	prefix := " "
	if it.machine != "" {
		prefix = "◦ "
	}
	labelMax := max(1, w-countW-2)
	drawTextAt(scr, x+1, y, labelMax, truncateText(prefix+it.space.Name, labelMax), rowSt)

	mCopy, sCopy := it.machine, it.space.ID
	hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
		a.clickSidebarItem(panelSpaces, idx)
		a.session.SelectSpace(mCopy, sCopy)
		a.reconcileAttachments()
		a.syncPaneSizes()
		a.maybeRefreshDrawer()
		a.markFrameDirty()
	})
}

func (a *App) clickSidebarItem(p panelID, idx int) {
	a.panelCursor[p] = idx
	a.focusPanel(p)
}

func (a *App) drawHerdBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	hits.OnClick(box, func(_, _ int) {
		a.focusPanel(panelHerd)
		a.markFrameDirty()
	})
	focused := a.panelFocus == panelHerd
	borderFg := a.theme.Hairline
	if focused {
		borderFg = a.pal.Focus
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})

	terms := a.sortedHerdTerminals()
	a.drawHerdHeader(scr, box, countLiveTerminals(terms), focused, hits)
	if a.herdFolded || box.Dy() < 5 {
		return
	}
	drawBoxDivider(scr, box, box.Min.Y+2, borderSt)
	innerX, innerW := box.Min.X+1, box.Dx()-2
	activeAddr := a.activeTerminalAddr()
	cur := a.syncHerdCursor(terms)
	sel := slices.IndexFunc(terms, func(t ship.Terminal) bool { return t.Address == activeAddr })
	if focused {
		sel = cur
	}
	for i, y := listStart(len(terms), box.Dy()-4, sel), box.Min.Y+3; i < len(terms) && y < box.Max.Y-1; i, y = i+1, y+1 {
		t := &terms[i]
		a.drawHerdRow(scr, innerX, y, innerW, i, t, t.Address == activeAddr, focused && i == cur, hits)
	}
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

func (a *App) herdRowStyle(isActive, isCursor, isBlocked bool) (bg, markerFg uvColor, hasMarker, bold bool) {
	switch {
	case isCursor:
		return a.theme.CursorRowBg, a.pal.Focus, true, true
	case isActive:
		return a.theme.ActiveRowBg, a.pal.Accent, true, true
	case isBlocked:
		return a.theme.RailRedSubtle, a.theme.RailRedFg, true, false
	default:
		return a.theme.RailBg, a.theme.RailMuted, false, false
	}
}

func (a *App) drawHerdRow(scr uv.Screen, x, y, w, idx int, t *ship.Terminal, isActive, isCursor bool, hits *HitMap) {
	ts := t.TriageState()
	isBlocked := t.IsLive() && (ts == triageBlocked || ts == triageError)
	rowBg, markerFg, hasMarker, bold := a.herdRowStyle(isActive, isCursor, isBlocked)
	rowSt := uv.Style{Fg: a.pal.Text, Bg: rowBg}
	if bold {
		rowSt.Attrs |= uv.AttrBold
	}
	fillRect(scr, uv.Rect(x, y, w, 1), rowSt)
	if hasMarker {
		drawTextAt(scr, x, y, 1, "▎", uv.Style{Fg: markerFg, Bg: rowBg})
	}

	cx := x + 1
	glyph, gColor := a.triageGlyphFor(t, true)
	cx += drawTextAt(scr, cx, y, 2, glyph, uv.Style{Fg: gColor, Bg: rowBg})
	if cx < x+w {
		cx += drawTextAt(scr, cx, y, 1, " ", rowSt)
	}
	icon, brand, _ := detectProgram(t, a.cfg.IconStyle, &a.theme, &a.pal)
	if icon != "" && cx+2 < x+w {
		cx += drawTextAt(scr, cx, y, 2, icon, uv.Style{Fg: brand, Bg: rowBg})
		cx += drawTextAt(scr, cx, y, 1, " ", rowSt)
	}
	if t.IsPinned() && cx+2 < x+w {
		cx += drawTextAt(scr, cx, y, 1, "★", uv.Style{Fg: a.pal.Yellow, Bg: rowBg})
	}

	rightTag, rightFg, rightBold := herdRightTag(t, isBlocked, w, &a.theme)
	if (isActive || isCursor) && !isBlocked {
		rightFg = a.pal.Subtext // RailMuted is only tuned for the plain rail, not the raised row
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
		a.herdCursorAddr = addr
		a.clickSidebarItem(panelHerd, idx)
		a.focusOrMountTerminal(addr)
	})
}

func herdRightTag(t *ship.Terminal, isBlocked bool, rowW int, th *themeTokens) (tag string, fg uvColor, bold bool) {
	if isBlocked && rowW >= 20 {
		return " wait", th.RailRedFg, true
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

type uvColor = interface{ RGBA() (r, g, b, a uint32) }

func (a *App) sidebarSpacesList() []sidebarSpaceItem {
	var out []sidebarSpaceItem
	peers := a.session.Machines()
	machines := make([]string, 1, 1+len(peers))
	for i := range peers {
		machines = append(machines, peers[i].Name)
	}
	for _, m := range machines {
		md, ok := a.session.Doc(m)
		if !ok {
			continue
		}
		for i := range md.Doc.Spaces {
			out = append(out, sidebarSpaceItem{
				machine: m,
				space:   md.Doc.Spaces[i],
				isLocal: m == "",
			})
		}
	}
	return out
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

func repeatChar(r rune, n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]rune, n)
	for i := range b {
		b[i] = r
	}
	return string(b)
}
