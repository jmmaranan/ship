package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

const (
	maxMachineTargetRunes = 128
	maxMachineNameRunes   = 32
	machineAddTimeout     = 30 * time.Second
	machinesListFooter    = "Enter switch · c connect · r refresh · Esc close"
	msgCannotRenameLocal  = "Cannot rename local machine"
	msgCannotRemoveLocal  = "Cannot remove local machine"
	msgTargetRequired     = "Target is required"
)

type machineModalMode uint8

const (
	machineModeList machineModalMode = iota
	machineModeAdd
	machineModeRename
	machineModeRemove
)

type machineRow struct {
	name      string // "" for local
	label     string
	target    string
	state     string
	termCount int
	why       string
}

type machineAddForm struct {
	target  modalLineInput
	name    modalLineInput
	session modalLineInput
	focus   int
}

func (f *machineAddForm) reset() {
	f.target = modalLineInput{maxRunes: maxMachineTargetRunes}
	f.name = modalLineInput{maxRunes: maxMachineNameRunes}
	f.session = modalLineInput{maxRunes: maxMachineNameRunes}
	f.focus = 0
}

func (f *machineAddForm) focusedInput() *modalLineInput {
	switch f.focus {
	case 1:
		return &f.name
	case 2:
		return &f.session
	default:
		return &f.target
	}
}

type machinesModal struct {
	app          *App
	rows         []machineRow
	cursor       int
	selectedName string
	hasSelected  bool
	scroll       int
	lastVisible  int
	loading      bool
	mutating     bool
	gen          uint64
	mutGen       uint64
	formSeq      uint64
	mode         machineModalMode
	addForm      machineAddForm
	renameInput  modalLineInput
	targetName   string
	errText      string
}

func (in *inputState) openMachinesModal() {
	in.popModalNow(modalMachinesID)
	m := &machinesModal{app: in.app, hasSelected: true}
	m.rebuildRows()
	in.pushModalNow(m)
}

func (m *machinesModal) ID() string { return modalMachinesID }

func (m *machinesModal) Bounds(full uv.Rectangle) uv.Rectangle {
	return modalBounds(full, m.app.isMobile(), 76, 18)
}

func (m *machinesModal) rebuildRows() {
	a := m.app
	counts := make(map[string]int)
	terminals := a.session.Terminals()
	for i := range terminals {
		if terminals[i].IsLive() {
			counts[terminals[i].Machine()]++
		}
	}
	machines := a.session.Machines()
	sort.Slice(machines, func(i, j int) bool { return machines[i].Name < machines[j].Name })
	rows := make([]machineRow, 0, 1+len(machines))
	rows = append(rows, machineRow{
		name:      "",
		label:     hostLabelLocal,
		target:    "this host",
		state:     machineStateConn,
		termCount: counts[""],
	})
	for i := range machines {
		mach := &machines[i]
		why := ""
		if mach.Why != nil {
			why = strings.TrimSpace(*mach.Why)
		}
		st := mach.State
		if st == "" {
			st = "unknown"
		}
		rows = append(rows, machineRow{
			name:      mach.Name,
			label:     mach.Name,
			target:    mach.Target,
			state:     st,
			termCount: counts[mach.Name],
			why:       why,
		})
	}
	m.rows = rows
	if m.hasSelected {
		for i := range m.rows {
			if m.rows[i].name == m.selectedName {
				m.cursor = i
				return
			}
		}
	}
	if m.cursor >= len(m.rows) {
		m.cursor = max(0, len(m.rows)-1)
	}
	if len(m.rows) > 0 {
		m.selectedName = m.rows[m.cursor].name
		m.hasSelected = true
	}
}

func (m *machinesModal) refreshMachines() {
	m.gen++
	gen := m.gen
	m.loading = true
	client := m.app.sync.client
	a := m.app
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, modalRPCTimeout)
		defer cancel()
		ms, err := client.ListMachines(ctx)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			m.applyMachinesResult(gen, ms, err)
		})
	})
}

func (m *machinesModal) applyMachinesResult(gen uint64, ms []ship.Machine, err error) {
	if m.gen != gen {
		return
	}
	a := m.app
	m.loading = false
	if err != nil {
		a.activity.recordErrorAndToast("machine.list", fmt.Sprintf("ListMachines failed: %v", err), err, "", a.showToastNow)
		a.loop.markFrameDirty()
		return
	}
	a.sync.reconcilePeerVersions(ms)
	a.session.ApplyMachines(ms)
	for i := range ms {
		if ms[i].State == machineStateConn {
			if md, ok := a.session.Doc(ms[i].Name); !ok || !md.Loaded {
				a.sync.fetchDoc(ms[i].Name)
			}
		}
	}
	m.rebuildRows()
	a.loop.markFrameDirty()
}

