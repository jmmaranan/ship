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
	app           *App
	cwd           string
	remote        bool
	loaded        bool // cwd's snapshot has arrived, even if it was empty
	loading       bool
	inFlight      bool
	gen           uint64
	filesGen      uint64
	expanded      map[string]bool
	files         []drawerFileEntry
	filesScroll   listScroll
	fileErr       string
	branch        string
	gitPrefix     string
	changes       []drawerChangeEntry
	changesScroll listScroll
	gitErr        string
	filter        listFilterState
	viewer        fileViewerState
}

type drawerFullSnapshot struct {
	filesGen       uint64
	sameCwd        bool
	prevFileRel    string
	prevChangePath string
	files          []drawerFileEntry
	fileErr        string
	gitSnap        drawerGitSnapshot
}

type drawerFilesSnapshot struct {
	startRel      string
	targetRel     string
	revealDisplay string
	isReveal      bool
	files         []drawerFileEntry
	fileErr       string
}

func newDrawerState(app *App) drawerState {
	return drawerState{
		app:      app,
		expanded: make(map[string]bool),
		viewer:   fileViewerState{app: app},
	}
}

func (d *drawerState) activeContext() (machine, cwd string) {
	a := d.app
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

func (d *drawerState) maybeRefresh() {
	a := d.app
	mobileDrawerVisible := a.isMobile() && (a.panels.focus == panelFiles || a.panels.focus == panelChanges)
	if !a.panels.drawerOpen && !mobileDrawerVisible {
		return
	}
	machine, cwd := d.activeContext()
	if machine != "" {
		if d.viewer.open {
			d.viewer.close()
		}
		d.remote = true
		d.cwd, d.branch, d.gitPrefix, d.fileErr, d.gitErr = "", "", "", "", ""
		d.files, d.changes = nil, nil
		d.filter.clearAll()
		d.filesScroll, d.changesScroll = listScroll{}, listScroll{}
		d.loading, d.inFlight, d.loaded = false, false, false
		d.gen++
		d.filesGen++
		return
	}
	d.remote = false
	if cwd == "" {
		cwd = defaultWorkingDir()
	}
	if cwd == d.cwd && (d.inFlight || d.loaded) {
		return
	}
	if cwd != d.cwd {
		if d.viewer.open {
			d.viewer.close()
		}
		d.expanded = make(map[string]bool)
		d.gitPrefix = ""
		d.filter.clearAll()
		d.filesScroll, d.changesScroll = listScroll{}, listScroll{}
		d.loaded = false
		a.panels.cursor[panelFiles], a.panels.cursor[panelChanges] = 0, 0
	}
	d.startRefresh(cwd)
}

func (d *drawerState) currentFileRelPath() string {
	files := d.filteredFiles()
	if len(files) == 0 {
		return ""
	}
	return files[d.app.panels.clampCursor(panelFiles)].relPath
}

func (d *drawerState) currentChangePath() string {
	changes := d.filteredChanges()
	if len(changes) == 0 {
		return ""
	}
	return changes[d.app.panels.clampCursor(panelChanges)].path
}

func (d *drawerState) copyExpanded() map[string]bool {
	out := make(map[string]bool, len(d.expanded))
	for k, v := range d.expanded {
		if v {
			out[k] = true
		}
	}
	return out
}

func (d *drawerState) startRefresh(cwd string) {
	a := d.app
	sameCwd := cwd == d.cwd
	prevFileRel, prevChangePath := "", ""
	if sameCwd {
		prevFileRel = d.currentFileRelPath()
		prevChangePath = d.currentChangePath()
	}
	d.cwd, d.loading, d.inFlight = cwd, true, true
	d.gen++
	d.filesGen++
	gen, filesGen := d.gen, d.filesGen
	expandedCopy := d.copyExpanded()
	a.loop.spawnBG(func(ctx context.Context) {
		files, fileErr := readDrawerFiles(cwd, expandedCopy)
		gitSnap := readDrawerGitStatus(ctx, cwd)
		a.loop.post(func() {
			if d.gen != gen {
				return
			}
			d.applyFullSnapshot(&drawerFullSnapshot{
				filesGen:       filesGen,
				sameCwd:        sameCwd,
				prevFileRel:    prevFileRel,
				prevChangePath: prevChangePath,
				files:          files,
				fileErr:        fileErr,
				gitSnap:        gitSnap,
			})
		})
	})
}

func (d *drawerState) applyFullSnapshot(snap *drawerFullSnapshot) {
	a := d.app
	d.loading, d.inFlight, d.loaded = false, false, true
	if d.filesGen == snap.filesGen {
		d.applyFilesRetention(snap.sameCwd, snap.prevFileRel, snap.files, snap.fileErr)
	}
	targetChange := pickRetainedPath(snap.prevChangePath, d.currentChangePath())
	d.branch, d.gitPrefix = snap.gitSnap.branch, snap.gitSnap.prefix
	d.changes, d.gitErr = snap.gitSnap.changes, snap.gitSnap.errMsg
	if snap.sameCwd && targetChange != "" {
		if idx := findChangePath(d.filteredChanges(), targetChange); idx >= 0 {
			a.panels.cursor[panelChanges] = idx
			d.changesScroll.syncNext = true
		}
	}
	a.panels.clampCursor(panelFiles)
	a.panels.clampCursor(panelChanges)
	a.loop.markFrameDirty()
}

func (d *drawerState) applyFilesRetention(sameCwd bool, prevFileRel string, files []drawerFileEntry, fileErr string) {
	targetFile := pickRetainedPath(prevFileRel, d.currentFileRelPath())
	d.files, d.fileErr = files, fileErr
	if sameCwd && targetFile != "" {
		if idx := findRelPathOrAncestor(d.filteredFiles(), targetFile); idx >= 0 {
			d.app.panels.cursor[panelFiles] = idx
			d.filesScroll.syncNext = true
		}
	}
}

func pickRetainedPath(startPath, curPath string) string {
	if curPath != "" && curPath != startPath {
		return curPath
	}
	return startPath
}

func (d *drawerState) refreshFilesOnly(anchorRel string) {
	d.refreshFilesAsync(anchorRel, "", false)
}

func (d *drawerState) refreshFilesReveal(relPath, missToast string) {
	d.refreshFilesAsync(relPath, missToast, true)
}

func (d *drawerState) refreshFilesAsync(targetRel, revealDisplay string, isReveal bool) {
	if d.remote {
		return
	}
	cwd := d.cwd
	if cwd == "" {
		_, cwd = d.activeContext()
		if cwd == "" {
			cwd = defaultWorkingDir()
		}
		d.cwd = cwd
	}
	startRel := d.currentFileRelPath()
	d.filesGen++
	filesGen := d.filesGen
	expandedCopy := d.copyExpanded()
	a := d.app
	a.loop.spawnBG(func(_ context.Context) {
		files, fileErr := readDrawerFiles(cwd, expandedCopy)
		a.loop.post(func() {
			if d.filesGen != filesGen || d.remote || d.cwd != cwd {
				return
			}
			d.applyFilesOnlySnapshot(&drawerFilesSnapshot{
				startRel:      startRel,
				targetRel:     targetRel,
				revealDisplay: revealDisplay,
				isReveal:      isReveal,
				files:         files,
				fileErr:       fileErr,
			})
		})
	})
}

func (d *drawerState) applyFilesOnlySnapshot(snap *drawerFilesSnapshot) {
	a := d.app
	curRel := d.currentFileRelPath()
	d.files, d.fileErr = snap.files, snap.fileErr
	if snap.isReveal {
		if d.filter.isActive(panelFiles) {
			d.filter.clear(panelFiles)
		}
		idx := findRelPathOrAncestor(snap.files, snap.targetRel)
		if idx < 0 {
			a.showToastNow(snap.revealDisplay, false)
			a.loop.markFrameDirty()
			return
		}
		if !a.isMobile() {
			a.panels.filesFolded = false
		}
		a.panels.focus = panelFiles
		a.panels.cursor[panelFiles] = idx
		d.filesScroll.syncNext = true
		a.loop.markFrameDirty()
		return
	}
	wantRel := snap.targetRel
	if curRel != "" && curRel != snap.startRel {
		wantRel = curRel
	}
	if idx := findRelPathOrAncestor(d.filteredFiles(), wantRel); idx >= 0 {
		a.panels.cursor[panelFiles] = idx
	} else {
		a.panels.clampCursor(panelFiles)
	}
	d.filesScroll.syncNext = true
	a.loop.markFrameDirty()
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

func (d *drawerState) drawDrawer(scr uv.Screen, area, gap uv.Rectangle, hits *HitMap) {
	if area.Empty() || area.Dx() < 8 || area.Dy() < 6 {
		return
	}
	a := d.app
	p := &a.panels
	filesBox, changesBox := allocateDrawerBoxes(area, p.filesFolded, p.changesFolded)
	d.drawFilesBox(scr, filesBox, hits)
	d.drawChangesBox(scr, changesBox, hits)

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
			if nextW != p.drawerWidth {
				p.drawerWidth = nextW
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
			case pos.In(filesBox):
				p.focusPanel(panelFiles)
				a.loop.markFrameDirty()
			case pos.In(changesBox):
				p.focusPanel(panelChanges)
				a.loop.markFrameDirty()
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
		minBox := 5
		if h >= 19 {
			minBox = 6
		}
		fh := max(minBox, h*3/5)
		if h-fh < minBox {
			fh = max(foldedH, h-minBox)
		}
		return uv.Rect(area.Min.X, area.Min.Y, area.Dx(), fh), uv.Rect(area.Min.X, area.Min.Y+fh, area.Dx(), h-fh)
	}
}

func (d *drawerState) drawFilesBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	a := d.app
	p := &a.panels
	hits.OnClick(box, func(_, _ int) { p.focusPanel(panelFiles); a.loop.markFrameDirty() })
	focused := p.focus == panelFiles
	borderFg, hdrFg := a.theme.Hairline, a.pal.Text
	if focused {
		borderFg, hdrFg = a.pal.Focus, a.pal.Focus
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1

	drawTextAt(scr, innerX+1, hdrY, max(1, innerW-5), "FILES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	if !a.isMobile() {
		chevX := innerX + innerW - 3
		drawTextAt(scr, chevX, hdrY, 3, foldChevron(p.filesFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
		hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) { p.filesFolded = !p.filesFolded; a.loop.markFrameDirty() })
		if p.filesFolded {
			d.filter.files.editing = false
			return
		}
	}
	if box.Dy() < 4 {
		d.filter.files.editing = false
		return
	}

	cx, cy, cw, visible := panelContentRect(box, a.comp.height < 20)
	if visible <= 0 {
		d.filter.files.editing = false
		return
	}
	mutedSt := uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg}
	switch {
	case d.remote:
		d.filter.files.editing = false
		drawTextAt(scr, cx+1, cy, max(1, cw-2), "(remote workspace)", mutedSt)
	case d.fileErr != "":
		d.filter.files.editing = false
		drawTextAt(scr, cx+1, cy, max(1, cw-2), truncateText(d.fileErr, max(1, cw-2)), mutedSt)
	case d.loading && len(d.files) == 0:
		d.filter.files.editing = false
		drawTextAt(scr, cx+1, cy, max(1, cw-2), "loading…", mutedSt)
	default:
		d.drawFilesList(scr, box, uv.Rect(cx, cy, cw, visible), focused, hits)
	}
}

func (d *drawerState) drawFilesList(scr uv.Screen, box, content uv.Rectangle, focused bool, hits *HitMap) {
	a := d.app
	p := &a.panels
	x, y, w, visible := content.Min.X, content.Min.Y, content.Dx(), content.Dy()
	files := d.filteredFiles()
	if d.showFilterBar(panelFiles) && visible > 0 {
		d.drawFilterBar(scr, uv.Rect(x, y, w, 1), panelFiles, len(files), len(d.files), hits)
		y++
		visible--
	}
	if visible <= 0 {
		return
	}
	if len(files) == 0 && d.filter.isActive(panelFiles) {
		drawTextAt(scr, x+1, y, max(1, w-2), "no matches", uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
		return
	}
	cur := p.clampCursor(panelFiles)
	d.filesScroll.syncCursorOnly(cur, len(files), visible)
	start, itemRows, more := d.filesScroll.window(len(files), visible)
	for i := start; i < len(files) && i < start+itemRows; i++ {
		ent := &files[i]
		isCur := focused && i == cur
		rowBg := a.theme.RailBg
		glyph, fg := "  ", a.pal.Subtext
		if ent.isDir {
			glyph, fg = "▸ ", a.pal.Accent
			if d.expanded[ent.relPath] {
				glyph = "▾ "
			}
		}
		rowSt := uv.Style{Fg: fg, Bg: rowBg}
		if isCur {
			rowBg = a.theme.CursorRowBg
			rowSt = uv.Style{Fg: a.pal.Text, Bg: rowBg, Attrs: uv.AttrBold}
			fillRect(scr, uv.Rect(x, y, w, 1), rowSt)
		}
		line := repeatChar(' ', ent.depth*2) + glyph + ent.name
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText(line, max(1, w-2)), rowSt)
		idx, isDir, rel := i, ent.isDir, ent.relPath
		hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
			p.focusPanel(panelFiles)
			p.cursor[panelFiles] = idx
			if isDir {
				d.expanded[rel] = !d.expanded[rel]
				d.refreshFilesOnly(rel)
				d.viewer.previewIfOpen(d.cwd, rel)
			} else if d.cwd != "" {
				d.viewer.openPath(d.cwd, rel, a.isMobile())
			}
			a.loop.markFrameDirty()
		})
		y++
	}
	if more > 0 {
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, w-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	hits.OnWheel(box, func(_, _, delta int) {
		d.filesScroll.wheel(delta, len(files), visible, false)
		a.loop.markFrameDirty()
	})
}

