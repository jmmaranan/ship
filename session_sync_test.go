package ship_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/jmmaranan/ship"
)

func TestSessionRandomIDsAndDuplicateMountGuard(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	sp1, tb1, n1 := s.CreateSpace("", "main", "/work", "dev", "t1")
	if !strings.HasPrefix(sp1, "sp-") || !strings.HasPrefix(tb1, "tb-") || !strings.HasPrefix(n1, "nd-") {
		t.Fatalf("expected crypto/rand prefixed IDs, got %q %q %q", sp1, tb1, n1)
	}
	if len(sp1) != 11 {
		t.Fatalf("expected 4-byte hex random suffix (len 11), got %q", sp1)
	}

	// Explicit split with already-mounted t1 reuses existing node instead of duplicating.
	gotID, err := s.SplitFocused(ship.NodeRow, "t1")
	if err != nil || gotID != n1 {
		t.Fatalf("expected duplicate mount reuse (%q, nil), got (%q, %v)", n1, gotID, err)
	}
	md, _ := s.Doc("")
	if len(md.Doc.Spaces[0].Tabs[0].Root.Children) != 1 {
		t.Fatalf("duplicate NodeBlock created for t1: %+v", md.Doc.Spaces[0].Tabs[0].Root.Children)
	}
}

func TestSessionCASInFlightSaveAbortAndForceApply(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	spID, _, n1 := s.CreateSpace("", "ship", "/work", "main", "t1")
	n2, err := s.StackFocused("t2")
	if err != nil {
		t.Fatalf("StackFocused: %v", err)
	}
	_, _, tbID, _ := s.ActiveCursor()
	if !s.FocusNode("", spID, tbID, n1) {
		t.Fatal("FocusNode(n1) failed")
	}

	docSnap, ver, gen1, ok := s.SnapshotForSave("")
	if !ok || ver != 0 {
		t.Fatalf("SnapshotForSave = (%v, %d, %d)", ok, ver, gen1)
	}
	raw, err := json.Marshal(docSnap)
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}

	// Background ApplyRemoteDoc is deferred while in-flight save is active, and second SnapshotForSave is blocked.
	if _, _, _, again := s.SnapshotForSave(""); again {
		t.Fatal("SnapshotForSave must return ok=false while a save is already in flight")
	}
	applied, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2})
	if err != nil || applied {
		t.Fatalf("ApplyRemoteDoc must defer during in-flight save, got (%v, %v)", applied, err)
	}

	// Mutate while gen1 is in flight, then MarkSaved(gen1, 3): Version advances to 3, Dirty stays true.
	s.RenameSpace("", spID, "ship-v2")
	if notice := s.MarkSaved("", gen1, 3); notice != nil {
		t.Fatalf("dirty doc must not return deferred notice yet, got %+v", notice)
	}
	md, _ := s.Doc("")
	if md.Version != 3 || !md.Dirty {
		t.Fatalf("MarkSaved must advance Version and keep Dirty on stale gen: %+v", md)
	}

	// Save gen2 cleanly while remote v4 arrives -> MarkSaved returns deferred DocNotice for v4!
	_, _, gen2, ok := s.SnapshotForSave("")
	if !ok {
		t.Fatal("expected dirty doc for gen2")
	}
	mustApply(t, s, &ship.Event{Method: "event", Seq: 10, Type: "doc", Data: json.RawMessage(`{"name":"herdr-app","version":4}`)})
	if notice := s.MarkSaved("", gen2, 3); notice == nil || notice.Version != 4 {
		t.Fatalf("expected deferred DocNotice(v4) from MarkSaved, got %+v", notice)
	}
	assertAbortAndForceApply(t, s, spID, raw, n1, n2)
}

func assertAbortAndForceApply(t *testing.T, s *ship.Session, spID string, raw []byte, n1, n2 string) {
	t.Helper()
	s.RenameSpace("", spID, "ship-v3")
	_, _, gen3, _ := s.SnapshotForSave("")
	_ = s.AbortSave("", gen3)
	if md, _ := s.Doc(""); !md.Dirty {
		t.Fatal("AbortSave must keep Dirty true")
	}
	assertForceApplyPreservesFocus(t, s, raw, n1, n2)
}

