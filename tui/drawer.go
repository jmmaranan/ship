package tui

import (
	"context"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	defaultDrawerWidth = 28
	minDrawerWidth     = 20
	maxDrawerWidth     = 56
)

type drawerState struct {
	cwd           string
	remote        bool
	loaded        bool // cwd's snapshot has arrived, even if it was empty
	loading       bool
	inFlight      bool
	gen           uint64
	expanded      map[string]bool
	files         []drawerFileEntry
	filesScroll   int
	fileErr       string
	branch        string
	changes       []drawerChangeEntry
	changesScroll int
	gitErr        string
}

func newDrawerState() drawerState {
	return drawerState{expanded: make(map[string]bool)}
}

func (a *App) activeDrawerContext() (machine, cwd string) {
	addr := a.activeTerminalAddr()
	if addr == "" {
		return "", ""
	}
	machine, _ = ship.SplitAddr(addr)
	if machine != "" {
		return machine, ""
	}
	if rt := a.runtimes[addr]; rt != nil {
		if c := localReportedCwd(rt.vt.ReportedCwd()); c != "" {
			return "", c
		}
	}
	if term, ok := a.session.Terminal(addr); ok {
		return "", term.EffectiveCwd()
	}
	return "", ""
}

func (a *App) maybeRefreshDrawer() {
	if !a.drawerOpen {
		return
	}
	machine, cwd := a.activeDrawerContext()
	if machine != "" {
		a.drawer.remote = true
		a.drawer.cwd, a.drawer.branch, a.drawer.fileErr, a.drawer.gitErr = "", "", "", ""
		a.drawer.files, a.drawer.changes = nil, nil
		a.drawer.filesScroll, a.drawer.changesScroll = 0, 0
		a.drawer.loading, a.drawer.inFlight, a.drawer.loaded = false, false, false
		a.drawer.gen++ // drop any local snapshot still on its way
		return
	}
	a.drawer.remote = false
	if cwd == "" {
		cwd = defaultWorkingDir()
	}
	if cwd == a.drawer.cwd && (a.drawer.inFlight || a.drawer.loaded) {
		return
	}
	if cwd != a.drawer.cwd {
		a.drawer.expanded = make(map[string]bool)
		a.drawer.filesScroll, a.drawer.changesScroll, a.drawer.loaded = 0, 0, false
	}
	a.startDrawerRefresh(cwd)
}

func (a *App) startDrawerRefresh(cwd string) {
	a.drawer.cwd, a.drawer.loading, a.drawer.inFlight = cwd, true, true
	a.drawer.gen++
	gen := a.drawer.gen
	expandedCopy := make(map[string]bool, len(a.drawer.expanded))
	for k, v := range a.drawer.expanded {
		if v {
			expandedCopy[k] = true
		}
	}
	a.spawnBG(func(ctx context.Context) {
		files, fileErr := readDrawerFiles(cwd, expandedCopy)
		branch, changes, gitErr := readDrawerGitStatus(ctx, cwd)
		a.post(func() {
			if a.drawer.gen != gen {
				return
			}
			a.drawer.loading, a.drawer.inFlight, a.drawer.loaded = false, false, true
			a.drawer.files, a.drawer.fileErr = files, fileErr
			a.drawer.branch, a.drawer.changes, a.drawer.gitErr = branch, changes, gitErr
			a.markFrameDirty()
		})
	})
}

func clampScroll(offset, total, visible int) int {
	if visible <= 0 || total <= visible {
		return 0
	}
	return max(0, min(offset, total-visible))
}

func drawerListWindow(scroll *int, total, visible int) (start, itemRows, more int) {
	*scroll = clampScroll(*scroll, total, visible)
	start = *scroll
	if visible >= 2 && start+visible < total {
		return start, visible - 1, total - (start + visible - 1)
	}
	return start, min(visible, max(0, total-start)), 0
}

