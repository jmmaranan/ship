package tui

import (
	"fmt"
	"image/color"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

type confirmKind uint8

const (
	confirmClosePane confirmKind = iota
	confirmCloseTab
	confirmDeleteSpace
)

type confirmModal struct {
	app      *App
	kind     confirmKind
	machine  string
	targetID string
	title    string
	summary  string
}

func (m *confirmModal) ID() string { return modalConfirmID }

func (m *confirmModal) Bounds(full uv.Rectangle) uv.Rectangle {
	if full.Empty() {
		return full
	}
	avail := full
	if m.app.isMobile() {
		if bh := mobileBottomBarHeight(full.Dy()); bh > 0 {
			avail = uv.Rect(full.Min.X, full.Min.Y, full.Dx(), full.Dy()-bh)
		}
	}
	if avail.Dx() < 24 || avail.Dy() < 6 {
		return avail
	}
	maxW := avail.Dx()
	if avail.Dx() >= 28 {
		maxW = avail.Dx() - 4
	}
	maxH := avail.Dy()
	if avail.Dy() >= 10 {
		maxH = avail.Dy() - 4
	}
	w := min(58, max(24, maxW))
	need := len(wrapWordsWidth(m.summary, max(1, w-6))) + 6
	h := min(max(8, need), max(5, maxH))
	x := avail.Min.X + (avail.Dx()-w)/2
	y := avail.Min.Y + (avail.Dy()-h)/2
	return uv.Rect(x, y, w, h)
}

func (m *confirmModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	mp := modalTextStyles(&m.app.pal, &m.app.theme)
	mp.borderStyle = m.app.cfg.BorderStyle
	box := m.Bounds(full)
	drawModalBackdropAndBox(scr, full, box, &mp, hits, func() {
		m.app.input.popModalNow(modalConfirmID)
	})
	inner := modalInnerRect(full, box)
	if inner.Dy() < 3 || inner.Dx() < 16 {
		return nil
	}
	m.drawHeader(scr, inner, &mp, hits)

	bodyTop := inner.Min.Y + 1
	if inner.Dy() >= 6 {
		bodyTop = inner.Min.Y + 2
	}
	btnRowY := inner.Max.Y - 1
	if btnRowY > bodyTop {
		maxLines := btnRowY - bodyTop
		if maxLines >= 3 {
			maxLines--
		}
		drawWrappedConfirmSummary(scr, inner, bodyTop, maxLines, m.summary, &mp)
	}
	m.drawButtons(scr, inner, btnRowY, &mp, hits)
	return nil
}

func (m *confirmModal) drawHeader(scr uv.Screen, inner uv.Rectangle, mp *modalPalette, hits *HitMap) {
	bar := uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), 1)
	fillRect(scr, bar, uv.Style{Fg: mp.primaryFg, Bg: mp.headerBg})
	x := bar.Min.X + 1
	cw := ansi.StringWidth(modalCloseLabel)
	titleMax := max(1, bar.Dx()-2)
	if bar.Dx() >= cw+8 {
		titleMax = max(1, bar.Dx()-cw-3)
		drawModalClosePill(scr, bar, mp, hits, func() {
			m.cancel()
		})
	}
	drawTextAt(scr, x, bar.Min.Y, titleMax, truncateText(m.title, titleMax), uv.Style{Fg: mp.headerAccentFg, Bg: mp.headerBg, Attrs: uv.AttrBold})
}

func drawWrappedConfirmSummary(scr uv.Screen, inner uv.Rectangle, topY, maxLines int, summary string, mp *modalPalette) {
	x := inner.Min.X + 2
	maxW := max(1, inner.Dx()-4)
	lines := wrapWordsWidth(summary, maxW)
	st := uv.Style{Fg: mp.primaryFg, Bg: mp.boxBg}
	for i := 0; i < len(lines) && i < maxLines; i++ {
		line := lines[i]
		if i == maxLines-1 && i < len(lines)-1 {
			line = truncateText(line+"…", maxW)
		}
		drawTextAt(scr, x, topY+i, maxW, line, st)
	}
}

