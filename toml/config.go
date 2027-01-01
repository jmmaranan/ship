// Package toml loads, validates, encodes, persists, and watches ship TOML
// configuration and Omarchy desktop color palettes.
package toml

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	btoml "github.com/BurntSushi/toml"

	"github.com/jmmaranan/ship"
)

const (
	opDecode = "toml.Decode"
	opSave   = "toml.Save"
	valNone  = "none"

	minSidebarWidth    = 18
	maxSidebarWidth    = 60
	minDrawerWidth     = 20
	maxDrawerWidth     = 56
	minToastDurationMs = 1000
	maxToastDurationMs = 15000
	minScrollbackLines = 100
	maxScrollbackLines = 100000
)

type rawKeybind struct {
	Key    string            `toml:"key"`
	Action string            `toml:"action"`
	Args   map[string]string `toml:"args,omitempty"`
}

type rawConfig struct {
	PrefixKey        *string      `toml:"prefix_key,omitempty"`
	Theme            *string      `toml:"theme,omitempty"`
	SidebarVisible   *bool        `toml:"sidebar_visible,omitempty"`
	SidebarWidth     *int         `toml:"sidebar_width,omitempty"`
	Mouse            *bool        `toml:"mouse,omitempty"`
	AnimateSpinner   *bool        `toml:"animate_spinner,omitempty"`
	DimInactivePanes *bool        `toml:"dim_inactive_panes,omitempty"`
	KittyGraphics    *bool        `toml:"kitty_graphics,omitempty"`
	ScrollbackLines  *int         `toml:"scrollback_lines,omitempty"`
	IconStyle        *string      `toml:"icon_style,omitempty"`
	PillStyle        *string      `toml:"pill_style,omitempty"`
	LayoutMode       *string      `toml:"layout_mode,omitempty"`
	StatusBar        *bool        `toml:"status_bar,omitempty"`
	ConfirmClose     *string      `toml:"confirm_close,omitempty"`
	Notifications    *string      `toml:"notifications,omitempty"`
	BellOnAlert      *bool        `toml:"bell_on_alert,omitempty"`
	BorderStyle      *string      `toml:"border_style,omitempty"`
	FocusColor       *string      `toml:"focus_color,omitempty"`
	ShowTabBar       *bool        `toml:"show_tab_bar,omitempty"`
	ToastDurationMs  *int         `toml:"toast_duration_ms,omitempty"`
	KeepTerminals    *bool        `toml:"keep_terminals,omitempty"`
	DrawerWidth      *int         `toml:"drawer_width,omitempty"`
	Keybinds         []rawKeybind `toml:"keybinds,omitempty"`
}

type encodeConfig struct {
	PrefixKey        string       `toml:"prefix_key"`
	Theme            string       `toml:"theme"`
	SidebarVisible   bool         `toml:"sidebar_visible"`
	SidebarWidth     int          `toml:"sidebar_width"`
	Mouse            bool         `toml:"mouse"`
	AnimateSpinner   bool         `toml:"animate_spinner"`
	DimInactivePanes bool         `toml:"dim_inactive_panes"`
	KittyGraphics    bool         `toml:"kitty_graphics"`
	ScrollbackLines  int          `toml:"scrollback_lines"`
	IconStyle        string       `toml:"icon_style"`
	PillStyle        string       `toml:"pill_style"`
	LayoutMode       string       `toml:"layout_mode"`
	StatusBar        bool         `toml:"status_bar"`
	ConfirmClose     string       `toml:"confirm_close,omitempty"`
	Notifications    string       `toml:"notifications,omitempty"`
	BellOnAlert      bool         `toml:"bell_on_alert,omitempty"`
	BorderStyle      string       `toml:"border_style,omitempty"`
	FocusColor       string       `toml:"focus_color,omitempty"`
	ShowTabBar       bool         `toml:"show_tab_bar"`
	ToastDurationMs  int          `toml:"toast_duration_ms,omitempty"`
	KeepTerminals    bool         `toml:"keep_terminals,omitempty"`
	DrawerWidth      int          `toml:"drawer_width,omitempty"`
	Keybinds         []rawKeybind `toml:"keybinds,omitempty"`
}

