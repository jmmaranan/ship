# 002: i3 N-ary Container Tree, Cell Solver & Session Reducer (`package ship`)

## Objective

Implement the pure layout tree engine (`tree.go`), gap-free terminal cell geometry solver (`solve.go`), and in-memory multi-machine session reducer (`session.go`) in root `package ship` with **zero external dependencies** (Go standard library only) and every file `<= 800` LOC.

This specification builds directly on the data structures established in **[001-core-domain/spec.md](../001-core-domain/spec.md)** and follows the dependency rules in **[project-layout.md](../project-layout.md)**.

---

## Scope & Files to Create

```text
/home/jmmaranan/workspace/ship/
├── tree.go              (FocusOrder MRU, NodeStack.Active sync, FixWeights, EqualizeWeights, Flatten)
├── tree_ops.go          (InsertOrWrapSplit, StackNode, UnstackNode, RemoveNode, SwapNodes, ResizeAdjacent/Px, Navigate, CycleStack)
├── solve.go             (read-only fixed-Px-first cumulative-rounding SolveRects -> []TilePlacement, []SplitDivider)
├── session.go           (pure Session store, crypto/rand IDs, Machine rename/forget, hc ApplyEvent reducer)
├── session_sync.go      (CAS in-flight/AbortSave/ApplyRemoteDoc/ForceApplyRemoteDoc, orphan adoption, PendingLabelSyncs)
├── session_ops.go       (Session read views and workspace/tab/pane/resize reducer commands)
├── session_split.go     (SplitSpec, targeted SplitTarget/StackTarget with anchor fallback & pre-adoption relocation)
├── session_focus.go     (ActiveCursor, SelectSpace/Tab, FocusNode/Terminal/Dir, CycleFocusedStack, zoom)
├── tree_test.go         (unit tests for split/wrap/stack/remove/resize/flatten/navigate/Active invariants)
├── solve_test.go        (120x40 exact cell-sum property tests, zoom, stacks, fixed-Px-first & tight viewports)
├── session_test.go      (event sequence reduction, missed []DocNotice, machine rename/forget, zoom-follows-focus)
└── session_sync_test.go (crypto/rand IDs, duplicate-mount & dismissed guards, CAS races, orphan space/tab creation)
```

### How Subpackages Interact with These Root Files

- **`tree.go`:** Invoked by `session.go` (and directly testable in isolation) to split, stack, unstack, move, swap, close, resize, flatten, and navigate `ship.Node` hierarchies without touching terminal I/O or JSON persistence.
- **`solve.go`:** Called every frame by `tui/` (`SolveRects`) to project the active `Tab.Root` onto the pane viewport `ship.Rect`. `tui/` blits each returned `TilePlacement` (`uv.Window` + optional stack tab strip) and registers each `SplitDivider.Rect` in the immediate-mode `HitMap` for mouse drag-resizing; `vt/` uses the inner content dimensions of each `TilePlacement.Rect` to size `PaneVT`.
- **`session.go` & `session_ops.go`:** Owned exclusively on `tui/`'s single-writer event loop (never mutated directly by background goroutines). `tui/` feeds `EventStream` notifications (`ApplyInitial`, `ApplyEvent`), `DocGet` snapshots (`ApplyRemoteDoc`), and keyboard/mouse/CLI commands (`Controller.Execute`) into `*ship.Session`, then dispatches `CoreClient.DocSet` for dirty `LayoutDoc` snapshots and `CoreClient.SetLabels` for `PendingLabelSyncs()`.

---

## 1. Pure i3 Container Tree Operations (`tree.go`)

`ship.Node` models an N-ary i3 container tree (`NodeRow`, `NodeColumn`, `NodeStack`, and leaf `NodeBlock`) matching `herdr-app`'s JSON schema.

### Core Structural Invariants