func (a *App) drawDrawer(scr uv.Screen, area, gap uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 8 || area.Dy() < 6 {
		return
	}
	filesBox, changesBox := allocateDrawerBoxes(area, a.filesFolded, a.changesFolded)
	a.drawFilesBox(scr, filesBox, hits)
	a.drawChangesBox(scr, changesBox, hits)

	dragX, dragW := area.Min.X, 1
	if !gap.Empty() {
		dragX, dragW = gap.Min.X, 2
	}
	hits.OnDrag(uv.Rect(dragX, area.Min.Y, dragW, area.Dy()), func(startX, _ int) (func(int, int), func(int, int)) {
		origW := area.Dx()
		return func(x, _ int) {
			nextW := max(minDrawerWidth, min(maxDrawerWidth, origW+(startX-x)))
			if nextW != a.drawerWidth {
				a.drawerWidth = nextW
				a.syncPaneSizes()
				a.markFrameDirty()
			}
		}, nil
	})
}

func allocateDrawerBoxes(area uv.Rectangle, filesFolded, changesFolded bool) (filesBox, changesBox uv.Rectangle) {
	h := area.Dy()
	const foldedH = 3
	if h < foldedH*2 {
		return area, uv.Rectangle{}
	}
	switch {
	case filesFolded && changesFolded:
		return uv.Rect(area.Min.X, area.Min.Y, area.Dx(), foldedH), uv.Rect(area.Min.X, area.Min.Y+foldedH, area.Dx(), foldedH)
	case filesFolded:
		return uv.Rect(area.Min.X, area.Min.Y, area.Dx(), foldedH), uv.Rect(area.Min.X, area.Min.Y+foldedH, area.Dx(), h-foldedH)
	case changesFolded:
		fh := max(foldedH, h-foldedH)
		return uv.Rect(area.Min.X, area.Min.Y, area.Dx(), fh), uv.Rect(area.Min.X, area.Min.Y+fh, area.Dx(), h-fh)
	default:
		fh := max(5, h*3/5)
		if h-fh < 5 {
			fh = max(foldedH, h-5)
		}
		return uv.Rect(area.Min.X, area.Min.Y, area.Dx(), fh), uv.Rect(area.Min.X, area.Min.Y+fh, area.Dx(), h-fh)
	}
}

func (a *App) drawFilesBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	borderSt := uv.Style{Fg: a.theme.Hairline, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1

	drawTextAt(scr, innerX+1, hdrY, max(1, innerW-5), "FILES", uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	chevX := innerX + innerW - 3
	drawTextAt(scr, chevX, hdrY, 3, foldChevron(a.filesFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
	hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) { a.filesFolded = !a.filesFolded; a.markFrameDirty() })
	if a.filesFolded || box.Dy() < 5 {
		return
	}

	drawBoxDivider(scr, box, box.Min.Y+2, borderSt)
	y, maxY := box.Min.Y+3, box.Max.Y-1
	mutedSt := uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg}
	switch {
	case a.drawer.remote:
		drawTextAt(scr, innerX+1, y, max(1, innerW-2), "(remote workspace)", mutedSt)
	case a.drawer.fileErr != "":
		drawTextAt(scr, innerX+1, y, max(1, innerW-2), truncateText(a.drawer.fileErr, max(1, innerW-2)), mutedSt)
	case a.drawer.loading && len(a.drawer.files) == 0:
		drawTextAt(scr, innerX+1, y, max(1, innerW-2), "loading…", mutedSt)
	default:
		a.drawFilesList(scr, box, innerX, y, innerW, maxY, hits)
	}
}

