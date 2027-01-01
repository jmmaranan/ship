package tui

import (
	"fmt"
	"maps"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type keybindRow struct {
	action   string
	category string
	chord    string // "" when unbound
	args     map[string]string
	argsText string
	custom   bool
}

type hubKeybindsTab struct {
	filter          modalLineInput
	filtering       bool
	rows            []keybindRow
	totalCount      int
	cursor          int
	scroll          int
	lastVisible     int
	capturing       bool
	captureAdd      bool
	capturePrefix   bool
	awaitPrefixKey  bool
	confirmResetAll bool
	captureRow      keybindRow
	pendingChord    string
	pendingConflict string
}

func (kb *hubKeybindsTab) init(a *App) {
	kb.filter = modalLineInput{maxRunes: maxModalQueryRunes}
	kb.capturePrefix = true
	kb.refresh(a)
}

func (kb *hubKeybindsTab) refresh(a *App) {
	defaults := kb.defaultBinds(a)
	q := kb.filter.text
	names := a.input.allKnownActions()
	rows := make([]keybindRow, 0, len(a.cfg.Keybinds)+len(names))
	total := 0
	for _, name := range names {
		if name == "" || name == actionNone {
			continue
		}
		meta := actionMetaFor(name)
		matched := kb.bindingsForAction(a.cfg.Keybinds, name)
		defChords := kb.chordsForAction(defaults, name)
		if len(matched) == 0 && !hasParameterizedDefault(defaults, name) {
			total++
			hay := name + " " + meta.category + " " + meta.desc + " unbound"
			if _, ok := fuzzyMatch(q, hay); ok {
				rows = append(rows, keybindRow{
					action:   name,
					category: meta.category,
					custom:   len(defChords) > 0,
				})
			}
			continue
		}
		for _, b := range matched {
			total++
			argsTxt := formatKeybindArgs(b.Args)
			hay := name + " " + meta.category + " " + meta.desc + " " + b.Key + " " + argsTxt
			if _, ok := fuzzyMatch(q, hay); !ok {
				continue
			}
			rows = append(rows, keybindRow{
				action:   name,
				category: meta.category,
				chord:    b.Key,
				args:     maps.Clone(b.Args),
				argsText: argsTxt,
				custom:   !hasMatchingDefault(defaults, name, b.Key, b.Args),
			})
		}
		rows, total = appendUnboundParameterizedDefaults(rows, total, defaults, matched, &meta, q)
	}
	kb.rows = rows
	kb.totalCount = total
	if kb.cursor >= len(kb.rows) {
		kb.cursor = max(0, len(kb.rows)-1)
	}
}

func appendUnboundParameterizedDefaults(rows []keybindRow, total int, defaults, matched []ship.Keybind, meta *actionMeta, q string) (out []keybindRow, nextTotal int) {
	for _, d := range defaults {
		if d.Action != meta.name || len(d.Args) == 0 || hasBindingForArgs(matched, d.Args) {
			continue
		}
		total++
		argsTxt := formatKeybindArgs(d.Args)
		hay := meta.name + " " + meta.category + " " + meta.desc + " " + argsTxt + " unbound"
		if _, ok := fuzzyMatch(q, hay); ok {
			rows = append(rows, keybindRow{
				action:   meta.name,
				category: meta.category,
				args:     maps.Clone(d.Args),
				argsText: argsTxt,
				custom:   true,
			})
		}
	}
	return rows, total
}

func hasParameterizedDefault(defs []ship.Keybind, action string) bool {
	for _, d := range defs {
		if d.Action == action && len(d.Args) > 0 {
			return true
		}
	}
	return false
}

func hasBindingForArgs(binds []ship.Keybind, args map[string]string) bool {
	for _, b := range binds {
		if maps.Equal(b.Args, args) {
			return true
		}
	}
	return false
}

func (kb *hubKeybindsTab) bindingsForAction(binds []ship.Keybind, action string) []ship.Keybind {
	var out []ship.Keybind
	for _, b := range binds {
		if b.Action == action && b.Action != actionNone && b.Key != "" {
			out = append(out, b)
		}
	}
	return out
}

func (kb *hubKeybindsTab) chordsForAction(binds []ship.Keybind, action string) []string {
	var out []string
	for _, b := range binds {
		if b.Action == action && b.Action != actionNone && b.Key != "" {
			out = append(out, b.Key)
		}
	}
	return out
}

func hasMatchingDefault(defs []ship.Keybind, action, chord string, args map[string]string) bool {
	for _, d := range defs {
		if d.Action == action && d.Key == chord && maps.Equal(d.Args, args) {
			return true
		}
	}
	return false
}

func (kb *hubKeybindsTab) defaultBinds(a *App) []ship.Keybind {
	if a.opts.DefaultKeybinds != nil {
		return a.opts.DefaultKeybinds()
	}
	return nil
}

func (kb *hubKeybindsTab) draw(scr uv.Screen, body uv.Rectangle, mp *modalPalette, a *App, hits *HitMap) {
	if body.Empty() {
		return
	}
	top := body.Min.Y
	if kb.capturing {
		kb.drawCaptureBanner(scr, uv.Rect(body.Min.X+1, top, max(1, body.Dx()-2), 1), mp, a, hits)
	} else {
		filterRect := uv.Rect(body.Min.X+1, top, max(1, body.Dx()-2), 1)
		kb.filter.drawWithState(scr, filterRect, mp, hits, &modalFilterBarOpts{
			prefix:      "/ ",
			placeholder: "filter actions or chords…",
			active:      kb.filtering,
			countText:   fmt.Sprintf("%d/%d", len(kb.rows), kb.totalCount),
			onActivate: func() {
				kb.confirmResetAll = false
				kb.filtering = true
				a.loop.markFrameDirty()
			},
			onClear: func() {
				kb.filter.clear()
				kb.filtering = false
				kb.cursor = 0
				kb.refresh(a)
				a.loop.markFrameDirty()
			},
		})
	}

	listTop := top + 2
	if body.Dy() <= 3 {
		listTop = top + 1
	}
	visible := modalListVisibleRows(body.Max.Y, listTop)
	kb.drawList(scr, uv.Rect(body.Min.X, listTop, body.Dx(), visible), mp, a, hits)
	badge, hints := kb.statusBar()
	drawModalStatusBar(scr, body, badge, hints, mp)
}

func (kb *hubKeybindsTab) drawList(scr uv.Screen, fullList uv.Rectangle, mp *modalPalette, a *App, hits *HitMap) {
	visible := fullList.Dy()
	kb.lastVisible = visible
	contentRect, vscrollRect, hasBar := splitModalListRect(fullList, len(kb.rows), visible)
	kb.scroll = clampListScroll(kb.cursor, kb.scroll, len(kb.rows), visible)
	if len(kb.rows) == 0 {
		drawTextAt(scr, contentRect.Min.X+2, fullList.Min.Y, max(1, contentRect.Dx()-4), "No matching keybinds.", uv.Style{Fg: mp.mutedFg, Bg: mp.boxBg})
	} else {
		for row := range visible {
			idx := kb.scroll + row
			if idx >= len(kb.rows) {
				break
			}
			kb.drawRow(scr, uv.Rect(contentRect.Min.X, fullList.Min.Y+row, contentRect.Dx(), 1), idx, mp)
		}
	}
	drawModalListControls(scr, hits, mp, &modalListControls{
		full: fullList, content: contentRect, vscroll: vscrollRect, hasBar: hasBar,
		scroll: kb.scroll, total: len(kb.rows), totalFn: func() int { return len(kb.rows) }, visible: visible,
		onScroll: func(next int) {
			kb.scroll = next
			kb.cursor = modalListScrollCursor(kb.cursor, next, len(kb.rows), visible)
		},
		onPress: func(idx int) func() {
			target := kb.rows[idx]
			argsCopy := maps.Clone(target.args)
			return func() { kb.captureByIdentity(a, &target, argsCopy) }
		},
		onWheel: func(delta int) {
			if delta > 0 {
				kb.cursor = max(0, kb.cursor-1)
			} else {
				kb.cursor = min(max(0, len(kb.rows)-1), kb.cursor+1)
			}
			a.loop.markFrameDirty()
		},
		onRedraw: a.loop.markFrameDirty,
	})
}

func (kb *hubKeybindsTab) captureByIdentity(a *App, target *keybindRow, argsCopy map[string]string) {
	if kb.capturing {
		return
	}
	for i := range kb.rows {
		r := &kb.rows[i]
		if r.action != target.action || r.chord != target.chord || !maps.Equal(r.args, argsCopy) {
			continue
		}
		kb.filtering = false
		kb.confirmResetAll = false
		kb.cursor = i
		kb.beginCapture(r)
		a.loop.markFrameDirty()
		return
	}
}

func (kb *hubKeybindsTab) statusBar() (badge modalBadgeKind, hints string) {
	switch {
	case kb.capturing && kb.pendingConflict != "":
		return modalBadgeConfirm, fmt.Sprintf("Conflict with %s — Enter replace · Esc cancel", kb.pendingConflict)
	case kb.capturing:
		return modalBadgeCapture, "Press new key chord · Alt+P toggle prefix+ · Esc cancel"
	case kb.filtering:
		return modalBadgeSearch, modalHintSearchLock
	case kb.confirmResetAll:
		return modalBadgeConfirm, "Press Shift+R again to reset ALL keybinds to defaults"
	case kb.filter.text != "":
		return modalBadgeFiltered, "Enter edit · a add · / search · x unbind · r reset · Esc clear"
	default:
		return modalBadgeNone, "Enter edit · a add · / search · x unbind · r reset · R all · Esc/q close"
	}
}

func (kb *hubKeybindsTab) drawCaptureBanner(scr uv.Screen, r uv.Rectangle, mp *modalPalette, a *App, hits *HitMap) {
	fillRect(scr, r, uv.Style{Fg: mp.activeFg, Bg: mp.activeBg})
	target := kb.captureRow.action
	if kb.captureRow.argsText != "" {
		target += " (" + kb.captureRow.argsText + ")"
	}
	msg := fmt.Sprintf(" Press chord for %s (prefix+: %v)", target, kb.capturePrefix)
	if kb.captureAdd {
		msg = fmt.Sprintf(" Add chord for %s (prefix+: %v)", target, kb.capturePrefix)
	}
	if kb.pendingConflict != "" {
		msg = fmt.Sprintf(" %s already bound to %s — Enter replace / Esc cancel", kb.pendingChord, kb.pendingConflict)
	}
	drawTextAt(scr, r.Min.X, r.Min.Y, r.Dx(), truncateText(msg, r.Dx()), uv.Style{Fg: mp.activeFg, Bg: mp.activeBg, Attrs: uv.AttrBold})
	if hits != nil && kb.pendingConflict == "" && r.Dx() > 16 {
		btn := uv.Rect(r.Max.X-12, r.Min.Y, 12, 1)
		hits.OnClick(btn, func(_, _ int) {
			kb.capturePrefix = !kb.capturePrefix
			a.loop.markFrameDirty()
		})
	}
}

func (kb *hubKeybindsTab) drawRow(scr uv.Screen, r uv.Rectangle, idx int, mp *modalPalette) {
	item := &kb.rows[idx]
	sel := idx == kb.cursor
	hiMin, hiMax := drawModalRowBG(scr, r, sel, mp)
	x, maxX := r.Min.X+2, r.Max.X-2
	chord := "(unbound)"
	if item.chord != "" {
		chord = item.chord
	}
	if item.custom {
		chord = "• " + chord
	}
	cw := min(max(0, maxX-x-10), len([]rune(chord)))
	if cw > 0 {
		baseFg := mp.accentFg
		if item.chord == "" {
			baseFg = mp.mutedFg
		}
		rowCFg := ensureContrast(baseFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalMutedContrast)
		hlCFg := ensureContrast(baseFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalMutedContrast)
		cSt := mp.splitStyle(sel, hiMin, hiMax, rowCFg, hlCFg, 0)
		drawSplitRowText(scr, r, maxX-cw, cw, chord, &cSt)
	}
	avail := max(1, maxX-x-cw-2)
	label := item.action
	if item.argsText != "" {
		label += " (" + item.argsText + ")"
	}
	if item.category != "" {
		label += "  " + item.category
	}
	rowFg := ensureContrast(mp.primaryFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast)
	hlFg := ensureContrast(mp.cursorFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast)
	lSt := mp.splitStyle(sel, hiMin, hiMax, rowFg, hlFg, 0)
	drawSplitRowText(scr, r, x, avail, label, &lSt)
}

func (kb *hubKeybindsTab) beginCapture(row *keybindRow) {
	kb.capturing = true
	kb.captureAdd = false
	kb.confirmResetAll = false
	kb.awaitPrefixKey = false
	kb.captureRow = keybindRow{
		action:   row.action,
		category: row.category,
		chord:    row.chord,
		args:     maps.Clone(row.args),
		argsText: row.argsText,
		custom:   row.custom,
	}
	kb.pendingChord = ""
	kb.pendingConflict = ""
}

func (kb *hubKeybindsTab) beginAddCapture(row *keybindRow) {
	kb.beginCapture(row)
	kb.captureAdd = true
}

func (kb *hubKeybindsTab) handleKey(a *App, ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	if kb.capturing {
		kb.handleCaptureKey(a, ev)
		return true, false
	}
	if kb.filtering {
		kb.handleFilterKey(a, k)
		return true, false
	}
	if isPlainQ(k) && !kb.confirmResetAll {
		return true, true
	}
	return kb.handleNavKey(a, k)
}

func (kb *hubKeybindsTab) handleFilterKey(a *App, k uv.Key) {
	changed, isEnter, isEsc := kb.filter.handleKey(k)
	if isEsc {
		kb.filtering = false
		if kb.filter.text != "" {
			kb.filter.clear()
			kb.cursor = 0
			kb.refresh(a)
		}
		return
	}
	if isEnter {
		kb.filtering = false
		return
	}
	if changed {
		kb.cursor = 0
		kb.refresh(a)
	}
}

func (kb *hubKeybindsTab) handleNavKey(a *App, k uv.Key) (handled, closeModal bool) {
	if !isKeyRune(k, 'R') && (k.Code != 'r' || !k.Mod.Contains(uv.ModShift)) {
		kb.confirmResetAll = false
	}
	if k.Code == uv.KeyEscape {
		if kb.filter.text != "" {
			kb.filter.clear()
			kb.cursor = 0
			kb.refresh(a)
			return true, false
		}
		return true, true
	}
	if next, ok := modalPageNavKey(k, kb.cursor, len(kb.rows), kb.lastVisible, true); ok {
		kb.cursor = next
		return true, false
	}
	switch {
	case k.Code == uv.KeyUp || isLockFreePlain(k, 'k'):
		kb.cursor = max(0, kb.cursor-1)
	case k.Code == uv.KeyDown || isLockFreePlain(k, 'j'):
		kb.cursor = min(max(0, len(kb.rows)-1), kb.cursor+1)
	case isLockFreePlain(k, '/'):
		kb.filtering = true
	case isEnterKey(k):
		if kb.cursor >= 0 && kb.cursor < len(kb.rows) {
			kb.beginCapture(&kb.rows[kb.cursor])
		}
	default:
		kb.handleNavActionKey(a, k)
	}
	return true, false
}

func (kb *hubKeybindsTab) handleNavActionKey(a *App, k uv.Key) {
	switch {
	case isLockFreePlain(k, 'a'):
		if kb.cursor >= 0 && kb.cursor < len(kb.rows) {
			kb.beginAddCapture(&kb.rows[kb.cursor])
		}
	case k.Code == uv.KeyDelete || isLockFreePlain(k, 'x'):
		kb.unbindSelected(a)
	case isLockFreePlain(k, 'r'):
		kb.resetSelected(a)
	case isKeyRune(k, 'R') || (k.Code == 'r' && k.Mod.Contains(uv.ModShift)):
		if !kb.confirmResetAll {
			kb.confirmResetAll = true
			a.showToastNow("Press Shift+R again to reset all keybinds", false)
			return
		}
		kb.confirmResetAll = false
		kb.resetAll(a)
	}
}

func (kb *hubKeybindsTab) handleCaptureKey(a *App, ev uv.KeyPressEvent) {
	k := ev.Key()
	if isModifierOnlyKey(k.Code) {
		return
	}
	if k.Code == uv.KeyEscape && k.Mod&^(uv.ModCapsLock|uv.ModNumLock|uv.ModScrollLock) == 0 {
		kb.capturing = false
		kb.captureAdd = false
		kb.pendingChord = ""
		kb.pendingConflict = ""
		return
	}
	if kb.pendingConflict != "" {
		kb.confirmConflictKey(a, k)
		return
	}
	if k.Code == 'p' && k.Mod.Contains(uv.ModAlt) && !k.Mod.Contains(uv.ModCtrl) {
		kb.capturePrefix = !kb.capturePrefix
		return
	}
	if !kb.awaitPrefixKey && a.input.keymap != nil && a.input.keymap.isPrefix(ev) {
		kb.awaitPrefixKey = true
		kb.capturePrefix = true
		return
	}
	kb.commitCapturedChord(a, ev)
}

func (kb *hubKeybindsTab) confirmConflictKey(a *App, k uv.Key) {
	if isEnterKey(k) {
		kb.applyChord(a, &kb.captureRow, kb.pendingChord)
		kb.capturing = false
		kb.captureAdd = false
		kb.pendingChord = ""
		kb.pendingConflict = ""
	}
}

func (kb *hubKeybindsTab) commitCapturedChord(a *App, ev uv.KeyPressEvent) {
	k := ev.Key()
	withPrefix := kb.capturePrefix || kb.awaitPrefixKey
	kb.awaitPrefixKey = false
	// R4: direct (non-prefix) keybinds must use Ctrl/Alt/Super or F1..F12 so typing stays safe.
	if !withPrefix && !isSafeDirectKey(k) {
		a.showToastNow("Direct keybind must use Ctrl/Alt/Super or a function key", true)
		return
	}
	chord, ok := keyEventToCanonicalChord(ev, withPrefix, a.opts.NormalizeKey)
	if !ok {
		a.showToastNow("Invalid key chord", true)
		return
	}
	if owner, sameTarget := chordOwnerForEvent(a.cfg.Keybinds, chord, ev, withPrefix, &kb.captureRow, kb.captureAdd); owner != "" {
		if kb.captureAdd && sameTarget {
			a.showToastNow(fmt.Sprintf("Already bound to %s", owner), true)
			return
		}
		kb.pendingChord = chord
		kb.pendingConflict = owner
		a.showToastNow(fmt.Sprintf("Conflict: %s is bound to %s", chord, owner), true)
		return
	}
	kb.applyChord(a, &kb.captureRow, chord)
	kb.capturing = false
	kb.captureAdd = false
}

func chordOwnerForEvent(binds []ship.Keybind, chord string, ev uv.KeyPressEvent, withPrefix bool, target *keybindRow, adding bool) (owner string, sameTarget bool) {
	cands := make(map[string]bool)
	cands[chord] = true
	// Normalize CapsLock-without-Shift events so uppercased Text/ShiftedCode never
	// falsely collides with prefix+shift+<letter>.
	k := ev.Key()
	if !k.Mod.Contains(uv.ModCapsLock) || k.Mod.Contains(uv.ModShift) {
		for _, raw := range keyEventCandidates(ev) {
			if withPrefix {
				cands["prefix+"+raw] = true
			} else {
				cands[raw] = true
			}
		}
	}
	for _, b := range binds {
		if b.Action == "" || b.Action == actionNone || !cands[b.Key] {
			continue
		}
		// Skip the exact row currently being rebound (unless adding an alternate chord).
		if !adding && b.Action == target.action && b.Key == target.chord && maps.Equal(b.Args, target.args) {
			continue
		}
		same := b.Action == target.action && maps.Equal(b.Args, target.args)
		return b.Action, same
	}
	return "", false
}

func (kb *hubKeybindsTab) applyChord(a *App, row *keybindRow, chord string) {
	next := a.cfg.Clone()
	kept := make([]ship.Keybind, 0, len(next.Keybinds)+1)
	for _, b := range next.Keybinds {
		if b.Action == actionNone {
			continue
		}
		// Remove ONLY the specific row being edited (unless adding) and any conflicting chord.
		if b.Key == chord {
			continue
		}
		if !kb.captureAdd && row.chord != "" && b.Action == row.action && b.Key == row.chord && maps.Equal(b.Args, row.args) {
			continue
		}
		kept = append(kept, b)
	}
	kept = append(kept, ship.Keybind{Key: chord, Action: row.action, Args: maps.Clone(row.args)})
	next.Keybinds = kept
	pal := basePalette(&a.pal, &a.theme)
	if err := a.input.saveConfigWithRollback(&next, &pal); err == nil {
		a.showToastNow(fmt.Sprintf("Bound %s → %s", chord, row.action), false)
	}
	kb.refresh(a)
	for i := range kb.rows {
		if kb.rows[i].action == row.action && kb.rows[i].chord == chord && maps.Equal(kb.rows[i].args, row.args) {
			kb.cursor = i
			break
		}
	}
}

func (kb *hubKeybindsTab) unbindSelected(a *App) {
	if kb.cursor < 0 || kb.cursor >= len(kb.rows) {
		return
	}
	row := kb.rows[kb.cursor]
	if row.chord == "" {
		return
	}
	next := a.cfg.Clone()
	kept := make([]ship.Keybind, 0, len(next.Keybinds))
	for _, b := range next.Keybinds {
		if b.Action == actionNone {
			continue
		}
		if b.Action == row.action && b.Key == row.chord && maps.Equal(b.Args, row.args) {
			continue
		}
		kept = append(kept, b)
	}
	next.Keybinds = kept
	pal := basePalette(&a.pal, &a.theme)
	if err := a.input.saveConfigWithRollback(&next, &pal); err == nil {
		a.showToastNow(fmt.Sprintf("Unbound %s (%s)", row.chord, row.action), false)
	}
	kb.refresh(a)
}

func (kb *hubKeybindsTab) resetSelected(a *App) {
	if kb.cursor < 0 || kb.cursor >= len(kb.rows) {
		return
	}
	row := kb.rows[kb.cursor]
	defs := kb.defaultBinds(a)
	if len(defs) == 0 {
		return
	}
	targetDefs := matchingDefaultBinds(defs, row.action, row.args)
	if len(targetDefs) == 0 {
		return
	}
	// Warn/refuse if another action currently owns one of the default chords being restored.
	if chord, owner := findDefaultConflict(a.cfg.Keybinds, targetDefs, row.action); owner != "" {
		kb.beginCapture(&kb.rows[kb.cursor])
		kb.pendingChord = chord
		kb.pendingConflict = owner
		a.showToastNow(fmt.Sprintf("Conflict: default %s is bound to %s", chord, owner), true)
		return
	}
	next := a.cfg.Clone()
	kept := make([]ship.Keybind, 0, len(next.Keybinds))
	for _, b := range next.Keybinds {
		if b.Action == actionNone {
			continue
		}
		if len(row.args) > 0 {
			if b.Action == row.action && maps.Equal(b.Args, row.args) {
				continue
			}
		} else if b.Action == row.action {
			continue
		}
		kept = append(kept, b)
	}
	for _, d := range targetDefs {
		kept = append(kept, ship.Keybind{Key: d.Key, Action: d.Action, Args: maps.Clone(d.Args)})
	}
	next.Keybinds = kept
	pal := basePalette(&a.pal, &a.theme)
	if err := a.input.saveConfigWithRollback(&next, &pal); err == nil {
		a.showToastNow(fmt.Sprintf("Reset %s", row.action), false)
	}
	kb.refresh(a)
}

func matchingDefaultBinds(defs []ship.Keybind, action string, args map[string]string) []ship.Keybind {
	var out []ship.Keybind
	for _, d := range defs {
		if d.Action != action {
			continue
		}
		if len(args) > 0 && !maps.Equal(d.Args, args) {
			continue
		}
		out = append(out, d)
	}
	return out
}

func findDefaultConflict(cur, defs []ship.Keybind, action string) (chord, owner string) {
	for _, d := range defs {
		if d.Action != action {
			continue
		}
		for _, b := range cur {
			if b.Action == "" || b.Action == actionNone {
				continue
			}
			// Conflict even when another row has the same action with different Args
			// (e.g. select_tab index=1 owning prefix+3 conflicts with resetting index=3).
			if b.Action == action && maps.Equal(b.Args, d.Args) {
				continue
			}
			if b.Key == d.Key {
				return d.Key, b.Action
			}
		}
	}
	return "", ""
}

func (kb *hubKeybindsTab) resetAll(a *App) {
	defs := kb.defaultBinds(a)
	if len(defs) == 0 {
		return
	}
	next := a.cfg.Clone()
	next.Keybinds = make([]ship.Keybind, 0, len(defs))
	for _, d := range defs {
		next.Keybinds = append(next.Keybinds, ship.Keybind{Key: d.Key, Action: d.Action, Args: maps.Clone(d.Args)})
	}
	pal := basePalette(&a.pal, &a.theme)
	if err := a.input.saveConfigWithRollback(&next, &pal); err == nil {
		a.showToastNow("Reset all keybinds to defaults", false)
	}
	kb.refresh(a)
}

func (kb *hubKeybindsTab) handlePaste(a *App, raw string) bool {
	if kb.capturing || !kb.filtering {
		return true
	}
	if kb.filter.handlePaste(raw) {
		kb.cursor = 0
		kb.refresh(a)
	}
	return true
}
