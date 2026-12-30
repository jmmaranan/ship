package tui

import (
	"context"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
)

func (d *diffReviewState) beginSearch() {
	if !d.loading {
		if d.content == nil || d.content.Binary || d.content.Err != "" {
			d.app.showToastNow("Search unavailable for this diff", false)
			return
		}
	}
	s := d.searchState(true)
	s.editing = true
	s.originRow = d.cursor
	s.originScroll = d.scroll
	s.originHOffset = d.hScrollState(true).offset
	d.app.loop.markFrameDirty()
}

func (d *diffReviewState) handleSearchEditKey(k uv.Key) {
	s := d.searchState(true)
	if k.Code == uv.KeyEscape {
		d.cursor, d.scroll = s.originRow, s.originScroll
		hOff := s.originHOffset
		s.clear()
		if rows := d.displayRows(d.contentWrapWidth()); len(rows) > 0 {
			d.cursor = max(0, min(d.cursor, len(rows)-1))
			d.scroll = clampScroll(d.scroll, len(rows), max(1, d.lastVisible))
		}
		if d.canHScroll() {
			d.hScrollState(true).setOffset(hOff)
		}
		d.app.loop.markFrameDirty()
		return
	}
	next, changed, done := applyInlineEditKey(s.query, k)
	s.query = next
	if done {
		s.editing = false
		if s.query == "" {
			s.clear()
		}
	}
	if changed {
		d.onSearchChanged()
	}
	d.app.loop.markFrameDirty()
}

func (d *diffReviewState) handleSearchPaste(raw string) {
	s := d.searchState(true)
	next := appendInlineQuery(s.query, raw)
	if next == s.query {
		return
	}
	s.query = next
	d.onSearchChanged()
	d.app.loop.markFrameDirty()
}

func (d *diffReviewState) onSearchChanged() {
	s := d.searchState(true)
	if s.query == "" {
		s.matches, s.rowSpans, s.current, s.cacheQuery = nil, nil, 0, ""
		return
	}
	wrapW := d.contentWrapWidth()
	rows := d.displayRows(wrapW)
	matches := d.ensureSearchMatches(rows, wrapW)
	if len(matches) == 0 {
		s.current = 0
		return
	}
	s.current = firstMatchAtOrAfter(matches, s.originRow)
	d.cursor = matches[s.current].visIdx
	d.ensureVisible(len(rows))
	if d.canHScroll() {
		d.hScrollState(true).ensureVisibleCols(matches[s.current].startCol, matches[s.current].endCol)
	}
}

func (d *diffReviewState) jumpSearch(delta int) {
	s := d.searchState(false)
	if s == nil || s.query == "" {
		return
	}
	wrapW := d.contentWrapWidth()
	rows := d.displayRows(wrapW)
	matches := d.ensureSearchMatches(rows, wrapW)
	if len(matches) == 0 {
		return
	}
	n := len(matches)
	if d.cursor != matches[s.current].visIdx {
		s.current = pickMatchFromCursor(matches, d.cursor, delta)
	} else {
		s.current = ((s.current+delta)%n + n) % n
	}
	d.cursor = matches[s.current].visIdx
	d.ensureVisible(len(rows))
	if d.canHScroll() {
		d.hScrollState(true).ensureVisibleCols(matches[s.current].startCol, matches[s.current].endCol)
	}
	d.app.loop.markFrameDirty()
}

func (d *diffReviewState) ensureSearchMatches(rows []diffDisplayRow, wrapW int) []viewerSearchMatch {
	s := d.searchState(false)
	if s == nil || s.query == "" {
		return nil
	}
	wrapOn := d.effectiveWrap()
	if s.cacheGen == d.gen && s.cacheWrapW == wrapW && s.cacheWrapOn == wrapOn && s.cacheQuery == s.query {
		return s.matches
	}
	lowerQ := strings.ToLower(s.query)
	var out []viewerSearchMatch
	rowSpans := make([]matchRange, len(rows))
	for i := range rows {
		start := len(out)
		spans := rows[i].spans
		if rows[i].isComment {
			spans = []preview.Span{{Text: rows[i].raw}}
		}
		ln := preview.StyledLine{Spans: spans}
		out = append(out, findLineSearchMatches(i, &ln, lowerQ)...)
		rowSpans[i] = matchRange{start: start, end: len(out)}
	}
	s.matches, s.rowSpans = out, rowSpans
	s.cacheGen, s.cacheWrapW, s.cacheWrapOn, s.cacheQuery = d.gen, wrapW, wrapOn, s.query
	if s.current >= len(out) {
		s.current = max(0, len(out)-1)
	}
	return out
}

func displayPathForRepo(repoPath, gitPrefix string) string {
	cleanRepo := path.Clean(strings.TrimSuffix(repoPath, "/"))
	cleanPfx := path.Clean(strings.TrimSuffix(gitPrefix, "/"))
	if gitPrefix == "" || cleanPfx == "." {
		return cleanRepo
	}
	return relSlashPath(cleanPfx, cleanRepo)
}

func relSlashPath(baseDir, target string) string {
	bp := strings.Split(baseDir, "/")
	tp := strings.Split(target, "/")
	common := 0
	for common < len(bp) && common < len(tp) && bp[common] == tp[common] {
		common++
	}
	parts := make([]string, 0, len(bp)-common+len(tp)-common)
	for range len(bp) - common {
		parts = append(parts, "..")
	}
	parts = append(parts, tp[common:]...)
	if len(parts) == 0 {
		return "."
	}
	return strings.Join(parts, "/")
}

func openFolderExternalDefault(repoRoot, dirPath string) error {
	_, absPath, err := preview.ConfinedPath(repoRoot, dirPath, true)
	if err != nil {
		return err
	}
	name, args, err := preview.BuildOpenExternalCommand(absPath, true)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(context.Background(), name, args...) //nolint:gosec // G204: confined path, no shell
	preview.SetDetached(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	_ = filepath.Base(absPath)
	return nil
}

func (d *diffReviewState) jumpHunk(delta int) {
	rows := d.displayRows(d.contentWrapWidth())
	if len(rows) == 0 {
		return
	}
	var hunks []int
	for i := range rows {
		if rows[i].kind == preview.DiffHunk {
			hunks = append(hunks, i)
		}
	}
	if len(hunks) == 0 {
		return
	}
	target := hunks[0]
	if delta > 0 {
		for _, h := range hunks {
			if h > d.cursor {
				target = h
				break
			}
		}
	} else {
		target = hunks[len(hunks)-1]
		for i := len(hunks) - 1; i >= 0; i-- {
			if hunks[i] < d.cursor {
				target = hunks[i]
				break
			}
		}
	}
	d.moveCursor(target, len(rows))
	d.app.loop.markFrameDirty()
}

func (d *diffReviewState) gutterWidth() int {
	if d.content == nil || d.isDir || d.content.Binary || d.content.Err != "" {
		return 0
	}
	maxOld, maxNew := 1, 1
	for i := range d.content.Lines {
		maxOld = max(maxOld, d.content.Lines[i].OldLine)
		maxNew = max(maxNew, d.content.Lines[i].NewLine)
	}
	return digitWidth(maxOld) + 1 + digitWidth(maxNew) + 3
}

func digitWidth(n int) int {
	w := 1
	for n >= 10 {
		n /= 10
		w++
	}
	return w
}

func (d *diffReviewState) contentWrapWidth() int {
	innerW := d.lastRect.Dx()
	if innerW <= 0 {
		return 60
	}
	return max(10, innerW-d.gutterWidth()-2)
}
