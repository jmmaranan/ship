package tui

import (
	"image/color"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

func isWorkingAgentTerminal(sess *ship.Session, addr string) bool {
	if sess == nil || addr == "" {
		return false
	}
	term, ok := sess.Terminal(addr)
	if !ok || !term.IsLive() || term.IsLost() {
		return false
	}
	return isAgentTerminal(&term) && term.TriageState() == triageWorking
}

func tabHasWorkingAgent(sess *ship.Session, machine string, tb *ship.Tab) bool {
	if sess == nil || tb == nil || tb.Root == nil {
		return false
	}
	var leaves []ship.TilePlacement
	collectLeafTiles(tb.Root, machine, &leaves)
	for i := range leaves {
		if isWorkingAgentTerminal(sess, leaves[i].TerminalAddr) {
			return true
		}
	}
	return false
}

func spaceHasWorkingAgent(sess *ship.Session, machine string, sp *ship.Space) bool {
	if sess == nil || sp == nil {
		return false
	}
	for i := range sp.Tabs {
		if tabHasWorkingAgent(sess, machine, &sp.Tabs[i]) {
			return true
		}
	}
	return false
}

func workingSpinnerGlyph(animate bool, frame int) string {
	if !animate {
		return spinnerFrames[0]
	}
	return spinnerFrames[frame%len(spinnerFrames)]
}

func workingSpinnerFg(pal *ship.Palette, th *themeTokens, bg uvColor) uvColor {
	pole := uvColor(color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	if th != nil && th.isLight {
		pole = color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 0xff}
	}
	var base uvColor
	if th != nil {
		base = th.BlueOnSubtle
	}
	if base == nil && pal != nil {
		base = pal.Blue
	}
	var text uvColor
	if pal != nil {
		text = pal.Text
	}
	return ensureContrast(base, bg, text, pole, minPillContrast)
}

type workingCountOpts struct {
	rect        uv.Rectangle
	count       int
	showCount   bool
	working     bool
	labelStartX int
	rowBg       uvColor
	countFg     uvColor
}

// drawWorkingCountRight renders an optional right-aligned count and working
// agent spinner on a SPACES row without shifting the label or chevron hitbox.
// It returns the number of trailing columns reserved on the right edge.
func drawWorkingCountRight(scr uv.Screen, s *spacesTreeState, o *workingCountOpts) int {
	a := s.app
	countW := 0
	if o.showCount {
		countStr := " " + strconv.Itoa(o.count) + " "
		countW = ansi.StringWidth(countStr)
		drawTextAt(scr, o.rect.Max.X-countW, o.rect.Min.Y, countW, countStr, uv.Style{Fg: o.countFg, Bg: o.rowBg})
	}
	if !o.working {
		return countW
	}
	spinW := 2 // "<glyph> "
	padRight := 0
	if countW == 0 {
		spinW = 3 // " <glyph> "
		padRight = 1
	}
	if o.rect.Max.X-countW-spinW-o.labelStartX < 4 {
		return countW
	}
	glyph := workingSpinnerGlyph(a.cfg.AnimateSpinner, a.panels.spinnerFrame)
	fg := workingSpinnerFg(&a.pal, &a.theme, o.rowBg)
	sx := o.rect.Max.X - countW - spinW + padRight
	drawTextAt(scr, sx, o.rect.Min.Y, 2, glyph+" ", uv.Style{Fg: fg, Bg: o.rowBg, Attrs: uv.AttrBold})
	return countW + spinW
}
