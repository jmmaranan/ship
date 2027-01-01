package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type settingID uint8

const (
	setTheme settingID = iota
	setIconStyle
	setPillStyle
	setLayoutMode
	setStatusBar
	setSidebarVisible
	setSidebarWidth
	setDimInactive
	setAnimateSpinner
	setMouse
	setKittyGraphics
	setScrollbackLines
	setConfirmClose
	setNotifications
	setBellOnAlert
	setPrefixKey
	settingsCount
)

type settingRow struct {
	id    settingID
	label string
	desc  string
}

var settingsRows = []settingRow{
	{setTheme, "Theme", "Color palette (live preview)"},
	{setIconStyle, "Icon Style", "unicode / nerd / off"},
	{setPillStyle, "Pill Style", "tonal / nerd / plain"},
	{setLayoutMode, "Layout Mode", "auto / desktop / mobile"},
	{setStatusBar, "Status Bar", "Show bottom status bar"},
	{setSidebarVisible, "Sidebar Visible", "Show left SPACES/HERD sidebar"},
	{setSidebarWidth, "Sidebar Width", "Columns (18..60)"},
	{setDimInactive, "Dim Inactive Panes", "Dim unfocused terminal panes"},
	{setAnimateSpinner, "Animate Spinner", "Animate working agent indicators"},
	{setMouse, "Mouse", "Forward mouse events and clicks"},
	{setKittyGraphics, "Kitty Graphics", "Inline images via Kitty protocol"},
	{setScrollbackLines, "Scrollback Lines", "History lines per pane (100..100000)"},
	{setConfirmClose, "Confirm Close", "smart / always / never"},
	{setNotifications, "Notifications", "auto / osc / desktop / off"},
	{setBellOnAlert, "Alert Bell", "Emit BEL on alert notifications"},
	{setPrefixKey, "Prefix Key", "Multiplexer leader chord"},
}

var scrollbackSteps = []int{100, 500, 1000, 2000, 5000, 10000, 20000, 50000, 100000}

type hubSettingsTab struct {
	filter          modalLineInput
	filtering       bool
	rows            []settingRow
	cursor          int
	scroll          int
	lastVisible     int
	capturingPrefix bool
}

func (st *hubSettingsTab) init(a *App) {
	st.filter = modalLineInput{maxRunes: maxModalQueryRunes}
	st.refresh(a)
}

func (st *hubSettingsTab) refresh(a *App) {
	q := st.filter.text
	type scoredSetting struct {
		row   settingRow
		score int
	}
	matched := make([]scoredSetting, 0, len(settingsRows))
	for i := range settingsRows {
		item := settingsRows[i]
		hay := item.label + " " + item.desc + " " + st.valueLabel(a, item.id)
		if sc, ok := fuzzyMatch(q, hay); ok {
			matched = append(matched, scoredSetting{row: item, score: sc})
		}
	}
	if q != "" {
		sort.SliceStable(matched, func(i, j int) bool {
			return matched[i].score > matched[j].score
		})
	}
	rows := make([]settingRow, len(matched))
	for i := range matched {
		rows[i] = matched[i].row
	}
	st.rows = rows
	if st.cursor >= len(st.rows) {
		st.cursor = max(0, len(st.rows)-1)
	}
}

func (st *hubSettingsTab) valueLabel(a *App, id settingID) string {
	switch id {
	case setTheme:
		return a.cfg.Theme
	case setIconStyle:
		return a.cfg.IconStyle
	case setPillStyle:
		return a.cfg.PillStyle
	case setLayoutMode:
		return a.cfg.LayoutMode
	case setStatusBar:
		return boolLabel(a.cfg.StatusBar)
	case setSidebarVisible:
		return boolLabel(a.cfg.SidebarVisible)
	case setSidebarWidth:
		return strconv.Itoa(a.cfg.SidebarWidth)
	case setDimInactive:
		return boolLabel(a.cfg.DimInactivePanes)
	case setAnimateSpinner:
		return boolLabel(a.cfg.AnimateSpinner)
	case setMouse:
		return boolLabel(a.cfg.Mouse)
	case setKittyGraphics:
		return boolLabel(a.cfg.KittyGraphics)
	case setScrollbackLines:
		return strconv.Itoa(a.cfg.ScrollbackLines)
	case setPrefixKey:
		if st.capturingPrefix {
			return "Press chord…"
		}
		return a.cfg.PrefixKey
	default:
		return st.behaviorValueLabel(a, id)
	}
}

