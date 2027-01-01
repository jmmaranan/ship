package tui

import (
	"strconv"
	"strings"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const maxInlineQueryRunes = 128

type panelFilter struct {
	query      string
	editing    bool
	originPath string
}

// listFilterState holds independent inline '/' filter buffers for FILES and CHANGES.
type listFilterState struct {
	files   panelFilter
	changes panelFilter
}

func (f *listFilterState) forPanel(id panelID) *panelFilter {
	switch id {
	case panelFiles:
		return &f.files
	case panelChanges:
		return &f.changes
	default:
		return nil
	}
}

func (f *listFilterState) isEditing(id panelID) bool {
	pf := f.forPanel(id)
	return pf != nil && pf.editing
}

func (f *listFilterState) isActive(id panelID) bool {
	pf := f.forPanel(id)
	return pf != nil && pf.query != ""
}

func (f *listFilterState) clear(id panelID) {
	if pf := f.forPanel(id); pf != nil {
		*pf = panelFilter{}
	}
}

func (f *listFilterState) clearAll() {
	f.files = panelFilter{}
	f.changes = panelFilter{}
}

func (f *listFilterState) stopEditing() {
	f.files.editing = false
	f.changes.editing = false
}

func (f *listFilterState) begin(id panelID, origin string) {
	if pf := f.forPanel(id); pf != nil {
		pf.editing = true
		pf.originPath = origin
	}
}

func (f *listFilterState) handleEditKey(id panelID, k uv.Key, onChange func()) {
	pf := f.forPanel(id)
	if pf == nil {
		return
	}
	next, changed, done := applyInlineEditKey(pf.query, k)
	pf.query = next
	if done {
		pf.editing = false
	}
	if changed && onChange != nil {
		onChange()
	}
}

func (f *listFilterState) handlePaste(id panelID, raw string, onChange func()) {
	pf := f.forPanel(id)
	if pf == nil {
		return
	}
	next := appendInlineQuery(pf.query, raw)
	if next == pf.query {
		return
	}
	pf.query = next
	if onChange != nil {
		onChange()
	}
}

func applyInlineEditKey(query string, k uv.Key) (next string, changed, done bool) {
	switch {
	case k.Code == uv.KeyEscape:
		return "", query != "", true
	case k.Code == uv.KeyEnter:
		return query, false, true
	case k.Code == uv.KeyBackspace:
		if query == "" {
			return "", false, false
		}
		_, size := utf8.DecodeLastRuneInString(query)
		return query[:len(query)-size], true, false
	case k.Code == 'u' && k.Mod.Contains(uv.ModCtrl):
		return "", query != "", false
	case k.Mod.Contains(uv.ModCtrl) || k.Mod.Contains(uv.ModAlt) || k.Mod.Contains(uv.ModMeta) || k.Mod.Contains(uv.ModSuper):
		return query, false, false
	}
	txt := printableKeyText(k)
	if txt == "" {
		return query, false, false
	}
	next = appendInlineQuery(query, txt)
	return next, next != query, false
}

func printableKeyText(k uv.Key) string {
	if k.Text != "" {
		return k.Text
	}
	if k.Code >= ' ' && k.Code < 0x7f {
		return string(k.Code)
	}
	return ""
}

func appendInlineQuery(base, raw string) string {
	cur := utf8.RuneCountInString(base)
	if cur >= maxInlineQueryRunes {
		return base
	}
	var b strings.Builder
	b.WriteString(base)
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		b.WriteRune(r)
		cur++
		if cur >= maxInlineQueryRunes {
			break
		}
	}
	return b.String()
}

func (p *panelState) isInlineFilterEditing() bool {
	p.reconcileInlineEditing()
	switch p.focus {
	case panelFiles:
		return p.drawer.filter.isEditing(panelFiles)
	case panelChanges:
		return p.drawer.filter.isEditing(panelChanges)
	case panelFileViewer:
		return viewerSearchOf(&p.drawer.viewer, false).isEditing()
	case panelDiffViewer:
		return p.drawer.diff.commentStore().isEditing() || p.drawer.diff.searchState(false).isEditing()
	default:
		return false
	}
}

