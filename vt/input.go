package vt

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const kittyLockMods = uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock

var kittyModTable = [...]uv.KeyMod{
	uv.ModShift, uv.ModAlt, uv.ModCtrl, uv.ModSuper, uv.ModHyper, uv.ModMeta, uv.ModCapsLock, uv.ModNumLock,
}

// EncodeKey encodes a uv.KeyPressEvent or uv.KeyReleaseEvent into PTY wire bytes
// honoring Kitty keyboard protocol flags (1|2|4|8|16), xterm modifyOtherKeys,
// DECCKM (?1h), DECNKM (?66h), and DECBKM (?67h). Never writes to emu.InputPipe.
func (p *PaneVT) EncodeKey(ev uv.KeyEvent) []byte {
	if ev == nil {
		return nil
	}
	flags := uint8(p.modes.kittyFlags.Load()) //nolint:gosec // G115: masked to 0x1f
	if seq, handled := encodeKittyKey(ev, flags); handled {
		if seq == "" {
			return nil
		}
		return []byte(seq)
	}
	press, ok := ev.(uv.KeyPressEvent)
	if !ok {
		return nil
	}
	modOther := uint8(p.modes.modOther.Load()) //nolint:gosec // G115: clamped to 0..2
	decnkm := p.modes.hasBit(modeDECNKM)
	// Strip lock mods and map keypad nav/KpEnter before modifyOtherKeys (matching cvt@v1.1.0/key.go).
	norm := press
	norm.Mod &^= kittyLockMods
	if mapped, mappedOK := legacyKeypadNav[norm.Code]; mappedOK {
		norm.Code = mapped
	} else if norm.Code == uv.KeyKpEnter && !decnkm {
		norm.Code = uv.KeyEnter
	}
	if seq, handled := encodeModifyOtherKey(&norm, modOther, flags); handled {
		return []byte(seq)
	}
	seq := encodeLegacyKey(
		&norm,
		p.modes.hasBit(modeDECCKM),
		decnkm,
		p.modes.hasBit(modeDECBKM),
		p.modes.hasBit(modeLFNL),
	)
	if seq == "" {
		return nil
	}
	return []byte(seq)
}

func encodeKittyKey(ev uv.KeyEvent, flags uint8) (string, bool) {
	all := flags&ansi.KittyReportAllKeysAsEscapeCodes != 0
	disamb := all || flags&ansi.KittyDisambiguateEscapeCodes != 0
	reportEvents := flags&ansi.KittyReportEventTypes != 0
	if !disamb && !reportEvents {
		return "", false
	}
	key := ev.Key()
	eventType := kittyEventType(ev, &key)
	if eventType == 3 && !reportEvents {
		return "", true
	}
	if drop, handled := kittyLegacyOrDrop(&key, eventType, all, disamb); handled {
		if drop {
			return "", true
		}
		return "", false
	}
	text := kittyAssociatedText(&key, flags, eventType)
	num, trailer := kittyKeyCode(key.Code)
	if num == 0 && text == "" {
		return "", eventType == 3 || key.Text == ""
	}
	return formatKittySeq(&key, num, trailer, flags, eventType, text), true
}

func kittyEventType(ev uv.KeyEvent, key *uv.Key) int {
	if _, isRel := ev.(uv.KeyReleaseEvent); isRel {
		return 3
	}
	if key.IsRepeat {
		return 2
	}
	return 1
}

func kittyLegacyOrDrop(key *uv.Key, eventType int, all, disamb bool) (drop, handled bool) {
	if all {
		return false, false
	}
	text := kittyKeyText(key)
	c0 := (key.Code == uv.KeyEnter || key.Code == uv.KeyTab || key.Code == uv.KeyBackspace) && key.Mod&^kittyLockMods == 0
	plain := c0 || (text != "" && key.Mod&^(uv.ModShift|kittyLockMods) == 0)
	if plain && eventType != 3 {
		return false, true
	}
	if (plain && c0) || isModifierOnlyKey(key.Code) {
		return true, true
	}
	if !disamb && eventType == 1 {
		return false, true
	}
	return false, false
}

