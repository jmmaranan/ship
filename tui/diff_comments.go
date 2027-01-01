package tui

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship/preview"
)

const maxCommentRunes = 500

type diffReviewComment struct {
	ID          uint64
	RepoPath    string
	DisplayPath string
	Staged      bool
	OldStart    int
	OldEnd      int
	NewStart    int
	NewEnd      int
	LineKind    preview.DiffLineKind
	Excerpt     string
	Body        string
}

type diffCommentComposer struct {
	active      bool
	editID      uint64
	repoRoot    string
	repoPath    string
	displayPath string
	staged      bool
	oldStart    int
	oldEnd      int
	newStart    int
	newEnd      int
	lineKind    preview.DiffLineKind
	excerpt     string
	body        string
	originRow   int
}

type diffCommentStore struct {
	byRepo     map[string]map[string][]diffReviewComment
	activeRepo string
	nextID     uint64
	version    uint64
	composer   diffCommentComposer
	drafts     map[string]diffCommentComposer
}

func newDiffCommentStore() *diffCommentStore {
	return &diffCommentStore{byRepo: make(map[string]map[string][]diffReviewComment)}
}

func (s *diffCommentStore) ensureRepo(repoRoot string) map[string][]diffReviewComment {
	if s.byRepo == nil {
		s.byRepo = make(map[string]map[string][]diffReviewComment)
	}
	m := s.byRepo[repoRoot]
	if m == nil {
		m = make(map[string][]diffReviewComment)
		s.byRepo[repoRoot] = m
	}
	return m
}

func (s *diffCommentStore) activeFiles() map[string][]diffReviewComment {
	if s == nil || s.byRepo == nil {
		return nil
	}
	return s.byRepo[s.activeRepo]
}

func (s *diffCommentStore) setRepo(repoRoot string) {
	if s == nil {
		return
	}
	s.activeRepo = repoRoot
}

func (s *diffCommentStore) total() int {
	files := s.activeFiles()
	if files == nil {
		return 0
	}
	n := 0
	for _, list := range files {
		n += len(list)
	}
	return n
}

func (s *diffCommentStore) countForFile(repoPath string) int {
	files := s.activeFiles()
	if files == nil {
		return 0
	}
	return len(files[repoPath])
}

func (s *diffCommentStore) countForDir(dirPath string) int {
	files := s.activeFiles()
	if files == nil {
		return 0
	}
	prefix := strings.TrimSuffix(dirPath, "/") + "/"
	n := 0
	for p, list := range files {
		if strings.HasPrefix(p, prefix) {
			n += len(list)
		}
	}
	return n
}

func (s *diffCommentStore) clear() {
	if s == nil {
		return
	}
	delete(s.byRepo, s.activeRepo)
	s.version++
}

func (s *diffCommentStore) isEditing() bool {
	return s != nil && s.composer.active
}

// stopEditing closes the active composer while preserving any unfinished draft
// per anchor so accidental click-away or saving another line never loses it.
func (s *diffCommentStore) stopEditing() {
	if s == nil || !s.composer.active {
		return
	}
	if strings.TrimSpace(s.composer.body) != "" {
		if s.drafts == nil {
			s.drafts = make(map[string]diffCommentComposer)
		}
		d := s.composer
		d.active = false
		s.drafts[draftKey(&d)] = d
	}
	s.composer = diffCommentComposer{}
}

func draftKey(c *diffCommentComposer) string {
	return fmt.Sprintf("%s\x00%s\x00%t\x00%d:%d\x00%d:%d",
		c.repoRoot, c.repoPath, c.staged, c.oldStart, c.oldEnd, c.newStart, c.newEnd)
}

func (s *diffCommentStore) restoreDraftFor(want *diffCommentComposer) (string, bool) {
	if s == nil || len(s.drafts) == 0 {
		return "", false
	}
	if d, ok := s.drafts[draftKey(want)]; ok && strings.TrimSpace(d.body) != "" {
		return d.body, true
	}
	return "", false
}

