package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type compiledKeymap struct {
	prefixKey string
	prefixed  map[string]ship.Keybind
	direct    map[string]ship.Keybind
}

func compileKeymap(prefixKey string, binds []ship.Keybind) *compiledKeymap {
	km := &compiledKeymap{
		prefixKey: normBindKey(prefixKey),
		prefixed:  make(map[string]ship.Keybind),
		direct:    make(map[string]ship.Keybind),
	}
	if km.prefixKey == "" {
		km.prefixKey = "ctrl+b"
	}
	for _, kb := range binds {
		if kb.Action == "" || kb.Action == actionNone {
			continue
		}
		raw := strings.TrimSpace(kb.Key)
		if len(raw) >= 7 && strings.EqualFold(raw[:7], "prefix+") {
			if k := normBindKey(raw[7:]); k != "" {
				km.prefixed[k] = kb
			}
		} else if k := normBindKey(raw); k != "" {
			km.direct[k] = kb
		}
	}
	return km
}

func normBindKey(spec string) string {
	s := strings.TrimSpace(spec)
	if s == "" {
		return ""
	}
	toks := splitBindTokens(s)
	if len(toks) == 0 {
		return ""
	}
	var ctrl, alt, shift, super bool
	for _, m := range toks[:len(toks)-1] {
		switch strings.ToLower(m) {
		case "ctrl", "control":
			ctrl = true
		case "alt", "meta", "opt":
			alt = true
		case "shift":
			shift = true
		case "super", "cmd", "win":
			super = true
		}
	}
	k, sh := normBindKeyToken(toks[len(toks)-1])
	if sh {
		shift = true
	}
	return formatChord(ctrl, alt, shift, super, k)
}

func splitBindTokens(s string) []string {
	if s == "+" {
		return []string{"+"}
	}
	var toks []string
	cur := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '+' {
			continue
		}
		if i == cur && i == len(s)-1 {
			toks = append(toks, "+")
			return toks
		}
		if i > cur {
			toks = append(toks, s[cur:i])
		}
		cur = i + 1
	}
	if cur < len(s) {
		toks = append(toks, s[cur:])
	}
	return toks
}

func normBindKeyToken(k string) (key string, shift bool) {
	if utf8.RuneCountInString(k) == 1 {
		r, _ := utf8.DecodeRuneInString(k)
		if r >= 'A' && r <= 'Z' {
			return string(unicode.ToLower(r)), true
		}
		return k, false
	}
	switch strings.ToLower(k) {
	case "escape":
		return "esc", false
	case "return":
		return keyNameEnter, false
	case "pageup":
		return "pgup", false
	case "pagedown":
		return "pgdn", false
	case "minus":
		return "-", false
	case "plus":
		return "+", false
	case "backtab":
		return hintLabelTab, true
	default:
		return strings.ToLower(k), false
	}
}

func formatChord(ctrl, alt, shift, super bool, name string) string {
	var parts []string
	if ctrl {
		parts = append(parts, "ctrl")
	}
	if alt {
		parts = append(parts, "alt")
	}
	if shift {
		parts = append(parts, "shift")
	}
	if super {
		parts = append(parts, "super")
	}
	parts = append(parts, name)
	return strings.Join(parts, "+")
}

func keyEventCandidates(ev uv.KeyPressEvent) []string {
	k := ev.Key()
	mods := k.Mod
	ctrl := mods.Contains(uv.ModCtrl)
	alt := mods.Contains(uv.ModAlt)
	shift := mods.Contains(uv.ModShift)
	super := mods.Contains(uv.ModSuper)

	var out []string
	add := func(c, a, sh, su bool, name string) {
		if name == "" {
			return
		}
		cand := formatChord(c, a, sh, su, name)
		for _, prev := range out {
			if prev == cand {
				return
			}
		}
		out = append(out, cand)
	}

	addTextAndShiftedCandidates(&add, &k, mods)

	name, shift := primaryKeyName(k.Code, shift)
	add(ctrl, alt, shift, super, name)
	if k.Code >= utf8.RuneSelf && k.BaseCode != 0 && k.BaseCode < utf8.RuneSelf && unicode.IsPrint(k.BaseCode) {
		add(ctrl, alt, shift, super, string(unicode.ToLower(k.BaseCode)))
	}
	return out
}