1. **Non-terminal `herdr-app` leaf blocks survive untouched:** A `NodeBlock` with `Content != nil && Content.Terminal == ""` and `len(Content.Extra) > 0` (e.g. `herdr-app` `Mod`, `Agent`, or `Context` blocks) is a valid leaf and MUST NOT be stripped by `Flatten()`.
2. **Container flattening rules (i3 `tree_flatten`):**
   - Empty interior containers (`Type != NodeBlock && len(Children) == 0`) are removed.
   - **Never unwrap top-level `Tab.Root`:** When `Flatten(root)` runs on a `Tab.Root` (`NodeRow` or `NodeColumn`), keep the root split container even with 1 child (matching `herdr-app`). Return `nil` only when 0 children remain so callers close the empty tab.
   - Single-child interior `NodeRow` and `NodeColumn` containers unwrap **only when `len(wrapper.Extra) == 0 && wrapper.Title == "" && wrapper.Content.IsZero()`**, promoting their sole child while merging `only.Size.Extra` over `wrapper.Size.Extra`.
   - **Single-child `NodeStack` containers are preserved** (only `0`-child stacks are removed) so toggling a single pane into stack mode persists visibly until unstacked or closed.
   - Redundant same-axis interior split wrappers splice inline with `grandchildWeight = childShare * wrapperShare` only when `canUnwrapWrapper(wrapper) && !isFixedPxChild(wrapper)`.
3. **Fixed-`Px` siblings preserved by `FixWeights`:** `FixWeights` skips fixed-`Px` siblings (`Size.Px != nil && *Size.Px > 0`) completely, leaving their `Px` untouched, and normalizes only the remaining non-`Px` siblings so their `Weight`s sum to `1.0`. `ResizeAdjacentPx` adjusts pixel sizes directly when either neighbor uses `Px`.

### Ephemeral MRU `FocusOrder` & Reload Carry-Over

- `(n *Node) SyncFocusOrder()` — On `NodeBlock` or empty containers, clears `FocusOrder = nil` and `Active = ""`. On `NodeStack`, seeds `FocusOrder` from `n.Active` when `FocusOrder` is empty, deduplicates, drops missing IDs, appends remaining children in spatial order, and keeps `n.Active = n.FocusOrder[0]`.
- `(n *Node) ActiveChild() *Node` — Scans all IDs in `n.FocusOrder` in MRU order and returns the first matching child in `n.Children` (checking `n.Active` on `NodeStack`), falling back to the first non-nil child only if none match.
- `(n *Node) DescendFocus() *Node` — Follows `ActiveChild()` recursively until reaching a `NodeBlock` leaf (or `nil`).
- `(root *Node) RecordFocus(targetID string) bool` — Locates the ancestor path `[root, ..., parent, target]`; at each ancestor container, calls `SyncFocusOrder()` and moves the path child ID to `FocusOrder[0]`. Returns `false` if `targetID` is not found.
- `CarryFocusOrder(dst, prev *Node)` — Indexes every interior container's `FocusOrder` in `prev` by `Node.ID`, copies matching `FocusOrder` slices onto `dst`, and calls `SyncFocusOrder()` across `dst`. Used when reloading a `LayoutDoc` from JSON (`FocusOrder` is `json:"-"`).

### Tree Mutation & Navigation Signatures

