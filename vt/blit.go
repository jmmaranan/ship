package vt

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"sync"

	uv "github.com/charmbracelet/ultraviolet"
)

type blitScratch struct {
	cell  uv.Cell
	blank uv.Cell
	dst   uv.Screen
	area  uv.Rectangle
	maxW  int
	view  ViewportView
	fg    color.Color
	bg    color.Color
	opts  BlitOptions
}

var blitScratchPool = sync.Pool{
	New: func() any {
		return &blitScratch{}
	},
}

// CursorState describes the pane's projected cursor inside a target uv.Rectangle.
type CursorState struct {
	X, Y    int
	Visible bool
	Shape   uv.CursorShape
	Blink   bool
	Color   color.Color
}

// BlitOptions configures visual overlays applied in a single pass during Blit.
type BlitOptions struct {
	DimInactive   bool
	SearchMatches []SearchMatch
	ActiveMatch   *SearchMatch
}

// ViewportView exposes read-only access to the active viewport cells under PaneVT's RLock.
// Callbacks passed to WithViewportRead must inspect *ViewportView rather than calling
// other methods on PaneVT.
type ViewportView struct {
	Cols      int
	Rows      int
	Frozen    bool
	TopAbsRow int
	Cursor    CursorState
	Graphics  *GraphicsSnapshot
	pane      *PaneVT
	offset    int
	sbLen     int
	snapCells []uv.Cell
	snapCols  int
}

// CellAt returns a copy of the viewport cell at 0-based viewport coordinates (x, y).
func (v *ViewportView) CellAt(x, y int) uv.Cell {
	if v == nil || x < 0 || y < 0 || x >= v.Cols || y >= v.Rows {
		return uv.EmptyCell
	}
	if v.Frozen && v.snapCells != nil {
		return v.snapCells[y*v.snapCols+x]
	}
	if v.pane == nil {
		return uv.EmptyCell
	}
	if row := y - v.offset; row < 0 {
		line := v.pane.emu.Scrollback().Line(v.sbLen + row)
		if x < len(line) {
			return line[x]
		}
		return uv.EmptyCell
	} else if c := v.pane.emu.CellAt(x, row); c != nil {
		return *c
	}
	return uv.EmptyCell
}

type selectionState struct {
	active bool
	r0, c0 int
	r1, c1 int
}

func (s selectionState) normalized() (r0, c0, r1, c1 int) {
	if s.r0 < s.r1 || (s.r0 == s.r1 && s.c0 <= s.c1) {
		return s.r0, s.c0, s.r1, s.c1
	}
	return s.r1, s.c1, s.r0, s.c0
}

func (s selectionState) contains(absRow, col int) bool {
	if !s.active {
		return false
	}
	r0, c0, r1, c1 := s.normalized()
	if absRow < r0 || absRow > r1 {
		return false
	}
	if r0 == r1 {
		return col >= c0 && col <= c1
	}
	if absRow == r0 {
		return col >= c0
	}
	if absRow == r1 {
		return col <= c1
	}
	return true
}

