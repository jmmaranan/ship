package toml

import (
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	btoml "github.com/BurntSushi/toml"

	"github.com/jmmaranan/ship"
)

// OmarchySignature returns a lightweight string fingerprint reflecting the active
// Omarchy theme file location, theme.generation, theme.name, and colors.toml stat.
func OmarchySignature() string {
	colorsPath, namePath, genPath := omarchyPaths()
	if colorsPath == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(colorsPath)
	b.WriteByte('|')
	b.WriteString(fileStatSig(colorsPath))
	b.WriteByte('|')
	b.WriteString(readTrimmedFile(genPath))
	b.WriteByte('|')
	b.WriteString(readTrimmedFile(namePath))
	return b.String()
}

// LoadOmarchyPalette probes XDG state and config directories for the active
// Omarchy theme colors.toml file and returns the resolved Palette and theme name.
func LoadOmarchyPalette() (pal ship.Palette, sourceTheme string, ok bool) {
	colorsPath, namePath, _ := omarchyPaths()
	if colorsPath == "" {
		return ship.Palette{}, "", false
	}
	name := readTrimmedFile(namePath)
	p, loaded := LoadOmarchyPaletteFrom(colorsPath, name)
	if !loaded {
		return ship.Palette{}, "", false
	}
	return p, name, true
}

// LoadOmarchyPaletteFrom decodes an Omarchy colors.toml file at colorsPath,
// mapping modern semantic keys and legacy color0..color15 fallbacks onto ship.Palette.
func LoadOmarchyPaletteFrom(colorsPath, themeName string) (ship.Palette, bool) {
	if strings.TrimSpace(colorsPath) == "" {
		return ship.Palette{}, false
	}
	raw, err := os.ReadFile(colorsPath) //nolint:gosec // G304: explicit or XDG Omarchy colors.toml path
	if err != nil {
		return ship.Palette{}, false
	}
	var kv map[string]string
	if _, err := btoml.Decode(string(raw), &kv); err != nil || len(kv) == 0 {
		return ship.Palette{}, false
	}

	isLight := detectOmarchyLight(kv)
	base := builtinPalette(themeCatppuccin)
	if isLight {
		base = builtinPalette(themeCatppuccinLatte)
	}
	pal := base
	if themeName != "" {
		pal.Name = "omarchy:" + themeName
	} else {
		pal.Name = themeOmarchy
	}

	applyOmarchyColors(&pal, kv)
	pal.AccentFg = contrastInk(pal.Accent)
	return ensurePaletteComplete(&pal), true
}

func omarchyPaths() (colorsPath, namePath, genPath string) {
	candidates := omarchyThemeDirs()
	for _, dir := range candidates {
		cp := filepath.Join(dir, "colors.toml")
		if info, err := os.Stat(cp); err == nil && !info.IsDir() {
			return cp, filepath.Join(dir, "theme.name"), filepath.Join(dir, "theme.generation")
		}
	}
	return "", "", ""
}

func omarchyThemeDirs() []string {
	var dirs []string
	home, _ := os.UserHomeDir()
	state := strings.TrimSpace(os.Getenv("XDG_STATE_HOME"))
	if state == "" && home != "" {
		state = filepath.Join(home, ".local", "state")
	}
	if state != "" {
		dirs = append(dirs, filepath.Join(state, "omarchy", "current", "theme"))
	}
	cfg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if cfg == "" && home != "" {
		cfg = filepath.Join(home, ".config")
	}
	if cfg != "" {
		dirs = append(dirs, filepath.Join(cfg, "omarchy", "current", "theme"))
	}
	return dirs
}

func detectOmarchyLight(kv map[string]string) bool {
	if mode := strings.ToLower(strings.TrimSpace(kv["mode"])); mode == "light" {
		return true
	} else if mode == "dark" {
		return false
	}
	if bg, ok := firstHex(kv, "background", "color0"); ok {
		return luminance(bg) >= 135
	}
	return false
}

func applyOmarchyColors(pal *ship.Palette, kv map[string]string) {
	if c, ok := firstHex(kv, "background", "color0"); ok {
		pal.Bg = c
	}
	if c, ok := firstHex(kv, "dark_background", "surface", "color0", "background"); ok {
		pal.Surface = c
	}
	if c, ok := firstHex(kv, "lighter_background", "selection_background", "selection", "color8"); ok {
		pal.SurfaceHi = c
	}
	if c, ok := firstHex(kv, "muted", "color8"); ok {
		pal.Muted = c
		pal.Border = c
	}
	if c, ok := firstHex(kv, "foreground", "color7"); ok {
		pal.Text = c
	}
	if c, ok := firstHex(kv, "bright_foreground", "foreground", "color15", "color7"); ok {
		pal.Subtext = c
	}
	if c, ok := firstHex(kv, "green", "color2", "color10"); ok {
		pal.Green = c
	}
	if c, ok := firstHex(kv, "yellow", "color3", "color11"); ok {
		pal.Yellow = c
	}
	if c, ok := firstHex(kv, "red", "color1", "color9"); ok {
		pal.Red = c
	}
	if c, ok := firstHex(kv, "blue", "color4", "color12"); ok {
		pal.Blue = c
	}
	if c, ok := firstHex(kv, "accent", "blue", "cyan", "color4", "color6", "color12"); ok {
		pal.Accent = c
	}
	pal.Focus = pickDistinctFocus(kv, pal.Accent, pal.Focus)
}

func pickDistinctFocus(kv map[string]string, accent, fallback color.Color) color.Color {
	candidates := []string{"orange", "color11", "magenta", "color5", "color13", "red", "color1", "yellow", "color3"}
	for _, k := range candidates {
		if c, ok := firstHex(kv, k); ok && !sameColor(c, accent) {
			return c
		}
	}
	if fallback != nil && !sameColor(fallback, accent) {
		return fallback
	}
	return rgb(0xfab387)
}

func sameColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == b
	}
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

func firstHex(kv map[string]string, keys ...string) (color.RGBA, bool) {
	for _, k := range keys {
		if v, ok := kv[k]; ok {
			if c, valid := parseHexColor(v); valid {
				return c, true
			}
		}
	}
	return color.RGBA{}, false
}

func readTrimmedFile(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // G304: Omarchy theme metadata file
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func fileStatSig(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "missing"
	}
	var b strings.Builder
	b.WriteString(strconv.FormatInt(info.Size(), 10))
	b.WriteByte(':')
	b.WriteString(strconv.FormatInt(info.ModTime().UnixNano(), 10))
	return b.String()
}
