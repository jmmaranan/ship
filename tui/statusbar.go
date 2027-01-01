package tui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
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

func (c *outerCompositor) drawStatusBar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	if area.Empty() {
		return
	}
	a := c.app
	fillRect(scr, area, uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})

	switch {
	case a.input.prefixArmed:
		c.drawModeStatusBar(scr, area, formatPrefixKey(a.cfg.PrefixKey)+" PREFIX", modePillFg(a.pal.Focus), a.pal.Focus, prefixModeHints(&a.cfg))
	case a.input.resizeMode:
		c.drawModeStatusBar(scr, area, "RESIZE", modePillFg(a.pal.Focus), a.pal.Focus, []statusHint{
			{"h/← j/↓ k/↑ l/→", "resize (2, Shift 6)"},
			{"=", "equalize"},
			{"Esc/Enter", "done"},
		})
	case a.input.scrollMode:
		pill := "SCROLL"
		if rt := a.activeRuntime(); rt != nil && rt.vt.ScrollOffset() > 0 {
			pill = "SCROLL +" + strconv.Itoa(rt.vt.ScrollOffset())
		}
		c.drawModeStatusBar(scr, area, pill, modePillFg(a.pal.Accent), a.pal.Accent, []statusHint{
			{hintKeyJK, hintDescLine},
			{"d/u", "half-page"},
			{"g/G", "top/end"},
			{"drag", "copy"},
			{hintKeyEscQ, "exit"},
		})
	case a.isMobileModeBar():
		c.drawMobileMenuBar(scr, area, hits)
	case a.panels.focus != panelNone:
		c.drawModeStatusBar(scr, area, panelName(a.panels.focus), modePillFg(a.pal.Focus), a.pal.Focus, a.panels.modeHints(a.panels.focus))
	default:
		c.drawIdleStatusBar(scr, area, hits)
	}
}

func modePillFg(bg color.Color) color.Color {
	ink := contrastInk(bg)
	pole := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}
	black := color.RGBA{R: 0x00, G: 0x00, B: 0x00, A: 255}
	if contrastRatio(black, bg) > contrastRatio(pole, bg) {
		pole = black
	}
	return ensureContrast(ink, bg, ink, pole, 4.5)
}

func (a *App) isMobileModeBar() bool {
	return a.isMobile()
}

const (
	hintKeyJK    = "j/k"
	hintDescLine = "line"
	hintKeyEsc   = "Esc"
	hintKeyEscQ  = "Esc/q"
	hintDescRef  = "ref"
	hintDescCls  = "close"
)

func panelModeHints(p panelID) []statusHint {
	navDesc, enterDesc := "move/fold", "open"
	var extra []statusHint
	switch p {
	case panelSpaces:
		extra = []statusHint{{"*", "pin"}, {"n", "new-space"}}
	case panelHerd:
		enterDesc = "focus"
		extra = []statusHint{{"*", "pin"}, {"u", "seen"}}
	case panelFiles:
		navDesc, enterDesc = "tree", "open"
		extra = []statusHint{{"/", "filter"}, {"@", hintDescRef}, {"e", "edit"}, {"O", "sys"}, {"r", "refresh"}}
	case panelFileViewer:
		return []statusHint{
			{hintKeyJK, hintDescLine},
			{"/", tabNameSearch},
			{"V", "select"},
			{"@", hintDescRef},
			{"w", "wrap"},
			{"v", "mode"},
			{"e", "edit"},
			{"O", "sys"},
			{hintKeyEsc, hintDescCls},
		}
	case panelChanges:
		enterDesc = "diff"
		extra = []statusHint{{"f", "reveal"}, {"/", "filter"}, {"S", "send"}, {"r", "refresh"}}
	case panelDiffViewer:
		return []statusHint{
			{hintKeyJK, hintDescLine},
			{"[/]", "hunk"},
			{"s", "staged"},
			{"c", "comment"},
			{"S", "send"},
			{"/", tabNameSearch},
			{"@", hintDescRef},
			{hintKeyEsc, hintDescCls},
		}
	default:
		return nil
	}
	hints := make([]statusHint, 0, 4+len(extra))
	hints = append(hints,
		statusHint{"hjkl/←↓↑→", navDesc},
		statusHint{"Tab", "panel"},
		statusHint{"Enter", enterDesc},
	)
	hints = append(hints, extra...)
	hints = append(hints, statusHint{hintKeyEscQ, "hide"})
	return hints
}

