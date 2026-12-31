package ship_test

import (
	"encoding/json"
	"testing"

	"github.com/jmmaranan/ship"
)

func leafIDByTerminal(n *ship.Node, terminal string) string {
	if n.Content != nil && n.Content.Terminal == terminal {
		return n.ID
	}
	for _, c := range n.Children {
		if id := leafIDByTerminal(c, terminal); id != "" {
			return id
		}
	}
	return ""
}

// TestNestedStackLeftByClosingPanesKeepsSiblingReachable follows the steps of
// GitHub issue #4 through the session API instead of building the tree by hand.
func TestNestedStackLeftByClosingPanesKeepsSiblingReachable(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	s.ApplyInitial(0, []ship.Terminal{
		{Address: "tA", State: "live"}, {Address: "tB", State: "live"},
		{Address: "tC", State: "live"}, {Address: "tX", State: "live"},
	})
	s.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "tA")
	root := func() *ship.Node {
		md, ok := s.Doc("")
		if !ok {
			t.Fatal("missing local layout")
		}
		return md.Doc.Spaces[0].Tabs[0].Root
	}
	mustStack := func(terminal string) {
		if _, err := s.StackFocused(terminal); err != nil {
			t.Fatalf("StackFocused(%s): %v", terminal, err)
		}
	}

	mustStack("tX")
	s.FocusTerminal("tA")
	if _, err := s.SplitFocused(ship.NodeRow, "tB"); err != nil {
		t.Fatalf("SplitFocused: %v", err)
	}
	s.FocusTerminal("tB")
	mustStack("tC")
	for _, terminal := range []string{"tC", "tA"} {
		if _, ok := s.CloseNode("", leafIDByTerminal(root(), terminal)); !ok {
			t.Fatalf("CloseNode(%s) failed", terminal)
		}
	}
	s.FocusTerminal("tB")

	tiles, _ := s.SolveActiveTabSeam(ship.Rect{W: 80, H: 24})
	if len(tiles) != 1 || len(tiles[0].StackMembers) != 2 {
		t.Fatalf("stack header must list both panes: %+v", tiles)
	}
	for _, want := range []string{"tX", "tB", "tX"} {
		if _, got, ok := s.CycleFocusedStack(1); !ok || got != want {
			t.Fatalf("CycleFocusedStack = (%q, %v), want %q", got, ok, want)
		}
	}
	if _, got, ok := s.CycleFocusedStack(-1); !ok || got != "tB" {
		t.Fatalf("CycleFocusedStack(-1) = (%q, %v), want tB", got, ok)
	}

	// Stacking a new pane onto tB must join the outer stack (keeping tX visible),
	// and unstacking tB must unstack the outer stack in a single press.
	assertNestedStackRestackAndUnstack(t, s)
}

func assertNestedStackRestackAndUnstack(t *testing.T, s *ship.Session) {
	t.Helper()
	s.ApplyInitial(0, []ship.Terminal{
		{Address: "tA", State: "live"}, {Address: "tB", State: "live"},
		{Address: "tC", State: "live"}, {Address: "tX", State: "live"},
		{Address: "tD", State: "live"},
	})
	if _, err := s.StackFocused("tD"); err != nil {
		t.Fatalf("StackFocused(tD): %v", err)
	}
	tiles, _ := s.SolveActiveTabSeam(ship.Rect{W: 80, H: 24})
	if len(tiles) != 1 || len(tiles[0].StackMembers) != 3 {
		t.Fatalf("expected 3-member outer stack after StackFocused(tD), got: %+v", tiles)
	}
	for _, want := range []string{"tX", "tB", "tD"} {
		if _, got, ok := s.CycleFocusedStack(1); !ok || got != want {
			t.Fatalf("CycleFocusedStack after StackFocused(tD) = (%q, %v), want %q", got, ok, want)
		}
	}

	s.FocusTerminal("tB")
	if !s.UnstackFocused() {
		t.Fatal("UnstackFocused failed")
	}
	tiles, _ = s.SolveActiveTabSeam(ship.Rect{W: 80, H: 24})
	if len(tiles) != 3 {
		t.Fatalf("expected 3 tiled panes after single UnstackFocused, got: %+v", tiles)
	}
	for _, tile := range tiles {
		if tile.StackNodeID != "" {
			t.Fatalf("expected no stack metadata after UnstackFocused, got: %+v", tile)
		}
	}
}

// TestUnstackReachesStackAroundSplit covers a stacked pane that was split:
// unstacking either half must still unstack the enclosing stack.
func TestUnstackReachesStackAroundSplit(t *testing.T) {
	t.Parallel()

	for _, focus := range []string{"tA", "tB"} {
		s := ship.NewSession(ship.SessionOptions{})
		s.ApplyInitial(0, []ship.Terminal{
			{Address: "tA", State: "live"}, {Address: "tB", State: "live"}, {Address: "tX", State: "live"},
		})
		s.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "tA")
		if _, err := s.StackFocused("tX"); err != nil {
			t.Fatalf("StackFocused: %v", err)
		}
		s.FocusTerminal("tA")
		if _, err := s.SplitFocused(ship.NodeColumn, "tB"); err != nil {
			t.Fatalf("SplitFocused: %v", err)
		}
		s.FocusTerminal(focus)
		if !s.UnstackFocused() {
			t.Errorf("focus %s: UnstackFocused did nothing inside a split stack member", focus)
			continue
		}
		tiles, _ := s.SolveActiveTabSeam(ship.Rect{W: 80, H: 24})
		if len(tiles) != 3 {
			t.Errorf("focus %s: %d panes visible after unstacking, want 3: %+v", focus, len(tiles), tiles)
		}
	}
}

// TestUnstackKeepsNodeData checks that removing 1-child wrappers follows the
// same data-preserving rules as Flatten.
func TestUnstackKeepsNodeData(t *testing.T) {
	t.Parallel()

	build := func(title string) *ship.Node {
		pane := leaf("nb", "tb")
		pane.Size = &ship.NodeSize{Extra: map[string]json.RawMessage{"minCols": json.RawMessage("40")}}
		return &ship.Node{ID: "outer", Type: ship.NodeStack, Children: []*ship.Node{
			{ID: "inner", Type: ship.NodeStack, Title: title, Children: []*ship.Node{pane}},
			leaf("nx", "tx"),
		}}
	}

	plain, ok := ship.UnstackNode(build(""), "nb")
	if !ok {
		t.Fatal("UnstackNode returned false")
	}
	if pane := plain.FindByID("nb"); pane == nil || pane.Size == nil || string(pane.Size.Extra["minCols"]) != "40" {
		t.Errorf("unknown size property was lost: %+v", pane)
	}

	titled, ok := ship.UnstackNode(build("logs"), "nb")
	if !ok {
		t.Fatal("UnstackNode returned false")
	}
	if inner := titled.FindByID("inner"); inner == nil || inner.Title != "logs" {
		t.Errorf("titled wrapper was dropped: %+v", inner)
	}
}