func assertForceApplyPreservesFocus(t *testing.T, s *ship.Session, raw []byte, n1, n2 string) {
	t.Helper()
	if err := s.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 5}); err != nil {
		t.Fatalf("ForceApplyRemoteDoc: %v", err)
	}
	md, _ := s.Doc("")
	if md.Dirty || md.Version != 5 {
		t.Fatalf("ForceApplyRemoteDoc state = %+v", md)
	}
	activeLeaf := md.Doc.Spaces[0].Tabs[0].Root.DescendFocus()
	if activeLeaf == nil || activeLeaf.ID != n1 {
		t.Fatalf("FocusOrder lost on ForceApplyRemoteDoc: got %+v, want %s (other %s)", activeLeaf, n1, n2)
	}
	// Stale snapshot (Version <= 5) is ignored.
	applied, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 5})
	if err != nil || applied {
		t.Fatalf("stale ApplyRemoteDoc should be ignored, got (%v, %v)", applied, err)
	}
}

func TestAbortConflictCap(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	if _, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: json.RawMessage(`{"spaces":[]}`), Version: 1}); err != nil {
		t.Fatalf("ApplyRemoteDoc: %v", err)
	}
	spID, _, _ := s.CreateSpace("", "alpha", "/tmp/alpha", "1", "t1")
	_, _, gen1, ok := s.SnapshotForSave("")
	if !ok {
		t.Fatal("expected dirty doc for gen1")
	}

	// Same generation: AbortConflictCap clears both inFlightGen and Dirty so remote docs can apply.
	_ = s.AbortConflictCap("", gen1)
	if md, _ := s.Doc(""); md.Dirty {
		t.Fatal("AbortConflictCap must clear Dirty when md.gen == saveGen")
	}
	if _, _, _, stillSnap := s.SnapshotForSave(""); stillSnap {
		t.Fatal("clean doc after AbortConflictCap must not snapshot for save")
	}

	// Newer local edit before cap fires: AbortConflictCap must preserve Dirty.
	s.RenameSpace("", spID, "alpha-1")
	_, _, gen2, ok := s.SnapshotForSave("")
	if !ok {
		t.Fatal("expected dirty doc for gen2")
	}
	s.RenameSpace("", spID, "alpha-2")
	_ = s.AbortConflictCap("", gen2)
	if md, _ := s.Doc(""); !md.Dirty {
		t.Fatal("AbortConflictCap must preserve Dirty when a newer local edit bumped md.gen")
	}
	if _, _, gen3, ok := s.SnapshotForSave(""); !ok || gen3 == gen2 {
		t.Fatalf("expected SnapshotForSave to succeed for newer gen, got ok=%v gen=%d (old=%d)", ok, gen3, gen2)
	}
}

func TestSessionOrphanSpacesTabsDismissedAndWhereFallback(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	if _, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: json.RawMessage(`{"spaces":[]}`), Version: 1}); err != nil {
		t.Fatalf("ApplyRemoteDoc: %v", err)
	}

	// Orphan with unknown herdr.space and herdr.tab creates both automatically.
	s.ApplyInitial(1, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/home/user/proj", Labels: map[string]string{ship.LabelSpace: "sp-ext", ship.LabelTab: "tb-ext"}},
		{Address: "t2", State: "live", Cwd: "/home/user/proj", Labels: map[string]string{ship.LabelSpace: "sp-ext"}},
	})
	md, _ := s.Doc("")
	if len(md.Doc.Spaces) != 1 || md.Doc.Spaces[0].ID != "sp-ext" || len(md.Doc.Spaces[0].Tabs) != 2 {
		t.Fatalf("expected auto-created space sp-ext with 2 separate tabs, got %+v", md.Doc.Spaces)
	}

	// Explicitly closing t1 marks it dismissed so subsequent labels event does NOT re-adopt it.
	_, _, n1 := md.Doc.FindTerminal("t1")
	if _, ok := s.CloseNode("", n1.ID); !ok {
		t.Fatal("CloseNode(t1) failed")
	}
	mustApply(t, s, &ship.Event{Method: "event", Seq: 2, Type: "labels", Terminal: "t1", Data: json.RawMessage(`{"labels":{"herdr.space":"sp-ext","herdr.tab":"tb-ext"}}`)})
	md, _ = s.Doc("")
	if _, _, found := md.Doc.FindTerminal("t1"); found != nil {
		t.Fatal("dismissed terminal t1 must not be re-adopted while still live")
	}

	// where fallback: empty Space.Name -> filepath.Base(Folder); empty Tab.Name -> 1-based index.
	s.RenameSpace("", "sp-ext", "")
	s.RenameTab("", md.Doc.Spaces[0].Tabs[0].ID, "")
	if _, ver, gen, ok := s.SnapshotForSave(""); ok {
		s.MarkSaved("", gen, ver+1)
	}
	syncs := s.PendingLabelSyncs()
	if len(syncs) != 1 || syncs[0].Labels[ship.LabelWhere] != "proj / 1" {
		t.Fatalf("where fallback mismatch: %+v", syncs)
	}

	// Removing t1 clears dismissed tracking.
	mustApply(t, s, &ship.Event{Method: "event", Seq: 3, Type: "removed", Terminal: "t1"})
}