func (p *panelState) reconcileInlineEditing() {
	if p.focus != panelFiles {
		p.drawer.filter.files.editing = false
	}
	if p.focus != panelChanges {
		p.drawer.filter.changes.editing = false
	}
	if p.focus != panelFileViewer {
		if s := viewerSearchOf(&p.drawer.viewer, false); s != nil {
			s.editing = false
		}
	}
	if p.focus != panelDiffViewer {
		p.drawer.diff.commentStore().stopEditing()
		if s := p.drawer.diff.searchState(false); s != nil {
			s.editing = false
		}
	}
}

func (d *drawerState) canEditFilter(id panelID) (ok bool, reason string) {
	if d.remote {
		return false, "Filter unavailable on remote workspace"
	}
	a := d.app
	if !a.isMobile() {
		if folded := a.panels.foldedPtr(id); folded != nil && *folded {
			return false, "Panel folded — unfold to filter"
		}
	}
	box := d.filterBoxRect(id)
	if box.Dy() < 4 || box.Dx() < 8 {
		return false, "Panel too short to filter"
	}
	if _, _, _, visible := panelContentRect(box, a.comp.height < 20); visible <= 0 {
		return false, "Panel too short to filter"
	}
	return d.filterTargetReady(id)
}

func (d *drawerState) filterBoxRect(id panelID) uv.Rectangle {
	a := d.app
	layout := a.currentBentoLayout()
	if layout.mobile {
		return layout.mobilePanel
	}
	filesBox, changesBox := allocateDrawerBoxes(layout.drawer, a.panels.filesFolded, a.panels.changesFolded)
	if id == panelFiles {
		return filesBox
	}
	return changesBox
}

func (d *drawerState) filterTargetReady(id panelID) (ok bool, reason string) {
	switch id {
	case panelFiles:
		if d.fileErr != "" {
			return false, "Filter unavailable (read error)"
		}
		if len(d.files) == 0 {
			return false, "No files to filter"
		}
		return true, ""
	case panelChanges:
		if d.gitErr != "" {
			return false, "Filter unavailable (git error)"
		}
		if len(d.changes) == 0 {
			return false, "No changes to filter"
		}
		return true, ""
	default:
		return false, ""
	}
}

func (d *drawerState) clearFilterPreservingSelection(id panelID) {
	a := d.app
	var target string
	switch id {
	case panelFiles:
		target = d.currentFileRelPath()
	case panelChanges:
		target = d.currentChangePath()
	}
	d.filter.clear(id)
	switch id {
	case panelFiles:
		if idx := findRelPathOrAncestor(d.files, target); idx >= 0 {
			a.panels.cursor[panelFiles] = idx
		} else {
			a.panels.clampCursor(panelFiles)
		}
		d.filesScroll.syncNext = true
	case panelChanges:
		rows := d.filteredChangeRows()
		for i := range rows {
			if rows[i].path == target {
				a.panels.cursor[panelChanges] = i
				d.changesScroll.syncNext = true
				a.loop.markFrameDirty()
				return
			}
		}
		a.panels.clampCursor(panelChanges)
		d.changesScroll.syncNext = true
	}
	a.loop.markFrameDirty()
}

func (p *panelState) stopInlineEditing() {
	p.drawer.filter.stopEditing()
	if s := viewerSearchOf(&p.drawer.viewer, false); s != nil {
		s.editing = false
	}
	p.drawer.diff.commentStore().stopEditing()
	if s := p.drawer.diff.searchState(false); s != nil {
		s.editing = false
	}
}

