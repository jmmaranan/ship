package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type machinesR2MockClient struct {
	*modalOpsMockClient
	mu            sync.Mutex
	addGate       chan struct{}
	addEntered    chan struct{}
	addErr        error
	addDeadline   time.Time
	addCount      atomic.Int32
	listCalls     atomic.Int32
	connectCalls  []string
	docGetCalls   []string
	docGetErr     error
	removeCalls   []string
	renameCalls   [][2]string
	listResp      []ship.Machine
	connectState  string
	listGate      chan struct{}
	connectNotify chan string
}

func (c *machinesR2MockClient) ListMachines(_ context.Context) ([]ship.Machine, error) {
	c.listCalls.Add(1)
	c.mu.Lock()
	gate := c.listGate
	c.mu.Unlock()
	if gate != nil {
		<-gate
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ship.Machine(nil), c.listResp...), nil
}

func (c *machinesR2MockClient) AddMachine(ctx context.Context, req ship.MachineAddRequest) (ship.Machine, error) {
	c.addCount.Add(1)
	c.mu.Lock()
	if dl, ok := ctx.Deadline(); ok {
		c.addDeadline = dl
	}
	entered := c.addEntered
	gate := c.addGate
	err := c.addErr
	c.mu.Unlock()
	if entered != nil {
		close(entered)
	}
	if gate != nil {
		<-gate
	}
	if err != nil {
		return ship.Machine{}, err
	}
	name := req.Name
	if name == "" {
		name = req.Target
	}
	c.mu.Lock()
	c.listResp = append(c.listResp, ship.Machine{Name: name, Target: req.Target, State: "connecting"})
	c.mu.Unlock()
	return ship.Machine{Name: name, Target: req.Target, State: ""}, nil
}

func (c *machinesR2MockClient) ConnectMachine(_ context.Context, name string) (ship.Machine, error) {
	c.mu.Lock()
	c.connectCalls = append(c.connectCalls, name)
	st := c.connectState
	if st == "" {
		st = machineStateConn
	}
	for i := range c.listResp {
		if c.listResp[i].Name == name {
			c.listResp[i].State = st
		}
	}
	ch := c.connectNotify
	c.mu.Unlock()
	if ch != nil {
		select {
		case ch <- name:
		default:
		}
	}
	return ship.Machine{Name: name, Target: "ssh://" + name, State: st}, nil
}

func (c *machinesR2MockClient) RenameMachine(_ context.Context, oldName, newName string) (ship.Machine, error) {
	c.mu.Lock()
	c.renameCalls = append(c.renameCalls, [2]string{oldName, newName})
	for i := range c.listResp {
		if c.listResp[i].Name == oldName {
			c.listResp[i].Name = newName
		}
	}
	c.mu.Unlock()
	return ship.Machine{Name: newName, State: ""}, nil
}

func (c *machinesR2MockClient) RemoveMachine(_ context.Context, name string) error {
	c.mu.Lock()
	c.removeCalls = append(c.removeCalls, name)
	next := c.listResp[:0]
	for i := range c.listResp {
		if c.listResp[i].Name != name {
			next = append(next, c.listResp[i])
		}
	}
	c.listResp = next
	c.mu.Unlock()
	return nil
}

func (c *machinesR2MockClient) DocGet(_ context.Context, _, machine string) (ship.DocSnapshot, error) {
	c.mu.Lock()
	c.docGetCalls = append(c.docGetCalls, machine)
	err := c.docGetErr
	c.mu.Unlock()
	if err != nil {
		return ship.DocSnapshot{}, err
	}
	return ship.DocSnapshot{Value: []byte(`{"spaces":[]}`), Version: 1}, nil
}

func setupMachinesR2App(t *testing.T, mc *machinesR2MockClient) (*App, *machinesModal) {
	t.Helper()
	base := &modalOpsMockClient{}
	mc.modalOpsMockClient = base
	a := setupOpsTestApp(t, base)
	a.sync.client = mc
	if len(mc.listResp) > 0 {
		a.session.ApplyMachines(mc.listResp)
	}
	_, _ = a.dispatchAction("open_machines", nil)
	mm := a.input.modals[0].modal.(*machinesModal)
	a.comp.renderFrame()
	return a, mm
}