func (s *diffCommentStore) commentsForAnchor(repoPath string, staged bool, oldLn, newLn int) []diffReviewComment {
	files := s.activeFiles()
	if files == nil {
		return nil
	}
	var out []diffReviewComment
	for _, c := range files[repoPath] {
		if c.Staged != staged {
			continue
		}
		if newLn > 0 && c.NewEnd > 0 && c.NewEnd == newLn {
			out = append(out, c)
			continue
		}
		if newLn == 0 && oldLn > 0 && c.NewEnd == 0 && c.OldEnd == oldLn {
			out = append(out, c)
		}
	}
	return out
}

func (s *diffCommentStore) saveFromComposer() bool {
	body := strings.TrimSpace(preview.SanitizeControlAndTabs(s.composer.body))
	cp := s.composer
	if body == "" {
		delete(s.drafts, draftKey(&cp))
		s.composer = diffCommentComposer{}
		return false
	}
	repo := cp.repoRoot
	if repo == "" {
		repo = s.activeRepo
	}
	files := s.ensureRepo(repo)
	if cp.editID != 0 {
		list := files[cp.repoPath]
		for i := range list {
			if list[i].ID != cp.editID {
				continue
			}
			list[i].Body = body
			delete(s.drafts, draftKey(&cp))
			s.composer = diffCommentComposer{}
			s.version++
			return true
		}
	}
	s.nextID++
	c := diffReviewComment{
		ID:          s.nextID,
		RepoPath:    cp.repoPath,
		DisplayPath: cp.displayPath,
		Staged:      cp.staged,
		OldStart:    cp.oldStart,
		OldEnd:      cp.oldEnd,
		NewStart:    cp.newStart,
		NewEnd:      cp.newEnd,
		LineKind:    cp.lineKind,
		Excerpt:     preview.SanitizeControlAndTabs(cp.excerpt),
		Body:        body,
	}
	files[cp.repoPath] = append(files[cp.repoPath], c)
	delete(s.drafts, draftKey(&cp))
	s.composer = diffCommentComposer{}
	s.version++
	return true
}

func (s *diffCommentStore) deleteByID(repoPath string, id uint64) bool {
	files := s.activeFiles()
	if files == nil || id == 0 {
		return false
	}
	list := files[repoPath]
	for i := range list {
		if list[i].ID == id {
			list = append(list[:i], list[i+1:]...)
			if len(list) == 0 {
				delete(files, repoPath)
			} else {
				files[repoPath] = list
			}
			s.version++
			return true
		}
	}
	return false
}

func (s *diffCommentStore) handleEditKey(k uv.Key) (saved, canceled bool) {
	switch {
	case k.Code == uv.KeyEscape:
		delete(s.drafts, draftKey(&s.composer))
		s.composer = diffCommentComposer{}
		return false, true
	case k.Code == uv.KeyEnter:
		return s.saveFromComposer(), false
	case k.Code == uv.KeyBackspace:
		if s.composer.body != "" {
			_, sz := utf8.DecodeLastRuneInString(s.composer.body)
			s.composer.body = s.composer.body[:len(s.composer.body)-sz]
		}
		return false, false
	case k.Code == 'u' && k.Mod.Contains(uv.ModCtrl):
		s.composer.body = ""
		return false, false
	case k.Mod.Contains(uv.ModCtrl) || k.Mod.Contains(uv.ModAlt) || k.Mod.Contains(uv.ModMeta) || k.Mod.Contains(uv.ModSuper):
		return false, false
	}
	if txt := printableKeyText(k); txt != "" {
		s.composer.body = appendBoundedComment(s.composer.body, txt)
	}
	return false, false
}

func (s *diffCommentStore) handlePaste(raw string) {
	if s == nil || !s.composer.active {
		return
	}
	s.composer.body = appendBoundedComment(s.composer.body, raw)
}

func appendBoundedComment(base, raw string) string {
	cur := utf8.RuneCountInString(base)
	if cur >= maxCommentRunes {
		return base
	}
	valid := strings.ToValidUTF8(raw, "\ufffd")
	var b strings.Builder
	b.WriteString(base)
	for _, r := range valid {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			r = ' '
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			continue
		}
		b.WriteRune(r)
		cur++
		if cur >= maxCommentRunes {
			break
		}
	}
	return b.String()
}

