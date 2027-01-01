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

type paneCardDraw struct {
	card        uv.Rectangle
	addr        string
	focused     bool
	machine     string
	nodeID      string
	mobileBadge string
}

func (a *App) solvePaneLayer(area uv.Rectangle) (tiles []ship.TilePlacement, dividers []ship.SplitDivider, mobileBadge string) {
	if !a.isMobile() {
		tiles, dividers = a.session.SolveActiveTabSeam(toShipRect(area))
		return tiles, dividers, ""
	}
	tiles, totalPanes, activeIdx := a.activeMobileTiles(area)
	if totalPanes > 1 {
		mobileBadge = strconv.Itoa(activeIdx+1) + "/" + strconv.Itoa(totalPanes)
	}
	return tiles, nil, mobileBadge
}

func (c *outerCompositor) drawPaneLayer(scr uv.Screen, area uv.Rectangle, hits *HitMap) ([]visiblePanePlacement, *uv.Cursor) {
	if area.Empty() {
		return nil, nil
	}
	a := c.app
	mobile := a.isMobile()
	tiles, dividers, mobileBadge := a.solvePaneLayer(area)
	if len(tiles) == 0 {
		msg := "No active pane. Press prefix+c to open a tab or prefix+shift+n for a space."
		drawTextAt(scr, area.Min.X+2, area.Min.Y+max(0, area.Dy()/2), max(1, area.Dx()-4), msg, uv.Style{Fg: a.pal.Muted, Bg: a.theme.CanvasBg})
		return nil, nil
	}

	machine, _, tabID, activeNodeID := a.session.ActiveCursor()
	updateRuntimeVisibility(a.runtimes, tiles)
	var stackGroups []stackGroup
	var stackHeaderRow map[string]bool
	if !mobile {
		stackGroups, stackHeaderRow = buildStackGroups(tiles)
	}

	var visPanes []visiblePanePlacement
	var activeCur *uv.Cursor
	for _, tp := range tiles {
		isFocused := tp.NodeID == activeNodeID
		cardRect, innerRect := paneCardInner(toUVRect(tp.Rect), stackHeaderRow[tp.NodeID])
		c.drawPaneCardFrame(scr, &paneCardDraw{
			card: cardRect, addr: tp.TerminalAddr, focused: isFocused,
			machine: machine, nodeID: tp.NodeID, mobileBadge: mobileBadge,
		}, hits)
		if innerRect.Empty() {
			continue
		}
		hits.OnPaneBody(innerRect, tp.TerminalAddr)
		if vp, cur := c.drawPaneBody(scr, innerRect, tp.TerminalAddr, isFocused); vp != nil {
			visPanes = append(visPanes, *vp)
			if isFocused {
				activeCur = cur
			}
		}
		c.drawPaneRecoveryBanner(scr, innerRect, tp.TerminalAddr, isFocused)
	}
	if !mobile {
		c.registerSeamDrags(dividers, tiles, machine, tabID, hits)
		c.drawStackHeaders(scr, stackGroups, machine, hits)
	}
	return visPanes, activeCur
}

func updateRuntimeVisibility(runtimes map[string]*paneRuntime, tiles []ship.TilePlacement) {
	visSet := make(map[string]bool, len(tiles))
	for _, tp := range tiles {
		visSet[tp.TerminalAddr] = true
	}
	for addr, rt := range runtimes {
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
	if card.Dx() < 4 || card.Dy() < 3 {
		return card, card
	}
	switch card.Dy() {
	case 3:
		return card, uv.Rect(card.Min.X+1, card.Min.Y+1, card.Dx()-2, 1)
	case 4, 5:
		return card, uv.Rect(card.Min.X+1, card.Min.Y+2, card.Dx()-2, card.Dy()-3)
	default:
		return card, uv.Rect(card.Min.X+1, card.Min.Y+3, card.Dx()-2, card.Dy()-4)
	}
}

func (c *outerCompositor) resolvePaneCardMeta(addr string) paneCardMeta {
	a := c.app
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
		m.icon, m.iconColor = a.panels.triageGlyphFor(&term, false)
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
	case term.Labels != nil && strings.TrimSpace(term.Labels[ship.LabelTitle]) != "":
		m.name = strings.TrimSpace(term.Labels[ship.LabelTitle])
	case term.Name != nil && strings.TrimSpace(*term.Name) != "":
		m.name = strings.TrimSpace(*term.Name)
	case shortName != "":
		m.name = shortName
	default:
		m.name = term.DisplayName()
	}
	return m
}