func (p *panelState) modeHints(id panelID) []statusHint {
	hints := panelModeHints(id)
	if len(hints) == 0 {
		return hints
	}
	if !p.app.isMobile() && isDrawerOrViewerPanel(id) {
		hints = appendZoomStatusHint(hints, p.drawerZoomed)
	}
	if id != panelFiles && id != panelChanges {
		return hints
	}
	last := statusHint{hintKeyEscQ, "hide"}
	switch {
	case p.drawer.filter.isActive(id):
		last = statusHint{hintKeyEsc, "clear"}
	case !p.app.isMobile() && (p.drawer.viewer.open || p.drawer.diff.open):
		last = statusHint{hintKeyEsc, hintDescCls}
	}
	hints[len(hints)-1] = last
	return hints
}

func prefixModeHints(cfg *ship.Config) []statusHint {
	var hints []statusHint
	add := func(key, desc string) {
		if key != "" {
			hints = append(hints, statusHint{key: key, desc: desc})
		}
	}
	sr := boundKeyForAction(cfg, "split_right", true)
	sd := boundKeyForAction(cfg, "split_down", true)
	switch {
	case sr != "" && sd != "":
		add(sr+"/"+sd, "split")
	case sr != "":
		add(sr, "split")
	case sd != "":
		add(sd, "split")
	}
	add(boundKeyForAction(cfg, actNewTab, true), hintLabelTab)
	nt, pt := boundKeyForAction(cfg, "next_tab", true), boundKeyForAction(cfg, "prev_tab", true)
	if nt != "" && pt != "" {
		add(nt+"/"+pt, "tabs")
	}
	add(focusChordHint(cfg), "focus")
	add(boundKeyForAction(cfg, "toggle_zoom", true), "zoom")
	add(firstBoundKeyForActions(cfg, []string{actToggleSpaces, actToggleSidebar}, true), "sidebar")
	add(boundKeyForAction(cfg, "resize_mode", true), "resize")
	add(boundKeyForAction(cfg, "scroll_mode", true), "scroll")
	add(boundKeyForAction(cfg, "close_pane", true), "close")
	add(boundKeyForAction(cfg, hintLabelDetach, true), hintLabelDetach)
	return hints
}