func kittyAssociatedText(key *uv.Key, flags uint8, eventType int) string {
	const textFlags = ansi.KittyReportAllKeysAsEscapeCodes | ansi.KittyReportAssociatedKeys
	if flags&textFlags != textFlags || eventType == 3 {
		return ""
	}
	return kittyKeyText(key)
}

func kittyKeyText(key *uv.Key) string {
	text := key.Text
	if text == "" && key.Mod&^kittyLockMods == 0 && unicode.IsPrint(key.Code) {
		text = string(key.Code)
	}
	if strings.ContainsFunc(text, unicode.IsControl) {
		return ""
	}
	return text
}

func isModifierOnlyKey(code rune) bool {
	return (code >= uv.KeyCapsLock && code <= uv.KeyNumLock) ||
		(code >= uv.KeyLeftShift && code <= uv.KeyIsoLevel5Shift)
}

func formatKittySeq(key *uv.Key, num int, trailer byte, flags uint8, eventType int, text string) string {
	alts := formatKittyAlts(key, flags)
	mods := encodeKittyMods(key.Mod)
	withEvent := flags&ansi.KittyReportEventTypes != 0 && eventType != 1
	hasSecond := mods != 0 || withEvent

	var b strings.Builder
	b.WriteString("\x1b[")
	if num != 1 || alts != "" || hasSecond || text != "" {
		b.WriteString(strconv.Itoa(num))
	}
	b.WriteString(alts)
	if hasSecond || text != "" {
		b.WriteByte(';')
	}
	if hasSecond {
		b.WriteString(strconv.Itoa(mods + 1))
		if withEvent {
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(eventType))
		}
	}
	writeKittyText(&b, text)
	b.WriteByte(trailer)
	return b.String()
}

func formatKittyAlts(key *uv.Key, flags uint8) string {
	if flags&ansi.KittyReportAlternateKeys == 0 || key.Code > unicode.MaxRune {
		return ""
	}
	var shifted, base string
	if key.Mod&uv.ModShift != 0 && key.ShiftedCode != 0 {
		shifted = strconv.Itoa(int(key.ShiftedCode))
	}
	if key.BaseCode != 0 {
		base = ":" + strconv.Itoa(int(key.BaseCode))
	}
	if shifted == "" && base == "" {
		return ""
	}
	return ":" + shifted + base
}

func writeKittyText(b *strings.Builder, text string) {
	sep := byte(';')
	for _, r := range text {
		b.WriteByte(sep)
		b.WriteString(strconv.Itoa(int(r)))
		sep = ':'
	}
}

func encodeKittyMods(mod uv.KeyMod) int {
	out := 0
	for i, bit := range kittyModTable {
		if mod&bit != 0 {
			out |= 1 << i
		}
	}
	return out
}

func encodeModifyOtherKey(key *uv.KeyPressEvent, level, kittyFlags uint8) (string, bool) {
	mod := key.Mod & (uv.ModShift | uv.ModAlt | uv.ModCtrl | uv.ModMeta)
	if level == 0 || kittyFlags != 0 || mod == 0 || key.Code >= uv.KeyExtended {
		return "", false
	}
	c := key.Code
	if key.Text != "" {
		c, _ = utf8.DecodeRuneInString(key.Text)
	} else if mod&uv.ModShift != 0 && key.ShiftedCode != 0 {
		c = key.ShiftedCode
	}
	level2 := level == 2
	state := mod
	if !level2 {
		if state&(uv.ModAlt|uv.ModMeta) != 0 && (c == uv.KeyEnter || c == uv.KeyTab) {
			state &^= uv.ModCtrl
		}
		state &^= uv.ModAlt | uv.ModMeta
	}
	if !modifyOtherEligible(c, state, level2) {
		return "", false
	}
	if c == uv.KeyBackspace && mod&uv.ModCtrl != 0 {
		c = '\b'
	}
	return "\x1b[27;" + strconv.Itoa(1+int(state)) + ";" + strconv.Itoa(int(c)) + "~", true
}

