package tui

import (
	"context"
	"fmt"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
)

type diffDisplayRow struct {
	kind      preview.DiffLineKind
	srcIdx    int
	oldLine   int
	newLine   int
	isCont    bool
	isComment bool
	commentID uint64
	comment   *diffReviewComment
	spans     []preview.Span
	raw       string
}

type diffCache struct {
	loadSem    chan struct{}
	loadCancel context.CancelFunc
	search     viewerSearchState
	rowsGen    uint64
	rowsWrapW  int
	rowsWrapOn bool
	rowsDirty  bool
	rows       []diffDisplayRow
	comments   *diffCommentStore
	hscroll    hScrollState
}

type diffReviewState struct {
	app                 *App
	open                bool
	repoRoot            string
	relPath             string
	oldPath             string
	displayPath         string
	xy                  string
	code                string
	isDir               bool
	hasStaged           bool
	hasUnstaged         bool
	staged              bool
	pendingStatusReload bool
	keepCursorOnLoad    bool
	gen                 uint64
	loading             bool
	content             *preview.DiffContent
	wrap                bool
	wrapSet             bool
	cursor              int
	scroll              int
	selecting           bool
	selAnchor           int
	dragging            bool
	lastRect            uv.Rectangle
	lastVisible         int
	changesCollapsed    map[string]bool
	cache               *diffCache
}

func hasNonShiftMod(k uv.Key) bool {
	return k.Mod.Contains(uv.ModCtrl) || k.Mod.Contains(uv.ModAlt) ||
		k.Mod.Contains(uv.ModMeta) || k.Mod.Contains(uv.ModSuper) || k.Mod.Contains(uv.ModHyper)
}

func isShiftSKey(k uv.Key) bool {
	if hasNonShiftMod(k) {
		return false
	}
	return isKeyRune(k, 'S') || (k.Code == 's' && k.Mod.Contains(uv.ModShift))
}

func (d *diffReviewState) ensureCache() *diffCache {
	if d.cache == nil {
		d.cache = &diffCache{
			loadSem:  make(chan struct{}, 1),
			comments: newDiffCommentStore(),
		}
	}
	if d.cache.loadSem == nil {
		d.cache.loadSem = make(chan struct{}, 1)
	}
	if d.cache.comments == nil {
		d.cache.comments = newDiffCommentStore()
	}
	return d.cache
}

func (d *diffReviewState) commentStore() *diffCommentStore {
	return d.ensureCache().comments
}

func (d *diffReviewState) cancelInFlight() {
	if d.cache != nil && d.cache.loadCancel != nil {
		d.cache.loadCancel()
		d.cache.loadCancel = nil
	}
}

func (d *diffReviewState) invalidateRows() {
	if d.cache != nil {
		d.cache.rowsDirty = true
		d.cache.search.cacheQuery = ""
	}
}

func (d *diffReviewState) effectiveWrap() bool {
	if d.wrapSet {
		return d.wrap
	}
	return d.app.isMobile()
}

func (d *diffReviewState) searchState(create bool) *viewerSearchState {
	if d.cache == nil {
		if !create {
			return nil
		}
		d.ensureCache()
	}
	return &d.cache.search
}

func (d *diffReviewState) openChange(ch *drawerChangeEntry, repoRoot, gitPrefix string, focusViewer bool) {
	if ch == nil || repoRoot == "" {
		return
	}
	if d.app.panels.drawer.viewer.open {
		d.app.panels.drawer.viewer.close()
	}
	d.commentStore().setRepo(repoRoot)
	wasOpen := d.open
	d.open = true
	d.repoRoot = repoRoot
	d.relPath = ch.path
	d.oldPath = ch.oldPath
	d.displayPath = displayPathForRepo(ch.path, gitPrefix)
	d.xy = ch.xy
	d.code = ch.code
	d.isDir = false
	d.hasStaged = ch.hasStaged
	d.hasUnstaged = ch.hasUnstaged
	d.staged = !ch.hasUnstaged && ch.hasStaged
	d.keepCursorOnLoad = false
	d.hScrollState(false).reset()
	if focusViewer {
		d.app.panels.focusPanel(panelDiffViewer)
	}
	if wasOpen != d.open || focusViewer {
		d.app.syncPaneSizes()
	}
	d.loadDiff(nil)
}