```go
// FixWeights normalizes non-Px children weights to sum to 1.0 (i3 con_fix_percent).
// Fixed-Px siblings (Size.Px != nil && *Size.Px > 0) are left completely untouched.
// Unweighted siblings receive 1/M while existing positive weights scale to (M-k)/M,
// preserving Size.Extra on every node.
func FixWeights(children []*Node)

// EqualizeWeights assigns equal 1/M WeightSize to non-Px direct children of scopeID
// (or recursively across all split containers under root when scopeID == ""), leaving
// fixed-Px siblings untouched.
func EqualizeWeights(root *Node, scopeID string) bool

// InsertOrWrapSplit splits targetID along axis (NodeRow or NodeColumn) by inserting newLeaf
// immediately after targetID (i3 tree_split):
//   - If targetID's parent already has Type == axis (and len(parent.Extra) == 0), newLeaf is
//     inserted into parent.Children at targetIdx+1 with nil Size, followed by FixWeights.
//   - Otherwise targetID is replaced in its parent (or as root) by a new wrapper Node with
//     ID = wrapperID, Type = axis, Size = target.Size, and Children = [target, newLeaf]
//     each given WeightSize(0.5).
// Calls RecordFocus(newLeaf.ID) on the resulting root.
func InsertOrWrapSplit(root *Node, targetID string, axis NodeType, wrapperID string, newLeaf *Node) (*Node, error)

// StackNode stacks newLeaf onto targetID:
//   - If newLeaf == nil: converts targetID into a 1-child NodeStack{ID: stackID} inheriting
//     target.Size (no-op if targetID is a NodeStack or its parent is already a NodeStack).
//   - If targetID has a contiguous enclosing NodeStack (skipping 1-child wrappers when a
//     contiguous multi-child NodeStack exists, stopping at any non-NodeStack split): inserts
//     newLeaf after the direct child of that stack along path and calls RecordFocus(newLeaf.ID).
//   - Otherwise replaces targetID with NodeStack{ID: stackID, Size: target.Size,
//     Children: [target, newLeaf]} and calls RecordFocus(newLeaf.ID).
func StackNode(root *Node, targetID, stackID string, newLeaf *Node) (*Node, error)

// UnstackNode converts the nearest effective enclosing NodeStack of targetID (or targetID
// itself if Type == NodeStack) back into tiled panes:
//   - Walks upward past non-NodeStack ancestors until the first NodeStack is found, then
//     skips contiguous 1-child NodeStack wrappers whenever an enclosing multi-child NodeStack
//     exists (falling back to the innermost 1-child wrapper for standalone stack[B]).
//   - Unwraps nested 1-child NodeStack wrappers inside stack.Children when canUnwrapWrapper
//     holds, merging Size.Extra via mergeUnwrappedSize and updating FocusOrder/Active.
//   - If the stack has a split parent (NodeRow or NodeColumn), splices the stack's children
//     into the parent at the stack's position, scaling weights by the stack's share.
//   - If the stack is the tab root, converts its Type to NodeRow and runs FixWeights + Flatten
//     (preserving Flatten's root container invariant).
func UnstackNode(root *Node, targetID string) (*Node, bool)

// RemoveNode removes targetID from root, keeping currentFocusID whenever it remains valid
// in the resulting tree (never stealing focus on background pane closure).
func RemoveNode(root *Node, targetID, currentFocusID string) (newRoot *Node, nextFocusID string, removed bool)

// SwapNodes exchanges the positions of two distinct leaf NodeBlocks idA and idB
// while keeping each slot's Size unchanged and swapping IDs in-place inside parent
// FocusOrder and Active.
func SwapNodes(root *Node, idA, idB string) bool

// ResizeAdjacent shifts deltaWeight from Children[index+1] to Children[index] on a
// split container (clamped to minWeight, default 0.05). Returns false without mutating
// weights when w[i]+w[i+1] <= 2*minWeight or when either neighbor uses fixed Px.
func ResizeAdjacent(parent *Node, index int, deltaWeight, minWeight float64) bool

// ResizeAdjacentPx adjusts pixel sizes directly when at least one neighbor uses fixed Px.
func ResizeAdjacentPx(parent *Node, index int, deltaPx float64) bool

// Flatten normalizes root bottom-up (removing empty interior containers, unwrapping
// single-child row/column wrappers, splicing redundant same-axis splits without Extra,
// and syncing FocusOrder).
func Flatten(root *Node) *Node

// Navigate moves focus cardinally (NavLeft/NavRight on NodeRow; NavUp/NavDown on NodeColumn)
// by climbing from focusedID to the nearest ancestor on that axis with an in-bounds neighbor
// at childIdx±1 and descending neighbor.DescendFocus(). Returns "" if at the boundary.
func Navigate(root *Node, focusedID string, dir NavDir) string

// CycleStack steps delta (+1 next, -1 prev, wrapping modulo non-nil child count) across
// the spatial Children of the nearest enclosing NodeStack with >= 2 non-nil children of
// focusedID, descends DescendFocus(), records focus on root, and returns the newly active
// leaf ID ("" if not inside a multi-child stack).
func CycleStack(root *Node, focusedID string, delta int) string
```