func TestSessionExternalCloseEmptyRootRelocateAndPrune(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	docV1 := `{
		"spaces": [{
			"id": "sp-1", "name": "work", "folder": "/work",
			"tabs": [
				{"id": "tb-1", "name": "", "root": {"id": "tb-1", "type": "row", "children": [
					{"id": "n1", "type": "block", "content": {"terminal": "t1"}},
					{"id": "mod1", "type": "block", "content": {"Mod": "files"}}
				]}},
				{"id": "tb-empty", "name": "", "root": {"id": "tb-empty", "type": "row", "children": []}}
			]
		}]
	}`
	if _, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: json.RawMessage(docV1), Version: 1}); err != nil {
		t.Fatalf("ApplyRemoteDoc v1: %v", err)
	}
	s.ApplyInitial(1, []ship.Terminal{
		{Address: "t1", State: "live", Labels: map[string]string{ship.LabelSpace: "sp-1", ship.LabelTab: "tb-1"}},
		{Address: "t2", State: "live", Labels: map[string]string{ship.LabelSpace: "sp-1", ship.LabelTab: "tb-2"}},
	})
	// Empty Tab.Root stays non-nil across reload.
	md, _ := s.Doc("")
	if md.Doc.Spaces[0].Tabs[1].Root == nil {
		t.Fatal("empty Tab.Root must not become nil on ApplyRemoteDoc")
	}

	// Pre-adopted t2 is relocated by SplitFocused into tb-1 instead of left in auto tab tb-2.
	_ = s.FocusTerminal("t1")
	_ = s.ToggleZoom()
	if _, err := s.SplitFocused(ship.NodeRow, "t2"); err != nil {
		t.Fatalf("SplitFocused relocate: %v", err)
	}
	md, _ = s.Doc("")
	if sp, tb, _ := md.Doc.FindTerminal("t2"); sp == nil || tb.ID != "tb-1" {
		t.Fatalf("t2 should have been relocated into tb-1, got tab=%+v", tb)
	}
	if s.IsZoomed() {
		t.Fatal("SplitFocused should clear zoom")
	}

	// Save v1->v2 so remoteTerminals includes t1 and t2; then remote v3 removes t2 externally.
	_, _, gen, _ := s.SnapshotForSave("")
	s.MarkSaved("", gen, 2)
	_ = s.ToggleZoom()
	docV3 := `{
		"spaces": [{
			"id": "sp-1", "name": "work", "folder": "/work",
			"tabs": [{"id": "tb-1", "name": "", "root": {"id": "tb-1", "type": "row", "children": [
				{"id": "n1", "type": "block", "content": {"terminal": "t1"}},
				{"id": "mod1", "type": "block", "content": {"Mod": "files"}}
			]}}]
		}]
	}`
	if _, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: json.RawMessage(docV3), Version: 3}); err != nil {
		t.Fatalf("ApplyRemoteDoc v3: %v", err)
	}
	md, _ = s.Doc("")
	if _, _, found := md.Doc.FindTerminal("t2"); md.Dirty || found != nil {
		t.Fatalf("externally closed t2 must not be re-adopted: dirty=%v", md.Dirty)
	}

	// missed without t1 prunes local t1 while preserving non-terminal Extra block mod1.
	mustApply(t, s, &ship.Event{Method: "missed", Seq: 5, Terminals: []ship.Terminal{}})
	md, _ = s.Doc("")
	if _, _, found := md.Doc.FindTerminal("t1"); found != nil {
		t.Fatal("missed should prune vanished local terminal t1")
	}
	if md.Doc.Spaces[0].Tabs[0].Root.FindByID("mod1") == nil {
		t.Fatal("missed must preserve non-terminal Extra block mod1")
	}
}

