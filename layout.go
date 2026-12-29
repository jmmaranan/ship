package ship

import (
	"encoding/json"
	"slices"
)

// Document names stored in herdr-core via doc.get / doc.set (scoped per machine via on).
const (
	// DocHerdrApp is the shared workspace/tab/pane layout document used by herdr-app.
	DocHerdrApp = "herdr-app"
	// DocShipLayout is an isolated fallback layout document using the same JSON schema.
	DocShipLayout = "ship-layout"
)

// NodeType identifies the structural role of a layout tree node.
type NodeType string

// Layout tree node types aligned with herdr-app and i3 container layouts.
const (
	NodeRow    NodeType = "row"
	NodeColumn NodeType = "column"
	NodeStack  NodeType = "stack"
	NodeBlock  NodeType = "block"
)

// NavDir represents a cardinal direction for focus and pane navigation.
type NavDir uint8

// Cardinal navigation directions.
const (
	NavLeft NavDir = iota
	NavDown
	NavUp
	NavRight
)

var (
	layoutDocKnownKeys   = map[string]struct{}{"spaces": {}}
	spaceKnownKeys       = map[string]struct{}{"id": {}, "name": {}, "folder": {}, "pinned": {}, "tabs": {}}
	tabKnownKeys         = map[string]struct{}{"id": {}, "name": {}, "root": {}}
	nodeSizeKnownKeys    = map[string]struct{}{"weight": {}, "px": {}}
	nodeContentKnownKeys = map[string]struct{}{"terminal": {}}
	nodeKnownKeys        = map[string]struct{}{
		"id": {}, "type": {}, "title": {}, "active": {}, "size": {}, "content": {}, "children": {},
	}
)

// LayoutDoc is the herdr-app-compatible workspace layout document.
// Extra preserves unknown JSON keys across decode/encode round-trips.
type LayoutDoc struct {
	Spaces []Space                    `json:"spaces"`
	Extra  map[string]json.RawMessage `json:"-"`
}

// MarshalJSON always emits "spaces":[] for nil Spaces and preserves Extra keys.
func (d LayoutDoc) MarshalJSON() ([]byte, error) {
	type alias LayoutDoc
	cp := alias(d)
	if cp.Spaces == nil {
		cp.Spaces = []Space{}
	}
	return marshalWithExtra(cp, d.Extra)
}

// UnmarshalJSON decodes LayoutDoc (including JSON null as an empty document)
// while preserving unknown keys in Extra.
func (d *LayoutDoc) UnmarshalJSON(data []byte) error {
	type alias LayoutDoc
	*d = LayoutDoc{}
	extra, err := unmarshalWithExtra(data, layoutDocKnownKeys, (*alias)(d))
	d.Extra = extra
	return err
}

// Space represents a workspace containing ordered tabs.
// Extra preserves unknown JSON keys across decode/encode round-trips.
type Space struct {
	ID     string                     `json:"id"`
	Name   string                     `json:"name"`
	Folder string                     `json:"folder"`
	Pinned bool                       `json:"pinned,omitempty"`
	Tabs   []Tab                      `json:"tabs"`
	Extra  map[string]json.RawMessage `json:"-"`
}

// MarshalJSON always emits "tabs":[] for nil Tabs and preserves Extra keys.
//
//nolint:gocritic // hugeParam: value receiver required so encoding/json invokes MarshalJSON on non-addressable values
func (s Space) MarshalJSON() ([]byte, error) {
	type alias Space
	cp := alias(s)
	if cp.Tabs == nil {
		cp.Tabs = []Tab{}
	}
	return marshalWithExtra(cp, s.Extra)
}

// UnmarshalJSON decodes Space while preserving unknown keys in Extra.
func (s *Space) UnmarshalJSON(data []byte) error {
	type alias Space
	*s = Space{}
	extra, err := unmarshalWithExtra(data, spaceKnownKeys, (*alias)(s))
	s.Extra = extra
	return err
}