---

## 2. Gap-Free Cell Rectangle Solver (`solve.go`)

`SolveRects` is **strictly read-only** — it never mutates `Node`, `Size`, or `FocusOrder`.

```go
// SolveOptions configures viewport projection for SolveRects.
type SolveOptions struct {
	// Machine qualifies local NodeContent.Terminal IDs as "<machine>/<terminal-id>" when non-empty.
	Machine string
	// ZoomNodeID, when non-empty and matching a node in root, projects only that node's active
	// leaf across the entire viewport with zero SplitDividers.
	ZoomNodeID string
	// DividerCells is the split border thickness in cells (0 defaults to 1; negative clamped to 0).
	DividerCells int
}

// SolveRects projects root onto viewport, returning visible leaf TilePlacements in spatial
// traversal order and 1-cell SplitDividers between adjacent row/column siblings.
func SolveRects(root *Node, viewport Rect, opts SolveOptions) ([]TilePlacement, []SplitDivider)
```

### Exact Cumulative-Rounding Algorithm

For a `NodeRow` (splitting `viewport.W` along X) or `NodeColumn` (splitting `viewport.H` along Y) with `N = len(Children)` (`N >= 1`):

1. **Fixed-`Px`-first sibling allocation (read-only):**
   - Partition `N` children into fixed-`Px` (`Size.Px != nil && *Size.Px > 0`) and weighted siblings.
   - Convert each fixed-`Px` sibling via `pxCells = max(1, int(math.Round(*Px / cellPx)))` (`8.0` for `NodeRow`, `16.0` for `NodeColumn`). If `sum(pxCells) > avail - numWeighted`, scale down proportionally while reserving `>= 1` cell per weighted sibling.
   - Distribute `availWeighted = avail - sum(pxCells)` across weighted siblings using `1`-cell reservation + cumulative rounding (or distribute `avail` proportionally to `*Px` when all siblings are fixed-`Px`).
2. **Divider & tight-viewport clamping:**
   - Let `div = 1` (or `opts.DividerCells` when `> 0`; `0` when `< 0`).
   - If `totalSpan < N + (N-1)*div`, set `div = 0` so narrow terminals drop split divider lines before starving panes.
   - If `totalSpan < N` (extreme resize smaller than child count, e.g. `2` cols for `4` panes), allocate `1` cell each to the first `totalSpan` children and omit children `totalSpan..N-1` (never emitting `Empty()` or out-of-bounds `Rect`s).
3. **Guaranteed `>= 1` cell & exact sum when `avail = totalSpan - (N-1)*div >= N`:**
   - Reserve `1` base cell for each of the `N` children and distribute `rem = avail - N` remaining cells by cumulative fixed-point rounding:
     ```text
     cumW_i     = sum_{j=0..i} w[j]          (with cumW_{N-1} = 1.0)
     extraEnd_i = int(math.Round(cumW_i * float64(rem)))
     size_i     = 1 + (extraEnd_i - extraEnd_{i-1})   (where extraEnd_{-1} = 0)
     ```
   - Because `extraEnd` is monotonically non-decreasing with `extraEnd_{N-1} == rem`, **every child gets `size_i >= 1` AND `sum(size_i) + (N-1)*div == totalSpan` identically** with zero post-hoc clamp overflow.
   - Between `child[i]` and `child[i+1]` (when `div > 0`), emit `SplitDivider{ParentID: n.ID, Index: i, Axis: n.Type, Rect: divRect, SpanCells: avail}`.
