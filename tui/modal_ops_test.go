package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type modalOpsMockClient struct {
	ship.CoreClient
	mu          sync.Mutex
	templates   []ship.Template
	tplErr      error
	machines    []ship.Machine
	connectErr  error
	connectName string
	runReqs     []ship.RunRequest
	labelsErr   error
	labelGate   chan struct{}
	labelCalls  []map[string]string
	tplGate     chan struct{}
}

func (c *modalOpsMockClient) ListTemplates(_ context.Context) ([]ship.Template, error) {
	if c.tplGate != nil {
		<-c.tplGate
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tplErr != nil {
		return nil, c.tplErr
	}
	return append([]ship.Template(nil), c.templates...), nil
}

func (c *modalOpsMockClient) ListMachines(_ context.Context) ([]ship.Machine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ship.Machine(nil), c.machines...), nil
}

func (c *modalOpsMockClient) ConnectMachine(_ context.Context, name string) (ship.Machine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connectName = name
	if c.connectErr != nil {
		return ship.Machine{}, c.connectErr
	}
	for i := range c.machines {
		if c.machines[i].Name == name {
			c.machines[i].State = "connected"
			return c.machines[i], nil
		}
	}
	return ship.Machine{Name: name, Target: "ssh://box", State: "connected"}, nil
}

func (c *modalOpsMockClient) RunTerminal(_ context.Context, req ship.RunRequest) (ship.Terminal, error) { //nolint:gocritic // hugeParam: implements ship.CoreClient
	c.mu.Lock()
	defer c.mu.Unlock()
	c.runReqs = append(c.runReqs, req)
	return ship.Terminal{Address: "t9", State: "live", Cwd: req.Cwd}, nil
}

func (c *modalOpsMockClient) SetLabels(_ context.Context, _ string, labels map[string]string) (ship.Terminal, error) {
	if c.labelGate != nil {
		<-c.labelGate
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make(map[string]string, len(labels))
	for k, v := range labels {
		cp[k] = v
	}
	c.labelCalls = append(c.labelCalls, cp)
	if c.labelsErr != nil {
		return ship.Terminal{}, c.labelsErr
	}
	return ship.Terminal{Address: "t1", State: "live", Labels: cp}, nil
}

func (c *modalOpsMockClient) DocGet(_ context.Context, _, _ string) (ship.DocSnapshot, error) {
	return ship.DocSnapshot{}, nil
}

func (c *modalOpsMockClient) DocSet(_ context.Context, _, _ string, _ any, v uint64) (uint64, error) {
	return v + 1, nil
}

func (c *modalOpsMockClient) Attach(_ context.Context, _ ship.AttachRequest) (ship.Stream, error) {
	return nil, errors.New("unused")
}

func setupOpsTestApp(t *testing.T, mc *modalOpsMockClient) *App {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	a.sync.client = mc
	a.comp.width, a.comp.height = 120, 30
	a.comp.scr.Resize(120, 30)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/repo", Labels: map[string]string{ship.LabelSeen: "4"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/repo", "tb1", "tab1", "t1")
	a.comp.renderFrame()
	return a
}

func TestLauncherTemplateArgvAndBrokenRefusal(t *testing.T) {
	badErr := "missing binary"
	mc := &modalOpsMockClient{
		tplGate: make(chan struct{}),
		templates: []ship.Template{
			{Name: "claude", Description: "Claude Code", Command: "claude --resume"},
			{Name: "broken", Description: "Broken", Error: &badErr},
		},
	}
	a := setupOpsTestApp(t, mc)
	_, _ = a.dispatchAction("open_launcher", nil)
	m := a.input.modals[0].modal.(*launcherModal)
	if !m.loading {
		t.Fatal("expected loading state while ListTemplates is pending")
	}
	close(mc.tplGate)
	waitBG(a)

	// Broken template refused cleanly.
	typeKeys(a, "broken")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(a.input.modals) != 1 || !a.toast.isError {
		t.Fatal("broken template should be refused with error toast keeping modal open")
	}

	// B3: valid template spawns with Argv: []string{"claude"} and Line: "".
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "claude")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	mc.mu.Lock()
	defer mc.mu.Unlock()
	if len(mc.runReqs) != 1 || len(mc.runReqs[0].Argv) != 1 || mc.runReqs[0].Argv[0] != "claude" || mc.runReqs[0].Line != "" {
		t.Fatalf("runReqs = %+v, want Argv=[claude] Line=''", mc.runReqs)
	}
}