// DefaultPath returns $XDG_CONFIG_HOME/ship/config.toml (or ~/.config/ship/config.toml).
func DefaultPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "ship", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", &ship.Error{
			Kind:    ship.ErrIO,
			Op:      "toml.DefaultPath",
			Message: "resolve home directory",
			Err:     err,
		}
	}
	return filepath.Join(home, ".config", "ship", "config.toml"), nil
}

// Load reads path (returning ship.DefaultConfig() with DefaultKeybinds() when
// path does not exist), validates all fields and keybindings, and wraps syntax,
// unknown-key, or validation errors as *ship.Error{Kind: ship.ErrInvalid}.
func Load(path string) (ship.Config, error) {
	if strings.TrimSpace(path) == "" {
		return ship.Config{}, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      "toml.Load",
			Message: "config path is empty",
		}
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: user-supplied config file path
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultConfigWithKeybinds(), nil
		}
		return ship.Config{}, &ship.Error{
			Kind:    ship.ErrIO,
			Op:      "toml.Load",
			Message: "read config file",
			Hint:    path,
			Err:     err,
		}
	}
	return Decode(data)
}

// Decode parses TOML bytes onto ship.DefaultConfig() + DefaultKeybinds().
func Decode(data []byte) (ship.Config, error) {
	var raw rawConfig
	meta, err := btoml.Decode(string(data), &raw)
	if err != nil {
		return ship.Config{}, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("parse TOML: %v", err),
			Hint:    "check ~/.config/ship/config.toml syntax",
			Err:     err,
		}
	}
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		names := make([]string, len(undecoded))
		for i, k := range undecoded {
			names[i] = k.String()
		}
		return ship.Config{}, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("unknown config key(s): %s", strings.Join(names, ", ")),
			Hint:    "remove unsupported keys or check spelling against ship documentation",
		}
	}

	cfg := defaultConfigWithKeybinds()
	applyRawScalars(&cfg, &raw)
	if err := validateConfigFields(&cfg); err != nil { //nolint:govet // intentional err check inside tight scope
		return ship.Config{}, err
	}
	merged, err := mergeKeybinds(cfg.Keybinds, raw.Keybinds)
	if err != nil {
		return ship.Config{}, err
	}
	cfg.Keybinds = merged
	return cfg, nil
}

// Encode serializes cfg to canonical TOML bytes.
//
//nolint:gocritic // hugeParam: signature fixed by 005-tui-shell spec
func Encode(cfg ship.Config) ([]byte, error) {
	if err := validateConfigFields(&cfg); err != nil {
		return nil, err
	}
	enc := encodeConfig{
		PrefixKey:        cfg.PrefixKey,
		Theme:            cfg.Theme,
		SidebarVisible:   cfg.SidebarVisible,
		SidebarWidth:     cfg.SidebarWidth,
		Mouse:            cfg.Mouse,
		AnimateSpinner:   cfg.AnimateSpinner,
		DimInactivePanes: cfg.DimInactivePanes,
		KittyGraphics:    cfg.KittyGraphics,
		ScrollbackLines:  cfg.ScrollbackLines,
		IconStyle:        cfg.IconStyle,
		PillStyle:        cfg.PillStyle,
		LayoutMode:       cfg.LayoutMode,
		StatusBar:        cfg.StatusBar,
		ConfirmClose:     cfg.ConfirmClose,
		Notifications:    cfg.Notifications,
		BellOnAlert:      cfg.BellOnAlert,
		BorderStyle:      cfg.BorderStyle,
		FocusColor:       cfg.FocusColor,
		ShowTabBar:       cfg.ShowTabBar,
		ToastDurationMs:  cfg.ToastDurationMs,
		KeepTerminals:    cfg.KeepTerminals,
		DrawerWidth:      cfg.DrawerWidth,
		Keybinds:         make([]rawKeybind, 0, len(cfg.Keybinds)),
	}
	for _, kb := range cfg.Keybinds {
		norm, _, err := NormalizeKeySpec(kb.Key)
		if err != nil {
			return nil, err
		}
		act := strings.TrimSpace(kb.Action)
		if act != "" && act != valNone && !ValidateAction(act) {
			return nil, &ship.Error{
				Kind:    ship.ErrInvalid,
				Op:      "toml.Encode",
				Message: fmt.Sprintf("unknown keybind action %q for %q", act, norm),
			}
		}
		enc.Keybinds = append(enc.Keybinds, rawKeybind{
			Key:    norm,
			Action: act,
			Args:   maps.Clone(kb.Args),
		})
	}
	var buf bytes.Buffer
	if err := btoml.NewEncoder(&buf).Encode(enc); err != nil {
		return nil, &ship.Error{
			Kind:    ship.ErrIO,
			Op:      "toml.Encode",
			Message: "encode TOML",
			Err:     err,
		}
	}
	return buf.Bytes(), nil
}

