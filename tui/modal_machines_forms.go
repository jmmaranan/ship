package tui

import (
	"context"
	"fmt"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

const msgMachineOpBusy = "Machine operation still in progress…"

func (m *machinesModal) openAdd() {
	m.app.input.drag = dragLatch{}
	m.formSeq++
	m.mode = machineModeAdd
	m.targetName = ""
	m.errText = ""
	m.addForm.reset()
}

func (m *machinesModal) openRename() {
	m.rebuildRows()
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return
	}
	row := m.rows[m.cursor]
	if row.name == "" {
		m.app.showToastNow(msgCannotRenameLocal, true)
		return
	}
	m.app.input.drag = dragLatch{}
	m.formSeq++
	m.mode = machineModeRename
	m.targetName = row.name
	m.errText = ""
	m.renameInput = modalLineInput{maxRunes: maxMachineNameRunes}
	m.renameInput.set(row.name)
}

func (m *machinesModal) openRemove() {
	m.rebuildRows()
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return
	}
	row := m.rows[m.cursor]
	if row.name == "" {
		m.app.showToastNow(msgCannotRemoveLocal, true)
		return
	}
	m.app.input.drag = dragLatch{}
	m.formSeq++
	m.mode = machineModeRemove
	m.targetName = row.name
	m.errText = ""
}

func (m *machinesModal) cancelSubMode() {
	m.mode = machineModeList
	m.targetName = ""
	m.errText = ""
}

func (m *machinesModal) submitAdd() {
	if m.mutating {
		m.app.showToastNow(msgMachineOpBusy, false)
		return
	}
	target := strings.TrimSpace(m.addForm.target.text)
	if target == "" {
		m.errText = msgTargetRequired
		m.app.showToastNow(msgTargetRequired, true)
		return
	}
	req := ship.MachineAddRequest{
		Target:  target,
		Name:    strings.TrimSpace(m.addForm.name.text),
		Session: strings.TrimSpace(m.addForm.session.text),
	}
	m.mutGen++
	gen, formSeq := m.mutGen, m.formSeq
	m.mutating = true
	m.errText = ""
	client := m.app.sync.client
	a := m.app
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, machineAddTimeout)
		defer cancel()
		added, err := client.AddMachine(ctx, req)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			m.finishAdd(gen, formSeq, req, &added, err)
		})
	})
}

func (m *machinesModal) finishAdd(gen, formSeq uint64, req ship.MachineAddRequest, added *ship.Machine, err error) {
	if m.mutGen != gen {
		return
	}
	m.mutating = false
	a := m.app
	sameForm := m.mode == machineModeAdd && m.formSeq == formSeq
	if err != nil {
		if sameForm {
			m.errText = err.Error()
		}
		a.sync.fetchMachines()
		a.activity.recordErrorAndToast("machine.add", fmt.Sprintf("Add machine failed: %v", err), err, "", a.showToastNow)
		a.loop.markFrameDirty()
		return
	}
	if added.Name == "" {
		if req.Name != "" {
			added.Name = req.Name
		} else {
			added.Name = req.Target
		}
	}
	// CoreClient.AddMachine returns an empty-State profile; UpsertMachine preserves live state.
	a.sync.machRefresh.mutGen++
	a.session.UpsertMachine(added)
	if sameForm {
		m.selectedName = added.Name
		m.hasSelected = true
		m.cancelSubMode()
	}
	m.rebuildRows()
	a.sync.fetchMachines()
	m.autoConnectAdded(added.Name)
	a.showToastNow(fmt.Sprintf("Added %s", added.Name), false)
	a.loop.markFrameDirty()
}

func (m *machinesModal) autoConnectAdded(name string) {
	if name == "" {
		return
	}
	a := m.app
	client := a.sync.client
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, machineAddTimeout)
		defer cancel()
		updated, err := client.ConnectMachine(ctx, name)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			if err != nil {
				a.sync.fetchMachines()
				a.loop.markFrameDirty()
				return
			}
			a.session.UpsertMachine(&updated)
			a.sync.fetchDoc(name)
			a.sync.fetchMachines()
			a.loop.markFrameDirty()
		})
	})
}

