package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func seedSessionStateLayout(sess *ship.Session) string {
	sess.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"zsh"}},
	})
	sess.CreateSpaceWithIDs("", "sp1", "one", "/tmp", "tb1", "first", "t1")
	sess.CreateTabWithID("", "sp1", "tb2", "second", "t2")
	sess.CreateSpaceWithIDs("", "sp2", "two", "/tmp", "tb3", "third", "t3")
	md, _ := sess.Doc("")
	nd3 := md.Doc.Spaces[1].Tabs[0].Root.DescendFocus().ID
	sess.SelectSpace("", "sp1")
	return nd3
}

func TestSessionStateZeroDiskIOWhenEmptyPath(t *testing.T) {
	s := newSessionStateStore("")
	sess := ship.NewSession(ship.SessionOptions{})
	seedSessionStateLayout(sess)
	sess.SelectTab("", "sp1", "tb2")
	s.start()
	s.observe(sess)
	s.close(200 * time.Millisecond)
	if got := s.lastTabForSpace("", "sp1"); got != "tb2" {
		t.Fatalf("expected in-memory last tab tb2, got %q", got)
	}
}

func TestSessionStateAtomicPermsDebounceAndFlush(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "state-test.json")

	s := newSessionStateStore(path)
	sess := ship.NewSession(ship.SessionOptions{})
	nd3 := seedSessionStateLayout(sess)
	sess.FocusNode("", "sp2", "tb3", nd3)

	s.start()
	s.observe(sess)
	// Synchronous close must flush immediately even before 500ms debounce expires.
	s.close(time.Second)

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat state dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("state dir perm = %o, want 0700", perm)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("state file perm = %o, want 0600", perm)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // test temp path
	if err != nil {
		t.Fatal(err)
	}
	var got savedSessionState
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("invalid saved JSON: %v", err)
	}
	if got.V != 1 || got.SpaceID != "sp2" || got.TabID != "tb3" || got.NodeID != nd3 || got.Terminal != "t3" {
		t.Fatalf("unexpected saved state: %+v", got)
	}
}

func TestSessionStateResilienceOnBadFiles(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		data []byte
	}{
		{"malformed", []byte("{not json")},
		{"unknown_version", []byte(`{"v":99,"space_id":"sp1","terminal":"t1"}`)},
		{"oversized", make([]byte, maxSessionStateBytes+10)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, tc.name+".json")
			if err := os.WriteFile(p, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			s := newSessionStateStore(p)
			if s.restorePending {
				t.Fatalf("expected restorePending=false for %s", tc.name)
			}
		})
	}
	if s := newSessionStateStore(filepath.Join(dir, "missing.json")); s.restorePending {
		t.Fatal("expected restorePending=false for missing file")
	}
}

func writeTestSessionState(t *testing.T, st *savedSessionState) string {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSessionStateRestoreCascade(t *testing.T) {
	sess := ship.NewSession(ship.SessionOptions{})
	nd3 := seedSessionStateLayout(sess)
	cases := []struct {
		name         string
		saved        savedSessionState
		wantRestored bool
		wantSpace    string
		wantTab      string
		wantTerm     string
	}{
		{"step1_exact_node", savedSessionState{V: 1, SpaceID: "sp2", TabID: "tb3", NodeID: nd3, Terminal: "t3"}, true, "sp2", "tb3", "t3"},
		{"step2_terminal_moved", savedSessionState{V: 1, SpaceID: "sp_gone", TabID: "tb_gone", NodeID: "nd_gone", Terminal: "t2"}, true, "sp1", "tb2", "t2"},
		{"step3_pane_closed_select_tab", savedSessionState{V: 1, SpaceID: "sp1", TabID: "tb2", NodeID: "nd_gone", Terminal: "t_gone"}, true, "sp1", "tb2", "t2"},
		{"step4_tab_closed_select_space", savedSessionState{V: 1, SpaceID: "sp2", TabID: "tb_gone", NodeID: "nd_gone", Terminal: "t_gone"}, true, "sp2", "tb3", "t3"},
		{"step5_all_gone_fallback", savedSessionState{V: 1, SpaceID: "sp_gone", TabID: "tb_gone", NodeID: "nd_gone", Terminal: "t_gone"}, false, "sp1", "tb1", "t1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runSess := ship.NewSession(ship.SessionOptions{})
			seedSessionStateLayout(runSess)
			s := newSessionStateStore(writeTestSessionState(t, &tc.saved))
			restored, done := s.tryRestore(runSess, "")
			if restored != tc.wantRestored || !done {
				t.Fatalf("got restored=%v done=%v, want (%v, true)", restored, done, tc.wantRestored)
			}
			_, sp, tb, _ := runSess.ActiveCursor()
			if sp != tc.wantSpace || tb != tc.wantTab || runSess.ActiveTerminalAddr() != tc.wantTerm {
				t.Fatalf("got (%s,%s,%s), want (%s,%s,%s)", sp, tb, runSess.ActiveTerminalAddr(), tc.wantSpace, tc.wantTab, tc.wantTerm)
			}
		})
	}
}

