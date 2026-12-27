package tui

import (
	"context"
	"path"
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
	cwd               string
	remote            bool
	loaded            bool // cwd's snapshot has arrived, even if it was empty
	loading           bool
	inFlight          bool
	gen               uint64
	filesGen          uint64
	expanded          map[string]bool
	files             []drawerFileEntry
	filesScroll       int
	syncFilesScroll   bool
	fileErr           string
	branch            string
	gitPrefix         string
	changes           []drawerChangeEntry
	changesScroll     int
	syncChangesScroll bool
	gitErr            string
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
		a.drawer.cwd, a.drawer.branch, a.drawer.gitPrefix, a.drawer.fileErr, a.drawer.gitErr = "", "", "", "", ""
		a.drawer.files, a.drawer.changes = nil, nil
		a.drawer.filesScroll, a.drawer.changesScroll = 0, 0
		a.drawer.loading, a.drawer.inFlight, a.drawer.loaded = false, false, false
		a.drawer.gen++
		a.drawer.filesGen++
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
		a.drawer.gitPrefix = ""
		a.drawer.filesScroll, a.drawer.changesScroll, a.drawer.loaded = 0, 0, false
		a.panelCursor[panelFiles], a.panelCursor[panelChanges] = 0, 0
	}
	a.startDrawerRefresh(cwd)
}

func (a *App) currentFileRelPath() string {
	if len(a.drawer.files) == 0 {
		return ""
	}
	return a.drawer.files[a.clampPanelCursor(panelFiles)].relPath
}

func (a *App) currentChangePath() string {
	if len(a.drawer.changes) == 0 {
		return ""
	}
	return a.drawer.changes[a.clampPanelCursor(panelChanges)].path
}

func (a *App) copyDrawerExpanded() map[string]bool {
	out := make(map[string]bool, len(a.drawer.expanded))
	for k, v := range a.drawer.expanded {
		if v {
			out[k] = true
		}
	}
	return out
}

func (a *App) startDrawerRefresh(cwd string) {
	sameCwd := cwd == a.drawer.cwd
	prevFileRel, prevChangePath := "", ""
	if sameCwd {
		prevFileRel = a.currentFileRelPath()
		prevChangePath = a.currentChangePath()
	}
	a.drawer.cwd, a.drawer.loading, a.drawer.inFlight = cwd, true, true
	a.drawer.gen++
	a.drawer.filesGen++
	gen, filesGen := a.drawer.gen, a.drawer.filesGen
	expandedCopy := a.copyDrawerExpanded()
	a.spawnBG(func(ctx context.Context) {
		files, fileErr := readDrawerFiles(cwd, expandedCopy)
		gitSnap := readDrawerGitStatus(ctx, cwd)
		a.post(func() {
			if a.drawer.gen != gen {
				return
			}
			a.applyFullDrawerSnapshot(filesGen, sameCwd, prevFileRel, prevChangePath, files, fileErr, &gitSnap)
		})
	})
}

func (a *App) applyFullDrawerSnapshot(
	filesGen uint64,
	sameCwd bool,
	prevFileRel, prevChangePath string,
	files []drawerFileEntry,
	fileErr string,
	gitSnap *drawerGitSnapshot,
) {
	a.drawer.loading, a.drawer.inFlight, a.drawer.loaded = false, false, true
	if a.drawer.filesGen == filesGen {
		a.applyDrawerFilesRetention(sameCwd, prevFileRel, files, fileErr)
	}
	targetChange := pickRetainedPath(prevChangePath, a.currentChangePath())
	a.drawer.branch, a.drawer.gitPrefix = gitSnap.branch, gitSnap.prefix
	a.drawer.changes, a.drawer.gitErr = gitSnap.changes, gitSnap.errMsg
	if sameCwd && targetChange != "" {
		if idx := findChangePath(gitSnap.changes, targetChange); idx >= 0 {
			a.panelCursor[panelChanges] = idx
			a.drawer.syncChangesScroll = true
		}
	}
	a.clampPanelCursor(panelFiles)
	a.clampPanelCursor(panelChanges)
	a.markFrameDirty()
}

func (a *App) applyDrawerFilesRetention(sameCwd bool, prevFileRel string, files []drawerFileEntry, fileErr string) {
	targetFile := pickRetainedPath(prevFileRel, a.currentFileRelPath())
	a.drawer.files, a.drawer.fileErr = files, fileErr
	if sameCwd && targetFile != "" {
		if idx := findRelPathOrAncestor(files, targetFile); idx >= 0 {
			a.panelCursor[panelFiles] = idx
			a.drawer.syncFilesScroll = true
		}
	}
}

func pickRetainedPath(startPath, curPath string) string {
	if curPath != "" && curPath != startPath {
		return curPath
	}
	return startPath
}

func (a *App) refreshDrawerFilesOnly(anchorRel string) {
	a.refreshDrawerFilesAsync(anchorRel, "", false)
}

