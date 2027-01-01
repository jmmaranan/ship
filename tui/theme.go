package tui

import (
	"image/color"
	"math"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	pillStyleTonal = "tonal"
	pillStyleNerd  = "nerd"
	pillStylePlain = "plain"

	iconStyleUnicode = "unicode"
	iconStyleNerd    = "nerd"
	iconStyleOff     = "off"

	nearBlackLuminance = 24.0
	minPillContrast    = 4.5
	minMutedContrast   = 3.2

	borderStyleRounded = "rounded"
	borderStyleSquare  = "square"
	borderStyleNone    = "none"
	focusColorTheme    = "theme"
	focusColorAccent   = "accent"
)

var focusColorPresets = []struct {
	name string
	hex  color.RGBA
}{
	{"peach", color.RGBA{R: 0xfa, G: 0xb3, B: 0x87, A: 0xff}},
	{"coral", color.RGBA{R: 0xf3, G: 0x8b, B: 0xa8, A: 0xff}},
	{"amber", color.RGBA{R: 0xf9, G: 0xe2, B: 0xaf, A: 0xff}},
	{"ember", color.RGBA{R: 0xe7, G: 0x82, B: 0x84, A: 0xff}},
	{"rose", color.RGBA{R: 0xf5, G: 0xc2, B: 0xe7, A: 0xff}},
	{"lavender", color.RGBA{R: 0xb4, G: 0xbe, B: 0xfe, A: 0xff}},
	{"sage", color.RGBA{R: 0xa6, G: 0xe3, B: 0xa1, A: 0xff}},
	{"sky", color.RGBA{R: 0x89, G: 0xdc, B: 0xeb, A: 0xff}},
}

func applyFocusColorOverride(pal *ship.Palette, focusColor string) {
	if pal == nil {
		return
	}
	fc := strings.ToLower(strings.TrimSpace(focusColor))
	if fc == "" || fc == focusColorTheme {
		return
	}
	var override color.Color
	switch fc {
	case focusColorAccent:
		override = pal.Accent
	default:
		for i := range focusColorPresets {
			if focusColorPresets[i].name == fc {
				override = focusColorPresets[i].hex
				break
			}
		}
		if override == nil {
			if c, ok := parseHexColorRGB(fc); ok {
				override = c
			}
		}
	}
	if override == nil {
		return
	}
	bgLum := luminance(pal.Bg)
	isLight := bgLum >= 130
	railBg, _ := deriveBasePlanes(pal.Bg, bgLum, isLight)
	pole := color.Color(color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	if isLight {
		pole = color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 0xff}
	}
	pal.Focus = ensureContrastBoth(override, pal.Bg, railBg, pal.Text, pole, 3.0)
}

func basePalette(pal *ship.Palette, th *themeTokens) ship.Palette {
	p := *pal
	if th != nil && th.BaseFocus != nil {
		p.Focus = th.BaseFocus
	}
	return p
}

func cursorTextFg(text, cursorBg color.Color) color.Color {
	pole := modePillFg(cursorBg)
	return ensureContrast(text, cursorBg, pole, pole, minPillContrast)
}

func focusTextFg(focus, bg, text color.Color) color.Color {
	return ensureContrast(focus, bg, text, contrastInk(bg), minPillContrast)
}

func parseHexColorRGB(s string) (color.RGBA, bool) {
	if len(s) != 7 || s[0] != '#' {
		return color.RGBA{}, false
	}
	var v uint32
	for i := 1; i < 7; i++ {
		c := s[i]
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint32(c-'A') + 10
		default:
			return color.RGBA{}, false
		}
		v = (v << 4) | d
	}
	return color.RGBA{
		R: uint8((v >> 16) & 0xff),
		G: uint8((v >> 8) & 0xff),
		B: uint8(v & 0xff),
		A: 0xff,
	}, true
}

// themeTokens holds the 5-step tonal elevation planes, soft semantic pill
// containers, and WCAG-checked foreground tokens derived from a ship.Palette.
type themeTokens struct {
	isLight        bool
	CanvasBg       color.Color
	RailBg         color.Color
	BarBg          color.Color
	ChipBg         color.Color
	ActiveRowBg    color.Color
	CursorRowBg    color.Color
	Hairline       color.Color
	AccentSubtle   color.Color
	FocusSubtle    color.Color
	GreenSubtle    color.Color
	BlueSubtle     color.Color
	YellowSubtle   color.Color
	RedSubtle      color.Color
	RailRedSubtle  color.Color
	GeminiColor    color.Color
	RedOnSubtle    color.Color
	BlueOnSubtle   color.Color
	GreenOnSubtle  color.Color
	YellowOnSubtle color.Color
	FocusOnSubtle  color.Color
	FocusOnCursor  color.Color
	CursorMuted    color.Color
	ActiveMuted    color.Color
	RailRedFg      color.Color
	BarMuted       color.Color
	RailMuted      color.Color
	CanvasMuted    color.Color
	BaseFocus      color.Color
}

