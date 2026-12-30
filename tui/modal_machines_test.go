package tui

import (
	"context"
	"strings"
	"sync"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type machinesCRUDMockClient struct {
	*modalOpsMockClient
	mu           sync.Mutex
	addReqs      []ship.MachineAddRequest
	addErr       error
	addResp      ship.Machine
	renameCalls  [][2]string
	renameErr    error
	removeCalls  []string
	removeErr    error
	listMachines []ship.Machine
}

func (c *machinesCRUDMockClient) ListMachines(_ context.Context) ([]ship.Machine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listMachines != nil {
		return append([]ship.Machine(nil), c.listMachines...), nil
	}
	return append([]ship.Machine(nil), c.machines...), nil
}

func (c *machinesCRUDMockClient) AddMachine(_ context.Context, req ship.MachineAddRequest) (ship.Machine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.addReqs = append(c.addReqs, req)
	if c.addErr != nil {
		return ship.Machine{}, c.addErr
	}
	m := c.addResp
	if m.Name == "" {
		m.Name = req.Name
		if m.Name == "" {
			m.Name = req.Target
		}
	}
	if m.Target == "" {
		m.Target = req.Target
	}
	// Match CoreClient contract: empty State profile must not clobber live state.
	m.State = ""
	c.listMachines = append(c.listMachines, ship.Machine{Name: m.Name, Target: m.Target, ID: m.ID, State: "connecting"})
	return m, nil
}

func (c *machinesCRUDMockClient) RenameMachine(_ context.Context, oldName, newName string) (ship.Machine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.renameCalls = append(c.renameCalls, [2]string{oldName, newName})
	if c.renameErr != nil {
		return ship.Machine{}, c.renameErr
	}
	for i := range c.listMachines {
		if c.listMachines[i].Name == oldName {
			c.listMachines[i].Name = newName
		}
	}
	return ship.Machine{Name: newName, State: ""}, nil
}

func (c *machinesCRUDMockClient) RemoveMachine(_ context.Context, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removeCalls = append(c.removeCalls, name)
	if c.removeErr != nil {
		return c.removeErr
	}
	next := c.listMachines[:0]
	for i := range c.listMachines {
		if c.listMachines[i].Name != name {
			next = append(next, c.listMachines[i])
		}
	}
	c.listMachines = next
	return nil
}

func setupMachinesCRUDApp(t *testing.T, initial []ship.Machine) (*App, *machinesCRUDMockClient, *machinesModal) {
	t.Helper()
	base := &modalOpsMockClient{machines: append([]ship.Machine(nil), initial...)}
	mc := &machinesCRUDMockClient{
		modalOpsMockClient: base,
		listMachines:       append([]ship.Machine(nil), initial...),
	}
	a := setupOpsTestApp(t, base)
	a.sync.client = mc
	a.session.ApplyMachines(initial)
	_, _ = a.dispatchAction("open_machines", nil)
	mm := a.input.modals[0].modal.(*machinesModal)
	a.comp.renderFrame()
	return a, mc, mm
}

func TestMachinesAddFlowValidationSanitizeAndEsc(t *testing.T) {
	a, mc, mm := setupMachinesCRUDApp(t, nil)

	// 'c' on local is a safe no-op.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	waitBG(a)
	if mc.connectName != "" {
		t.Fatalf("c on local called ConnectMachine(%q)", mc.connectName)
	}

	// Open Add via 'a'.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	if mm.mode != machineModeAdd {
		t.Fatalf("mode = %v, want machineModeAdd", mm.mode)
	}

	// Empty Target refused with 0 RPCs and form stays open.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if mm.mode != machineModeAdd || !a.toast.isError || len(mc.addReqs) != 0 {
		t.Fatalf("empty target add: mode=%v errToast=%v reqs=%d", mm.mode, a.toast.isError, len(mc.addReqs))
	}

	// Esc cancels Add sub-form without closing the Machines modal.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if mm.mode != machineModeList || len(a.input.modals) != 1 {
		t.Fatalf("Esc in Add: mode=%v modals=%d, want list & 1 modal", mm.mode, len(a.input.modals))
	}

	// Re-open Add via clickable [+ Add] header pill.
	box := mm.Bounds(uv.Rect(0, 0, 120, 30))
	a.comp.renderFrame()
	pillX := findTextInRow(a, box.Min.Y+1, box.Min.X+1, box.Max.X-1, "[+ Add]")
	if pillX < 0 {
		t.Fatalf("header missing [+ Add] pill: %q", drawnRowSlice(a, box.Min.Y+1, box.Min.X, box.Max.X))
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: pillX + 1, Y: box.Min.Y + 1, Button: uv.MouseLeft})
	if mm.mode != machineModeAdd {
		t.Fatalf("clicking [+ Add] did not enter Add mode: %v", mm.mode)
	}

	// Duplicate name error keeps Add form open with error text.
	mc.addErr = &ship.Error{Kind: ship.ErrNameTaken, Op: "machine.add", Message: "name already taken"}
	typeKeys(a, "user@10.0.0.7")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyTab})
	// Typing list shortcuts (c, r, d, j, k, a, R) inserts text instead of firing commands.
	typeKeys(a, "crdjkaR")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyTab})
	// Sanitized paste strips C0/C1 and enforces 64-rune cap on Session.
	a.input.handlePaste(uv.PasteEvent{Content: "sess\u0085\n" + strings.Repeat("s", 100)})
	if got := mm.addForm.session.text; len([]rune(got)) != maxMachineNameRunes || strings.ContainsAny(got, "\u0085\n") {
		t.Fatalf("session paste sanitize/cap failed: len=%d val=%q", len([]rune(got)), got)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyKpEnter})
	waitBG(a)
	if mm.mode != machineModeAdd || !strings.Contains(mm.errText, "name already taken") || !a.toast.isError {
		t.Fatalf("duplicate Add should keep form open: mode=%v err=%q toast=%q", mm.mode, mm.errText, a.toast.text)
	}

	// Succeed with Target+Name+Session after duplicate-name error.
	assertAddDuplicateAndSuccess(t, a, mc, mm)
}