func TestMachinesR2MutGenRefreshIsolationAndMutatingGuard(t *testing.T) {
	// B1(a): slow Add + Esc + r clears mutating and applies Add; double-Enter fires only 1 Add.
	mc := &machinesR2MockClient{
		addGate:    make(chan struct{}),
		addEntered: make(chan struct{}),
	}
	a, mm := setupMachinesR2App(t, mc)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	typeKeys(a, "vps1")
	start := time.Now()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	<-mc.addEntered
	// 2nd submit while 1st in flight is ignored by mutating guard.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if got := mc.addCount.Load(); got != 1 {
		t.Fatalf("expected mutating guard to block 2nd Add, got %d calls", got)
	}
	// B2: AddMachine timeout must be >= 25s (configured 30s).
	if rem := mc.addDeadline.Sub(start); rem < 25*time.Second {
		t.Fatalf("AddMachine deadline too short: %v", rem)
	}
	// Esc + refresh ('r') must NOT cancel in-flight Add callback.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Text: "r"})
	close(mc.addGate)
	waitBGAll(a)
	if mm.mutating || mm.loading {
		t.Fatalf("stuck flags after Add+r: mutating=%v loading=%v", mm.mutating, mm.loading)
	}
	if len(a.session.Machines()) != 1 || a.session.Machines()[0].Name != "vps1" {
		t.Fatalf("Add lost after concurrent refresh: %+v", a.session.Machines())
	}
	// Stale finishAdd with wrong mutGen must be ignored.
	mm.mutating = true
	mm.finishAdd(mm.mutGen+99, mm.formSeq, ship.MachineAddRequest{Target: "ghost"}, &ship.Machine{Name: "ghost"}, nil)
	if !mm.mutating {
		t.Fatal("stale mutGen unexpectedly cleared mutating")
	}
	mm.mutating = false

	// Slow 'r' followed by fast Add clears loading cleanly.
	mc.mu.Lock()
	mc.listGate = make(chan struct{})
	mc.addGate = nil
	mc.addEntered = nil
	gate := mc.listGate
	mc.mu.Unlock()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Text: "r"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	typeKeys(a, "vps2")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	close(gate)
	waitBGAll(a)
	if mm.loading || mm.mutating {
		t.Fatalf("stuck flags after r+Add: loading=%v mutating=%v", mm.loading, mm.mutating)
	}
}

func waitBGAll(a *App) {
	for range 6 {
		waitBG(a)
	}
}

func TestMachinesR2SlowAddDoesNotClobberOpenRenameAndB2ErrorRefresh(t *testing.T) {
	// B1(b): slow Add fails after user Esc's and opens Rename -> Rename stays open with empty errText.
	mc := &machinesR2MockClient{
		addGate:    make(chan struct{}),
		addEntered: make(chan struct{}),
		addErr:     errors.New("ssh timeout"),
		listResp:   []ship.Machine{{Name: "build", Target: "ssh://build", State: machineStateConn}},
	}
	a, mm := setupMachinesR2App(t, mc)
	beforeList := mc.listCalls.Load()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	typeKeys(a, "slowbox")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	<-mc.addEntered
	// Cancel Add UI, move to build, open Rename and type.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'j', Text: "j"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'R', Mod: uv.ModShift})
	typeKeys(a, "2")
	close(mc.addGate)
	waitBGAll(a)
	if mm.mutating {
		t.Fatal("expected mutating cleared after slow Add error")
	}
	if mm.mode != machineModeRename || mm.errText != "" || mm.renameInput.text != "build2" {
		t.Fatalf("slow Add clobbered open Rename: mode=%v err=%q text=%q", mm.mode, mm.errText, mm.renameInput.text)
	}
	// B2: Add error path must still call fetchMachines().
	if mc.listCalls.Load() <= beforeList {
		t.Fatalf("Add error path did not trigger fetchMachines (before=%d after=%d)", beforeList, mc.listCalls.Load())
	}
}