func (a *App) refreshDrawerFilesReveal(relPath, missToast string) {
	a.refreshDrawerFilesAsync(relPath, missToast, true)
}

func (a *App) refreshDrawerFilesAsync(targetRel, revealDisplay string, isReveal bool) {
	if a.drawer.remote {
		return
	}
	cwd := a.drawer.cwd
	if cwd == "" {
		_, cwd = a.activeDrawerContext()
		if cwd == "" {
			cwd = defaultWorkingDir()
		}
		a.drawer.cwd = cwd
	}
	startRel := a.currentFileRelPath()
	a.drawer.filesGen++
	filesGen := a.drawer.filesGen
	expandedCopy := a.copyDrawerExpanded()
	a.spawnBG(func(_ context.Context) {
		files, fileErr := readDrawerFiles(cwd, expandedCopy)
		a.post(func() {
			if a.drawer.filesGen != filesGen || a.drawer.remote || a.drawer.cwd != cwd {
				return
			}
			a.applyFilesOnlySnapshot(startRel, targetRel, revealDisplay, isReveal, files, fileErr)
		})
	})
}

func (a *App) applyFilesOnlySnapshot(
	startRel, targetRel, revealDisplay string,
	isReveal bool,
	files []drawerFileEntry,
	fileErr string,
) {
	curRel := a.currentFileRelPath()
	a.drawer.files, a.drawer.fileErr = files, fileErr
	if isReveal {
		idx := findRelPathOrAncestor(files, targetRel)
		if idx < 0 {
			a.showToastNow(revealDisplay, false)
			a.markFrameDirty()
			return
		}
		a.filesFolded = false
		a.panelFocus = panelFiles
		a.panelCursor[panelFiles] = idx
		a.drawer.syncFilesScroll = true
		a.markFrameDirty()
		return
	}
	wantRel := targetRel
	if curRel != "" && curRel != startRel {
		wantRel = curRel
	}
	if idx := findRelPathOrAncestor(files, wantRel); idx >= 0 {
		a.panelCursor[panelFiles] = idx
	} else {
		a.clampPanelCursor(panelFiles)
	}
	a.drawer.syncFilesScroll = true
	a.markFrameDirty()
}

func findChangePath(changes []drawerChangeEntry, target string) int {
	for i := range changes {
		if changes[i].path == target {
			return i
		}
	}
	return -1
}

func findRelPathOrAncestor(files []drawerFileEntry, target string) int {
	if target == "" || len(files) == 0 {
		return -1
	}
	for i := range files {
		if files[i].relPath == target {
			return i
		}
	}
	for dir := path.Dir(target); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		for i := range files {
			if files[i].relPath == dir {
				return i
			}
		}
	}
	return -1
}

func clampScroll(offset, total, visible int) int {
	if visible <= 0 || total <= visible {
		return 0
	}
	return max(0, min(offset, total-visible))
}

