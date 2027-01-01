package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

// Surface renders a composable UI region and registers interactive HitMap targets.
type Surface interface {
	Draw(scr uv.Screen, area uv.Rectangle, hits *HitMap) *uv.Cursor
}

// Modal is a Surface stacked above panes and chrome with exclusive input capture.
type Modal interface {
	Surface
	ID() string
	HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool)
	HandlePaste(ev uv.PasteEvent) bool
}

const (
	chevronLeft  = " < "
	chevronRight = " > "
)

func foldChevron(folded bool) string {
	if folded {
		return chevronRight
	}
	return chevronLeft
}

type toastState struct {
	visible bool
	text    string
	isError bool
}

// minColumnRows is the shortest body the two stacked side boxes can be drawn in.
const minColumnRows = 6

type bentoLayout struct {
	mobile      bool         // True on narrow viewports (< 80 cols in auto mode) or forced mobile
	mobilePanel uv.Rectangle // Full body area above bottom mobile menu bar
	side        uv.Rectangle // Left SPACES + HERD column (Y = 0..bodyMaxY), empty when hidden/narrow
	sideGap     uv.Rectangle // 1-col breathing & drag-resize gutter between side and main
	tabBar      uv.Rectangle // Top of main column (3 rows when bodyH >= 7, 1 row fallback when < 7)
	panes       uv.Rectangle // Below tabBar in main column
	drawerGap   uv.Rectangle // 1-col breathing & drag-resize gutter between main and drawer
	drawer      uv.Rectangle // Right FILES + CHANGES column (Y = 0..bodyMaxY), empty when closed/narrow
	viewer      uv.Rectangle // Right-hand file viewer column (or full mobile detail view)
	bottom      uv.Rectangle // Full-width 1-row status bar (or mobile menu bar) at full.Max.Y-1
}

const (
	desktopViewerMinCols = 110
	desktopRailViewerMin = 140
)

func computeLayoutWithViewer(
	full uv.Rectangle,
	cfg *ship.Config,
	drawerOpen bool,
	drawerWidth int,
	viewerOpen bool,
) bentoLayout {
	if full.Empty() {
		return bentoLayout{}
	}
	if isMobileViewport(full.Dx(), full.Dy(), cfg.LayoutMode) {
		out := computeResponsiveLayout(full, cfg, drawerOpen, drawerWidth)
		if viewerOpen {
			out.viewer = out.mobilePanel
		}
		return out
	}
	if !viewerOpen || !drawerOpen {
		out := computeBentoLayout(full, cfg.SidebarVisible, cfg.SidebarWidth, drawerOpen, drawerWidth, cfg.StatusBar)
		hideTabBarIfDisabled(&out, cfg.ShowTabBar)
		return out
	}
	out := computeViewerDesktopOrTablet(full, cfg, drawerWidth)
	hideTabBarIfDisabled(&out, cfg.ShowTabBar)
	return out
}

