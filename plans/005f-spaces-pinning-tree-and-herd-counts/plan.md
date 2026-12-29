# Plan: Workspace Pinning, Nested SPACES Tree & Inline HERD Counts (`005f-spaces-pinning-tree-and-herd-counts`)

## Objective

Enhance the left sidebar (`SPACES` and `HERD`) with:
1. **Workspace pinning** persisted on `ship.Space` (`pinned,omitempty`), grouped into collapsible `PINNED (N)` and `OTHERS (M)` sections when at least one workspace is pinned.
2. **Inline parenthesized counts on `HERD` group headers**: `PINNED (3)`, `AGENTS (2)`, `TERMINALS (10)` (removing the far-right group count while keeping the collapsed `! N` blocked rollup badge on the right).
3. **Expandable nested tab and pane rows under workspaces in `SPACES`**, indented by hierarchy depth (`Group` -> `Workspace` -> `Tab` -> `Pane`) with full mouse and keyboard (`hjkl`/arrows/`Enter`/`*`) navigation.

---

## Design

### 1. Domain Persistence & Actions (`layout.go`, `session_ops.go`, `toml/keybinds.go`, `tui/actions.go`)
- Add `Pinned bool \`json:"pinned,omitempty"\`` to `ship.Space` (`layout.go`) and add `"pinned"` to `spaceKnownKeys` so `MarshalJSON`/`UnmarshalJSON`/`Clone` round-trip cleanly while staying compatible with `herdr-app`.
- Add `Session.SetSpacePinned(machine, spaceID string, pinned bool) bool` and `Session.ToggleSpacePinned(machine, spaceID string) (pinned, ok bool)` in `session_ops.go` (marking `md.Dirty = true` so `doc.set` syncs across viewers and restarts).
- Add `toggle_pin_space` action in `toml/keybinds.go` and `tui/actions.go` (toggling pin on the active workspace or an optional `machine`/`space_id` target).

### 2. Inline `HERD` Group Header Counts (`tui/herd.go`)
- Update `drawHerdGroupRow` so the group title renders as `<TITLE> (<count>)` inline after the chevron and category icon (e.g. `▾ ★ PINNED (3)`, `▾ ◈ AGENTS (2)`, `▾ ❯ TERMINALS (10)`).
- Render `<TITLE>` in bold `titleFg` and ` (<count>)` in contrast-safe muted ink (`RailMuted` / `CursorMuted` / `ActiveMuted`, `>= 3.0` contrast across all 38+ themes).
- Remove the far-right count column on group headers; retain only the right-aligned `! N` blocked alert badge when `r.collapsed && r.blockedCount > 0`.

### 3. Collaborator `spacesTreeState` & Grouped Nested `SPACES` Tree (`tui/spaces_tree.go`, `tui/sidebar.go`, `tui/panel_nav.go`, `tui/statusbar.go`)
- Introduce `spacesTreeState` collaborator struct on `panelState` (`spaces spacesTreeState`) so `panelState` stays well below `arch_test.go`'s 29-field / 65-method limits.
- `spacesTreeState` holds: `app *App`, `cursorKey string`, `groupCollapsed map[string]bool`, `spaceExpanded map[string]bool`, `tabExpanded map[string]bool`.
- **Row kinds & indentation:**
  - `spacesRowGroup` (only emitted when `len(pinned) > 0`): `PINNED (N)` (with `★` icon when icons enabled) and `OTHERS (M)` (when `len(others) > 0`). Left pad `1`.
  - `spacesRowSpace`: `<▸|▾> <spaceName>` (+ `◦ ` for remote), right-aligned tab count. Indented `+2` under group when grouped (matching `HERD` alignment), or base indent `1` when ungrouped. Starts collapsed (`spaceExpanded[key] == false`).
  - `spacesRowTab` (shown when parent workspace is expanded): `<▸|▾> <resolvedTabName>` (+ right-aligned pane count when `> 1`). Indented `+2` deeper than its parent workspace. Starts collapsed (`tabExpanded[key] == false`).
  - `spacesRowPane` (shown when parent tab is expanded): `<triage/program glyph> <paneDisplayName>` + right-aligned terminal address (`t1s`). Indented `+2` deeper than its parent tab (`+4` under workspace). Collects all tab leaves in-order (reusing `collectLeafTiles` so splits, stacks, and zoomed tabs all appear).
- **Active ancestor highlight:**
  - Active pane row is highlighted when visible; if its parent tab is collapsed, the tab row is highlighted; if the workspace is collapsed, the workspace row is highlighted; if the group is collapsed, the group header is highlighted (`ActiveRowBg`).
- **Mouse & keyboard controls:**
  - Clicking `▸`/`▾` chevron on a space or tab row toggles expansion in place (stays focused on `SPACES`).
  - Clicking group header toggles group collapse.
  - Clicking a space row body selects the space (returns to `SHIP` on mobile); clicking a tab row body selects `(machine, spaceID, tabID)` (returns to `SHIP` on mobile); clicking a pane row focuses `(machine, spaceID, tabID, nodeID)` (returns to `SHIP` on mobile).
  - Keyboard in `SPACES`:
    - `j`/`k`/`Down`/`Up`/`g`/`G`/`Home`/`End`: navigate all flattened visible rows, tracking `spaces.cursorKey` across pin/expand/collapse mutations.
    - `l`/`Right`: expand collapsed group/space/tab, or step into its first child when already expanded; on a space/tab/pane leaf, preview/focus without leaving `SPACES`.
    - `h`/`Left`: collapse expanded group/space/tab, or jump cursor to parent row when collapsed/leaf; at top-level collapsed row, fold `SPACES` box on desktop (disabled on mobile).
    - `Enter`: toggle group collapse on group headers; on space/tab/pane rows, activate and exit to the pane (`SHIP` on mobile).
    - `*`: pin/unpin the workspace owning the highlighted space/tab/pane row (if `PINNED` is collapsed when pinning, land cursor on `PINNED` group header just like `HERD`).
    - `n`: create new space.
  - Update `statusbar.go` `panelModeHints(panelSpaces)` to include `{"*", "pin"}`.

---

## Verification
- Sync `specs/001-core-domain/spec.md`, `specs/002-i3-layout-tree/spec.md`, and `specs/005-tui-shell/spec.md`.
- Unit tests (`layout_test.go`, `session_test.go`, `tui/spaces_tree_test.go`):
  - `Space.Pinned` JSON round-trip (`omitempty` when false, preserved when true, `Extra` untouched), `ToggleSpacePinned`/`SetSpacePinned` dirty flag & persistence.
  - `SPACES` `PINNED (N)` / `OTHERS (M)` grouping, `*` pin/unpin with cursor retention & collapsed `PINNED` fallback, no orphan `OTHERS` when 0 pinned.
  - `HERD` inline `PINNED (N)`, `AGENTS (N)`, `TERMINALS (N)` format (no far-right duplicate count; collapsed `! N` alert preserved; contrast `>= 3.0` across themes).
  - Nested tab and pane expansion/collapse via click chevrons and `hjkl`/arrows/`Enter`, indentation delta checks (`tab > space`, `pane > tab`), split & stack leaf enumeration, active-ancestor highlight when collapsed, wheel scrolling, and mobile single-view `SPACES` navigation returning to `SHIP`.
- Gates: `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