func wrapWordsWidth(s string, maxW int) []string {
	if maxW <= 0 || s == "" {
		return nil
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	var out []string
	cur := words[0]
	for _, w := range words[1:] {
		cand := cur + " " + w
		if ansi.StringWidth(cand) <= maxW {
			cur = cand
			continue
		}
		out = append(out, cur)
		cur = w
	}
	out = append(out, cur)
	return out
}

func (m *confirmModal) drawButtons(scr uv.Screen, inner uv.Rectangle, y int, mp *modalPalette, hits *HitMap) {
	cancelLbl := " Cancel "
	confirmLbl := " Confirm/y "
	cw := ansi.StringWidth(cancelLbl)
	ow := ansi.StringWidth(confirmLbl)
	rightEdge := inner.Max.X - 1
	confirmX := max(inner.Min.X+1, rightEdge-ow)
	cancelX := max(inner.Min.X+1, confirmX-2-cw)

	pole := color.Color(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	if m.app.theme.isLight {
		pole = color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 255}
	}
	cancelBg := mp.inputBg
	cancelFg := ensureContrast(mp.inputFg, cancelBg, mp.primaryFg, pole, minModalTextContrast)
	confirmBg := firstColor(m.app.pal.Red, mp.inputBg)
	confirmFg := confirmButtonFg(confirmBg)

	if cancelX+cw <= confirmX {
		drawTextAt(scr, cancelX, y, cw, cancelLbl, uv.Style{Fg: cancelFg, Bg: cancelBg, Attrs: uv.AttrBold})
		if hits != nil {
			hits.OnClick(uv.Rect(cancelX, y, cw, 1), func(_, _ int) {
				m.cancel()
			})
		}
	}
	if confirmX+ow <= inner.Max.X {
		drawTextAt(scr, confirmX, y, ow, confirmLbl, uv.Style{Fg: confirmFg, Bg: confirmBg, Attrs: uv.AttrBold})
		if hits != nil {
			hits.OnClick(uv.Rect(confirmX, y, ow, 1), func(_, _ int) {
				m.confirm()
			})
		}
	}
}

func confirmButtonFg(confirmBg color.Color) color.Color {
	ink := contrastInk(confirmBg)
	if contrastRatio(ink, confirmBg) >= minModalTextContrast {
		return ink
	}
	black := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	if contrastRatio(black, confirmBg) >= contrastRatio(white, confirmBg) {
		return black
	}
	return white
}

func (m *confirmModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	switch {
	case isEnterKey(k) || isLockFreePlain(k, 'y'):
		m.confirm()
		return true, false
	case k.Code == uv.KeyEscape || isLockFreePlain(k, 'n') || isPlainQ(k):
		m.cancel()
		return true, false
	default:
		return true, false
	}
}

func (m *confirmModal) HandlePaste(_ uv.PasteEvent) bool {
	return true
}

func (m *confirmModal) cancel() {
	m.app.input.popModalNow(modalConfirmID)
}

func (m *confirmModal) confirm() {
	a := m.app
	kind, mach, id := m.kind, m.machine, m.targetID
	a.input.popModalNow(modalConfirmID)
	switch kind {
	case confirmClosePane:
		a.sync.closeNodeByID(mach, id)
	case confirmCloseTab:
		a.sync.closeTabByID(mach, id)
	case confirmDeleteSpace:
		a.sync.deleteSpaceByID(mach, id)
	}
	a.loop.markFrameDirty()
}

func (in *inputState) openConfirmModal(m *confirmModal) {
	in.popModalNow(modalConfirmID)
	in.drag = dragLatch{}
	in.pushModalNow(m)
}

func normalizeConfirmCloseMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case confirmAlways:
		return confirmAlways
	case confirmNever:
		return confirmNever
	default:
		return confirmSmart
	}
}

