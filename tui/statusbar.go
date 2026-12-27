package tui

import (
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const (
	hintLabelTab    = "tab"
	hintLabelDetach = "detach"
	hintSepDot      = " · "
)

type statusHint struct {
	key  string
	desc string
}

func (a *App) drawStatusBar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	if area.Empty() {
		return
	}
	_ = hits
	fillRect(scr, area, uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})

	switch {
	case a.prefixArmed:
		a.drawModeStatusBar(scr, area, formatPrefixKey(a.cfg.PrefixKey)+" PREFIX", a.pal.AccentFg, a.pal.Focus, a.prefixModeHints())
	case a.resizeMode:
		a.drawModeStatusBar(scr, area, "RESIZE", a.pal.AccentFg, a.pal.Focus, []statusHint{
			{"h/← j/↓ k/↑ l/→", "resize (2, Shift 6)"},
			{"=", "equalize"},
			{"Esc/Enter", "done"},
		})
	case a.scrollMode:
		pill := "SCROLL"
		if rt := a.activeRuntime(); rt != nil && rt.vt.ScrollOffset() > 0 {
			pill = "SCROLL +" + strconv.Itoa(rt.vt.ScrollOffset())
		}
		a.drawModeStatusBar(scr, area, pill, a.pal.AccentFg, a.pal.Accent, []statusHint{
			{"j/k", "line"},
			{"d/u", "half-page"},
			{"g/G", "top/end"},
			{"drag", "copy"},
			{"Esc/q", "exit"},
		})
	case a.sidebarFocus:
		a.drawModeStatusBar(scr, area, "SIDEBAR", a.pal.AccentFg, a.pal.Focus, []statusHint{
			{"j/k", "move"},
			{"Tab", "section"},
			{"Enter", "focus"},
			{"n", "new-space"},
			{"*", "pin"},
			{"Esc", "pane"},
		})
	default:
		a.drawIdleStatusBar(scr, area)
	}
}

func (a *App) prefixModeHints() []statusHint {
	var hints []statusHint
	add := func(key, desc string) {
		if key != "" {
			hints = append(hints, statusHint{key: key, desc: desc})
		}
	}
	sr := a.boundKeyForAction("split_right", true)
	sd := a.boundKeyForAction("split_down", true)
	switch {
	case sr != "" && sd != "":
		add(sr+"/"+sd, "split")
	case sr != "":
		add(sr, "split")
	case sd != "":
		add(sd, "split")
	}
	add(a.boundKeyForAction("new_tab", true), hintLabelTab)
	nt, pt := a.boundKeyForAction("next_tab", true), a.boundKeyForAction("prev_tab", true)
	if nt != "" && pt != "" {
		add(nt+"/"+pt, "tabs")
	}
	add(a.focusChordHint(), "focus")
	add(a.boundKeyForAction("toggle_zoom", true), "zoom")
	add(a.boundKeyForAction("toggle_sidebar", true), "sidebar")
	add(a.boundKeyForAction("resize_mode", true), "resize")
	add(a.boundKeyForAction("scroll_mode", true), "scroll")
	add(a.boundKeyForAction("close_pane", true), "close")
	add(a.boundKeyForAction(hintLabelDetach, true), hintLabelDetach)
	return hints
}

