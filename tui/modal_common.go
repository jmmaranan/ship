package tui

import (
	"fmt"
	"image/color"
	"maps"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	modalHubID          = "hub"
	modalLauncherID     = "launcher"
	modalMachinesID     = "machines"
	modalRenameID       = "rename"
	modalScrollSearchID = "scroll_search"
	modalBoardID        = "board"
	modalConfirmID      = "confirm"
	modalActivityID     = "activity"
	modalTabMenuID      = "tab_menu"
	actToggleBoard      = "toggle_board"
	actOpenNotifs       = "open_notifications"
	actOpenErrors       = "open_errors"
	actClosePane        = "close_pane"
	confirmSmart        = "smart"
	confirmAlways       = "always"
	confirmNever        = "never"
	modalCloseLabel     = " x "
	labelUnmounted      = "unmounted"
	errOpTUI            = "tui"

	modalKey         = "modal"
	tabNameSearch    = "search"
	keyNameEnter     = "enter"
	actionNone       = "none"
	hostLabelLocal   = "local"
	machineStateConn = "connected"
	eventMethodEvent = "event"
	eventTypeLabels  = "labels"
	eventTypeRemoved = "removed"

	maxModalQueryRunes = 128
	maxRenameRunes     = 80

	minModalTextContrast  = 4.5
	minModalMutedContrast = 3.0
)

func (in *inputState) dispatchModalAction(action string, args map[string]any) (any, bool) {
	switch action {
	case "command_palette":
		in.openHubModal(hubTabSearch)
		return map[string]any{"ok": true, modalKey: modalHubID, hintLabelTab: tabNameSearch}, true
	case "open_help":
		in.openHubModal(hubTabKeybinds)
		return map[string]any{"ok": true, modalKey: modalHubID, hintLabelTab: "keybinds"}, true
	case "open_settings":
		in.openHubModal(hubTabSettings)
		return map[string]any{"ok": true, modalKey: modalHubID, hintLabelTab: "settings"}, true
	case "open_launcher":
		in.openLauncherModal()
		return map[string]any{"ok": true, modalKey: modalLauncherID}, true
	case "open_machines":
		in.openMachinesModal()
		return map[string]any{"ok": true, modalKey: modalMachinesID}, true
	case "rename_space":
		in.openRenameModal(renameKindSpace, args)
		return map[string]any{"ok": true, modalKey: modalRenameID}, true
	case "rename_tab":
		in.openRenameModal(renameKindTab, args)
		return map[string]any{"ok": true, modalKey: modalRenameID}, true
	case "rename_pane":
		in.openRenameModal(renameKindPane, args)
		return map[string]any{"ok": true, modalKey: modalRenameID}, true
	case "search_scrollback":
		in.openScrollSearchModal()
		return map[string]any{"ok": true, modalKey: modalScrollSearchID}, true
	case actToggleBoard:
		in.toggleBoardModal()
		return map[string]any{"ok": true, modalKey: modalBoardID}, true
	case actOpenNotifs:
		in.openActivityModal(activityTabNotifications)
		return map[string]any{"ok": true, modalKey: modalActivityID, hintLabelTab: "notifications"}, true
	case actOpenErrors:
		in.openActivityModal(activityTabErrors)
		return map[string]any{"ok": true, modalKey: modalActivityID, hintLabelTab: "errors"}, true
	default:
		return nil, false
	}
}

type modalPalette struct {
	boxBg          color.Color
	headerBg       color.Color
	headerAccentFg color.Color
	headerMutedFg  color.Color
	closeBg        color.Color
	closeFg        color.Color
	rowBg          color.Color
	cursorBg       color.Color
	inputBg        color.Color
	inputFg        color.Color
	inputMutedFg   color.Color
	inputAccentFg  color.Color
	inputErrFg     color.Color
	borderFg       color.Color
	primaryFg      color.Color
	mutedFg        color.Color
	accentFg       color.Color
	activeBg       color.Color
	activeFg       color.Color
	warnFg         color.Color
	errFg          color.Color
	okFg           color.Color
	cursorFg       color.Color
	borderStyle    string
	hlMinX         int
	hlMaxX         int
}

