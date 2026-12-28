package ship_test

import (
	"encoding/json"
	"testing"

	"github.com/jmmaranan/ship"
)

// commanderVideoDoc builds the exact layout from the Commander's multi-viewer
// bug video:
//
//	Root (NodeRow)
//	├── Left (NodeColumn)
//	│   ├── Top (NodeRow):    [t19, t1z]
//	│   └── Bottom (NodeRow): [t1s, t1y]
//	└── Right (NodeBlock):    t1b
func commanderVideoDoc(tabID, prefix string) ship.LayoutDoc {
	return ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID:     "sp1",
			Name:   "ship",
			Folder: "/tmp/ship",
			Tabs: []ship.Tab{{
				ID:   tabID,
				Name: "1",
				Root: &ship.Node{
					ID:   tabID,
					Type: ship.NodeRow,
					Children: []*ship.Node{
						{
							ID:   prefix + "left",
							Type: ship.NodeColumn,
							Children: []*ship.Node{
								{
									ID:   prefix + "top",
									Type: ship.NodeRow,
									Children: []*ship.Node{
										{ID: prefix + "t19", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t19"}},
										{ID: prefix + "t1z", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1z"}},
									},
								},
								{
									ID:   prefix + "bot",
									Type: ship.NodeRow,
									Children: []*ship.Node{
										{ID: prefix + "t1s", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1s"}},
										{ID: prefix + "t1y", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1y"}},
									},
								},
							},
						},
						{ID: prefix + "t1b", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1b"}},
					},
				},
			}},
		}},
	}
}

func assertTerminalOrder(t *testing.T, n *ship.Node, wantType ship.NodeType, wantTerms ...string) {
	t.Helper()
	if n == nil {
		t.Fatalf("expected %s node with %v, got nil", wantType, wantTerms)
	}
	if n.Type != wantType {
		t.Fatalf("node %s type = %s, want %s", n.ID, n.Type, wantType)
	}
	if len(n.Children) != len(wantTerms) {
		t.Fatalf("node %s has %d children, want %d (%v)", n.ID, len(n.Children), len(wantTerms), wantTerms)
	}
	for i, want := range wantTerms {
		c := n.Children[i]
		if c.Type != ship.NodeBlock || c.Content == nil || c.Content.Terminal != want {
			got := string(c.Type)
			if c.Content != nil {
				got = c.Content.Terminal
			}
			t.Fatalf("child[%d] = %q, want %q", i, got, want)
		}
	}
}

func seedVideoSession(t *testing.T, extraTerms ...string) *ship.Session {
	t.Helper()
	terms := make([]ship.Terminal, 0, 5+len(extraTerms))
	for _, id := range []string{"t19", "t1z", "t1s", "t1y", "t1b"} {
		terms = append(terms, ship.Terminal{Address: id, State: "live"})
	}
	for _, id := range extraTerms {
		terms = append(terms, ship.Terminal{Address: id, State: "live"})
	}
	s := ship.NewSession(ship.SessionOptions{})
	s.ApplyInitial(1, terms)
	raw, err := json.Marshal(commanderVideoDoc("tb1", "nd_"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 1}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSplitTargetCommanderVideoTopology(t *testing.T) {
	t.Parallel()

	s := seedVideoSession(t, "t20", "t21", "t22")
	// Keep focus deliberately on t19 to verify SplitTarget ignores stale focus
	// and anchors strictly on the captured target.
	s.FocusNode("", "sp1", "tb1", "nd_t19")

	// 1) H_SPLIT below t1y -> t20 lands in NodeColumn[t1y, t20] at bottom-right.
	if _, err := s.SplitTarget(&ship.SplitSpec{
		SpaceID: "sp1", TabID: "tb1", TargetNodeID: "nd_t1y", AnchorTerminal: "t1y",
		Axis: ship.NodeColumn, NewTerminal: "t20",
	}); err != nil {
		t.Fatalf("H_SPLIT t1y: %v", err)
	}

	// 2) V_SPLIT right of t1z -> top row becomes [t19, t1z, t21].
	if _, err := s.SplitTarget(&ship.SplitSpec{
		SpaceID: "sp1", TabID: "tb1", TargetNodeID: "nd_t1z", AnchorTerminal: "t1z",
		Axis: ship.NodeRow, NewTerminal: "t21",
	}); err != nil {
		t.Fatalf("V_SPLIT t1z: %v", err)
	}

	// 3) V_SPLIT right of t1s -> bottom row becomes [t1s, t22, NodeColumn[t1y, t20]].
	if _, err := s.SplitTarget(&ship.SplitSpec{
		SpaceID: "sp1", TabID: "tb1", TargetNodeID: "nd_t1s", AnchorTerminal: "t1s",
		Axis: ship.NodeRow, NewTerminal: "t22",
	}); err != nil {
		t.Fatalf("V_SPLIT t1s: %v", err)
	}

	md, ok := s.Doc("")
	if !ok {
		t.Fatal("missing local doc")
	}
	root := md.Doc.Spaces[0].Tabs[0].Root
	if len(root.Children) != 2 || root.Children[1].Content.Terminal != "t1b" {
		t.Fatalf("right column altered: %+v", root.Children)
	}
	left := root.Children[0]
	if left.Type != ship.NodeColumn || len(left.Children) != 2 {
		t.Fatalf("left column broken: %+v", left)
	}
	assertTerminalOrder(t, left.Children[0], ship.NodeRow, "t19", "t1z", "t21")

	bot := left.Children[1]
	if bot.Type != ship.NodeRow || len(bot.Children) != 3 {
		t.Fatalf("bottom row = %+v, want [t1s, t22, col(t1y,t20)]", bot)
	}
	if bot.Children[0].Content.Terminal != "t1s" || bot.Children[1].Content.Terminal != "t22" {
		t.Fatalf("bottom row prefix = [%s, %s], want [t1s, t22]",
			bot.Children[0].Content.Terminal, bot.Children[1].Content.Terminal)
	}
	assertTerminalOrder(t, bot.Children[2], ship.NodeColumn, "t1y", "t20")
}

func TestSplitTargetRelocatesPreAdoptedAndRemappedIDs(t *testing.T) {
	t.Parallel()

	s := seedVideoSession(t, "t20")
	// Peer reloads doc with brand-new Tab.ID and Node.IDs AND pre-adopts t20
	// into the wrong slot: top row [t19, t20, t1z].
	peerDoc := commanderVideoDoc("tb_remote", "peer_")
	topRow := peerDoc.Spaces[0].Tabs[0].Root.Children[0].Children[0]
	topRow.Children = []*ship.Node{
		topRow.Children[0],
		{ID: "peer_t20", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t20"}},
		topRow.Children[1],
	}
	raw, err := json.Marshal(peerDoc)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2}); err != nil {
		t.Fatal(err)
	}

	// Re-apply Viewer A's captured target with stale tabID="tb1" and stale nodeID="nd_t1y".
	if _, err := s.SplitTarget(&ship.SplitSpec{
		SpaceID: "sp1", TabID: "tb1", TargetNodeID: "nd_t1y", AnchorTerminal: "t1y",
		Axis: ship.NodeColumn, NewTerminal: "t20",
	}); err != nil {
		t.Fatalf("SplitTarget relocation: %v", err)
	}

	md, _ := s.Doc("")
	left := md.Doc.Spaces[0].Tabs[0].Root.Children[0]
	assertTerminalOrder(t, left.Children[0], ship.NodeRow, "t19", "t1z")
	bot := left.Children[1]
	if bot.Type != ship.NodeRow || len(bot.Children) != 2 || bot.Children[0].Content.Terminal != "t1s" {
		t.Fatalf("bottom row corrupted: %+v", bot)
	}
	assertTerminalOrder(t, bot.Children[1], ship.NodeColumn, "t1y", "t20")
}

func TestStackTargetRelocatesPreAdoptedAndFallbackAnchor(t *testing.T) {
	t.Parallel()

	s := seedVideoSession(t, "t20")
	peerDoc := commanderVideoDoc("tb_remote", "peer_")
	topRow := peerDoc.Spaces[0].Tabs[0].Root.Children[0].Children[0]
	topRow.Children = append(topRow.Children, &ship.Node{
		ID: "peer_t20", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t20"},
	})
	raw, err := json.Marshal(peerDoc)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.StackTarget(&ship.SplitSpec{
		SpaceID: "sp1", TabID: "tb1", TargetNodeID: "nd_t1y", AnchorTerminal: "t1y",
		NewTerminal: "t20",
	}); err != nil {
		t.Fatalf("StackTarget relocation: %v", err)
	}

	md, _ := s.Doc("")
	left := md.Doc.Spaces[0].Tabs[0].Root.Children[0]
	assertTerminalOrder(t, left.Children[0], ship.NodeRow, "t19", "t1z")
	bot := left.Children[1]
	assertTerminalOrder(t, bot.Children[1], ship.NodeStack, "t1y", "t20")

	// Empty NewTerminal wraps anchor t1s into a 1-child NodeStack.
	if _, err := s.StackTarget(&ship.SplitSpec{
		SpaceID: "sp1", TabID: "tb1", TargetNodeID: "stale_id", AnchorTerminal: "t1s",
	}); err != nil {
		t.Fatalf("StackTarget empty terminal: %v", err)
	}
	md, _ = s.Doc("")
	bot = md.Doc.Spaces[0].Tabs[0].Root.Children[0].Children[1]
	assertTerminalOrder(t, bot.Children[0], ship.NodeStack, "t1s")
}

func TestAdoptTerminalDeferredWhileKnownRemoteVersionNewer(t *testing.T) {
	t.Parallel()

	s := seedVideoSession(t)
	s.FocusNode("", "sp1", "tb1", "nd_t19")

	// Unrelated doc event must NOT block adoption or bump knownRemoteVersion.
	notices, err := s.ApplyEvent(&ship.Event{
		Method: "event",
		Type:   "doc",
		Seq:    2,
		Data:   json.RawMessage(`{"name":"other-doc","version":99}`),
	})
	if err != nil || len(notices) != 0 {
		t.Fatalf("unrelated doc event: notices=%+v err=%v", notices, err)
	}

	// Authoritative doc v2 arrives before DocGet(v2) completes.
	notices, err = s.ApplyEvent(&ship.Event{
		Method: "event",
		Type:   "doc",
		Seq:    3,
		Data:   json.RawMessage(`{"name":"herdr-app","version":2}`),
	})
	if err != nil || len(notices) != 1 || notices[0].Version != 2 {
		t.Fatalf("expected DocNotice v2, got notices=%+v err=%v", notices, err)
	}

	// Labeled created event for t20 arrives while local doc is still at v1.
	t20Raw, err := json.Marshal(ship.Terminal{
		Address: "t20",
		State:   "live",
		Labels:  map[string]string{ship.LabelSpace: "sp1", ship.LabelTab: "tb1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyEvent(&ship.Event{Method: "event", Type: "created", Seq: 4, Terminal: "t20", Data: t20Raw}); err != nil {
		t.Fatalf("created t20: %v", err)
	}
	if _, ok := s.Terminal("t20"); !ok {
		t.Fatal("expected t20 in session terminal map")
	}

	md, _ := s.Doc("")
	if md.Dirty {
		t.Fatal("passive viewer marked doc dirty via adoptTerminal while remote v2 was pending")
	}
	if _, _, found := md.Doc.FindTerminal("t20"); found != nil {
		t.Fatal("passive viewer pre-adopted t20 onto stale v1 doc")
	}

	// Authoritative v2 arrives with t20 below t1y.
	authDoc := commanderVideoDoc("tb1", "nd_")
	bot := authDoc.Spaces[0].Tabs[0].Root.Children[0].Children[1]
	bot.Children[1] = &ship.Node{
		ID:   "nd_col_t1y",
		Type: ship.NodeColumn,
		Children: []*ship.Node{
			bot.Children[1],
			{ID: "nd_t20", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t20"}},
		},
	}
	raw, err := json.Marshal(authDoc)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := s.ApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2})
	if err != nil || !applied {
		t.Fatalf("ApplyRemoteDoc v2: applied=%v err=%v", applied, err)
	}
	md, _ = s.Doc("")
	if md.Dirty {
		t.Fatal("doc became dirty after applying authoritative v2")
	}
	left := md.Doc.Spaces[0].Tabs[0].Root.Children[0]
	assertTerminalOrder(t, left.Children[0], ship.NodeRow, "t19", "t1z")
	assertTerminalOrder(t, left.Children[1].Children[1], ship.NodeColumn, "t1y", "t20")
}

func TestMarkSavedAdoptsOrphansAfterOwnDocEvent(t *testing.T) {
	t.Parallel()

	s := seedVideoSession(t, "t20")
	s.FocusNode("", "sp1", "tb1", "nd_t1y")
	if _, err := s.SplitTarget(&ship.SplitSpec{
		SpaceID: "sp1", TabID: "tb1", TargetNodeID: "nd_t1y", AnchorTerminal: "t1y",
		Axis: ship.NodeColumn, NewTerminal: "t20",
	}); err != nil {
		t.Fatalf("split t20: %v", err)
	}
	_, ver, saveGen, ok := s.SnapshotForSave("")
	if !ok || ver != 1 {
		t.Fatalf("SnapshotForSave: ok=%v ver=%d, want true/1", ok, ver)
	}

	// Own "doc" v2 arrives before DocSet RPC reply returns, bumping knownRemoteVersion to 2.
	if _, err := s.ApplyEvent(&ship.Event{
		Method: "event",
		Type:   "doc",
		Seq:    2,
		Data:   json.RawMessage(`{"name":"herdr-app","version":2}`),
	}); err != nil {
		t.Fatalf("apply doc v2: %v", err)
	}

	// Labelled orphan arrives in the window between own "doc" v2 and MarkSaved(v2).
	orphRaw, err := json.Marshal(ship.Terminal{
		Address: "t_orph",
		State:   "live",
		Labels:  map[string]string{ship.LabelSpace: "sp1", ship.LabelTab: "tb1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyEvent(&ship.Event{Method: "event", Type: "created", Seq: 3, Terminal: "t_orph", Data: orphRaw}); err != nil {
		t.Fatalf("created t_orph: %v", err)
	}
	md, _ := s.Doc("")
	if _, _, found := md.Doc.FindTerminal("t_orph"); found != nil {
		t.Fatal("t_orph should remain deferred while DocSet reply is still in flight")
	}

	// DocSet reply returns v2: no deferred notice, doc caught up -> t_orph MUST adopt now.
	if notice := s.MarkSaved("", saveGen, 2); notice != nil {
		t.Fatalf("expected nil DocNotice when caught up to v2, got %+v", notice)
	}
	md, _ = s.Doc("")
	if _, _, found := md.Doc.FindTerminal("t_orph"); found == nil {
		t.Fatal("MarkSaved failed to retry orphan adoption for t_orph after delayed DocSet reply")
	}
	if !md.Dirty {
		t.Fatal("expected doc to be Dirty after adopting t_orph")
	}
}

func TestMarkSavedDoesNotAdoptWhenNewerRemoteVersionPending(t *testing.T) {
	t.Parallel()

	s := seedVideoSession(t, "t20")
	s.FocusNode("", "sp1", "tb1", "nd_t1y")
	if _, err := s.SplitTarget(&ship.SplitSpec{
		SpaceID: "sp1", TabID: "tb1", TargetNodeID: "nd_t1y", AnchorTerminal: "t1y",
		Axis: ship.NodeColumn, NewTerminal: "t20",
	}); err != nil {
		t.Fatalf("split t20: %v", err)
	}
	_, _, saveGen, ok := s.SnapshotForSave("")
	if !ok {
		t.Fatal("expected SnapshotForSave ok")
	}
	// Make a second local edit while v2 save is in flight so popDeferredNotice stays suppressed.
	s.FocusNode("", "sp1", "tb1", "nd_t1s")
	if _, err := s.SplitFocused(ship.NodeRow, "t21"); err != nil {
		t.Fatalf("split t21: %v", err)
	}
	// Remote v3 arrives before v2 reply returns.
	if _, err := s.ApplyEvent(&ship.Event{
		Method: "event",
		Type:   "doc",
		Seq:    2,
		Data:   json.RawMessage(`{"name":"herdr-app","version":3}`),
	}); err != nil {
		t.Fatalf("apply doc v3: %v", err)
	}
	orphRaw, _ := json.Marshal(ship.Terminal{
		Address: "t_orph",
		State:   "live",
		Labels:  map[string]string{ship.LabelSpace: "sp1", ship.LabelTab: "tb1"},
	})
	if _, err := s.ApplyEvent(&ship.Event{Method: "event", Type: "created", Seq: 3, Terminal: "t_orph", Data: orphRaw}); err != nil {
		t.Fatalf("created t_orph: %v", err)
	}

	if notice := s.MarkSaved("", saveGen, 2); notice != nil {
		t.Fatalf("expected nil deferred notice while Dirty, got %+v", notice)
	}
	md, _ := s.Doc("")
	if _, _, found := md.Doc.FindTerminal("t_orph"); found != nil {
		t.Fatal("MarkSaved must not adopt t_orph onto stale v2 while remote v3 is pending")
	}
}