func (a *App) focusChordHint() string {
	actions := []string{"focus_left", "focus_down", "focus_up", "focus_right"}
	var keys []string
	allSingle := true
	seen := make(map[string]bool, 4)
	for _, act := range actions {
		k := a.boundKeyForAction(act, true)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if len([]rune(k)) != 1 {
			allSingle = false
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return ""
	}
	if allSingle && len(keys) == 4 {
		return strings.Join(keys, "")
	}
	return strings.Join(keys, "/")
}

func (a *App) boundKeyForAction(action string, prefixedOnly bool) string {
	for _, kb := range a.cfg.Keybinds {
		if kb.Action != action {
			continue
		}
		k := strings.TrimSpace(kb.Key)
		if prefixedOnly {
			if rest, ok := strings.CutPrefix(strings.ToLower(k), "prefix+"); ok {
				return shortKeyDisplay(rest)
			}
			continue
		}
		if rest, ok := strings.CutPrefix(strings.ToLower(k), "prefix+"); ok {
			return formatPrefixKey(a.cfg.PrefixKey) + " " + shortKeyDisplay(rest)
		}
		return formatPrefixKey(k)
	}
	return ""
}

func shortKeyDisplay(k string) string {
	switch k {
	case "bracketleft":
		return "["
	case "bracketright":
		return "]"
	case "minus":
		return "-"
	case "equal":
		return "="
	default:
		return k
	}
}

func (a *App) drawModeStatusBar(scr uv.Screen, area uv.Rectangle, pillText string, pillFg, pillBg uvColor, hints []statusHint) {
	x := area.Min.X
	y := area.Min.Y
	x += drawPill(scr, x, y, area.Max.X-x, pillText, pillFg, pillBg, a.theme.BarBg, true, a.cfg.PillStyle)
	if x < area.Max.X {
		x += drawTextAt(scr, x, y, area.Max.X-x, "  ", uv.Style{Bg: a.theme.BarBg})
	}
	keySt := uv.Style{Fg: a.pal.Focus, Bg: a.theme.BarBg, Attrs: uv.AttrBold}
	descSt := uv.Style{Fg: a.pal.Text, Bg: a.theme.BarBg}
	sepSt := uv.Style{Fg: a.theme.BarMuted, Bg: a.theme.BarBg}
	for i, h := range hints {
		sep := ""
		if i > 0 {
			sep = hintSepDot
		}
		fullW := ansi.StringWidth(sep) + ansi.StringWidth(h.key)
		if h.desc != "" {
			fullW += 1 + ansi.StringWidth(h.desc)
		}
		if area.Max.X-x < fullW {
			break
		}
		if sep != "" {
			x += drawTextAt(scr, x, y, area.Max.X-x, sep, sepSt)
		}
		x += drawTextAt(scr, x, y, area.Max.X-x, h.key, keySt)
		if h.desc != "" {
			x += drawTextAt(scr, x, y, area.Max.X-x, " "+h.desc, descSt)
		}
	}
}

func (a *App) drawIdleStatusBar(scr uv.Screen, area uv.Rectangle) {
	pfx := formatPrefixKey(a.cfg.PrefixKey)
	rightHints := []statusHint{{pfx, "prefix"}}
	addIdle := func(action, desc string) {
		if k := a.boundKeyForAction(action, false); k != "" {
			rightHints = append(rightHints, statusHint{key: k, desc: desc})
		}
	}
	addIdle("new_tab", hintLabelTab)
	addIdle("split_right", "split")
	addIdle("toggle_sidebar", "sidebar")
	addIdle("toggle_drawer", "files")
	addIdle(hintLabelDetach, hintLabelDetach)

	rightText := buildIdleHintText(rightHints, max(0, area.Dx()/2+12))
	rightW := ansi.StringWidth(rightText)
	leftMax := area.Max.X - rightW - 2
	if leftMax < area.Min.X+8 {
		leftMax = area.Max.X
		rightW = 0
	}
	a.drawIdleStatusLeft(scr, area.Min.X+1, area.Min.Y, leftMax)
	if rightW > 0 {
		a.drawIdleStatusRight(scr, area.Max.X-rightW-1, area.Min.Y, area.Max.X, rightHints)
	}
}

func (a *App) statusMachineDot(machine string) uvColor {
	if machine == "" {
		return a.theme.GreenOnSubtle
	}
	machines := a.session.Machines()
	for i := range machines {
		if machines[i].Name == machine && machines[i].State != "connected" {
			return a.theme.YellowOnSubtle
		}
	}
	return a.theme.GreenOnSubtle
}

func (a *App) drawIdleStatusLeft(scr uv.Screen, x, y, leftMax int) {
	if x >= leftMax {
		return
	}
	x += drawTextAt(scr, x, y, leftMax-x, "◆", uv.Style{Fg: a.pal.Accent, Bg: a.theme.BarBg, Attrs: uv.AttrBold})
	x += drawTextAt(scr, x, y, leftMax-x, " ship · ", uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})

	machine, spaceID, _, _ := a.session.ActiveCursor()
	mName := machine
	if mName == "" {
		mName = "local"
	}
	x += drawTextAt(scr, x, y, leftMax-x, "● ", uv.Style{Fg: a.statusMachineDot(machine), Bg: a.theme.BarBg})
	x += drawTextAt(scr, x, y, leftMax-x, truncateText(mName, 14), uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})

	if md, ok := a.session.Doc(machine); ok {
		if sp := findSpaceByID(md.Doc.Spaces, spaceID); sp != nil {
			x += drawTextAt(scr, x, y, leftMax-x, " › ", uv.Style{Fg: a.theme.BarMuted, Bg: a.theme.BarBg})
			x += drawTextAt(scr, x, y, leftMax-x, truncateText(sp.Name, 16), uv.Style{Fg: a.pal.Text, Bg: a.theme.BarBg, Attrs: uv.AttrBold})
		}
	}

	addr := a.activeTerminalAddr()
	if addr == "" || x+4 >= leftMax {
		return
	}
	cwd := ""
	if rt := a.runtimes[addr]; rt != nil {
		cwd = localReportedCwd(rt.vt.ReportedCwd())
	}
	if cwd == "" {
		if term, ok := a.session.Terminal(addr); ok {
			cwd = term.EffectiveCwd()
		}
	}
	if cwd == "" {
		return
	}
	x += drawTextAt(scr, x, y, leftMax-x, " · ", uv.Style{Fg: a.theme.BarMuted, Bg: a.theme.BarBg})
	drawTextAt(scr, x, y, leftMax-x, truncateText(shortenHomePath(cwd), max(1, leftMax-x)), uv.Style{Fg: a.theme.BarMuted, Bg: a.theme.BarBg})
}