func ensureScrollShowsCursor(scroll *int, cursor, total, visible int) {
	if visible <= 0 || total <= visible {
		*scroll = 0
		return
	}
	s := clampScroll(*scroll, total, visible)
	if cursor < s {
		s = cursor
	} else if cursor >= s+visible {
		s = cursor - visible + 1
	}
	// If the bottom row is occupied by "↓ +N more", keep cursor above it.
	if visible >= 2 && s+visible < total && cursor >= s+visible-1 {
		s = cursor - (visible - 2)
	}
	*scroll = clampScroll(s, total, visible)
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
	hits.OnDrag(uv.Rect(dragX, area.Min.Y, dragW, area.Dy()), func(startX, startY int) (func(int, int), func(int, int)) {
		origW := area.Dx()
		moved := false
		onMove := func(x, _ int) {
			if x != startX {
				moved = true
			}
			nextW := max(minDrawerWidth, min(maxDrawerWidth, origW+(startX-x)))
			if nextW != a.drawerWidth {
				a.drawerWidth = nextW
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
			case pos.In(filesBox):
				a.focusPanel(panelFiles)
				a.markFrameDirty()
			case pos.In(changesBox):
				a.focusPanel(panelChanges)
				a.markFrameDirty()
			}
		}
		return onMove, onEnd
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
	hits.OnClick(box, func(_, _ int) { a.focusPanel(panelFiles); a.markFrameDirty() })
	focused := a.panelFocus == panelFiles
	borderFg, hdrFg := a.theme.Hairline, a.pal.Text
	if focused {
		borderFg, hdrFg = a.pal.Focus, a.pal.Focus
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1

	drawTextAt(scr, innerX+1, hdrY, max(1, innerW-5), "FILES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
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
		a.drawFilesList(scr, box, innerX, y, innerW, maxY, focused, hits)
	}
}

func (a *App) drawFilesList(scr uv.Screen, box uv.Rectangle, x, y, w, maxY int, focused bool, hits *HitMap) {
	visible := max(0, maxY-y)
	cur := a.clampPanelCursor(panelFiles)
	if a.drawer.syncFilesScroll {
		ensureScrollShowsCursor(&a.drawer.filesScroll, cur, len(a.drawer.files), visible)
		a.drawer.syncFilesScroll = false
	}
	start, itemRows, more := drawerListWindow(&a.drawer.filesScroll, len(a.drawer.files), visible)
	for i := start; i < len(a.drawer.files) && i < start+itemRows; i++ {
		ent := &a.drawer.files[i]
		isCur := focused && i == cur
		rowBg := a.theme.RailBg
		glyph, fg := "  ", a.pal.Subtext
		if ent.isDir {
			glyph, fg = "▸ ", a.pal.Accent
			if a.drawer.expanded[ent.relPath] {
				glyph = "▾ "
			}
		}
		rowSt := uv.Style{Fg: fg, Bg: rowBg}
		if isCur {
			rowBg = a.theme.CursorRowBg
			rowSt = uv.Style{Fg: a.pal.Text, Bg: rowBg, Attrs: uv.AttrBold}
			fillRect(scr, uv.Rect(x, y, w, 1), rowSt)
			drawTextAt(scr, x, y, 1, "▎", uv.Style{Fg: a.pal.Focus, Bg: rowBg})
		}
		line := repeatChar(' ', ent.depth*2) + glyph + ent.name
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText(line, max(1, w-2)), rowSt)
		idx, isDir, rel := i, ent.isDir, ent.relPath
		hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
			a.panelFocus = panelFiles
			a.panelCursor[panelFiles] = idx
			if isDir {
				a.drawer.expanded[rel] = !a.drawer.expanded[rel]
				a.refreshDrawerFilesOnly(rel)
			}
			a.markFrameDirty()
		})
		y++
	}
	if more > 0 {
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, w-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	hits.OnWheel(box, func(_, _, delta int) {
		a.drawer.filesScroll = clampScroll(a.drawer.filesScroll-wheelScrollDelta(delta, visible), len(a.drawer.files), visible)
		a.markFrameDirty()
	})
}

func (a *App) drawChangesBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	hits.OnClick(box, func(_, _ int) { a.focusPanel(panelChanges); a.markFrameDirty() })
	focused := a.panelFocus == panelChanges
	borderFg, hdrFg := a.theme.Hairline, a.pal.Text
	if focused {
		borderFg, hdrFg = a.pal.Focus, a.pal.Focus
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1

	cx := innerX + 1
	cx += drawTextAt(scr, cx, hdrY, max(1, innerW-5), "CHANGES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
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
		a.drawChangesList(scr, box, innerX, y, innerW, maxY, focused, hits)
	}
}

func (a *App) drawChangesList(scr uv.Screen, box uv.Rectangle, x, y, w, maxY int, focused bool, hits *HitMap) {
	visible := max(0, maxY-y)
	cur := a.clampPanelCursor(panelChanges)
	if a.drawer.syncChangesScroll {
		ensureScrollShowsCursor(&a.drawer.changesScroll, cur, len(a.drawer.changes), visible)
		a.drawer.syncChangesScroll = false
	}
	start, itemRows, more := drawerListWindow(&a.drawer.changesScroll, len(a.drawer.changes), visible)
	for i := start; i < len(a.drawer.changes) && i < start+itemRows; i++ {
		ch := &a.drawer.changes[i]
		isCur := focused && i == cur
		rowBg := a.theme.RailBg
		pathSt := uv.Style{Fg: a.pal.Subtext, Bg: rowBg}
		if isCur {
			rowBg = a.theme.CursorRowBg
			pathSt = uv.Style{Fg: a.pal.Text, Bg: rowBg, Attrs: uv.AttrBold}
			fillRect(scr, uv.Rect(x, y, w, 1), pathSt)
			drawTextAt(scr, x, y, 1, "▎", uv.Style{Fg: a.pal.Focus, Bg: rowBg})
		}
		codeFg := a.theme.YellowOnSubtle
		switch {
		case strings.ContainsAny(ch.code, "A?"):
			codeFg = a.theme.GreenOnSubtle
		case strings.Contains(ch.code, "D"):
			codeFg = a.theme.RailRedFg
		}
		codeW := ansi.StringWidth(ch.code)
		drawTextAt(scr, x+1, y, min(3, max(1, w-2)), ch.code, uv.Style{Fg: codeFg, Bg: rowBg, Attrs: uv.AttrBold})
		if pathX := x + 2 + max(1, codeW); pathX < x+w-1 {
			drawTextAt(scr, pathX, y, x+w-1-pathX, truncateText(ch.path, x+w-1-pathX), pathSt)
		}
		idx := i
		hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
			a.panelFocus = panelChanges
			a.panelCursor[panelChanges] = idx
			a.markFrameDirty()
		})
		y++
	}
	if more > 0 {
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, w-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	hits.OnWheel(box, func(_, _, delta int) {
		a.drawer.changesScroll = clampScroll(a.drawer.changesScroll-wheelScrollDelta(delta, visible), len(a.drawer.changes), visible)
		a.markFrameDirty()
	})
}