func (a *App) drawFilesList(scr uv.Screen, box uv.Rectangle, x, y, w, maxY int, hits *HitMap) {
	visible := max(0, maxY-y)
	start, itemRows, more := drawerListWindow(&a.drawer.filesScroll, len(a.drawer.files), visible)
	for i := start; i < len(a.drawer.files) && i < start+itemRows; i++ {
		ent := &a.drawer.files[i]
		glyph, fg := "  ", a.pal.Subtext
		if ent.isDir {
			glyph, fg = "▸ ", a.pal.Accent
			if a.drawer.expanded[ent.relPath] {
				glyph = "▾ "
			}
		}
		line := repeatChar(' ', ent.depth*2) + glyph + ent.name
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText(line, max(1, w-2)), uv.Style{Fg: fg, Bg: a.theme.RailBg})
		if ent.isDir {
			rel, cwd := ent.relPath, a.drawer.cwd
			hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
				a.drawer.expanded[rel] = !a.drawer.expanded[rel]
				a.startDrawerRefresh(cwd)
			})
		}
		y++
	}
	if more > 0 {
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, w-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	hits.OnWheel(box, func(_, _, delta int) {
		a.drawer.filesScroll = clampScroll(a.drawer.filesScroll-delta, len(a.drawer.files), visible)
		a.markFrameDirty()
	})
}

func (a *App) drawChangesBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	borderSt := uv.Style{Fg: a.theme.Hairline, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1

	cx := innerX + 1
	cx += drawTextAt(scr, cx, hdrY, max(1, innerW-5), "CHANGES", uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	if a.drawer.branch != "" && cx+2 < innerX+innerW-3 {
		rem := max(0, innerX+innerW-3-cx-1)
		drawTextAt(scr, cx+1, hdrY, rem, truncateText(a.drawer.branch, rem), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	chevX := innerX + innerW - 3
	drawTextAt(scr, chevX, hdrY, 3, foldChevron(a.changesFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
	hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) { a.changesFolded = !a.changesFolded; a.markFrameDirty() })
	if a.changesFolded || box.Dy() < 5 {
		return
	}

	drawBoxDivider(scr, box, box.Min.Y+2, borderSt)
	y, maxY := box.Min.Y+3, box.Max.Y-1
	mutedSt := uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg}
	switch {
	case a.drawer.remote:
		drawTextAt(scr, innerX+1, y, max(1, innerW-2), "(remote workspace)", mutedSt)
	case a.drawer.gitErr != "":
		drawTextAt(scr, innerX+1, y, max(1, innerW-2), truncateText(a.drawer.gitErr, max(1, innerW-2)), mutedSt)
	case len(a.drawer.changes) == 0:
		drawTextAt(scr, innerX+1, y, max(1, innerW-2), "clean working tree", mutedSt)
	default:
		a.drawChangesList(scr, box, innerX, y, innerW, maxY, hits)
	}
}

func (a *App) drawChangesList(scr uv.Screen, box uv.Rectangle, x, y, w, maxY int, hits *HitMap) {
	visible := max(0, maxY-y)
	start, itemRows, more := drawerListWindow(&a.drawer.changesScroll, len(a.drawer.changes), visible)
	for i := start; i < len(a.drawer.changes) && i < start+itemRows; i++ {
		ch := &a.drawer.changes[i]
		codeFg := a.theme.YellowOnSubtle
		switch {
		case strings.ContainsAny(ch.code, "A?"):
			codeFg = a.theme.GreenOnSubtle
		case strings.Contains(ch.code, "D"):
			codeFg = a.theme.RailRedFg
		}
		codeW := ansi.StringWidth(ch.code)
		drawTextAt(scr, x+1, y, min(3, max(1, w-2)), ch.code, uv.Style{Fg: codeFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
		if pathX := x + 2 + max(1, codeW); pathX < x+w-1 {
			drawTextAt(scr, pathX, y, x+w-1-pathX, truncateText(ch.path, x+w-1-pathX), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
		}
		y++
	}
	if more > 0 {
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, w-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	hits.OnWheel(box, func(_, _, delta int) {
		a.drawer.changesScroll = clampScroll(a.drawer.changesScroll-delta, len(a.drawer.changes), visible)
		a.markFrameDirty()
	})
}
