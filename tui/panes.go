package tui

import (
	"fmt"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

type stackGroup struct {
	nodeID   string
	members  []string
	activeID string
	union    uv.Rectangle
}

func (a *App) drawPaneLayer(scr uv.Screen, area uv.Rectangle, hits *HitMap) ([]visiblePanePlacement, *uv.Cursor) {
	if area.Empty() {
		return nil, nil
	}
	tiles, dividers := a.session.SolveActiveTab(toShipRect(area), 1)
	if len(tiles) == 0 {
		msg := "No active pane. Press prefix+c to open a tab or prefix+shift+n for a space."
		drawTextAt(scr, area.Min.X+2, area.Min.Y+max(0, area.Dy()/2), max(1, area.Dx()-4), msg, uv.Style{Fg: a.pal.Muted, Bg: a.pal.Bg})
		return nil, nil
	}

	machine, _, tabID, activeNodeID := a.session.ActiveCursor()
	activeAddr := ""
	for _, tp := range tiles {
		if tp.NodeID == activeNodeID {
			activeAddr = tp.TerminalAddr
			break
		}
	}

	// Track which runtimes are visible on this frame.
	visSet := make(map[string]bool, len(tiles))
	for _, tp := range tiles {
		visSet[tp.TerminalAddr] = true
	}
	for addr, rt := range a.runtimes {
		rt.visible.Store(visSet[addr])
	}

	stackGroups, stackHeaderRow := buildStackGroups(tiles)
	a.drawDividers(scr, dividers, machine, tabID, activeNodeID, tiles, hits)
	a.drawStackHeaders(scr, stackGroups, machine, hits)

	var visPanes []visiblePanePlacement
	var activeCur *uv.Cursor
	for _, tp := range tiles {
		isFocused := tp.NodeID == activeNodeID
		tileRect := toUVRect(tp.Rect)
		hdrRect, innerRect := paneHeaderAndInner(tileRect, stackHeaderRow[tp.NodeID])
		a.drawPaneHeader(scr, hdrRect, tp.TerminalAddr, isFocused, hits, tp.NodeID)

		if innerRect.Empty() {
			continue
		}
		hits.OnPaneBody(innerRect, tp.TerminalAddr)
		rt := a.runtimes[tp.TerminalAddr]
		if rt != nil && rt.isRefused() {
			msg := "[current ship host terminal — self-attach suppressed]"
			drawTextAt(scr, innerRect.Min.X+1, innerRect.Min.Y+max(0, innerRect.Dy()/2), max(1, innerRect.Dx()-2), truncateText(msg, max(1, innerRect.Dx()-2)), uv.Style{Fg: a.pal.Yellow, Bg: a.pal.Bg})
		} else if rt != nil {
			cur := a.blitPane(scr, rt, innerRect, isFocused)
			if isFocused {
				activeCur = cur
			}
			visPanes = append(visPanes, visiblePanePlacement{rt: rt, inner: innerRect})
		}
		a.drawPaneRecoveryBanner(scr, innerRect, tp.TerminalAddr, isFocused)
	}
	_ = activeAddr
	return visPanes, activeCur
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

func paneHeaderAndInner(tile uv.Rectangle, hasStackHeader bool) (hdr, inner uv.Rectangle) {
	if tile.Empty() {
		return uv.Rectangle{}, uv.Rectangle{}
	}
	if hasStackHeader {
		// Stack tab strip already occupies tile.Min.Y.
		return uv.Rectangle{}, uv.Rect(tile.Min.X, tile.Min.Y+1, tile.Dx(), max(0, tile.Dy()-1))
	}
	if tile.Dy() >= 2 {
		hdr = uv.Rect(tile.Min.X, tile.Min.Y, tile.Dx(), 1)
		inner = uv.Rect(tile.Min.X, tile.Min.Y+1, tile.Dx(), tile.Dy()-1)
		return hdr, inner
	}
	return uv.Rectangle{}, tile
}

func (a *App) drawStackHeaders(scr uv.Screen, groups []stackGroup, machine string, hits *HitMap) {
	md, _ := a.session.Doc(machine)
	for _, grp := range groups {
		if grp.union.Empty() {
			continue
		}
		bar := uv.Rect(grp.union.Min.X, grp.union.Min.Y, grp.union.Dx(), 1)
		baseSt := uv.Style{Fg: a.pal.Subtext, Bg: a.pal.Surface}
		fillRect(scr, bar, baseSt)

		x := bar.Min.X
		for idx, memberID := range grp.members {
			if x >= bar.Max.X {
				break
			}
			label := stackMemberLabel(&md.Doc, machine, memberID, idx+1)
			isActive := memberID == grp.activeID
			st := uv.Style{Fg: a.pal.Subtext, Bg: a.pal.Surface}
			if isActive {
				st = uv.Style{Fg: a.pal.AccentFg, Bg: a.pal.Focus, Attrs: uv.AttrBold}
			}
			w := drawTextAt(scr, x, bar.Min.Y, bar.Max.X-x, " "+label+" ", st)
			if w > 0 {
				mCopy, idCopy := machine, memberID
				hits.OnClick(uv.Rect(x, bar.Min.Y, w, 1), func(_, _ int) {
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

func (a *App) drawPaneHeader(scr uv.Screen, hdr uv.Rectangle, addr string, focused bool, hits *HitMap, nodeID string) {
	if hdr.Empty() {
		return
	}
	st := uv.Style{Fg: a.pal.Subtext, Bg: a.pal.Surface}
	if focused {
		st = uv.Style{Fg: a.pal.Text, Bg: a.pal.SurfaceHi, Attrs: uv.AttrBold}
	}
	fillRect(scr, hdr, st)
	title := addr
	if term, ok := a.session.Terminal(addr); ok {
		title = term.DisplayName()
		glyph, gColor := a.triageGlyph(&term)
		gSt := st
		gSt.Fg = gColor
		drawTextAt(scr, hdr.Min.X+1, hdr.Min.Y, 2, glyph, gSt)
		if term.EffectiveCwd() != "" && hdr.Dx() > 28 {
			title += " — " + term.EffectiveCwd()
		}
	}
	if rt := a.runtimes[addr]; rt != nil && rt.vt.Title() != "" {
		title = rt.vt.Title()
	}
	drawTextAt(scr, hdr.Min.X+3, hdr.Min.Y, max(1, hdr.Dx()-4), truncateText(title, max(1, hdr.Dx()-4)), st)
	machine, _, _, _ := a.session.ActiveCursor()
	hits.OnClick(hdr, func(_, _ int) {
		a.focusNodeByID(machine, nodeID)
	})
}

func (a *App) drawDividers(
	scr uv.Screen,
	dividers []ship.SplitDivider,
	machine, tabID, activeNodeID string,
	tiles []ship.TilePlacement,
	hits *HitMap,
) {
	var activeRect uv.Rectangle
	for _, tp := range tiles {
		if tp.NodeID == activeNodeID {
			activeRect = toUVRect(tp.Rect)
			break
		}
	}
	for _, d := range dividers {
		a.drawOneDivider(scr, &d, machine, tabID, activeRect, hits)
	}
}

func (a *App) drawOneDivider(
	scr uv.Screen,
	d *ship.SplitDivider,
	machine, tabID string,
	activeRect uv.Rectangle,
	hits *HitMap,
) {
	r := toUVRect(d.Rect)
	st := uv.Style{Fg: a.pal.Border, Bg: a.pal.Bg}
	if touchesRect(r, activeRect) {
		st.Fg = a.pal.Focus
	}
	glyph := "─"
	isRow := d.Axis == ship.NodeRow
	if isRow {
		glyph = "│"
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			cell := uv.Cell{Content: glyph, Style: st, Width: 1}
			scr.SetCell(x, y, &cell)
		}
	}
	divCopy := *d
	hits.OnDrag(r, func(startX, startY int) (func(int, int), func(int, int)) {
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
	})
}

func touchesRect(div, tile uv.Rectangle) bool {
	if div.Empty() || tile.Empty() {
		return false
	}
	expanded := uv.Rect(tile.Min.X-1, tile.Min.Y-1, tile.Dx()+2, tile.Dy()+2)
	return !div.Intersect(expanded).Empty()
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
	bg := a.pal.SurfaceHi
	fg := a.pal.Yellow
	if focused {
		bg = a.pal.Yellow
		fg = a.pal.AccentFg
	}
	st := uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold}
	fillRect(scr, uv.Rect(inner.Min.X, y, inner.Dx(), 1), st)
	drawTextAt(scr, inner.Min.X, y, inner.Dx(), truncateText(msg, inner.Dx()), st)
}
