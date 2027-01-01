package toml

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jmmaranan/ship"
)

const (
	actSplitRight = "split_right"
	actSplitDown  = "split_down"
	actStackNext  = "stack_next"
	actFocusLeft  = "focus_left"
	actFocusDown  = "focus_down"
	actFocusUp    = "focus_up"
	actFocusRight = "focus_right"

	keyEsc       = "esc"
	keyEnter     = "enter"
	keyTab       = "tab"
	keyBackspace = "backspace"
	keyDelete    = "delete"
	keyInsert    = "insert"
	keyPgUp      = "pgup"
	keyPgDown    = "pgdn"
)

var validActions = map[string]struct{}{
	// Session & chrome
	"detach":             {},
	"reload_config":      {},
	"toggle_sidebar":     {},
	"focus_sidebar":      {},
	"toggle_drawer":      {},
	"toggle_drawer_zoom": {},
	"focus_drawer":       {},
	"toggle_spaces":      {},
	"toggle_herd":        {},
	"toggle_files":       {},
	"toggle_changes":     {},
	"set_layout_mode":    {},
	"jump_attention":     {},
	"toast":              {},
	// Spaces & tabs
	"new_space":        {},
	"prev_space":       {},
	"next_space":       {},
	"select_space":     {},
	"delete_space":     {},
	"toggle_pin_space": {},
	"new_tab":          {},
	"next_tab":         {},
	"prev_tab":         {},
	"select_tab":       {},
	"close_tab":        {},
	// Panes & i3 tree
	actSplitRight:    {},
	actSplitDown:     {},
	"stack_pane":     {},
	"unstack_pane":   {},
	actStackNext:     {},
	"stack_prev":     {},
	actFocusLeft:     {},
	actFocusDown:     {},
	actFocusUp:       {},
	actFocusRight:    {},
	"focus_terminal": {},
	"swap_left":      {},
	"swap_down":      {},
	"swap_up":        {},
	"swap_right":     {},
	"toggle_zoom":    {},
	"equalize_panes": {},
	"resize_mode":    {},
	"close_pane":     {},
	"scroll_mode":    {},
	// Triage labels
	"toggle_pin": {},
	"mark_seen":  {},
	// Reserved 006-modals-and-board actions
	"command_palette":    {},
	"open_settings":      {},
	"open_launcher":      {},
	"open_machines":      {},
	"toggle_board":       {},
	"open_help":          {},
	"open_notifications": {},
	"open_errors":        {},
	"search_scrollback":  {},
	"rename_space":       {},
	"rename_tab":         {},
	"rename_pane":        {},
}

var keyAliases = map[string]string{
	"escape":     keyEsc,
	keyEsc:       keyEsc,
	"return":     keyEnter,
	keyEnter:     keyEnter,
	keyTab:       keyTab,
	"space":      "space",
	keyBackspace: keyBackspace,
	"bs":         keyBackspace,
	keyDelete:    keyDelete,
	"del":        keyDelete,
	keyInsert:    keyInsert,
	"ins":        keyInsert,
	"home":       "home",
	"end":        "end",
	"pageup":     keyPgUp,
	keyPgUp:      keyPgUp,
	"pagedown":   keyPgDown,
	keyPgDown:    keyPgDown,
	"left":       "left",
	"right":      "right",
	"up":         "up",
	"down":       "down",
	"minus":      "-",
	"plus":       "+",
}

// ValidateAction reports whether action is a recognized ship multiplexer action.
func ValidateAction(action string) bool {
	_, ok := validActions[strings.TrimSpace(action)]
	return ok
}

