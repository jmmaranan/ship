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

type toastState struct {
	visible bool
	text    string
	isError bool
}

func splitOuterViewport(full uv.Rectangle, sidebarVisible bool, sidebarWidth int) (top, side, panes uv.Rectangle) {
	if full.Empty() {
		return uv.Rectangle{}, uv.Rectangle{}, uv.Rectangle{}
	}
	top = uv.Rect(full.Min.X, full.Min.Y, full.Dx(), 1)
	rest := uv.Rect(full.Min.X, full.Min.Y+1, full.Dx(), max(0, full.Dy()-1))
	if sidebarVisible && sidebarWidth > 0 && rest.Dx() >= sidebarWidth+20 {
		side = uv.Rect(rest.Min.X, rest.Min.Y, sidebarWidth, rest.Dy())
		panes = uv.Rect(rest.Min.X+sidebarWidth, rest.Min.Y, max(0, rest.Dx()-sidebarWidth), rest.Dy())
		return top, side, panes
	}
	return top, uv.Rectangle{}, rest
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

func (a *App) drawModals(scr uv.Screen, full uv.Rectangle, hits *HitMap) []uv.Rectangle {
	dimScreen(scr, full)
	rects := make([]uv.Rectangle, 0, len(a.modals))
	for _, entry := range a.modals {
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

func (a *App) drawToast(scr uv.Screen, full uv.Rectangle) uv.Rectangle {
	if !a.toast.visible || a.toast.text == "" || full.Dx() < 10 || full.Dy() < 3 {
		return uv.Rectangle{}
	}
	msg := truncateText(" "+a.toast.text+" ", max(6, full.Dx()-4))
	w := ansi.StringWidth(msg)
	x := full.Max.X - w - 2
	if x < full.Min.X {
		x = full.Min.X
	}
	y := full.Max.Y - 2
	bg := a.pal.SurfaceHi
	fg := a.pal.Text
	if a.toast.isError {
		bg = a.pal.Red
		fg = a.pal.AccentFg
	}
	// Ensure lipgloss style helper stays wired for chrome theming.
	_ = badgeStyle(fg, bg, a.toast.isError)
	st := uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold}
	rect := uv.Rect(x, y, w, 1)
	fillRect(scr, rect, st)
	drawTextAt(scr, x, y, w, msg, st)
	return rect
}
