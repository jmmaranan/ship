package tui

import (
	"context"
	"path"
	"slices"
	"strconv"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

const (
	defaultDrawerWidth = 28
	minDrawerWidth     = 20
	maxDrawerWidth     = 56
)

type drawerState struct {
	app             *App
	cwd             string
	remote          bool
	loaded          bool // cwd's snapshot has arrived, even if it was empty
	loading         bool
	inFlight        bool
	autoInFlight    bool
	pendingAuto     bool
	gen             uint64
	filesGen        uint64
	nextPollAllowed time.Time
	lastTimedOut    bool
	expanded        map[string]bool
	files           []drawerFileEntry
	filesScroll     listScroll
	fileErr         string
	branch          string
	repoRoot        string
	gitPrefix       string
	changes         []drawerChangeEntry
	changesScroll   listScroll
	gitErr          string
	filter          listFilterState
	viewer          fileViewerState
	diff            diffReviewState
}

type drawerFullSnapshot struct {
	filesGen       uint64
	sameCwd        bool
	isAuto         bool
	dur            time.Duration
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
	keepFocus     bool
	files         []drawerFileEntry
	fileErr       string
}

func newDrawerState(app *App) drawerState {
	return drawerState{
		app:      app,
		expanded: make(map[string]bool),
		viewer:   fileViewerState{app: app},
		diff: diffReviewState{
			app:              app,
			changesCollapsed: make(map[string]bool),
			cache: &diffCache{
				loadSem:  make(chan struct{}, 1),
				comments: newDiffCommentStore(),
			},
		},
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
		d.resetRemoteState()
		return
	}
	d.remote = false
	if cwd == "" {
		cwd = defaultWorkingDir()
	}
	if cwd == d.cwd && ((d.inFlight && !d.autoInFlight) || d.loaded) {
		return
	}
	if cwd != d.cwd {
		if d.viewer.open {
			d.viewer.close()
		}
		if d.diff.open {
			d.diff.close()
		}
		d.diff.changesCollapsed = make(map[string]bool)
		d.expanded = make(map[string]bool)
		d.repoRoot = ""
		d.gitPrefix = ""
		d.nextPollAllowed = time.Time{}
		d.lastTimedOut = false
		d.pendingAuto = false
		d.filter.clearAll()
		d.filesScroll, d.changesScroll = listScroll{}, listScroll{}
		d.loaded = false
		a.panels.cursor[panelFiles], a.panels.cursor[panelChanges] = 0, 0
	}
	d.startRefresh(cwd, false)
}

func (d *drawerState) shouldAutoRefresh() bool {
	a := d.app
	if !a.comp.outerFocused || d.remote || d.cwd == "" {
		return false
	}
	layout := a.currentBentoLayout()
	if layout.mobile {
		return !layout.mobilePanel.Empty() && (a.panels.focus == panelFiles || a.panels.focus == panelChanges)
	}
	return !layout.drawer.Empty() && (!a.panels.filesFolded || !a.panels.changesFolded)
}

func (d *drawerState) scheduleAutoRefresh() {
	if !d.shouldAutoRefresh() {
		return
	}
	if d.inFlight {
		d.pendingAuto = true
		return
	}
	if d.lastTimedOut && time.Now().Before(d.nextPollAllowed) {
		return
	}
	d.app.timers.armDrawerRefresh(drawerFastDebounce)
}

func (d *drawerState) pollRefresh(fast bool) {
	if !d.shouldAutoRefresh() {
		d.app.timers.syncDrawerPoll(false)
		return
	}
	machine, cwd := d.activeContext()
	if machine != "" {
		d.resetRemoteState()
		d.app.timers.syncDrawerPoll(false)
		return
	}
	if cwd == "" {
		cwd = defaultWorkingDir()
	}
	if cwd != d.cwd {
		d.maybeRefresh()
		return
	}
	if d.inFlight {
		return
	}
	if (!fast || d.lastTimedOut) && !d.nextPollAllowed.IsZero() && time.Now().Before(d.nextPollAllowed) {
		return
	}
	d.startRefresh(cwd, true)
}

func (d *drawerState) currentFileRelPath() string {
	files := d.filteredFiles()
	if len(files) == 0 {
		return ""
	}
	return files[d.app.panels.clampCursor(panelFiles)].relPath
}

func (d *drawerState) currentChangePath() string {
	rows := d.filteredChangeRows()
	if len(rows) == 0 {
		return ""
	}
	return rows[d.app.panels.clampCursor(panelChanges)].path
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

func (d *drawerState) startRefresh(cwd string, isAuto bool) {
	a := d.app
	sameCwd := cwd == d.cwd
	prevFileRel, prevChangePath := "", ""
	cachedRoot, cachedPrefix := "", ""
	if sameCwd {
		prevFileRel = d.currentFileRelPath()
		prevChangePath = d.currentChangePath()
		if isAuto {
			cachedRoot, cachedPrefix = d.repoRoot, d.gitPrefix
		}
	}
	d.cwd = cwd
	d.loading = !sameCwd || !d.loaded
	d.inFlight = true
	d.autoInFlight = isAuto
	d.gen++
	if !isAuto {
		d.filesGen++
	}
	gen, filesGen := d.gen, d.filesGen
	expandedCopy := d.copyExpanded()
	a.loop.spawnBG(func(ctx context.Context) {
		start := time.Now()
		files, fileErr := readDrawerFiles(cwd, expandedCopy)
		gitSnap := readDrawerGitStatusWithCache(ctx, cwd, cachedRoot, cachedPrefix)
		dur := time.Since(start)
		a.loop.post(func() { //nolint:contextcheck // UI-loop callback spawns fresh bg task with App shutdown ctx
			if d.gen != gen {
				return
			}
			d.applyFullSnapshot(&drawerFullSnapshot{
				filesGen:       filesGen,
				sameCwd:        sameCwd,
				isAuto:         isAuto,
				dur:            dur,
				prevFileRel:    prevFileRel,
				prevChangePath: prevChangePath,
				files:          files,
				fileErr:        fileErr,
				gitSnap:        gitSnap,
			})
		})
	})
}

func drawerRefreshBackoff(dur time.Duration, timedOut bool) time.Duration {
	if timedOut {
		return drawerMaxBackoff
	}
	if backoff := min(drawerMaxBackoff, 4*dur); backoff > drawerPollInterval {
		return backoff
	}
	return 0
}

func (d *drawerState) finishRefreshPending() {
	if !d.pendingAuto {
		return
	}
	d.pendingAuto = false
	if !d.lastTimedOut && d.shouldAutoRefresh() {
		d.app.timers.armDrawerRefresh(drawerFastDebounce)
	}
}

func (d *drawerState) snapshotUnchanged(snap *drawerFullSnapshot, preserveGit bool) bool {
	if !snap.isAuto || !snap.sameCwd || !d.loaded || d.diff.pendingStatusReload {
		return false
	}
	filesMatch := d.filesGen != snap.filesGen || (slices.Equal(d.files, snap.files) && d.fileErr == snap.fileErr)
	if !filesMatch {
		return false
	}
	if preserveGit {
		return true
	}
	return d.branch == snap.gitSnap.branch &&
		d.repoRoot == snap.gitSnap.repoRoot &&
		d.gitPrefix == snap.gitSnap.prefix &&
		d.gitErr == snap.gitSnap.errMsg &&
		slices.Equal(d.changes, snap.gitSnap.changes)
}

func (d *drawerState) applyFullSnapshot(snap *drawerFullSnapshot) {
	a := d.app
	now := time.Now()
	d.lastTimedOut = snap.gitSnap.errMsg == "(git status timed out)"
	if backoff := drawerRefreshBackoff(snap.dur, d.lastTimedOut); backoff > 0 {
		d.nextPollAllowed = now.Add(backoff)
	} else {
		d.nextPollAllowed = time.Time{}
	}
	d.loading, d.inFlight, d.autoInFlight = false, false, false

	preserveGit := snap.isAuto && snap.sameCwd && d.loaded && d.lastTimedOut
	if d.snapshotUnchanged(snap, preserveGit) {
		d.finishRefreshPending()
		return
	}

	d.loaded = true
	prevFileCur, prevChangeCur := a.panels.cursor[panelFiles], a.panels.cursor[panelChanges]
	fileCurVisible := d.filesScroll.cursorVisible(prevFileCur)
	changeCurVisible := d.changesScroll.cursorVisible(prevChangeCur)
	if d.filesGen == snap.filesGen {
		d.applyFilesRetention(snap, fileCurVisible)
	}
	if !preserveGit {
		targetChange := pickRetainedPath(snap.prevChangePath, d.currentChangePath())
		d.applyGitSnapshot(snap, targetChange, changeCurVisible)
	}
	if a.panels.clampCursor(panelFiles) != prevFileCur && (!snap.isAuto || fileCurVisible) {
		d.filesScroll.syncNext = true
	}
	if a.panels.clampCursor(panelChanges) != prevChangeCur && (!snap.isAuto || changeCurVisible) {
		d.changesScroll.syncNext = true
	}
	a.loop.markFrameDirty()
	d.finishRefreshPending()
}

func (d *drawerState) applyGitSnapshot(snap *drawerFullSnapshot, targetChange string, curWasVisible bool) {
	d.branch, d.repoRoot, d.gitPrefix = snap.gitSnap.branch, snap.gitSnap.repoRoot, snap.gitSnap.prefix
	d.changes, d.gitErr = snap.gitSnap.changes, snap.gitSnap.errMsg
	d.diff.commentStore().setRepo(d.effectiveRepoRoot())
	if d.diff.pendingStatusReload && d.diff.open {
		d.diff.applyRefreshedStatus(d.changes, d.effectiveRepoRoot(), d.gitPrefix)
	}
	d.retainChangeCursor(snap.sameCwd, snap.isAuto, targetChange, curWasVisible)
}

func (d *drawerState) retainChangeCursor(sameCwd, isAuto bool, targetChange string, curWasVisible bool) {
	if !sameCwd || targetChange == "" {
		return
	}
	prevCur := d.app.panels.cursor[panelChanges]
	rows := d.filteredChangeRows()
	for i := range rows {
		if rows[i].path == targetChange {
			d.app.panels.cursor[panelChanges] = i
			if !isAuto || (curWasVisible && i != prevCur) {
				d.changesScroll.syncNext = true
			}
			return
		}
	}
}

func (d *drawerState) applyFilesRetention(snap *drawerFullSnapshot, curWasVisible bool) {
	targetFile := pickRetainedPath(snap.prevFileRel, d.currentFileRelPath())
	prevCur := d.app.panels.cursor[panelFiles]
	d.files, d.fileErr = snap.files, snap.fileErr
	if snap.sameCwd && targetFile != "" {
		if idx := findRelPathOrAncestor(d.filteredFiles(), targetFile); idx >= 0 {
			d.app.panels.cursor[panelFiles] = idx
			if !snap.isAuto || (curWasVisible && idx != prevCur) {
				d.filesScroll.syncNext = true
			}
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
	d.refreshFilesAsync(anchorRel, "", false, false)
}

func (d *drawerState) refreshFilesReveal(relPath, missToast string) {
	d.refreshFilesAsync(relPath, missToast, true, false)
}

func (d *drawerState) refreshFilesAsync(targetRel, revealDisplay string, isReveal, keepFocus bool) {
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
				keepFocus:     keepFocus,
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
		applyRevealFocus(&a.panels, a.isMobile(), snap.keepFocus)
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

func (d *drawerState) resetRemoteState() {
	if d.viewer.open {
		d.viewer.close()
	}
	if d.diff.open {
		d.diff.close()
	}
	d.diff.commentStore().setRepo("")
	d.diff.changesCollapsed = make(map[string]bool)
	d.remote = true
	d.cwd, d.branch, d.repoRoot, d.gitPrefix, d.fileErr, d.gitErr = "", "", "", "", "", ""
	d.files, d.changes = nil, nil
	d.filter.clearAll()
	d.filesScroll, d.changesScroll = listScroll{}, listScroll{}
	d.loading, d.inFlight, d.autoInFlight, d.pendingAuto, d.loaded = false, false, false, false, false
	d.nextPollAllowed = time.Time{}
	d.lastTimedOut = false
	d.gen++
	d.filesGen++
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
	if p.drawerZoomed && !a.isMobile() {
		return
	}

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
				a.cfg.DrawerWidth = nextW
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
		borderFg, hdrFg = a.pal.Focus, focusTextFg(a.pal.Focus, a.theme.RailBg, a.pal.Text)
	}
	borderSt := uv.Style{Fg: borderFg, Bg: a.theme.RailBg}
	drawStyledBox(scr, box, a.cfg.BorderStyle, borderSt, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	d.drawFilesHeader(scr, box, hdrFg, hits)
	if !a.isMobile() && p.filesFolded {
		d.filter.files.editing = false
		return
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

func (d *drawerState) drawFilesHeader(scr uv.Screen, box uv.Rectangle, hdrFg uvColor, hits *HitMap) {
	a := d.app
	p := &a.panels
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1
	titleMax := max(1, innerW-5)
	if !a.isMobile() && innerW >= 12 {
		titleMax = max(1, innerW-9)
	}
	drawTextAt(scr, innerX+1, hdrY, titleMax, "FILES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	if a.isMobile() {
		return
	}
	chevX := innerX + innerW - 3
	if innerW >= 12 {
		d.drawZoomControl(scr, chevX-3, hdrY, hits)
	}
	drawTextAt(scr, chevX, hdrY, 3, foldChevron(p.filesFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
	hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) {
		p.filesFolded = !p.filesFolded
		if !p.filesFolded {
			d.scheduleAutoRefresh()
		}
		a.loop.markFrameDirty()
	})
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
	rowRect, vbar := splitSurfaceVScrollRect(uv.Rect(x, y, w, visible), len(files) > visible, 8)
	w = rowRect.Dx()
	start, itemRows, more := d.filesScroll.window(len(files), visible)
	for i := start; i < len(files) && i < start+itemRows; i++ {
		ent := &files[i]
		rowBg, glyph, fg := a.theme.RailBg, "  ", a.pal.Subtext
		if ent.isDir {
			glyph, fg = dirChevron(d.expanded[ent.relPath]), a.pal.Accent
		}
		rowSt := uv.Style{Fg: fg, Bg: rowBg}
		if focused && i == cur {
			rowBg = a.theme.CursorRowBg
			rowSt = uv.Style{Fg: cursorTextFg(a.pal.Text, rowBg), Bg: rowBg, Attrs: uv.AttrBold}
			fillRect(scr, uv.Rect(x, y, w, 1), rowSt)
		}
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText(repeatChar(' ', ent.depth*2)+glyph+ent.name, max(1, w-2)), rowSt)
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
	drawPanelListVScroll(scr, hits, &panelVScrollOpts{
		wheelBox: box, bar: vbar, scroll: &d.filesScroll, maxStart: max(0, len(files)-visible), visible: visible,
		pal: &a.pal, th: &a.theme, onRedraw: a.loop.markFrameDirty,
		onWheel: func(delta int) { d.filesScroll.wheel(delta, len(files), visible, false) },
	})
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