func modalTextStyles(pal *ship.Palette, th *themeTokens) modalPalette {
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	darkInk := color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 255}
	pole := color.Color(white)
	if th.isLight {
		pole = darkInk
	}
	boxBg := firstColor(th.RailBg, pal.Surface)
	headerBg := firstColor(th.BarBg, pal.SurfaceHi)
	closeBg := mixRGB(headerBg, pal.Red, 0.20)
	inputBg := firstColor(th.ChipBg, pal.SurfaceHi)
	cursorBg := firstColor(th.CursorRowBg, pal.SurfaceHi)
	activeBg := firstColor(pal.Focus, pal.Accent)
	return modalPalette{
		boxBg:          boxBg,
		headerBg:       headerBg,
		headerAccentFg: ensureContrast(pal.Accent, headerBg, pal.Text, pole, minModalTextContrast),
		headerMutedFg:  ensureContrast(pal.Subtext, headerBg, pal.Text, pole, minModalMutedContrast+0.2),
		closeBg:        closeBg,
		closeFg:        ensureContrast(firstColor(th.RedOnSubtle, pal.Red), closeBg, pal.Text, pole, minModalTextContrast),
		rowBg:          boxBg,
		cursorBg:       cursorBg,
		inputBg:        inputBg,
		inputFg:        ensureContrast(pal.Text, inputBg, pal.Text, pole, minModalTextContrast),
		inputMutedFg:   ensureContrast(pal.Subtext, inputBg, pal.Text, pole, minModalMutedContrast+0.2),
		inputAccentFg:  ensureContrast(pal.Accent, inputBg, pal.Text, pole, minModalTextContrast),
		inputErrFg:     ensureContrast(pal.Red, inputBg, pal.Text, pole, minModalTextContrast),
		borderFg:       ensureContrast(pal.Border, boxBg, pal.Text, pole, 2.0),
		primaryFg:      ensureContrast(pal.Text, boxBg, pal.Text, pole, minModalTextContrast),
		mutedFg:        ensureContrast(pal.Subtext, boxBg, pal.Text, pole, minModalMutedContrast+0.2),
		accentFg:       ensureContrast(pal.Accent, boxBg, pal.Text, pole, minModalTextContrast),
		activeBg:       activeBg,
		activeFg:       confirmButtonFg(activeBg),
		warnFg:         ensureContrast(pal.Yellow, boxBg, pal.Text, pole, minModalTextContrast),
		errFg:          ensureContrast(pal.Red, boxBg, pal.Text, pole, minModalTextContrast),
		okFg:           ensureContrast(pal.Green, boxBg, pal.Text, pole, minModalTextContrast),
		cursorFg:       ensureContrast(pal.Text, cursorBg, pal.Text, modePillFg(cursorBg), minModalTextContrast),
	}
}

func firstColor(a, b color.Color) color.Color {
	if a != nil {
		return a
	}
	return b
}

func modalBounds(full uv.Rectangle, mobile bool, prefW, prefH int) uv.Rectangle {
	if full.Empty() {
		return full
	}
	if mobile {
		if bh := mobileBottomBarHeight(full.Dy()); bh > 0 {
			return uv.Rect(full.Min.X, full.Min.Y, full.Dx(), full.Dy()-bh)
		}
		return full
	}
	if full.Dx() < 24 || full.Dy() < 10 {
		return full
	}
	w := min(prefW, max(24, full.Dx()-4))
	h := min(prefH, max(8, full.Dy()-4))
	x := full.Min.X + (full.Dx()-w)/2
	y := full.Min.Y + (full.Dy()-h)/2
	return uv.Rect(x, y, w, h)
}