func deriveBasePlanes(bg color.Color, bgLum float64, isLight bool) (railBg, barBg color.Color) {
	black := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	switch {
	case isLight:
		return mixRGB(bg, black, 0.045), mixRGB(bg, black, 0.085)
	case bgLum < nearBlackLuminance:
		// Near-black Omarchy themes (e.g. vantablack, hackerman) elevate upward.
		return mixRGB(bg, white, 0.045), mixRGB(bg, white, 0.075)
	default:
		return mixRGB(bg, black, 0.20), mixRGB(bg, black, 0.30)
	}
}

func deriveTheme(pal *ship.Palette) themeTokens {
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	darkInk := color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 255}
	bgLum := luminance(pal.Bg)
	isLight := bgLum >= 130
	railBg, barBg := deriveBasePlanes(pal.Bg, bgLum, isLight)

	pole := color.Color(white)
	if isLight {
		pole = darkInk
	}
	accentSubtle := mixRGB(barBg, pal.Accent, 0.20)
	focusSubtle := mixRGB(barBg, pal.Focus, 0.22)
	greenSubtle := mixRGB(barBg, pal.Green, 0.18)
	blueSubtle := mixRGB(barBg, pal.Blue, 0.18)
	yellowSubtle := mixRGB(barBg, pal.Yellow, 0.18)
	redSubtle := mixRGB(barBg, pal.Red, 0.20)
	railRedSubtle := mixRGB(railBg, pal.Red, 0.16)
	activeRowBg := mixRGB(railBg, pal.Accent, 0.16)
	cursorRowBg := mixRGB(railBg, pal.Focus, 0.24)
	if rgbDistance(activeRowBg, cursorRowBg) < 18 {
		cursorRowBg = mixRGB(railBg, pal.Focus, 0.40)
	}

	return themeTokens{
		isLight:        isLight,
		CanvasBg:       pal.Bg,
		RailBg:         railBg,
		BarBg:          barBg,
		ChipBg:         mixRGB(barBg, pal.Text, 0.075),
		ActiveRowBg:    activeRowBg,
		CursorRowBg:    cursorRowBg,
		Hairline:       mixRGB(pal.Bg, pal.Border, 0.60),
		AccentSubtle:   accentSubtle,
		FocusSubtle:    focusSubtle,
		GreenSubtle:    greenSubtle,
		BlueSubtle:     blueSubtle,
		YellowSubtle:   yellowSubtle,
		RedSubtle:      redSubtle,
		RailRedSubtle:  railRedSubtle,
		GeminiColor:    mixRGB(pal.Blue, pal.Red, 0.35),
		RedOnSubtle:    ensureContrast(pal.Red, redSubtle, pal.Text, pole, minPillContrast),
		BlueOnSubtle:   ensureContrast(pal.Blue, blueSubtle, pal.Text, pole, minPillContrast),
		GreenOnSubtle:  ensureContrast(pal.Green, greenSubtle, pal.Text, pole, minPillContrast),
		YellowOnSubtle: ensureContrast(pal.Yellow, yellowSubtle, pal.Text, pole, minPillContrast),
		FocusOnSubtle:  ensureContrast(pal.Focus, focusSubtle, pal.Text, pole, minPillContrast),
		FocusOnCursor:  ensureContrast(pal.Focus, cursorRowBg, pal.Text, pole, minMutedContrast),
		CursorMuted:    ensureContrast(pal.Subtext, cursorRowBg, pal.Text, pole, minMutedContrast),
		ActiveMuted:    ensureContrast(pal.Subtext, activeRowBg, pal.Text, pole, minMutedContrast),
		RailRedFg:      ensureContrast(pal.Red, railRedSubtle, pal.Text, pole, minPillContrast),
		BarMuted:       ensureContrast(pal.Muted, barBg, pal.Text, pole, minMutedContrast),
		RailMuted:      ensureContrast(pal.Muted, railBg, pal.Text, pole, minMutedContrast),
		CanvasMuted:    ensureContrast(pal.Muted, pal.Bg, pal.Text, pole, minMutedContrast),
	}
}

func luminance(c color.Color) float64 {
	if c == nil {
		return 0
	}
	r, g, b, _ := c.RGBA()
	return 0.2126*float64(r>>8) + 0.7152*float64(g>>8) + 0.0722*float64(b>>8)
}

func relativeLuminance(c color.Color) float64 {
	r8, g8, b8 := colorRGBA8(c)
	lin := func(u uint8) float64 {
		v := float64(u) / 255.0
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r8) + 0.7152*lin(g8) + 0.0722*lin(b8)
}

