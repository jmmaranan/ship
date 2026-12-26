package tui

import (
	"fmt"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func (a *App) drawTopBar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	if area.Empty() {
		return
	}
	baseSt := uv.Style{Fg: a.pal.Text, Bg: a.pal.Surface}
	fillRect(scr, area, baseSt)

	rightReserved := a.drawTopBarRight(scr, area)
	leftMax := area.Max.X - rightReserved
	x := area.Min.X
	y := area.Min.Y

	// Brand badge
	brandSt := uv.Style{Fg: a.pal.AccentFg, Bg: a.pal.Accent, Attrs: uv.AttrBold}
	brand := " ship "
	x += drawTextAt(scr, x, y, leftMax-x, brand, brandSt)
	if x < leftMax {
		x += drawTextAt(scr, x, y, leftMax-x, " ", baseSt)
	}

	activeMachine, activeSpaceID, activeTabID, _ := a.session.ActiveCursor()
	x = a.drawMachineAndSpacePills(scr, x, y, leftMax, activeMachine, activeSpaceID, hits)
	a.drawTabPills(scr, x, y, leftMax, activeMachine, activeSpaceID, activeTabID, hits)
}

func (a *App) drawMachineAndSpacePills(
	scr uv.Screen,
	x, y, leftMax int,
	machine, spaceID string,
	hits *HitMap,
) int {
	baseSt := uv.Style{Fg: a.pal.Text, Bg: a.pal.Surface}
	mName := "local"
	dotColor := a.pal.Green
	if machine != "" {
		mName = machine
		machines := a.session.Machines()
		for i := range machines {
			if machines[i].Name == machine && machines[i].State != "connected" {
				dotColor = a.pal.Yellow
				break
			}
		}
	}
	x += drawTextAt(scr, x, y, leftMax-x, "● ", uv.Style{Fg: dotColor, Bg: a.pal.Surface})
	x += drawTextAt(scr, x, y, leftMax-x, truncateText(mName, 14)+" ", uv.Style{Fg: a.pal.Subtext, Bg: a.pal.Surface})

	md, ok := a.session.Doc(machine)
	if !ok {
		return x
	}
	for i := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[i]
		if sp.ID != spaceID {
			continue
		}
		label := truncateText(sp.Name, 16)
		st := uv.Style{Fg: a.pal.Text, Bg: a.pal.Surface, Attrs: uv.AttrBold}
		x += drawTextAt(scr, x, y, leftMax-x, "▸ "+label+" ", st)
		break
	}
	_ = hits
	if x < leftMax {
		x += drawTextAt(scr, x, y, leftMax-x, "│ ", uv.Style{Fg: a.pal.Border, Bg: a.pal.Surface})
	}
	_ = baseSt
	return x
}

func (a *App) drawTabPills(
	scr uv.Screen,
	x, y, leftMax int,
	machine, spaceID, activeTabID string,
	hits *HitMap,
) {
	md, ok := a.session.Doc(machine)
	if !ok {
		return
	}
	var activeSpace *ship.Space
	for i := range md.Doc.Spaces {
		if md.Doc.Spaces[i].ID == spaceID {
			activeSpace = &md.Doc.Spaces[i]
			break
		}
	}
	if activeSpace == nil {
		return
	}
	zoomed := a.session.IsZoomed()
	for idx := range activeSpace.Tabs {
		if x >= leftMax-3 {
			break
		}
		tb := &activeSpace.Tabs[idx]
		name := tb.Name
		if name == "" {
			name = strconv.Itoa(idx + 1)
		}
		label := fmt.Sprintf(" %d:%s ", idx+1, truncateText(name, 14))
		if tb.ID == activeTabID && zoomed {
			label = fmt.Sprintf(" %d:%s [Z] ", idx+1, truncateText(name, 12))
		}
		st := uv.Style{Fg: a.pal.Subtext, Bg: a.pal.Surface}
		if tb.ID == activeTabID {
			st = uv.Style{Fg: a.pal.AccentFg, Bg: a.pal.Accent, Attrs: uv.AttrBold}
		}
		startX := x
		w := drawTextAt(scr, x, y, leftMax-x, label, st)
		if w > 0 {
			mCopy, sCopy, tCopy := machine, spaceID, tb.ID
			hits.OnClick(uv.Rect(startX, y, w, 1), func(_, _ int) {
				a.session.SelectTab(mCopy, sCopy, tCopy)
				a.reconcileAttachments()
				a.syncPaneSizes()
				a.markFrameDirty()
			})
		}
		x += w + 1
	}
	if x+3 <= leftMax {
		plusSt := uv.Style{Fg: a.pal.Green, Bg: a.pal.SurfaceHi, Attrs: uv.AttrBold}
		w := drawTextAt(scr, x, y, leftMax-x, "[+]", plusSt)
		if w > 0 {
			hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
				a.actionNewTab()
			})
		}
	}
}

func (a *App) drawTopBarRight(scr uv.Screen, area uv.Rectangle) int {
	blocked, working, done := a.herdCounts()
	type seg struct {
		text string
		st   uv.Style
	}
	var segs []seg
	if blocked > 0 {
		segs = append(segs, seg{
			text: fmt.Sprintf(" !%d ", blocked),
			st:   uv.Style{Fg: a.pal.Red, Bg: a.pal.Surface, Attrs: uv.AttrBold},
		})
	}
	if working > 0 {
		frame := spinnerFrames[0]
		if a.cfg.AnimateSpinner {
			frame = spinnerFrames[a.spinnerFrame%len(spinnerFrames)]
		}
		segs = append(segs, seg{
			text: fmt.Sprintf(" %s%d ", frame, working),
			st:   uv.Style{Fg: a.pal.Blue, Bg: a.pal.Surface, Attrs: uv.AttrBold},
		})
	}
	if done > 0 {
		segs = append(segs, seg{
			text: fmt.Sprintf(" ●%d ", done),
			st:   uv.Style{Fg: a.pal.Green, Bg: a.pal.Surface, Attrs: uv.AttrBold},
		})
	}
	if mode := a.activeModePill(); mode != "" {
		segs = append(segs, seg{
			text: " " + mode + " ",
			st:   uv.Style{Fg: a.pal.AccentFg, Bg: a.pal.Focus, Attrs: uv.AttrBold},
		})
	}

	totalW := 0
	for _, s := range segs {
		totalW += len([]rune(s.text))
	}
	if totalW >= area.Dx() {
		return 0
	}
	x := area.Max.X - totalW
	for _, s := range segs {
		x += drawTextAt(scr, x, area.Min.Y, area.Max.X-x, s.text, s.st)
	}
	return totalW
}

func (a *App) activeModePill() string {
	switch {
	case a.prefixArmed:
		return "PREFIX"
	case a.resizeMode:
		return "RESIZE"
	case a.scrollMode:
		off := 0
		if rt := a.activeRuntime(); rt != nil {
			off = rt.vt.ScrollOffset()
		}
		return fmt.Sprintf("SCROLL +%d", off)
	case a.sidebarFocus:
		return "SIDEBAR"
	default:
		return ""
	}
}

func (a *App) herdCounts() (blocked, working, done int) {
	terms := a.session.Terminals()
	for i := range terms {
		if !terms[i].IsLive() {
			continue
		}
		switch terms[i].TriageState() {
		case triageBlocked, triageError:
			blocked++
		case triageWorking:
			working++
		case triageDone:
			done++
		}
	}
	return blocked, working, done
}