func isEdgeToEdgeModal(full, box uv.Rectangle) bool {
	return box.Min.X == full.Min.X && box.Max.X == full.Max.X &&
		box.Min.Y == full.Min.Y && box.Max.Y >= full.Max.Y-mobileBottomBarHeight(full.Dy())
}

func drawModalBackdropAndBox(scr uv.Screen, full, box uv.Rectangle, mp *modalPalette, hits *HitMap, onBackdrop func()) {
	if hits != nil {
		if onBackdrop != nil {
			hits.OnClick(full, func(_, _ int) { onBackdrop() })
		}
		hits.OnClick(box, func(_, _ int) {})
		hits.OnWheel(box, func(_, _, _ int) {})
	}
	fillSt := uv.Style{Fg: mp.primaryFg, Bg: mp.boxBg}
	borderSt := uv.Style{Fg: mp.borderFg, Bg: mp.boxBg}
	if isEdgeToEdgeModal(full, box) {
		fillRect(scr, box, fillSt)
		return
	}
	drawStyledBox(scr, box, mp.borderStyle, borderSt, fillSt)
}

func drawModalFramedBox(scr uv.Screen, full, box uv.Rectangle, mp *modalPalette, hits *HitMap, onBackdrop func()) {
	if hits != nil {
		if onBackdrop != nil {
			hits.OnClick(full, func(_, _ int) { onBackdrop() })
		}
		hits.OnClick(box, func(_, _ int) {})
		hits.OnWheel(box, func(_, _, _ int) {})
	}
	fillSt := uv.Style{Fg: mp.primaryFg, Bg: mp.boxBg}
	borderFg := firstColor(mp.activeBg, mp.borderFg)
	borderSt := uv.Style{Fg: borderFg, Bg: mp.boxBg}
	if isEdgeToEdgeModal(full, box) && (box.Dx() < 6 || box.Dy() < 6) {
		fillRect(scr, box, fillSt)
		return
	}
	drawStyledBox(scr, box, mp.borderStyle, borderSt, fillSt)
}

func modalFramedInnerRect(full, box uv.Rectangle) uv.Rectangle {
	if isEdgeToEdgeModal(full, box) && (box.Dx() < 6 || box.Dy() < 6) {
		return box
	}
	if box.Dx() < 4 || box.Dy() < 3 {
		return box
	}
	return uv.Rect(box.Min.X+1, box.Min.Y+1, box.Dx()-2, box.Dy()-2)
}

func modalContentRail(inner uv.Rectangle, topY, h int) uv.Rectangle {
	if inner.Dx() >= 6 {
		return uv.Rect(inner.Min.X+1, topY, max(1, inner.Dx()-2), max(1, h))
	}
	return uv.Rect(inner.Min.X, topY, inner.Dx(), max(1, h))
}

// drawModalClosePill renders the borderless header close pill (" x ") with a
// subtle pastel-red tint flush with bar.Max.X - 1.
func drawModalClosePill(scr uv.Screen, bar uv.Rectangle, mp *modalPalette, hits *HitMap, onClose func()) {
	cw := ansi.StringWidth(modalCloseLabel)
	cx := bar.Max.X - cw - 1
	drawTextAt(scr, cx, bar.Min.Y, cw, modalCloseLabel, uv.Style{Fg: mp.closeFg, Bg: mp.closeBg})
	if hits != nil && onClose != nil {
		hits.OnClick(uv.Rect(cx, bar.Min.Y, cw, 1), func(_, _ int) {
			onClose()
		})
	}
}

func modalInnerRect(full, box uv.Rectangle) uv.Rectangle {
	if isEdgeToEdgeModal(full, box) {
		if box.Max.Y < full.Max.Y && box.Dy() >= 7 {
			return uv.Rect(box.Min.X, box.Min.Y, box.Dx(), box.Dy()-1)
		}
		return box
	}
	if box.Dx() < 4 || box.Dy() < 3 {
		return box
	}
	return uv.Rect(box.Min.X+1, box.Min.Y+1, box.Dx()-2, box.Dy()-2)
}

