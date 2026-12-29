package ship_test

import (
	"encoding/json"
	"testing"

	"github.com/jmmaranan/ship"
)

func mustApply(t *testing.T, s *ship.Session, ev *ship.Event) []ship.DocNotice {
	t.Helper()
	notices, err := s.ApplyEvent(ev)
	if err != nil {
		t.Fatalf("ApplyEvent(%s/%s) failed: %v", ev.Method, ev.Type, err)
	}
	return notices
}

func TestSessionDeltaEventsAndTurnStatusHygiene(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{DocName: ship.DocShipLayout})
	s.ApplyInitial(10, []ship.Terminal{{Address: "t1", State: "live", Labels: map[string]string{}, Cols: 80, Rows: 24}})
	mustApply(t, s, &ship.Event{Method: "heartbeat"})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 10, Type: "title", Terminal: "t1", Data: json.RawMessage(`{"title":"stale"}`)})
	if term, _ := s.Terminal("t1"); term.Title != "" {
		t.Fatalf("stale event mutated title: %q", term.Title)
	}

	mustApply(t, s, &ship.Event{Method: "event", Seq: 11, Type: "created", Terminal: "t2", Data: json.RawMessage(`{"state":"live","labels":{},"cols":90,"rows":30}`)})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 12, Type: "restarted", Terminal: "t2", Data: json.RawMessage(`{"address":"t2","state":"live","pid":55,"labels":{}}`)})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 13, Type: "title", Terminal: "t2", Data: json.RawMessage(`{"title":"agent"}`)})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 14, Type: "size", Terminal: "t2", Data: json.RawMessage(`{"cols":120,"rows":40}`)})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 15, Type: "keep", Terminal: "t2", Data: json.RawMessage(`{"keep":true}`)})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 16, Type: "status", Terminal: "t2", Data: json.RawMessage(`{"status":{"state":"working"},"status_ms":100,"reported":true}`)})
	// Subsequent status without status_ms preserves existing StatusMs.
	mustApply(t, s, &ship.Event{Method: "event", Seq: 17, Type: "status", Terminal: "t2", Data: json.RawMessage(`{"status":{"state":"done"},"reported":true}`)})
	// turn event updates ONLY Turn, never overwriting Status.
	mustApply(t, s, &ship.Event{Method: "event", Seq: 18, Type: "turn", Terminal: "t2", Data: json.RawMessage(`{"turn":3,"state":"idle"}`)})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 19, Type: "foreground", Terminal: "t2", Data: json.RawMessage(`{"pid":99,"name":"nvim","argv":["nvim"],"cwd":"/work"}`)})

	t2, _ := s.Terminal("t2")
	if t2.Status == nil || t2.Status.State != "done" || t2.StatusMs == nil || *t2.StatusMs != 100 || t2.Turn != 3 {
		t.Fatalf("status/turn hygiene mismatch: %+v", t2)
	}
	if t2.Title != "agent" || t2.Cols != 120 || t2.Rows != 40 || !t2.Keep || t2.Foreground == nil {
		t.Fatalf("metadata delta mismatch: %+v", t2)
	}

	mustApply(t, s, &ship.Event{Method: "event", Seq: 20, Type: "foreground", Terminal: "t2", Data: json.RawMessage(`null`)})
	if t2, _ = s.Terminal("t2"); t2.Foreground != nil {
		t.Fatalf("foreground null did not clear Foreground: %+v", t2.Foreground)
	}
}

func TestSessionLostFinishedAndMissedNotices(t *testing.T) {
	t.Parallel()

	pid := uint32(55)
	s := ship.NewSession(ship.SessionOptions{DocName: ship.DocShipLayout})
	s.ApplyMachines([]ship.Machine{{Name: "rohan", ID: "m-1", State: "connected"}})
	s.ApplyInitial(10, []ship.Terminal{
		{Address: "t2", State: "live", PID: &pid, Foreground: &ship.Foreground{PID: 56, Name: "nvim"}, Labels: map[string]string{}},
	})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 11, Type: "lost", Terminal: "t2", Data: json.RawMessage(`{"reason":"holder_lost"}`)})
	if t2, _ := s.Terminal("t2"); !t2.IsLost() || t2.PID != nil || t2.Foreground != nil {
		t.Fatalf("lost event failed: %+v", t2)
	}
	mustApply(t, s, &ship.Event{Method: "event", Seq: 12, Type: "finished", Terminal: "t2", Data: json.RawMessage(`{"reason":"exited","exit_code":0,"finished_ms":999}`)})
	if t2, _ := s.Terminal("t2"); t2.State != "finished" || t2.ExitCode == nil || *t2.ExitCode != 0 {
		t.Fatalf("finished event failed: %+v", t2)
	}

	// missed returns DocNotices for local "" and connected machine "rohan".
	notices := mustApply(t, s, &ship.Event{Method: "missed", Seq: 50, Terminals: []ship.Terminal{{Address: "t9", State: "live", Labels: map[string]string{}}}})
	if len(notices) != 2 || notices[0].Machine != "" || notices[1].Machine != "rohan" || notices[0].Name != ship.DocShipLayout {
		t.Fatalf("missed doc notices = %+v", notices)
	}
	mustApply(t, s, &ship.Event{Method: "event", Seq: 49, Type: "title", Terminal: "t9", Data: json.RawMessage(`{"title":"old"}`)})
	if t9, _ := s.Terminal("t9"); t9.Title != "" {
		t.Fatal("stale event after missed must be ignored")
	}
	docNotices := mustApply(t, s, &ship.Event{Method: "event", Seq: 51, Type: "doc", Machine: "rohan", Data: json.RawMessage(`{"name":"ship-layout","version":2}`)})
	if len(docNotices) != 1 || docNotices[0].Machine != "rohan" || docNotices[0].Version != 2 {
		t.Fatalf("expected doc notice, got %+v", docNotices)
	}
}