func (c *outerCompositor) drawPaneCardFrame(scr uv.Screen, d *paneCardDraw, hits *HitMap) {
	card := d.card
	if card.Dx() < 4 || card.Dy() < 3 {
		return
	}
	a := c.app
	borderFg := a.theme.Hairline
	if d.focused {
		borderFg = a.pal.Focus
		if a.panels.focus != panelNone {
			borderFg = a.pal.Accent
		}
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.CanvasBg}
	fillSt := uv.Style{Fg: a.pal.Text, Bg: a.theme.CanvasBg}
	drawStyledBox(scr, card, a.cfg.BorderStyle, borderSt, fillSt)

	chromeH := 1
	if card.Dy() >= 6 {
		chromeH = 3
	} else if card.Dy() >= 4 {
		chromeH = 2
	}
	machine, nodeID := d.machine, d.nodeID
	hits.OnClick(uv.Rect(card.Min.X, card.Min.Y, card.Dx(), chromeH), func(_, _ int) {
		a.panels.focus = panelNone
		a.focusNodeByID(machine, nodeID)
	})
	if card.Dy() < 4 {
		return
	}

	meta := c.resolvePaneCardMeta(d.addr)
	titleY := card.Min.Y + 1
	railMaxX := card.Max.X - 2
	rightLimit := railMaxX

	// Right-aligned <addr> anchored flush to railMaxX on the inward title bar.
	addrText := truncateText(meta.addr, max(1, card.Dx()/3))
	addrW := ansi.StringWidth(addrText)
	addrX := railMaxX - addrW
	if addrX > card.Min.X+3 {
		addrSt := uv.Style{Fg: a.theme.CanvasMuted, Bg: a.theme.CanvasBg}
		if d.focused {
			addrSt = uv.Style{Fg: focusTextFg(borderFg, a.theme.CanvasBg, a.pal.Text), Bg: a.theme.CanvasBg, Attrs: uv.AttrBold}
		}
		drawTextAt(scr, addrX, titleY, addrW, addrText, addrSt)
		rightLimit = addrX - 1
	}

	// Mobile pane-count indicator ("1/2") and scroll badge sit to the left of <addr>.
	badgeX, badgeW, rightLimit := c.placeMobileBadge(card.Min.X, rightLimit, d.mobileBadge)
	rightLimit = c.drawScrollBadge(scr, card.Min.X, titleY, rightLimit, d.addr, d.focused)

	// Left-aligned icon + name inside [card.Min.X+2 .. rightLimit).
	c.drawCardTopLeft(scr, uv.Rect(card.Min.X+2, titleY, max(0, rightLimit-(card.Min.X+2)), 1), &meta, d.focused)

	// Register badge HitMap target AFTER header click target so taps cycle panes.
	if badgeX > 0 {
		badgeSt := uv.Style{Fg: modePillFg(a.pal.Focus), Bg: a.pal.Focus, Attrs: uv.AttrBold}
		drawTextAt(scr, badgeX, titleY, badgeW, d.mobileBadge, badgeSt)
		hits.OnClick(uv.Rect(badgeX, titleY, badgeW, 1), func(_, _ int) {
			c.cycleMobilePane(1)
		})
	}
}

func (c *outerCompositor) drawCardTopLeft(scr uv.Screen, span uv.Rectangle, meta *paneCardMeta, focused bool) {
	a := c.app
	x, y, rightLimit := span.Min.X, span.Min.Y, span.Max.X
	if x >= rightLimit {
		return
	}
	if meta.icon != "" && x+2 < rightLimit {
		x += drawTextAt(scr, x, y, rightLimit-x, meta.icon, uv.Style{Fg: meta.iconColor, Bg: a.theme.CanvasBg})
		if x+1 < rightLimit {
			x += drawTextAt(scr, x, y, 1, " ", uv.Style{Bg: a.theme.CanvasBg})
		}
	}
	nameSt := uv.Style{Fg: a.pal.Subtext, Bg: a.theme.CanvasBg}
	if focused {
		nameSt = uv.Style{Fg: a.pal.Text, Bg: a.theme.CanvasBg, Attrs: uv.AttrBold}
	}
	nameMax := max(0, rightLimit-x)
	if nameMax == 0 {
		return
	}
	drawTextAt(scr, x, y, nameMax, truncateText(meta.name, nameMax), nameSt)
}

func (c *outerCompositor) registerSeamDrags(
	dividers []ship.SplitDivider,
	tiles []ship.TilePlacement,
	machine, tabID string,
	hits *HitMap,
) {
	a := c.app
	for i := range dividers {
		d := dividers[i]
		r := toUVRect(d.Rect)
		if r.Empty() {
			continue
		}
		dragFn := c.dividerDragHandler(&d, machine, tabID)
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
					a.panels.focus = panelNone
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

func (c *outerCompositor) dividerDragHandler(d *ship.SplitDivider, machine, tabID string) func(int, int) (func(int, int), func(int, int)) {
	a := c.app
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
				a.loop.markFrameDirty()
			}
		}, nil
	}
}