func addTextAndShiftedCandidates(add *func(bool, bool, bool, bool, string), k *uv.Key, mods uv.KeyMod) {
	singleText := k.Text != "" && utf8.RuneCountInString(k.Text) == 1
	textIsSym := false
	if singleText {
		tr, _ := utf8.DecodeRuneInString(k.Text)
		textIsSym = !unicode.IsLetter(tr)
	}
	if textIsSym {
		addTextRune(add, k.Text, mods)
	}
	if mods.Contains(uv.ModShift) && k.ShiftedCode != 0 && k.ShiftedCode < utf8.RuneSelf && k.ShiftedCode != k.BaseCode {
		addShiftedRune(add, k.ShiftedCode, mods.Contains(uv.ModCtrl), mods.Contains(uv.ModAlt), mods.Contains(uv.ModSuper))
	}
	if singleText && !textIsSym {
		addTextRune(add, k.Text, mods)
	}
}

func primaryKeyName(code rune, shift bool) (string, bool) {
	if name := specialKeyName(code); name != "" {
		return name, shift
	}
	if code >= 'A' && code <= 'Z' {
		return string(unicode.ToLower(code)), true
	}
	if code != 0 && unicode.IsPrint(code) {
		return string(code), shift
	}
	return "", shift
}

func addTextRune(add *func(bool, bool, bool, bool, string), text string, mods uv.KeyMod) {
	ctrl := mods.Contains(uv.ModCtrl)
	alt := mods.Contains(uv.ModAlt)
	shift := mods.Contains(uv.ModShift)
	super := mods.Contains(uv.ModSuper)
	tr, _ := utf8.DecodeRuneInString(text)
	if tr >= 'A' && tr <= 'Z' {
		inferShift := shift || !mods.Contains(uv.ModCapsLock)
		(*add)(ctrl, alt, inferShift, super, string(unicode.ToLower(tr)))
	} else if unicode.IsPrint(tr) && tr != ' ' && shift && !ctrl && !alt && !super {
		(*add)(false, false, false, false, string(tr))
	}
}

func addShiftedRune(add *func(bool, bool, bool, bool, string), sr rune, ctrl, alt, super bool) {
	if sr >= 'A' && sr <= 'Z' {
		(*add)(ctrl, alt, true, super, string(unicode.ToLower(sr)))
	} else if unicode.IsPrint(sr) && sr != ' ' {
		(*add)(ctrl, alt, false, super, string(sr))
	}
}

var specialKeyNames = map[rune]string{
	uv.KeyEnter:     "enter",
	uv.KeyTab:       hintLabelTab,
	uv.KeySpace:     "space",
	uv.KeyEscape:    "esc",
	uv.KeyBackspace: "backspace",
	uv.KeyDelete:    "delete",
	uv.KeyInsert:    "insert",
	uv.KeyHome:      "home",
	uv.KeyEnd:       "end",
	uv.KeyPgUp:      "pgup",
	uv.KeyPgDown:    "pgdn",
	uv.KeyLeft:      dirLeft,
	uv.KeyRight:     dirRight,
	uv.KeyUp:        "up",
	uv.KeyDown:      dirDown,
}

func specialKeyName(code rune) string {
	if name, ok := specialKeyNames[code]; ok {
		return name
	}
	return functionKeyName(code)
}

func functionKeyName(code rune) string {
	switch code {
	case uv.KeyF1:
		return "f1"
	case uv.KeyF2:
		return "f2"
	case uv.KeyF3:
		return "f3"
	case uv.KeyF4:
		return "f4"
	case uv.KeyF5:
		return "f5"
	case uv.KeyF6:
		return "f6"
	case uv.KeyF7:
		return "f7"
	case uv.KeyF8:
		return "f8"
	case uv.KeyF9:
		return "f9"
	case uv.KeyF10:
		return "f10"
	case uv.KeyF11:
		return "f11"
	case uv.KeyF12:
		return "f12"
	default:
		return ""
	}
}

func (km *compiledKeymap) matchPrefixed(ev uv.KeyPressEvent) (ship.Keybind, bool) {
	for _, c := range keyEventCandidates(ev) {
		if kb, ok := km.prefixed[c]; ok {
			return kb, true
		}
	}
	return ship.Keybind{}, false
}

func (km *compiledKeymap) matchDirect(ev uv.KeyPressEvent) (ship.Keybind, bool) {
	for _, c := range keyEventCandidates(ev) {
		if kb, ok := km.direct[c]; ok {
			return kb, true
		}
	}
	return ship.Keybind{}, false
}

func (km *compiledKeymap) isPrefix(ev uv.KeyPressEvent) bool {
	for _, c := range keyEventCandidates(ev) {
		if c == km.prefixKey {
			return true
		}
	}
	return false
}
