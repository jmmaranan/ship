package tui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"os/exec"
	"path/filepath"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
)

type viewerCache struct {
	loadSem     chan struct{}
	loadCancel  context.CancelFunc
	mdGen       uint64
	mdWidth     int
	mdDark      bool
	mdReady     bool
	mdInFlight  bool
	mdRenders   uint64
	mdLines     []preview.StyledLine
	wrapGen     uint64
	wrapWidth   int
	wrapOn      bool
	wrapSource  bool
	wrapLines   []preview.StyledLine
	search      *viewerSearchState
	hscroll     hScrollState
	pendingLine int
}

type fileViewerState struct {
	app             *App
	open            bool
	relPath         string
	absPath         string
	cwd             string
	gen             uint64
	loading         bool
	content         *preview.Content
	sourceMode      bool
	wrap            bool
	wrapSet         bool
	cursor          int
	scroll          int
	selecting       bool
	selAnchor       int
	dragging        bool
	lastRect        uv.Rectangle
	lastVisible     int
	imgHostID       uint32
	imgUploaded     bool
	imgPlaced       bool
	imgLastRect     uv.Rectangle
	imgLastKey      string
	openExternalFn  func(name string, args []string) error
	lookupBrowserFn func(absPath string) (string, []string, bool)
	editorArgvFn    func(absPath string, line int) ([]string, error)
	spawnEditorFn   func(argv []string, cwd string)
	cache           *viewerCache
}

func (v *fileViewerState) ensureCache() *viewerCache {
	if v.cache == nil {
		v.cache = &viewerCache{loadSem: make(chan struct{}, 1)}
	} else if v.cache.loadSem == nil {
		v.cache.loadSem = make(chan struct{}, 1)
	}
	return v.cache
}

func (v *fileViewerState) cancelInFlight() {
	if v.cache != nil && v.cache.loadCancel != nil {
		v.cache.loadCancel()
		v.cache.loadCancel = nil
	}
}

func (v *fileViewerState) isGlamourRendered() bool {
	return v.content != nil && (v.content.Kind == preview.KindMarkdown || v.content.Kind == preview.KindHTML) && !v.sourceMode
}

func (v *fileViewerState) isRenderedMode() bool {
	return v.content != nil && v.content.HasRendered && !v.sourceMode
}

func isDarkColor(c color.Color) bool {
	if c == nil {
		return true
	}
	r, g, b, _ := c.RGBA()
	return (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) < 32768
}

func (v *fileViewerState) effectiveWrap() bool {
	if v.wrapSet {
		return v.wrap
	}
	return v.app.isMobile()
}

func (v *fileViewerState) openPath(cwd, relPath string, focusViewer bool) {
	if cwd == "" || relPath == "" {
		return
	}
	if v.app.panels.drawer.diff.open {
		v.app.panels.drawer.diff.close()
	}
	wasOpen := v.open
	v.open = true
	if focusViewer {
		v.app.panels.focus = panelFileViewer
	}
	if wasOpen != v.open || focusViewer {
		v.app.syncPaneSizes()
	}
	// Always re-read from disk on open/reopen so external editor changes appear immediately.
	v.loadPath(cwd, relPath)
}

func (v *fileViewerState) previewIfOpen(cwd, relPath string) {
	if !v.open || cwd == "" || relPath == "" {
		return
	}
	if v.cwd == cwd && v.relPath == relPath {
		return
	}
	v.loadPath(cwd, relPath)
}