func TestSessionMachineRenameForgetAndSafeRemoved(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	why := "ssh timeout"
	s.ApplyMachines([]ship.Machine{{Name: "rohan", ID: "m-1", Target: "ssh://rohan", State: "unreachable", Why: &why}})
	s.UpsertMachine(&ship.Machine{Name: "rohan", ID: "m-1", Target: "ssh://rohan-new"})
	if ms := s.Machines(); ms[0].State != "unreachable" || *ms[0].Why != "ssh timeout" || ms[0].Target != "ssh://rohan-new" {
		t.Fatalf("empty-State UpsertMachine clobbered live state: %+v", ms)
	}

	s.CreateSpace("rohan", "srv", "/srv", "main", "t1")
	s.ApplyInitial(1, []ship.Terminal{{Address: "rohan/t1", State: "live", Labels: map[string]string{}}})

	// Synthetic "removed" while rohan is unreachable must NOT wipe its remote LayoutDoc!
	mustApply(t, s, &ship.Event{Method: "event", Seq: 2, Type: "removed", Terminal: "rohan/t1"})
	md, _ := s.Doc("rohan")
	if _, _, found := md.Doc.FindTerminal("t1"); found == nil {
		t.Fatal("removed while remote machine disconnected must not prune remote layout")
	}

	// Connected machine "removed" is ALSO queued (not pruned yet) so RenameMachineInSession preserves layout.
	s.CreateSpace("rohan", "srv2", "/srv2", "main", "t2")
	mustApply(t, s, &ship.Event{Method: "event", Seq: 3, Type: "created", Terminal: "rohan/t2", Data: json.RawMessage(`{"state":"live","labels":{}}`)})
	s.UpsertMachine(&ship.Machine{Name: "rohan", ID: "m-1", Target: "ssh://rohan-new", State: "connected"})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 4, Type: "removed", Terminal: "rohan/t2"})
	md, _ = s.Doc("rohan")
	if _, _, found := md.Doc.FindTerminal("t2"); found == nil {
		t.Fatal("remote removed must queue instead of immediately pruning before rename/forget")
	}

	// Machine.ID rename via UpsertMachine migrates doc and discards queued oldName prunes.
	s.UpsertMachine(&ship.Machine{Name: "gondor", ID: "m-1", Target: "ssh://gondor", State: "connected"})
	if _, ok := s.Doc("gondor"); !ok {
		t.Fatal("UpsertMachine with matching Machine.ID did not migrate doc")
	}
	md, _ = s.Doc("gondor")
	if _, _, found := md.Doc.FindTerminal("t2"); found == nil {
		t.Fatal("rename must keep t2 after discarding old queued prunes")
	}
	if m, _, _, _ := s.ActiveCursor(); m != "gondor" {
		t.Fatalf("active machine = %q, want gondor", m)
	}

	// New remote removed followed by confirmed connected same-ID UpsertMachine flushes the prune.
	mustApply(t, s, &ship.Event{Method: "event", Seq: 5, Type: "removed", Terminal: "gondor/t2"})
	s.UpsertMachine(&ship.Machine{Name: "gondor", ID: "m-1", State: "connected"})
	if md, _ = s.Doc("gondor"); len(md.Doc.Spaces[1].Tabs) != 0 {
		t.Fatalf("confirmed connected UpsertMachine should flush pending remote prune, got %+v", md.Doc.Spaces[1].Tabs)
	}

	// Different Machine.ID under same alias drops old doc cleanly instead of mixing hosts.
	s.CreateSpace("gondor", "hostA", "/a", "one", "t9")
	s.UpsertMachine(&ship.Machine{Name: "gondor", ID: "m-2", State: "connected"})
	if _, ok := s.Doc("gondor"); ok {
		t.Fatal("different Machine.ID under same alias must drop old MachineDoc")
	}

	s.ForgetMachine("gondor")
	if _, ok := s.Doc("gondor"); ok || len(s.Machines()) != 0 {
		t.Fatal("ForgetMachine did not clean up machine state")
	}
}