func TestMachinesUnreachableRefusalRemoteOmitCwdAndConnect(t *testing.T) {
	why := "ssh timeout"
	mc := &modalOpsMockClient{
		machines: []ship.Machine{
			{Name: "build", Target: "ssh://build", State: "unreachable", Why: &why},
		},
	}
	a := setupOpsTestApp(t, mc)
	a.session.ApplyMachines(mc.machines)

	_, _ = a.dispatchAction("open_machines", nil)
	m := a.input.modals[0].modal.(*machinesModal)
	// Move to build (unreachable) -> Enter refused cleanly.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'j', Text: "j"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(a.input.modals) != 1 || !a.toast.isError {
		t.Fatal("unreachable machine should refuse Enter spawn")
	}
	// Connect -> succeeds and fetches doc.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'c', Text: "c"})
	waitBG(a)
	if mc.connectName != "build" || m.rows[1].state != "connected" {
		t.Fatalf("connect failed: name=%q state=%q", mc.connectName, m.rows[1].state)
	}
	// Enter on connected remote with loaded empty doc -> omits Cwd.
	if _, err := a.session.ApplyRemoteDoc("build", ship.DocSnapshot{Value: []byte(`{"spaces":[]}`), Version: 1}); err != nil {
		t.Fatal(err)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	mc.mu.Lock()
	defer mc.mu.Unlock()
	if len(mc.runReqs) != 1 || mc.runReqs[0].On != "build" || mc.runReqs[0].Cwd != "" {
		t.Fatalf("remote spawn req = %+v, want On=build Cwd=''", mc.runReqs)
	}
}

func TestRenameSurgicalRollbackAndUnchangedSkip(t *testing.T) {
	mc := &modalOpsMockClient{}
	a := setupOpsTestApp(t, mc)

	// Rename space (reject empty, sanitize C1, cap 80 runes).
	_, _ = a.dispatchAction("rename_space", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(a.input.modals) != 1 {
		t.Fatal("empty space rename should keep modal open")
	}
	a.input.handlePaste(uv.PasteEvent{Content: "api\x85" + strings.Repeat("z", 100)})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if got := lookupSpaceName(a.session, "", "sp1"); len([]rune(got)) != maxRenameRunes || strings.ContainsRune(got, '\x85') {
		t.Fatalf("space rename sanitize/cap failed: len=%d val=%q", len([]rune(got)), got)
	}

	// Unchanged pane rename skips SetLabels.
	_, _ = a.dispatchAction("rename_pane", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitBG(a)
	if len(mc.labelCalls) != 0 {
		t.Fatalf("unchanged rename sent %d SetLabels calls, want 0", len(mc.labelCalls))
	}

	// B7: failed rename 1 preserves concurrent herdr.seen AND does not clobber rename 2.
	mc.mu.Lock()
	mc.labelsErr = errors.New("denied")
	mc.labelGate = make(chan struct{})
	mc.mu.Unlock()
	_, _ = a.dispatchAction("rename_pane", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "First")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	// Concurrent herdr.seen advance while First is in flight.
	setSingleTerminalLabel(a.session, "t1", ship.LabelSeen, "9", true)
	close(mc.labelGate)
	waitBG(a)
	term, _ := a.session.Terminal("t1")
	if term.Labels[ship.LabelSeen] != "9" {
		t.Fatalf("rollback clobbered concurrent herdr.seen: %+v", term.Labels)
	}
	if term.Labels[ship.LabelTitle] != "" {
		t.Fatalf("failed First did not roll back LabelTitle: %q", term.Labels[ship.LabelTitle])
	}

	// Race test: First fails AFTER Second already overwrote LabelTitle -> must keep Second.
	mc.labelGate = make(chan struct{})
	_, _ = a.dispatchAction("rename_pane", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "Stale")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	setSingleTerminalLabel(a.session, "t1", ship.LabelTitle, "Newer", true)
	close(mc.labelGate)
	waitBG(a)
	term, _ = a.session.Terminal("t1")
	if term.Labels[ship.LabelTitle] != "Newer" {
		t.Fatalf("stale failed rename clobbered Newer: %q", term.Labels[ship.LabelTitle])
	}
}
