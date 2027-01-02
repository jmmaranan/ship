package tui

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type changeTreeRow struct {
	key          string
	isDir        bool
	name         string
	path         string
	depth        int
	entry        *drawerChangeEntry
	fileCount    int
	allUntracked bool
	comments     int
	collapsed    bool
}

type changeDirNode struct {
	name     string
	dirPath  string
	subdirs  map[string]*changeDirNode
	files    []*drawerChangeEntry
	fileCnt  int
	untrCnt  int
	comments int
}

func buildChangesTree(changes []drawerChangeEntry, collapsed map[string]bool, comments *diffCommentStore) []changeTreeRow {
	if len(changes) == 0 {
		return nil
	}
	root := &changeDirNode{subdirs: make(map[string]*changeDirNode)}
	for i := range changes {
		ch := &changes[i]
		if strings.HasSuffix(ch.path, "/") {
			root.files = append(root.files, ch)
			continue
		}
		parts := strings.Split(ch.path, "/")
		if len(parts) <= 1 {
			root.files = append(root.files, ch)
			continue
		}
		cur := root
		curPath := ""
		for d := range len(parts) - 1 {
			seg := parts[d]
			if curPath == "" {
				curPath = seg
			} else {
				curPath = path.Join(curPath, seg)
			}
			next := cur.subdirs[seg]
			if next == nil {
				next = &changeDirNode{name: seg, dirPath: curPath, subdirs: make(map[string]*changeDirNode)}
				cur.subdirs[seg] = next
			}
			cur = next
		}
		cur.files = append(cur.files, ch)
	}
	computeDirCounts(root, comments)
	var out []changeTreeRow
	flattenChangeNode(root, 0, collapsed, comments, &out)
	return out
}

func computeDirCounts(node *changeDirNode, comments *diffCommentStore) {
	for _, f := range node.files {
		node.fileCnt++
		if strings.TrimSpace(f.code) == "??" {
			node.untrCnt++
		}
		node.comments += comments.countForFile(f.path)
	}
	for _, sub := range node.subdirs {
		computeDirCounts(sub, comments)
		node.fileCnt += sub.fileCnt
		node.untrCnt += sub.untrCnt
		node.comments += sub.comments
	}
}

func flattenChangeNode(node *changeDirNode, depth int, collapsed map[string]bool, comments *diffCommentStore, out *[]changeTreeRow) {
	dirNames := make([]string, 0, len(node.subdirs))
	for name := range node.subdirs {
		dirNames = append(dirNames, name)
	}
	sort.Strings(dirNames)
	for _, name := range dirNames {
		sub := node.subdirs[name]
		isCol := collapsed[sub.dirPath]
		*out = append(*out, changeTreeRow{
			key:          "d:" + sub.dirPath,
			isDir:        true,
			name:         sub.name,
			path:         sub.dirPath,
			depth:        depth,
			fileCount:    sub.fileCnt,
			allUntracked: sub.fileCnt > 0 && sub.untrCnt == sub.fileCnt,
			comments:     sub.comments,
			collapsed:    isCol,
		})
		if !isCol {
			flattenChangeNode(sub, depth+1, collapsed, comments, out)
		}
	}
	files := make([]*drawerChangeEntry, len(node.files))
	copy(files, node.files)
	sort.Slice(files, func(i, j int) bool {
		if files[i].path != files[j].path {
			return files[i].path < files[j].path
		}
		return files[i].xy < files[j].xy
	})
	for _, f := range files {
		name := path.Base(strings.TrimSuffix(f.path, "/"))
		if strings.HasSuffix(f.path, "/") {
			name += "/"
		}
		*out = append(*out, changeTreeRow{
			key:      "f:" + f.path + "\x00" + f.xy,
			name:     name,
			path:     f.path,
			depth:    depth,
			entry:    f,
			comments: comments.countForFile(f.path),
		})
	}
}

func (d *drawerState) filteredChangeRows() []changeTreeRow {
	filtered := d.filteredChanges()
	if d.filter.isActive(panelChanges) {
		out := make([]changeTreeRow, 0, len(filtered))
		comments := d.diff.commentStore()
		for i := range filtered {
			ch := &filtered[i]
			out = append(out, changeTreeRow{
				key:      "f:" + ch.path + "\x00" + ch.xy,
				name:     ch.path,
				path:     ch.path,
				entry:    ch,
				comments: comments.countForFile(ch.path),
			})
		}
		return out
	}
	return buildChangesTree(d.changes, d.diff.changesCollapsed, d.diff.commentStore())
}