func (st *hubSettingsTab) behaviorValueLabel(a *App, id settingID) string {
	switch id {
	case setConfirmClose:
		if a.cfg.ConfirmClose == "" {
			return confirmSmart
		}
		return a.cfg.ConfirmClose
	case setNotifications:
		if a.cfg.Notifications == "" {
			return layoutModeAuto
		}
		return a.cfg.Notifications
	case setBellOnAlert:
		return boolLabel(a.cfg.BellOnAlert)
	default:
		return ""
	}
}

func boolLabel(v bool) string {
	if v {
		return "on"
	}
	return iconStyleOff
}

func (st *hubSettingsTab) draw(scr uv.Screen, body uv.Rectangle, mp *modalPalette, a *App, hits *HitMap) {
	if body.Empty() {
		return
	}
	top := body.Min.Y
	filterRect := uv.Rect(body.Min.X+1, top, max(1, body.Dx()-2), 1)
	st.filter.drawWithState(scr, filterRect, mp, hits, &modalFilterBarOpts{
		prefix:      "/ ",
		placeholder: "filter settings…",
		active:      st.filtering,
		countText:   fmt.Sprintf("%d/%d", len(st.rows), len(settingsRows)),
		onActivate: func() {
			if !st.capturingPrefix {
				st.filtering = true
				a.loop.markFrameDirty()
			}
		},
		onClear: func() {
			st.filter.clear()
			st.filtering = false
			st.cursor = 0
			st.refresh(a)
			a.loop.markFrameDirty()
		},
	})

	listTop := top + 2
	if body.Dy() <= 3 {
		listTop = top + 1
	}
	visible := modalListVisibleRows(body.Max.Y, listTop)
	st.drawList(scr, uv.Rect(body.Min.X, listTop, body.Dx(), visible), mp, a, hits)
	badge, hints := st.statusBar()
	drawModalStatusBar(scr, body, badge, hints, mp)
}

func (st *hubSettingsTab) drawList(scr uv.Screen, fullList uv.Rectangle, mp *modalPalette, a *App, hits *HitMap) {
	visible := fullList.Dy()
	st.lastVisible = visible
	contentRect, vscrollRect, hasBar := splitModalListRect(fullList, len(st.rows), visible)
	st.scroll = clampListScroll(st.cursor, st.scroll, len(st.rows), visible)
	if len(st.rows) == 0 {
		drawTextAt(scr, contentRect.Min.X+2, fullList.Min.Y, max(1, contentRect.Dx()-4), "No matching settings.", uv.Style{Fg: mp.mutedFg, Bg: mp.boxBg})
	} else {
		for row := range visible {
			idx := st.scroll + row
			if idx >= len(st.rows) {
				break
			}
			st.drawRow(scr, uv.Rect(contentRect.Min.X, fullList.Min.Y+row, contentRect.Dx(), 1), idx, mp, a)
		}
	}
	drawModalListControls(scr, hits, mp, &modalListControls{
		full: fullList, content: contentRect, vscroll: vscrollRect, hasBar: hasBar,
		scroll: st.scroll, total: len(st.rows), totalFn: func() int { return len(st.rows) }, visible: visible,
		onScroll: func(next int) {
			st.scroll = next
			st.cursor = modalListScrollCursor(st.cursor, next, len(st.rows), visible)
		},
		onPress: func(idx int) func() {
			id := st.rows[idx].id
			return func() {
				for i := range st.rows {
					if st.rows[i].id != id {
						continue
					}
					st.filtering = false
					st.cursor = i
					st.adjust(a, id, 1)
					a.loop.markFrameDirty()
					return
				}
			}
		},
		onWheel: func(delta int) {
			if delta > 0 {
				st.cursor = max(0, st.cursor-1)
			} else {
				st.cursor = min(max(0, len(st.rows)-1), st.cursor+1)
			}
			a.loop.markFrameDirty()
		},
		onRedraw: a.loop.markFrameDirty,
	})
}

func (st *hubSettingsTab) statusBar() (badge modalBadgeKind, hints string) {
	switch {
	case st.capturingPrefix:
		return modalBadgeCapture, "Press new prefix chord (e.g. ctrl+b, ctrl+a) · Esc cancel"
	case st.filtering:
		return modalBadgeSearch, modalHintSearchLock
	case st.filter.text != "":
		return modalBadgeFiltered, "↑/↓ move · ←/→ change · / search · Esc clear"
	default:
		return modalBadgeNone, "↑/↓ move · ←/→ or Enter change · / search · Esc/q close"
	}
}

