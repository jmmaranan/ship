package tui

import (
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

var spinnerFrames = []string{"⠖", "⠒", "⠲", "⠰", "⠴", "⠤", "⠦", "⠆"}

type uvColor = interface{ RGBA() (r, g, b, a uint32) }

type sidebarSpaceItem struct {
	machine string
	space   ship.Space
	isLocal bool
}

func countNonFirstSpacers(total int, isGroup func(int) bool) int {
	n := 0
	for i := 1; i < total; i++ {
		if isGroup(i) {
			n++
		}
	}
	return n
}

func visualRowsBetween(start, end int, isGroup func(int) bool) int {
	n := 0
	for i := start; i <= end; i++ {
		if i > start && isGroup(i) {
			n++
		}
		n++
	}
	return n
}

func panelVisualFit(start, total, visible int, isGroup func(int) bool) (end, more int) {
	if total <= 0 || visible <= 0 || start >= total {
		return start, 0
	}
	fitsAll := visualRowsBetween(start, total-1, isGroup) <= visible
	budget := visible
	if !fitsAll {
		budget = max(1, visible-1)
	}
	used := 0
	end = start
	for end < total {
		need := 1
		if end > start && isGroup(end) {
			need++
		}
		if end > start && used+need > budget {
			break
		}
		used += need
		end++
	}
	return end, max(0, total-end)
}

func panelMaxStart(total, visible int, isGroup func(int) bool) int {
	if total <= 0 || visible <= 0 {
		return 0
	}
	for s := range total {
		if end, _ := panelVisualFit(s, total, visible, isGroup); end == total {
			return s
		}
	}
	return total - 1
}

func panelVisualWindow(sc *listScroll, total, visible int, isGroup func(int) bool) (start, budget, more int) {
	if total == 0 || visible <= 0 {
		sc.offset = 0
		return 0, 0, 0
	}
	maxStart := panelMaxStart(total, visible, isGroup)
	start = max(0, min(sc.offset, maxStart))
	sc.offset = start
	_, more = panelVisualFit(start, total, visible, isGroup)
	budget = visible
	if more > 0 {
		budget = max(1, visible-1)
	}
	return start, budget, more
}

func (p *panelState) drawSidebarSpacer(scr uv.Screen, x, y, w int, hits *HitMap) {
	fillRect(scr, uv.Rect(x, y, w, 1), uv.Style{Bg: p.app.theme.RailBg})
	hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {})
}