func collectDirFiles(d *drawerState, dirPath string) []string {
	prefix := strings.TrimSuffix(dirPath, "/") + "/"
	var out []string
	for i := range d.changes {
		if strings.HasPrefix(d.changes[i].path, prefix) {
			out = append(out, d.changes[i].path)
		}
	}
	sort.Strings(out)
	return out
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
		borderFg, hdrFg = a.pal.Focus, focusTextFg(a.pal.Focus, a.theme.RailBg, a.pal.Text)
	}
	drawStyledBox(scr, box, a.cfg.BorderStyle, uv.Style{Fg: borderFg, Bg: a.theme.RailBg}, uv.Style{Fg: a.pal.Text, Bg: a.theme.RailBg})
	d.drawChangesHeader(scr, box, hdrFg, hits)
	if !a.isMobile() && p.changesFolded {
		d.filter.changes.editing = false
		return
	}
	if box.Dy() < 4 {
		d.filter.changes.editing = false
		return
	}
	d.drawChangesBody(scr, box, focused, hits)
}

func (d *drawerState) drawChangesHeader(scr uv.Screen, box uv.Rectangle, hdrFg uvColor, hits *HitMap) {
	a := d.app
	p := &a.panels
	innerX, innerW, hdrY := box.Min.X+1, box.Dx()-2, box.Min.Y+1
	rightEnd := innerX + innerW
	if !a.isMobile() {
		chevX := innerX + innerW - 3
		drawTextAt(scr, chevX, hdrY, 3, foldChevron(p.changesFolded), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
		hits.OnClick(uv.Rect(chevX, hdrY, 3, 1), func(_, _ int) {
			p.changesFolded = !p.changesFolded
			if !p.changesFolded {
				d.scheduleAutoRefresh()
			}
			a.loop.markFrameDirty()
		})
		rightEnd = chevX
	}
	if total := d.diff.commentStore().total(); total > 0 && rightEnd-innerX > 18 {
		clearLbl := "Clear"
		sendLbl := fmt.Sprintf(" Send %d ", total)
		cw := ansi.StringWidth(clearLbl) + 1
		sw := ansi.StringWidth(sendLbl)
		if rightEnd-cw-sw > innerX+8 {
			cx := rightEnd - cw
			sx := cx - sw - 1
			sendBg := a.pal.Focus
			drawTextAt(scr, sx, hdrY, sw, sendLbl, uv.Style{Fg: modePillFg(sendBg), Bg: sendBg, Attrs: uv.AttrBold})
			hits.OnClick(uv.Rect(sx, hdrY, sw, 1), func(_, _ int) { d.sendAllReviewComments() })
			drawTextAt(scr, cx, hdrY, cw-1, clearLbl, uv.Style{Fg: a.pal.Subtext, Bg: a.theme.RailBg})
			hits.OnClick(uv.Rect(cx, hdrY, cw-1, 1), func(_, _ int) { d.clearAllReviewComments() })
			rightEnd = sx - 1
		}
	}
	cx := innerX + 1
	maxHdr := max(1, rightEnd-cx)
	cx += drawTextAt(scr, cx, hdrY, maxHdr, "CHANGES", uv.Style{Fg: hdrFg, Bg: a.theme.RailBg, Attrs: uv.AttrBold})
	if d.branch != "" && cx+2 < rightEnd {
		rem := max(0, rightEnd-cx-1)
		drawTextAt(scr, cx+1, hdrY, rem, truncateText(d.branch, rem), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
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
	rows := d.filteredChangeRows()
	if d.showFilterBar(panelChanges) && visible > 0 {
		d.drawFilterBar(scr, uv.Rect(x, y, w, 1), panelChanges, len(rows), len(d.changes), hits)
		y++
		visible--
	}
	if visible <= 0 {
		return
	}
	if len(rows) == 0 && d.filter.isActive(panelChanges) {
		drawTextAt(scr, x+1, y, max(1, w-2), "no matches", uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
		return
	}
	cur := p.clampCursor(panelChanges)
	d.changesScroll.syncCursorOnly(cur, len(rows), visible)
	maxStart := max(0, len(rows)-visible)
	rowArea, vbar := splitSurfaceVScrollRect(uv.Rect(x, y, w, visible), maxStart > 0, 8)
	w = rowArea.Dx()
	start, itemRows, more := d.changesScroll.window(len(rows), visible)
	for i := start; i < len(rows) && i < start+itemRows; i++ {
		r := &rows[i]
		rowRect := uv.Rect(x, y, w, 1)
		d.drawChangeTreeRow(scr, rowRect, r, focused && i == cur)
		idx, rowCopy := i, *r
		hits.OnClick(rowRect, func(_, _ int) {
			p.focusPanel(panelChanges)
			p.cursor[panelChanges] = idx
			d.activateChangeRow(&rowCopy, a.isMobile())
			a.loop.markFrameDirty()
		})
		y++
	}
	if more > 0 {
		drawTextAt(scr, x+1, y, max(1, w-2), truncateText("↓ +"+strconv.Itoa(more)+" more", max(1, w-2)), uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.RailBg})
	}
	drawPanelListVScroll(scr, hits, &panelVScrollOpts{
		wheelBox: box, bar: vbar, scroll: &d.changesScroll, maxStart: maxStart, visible: visible,
		pal: &a.pal, th: &a.theme, onRedraw: a.loop.markFrameDirty,
		onWheel: func(delta int) { d.changesScroll.wheel(delta, len(rows), visible, false) },
	})
}

func (d *drawerState) drawChangeTreeRow(scr uv.Screen, row uv.Rectangle, r *changeTreeRow, isCur bool) {
	a := d.app
	rowBg := a.theme.RailBg
	textSt := uv.Style{Fg: a.pal.Subtext, Bg: rowBg}
	if isCur {
		rowBg = a.theme.CursorRowBg
		textSt = uv.Style{Fg: cursorTextFg(a.pal.Text, rowBg), Bg: rowBg, Attrs: uv.AttrBold}
		fillRect(scr, row, textSt)
	}
	rightX := row.Max.X - 1
	if r.comments > 0 {
		badge := commentBadgeText(r.comments, a.cfg.IconStyle)
		bw := ansi.StringWidth(badge)
		if rightX-bw > row.Min.X+4 {
			bfg := ensureContrast(a.pal.Focus, rowBg, a.pal.Text, contrastInk(rowBg), minPillContrast)
			drawTextAt(scr, rightX-bw, row.Min.Y, bw, badge, uv.Style{Fg: bfg, Bg: rowBg, Attrs: uv.AttrBold})
			rightX -= bw + 1
		}
	}
	x := row.Min.X + 1 + r.depth*2
	if r.isDir {
		chev := "▾ "
		if r.collapsed {
			chev = "▸ "
		}
		x += drawTextAt(scr, x, row.Min.Y, max(0, rightX-x), chev, uv.Style{Fg: a.pal.Accent, Bg: rowBg})
		if r.allUntracked && x+3 < rightX {
			x += drawTextAt(scr, x, row.Min.Y, 3, "?? ", uv.Style{Fg: a.theme.GreenOnSubtle, Bg: rowBg, Attrs: uv.AttrBold})
		}
		if x < rightX {
			lbl := fmt.Sprintf("%s (%d)", r.name, r.fileCount)
			drawTextAt(scr, x, row.Min.Y, rightX-x, truncateText(lbl, rightX-x), textSt)
		}
		return
	}
	code := r.entry.code
	codeFg := a.theme.YellowOnSubtle
	switch {
	case strings.ContainsAny(code, "A?"):
		codeFg = a.theme.GreenOnSubtle
	case strings.Contains(code, "D"):
		codeFg = a.theme.RailRedFg
	}
	codeW := ansi.StringWidth(code)
	drawTextAt(scr, x, row.Min.Y, min(3, max(0, rightX-x)), code, uv.Style{Fg: codeFg, Bg: rowBg, Attrs: uv.AttrBold})
	if pathX := x + max(1, codeW) + 1; pathX < rightX {
		drawTextAt(scr, pathX, row.Min.Y, rightX-pathX, truncateText(r.name, rightX-pathX), textSt)
	}
}

func (d *drawerState) activateChangeRow(r *changeTreeRow, focusViewer bool) {
	repoRoot := d.effectiveRepoRoot()
	if r.isDir {
		if d.diff.changesCollapsed == nil {
			d.diff.changesCollapsed = make(map[string]bool)
		}
		d.diff.changesCollapsed[r.path] = !d.diff.changesCollapsed[r.path]
		if d.diff.open {
			d.diff.openFolderSummary(r.path, collectDirFiles(d, r.path), repoRoot, d.gitPrefix, false)
		}
		return
	}
	d.diff.openChange(r.entry, repoRoot, d.gitPrefix, focusViewer)
}

func (d *drawerState) effectiveRepoRoot() string {
	if d.repoRoot != "" {
		return d.repoRoot
	}
	return d.cwd
}

func (d *drawerState) handleChangesPanelKey(k uv.Key) {
	a := d.app
	p := &a.panels
	if isSlashTriggerKey(k) {
		d.beginPanelFilter(panelChanges, d.currentChangePath())
		return
	}
	if k.Code == 'r' && !hasNonShiftMod(k) {
		d.refreshChangesAndDiff()
		return
	}
	if d.handleZoomShortcut(k) {
		return
	}
	if isKeyRune(k, 'S') || (k.Code == 's' && k.Mod.Contains(uv.ModShift) && !hasNonShiftMod(k)) {
		d.sendAllReviewComments()
		return
	}
	rows := d.filteredChangeRows()
	if len(rows) == 0 {
		if !a.isMobile() && (k.Code == 'h' || k.Code == uv.KeyLeft) {
			p.changesFolded = true
		}
		return
	}
	cur := p.clampCursor(panelChanges)
	r := &rows[cur]
	if r.isDir {
		d.handleChangeDirKey(k, r)
		return
	}
	d.handleChangeFileKey(k, r)
}

func (d *drawerState) refreshChangesAndDiff() {
	if d.diff.open && !d.diff.isDir {
		d.diff.pendingStatusReload = true
	}
	d.app.panels.refreshDrawerForce()
	if d.diff.open && d.diff.isDir {
		d.diff.reload()
	}
}

func (d *drawerState) handleChangeDirKey(k uv.Key, r *changeTreeRow) {
	p := &d.app.panels
	if hasNonShiftMod(k) {
		return
	}
	switch {
	case k.Code == uv.KeyEnter:
		d.activateChangeRow(r, false)
	case k.Code == 'l' || k.Code == uv.KeyRight:
		if d.diff.changesCollapsed[r.path] {
			d.diff.changesCollapsed[r.path] = false
			return
		}
		rows := d.filteredChangeRows()
		if cur := p.clampCursor(panelChanges); cur+1 < len(rows) && rows[cur+1].depth > r.depth {
			p.setCursor(panelChanges, cur+1)
		}
	case k.Code == 'h' || k.Code == uv.KeyLeft:
		if !d.diff.changesCollapsed[r.path] {
			d.diff.changesCollapsed[r.path] = true
			return
		}
		d.stepToParentOrFold(r.depth)
	case isKeyRune(k, 'O') || (k.Code == 'o' && k.Mod.Contains(uv.ModShift)):
		if err := openFolderExternalDefault(d.effectiveRepoRoot(), r.path); err != nil {
			d.app.activity.recordErrorAndToast("git.diff", "Open failed: "+err.Error(), err, "", d.app.showToastNow)
		}
	}
}

func (d *drawerState) handleChangeFileKey(k uv.Key, r *changeTreeRow) {
	if hasNonShiftMod(k) {
		return
	}
	repoRoot := d.effectiveRepoRoot()
	switch {
	case k.Code == uv.KeyEnter || k.Code == 'l' || k.Code == uv.KeyRight:
		d.diff.openChange(r.entry, repoRoot, d.gitPrefix, true)
	case k.Code == 'h' || k.Code == uv.KeyLeft:
		d.stepToParentOrFold(r.depth)
	case k.Code == 'f':
		d.revealChangeInFiles(r.entry)
	case isKeyRune(k, '@'):
		disp := displayPathForRepo(r.path, d.gitPrefix)
		d.viewer.sendFileRefFromList(disp)
	case k.Code == 'e':
		if strings.TrimSpace(r.entry.code) == "D" {
			d.app.showToastNow("Cannot open deleted file", true)
			return
		}
		d.viewer.openFileInEditor(repoRoot, r.path, 0)
	case isKeyRune(k, 'O') || (k.Code == 'o' && k.Mod.Contains(uv.ModShift)):
		if strings.TrimSpace(r.entry.code) == "D" {
			d.app.showToastNow("Cannot open deleted file", true)
			return
		}
		d.viewer.openExternal(repoRoot, r.path, false)
	}
}

func (d *drawerState) stepToParentOrFold(depth int) {
	p := &d.app.panels
	if depth > 0 {
		rows := d.filteredChangeRows()
		cur := p.clampCursor(panelChanges)
		for i := cur - 1; i >= 0; i-- {
			if rows[i].isDir && rows[i].depth == depth-1 {
				p.setCursor(panelChanges, i)
				return
			}
		}
	}
	if !d.app.isMobile() {
		p.changesFolded = true
	}
}

func (d *drawerState) revealChangeInFiles(ch *drawerChangeEntry) {
	if ch == nil {
		return
	}
	repoPath := path.Clean(strings.TrimPrefix(ch.path, "./"))
	if repoPath == "." || repoPath == "" {
		return
	}
	rel := repoPath
	if d.gitPrefix != "" {
		if !strings.HasPrefix(repoPath, d.gitPrefix) {
			d.app.showToastNow(repoPath+" (outside current folder)", false)
			return
		}
		rel = path.Clean(strings.TrimPrefix(repoPath, d.gitPrefix))
		if rel == "." || rel == "" {
			return
		}
	}
	if d.expanded == nil {
		d.expanded = make(map[string]bool)
	}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		d.expanded[strings.Join(parts[:i], "/")] = true
	}
	missMsg := ch.path + " (not in list)"
	if strings.Contains(ch.code, "D") {
		missMsg = ch.path + " (deleted)"
	}
	d.refreshFilesReveal(rel, missMsg)
}