func (d *diffReviewState) openFolderSummary(dirPath string, dirFiles []string, repoRoot, gitPrefix string, focusViewer bool) {
	if repoRoot == "" || dirPath == "" {
		return
	}
	if d.app.panels.drawer.viewer.open {
		d.app.panels.drawer.viewer.close()
	}
	d.commentStore().setRepo(repoRoot)
	wasOpen := d.open
	d.open = true
	d.repoRoot = repoRoot
	d.relPath = dirPath
	d.oldPath = ""
	d.displayPath = displayPathForRepo(dirPath, gitPrefix)
	d.xy = ""
	d.code = ""
	d.isDir = true
	d.hasStaged = false
	d.hasUnstaged = false
	d.staged = false
	d.keepCursorOnLoad = false
	d.hScrollState(false).reset()
	if focusViewer {
		d.app.panels.focusPanel(panelDiffViewer)
	}
	if wasOpen != d.open || focusViewer {
		d.app.syncPaneSizes()
	}
	d.loadDiff(dirFiles)
}

func (d *diffReviewState) previewIfOpen(row *changeTreeRow, repoRoot, gitPrefix string) {
	if !d.open || row == nil || repoRoot == "" {
		return
	}
	rowXY := ""
	if row.entry != nil {
		rowXY = row.entry.xy
	}
	if d.repoRoot == repoRoot && d.relPath == row.path && d.isDir == row.isDir && d.xy == rowXY {
		return
	}
	if row.isDir {
		d.openFolderSummary(row.path, collectDirFiles(&d.app.panels.drawer, row.path), repoRoot, gitPrefix, false)
		return
	}
	d.openChange(row.entry, repoRoot, gitPrefix, false)
}

func (d *diffReviewState) applyRefreshedStatus(changes []drawerChangeEntry, repoRoot, gitPrefix string) {
	d.pendingStatusReload = false
	if !d.open || d.isDir || repoRoot != d.repoRoot {
		return
	}
	var match *drawerChangeEntry
	for i := range changes {
		if changes[i].path == d.relPath {
			if changes[i].xy == d.xy || match == nil {
				match = &changes[i]
			}
		}
	}
	if match != nil {
		d.xy = match.xy
		d.code = match.code
		d.oldPath = match.oldPath
		d.displayPath = displayPathForRepo(match.path, gitPrefix)
		d.hasStaged = match.hasStaged
		d.hasUnstaged = match.hasUnstaged
		if d.staged && !match.hasStaged && match.hasUnstaged {
			d.staged = false
		} else if !d.staged && !match.hasUnstaged && match.hasStaged {
			d.staged = true
		}
	}
	d.keepCursorOnLoad = true
	d.loadDiff(nil)
}

func (d *diffReviewState) loadDiff(dirFiles []string) {
	keepCursor := d.keepCursorOnLoad
	d.cancelInFlight()
	d.loading = true
	d.content = nil
	if !keepCursor {
		d.cursor = 0
		d.scroll = 0
	}
	d.selecting = false
	d.dragging = false
	d.gen++
	gen := d.gen
	cache := d.ensureCache()
	cache.search.clear()
	cache.rowsDirty = true

	req := preview.DiffRequest{
		RepoRoot:    d.repoRoot,
		RelPath:     d.relPath,
		OldPath:     d.oldPath,
		DisplayPath: d.displayPath,
		Code:        d.code,
		Staged:      d.staged,
		IsDir:       d.isDir,
		DirFiles:    dirFiles,
	}
	ctx, cancel := context.WithCancel(context.Background())
	cache.loadCancel = cancel
	sem := cache.loadSem
	a := d.app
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
		loaded := preview.ReadGitDiff(ctx, &req)
		a.loop.post(func() {
			d.applyLoadedDiff(gen, &loaded)
		})
	})
	a.loop.markFrameDirty()
}