func (m *machinesModal) connectSelected() {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return
	}
	row := m.rows[m.cursor]
	if row.name == "" {
		return
	}
	m.gen++
	gen := m.gen
	m.loading = true
	client := m.app.sync.client
	a := m.app
	name := row.name
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, modalRPCTimeout)
		defer cancel()
		updated, err := client.ConnectMachine(ctx, name)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			if m.gen != gen {
				return
			}
			m.loading = false
			if err != nil {
				a.activity.recordErrorAndToast("machine.connect", fmt.Sprintf("Connect %s failed: %v", name, err), err, "", a.showToastNow)
			} else {
				a.session.UpsertMachine(&updated)
				a.showToastNow(fmt.Sprintf("Connected %s", name), false)
				a.sync.fetchDoc(name)
				a.sync.fetchMachines()
				m.rebuildRows()
			}
			a.loop.markFrameDirty()
		})
	})
}

func (m *machinesModal) selectSelected() {
	m.rebuildRows()
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return
	}
	row := m.rows[m.cursor]
	a := m.app
	if row.name != "" && row.state != machineStateConn {
		a.showToastNow("Machine is unreachable — press c to connect", true)
		return
	}
	if row.name != "" {
		if md, ok := a.session.Doc(row.name); !ok || !md.Loaded {
			a.sync.fetchDoc(row.name)
			a.showToastNow(fmt.Sprintf("Loading spaces for %s…", row.label), false)
			return
		}
	}
	a.input.popModalNow(modalMachinesID)
	a.panels.focus = panelNone
	curM, _, _, _ := a.session.ActiveCursor()
	if curM == row.name {
		a.loop.markFrameDirty()
		return
	}
	if md, ok := a.session.Doc(row.name); ok && len(md.Doc.Spaces) > 0 {
		a.actionSelectSpace(row.name, md.Doc.Spaces[0].ID)
		return
	}
	cwd := ""
	if row.name == "" {
		cwd = a.sync.activeCwdOrDefault()
	}
	a.sync.spawnTerminalForAction(&spawnTarget{
		machine:   row.name,
		spaceID:   a.session.ReserveID(row.name, "sp"),
		tabID:     a.session.ReserveID(row.name, "tb"),
		cwd:       cwd,
		kind:      spawnNewSpace,
		spaceName: row.label,
		tabName:   "1",
	})
	a.loop.markFrameDirty()
}

func (m *machinesModal) setCursor(idx int) {
	if len(m.rows) == 0 {
		m.cursor = 0
		return
	}
	m.cursor = max(0, min(len(m.rows)-1, idx))
	m.selectedName = m.rows[m.cursor].name
	m.hasSelected = true
}

func (m *machinesModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	m.rebuildRows()
	mp := modalTextStyles(&m.app.pal, &m.app.theme)
	mp.borderStyle = m.app.cfg.BorderStyle
	box := m.Bounds(full)
	drawModalBackdropAndBox(scr, full, box, &mp, hits, func() {
		m.app.input.popModalNow(modalMachinesID)
	})
	inner := modalInnerRect(full, box)
	if inner.Dy() < 4 || inner.Dx() < 16 {
		return nil
	}
	headerDroppedAdd := m.drawHeader(scr, uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), 1), &mp, hits)

	listTop := inner.Min.Y + 2
	footer := machinesListFooter
	if headerDroppedAdd && m.mode == machineModeList {
		footer = "a Add · " + footer
	}
	switch m.mode {
	case machineModeAdd:
		listTop, footer = m.drawAddForm(scr, inner, listTop, &mp, hits)
	case machineModeRename:
		listTop, footer = m.drawRenameForm(scr, inner, listTop, &mp)
	case machineModeRemove:
		listTop, footer = m.drawRemovePrompt(scr, inner, listTop, &mp)
	}
	visible := 0
	if inner.Max.Y-listTop >= 2 {
		visible = modalListVisibleRows(inner.Max.Y, listTop)
	}
	if visible > 0 {
		m.drawList(scr, inner, listTop, visible, &mp, hits)
	}
	badge := modalBadgeNone
	if m.mode == machineModeRemove {
		badge = modalBadgeConfirm
	}
	drawModalStatusBar(scr, inner, badge, footer, &mp)
	return nil
}