func modifyOtherEligible(c rune, state uv.KeyMod, level2 bool) bool {
	switch c {
	case uv.KeyEnter:
		return state != 0
	case uv.KeyTab:
		return state&^uv.ModShift != 0 && (level2 || state&uv.ModShift == 0)
	case uv.KeyBackspace:
		return level2 && state != uv.ModCtrl
	case uv.KeyEscape, uv.KeySpace:
		return level2
	default:
		if c <= ' ' {
			return false
		}
		if level2 {
			return (c >= '@' && c <= 0x7f) || state&^uv.ModShift != 0
		}
		_, hasCtrl := ctrlRune(c)
		return state&uv.ModCtrl != 0 && !hasCtrl
	}
}

func encodeLegacyKey(key *uv.KeyPressEvent, decckm, decnkm, decbkm, lfnl bool) string {
	k := *key
	k.Mod &^= kittyLockMods
	if mapped, ok := legacyKeypadNav[k.Code]; ok {
		k.Code = mapped
	} else if k.Code == uv.KeyKpEnter && !decnkm {
		k.Code = uv.KeyEnter
	}
	if seq, ok := legacyModifiedSeq(k.Code, k.Mod); ok {
		return seq
	}
	if k.Code == uv.KeyBackspace && k.Mod&uv.ModCtrl != 0 {
		return "\x08"
	}
	return encodeLegacyBasic(&k, decckm, decnkm, decbkm, lfnl)
}

func normalizeLegacyBasicMods(code rune, mod uv.KeyMod, text string) (outMod uv.KeyMod, outText string) {
	if code == uv.KeyEnter {
		mod &^= uv.ModShift | uv.ModCtrl
	}
	if mod&uv.ModCtrl != 0 && mod&uv.ModShift != 0 {
		mod &^= uv.ModShift
		text = ""
	}
	return mod, text
}

func encodeLegacyBasic(k *uv.KeyPressEvent, decckm, decnkm, decbkm, lfnl bool) string {
	mod, text := normalizeLegacyBasicMods(k.Code, k.Mod, k.Text)
	prefix := ""
	if mod&uv.ModAlt != 0 {
		prefix = "\x1b"
		mod &^= uv.ModAlt
	}
	if mod == uv.ModCtrl {
		if ch, ok := ctrlRune(k.Code); ok {
			return prefix + string(ch)
		}
	}
	if k.Code == uv.KeyTab && mod == uv.ModShift {
		return prefix + "\x1b[Z"
	}
	if seq := legacySpecialKey(k.Code, mod, decckm, decnkm, decbkm, lfnl); seq != "" {
		return prefix + seq
	}
	if text != "" && mod&uv.ModCtrl == 0 {
		return prefix + text
	}
	if text == "" && mod == 0 && k.Code < uv.KeyExtended {
		return prefix + string(k.Code)
	}
	return ""
}

var legacyKeypadNav = map[rune]rune{
	uv.KeyKpUp:     uv.KeyUp,
	uv.KeyKpDown:   uv.KeyDown,
	uv.KeyKpLeft:   uv.KeyLeft,
	uv.KeyKpRight:  uv.KeyRight,
	uv.KeyKpPgUp:   uv.KeyPgUp,
	uv.KeyKpPgDown: uv.KeyPgDown,
	uv.KeyKpHome:   uv.KeyHome,
	uv.KeyKpEnd:    uv.KeyEnd,
	uv.KeyKpInsert: uv.KeyInsert,
	uv.KeyKpDelete: uv.KeyDelete,
	uv.KeyKpBegin:  uv.KeyBegin,
}

func legacySpecialKey(code rune, mod uv.KeyMod, decckm, decnkm, decbkm, lfnl bool) string {
	if mod != 0 {
		return ""
	}
	if s, ok := legacyBasicSpecial(code, decckm, decbkm, lfnl); ok {
		return s
	}
	if s, ok := legacyKeypadSpecial(code, decnkm); ok {
		return s
	}
	return legacyFnSpecial(code)
}

func legacyBasicSpecial(code rune, decckm, decbkm, lfnl bool) (string, bool) {
	switch code {
	case uv.KeyEnter:
		if lfnl {
			return "\r\n", true
		}
		return "\r", true
	case uv.KeyTab:
		return "\t", true
	case uv.KeyBackspace:
		if decbkm {
			return "\x08", true
		}
		return "\x7f", true
	case uv.KeyEscape:
		return "\x1b", true
	case uv.KeyUp, uv.KeyDown, uv.KeyRight, uv.KeyLeft, uv.KeyHome, uv.KeyEnd, uv.KeyBegin:
		return cursorKeySeq(code, decckm), true
	case uv.KeyInsert:
		return "\x1b[2~", true
	case uv.KeyDelete:
		return "\x1b[3~", true
	case uv.KeyPgUp:
		return "\x1b[5~", true
	case uv.KeyPgDown:
		return "\x1b[6~", true
	default:
		return "", false
	}
}

