package toml

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"github.com/jmmaranan/ship"
)

const (
	themeAuto            = "auto"
	themeDefault         = "default"
	themeOmarchy         = "omarchy"
	themeCatppuccin      = "catppuccin"
	themeCatppuccinLatte = "catppuccin_latte"
	themeTokyoNight      = "tokyo_night"
	themeTokyoNightDay   = "tokyo_night_day"
	themeDracula         = "dracula"
	themeNord            = "nord"
	themeGruvbox         = "gruvbox"
	themeGruvboxLight    = "gruvbox_light"
	themeOneDark         = "one_dark"
	themeSolarized       = "solarized"
)

var builtinThemeOrder = []string{
	themeAuto,
	themeDefault,
	themeOmarchy,
	themeCatppuccin,
	themeCatppuccinLatte,
	themeTokyoNight,
	themeTokyoNightDay,
	themeDracula,
	themeNord,
	themeGruvbox,
	themeGruvboxLight,
	themeOneDark,
	themeSolarized,
}

var builtinPaletteTable = map[string]ship.Palette{
	themeCatppuccinLatte: {
		Name: themeCatppuccinLatte,
		Bg:   rgb(0xeff1f5), Surface: rgb(0xe6e9ef), SurfaceHi: rgb(0xdce0e8),
		Border: rgb(0xbcc0cc), Focus: rgb(0xfe640b), Accent: rgb(0x1e66f5),
		Text: rgb(0x4c4f69), Subtext: rgb(0x5c5f77), Muted: rgb(0x8c8fa1),
		Green: rgb(0x40a02b), Yellow: rgb(0xdf8e1d), Red: rgb(0xd20f39), Blue: rgb(0x1e66f5),
	},
	themeTokyoNight: {
		Name: themeTokyoNight,
		Bg:   rgb(0x1a1b26), Surface: rgb(0x24283b), SurfaceHi: rgb(0x2f3549),
		Border: rgb(0x3b4261), Focus: rgb(0xff9e64), Accent: rgb(0x7aa2f7),
		Text: rgb(0xc0caf5), Subtext: rgb(0xa9b1d6), Muted: rgb(0x565f89),
		Green: rgb(0x9ece6a), Yellow: rgb(0xe0af68), Red: rgb(0xf7768e), Blue: rgb(0x7aa2f7),
	},
	themeTokyoNightDay: {
		Name: themeTokyoNightDay,
		Bg:   rgb(0xe1e2e7), Surface: rgb(0xd5d6db), SurfaceHi: rgb(0xc8c9ce),
		Border: rgb(0xa8aecb), Focus: rgb(0xb15c00), Accent: rgb(0x2e7de9),
		Text: rgb(0x3760bf), Subtext: rgb(0x6172b0), Muted: rgb(0x848cb5),
		Green: rgb(0x587539), Yellow: rgb(0x8c6c3e), Red: rgb(0xf52a65), Blue: rgb(0x2e7de9),
	},
	themeDracula: {
		Name: themeDracula,
		Bg:   rgb(0x282a36), Surface: rgb(0x343746), SurfaceHi: rgb(0x44475a),
		Border: rgb(0x4f5266), Focus: rgb(0xffb86c), Accent: rgb(0xbd93f9),
		Text: rgb(0xf8f8f2), Subtext: rgb(0xd6d8e3), Muted: rgb(0x6272a4),
		Green: rgb(0x50fa7b), Yellow: rgb(0xf1fa8c), Red: rgb(0xff5555), Blue: rgb(0x8be9fd),
	},
	themeNord: {
		Name: themeNord,
		Bg:   rgb(0x2e3440), Surface: rgb(0x3b4252), SurfaceHi: rgb(0x434c5e),
		Border: rgb(0x4c566a), Focus: rgb(0xd08770), Accent: rgb(0x88c0d0),
		Text: rgb(0xeceff4), Subtext: rgb(0xd8dee9), Muted: rgb(0x616e88),
		Green: rgb(0xa3be8c), Yellow: rgb(0xebcb8b), Red: rgb(0xbf616a), Blue: rgb(0x81a1c1),
	},
	themeGruvbox: {
		Name: themeGruvbox,
		Bg:   rgb(0x282828), Surface: rgb(0x32302f), SurfaceHi: rgb(0x3c3836),
		Border: rgb(0x504945), Focus: rgb(0xfe8019), Accent: rgb(0x83a598),
		Text: rgb(0xebdbb2), Subtext: rgb(0xd5c4a1), Muted: rgb(0x928374),
		Green: rgb(0xb8bb26), Yellow: rgb(0xfabd2f), Red: rgb(0xfb4934), Blue: rgb(0x83a598),
	},
	themeGruvboxLight: {
		Name: themeGruvboxLight,
		Bg:   rgb(0xfbf1c7), Surface: rgb(0xf2e5bc), SurfaceHi: rgb(0xebdbb2),
		Border: rgb(0xd5c4a1), Focus: rgb(0xaf3a03), Accent: rgb(0x076678),
		Text: rgb(0x3c3836), Subtext: rgb(0x504945), Muted: rgb(0x7c6f64),
		Green: rgb(0x79740e), Yellow: rgb(0xb57614), Red: rgb(0x9d0006), Blue: rgb(0x076678),
	},
	themeOneDark: {
		Name: themeOneDark,
		Bg:   rgb(0x282c34), Surface: rgb(0x2c313c), SurfaceHi: rgb(0x3e4451),
		Border: rgb(0x4b5263), Focus: rgb(0xd19a66), Accent: rgb(0x61afef),
		Text: rgb(0xabb2bf), Subtext: rgb(0x9da5b4), Muted: rgb(0x5c6370),
		Green: rgb(0x98c379), Yellow: rgb(0xe5c07b), Red: rgb(0xe06c75), Blue: rgb(0x61afef),
	},
	themeSolarized: {
		Name: themeSolarized,
		Bg:   rgb(0x002b36), Surface: rgb(0x073642), SurfaceHi: rgb(0x0b4351),
		Border: rgb(0x586e75), Focus: rgb(0xcb4b16), Accent: rgb(0x268bd2),
		Text: rgb(0xeee8d5), Subtext: rgb(0x93a1a1), Muted: rgb(0x657b83),
		Green: rgb(0x859900), Yellow: rgb(0xb58900), Red: rgb(0xdc322f), Blue: rgb(0x268bd2),
	},
	themeCatppuccin: {
		Name: themeCatppuccin,
		Bg:   rgb(0x1e1e2e), Surface: rgb(0x181825), SurfaceHi: rgb(0x313244),
		Border: rgb(0x45475a), Focus: rgb(0xfab387), Accent: rgb(0x89b4fa),
		Text: rgb(0xcdd6f4), Subtext: rgb(0xbac2de), Muted: rgb(0x6c7086),
		Green: rgb(0xa6e3a1), Yellow: rgb(0xf9e2af), Red: rgb(0xf38ba8), Blue: rgb(0x89b4fa),
	},
}