// ValidActions returns a sorted slice of all recognized multiplexer actions.
func ValidActions() []string {
	out := make([]string, 0, len(validActions))
	for a := range validActions {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

// DefaultKeybinds returns the canonical default multiplexer keybindings.
func DefaultKeybinds() []ship.Keybind {
	binds := []ship.Keybind{
		// Session & Chrome
		{Key: "prefix+q", Action: "detach"},
		{Key: "prefix+shift+r", Action: "reload_config"},
		{Key: "prefix+w", Action: "toggle_spaces"},
		{Key: "prefix+a", Action: "toggle_herd"},
		{Key: "prefix+e", Action: "toggle_drawer"},
		{Key: "prefix+f", Action: "toggle_files"},
		{Key: "prefix+d", Action: "toggle_changes"},
		{Key: "prefix+o", Action: "jump_attention"},
		// Spaces & Tabs
		{Key: "prefix+shift+n", Action: "new_space"},
		{Key: "prefix+(", Action: "prev_space"},
		{Key: "prefix+)", Action: "next_space"},
		{Key: "prefix+c", Action: "new_tab"},
		{Key: "prefix+n", Action: "next_tab"},
		{Key: "prefix+p", Action: "prev_tab"},
		{Key: "prefix+shift+x", Action: "close_tab"},
		// Panes & i3 Tree
		{Key: "prefix+v", Action: actSplitRight},
		{Key: "prefix+%", Action: actSplitRight},
		{Key: "prefix+-", Action: actSplitDown},
		{Key: "prefix+\"", Action: actSplitDown},
		{Key: "prefix+s", Action: "stack_pane"},
		{Key: "prefix+shift+s", Action: "unstack_pane"},
		{Key: "prefix+}", Action: actStackNext},
		{Key: "prefix+]", Action: actStackNext},
		{Key: "prefix+{", Action: "stack_prev"},
		{Key: "prefix+h", Action: actFocusLeft},
		{Key: "prefix+left", Action: actFocusLeft},
		{Key: "prefix+j", Action: actFocusDown},
		{Key: "prefix+down", Action: actFocusDown},
		{Key: "prefix+k", Action: actFocusUp},
		{Key: "prefix+up", Action: actFocusUp},
		{Key: "prefix+l", Action: actFocusRight},
		{Key: "prefix+right", Action: actFocusRight},
		{Key: "prefix+shift+h", Action: "swap_left"},
		{Key: "prefix+shift+j", Action: "swap_down"},
		{Key: "prefix+shift+k", Action: "swap_up"},
		{Key: "prefix+shift+l", Action: "swap_right"},
		{Key: "prefix+z", Action: "toggle_zoom"},
		{Key: "prefix+=", Action: "equalize_panes"},
		{Key: "prefix+r", Action: "resize_mode"},
		{Key: "prefix+x", Action: "close_pane"},
		{Key: "prefix+[", Action: "scroll_mode"},
		// Triage labels
		{Key: "prefix+*", Action: "toggle_pin"},
		{Key: "prefix+u", Action: "mark_seen"},
		// Reserved 006 actions
		{Key: "prefix+ctrl+p", Action: "command_palette"},
		{Key: "prefix+,", Action: "open_settings"},
		{Key: "prefix+t", Action: "open_launcher"},
		{Key: "prefix+m", Action: "open_machines"},
		{Key: "prefix+i", Action: "toggle_board"},
		{Key: "prefix+?", Action: "open_help"},
		{Key: "prefix+shift+o", Action: "open_notifications"},
		{Key: "prefix+shift+e", Action: "open_errors"},
		{Key: "prefix+/", Action: "search_scrollback"},
		{Key: "prefix+shift+w", Action: "rename_space"},
		{Key: "prefix+shift+t", Action: "rename_tab"},
		{Key: "prefix+shift+p", Action: "rename_pane"},
	}
	return appendTabSelectKeybinds(binds)
}

func appendTabSelectKeybinds(binds []ship.Keybind) []ship.Keybind {
	for i := 1; i <= 9; i++ {
		idx := strconv.Itoa(i)
		binds = append(binds, ship.Keybind{
			Key:    "prefix+" + idx,
			Action: "select_tab",
			Args:   map[string]string{"index": idx},
		})
	}
	return binds
}

type modState struct {
	ctrl  bool
	alt   bool
	shift bool
	super bool
}

// NormalizeKeySpec parses and canonicalizes a key chord specification.
// Optional leading "prefix+" is stripped and reported via withPrefix.
// Modifiers are ordered ctrl+alt+shift+super+<key>, aliases are canonicalized,
// and shifted ASCII letters ("prefix+R" / "prefix+shift+r") normalize identically.
func NormalizeKeySpec(spec string) (normalized string, withPrefix bool, err error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return "", false, invalidKeySpec(spec, "key specification is empty")
	}
	tokens, err := splitKeyTokens(trimmed)
	if err != nil {
		return "", false, invalidKeySpec(spec, err.Error())
	}
	var mods modState
	keyTok := tokens[len(tokens)-1]
	if err = applyModifiers(tokens[:len(tokens)-1], &mods, &withPrefix); err != nil {
		return "", false, invalidKeySpec(spec, err.Error())
	}

	canonKey, err := normalizeKeyToken(keyTok, &mods)
	if err != nil {
		return "", false, invalidKeySpec(spec, err.Error())
	}
	return formatNormalizedKey(withPrefix, mods, canonKey), withPrefix, nil
}

func applyModifiers(modToks []string, mods *modState, withPrefix *bool) error {
	for i, raw := range modToks {
		tok := strings.ToLower(strings.TrimSpace(raw))
		switch tok {
		case "prefix":
			if i != 0 || *withPrefix {
				return fmt.Errorf("prefix+ must appear only once at the start")
			}
			*withPrefix = true
		case "ctrl", "control":
			if mods.ctrl {
				return fmt.Errorf("duplicate ctrl modifier")
			}
			mods.ctrl = true
		case "alt", "meta", "opt":
			if mods.alt {
				return fmt.Errorf("duplicate alt modifier")
			}
			mods.alt = true
		case "shift":
			if mods.shift {
				return fmt.Errorf("duplicate shift modifier")
			}
			mods.shift = true
		case "super", "cmd", "win":
			if mods.super {
				return fmt.Errorf("duplicate super modifier")
			}
			mods.super = true
		default:
			return fmt.Errorf("unknown modifier %q", raw)
		}
	}
	return nil
}

func splitKeyTokens(s string) ([]string, error) {
	if s == "+" {
		return []string{"+"}, nil
	}
	var tokens []string
	cur := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '+' {
			continue
		}
		if i == cur {
			// Literal '+' at the end of a chord (e.g. "prefix++" or "ctrl++").
			if i == len(s)-1 {
				tokens = append(tokens, "+")
				return tokens, nil
			}
			return nil, fmt.Errorf("empty token in key chord")
		}
		tokens = append(tokens, s[cur:i])
		cur = i + 1
	}
	if cur >= len(s) {
		return nil, fmt.Errorf("trailing '+' in key chord")
	}
	tokens = append(tokens, s[cur:])
	return tokens, nil
}

