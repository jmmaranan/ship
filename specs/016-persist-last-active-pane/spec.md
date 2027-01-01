# Specification `016`: Persist & Restore Last Active Pane Across Detach/Reattach

Tracks GitHub issue `jmmaranan/ship#31`.

## 1. Overview & Motivation

When a user detaches (`prefix+d`) or closes their terminal window and later reattaches `ship` to the same `herdr-core` session, `ship` loads `LayoutDoc` and initializes its active cursor to `Spaces[0] / Tabs[0]`, forcing the user to navigate back to the workspace, tab, and pane they were actively using.

Because `LayoutDoc` (`herdr-app`) is shared across multiple concurrent viewers and `herdr-app`, storing viewer-local focus inside `LayoutDoc` would cause unnecessary `DocSet` traffic and focus fights between viewers. Milestone `016` persists viewer focus locally in a private per-session state file under `$XDG_STATE_HOME/ship/` and restores it cleanly on startup.

---

## 2. Per-Session State File & Security Contract (`cmd/ship/main.go`, `tui/session_state.go`)

### 2.1 File Location & Permissions
- **Path derivation (`cmd/ship/main.go`):**
  - Derived from `control.NormalizeKey(effSession, effSocket, getenv)` using the exact same state root and 16-hex SHA-256 prefix as `activityLogPath` (`009`):
    - `$XDG_STATE_HOME/ship/state-<hash>.json` (or `$HOME/.local/state/ship/state-<hash>.json` when `XDG_STATE_HOME` is unset; `""` if neither is set).
  - Passed into `tui.Options.SessionStatePath`.
- **Test / headless isolation:** When `opts.SessionStatePath == ""`, `sessionStateStore` runs strictly in-memory with **zero disk I/O**.
- **Directory & file permissions:** Parent directory created with `0700`; writes use atomic temp-file (`0600`) + `fsync`/close + `os.Rename` in the same directory so crashes or concurrent viewers never leave truncated JSON.
- **Load safety:** Reads are capped at **`64 KiB`** (`maxSessionStateBytes = 64 * 1024`). Missing, unreadable, oversized, or malformed JSON files are ignored gracefully without failing startup or logging fatal errors.

### 2.2 JSON Schema (v1)
```json
{
  "v": 1,
  "machine": "",
  "space_id": "sp1",
  "tab_id": "tb2",
  "node_id": "nd4",
  "terminal": "t9s",
  "space_tabs": [
    { "machine": "", "space_id": "sp1", "tab_id": "tb2" },
    { "machine": "devbox", "space_id": "sp9", "tab_id": "tb11" }
  ]
}
```
- `v`: schema version (`1`; unknown versions ignored on load).
- `machine`, `space_id`, `tab_id`, `node_id`: last active `Session.ActiveCursor()` coordinates.
- `terminal`: last active qualified terminal address (`Session.ActiveTerminalAddr()`).
- `space_tabs`: bounded list (max `128` entries, LRU/most-recently-active kept) mapping `(machine, space_id)` → last active `tab_id` so switching spaces remembers the last tab used in each space both within a session and across restarts.

---

## 3. Persistence Triggers (`tui/session_state.go`, `tui/lifecycle.go`)

- **Background writer (`sessionStateStore`):** Owned as a single collaborator field on `tui.App` (`15/29` fields, `0` new `App` methods), modeled on `activityLog`'s non-blocking wake-up channel (`chan struct{}` buffered 1) + debounce (`500ms`) so focus moves never block the single-writer TUI loop.
- **Focus observation (`observe`):**
  - Invoked from `App.syncTimers()` (and right before `close` in `App.teardown`) whenever `restorePending == false`.
  - Reads the current `ActiveCursor()` and `ActiveTerminalAddr()`, updates `spaceTabs[(machine, spaceID)] = tabID` when non-empty, and schedules a debounced write **only** when the serialized cursor/space-tab state actually changed.
  - Zero `DocSet` RPCs are triggered by focus changes or state saves.
- **Clean shutdown flush (`App.teardown`):**
  - When `!panicking`, records the final active cursor (if `!restorePending`) and flushes any dirty state synchronously within `shutdownFlushBudget` (`500ms`) before `App.Run` returns.

