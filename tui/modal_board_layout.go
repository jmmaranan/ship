package tui

import (
	"image/color"
	"math"
	"sort"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

type boardCardLoc struct {
	spaceKey   string
	spaceName  string
	spaceLabel string
	spaceOrder int
	tabName    string
	breadcrumb string
}

type boardLocCtx struct {
	machine       string
	activeMachine string
	activeSpaceID string
	nextOrder     int
	out           map[string]boardCardLoc
}

type boardVisualSpan struct {
	startLine  int
	height     int
	revealLine int
	headerLine int
}

type boardWsHeader struct {
	line    int
	name    string
	machine string
	label   string
}

type boardVisualLayout struct {
	spans      []boardVisualSpan
	headers    []boardWsHeader
	totalLines int
}

// accVisualLayout aliases boardVisualLayout so callers and tests share one type.
type accVisualLayout = boardVisualLayout

func (m *boardModal) buildLocations() map[string]boardCardLoc {
	a := m.app
	activeMachine, activeSpaceID, _, _ := a.session.ActiveCursor()
	out := make(map[string]boardCardLoc)
	machines := a.session.Machines()
	all := make([]string, 0, 1+len(machines))
	all = append(all, "")
	for i := range machines {
		all = append(all, machines[i].Name)
	}
	ctx := boardLocCtx{
		activeMachine: activeMachine,
		activeSpaceID: activeSpaceID,
		nextOrder:     1,
		out:           out,
	}
	for _, mach := range all {
		md, ok := a.session.Doc(mach)
		if !ok {
			continue
		}
		ctx.machine = mach
		m.collectDocLocations(&md.Doc, &ctx)
	}
	return out
}

func (m *boardModal) collectDocLocations(doc *ship.LayoutDoc, ctx *boardLocCtx) {
	for i := range doc.Spaces {
		sp := &doc.Spaces[i]
		spName := spaceDisplayName(sp)
		spaceKey := ctx.machine + "\x00" + sp.ID
		spaceLabel := spName
		if ctx.machine != "" {
			spaceLabel = spName + " ◦ " + ctx.machine
		}
		order := 0
		if ctx.machine != ctx.activeMachine || sp.ID != ctx.activeSpaceID {
			order = ctx.nextOrder
			ctx.nextOrder++
		}
		for j := range sp.Tabs {
			tb := &sp.Tabs[j]
			tbName := m.app.comp.resolvedTabName(ctx.machine, tb, strconv.Itoa(j+1))
			loc := boardCardLoc{
				spaceKey:   spaceKey,
				spaceName:  spName,
				spaceLabel: spaceLabel,
				spaceOrder: order,
				tabName:    tbName,
				breadcrumb: spName + " / " + tbName,
			}
			var leaves []ship.TilePlacement
			collectLeafTiles(tb.Root, ctx.machine, &leaves)
			for _, lf := range leaves {
				if _, exists := ctx.out[lf.TerminalAddr]; !exists {
					ctx.out[lf.TerminalAddr] = loc
				}
			}
		}
	}
}

func unmountedCardLoc() boardCardLoc {
	return boardCardLoc{
		spaceOrder: math.MaxInt,
		spaceName:  labelUnmounted,
		spaceLabel: labelUnmounted,
		breadcrumb: labelUnmounted,
	}
}

func sortBoardCards(cards []boardCard) {
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].spaceOrder != cards[j].spaceOrder {
			return cards[i].spaceOrder < cards[j].spaceOrder
		}
		if cards[i].spaceKey != cards[j].spaceKey {
			return cards[i].spaceKey < cards[j].spaceKey
		}
		if cards[i].pinned != cards[j].pinned {
			return cards[i].pinned
		}
		if cards[i].sortMs != cards[j].sortMs {
			return cards[i].sortMs > cards[j].sortMs
		}
		return cards[i].addr < cards[j].addr
	})
}

func columnCardHeight(_ int) int {
	return 1
}