func (d *diffReviewState) applyLoadedDiff(gen uint64, loaded *preview.DiffContent) {
	if d.gen != gen || !d.open {
		return
	}
	keepCursor := d.keepCursorOnLoad
	d.keepCursorOnLoad = false
	d.loading = false
	d.content = loaded
	d.ensureCache().rowsDirty = true
	if !d.isDir && loaded != nil && !loaded.Binary && loaded.Err == "" {
		d.placeCursorAfterLoad(loaded, keepCursor)
	}
	d.reconcileSearchAfterLoad(loaded)
	d.app.loop.markFrameDirty()
}

func (d *diffReviewState) reconcileSearchAfterLoad(loaded *preview.DiffContent) {
	s := d.searchState(false)
	if s == nil || (!s.editing && s.query == "") {
		return
	}
	if loaded.Binary || loaded.Err != "" {
		s.clear()
		d.app.showToastNow("Search unavailable for this diff", false)
		return
	}
	if s.query == "" {
		return
	}
	if d.canHScroll() {
		rows := d.displayRows(d.contentWrapWidth())
		measureDiffMaxWidth(d.hScrollState(true), d, rows, max(1, d.lastRect.Dx()-d.gutterWidth()-2))
	}
	s.cacheQuery = ""
	d.onSearchChanged()
}

func (d *diffReviewState) placeCursorAfterLoad(loaded *preview.DiffContent, keepCursor bool) {
	rows := d.displayRows(d.contentWrapWidth())
	if len(rows) == 0 {
		d.cursor = 0
		return
	}
	if !keepCursor {
		targetSrc := firstDiffLandRow(loaded)
		d.cursor = displayRowForSrcLine(rows, targetSrc)
		d.ensureVisible(len(rows))
		return
	}
	d.cursor = max(0, min(d.cursor, len(rows)-1))
	d.ensureVisible(len(rows))
}

func displayRowForSrcLine(rows []diffDisplayRow, srcIdx int) int {
	for i := range rows {
		if !rows[i].isComment && rows[i].srcIdx == srcIdx {
			return i
		}
	}
	return 0
}

func firstDiffLandRow(c *preview.DiffContent) int {
	firstCtx := -1
	for i := range c.Lines {
		k := c.Lines[i].Kind
		if k == preview.DiffAdd || k == preview.DiffDel {
			return i
		}
		if firstCtx < 0 && k == preview.DiffContext {
			firstCtx = i
		}
	}
	if firstCtx >= 0 {
		return firstCtx
	}
	return 0
}