func TestMachinesR2B3NoRetryAfterRemovedOrUnknown(t *testing.T) {
	mc := &machinesR2MockClient{
		docGetErr: &ship.Error{Kind: ship.ErrMachineUnknown, Op: "doc.get", Message: "unknown"},
	}
	a, _ := setupMachinesR2App(t, mc)
	// Late "removed" event for forgotten machine must NOT call DocGet.
	a.sync.maybeFetchLatePeer(&ship.Event{Method: eventMethodEvent, Type: "removed", Terminal: "gone/t1"})
	waitBG(a)
	mc.mu.Lock()
	calls := len(mc.docGetCalls)
	mc.mu.Unlock()
	if calls != 0 {
		t.Fatalf("late removed event triggered %d DocGet calls, want 0", calls)
	}
	// ErrMachineUnknown on DocGet must NOT arm retry backoff or show retry toast.
	a.sync.fetchDoc("gone")
	waitBG(a)
	if _, ok := a.sync.docGetRetryAt["gone"]; ok {
		t.Fatal("ErrMachineUnknown armed docGetRetryAt retry")
	}
	if strings.Contains(a.toast.text, "retrying") {
		t.Fatalf("ErrMachineUnknown showed retry toast: %q", a.toast.text)
	}
}

func TestMachinesR2B4AutoConnectAfterAdd(t *testing.T) {
	mc := &machinesR2MockClient{connectState: machineStateConn}
	a, mm := setupMachinesR2App(t, mc)
	beforeList := mc.listCalls.Load()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	typeKeys(a, "vps")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBGAll(a)
	a.comp.renderFrame()
	if mc.listCalls.Load() <= beforeList {
		t.Fatal("Add success did not trigger fetchMachines")
	}
	mc.mu.Lock()
	connCalls := append([]string(nil), mc.connectCalls...)
	docCalls := append([]string(nil), mc.docGetCalls...)
	mc.mu.Unlock()
	if len(connCalls) != 1 || connCalls[0] != "vps" {
		t.Fatalf("Add did not auto-connect vps: %v", connCalls)
	}
	if len(docCalls) == 0 || docCalls[0] != "vps" {
		t.Fatalf("auto-connect did not call fetchDoc(vps): %v", docCalls)
	}
	if got := a.session.Machines()[0].State; got != machineStateConn || mm.rows[1].state != machineStateConn {
		t.Fatalf("newly added peer did not transition to connected: session=%q row=%q", got, mm.rows[1].state)
	}
}