func cursorKeySeq(code rune, app bool) string {
	lead := "\x1b["
	if app {
		lead = "\x1bO"
	}
	switch code {
	case uv.KeyUp:
		return lead + "A"
	case uv.KeyDown:
		return lead + "B"
	case uv.KeyRight:
		return lead + "C"
	case uv.KeyLeft:
		return lead + "D"
	case uv.KeyBegin:
		return lead + "E"
	case uv.KeyEnd:
		return lead + "F"
	default:
		return lead + "H"
	}
}

func legacyKeypadSpecial(code rune, app bool) (string, bool) {
	if code >= uv.KeyKp0 && code <= uv.KeyKp9 {
		d := byte(code - uv.KeyKp0)
		if app {
			return "\x1bO" + string('p'+d), true
		}
		return string('0' + d), true
	}
	if code == uv.KeyKpEnter {
		return "\x1bOM", true
	}
	table := map[rune][2]string{
		uv.KeyKpEqual:    {"=", "\x1bOX"},
		uv.KeyKpMultiply: {"*", "\x1bOj"},
		uv.KeyKpPlus:     {"+", "\x1bOk"},
		uv.KeyKpComma:    {",", "\x1bOl"},
		uv.KeyKpMinus:    {"-", "\x1bOm"},
		uv.KeyKpDecimal:  {".", "\x1bOn"},
		uv.KeyKpDivide:   {"/", "\x1bOo"},
	}
	pair, ok := table[code]
	if !ok {
		return "", false
	}
	if app {
		return pair[1], true
	}
	return pair[0], true
}

func legacyFnSpecial(code rune) string {
	table := map[rune]string{
		uv.KeyF1:  "\x1bOP",
		uv.KeyF2:  "\x1bOQ",
		uv.KeyF3:  "\x1bOR",
		uv.KeyF4:  "\x1bOS",
		uv.KeyF5:  "\x1b[15~",
		uv.KeyF6:  "\x1b[17~",
		uv.KeyF7:  "\x1b[18~",
		uv.KeyF8:  "\x1b[19~",
		uv.KeyF9:  "\x1b[20~",
		uv.KeyF10: "\x1b[21~",
		uv.KeyF11: "\x1b[23~",
		uv.KeyF12: "\x1b[24~",
	}
	return table[code]
}

func legacyModifiedSeq(code rune, mod uv.KeyMod) (string, bool) {
	mods := mod & (uv.ModShift | uv.ModAlt | uv.ModCtrl)
	if mods == 0 {
		return "", false
	}
	m := 1 + int(mods&(uv.ModShift|uv.ModAlt|uv.ModCtrl))
	if final, ok := modifiedFinalMap[code]; ok {
		return "\x1b[1;" + strconv.Itoa(m) + string(final), true
	}
	if num, ok := modifiedTildeMap[code]; ok {
		return "\x1b[" + strconv.Itoa(num) + ";" + strconv.Itoa(m) + "~", true
	}
	return "", false
}

var modifiedFinalMap = map[rune]byte{
	uv.KeyUp: 'A', uv.KeyDown: 'B', uv.KeyRight: 'C', uv.KeyLeft: 'D',
	uv.KeyBegin: 'E', uv.KeyEnd: 'F', uv.KeyHome: 'H',
	uv.KeyF1: 'P', uv.KeyF2: 'Q', uv.KeyF3: 'R', uv.KeyF4: 'S',
}

var modifiedTildeMap = map[rune]int{
	uv.KeyInsert: 2, uv.KeyDelete: 3, uv.KeyPgUp: 5, uv.KeyPgDown: 6,
	uv.KeyF5: 15, uv.KeyF6: 17, uv.KeyF7: 18, uv.KeyF8: 19,
	uv.KeyF9: 20, uv.KeyF10: 21, uv.KeyF11: 23, uv.KeyF12: 24,
}