func computeViewerDesktopOrTablet(full uv.Rectangle, cfg *ship.Config, drawerWidth int) bentoLayout {
	var out bentoLayout
	bodyMaxY := full.Max.Y
	if cfg.StatusBar && full.Dy() >= 12 {
		bodyMaxY = full.Max.Y - 1
		out.bottom = uv.Rect(full.Min.X, bodyMaxY, full.Dx(), 1)
	}
	bodyH := max(0, bodyMaxY-full.Min.Y)
	if bodyH < minColumnRows {
		return computeBentoLayout(full, cfg.SidebarVisible, cfg.SidebarWidth, true, drawerWidth, cfg.StatusBar)
	}
	// Tablet (80..109 cols): [FILES list (24-26)] | [FILE VIEWER (remaining)].
	if full.Dx() < desktopViewerMinCols {
		listW := min(max(24, drawerWidth), 26, max(20, full.Dx()-1-32))
		out.drawer = uv.Rect(full.Min.X, full.Min.Y, listW, bodyH)
		out.drawerGap = uv.Rect(listW, full.Min.Y, 1, bodyH)
		out.viewer = uv.Rect(listW+1, full.Min.Y, max(0, full.Dx()-listW-1), bodyH)
		return out
	}
	// Desktop (>= 110 cols): keep left rail at >= 140; auto-tuck at 110..139.
	x, availW := full.Min.X, full.Dx()
	if availW >= desktopRailViewerMin && cfg.SidebarVisible && cfg.SidebarWidth > 0 && availW >= cfg.SidebarWidth+1+90 {
		out.side = uv.Rect(x, full.Min.Y, cfg.SidebarWidth, bodyH)
		out.sideGap = uv.Rect(x+cfg.SidebarWidth, full.Min.Y, 1, bodyH)
		x += cfg.SidebarWidth + 1
		availW -= cfg.SidebarWidth + 1
	}
	listW := max(24, min(28, drawerWidth))
	maxViewer := max(24, availW-listW-2-28)
	viewerW := max(32, min(maxViewer, availW*44/100))
	if availW-listW-viewerW-2 < 28 {
		viewerW = max(24, availW-listW-2-28)
	}
	mainW := max(24, availW-listW-viewerW-2)
	tabH := 1
	if bodyH >= 7 {
		tabH = 3
	}
	out.tabBar = uv.Rect(x, full.Min.Y, mainW, min(tabH, bodyH))
	out.panes = uv.Rect(x, full.Min.Y+out.tabBar.Dy(), mainW, max(0, bodyH-out.tabBar.Dy()))
	out.drawerGap = uv.Rect(x+mainW, full.Min.Y, 1, bodyH)
	out.drawer = uv.Rect(x+mainW+1, full.Min.Y, listW, bodyH)
	out.viewer = uv.Rect(out.drawer.Max.X+1, full.Min.Y, max(0, x+availW-(out.drawer.Max.X+1)), bodyH)
	return out
}

func computeResponsiveLayout(
	full uv.Rectangle,
	cfg *ship.Config,
	drawerOpen bool,
	drawerWidth int,
) bentoLayout {
	if full.Empty() {
		return bentoLayout{}
	}
	if !isMobileViewport(full.Dx(), full.Dy(), cfg.LayoutMode) {
		return computeBentoLayout(full, cfg.SidebarVisible, cfg.SidebarWidth, drawerOpen, drawerWidth, cfg.StatusBar)
	}
	var out bentoLayout
	out.mobile = true
	bodyMaxY := full.Max.Y
	if botH := mobileBottomBarHeight(full.Dy()); botH > 0 {
		bodyMaxY = full.Max.Y - botH
		out.bottom = uv.Rect(full.Min.X, bodyMaxY, full.Dx(), botH)
	}
	bodyH := max(0, bodyMaxY-full.Min.Y)
	if bodyH == 0 {
		return out
	}
	out.mobilePanel = uv.Rect(full.Min.X, full.Min.Y, full.Dx(), bodyH)
	tabH := 1
	if bodyH >= 7 {
		tabH = 3
	}
	out.tabBar = uv.Rect(full.Min.X, full.Min.Y, full.Dx(), min(tabH, bodyH))
	out.panes = uv.Rect(full.Min.X, full.Min.Y+out.tabBar.Dy(), full.Dx(), max(0, bodyH-out.tabBar.Dy()))
	hideTabBarIfDisabled(&out, cfg.ShowTabBar)
	return out
}

func hideTabBarIfDisabled(out *bentoLayout, showTabBar bool) {
	if showTabBar || out.tabBar.Empty() {
		return
	}
	out.panes = out.panes.Union(out.tabBar)
	out.tabBar = uv.Rectangle{}
}