func (c *outerCompositor) drawPaneBody(scr uv.Screen, innerRect uv.Rectangle, addr string, isFocused bool) (*visiblePanePlacement, *uv.Cursor) {
	a := c.app
	rt := a.runtimes[addr]
	if rt == nil {
		return nil, nil
	}
	if rt.isRefused() {
		msg := "[current ship host terminal — self-attach suppressed]"
		drawTextAt(scr, innerRect.Min.X+1, innerRect.Min.Y+max(0, innerRect.Dy()/2), max(1, innerRect.Dx()-2), truncateText(msg, max(1, innerRect.Dx()-2)), uv.Style{Fg: a.theme.YellowOnSubtle, Bg: a.theme.CanvasBg})
		return nil, nil
	}
	cur := blitPane(scr, rt, innerRect, isFocused, a.cfg.DimInactivePanes)
	vp := visiblePanePlacement{rt: rt, inner: innerRect}
	return &vp, cur
}

func buildStackGroups(tiles []ship.TilePlacement) (groups []stackGroup, headerOwned map[string]bool) {
	order := make([]string, 0)
	byID := make(map[string]*stackGroup)
	headerOwned = make(map[string]bool)
	for _, tp := range tiles {
		if tp.StackNodeID == "" || len(tp.StackMembers) <= 1 {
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

func (c *outerCompositor) placeMobileBadge(cardMinX, rightLimit int, mobileBadge string) (badgeX, badgeW, nextLimit int) {
	if mobileBadge == "" {
		return 0, 0, rightLimit
	}
	badgeW = ansi.StringWidth(mobileBadge)
	if cand := rightLimit - badgeW; cand > cardMinX+2 {
		return cand, badgeW, cand - 1
	}
	return 0, 0, rightLimit
}

func (c *outerCompositor) drawScrollBadge(scr uv.Screen, cardMinX, titleY, rightLimit int, addr string, focused bool) int {
	scrollLbl := c.paneScrollBadge(addr, focused)
	if scrollLbl == "" {
		return rightLimit
	}
	sw := ansi.StringWidth(scrollLbl)
	sx := rightLimit - sw
	if sx <= cardMinX+2 {
		return rightLimit
	}
	a := c.app
	scrollSt := uv.Style{Fg: modePillFg(a.pal.Accent), Bg: a.pal.Accent, Attrs: uv.AttrBold}
	drawTextAt(scr, sx, titleY, sw, scrollLbl, scrollSt)
	return sx - 1
}

func (c *outerCompositor) paneScrollBadge(addr string, focused bool) string {
	rt := c.app.runtimes[addr]
	if rt == nil {
		return ""
	}
	off := rt.vt.ScrollOffset()
	if off > 0 {
		return fmt.Sprintf(" SCROLL +%d ", off)
	}
	if focused && c.app.input.scrollMode {
		return " SCROLL "
	}
	return ""
}

func (c *outerCompositor) drawStackHeaders(scr uv.Screen, groups []stackGroup, machine string, hits *HitMap) {
	a := c.app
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
			label := c.stackMemberLabel(&md.Doc, machine, memberID, idx+1)
			fg, bg, bold := ensureContrast(a.pal.Subtext, a.theme.ChipBg, a.pal.Text, contrastInk(a.theme.ChipBg), minInactiveContrast), a.theme.ChipBg, false
			if memberID == grp.activeID {
				fg, bg, bold = modePillFg(a.pal.Focus), a.pal.Focus, true
			}
			w := drawPill(scr, x, bar.Min.Y, bar.Max.X-x, &pillSpec{
				text:    label,
				fg:      fg,
				bg:      bg,
				outerBg: a.theme.BarBg,
				bold:    bold,
				style:   a.cfg.PillStyle,
			})
			if w > 0 {
				mCopy, idCopy := machine, memberID
				hits.OnClick(uv.Rect(x, bar.Min.Y, w, 1), func(_, _ int) {
					a.panels.focus = panelNone
					a.focusNodeByID(mCopy, idCopy)
				})
			}
			x += w + 1
		}
	}
}

func (c *outerCompositor) stackMemberLabel(doc *ship.LayoutDoc, machine, memberID string, num int) string {
	prefix := "s" + strconv.Itoa(num) + ":"
	for i := range doc.Spaces {
		for j := range doc.Spaces[i].Tabs {
			n := doc.Spaces[i].Tabs[j].Root.FindByID(memberID)
			if n == nil {
				continue
			}
			if n.Title != "" {
				return truncateText(prefix+n.Title, 18)
			}
			if leaf := n.DescendFocus(); leaf != nil && leaf.Content != nil && leaf.Content.Terminal != "" {
				if lbl := c.resolvePaneShortLabel(machine, leaf.Content.Terminal); lbl != "" {
					return truncateText(prefix+lbl, 18)
				}
				_, localID := ship.SplitAddr(leaf.Content.Terminal)
				return truncateText(prefix+localID, 18)
			}
		}
	}
	return prefix + truncateText(memberID, 12)
}

func blitPane(scr uv.Screen, rt *paneRuntime, inner uv.Rectangle, focused, dimInactive bool) *uv.Cursor {
	cur := rt.vt.Blit(scr, inner, vt.BlitOptions{
		DimInactive: dimInactive && !focused,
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

func (c *outerCompositor) drawPaneRecoveryBanner(scr uv.Screen, inner uv.Rectangle, addr string, focused bool) {
	a := c.app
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