func sanitizeModalText(raw string, maxRunes int) string {
	if raw == "" || maxRunes <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxRunes*4))
	n := 0
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		b.WriteRune(r)
		n++
		if n >= maxRunes {
			break
		}
	}
	return b.String()
}

type modalLineInput struct {
	text     string
	maxRunes int
}

func (in *modalLineInput) limit() int {
	if in.maxRunes <= 0 {
		return maxModalQueryRunes
	}
	return in.maxRunes
}

func (in *modalLineInput) set(raw string) {
	in.text = sanitizeModalText(raw, in.limit())
}

func (in *modalLineInput) clear() {
	in.text = ""
}

func isEnterKey(k uv.Key) bool {
	return k.Code == uv.KeyEnter || k.Code == uv.KeyKpEnter
}

func (in *modalLineInput) deleteLastGrapheme() bool {
	if in.text == "" {
		return false
	}
	var lastLen int
	rem := in.text
	for rem != "" {
		cluster, _ := ansi.FirstGraphemeCluster(rem, ansi.GraphemeWidth)
		if cluster == "" {
			_, lastLen = utf8.DecodeLastRuneInString(in.text)
			break
		}
		lastLen = len(cluster)
		rem = rem[len(cluster):]
	}
	in.text = in.text[:len(in.text)-lastLen]
	return true
}

func (in *modalLineInput) handleKey(k uv.Key) (changed, isEnter, isEsc bool) {
	switch {
	case k.Code == uv.KeyEscape:
		return false, false, true
	case isEnterKey(k):
		return false, true, false
	case k.Code == uv.KeyBackspace:
		return in.deleteLastGrapheme(), false, false
	case k.Code == 'u' && k.Mod.Contains(uv.ModCtrl):
		if in.text == "" {
			return false, false, false
		}
		in.text = ""
		return true, false, false
	case k.Mod.Contains(uv.ModCtrl) || k.Mod.Contains(uv.ModAlt) || k.Mod.Contains(uv.ModMeta) || k.Mod.Contains(uv.ModSuper):
		return false, false, false
	}
	txt := printableKeyText(k)
	if txt == "" {
		return false, false, false
	}
	next := in.appendRaw(txt)
	if next == in.text {
		return false, false, false
	}
	in.text = next
	return true, false, false
}

func (in *modalLineInput) handlePaste(raw string) bool {
	next := in.appendRaw(raw)
	if next == in.text {
		return false
	}
	in.text = next
	return true
}

func (in *modalLineInput) appendRaw(raw string) string {
	lim := in.limit()
	cur := utf8.RuneCountInString(in.text)
	if cur >= lim {
		return in.text
	}
	clean := sanitizeModalText(raw, lim-cur)
	if clean == "" {
		return in.text
	}
	return in.text + clean
}

func (in *modalLineInput) draw(scr uv.Screen, rect uv.Rectangle, prefix string, mp *modalPalette, placeholder string) {
	if rect.Empty() {
		return
	}
	fg, muted, accent := mp.inputFg, mp.inputMutedFg, mp.inputAccentFg
	fillRect(scr, rect, uv.Style{Fg: fg, Bg: mp.inputBg})
	x := rect.Min.X + 1
	rem := rect.Dx() - 2
	if rem <= 0 {
		return
	}
	if prefix != "" {
		used := drawTextAt(scr, x, rect.Min.Y, rem, prefix, uv.Style{Fg: accent, Bg: mp.inputBg, Attrs: uv.AttrBold})
		x += used
		rem -= used
	}
	if rem <= 0 {
		return
	}
	if in.text == "" {
		drawTextAt(scr, x, rect.Min.Y, rem, "▏", uv.Style{Fg: accent, Bg: mp.inputBg})
		if rem > 1 && placeholder != "" {
			drawTextAt(scr, x+1, rect.Min.Y, rem-1, truncateText(placeholder, rem-1), uv.Style{Fg: muted, Bg: mp.inputBg})
		}
		return
	}
	shown := tailToWidth(in.text, max(1, rem-1))
	used := drawTextAt(scr, x, rect.Min.Y, max(1, rem-1), shown, uv.Style{Fg: fg, Bg: mp.inputBg})
	if used < rem {
		drawTextAt(scr, x+used, rect.Min.Y, 1, "▏", uv.Style{Fg: accent, Bg: mp.inputBg})
	}
}