func (st *hubSettingsTab) drawRow(scr uv.Screen, r uv.Rectangle, idx int, mp *modalPalette, a *App) {
	item := &st.rows[idx]
	sel := idx == st.cursor
	hiMin, hiMax := drawModalRowBG(scr, r, sel, mp)
	x := r.Min.X + 2
	maxX := r.Max.X - 2
	val := "‹ " + st.valueLabel(a, item.id) + " ›"
	if item.id == setPrefixKey && st.capturingPrefix {
		val = st.valueLabel(a, item.id)
	}
	vw := min(max(10, maxX-x-12), len([]rune(val)))
	if vw > 0 {
		rowVFg := ensureContrast(mp.accentFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast)
		hlVFg := ensureContrast(mp.accentFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast)
		vSt := mp.splitStyle(sel, hiMin, hiMax, rowVFg, hlVFg, uv.AttrBold)
		drawSplitRowText(scr, r, maxX-vw, vw, val, &vSt)
	}
	avail := max(1, maxX-x-vw-2)
	title := item.label
	if avail > len(title)+10 {
		title += "  " + item.desc
	}
	rowFg := ensureContrast(mp.primaryFg, mp.rowBg, mp.primaryFg, mp.primaryFg, minModalTextContrast)
	hlFg := ensureContrast(mp.cursorFg, mp.cursorBg, mp.cursorFg, mp.cursorFg, minModalTextContrast)
	tSt := mp.splitStyle(sel, hiMin, hiMax, rowFg, hlFg, 0)
	drawSplitRowText(scr, r, x, avail, title, &tSt)
}

func (st *hubSettingsTab) handleKey(a *App, ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	if st.capturingPrefix {
		st.handlePrefixCapture(a, ev)
		return true, false
	}
	if st.filtering {
		st.handleFilterKey(a, k)
		return true, false
	}
	if isPlainQ(k) {
		return true, true
	}
	return st.handleNavKey(a, k)
}

func (st *hubSettingsTab) handleNavKey(a *App, k uv.Key) (handled, closeModal bool) {
	if next, ok := modalPageNavKey(k, st.cursor, len(st.rows), st.lastVisible, true); ok {
		st.cursor = next
		return true, false
	}
	switch {
	case k.Code == uv.KeyEscape:
		if st.filter.text != "" {
			st.filter.clear()
			st.cursor = 0
			st.refresh(a)
			return true, false
		}
		return true, true
	case isLockFreePlain(k, '/'):
		st.filtering = true
	case k.Code == uv.KeyUp || isLockFreePlain(k, 'k'):
		st.cursor = max(0, st.cursor-1)
	case k.Code == uv.KeyDown || isLockFreePlain(k, 'j'):
		st.cursor = min(max(0, len(st.rows)-1), st.cursor+1)
	case k.Code == uv.KeyLeft || isLockFreePlain(k, 'h'):
		st.adjustSelected(a, -1)
	case k.Code == uv.KeyRight || isLockFreePlain(k, 'l') || isEnterKey(k) || k.Code == uv.KeySpace:
		st.adjustSelected(a, 1)
	}
	return true, false
}

func (st *hubSettingsTab) adjustSelected(a *App, dir int) {
	if len(st.rows) == 0 {
		return
	}
	st.adjust(a, st.rows[st.cursor].id, dir)
}

func (st *hubSettingsTab) handleFilterKey(a *App, k uv.Key) {
	changed, isEnter, isEsc := st.filter.handleKey(k)
	if isEsc {
		st.filtering = false
		if st.filter.text != "" {
			st.filter.clear()
			st.cursor = 0
			st.refresh(a)
		}
		return
	}
	if isEnter {
		st.filtering = false
		return
	}
	if changed {
		st.cursor = 0
		st.refresh(a)
	}
}

func (st *hubSettingsTab) handlePaste(a *App, content string) bool {
	if !st.filtering {
		return true
	}
	if st.filter.handlePaste(content) {
		st.cursor = 0
		st.refresh(a)
	}
	return true
}

func isSafeDirectKey(k uv.Key) bool {
	mods := k.Mod &^ (uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock)
	if mods.Contains(uv.ModCtrl) || mods.Contains(uv.ModAlt) || mods.Contains(uv.ModSuper) {
		return true
	}
	return functionKeyName(k.Code) != ""
}

func isSafePrefixKey(k uv.Key) bool {
	if !isSafeDirectKey(k) {
		return false
	}
	mods := k.Mod &^ (uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock)
	// Refuse Ctrl+I (Tab), Ctrl+M (Enter), and Ctrl+[ (Esc) in legacy terminals.
	if mods == uv.ModCtrl && (k.Code == 'i' || k.Code == 'm' || k.Code == '[') {
		return false
	}
	return true
}

