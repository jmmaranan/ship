package tui

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/jmmaranan/ship"
)

type captureStream struct {
	mu   sync.Mutex
	sent []byte
}

func (s *captureStream) ChannelID() uint32                 { return 1 }
func (s *captureStream) TerminalSnapshot() ship.Terminal   { return ship.Terminal{} }
func (s *captureStream) SupportsResizeNotifications() bool { return false }
func (s *captureStream) SupportsAutomaticInput() bool      { return false }
func (s *captureStream) Events() <-chan ship.StreamEvent   { return nil }
func (s *captureStream) Done() <-chan struct{}             { return nil }
func (s *captureStream) Err() error                        { return nil }
func (s *captureStream) SendAutomaticInput([]byte) error   { return nil }
func (s *captureStream) SendCredit(uint32) error           { return nil }
func (s *captureStream) Resize(uint16, uint16) error       { return nil }
func (s *captureStream) Focus(bool) error                  { return nil }
func (s *captureStream) SendFacts(ship.Display) error      { return nil }
func (s *captureStream) Close() error                      { return nil }
func (s *captureStream) SendInput(p []byte) error {
	s.mu.Lock()
	s.sent = append(s.sent, p...)
	s.mu.Unlock()
	return nil
}
func (s *captureStream) sentBytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.sent...)
}

type controlOpsCore struct {
	modalOpsMockClient
	mu     sync.Mutex
	runs   []ship.RunRequest
	killed []string
}

func (c *controlOpsCore) HelloInfo() (ver string, core ship.CoreInfo, features []string) {
	return "0.1.23-test", ship.CoreInfo{ID: "c", Name: "test"}, nil
}

func (c *controlOpsCore) RunTerminal(_ context.Context, req ship.RunRequest) (ship.Terminal, error) { //nolint:gocritic // satisfies ship.CoreClient interface
	c.mu.Lock()
	c.runs = append(c.runs, req)
	id := fmt.Sprintf("t_new%d", len(c.runs))
	c.mu.Unlock()
	return ship.Terminal{Address: id, State: "live", Cwd: req.Cwd, Argv: req.Argv}, nil
}

func (c *controlOpsCore) KillTerminal(_ context.Context, addr string) (ship.Terminal, error) {
	c.mu.Lock()
	c.killed = append(c.killed, addr)
	c.mu.Unlock()
	return ship.Terminal{Address: addr, State: "finished"}, nil
}

func (c *controlOpsCore) RemoveTerminal(_ context.Context, _ string) error { return nil }

func (c *controlOpsCore) killedAddrs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.killed...)
}

func (c *controlOpsCore) runReqs() []ship.RunRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ship.RunRequest, len(c.runs))
	copy(out, c.runs)
	return out
}

