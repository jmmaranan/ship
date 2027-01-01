package ship

import (
	"image/color"
	"maps"
)

// Palette defines semantic UI colors using stdlib image/color.Color.
type Palette struct {
	Name      string
	Bg        color.Color
	Surface   color.Color
	SurfaceHi color.Color
	Border    color.Color
	Focus     color.Color
	Accent    color.Color
	AccentFg  color.Color
	Text      color.Color
	Subtext   color.Color
	Muted     color.Color
	Green     color.Color
	Yellow    color.Color
	Red       color.Color
	Blue      color.Color
}

// Keybind maps a key chord to a ship action name and optional string arguments.
type Keybind struct {
	Key    string
	Action string
	Args   map[string]string
}

// Config holds decoded user preferences shared by TUI, VT, and TOML adapters.
type Config struct {
	PrefixKey        string
	Theme            string
	SidebarVisible   bool
	SidebarWidth     int
	Mouse            bool
	AnimateSpinner   bool
	DimInactivePanes bool
	KittyGraphics    bool
	ScrollbackLines  int
	IconStyle        string
	PillStyle        string
	LayoutMode       string
	StatusBar        bool
	ConfirmClose     string
	Notifications    string
	BellOnAlert      bool
	BorderStyle      string
	FocusColor       string
	ShowTabBar       bool
	ToastDurationMs  int
	KeepTerminals    bool
	DrawerWidth      int
	Keybinds         []Keybind
}

// DefaultConfig returns the baseline ship configuration.
func DefaultConfig() Config {
	return Config{
		PrefixKey:        "ctrl+b",
		Theme:            "default",
		SidebarVisible:   true,
		SidebarWidth:     28,
		Mouse:            true,
		AnimateSpinner:   true,
		DimInactivePanes: true,
		KittyGraphics:    true,
		ScrollbackLines:  10000,
		IconStyle:        "unicode",
		PillStyle:        "tonal",
		LayoutMode:       "auto",
		StatusBar:        true,
		ConfirmClose:     "smart",
		Notifications:    "auto",
		BellOnAlert:      false,
		BorderStyle:      "rounded",
		FocusColor:       "theme",
		ShowTabBar:       true,
		ToastDurationMs:  3000,
		KeepTerminals:    false,
		DrawerWidth:      28,
	}
}

// Clone returns a copy of Config with independent Keybinds slice and Args maps.
func (c *Config) Clone() Config {
	if c == nil {
		return Config{}
	}
	cp := *c
	if c.Keybinds != nil {
		cp.Keybinds = make([]Keybind, len(c.Keybinds))
		for i, kb := range c.Keybinds {
			kb.Args = maps.Clone(kb.Args)
			cp.Keybinds[i] = kb
		}
	}
	return cp
}
