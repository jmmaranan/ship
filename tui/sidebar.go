package tui

import (
	"slices"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type uvColor = interface{ RGBA() (r, g, b, a uint32) }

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
				a.focusPanelSyncActive(panelSpaces)
				a.markFrameDirty()
			case pos.In(herdRect):
				a.focusPanelSyncActive(panelHerd)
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
		minBox, padChrome := 5, 4
		if h >= 19 {
			minBox, padChrome = 7, 6
		}
		maxSp := max(minBox, h*2/5)
		spH := max(minBox, min(maxSp, spaceCount+padChrome))
		if h-spH < minBox {
			spH = max(foldedH, h-minBox)
		}
		spRect = uv.Rect(area.Min.X, area.Min.Y, area.Dx(), spH)
		herdRect = uv.Rect(area.Min.X, area.Min.Y+spH, area.Dx(), h-spH)
	}
	return spRect, herdRect
}

// panelContentRect returns the inner content origin (x, y), width w, and
// available row count visible inside a rounded Bento panel box with 1-row
// top/bottom padding (omitted in compact windows < 20 rows) and 1-column
// left/right padding below the Y+2 header divider.
func panelContentRect(box uv.Rectangle, compact bool) (x, y, w, visible int) {
	x, w = box.Min.X+1, max(1, box.Dx()-2)
	if box.Dx() >= 8 {
		x, w = box.Min.X+2, box.Dx()-4
	}
	switch {
	case !compact && box.Dy() >= 7:
		y = box.Min.Y + 4
		visible = (box.Max.Y - 2) - y
	case !compact && box.Dy() == 6:
		y = box.Min.Y + 4
		visible = (box.Max.Y - 1) - y
	case box.Dy() >= 5:
		y = box.Min.Y + 3
		visible = (box.Max.Y - 1) - y
	default:
		y = box.Min.Y + 3
		visible = 0
	}
	return x, y, w, visible
}

func (a *App) drawSpacesBox(scr uv.Screen, box uv.Rectangle, items []sidebarSpaceItem, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	hits.OnClick(box, func(_, _ int) {
		a.focusPanelSyncActive(panelSpaces)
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
	innerX, y, innerW, visible := panelContentRect(box, a.height < 20)
	if visible <= 0 {
		return
	}
	cur := a.clampPanelCursor(panelSpaces)
	activeIdx := slices.IndexFunc(items, func(it sidebarSpaceItem) bool { return it.machine == activeM && it.space.ID == activeS })
	syncListScroll(&a.spacesScroll, &a.spacesScrollManual, &a.syncSpacesScroll, &a.lastSpacesActive, activeM+"/"+activeS, activeIdx, cur, len(items), visible, focused)
	start, itemRows, more := drawerListWindow(&a.spacesScroll, len(items), visible)
	for i := start; i < len(items) && i < start+itemRows; i++ {
		isActive := items[i].machine == activeM && items[i].space.ID == activeS
		a.drawSpaceRow(scr, innerX, y, innerW, i, &items[i], isActive, focused && i == cur, hits)
		y++
	}
	if more > 0 {
		drawTextAt(scr, innerX+1, y, max(1, innerW-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, innerW-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	hits.OnWheel(box, func(_, _, delta int) {
		a.spacesScrollManual = true
		a.spacesScroll = clampScroll(a.spacesScroll-wheelScrollDelta(delta, visible), len(items), visible)
		a.markFrameDirty()
	})
}

func wheelScrollDelta(delta, visible int) int {
	if delta == 0 {
		return 0
	}
	step := max(1, min(3, visible-1))
	if delta > 0 {
		return min(delta, step)
	}
	return -min(-delta, step)
}

func syncListScroll(
	scroll *int,
	manual, syncFlag *bool,
	lastActive *string,
	activeKey string,
	activeIdx, cur, total, visible int,
	focused bool,
) {
	if activeKey != *lastActive {
		*lastActive = activeKey
		*manual = false
		if activeIdx >= 0 {
			ensureScrollShowsCursor(scroll, activeIdx, total, visible)
		}
	}
	if *syncFlag {
		*manual = false
		ensureScrollShowsCursor(scroll, cur, total, visible)
		*syncFlag = false
		return
	}
	if !*manual {
		sel := activeIdx
		if focused {
			sel = cur
		}
		if sel >= 0 {
			ensureScrollShowsCursor(scroll, sel, total, visible)
		}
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
	countFg := a.theme.RailMuted
	if focused {
		hdrFg = a.pal.Focus
		countFg = a.pal.Subtext
	}
	rightLimit := innerX + innerW - 3
	cx := innerX + 1
	cx += drawTextAt(scr, cx, hdrY, max(1, rightLimit-cx), "SPACES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	if cx < rightLimit {
		cx += drawTextAt(scr, cx, hdrY, max(0, rightLimit-cx), " "+strconv.Itoa(len(items)), uv.Style{Fg: countFg, Bg: a.theme.RailBg})
	}
	if cx+3 <= rightLimit {
		pw := drawTextAt(scr, cx, hdrY, 3, " + ", uv.Style{Fg: a.theme.GreenOnSubtle, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
		if pw > 0 {
			hits.OnClick(uv.Rect(cx, hdrY, pw, 1), func(_, _ int) { a.actionNewSpace() })
		}
		cx += pw
	}
	if a.spacesFolded && cx+1 < rightLimit {
		if name := activeSpaceName(items, activeM, activeS); name != "" {
			rem := max(0, rightLimit-cx-1)
			drawTextAt(scr, cx, hdrY, rem, truncateText(name, rem), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
		}
	}
	chevX := rightLimit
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
	countFg := a.theme.RailMuted
	if isActive {
		rowBg, rowFg, countFg, bold = a.theme.ActiveRowBg, a.pal.Text, a.theme.ActiveMuted, true
	}
	if isCursor {
		rowBg, rowFg, countFg, bold = a.theme.CursorRowBg, a.pal.Text, a.theme.CursorMuted, true
	}
	rowSt := uv.Style{Fg: rowFg, Bg: rowBg}
	if bold {
		rowSt.Attrs |= uv.AttrBold
	}
	fillRect(scr, uv.Rect(x, y, w, 1), rowSt)

	countStr := " " + strconv.Itoa(len(it.space.Tabs)) + " "
	countW := ansi.StringWidth(countStr)
	drawTextAt(scr, x+w-countW, y, countW, countStr, uv.Style{Fg: countFg, Bg: rowBg})
	label := it.space.Name
	if it.machine != "" {
		label = "◦ " + label
	}
	labelMax := max(1, w-countW-2)
	drawTextAt(scr, x+1, y, labelMax, truncateText(label, labelMax), rowSt)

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