// WithViewportRead invokes fn while holding PaneVT's read lock over the visible viewport.
// fn must read only from *ViewportView and must not call back into PaneVT methods.
func (p *PaneVT) WithViewportRead(fn func(*ViewportView)) {
	if fn == nil {
		return
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	v := p.buildViewportViewLocked()
	fn(&v)
}

func (p *PaneVT) buildViewportViewLocked() ViewportView {
	if p.freeze.active && p.freeze.snap.cells != nil {
		snap := &p.freeze.snap
		return ViewportView{
			Cols:      snap.cols,
			Rows:      snap.rows,
			Frozen:    true,
			TopAbsRow: p.viewportTopAbsRowLocked(),
			Cursor:    snap.cursor,
			Graphics:  snap.graphics,
			snapCells: snap.cells,
			snapCols:  snap.cols,
		}
	}
	return ViewportView{
		Cols:      p.emu.Width(),
		Rows:      p.emu.Height(),
		TopAbsRow: p.viewportTopAbsRowLocked(),
		Cursor:    p.projectLiveCursorLocked(),
		Graphics:  p.gfx.snapshot(),
		pane:      p,
		offset:    p.emu.ScrollOffset(),
		sbLen:     p.emu.ScrollbackLen(),
	}
}

// Blit copies the pane's visible viewport directly into dst over area under a single
// RLock, remapping Kitty U=1 placeholder cells to host IDs and applying selection,
// search-match, and inactive-dim overlays without mutating emulator cells.
func (p *PaneVT) Blit(dst uv.Screen, area uv.Rectangle, opts BlitOptions) CursorState {
	if dst == nil || area.Empty() {
		return CursorState{}
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	view := p.buildViewportViewLocked()
	fg := p.emu.ForegroundColor()
	bg := p.emu.BackgroundColor()
	maxW := min(area.Dx(), view.Cols)
	maxH := min(area.Dy(), view.Rows)

	scratch := blitScratchPool.Get().(*blitScratch)
	scratch.dst = dst
	scratch.area = area
	scratch.maxW = maxW
	scratch.view = view
	scratch.fg = fg
	scratch.bg = bg
	scratch.opts = opts
	defer func() {
		*scratch = blitScratch{}
		blitScratchPool.Put(scratch)
	}()

	for y := 0; y < maxH; y++ {
		p.blitRowLocked(scratch, y)
	}
	for y := maxH; y < area.Dy(); y++ {
		fillBlitBlankRow(scratch, y, 0, false)
	}
	cur := view.Cursor
	cur.X += area.Min.X
	cur.Y += area.Min.Y
	if cur.X < area.Min.X || cur.X >= area.Max.X || cur.Y < area.Min.Y || cur.Y >= area.Max.Y {
		cur.Visible = false
	}
	return cur
}

func (p *PaneVT) blitRowLocked(s *blitScratch, y int) {
	absRow := s.view.TopAbsRow + y
	for x := 0; x < s.maxW; {
		s.cell = s.view.CellAt(x, y)
		if s.cell.Content == "" {
			s.cell = uv.EmptyCell
		}
		w := max(s.cell.Width, 1)
		if x+w > s.maxW {
			// Clip trailing wide cell that would overflow the target pane bounds.
			fillBlitBlankRow(s, y, x, s.opts.DimInactive)
			return
		}
		if s.cell.Style.Fg == nil && s.fg != nil {
			s.cell.Style.Fg = s.fg
		}
		if s.cell.Style.Bg == nil && s.bg != nil {
			s.cell.Style.Bg = s.bg
		}
		remapKittyPlaceholderCell(&s.cell, s.view.Graphics)
		p.applyCellOverlaysLocked(&s.cell, absRow, x, &s.opts)
		s.dst.SetCell(s.area.Min.X+x, s.area.Min.Y+y, &s.cell)
		x += w
	}
	fillBlitBlankRow(s, y, s.maxW, s.opts.DimInactive)
}

func fillBlitBlankRow(s *blitScratch, y, startX int, dim bool) {
	s.blank = uv.EmptyCell
	s.blank.Style.Bg = s.bg
	if dim {
		s.blank.Style.Attrs |= uv.AttrFaint
	}
	for x := startX; x < s.area.Dx(); x++ {
		s.dst.SetCell(s.area.Min.X+x, s.area.Min.Y+y, &s.blank)
	}
}

func (p *PaneVT) applyCellOverlaysLocked(cell *uv.Cell, absRow, col int, opts *BlitOptions) {
	if IsKittyPlaceholder(cell.Content) {
		// U=1 placeholder cells encode image ID in Fg (and placement ID in UnderlineColor).
		// Never mutate their colors or attributes with selection, search, or dim overlays.
		return
	}
	if p.sel.contains(absRow, col) {
		cell.Style.Attrs |= uv.AttrReverse
	}
	if opts.ActiveMatch != nil && opts.ActiveMatch.contains(absRow, col) {
		cell.Style.Bg = color.RGBA{R: 0xFF, G: 0xB8, B: 0x6C, A: 0xFF}
		cell.Style.Fg = color.RGBA{R: 0x1E, G: 0x1E, B: 0x2E, A: 0xFF}
	} else if matchSliceContains(opts.SearchMatches, absRow, col) {
		cell.Style.Bg = color.RGBA{R: 0x58, G: 0x5B, B: 0x70, A: 0xFF}
		cell.Style.Fg = color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	}
	if opts.DimInactive {
		cell.Style.Attrs |= uv.AttrFaint
	}
}

func matchSliceContains(matches []SearchMatch, absRow, col int) bool {
	for i := range matches {
		if matches[i].contains(absRow, col) {
			return true
		}
	}
	return false
}

// ScrollbackLen returns the number of scrollback lines on the main screen.
func (p *PaneVT) ScrollbackLen() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.emu.IsAltScreen() {
		return 0
	}
	return p.emu.ScrollbackLen()
}

// TotalLines returns ScrollbackLen() + rows.
func (p *PaneVT) TotalLines() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.emu.IsAltScreen() {
		return p.emu.Height()
	}
	return p.emu.ScrollbackLen() + p.emu.Height()
}