func (m *machinesModal) submitRename() {
	if m.mutating {
		m.app.showToastNow(msgMachineOpBusy, false)
		return
	}
	oldName := m.targetName
	newName := strings.TrimSpace(m.renameInput.text)
	if oldName == "" || newName == "" || newName == oldName {
		m.cancelSubMode()
		return
	}
	m.mutGen++
	gen, formSeq := m.mutGen, m.formSeq
	m.mutating = true
	m.errText = ""
	client := m.app.sync.client
	a := m.app
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, modalRPCTimeout)
		defer cancel()
		_, err := client.RenameMachine(ctx, oldName, newName)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			m.finishRename(gen, formSeq, oldName, newName, err)
		})
	})
}

func (m *machinesModal) finishRename(gen, formSeq uint64, oldName, newName string, err error) {
	if m.mutGen != gen {
		return
	}
	m.mutating = false
	a := m.app
	sameForm := m.mode == machineModeRename && m.formSeq == formSeq
	if err != nil {
		if sameForm {
			m.errText = err.Error()
		}
		a.activity.recordErrorAndToast("machine.rename", fmt.Sprintf("Rename %s failed: %v", oldName, err), err, "", a.showToastNow)
		a.loop.markFrameDirty()
		return
	}
	// RenameMachineInSession preserves live State, docs, zoom, and spaces without clobbering.
	a.sync.machRefresh.mutGen++
	a.session.RenameMachineInSession(oldName, newName)
	migratePendingMachineKeys(a.sync.pendingCloses, a.sync.pendingSpawns, oldName, newName)
	a.sync.clearMachineDocState(oldName)
	if sameForm {
		m.selectedName = newName
		m.hasSelected = true
		m.cancelSubMode()
	}
	m.rebuildRows()
	a.sync.reconcileAttachments()
	a.sync.fetchMachines()
	a.showToastNow(fmt.Sprintf("Renamed %s to %s", oldName, newName), false)
	a.loop.markFrameDirty()
}

func (m *machinesModal) confirmRemove() {
	if m.mutating {
		m.app.showToastNow(msgMachineOpBusy, false)
		return
	}
	if m.targetName == "" {
		return
	}
	name := m.targetName
	m.mutGen++
	gen, formSeq := m.mutGen, m.formSeq
	m.mutating = true
	m.errText = ""
	client := m.app.sync.client
	a := m.app
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, modalRPCTimeout)
		defer cancel()
		err := client.RemoveMachine(ctx, name)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			m.finishRemove(gen, formSeq, name, err)
		})
	})
}

func (m *machinesModal) finishRemove(gen, formSeq uint64, name string, err error) {
	if m.mutGen != gen {
		return
	}
	m.mutating = false
	a := m.app
	sameForm := m.mode == machineModeRemove && m.formSeq == formSeq
	if err != nil {
		if sameForm {
			m.errText = err.Error()
		}
		a.activity.recordErrorAndToast("machine.remove", fmt.Sprintf("Remove %s failed: %v", name, err), err, "", a.showToastNow)
		a.loop.markFrameDirty()
		return
	}
	a.sync.machRefresh.mutGen++
	a.session.ForgetMachine(name)
	a.sync.clearMachineDocState(name)
	if sameForm {
		m.cancelSubMode()
		m.hasSelected = false
	}
	m.rebuildRows()
	a.sync.reconcileAttachments()
	syncLayoutAndModes(a)
	a.syncTimers()
	a.sync.fetchMachines()
	a.showToastNow(fmt.Sprintf("Removed %s", name), false)
	a.loop.markFrameDirty()
}

func (m *machinesModal) drawAddForm(scr uv.Screen, inner uv.Rectangle, y int, mp *modalPalette, hits *HitMap) (nextY int, footer string) {
	fields := []struct {
		label       string
		input       *modalLineInput
		placeholder string
	}{
		{"Target:  ", &m.addForm.target, "vps or user@10.0.0.7 (required)"},
		{"Name:    ", &m.addForm.name, "optional alias"},
		{"Session: ", &m.addForm.session, "optional remote hc session"},
	}
	maxRow := inner.Max.Y - 1
	for i, f := range fields {
		if y >= maxRow {
			break
		}
		r := uv.Rect(inner.Min.X+1, y, max(1, inner.Dx()-2), 1)
		if i == m.addForm.focus {
			f.input.draw(scr, r, f.label, mp, f.placeholder)
		} else {
			drawInactiveModalField(scr, r, f.label, f.input.text, f.placeholder, mp)
		}
		if hits != nil {
			idx := i
			hits.OnClick(r, func(_, _ int) {
				m.addForm.focus = idx
				m.app.loop.markFrameDirty()
			})
		}
		y++
	}
	y = m.drawSubModeError(scr, inner, y, maxRow, mp)
	return y + 1, "Tab/↑/↓ next field · Enter add machine · Esc cancel"
}