func showBoardWsHeaders(viewH, cardH int) bool {
	return viewH > cardH
}

func buildColumnLayout(cards []boardCard, cardH int, showHeaders bool) boardVisualLayout {
	cardH = max(1, cardH)
	spans := make([]boardVisualSpan, len(cards))
	var headers []boardWsHeader
	line := 0
	prevKey := ""
	curHeaderLine := -1
	for i := range cards {
		revealLine := line
		if showHeaders && (i == 0 || cards[i].spaceKey != prevKey) {
			if i > 0 {
				line++ // 1 non-selectable blank spacer between workspace groups
			}
			wsMach := cards[i].machine
			if cards[i].spaceKey == "" {
				wsMach = ""
			}
			wsName := cards[i].spaceName
			if wsName == "" {
				wsName = cards[i].spaceLabel
			}
			headers = append(headers, boardWsHeader{line: line, name: wsName, machine: wsMach, label: cards[i].spaceLabel})
			curHeaderLine = line
			revealLine = line
			line++
			prevKey = cards[i].spaceKey
		}
		spans[i] = boardVisualSpan{startLine: line, height: cardH, revealLine: revealLine, headerLine: curHeaderLine}
		line += cardH
	}
	return boardVisualLayout{spans: spans, headers: headers, totalLines: line}
}

func buildAccordionLayout(acc []boardAccRow, cardH int) boardVisualLayout {
	return buildAccordionLayoutOpts(acc, cardH, true)
}

func buildAccordionLayoutOpts(acc []boardAccRow, cardH int, showHeaders bool) boardVisualLayout {
	cardH = max(1, cardH)
	spans := make([]boardVisualSpan, len(acc))
	var headers []boardWsHeader
	line := 0
	prevCardKey := ""
	inCardSection := false
	curHeaderLine := -1
	for i := range acc {
		if acc[i].isHeader {
			spans[i] = boardVisualSpan{startLine: line, height: 1, revealLine: line, headerLine: -1}
			line++
			prevCardKey = ""
			inCardSection = false
			curHeaderLine = -1
			continue
		}
		revealLine := line
		key := acc[i].spaceKey
		if showHeaders && (!inCardSection || key != prevCardKey) && acc[i].spaceLabel != "" {
			if inCardSection {
				line++ // 1 non-selectable blank spacer between workspace groups
			}
			wsMach := acc[i].machine
			if key == "" {
				wsMach = ""
			}
			wsName := acc[i].spaceName
			if wsName == "" {
				wsName = acc[i].spaceLabel
			}
			headers = append(headers, boardWsHeader{line: line, name: wsName, machine: wsMach, label: acc[i].spaceLabel})
			curHeaderLine = line
			revealLine = line
			line++
		}
		spans[i] = boardVisualSpan{startLine: line, height: cardH, revealLine: revealLine, headerLine: curHeaderLine}
		line += cardH
		prevCardKey = key
		inCardSection = true
		if i+1 < len(acc) && acc[i+1].isHeader {
			line++ // 1 non-selectable blank spacer between expanded status sections
		}
	}
	return boardVisualLayout{spans: spans, headers: headers, totalLines: line}
}

func boardMaxScroll(lay *boardVisualLayout, viewH int) int {
	raw := lay.totalLines - max(1, viewH)
	if raw <= 0 {
		return 0
	}
	for _, sp := range lay.spans {
		if sp.revealLine >= raw {
			return sp.revealLine
		}
	}
	return raw
}

func snapBoardScroll(scroll int, lay *boardVisualLayout, cursor, maxScroll int) int {
	if len(lay.spans) == 0 {
		return scroll
	}
	prev := lay.spans[0].revealLine
	for _, sp := range lay.spans {
		if sp.revealLine == scroll {
			return scroll
		}
		if sp.revealLine < scroll {
			prev = sp.revealLine
			continue
		}
		if sp.revealLine <= maxScroll && (cursor < 0 || cursor >= len(lay.spans) || lay.spans[cursor].revealLine >= sp.revealLine) {
			return sp.revealLine
		}
		return prev
	}
	return prev
}