func isSmartRiskyTerminal(term *ship.Terminal) bool {
	if term == nil || !term.IsLive() || term.IsLost() {
		return false
	}
	if term.Keep || isAgentTerminal(term) {
		return true
	}
	spec, _ := detectProgramSpec(term)
	if spec.unicode != specShell.unicode {
		return true
	}
	return term.Foreground != nil && shellHasScriptArgs(term.Foreground.Argv)
}

func shellHasScriptArgs(argv []string) bool {
	if len(argv) <= 1 {
		return false
	}
	for _, arg := range argv[1:] {
		if arg == "" {
			continue
		}
		if arg == "-c" || !strings.HasPrefix(arg, "-") {
			return true
		}
		if !strings.HasPrefix(arg, "--") && strings.ContainsRune(arg[1:], 'c') {
			return true
		}
	}
	return false
}

func (in *inputState) shouldConfirmClosePane(term *ship.Terminal) bool {
	switch normalizeConfirmCloseMode(in.app.cfg.ConfirmClose) {
	case confirmNever:
		return false
	case confirmAlways:
		return term != nil && term.IsLive() && !term.IsLost()
	default:
		return isSmartRiskyTerminal(term)
	}
}

func (in *inputState) requestCloseFocusedPane() {
	a := in.app
	machine, _, tabID, nodeID := a.session.ActiveCursor()
	if nodeID == "" {
		return
	}
	addr := a.session.ActiveTerminalAddr()
	var termPtr *ship.Terminal
	if addr != "" {
		if t, ok := a.session.Terminal(addr); ok {
			termPtr = &t
		}
	}
	if !in.shouldConfirmClosePane(termPtr) {
		a.sync.closeNodeByID(machine, nodeID)
		return
	}
	summary := in.buildClosePaneSummary(machine, tabID, addr, termPtr)
	in.openConfirmModal(&confirmModal{
		app:      a,
		kind:     confirmClosePane,
		machine:  machine,
		targetID: nodeID,
		title:    "Close Pane",
		summary:  summary,
	})
}

func (in *inputState) buildClosePaneSummary(machine, tabID, addr string, term *ship.Terminal) string {
	label := "pane"
	name := addr
	if term != nil {
		switch {
		case isAgentTerminal(term) && term.Keep:
			label = "kept agent pane"
		case isAgentTerminal(term):
			label = "live agent pane"
		case term.Keep:
			label = "kept pane"
		default:
			label = "live pane"
		}
		if dn := term.DisplayName(); dn != "" {
			name = dn
		}
	}
	tabLabel := in.findTabLabel(machine, tabID)
	if tabLabel != "" {
		return fmt.Sprintf("Close %s %q (%s) in tab %s?", label, name, addr, tabLabel)
	}
	return fmt.Sprintf("Close %s %q (%s)?", label, name, addr)
}

func (in *inputState) tabStats(machine string, tb *ship.Tab) (liveCount, agentCount int, risky bool) {
	var leaves []ship.TilePlacement
	collectLeafTiles(tb.Root, machine, &leaves)
	for _, lf := range leaves {
		if lf.TerminalAddr == "" {
			continue
		}
		t, ok := in.app.session.Terminal(lf.TerminalAddr)
		if !ok || !t.IsLive() || t.IsLost() {
			continue
		}
		liveCount++
		if isAgentTerminal(&t) {
			agentCount++
		}
		if isSmartRiskyTerminal(&t) {
			risky = true
		}
	}
	return liveCount, agentCount, risky
}

func (in *inputState) shouldConfirmCloseTab(machine string, sp *ship.Space, tb *ship.Tab) bool {
	if sp == nil || tb == nil {
		return false
	}
	switch normalizeConfirmCloseMode(in.app.cfg.ConfirmClose) {
	case confirmNever:
		return false
	case confirmAlways:
		return true
	default:
		liveCount, _, risky := in.tabStats(machine, tb)
		if liveCount >= 2 || risky {
			return true
		}
		return in.app.sync.totalSpacesCount() == 1 && len(sp.Tabs) == 1
	}
}