func tailToWidth(s string, maxW int) string {
	if maxW <= 0 || ansi.StringWidth(s) <= maxW {
		return s
	}
	runes := []rune(s)
	start := len(runes)
	w := 0
	for start > 0 {
		cw := ansi.StringWidth(string(runes[start-1]))
		if w+cw > maxW {
			break
		}
		w += cw
		start--
	}
	return string(runes[start:])
}

func clampListScroll(cursor, scroll, total, visible int) int {
	if visible <= 0 || total <= visible {
		return 0
	}
	if scroll < 0 {
		scroll = 0
	}
	if cursor < scroll {
		scroll = cursor
	} else if cursor >= scroll+visible {
		scroll = cursor - visible + 1
	}
	return min(scroll, total-visible)
}

func fuzzyMatch(query, text string) (score int, ok bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0, true
	}
	target := strings.ToLower(text)
	tokens := strings.Fields(q)
	total := 0
	for _, tok := range tokens {
		s, matched := fuzzyTokenScore(tok, target)
		if !matched {
			return 0, false
		}
		total += s
	}
	return total, true
}

func fuzzyTokenScore(tok, target string) (int, bool) {
	if idx := strings.Index(target, tok); idx >= 0 {
		bonus := 20
		if idx == 0 {
			bonus += 25
		} else if !isWordChar(rune(target[idx-1])) {
			bonus += 10
		}
		return bonus - min(idx, 15), true
	}
	tRunes := []rune(tok)
	ti := 0
	score := 0
	prev := -2
	for i, r := range target {
		if ti < len(tRunes) && r == tRunes[ti] {
			if i == prev+1 {
				score += 4
			} else {
				score++
			}
			prev = i
			ti++
		}
	}
	if ti == len(tRunes) {
		return score, true
	}
	return 0, false
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func isLockFreePlain(k uv.Key, ch rune) bool {
	return k.Code == ch && k.Mod&^(uv.ModCapsLock|uv.ModNumLock|uv.ModScrollLock) == 0
}

func keyEventToCanonicalChord(
	ev uv.KeyPressEvent,
	withPrefix bool,
	normFn func(string) (string, bool, error),
) (string, bool) {
	k := ev.Key()
	if isModifierOnlyKey(k.Code) {
		return "", false
	}
	mods := k.Mod &^ (uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock)
	ctrl := mods.Contains(uv.ModCtrl)
	alt := mods.Contains(uv.ModAlt)
	shift := mods.Contains(uv.ModShift)
	super := mods.Contains(uv.ModSuper)
	name := chordKeyName(k, ctrl || alt || super, &shift)
	if name == "" {
		return "", false
	}
	raw := formatChord(ctrl, alt, shift, super, name)
	if withPrefix {
		raw = "prefix+" + raw
	}
	if normFn != nil {
		norm, _, err := normFn(raw)
		if err != nil {
			return "", false
		}
		return norm, true
	}
	return raw, true
}

func chordKeyName(k uv.Key, hasNonShiftMod bool, shift *bool) string {
	// B8: canonicalize shifted punctuation from Kitty CSI-u ShiftedCode/Text
	// (e.g. Shift+/ -> '?', Shift+5 -> '%') before conflict check and save.
	if !hasNonShiftMod && *shift {
		if ch, ok := shiftedSymbolRune(k); ok {
			*shift = false
			return string(ch)
		}
	}
	if name := specialKeyName(k.Code); name != "" {
		return name
	}
	if k.Code == uv.KeyKpEnter {
		return keyNameEnter
	}
	return chordPrintableName(k, shift)
}

func chordPrintableName(k uv.Key, shift *bool) string {
	// Never infer Shift from CapsLock-uppercased k.Text; trust explicit ModShift.
	if k.Code >= 'A' && k.Code <= 'Z' {
		*shift = true
		return string(unicode.ToLower(k.Code))
	}
	if k.Code > ' ' && unicode.IsPrint(k.Code) {
		return string(k.Code)
	}
	if k.Text != "" && utf8.RuneCountInString(k.Text) == 1 {
		r, _ := utf8.DecodeRuneInString(k.Text)
		if r > ' ' && unicode.IsPrint(r) {
			if r >= 'A' && r <= 'Z' {
				return string(unicode.ToLower(r))
			}
			return string(r)
		}
	}
	return ""
}

func shiftedSymbolRune(k uv.Key) (rune, bool) {
	if k.ShiftedCode != 0 && k.ShiftedCode < utf8.RuneSelf && unicode.IsPrint(k.ShiftedCode) && k.ShiftedCode != ' ' {
		if k.ShiftedCode < 'A' || k.ShiftedCode > 'Z' {
			if k.ShiftedCode < 'a' || k.ShiftedCode > 'z' {
				return k.ShiftedCode, true
			}
		}
	}
	if k.Text != "" && utf8.RuneCountInString(k.Text) == 1 {
		r, _ := utf8.DecodeRuneInString(k.Text)
		if r > ' ' && unicode.IsPrint(r) && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return r, true
		}
	}
	return 0, false
}