func assertAddDuplicateAndSuccess(t *testing.T, a *App, mc *machinesCRUDMockClient, mm *machinesModal) {
	t.Helper()
	mc.addErr = nil
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "custom")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if mm.mode != machineModeList || mm.selectedName != "crdjkaR" {
		t.Fatalf("after Add success: mode=%v selected=%q, want list & crdjkaR", mm.mode, mm.selectedName)
	}
	req := mc.addReqs[len(mc.addReqs)-1]
	if req.Target != "user@10.0.0.7" || req.Name != "crdjkaR" || req.Session != "custom" {
		t.Fatalf("Add req = %+v", req)
	}
}

func TestMachinesAddTargetOnlyAndFieldNav(t *testing.T) {
	a, mc, mm := setupMachinesCRUDApp(t, nil)

	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	typeKeys(a, "vps")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	req := mc.addReqs[len(mc.addReqs)-1]
	if req.Target != "vps" || req.Name != "" || req.Session != "" || mm.selectedName != "vps" {
		t.Fatalf("target-only Add: req=%+v selected=%q", req, mm.selectedName)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyTab, Mod: uv.ModShift})
	if mm.addForm.focus != 2 {
		t.Fatalf("Shift+Tab from target focus = %d, want 2", mm.addForm.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyUp})
	if mm.addForm.focus != 1 {
		t.Fatalf("Up from session focus = %d, want 1", mm.addForm.focus)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyDown})
	if mm.addForm.focus != 2 {
		t.Fatalf("Down from name focus = %d, want 2", mm.addForm.focus)
	}
	mm.addForm.focus = 0
	a.input.handlePaste(uv.PasteEvent{Content: strings.Repeat("t", 160)})
	if len([]rune(mm.addForm.target.text)) != maxMachineTargetRunes {
		t.Fatalf("target cap len = %d, want %d", len([]rune(mm.addForm.target.text)), maxMachineTargetRunes)
	}
}