func (in *inputState) requestCloseActiveTab() {
	machine, _, tabID, _ := in.app.session.ActiveCursor()
	in.requestCloseTab(machine, tabID)
}

func (in *inputState) requestCloseTab(machine, tabID string) {
	a := in.app
	if tabID == "" {
		return
	}
	sp, tb := in.findSpaceAndTab(machine, tabID)
	if tb == nil {
		return
	}
	if !in.shouldConfirmCloseTab(machine, sp, tb) {
		a.sync.closeTabByID(machine, tabID)
		return
	}
	liveCount, agentCount, _ := in.tabStats(machine, tb)
	tabLabel := in.findTabLabel(machine, tabID)
	lastSuffix := ""
	if a.sync.totalSpacesCount() == 1 && len(sp.Tabs) == 1 {
		lastSuffix = " (last remaining tab)"
	}
	summary := fmt.Sprintf("Close tab %q (%s)%s?", tabLabel, formatPaneCounts(liveCount, agentCount), lastSuffix)
	in.openConfirmModal(&confirmModal{
		app:      a,
		kind:     confirmCloseTab,
		machine:  machine,
		targetID: tabID,
		title:    "Close Tab",
		summary:  summary,
	})
}

func (in *inputState) requestDeleteActiveSpace() {
	a := in.app
	machine, spaceID, _, _ := a.session.ActiveCursor()
	if spaceID == "" {
		return
	}
	if normalizeConfirmCloseMode(a.cfg.ConfirmClose) == confirmNever {
		a.sync.deleteSpaceByID(machine, spaceID)
		return
	}
	md, ok := a.session.Doc(machine)
	if !ok {
		return
	}
	var sp *ship.Space
	for i := range md.Doc.Spaces {
		if md.Doc.Spaces[i].ID == spaceID {
			sp = &md.Doc.Spaces[i]
			break
		}
	}
	if sp == nil {
		return
	}
	liveCount, agentCount := 0, 0
	for i := range sp.Tabs {
		lc, ac, _ := in.tabStats(machine, &sp.Tabs[i])
		liveCount += lc
		agentCount += ac
	}
	name := sp.Name
	if name == "" {
		name = sp.ID
	}
	summary := fmt.Sprintf("Delete space %q (%d %s, %s)?", name, len(sp.Tabs), pluralWord(len(sp.Tabs), "tab", "tabs"), formatPaneCounts(liveCount, agentCount))
	in.openConfirmModal(&confirmModal{
		app:      a,
		kind:     confirmDeleteSpace,
		machine:  machine,
		targetID: spaceID,
		title:    "Delete Space",
		summary:  summary,
	})
}

func formatPaneCounts(live, agents int) string {
	s := fmt.Sprintf("%d %s", live, pluralWord(live, "live pane", "live panes"))
	if agents > 0 {
		s += fmt.Sprintf(", %d %s", agents, pluralWord(agents, "agent", "agents"))
	}
	return s
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (in *inputState) findSpaceAndTab(machine, tabID string) (*ship.Space, *ship.Tab) {
	md, ok := in.app.session.Doc(machine)
	if !ok {
		return nil, nil
	}
	for si := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[si]
		for ti := range sp.Tabs {
			if sp.Tabs[ti].ID == tabID {
				return sp, &sp.Tabs[ti]
			}
		}
	}
	return nil, nil
}

func (in *inputState) findTabLabel(machine, tabID string) string {
	a := in.app
	md, ok := a.session.Doc(machine)
	if !ok {
		return ""
	}
	for si := range md.Doc.Spaces {
		sp := &md.Doc.Spaces[si]
		for ti := range sp.Tabs {
			if sp.Tabs[ti].ID == tabID {
				return a.comp.resolvedTabName(machine, &sp.Tabs[ti], fmt.Sprintf("%d", ti+1))
			}
		}
	}
	return tabID
}