func TestSessionOpsAndZoomFollowsFocus(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	sp1, tb1, b1 := s.CreateSpace("", "main", "/work", "one", "t1")
	md, _ := s.Doc("")
	// Tab.Root is a NodeRow with ID == tabID.
	if root := md.Doc.Spaces[0].Tabs[0].Root; root == nil || root.ID != tb1 || root.Type != ship.NodeRow {
		t.Fatalf("Tab.Root must be NodeRow with ID==tabID, got %+v", root)
	}

	b2, err := s.SplitFocused(ship.NodeRow, "t2")
	if err != nil {
		t.Fatalf("SplitFocused: %v", err)
	}
	if !s.ToggleZoom() || !s.IsZoomed() {
		t.Fatal("ToggleZoom should enable zoom")
	}
	// FocusDir while zoomed updates zoom target to newly focused leaf.
	next, addr, ok := s.FocusDir(ship.NavLeft)
	if !ok || next != b1 || addr != "t1" {
		t.Fatalf("FocusDir(left) = (%q, %q, %v)", next, addr, ok)
	}
	tiles, divs := s.SolveActiveTab(ship.Rect{W: 100, H: 30}, 1)
	if len(tiles) != 1 || len(divs) != 0 || tiles[0].NodeID != b1 {
		t.Fatalf("zoom did not follow focus to b1: (%+v, %+v)", tiles, divs)
	}
	if s.ToggleZoom() {
		t.Fatal("second ToggleZoom should disable zoom")
	}
	assertClosingLastPaneClosesTab(t, s, sp1, tb1, b1, b2)
}

func assertClosingLastPaneClosesTab(t *testing.T, s *ship.Session, sp1, tb1, b1, b2 string) {
	t.Helper()
	if !s.ResizeDivider("", tb1, tb1, 0, 10, 100) {
		t.Fatal("ResizeDivider failed")
	}
	if !s.EqualizeActiveTab() {
		t.Fatal("EqualizeActiveTab failed")
	}
	if _, ok := s.CloseNode("", b2); !ok {
		t.Fatal("CloseNode(b2) failed")
	}
	if _, ok := s.CloseNode("", b1); !ok {
		t.Fatal("CloseNode(b1) failed")
	}
	md, _ := s.Doc("")
	if len(md.Doc.Spaces[0].Tabs) != 0 {
		t.Fatalf("closing last pane must close empty tab, got %d tabs", len(md.Doc.Spaces[0].Tabs))
	}
	if _, ok := s.DeleteSpace("", sp1); !ok {
		t.Fatal("DeleteSpace failed")
	}
}

func TestSessionViewsNeighborCloseAndStackOps(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{DocName: ship.DocShipLayout})
	s.ApplyInitial(7, []ship.Terminal{
		{Address: "b", State: "live", Labels: map[string]string{}},
		{Address: "a", State: "live", Labels: map[string]string{}},
	})
	if s.DocName() != ship.DocShipLayout || s.Seq() != 7 || len(s.Terminals()) != 2 {
		t.Fatal("unexpected session read views")
	}

	// Space A and Space B on local machine. Closing Space B's tab keeps focus in Space B.
	spA, _, _ := s.CreateSpace("", "A", "/a", "a1", "a")
	spB, tbB1, nB1 := s.CreateSpace("", "B", "/b", "", "b")
	tbB2, _, ok := s.CreateTab("", spB, "", "c")
	if !ok {
		t.Fatal("CreateTab failed")
	}
	if md, _ := s.Doc(""); md.Doc.Spaces[1].Tabs[0].Name != "" || md.Doc.Spaces[1].Tabs[1].Name != "" {
		t.Fatalf("empty Tab.Name should remain empty for dynamic numbering: %+v", md.Doc.Spaces[1].Tabs)
	}
	if !s.FocusTerminal("b") || !s.SelectSpace("", spB) || !s.SelectTab("", spB, tbB2) {
		t.Fatal("FocusTerminal/SelectSpace/SelectTab failed")
	}
	if addrs, closed := s.CloseTab("", tbB2); !closed || len(addrs) != 1 || addrs[0] != "c" {
		t.Fatalf("CloseTab = (%v, %v)", addrs, closed)
	}
	assertNeighborAndStack(t, s, spA, spB, tbB1, nB1)
}