func (d *drawerState) drawChangesBox(scr uv.Screen, box uv.Rectangle, hits *HitMap) {
	if box.Empty() || box.Dy() < 3 {
		return
	}
	a := d.app
	p := &a.panels
	hits.OnClick(box, func(_, _ int) { p.focusPanel(panelChanges); a.loop.markFrameDirty() })
	focused := p.focus == panelChanges
	borderFg, hdrFg := a.theme.Hairline, a.pal.Text
	if focused {
		borderFg, hdrFg = a.pal.Focus, a.pal.Focus
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawRoundedBox(scr, box, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1

	cx := innerX + 1
	cx += drawTextAt(scr, cx, hdrY, max(1, innerW-5), "CHANGES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	if d.branch != "" && cx+2 < innerX+innerW-3 {
		rem := max(0, innerX+innerW-3-cx-1)
		drawTextAt(scr, cx+1, hdrY, rem, truncateText(d.branch, rem), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	if !a.isMobile() {
		chevX := innerX + innerW - 3
		drawTextAt(scr, chevX, hdrY, 3, foldChevron(p.changesFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
		hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) { p.changesFolded = !p.changesFolded; a.loop.markFrameDirty() })
		if p.changesFolded {
			d.filter.changes.editing = false
			return
		}
	}
	if box.Dy() < 4 {
		d.filter.changes.editing = false
		return
	}
	d.drawChangesBody(scr, box, focused, hits)
}

func (d *drawerState) drawChangesBody(scr uv.Screen, box uv.Rectangle, focused bool, hits *HitMap) {
	a := d.app
	cx, cy, cw, visible := panelContentRect(box, a.comp.height < 20)
	if visible <= 0 {
		d.filter.changes.editing = false
		return
	}
	mutedSt := uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg}
	switch {
	case d.remote:
		d.filter.changes.editing = false
		drawTextAt(scr, cx+1, cy, max(1, cw-2), "(remote workspace)", mutedSt)
	case d.gitErr != "":
		d.filter.changes.editing = false
		drawTextAt(scr, cx+1, cy, max(1, cw-2), truncateText(d.gitErr, max(1, cw-2)), mutedSt)
	case len(d.changes) == 0:
		d.filter.changes.editing = false
		drawTextAt(scr, cx+1, cy, max(1, cw-2), "clean working tree", mutedSt)
	default:
		d.drawChangesList(scr, box, uv.Rect(cx, cy, cw, visible), focused, hits)
	}
}

func (d *drawerState) drawChangesList(scr uv.Screen, box, content uv.Rectangle, focused bool, hits *HitMap) {
	a := d.app
	p := &a.panels
	x, y, w, visible := content.Min.X, content.Min.Y, content.Dx(), content.Dy()
	changes := d.filteredChanges()
	if d.showFilterBar(panelChanges) && visible > 0 {
		d.drawFilterBar(scr, uv.Rect(x, y, w, 1), panelChanges, len(changes), len(d.changes), hits)
		y++
		visible--
	}
	if visible <= 0 {
		return
	}
	if len(changes) == 0 && d.filter.isActive(panelChanges) {
		drawTextAt(scr, x+1, y, max(1, w-2), "no matches", uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
		return
	}
	cur := p.clampCursor(panelChanges)
	d.changesScroll.syncCursorOnly(cur, len(changes), visible)
	start, itemRows, more := d.changesScroll.window(len(changes), visible)
	for i := start; i < len(changes) && i < start+itemRows; i++ {
		ch := &changes[i]
		d.drawChangeRow(scr, uv.Rect(x, y, w, 1), ch, focused && i == cur)
		idx := i
		hits.OnClick(uv.Rect(x, y, w, 1), func(_, _ int) {
			p.focusPanel(panelChanges)
			p.cursor[panelChanges] = idx
			a.loop.markFrameDirty()
		})
		y++
	}
	if more > 0 {
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, w-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	hits.OnWheel(box, func(_, _, delta int) {
		d.changesScroll.wheel(delta, len(changes), visible, false)
		a.loop.markFrameDirty()
	})
}

func (d *drawerState) drawChangeRow(scr uv.Screen, row uv.Rectangle, ch *drawerChangeEntry, isCur bool) {
	a := d.app
	rowBg := a.theme.RailBg
	pathSt := uv.Style{Fg: a.pal.Subtext, Bg: rowBg}
	if isCur {
		rowBg = a.theme.CursorRowBg
		pathSt = uv.Style{Fg: a.pal.Text, Bg: rowBg, Attrs: uv.AttrBold}
		fillRect(scr, row, pathSt)
	}
	codeFg := a.theme.YellowOnSubtle
	switch {
	case strings.ContainsAny(ch.code, "A?"):
		codeFg = a.theme.GreenOnSubtle
	case strings.Contains(ch.code, "D"):
		codeFg = a.theme.RailRedFg
	}
	codeW := ansi.StringWidth(ch.code)
	drawTextAt(scr, row.Min.X+1, row.Min.Y, min(3, max(1, row.Dx()-2)), ch.code, uv.Style{Fg: codeFg, Bg: rowBg, Attrs: uv.AttrBold})
	if pathX := row.Min.X + 2 + max(1, codeW); pathX < row.Max.X-1 {
		drawTextAt(scr, pathX, row.Min.Y, row.Max.X-1-pathX, truncateText(ch.path, row.Max.X-1-pathX), pathSt)
	}
}

func (d *drawerState) sendSelectedFileRef() {
	files := d.filteredFiles()
	if len(files) == 0 {
		return
	}
	ent := files[d.app.panels.clampCursor(panelFiles)]
	d.viewer.sendFileRefFromList(ent.relPath)
}

func (d *drawerState) openSelectedFileInEditor() {
	files := d.filteredFiles()
	if len(files) == 0 {
		return
	}
	ent := files[d.app.panels.clampCursor(panelFiles)]
	if ent.isDir {
		return
	}
	d.viewer.openFileInEditor(d.cwd, ent.relPath, 0)
}

func (d *drawerState) openSelectedFileExternal() {
	files := d.filteredFiles()
	if len(files) == 0 {
		return
	}
	ent := files[d.app.panels.clampCursor(panelFiles)]
	d.viewer.openExternal(d.cwd, ent.relPath, ent.isDir)
}