func computeBentoLayout(
	full uv.Rectangle,
	sidebarVisible bool,
	sidebarWidth int,
	drawerOpen bool,
	drawerWidth int,
	statusBar bool,
) bentoLayout {
	if full.Empty() {
		return bentoLayout{}
	}
	var out bentoLayout
	bodyMaxY := full.Max.Y
	if statusBar && full.Dy() >= 12 {
		bodyMaxY = full.Max.Y - 1
		out.bottom = uv.Rect(full.Min.X, bodyMaxY, full.Dx(), 1)
	}
	bodyH := max(0, bodyMaxY-full.Min.Y)
	if bodyH == 0 {
		return out
	}

	x := full.Min.X
	availW := full.Dx()
	fits := bodyH >= minColumnRows
	if fits && sidebarVisible && sidebarWidth > 0 && availW >= sidebarWidth+1+24 {
		out.side = uv.Rect(x, full.Min.Y, sidebarWidth, bodyH)
		out.sideGap = uv.Rect(x+sidebarWidth, full.Min.Y, 1, bodyH)
		x += sidebarWidth + 1
		availW -= sidebarWidth + 1
	}
	if dw := min(drawerWidth, availW-1-28); fits && drawerOpen && dw >= minDrawerWidth {
		out.drawer = uv.Rect(x+availW-dw, full.Min.Y, dw, bodyH)
		out.drawerGap = uv.Rect(out.drawer.Min.X-1, full.Min.Y, 1, bodyH)
		availW -= dw + 1
	}

	tabH := 1
	if bodyH >= 7 {
		tabH = 3
	}
	out.tabBar = uv.Rect(x, full.Min.Y, availW, min(tabH, bodyH))
	out.panes = uv.Rect(x, full.Min.Y+out.tabBar.Dy(), availW, max(0, bodyH-out.tabBar.Dy()))
	return out
}

func (a *App) currentBentoLayout() bentoLayout {
	full := uv.Rect(0, 0, a.comp.width, a.comp.height)
	viewerOpen := a.panels.drawer.viewer.open || a.panels.drawer.diff.open
	if a.panels.drawerZoomed && a.panels.drawerOpen && !isMobileViewport(full.Dx(), full.Dy(), a.cfg.LayoutMode) {
		return computeZoomedDesktopLayout(full, &a.cfg, a.panels.drawerWidth, viewerOpen)
	}
	return computeLayoutWithViewer(full, &a.cfg, a.panels.drawerOpen, a.panels.drawerWidth, viewerOpen)
}

func boxCornerGlyphs(borderStyle string) (tl, tr, bl, br string) {
	if borderStyle == borderStyleSquare {
		return "┌", "┐", "└", "┘"
	}
	return "╭", "╮", "╰", "╯"
}

func drawStyledBox(scr uv.Screen, area uv.Rectangle, borderStyle string, borderSt, fillSt uv.Style) {
	if borderStyle == borderStyleNone || area.Dx() < 2 || area.Dy() < 2 {
		fillRect(scr, area, fillSt)
		return
	}
	fillRect(scr, area, fillSt)
	tl, tr, bl, br := boxCornerGlyphs(borderStyle)
	topY, botY := area.Min.Y, area.Max.Y-1
	leftX, rightX := area.Min.X, area.Max.X-1
	innerW := area.Dx() - 2
	drawTextAt(scr, leftX, topY, 1, tl, borderSt)
	drawTextAt(scr, leftX+1, topY, innerW, repeatChar('─', innerW), borderSt)
	drawTextAt(scr, rightX, topY, 1, tr, borderSt)
	drawTextAt(scr, leftX, botY, 1, bl, borderSt)
	drawTextAt(scr, leftX+1, botY, innerW, repeatChar('─', innerW), borderSt)
	drawTextAt(scr, rightX, botY, 1, br, borderSt)
	for y := topY + 1; y < botY; y++ {
		drawTextAt(scr, leftX, y, 1, "│", borderSt)
		drawTextAt(scr, rightX, y, 1, "│", borderSt)
	}
}

func toShipRect(r uv.Rectangle) ship.Rect {
	if r.Empty() {
		return ship.Rect{}
	}
	return ship.Rect{X: r.Min.X, Y: r.Min.Y, W: r.Dx(), H: r.Dy()}
}

func toUVRect(r ship.Rect) uv.Rectangle {
	if r.Empty() {
		return uv.Rectangle{}
	}
	return uv.Rect(r.X, r.Y, r.W, r.H)
}

func fillRect(scr uv.Screen, area uv.Rectangle, st uv.Style) {
	if area.Empty() {
		return
	}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			cell := uv.EmptyCell
			cell.Style = st
			scr.SetCell(x, y, &cell)
		}
	}
}

func dimScreen(scr uv.Screen, area uv.Rectangle) {
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; {
			c := scr.CellAt(x, y)
			if c == nil || c.IsZero() {
				cell := uv.EmptyCell
				cell.Style.Attrs |= uv.AttrFaint
				scr.SetCell(x, y, &cell)
				x++
				continue
			}
			cp := *c
			cp.Style.Attrs |= uv.AttrFaint
			scr.SetCell(x, y, &cp)
			x += max(1, c.Width)
		}
	}
}