4. **`NodeStack` projection:**
   - Collect `members = [c.ID for c in n.Children if c != nil]`.
   - Select `active = n.ActiveChild()`.
   - When `len(members) >= 2`, recurse into `active` using the stack's full `Rect` and replace the propagated context with `StackNodeID = n.ID`, `StackMembers = members`, and `ActiveID = active.ID` so `tui/` can compute the stack header bar bounds as their union rect. When `len(members) <= 1`, preserve the enclosing stack context unchanged (so standalone 1-child stacks carry empty stack metadata and nested 1-child stacks inside a larger `NodeStack` do not shadow the outer stack header). Inactive children produce zero `TilePlacement`s.
5. **Leaf `NodeBlock` output:**
   - Emit `TilePlacement{NodeID: n.ID, TerminalAddr: QualifyAddr(termID, opts.Machine), Rect: rect, StackNodeID: ..., StackMembers: ..., ActiveID: ...}` (where `TerminalAddr` is `""` for non-terminal `herdr-app` blocks).

---

## 3. Pure Session Store & Event Reducer (`session.go`, `session_ops.go`)

`Session` is the single-threaded domain aggregate combining per-machine `LayoutDoc` trees, live `Terminal` and `Machine` indexes, viewer focus/zoom cursors, and pure `hc` event reconciliation. `Session` performs **zero I/O**.

```go
// MachineDoc tracks one machine's LayoutDoc ("" for the local core) and its CAS state.
type MachineDoc struct {
	Machine   string
	MachineID string
	Doc       LayoutDoc
	Version   uint64
	Loaded    bool
	Dirty     bool
}

// LabelSync describes desired herdr.space / herdr.tab / where labels to push via CoreClient.SetLabels.
type LabelSync struct {
	Terminal string            // Qualified "<machine-name>/<terminal-id>" or "<terminal-id>"
	Labels   map[string]string // Only keys whose desired value differs from Terminal.Labels
}

// DocNotice reports an external "doc" event observed on EventStream so tui/ can fetch via DocGet.
type DocNotice struct {
	Machine string
	Name    string
	Version uint64
}

// SessionOptions configures a Session instance.
type SessionOptions struct {
	// DocName selects the layout document key (defaults to DocHerdrApp when empty).
	DocName string
	// IDFunc generates unique IDs with prefix ("sp", "tb", "nd"); defaults to crypto/rand hex IDs.
	IDFunc func(prefix string) string
}

// Session owns the pure in-memory workspace, terminal, and focus state for a ship viewer.
type Session struct { /* unexported fields; mutated strictly on the single-writer loop */ }

func NewSession(opts SessionOptions) *Session
```

### Required `Session` Capabilities