func ctrlRune(r rune) (rune, bool) {
	switch {
	case r == ' ' || r == '2':
		return 0, true
	case r == '/':
		return 0x1f, true
	case r == '8' || r == '?':
		return 0x7f, true
	case r >= '3' && r <= '7':
		return r - '3' + 0x1b, true
	case r >= '@' && r <= '~':
		return r & 0x1f, true
	default:
		return 0, false
	}
}

var kittyCodeTable = map[rune]struct {
	num     int
	trailer byte
}{
	uv.KeyUp: {1, 'A'}, uv.KeyDown: {1, 'B'}, uv.KeyRight: {1, 'C'}, uv.KeyLeft: {1, 'D'},
	uv.KeyBegin: {1, 'E'}, uv.KeyEnd: {1, 'F'}, uv.KeyHome: {1, 'H'},
	uv.KeyF1: {1, 'P'}, uv.KeyF2: {1, 'Q'}, uv.KeyF4: {1, 'S'},
	uv.KeyInsert: {2, '~'}, uv.KeyDelete: {3, '~'}, uv.KeyPgUp: {5, '~'}, uv.KeyPgDown: {6, '~'},
	uv.KeyF3: {13, '~'}, uv.KeyF5: {15, '~'}, uv.KeyF6: {17, '~'}, uv.KeyF7: {18, '~'},
	uv.KeyF8: {19, '~'}, uv.KeyF9: {20, '~'}, uv.KeyF10: {21, '~'}, uv.KeyF11: {23, '~'}, uv.KeyF12: {24, '~'},
}

var kittyKeysPUA = [...]rune{
	uv.KeyKp0, uv.KeyKp1, uv.KeyKp2, uv.KeyKp3, uv.KeyKp4, uv.KeyKp5, uv.KeyKp6, uv.KeyKp7, uv.KeyKp8, uv.KeyKp9,
	uv.KeyKpDecimal, uv.KeyKpDivide, uv.KeyKpMultiply, uv.KeyKpMinus, uv.KeyKpPlus, uv.KeyKpEnter, uv.KeyKpEqual, uv.KeyKpSep,
	uv.KeyKpLeft, uv.KeyKpRight, uv.KeyKpUp, uv.KeyKpDown, uv.KeyKpPgUp, uv.KeyKpPgDown, uv.KeyKpHome, uv.KeyKpEnd, uv.KeyKpInsert, uv.KeyKpDelete,
	uv.KeyKpBegin,
	uv.KeyMediaPlay, uv.KeyMediaPause, uv.KeyMediaPlayPause, uv.KeyMediaReverse, uv.KeyMediaStop, uv.KeyMediaFastForward,
	uv.KeyMediaRewind, uv.KeyMediaNext, uv.KeyMediaPrev, uv.KeyMediaRecord, uv.KeyLowerVol, uv.KeyRaiseVol, uv.KeyMute,
	uv.KeyLeftShift, uv.KeyLeftCtrl, uv.KeyLeftAlt, uv.KeyLeftSuper, uv.KeyLeftHyper, uv.KeyLeftMeta,
	uv.KeyRightShift, uv.KeyRightCtrl, uv.KeyRightAlt, uv.KeyRightSuper, uv.KeyRightHyper, uv.KeyRightMeta,
	uv.KeyIsoLevel3Shift, uv.KeyIsoLevel5Shift,
}

func kittyKeyCode(code rune) (num int, trailer byte) {
	if code == uv.KeyKpComma {
		code = uv.KeyKpSep
	}
	if entry, ok := kittyCodeTable[code]; ok {
		return entry.num, entry.trailer
	}
	if code >= uv.KeyCapsLock && code <= uv.KeyMenu {
		return 57358 + int(code-uv.KeyCapsLock), 'u'
	}
	if code >= uv.KeyF13 && code <= uv.KeyF35 {
		return 57376 + int(code-uv.KeyF13), 'u'
	}
	if code > unicode.MaxRune {
		for i, k := range kittyKeysPUA {
			if k == code {
				return 57399 + i, 'u'
			}
		}
		return 0, 'u'
	}
	return int(unicode.ToLower(code)), 'u'
}