func commentLineLabel(c *diffReviewComment) string {
	if c.NewStart > 0 {
		if c.NewEnd > c.NewStart {
			return fmt.Sprintf("L%d-L%d", c.NewStart, c.NewEnd)
		}
		return fmt.Sprintf("L%d", c.NewStart)
	}
	if c.OldStart > 0 {
		if c.OldEnd > c.OldStart {
			return fmt.Sprintf("deleted L%d-L%d", c.OldStart, c.OldEnd)
		}
		return fmt.Sprintf("deleted L%d", c.OldStart)
	}
	return ""
}

func commentRefHeader(c *diffReviewComment, disp string) string {
	if disp == "" {
		disp = path.Clean(c.RepoPath)
	}
	lbl := ""
	switch {
	case c.NewStart > 0:
		if c.NewEnd > c.NewStart {
			lbl = fmt.Sprintf(":L%d-L%d", c.NewStart, c.NewEnd)
		} else {
			lbl = fmt.Sprintf(":L%d", c.NewStart)
		}
	case c.OldStart > 0:
		if c.OldEnd > c.OldStart {
			lbl = fmt.Sprintf(" (deleted L%d-L%d)", c.OldStart, c.OldEnd)
		} else {
			lbl = fmt.Sprintf(" (deleted L%d)", c.OldStart)
		}
	}
	if c.Staged {
		lbl += " (staged)"
	}
	return "@" + disp + lbl
}

func commentSortKey(c *diffReviewComment) int {
	if c.NewStart > 0 {
		return c.NewStart
	}
	return c.OldStart
}

func (s *diffCommentStore) formatPrompt(gitPrefix string) (prompt string, count int, err error) {
	files := s.activeFiles()
	if files == nil || s.total() == 0 {
		return "", 0, nil
	}
	type formattedEntry struct {
		c    *diffReviewComment
		disp string
	}
	all := make([]formattedEntry, 0, s.total())
	for _, list := range files {
		for i := range list {
			c := &list[i]
			all = append(all, formattedEntry{c: c, disp: displayPathForRepo(c.RepoPath, gitPrefix)})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].disp != all[j].disp {
			return all[i].disp < all[j].disp
		}
		ki, kj := commentSortKey(all[i].c), commentSortKey(all[j].c)
		if ki != kj {
			return ki < kj
		}
		return all[i].c.ID < all[j].c.ID
	})
	var b strings.Builder
	fmt.Fprintf(&b, "Review comments (%d):\n", len(all))
	for i := range all {
		e := &all[i]
		if err := preview.ValidateRefPath(e.disp); err != nil {
			return "", 0, err
		}
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, commentRefHeader(e.c, e.disp))
		if ex := strings.TrimSpace(preview.SanitizeControlAndTabs(e.c.Excerpt)); ex != "" {
			fmt.Fprintf(&b, "   > %s\n", ex)
		}
		fmt.Fprintf(&b, "   %s\n", preview.SanitizeControlAndTabs(e.c.Body))
	}
	return b.String(), len(all), nil
}

func (d *drawerState) canSendReviewComments() (rt *paneRuntime, ok bool) {
	if d.diff.commentStore().total() == 0 {
		d.app.showToastNow("No review comments to send", false)
		return nil, false
	}
	return d.canPasteToActivePane("Comments unavailable on remote workspace")
}

func (d *drawerState) activeLiveRuntime() (*paneRuntime, bool) {
	a := d.app
	rt := a.activeRuntime()
	if rt == nil {
		a.showToastNow("No active terminal pane", true)
		return nil, false
	}
	if term, live := a.session.Terminal(rt.addr); !live || !term.IsLive() {
		a.showToastNow("Active terminal pane is not live", true)
		return nil, false
	}
	if rt.getStream() == nil {
		a.showToastNow("Active terminal stream unavailable", true)
		return nil, false
	}
	return rt, true
}

func (d *drawerState) canPasteToActivePane(remoteMsg string) (rt *paneRuntime, ok bool) {
	a := d.app
	machine, cwd := d.activeContext()
	if machine != "" || d.remote {
		a.showToastNow(remoteMsg, true)
		return nil, false
	}
	if cwd == "" {
		cwd = defaultWorkingDir()
	}
	if !d.loaded || d.loading || (d.inFlight && !d.autoInFlight) || cwd != d.cwd {
		if cwd != d.cwd {
			d.maybeRefresh()
		}
		a.showToastNow("Refreshing workspace status — try again", false)
		return nil, false
	}
	rt, ok = d.activeLiveRuntime()
	if !ok {
		return nil, false
	}
	if !rt.vt.BracketedPasteEnabled() {
		a.showToastNow("Active pane does not support bracketed paste — focus an agent/editor pane", true)
		return nil, false
	}
	return rt, true
}