1. **Snapshot & Event Stream Reduction:**
   - `ApplyInitial(seq uint64, terminals []Terminal)` — Replaces the terminal store (storing deep `.Clone()` copies), sets baseline `seq`, and reconciles all loaded `MachineDoc`s.
   - `ApplyMachines(machines []Machine)` / `UpsertMachine(m *Machine)` — Stores peer machines by `m.Name`; if `m.State == ""` (profile-only return from `AddMachine` / `RenameMachine`), preserves previously known live `State`, `Why`, and `SinceMs`.
   - `ApplyEvent(ev *Event) ([]DocNotice, error)` — Applies one `events.subscribe` notification:
     - `"heartbeat"`: no-op.
     - `"missed"`: replaces terminal store with cloned `ev.Terminals`, sets `s.seq = ev.Seq`, reconciles loaded docs without pruning remote layout panes, and returns `[]DocNotice` for `""` (local) and every loaded/connected machine.
     - `"event"`: ignores stale events with `ev.Seq != 0 && ev.Seq <= s.seq`, advances `s.seq = ev.Seq`, and decodes exact `herdr-core` `ev.Data` payloads by `ev.Type`:
       - `"created"`, `"restarted"`: full `Terminal` record (`if t.Address == "" { t.Address = ev.Terminal }`); stores in `s.terminals` and runs orphan adoption if live, non-dismissed, and labeled for a loaded machine doc.
       - `"lost"`: delta `{"reason": *string, "exit_code": *int32, "signal": *int32}` — updates those fields and clears `PID = nil`, `Foreground = nil`.
       - `"keep"`: delta `{"keep": bool}` — updates `t.Keep`.
       - `"finished"`: delta `{"reason": *string, "exit_code": *int32, "signal": *int32, "finished_ms": *uint64}` — sets `State = "finished"`, updates exit metadata, and clears `PID = nil`, `Foreground = nil`.
       - `"removed"`: deletes `s.terminals[ev.Terminal]` and clears `dismissed[ev.Terminal]`; for local terminals (`machine == ""`) immediately prunes matching `NodeBlock` (`Content.Terminal == localID`) from `s.docs[""]` (closing empty tabs, marking `Dirty = true`, and preserving non-terminal `Extra` blocks), whereas for remote machines (`machine != ""`) queues `localID` in `pendingRemotePrunes[machine]` until a fresh machine snapshot confirms `"connected"` with matching `Machine.ID`.
       - `"status"`: delta `{"status": *Status, "status_ms": *uint64, "records": map[string]*Status, "reported": bool}` — preserves existing `t.StatusMs` when `Status != nil && StatusMs == nil`.
       - `"turn"`: delta `{"turn": uint64}` — updates **only** `t.Turn` (never overwrites `t.Status`).
       - `"title"`: delta `{"title": string}`.
       - `"labels"`: delta `{"labels": map[string]string, "record": *Terminal}` — replaces record when `record != nil`, otherwise updates `t.Labels`, and triggers orphan adoption if live and non-dismissed.
       - `"size"`: delta `{"cols": uint16, "rows": uint16}`.
       - `"foreground"`: `*Foreground` (JSON `null` clears `t.Foreground = nil`).
       - `"doc"`: `{"name": string, "version": uint64}`; if `name == s.DocName()` and `version > currentVersion`, returns `[]DocNotice{{Machine: ev.Machine, Name: name, Version: version}}` so `tui/` can reload via `DocGet`.
   - `RenameMachineInSession(oldName, newName string)` / `ForgetMachine(name string)` — safely migrate or drop remote machine state, docs, terminals, zoom/dismissed keys, and active cursor without marking any `LayoutDoc` dirty.
2. **CAS Document Lifecycle & `FocusOrder` Carry-Over:**
   - `ApplyRemoteDoc(machine string, snap DocSnapshot) (applied bool, err error)` — Ignores stale (`md.Loaded && snap.Version <= md.Version`) and defers dirty or in-flight docs (`md.Dirty || md.inFlightGen != 0`). Otherwise unmarshals `snap.Value`, carries over `FocusOrder`, runs `Flatten`, updates `Version`, adopts live non-dismissed orphans, and repairs cursors.
   - `ForceApplyRemoteDoc(machine string, snap DocSnapshot) error` — Authoritative CAS `ErrConflict` recovery: replaces the doc unconditionally, clears `inFlightGen`, carries over `FocusOrder`, runs orphan adoption (setting `Dirty = true` only if adoption mutated the doc), and repairs cursors.
   - `DirtyMachines() []string` — Sorted list of machines (`""` first) with `Loaded && Dirty`.
   - `SnapshotForSave(machine string) (doc LayoutDoc, version, saveGen uint64, ok bool)` — Returns `ok = false` while a save is already in flight (`md.inFlightGen != 0`); otherwise returns a deep `Doc.Clone()`, `Version`, and `saveGen`, marking `inFlightGen = md.gen` and capturing `inFlightTerminals`.
   - `AbortSave(machine string, saveGen uint64) *DocNotice` — Clears `inFlightGen` on non-conflict transport errors while keeping `Dirty == true`, returning a deferred `DocNotice` when clean and a newer remote version arrived.
   - `MarkSaved(machine string, saveGen, newVersion uint64) *DocNotice` — Always advances `Version` and `knownRemoteVersion` when `newVersion >` current, clears `inFlightGen` for `saveGen`, commits `inFlightTerminals` into `remoteTerminals`, clears `Dirty = false` only when `md.gen == saveGen`, and returns a deferred `DocNotice` when clean and a newer remote version arrived. When no deferred `DocNotice` exists and `md.Version >= md.knownRemoteVersion`, retries `adoptOrphansForMachine(machine)` so labelled terminals that arrived between our own `"doc"` event and the `DocSet` reply are not skipped.
   - `knownRemoteVersion` adoption gate — `applyDocEvent` advances `md.knownRemoteVersion` on `"doc"` events matching `s.DocName()`. While `md.knownRemoteVersion > md.Version`, `adoptTerminal` defers adoption so passive viewers do not mount labelled terminals onto a stale layout before the authoritative doc loads.
   - `pendingRemotePrunes` — Remote `"removed"` queues `localID` without mutating `s.docs[machine]` until a fresh `ApplyMachines`/`UpsertMachine` with incoming `State == "connected"` confirms matching `Machine.ID` (`ApplyMachines` forgets absent machines first; any incoming non-empty `State != "connected"` clears queued prunes, and empty-`State` `UpsertMachine` never flushes and clears queued prunes when `0` terminals remain). **Ordering requirement:** `tui/` must issue a fresh `CoreClient.ListMachines` *after* observing a remote `"removed"` event (ignoring any `ListMachines` call started before that event) so `pendingRemotePrunes` flushes deterministically.
   - `inFlightTerminals` & `remoteTerminals` — `SnapshotForSave` captures `inFlightTerminals`; `MarkSaved` commits `inFlightTerminals` into `remoteTerminals` even if newer edits kept `Dirty == true`. Reloading a doc marks externally removed `remoteTerminals` as `dismissed` before orphan adoption.
   - `FlattenTabRoot(root *Node, tabID string) *Node` — Always returns a non-nil split container (converting `nil` or empty nested/stack roots to `&Node{ID: tabID, Type: NodeRow, Children: []*Node{}}`).
   - Local doc load after `ApplyInitial` (`initialApplied`) prunes dead local terminal panes while preserving non-terminal `Extra` blocks, marking `Dirty = true` only when modified.