func TestSessionStateRemoteWaitCancelAndDisconnectFallback(t *testing.T) {
	p := filepath.Join(t.TempDir(), "remote.json")
	b, _ := json.Marshal(savedSessionState{V: 1, Machine: "devbox", SpaceID: "rsp1", TabID: "rtb1", NodeID: "rnd1", Terminal: "devbox/t9"})
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}

	// Local doc does not prematurely resolve remote restore; bootstrap cursor does not overwrite file.
	sess := ship.NewSession(ship.SessionOptions{})
	seedSessionStateLayout(sess)
	s := newSessionStateStore(p)
	if _, done := s.tryRestore(sess, ""); done {
		t.Fatal("local doc must not resolve remote restore")
	}
	s.observe(sess) // records bootstrapCursor (sp1/tb1)
	if !s.restorePending {
		t.Fatal("bootstrap cursor observation must keep restorePending=true")
	}

	// Connected AND connecting peers stay pending until doc arrives.
	if resolved := s.handleMachinesLoaded(sess, []ship.Machine{{Name: "devbox", State: machineStateConn}}); resolved {
		t.Fatal("connected target peer must wait for doc")
	}
	if resolved := s.handleMachinesLoaded(sess, []ship.Machine{{Name: "devbox", State: machineStateConnecting}}); resolved {
		t.Fatal("connecting target peer must wait for doc")
	}
	// Disconnected peer resolves immediately and resumes normal persistence.
	if resolved := s.handleMachinesLoaded(sess, []ship.Machine{{Name: "devbox", State: "disconnected"}}); !resolved {
		t.Fatal("disconnected target peer should resolve remote restore")
	}
	if s.restorePending {
		t.Fatal("restorePending should be false after disconnect fallback")
	}

	// Background cursor shift does NOT cancel pending remote restore; direct user input DOES.
	s2 := newSessionStateStore(p)
	sess2 := ship.NewSession(ship.SessionOptions{})
	seedSessionStateLayout(sess2)
	s2.observe(sess2)
	sess2.SelectSpace("", "sp2")
	s2.observe(sess2)
	if !s2.restorePending {
		t.Fatal("background cursor change must NOT cancel pending remote restore")
	}
	s2.tryRestore(sess2, "")
	s2.cancelPendingRestore()
	if s2.restorePending {
		t.Fatal("direct user input must cancel pending remote restore")
	}
}

func TestActionSelectSpaceRemembersLastTabAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	a.stateStore = newSessionStateStore(path)
	seedSessionStateLayout(a.session)

	a.session.SelectTab("", "sp1", "tb2")
	a.stateStore.observe(a.session)
	a.actionSelectSpace("", "sp2")
	a.stateStore.observe(a.session)
	a.actionSelectSpace("", "sp1")
	if _, sp, tb, _ := a.session.ActiveCursor(); sp != "sp1" || tb != "tb2" {
		t.Fatalf("expected per-space memory to restore (sp1,tb2), got (%s,%s)", sp, tb)
	}

	// Persist and reload in a fresh store.
	a.stateStore.close(time.Second)
	a2 := newTestAppInternal(t, cfg)
	a2.stateStore = newSessionStateStore(path)
	seedSessionStateLayout(a2.session)
	a2.actionSelectSpace("", "sp1")
	if _, sp, tb, _ := a2.session.ActiveCursor(); sp != "sp1" || tb != "tb2" {
		t.Fatalf("expected reloaded last-tab memory (sp1,tb2), got (%s,%s)", sp, tb)
	}
}