func (m *machinesModal) drawList(scr uv.Screen, inner uv.Rectangle, listTop, visible int, mp *modalPalette, hits *HitMap) {
	m.lastVisible = visible
	fullList := uv.Rect(inner.Min.X, listTop, inner.Dx(), visible)
	contentRect, vscrollRect, hasBar := splitModalListRect(fullList, len(m.rows), visible)
	m.scroll = clampListScroll(m.cursor, m.scroll, len(m.rows), visible)
	for row := range visible {
		idx := m.scroll + row
		if idx >= len(m.rows) {
			break
		}
		m.drawRow(scr, uv.Rect(contentRect.Min.X, listTop+row, contentRect.Dx(), 1), &m.rows[idx], idx == m.cursor, mp)
	}
	onScroll := func(next int) {
		if m.mode != machineModeList {
			return
		}
		m.scroll = next
		m.setCursor(modalListScrollCursor(m.cursor, next, len(m.rows), visible))
	}
	redraw := m.app.loop.markFrameDirty
	registerModalListDrag(hits, &modalListDragSpec{
		rect:     contentRect,
		scroll:   m.scroll,
		total:    func() int { return len(m.rows) },
		visible:  visible,
		onScroll: onScroll,
		onPress: func(idx int) func() {
			name := m.rows[idx].name
			return func() { m.tapRowByName(name) }
		},
		onRedraw: redraw,
	})
	if hasBar {
		drawModalVScroll(scr, hits, mp, &modalVScrollSpec{
			rect:     vscrollRect,
			scroll:   m.scroll,
			total:    len(m.rows),
			visible:  visible,
			onScroll: onScroll,
			onRedraw: redraw,
		})
	}
	if hits != nil {
		hits.OnWheel(fullList, func(_, _, delta int) {
			if m.mode != machineModeList {
				return
			}
			if delta > 0 {
				m.setCursor(m.cursor - 1)
			} else {
				m.setCursor(m.cursor + 1)
			}
			m.app.loop.markFrameDirty()
		})
	}
}

func (m *machinesModal) tapRowByName(name string) {
	if m.mode != machineModeList {
		m.cancelSubMode()
		m.app.loop.markFrameDirty()
		return
	}
	for i := range m.rows {
		if m.rows[i].name == name {
			m.setCursor(i)
			m.selectSelected()
			return
		}
	}
}

func (m *machinesModal) drawHeader(scr uv.Screen, bar uv.Rectangle, mp *modalPalette, hits *HitMap) (droppedAdd bool) {
	fillRect(scr, bar, uv.Style{Fg: mp.headerAccentFg, Bg: mp.headerBg})
	title := "Machines "
	if m.loading || m.mutating {
		title = "Machines (working…) "
	}
	pills := []struct {
		label string
		fn    func()
	}{
		{"[a Add]", m.openAdd},
		{"[R Rename]", m.openRename},
		{"[d Remove]", m.openRemove},
	}
	if bar.Dx() < 46 {
		pills[1].label = "[R Ren]"
		pills[2].label = "[d Rm]"
	}
	// Decide which pills fit with priority: [a Add] > [R Rename] > [d Remove].
	minTitleEnd := bar.Min.X + len([]rune(title)) + 1
	avail := bar.Max.X - 1 - minTitleEnd
	keepCount := 0
	used := 0
	for i := range pills {
		pw := len([]rune(pills[i].label))
		need := pw
		if keepCount > 0 {
			need++
		}
		if used+need > avail {
			break
		}
		used += need
		keepCount++
	}
	droppedAdd = keepCount == 0
	rightX := bar.Max.X - 1
	titleMax := bar.Dx() - 2
	pillSt := uv.Style{Fg: mp.inputAccentFg, Bg: mp.inputBg, Attrs: uv.AttrBold}
	for i := keepCount - 1; i >= 0; i-- {
		pw := len([]rune(pills[i].label))
		px := rightX - pw
		drawTextAt(scr, px, bar.Min.Y, pw, pills[i].label, pillSt)
		if hits != nil {
			fn := pills[i].fn
			hits.OnClick(uv.Rect(px, bar.Min.Y, pw, 1), func(_, _ int) {
				fn()
				m.app.loop.markFrameDirty()
			})
		}
		rightX = px - 1
		titleMax = max(1, rightX-bar.Min.X-1)
	}
	drawTextAt(scr, bar.Min.X+1, bar.Min.Y, titleMax, truncateText(title, titleMax), uv.Style{Fg: mp.headerAccentFg, Bg: mp.headerBg, Attrs: uv.AttrBold})
	return droppedAdd
}

