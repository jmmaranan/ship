package tui

import (
	"fmt"
	"sort"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type sidebarSpaceItem struct {
	machine string
	space   ship.Space
	isLocal bool
}

func (a *App) drawSidebar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 4 {
		return
	}
	bgSt := uv.Style{Fg: a.pal.Text, Bg: a.pal.Surface}
	fillRect(scr, area, bgSt)

	// 1-cell draggable right border
	borderX := area.Max.X - 1
	borderSt := uv.Style{Fg: a.pal.Border, Bg: a.pal.Surface}
	if a.sidebarFocus {
		borderSt.Fg = a.pal.Focus
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		cell := uv.Cell{Content: "│", Style: borderSt, Width: 1}
		scr.SetCell(borderX, y, &cell)
	}
	hits.OnDrag(uv.Rect(borderX, area.Min.Y, 1, area.Dy()), func(startX, _ int) (func(int, int), func(int, int)) {
		origW := a.cfg.SidebarWidth
		return func(x, _ int) {
			nextW := max(18, min(60, origW+(x-startX)))
			if nextW != a.cfg.SidebarWidth {
				a.cfg.SidebarWidth = nextW
				a.syncPaneSizes()
				a.markFrameDirty()
			}
		}, nil
	})

	contentW := area.Dx() - 1
	y := area.Min.Y
	y = a.drawSidebarSpaces(scr, area.Min.X, y, contentW, area.Max.Y, hits)
	if y < area.Max.Y {
		drawTextAt(scr, area.Min.X, y, contentW, repeatChar('─', contentW), borderSt)
		y++
	}
	a.drawSidebarHerd(scr, area.Min.X, y, contentW, area.Max.Y, hits)
}

func (a *App) drawSidebarSpaces(scr uv.Screen, x, y, w, maxY int, hits *HitMap) int {
	if y >= maxY {
		return y
	}
	hdrSt := uv.Style{Fg: a.pal.Subtext, Bg: a.pal.Surface, Attrs: uv.AttrBold}
	if a.sidebarFocus && a.sidebarSec == 0 {
		hdrSt.Fg = a.pal.Focus
	}
	drawTextAt(scr, x+1, y, w-4, "SPACES", hdrSt)
	plusW := drawTextAt(scr, x+w-3, y, 3, "[+]", uv.Style{Fg: a.pal.Green, Bg: a.pal.Surface, Attrs: uv.AttrBold})
	if plusW > 0 {
		hits.OnClick(uv.Rect(x+w-3, y, plusW, 1), func(_, _ int) {
			a.actionNewSpace()
		})
	}
	y++

	items := a.sidebarSpacesList()
	activeM, activeS, _, _ := a.session.ActiveCursor()
	maxRows := max(1, (maxY-y)/2)
	for i, it := range items {
		if i >= maxRows || y >= maxY {
			break
		}
		isActive := it.machine == activeM && it.space.ID == activeS
		isCursor := a.sidebarFocus && a.sidebarSec == 0 && i == a.sidebarCursor
		rowSt := uv.Style{Fg: a.pal.Text, Bg: a.pal.Surface}
		if isActive {
			rowSt = uv.Style{Fg: a.pal.Text, Bg: a.pal.SurfaceHi, Attrs: uv.AttrBold}
		}
		if isCursor {
			rowSt = uv.Style{Fg: a.pal.AccentFg, Bg: a.pal.Focus, Attrs: uv.AttrBold}
		}
		fillRect(scr, uv.Rect(x, y, w, 1), rowSt)
		prefix := "  "
		if it.machine != "" {
			prefix = "· "
		}
		label := fmt.Sprintf("%s%s (%d)", prefix, it.space.Name, len(it.space.Tabs))
		drawTextAt(scr, x, y, w-1, truncateText(label, w-1), rowSt)
		mCopy, sCopy := it.machine, it.space.ID
		hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
			a.session.SelectSpace(mCopy, sCopy)
			a.reconcileAttachments()
			a.syncPaneSizes()
			a.markFrameDirty()
		})
		y++
	}
	return y
}

func (a *App) drawSidebarHerd(scr uv.Screen, x, y, w, maxY int, hits *HitMap) {
	if y >= maxY {
		return
	}
	hdrSt := uv.Style{Fg: a.pal.Subtext, Bg: a.pal.Surface, Attrs: uv.AttrBold}
	if a.sidebarFocus && a.sidebarSec == 1 {
		hdrSt.Fg = a.pal.Focus
	}
	drawTextAt(scr, x+1, y, w-1, "HERD", hdrSt)
	y++

	terms := a.sortedHerdTerminals()
	activeAddr := ""
	if rt := a.activeRuntime(); rt != nil {
		activeAddr = rt.addr
	}
	for i := range terms {
		if y >= maxY {
			break
		}
		t := &terms[i]
		isActive := t.Address == activeAddr
		isCursor := a.sidebarFocus && a.sidebarSec == 1 && i == a.sidebarCursor
		rowSt := uv.Style{Fg: a.pal.Text, Bg: a.pal.Surface}
		if isActive {
			rowSt = uv.Style{Fg: a.pal.Text, Bg: a.pal.SurfaceHi}
		}
		if isCursor {
			rowSt = uv.Style{Fg: a.pal.AccentFg, Bg: a.pal.Focus, Attrs: uv.AttrBold}
		}
		fillRect(scr, uv.Rect(x, y, w, 1), rowSt)
		glyph, gColor := a.triageGlyph(t)
		gSt := rowSt
		if !isCursor {
			gSt.Fg = gColor
		}
		drawTextAt(scr, x+1, y, 2, glyph, gSt)
		pin := ""
		if t.IsPinned() {
			pin = "★"
		}
		name := pin + t.DisplayName()
		drawTextAt(scr, x+3, y, w-3, truncateText(name, max(1, w-3)), rowSt)
		addr := t.Address
		hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
			a.focusOrMountTerminal(addr)
		})
		y++
	}
}

func (a *App) triageGlyph(t *ship.Terminal) (glyph string, clr uvColor) {
	if !t.IsLive() {
		return "×", a.pal.Muted
	}
	if t.IsLost() {
		return "?", a.pal.Yellow
	}
	switch t.TriageState() {
	case triageBlocked, triageError:
		return "!", a.pal.Red
	case triageDone:
		return "●", a.pal.Green
	case triageWorking:
		frame := spinnerFrames[0]
		if a.cfg.AnimateSpinner {
			frame = spinnerFrames[a.spinnerFrame%len(spinnerFrames)]
		}
		return frame, a.pal.Blue
	default:
		return "○", a.pal.Muted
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