func TestSessionAdditionalSyncAndEdgeCoverage(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	s.ApplyMachines([]ship.Machine{
		{Name: "beta", ID: "m-b", State: "connected"},
		{Name: "alpha", ID: "m-a", State: "connected"},
	})
	if ms := s.Machines(); len(ms) != 2 || ms[0].Name != "alpha" {
		t.Fatalf("Machines() should be sorted: %+v", ms)
	}

	spA, tbA, _ := s.CreateSpace("beta", "A", "/", "", "t1")
	spB, tbB, _ := s.CreateSpace("beta", "B", "", "", "t2")
	_ = s.ToggleZoom()
	// labels event with full record adopts t3 into existing tab tbA.
	mustApply(t, s, &ship.Event{Method: "event", Seq: 1, Type: "labels", Terminal: "beta/t3", Data: json.RawMessage(`{"record":{"address":"beta/t3","state":"live","labels":{"herdr.space":"` + spA + `","herdr.tab":"` + tbA + `"}}}`)})
	// Closing Space B's only tab falls back to Space A on same machine beta.
	if _, ok := s.CloseTab("beta", tbB); !ok {
		t.Fatal("CloseTab(tbB) failed")
	}
	if m, spID, _, _ := s.ActiveCursor(); m != "beta" || spID != spA {
		t.Fatalf("CloseTab last tab should fall back to Space A on beta, got (%q,%q)", m, spID)
	}
	// Apply status with records and status:null clearing StatusMs.
	mustApply(t, s, &ship.Event{Method: "event", Seq: 2, Type: "status", Terminal: "beta/t3", Data: json.RawMessage(`{"status":{"state":"working"},"status_ms":50,"records":{"cc":{"state":"working"}}}`)})
	mustApply(t, s, &ship.Event{Method: "event", Seq: 3, Type: "status", Terminal: "beta/t3", Data: json.RawMessage(`{"status":null}`)})
	if term, _ := s.Terminal("beta/t3"); term.StatusMs != nil {
		t.Fatal("status:null must clear StatusMs")
	}
	// Rename & Forget with zoom and dismissed tracking.
	_ = spB
	_ = s.FocusTerminal("beta/t3")
	_ = s.ToggleZoom()
	s.RenameMachineInSession("beta", "gamma")
	if !s.IsZoomed() {
		t.Fatal("RenameMachineInSession must preserve active zoom state")
	}
	// Trigger collision-retry path & empty-space/folder label sync fallback.
	if _, ver, gen, ok := s.SnapshotForSave("gamma"); ok {
		s.MarkSaved("gamma", gen, ver+1)
	}
	if syncs := s.PendingLabelSyncs(); len(syncs) == 0 {
		t.Fatal("expected PendingLabelSyncs for gamma/t3")
	}
	s.ForgetMachine("gamma")
	if s.IsZoomed() {
		t.Fatal("ForgetMachine must clear zoom state")
	}
}

func TestRenameMachineMigratesInFlightSave(t *testing.T) {
	s := ship.NewSession(ship.SessionOptions{})
	s.ApplyMachines([]ship.Machine{{Name: "old", State: "connected"}})
	s.CreateSpace("old", "s1", "/tmp", "1", "t1")
	s.CreateSpace("old", "extra", "/tmp", "1", "t2")
	if _, _, saveGen, ok := s.SnapshotForSave("old"); !ok || saveGen == 0 {
		t.Fatal("expected SnapshotForSave(old) to succeed")
	}
	s.RenameMachineInSession("old", "new")
	md, exists := s.Doc("new")
	if !exists || !md.Dirty {
		t.Fatalf("expected migrated doc 'new' to remain Dirty: exists=%v md=%+v", exists, md)
	}
	if _, _, newGen, ok := s.SnapshotForSave("new"); !ok || newGen == 0 {
		t.Fatal("expected SnapshotForSave(new) to succeed immediately after rename")
	}
}