---

## 4. Startup Restore Cascade (`tui/sync.go`, `tui/session_state.go`)

### 4.1 Guarding Against Early Overwrite & User Navigation
- At `tui.New(opts)`: `sessionStateStore` loads `state-<hash>.json`. If a valid saved cursor (`space_id != "" || terminal != ""`) is present, `restorePending = true` and `spaceTabs` is pre-seeded immediately.
- While `restorePending == true`, `observe()` does **not** overwrite the saved file with the transient bootstrap `Spaces[0]/Tabs[0]` cursor.
- `cancelPendingRestore()` is triggered strictly on **direct user input** (`handleKeyPress`, `tryCoalesceEvent`, `handlePaste`, `handleMouseClick`, `handleMouseWheel`, or CLI `handleDo`) **after the local layout has loaded** (`localLoaded == true`), and **not** when a background remote doc update shifts the bootstrap cursor. This prevents (1) early type-ahead before the first layout loads from discarding the saved pane, (2) a late remote doc yanking focus while the user is typing in the local pane, and (3) another viewer rearranging the layout from cancelling a pending remote restore.

### 4.2 Target Machine & Cascade Order
- **Local target (`saved.Machine == ""`):** Runs immediately on the first local `applyFetchedDoc("")` where `s.localDocLoaded` transitions to `true`.
- **Remote target (`saved.Machine != ""`):**
  - Runs when `applyFetchedDoc(saved.Machine)` loads the target machine's doc.
  - In `finishFetchMachines`: if `saved.Machine` is still `"connecting"`, **keep waiting** until it connects and its doc loads (or the user presses a key / clicks / interacts); only fall back immediately (attempting `FocusTerminal(saved.Terminal)` locally, then clearing `restorePending`) if `saved.Machine` is absent from `machines` or in a non-connected, non-connecting terminal state (e.g., `"disconnected"` / `"error"`).
- **Restore cascade (first match wins):**
  1. `session.FocusNode(saved.Machine, saved.SpaceID, saved.TabID, saved.NodeID)` — exact workspace, tab, and pane.
  2. `session.FocusTerminal(saved.Terminal)` — terminal moved to another node or tab.
  3. `session.SelectTab(saved.Machine, saved.SpaceID, saved.TabID)` — pane closed; restore same tab.
  4. `session.SelectSpace(saved.Machine, saved.SpaceID)` — tab closed; restore same workspace.
  5. Default `Spaces[0] / Tabs[0]` — all saved targets vanished.
- Once resolved (matched or fallen back), clear `restorePending = false`, update `lastSavedCursor` to avoid a redundant immediate write if unchanged, reconcile attachments (`reconcileAttachments()`), sync pane sizes (`syncLayoutAndModes`), and mark frame dirty.

### 4.3 Per-Space Last Tab Memory (`actionSelectSpace`)
- When switching spaces via `actionSelectSpace(machine, spaceID)` (`SPACES` sidebar click/Enter, `switch_space`), if `stateStore.lastTabForSpace(machine, spaceID)` names a tab that still exists in that space, select that tab via `session.SelectTab(machine, spaceID, tabID)` before falling back to `session.SelectSpace(machine, spaceID)` (`Tabs[0]`).
- `ship.Session.SelectSpace` itself keeps its pure `Tabs[0]` behavior unchanged.

---

## 5. Architecture & Guardrails

- **AST & LOC budgets (`arch_test.go`, `task layout:check`):**
  - `tui.App`: `+1` field (`stateStore *sessionStateStore`, `15/29` fields), **0 new methods, 0 new free functions taking `App`/`*App`** (`60/60` methods).
  - `tui.Options`: `+1` field (`SessionStatePath string`, `20/29` fields).
  - `coreSync`: untouched (`29/29` fields).
  - All `.go` files `<= 800` LOC (`tui/session_state.go` new ~240 LOC).
- **Canonical spec sync:** Update `specs/005-tui-shell/spec.md` and `specs/007-control-and-cli/spec.md` with the per-session local state file contract.