// Tab represents a single tab owning a root layout container node.
// Extra preserves unknown JSON keys across decode/encode round-trips.
type Tab struct {
	ID    string                     `json:"id"`
	Name  string                     `json:"name"`
	Root  *Node                      `json:"root"`
	Extra map[string]json.RawMessage `json:"-"`
}

// MarshalJSON preserves Extra keys on Tab.
func (t Tab) MarshalJSON() ([]byte, error) {
	type alias Tab
	return marshalWithExtra(alias(t), t.Extra)
}

// UnmarshalJSON decodes Tab while preserving unknown keys in Extra.
func (t *Tab) UnmarshalJSON(data []byte) error {
	type alias Tab
	*t = Tab{}
	extra, err := unmarshalWithExtra(data, tabKnownKeys, (*alias)(t))
	t.Extra = extra
	return err
}

// NodeSize holds optional relative weight or fixed pixel sizing for a node.
// Pointer fields distinguish explicit zero values from omitted fields.
// Extra preserves unknown JSON keys (e.g. min/max) across decode/encode round-trips.
type NodeSize struct {
	Weight *float64                   `json:"weight,omitempty"`
	Px     *float64                   `json:"px,omitempty"`
	Extra  map[string]json.RawMessage `json:"-"`
}

// WeightSize constructs a NodeSize with the given relative weight.
func WeightSize(w float64) *NodeSize {
	return &NodeSize{Weight: &w}
}

// PxSize constructs a NodeSize with the given fixed pixel size.
func PxSize(px float64) *NodeSize {
	return &NodeSize{Px: &px}
}

// IsZero reports whether s carries no sizing values or extra keys.
func (s *NodeSize) IsZero() bool {
	return s == nil || (s.Weight == nil && s.Px == nil && len(s.Extra) == 0)
}

// Validate checks that sizing values are non-negative and mutually exclusive.
func (s *NodeSize) Validate() error {
	if s == nil {
		return nil
	}
	if (s.Weight != nil && *s.Weight < 0) || (s.Px != nil && *s.Px < 0) {
		return &Error{
			Kind:    ErrInvalid,
			Op:      "layout.NodeSize.Validate",
			Message: "size values must be non-negative",
		}
	}
	if s.Weight != nil && s.Px != nil {
		return &Error{
			Kind:    ErrInvalid,
			Op:      "layout.NodeSize.Validate",
			Message: "weight and px are mutually exclusive",
		}
	}
	return nil
}

// MarshalJSON validates sizing constraints and preserves Extra keys on NodeSize.
func (s NodeSize) MarshalJSON() ([]byte, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	type alias NodeSize
	return marshalWithExtra(alias(s), s.Extra)
}

// UnmarshalJSON decodes NodeSize while preserving unknown keys in Extra.
func (s *NodeSize) UnmarshalJSON(data []byte) error {
	type alias NodeSize
	*s = NodeSize{}
	extra, err := unmarshalWithExtra(data, nodeSizeKnownKeys, (*alias)(s))
	s.Extra = extra
	return err
}