func TestMachinesRenamePreservesLiveStateAndRefusesLocal(t *testing.T) {
	a, mc, mm := setupMachinesCRUDApp(t, []ship.Machine{
		{Name: "build", ID: "m-1", Target: "ssh://build", State: "connected"},
	})
	a.session.CreateSpaceWithIDs("build", "sp-b", "bspace", "/b", "tb-b", "1", "b1")

	// Refuse local with Shift+R (Ghostty form: Code 'r' + ModShift).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Mod: uv.ModShift})
	if mm.mode != machineModeList || !a.toast.isError || a.toast.text != msgCannotRenameLocal {
		t.Fatalf("local rename: mode=%v toast=%q err=%v", mm.mode, a.toast.text, a.toast.isError)
	}

	// Move to build and open Rename via Ghostty 'r'+ModShift.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'j', Text: "j"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Mod: uv.ModShift})
	if mm.mode != machineModeRename || mm.targetName != "build" || mm.renameInput.text != "build" {
		t.Fatalf("rename open: mode=%v target=%q text=%q", mm.mode, mm.targetName, mm.renameInput.text)
	}

	// Unchanged Enter cancels cleanly with 0 RPCs.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if mm.mode != machineModeList || len(mc.renameCalls) != 0 {
		t.Fatalf("unchanged rename: mode=%v calls=%d", mm.mode, len(mc.renameCalls))
	}

	// Error keeps form open, then Esc cancels back to list.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'R', Text: "R"})
	mc.renameErr = &ship.Error{Kind: ship.ErrNameTaken, Op: "machine.rename", Message: "taken"}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "crdj")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if mm.mode != machineModeRename || !strings.Contains(mm.errText, "taken") {
		t.Fatalf("failed rename should keep form open: mode=%v err=%q", mm.mode, mm.errText)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if mm.mode != machineModeList || len(a.input.modals) != 1 {
		t.Fatalf("Esc in rename: mode=%v modals=%d", mm.mode, len(a.input.modals))
	}
}

func TestMachinesRenameSuccessPreservesConnectedDoc(t *testing.T) {
	a, _, mm := setupMachinesCRUDApp(t, []ship.Machine{
		{Name: "build", ID: "m-1", Target: "ssh://build", State: "connected"},
	})
	a.session.CreateSpaceWithIDs("build", "sp-b", "bspace", "/b", "tb-b", "1", "b1")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'j', Text: "j"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'R', Mod: uv.ModShift})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "prod")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if mm.mode != machineModeList || mm.selectedName != "prod" {
		t.Fatalf("after rename: mode=%v selected=%q", mm.mode, mm.selectedName)
	}
	ms := a.session.Machines()
	if len(ms) != 1 || ms[0].Name != "prod" || ms[0].State != "connected" {
		t.Fatalf("rename did not preserve live connected state: %+v", ms)
	}
	if md, ok := a.session.Doc("prod"); !ok || len(md.Doc.Spaces) != 1 || md.Doc.Spaces[0].ID != "sp-b" {
		t.Fatalf("rename lost doc/space: ok=%v doc=%+v", ok, md)
	}
}