// EncodeMouse encodes a mouse event at 0-based pane-local cell coordinates (paneCol, paneRow)
// honoring DEC tracking (9/1000/1002/1003), encodings (1005/1006/1015/1016/X10), and ?1007h.
func (p *PaneVT) EncodeMouse(ev uv.MouseEvent, paneCol, paneRow int) []byte {
	b, isRelease, ok := p.encodeMouseButton(ev)
	if !ok {
		return p.encodeAltScrollIfIdle(ev)
	}
	return p.formatMouseSeq(b, paneCol, paneRow, isRelease)
}

// EncodeMousePixel encodes a mouse event using exact 0-based pane-local pixel
// coordinates (panePxX, panePxY) when ?1016h SGR-Pixel encoding is active, or
// converts to cell coordinates for all other encodings.
func (p *PaneVT) EncodeMousePixel(ev uv.MouseEvent, panePxX, panePxY int) []byte {
	b, isRelease, ok := p.encodeMouseButton(ev)
	if !ok {
		return p.encodeAltScrollIfIdle(ev)
	}
	if p.modes.mouseEnc.Load() == mouseEncSGRPixel {
		return []byte(ansi.MouseSgr(b, max(panePxX, 0), max(panePxY, 0), isRelease))
	}
	pxW := max(int(p.cellPxW.Load()), 1)
	pxH := max(int(p.cellPxH.Load()), 1)
	return p.formatMouseSeq(b, max(panePxX, 0)/pxW, max(panePxY, 0)/pxH, isRelease)
}

func (p *PaneVT) encodeAltScrollIfIdle(ev uv.MouseEvent) []byte {
	if ev != nil && p.modes.mouseTrack.Load() == mouseTrackNone {
		return p.encodeAltScrollMouse(ev)
	}
	return nil
}

func (p *PaneVT) encodeMouseButton(ev uv.MouseEvent) (btn byte, isRelease, ok bool) {
	if ev == nil {
		return 0, false, false
	}
	mode := p.modes.mouseTrack.Load()
	if mode == mouseTrackNone {
		return 0, false, false
	}
	mouse := ev.Mouse()
	_, isMotion := ev.(uv.MouseMotionEvent)
	_, isRelease = ev.(uv.MouseReleaseEvent)
	isWheel := mouse.Button >= uv.MouseWheelUp && mouse.Button <= uv.MouseWheelRight
	if shouldDropMouse(mode, mouse.Button, isMotion, isRelease, isWheel) {
		return 0, false, false
	}
	mb := mouse.Button
	enc := p.modes.mouseEnc.Load()
	if isRelease && enc != mouseEncSGR && enc != mouseEncSGRPixel {
		mb = uv.MouseNone
	}
	withMods := mode != mouseTrackX10
	btn = ansi.EncodeMouseButton(
		mb,
		isMotion,
		withMods && mouse.Mod.Contains(uv.ModShift),
		withMods && mouse.Mod.Contains(uv.ModAlt),
		withMods && mouse.Mod.Contains(uv.ModCtrl),
	)
	if btn == 0xff {
		return 0, false, false
	}
	return btn, isRelease, true
}

func (p *PaneVT) encodeAltScrollMouse(ev uv.MouseEvent) []byte {
	if _, isWheel := ev.(uv.MouseWheelEvent); !isWheel {
		return nil
	}
	if !p.modes.hasBit(modeAltScreen) || !p.modes.hasBit(modeAltScroll) {
		return nil
	}
	switch ev.Mouse().Button {
	case uv.MouseWheelUp:
		return p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyUp})
	case uv.MouseWheelDown:
		return p.EncodeKey(uv.KeyPressEvent{Code: uv.KeyDown})
	default:
		return nil
	}
}

func shouldDropMouse(mode uint64, btn uv.MouseButton, isMotion, isRelease, isWheel bool) bool {
	if mode == mouseTrackX10 && (isMotion || isRelease || btn < uv.MouseLeft || btn > uv.MouseRight) {
		return true
	}
	if isRelease && isWheel {
		return true
	}
	if isMotion && mode != mouseTrackAny && (mode != mouseTrackButton || btn == uv.MouseNone) {
		return true
	}
	return false
}