func (m *machinesModal) drawRow(scr uv.Screen, r uv.Rectangle, row *machineRow, sel bool, mp *modalPalette) {
	bg, fg := mp.rowBg, mp.primaryFg
	if sel {
		bg, fg = mp.cursorBg, mp.cursorFg
	}
	fillRect(scr, r, uv.Style{Fg: fg, Bg: bg})
	x, maxX := r.Min.X+2, r.Max.X-2
	badge := fmt.Sprintf("%s · %d term", row.state, row.termCount)
	bw := min(max(0, maxX-x-10), len([]rune(badge)))
	if bw > 0 {
		bFg := mp.mutedFg
		switch row.state {
		case machineStateConn:
			bFg = mp.okFg
		case "connecting":
			bFg = mp.warnFg
		case "unreachable", "failed":
			bFg = mp.errFg
		}
		drawTextAt(scr, maxX-bw, r.Min.Y, bw, truncateText(badge, bw), uv.Style{Fg: ensureContrast(bFg, bg, fg, fg, minModalMutedContrast), Bg: bg})
	}
	avail := max(1, maxX-x-bw-2)
	label := row.label
	if row.target != "" {
		label += "  " + row.target
	}
	if row.why != "" {
		label += "  (" + row.why + ")"
	}
	drawTextAt(scr, x, r.Min.Y, avail, truncateText(label, avail), uv.Style{Fg: fg, Bg: bg})
}

func (m *machinesModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	switch m.mode {
	case machineModeAdd:
		m.handleAddKey(k)
		return true, false
	case machineModeRename:
		m.handleRenameKey(k)
		return true, false
	case machineModeRemove:
		m.handleRemoveKey(k)
		return true, false
	default:
		return m.handleListKey(k)
	}
}

func (m *machinesModal) handleListKey(k uv.Key) (handled, closeModal bool) {
	if next, ok := modalPageNavKey(k, m.cursor, len(m.rows), m.lastVisible, true); ok {
		m.setCursor(next)
		return true, false
	}
	switch {
	case k.Code == uv.KeyEscape:
		return true, true
	case k.Code == uv.KeyUp || isLockFreePlain(k, 'k'):
		m.setCursor(m.cursor - 1)
	case k.Code == uv.KeyDown || isLockFreePlain(k, 'j'):
		m.setCursor(m.cursor + 1)
	case isEnterKey(k):
		m.selectSelected()
	case isLockFreePlain(k, 'c'):
		m.connectSelected()
	case isLockFreePlain(k, 'a'):
		m.openAdd()
	case isLockFreeShiftRune(k, 'r', 'R'):
		m.openRename()
	case isLockFreePlain(k, 'd') || isLockFreeCode(k, uv.KeyDelete):
		m.openRemove()
	case isLockFreePlain(k, 'r'):
		m.refreshMachines()
	}
	return true, false
}

func (m *machinesModal) handleAddKey(k uv.Key) {
	switch {
	case k.Code == uv.KeyEscape:
		m.cancelSubMode()
	case k.Code == uv.KeyTab && k.Mod.Contains(uv.ModShift), k.Code == uv.KeyUp:
		m.addForm.focus = (m.addForm.focus + 2) % 3
	case k.Code == uv.KeyTab || k.Code == uv.KeyDown:
		m.addForm.focus = (m.addForm.focus + 1) % 3
	default:
		changed, isEnter, _ := m.addForm.focusedInput().handleKey(k)
		if isEnter {
			m.submitAdd()
		} else if changed {
			m.errText = ""
		}
	}
}

func (m *machinesModal) handleRenameKey(k uv.Key) {
	changed, isEnter, isEsc := m.renameInput.handleKey(k)
	switch {
	case isEsc:
		m.cancelSubMode()
	case isEnter:
		m.submitRename()
	case changed:
		m.errText = ""
	}
}

func (m *machinesModal) handleRemoveKey(k uv.Key) {
	switch {
	case k.Code == uv.KeyEscape || isLockFreePlain(k, 'n'):
		m.cancelSubMode()
	case isEnterKey(k) || isLockFreePlain(k, 'y'):
		m.confirmRemove()
	}
}

func (m *machinesModal) HandlePaste(ev uv.PasteEvent) bool {
	switch m.mode {
	case machineModeAdd:
		if m.addForm.focusedInput().handlePaste(ev.Content) {
			m.errText = ""
		}
	case machineModeRename:
		if m.renameInput.handlePaste(ev.Content) {
			m.errText = ""
		}
	}
	return true
}

func isLockFreeCode(k uv.Key, code rune) bool {
	return k.Code == code && k.Mod&^(uv.ModCapsLock|uv.ModNumLock|uv.ModScrollLock) == 0
}

func isLockFreeShiftRune(k uv.Key, lower, upper rune) bool {
	mods := k.Mod &^ (uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock)
	if mods&^uv.ModShift != 0 {
		return false
	}
	if k.Code == upper {
		return true
	}
	return k.Code == lower && mods.Contains(uv.ModShift)
}