func TestMachinesRemoveTwoStepConfirmAndCancel(t *testing.T) {
	a, mc, mm := setupMachinesCRUDApp(t, []ship.Machine{
		{Name: "alpha", ID: "m-1", Target: "ssh://alpha", State: "connected"},
		{Name: "beta", ID: "m-2", Target: "ssh://beta", State: "connected"},
	})

	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'd', Text: "d"})
	if mm.mode != machineModeList || !a.toast.isError || a.toast.text != msgCannotRemoveLocal {
		t.Fatalf("local remove: mode=%v toast=%q err=%v", mm.mode, a.toast.text, a.toast.isError)
	}

	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'j', Text: "j"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'd', Text: "d"})
	if mm.mode != machineModeRemove || mm.targetName != "alpha" || len(mc.removeCalls) != 0 {
		t.Fatalf("remove open: mode=%v target=%q calls=%d", mm.mode, mm.targetName, len(mc.removeCalls))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Text: "n"})
	if mm.mode != machineModeList || len(mc.removeCalls) != 0 {
		t.Fatalf("cancel 'n': mode=%v calls=%d", mm.mode, len(mc.removeCalls))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyDelete})
	if mm.mode != machineModeRemove {
		t.Fatalf("Delete did not open remove confirm: %v", mm.mode)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if mm.mode != machineModeList || len(mc.removeCalls) != 0 {
		t.Fatalf("cancel Esc: mode=%v calls=%d", mm.mode, len(mc.removeCalls))
	}

	// Confirm remove alpha via 'y'.
	assertRemoveConfirmY(t, a, mc, mm, "alpha")
}

func assertRemoveConfirmY(t *testing.T, a *App, mc *machinesCRUDMockClient, mm *machinesModal, name string) {
	t.Helper()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'd', Text: "d"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'y', Text: "y"})
	waitBG(a)
	if mm.mode != machineModeList || len(mc.removeCalls) != 1 || mc.removeCalls[0] != name {
		t.Fatalf("remove 'y': mode=%v calls=%v", mm.mode, mc.removeCalls)
	}
	for _, r := range mm.rows {
		if r.name == name {
			t.Fatalf("%s still present after remove: %+v", name, mm.rows)
		}
	}
}

func TestMachinesRemoveErrorRowClickCancelAndNarrow(t *testing.T) {
	a, mc, mm := setupMachinesCRUDApp(t, []ship.Machine{
		{Name: "beta", ID: "m-2", Target: "ssh://beta", State: "connected"},
	})

	// Clicking a different row while sub-mode is open cancels sub-mode cleanly without switching.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	a.comp.renderFrame()
	box := mm.Bounds(uv.Rect(0, 0, 120, 30))
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 7, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 7, Button: uv.MouseLeft})
	if mm.mode != machineModeList || len(a.input.modals) != 1 {
		t.Fatalf("row click during Add did not cancel sub-mode cleanly: mode=%v modals=%d", mm.mode, len(a.input.modals))
	}

	mm.setCursor(1)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'd', Text: "d"})
	mc.removeErr = &ship.Error{Kind: ship.ErrInternal, Op: "machine.rm", Message: "busy"}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if mm.mode != machineModeRemove || !strings.Contains(mm.errText, "busy") {
		t.Fatalf("failed remove should stay open: mode=%v err=%q", mm.mode, mm.errText)
	}
	mc.removeErr = nil
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if len(mm.rows) != 1 || mm.rows[0].name != "" {
		t.Fatalf("rows after removing all peers = %+v, want [local]", mm.rows)
	}

	for _, sz := range [][2]int{{50, 18}, {36, 10}, {24, 7}} {
		a.comp.width, a.comp.height = sz[0], sz[1]
		a.comp.scr.Resize(sz[0], sz[1])
		for _, md := range []machineModalMode{machineModeList, machineModeAdd, machineModeRename, machineModeRemove} {
			mm.mode = md
			mm.targetName = "beta"
			mm.errText = "sample error"
			a.comp.renderFrame()
		}
	}
}

func findTextInRow(a *App, y, x0, x1 int, needle string) int {
	row := drawnRowSlice(a, y, x0, x1)
	idx := strings.Index(row, needle)
	if idx < 0 {
		return -1
	}
	return x0 + len([]rune(row[:idx]))
}