func TestControlOpsPingLSStatusAndSplitBefore(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	core := &controlOpsCore{}
	a.sync.client = core
	a.opts.Version = "v2.test"
	a.opts.ControlSocket = "/tmp/ctl.sock"
	a.opts.TerminalBrowserSocket = "/tmp/tb.sock"
	a.comp.width, a.comp.height = 120, 36
	a.comp.scr.Resize(120, 36)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", Name: strPtr("Main"), State: "live", Cwd: "/repo", Argv: []string{"bash"}},
		{Address: "t2", Name: strPtr("Helper"), State: "live", Cwd: "/other", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked, Message: "wait"}},
		{Address: "t3", Name: strPtr("OtherWS"), State: "live", Cwd: "/docs", Argv: []string{"bash"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/repo", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("", "sp2", "docs", "/docs", "tb2", "1", "t3")
	a.session.SelectSpace("", "sp1")
	rt1 := newPaneRuntime(a, "t1", 40, 12)
	t.Cleanup(rt1.close)
	a.runtimes["t1"] = rt1
	ops := controlOps{app: a}

	// ping includes version and accurate has_terminal.
	p1 := ops.handlePing("t1")
	if p1["has_terminal"] != true || p1["version"] != "v2.test" {
		t.Fatalf("unexpected ping for mounted t1: %+v", p1)
	}
	if ops.handlePing("t_missing")["has_terminal"] != false {
		t.Fatal("expected has_terminal=false for unmounted caller")
	}

	// ls uses active_space_id and does NOT leak global active_tab to inactive space.
	ls := ops.lsSnapshot()
	spaces := ls["spaces"].([]map[string]any)
	if ls["active_space_id"] != "sp1" || len(spaces) != 2 || len(ls["unmounted"].([]map[string]any)) != 1 {
		t.Fatalf("unexpected ls snapshot: %+v", ls)
	}
	if spaces[0]["active_tab"] != "tb1" || spaces[1]["active_tab"] == "tb1" {
		t.Fatalf("inactive space leaked global active_tab: %+v", spaces)
	}

	// richStatus includes control_socket & active_terminal.
	st := ops.richStatus()
	if st.ControlSocket != "/tmp/ctl.sock" || st.ActiveTerminal != "t1" {
		t.Fatalf("unexpected richStatus: %+v", st)
	}

	assertSplitTargetsEnvAndNoFocus(t, a, core, ops)
	assertSpaceTargetingAndErrors(t, a, core, ops)
}

func assertSplitTargetsEnvAndNoFocus(t *testing.T, a *App, core *controlOpsCore, ops controlOps) {
	t.Helper()
	assertSplitErrorsAndCallerTab(t, a, ops)
	// split_left inserts before t1 with weight ~0.35 and sets TERMINAL_BROWSER_TERMINAL_SOCKET only for local spawns.
	if _, err := ops.execute(&ship.ControlRequest{
		Op: "do", Action: "split_left",
		Args: map[string]any{"pane": "t1", "size": 0.35, "cwd": "/repo", "argv": []string{"echo", "hi"}, "focus": false},
	}); err != nil {
		t.Fatalf("split_left: %v", err)
	}
	waitBG(a)
	if a.activeTerminalAddr() != "t1" {
		t.Fatalf("split_left with focus=false stole focus to %q", a.activeTerminalAddr())
	}
	md, _ := a.session.Doc("")
	root := md.Doc.Spaces[0].Tabs[0].Root
	if len(root.Children) != 2 || root.Children[1].Content.Terminal != "t1" {
		t.Fatalf("split_left did not insert before t1: %+v", root.Children)
	}
	if w := *root.Children[0].Size.Weight; w < 0.34 || w > 0.36 {
		t.Fatalf("split_left weight=%v, want ~0.35", w)
	}
	runs := core.runReqs()
	last := runs[len(runs)-1]
	if last.Env["TERMINAL_BROWSER_TERMINAL_SOCKET"] != "/tmp/tb.sock" {
		t.Fatalf("expected TERMINAL_BROWSER_TERMINAL_SOCKET in local spawn env, got %+v", last.Env)
	}
	if _, has := last.Env["HERDR_PANE_ID"]; has {
		t.Fatal("must never set HERDR_PANE_ID")
	}
	// Remote spawn MUST NOT inject local TERMINAL_BROWSER_TERMINAL_SOCKET.
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "new_space", Args: map[string]any{"machine": "remote1", "name": "rem"}}); err != nil {
		t.Fatalf("remote new_space: %v", err)
	}
	waitBG(a)
	runs = core.runReqs()
	if _, has := runs[len(runs)-1].Env["TERMINAL_BROWSER_TERMINAL_SOCKET"]; has {
		t.Fatalf("remote spawn must NOT receive local TERMINAL_BROWSER_TERMINAL_SOCKET: %+v", runs[len(runs)-1].Env)
	}
}

func assertSplitErrorsAndCallerTab(t *testing.T, a *App, ops controlOps) {
	t.Helper()
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "split_left", Args: map[string]any{"pane": "no_such"}}); !ship.IsErrorKind(err, ship.ErrNotFound) {
		t.Fatalf("missing explicit pane err=%v, want ErrNotFound", err)
	}
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "no_such"}}); !ship.IsErrorKind(err, ship.ErrNotFound) {
		t.Fatalf("missing explicit focus terminal err=%v, want ErrNotFound", err)
	}
	for _, bad := range []any{"NaN", "Inf", "0.5junk", 0.1, 0.99} {
		if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "split_right", Args: map[string]any{"size": bad}}); !ship.IsErrorKind(err, ship.ErrInvalid) {
			t.Fatalf("bad size %v err=%v, want ErrInvalid", bad, err)
		}
	}
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "new_tab", Caller: "t3", Args: map[string]any{"focus": false}}); err != nil {
		t.Fatalf("caller new_tab: %v", err)
	}
	waitBG(a)
	if _, sp, _, _ := a.session.ActiveCursor(); sp != "sp1" {
		t.Fatalf("noFocus new_tab stole focus to %q, want sp1", sp)
	}
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "split_right", Caller: "t3", Args: map[string]any{"focus": false}}); err != nil {
		t.Fatalf("caller split_right: %v", err)
	}
	waitBG(a)
	md, _ := a.session.Doc("")
	if len(md.Doc.Spaces[1].Tabs) < 2 || len(md.Doc.Spaces[1].Tabs[0].Root.Children) != 2 {
		t.Fatalf("caller-targeted tab/split did not hit sp2: tabs=%d rootChildren=%d", len(md.Doc.Spaces[1].Tabs), len(md.Doc.Spaces[1].Tabs[0].Root.Children))
	}
}