func TestMachinesR2B5RemoveActiveRemoteResizesLocalPaneAndUX(t *testing.T) {
	mc := &machinesR2MockClient{
		listResp: []ship.Machine{
			{Name: "alpha", Target: "ssh://alpha", State: machineStateConn},
			{Name: "zeta", Target: "ssh://zeta", State: machineStateConn},
		},
	}
	a, mm := setupMachinesR2App(t, mc)
	// Seed a local runtime stuck at a tiny size, then activate remote space on zeta.
	rtLocal := newPaneRuntime(a, "t1", 20, 6)
	t.Cleanup(rtLocal.close)
	a.runtimes["t1"] = rtLocal
	a.session.CreateSpaceWithIDs("zeta", "sp-z", "zsp", "/z", "tb-z", "1", "z1")
	a.actionSelectSpace("zeta", "sp-z")
	// Add an active runtime for zeta/z1 so reconcileAttachments detaches it on Remove.
	rtZ := newPaneRuntime(a, "zeta/z1", 40, 12)
	a.runtimes["zeta/z1"] = rtZ
	a.comp.width, a.comp.height = 120, 30
	a.comp.scr.Resize(120, 30)

	// Select zeta, test cancel 'n' + waitBG before asserting 0 RemoveMachine calls.
	mm.setCursor(2)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'd', Text: "d"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Text: "n"})
	waitBG(a)
	if len(mc.removeCalls) != 0 {
		t.Fatalf("cancel 'n' called RemoveMachine: %v", mc.removeCalls)
	}

	// Wheel ignored inside sub-forms (start from row 0 so removing the guard moves cursor down!);
	// clicking Add field focuses it.
	mm.setCursor(0)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	a.comp.renderFrame()
	box := mm.Bounds(uv.Rect(0, 0, 120, 30))
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 4, Button: uv.MouseLeft})
	if mm.addForm.focus != 1 {
		t.Fatalf("clicking Name field set focus=%d, want 1", mm.addForm.focus)
	}
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: box.Min.X + 4, Y: box.Min.Y + 8, Button: uv.MouseWheelDown})
	if mm.cursor != 0 {
		t.Fatalf("wheel changed cursor inside Add form: %d, want 0", mm.cursor)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	mm.setCursor(2)

	// Seed docGet retry state for zeta to verify clearMachineDocState on Remove.
	a.sync.docGetRetryAt["zeta"] = time.Now().Add(time.Minute)
	a.sync.docGetBackoff["zeta"] = time.Second
	a.sync.docGetToasted["zeta"] = true

	// Remove active remote zeta -> detaches zeta/z1, clears doc state, and resizes landed local t1.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'd', Text: "d"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'y', Text: "y"})
	waitBGAll(a)
	if _, still := a.runtimes["zeta/z1"]; still {
		t.Fatal("Remove did not reconcile/detach removed remote runtime zeta/z1")
	}
	if _, hasRetry := a.sync.docGetRetryAt["zeta"]; hasRetry || a.sync.docGetBackoff["zeta"] != 0 || a.sync.docGetToasted["zeta"] {
		t.Fatal("Remove did not clearMachineDocState for zeta")
	}
	if w, h := rtLocal.vt.Size(); w <= 20 || h <= 6 {
		t.Fatalf("landed local pane did not resize after Remove: %dx%d", w, h)
	}

	// Add a second peer ("mike") so >=2 peers exist when verifying name-anchored selection after Rename.
	a.session.UpsertMachine(&ship.Machine{Name: "mike", Target: "ssh://mike", State: machineStateConn})
	mc.mu.Lock()
	mc.listResp = append(mc.listResp, ship.Machine{Name: "mike", Target: "ssh://mike", State: machineStateConn})
	mc.mu.Unlock()
	mm.rebuildRows()

	// Rename paste sanitize/cap (32 runes) + selectedName preserved even when another sorts earlier.
	mm.setCursor(1) // alpha
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'R', Mod: uv.ModShift})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	a.input.handlePaste(uv.PasteEvent{Content: "mid\u0085" + strings.Repeat("m", 40)})
	if got := mm.renameInput.text; len([]rune(got)) != maxMachineNameRunes || strings.ContainsRune(got, '\u0085') {
		t.Fatalf("rename paste sanitize/cap failed: len=%d val=%q", len([]rune(got)), got)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "omega")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBGAll(a)
	a.session.UpsertMachine(&ship.Machine{Name: "aardvark", Target: "ssh://aardvark", State: machineStateConn})
	a.comp.renderFrame()
	if mm.selectedName != "omega" || mm.rows[mm.cursor].name != "omega" {
		t.Fatalf("selectedName lost after rename + earlier insert: sel=%q cur=%q", mm.selectedName, mm.rows[mm.cursor].name)
	}
	// Verify footer fits inside 76-col modal box.
	if n := len([]rune(machinesListFooter)); n > 72 {
		t.Fatalf("machinesListFooter too wide for 76-col modal (%d runes): %q", n, machinesListFooter)
	}
}