func contrastRatio(a, b color.Color) float64 {
	la := relativeLuminance(a)
	lb := relativeLuminance(b)
	hi, lo := max(la, lb), min(la, lb)
	return (hi + 0.05) / (lo + 0.05)
}

func contrastInk(bg color.Color) color.Color {
	dark := color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 255}
	light := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}
	if contrastRatio(dark, bg) >= contrastRatio(light, bg) {
		return dark
	}
	return light
}

func ensureContrast(fg, bg, text, pole color.Color, minRatio float64) color.Color {
	if contrastRatio(fg, bg) >= minRatio {
		return fg
	}
	if text != nil {
		for step := 1; step <= 10; step++ {
			cand := mixRGB(fg, text, float64(step)/10.0)
			if contrastRatio(cand, bg) >= minRatio {
				return cand
			}
		}
	}
	for step := 1; step <= 10; step++ {
		cand := mixRGB(fg, pole, float64(step)/10.0)
		if contrastRatio(cand, bg) >= minRatio {
			return cand
		}
	}
	return pole
}

func ensureContrastBoth(fg, bg1, bg2, text, pole color.Color, minRatio float64) color.Color {
	ok := func(c color.Color) bool {
		return contrastRatio(c, bg1) >= minRatio && contrastRatio(c, bg2) >= minRatio
	}
	if ok(fg) {
		return fg
	}
	if text != nil {
		for step := 1; step <= 10; step++ {
			if cand := mixRGB(fg, text, float64(step)/10.0); ok(cand) {
				return cand
			}
		}
	}
	for step := 1; step <= 10; step++ {
		if cand := mixRGB(fg, pole, float64(step)/10.0); ok(cand) {
			return cand
		}
	}
	return pole
}

func mixRGB(a, b color.Color, t float64) color.Color {
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	ar, ag, ab := colorRGBA8(a)
	br, bg, bb := colorRGBA8(b)
	lerp := func(x, y uint8) uint8 {
		v := math.Round(float64(x)*(1-t) + float64(y)*t)
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	return color.RGBA{
		R: lerp(ar, br),
		G: lerp(ag, bg),
		B: lerp(ab, bb),
		A: 255,
	}
}

func colorRGBA8(c color.Color) (r, g, b uint8) {
	if c == nil {
		return 0, 0, 0
	}
	rr, gg, bb, _ := c.RGBA()
	return uint8(rr >> 8), uint8(gg >> 8), uint8(bb >> 8) //nolint:gosec // G115: >>8 reduces 16-bit RGBA channel to 0..255
}

func rgbDistance(a, b color.Color) float64 {
	ar, ag, ab := colorRGBA8(a)
	br, bg, bb := colorRGBA8(b)
	dr := float64(ar) - float64(br)
	dg := float64(ag) - float64(bg)
	db := float64(ab) - float64(bb)
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

func pillCaps(pillStyle string) (left, right string) {
	switch pillStyle {
	case pillStyleNerd:
		return "\ue0b6", "\ue0b4"
	case pillStylePlain:
		return "", ""
	default:
		return "▐", "▌"
	}
}

// pillWidth returns the rendered width of text wrapped in pillStyle caps.
func pillWidth(text, pillStyle string) int {
	_, _ = pillCaps(pillStyle)
	return ansi.StringWidth(text) + 2
}

type pillSpec struct {
	text    string
	fg      color.Color
	bg      color.Color
	outerBg color.Color
	bold    bool
	style   string
}

// drawPill renders a sculpted capsule pill with font-appropriate end caps and
// falls back cleanly to plain/truncated rendering if maxW is narrow.
func drawPill(scr uv.Screen, x, y, maxW int, spec *pillSpec) int {
	if maxW <= 0 || spec.text == "" {
		return 0
	}
	bodySt := uv.Style{Fg: spec.fg, Bg: spec.bg}
	if spec.bold {
		bodySt.Attrs |= uv.AttrBold
	}
	leftCap, rightCap := pillCaps(spec.style)
	if leftCap == "" || maxW < 4 {
		label := truncateText(" "+spec.text+" ", maxW)
		return drawTextAt(scr, x, y, maxW, label, bodySt)
	}
	capSt := uv.Style{Fg: spec.bg, Bg: spec.outerBg}
	col := 0
	col += drawTextAt(scr, x+col, y, 1, leftCap, capSt)
	bodyMax := maxW - 2
	if bodyMax > 0 {
		body := truncateText(spec.text, bodyMax)
		col += drawTextAt(scr, x+col, y, bodyMax, body, bodySt)
	}
	if col < maxW {
		col += drawTextAt(scr, x+col, y, maxW-col, rightCap, capSt)
	}
	return col
}