// Save persists cfg atomically to path using a 0700 parent directory and 0600 temp file.
//
//nolint:gocritic // hugeParam: signature fixed by 005-tui-shell spec
func Save(path string, cfg ship.Config) error {
	if strings.TrimSpace(path) == "" {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opSave,
			Message: "config path is empty",
		}
	}
	data, err := Encode(cfg)
	if err != nil {
		return err
	}
	target := resolveSaveTarget(path)
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return &ship.Error{
			Kind:    ship.ErrIO,
			Op:      opSave,
			Message: "create config directory",
			Hint:    dir,
			Err:     err,
		}
	}
	return writeFileAtomic(dir, target, data)
}

func resolveSaveTarget(path string) string {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return path
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved == "" {
		return path
	}
	return resolved
}

func writeFileAtomic(dir, path string, data []byte) error {
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return &ship.Error{
			Kind:    ship.ErrIO,
			Op:      opSave,
			Message: "create temp file",
			Err:     err,
		}
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return &ship.Error{Kind: ship.ErrIO, Op: opSave, Message: "chmod temp file", Err: err}
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return &ship.Error{Kind: ship.ErrIO, Op: opSave, Message: "write temp file", Err: err}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return &ship.Error{Kind: ship.ErrIO, Op: opSave, Message: "sync temp file", Err: err}
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return &ship.Error{Kind: ship.ErrIO, Op: opSave, Message: "close temp file", Err: err}
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return &ship.Error{Kind: ship.ErrIO, Op: opSave, Message: "rename temp file", Err: err}
	}
	return nil
}

func defaultConfigWithKeybinds() ship.Config {
	cfg := ship.DefaultConfig()
	cfg.Keybinds = DefaultKeybinds()
	return cfg
}

func applyRawScalars(cfg *ship.Config, raw *rawConfig) {
	if raw.PrefixKey != nil {
		cfg.PrefixKey = *raw.PrefixKey
	}
	if raw.Theme != nil {
		cfg.Theme = *raw.Theme
	}
	if raw.SidebarVisible != nil {
		cfg.SidebarVisible = *raw.SidebarVisible
	}
	if raw.SidebarWidth != nil {
		cfg.SidebarWidth = *raw.SidebarWidth
	}
	if raw.Mouse != nil {
		cfg.Mouse = *raw.Mouse
	}
	if raw.AnimateSpinner != nil {
		cfg.AnimateSpinner = *raw.AnimateSpinner
	}
	if raw.DimInactivePanes != nil {
		cfg.DimInactivePanes = *raw.DimInactivePanes
	}
	if raw.KittyGraphics != nil {
		cfg.KittyGraphics = *raw.KittyGraphics
	}
	if raw.ScrollbackLines != nil {
		cfg.ScrollbackLines = *raw.ScrollbackLines
	}
	if raw.IconStyle != nil {
		cfg.IconStyle = *raw.IconStyle
	}
	if raw.PillStyle != nil {
		cfg.PillStyle = *raw.PillStyle
	}
	if raw.LayoutMode != nil {
		cfg.LayoutMode = *raw.LayoutMode
	}
	if raw.StatusBar != nil {
		cfg.StatusBar = *raw.StatusBar
	}
	applyRawBehaviorScalars(cfg, raw)
}