func TestSessionIDCollisionAndInvalidGuards(t *testing.T) {
	t.Parallel()

	// Deterministic IDFunc collision re-roll + empty/missing guard branches.
	seq := 0
	ids := []string{"sp-1", "tb-1", "nd-1", "sp-1", "sp-2", "tb-2", "nd-2"}
	s2 := ship.NewSession(ship.SessionOptions{
		IDFunc: func(_ string) string {
			v := ids[seq%len(ids)]
			seq++
			return v
		},
	})
	sp1, _, _ := s2.CreateSpace("", "", "", "", "t1")
	sp2, tb2, _ := s2.CreateSpace("", "", "", "", "t2")
	if sp1 == sp2 || tb2 == "" {
		t.Fatalf("IDFunc collision re-roll failed: %q vs %q", sp1, sp2)
	}
	if s2.RenameSpace("missing", "x", "y") || s2.RenameTab("missing", "x", "y") || s2.SelectSpace("missing", "x") {
		t.Fatal("missing machine ops must return false")
	}
	if _, ok := s2.DeleteSpace("missing", "x"); ok {
		t.Fatal("DeleteSpace missing must return false")
	}
	if _, ok := s2.CloseTab("missing", "x"); ok {
		t.Fatal("CloseTab missing must return false")
	}
	if _, ok := s2.CloseNode("missing", "x"); ok {
		t.Fatal("CloseNode missing must return false")
	}
	if s2.UnstackFocused() || s2.FocusTerminal("missing") {
		t.Fatal("UnstackFocused/FocusTerminal on invalid state must return false")
	}
	if _, _, ok := s2.FocusDir(ship.NavLeft); ok {
		t.Fatal("FocusDir at boundary must return false")
	}
	if _, _, ok := s2.CycleFocusedStack(1); ok {
		t.Fatal("CycleFocusedStack outside stack must return false")
	}
	if _, err := s2.SplitFocused(ship.NodeStack, "t3"); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("SplitFocused invalid axis err = %v", err)
	}
	assertInvalidJSONRejected(t, s2)
}

func assertInvalidJSONRejected(t *testing.T, s2 *ship.Session) {
	t.Helper()
	if _, err := s2.ApplyEvent(&ship.Event{Method: "event", Seq: 1, Type: "turn", Terminal: "t1", Data: json.RawMessage(`{`)}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("invalid turn JSON err = %v", err)
	}
	if _, err := s2.ApplyEvent(&ship.Event{Method: "event", Seq: 2, Type: "created", Terminal: "t1", Data: json.RawMessage(`{`)}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("invalid created JSON err = %v", err)
	}
	if _, err := s2.ApplyEvent(&ship.Event{Method: "event", Seq: 3, Type: "doc", Data: json.RawMessage(`{`)}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("invalid doc JSON err = %v", err)
	}
	if err := s2.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: json.RawMessage(`{`), Version: 99}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("invalid ForceApplyRemoteDoc JSON err = %v", err)
	}
}

func hasTerm(doc *ship.LayoutDoc, localID string) bool {
	_, _, n := doc.FindTerminal(localID)
	return n != nil
}

