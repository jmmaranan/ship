package ship_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jmmaranan/ship"
)

func TestReloadKeepsFocusWhenOtherClientRemountsTerminal(t *testing.T) {
	t.Parallel()

	s := ship.NewSession(ship.SessionOptions{})
	s.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live"}, {Address: "t2", State: "live"}})
	s.CreateSpaceWithIDs("", "sp1", "work", "/work", "tb1", "1", "t1")
	_, _, _, first := s.ActiveCursor()
	ours, err := s.SplitFocused(ship.NodeRow, "t2")
	if err != nil {
		t.Fatal(err)
	}
	doc := ship.LayoutDoc{Spaces: []ship.Space{{ID: "sp1", Name: "work", Tabs: []ship.Tab{{
		ID: "tb1", Name: "1", Root: &ship.Node{ID: "root", Type: ship.NodeRow, Children: []*ship.Node{
			{ID: first, Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
			{ID: ours, Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
		}},
	}}}}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	const theirs = "nd-other-client"
	raw = []byte(strings.ReplaceAll(string(raw), ours, theirs))
	if err := s.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, got := s.ActiveCursor(); got != theirs {
		t.Fatalf("focus must follow t2 to its new node ID: got %q, want %q (t1 is %q)", got, theirs, first)
	}
}