func clampBoardScroll(cursor, scroll int, lay *boardVisualLayout, viewH int) int {
	viewH = max(1, viewH)
	maxScroll := boardMaxScroll(lay, viewH)
	scroll = max(0, min(maxScroll, scroll))
	if cursor >= 0 && cursor < len(lay.spans) {
		sp := lay.spans[cursor]
		wantStart := sp.startLine
		if sp.revealLine >= 0 && sp.revealLine < sp.startLine && (sp.startLine+sp.height-sp.revealLine) <= viewH {
			wantStart = sp.revealLine
		}
		if wantStart < scroll {
			scroll = wantStart
		} else if sp.startLine+sp.height > scroll+viewH {
			scroll = sp.startLine + sp.height - viewH
		}
	}
	scroll = snapBoardScroll(scroll, lay, cursor, maxScroll)
	return max(0, min(maxScroll, scroll))
}

func clampAccScroll(cursor, scroll int, lay *accVisualLayout, viewH int) int {
	return clampBoardScroll(cursor, scroll, lay, viewH)
}

func boardVisibleCount(lay *boardVisualLayout, scroll, viewH int) int {
	end := scroll + max(1, viewH)
	n := 0
	for _, sp := range lay.spans {
		if sp.startLine >= scroll && sp.startLine+sp.height <= end {
			n++
		}
	}
	return max(1, n)
}

func boardPageVisibleCount(lay *boardVisualLayout, viewH int) int {
	if len(lay.spans) == 0 {
		return 1
	}
	maxScroll := boardMaxScroll(lay, viewH)
	if maxScroll == 0 {
		return len(lay.spans)
	}
	minVis := len(lay.spans)
	lastStop := -1
	for _, sp := range lay.spans {
		stop := sp.revealLine
		if stop > maxScroll || stop == lastStop {
			continue
		}
		lastStop = stop
		if v := boardVisibleCount(lay, stop, viewH); v < minVis {
			minVis = v
		}
	}
	return max(1, minVis)
}

func boardCursorForScroll(cursor, scroll int, lay *boardVisualLayout, viewH int) int {
	if len(lay.spans) == 0 {
		return 0
	}
	end := scroll + max(1, viewH)
	if cursor >= 0 && cursor < len(lay.spans) {
		sp := lay.spans[cursor]
		if sp.startLine >= scroll && sp.startLine+sp.height <= end {
			return cursor
		}
	}
	for i, sp := range lay.spans {
		if sp.startLine >= scroll && sp.startLine+sp.height <= end {
			return i
		}
	}
	for i, sp := range lay.spans {
		if sp.startLine+sp.height > scroll {
			return i
		}
	}
	return len(lay.spans) - 1
}

func formatWithHostSuffix(name, machine string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if machine == "" {
		return truncateText(name, maxW)
	}
	suffix := " ◦ " + machine
	sw := ansi.StringWidth(suffix)
	if maxW > sw+3 {
		return truncateText(name, maxW-sw) + suffix
	}
	return truncateText(name+suffix, maxW)
}

func drawWorkspaceSubheader(scr uv.Screen, r uv.Rectangle, x int, h *boardWsHeader, mp *modalPalette, pole color.Color) {
	if r.Empty() || h.label == "" {
		return
	}
	fillRect(scr, r, uv.Style{Bg: mp.rowBg})
	if x >= r.Max.X {
		return
	}
	name := h.name
	if name == "" {
		name = h.label
	}
	maxW := max(1, r.Max.X-x-1)
	txt := formatWithHostSuffix(name, h.machine, maxW)
	fg := ensureContrast(mp.mutedFg, mp.rowBg, mp.primaryFg, pole, minModalMutedContrast)
	drawTextAt(scr, x, r.Min.Y, maxW, txt, uv.Style{
		Fg: fg, Bg: mp.rowBg, Attrs: uv.AttrBold,
	})
}