// NodeContent holds leaf pane payload referencing an unqualified terminal ID.
// Extra preserves non-terminal content variants (e.g. Mod, Agent, Context).
type NodeContent struct {
	Terminal string                     `json:"terminal,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

// IsZero reports whether c carries neither a terminal ID nor extra keys.
func (c *NodeContent) IsZero() bool {
	return c == nil || (c.Terminal == "" && len(c.Extra) == 0)
}

// MarshalJSON preserves Extra keys on NodeContent.
func (c NodeContent) MarshalJSON() ([]byte, error) {
	type alias NodeContent
	return marshalWithExtra(alias(c), c.Extra)
}

// UnmarshalJSON decodes NodeContent while preserving unknown keys in Extra.
func (c *NodeContent) UnmarshalJSON(data []byte) error {
	type alias NodeContent
	*c = NodeContent{}
	extra, err := unmarshalWithExtra(data, nodeContentKnownKeys, (*alias)(c))
	c.Extra = extra
	return err
}

// Node is a unified i3-style container (row/column/stack) or leaf pane (block).
// Active tracks herdr-app's active child ID on NodeStack containers.
// Extra preserves unknown JSON keys (e.g. cloned_from, options, hidden).
type Node struct {
	ID       string       `json:"id"`
	Type     NodeType     `json:"type"`
	Title    string       `json:"title,omitempty"`
	Active   string       `json:"active,omitempty"`
	Size     *NodeSize    `json:"size,omitempty"`
	Content  *NodeContent `json:"content,omitempty"`
	Children []*Node      `json:"children,omitempty"`

	// FocusOrder is viewer-local MRU child ID order (never serialized to herdr-core).
	FocusOrder []string `json:"-"`
	// Extra preserves unknown herdr-app JSON properties across round-trips.
	Extra map[string]json.RawMessage `json:"-"`
}

// MarshalJSON omits zero Size and Content, emits "children":[] for empty containers,
// and preserves Extra keys.
//
//nolint:gocritic // hugeParam: value receiver required so encoding/json invokes MarshalJSON on non-addressable values
func (n Node) MarshalJSON() ([]byte, error) {
	if isContainerNode(n.Type) {
		return marshalContainerNode(&n)
	}
	type alias Node
	cp := alias(n)
	if n.Size.IsZero() {
		cp.Size = nil
	}
	if n.Content.IsZero() {
		cp.Content = nil
	}
	return marshalWithExtra(cp, n.Extra)
}

func isContainerNode(t NodeType) bool {
	return t == NodeRow || t == NodeColumn || t == NodeStack
}

func marshalContainerNode(n *Node) ([]byte, error) {
	size := n.Size
	if size.IsZero() {
		size = nil
	}
	content := n.Content
	if content.IsZero() {
		content = nil
	}
	children := n.Children
	if children == nil {
		children = []*Node{}
	}
	container := struct {
		ID       string       `json:"id"`
		Type     NodeType     `json:"type"`
		Title    string       `json:"title,omitempty"`
		Active   string       `json:"active,omitempty"`
		Size     *NodeSize    `json:"size,omitempty"`
		Content  *NodeContent `json:"content,omitempty"`
		Children []*Node      `json:"children"`
	}{
		ID:       n.ID,
		Type:     n.Type,
		Title:    n.Title,
		Active:   n.Active,
		Size:     size,
		Content:  content,
		Children: children,
	}
	return marshalWithExtra(container, n.Extra)
}

// UnmarshalJSON decodes Node while preserving unknown keys in Extra.
func (n *Node) UnmarshalJSON(data []byte) error {
	type alias Node
	*n = Node{}
	extra, err := unmarshalWithExtra(data, nodeKnownKeys, (*alias)(n))
	n.Extra = extra
	return err
}

// Rect is a cell-coordinate rectangle on the terminal screen.
type Rect struct {
	X, Y, W, H int
}

// Empty reports whether the rectangle has non-positive width or height.
func (r Rect) Empty() bool {
	return r.W <= 0 || r.H <= 0
}

// Contains reports whether cell coordinates (x, y) lie inside the rectangle.
func (r Rect) Contains(x, y int) bool {
	return !r.Empty() && x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// TilePlacement is a solved visible pane or stack rectangle produced by layout solving.
type TilePlacement struct {
	NodeID       string
	TerminalAddr string
	Rect         Rect
	StackNodeID  string
	StackMembers []string
	ActiveID     string
}

// SplitDivider is a solved 1-cell border between adjacent children of a split container.
type SplitDivider struct {
	ParentID  string
	Index     int
	Axis      NodeType
	Rect      Rect
	SpanCells int
}

// FindTerminal performs a depth-first search across all spaces and tabs for the leaf
// NodeBlock whose Content.Terminal matches localID.
// Returned *Space and *Tab pointers alias elements inside d.Spaces / Space.Tabs and are
// invalidated if those slices are appended to or replaced.
func (d LayoutDoc) FindTerminal(localID string) (*Space, *Tab, *Node) {
	if localID == "" {
		return nil, nil, nil
	}
	for i := range d.Spaces {
		sp := &d.Spaces[i]
		for j := range sp.Tabs {
			tb := &sp.Tabs[j]
			if node := tb.Root.findTerminal(localID); node != nil {
				return sp, tb, node
			}
		}
	}
	return nil, nil, nil
}

// FindByID searches the subtree rooted at n for a node with the given ID.
func (n *Node) FindByID(nodeID string) *Node {
	if n == nil || nodeID == "" {
		return nil
	}
	if n.ID == nodeID {
		return n
	}
	for _, child := range n.Children {
		if found := child.FindByID(nodeID); found != nil {
			return found
		}
	}
	return nil
}

func (n *Node) findTerminal(localID string) *Node {
	if n == nil {
		return nil
	}
	if n.Type == NodeBlock && n.Content != nil && n.Content.Terminal == localID {
		return n
	}
	for _, child := range n.Children {
		if found := child.findTerminal(localID); found != nil {
			return found
		}
	}
	return nil
}

// Clone returns a deep copy of the LayoutDoc including Extra maps.
func (d LayoutDoc) Clone() LayoutDoc {
	var spaces []Space
	if d.Spaces != nil {
		spaces = make([]Space, len(d.Spaces))
		for i := range d.Spaces {
			spaces[i] = d.Spaces[i].Clone()
		}
	}
	return LayoutDoc{
		Spaces: spaces,
		Extra:  cloneExtra(d.Extra),
	}
}

// Clone returns a deep copy of the Space including Extra maps.
func (s *Space) Clone() Space {
	if s == nil {
		return Space{}
	}
	cp := *s
	if s.Tabs != nil {
		cp.Tabs = make([]Tab, len(s.Tabs))
		for i := range s.Tabs {
			cp.Tabs[i] = s.Tabs[i].Clone()
		}
	}
	cp.Extra = cloneExtra(s.Extra)
	return cp
}

// Clone returns a deep copy of the Tab including Extra maps.
func (t Tab) Clone() Tab {
	cp := t
	cp.Root = t.Root.Clone()
	cp.Extra = cloneExtra(t.Extra)
	return cp
}

// Clone returns a deep copy of the Node subtree including FocusOrder and Extra maps.
func (n *Node) Clone() *Node {
	if n == nil {
		return nil
	}
	cp := *n
	if n.Size != nil {
		sz := *n.Size
		sz.Weight = clonePtr(n.Size.Weight)
		sz.Px = clonePtr(n.Size.Px)
		sz.Extra = cloneExtra(n.Size.Extra)
		cp.Size = &sz
	}
	if n.Content != nil {
		ct := *n.Content
		ct.Extra = cloneExtra(n.Content.Extra)
		cp.Content = &ct
	}
	if n.Children != nil {
		cp.Children = make([]*Node, len(n.Children))
		for i, child := range n.Children {
			cp.Children[i] = child.Clone()
		}
	}
	cp.FocusOrder = slices.Clone(n.FocusOrder)
	cp.Extra = cloneExtra(n.Extra)
	return &cp
}

func unmarshalWithExtra(data []byte, known map[string]struct{}, dst any) (map[string]json.RawMessage, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return nil, err
	}
	var extra map[string]json.RawMessage
	for k, v := range raw {
		if _, ok := known[k]; ok {
			continue
		}
		if extra == nil {
			extra = make(map[string]json.RawMessage)
		}
		extra[k] = slices.Clone(v)
	}
	return extra, nil
}

func marshalWithExtra(base any, extra map[string]json.RawMessage) ([]byte, error) {
	b, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	if len(extra) == 0 {
		return b, nil
	}
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(b, &merged); err != nil {
		return nil, err
	}
	for k, v := range extra {
		if _, exists := merged[k]; !exists {
			merged[k] = v
		}
	}
	return json.Marshal(merged)
}

func cloneExtra(src map[string]json.RawMessage) map[string]json.RawMessage {
	if src == nil {
		return nil
	}
	dst := make(map[string]json.RawMessage, len(src))
	for k, v := range src {
		dst[k] = slices.Clone(v)
	}
	return dst
}