func drawTextAt(scr uv.Screen, x, y, maxW int, text string, st uv.Style) int {
	if maxW <= 0 || text == "" {
		return 0
	}
	col := 0
	rem := text
	for rem != "" {
		cluster, w := ansi.FirstGraphemeCluster(rem, ansi.GraphemeWidth)
		rem = rem[len(cluster):]
		if w <= 0 {
			continue
		}
		if col+w > maxW {
			break
		}
		// Do not write a trailing Width:0 cell at x+col+1; uv.Buffer.SetCell
		// populates it automatically and writing over it calls cutEdges, erasing
		// the wide glyph.
		cell := uv.Cell{Content: cluster, Style: st, Width: w}
		scr.SetCell(x+col, y, &cell)
		col += w
	}
	return col
}

func truncateText(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	return ansi.Truncate(s, maxW, "…")
}

func badgeStyle(fg, bg color.Color, bold bool) lipgloss.Style {
	s := lipgloss.NewStyle().Foreground(fg).Background(bg)
	if bold {
		s = s.Bold(true)
	}
	return s
}

func (c *outerCompositor) drawModals(scr uv.Screen, full uv.Rectangle, hits *HitMap) []uv.Rectangle {
	a := c.app
	top := a.input.modals[len(a.input.modals)-1].modal
	shouldDim := true
	if dm, ok := top.(interface{ DimBackdrop() bool }); ok {
		shouldDim = dm.DimBackdrop()
	}
	if shouldDim {
		dimScreen(scr, full)
	}
	rects := make([]uv.Rectangle, 0, len(a.input.modals))
	for _, entry := range a.input.modals {
		m := entry.modal
		// Isolate underlying chrome/panes from stray clicks and wheel events.
		hits.OnClick(full, func(_, _ int) {})
		hits.OnWheel(full, func(_, _, _ int) {})
		_ = m.Draw(scr, full, hits)
		modalBounds := full
		if bounded, ok := m.(interface {
			Bounds(uv.Rectangle) uv.Rectangle
		}); ok {
			modalBounds = bounded.Bounds(full)
		}
		if !modalBounds.Empty() {
			rects = append(rects, modalBounds)
		}
	}
	return rects
}

func (c *outerCompositor) drawToast(scr uv.Screen, full, bottom uv.Rectangle, hits *HitMap) uv.Rectangle {
	a := c.app
	if !a.toast.visible || a.toast.text == "" || full.Dx() < 10 || full.Dy() < 3 {
		return uv.Rectangle{}
	}
	msg := truncateText(" "+a.toast.text+" ", max(6, full.Dx()-5))
	w := ansi.StringWidth(msg) + 1
	x := full.Max.X - w - 2
	if x < full.Min.X {
		x = full.Min.X
	}
	y := full.Max.Y - 1
	if !bottom.Empty() {
		y = bottom.Min.Y
		if a.isMobile() && bottom.Min.Y > full.Min.Y {
			y = bottom.Min.Y - 1
		}
	}
	bg := a.pal.SurfaceHi
	barFg := a.pal.Accent
	if a.toast.isError {
		bg = a.theme.RedSubtle
		barFg = a.pal.Red
	}
	pole := contrastInk(bg)
	fg := ensureContrast(a.pal.Text, bg, toastPole(bg), toastPole(bg), 4.5)
	barFg = ensureContrast(barFg, bg, fg, pole, 3.0)
	// Ensure lipgloss style helper stays wired for chrome theming.
	_ = badgeStyle(fg, bg, a.toast.isError)
	st := uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold}
	rect := uv.Rect(x, y, w, 1)
	fillRect(scr, rect, st)
	drawTextAt(scr, x, y, 1, "▎", uv.Style{Fg: barFg, Bg: bg})
	drawTextAt(scr, x+1, y, w-1, msg, st)
	if hits != nil {
		hits.OnClick(rect, func(_, _ int) {})
	}
	return rect
}

func toastPole(bg color.Color) color.Color {
	black, white := color.RGBA{A: 255}, color.RGBA{R: 255, G: 255, B: 255, A: 255}
	if contrastRatio(black, bg) >= contrastRatio(white, bg) {
		return black
	}
	return white
}