func (st *hubSettingsTab) handlePrefixCapture(a *App, ev uv.KeyPressEvent) {
	k := ev.Key()
	if isModifierOnlyKey(k.Code) {
		return
	}
	if k.Code == uv.KeyEscape && k.Mod&^(uv.ModCapsLock|uv.ModNumLock|uv.ModScrollLock) == 0 {
		st.capturingPrefix = false
		return
	}
	if !isSafePrefixKey(k) {
		a.showToastNow("Prefix key must use Ctrl/Alt/Super or a function key", true)
		return
	}
	chord, ok := keyEventToCanonicalChord(ev, false, a.opts.NormalizeKey)
	if !ok {
		a.showToastNow("Invalid prefix key chord", true)
		return
	}
	next := a.cfg.Clone()
	next.PrefixKey = chord
	pal := a.pal
	if err := a.input.saveConfigWithRollback(&next, &pal); err == nil {
		a.showToastNow(fmt.Sprintf("Prefix key set to %s", chord), false)
	}
	st.capturingPrefix = false
}

func (st *hubSettingsTab) adjust(a *App, id settingID, dir int) {
	if id == setPrefixKey {
		st.capturingPrefix = true
		return
	}
	next := a.cfg.Clone()
	pal := a.pal
	if id == setTheme {
		if !st.applyThemeStep(a, &next, &pal, dir) {
			return
		}
	} else {
		applyNonThemeSetting(&next, id, dir)
	}
	_ = a.input.saveConfigWithRollback(&next, &pal)
}

func (st *hubSettingsTab) applyThemeStep(a *App, next *ship.Config, pal *ship.Palette, dir int) bool {
	names := []string{"catppuccin"}
	if a.opts.ThemeNames != nil {
		if n := a.opts.ThemeNames(); len(n) > 0 {
			names = n
		}
	}
	next.Theme = cycleOptionNormalized(names, next.Theme, dir)
	if a.opts.ResolveTheme == nil {
		return true
	}
	resolved, err := a.opts.ResolveTheme(next.Theme)
	if err != nil {
		a.showToastNow(fmt.Sprintf("Theme %q failed: %v", next.Theme, err), true)
		return false
	}
	*pal = normalizePalette(&resolved)
	return true
}

func applyNonThemeSetting(next *ship.Config, id settingID, dir int) {
	switch id {
	case setIconStyle:
		next.IconStyle = cycleOption([]string{iconStyleUnicode, iconStyleNerd, iconStyleOff}, next.IconStyle, dir)
	case setPillStyle:
		next.PillStyle = cycleOption([]string{pillStyleTonal, pillStyleNerd, pillStylePlain}, next.PillStyle, dir)
	case setLayoutMode:
		next.LayoutMode = cycleOption([]string{layoutModeAuto, layoutModeDesktop, "mobile"}, next.LayoutMode, dir)
	case setStatusBar:
		next.StatusBar = !next.StatusBar
	case setSidebarVisible:
		next.SidebarVisible = !next.SidebarVisible
	case setSidebarWidth:
		next.SidebarWidth = max(18, min(60, next.SidebarWidth+dir*2))
	case setDimInactive:
		next.DimInactivePanes = !next.DimInactivePanes
	case setAnimateSpinner:
		next.AnimateSpinner = !next.AnimateSpinner
	case setMouse:
		next.Mouse = !next.Mouse
	case setKittyGraphics:
		next.KittyGraphics = !next.KittyGraphics
	case setScrollbackLines:
		next.ScrollbackLines = cycleIntStep(scrollbackSteps, next.ScrollbackLines, dir)
	case setConfirmClose:
		next.ConfirmClose = cycleOption([]string{confirmSmart, confirmAlways, confirmNever}, next.ConfirmClose, dir)
	case setNotifications:
		next.Notifications = cycleOption([]string{layoutModeAuto, "osc", layoutModeDesktop, iconStyleOff}, next.Notifications, dir)
	case setBellOnAlert:
		next.BellOnAlert = !next.BellOnAlert
	}
}

func cycleOptionNormalized(opts []string, cur string, dir int) string {
	if len(opts) == 0 {
		return cur
	}
	normCur := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(cur)), "-", "_")
	idx := 0
	for i, o := range opts {
		if strings.ReplaceAll(strings.ToLower(strings.TrimSpace(o)), "-", "_") == normCur {
			idx = i
			break
		}
	}
	return opts[(idx+dir+len(opts))%len(opts)]
}

func cycleOption(opts []string, cur string, dir int) string {
	if len(opts) == 0 {
		return cur
	}
	idx := 0
	for i, o := range opts {
		if o == cur {
			idx = i
			break
		}
	}
	return opts[(idx+dir+len(opts))%len(opts)]
}

func cycleIntStep(steps []int, cur, dir int) int {
	if len(steps) == 0 {
		return cur
	}
	if dir > 0 {
		for _, s := range steps {
			if s > cur {
				return s
			}
		}
		return steps[len(steps)-1]
	}
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i] < cur {
			return steps[i]
		}
	}
	return steps[0]
}
