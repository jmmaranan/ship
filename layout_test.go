package ship_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jmmaranan/ship"
)

func sampleLayoutDoc() ship.LayoutDoc {
	return ship.LayoutDoc{
		Spaces: []ship.Space{
			{
				ID:     "sp-1",
				Name:   "ship",
				Folder: "/home/user/workspace/ship",
				Tabs: []ship.Tab{
					{
						ID:   "tb-1",
						Name: "dev",
						Root: &ship.Node{
							ID:         "n-row",
							Type:       ship.NodeRow,
							FocusOrder: []string{"n-col", "n-stack"},
							Children: []*ship.Node{
								{
									ID:   "n-col",
									Type: ship.NodeColumn,
									Size: ship.WeightSize(0.6),
									Children: []*ship.Node{
										{ID: "n-b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
										{ID: "n-b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
									},
								},
								{
									ID:         "n-stack",
									Type:       ship.NodeStack,
									Size:       ship.WeightSize(0.4),
									FocusOrder: []string{"n-b3", "n-b4"},
									Children: []*ship.Node{
										{ID: "n-b3", Type: ship.NodeBlock, Title: "logs", Content: &ship.NodeContent{Terminal: "t3"}},
										{ID: "n-b4", Type: ship.NodeBlock, Title: "docs", Content: &ship.NodeContent{Terminal: "t4"}},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestLayoutDocRoundTripOmitsFocusOrder(t *testing.T) {
	t.Parallel()

	orig := sampleLayoutDoc()
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal LayoutDoc: %v", err)
	}
	if strings.Contains(string(raw), "focusOrder") || strings.Contains(string(raw), "FocusOrder") {
		t.Fatalf("serialized LayoutDoc must omit FocusOrder: %s", raw)
	}

	var decoded ship.LayoutDoc
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&decoded); err != nil {
		t.Fatalf("strict decode LayoutDoc: %v", err)
	}

	expected := orig.Clone()
	expected.Spaces[0].Tabs[0].Root.FocusOrder = nil
	expected.Spaces[0].Tabs[0].Root.Children[1].FocusOrder = nil
	if !reflect.DeepEqual(decoded, expected) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", decoded, expected)
	}
}

func TestLayoutDocLosslessExtraAndNullSlices(t *testing.T) {
	t.Parallel()

	input := `{
		"version": 3,
		"spaces": [{
			"id": "sp-1",
			"name": "ship",
			"folder": "/work",
			"space_meta": {"pinned": true},
			"tabs": [{
				"id": "tb-1",
				"name": "main",
				"tab_flag": "keep",
				"root": {
					"id": "n-1",
					"type": "block",
					"cloned_from": "n-0",
					"options": {"wrap": true},
					"hidden": false,
					"size": {"weight": 0, "min": 10, "max": 80},
					"content": {"Mod": "files", "Agent": "claude", "Context": {"path": "/work"}}
				}
			}]
		}]
	}`

	var doc ship.LayoutDoc
	if err := json.Unmarshal([]byte(input), &doc); err != nil {
		t.Fatalf("unmarshal lossless doc: %v", err)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal lossless doc: %v", err)
	}

	var wantObj, gotObj any
	if err = json.Unmarshal([]byte(input), &wantObj); err != nil {
		t.Fatalf("parse input map: %v", err)
	}
	if err = json.Unmarshal(out, &gotObj); err != nil {
		t.Fatalf("parse output map: %v", err)
	}
	if !reflect.DeepEqual(gotObj, wantObj) {
		t.Fatalf("lossless round-trip mismatch:\ngot:  %s\nwant: %s", out, input)
	}

	var nullDoc ship.LayoutDoc
	nullDoc.Spaces = []ship.Space{{ID: "old"}}
	if err = json.Unmarshal([]byte("null"), &nullDoc); err != nil {
		t.Fatalf("unmarshal null LayoutDoc: %v", err)
	}
	nullOut, err := json.Marshal(nullDoc)
	if err != nil {
		t.Fatalf("marshal empty LayoutDoc: %v", err)
	}
	if string(nullOut) != `{"spaces":[]}` {
		t.Fatalf("empty LayoutDoc = %s, want {\"spaces\":[]}", nullOut)
	}
}

func TestValueReceiverMarshalJSONAndNilNode(t *testing.T) {
	t.Parallel()

	spOut, err := json.Marshal(ship.Space{
		ID:     "s1",
		Name:   "n",
		Folder: "/f",
		Extra:  map[string]json.RawMessage{"meta": json.RawMessage(`1`)},
	})
	if err != nil {
		t.Fatalf("marshal Space value: %v", err)
	}
	if !strings.Contains(string(spOut), `"tabs":[]`) || !strings.Contains(string(spOut), `"meta":1`) {
		t.Fatalf("Space value MarshalJSON dropped tabs:[] or Extra: %s", spOut)
	}

	containerOut, err := json.Marshal(ship.Node{
		ID:      "r1",
		Type:    ship.NodeRow,
		Size:    &ship.NodeSize{},
		Content: &ship.NodeContent{},
		Extra:   map[string]json.RawMessage{"hidden": json.RawMessage(`true`)},
	})
	if err != nil {
		t.Fatalf("marshal Node value: %v", err)
	}
	s := string(containerOut)
	if !strings.Contains(s, `"children":[]`) || !strings.Contains(s, `"hidden":true`) {
		t.Fatalf("container Node value MarshalJSON missing children:[] or Extra: %s", s)
	}
	if strings.Contains(s, `"size"`) || strings.Contains(s, `"content"`) {
		t.Fatalf("Node value MarshalJSON must omit zero size/content: %s", s)
	}

	blockOut, err := json.Marshal(ship.Node{ID: "b1", Type: ship.NodeBlock, Size: ship.WeightSize(0)})
	if err != nil {
		t.Fatalf("marshal block Node value: %v", err)
	}
	bs := string(blockOut)
	if strings.Contains(bs, `"children"`) {
		t.Fatalf("block Node must omit empty children: %s", bs)
	}
	if !strings.Contains(bs, `"size":{"weight":0}`) {
		t.Fatalf("explicit weight 0 must be preserved: %s", bs)
	}

	var nilNode *ship.Node
	nilOut, err := json.Marshal(nilNode)
	if err != nil || string(nilOut) != "null" {
		t.Fatalf("nil *Node marshal = (%s, %v), want (null, nil)", nilOut, err)
	}
}

func TestNodeSizeValidationAndMarshalError(t *testing.T) {
	t.Parallel()

	var nilSize *ship.NodeSize
	if !nilSize.IsZero() || nilSize.Validate() != nil {
		t.Fatal("nil NodeSize must be zero and valid")
	}
	if !(&ship.NodeSize{}).IsZero() {
		t.Fatal("empty NodeSize must be zero")
	}
	if ship.WeightSize(0).IsZero() || ship.PxSize(0).IsZero() {
		t.Fatal("explicit zero WeightSize/PxSize must not be zero")
	}
	if (&ship.NodeSize{Extra: map[string]json.RawMessage{"min": json.RawMessage("1")}}).IsZero() {
		t.Fatal("NodeSize with Extra keys must not be zero")
	}

	neg := -1.0
	zero := 0.0
	half := 0.5
	hundred := 100.0
	invalid := []*ship.NodeSize{
		{Weight: &neg},
		{Px: &neg},
		{Weight: &half, Px: &hundred},
		{Weight: &zero, Px: &zero},
	}

	for _, s := range invalid {
		if err := s.Validate(); !ship.IsErrorKind(err, ship.ErrInvalid) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalid", s, err)
		}
		if _, err := json.Marshal(*s); !ship.IsErrorKind(err, ship.ErrInvalid) {
			t.Errorf("json.Marshal(%+v) = %v, want ErrInvalid", *s, err)
		}
	}
	for _, s := range []*ship.NodeSize{ship.WeightSize(1), ship.PxSize(40), {}} {
		if err := s.Validate(); err != nil {
			t.Errorf("Validate(%+v) unexpected error: %v", s, err)
		}
	}
}

func TestLayoutDocCloneIsolation(t *testing.T) {
	t.Parallel()

	var nilNode *ship.Node
	if nilNode.Clone() != nil {
		t.Fatal("nil Node.Clone() must return nil")
	}
	if empty := (ship.LayoutDoc{}).Clone(); empty.Spaces != nil {
		t.Fatal("empty LayoutDoc.Clone() must keep Spaces nil")
	}

	orig := sampleLayoutDoc()
	orig.Extra = map[string]json.RawMessage{"v": json.RawMessage(`1`)}
	orig.Spaces[0].Extra = map[string]json.RawMessage{"s": json.RawMessage(`"a"`)}
	orig.Spaces[0].Tabs[0].Extra = map[string]json.RawMessage{"t": json.RawMessage(`true`)}
	orig.Spaces[0].Tabs[0].Root.Extra = map[string]json.RawMessage{"n": json.RawMessage(`{}`)}
	orig.Spaces[0].Tabs[0].Root.Children[0].Size.Extra = map[string]json.RawMessage{"min": json.RawMessage(`5`)}
	orig.Spaces[0].Tabs[0].Root.Children[0].Children[0].Content.Extra = map[string]json.RawMessage{"Mod": json.RawMessage(`"x"`)}

	cp := orig.Clone()
	cp.Spaces[0].Name = "mutated"
	cp.Spaces[0].Tabs[0].Name = "other"
	cp.Spaces[0].Tabs[0].Root.FocusOrder[0] = "changed"
	*cp.Spaces[0].Tabs[0].Root.Children[0].Size.Weight = 0.99
	cp.Spaces[0].Tabs[0].Root.Children[0].Children[0].Content.Terminal = "t999"
	cp.Spaces[0].Tabs[0].Root.Children[0].Children = cp.Spaces[0].Tabs[0].Root.Children[0].Children[:1]
	cp.Extra["v"][0] = '9'
	cp.Spaces[0].Extra["s"][1] = 'z'
	cp.Spaces[0].Tabs[0].Extra["t"] = json.RawMessage(`false`)
	cp.Spaces[0].Tabs[0].Root.Extra["n"][0] = '['
	cp.Spaces[0].Tabs[0].Root.Children[0].Size.Extra["min"][0] = '9'
	cp.Spaces[0].Tabs[0].Root.Children[0].Children[0].Content.Extra["Mod"][1] = 'y'

	if orig.Spaces[0].Name != "ship" || orig.Spaces[0].Tabs[0].Name != "dev" {
		t.Fatal("Space/Tab mutated on original after Clone")
	}
	if orig.Spaces[0].Tabs[0].Root.FocusOrder[0] != "n-col" || *orig.Spaces[0].Tabs[0].Root.Children[0].Size.Weight != 0.6 {
		t.Fatal("FocusOrder or NodeSize mutated on original after Clone")
	}
	if len(orig.Spaces[0].Tabs[0].Root.Children[0].Children) != 2 ||
		orig.Spaces[0].Tabs[0].Root.Children[0].Children[0].Content.Terminal != "t1" {
		t.Fatal("Children or NodeContent mutated on original after Clone")
	}
	if string(orig.Extra["v"]) != `1` || string(orig.Spaces[0].Extra["s"]) != `"a"` ||
		string(orig.Spaces[0].Tabs[0].Extra["t"]) != `true` || string(orig.Spaces[0].Tabs[0].Root.Extra["n"]) != `{}` ||
		string(orig.Spaces[0].Tabs[0].Root.Children[0].Size.Extra["min"]) != `5` ||
		string(orig.Spaces[0].Tabs[0].Root.Children[0].Children[0].Content.Extra["Mod"]) != `"x"` {
		t.Fatal("Extra raw JSON bytes mutated on original after Clone")
	}
}

func TestFindTerminal(t *testing.T) {
	t.Parallel()

	doc := sampleLayoutDoc()
	sp, tb, node := doc.FindTerminal("t4")
	if sp == nil || sp.ID != "sp-1" || tb == nil || tb.ID != "tb-1" || node == nil || node.ID != "n-b4" {
		t.Fatalf("FindTerminal(t4) = (%v, %v, %v)", sp, tb, node)
	}
	for _, missing := range []string{"missing", ""} {
		if s2, t2, n2 := doc.FindTerminal(missing); s2 != nil || t2 != nil || n2 != nil {
			t.Fatalf("FindTerminal(%q) must return nil, nil, nil", missing)
		}
	}
}

func TestFindByID(t *testing.T) {
	t.Parallel()

	root := sampleLayoutDoc().Spaces[0].Tabs[0].Root
	if got := root.FindByID("n-b2"); got == nil || got.Content == nil || got.Content.Terminal != "t2" {
		t.Fatalf("FindByID(n-b2) = %+v", got)
	}
	for _, missing := range []string{"nope", ""} {
		if root.FindByID(missing) != nil {
			t.Fatalf("FindByID(%q) must return nil", missing)
		}
	}
	var nilNode *ship.Node
	if nilNode.FindByID("n-b2") != nil {
		t.Fatal("nil Node.FindByID must return nil")
	}
}

func TestRect(t *testing.T) {
	t.Parallel()

	r := ship.Rect{X: 10, Y: 5, W: 20, H: 10}
	if r.Empty() {
		t.Fatal("positive Rect must not be Empty")
	}
	if !r.Contains(10, 5) || !r.Contains(29, 14) {
		t.Fatal("Rect.Contains should include inclusive min and max-1 coordinates")
	}
	if r.Contains(9, 5) || r.Contains(30, 5) || r.Contains(10, 4) || r.Contains(10, 15) {
		t.Fatal("Rect.Contains should exclude out-of-bounds edges")
	}
	for _, empty := range []ship.Rect{{W: 0, H: 10}, {W: 10, H: 0}, {W: -1, H: 5}} {
		if !empty.Empty() || empty.Contains(0, 0) {
			t.Fatalf("non-positive rect %+v must be Empty and contain nothing", empty)
		}
	}
}

func TestDefaultConfigAndClone(t *testing.T) {
	t.Parallel()

	cfg := ship.DefaultConfig()
	if cfg.PrefixKey != "ctrl+b" || cfg.Theme != "default" || cfg.SidebarWidth != 28 || cfg.ScrollbackLines != 10000 {
		t.Fatalf("unexpected DefaultConfig: %+v", cfg)
	}
	cfg.Keybinds = []ship.Keybind{{Key: "c", Action: "new-tab", Args: map[string]string{"name": "work"}}}
	cp := cfg.Clone()
	cp.Keybinds[0].Args["name"] = "other"
	if cfg.Keybinds[0].Args["name"] != "work" {
		t.Fatal("Config.Clone() did not isolate Keybind.Args map")
	}
}

func TestSpacePinnedJSONRoundTripAndClone(t *testing.T) {
	raw := []byte(`{"id":"sp-p","name":"pinned","folder":"/tmp","pinned":true,"tabs":[],"vendor":"ok"}`)
	var sp ship.Space
	if err := json.Unmarshal(raw, &sp); err != nil {
		t.Fatalf("Unmarshal Space: %v", err)
	}
	if !sp.Pinned {
		t.Fatal("expected Pinned=true after Unmarshal")
	}
	if _, leaked := sp.Extra["pinned"]; leaked {
		t.Fatal("pinned leaked into Space.Extra")
	}
	cp := sp.Clone()
	if !cp.Pinned {
		t.Fatal("Space.Clone did not preserve Pinned=true")
	}
	out, err := json.Marshal(cp)
	if err != nil {
		t.Fatalf("Marshal pinned Space: %v", err)
	}
	if !strings.Contains(string(out), `"pinned":true`) || !strings.Contains(string(out), `"vendor":"ok"`) {
		t.Fatalf("unexpected pinned Space JSON: %s", out)
	}

	cp.Pinned = false
	outFalse, err := json.Marshal(cp)
	if err != nil {
		t.Fatalf("Marshal unpinned Space: %v", err)
	}
	if strings.Contains(string(outFalse), `"pinned":`) {
		t.Fatalf("expected omitempty for Pinned=false, got: %s", outFalse)
	}
}