func (p *PaneVT) formatMouseSeq(b byte, col, row int, isRelease bool) []byte {
	col = max(col, 0)
	row = max(row, 0)
	switch p.modes.mouseEnc.Load() {
	case mouseEncSGR:
		return []byte(ansi.MouseSgr(b, col, row, isRelease))
	case mouseEncSGRPixel:
		pxW := int(p.cellPxW.Load())
		pxH := int(p.cellPxH.Load())
		return []byte(ansi.MouseSgr(b, col*pxW, row*pxH, isRelease))
	case mouseEncURXVT:
		return []byte("\x1b[" + strconv.Itoa(int(b)+32) + ";" + strconv.Itoa(col+1) + ";" + strconv.Itoa(row+1) + "M")
	case mouseEncUTF8:
		var out []byte
		out = append(out, "\x1b[M"...)
		out = utf8.AppendRune(out, rune(b)+32)
		out = utf8.AppendRune(out, rune(min(col, 2000))+33)
		out = utf8.AppendRune(out, rune(min(row, 2000))+33)
		return out
	default:
		cx := byte(min(col, 222))
		cy := byte(min(row, 222))
		return []byte{'\x1b', '[', 'M', b + 32, cx + 33, cy + 33}
	}
}

// EncodePaste encodes pasted text safely:
//   - Valid multi-byte UTF-8 runes whose continuation bytes include 0x9b (e.g. 'ě', '牛')
//     are preserved verbatim.
//   - In bracketed mode (?2004h), strips ESC (0x1b), Unicode C1 controls U+0080..U+009F
//     (including U+009B 8-bit CSI), and standalone invalid raw bytes 0x80..0x9F, then
//     wraps in "\x1b[200~" ... "\x1b[201~".
//   - In unbracketed mode (?2004l), removes "\x1b[201~", "\xc2\x9b201~", and raw
//     "\x9b201~" in a fixpoint loop before normalizing CRLF/LF -> CR.
func (p *PaneVT) EncodePaste(text string) []byte {
	if p.modes.hasBit(modeBracketed) {
		return []byte("\x1b[200~" + stripBracketedPasteControls(text) + "\x1b[201~")
	}
	clean := stripPasteEndFixpoint(text)
	clean = strings.ReplaceAll(clean, "\r\n", "\r")
	clean = strings.ReplaceAll(clean, "\n", "\r")
	clean = stripPasteEndFixpoint(clean)
	return []byte(clean)
}

func stripBracketedPasteControls(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		ch := text[i]
		if ch < 0x80 {
			if ch != 0x1b {
				b.WriteByte(ch)
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && sz == 1 {
			// Standalone invalid byte: drop C1 range 0x80..0x9F.
			if ch < 0x80 || ch > 0x9f {
				b.WriteByte(ch)
			}
			i++
			continue
		}
		if r < 0x80 || r > 0x9f {
			b.WriteString(text[i : i+sz])
		}
		i += sz
	}
	return b.String()
}

func stripPasteEndFixpoint(text string) string {
	cur := text
	for {
		next := stripPasteEndOnce(cur)
		if next == cur {
			return next
		}
		cur = next
	}
}

func stripPasteEndOnce(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "\x1b[201~") {
			i += 6
			continue
		}
		if strings.HasPrefix(s[i:], "\xc2\x9b201~") {
			i += 6
			continue
		}
		if s[i] == 0x9b && strings.HasPrefix(s[i+1:], "201~") {
			// Verify 0x9b is not a valid continuation byte of a prior rune.
			i += 5
			continue
		}
		if s[i] >= 0x80 {
			r, sz := utf8.DecodeRuneInString(s[i:])
			if r != utf8.RuneError || sz > 1 {
				b.WriteString(s[i : i+sz])
				i += sz
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// EncodeFocus emits "\x1b[I" or "\x1b[O" when DEC mode ?1004h is enabled, else nil.
func (p *PaneVT) EncodeFocus(focused bool) []byte {
	if !p.modes.hasBit(modeFocus) {
		return nil
	}
	if focused {
		return []byte("\x1b[I")
	}
	return []byte("\x1b[O")
}