func TestSessionPass3Regressions(t *testing.T) {
	t.Parallel()

	// Q1: removed -> ApplyMachines(nil) -> re-added connected must NOT leave stale prunes.
	q1 := ship.NewSession(ship.SessionOptions{})
	q1.ApplyMachines([]ship.Machine{{Name: "rohan", ID: "m-1", State: "connected"}})
	q1.CreateSpace("rohan", "srv", "/srv", "", "t1")
	mustApply(t, q1, &ship.Event{Method: "event", Seq: 1, Type: "removed", Terminal: "rohan/t1"})
	q1.ApplyMachines(nil)
	if _, ok := q1.Doc("rohan"); ok {
		t.Fatal("Q1: ApplyMachines(nil) must forget absent machine doc")
	}
	q1.ApplyMachines([]ship.Machine{{Name: "rohan", ID: "m-1", State: "connected"}})
	_, _ = q1.ApplyRemoteDoc("rohan", ship.DocSnapshot{
		Value:   json.RawMessage(`{"spaces":[{"id":"sp1","name":"s","folder":"/","tabs":[{"id":"tb1","name":"","root":{"id":"tb1","type":"row","children":[{"id":"b1","type":"block","content":{"terminal":"t1"}}]}}]}]}`),
		Version: 1,
	})
	if md, _ := q1.Doc("rohan"); !hasTerm(&md.Doc, "t1") {
		t.Fatal("Q1: re-added machine must not prune t1 from old queued prune")
	}

	// Q2: removed -> UpsertMachine(empty State) must NOT flush pendingRemotePrunes.
	q2 := ship.NewSession(ship.SessionOptions{})
	q2.ApplyMachines([]ship.Machine{{Name: "rohan", ID: "m-1", State: "connected"}})
	q2.CreateSpace("rohan", "srv", "/srv", "", "t1")
	mustApply(t, q2, &ship.Event{Method: "event", Seq: 1, Type: "removed", Terminal: "rohan/t1"})
	q2.UpsertMachine(&ship.Machine{Name: "rohan", ID: "m-1", State: ""})
	if md, _ := q2.Doc("rohan"); !hasTerm(&md.Doc, "t1") {
		t.Fatal("Q2: empty-State UpsertMachine must not flush pendingRemotePrunes")
	}

	// Q6: CloseNode and "removed" closing last pane of tab 2 in Space B stays in Space B.
	q6 := ship.NewSession(ship.SessionOptions{})
	q6.CreateSpace("", "A", "/a", "", "a1")
	spB, tbB1, nB1 := q6.CreateSpace("", "B", "/b", "", "b1")
	_, nB2, _ := q6.CreateTab("", spB, "", "b2")
	if _, ok := q6.CloseNode("", nB2); !ok {
		t.Fatal("Q6: CloseNode(nB2) failed")
	}
	if _, spID, tbID, ndID := q6.ActiveCursor(); spID != spB || tbID != tbB1 || ndID != nB1 {
		t.Fatalf("Q6: CloseNode jumped out of Space B: (%q, %q, %q)", spID, tbID, ndID)
	}
	_, _, _ = q6.CreateTab("", spB, "", "b3")
	mustApply(t, q6, &ship.Event{Method: "event", Seq: 1, Type: "removed", Terminal: "b3"})
	if _, spID, tbID, ndID := q6.ActiveCursor(); spID != spB || tbID != tbB1 || ndID != nB1 {
		t.Fatalf("Q6: removed jumped out of Space B: (%q, %q, %q)", spID, tbID, ndID)
	}

	// Q7: ApplyInitial BEFORE ApplyRemoteDoc("") prunes dead local pane while keeping mod block.
	q7 := ship.NewSession(ship.SessionOptions{})
	q7.ApplyInitial(1, []ship.Terminal{{Address: "alive", State: "live", Labels: map[string]string{}}})
	if _, err := q7.ApplyRemoteDoc("", ship.DocSnapshot{
		Value:   json.RawMessage(`{"spaces":[{"id":"sp","name":"s","folder":"/","tabs":[{"id":"tb","name":"","root":{"id":"tb","type":"row","children":[{"id":"d","type":"block","content":{"terminal":"dead"}},{"id":"m","type":"block","content":{"Mod":"files"}}]}}]}]}`),
		Version: 1,
	}); err != nil {
		t.Fatalf("Q7: ApplyRemoteDoc: %v", err)
	}
	if md, _ := q7.Doc(""); hasTerm(&md.Doc, "dead") || !md.Dirty || md.Doc.Spaces[0].Tabs[0].Root.FindByID("m") == nil {
		t.Fatalf("Q7: expected dead pruned, mod kept, Dirty=true; got dirty=%v", md.Dirty)
	}
}