func (a *App) drawIdleStatusRight(scr uv.Screen, rx, y, maxX int, hints []statusHint) {
	keySt := uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg}
	descSt := uv.Style{Fg: a.theme.BarMuted, Bg: a.theme.BarBg}
	barSt := uv.Style{Fg: a.theme.Hairline, Bg: a.theme.BarBg}
	for i, h := range hints {
		sep, st := "", descSt
		if i == 1 {
			sep, st = "  │  ", barSt
		} else if i > 1 {
			sep, st = hintSepDot, descSt
		}
		if rx+ansi.StringWidth(sep+h.key+" "+h.desc) > maxX-1 {
			break
		}
		if sep != "" {
			rx += drawTextAt(scr, rx, y, maxX-rx, sep, st)
		}
		rx += drawTextAt(scr, rx, y, maxX-rx, h.key, keySt)
		rx += drawTextAt(scr, rx, y, maxX-rx, " "+h.desc, descSt)
	}
}

func buildIdleHintText(hints []statusHint, maxW int) string {
	var b strings.Builder
	for i, h := range hints {
		sep := ""
		if i == 1 {
			sep = "  │  "
		} else if i > 1 {
			sep = hintSepDot
		}
		seg := sep + h.key + " " + h.desc
		if ansi.StringWidth(b.String())+ansi.StringWidth(seg) > maxW {
			break
		}
		b.WriteString(seg)
	}
	return b.String()
}

func formatPrefixKey(spec string) string {
	s := strings.TrimSpace(strings.ToLower(spec))
	if strings.HasPrefix(s, "ctrl+") {
		rest := strings.TrimPrefix(s, "ctrl+")
		if len(rest) == 1 {
			return "^" + strings.ToUpper(rest)
		}
		return "^" + rest
	}
	if s == "" {
		return "^B"
	}
	return s
}