func TestMachinesR3FormSeqIsolationAllModes(t *testing.T) {
	mc := &machinesR2MockClient{
		listResp: []ship.Machine{{Name: "alpha", Target: "ssh://alpha", State: machineStateConn}},
	}
	a, mm := setupMachinesR2App(t, mc)

	// Add #1 in flight -> Esc -> open Add #2 -> Add #1 success & error do NOT touch Add #2.
	mm.openAdd()
	seq1 := mm.formSeq
	mm.mutating = true
	mm.mutGen++
	gen1 := mm.mutGen
	mm.openAdd()
	mm.addForm.target.set("new-target")
	mm.finishAdd(gen1, seq1, ship.MachineAddRequest{Target: "old"}, &ship.Machine{Name: "old"}, errors.New("boom"))
	if mm.mode != machineModeAdd || mm.errText != "" || mm.addForm.target.text != "new-target" {
		t.Fatalf("Add #1 error clobbered Add #2: mode=%v err=%q target=%q", mm.mode, mm.errText, mm.addForm.target.text)
	}
	mm.mutating = true
	mm.mutGen++
	mm.finishAdd(mm.mutGen, seq1, ship.MachineAddRequest{Target: "old"}, &ship.Machine{Name: "old"}, nil)
	if mm.mode != machineModeAdd || mm.addForm.target.text != "new-target" {
		t.Fatalf("Add #1 success closed Add #2: mode=%v target=%q", mm.mode, mm.addForm.target.text)
	}

	// Rename #1 in flight -> Esc -> open Rename #2 -> Rename #1 does NOT close Rename #2 or inject errText.
	mm.setCursor(1)
	mm.openRename()
	rSeq1 := mm.formSeq
	mm.openRename()
	mm.renameInput.set("typed2")
	mm.mutating = true
	mm.mutGen++
	mm.finishRename(mm.mutGen, rSeq1, "alpha", "renamed1", errors.New("r-err"))
	if mm.mode != machineModeRename || mm.errText != "" || mm.renameInput.text != "typed2" {
		t.Fatalf("Rename #1 error clobbered Rename #2: mode=%v err=%q text=%q", mm.mode, mm.errText, mm.renameInput.text)
	}
	mm.mutating = true
	mm.mutGen++
	mm.finishRename(mm.mutGen, rSeq1, "alpha", "renamed1", nil)
	if mm.mode != machineModeRename || mm.renameInput.text != "typed2" {
		t.Fatalf("Rename #1 success closed Rename #2: mode=%v text=%q", mm.mode, mm.renameInput.text)
	}

	// Remove #1 in flight -> Esc -> open Remove #2 -> Remove #1 does NOT close Remove #2.
	mm.openRemove()
	rmSeq1 := mm.formSeq
	mm.openRemove()
	mm.mutating = true
	mm.mutGen++
	mm.finishRemove(mm.mutGen, rmSeq1, "renamed1", nil)
	if mm.mode != machineModeRemove {
		t.Fatalf("Remove #1 success closed Remove #2: mode=%v", mm.mode)
	}
	// Busy toast shown if submit pressed while mutating.
	mm.mutating = true
	mm.openAdd()
	mm.addForm.target.set("vps")
	mm.submitAdd()
	if a.toast.text != msgMachineOpBusy {
		t.Fatalf("busy toast = %q, want %q", a.toast.text, msgMachineOpBusy)
	}
	mm.mutating = false
	waitBGAll(a)
}

func TestMachinesR3FetchMachinesCoalescesStaleReply(t *testing.T) {
	mc := &machinesR2MockClient{
		listGate: make(chan struct{}),
		listResp: []ship.Machine{{Name: "vps", Target: "ssh://vps", State: "connecting"}},
	}
	a, mm := setupMachinesR2App(t, mc)
	// Start stale ListMachines #1 (returns "connecting").
	a.sync.fetchMachines()
	// Update server state to "connected" and call fetchMachines() again while #1 is in flight.
	mc.mu.Lock()
	mc.listResp = []ship.Machine{{Name: "vps", Target: "ssh://vps", State: machineStateConn}}
	mc.mu.Unlock()
	a.sync.fetchMachines()
	if !a.sync.machineRefreshAgain {
		t.Fatal("expected machineRefreshAgain set when fetchMachines called while in flight")
	}
	// Release #1 -> must discard stale "connecting" and re-run #2 returning "connected".
	mc.mu.Lock()
	gate := mc.listGate
	mc.listGate = nil
	mc.mu.Unlock()
	close(gate)
	waitBGAll(a)
	mm.rebuildRows()
	if got := a.session.Machines()[0].State; got != machineStateConn {
		t.Fatalf("coalesced fetchMachines kept stale state %q, want connected", got)
	}
	if mc.listCalls.Load() < 2 {
		t.Fatalf("expected >= 2 ListMachines calls for coalesced refresh, got %d", mc.listCalls.Load())
	}
}