// BuiltinThemes returns the canonical list of supported theme slugs.
func BuiltinThemes() []string {
	out := make([]string, len(builtinThemeOrder))
	copy(out, builtinThemeOrder)
	return out
}

// ResolvePalette maps a theme slug to a fully populated ship.Palette.
// "auto" and "default" resolve the live Omarchy palette when available, falling
// back to "catppuccin". "omarchy" also falls back cleanly to "catppuccin" when
// Omarchy is not installed.
func ResolvePalette(theme string) (ship.Palette, error) {
	slug := normalizeThemeSlug(theme)
	switch slug {
	case "", themeAuto, themeDefault, themeOmarchy:
		if pal, _, ok := LoadOmarchyPalette(); ok {
			return ensurePaletteComplete(&pal), nil
		}
		return builtinPalette(themeCatppuccin), nil
	default:
		if pal, ok := lookupBuiltinPalette(slug); ok {
			return ensurePaletteComplete(&pal), nil
		}
		return ship.Palette{}, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      "toml.ResolvePalette",
			Message: fmt.Sprintf("unknown theme %q", theme),
			Hint:    "choose one of: " + strings.Join(builtinThemeOrder, ", "),
		}
	}
}

func normalizeThemeSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.ReplaceAll(s, "-", "_")
}

func lookupBuiltinPalette(slug string) (ship.Palette, bool) {
	p, ok := builtinPaletteTable[slug]
	if !ok {
		return ship.Palette{}, false
	}
	return ensurePaletteComplete(&p), true
}

func builtinPalette(slug string) ship.Palette {
	if p, ok := builtinPaletteTable[slug]; ok {
		return ensurePaletteComplete(&p)
	}
	fb := builtinPaletteTable[themeCatppuccin]
	return ensurePaletteComplete(&fb)
}

func rgb(hex uint32) color.RGBA {
	return color.RGBA{
		R: uint8((hex >> 16) & 0xff),
		G: uint8((hex >> 8) & 0xff),
		B: uint8(hex & 0xff),
		A: 0xff,
	}
}

func parseHexColor(s string) (color.RGBA, bool) {
	raw := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(raw) == 3 {
		r, g, b := raw[0], raw[1], raw[2]
		raw = string([]byte{r, r, g, g, b, b})
	}
	if len(raw) != 6 {
		return color.RGBA{}, false
	}
	val, err := strconv.ParseUint(raw, 16, 32)
	if err != nil {
		return color.RGBA{}, false
	}
	return rgb(uint32(val)), true
}

func luminance(c color.Color) float64 {
	if c == nil {
		return 0
	}
	r, g, b, _ := c.RGBA()
	rf := float64(r >> 8)
	gf := float64(g >> 8)
	bf := float64(b >> 8)
	return 0.2126*rf + 0.7152*gf + 0.0722*bf
}

func contrastInk(bg color.Color) color.RGBA {
	if luminance(bg) >= 130 {
		return rgb(0x11111b)
	}
	return rgb(0xf8f8f2)
}

func ensurePaletteComplete(p *ship.Palette) ship.Palette {
	out := *p
	if out.Bg == nil {
		out.Bg = color.RGBA{R: 0x1e, G: 0x1e, B: 0x2e, A: 0xff}
	}
	if out.Surface == nil {
		out.Surface = out.Bg
	}
	if out.SurfaceHi == nil {
		out.SurfaceHi = out.Surface
	}
	if out.Border == nil {
		out.Border = rgb(0x45475a)
	}
	if out.Accent == nil {
		out.Accent = rgb(0x89b4fa)
	}
	if out.Focus == nil {
		out.Focus = rgb(0xfab387)
	}
	if out.AccentFg == nil {
		out.AccentFg = contrastInk(out.Accent)
	}
	if out.Text == nil {
		out.Text = rgb(0xcdd6f4)
	}
	if out.Subtext == nil {
		out.Subtext = out.Text
	}
	if out.Muted == nil {
		out.Muted = rgb(0x6c7086)
	}
	if out.Green == nil {
		out.Green = rgb(0xa6e3a1)
	}
	if out.Yellow == nil {
		out.Yellow = rgb(0xf9e2af)
	}
	if out.Red == nil {
		out.Red = rgb(0xf38ba8)
	}
	if out.Blue == nil {
		out.Blue = out.Accent
	}
	return out
}