// ScrollOffset returns how many lines the viewport is scrolled up into scrollback.
func (p *PaneVT) ScrollOffset() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.emu.ScrollOffset()
}

// ViewportTopAbsRow returns the 0-based absRow displayed at the top of the viewport.
func (p *PaneVT) ViewportTopAbsRow() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.viewportTopAbsRowLocked()
}

func (p *PaneVT) viewportTopAbsRowLocked() int {
	if p.emu.IsAltScreen() {
		return 0
	}
	return max(p.emu.ScrollbackLen()-p.emu.ScrollOffset(), 0)
}

// ScrollBy adjusts ScrollOffset by delta (positive scrolls up toward history).
func (p *PaneVT) ScrollBy(delta int) {
	if delta == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.emu.IsAltScreen() {
		return
	}
	cur := p.emu.ScrollOffset()
	next := max(0, min(cur+delta, p.emu.ScrollbackLen()))
	if next != cur {
		p.emu.SetScrollOffset(next)
		p.renderGen.Add(1)
	}
}

// ScrollToBottom snaps the viewport back to the live screen.
func (p *PaneVT) ScrollToBottom() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.emu.ScrollOffset() == 0 {
		return false
	}
	p.emu.SetScrollOffset(0)
	p.renderGen.Add(1)
	return true
}

// EnsureRowVisible scrolls the viewport so absRow is within the visible range.
func (p *PaneVT) EnsureRowVisible(absRow int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.emu.IsAltScreen() {
		return
	}
	sbLen := p.emu.ScrollbackLen()
	h := p.emu.Height()
	total := sbLen + h
	absRow = max(0, min(absRow, max(total-1, 0)))
	top := sbLen - p.emu.ScrollOffset()
	bottom := top + h - 1
	if absRow >= top && absRow <= bottom {
		return
	}
	var newTop int
	if absRow < top {
		newTop = absRow
	} else {
		newTop = absRow - h + 1
	}
	offset := max(0, min(sbLen-newTop, sbLen))
	p.emu.SetScrollOffset(offset)
	p.renderGen.Add(1)
}

// ScrollbackTrimmed returns the cumulative count of top scrollback rows evicted
// since creation (monotonic, safe for anchoring live search matches).
func (p *PaneVT) ScrollbackTrimmed() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.freeze.sb.sbTrimmed
}

// Clear clears scrollback and active screen content.
func (p *PaneVT) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if sbLen := p.emu.ScrollbackLen(); sbLen > 0 {
		p.freeze.sb.sbTrimmed += uint64(sbLen)
	}
	_, _ = p.emu.WriteString("\x1b[2J\x1b[H")
	p.emu.ClearScrollback()
	p.emu.SetScrollOffset(0)
	p.resetChunkStateLocked()
	p.sel = selectionState{}
	p.contentGen.Add(1)
	p.renderGen.Add(1)
}

// SetSelection sets the active selection range in absRow/col coordinates.
func (p *PaneVT) SetSelection(r0, c0, r1, c1 int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sel = selectionState{active: true, r0: r0, c0: c0, r1: r1, c1: c1}
	p.renderGen.Add(1)
}

// ClearSelection clears the active selection and reports whether one was active.
func (p *PaneVT) ClearSelection() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.sel.active {
		return false
	}
	p.sel = selectionState{}
	p.renderGen.Add(1)
	return true
}

// SelectionBounds returns the normalized selection bounds if active.
//
//nolint:revive // function-result-limit: exported 004 PaneVT API signature
func (p *PaneVT) SelectionBounds() (r0, c0, r1, c1 int, ok bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if !p.sel.active {
		return 0, 0, 0, 0, false
	}
	r0, c0, r1, c1 = p.sel.normalized()
	return r0, c0, r1, c1, true
}