func withDefaultTombstones(binds, defs []ship.Keybind) []ship.Keybind {
	if len(defs) == 0 {
		return binds
	}
	present := make(map[string]bool, len(binds))
	out := make([]ship.Keybind, 0, len(binds))
	for _, b := range binds {
		if b.Action == "" || b.Action == actionNone {
			continue
		}
		present[b.Key] = true
		out = append(out, ship.Keybind{Key: b.Key, Action: b.Action, Args: maps.Clone(b.Args)})
	}
	for _, d := range defs {
		if d.Key != "" && !present[d.Key] {
			out = append(out, ship.Keybind{Key: d.Key, Action: actionNone})
			present[d.Key] = true
		}
	}
	return out
}

func (in *inputState) saveConfigWithRollback(nextCfg *ship.Config, nextPal *ship.Palette) error {
	a := in.app
	prevCfg := a.cfg.Clone()
	prevPal := basePalette(&a.pal, &a.theme)
	a.applyConfig(nextCfg, nextPal)
	if a.opts.OnSaveConfig != nil {
		toSave := nextCfg.Clone()
		if a.opts.DefaultKeybinds != nil {
			toSave.Keybinds = withDefaultTombstones(toSave.Keybinds, a.opts.DefaultKeybinds())
		}
		if err := a.opts.OnSaveConfig(toSave); err != nil {
			a.applyConfig(&prevCfg, &prevPal)
			a.activity.recordErrorAndToast("config.save", fmt.Sprintf("Save failed: %v", err), err, "", a.showToastNow)
			a.loop.markFrameDirty()
			return err
		}
		in.lastSaveAt = time.Now()
	}
	a.loop.markFrameDirty()
	return nil
}

func firstKeybindForAction(binds []ship.Keybind, action string) string {
	for _, kb := range binds {
		if kb.Action == action && kb.Action != actionNone && kb.Key != "" {
			return kb.Key
		}
	}
	return ""
}

func formatKeybindArgs(args map[string]string) string {
	if len(args) == 0 {
		return ""
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + args[k]
	}
	return strings.Join(parts, ",")
}