3. **Orphan Adoption, `dismissed` Guard & Label Intent Computation:**
   - **Adoption:** Live non-dismissed terminals carrying `Labels[LabelSpace]` adopt into loaded `MachineDoc`s seamlessly — creating unknown `Space`s (`Name` from `filepath.Base(EffectiveCwd())` fallback `spaceID`), matching existing `Labels[LabelTab]`, or creating a new `Tab` when `herdr.tab` is empty or unknown.
   - **Duplicate-mount & `dismissed` guards:** Default `IDFunc` uses `crypto/rand` (`4` bytes → `8` hex chars) with doc collision re-roll. Explicit closes (`CloseNode`, `CloseTab`, `DeleteSpace`) mark terminals `dismissed` so they are not re-adopted while alive; explicit mounts clear `dismissed` and reuse any existing mount instead of creating duplicate `NodeBlock`s.
   - **Label diffs:** `PendingLabelSyncs() []LabelSync` returns diffs for `herdr.space`, `herdr.tab`, and `where` (`spaceDisplayName / tabDisplayName`, falling back to `filepath.Base(Folder)` / `sp.ID` and 1-based tab index).
4. **Workspace, Tab, Focus & Layout Commands:**
   - Read accessors returning cloned/safe views: `DocName()`, `Seq()`, `Terminal(addr)`, `Terminals()`, `Machines()`, `Doc(machine)`, `ActiveCursor() (machine, spaceID, tabID, nodeID string)`, `IsZoomed() bool`, `SolveActiveTab(viewport Rect, dividerCells int) ([]TilePlacement, []SplitDivider)`.
   - Mutations (marking the affected `MachineDoc` dirty + bumping its mutation generation):
     - `CreateSpace(machine, name, folder, initialTabName, initialTerminalLocalID string) (spaceID, tabID, nodeID string)`
     - `RenameSpace(machine, spaceID, name string) bool`
     - `SetSpacePinned(machine, spaceID string, pinned bool) bool`
     - `ToggleSpacePinned(machine, spaceID string) (pinned, ok bool)`
     - `DeleteSpace(machine, spaceID string) (terminalAddrs []string, ok bool)`
     - `SelectSpace(machine, spaceID string) bool`
     - `CreateTab(machine, spaceID, name, initialTerminalLocalID string) (tabID, nodeID string, ok bool)`
     - `RenameTab(machine, tabID, name string) bool`
     - `CloseTab(machine, tabID string) (terminalAddrs []string, ok bool)`
     - `SelectTab(machine, spaceID, tabID string) bool`
     - `SplitFocused(axis NodeType, newTerminalLocalID string) (nodeID string, err error)` (delegates to `SplitTarget`)
     - `SplitTarget(spec *SplitSpec) (nodeID string, err error)` — Mounts `spec.NewTerminal` beside `spec.TargetNodeID` (falling back to `spec.AnchorTerminal` when remote reloads regenerate `Tab.ID`/`Node.ID`s) along `spec.Axis`, relocating any misplaced pre-adopted mount.
     - `StackFocused(newTerminalLocalID string) (nodeID string, err error)` (delegates to `StackTarget`)
     - `StackTarget(spec *SplitSpec) (nodeID string, err error)` — Stacks `spec.NewTerminal` onto `spec.TargetNodeID` (with `spec.AnchorTerminal` fallback), relocating any misplaced pre-adopted mount or wrapping the anchor in a 1-child `NodeStack` when `NewTerminal` is empty.
     - `UnstackFocused() bool`
     - `CloseNode(machine, nodeID string) (terminalAddr string, ok bool)`
     - `FocusNode(machine, spaceID, tabID, nodeID string) bool`
     - `FocusTerminal(addr string) bool`
     - `FocusDir(dir NavDir) (nodeID, terminalAddr string, ok bool)`
     - `CycleFocusedStack(delta int) (nodeID, terminalAddr string, ok bool)`
     - `ResizeDivider(machine, tabID, parentID string, index, deltaCells, spanCells int) bool`
     - `EqualizeActiveTab() bool`
     - `ToggleZoom() bool`

