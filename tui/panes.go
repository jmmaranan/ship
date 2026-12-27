package tui

import (
	"fmt"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

type stackGroup struct {
	nodeID   string
	members  []string
	activeID string
	union    uv.Rectangle
}

type paneCardMeta struct {
	icon      string
	iconColor uvColor
	name      string
	addr      string
}

func (a *App) drawPaneLayer(scr uv.Screen, area uv.Rectangle, hits *HitMap) ([]visiblePanePlacement, *uv.Cursor) {
	if area.Empty() {
		return nil, nil
	}
	tiles, dividers := a.session.SolveActiveTabSeam(toShipRect(area))
	if len(tiles) == 0 {
		msg := "No active pane. Press prefix+c to open a tab or prefix+shift+n for a space."
		drawTextAt(scr, area.Min.X+2, area.Min.Y+max(0, area.Dy()/2), max(1, area.Dx()-4), msg, uv.Style{Fg: a.pal.Muted, Bg: a.theme.CanvasBg})
		return nil, nil
	}

	machine, _, tabID, activeNodeID := a.session.ActiveCursor()
	a.updateRuntimeVisibility(tiles)
	stackGroups, stackHeaderRow := buildStackGroups(tiles)

	var visPanes []visiblePanePlacement
	var activeCur *uv.Cursor
	for _, tp := range tiles {
		isFocused := tp.NodeID == activeNodeID
		tileRect := toUVRect(tp.Rect)
		hasStackHeader := stackHeaderRow[tp.NodeID]
		cardRect, innerRect := paneCardInner(tileRect, hasStackHeader)
		a.drawPaneCardFrame(scr, cardRect, tp.TerminalAddr, isFocused, hits, machine, tp.NodeID)
		if innerRect.Empty() {
			continue
		}
		hits.OnPaneBody(innerRect, tp.TerminalAddr)
		if vp, cur := a.drawPaneBody(scr, innerRect, tp.TerminalAddr, isFocused); vp != nil {
			visPanes = append(visPanes, *vp)
			if isFocused {
				activeCur = cur
			}
		}
		a.drawPaneRecoveryBanner(scr, innerRect, tp.TerminalAddr, isFocused)
	}
	a.registerSeamDrags(dividers, tiles, machine, tabID, hits)
	// Last, so a stack's tabs win over the seam they sit on.
	a.drawStackHeaders(scr, stackGroups, machine, hits)
	return visPanes, activeCur
}

func (a *App) updateRuntimeVisibility(tiles []ship.TilePlacement) {
	visSet := make(map[string]bool, len(tiles))
	for _, tp := range tiles {
		visSet[tp.TerminalAddr] = true
	}
	for addr, rt := range a.runtimes {
		rt.visible.Store(visSet[addr])
	}
}

func paneCardInner(tile uv.Rectangle, hasStackHeader bool) (card, inner uv.Rectangle) {
	if tile.Empty() {
		return uv.Rectangle{}, uv.Rectangle{}
	}
	card = tile
	if hasStackHeader && tile.Dy() >= 2 {
		card = uv.Rect(tile.Min.X, tile.Min.Y+1, tile.Dx(), tile.Dy()-1)
	}
	if card.Dx() >= 4 && card.Dy() >= 3 {
		inner = uv.Rect(card.Min.X+1, card.Min.Y+1, card.Dx()-2, card.Dy()-2)
		return card, inner
	}
	return card, card
}

func (a *App) resolvePaneCardMeta(addr string) paneCardMeta {
	m := paneCardMeta{
		iconColor: a.theme.CanvasMuted,
		name:      addr,
		addr:      addr,
	}
	term, ok := a.session.Terminal(addr)
	if !ok {
		return m
	}
	ts := term.TriageState()
	if !term.IsLive() || term.IsLost() || ts == triageWorking || ts == triageBlocked || ts == triageError {
		m.icon, m.iconColor = a.triageGlyphFor(&term, false)
	} else {
		icon, brand, _ := detectProgram(&term, a.cfg.IconStyle, &a.theme, &a.pal)
		m.icon = icon
		if icon == specShell.unicode || icon == specShell.nerd {
			m.iconColor = a.theme.GreenOnSubtle
		} else {
			m.iconColor = brand
		}
	}

	_, _, shortName := detectProgram(&term, a.cfg.IconStyle, &a.theme, &a.pal)
	switch {
	case term.Name != nil && strings.TrimSpace(*term.Name) != "":
		m.name = strings.TrimSpace(*term.Name)
	case shortName != "":
		m.name = shortName
	default:
		m.name = term.DisplayName()
	}
	return m
}

func (a *App) drawPaneCardFrame(
	scr uv.Screen,
	card uv.Rectangle,
	addr string,
	focused bool,
	hits *HitMap,
	machine, nodeID string,
) {
	if card.Dx() < 4 || card.Dy() < 3 {
		return
	}
	borderFg := a.theme.Hairline
	if focused {
		borderFg = a.pal.Focus
		if a.panelFocus != panelNone {
			borderFg = a.pal.Accent
		}
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.CanvasBg}
	fillSt := uv.Style{Fg: a.pal.Text, Bg: a.theme.CanvasBg}
	drawRoundedBox(scr, card, borderSt, fillSt)

	meta := a.resolvePaneCardMeta(addr)
	topY := card.Min.Y
	rightLimit := card.Max.X - 2

	// Top-right inset: " <addr> ─╮"
	addrText := truncateText(meta.addr, max(1, card.Dx()/3))
	addrW := ansi.StringWidth(addrText)
	addrX := card.Max.X - 2 - addrW - 1
	if addrX > card.Min.X+4 {
		addrSt := uv.Style{Fg: a.theme.CanvasMuted, Bg: a.theme.CanvasBg}
		if focused {
			addrSt = uv.Style{Fg: borderFg, Bg: a.theme.CanvasBg, Attrs: uv.AttrBold}
		}
		drawTextAt(scr, addrX-1, topY, 1, " ", borderSt)
		drawTextAt(scr, addrX, topY, addrW, addrText, addrSt)
		drawTextAt(scr, addrX+addrW, topY, 1, " ", borderSt)
		rightLimit = addrX - 2
	}

	// Top-left inset: "╭─ <icon> ─ <name> "
	a.drawCardTopLeft(scr, card.Min.X+2, topY, rightLimit, &meta, borderSt, focused)

	hits.OnClick(uv.Rect(card.Min.X, topY, card.Dx(), 1), func(_, _ int) {
		a.panelFocus = panelNone
		a.focusNodeByID(machine, nodeID)
	})
}

func (a *App) drawCardTopLeft(
	scr uv.Screen,
	x, y, rightLimit int,
	meta *paneCardMeta,
	borderSt uv.Style,
	focused bool,
) {
	if x >= rightLimit {
		return
	}
	drawTextAt(scr, x, y, 1, " ", borderSt)
	x++
	if meta.icon != "" && x+3 < rightLimit {
		x += drawTextAt(scr, x, y, rightLimit-x, meta.icon, uv.Style{Fg: meta.iconColor, Bg: a.theme.CanvasBg})
		if x+3 < rightLimit {
			x += drawTextAt(scr, x, y, rightLimit-x, " ─ ", borderSt)
		}
	}
	nameSt := uv.Style{Fg: a.pal.Subtext, Bg: a.theme.CanvasBg}
	if focused {
		nameSt = uv.Style{Fg: a.pal.Text, Bg: a.theme.CanvasBg, Attrs: uv.AttrBold}
	}
	nameMax := max(0, rightLimit-x-1)
	if nameMax == 0 {
		return
	}
	w := drawTextAt(scr, x, y, nameMax, truncateText(meta.name, nameMax), nameSt)
	if x+w < rightLimit {
		drawTextAt(scr, x+w, y, 1, " ", borderSt)
	}
}

func (a *App) registerSeamDrags(
	dividers []ship.SplitDivider,
	tiles []ship.TilePlacement,
	machine, tabID string,
	hits *HitMap,
) {
	for i := range dividers {
		d := dividers[i]
		r := toUVRect(d.Rect)
		if r.Empty() {
			continue
		}
		dragFn := a.dividerDragHandler(&d, machine, tabID)
		if d.Axis == ship.NodeRow {
			hits.OnDrag(r, dragFn)
			continue
		}
		// Horizontal seam straddles upper ╰──╯ (r.Min.Y) and lower ╭──╮ (r.Min.Y+1).
		// Pressing on the lower card's top border focuses that lower pane AND resizes on drag.
		lowerY := r.Min.Y + 1
		tilesCopy := tiles
		hits.OnDrag(r, func(startX, startY int) (func(int, int), func(int, int)) {
			if startY == lowerY {
				if nodeID := findTileAt(tilesCopy, startX, lowerY); nodeID != "" {
					a.panelFocus = panelNone
					a.focusNodeByID(machine, nodeID)
				}
			}
			return dragFn(startX, startY)
		})
	}
}

func findTileAt(tiles []ship.TilePlacement, x, y int) string {
	for i := range tiles {
		r := toUVRect(tiles[i].Rect)
		if uv.Pos(x, y).In(r) {
			return tiles[i].NodeID
		}
	}
	return ""
}

func (a *App) dividerDragHandler(d *ship.SplitDivider, machine, tabID string) func(int, int) (func(int, int), func(int, int)) {
	isRow := d.Axis == ship.NodeRow
	divCopy := *d
	return func(startX, startY int) (func(int, int), func(int, int)) {
		last := startY
		if isRow {
			last = startX
		}
		return func(x, y int) {
			cur := y
			if isRow {
				cur = x
			}
			delta := cur - last
			if delta == 0 {
				return
			}
			if a.session.ResizeDivider(machine, tabID, divCopy.ParentID, divCopy.Index, delta, divCopy.SpanCells) {
				last = cur
				a.syncPaneSizes()
				a.markFrameDirty()
			}
		}, nil
	}
}

func (a *App) drawPaneBody(scr uv.Screen, innerRect uv.Rectangle, addr string, isFocused bool) (*visiblePanePlacement, *uv.Cursor) {
	rt := a.runtimes[addr]
	if rt == nil {
		return nil, nil
	}
	if rt.isRefused() {
		msg := "[current ship host terminal — self-attach suppressed]"
		drawTextAt(scr, innerRect.Min.X+1, innerRect.Min.Y+max(0, innerRect.Dy()/2), max(1, innerRect.Dx()-2), truncateText(msg, max(1, innerRect.Dx()-2)), uv.Style{Fg: a.theme.YellowOnSubtle, Bg: a.theme.CanvasBg})
		return nil, nil
	}
	cur := a.blitPane(scr, rt, innerRect, isFocused)
	vp := visiblePanePlacement{rt: rt, inner: innerRect}
	return &vp, cur
}

func buildStackGroups(tiles []ship.TilePlacement) (groups []stackGroup, headerOwned map[string]bool) {
	order := make([]string, 0)
	byID := make(map[string]*stackGroup)
	headerOwned = make(map[string]bool)
	for _, tp := range tiles {
		if tp.StackNodeID == "" {
			continue
		}
		r := toUVRect(tp.Rect)
		grp, ok := byID[tp.StackNodeID]
		if !ok {
			grp = &stackGroup{
				nodeID:   tp.StackNodeID,
				members:  tp.StackMembers,
				activeID: tp.ActiveID,
				union:    r,
			}
			byID[tp.StackNodeID] = grp
			order = append(order, tp.StackNodeID)
		} else {
			grp.union = grp.union.Union(r)
		}
	}
	out := make([]stackGroup, 0, len(order))
	for _, id := range order {
		grp := byID[id]
		out = append(out, *grp)
		for _, tp := range tiles {
			if tp.StackNodeID == id && tp.Rect.Y == grp.union.Min.Y {
				headerOwned[tp.NodeID] = true
			}
		}
	}
	return out, headerOwned
}

func (a *App) drawStackHeaders(scr uv.Screen, groups []stackGroup, machine string, hits *HitMap) {
	md, _ := a.session.Doc(machine)
	for _, grp := range groups {
		if grp.union.Empty() {
			continue
		}
		bar := uv.Rect(grp.union.Min.X, grp.union.Min.Y, grp.union.Dx(), 1)
		fillRect(scr, bar, uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})

		x := bar.Min.X
		for idx, memberID := range grp.members {
			if x >= bar.Max.X {
				break
			}
			label := stackMemberLabel(&md.Doc, machine, memberID, idx+1)
			fg, bg, bold := a.pal.Subtext, a.theme.ChipBg, false
			if memberID == grp.activeID {
				fg, bg, bold = contrastInk(a.pal.Focus), a.pal.Focus, true
			}
			w := drawPill(scr, x, bar.Min.Y, bar.Max.X-x, label, fg, bg, a.theme.BarBg, bold, a.cfg.PillStyle)
			if w > 0 {
				mCopy, idCopy := machine, memberID
				hits.OnClick(uv.Rect(x, bar.Min.Y, w, 1), func(_, _ int) {
					a.panelFocus = panelNone
					a.focusNodeByID(mCopy, idCopy)
				})
			}
			x += w + 1
		}
	}
}

