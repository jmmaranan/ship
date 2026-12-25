# Implementation Plan — `002-i3-layout-tree` (i3 Tree, Cell Solver & Session Reducer)

## Goal

Implement the pure i3-style N-ary container tree operations (`tree.go`), read-only cumulative-rounding terminal cell solver (`solve.go`), and in-memory multi-machine session reducer (`session.go`, `session_ops.go`) in root `package ship` per [spec.md](file:///home/jmmaranan/workspace/ship/specs/002-i3-layout-tree/spec.md) ([tree diagram](file:///home/jmmaranan/workspace/ship/specs/002-i3-layout-tree/diagram.html), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md)).

> [!IMPORTANT]
> Root `package ship` must continue importing **only the Go standard library** (enforced by `task layout:check`) with every `.go` file `<= 800` LOC. `SolveRects` must remain strictly read-only (`*Node` never mutated during frame projection), non-terminal `herdr-app` `Extra` leaf blocks must survive `Flatten` / `SolveRects` / `"removed"` pruning untouched, and **no Git commit** will be created until peer reviewer `t9v` signs off LGTM and the Commander gives the thumbs-up.

---

## File & Dependency Topology

```mermaid
flowchart LR
  subgraph Existing["001 Core Domain (package ship)"]
    LAY["layout.go (507 LOC)"]
    TERM["terminal.go (385 LOC)"]
    SVC["service.go (231 LOC)"]
    ERR["error.go (146 LOC)"]
  end

  subgraph NewProd["002 Production Files (package ship)"]
    TREE["tree.go (~370 LOC)"]
    SOLVE["solve.go (~200 LOC)"]
    SESS["session.go (~360 LOC)"]
    OPS["session_ops.go (~260 LOC)"]
  end

  subgraph NewTests["002 Test Suites (package ship_test)"]
    TT["tree_test.go (~380 LOC)"]
    ST["solve_test.go (~290 LOC)"]
    SST["session_test.go (~520 LOC)"]
  end

  TREE --> LAY
  TREE --> ERR
  SOLVE --> LAY
  SOLVE --> TREE
  SOLVE --> TERM
  SESS --> TREE
  SESS --> SOLVE
  SESS --> SVC
  OPS --> SESS
  TT --> TREE
  ST --> SOLVE
  SST --> SESS
  SST --> OPS
```

| File | Est. LOC | Responsibility | Allowed Stdlib Imports |
| :--- | ---: | :--- | :--- |
| `layout.go` | 511 | `Doc*` constants, `Node.Active`, lossless `Extra` JSON (value-receiver `MarshalJSON`), `*float64` `NodeSize`, `Find*`, `Clone` | `encoding/json`, `slices` |
| `tree.go` | 557 | `FocusOrder`/`Active` MRU, fixed-`Px`-preserving `FixWeights`/`EqualizeWeights`, `Flatten` (in-place wrapper ID replacement, pre-splice ratios), non-nil `FlattenTabRoot(root, tabID)` | `encoding/json`, `slices` |
| `tree_ops.go` | 465 | `InsertOrWrapSplit`, `StackNode`, `UnstackNode`, background-safe `RemoveNode`, in-place `SwapNodes`, `ResizeAdjacent` (scaled `effMin`), `ResizeAdjacentPx`, `Navigate`, `CycleStack` | `math`, `slices` |
| `solve.go` | 340 | Read-only fixed-`Px`-first `SolveOptions` & `SolveRects` (1-cell reservation + cumulative rounding, `ZoomNodeID`, `NodeStack` context, narrow clamps) | `math`, `slices` |
| `session.go` | 715 | `MachineDoc` (`MachineID`, `inFlightGen`, `inFlightTerminals`, `deferredVersion`, `remoteTerminals`), `crypto/rand` IDs, `ApplyMachines` forgetting absent hosts, raw-`State`-gated prune flush, 12-type `ApplyEvent` | `crypto/rand`, `encoding/hex`, `encoding/json`, `maps`, `strings` |
| `session_sync.go` | 605 | `ApplyRemoteDoc` (defer dirty/in-flight), `ForceApplyRemoteDoc`, single in-flight `SnapshotForSave`, `AbortSave`/`MarkSaved` (`inFlightTerminals` + `*DocNotice`), `initialApplied` dead-local prune, orphan adoption, `PendingLabelSyncs` | `encoding/json`, `path/filepath`, `slices`, `sort`, `strconv`, `strings` |
| `session_ops.go` | 557 | Defensive read views, `Tab.Root`=`NodeRow{ID:tabID}`, pre-adopted pane relocation, Space-local `CloseNode`/`CloseTab`/`DeleteSpace`, exact `ResizeDivider` | `slices` |
| `session_focus.go` | 265 | `ActiveCursor`, `IsZoomed`, `SelectSpace`, `SelectTab`, `selectNeighborAfterTabClose`, atomic `FocusNode`, `FocusTerminal`, `FocusDir`, `CycleFocusedStack`, `ToggleZoom`, space-first `repairActiveCursor` | — |
| `tree_test.go` | 491 | Splits, fixed-`Px` `FixWeights`/`EqualizeWeights`, `Tab.Root`/non-nil `FlattenTabRoot`, pre-splice ratios, `ResizeAdjacentPx`, 20-pane `effMin`, background `RemoveNode`, cross-parent `SwapNodes` | `encoding/json`, `math`, `reflect`, `testing` |
| `solve_test.go` | 284 | `120×40` (`71+1+48`, `19+1+9+1+10`), `ZoomNodeID`, nested stacks, fixed-`Px`-first & tight viewports, 2,000-iter unconditional full-area property test | `fmt`, `math/rand/v2`, `reflect`, `testing` |
| `session_test.go` | 298 | 12 event deltas, `turn`/`status` hygiene, `missed` `[]DocNotice`, queued remote `removed` + `Machine.ID` rename/replace, neighbor-local `CloseTab`, `ResizeDivider` with `Px` | `encoding/json`, `testing` |
| `session_sync_test.go` | 543 | `Q1`/`Q2`/`Q6`/`Q7`/`Q8`, `TestMin`, 100×100 session stress invariants, `crypto/rand` IDs, collision re-roll, single in-flight save + deferred `DocNotice`, `remoteTerminals`, orphan creation | `encoding/json`, `fmt`, `math/rand/v2`, `strings`, `testing` |

---

## Implementation Steps

### Step 1 — Implement MRU `FocusOrder`, Weight Normalization & `Flatten` (`tree.go` Part A)
- **`FocusOrder` helpers:**
  - `(n *Node) SyncFocusOrder()`: Sets `FocusOrder = nil` on `NodeBlock`; on containers, deduplicates `FocusOrder`, drops IDs absent from `n.Children`, and appends missing `child.ID`s in spatial `n.Children` order.
  - `(n *Node) ActiveChild() *Node` & `(n *Node) DescendFocus() *Node`.
  - `(root *Node) RecordFocus(targetID string) bool`: Finds path `[root, ..., target]`, syncs each ancestor container's `FocusOrder`, and promotes the path child ID to index `0`.
  - `CarryFocusOrder(dst, prev *Node)`: Indexes container `FocusOrder` slices in `prev` by `Node.ID`, copies matching orders onto `dst`, and runs `SyncFocusOrder()` recursively across `dst`.
- **Weight helpers:**
  - `FixWeights(children []*Node)` (i3 `con_fix_percent`): Counts `k` unweighted children (`Size == nil`, or both `Weight == nil && Px == nil`, or `Weight != nil && *Weight <= 0`, or `Px != nil && *Px <= 0`), scales existing positive shares to `(N-k)/N`, assigns each newcomer `1/N`, and writes normalized weights while clearing `Px = nil` and preserving `Size.Extra` so `NodeSize.Validate()` always holds.
  - `EqualizeWeights(root *Node, scopeID string) bool`: Sets equal `1/N` weights on direct children of `scopeID` (or all split containers under `root` when `scopeID == ""`).
- **`Flatten(root *Node) *Node` (i3 `tree_flatten`):**
  - Bottom-up post-order pass:
    1. Recursively flatten children; drop `nil` children and empty interior containers (`Type != NodeBlock && len(Children) == 0`), preserving all `NodeBlock` leaves (including non-terminal `herdr-app` `Extra` blocks).
    2. On `NodeRow` / `NodeColumn`: splice any child with `child.Type == n.Type && len(child.Extra) == 0` inline, scaling grandchild weights by the child's effective share and merging `FocusOrder`.
    3. If children changed, run `FixWeights(n.Children)` and `n.SyncFocusOrder()`.
    4. If `(n.Type == NodeRow || n.Type == NodeColumn) && len(n.Children) == 1`: promote `only := n.Children[0]` with `n.Size` cloned onto `only.Size` (preserving 1-child `NodeStack` containers intact).

### Step 2 — Implement Split, Stack, Remove, Swap, Resize & Navigation (`tree.go` Part B)
- `InsertOrWrapSplit(root *Node, targetID string, axis NodeType, wrapperID string, newLeaf *Node) (*Node, error)`:
  - Validates `axis == NodeRow || axis == NodeColumn`, non-nil `newLeaf`, and valid `targetID` (returning `*Error{Kind: ErrInvalid}` / `ErrNotFound` otherwise).
  - If `target`'s parent already has `parent.Type == axis && len(parent.Extra) == 0`, inserts `newLeaf` (`Size = nil`) at `targetIdx + 1` and runs `FixWeights(parent.Children)`.
  - Otherwise replaces `target` in its parent (or as `root`) with `&Node{ID: wrapperID, Type: axis, Size: cloneNodeSize(target.Size), Children: []*Node{target, newLeaf}}`, sets `WeightSize(0.5)` on both children (preserving any `Size.Extra` on `target`), and records focus on `newLeaf.ID`.
- `StackNode(root *Node, targetID, stackID string, newLeaf *Node) (*Node, error)` & `UnstackNode(root *Node, targetID string) (*Node, bool)`.
- `RemoveNode(root *Node, targetID string) (newRoot *Node, nextFocusID string, removed bool)`:
  - Removes `targetID`, picks `nextFocusID` from the parent's remaining `FocusOrder` (`DescendFocus()`), runs `FixWeights` on surviving siblings, normalizes via `Flatten`, and re-records `nextFocusID` on `newRoot`.
- `SwapNodes(root *Node, idA, idB string) bool`: Swaps leaf positions in their parent `Children` slices while keeping each slot's `Size` intact and syncing parent `FocusOrder`.
- `ResizeAdjacent(parent *Node, index int, deltaWeight, minWeight float64) bool`: Normalizes sibling weights if needed, clamps `deltaWeight` so both `Children[index]` and `Children[index+1]` stay `>= minWeight` (`0.05` default), and updates only those two neighbors.
- `Navigate(root *Node, focusedID string, dir NavDir) string` & `CycleStack(root *Node, focusedID string, delta int) string`.

### Step 3 — Implement Read-Only `SolveRects` (`solve.go`)
- Implement `SolveOptions` and `SolveRects(root *Node, viewport Rect, opts SolveOptions) ([]TilePlacement, []SplitDivider)`:
  - Return `nil, nil` when `root == nil || viewport.Empty()`.
  - Handle `opts.ZoomNodeID`: locate target node, descend via `DescendFocus()` if interior container, and emit a single `TilePlacement` covering `viewport` with `nil` dividers.
  - Derive read-only effective weights `effectiveWeights(children []*Node, totalSpan int, isRow bool) []float64` handling `Weight`, `Px` (proportional when all-`Px`, nominal `8px`/`16px` cell conversion when mixed), and unweighted `1/N` newcomers without mutating any `Node`.
  - Apply divider collapse (`if totalSpan < n + (n-1)*div { div = 0 }`), extreme tiny-viewport clamp (`totalSpan < n` → `1` cell to first `totalSpan` children), and 1-cell reservation + cumulative fixed-point rounding (`rem = avail - n`, `extraEnd_i = int(math.Round(cumW_i * float64(rem)))`, `size_i = 1 + extraEnd_i - extraEnd_{i-1}`).
  - Project `NodeStack` via `ActiveChild()` (`FocusOrder[0]`), propagating `StackNodeID`, spatial `StackMembers`, and `ActiveID` to visible descendant `TilePlacement`(s) while skipping inactive stack children.
  - Qualify `NodeBlock` `Content.Terminal` via `QualifyAddr(termID, opts.Machine)` (`""` when `termID == ""`).

### Step 4 — Implement `Session` Store, Event Reducer & CAS Lifecycle (`session.go`)
- Define `MachineDoc` (with internal `gen uint64` mutation counter), `LabelSync`, `DocNotice`, `SessionOptions`, and `Session` (keeping all mutable maps unexported; pointer parameters `ev *Event` and `m *Machine` to avoid `gocritic` `hugeParam` copies).
- Implement `ApplyInitial`, `ApplyMachines`, and `UpsertMachine(m *Machine)` (preserving known `State`, `Why`, and `SinceMs` when `m.State == ""`).
- Implement `ApplyEvent(ev *Event) (*DocNotice, error)` decomposed into small per-type helpers (`gocyclo <= 15`, `gocognit <= 20`):
  - Monotonic `ev.Seq` guard (`ev.Seq != 0 && ev.Seq <= s.seq` ignored on `"event"`; `"missed"` resets `s.seq = ev.Seq` and replaces `s.terminals`).
  - Exact `herdr-core` `ev.Data` decoding for `"created"`/`"restarted"` (full `Terminal`), `"lost"` (`reason`/`exit_code`/`signal` + nil `PID`/`Foreground`), `"keep"` (`keep`), `"finished"` (`State = "finished"`, `reason`/`exit_code`/`signal`/`finished_ms` + nil `PID`/`Foreground`), `"removed"` (deletes terminal + prunes matching terminal `NodeBlock`s while preserving non-terminal `Extra` blocks), `"status"`, `"turn"`, `"title"`, `"labels"` (`labels` + optional `record` + orphan adoption), `"size"`, `"foreground"` (`*Foreground`, `null` clears), and `"doc"` (`{name, version}` → `*DocNotice`).
- Implement `ApplyRemoteDoc(machine string, snap DocSnapshot) error` (`CarryFocusOrder` from previous `md.Doc`, `Flatten` per tab, orphan adoption, cursor repair), `DirtyMachines()`, `SnapshotForSave(machine string) (LayoutDoc, uint64, uint64, bool)`, `MarkSaved(machine string, saveGen, newVersion uint64)`, and `PendingLabelSyncs() []LabelSync`.

### Step 5 — Implement High-Level Session Views & Commands (`session_ops.go`)
- Implement defensive read accessors (`DocName`, `Seq`, `Terminal`, `Terminals`, `Machines`, `Doc`, `ActiveCursor`, `IsZoomed`, `SolveActiveTab`).
- Implement workspace, tab, pane, focus, resize, equalize, and zoom commands (`CreateSpace`, `RenameSpace`, `DeleteSpace`, `SelectSpace`, `CreateTab`, `RenameTab`, `CloseTab`, `SelectTab`, `SplitFocused`, `StackFocused`, `UnstackFocused`, `CloseNode`, `FocusNode`, `FocusTerminal`, `FocusDir`, `CycleFocusedStack`, `ResizeDivider`, `EqualizeActiveTab`, `ToggleZoom`), clearing tab zoom automatically when the zoomed pane closes or splits and advancing `md.gen` + `md.Dirty = true` on every layout mutation.

### Step 6 — Write Unit & Property Tests (`tree_test.go`, `solve_test.go`, `session_test.go`)
- **`tree_test.go`:** Table-driven tests covering N-ary same-axis splits (`1/2`, `1/3`, `1/4`), perpendicular wrapping, 1-child `NodeStack` retention vs 1-child `NodeRow`/`NodeColumn` unwrapping, `Extra` preservation on wrappers and non-terminal blocks, `StackNode`/`UnstackNode`, `RemoveNode` MRU focus fallback, `SwapNodes`, `ResizeAdjacent` neighbor isolation, `Navigate`, `CycleStack`, and `CarryFocusOrder`.
- **`solve_test.go`:**
  - Deterministic unit tests matching the `120×40` schematic (`71 + 1 + 48 = 120`, `19 + 1 + 9 + 1 + 10 = 40`), `ZoomNodeID`, `NodeStack` active/hidden projection, nested splits inside stacks, fixed-`Px`-first and `Px`-only trees, and tiny viewports (`1×1`, `2×2` for 5 panes).
  - 2,000-iteration seeded `math/rand/v2` property test generating random N-ary trees and viewports and asserting: (1) input `*Node` is byte-for-byte unchanged after `SolveRects`, (2) no two emitted `TilePlacement.Rect`s or `SplitDivider.Rect`s overlap or exceed `viewport`, and (3) total area of visible tiles + dividers equals `viewport.W * viewport.H` whenever `viewport` accommodates `1` cell per visible sibling + divider.
- **`session_test.go`:** End-to-end reducer tests covering `ApplyInitial`, all 12 `Event.Type` payloads, stale `Seq` rejection after `"missed"`, `"foreground": null`, `"removed"` preserving non-terminal `Extra` blocks, `UpsertMachine` empty-`State` preservation, `ApplyRemoteDoc` `FocusOrder` carry-over, `saveGen` mid-flight mutation safety, labeled orphan adoption, `PendingLabelSyncs`, and workspace/tab/pane/focus/zoom operations.

### Step 7 (Optional / Deviation Sync) — Reconcile Specs & Design Diagrams
- Sync [spec.md](file:///home/jmmaranan/workspace/ship/specs/002-i3-layout-tree/spec.md), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md), `plans/002-i3-layout-tree/plan.md`, and [diagram.html](file:///home/jmmaranan/workspace/ship/specs/002-i3-layout-tree/diagram.html) if any signature or invariant is refined during implementation or peer review (re-verifying any touched `.html` via `self_check.py` + `verify_geometry.py`).

---

## Verification Gate

All checks run via `taskfile.yaml` (`fmt:check`, `layout:check`, `vet`, `lint`, `sec`, `test`, `build:cross`) and must exit `0`:

```sh
mise exec -- task check
```