func (d *drawerState) sendAllReviewComments() {
	rt, ok := d.canSendReviewComments()
	if !ok {
		return
	}
	a := d.app
	store := d.diff.commentStore()
	prompt, n, err := store.formatPrompt(d.gitPrefix)
	if err != nil {
		a.showToastNow("Refused comment send: "+err.Error(), true)
		return
	}
	a.sync.maybeAdvanceSeen(rt.addr)
	rt.sendInput(rt.vt.EncodePaste(prompt))
	store.clear()
	d.diff.invalidateRows()
	if a.isMobile() || a.comp.width < desktopViewerMinCols {
		d.diff.close()
	}
	a.panels.focus = panelNone
	a.showToastNow(fmt.Sprintf("Sent %d review comment(s) to %s", n, rt.addr), false)
	a.loop.markFrameDirty()
}

func (d *drawerState) clearAllReviewComments() {
	store := d.diff.commentStore()
	if store.total() == 0 {
		return
	}
	store.clear()
	d.diff.invalidateRows()
	d.app.showToastNow("Cleared review comments", false)
	d.app.loop.markFrameDirty()
}

func commentBadgeText(count int, iconStyle string) string {
	switch iconStyle {
	case "nerd":
		return fmt.Sprintf("\uf075 %d", count)
	case iconStyleOff:
		return fmt.Sprintf("c:%d", count)
	default:
		return fmt.Sprintf("◈ %d", count)
	}
}

func composerRangeLabel(cp *diffCommentComposer) string {
	if cp.newStart > 0 {
		if cp.newEnd > cp.newStart {
			return fmt.Sprintf("L%d-L%d", cp.newStart, cp.newEnd)
		}
		return fmt.Sprintf("L%d", cp.newStart)
	}
	if cp.oldStart > 0 {
		if cp.oldEnd > cp.oldStart {
			return fmt.Sprintf("del L%d-L%d", cp.oldStart, cp.oldEnd)
		}
		return fmt.Sprintf("del L%d", cp.oldStart)
	}
	return "line"
}

// tailSliceFitting returns the trailing substring of s fitting within maxW
// terminal cells, prefixed with "…" when clipped.
func tailSliceFitting(s string, maxW int) string {
	if maxW <= 0 || s == "" {
		return ""
	}
	if ansi.StringWidth(s) <= maxW {
		return s
	}
	if maxW == 1 {
		return "…"
	}
	budget := maxW - 1
	runes := []rune(s)
	w := 0
	start := len(runes)
	for i := len(runes) - 1; i >= 0; i-- {
		rw := ansi.StringWidth(string(runes[i]))
		if w+rw > budget {
			break
		}
		w += rw
		start = i
	}
	return "…" + string(runes[start:])
}

func drawDiffComposerBar(d *diffReviewState, scr uv.Screen, row uv.Rectangle) {
	a := d.app
	cp := &d.commentStore().composer
	bg := a.theme.CursorRowBg
	fg := ensureContrast(a.pal.Text, bg, contrastInk(bg), contrastInk(bg), minMutedContrast)
	mutedFg := ensureContrast(a.pal.Subtext, bg, a.pal.Text, contrastInk(bg), minMutedContrast)
	fillRect(scr, row, uv.Style{Fg: fg, Bg: bg})

	hint := " [Enter save · Esc cancel]"
	hintW := ansi.StringWidth(hint)
	if row.Dx() < hintW+16 {
		hint = ""
		hintW = 0
	}
	leftMax := max(1, row.Dx()-hintW-2)
	prefix := fmt.Sprintf("Comment %s: ", composerRangeLabel(cp))
	bodyBudget := max(1, leftMax-ansi.StringWidth(prefix)-1)
	label := prefix + tailSliceFitting(cp.body, bodyBudget) + "▏"
	drawTextAt(scr, row.Min.X+1, row.Min.Y, leftMax, label, uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
	if hintW > 0 {
		drawTextAt(scr, row.Max.X-hintW-1, row.Min.Y, hintW, hint, uv.Style{Fg: mutedFg, Bg: bg})
	}
}