func (p *panelState) handleInlineEditKey(ev uv.KeyPressEvent) {
	k := ev.Key()
	switch p.focus {
	case panelFiles, panelChanges:
		id := p.focus
		if k.Code == uv.KeyEscape {
			p.drawer.cancelFilterEditRestoreOrigin(id)
			return
		}
		p.drawer.filter.handleEditKey(id, k, func() {
			p.onListFilterChanged(id)
		})
	case panelFileViewer:
		viewerSearchOf(&p.drawer.viewer, true).handleEditKey(&p.drawer.viewer, k)
	case panelDiffViewer:
		if p.drawer.diff.commentStore().isEditing() {
			saved, _ := p.drawer.diff.commentStore().handleEditKey(k)
			if saved {
				p.drawer.diff.invalidateRows()
				p.app.showToastNow("Saved review comment", false)
			}
			p.app.loop.markFrameDirty()
			return
		}
		p.drawer.diff.handleSearchEditKey(k)
	}
}

func (d *drawerState) cancelFilterEditRestoreOrigin(id panelID) {
	pf := d.filter.forPanel(id)
	if pf == nil {
		return
	}
	origin := pf.originPath
	d.filter.clear(id)
	a := d.app
	switch id {
	case panelFiles:
		if idx := findRelPathOrAncestor(d.files, origin); idx >= 0 {
			a.panels.cursor[panelFiles] = idx
		} else {
			a.panels.clampCursor(panelFiles)
		}
		d.filesScroll.syncNext = true
		if d.viewer.open && origin != "" {
			d.viewer.previewIfOpen(d.cwd, origin)
		}
	case panelChanges:
		rows := d.filteredChangeRows()
		for i := range rows {
			if rows[i].path == origin {
				a.panels.cursor[panelChanges] = i
				d.changesScroll.syncNext = true
				a.loop.markFrameDirty()
				return
			}
		}
		a.panels.clampCursor(panelChanges)
		d.changesScroll.syncNext = true
	}
	a.loop.markFrameDirty()
}

func (p *panelState) handleInlineEditPaste(ev uv.PasteEvent) {
	switch p.focus {
	case panelFiles, panelChanges:
		id := p.focus
		p.drawer.filter.handlePaste(id, ev.Content, func() {
			p.onListFilterChanged(id)
		})
	case panelFileViewer:
		viewerSearchOf(&p.drawer.viewer, true).handlePaste(&p.drawer.viewer, ev.Content)
	case panelDiffViewer:
		if p.drawer.diff.commentStore().isEditing() {
			p.drawer.diff.commentStore().handlePaste(ev.Content)
			p.app.loop.markFrameDirty()
			return
		}
		p.drawer.diff.handleSearchPaste(ev.Content)
	}
}

func isPlainQ(k uv.Key) bool {
	return k.Code == 'q' && k.Mod&^(uv.ModCapsLock|uv.ModNumLock|uv.ModScrollLock) == 0
}

func (p *panelState) handleEscapeOrQuitKey(k uv.Key) {
	if k.Code == uv.KeyEscape && (p.focus == panelFiles || p.focus == panelChanges) {
		if p.drawer.filter.isActive(p.focus) {
			p.drawer.clearFilterPreservingSelection(p.focus)
			return
		}
		if !p.app.isMobile() && p.closeOpenDrawerViewer() {
			return
		}
	}
	if k.Code == uv.KeyEscape || isPlainQ(k) {
		p.app.input.suppressRepeatCode = k.Code
	}
	p.dismissFocusedPanel()
}

func (p *panelState) closeOpenDrawerViewer() bool {
	if p.drawer.viewer.open {
		p.drawer.viewer.close()
		return true
	}
	if p.drawer.diff.open {
		p.drawer.diff.close()
		return true
	}
	return false
}

func (p *panelState) dismissFocusedPanel() {
	a := p.app
	p.stopInlineEditing()
	prev := p.focus
	if !a.isMobile() {
		switch prev {
		case panelSpaces, panelHerd:
			a.cfg.SidebarVisible = false
		case panelFiles, panelChanges:
			p.drawerOpen = false
		}
	}
	p.focus = panelNone
	p.drawer.clearZoom()
	closed := false
	if a.isMobile() || prev == panelFiles || prev == panelChanges {
		if p.drawer.viewer.open {
			p.drawer.viewer.close()
			closed = true
		}
		if p.drawer.diff.open {
			p.drawer.diff.close()
			closed = true
		}
	}
	if !closed {
		a.syncPaneSizes()
		a.loop.markFrameDirty()
	}
}