func normalizeKeyToken(raw string, mods *modState) (string, error) {
	tok := strings.TrimSpace(raw)
	if tok == "" {
		return "", fmt.Errorf("key token is empty")
	}
	if utf8.RuneCountInString(tok) == 1 {
		r, _ := utf8.DecodeRuneInString(tok)
		if r >= 'A' && r <= 'Z' {
			mods.shift = true
			return string(unicode.ToLower(r)), nil
		}
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", fmt.Errorf("invalid key character %q", tok)
		}
		return tok, nil
	}
	low := strings.ToLower(tok)
	if low == "backtab" {
		mods.shift = true
		return "tab", nil
	}
	if alias, ok := keyAliases[low]; ok {
		return alias, nil
	}
	if isFunctionKey(low) {
		return low, nil
	}
	return "", fmt.Errorf("unknown key token %q", raw)
}

func isFunctionKey(low string) bool {
	if len(low) < 2 || len(low) > 3 || low[0] != 'f' {
		return false
	}
	n, err := strconv.Atoi(low[1:])
	return err == nil && n >= 1 && n <= 12
}

func formatNormalizedKey(withPrefix bool, mods modState, key string) string {
	var parts []string
	if withPrefix {
		parts = append(parts, "prefix")
	}
	if mods.ctrl {
		parts = append(parts, "ctrl")
	}
	if mods.alt {
		parts = append(parts, "alt")
	}
	if mods.shift {
		parts = append(parts, "shift")
	}
	if mods.super {
		parts = append(parts, "super")
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}

func invalidKeySpec(spec, reason string) error {
	return &ship.Error{
		Kind:    ship.ErrInvalid,
		Op:      "toml.NormalizeKeySpec",
		Message: fmt.Sprintf("invalid key %q: %s", spec, reason),
		Hint:    "use chords like \"prefix+v\", \"prefix+shift+r\", or \"ctrl+b\"",
	}
}