func assertSpaceTargetingAndErrors(t *testing.T, a *App, core *controlOpsCore, ops controlOps) {
	t.Helper()
	// Unknown explicit space returns ErrNotFound for all four space ops.
	for _, act := range []string{"select_space", "toggle_pin_space", "rename_space", "delete_space"} {
		args := map[string]any{"space_id": "nonexistent"}
		if act == "rename_space" {
			args["name"] = "renamed"
		}
		if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: act, Args: args}); !ship.IsErrorKind(err, ship.ErrNotFound) {
			t.Fatalf("%s nonexistent err=%v, want ErrNotFound", act, err)
		}
	}
	// Rename explicit space sp2 directly (without opening modal).
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "rename_space", Args: map[string]any{"space_id": "sp2", "name": "library"}}); err != nil {
		t.Fatalf("rename_space: %v", err)
	}
	if len(a.input.modals) != 0 {
		t.Fatal("rename_space with explicit name must NOT open interactive modal")
	}
	md, _ := a.session.Doc("")
	if md.Doc.Spaces[1].Name != "library" {
		t.Fatalf("sp2 name=%q, want library", md.Doc.Spaces[1].Name)
	}
	// Pin explicit space sp2 while sp1 stays active.
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "toggle_pin_space", Args: map[string]any{"space_id": "library"}}); err != nil {
		t.Fatalf("toggle_pin_space: %v", err)
	}
	md, _ = a.session.Doc("")
	if !md.Doc.Spaces[1].Pinned || md.Doc.Spaces[0].Pinned {
		t.Fatalf("pin hit wrong space: sp1=%v sp2=%v", md.Doc.Spaces[0].Pinned, md.Doc.Spaces[1].Pinned)
	}
	// Direct focus_terminal by space switches active space (sp2 was renamed to "library" above).
	assertFocusSpaceByName(t, a, ops, "library", "sp2", "sp1")
	// Delete explicit space sp2 while sp1 stays active and intact; verify t3 (sp2) is killed, NOT t1.
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "delete_space", Args: map[string]any{"space_id": "sp2"}}); err != nil {
		t.Fatalf("delete_space sp2: %v", err)
	}
	waitBG(a)
	md, _ = a.session.Doc("")
	if len(md.Doc.Spaces) != 1 || md.Doc.Spaces[0].ID != "sp1" {
		t.Fatalf("delete_space deleted wrong space: %+v", md.Doc.Spaces)
	}
	killed := core.killedAddrs()
	if len(killed) != 1 || killed[0] != "t3" {
		t.Fatalf("delete_space sp2 killed=%v, want [t3]", killed)
	}
	assertSpaceNamePrecedenceAndAmbiguity(t, a, ops)
}

func assertFocusSpaceByName(t *testing.T, a *App, ops controlOps, name, wantID, restoreID string) {
	t.Helper()
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"space": name}}); err != nil {
		t.Fatalf("focus space %s: %v", name, err)
	}
	if _, sp, _, _ := a.session.ActiveCursor(); sp != wantID {
		t.Fatalf("focus space %s left active space=%q, want %s", name, sp, wantID)
	}
	a.session.SelectSpace("", restoreID)
}

func assertSpaceNamePrecedenceAndAmbiguity(t *testing.T, a *App, ops controlOps) {
	t.Helper()
	a.session.CreateSpaceWithIDs("", "spA", "2", "/a", "tbA", "1", "tA")
	a.session.CreateSpaceWithIDs("", "spB", "dup", "/b", "tbB", "1", "tB")
	a.session.CreateSpaceWithIDs("", "spC", "dup", "/c", "tbC", "1", "tC")
	if m, id := ops.resolveSpaceRef("2"); m != "" || id != "spA" {
		t.Fatalf("resolveSpaceRef(\"2\") = (%q, %q), want (\"\", \"spA\")", m, id)
	}
	if _, err := ops.execute(&ship.ControlRequest{Op: "do", Action: "delete_space", Args: map[string]any{"space_id": "dup"}}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("ambiguous delete_space err=%v, want ErrInvalid", err)
	}
}