func (p *panelState) onListFilterChanged(id panelID) {
	p.cursor[id] = 0
	p.clampCursor(id)
	switch id {
	case panelFiles:
		p.drawer.filesScroll.offset = 0
		p.drawer.filesScroll.syncNext = true
		if files := p.drawer.filteredFiles(); p.drawer.viewer.open && len(files) > 0 {
			p.drawer.viewer.previewIfOpen(p.drawer.cwd, files[0].relPath)
		}
	case panelChanges:
		p.drawer.changesScroll.offset = 0
		p.drawer.changesScroll.syncNext = true
	}
	p.app.loop.markFrameDirty()
}

func (d *drawerState) filteredFiles() []drawerFileEntry {
	q := strings.ToLower(d.filter.files.query)
	if q == "" {
		return d.files
	}
	out := make([]drawerFileEntry, 0, len(d.files))
	for i := range d.files {
		ent := d.files[i]
		if strings.Contains(strings.ToLower(ent.relPath), q) || strings.Contains(strings.ToLower(ent.name), q) {
			out = append(out, ent)
		}
	}
	return out
}

func (d *drawerState) filteredChanges() []drawerChangeEntry {
	q := strings.ToLower(d.filter.changes.query)
	if q == "" {
		return d.changes
	}
	out := make([]drawerChangeEntry, 0, len(d.changes))
	for i := range d.changes {
		ch := d.changes[i]
		if strings.Contains(strings.ToLower(ch.path), q) || strings.Contains(strings.ToLower(ch.code), q) {
			out = append(out, ch)
		}
	}
	return out
}

func (d *drawerState) showFilterBar(id panelID) bool {
	pf := d.filter.forPanel(id)
	return pf != nil && (pf.editing || pf.query != "")
}

func (d *drawerState) drawFilterBar(scr uv.Screen, row uv.Rectangle, id panelID, matched, total int, hits *HitMap) {
	pf := d.filter.forPanel(id)
	if pf == nil || row.Empty() || row.Dx() < 4 {
		return
	}
	a := d.app
	bg := a.theme.ChipBg
	if pf.editing {
		bg = a.theme.CursorRowBg
	}
	fg := ensureContrast(a.pal.Text, bg, contrastInk(bg), contrastInk(bg), minMutedContrast)
	mutedFg := ensureContrast(a.pal.Subtext, bg, a.pal.Text, contrastInk(bg), minMutedContrast)
	fillRect(scr, row, uv.Style{Fg: fg, Bg: bg})

	countTxt := strconv.Itoa(matched) + "/" + strconv.Itoa(total)
	clearLbl := " ×"
	clearW := ansi.StringWidth(clearLbl)
	if pf.editing {
		clearLbl = ""
		clearW = 0
	}
	rightW := ansi.StringWidth(countTxt) + clearW + 1
	leftMax := max(1, row.Dx()-rightW-1)
	left := "/" + pf.query
	if pf.editing {
		left = "/ " + pf.query + "▏"
	}
	drawTextAt(scr, row.Min.X+1, row.Min.Y, leftMax, truncateText(left, leftMax), uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
	if row.Dx() > rightW {
		rx := row.Max.X - rightW
		drawTextAt(scr, rx, row.Min.Y, ansi.StringWidth(countTxt), countTxt, uv.Style{Fg: mutedFg, Bg: bg})
		if clearW > 0 {
			cx := rx + ansi.StringWidth(countTxt)
			drawTextAt(scr, cx, row.Min.Y, clearW, clearLbl, uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
			hits.OnClick(uv.Rect(cx, row.Min.Y, clearW, 1), func(_, _ int) {
				d.clearFilterPreservingSelection(id)
			})
		}
	}
}