func (p *panelState) drawSidebar(scr uv.Screen, area, gap uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 6 || area.Dy() < 6 {
		return
	}
	items := p.sidebarSpacesList()
	rows := p.spaces.buildRows(items)
	rowCount := len(rows) + countNonFirstSpacers(len(rows), func(i int) bool { return rows[i].kind == spacesRowGroup })
	spRect, herdRect := allocateSidebarBoxes(area, rowCount, p.spacesFolded, p.herdFolded)
	p.drawSpacesBox(scr, spRect, items, hits)
	p.drawHerdBox(scr, herdRect, hits)

	// 2-col drag-resize zone across right border of sidebar + 1-col breathing gutter.
	dragW := 1
	if !gap.Empty() {
		dragW = 2
	}
	dragRect := uv.Rect(area.Max.X-1, area.Min.Y, dragW, area.Dy())
	a := p.app
	hits.OnDrag(dragRect, func(startX, startY int) (func(int, int), func(int, int)) {
		origW := a.cfg.SidebarWidth
		moved := false
		onMove := func(x, _ int) {
			if x != startX {
				moved = true
			}
			nextW := max(18, min(60, a.comp.width-25, origW+(x-startX)))
			if nextW != a.cfg.SidebarWidth {
				a.cfg.SidebarWidth = nextW
				p.reconcileFocus()
				a.syncPaneSizes()
				a.loop.markFrameDirty()
			}
		}
		onEnd := func(_, _ int) {
			if moved {
				return
			}
			pos := uv.Pos(startX, startY)
			switch {
			case pos.In(spRect):
				p.focusPanelSyncActive(panelSpaces)
				a.loop.markFrameDirty()
			case pos.In(herdRect):
				p.focusPanelSyncActive(panelHerd)
				a.loop.markFrameDirty()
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
			minBox, padChrome = 6, 5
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
// left/right padding directly below the Y+1 header row.
func panelContentRect(box uv.Rectangle, compact bool) (x, y, w, visible int) {
	x, w = box.Min.X+1, max(1, box.Dx()-2)
	if box.Dx() >= 8 {
		x, w = box.Min.X+2, box.Dx()-4
	}
	switch {
	case !compact && box.Dy() >= 6:
		y = box.Min.Y + 3
		visible = (box.Max.Y - 2) - y
	case !compact && box.Dy() == 5:
		y = box.Min.Y + 3
		visible = (box.Max.Y - 1) - y
	case box.Dy() >= 4:
		y = box.Min.Y + 2
		visible = (box.Max.Y - 1) - y
	default:
		y = box.Min.Y + 2
		visible = 0
	}
	return x, y, w, visible
}

func (p *panelState) drawSpacesBox(scr uv.Screen, box uv.Rectangle, items []sidebarSpaceItem, hits *HitMap) {
	p.spaces.drawBox(scr, box, items, hits)
}

// listScroll unifies manual/auto scroll tracking across SPACES, HERD, FILES,
// and CHANGES lists.
type listScroll struct {
	offset      int
	manual      bool
	syncNext    bool
	lastActive  string
	lastVisible int
}

type listScrollSync struct {
	activeKey string
	activeIdx int
	cursor    int
	total     int
	visible   int
	focused   bool
}

func (ls *listScroll) syncCursorOnly(cursor, total, visible int) {
	if ls.syncNext {
		ensureScrollShowsCursor(&ls.offset, cursor, total, visible)
		ls.syncNext = false
	}
}

func (ls *listScroll) window(total, visible int) (start, itemRows, more int) {
	ls.lastVisible = visible
	return drawerListWindow(&ls.offset, total, visible)
}

func (ls *listScroll) cursorVisible(cursor int) bool {
	if ls.lastVisible <= 0 {
		return false
	}
	return cursor >= ls.offset && cursor < ls.offset+ls.lastVisible
}

func (ls *listScroll) ensureSpacerTarget(target, total, visible int, isGroup func(int) bool) {
	maxStart := panelMaxStart(total, visible, isGroup)
	ls.offset = max(0, min(ls.offset, maxStart))
	if target < 0 || target >= total {
		return
	}
	if target < ls.offset {
		ls.offset = target
		return
	}
	for ls.offset < maxStart {
		if end, _ := panelVisualFit(ls.offset, total, visible, isGroup); target < end {
			return
		}
		ls.offset++
	}
}

func (ls *listScroll) syncWithSpacers(opts listScrollSync, isGroup func(int) bool) {
	maxStart := panelMaxStart(opts.total, opts.visible, isGroup)
	if opts.activeKey != ls.lastActive {
		ls.lastActive = opts.activeKey
		ls.manual = false
		if opts.activeIdx >= 0 {
			ls.ensureSpacerTarget(opts.activeIdx, opts.total, opts.visible, isGroup)
		}
	}
	if ls.syncNext {
		ls.manual = false
		ls.ensureSpacerTarget(opts.cursor, opts.total, opts.visible, isGroup)
		ls.syncNext = false
		return
	}
	ls.offset = max(0, min(ls.offset, maxStart))
	if !ls.manual {
		sel := opts.activeIdx
		if opts.focused {
			sel = opts.cursor
		}
		if sel >= 0 {
			ls.ensureSpacerTarget(sel, opts.total, opts.visible, isGroup)
		}
	}
}

func (ls *listScroll) wheelWithSpacers(delta, total, visible int, isGroup func(int) bool) {
	maxStart := panelMaxStart(total, visible, isGroup)
	ls.manual = true
	ls.offset = max(0, min(maxStart, ls.offset-wheelScrollDelta(delta, visible)))
}

func (ls *listScroll) wheel(delta, total, visible int, markManual bool) {
	if markManual {
		ls.manual = true
	}
	ls.offset = clampScroll(ls.offset-wheelScrollDelta(delta, visible), total, visible)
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

func (p *panelState) drawSpacesHeader(
	scr uv.Screen,
	box uv.Rectangle,
	items []sidebarSpaceItem,
	activeName string,
	focused bool,
	hits *HitMap,
) {
	a := p.app
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1
	hdrFg := a.pal.Text
	countFg := a.theme.RailMuted
	if focused {
		hdrFg = focusTextFg(a.pal.Focus, a.theme.RailBg, a.pal.Text)
		countFg = a.pal.Subtext
	}
	mobile := a.isMobile()
	rightLimit := innerX + innerW
	if !mobile {
		rightLimit = innerX + innerW - 3
	}
	cx := innerX + 1
	cx += drawTextAt(scr, cx, hdrY, max(1, rightLimit-cx), "SPACES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	if cx < rightLimit {
		cx += drawTextAt(scr, cx, hdrY, max(0, rightLimit-cx), " "+strconv.Itoa(len(items)), uv.Style{Fg: countFg, Bg: a.theme.RailBg})
	}
	if cx+3 <= rightLimit {
		pw := drawTextAt(scr, cx, hdrY, 3, " + ", uv.Style{Fg: a.theme.GreenOnSubtle, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
		if pw > 0 {
			hits.OnClick(uv.Rect(cx, hdrY, pw, 1), func(_, _ int) { a.sync.actionNewSpace() })
		}
		cx += pw
	}
	if !mobile && p.spacesFolded && cx+1 < rightLimit && activeName != "" {
		rem := max(0, rightLimit-cx-1)
		drawTextAt(scr, cx, hdrY, rem, truncateText(activeName, rem), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	if !mobile {
		chevX := rightLimit
		drawTextAt(scr, chevX, hdrY, 3, foldChevron(p.spacesFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
		hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) {
			p.spacesFolded = !p.spacesFolded
			a.loop.markFrameDirty()
		})
	}
}

func activeSpaceName(items []sidebarSpaceItem, activeM, activeS string) string {
	for i := range items {
		if items[i].machine == activeM && items[i].space.ID == activeS {
			return items[i].space.Name
		}
	}
	return ""
}

func (p *panelState) clickSidebarItem(id panelID, idx int) {
	p.cursor[id] = idx
	p.focusPanel(id)
}

func (p *panelState) sidebarSpacesList() []sidebarSpaceItem {
	var out []sidebarSpaceItem
	sess := p.app.session
	peers := sess.Machines()
	machines := make([]string, 1, 1+len(peers))
	for i := range peers {
		machines = append(machines, peers[i].Name)
	}
	for _, m := range machines {
		md, ok := sess.Doc(m)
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
