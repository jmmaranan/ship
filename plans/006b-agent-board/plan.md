# Plan: `006b` — Agent Board (Kanban & Mobile Accordion)

## Objective

Implement Milestone `006b` from `specs/006-modals-and-board/spec.md` (Section 3, tracked by `jmmaranan/ship#2`):
1. **Agents-only 4-bucket triage board** with **`● BLOCKED`** (blocked + error), **`◐ WORKING`**, **`✓ DONE`** (unseen), and **`○ IDLE`** (seen/idle) — no `settled`/`shelved`/`snooze`, no live VT tail preview, no inline reply.
2. **Entry points:** `prefix+i` (`toggle_board` action, also in Search tab actions) and 1-click on the **`AGENTS (N)`** label region in `HERD` (`tui/herd.go`), preserving the left `▾`/`▸` chevron hit zone for collapsing/expanding the `AGENTS` group in `HERD`.
3. **Responsive 3-tier layout:**
   - **Desktop (`>= 110` cols):** 4-column Kanban (`BLOCKED | WORKING | DONE | IDLE`).
   - **Tablet (`80..109` cols):** 2×2 Kanban grid (`BLOCKED | WORKING` top, `DONE | IDLE` bottom).
   - **Mobile (`< 80` cols or `layout_mode="mobile"`):** Vertical Accordion (`BLOCKED` & `WORKING` expanded by default when non-empty; `DONE` & `IDLE` collapsed by default).
4. **Live `/` Search & Triage Actions:** Multi-token `/` filter with lower-left `SEARCH`/`FILTERED` status-bar badge, `Enter` focus/mount, `u` mark seen, `Shift+U` mark all `DONE` seen, `*` pin toggle, identity-safe mouse click/drag/wheel scrolling, and 13-theme contrast compliance.

---

## Guardrails (STRICT)

1. **`tui.App` AST ceiling (`60/60` counted methods, `13/22` fields) & `vt.PaneVT` (`29/29` fields, `155/155` methods):**
   - Add **0 fields**, **0 methods**, and **0 free functions taking `*App`/`App`**!
   - Construct and toggle the board via methods on `*inputState` (e.g., `(in *inputState) toggleBoardModal()` inside `dispatchModalAction` for `"toggle_board"` and called from `tui/herd.go` click handler).
   - Keep `boardModal` well under `<= 29` fields and `<= 65` methods.
2. **File LOC cap:** Every `.go` file `<= 800` LOC (split cleanly into `tui/modal_board.go` for state/data/keys/actions and `tui/modal_board_render.go` for Desktop/Tablet Kanban + Mobile Accordion rendering).
3. **Package DAG (`layout:check`):** `tui/` never imports `toml/`; 0 new external dependencies in `go.mod`.
4. **Modal & Mobile hygiene (match `006a`/`006a2`):**
   - Implement `Bounds(uv.Rectangle) uv.Rectangle` (large centered box on Desktop/Tablet, edge-to-edge reserving mobile menu bar + 1-row bottom spacer on Mobile) so Kitty placements are properly occluded.
   - Backdrop click outside `Bounds` dismisses the Board; clicking mobile menu bar buttons (`SPACES`/`HERD`/`SEARCH`/`FILES`/`CHANGES`) closes the Board cleanly via existing `dismissNonHubModals()` before acting.
   - Clear `in.drag` when closing the Board; all card/header clicks use identity-safe press/release lookup by terminal `Address` (or bucket index for accordion headers) to prevent stale-index panics on live updates.
   - Plain `q` uses `isPlainQ(k)` (ignores `CapsLock`/`NumLock`/`ScrollLock`, rejects `Ctrl`/`Alt`/`Shift`/`Super`/`Meta`/`Hyper`) and only closes when not typing in `/`.
   - `u` / `Shift+U` / `*` dispatch `CoreClient.SetLabels` via cancellable `bgCtx` + `5s` timeout, updating UI state via `a.loop.post(...)` with surgical rollback on failure (never clobbering concurrent label changes).
   - `ensureContrast >= 4.5` for headers, active pills (`SEARCH`/`FILTERED`), selected card titles; `>= 3.0` for muted breadcrumbs, age, and hints across all 13 built-in themes.