func applyRawBehaviorScalars(cfg *ship.Config, raw *rawConfig) {
	if raw.ConfirmClose != nil {
		cfg.ConfirmClose = *raw.ConfirmClose
	}
	if raw.Notifications != nil {
		cfg.Notifications = *raw.Notifications
	}
	if raw.BellOnAlert != nil {
		cfg.BellOnAlert = *raw.BellOnAlert
	}
	if raw.BorderStyle != nil {
		cfg.BorderStyle = *raw.BorderStyle
	}
	if raw.FocusColor != nil {
		cfg.FocusColor = *raw.FocusColor
	}
	if raw.ShowTabBar != nil {
		cfg.ShowTabBar = *raw.ShowTabBar
	}
	if raw.ToastDurationMs != nil {
		cfg.ToastDurationMs = *raw.ToastDurationMs
	}
	if raw.KeepTerminals != nil {
		cfg.KeepTerminals = *raw.KeepTerminals
	}
	if raw.DrawerWidth != nil {
		cfg.DrawerWidth = *raw.DrawerWidth
	}
}

func validateConfigFields(cfg *ship.Config) error {
	if cfg.PrefixKey == "" {
		cfg.PrefixKey = ship.DefaultConfig().PrefixKey
	}
	normPrefix, withPrefix, err := NormalizeKeySpec(cfg.PrefixKey)
	if err != nil {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("invalid prefix_key %q: %v", cfg.PrefixKey, err),
			Hint:    "use a key chord such as \"ctrl+b\" or \"ctrl+space\" without prefix+",
		}
	}
	if withPrefix {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("prefix_key %q must not include prefix+", cfg.PrefixKey),
			Hint:    "set prefix_key to a bare chord such as \"ctrl+b\"",
		}
	}
	cfg.PrefixKey = normPrefix

	if strings.TrimSpace(cfg.Theme) == "" {
		cfg.Theme = ship.DefaultConfig().Theme
	}
	if _, err := ResolvePalette(cfg.Theme); err != nil {
		return err
	}
	cfg.SidebarWidth = max(minSidebarWidth, min(maxSidebarWidth, cfg.SidebarWidth))
	cfg.ScrollbackLines = max(minScrollbackLines, min(maxScrollbackLines, cfg.ScrollbackLines))
	if cfg.DrawerWidth <= 0 {
		cfg.DrawerWidth = ship.DefaultConfig().DrawerWidth
	}
	cfg.DrawerWidth = max(minDrawerWidth, min(maxDrawerWidth, cfg.DrawerWidth))
	if cfg.ToastDurationMs <= 0 {
		cfg.ToastDurationMs = ship.DefaultConfig().ToastDurationMs
	}
	cfg.ToastDurationMs = max(minToastDurationMs, min(maxToastDurationMs, cfg.ToastDurationMs))
	if err := validateVisualFields(cfg); err != nil {
		return err
	}
	if err := validateStyleOverrides(cfg); err != nil {
		return err
	}
	return validateBehaviorFields(cfg)
}

func validateStyleOverrides(cfg *ship.Config) error {
	bs := strings.ToLower(strings.TrimSpace(cfg.BorderStyle))
	if bs == "" {
		bs = "rounded"
	}
	switch bs {
	case "rounded", "square", valNone:
		cfg.BorderStyle = bs
	default:
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("invalid border_style %q", cfg.BorderStyle),
			Hint:    `use "rounded", "square", or "none"`,
		}
	}

	fc := strings.ToLower(strings.TrimSpace(cfg.FocusColor))
	if fc == "" {
		fc = "theme"
	}
	if !isValidFocusColor(fc) {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("invalid focus_color %q", cfg.FocusColor),
			Hint:    `use "theme", "accent", peach/coral/amber/ember/rose/lavender/sage/sky, or "#rrggbb"`,
		}
	}
	cfg.FocusColor = fc
	return nil
}