---

## Acceptance Criteria & Verification

1. **Package-layout & dependency guardrails (`task layout:check`):**
   - Root `package ship` continues importing **only** the Go standard library.
   - Every `.go` file (`tree.go`, `solve.go`, `session.go`, `tree_test.go`, `solve_test.go`, `session_test.go`, and all `001` files) remains `<= 800` LOC.
2. **Tree & Solver Invariants (`tree_test.go`, `solve_test.go`):**
   - Same-axis splits produce flat N-ary `Children` (`50%` → `33.3%` → `25%`), while perpendicular splits wrap inheriting the target slot's weight.
   - `ResizeAdjacent` adjusts only `Children[i]` and `Children[i+1]`, leaving all other siblings unchanged.
   - `Flatten` removes empty containers, unwraps 1-child `row`/`column`, preserves 1-child `stack` and non-terminal `Extra` `NodeBlock`s, and splices nested same-axis splits only when `len(Extra) == 0`.
   - Randomized property test across 1,000+ generated N-ary trees and viewports verifies `SolveRects` never mutates `Node`, never emits overlapping or out-of-bounds `Rect`s, and sums sibling widths/heights + dividers identically to `viewport` whenever `viewport` fits `N` 1-cell panes.
3. **Session Reducer Invariants (`session_test.go`):**
   - `ApplyRemoteDoc` preserves `FocusOrder` (and active `NodeStack` selection) by `Node.ID` across JSON round-trips.
   - Generation-safe `MarkSaved`: mutating a doc while an async `DocSet` is in flight keeps `Dirty == true` after `MarkSaved` completes.
   - Stale events (`ev.Seq <= s.seq`) after `"missed"` are ignored; `"foreground"` with `null` clears `Foreground`; `UpsertMachine` with empty `State` preserves live connection state; `"removed"` prunes terminal panes without deleting non-terminal `herdr-app` `Extra` blocks.
4. **Full `taskfile.yaml` verification gate passes cleanly:**
   ```sh
   mise exec -- task check
   ```