---

## File Plan

- `specs/006-modals-and-board/spec.md` — Section 3 aligned to the 4-bucket agents-only Board spec.
- `tui/modal_board.go` — `boardModal` struct (`id = "board"`), bucket builder (`buildBoardBuckets` using `isAgentTerminal`, `TriageState()`, pinned-first + recency sort, space/tab breadcrumb lookup, multi-token `/` filter), keyboard handling (`h`/`j`/`k`/`l`/arrows, `PgUp`/`PgDn`/`Home`/`End`, `1`–`4`, `/`, `Enter`, `u`, `Shift+U`, `*`, `Esc`, `isPlainQ`), paste handling, and async `SetLabels` triage helpers (`markBoardSeen`, `markAllDoneSeen`, `toggleBoardPin`).
- `tui/modal_board_render.go` — Responsive renderer:
  - Header bar (`Agent Board`, total agent count, `[Esc]` close button), filter input row (when active/filtered), 1-row breathing spacer above status bar, and `drawModalStatusBar` with `SEARCH` / `FILTERED` mode badges.
  - Desktop (`>= 110` cols) 4-column Kanban and Tablet (`80..109` cols) 2×2 Kanban grid with per-column vertical scrollbars (`drawModalVScroll`), card layout (icon + name + `★` + unread dot, `space / tab` + `◦ host` + short addr + age, optional status message line), and identity-safe click/drag/wheel hit registration.
  - Mobile (`< 80` cols / `layout_mode="mobile"`) Vertical Accordion with collapsible `BLOCKED`/`WORKING`/`DONE`/`IDLE` section headers, single list scrollbar + drag-to-scroll, tap-to-focus cards, and compact status bar hints.
- `tui/modal_hub.go` & `tui/actions.go` — Route `"toggle_board"` in `dispatchModalAction` to `in.toggleBoardModal()`; include `toggle_board` in `modal_search.go` runnable actions so Search tab can launch it cleanly (remove `"toggle_board"` from the disabled/skip list in `modal_search.go` and update `modal_r2_test.go`).
- `tui/herd.go` — Split `AGENTS (N)` group row click area in `drawHerdGroupRow`: `[d.x .. d.x+3)` toggles `herdGroupCollapsed[groupKeyAgents]`, `[d.x+3 .. d.x+d.w)` calls `a.input.openBoardModal()` (preserving keyboard `Left`/`Right`/`Enter` collapse in `HERD`).
- `tui/modal_board_test.go` — Comprehensive, revert-resistant unit & integration tests:
  - Agents-only filtering (shells excluded, pinned agents included and sorted first in their triage bucket), exact 4-bucket classification (`BLOCKED` incl. `error`, `WORKING`, `DONE` unseen, `IDLE` seen/idle).
  - Entry points: `prefix+i` toggle, Search tab `toggle_board`, `HERD` `AGENTS (N)` label click opens Board while `▾`/`▸` chevron click still collapses `HERD` group.
  - Desktop 4-col Kanban, Tablet 2×2 grid, and Mobile Vertical Accordion rendering, collapse/expand, `1`–`4` jumps, `PgUp`/`PgDn`/`Home`/`End`, address-anchored cursor stability across live refreshes, and mobile bottom-bar dismissal.
  - Live `/` search (`SEARCH` -> `Enter` -> `FILTERED` -> 1st `Esc` clears -> 2nd `Esc` closes), auto-column-jump / auto-expand matching accordion sections, `isPlainQ` lock-bit safety.
  - Card actions: `Enter` / tap focuses & mounts terminal and closes Board; `u` advances `herdr.seen` (`DONE` -> `IDLE`); `Shift+U` marks all visible `DONE` agents seen; `*` toggles `herdr.pinned` with surgical error rollback.
  - Identity-safe mouse press/release across list mutations, Kitty occlusion `Bounds`, backdrop dismiss, and 13-theme drawn-cell contrast audit.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before commit).