func (d *diffReviewState) close() {
	d.cancelInFlight()
	d.open = false
	d.loading = false
	d.selecting = false
	d.dragging = false
	d.pendingStatusReload = false
	d.keepCursorOnLoad = false
	d.gen++
	if d.cache != nil {
		d.cache.search.clear()
		d.cache.rowsDirty = true
		d.cache.comments.stopEditing()
		d.cache.hscroll.reset()
	}
	a := d.app
	if a.panels.focus == panelDiffViewer {
		if a.isMobile() || !a.currentBentoLayout().drawer.Empty() {
			a.panels.focus = panelChanges
		} else {
			a.panels.focus = panelNone
		}
	}
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func (d *diffReviewState) reload() {
	if !d.open || d.repoRoot == "" || d.relPath == "" {
		return
	}
	if d.isDir {
		d.keepCursorOnLoad = true
		d.loadDiff(collectDirFiles(&d.app.panels.drawer, d.relPath))
		return
	}
	d.pendingStatusReload = true
	d.keepCursorOnLoad = true
	d.app.panels.refreshDrawerForce()
}

func (d *diffReviewState) displayRows(wrapWidth int) []diffDisplayRow {
	if d.content == nil {
		return nil
	}
	c := d.ensureCache()
	wrapOn := d.effectiveWrap()
	if !c.rowsDirty && c.rowsGen == d.gen && c.rowsWrapW == wrapWidth && c.rowsWrapOn == wrapOn {
		return c.rows
	}
	rows := buildDiffDisplayRows(d.content, d.relPath, d.staged, c.comments, wrapOn, wrapWidth)
	c.rows, c.rowsGen, c.rowsWrapW, c.rowsWrapOn, c.rowsDirty = rows, d.gen, wrapWidth, wrapOn, false
	return rows
}

func (d *diffReviewState) handleKey(k uv.Key) {
	if d.handleActionKey(k) {
		return
	}
	rows := d.displayRows(d.contentWrapWidth())
	total := len(rows)
	page := max(1, d.lastVisible/2)
	if delta, ok := viewerScrollDelta(k, page); ok {
		d.moveCursor(d.cursor+delta, total)
		return
	}
	if isEndOrUpperG(k) {
		d.moveCursor(max(0, total-1), total)
		return
	}
	if !hasNonShiftMod(k) && (k.Code == 'g' || k.Code == uv.KeyHome) {
		d.moveCursor(0, total)
	}
}

func (d *diffReviewState) handleActionKey(k uv.Key) bool {
	if d.handleNavOrSearchKey(k) {
		return true
	}
	if isShiftSKey(k) {
		d.app.panels.drawer.sendAllReviewComments()
		return true
	}
	if hasNonShiftMod(k) {
		return false
	}
	if d.handleDiffEditOrJumpKey(k) {
		return true
	}
	if d.handleHScrollKey(k) {
		return true
	}
	switch {
	case isKeyRune(k, 'V') || k.Code == uv.KeySpace:
		d.toggleSelect()
	case isKeyRune(k, '@'):
		d.sendLineRef()
	case isKeyRune(k, 'O') || (k.Code == 'o' && k.Mod.Contains(uv.ModShift)):
		d.openExternal()
	default:
		return false
	}
	return true
}

func (d *diffReviewState) handleDiffEditOrJumpKey(k uv.Key) bool {
	switch k.Code {
	case 's':
		d.toggleStaged()
	case 'w':
		d.toggleWrap()
	case 'c':
		d.beginComment()
	case 'd':
		d.deleteCommentAtCursor()
	case 'e':
		d.openEditor()
	case 'r':
		d.reload()
	case 'z':
		d.app.panels.drawer.toggleZoom()
	case ']':
		d.jumpHunk(1)
	case '[':
		d.jumpHunk(-1)
	default:
		return false
	}
	return true
}

func (d *diffReviewState) handleNavOrSearchKey(k uv.Key) bool {
	if k.Code == uv.KeyEscape || (k.Code == uv.KeyBackspace && d.app.isMobile()) {
		if k.Code == uv.KeyEscape {
			d.app.input.suppressRepeatCode = k.Code
		}
		d.handleEscOrQuit(k.Code == uv.KeyEscape)
		return true
	}
	if hasNonShiftMod(k) {
		return false
	}
	switch {
	case isPlainQ(k):
		d.app.input.suppressRepeatCode = k.Code
		d.handleEscOrQuit(false)
	case isSlashTriggerKey(k):
		d.beginSearch()
	case isKeyRune(k, 'N') || (k.Code == 'n' && k.Mod.Contains(uv.ModShift)):
		d.jumpSearch(-1)
	case k.Code == 'n':
		d.jumpSearch(1)
	default:
		return false
	}
	return true
}

func (d *diffReviewState) handleEscOrQuit(isEsc bool) {
	if s := d.searchState(false); isEsc && (s.isActive() || s.isEditing()) {
		s.clear()
		d.app.loop.markFrameDirty()
		return
	}
	d.close()
}

func (d *diffReviewState) handleLeftKey() {
	if d.app.isMobile() {
		d.close()
		return
	}
	d.app.panels.focusPanel(panelChanges)
}

func (d *diffReviewState) moveCursor(next, total int) {
	if total <= 0 {
		d.cursor, d.scroll = 0, 0
		return
	}
	d.cursor = max(0, min(next, total-1))
	d.ensureVisible(total)
}

func (d *diffReviewState) ensureVisible(total int) {
	vis := max(1, d.lastVisible)
	if d.cursor < d.scroll {
		d.scroll = d.cursor
	} else if d.cursor >= d.scroll+vis {
		d.scroll = d.cursor - vis + 1
	}
	d.scroll = clampScroll(d.scroll, total, vis)
}

func (d *diffReviewState) toggleWrap() {
	d.wrap = !d.effectiveWrap()
	d.wrapSet = true
	d.cursor, d.scroll = 0, 0
	d.selecting = false
	d.hScrollState(false).reset()
	d.invalidateRows()
	d.app.loop.markFrameDirty()
}

func (d *diffReviewState) toggleStaged() {
	if d.isDir {
		return
	}
	if !d.hasStaged && strings.TrimSpace(d.code) == "??" {
		d.app.showToastNow("Untracked file (unstaged)", false)
		return
	}
	if d.hasStaged && !d.hasUnstaged {
		d.app.showToastNow("Only staged changes", false)
		return
	}
	if !d.hasStaged && d.hasUnstaged {
		d.app.showToastNow("Only unstaged changes", false)
		return
	}
	d.staged = !d.staged
	d.hScrollState(false).reset()
	d.loadDiff(nil)
}

func (d *diffReviewState) toggleSelect() {
	if d.selecting {
		d.selecting = false
	} else {
		d.selecting = true
		d.selAnchor = d.cursor
	}
	d.app.loop.markFrameDirty()
}

func (d *diffReviewState) selectedRowRange() (lo, hi int) {
	if d.selecting {
		return min(d.selAnchor, d.cursor), max(d.selAnchor, d.cursor)
	}
	return d.cursor, d.cursor
}

type diffLineMeta struct {
	oldStart int
	oldEnd   int
	newStart int
	newEnd   int
	kind     preview.DiffLineKind
	excerpt  string
}

func (d *diffReviewState) selectedLineMeta() diffLineMeta {
	rows := d.displayRows(d.contentWrapWidth())
	if len(rows) == 0 {
		return diffLineMeta{}
	}
	lo, hi := d.selectedRowRange()
	lo = max(0, min(lo, len(rows)-1))
	hi = max(lo, min(hi, len(rows)-1))
	m := diffLineMeta{kind: rows[lo].kind, excerpt: preview.SanitizeControlAndTabs(rows[lo].raw)}
	for i := lo; i <= hi; i++ {
		r := &rows[i]
		if r.newLine > 0 {
			if m.newStart == 0 || r.newLine < m.newStart {
				m.newStart = r.newLine
			}
			m.newEnd = max(m.newEnd, r.newLine)
		}
		if r.oldLine > 0 {
			if m.oldStart == 0 || r.oldLine < m.oldStart {
				m.oldStart = r.oldLine
			}
			m.oldEnd = max(m.oldEnd, r.oldLine)
		}
	}
	return m
}

func (d *diffReviewState) sendLineRef() {
	if d.displayPath == "" {
		return
	}
	if err := preview.ValidateRefPath(d.displayPath); err != nil {
		d.app.showToastNow("Refused ref: "+err.Error(), true)
		return
	}
	rt, ok := d.app.panels.drawer.canPasteToActivePane("Ref unavailable on remote workspace")
	if !ok {
		return
	}
	m := d.selectedLineMeta()
	ref := "@" + d.displayPath
	if m.newStart > 0 {
		if m.newEnd > m.newStart {
			ref += fmt.Sprintf(":L%d-L%d", m.newStart, m.newEnd)
		} else {
			ref += fmt.Sprintf(":L%d", m.newStart)
		}
	}
	d.selecting = false
	d.app.sync.maybeAdvanceSeen(rt.addr)
	rt.sendInput(rt.vt.EncodePaste(ref + " "))
	d.app.showToastNow("Sent "+ref, false)
}

func (d *diffReviewState) openEditor() {
	if d.isDir {
		return
	}
	if strings.TrimSpace(d.code) == "D" {
		d.app.showToastNow("Cannot open deleted file", true)
		return
	}
	m := d.selectedLineMeta()
	d.app.panels.drawer.viewer.openFileInEditor(d.repoRoot, d.relPath, m.newStart)
}

func (d *diffReviewState) openExternal() {
	if !d.isDir && strings.TrimSpace(d.code) == "D" {
		d.app.showToastNow("Cannot open deleted file", true)
		return
	}
	d.app.panels.drawer.viewer.openExternal(d.repoRoot, d.relPath, d.isDir)
}

func (d *diffReviewState) openComposerWithDraft(store *diffCommentStore, cp *diffCommentComposer) {
	if draft, ok := store.restoreDraftFor(cp); ok {
		cp.body = draft
	}
	store.composer = *cp
	d.app.loop.markFrameDirty()
}

func nextCommentableRowInHunk(rows []diffDisplayRow, from int) int {
	for i := from + 1; i < len(rows); i++ {
		if rows[i].kind == preview.DiffHunk || rows[i].kind == preview.DiffMeta {
			break
		}
		if rows[i].newLine > 0 || rows[i].oldLine > 0 {
			return i
		}
	}
	return -1
}

func (d *diffReviewState) resolveCommentTargetRow(rows []diffDisplayRow) int {
	curIdx := max(0, min(d.cursor, len(rows)-1))
	if !d.selecting && rows[curIdx].kind == preview.DiffHunk {
		if next := nextCommentableRowInHunk(rows, curIdx); next >= 0 {
			d.cursor = next
			d.ensureVisible(len(rows))
			return next
		}
	}
	return curIdx
}

func (d *diffReviewState) beginComment() {
	if d.isDir || d.content == nil || d.content.Binary || d.content.Err != "" {
		d.app.showToastNow("Comments unavailable for this entry", false)
		return
	}
	if !d.lastRect.Empty() && d.lastRect.Dy() < 4 {
		d.app.showToastNow("Diff viewer too short to add comment", false)
		return
	}
	rows := d.displayRows(d.contentWrapWidth())
	if len(rows) == 0 {
		return
	}
	cur := &rows[d.resolveCommentTargetRow(rows)]
	store := d.commentStore()
	store.setRepo(d.repoRoot)
	if cur.isComment && cur.comment != nil {
		cm := cur.comment
		cp := diffCommentComposer{
			active: true, editID: cm.ID, repoRoot: d.repoRoot, repoPath: cm.RepoPath, displayPath: cm.DisplayPath,
			staged: cm.Staged, oldStart: cm.OldStart, oldEnd: cm.OldEnd, newStart: cm.NewStart, newEnd: cm.NewEnd,
			lineKind: cm.LineKind, excerpt: cm.Excerpt, body: cm.Body, originRow: d.cursor,
		}
		d.openComposerWithDraft(store, &cp)
		return
	}
	m := d.selectedLineMeta()
	if m.newStart == 0 && m.oldStart == 0 {
		d.app.showToastNow("Move cursor to a diff line to comment", false)
		return
	}
	existing := store.commentsForAnchor(d.relPath, d.staged, cur.oldLine, cur.newLine)
	editID, body := uint64(0), ""
	if len(existing) > 0 && !d.selecting {
		editID, body = existing[0].ID, existing[0].Body
	}
	cp := diffCommentComposer{
		active: true, editID: editID, repoRoot: d.repoRoot, repoPath: d.relPath, displayPath: d.displayPath,
		staged: d.staged, oldStart: m.oldStart, oldEnd: m.oldEnd, newStart: m.newStart, newEnd: m.newEnd,
		lineKind: m.kind, excerpt: m.excerpt, body: body, originRow: d.cursor,
	}
	d.selecting = false
	d.openComposerWithDraft(store, &cp)
}

func (d *diffReviewState) deleteCommentAtCursor() {
	rows := d.displayRows(d.contentWrapWidth())
	if len(rows) == 0 {
		return
	}
	cur := &rows[max(0, min(d.cursor, len(rows)-1))]
	store := d.commentStore()
	store.setRepo(d.repoRoot)
	if cur.isComment && store.deleteByID(d.relPath, cur.commentID) {
		d.invalidateRows()
		d.app.showToastNow("Deleted comment", false)
		d.app.loop.markFrameDirty()
		return
	}
	if list := store.commentsForAnchor(d.relPath, d.staged, cur.oldLine, cur.newLine); len(list) > 0 {
		store.deleteByID(d.relPath, list[0].ID)
		d.invalidateRows()
		d.app.showToastNow("Deleted comment", false)
		d.app.loop.markFrameDirty()
	}
}