func TestSessionMidSaveRemoteTerminalsAndTestMin(t *testing.T) {
	t.Parallel()

	// Q8: mid-save edit + MarkSaved commits inFlightTerminals so ForceApplyRemoteDoc sees external close.
	q8 := ship.NewSession(ship.SessionOptions{})
	spID, _, _ := q8.CreateSpace("", "work", "/w", "", "t1")
	_, _ = q8.SplitFocused(ship.NodeRow, "t2")
	q8.ApplyInitial(1, []ship.Terminal{
		{Address: "t1", State: "live", Labels: map[string]string{ship.LabelSpace: spID}},
		{Address: "t2", State: "live", Labels: map[string]string{ship.LabelSpace: spID}},
	})
	_, _, gen, ok := q8.SnapshotForSave("")
	if !ok {
		t.Fatal("Q8: SnapshotForSave failed")
	}
	q8.RenameSpace("", spID, "work-renamed") // bumps md.gen != gen
	q8.MarkSaved("", gen, 6)
	v7 := `{"spaces":[{"id":"` + spID + `","name":"work-renamed","folder":"/w","tabs":[{"id":"tb","name":"","root":{"id":"tb","type":"row","children":[{"id":"b1","type":"block","content":{"terminal":"t1"}}]}}]}]}`
	if err := q8.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: json.RawMessage(v7), Version: 7}); err != nil {
		t.Fatalf("Q8: ForceApplyRemoteDoc: %v", err)
	}
	if md, _ := q8.Doc(""); hasTerm(&md.Doc, "t2") || md.Dirty {
		t.Fatalf("Q8: externally closed t2 must not be re-adopted after mid-save edit: dirty=%v", md.Dirty)
	}

	// TestMin: stack t2 onto t1, split t2 with t3, close t2 -> focus t3 must be visible in SolveActiveTab.
	tm := ship.NewSession(ship.SessionOptions{})
	tm.CreateSpace("", "s", "/", "", "t1")
	_, err := tm.StackFocused("t2")
	if err != nil {
		t.Fatalf("TestMin StackFocused: %v", err)
	}
	n3, err := tm.SplitFocused(ship.NodeColumn, "t3")
	if err != nil {
		t.Fatalf("TestMin SplitFocused: %v", err)
	}
	md, _ := tm.Doc("")
	_, _, n2 := md.Doc.FindTerminal("t2")
	if _, ok = tm.CloseNode("", n2.ID); !ok {
		t.Fatal("TestMin CloseNode(t2) failed")
	}
	_, _, _, focused := tm.ActiveCursor()
	if focused != n3 {
		t.Fatalf("TestMin expected focus %s, got %s", n3, focused)
	}
	tiles, _ := tm.SolveActiveTab(ship.Rect{W: 100, H: 40}, 1)
	found := false
	for _, tile := range tiles {
		if tile.NodeID == n3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("TestMin focused leaf %s not visible in SolveActiveTab: %+v", n3, tiles)
	}
}

func TestSessionStress100x100Invariants(t *testing.T) {
	t.Parallel()

	for seed := range uint64(100) {
		rng := rand.New(rand.NewPCG(seed+1, 997)) //nolint:gosec // G404: deterministic seeded PRNG for stress tests
		s := ship.NewSession(ship.SessionOptions{})
		s.CreateSpace("", "main", "/w", "", "t0")
		termSeq := 1
		for step := range 100 {
			stressStep(rng, s, &termSeq)
			assertSessionInvariants(t, seed, step, s)
		}
	}
}

func stressStep(rng *rand.Rand, s *ship.Session, termSeq *int) {
	nextTerm := func() string {
		id := fmt.Sprintf("t%d", *termSeq)
		*termSeq++
		return id
	}
	switch rng.IntN(8) {
	case 0:
		_, _ = s.SplitFocused(ship.NodeRow, nextTerm())
	case 1:
		_, _ = s.SplitFocused(ship.NodeColumn, nextTerm())
	case 2:
		_, _ = s.StackFocused(nextTerm())
	case 3:
		_ = s.UnstackFocused()
	case 4:
		_, _, _, nd := s.ActiveCursor()
		if nd != "" {
			_, _ = s.CloseNode("", nd)
		}
	case 5:
		dirs := [4]ship.NavDir{ship.NavLeft, ship.NavDown, ship.NavUp, ship.NavRight}
		_, _, _ = s.FocusDir(dirs[rng.IntN(4)])
	case 6:
		_, _, _ = s.CycleFocusedStack(1)
	case 7:
		if _, spID, _, _ := s.ActiveCursor(); spID != "" {
			_, _, _ = s.CreateTab("", spID, "", nextTerm())
		} else {
			_, _, _ = s.CreateSpace("", "main", "/w", "", nextTerm())
		}
	}
}