func isValidFocusColor(fc string) bool {
	switch fc {
	case "theme", "accent", "peach", "coral", "amber", "ember", "rose", "lavender", "sage", "sky":
		return true
	}
	if len(fc) != 7 || fc[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := fc[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !isHex {
			return false
		}
	}
	return true
}

func validateBehaviorFields(cfg *ship.Config) error {
	cc := strings.ToLower(strings.TrimSpace(cfg.ConfirmClose))
	if cc == "" {
		cc = "smart"
	}
	switch cc {
	case "smart", "always", "never":
		cfg.ConfirmClose = cc
	default:
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("invalid confirm_close %q", cfg.ConfirmClose),
			Hint:    `use "smart", "always", or "never"`,
		}
	}

	nf := strings.ToLower(strings.TrimSpace(cfg.Notifications))
	if nf == "" {
		nf = themeAuto
	}
	switch nf {
	case themeAuto, "osc", "desktop", "off":
		cfg.Notifications = nf
	default:
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("invalid notifications %q", cfg.Notifications),
			Hint:    `use "auto", "osc", "desktop", or "off"`,
		}
	}
	return nil
}

func validateVisualFields(cfg *ship.Config) error {
	iconStyle := strings.ToLower(strings.TrimSpace(cfg.IconStyle))
	if iconStyle == "" {
		iconStyle = "unicode"
	}
	switch iconStyle {
	case "unicode", "nerd", "off":
		cfg.IconStyle = iconStyle
	default:
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("invalid icon_style %q", cfg.IconStyle),
			Hint:    `use "unicode", "nerd", or "off"`,
		}
	}

	pillStyle := strings.ToLower(strings.TrimSpace(cfg.PillStyle))
	if pillStyle == "" {
		pillStyle = "tonal"
	}
	switch pillStyle {
	case "tonal", "nerd", "plain":
		cfg.PillStyle = pillStyle
	default:
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("invalid pill_style %q", cfg.PillStyle),
			Hint:    `use "tonal", "nerd", or "plain"`,
		}
	}

	layoutMode := strings.ToLower(strings.TrimSpace(cfg.LayoutMode))
	if layoutMode == "" {
		layoutMode = "auto"
	}
	switch layoutMode {
	case "auto", "desktop", "mobile":
		cfg.LayoutMode = layoutMode
	default:
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opDecode,
			Message: fmt.Sprintf("invalid layout_mode %q", cfg.LayoutMode),
			Hint:    `use "auto", "desktop", or "mobile"`,
		}
	}
	return nil
}

func mergeKeybinds(base []ship.Keybind, overrides []rawKeybind) ([]ship.Keybind, error) {
	out := make([]ship.Keybind, len(base))
	index := make(map[string]int, len(base))
	for i, kb := range base {
		kb.Args = maps.Clone(kb.Args)
		out[i] = kb
		index[kb.Key] = i
	}
	for _, ov := range overrides {
		norm, _, err := NormalizeKeySpec(ov.Key)
		if err != nil {
			return nil, err
		}
		act := strings.TrimSpace(ov.Action)
		if act == "" || act == valNone {
			if idx, ok := index[norm]; ok {
				out[idx].Action = ""
			}
			continue
		}
		if !ValidateAction(act) {
			return nil, &ship.Error{
				Kind:    ship.ErrInvalid,
				Op:      opDecode,
				Message: fmt.Sprintf("unknown keybind action %q for %q", act, norm),
				Hint:    "check valid ship action names",
			}
		}
		kb := ship.Keybind{Key: norm, Action: act, Args: maps.Clone(ov.Args)}
		if idx, ok := index[norm]; ok {
			out[idx] = kb
		} else {
			index[norm] = len(out)
			out = append(out, kb)
		}
	}
	filtered := make([]ship.Keybind, 0, len(out))
	for _, kb := range out {
		if kb.Action != "" {
			filtered = append(filtered, kb)
		}
	}
	return filtered, nil
}
