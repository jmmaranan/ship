# Plan: `016` — Persist & Restore Last Active Pane (`#31`) + Conflict-Cap Fix (`#24`)

## Objective

1. **Milestone `016` (`#31`):** Implement `specs/016-persist-last-active-pane/spec.md` — private (`0700`/`0600`) atomic per-session cursor state file (`$XDG_STATE_HOME/ship/state-<hash>.json`), debounced non-blocking background persistence + teardown flush, startup restore cascade (local & remote machines), and per-space last-tab memory on `actionSelectSpace`.
2. **Issue `#24` (`TestS2ConflictCapPreservesPendingSpawn` flake & conflict-cap race):**
   - Fix `handleDocConflict` cap path (`tui/sync.go` + `session_sync.go`): add `Session.AbortConflictCap(machine, saveGen)` which clears `inFlightGen` AND clears `md.Dirty = false` when `md.gen == saveGen` so hitting the 3-retry conflict cap genuinely stops blind stale retries instead of leaving `md.Dirty = true` (which caused `ApplyRemoteDoc` to defer subsequent remote docs and rely on an unintended 50ms stale retry). Also call `reapplyPendingCloses` alongside `reapplyPendingSpawns` in `applyFetchedDoc`.
   - Fix `TestS2ConflictCapPreservesPendingSpawn` (`tui/split_placement_r2_test.go`): gate `allowCommit` in `proxy.docSet` until right before injecting `peer2` so Save #4's async `"doc"` event cannot commit `t20` and have `peer2` overwrite it under heavy CPU load. Stress-verify with `go test -race -count=100 ./tui -run TestS2ConflictCapPreservesPendingSpawn`.

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods):** Add **0 methods** and **0 free functions taking `App`/`*App`**. Only `+1` field `stateStore *sessionStateStore` (`15/29` fields).
2. **`coreSync` AST cap (`29/29` fields):** Add **0 fields** to `coreSync` (all restore state lives on `a.stateStore`).
3. **Zero disk I/O when `SessionStatePath == ""`:** Headless/unit tests never touch the filesystem unless they explicitly pass a `t.TempDir()` path.
4. **All `.go` files `<= 800` LOC**, `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`, `gosec` 0 issues (strict `0700`/`0600` perms, `filepath.Clean`, no path traversal).

---

## File Plan

### Issue `#24` — Conflict-Cap Race & Flake
- `session_sync.go` —
  - Add `Session.AbortConflictCap(machine string, saveGen uint64) *DocNotice`: clears `inFlightGen` / `inFlightTerminals` for `saveGen` and clears `md.Dirty = false` when `md.gen == saveGen` (preserving any newer user mutation if `md.gen != saveGen`).
- `tui/sync.go` —
  - In `handleDocConflict` (`tries > maxDocConflictRetries`): call `a.session.AbortConflictCap(machine, saveGen)` instead of `AbortSave`, update hint to `"Pending changes will reapply on next layout sync"`, and if `AbortConflictCap` returns a deferred `DocNotice`, call `s.fetchDoc(machine)` (updating `maxSeenDocVersion`) so pending spawns/closes recover cleanly without stalling.
  - In `applyFetchedDoc`: when `applied`, run both `s.reapplyPendingCloses(machine)` and `s.reapplyPendingSpawns(machine)` before `flushDirtyDocs()`.
- `tui/split_placement_r2_test.go` —
  - Hold a single `sync.Mutex` across the entire body of `proxy.docSet` AND across the test's `core.DocGet` → `core.DocSet(peer2)` → `allowCommit.Store(true)` sequence so the app can never race a save between `allowCommit` and `peer2`. Stress-verify with parallel `-race` runs. Add unit test in `session_sync_test.go` for `AbortConflictCap` (clears stale `Dirty` when `gen == saveGen`, preserves `Dirty` when newer local edit arrived).