func assertSessionInvariants(t *testing.T, seed uint64, step int, s *ship.Session) {
	t.Helper()
	md, ok := s.Doc("")
	if !ok {
		return
	}
	for _, sp := range md.Doc.Spaces {
		for _, tb := range sp.Tabs {
			if tb.Root == nil || tb.Root.ID != tb.ID {
				t.Fatalf("seed %d step %d: invalid Tab.Root %+v for tab %s", seed, step, tb.Root, tb.ID)
			}
		}
	}
	_, _, _, focused := s.ActiveCursor()
	if focused == "" || s.IsZoomed() {
		return
	}
	tiles, _ := s.SolveActiveTab(ship.Rect{W: 1000, H: 1000}, 1)
	for _, tile := range tiles {
		if tile.NodeID == focused {
			return
		}
	}
	t.Fatalf("seed %d step %d: focused node %s missing from SolveActiveTab tiles %+v", seed, step, focused, tiles)
}

func TestSessionPass4TwoViewerStackKeepFocus(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		force bool
	}{
		{name: "ApplyRemoteDoc", force: false},
		{name: "ForceApplyRemoteDoc", force: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertTwoViewerStackKeepsFocus(t, tc.force)
		})
	}
}

func assertTwoViewerStackKeepsFocus(t *testing.T, force bool) {
	t.Helper()
	s := ship.NewSession(ship.SessionOptions{})
	v1 := `{"spaces":[{"id":"sp1","name":"s","folder":"/","tabs":[{"id":"tb1","name":"","root":{"id":"tb1","type":"row","children":[{"id":"n1","type":"block","content":{"terminal":"t1"}}]}}]}]}`
	if _, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: json.RawMessage(v1), Version: 1}); err != nil {
		t.Fatalf("ApplyRemoteDoc v1: %v", err)
	}
	s.FocusNode("", "sp1", "tb1", "n1")
	v2 := `{"spaces":[{"id":"sp1","name":"s","folder":"/","tabs":[{"id":"tb1","name":"","root":{"id":"tb1","type":"row","children":[{"id":"st-new","type":"stack","active":"n2","children":[{"id":"n1","type":"block","content":{"terminal":"t1"}},{"id":"n2","type":"block","content":{"terminal":"t2"}}]}]}}]}]}`
	snap := ship.DocSnapshot{Value: json.RawMessage(v2), Version: 2}
	if force {
		if err := s.ForceApplyRemoteDoc("", snap); err != nil {
			t.Fatalf("ForceApplyRemoteDoc v2: %v", err)
		}
	} else if applied, err := s.ApplyRemoteDoc("", snap); err != nil || !applied {
		t.Fatalf("ApplyRemoteDoc v2 = (%v, %v)", applied, err)
	}
	md, _ := s.Doc("")
	if md.Dirty {
		t.Fatal("reload keeping focused leaf visible must not mark doc Dirty")
	}
	tiles, _ := s.SolveActiveTab(ship.Rect{W: 100, H: 40}, 1)
	if len(tiles) != 1 || tiles[0].NodeID != "n1" {
		t.Fatalf("expected focused n1 visible after viewer B stack wrap, got %+v", tiles)
	}
}

func TestSessionPass4ConnectingClearsPrunes(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	s.ApplyMachines([]ship.Machine{{Name: "rohan", ID: "m-1", State: "connected"}})
	s.CreateSpace("rohan", "srv", "/srv", "", "t1")
	_, _, gen, _ := s.SnapshotForSave("rohan")
	s.MarkSaved("rohan", gen, 1)
	mustApply(t, s, &ship.Event{Method: "event", Seq: 1, Type: "removed", Terminal: "rohan/t1"})
	s.ApplyMachines([]ship.Machine{{Name: "rohan", ID: "m-1", State: "connecting"}})
	s.ApplyMachines([]ship.Machine{{Name: "rohan", ID: "m-1", State: "connected"}})
	md, _ := s.Doc("rohan")
	if md.Dirty || !hasTerm(&md.Doc, "t1") {
		t.Fatalf("connecting state must clear pendingRemotePrunes: dirty=%v hasT1=%v", md.Dirty, hasTerm(&md.Doc, "t1"))
	}
}