// ExtractSelection extracts text across the given absRow/col range using cvt's
// soft-wrap-aware Emulator.Text so wrapped lines copy as a single unbroken line.
func (p *PaneVT) ExtractSelection(r0, c0, r1, c1 int, lineMode bool) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	s := selectionState{active: true, r0: r0, c0: c0, r1: r1, c1: c1}
	r0, c0, r1, c1 = s.normalized()
	total := p.totalLinesLocked()
	if total == 0 {
		return ""
	}
	r0 = max(0, min(r0, total-1))
	r1 = max(0, min(r1, total-1))
	w := p.emu.Width()
	if lineMode {
		c0, c1 = 0, max(w-1, 0)
	}
	base := 0
	if !p.emu.IsAltScreen() {
		base = p.emu.ScrollbackLen()
	}
	return p.emu.Text(uv.Pos(c0, r0-base), uv.Pos(c1, r1-base))
}

func (p *PaneVT) totalLinesLocked() int {
	if p.emu.IsAltScreen() {
		return p.emu.Height()
	}
	return p.emu.ScrollbackLen() + p.emu.Height()
}

func (p *PaneVT) rowCellAtLocked(absRow, col int) uv.Cell {
	if p.emu.IsAltScreen() {
		if c := p.emu.CellAt(col, absRow); c != nil {
			return *c
		}
		return uv.EmptyCell
	}
	sbLen := p.emu.ScrollbackLen()
	if absRow < sbLen {
		line := p.emu.Scrollback().Line(absRow)
		if col >= 0 && col < len(line) {
			return line[col]
		}
		return uv.EmptyCell
	}
	if c := p.emu.CellAt(col, absRow-sbLen); c != nil {
		return *c
	}
	return uv.EmptyCell
}

func (p *PaneVT) sliceRowTextLocked(absRow, endCol int) string {
	var b strings.Builder
	for col := 0; col <= endCol; {
		cell := p.rowCellAtLocked(absRow, col)
		if cell.Content == "" {
			b.WriteByte(' ')
			col++
			continue
		}
		if cell.Width == 0 {
			col++
			continue
		}
		b.WriteString(cell.Content)
		col += max(cell.Width, 1)
	}
	return b.String()
}

// LineText returns the right-trimmed plain text of absRow.
func (p *PaneVT) LineText(absRow int) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if absRow < 0 || absRow >= p.totalLinesLocked() {
		return ""
	}
	return strings.TrimRight(p.sliceRowTextLocked(absRow, p.emu.Width()-1), " ")
}

// LiveScreenSnapshot returns the visible live screen rows as right-trimmed strings.
func (p *PaneVT) LiveScreenSnapshot() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	h := p.emu.Height()
	w := p.emu.Width()
	base := 0
	if !p.emu.IsAltScreen() {
		base = p.emu.ScrollbackLen()
	}
	out := make([]string, h)
	for y := 0; y < h; y++ {
		out[y] = strings.TrimRight(p.sliceRowTextLocked(base+y, w-1), " ")
	}
	return out
}

// TailLines returns up to maxLines trailing non-empty-bounded lines from total history.
func (p *PaneVT) TailLines(maxLines int) []string {
	if maxLines <= 0 {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	total := p.totalLinesLocked()
	start := max(0, total-maxLines)
	w := p.emu.Width()
	out := make([]string, 0, total-start)
	for r := start; r < total; r++ {
		out = append(out, strings.TrimRight(p.sliceRowTextLocked(r, w-1), " "))
	}
	return out
}

// DumpPlainText joins all lines in scrollback + active screen with newlines.
func (p *PaneVT) DumpPlainText() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	total := p.totalLinesLocked()
	w := p.emu.Width()
	lines := make([]string, total)
	for r := 0; r < total; r++ {
		lines[r] = strings.TrimRight(p.sliceRowTextLocked(r, w-1), " ")
	}
	return strings.Join(lines, "\n")
}

func colorToHex(c color.Color) string {
	if c == nil {
		return ""
	}
	r, g, b, a := c.RGBA()
	if a == 0 {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

func parseHexColor(s string) (color.Color, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return nil, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return nil, false
	}
	return color.RGBA{
		R: uint8((v >> 16) & 0xff),
		G: uint8((v >> 8) & 0xff),
		B: uint8(v & 0xff),
		A: 0xff,
	}, true
}