func TestControlOpsTermBrowserMethods(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	a.sync.client = &controlOpsCore{}
	pid1, pid2 := uint32(1010), uint32(2020)
	prevTTY := lookupProcessTTY
	lookupProcessTTY = func(pid int) string {
		if pid == 1010 {
			return "/dev/pts/1"
		}
		if pid == 2020 {
			return "/dev/pts/2"
		}
		return ""
	}
	t.Cleanup(func() { lookupProcessTTY = prevTTY })

	// Remote terminal with colliding local PID must be skipped in TTY/PID matching and report tty: nil.
	remPID := uint32(1010)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/same", PID: &pid1, Argv: []string{"bash"}},
		{Address: "t2", State: "live", Cwd: "/same", PID: &pid2, Argv: []string{"bash"}},
		{Address: "rem/t9", State: "live", Cwd: "/rem", PID: &remPID, Argv: []string{"bash"}},
	})
	a.session.ApplyMachines([]ship.Machine{{Name: "rem", State: "online"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/same", "tb1", "1", "t1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")
	a.session.CreateSpaceWithIDs("rem", "spR", "remote", "/rem", "tbR", "1", "t9")
	ops := controlOps{app: a}

	// listPanes reports real TTYs for local panes and nil for remote pane.
	lp, err := ops.handleTB("listPanes", nil)
	panes := lp.(map[string]any)["panes"].([]map[string]any)
	if err != nil || len(panes) != 3 || panes[0]["tty"] != "/dev/pts/1" || panes[1]["tty"] != "/dev/pts/2" || panes[2]["tty"] != nil {
		t.Fatalf("tb.listPanes unexpected TTYs: %+v err=%v", lp, err)
	}
	// getCurrentPane: TTY match takes precedence, then ancestor PID, then unique cwd, else nil (never blind active fallback!).
	cpTTY, _ := ops.handleTB("getCurrentPane", map[string]any{"tty": "/dev/pts/1", "ancestor_pids": []int{2020}})
	if cpTTY.(map[string]any)["pane"].(map[string]any)["id"] != "t1" {
		t.Fatalf("TTY match should beat ancestor PID: %+v", cpTTY)
	}
	cpAnc, _ := ops.handleTB("getCurrentPane", map[string]any{"ancestor_pids": []int{9999, 1010}})
	if cpAnc.(map[string]any)["pane"].(map[string]any)["id"] != "t1" {
		t.Fatalf("ancestor PID match failed: %+v", cpAnc)
	}
	cpNone, _ := ops.handleTB("getCurrentPane", map[string]any{"caller_cwd": "/same", "ancestor_pids": []int{8888}})
	if cpNone.(map[string]any)["pane"] != nil {
		t.Fatalf("ambiguous cwd with no TTY/PID must return nil pane, got %+v", cpNone)
	}
	assertTBNeighborErrorsAndPasteKey(t, a, ops)
}

func assertTBNeighborErrorsAndPasteKey(t *testing.T, a *App, ops controlOps) {
	t.Helper()
	nb, err := ops.handleTB("neighbor", map[string]any{"from": map[string]any{"id": "t2"}, "direction": "left"})
	if err != nil || nb.(map[string]any)["pane"].(map[string]any)["id"] != "t1" {
		t.Fatalf("expected left neighbor t1, got %+v err=%v", nb, err)
	}
	if _, err := ops.handleTB("split", map[string]any{"from": map[string]any{"id": "missing"}}); !ship.IsErrorKind(err, ship.ErrNotFound) {
		t.Fatalf("tb.split missing from.id err=%v, want ErrNotFound", err)
	}
	if _, err := ops.handleTB("focusPane", map[string]any{"pane": map[string]any{"id": "missing"}}); !ship.IsErrorKind(err, ship.ErrNotFound) {
		t.Fatalf("tb.focusPane missing id err=%v, want ErrNotFound", err)
	}
	rt1 := newPaneRuntime(a, "t1", 40, 12)
	t.Cleanup(rt1.close)
	ms := &captureStream{}
	rt1.setStream(ms)
	a.runtimes["t1"] = rt1
	if _, err := ops.handleTB("pasteKey", map[string]any{"pane": map[string]any{"id": "t1"}}); err != nil {
		t.Fatalf("tb.pasteKey attached: %v", err)
	}
	if sent := ms.sentBytes(); !bytes.Equal(sent, []byte{0x16}) {
		t.Fatalf("tb.pasteKey sent %x, want [16]", sent)
	}
	if _, err := ops.handleTB("sendText", map[string]any{"pane": map[string]any{"id": "t2"}, "text": "hi"}); !ship.IsErrorKind(err, ship.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for unattached sendText, got %v", err)
	}
}