func (m *machinesModal) drawRenameForm(scr uv.Screen, inner uv.Rectangle, y int, mp *modalPalette) (nextY int, footer string) {
	maxRow := inner.Max.Y - 1
	if y < maxRow {
		label := fmt.Sprintf("Rename %s:", m.targetName)
		drawTextAt(scr, inner.Min.X+1, y, max(1, inner.Dx()-2), truncateText(label, max(1, inner.Dx()-2)), uv.Style{Fg: mp.primaryFg, Bg: mp.boxBg, Attrs: uv.AttrBold})
		y++
	}
	if y < maxRow {
		r := uv.Rect(inner.Min.X+1, y, max(1, inner.Dx()-2), 1)
		m.renameInput.draw(scr, r, "Name: ", mp, "new machine alias")
		y++
	}
	y = m.drawSubModeError(scr, inner, y, maxRow, mp)
	return y + 1, "Enter save rename · Esc cancel"
}

func (m *machinesModal) drawRemovePrompt(scr uv.Screen, inner uv.Rectangle, y int, mp *modalPalette) (nextY int, footer string) {
	maxRow := inner.Max.Y - 1
	if y < maxRow {
		prompt := fmt.Sprintf("Remove %s? (remote terminals keep running)  [Enter/y confirm · Esc/n cancel]", m.targetName)
		if inner.Dx() < 70 {
			prompt = fmt.Sprintf("Remove %s? [Enter/y confirm · Esc/n cancel]", m.targetName)
		}
		r := uv.Rect(inner.Min.X+1, y, max(1, inner.Dx()-2), 1)
		fillRect(scr, r, uv.Style{Fg: mp.inputErrFg, Bg: mp.inputBg})
		drawTextAt(scr, r.Min.X+1, r.Min.Y, max(1, r.Dx()-2), truncateText(prompt, max(1, r.Dx()-2)), uv.Style{Fg: mp.inputErrFg, Bg: mp.inputBg, Attrs: uv.AttrBold})
		y++
	}
	y = m.drawSubModeError(scr, inner, y, maxRow, mp)
	return y + 1, "Esc/n cancel · Enter/y confirm remove"
}

func (m *machinesModal) drawSubModeError(scr uv.Screen, inner uv.Rectangle, y, maxRow int, mp *modalPalette) int {
	if m.errText == "" || y >= maxRow {
		return y
	}
	errFg := ensureContrast(mp.errFg, mp.boxBg, mp.primaryFg, mp.primaryFg, minModalTextContrast)
	drawTextAt(scr, inner.Min.X+1, y, max(1, inner.Dx()-2), truncateText("Error: "+m.errText, max(1, inner.Dx()-2)), uv.Style{Fg: errFg, Bg: mp.boxBg})
	return y + 1
}

func drawInactiveModalField(scr uv.Screen, r uv.Rectangle, label, text, placeholder string, mp *modalPalette) {
	fillRect(scr, r, uv.Style{Fg: mp.primaryFg, Bg: mp.boxBg})
	x := r.Min.X + 1
	rem := r.Dx() - 2
	if rem <= 0 {
		return
	}
	used := drawTextAt(scr, x, r.Min.Y, rem, label, uv.Style{Fg: mp.mutedFg, Bg: mp.boxBg})
	x += used
	rem -= used
	if rem <= 0 {
		return
	}
	if text == "" {
		drawTextAt(scr, x, r.Min.Y, rem, truncateText(placeholder, rem), uv.Style{Fg: mp.mutedFg, Bg: mp.boxBg})
		return
	}
	drawTextAt(scr, x, r.Min.Y, rem, tailToWidth(text, rem), uv.Style{Fg: mp.primaryFg, Bg: mp.boxBg})
}