func focusChordHint(cfg *ship.Config) string {
	actions := []string{actFocusLeft, actFocusDown, actFocusUp, actFocusRight}
	var keys []string
	allSingle := true
	seen := make(map[string]bool, 4)
	for _, act := range actions {
		k := boundKeyForAction(cfg, act, true)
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

func firstBoundKeyForActions(cfg *ship.Config, actions []string, prefixedOnly bool) string {
	for _, act := range actions {
		if k := boundKeyForAction(cfg, act, prefixedOnly); k != "" {
			return k
		}
	}
	return ""
}

func boundKeyForAction(cfg *ship.Config, action string, prefixedOnly bool) string {
	for _, kb := range cfg.Keybinds {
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
			return formatPrefixKey(cfg.PrefixKey) + " " + shortKeyDisplay(rest)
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

func (c *outerCompositor) drawModeStatusBar(scr uv.Screen, area uv.Rectangle, pillText string, pillFg, pillBg uvColor, hints []statusHint) {
	a := c.app
	x := area.Min.X
	y := area.Min.Y
	if area.Dy() >= 3 {
		y = area.Min.Y + 1
	}
	x += drawPill(scr, x, y, area.Max.X-x, &pillSpec{
		text:    pillText,
		fg:      pillFg,
		bg:      pillBg,
		outerBg: a.theme.BarBg,
		bold:    true,
		style:   a.cfg.PillStyle,
	})
	if x < area.Max.X {
		x += drawTextAt(scr, x, y, area.Max.X-x, "  ", uv.Style{Bg: a.theme.BarBg})
	}
	keySt := uv.Style{Fg: focusTextFg(a.pal.Focus, a.theme.BarBg, a.pal.Text), Bg: a.theme.BarBg, Attrs: uv.AttrBold}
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

func (c *outerCompositor) drawIdleStatusBar(scr uv.Screen, area uv.Rectangle, hits *HitMap) {
	a := c.app
	pfx := formatPrefixKey(a.cfg.PrefixKey)
	rightHints := []statusHint{{pfx, "prefix"}}
	addIdle := func(actions []string, desc string) {
		if k := firstBoundKeyForActions(&a.cfg, actions, false); k != "" {
			rightHints = append(rightHints, statusHint{key: k, desc: desc})
		}
	}
	addIdle([]string{actNewTab}, hintLabelTab)
	addIdle([]string{actSplitRight}, "split")
	addIdle([]string{actToggleSpaces, actToggleSidebar}, "sidebar")
	addIdle([]string{actToggleFiles, actToggleDrawer}, "files")
	addIdle([]string{hintLabelDetach}, hintLabelDetach)

	triageReserved := c.drawStatusTriageBadges(scr, area, hits)
	rightMaxX := area.Max.X - triageReserved
	rightText := buildIdleHintText(rightHints, max(0, (rightMaxX-area.Min.X)/2+12))
	rightW := ansi.StringWidth(rightText)
	leftMax := rightMaxX - rightW - 2
	if leftMax < area.Min.X+8 {
		leftMax = rightMaxX
		rightW = 0
	}
	c.drawIdleStatusLeft(scr, area.Min.X+1, area.Min.Y, leftMax)
	if rightW > 0 {
		c.drawIdleStatusRight(scr, rightMaxX-rightW-1, area.Min.Y, rightMaxX, rightHints)
	}
}

type statusBadgeSeg struct {
	text    string
	fg      uvColor
	bg      uvColor
	onClick func(int, int)
}

func (c *outerCompositor) buildStatusTriageSegs() []statusBadgeSeg {
	a := c.app
	blocked, working, done := herdCounts(a.session)
	var segs []statusBadgeSeg
	if blocked > 0 {
		segs = append(segs, statusBadgeSeg{
			text:    fmt.Sprintf("! %d", blocked),
			fg:      a.theme.RedOnSubtle,
			bg:      a.theme.RedSubtle,
			onClick: func(_, _ int) { a.actionJumpAttention() },
		})
	}
	if working > 0 {
		frame := spinnerFrames[0]
		if a.cfg.AnimateSpinner {
			frame = spinnerFrames[a.panels.spinnerFrame%len(spinnerFrames)]
		}
		segs = append(segs, statusBadgeSeg{text: fmt.Sprintf("%s %d", frame, working), fg: a.theme.BlueOnSubtle, bg: a.theme.BlueSubtle})
	}
	if done > 0 {
		segs = append(segs, statusBadgeSeg{text: fmt.Sprintf("● %d", done), fg: a.theme.GreenOnSubtle, bg: a.theme.GreenSubtle})
	}
	return segs
}

func (c *outerCompositor) drawStatusTriageBadges(scr uv.Screen, area uv.Rectangle, hits *HitMap) int {
	a := c.app
	segs := c.buildStatusTriageSegs()
	totalW := 0
	for i, s := range segs {
		totalW += pillWidth(s.text, a.cfg.PillStyle)
		if i > 0 {
			totalW++
		}
	}
	if totalW == 0 || totalW+10 >= area.Dx() {
		return 0
	}
	x := area.Max.X - totalW - 1
	for i, s := range segs {
		if i > 0 {
			x++
		}
		startX := x
		w := drawPill(scr, x, area.Min.Y, area.Max.X-x, &pillSpec{
			text:    s.text,
			fg:      s.fg,
			bg:      s.bg,
			outerBg: a.theme.BarBg,
			bold:    true,
			style:   a.cfg.PillStyle,
		})
		if w > 0 && s.onClick != nil {
			hits.OnClick(uv.Rect(startX, area.Min.Y, w, 1), s.onClick)
		}
		x += w
	}
	return totalW + 2
}

func herdCounts(sess *ship.Session) (blocked, working, done int) {
	terms := sess.Terminals()
	for i := range terms {
		if !terms[i].IsLive() {
			continue
		}
		switch terms[i].TriageState() {
		case triageBlocked, triageError:
			blocked++
		case triageWorking:
			working++
		case triageDone:
			done++
		}
	}
	return blocked, working, done
}

func statusMachineDot(sess *ship.Session, th *themeTokens, machine string) uvColor {
	if machine == "" {
		return th.GreenOnSubtle
	}
	machines := sess.Machines()
	for i := range machines {
		if machines[i].Name == machine && machines[i].State != machineStateConn {
			return th.YellowOnSubtle
		}
	}
	return th.GreenOnSubtle
}

func (c *outerCompositor) drawIdleStatusLeft(scr uv.Screen, x, y, leftMax int) {
	if x >= leftMax {
		return
	}
	a := c.app
	x += drawTextAt(scr, x, y, leftMax-x, "◆", uv.Style{Fg: a.pal.Accent, Bg: a.theme.BarBg, Attrs: uv.AttrBold})
	x += drawTextAt(scr, x, y, leftMax-x, " ship · ", uv.Style{Fg: a.pal.Subtext, Bg: a.theme.BarBg})

	machine, spaceID, _, _ := a.session.ActiveCursor()
	mName := machine
	if mName == "" {
		mName = hostLabelLocal
	}
	x += drawTextAt(scr, x, y, leftMax-x, "● ", uv.Style{Fg: statusMachineDot(a.session, &a.theme, machine), Bg: a.theme.BarBg})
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

func (c *outerCompositor) drawIdleStatusRight(scr uv.Screen, rx, y, maxX int, hints []statusHint) {
	a := c.app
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