func (v *fileViewerState) loadPath(cwd, relPath string) {
	v.cancelInFlight()
	v.clearKittyImage()
	v.cwd = cwd
	v.relPath = relPath
	v.absPath = ""
	v.loading = true
	v.content = nil
	v.cursor = 0
	v.scroll = 0
	v.selecting = false
	if v.cache != nil {
		v.cache.search.clear()
	}
	v.sourceMode = false
	v.gen++
	gen := v.gen
	cache := v.ensureCache()
	cache.pendingLine = 0
	cache.mdGen, cache.mdLines, cache.mdReady, cache.mdInFlight = 0, nil, false, false
	cache.wrapGen, cache.wrapLines = 0, nil
	cache.hscroll.reset()

	maxPxW, maxPxH := v.targetImagePixels()
	mdW := max(20, v.contentWrapWidth())
	mdDark := isDarkColor(v.app.pal.Bg)
	ctx, cancel := context.WithCancel(context.Background())
	cache.loadCancel = cancel
	sem := cache.loadSem

	a := v.app
	a.loop.spawnBG(func(bgCtx context.Context) {
		stop := context.AfterFunc(bgCtx, cancel)
		defer stop()
		defer cancel()
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		loaded := preview.ReadWorkspaceFileWithOptions(ctx, cwd, relPath, preview.ReadOptions{
			ImgMaxPxW: maxPxW,
			ImgMaxPxH: maxPxH,
			MDWidth:   mdW,
			MDDark:    mdDark,
		})
		a.loop.post(func() { //nolint:contextcheck // UI-loop callback starts fresh async render with App shutdown ctx
			v.applyLoadedContent(gen, mdW, mdDark, &loaded)
		})
	})
	a.loop.markFrameDirty()
}

func (v *fileViewerState) applyLoadedContent(gen uint64, mdW int, mdDark bool, loaded *preview.Content) {
	if v.gen != gen || !v.open {
		return
	}
	v.loading = false
	v.content = loaded
	v.absPath = loaded.AbsPath
	if loaded.RenderTimedOut {
		v.sourceMode = true
		c := v.ensureCache()
		c.mdGen, c.mdReady, c.mdInFlight = gen, false, false
		viewerSearchOf(v, false).afterContentLoaded(v)
		applyViewerPendingLine(v)
		v.app.showToastNow("Render timed out or too complex — showing source", true)
		v.app.loop.markFrameDirty()
		return
	}
	if loaded.Kind == preview.KindMarkdown || loaded.Kind == preview.KindHTML {
		lines := loaded.StyledLines
		if lines == nil {
			lines = []preview.StyledLine{}
		}
		c := v.ensureCache()
		c.mdGen, c.mdWidth, c.mdDark, c.mdLines, c.mdReady = gen, mdW, mdDark, lines, true
		c.mdRenders++
	}
	viewerSearchOf(v, false).afterContentLoaded(v)
	applyViewerPendingLine(v)
	v.app.loop.markFrameDirty()
}

func (v *fileViewerState) targetImagePixels() (maxW, maxH int) {
	pxW, pxH := v.app.comp.cellPixels()
	layout := v.app.currentBentoLayout()
	cols, rows := layout.viewer.Dx()-2, layout.viewer.Dy()-4
	if cols <= 0 {
		cols = 60
	}
	if rows <= 0 {
		rows = 24
	}
	return max(64, cols*int(pxW)), max(64, rows*int(pxH))
}