func stackMemberLabel(doc *ship.LayoutDoc, machine, memberID string, num int) string {
	for i := range doc.Spaces {
		for j := range doc.Spaces[i].Tabs {
			if n := doc.Spaces[i].Tabs[j].Root.FindByID(memberID); n != nil {
				if n.Title != "" {
					return truncateText(strconv.Itoa(num)+":"+n.Title, 18)
				}
				if leaf := n.DescendFocus(); leaf != nil && leaf.Content != nil && leaf.Content.Terminal != "" {
					return truncateText(strconv.Itoa(num)+":"+ship.QualifyAddr(leaf.Content.Terminal, machine), 18)
				}
			}
		}
	}
	return strconv.Itoa(num) + ":" + truncateText(memberID, 12)
}

func (a *App) blitPane(scr uv.Screen, rt *paneRuntime, inner uv.Rectangle, focused bool) *uv.Cursor {
	cur := rt.vt.Blit(scr, inner, vt.BlitOptions{
		DimInactive: a.cfg.DimInactivePanes && !focused,
	})
	if !focused || !cur.Visible {
		return nil
	}
	return &uv.Cursor{
		Position: uv.Pos(cur.X, cur.Y),
		Color:    cur.Color,
		Shape:    cur.Shape,
		Blink:    cur.Blink,
	}
}

func (a *App) drawPaneRecoveryBanner(scr uv.Screen, inner uv.Rectangle, addr string, focused bool) {
	term, ok := a.session.Terminal(addr)
	if !ok {
		return
	}
	var msg string
	switch {
	case term.IsLost():
		msg = " [lost] Enter: respawn shell · x: close pane "
	case !term.IsLive():
		code := ""
		if term.ExitCode != nil {
			code = fmt.Sprintf(" (exit %d)", *term.ExitCode)
		}
		msg = fmt.Sprintf(" [finished%s] Enter: respawn shell · x: close pane ", code)
	default:
		return
	}
	y := inner.Max.Y - 1
	bg := a.theme.YellowSubtle
	fg := a.theme.YellowOnSubtle
	if focused {
		bg = a.pal.Yellow
		fg = contrastInk(a.pal.Yellow)
	}
	st := uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold}
	fillRect(scr, uv.Rect(inner.Min.X, y, inner.Dx(), 1), st)
	drawTextAt(scr, inner.Min.X, y, inner.Dx(), truncateText(msg, inner.Dx()), st)
}