func assertNeighborAndStack(t *testing.T, s *ship.Session, spA, spB, tbB1, nB1 string) {
	t.Helper()
	if _, spID, tbID, ndID := s.ActiveCursor(); spID != spB || tbID != tbB1 || ndID != nB1 {
		t.Fatalf("CloseTab jumped out of Space B: (%q, %q, %q)", spID, tbID, ndID)
	}
	// Invalid FocusNode must not mutate cursor.
	if s.FocusNode("", spA, "missing", "missing") {
		t.Fatal("invalid FocusNode should return false")
	}
	if _, spID, _, _ := s.ActiveCursor(); spID != spB {
		t.Fatalf("failed FocusNode mutated cursor to %q", spID)
	}
	assertStackCycleAndDirty(t, s)
}

func assertStackCycleAndDirty(t *testing.T, s *ship.Session) {
	t.Helper()
	if _, err := s.StackFocused("d"); err != nil {
		t.Fatalf("StackFocused: %v", err)
	}
	if _, addr, cycled := s.CycleFocusedStack(1); !cycled || addr != "b" {
		t.Fatalf("CycleFocusedStack = (%q, %v)", addr, cycled)
	}
	if !s.UnstackFocused() {
		t.Fatal("UnstackFocused failed")
	}
	if len(s.DirtyMachines()) != 1 || s.DirtyMachines()[0] != "" {
		t.Fatalf("DirtyMachines = %v", s.DirtyMachines())
	}
}

func TestSessionResizeDividerWithFixedPx(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	pxDoc, _ := json.Marshal(ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "sp-px", Name: "px", Folder: "/px",
			Tabs: []ship.Tab{{
				ID: "tb-px", Name: "",
				Root: &ship.Node{
					ID: "tb-px", Type: ship.NodeRow,
					Children: []*ship.Node{
						{ID: "p1", Type: ship.NodeBlock, Size: ship.PxSize(160)},
						{ID: "p2", Type: ship.NodeBlock, Size: ship.WeightSize(1.0)},
						{ID: "p3", Type: ship.NodeBlock, Size: ship.WeightSize(1.0)},
					},
				},
			}},
		}},
	})
	_ = s.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: pxDoc, Version: 1})
	if !s.ResizeDivider("", "tb-px", "tb-px", 0, 2, 100) {
		t.Fatal("ResizeDivider on Px sibling failed")
	}
	if !s.ResizeDivider("", "tb-px", "tb-px", 1, 5, 100) {
		t.Fatal("ResizeDivider on weighted pair beside Px sibling failed")
	}
}

func TestSessionSpacePinAndToggleDirty(t *testing.T) {
	s := ship.NewSession(ship.SessionOptions{DocName: ship.DocShipLayout})
	spID, _, _ := s.CreateSpace("", "alpha", "/tmp", "1", "t1")
	_, _, gen1, ok := s.SnapshotForSave("")
	if !ok {
		t.Fatal("expected dirty snapshot after CreateSpace")
	}
	s.MarkSaved("", gen1, 1)

	if s.SetSpacePinned("", "missing", true) {
		t.Fatal("SetSpacePinned on missing space returned true")
	}
	if !s.SetSpacePinned("", spID, false) {
		t.Fatal("SetSpacePinned no-op returned false")
	}
	if len(s.DirtyMachines()) != 0 {
		t.Fatal("no-op SetSpacePinned should not dirty machine doc")
	}
	if !s.SetSpacePinned("", spID, true) {
		t.Fatal("SetSpacePinned(true) failed")
	}
	if len(s.DirtyMachines()) != 1 {
		t.Fatalf("expected dirty machine after SetSpacePinned(true), got %v", s.DirtyMachines())
	}
	md, _ := s.Doc("")
	if !md.Doc.Spaces[0].Pinned {
		t.Fatal("expected Space.Pinned=true")
	}

	_, _, gen2, ok := s.SnapshotForSave("")
	if !ok {
		t.Fatal("expected dirty snapshot after SetSpacePinned")
	}
	s.MarkSaved("", gen2, 2)
	pinned, ok := s.ToggleSpacePinned("", spID)
	if !ok || pinned {
		t.Fatalf("ToggleSpacePinned got (%v,%v), want (false,true)", pinned, ok)
	}
	if len(s.DirtyMachines()) != 1 {
		t.Fatalf("expected dirty machine after ToggleSpacePinned, got %v", s.DirtyMachines())
	}
	if _, ok := s.ToggleSpacePinned("missing", spID); ok {
		t.Fatal("ToggleSpacePinned on missing machine returned true")
	}
}