func (v *fileViewerState) close() {
	v.cancelInFlight()
	v.clearKittyImage()
	v.open = false
	v.loading = false
	v.selecting = false
	v.dragging = false
	if v.cache != nil {
		v.cache.search.clear()
	}
	v.gen++
	if v.cache != nil {
		v.cache.mdGen, v.cache.mdLines, v.cache.mdReady, v.cache.mdInFlight = 0, nil, false, false
		v.cache.wrapGen, v.cache.wrapLines, v.cache.hscroll.offset, v.cache.pendingLine = 0, nil, 0, 0
	}
	a := v.app
	if a.panels.focus == panelFileViewer {
		if a.isMobile() || !a.currentBentoLayout().drawer.Empty() {
			a.panels.focus = panelFiles
		} else {
			a.panels.focus = panelNone
		}
	}
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func (v *fileViewerState) activeLines(wrapWidth int) []preview.StyledLine {
	if v.content == nil {
		return nil
	}
	if v.isGlamourRendered() && v.content.RawMarkdown != "" {
		return v.markdownLinesAsync(max(20, wrapWidth))
	}
	lines := v.content.StyledLines
	if v.content.HasRendered && v.sourceMode {
		lines = v.content.SourceLines
	}
	wrapOn := v.effectiveWrap()
	if !wrapOn || wrapWidth <= 0 {
		return lines
	}
	c := v.ensureCache()
	if c.wrapGen == v.gen && c.wrapWidth == wrapWidth && c.wrapOn == wrapOn && c.wrapSource == v.sourceMode {
		return c.wrapLines
	}
	wrapped := preview.WrapLines(lines, wrapWidth)
	c.wrapGen, c.wrapWidth, c.wrapOn, c.wrapSource, c.wrapLines = v.gen, wrapWidth, wrapOn, v.sourceMode, wrapped
	return wrapped
}

func (v *fileViewerState) markdownLinesAsync(w int) []preview.StyledLine {
	dark := isDarkColor(v.app.pal.Bg)
	c := v.ensureCache()
	if c.mdReady && c.mdGen == v.gen && c.mdWidth == w && c.mdDark == dark {
		return c.mdLines
	}
	if !c.mdInFlight && v.content != nil && v.content.RawMarkdown != "" {
		v.startMarkdownRenderBG(w, dark)
	}
	if c.mdReady && c.mdGen == v.gen {
		return c.mdLines
	}
	return v.content.StyledLines
}

func (v *fileViewerState) startMarkdownRenderBG(w int, dark bool) {
	c := v.ensureCache()
	c.mdInFlight = true
	gen, raw := v.gen, v.content.RawMarkdown
	emoji := v.content.Kind == preview.KindMarkdown
	a := v.app
	a.loop.spawnBG(func(bgCtx context.Context) {
		lines, err := preview.RenderMarkdownWithTimeout(bgCtx, []byte(raw), w, dark, emoji, 0)
		a.loop.post(func() { v.finishMarkdownRender(gen, w, dark, lines, err) })
	})
}

func (v *fileViewerState) finishMarkdownRender(gen uint64, w int, dark bool, lines []preview.StyledLine, err error) {
	if v.gen != gen || !v.open {
		return
	}
	mc := v.ensureCache()
	mc.mdInFlight = false
	if err != nil {
		if errors.Is(err, preview.ErrRenderTimeout) || errors.Is(err, preview.ErrRenderTooComplex) {
			v.sourceMode = true
			if v.content != nil {
				v.content.RenderTimedOut = true
			}
			v.app.showToastNow("Render timed out or too complex — showing source", true)
		}
		v.app.loop.markFrameDirty()
		return
	}
	if lines == nil {
		lines = []preview.StyledLine{}
	}
	mc.mdGen, mc.mdWidth, mc.mdDark, mc.mdLines, mc.mdReady = gen, w, dark, lines, true
	mc.mdRenders++
	v.app.loop.markFrameDirty()
}

func (v *fileViewerState) handleKey(k uv.Key) {
	if v.handleViewActionKey(k) {
		return
	}
	total := len(v.activeLines(v.contentWrapWidth()))
	page := max(1, v.lastVisible/2)
	if delta, ok := viewerScrollDelta(k, page); ok {
		v.moveCursor(v.cursor+delta, total)
		return
	}
	if isEndOrUpperG(k) {
		v.moveCursor(max(0, total-1), total)
		return
	}
	if k.Code == 'g' || k.Code == uv.KeyHome {
		v.moveCursor(0, total)
	}
}

func (v *fileViewerState) handleViewActionKey(k uv.Key) bool {
	if v.handleSearchOrCloseKey(k) {
		return true
	}
	switch {
	case k.Code == uv.KeyBackspace:
		if v.app.isMobile() {
			v.close()
		}
	case v.app.panels.drawer.handleZoomShortcut(k):
	case v.handleHScrollKey(k):
	case isKeyRune(k, 'O') || (k.Code == 'o' && k.Mod.Contains(uv.ModShift)):
		v.openExternalCurrent()
	case isKeyRune(k, '@'):
		v.sendReference()
	case isKeyRune(k, 'V') || k.Code == uv.KeySpace:
		v.toggleSelectAnchor()
	default:
		return v.handleSimpleViewerKey(k.Code)
	}
	return true
}

func (v *fileViewerState) handleSearchOrCloseKey(k uv.Key) bool {
	switch {
	case k.Code == uv.KeyEscape || isPlainQ(k):
		if s := viewerSearchOf(v, false); k.Code == uv.KeyEscape && (s.isActive() || s.isEditing()) {
			s.clear()
			v.app.loop.markFrameDirty()
			return true
		}
		v.app.input.suppressRepeatCode = k.Code
		v.close()
	case isSlashTriggerKey(k):
		viewerSearchOf(v, true).begin(v)
	case isKeyRune(k, 'N') || (k.Code == 'n' && k.Mod.Contains(uv.ModShift)):
		viewerSearchOf(v, false).jumpMatch(v, -1)
	case k.Code == 'n':
		viewerSearchOf(v, false).jumpMatch(v, 1)
	default:
		return false
	}
	return true
}

func (v *fileViewerState) handleSimpleViewerKey(code rune) bool {
	switch code {
	case 'w':
		v.toggleWrap()
	case 'v':
		v.toggleSourceMode()
	case 'b':
		v.openInBrowser()
	case 'e':
		v.openInEditor()
	case 'r':
		if v.open && v.cwd != "" && v.relPath != "" {
			v.loadPath(v.cwd, v.relPath)
		}
	default:
		return false
	}
	return true
}

func (v *fileViewerState) moveCursor(next, total int) {
	if total <= 0 {
		v.cursor = 0
		v.scroll = 0
		return
	}
	v.cursor = max(0, min(next, total-1))
	v.ensureVisible(total)
}

func (v *fileViewerState) ensureVisible(total int) {
	vis := max(1, v.lastVisible)
	if v.cursor < v.scroll {
		v.scroll = v.cursor
	} else if v.cursor >= v.scroll+vis {
		v.scroll = v.cursor - vis + 1
	}
	v.scroll = clampScroll(v.scroll, total, vis)
}

func (v *fileViewerState) toggleWrap() {
	v.wrap = !v.effectiveWrap()
	v.wrapSet = true
	v.cursor, v.scroll, v.selecting = 0, 0, false
	v.hScrollState(false).reset()
	v.app.loop.markFrameDirty()
}

func (v *fileViewerState) toggleSourceMode() {
	if v.content == nil || !v.content.HasRendered {
		return
	}
	if v.content.RenderTimedOut {
		v.sourceMode = true
		v.app.showToastNow("Render timed out or too complex — showing source", true)
		return
	}
	v.sourceMode = !v.sourceMode
	if v.isRenderedMode() {
		viewerSearchOf(v, false).clear()
	}
	v.cursor, v.scroll, v.selecting = 0, 0, false
	v.hScrollState(false).reset()
	v.app.loop.markFrameDirty()
}

func (v *fileViewerState) toggleSelectAnchor() {
	if v.selecting {
		v.selecting = false
	} else {
		v.selecting = true
		v.selAnchor = v.cursor
	}
	v.app.loop.markFrameDirty()
}

func (v *fileViewerState) currentSourceLine() int {
	if v.isRenderedMode() {
		return 0
	}
	lines := v.activeLines(v.contentWrapWidth())
	if len(lines) == 0 || v.cursor < 0 || v.cursor >= len(lines) {
		return 0
	}
	return lines[v.cursor].OrigLine
}

func (v *fileViewerState) selectedLineRange() (start, end int, ok bool) {
	if !v.selecting || v.isRenderedMode() {
		return 0, 0, false
	}
	lines := v.activeLines(v.contentWrapWidth())
	if len(lines) == 0 {
		return 0, 0, false
	}
	a := max(0, min(v.selAnchor, len(lines)-1))
	b := max(0, min(v.cursor, len(lines)-1))
	if a > b {
		a, b = b, a
	}
	start, end = lines[a].OrigLine, lines[b].OrigLine
	if start <= 0 {
		return 0, 0, false
	}
	if end < start {
		end = start
	}
	return start, end, true
}

func (v *fileViewerState) isRemoteOrStale() bool {
	m, cwd := v.app.panels.drawer.activeContext()
	if m != "" {
		v.app.showToastNow("Unavailable on remote workspace", true)
		return true
	}
	if cwd != "" && v.cwd != "" && cwd != v.cwd {
		v.app.showToastNow("Workspace folder changed — reopen file", true)
		return true
	}
	return false
}

func (v *fileViewerState) sendReference() {
	if v.relPath == "" || v.isRemoteOrStale() {
		return
	}
	if err := preview.ValidateRefPath(v.relPath); err != nil {
		v.app.showToastNow("Refused @ref: "+err.Error(), true)
		return
	}
	ref := formatFileRef(v.relPath, v.selectedLineRange)
	v.sendTextToActivePane(ref)
}

func formatFileRef(relPath string, rangeFn func() (int, int, bool)) string {
	start, end, ok := 0, 0, false
	if rangeFn != nil {
		start, end, ok = rangeFn()
	}
	switch {
	case ok && end > start:
		return fmt.Sprintf("@%s:L%d-L%d ", relPath, start, end)
	case ok && start > 0:
		return fmt.Sprintf("@%s:L%d ", relPath, start)
	default:
		return fmt.Sprintf("@%s ", relPath)
	}
}

func (v *fileViewerState) sendTextToActivePane(text string) {
	a := v.app
	rt, ok := a.panels.drawer.activeLiveRuntime()
	if !ok {
		return
	}
	a.sync.maybeAdvanceSeen(rt.addr)
	if b := rt.vt.EncodePaste(text); len(b) > 0 {
		rt.sendInput(b)
	}
	a.showToastNow(fmt.Sprintf("Sent %s to %s", strings.TrimSpace(text), rt.addr), false)
}

func (v *fileViewerState) sendFileRefFromList(relPath string) {
	if relPath == "" {
		return
	}
	if m, _ := v.app.panels.drawer.activeContext(); m != "" {
		v.app.showToastNow("Unavailable on remote workspace", true)
		return
	}
	if err := preview.ValidateRefPath(relPath); err != nil {
		v.app.showToastNow("Refused @ref: "+err.Error(), true)
		return
	}
	v.sendTextToActivePane("@" + relPath + " ")
}

func (v *fileViewerState) openInEditor() {
	if v.isRemoteOrStale() {
		return
	}
	v.openFileInEditor(v.cwd, v.relPath, v.currentSourceLine())
}

func (v *fileViewerState) openFileInEditor(cwd, relPath string, line int) {
	a := v.app
	if m, _ := a.panels.drawer.activeContext(); m != "" {
		a.showToastNow("Unavailable on remote workspace", true)
		return
	}
	_, absPath, err := preview.ConfinedPath(cwd, relPath, false)
	if err != nil {
		a.activity.recordErrorAndToast("viewer.open", "Open editor failed: "+err.Error(), err, "", a.showToastNow)
		return
	}
	var argv []string
	if v.editorArgvFn != nil {
		argv, err = v.editorArgvFn(absPath, line)
	} else {
		argv, err = preview.BuildEditorArgv(preview.DefaultEditorArgv(), absPath, line)
	}
	if err != nil || len(argv) == 0 {
		a.showToastNow("No terminal editor found ($VISUAL/$EDITOR)", true)
		return
	}
	if a.isMobile() || a.comp.width < desktopViewerMinCols {
		v.close()
		a.panels.drawer.diff.close()
	}
	a.panels.focus = panelNone
	a.syncPaneSizes()
	if v.spawnEditorFn != nil {
		v.spawnEditorFn(argv, cwd)
		return
	}
	v.spawnCommandInNewTab(argv, cwd)
}

func (v *fileViewerState) openInBrowser() {
	if v.content == nil || v.content.Kind != preview.KindHTML || v.isRemoteOrStale() {
		return
	}
	_, absPath, err := preview.ConfinedPath(v.cwd, v.relPath, false)
	if err != nil {
		v.app.showToastNow("Open browser failed: "+err.Error(), true)
		return
	}
	lookup := preview.BuildBrowserCommand
	if v.lookupBrowserFn != nil {
		lookup = v.lookupBrowserFn
	}
	name, args, ok := lookup(absPath)
	if !ok {
		v.app.showToastNow("terminal-browser not found in PATH", true)
		return
	}
	argv := append([]string{name}, args...)
	if v.app.isMobile() || v.app.comp.width < desktopViewerMinCols {
		v.close()
	}
	v.app.panels.focus = panelNone
	if v.spawnEditorFn != nil {
		v.spawnEditorFn(argv, v.cwd)
		return
	}
	v.spawnCommandInNewTab(argv, v.cwd)
}

func (v *fileViewerState) spawnCommandInNewTab(argv []string, cwd string) {
	a := v.app
	machine, spaceID, _, _ := a.session.ActiveCursor()
	if spaceID == "" || len(argv) == 0 {
		return
	}
	title := filepath.Base(argv[len(argv)-1])
	a.sync.spawnTerminalForAction(&spawnTarget{
		kind:    spawnNewTab,
		machine: machine,
		spaceID: spaceID,
		tabName: title,
		cwd:     cwd,
		argv:    argv,
	})
}

func (v *fileViewerState) openExternalCurrent() {
	if v.cwd == "" || v.relPath == "" {
		return
	}
	isDir := v.content != nil && v.content.Kind == preview.KindDir
	v.openExternal(v.cwd, v.relPath, isDir)
}

func (v *fileViewerState) openExternal(cwd, relPath string, isDir bool) {
	a := v.app
	_, absPath, err := preview.ConfinedPath(cwd, relPath, isDir)
	if err != nil {
		a.showToastNow("Open failed: "+err.Error(), true)
		return
	}
	name, args, err := preview.BuildOpenExternalCommand(absPath, isDir)
	if err != nil {
		a.showToastNow("Open failed: "+err.Error(), true)
		return
	}
	if v.openExternalFn != nil {
		if err := v.openExternalFn(name, args); err != nil {
			a.showToastNow("Open failed: "+err.Error(), true)
			return
		}
		a.showToastNow("Opened "+filepath.Base(absPath), false)
		return
	}
	cmd := exec.CommandContext(context.Background(), name, args...) //nolint:gosec // G204: validated path, no shell
	preview.SetDetached(cmd)
	if err := cmd.Start(); err != nil {
		a.showToastNow("Open failed: "+err.Error(), true)
		return
	}
	go func() { _ = cmd.Wait() }()
	a.showToastNow("Opened "+filepath.Base(absPath), false)
}

func (v *fileViewerState) contentWrapWidth() int {
	innerW := v.lastRect.Dx()
	if innerW <= 0 {
		return 60
	}
	gutter := v.gutterWidth()
	return max(10, innerW-gutter-2)
}

func (v *fileViewerState) gutterWidth() int {
	if v.content == nil || v.content.Kind == preview.KindDir || v.content.Kind == preview.KindBinary || v.isGlamourRendered() {
		return 0
	}
	n := max(1, v.content.Lines)
	w := 1
	for n >= 10 {
		n /= 10
		w++
	}
	return w + 2
}

func (v *fileViewerState) hasBrowserOption() bool {
	if v.content == nil || v.content.Kind != preview.KindHTML || v.absPath == "" {
		return false
	}
	lookup := preview.BuildBrowserCommand
	if v.lookupBrowserFn != nil {
		lookup = v.lookupBrowserFn
	}
	_, _, ok := lookup(v.absPath)
	return ok
}

func (v *fileViewerState) activeCursorLineLabel(total int) string {
	if v.content == nil || v.content.Kind == preview.KindImage {
		return ""
	}
	if v.isRenderedMode() {
		pct := 0
		if total > 1 {
			pct = min(100, (v.scroll*100)/max(1, total-max(1, v.lastVisible)))
		}
		return fmt.Sprintf("Rendered · %d%% · v source for :L", pct)
	}
	ln := v.currentSourceLine()
	if ln <= 0 {
		ln = min(v.cursor+1, max(1, total))
	}
	return fmt.Sprintf("L%d/%d", ln, max(v.content.Lines, total))
}

func (v *fileViewerState) isLineSelected(visIdx int) bool {
	if !v.selecting {
		return false
	}
	lo, hi := v.selAnchor, v.cursor
	if lo > hi {
		lo, hi = hi, lo
	}
	return visIdx >= lo && visIdx <= hi
}

func (v *fileViewerState) registerViewerBodyMouse(inner uv.Rectangle, total int, hits *HitMap) {
	a := v.app
	hits.OnWheel(inner, func(_, _, delta int) {
		v.scroll = clampScroll(v.scroll-wheelScrollDelta(delta, max(1, v.lastVisible)), total, max(1, v.lastVisible))
		a.loop.markFrameDirty()
	})
	hits.OnDrag(inner, func(sx, sy int) (func(int, int), func(int, int)) {
		a.panels.focus = panelFileViewer
		idx := max(0, min(total-1, v.scroll+(sy-inner.Min.Y)))
		v.cursor = idx
		v.selAnchor = idx
		v.selecting = false
		v.dragging = false
		a.loop.markFrameDirty()
		onMove := func(_, my int) {
			next := max(0, min(total-1, v.scroll+(my-inner.Min.Y)))
			if next != idx {
				v.dragging = true
				v.selecting = true
			}
			v.cursor = next
			a.loop.markFrameDirty()
		}
		onEnd := func(_, _ int) {
			v.dragging = false
		}
		return onMove, onEnd
	})
}