### Milestone `016` (`#31`) — Persist & Restore Last Active Pane
- `tui/session_state.go` *(new)* —
  - `savedSessionState` (`V`, `Machine`, `SpaceID`, `TabID`, `NodeID`, `Terminal`, `SpaceTabs []savedSpaceTab`) and `sessionStateStore` collaborator:
    - `newSessionStateStore(path string) *sessionStateStore`: loads & validates JSON (capped at 64 KiB, ignores missing/malformed/unknown-version cleanly), seeds `spaceTabs`, sets `restorePending` if a valid cursor was loaded.
    - `start()` / `close(timeout)`: non-blocking debounced (`500ms`) background writer using `0700` dir + atomic `0600` temp file + `os.Rename`; `close` flushes final state synchronously within `timeout`.
    - `observe(sess *ship.Session)`: records active cursor & `spaceTabs` when `!restorePending` and schedules debounced save only on real change.
    - `cancelPendingRestore()`: invoked strictly on direct user input (`handleKeyPress`, `handlePaste`, `handleMouseClick`, `handleMouseWheel`, `handleDo`) — NOT on background remote doc cursor changes.
    - `tryRestore(sess *ship.Session, loadedMachine string) (restored bool, done bool)`: executes the 5-step cascade (`FocusNode` → `FocusTerminal` → `SelectTab` → `SelectSpace` → fallback) when target machine loads.
    - `handleMachinesLoaded(sess *ship.Session, machines []ship.Machine) bool`: keeps waiting when saved peer is still `"connecting"`, and resolves pending remote restore if peer is absent or disconnected.
    - `lastTabForSpace(machine, spaceID string) string`.
- `tui/app.go` —
  - Add `SessionStatePath string` to `Options` (`20/29` fields) and `stateStore *sessionStateStore` to `App` (`15/29` fields).
  - Initialize `stateStore: newSessionStateStore(opts.SessionStatePath)` in `New`; call `a.stateStore.start()` in `Run`.
- `tui/lifecycle.go` —
  - In `syncTimers()`: call `a.stateStore.observe(a.session)`.
  - In `teardown(panicking, bgCancel)`: if `!panicking`, call `a.stateStore.observe(a.session)` and `a.stateStore.close(shutdownFlushBudget)`.
- `tui/sync.go` —
  - In `applyFetchedDoc(machine, snap)`: after `ApplyRemoteDoc` (and first local doc load), invoke `a.stateStore.tryRestore(a.session, machine)` and ensure attachments & layout sync when restored.
  - In `finishFetchMachines`: invoke `a.stateStore.handleMachinesLoaded(a.session, machines)` to resolve pending remote restore if peer is disconnected/absent.
- `tui/actions.go` —
  - In `actionSelectSpace`: check `a.stateStore.lastTabForSpace(machine, spaceID)` and try `a.session.SelectTab(machine, spaceID, tabID)` before falling back to `a.session.SelectSpace(machine, spaceID)`.
- `cmd/ship/main.go` —
  - Extract shared `stateDirFile(session, hcSocket, filenamePrefix, ext, getenv)` helper (reused by both `activityLogPath` and `sessionStatePath`) and wire `SessionStatePath: sessionStatePath(lp.effSession, lp.effSocket, os.Getenv)` in `newTUIOptions`.
- `tui/session_state_test.go` *(new)* — Comprehensive unit tests covering:
  - Atomic `0700`/`0600` persistence on focus change (debounced) & clean teardown flush; zero disk I/O when `SessionStatePath == ""`.
  - Malformed JSON, unknown schema version, oversized file (> 64 KiB), and missing file resilience.
  - Full 5-step restore cascade: (1) exact `FocusNode`, (2) moved terminal via `FocusTerminal`, (3) closed pane → `SelectTab`, (4) closed tab → `SelectSpace`, (5) vanished space → default `Spaces[0]/Tabs[0]`.
  - Remote peer restore (waits for peer doc, restores when loaded; cancels cleanly if peer disconnected; cancels cleanly if user navigated before peer doc arrived).
  - Per-space last-tab memory on `actionSelectSpace` both within session and across detach/reattach.
- `specs/005-tui-shell/spec.md`, `specs/007-control-and-cli/spec.md` — Sync state-file documentation.

---

## Verification

- Stress check for `#24`: `mise exec -- go test -race -shuffle=on -count=100 ./tui -run TestS2ConflictCapPreservesPendingSpawn`.
- Full gate: `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before local install & commit).
