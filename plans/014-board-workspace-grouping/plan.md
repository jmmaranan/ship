# Plan: `014` — Workspace-Grouped Agent Board (`#34`)

## Objective

Implement `specs/014-board-workspace-grouping/spec.md` (GitHub issue `jmmaranan/ship#34`):
1. Resolve workspace metadata (`spaceKey`, `spaceLabel`, `spaceOrder`, `tabName`) for each live agent card, ordering active workspace first, remaining workspaces in `SPACES` order, and `unmounted` last (preserving pinned → newest → `addr` order within each workspace).
2. Group cards under 1-row non-selectable workspace subheaders with `+2` card indentation and 1-row blank spacers between workspace groups across **both** desktop Kanban (4-col & 2×2) and mobile accordion.
3. Render every agent item as an uncluttered **1-row** indented pane entry (`<icon> <name>` + right-aligned `[★ ]<addr>`, omitting tab name, `•` unseen badge, age, and status snippets, with muted `<space> · <addr>` right-side fallback only when the workspace subheader is scrolled off-screen) across both desktop and mobile.
4. Share a unified variable-height visual-line layout, clamping, exact `[minY, maxY)` hit-testing, drag-to-scroll, and vertical scrollbar engine across desktop Kanban columns and the mobile accordion.

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods, `14/29` fields):** Add **0 fields**, **0 methods**, and **0 free functions taking `App`/`*App`**.
2. **`boardModal` fields (`21/29`):** Add **0 fields** (`m.scroll[b]` holds visual line offset for column `b`, matching `m.accScroll`).
3. **800 LOC file cap:** `tui/modal_board.go` is `792/800` LOC — place workspace location building, card sorting, and the shared visual-line layout/scroll helpers in **`tui/modal_board_layout.go`** (new), keeping all files well under `800` LOC and `gocyclo <= 15` / `gocognit <= 20`.
4. **Zero clipped selected cards & zero mid-card top cuts:** Every selected card on desktop (4-col, 2×2) and mobile accordion must render in full inside the viewport, including the first card (revealing its workspace subheader when height allows) and the last card of long lists.

---

## File Plan

- `tui/modal_board_layout.go` *(new)* —
  - `boardCardLoc` (`spaceKey`, `spaceLabel`, `spaceOrder`, `tabName`, `breadcrumb`) and `buildLocations` / `collectDocLocations` / `sortBoardCards` (moved out of `tui/modal_board.go` to give `modal_board.go` generous LOC headroom).
  - Shared variable-height visual-line layout engine:
    - `boardVisualSpan` (`startLine`, `height`, `revealLine`) + `boardWsHeader` (`line`, `label`) + `boardVisualLayout` (`spans`, `headers`, `totalLines`).
    - `buildColumnLayout(cards []boardCard, cardH int, showHeaders bool) boardVisualLayout`: emits 1-row workspace subheader at each group boundary (`showHeaders := viewH >= cardH+1`), card spans of height `cardH`, and 1-row blank spacer between consecutive workspace groups. Sets `revealLine = wsHeaderLine` on the first card of each group so subheader + first card act as one atomic scroll stop.
    - `buildAccordionLayout(acc []boardAccRow, cardH int, showHeaders bool) boardVisualLayout` (or `showHeaders := viewH >= cardH+1`): emits 1-row status headers, 1-row workspace subheaders (when `showHeaders && card.spaceLabel != ""` at each workspace boundary inside an expanded section), card spans of height `cardH`, 1-row blank spacer between workspace groups, and 1-row blank spacer after the last card of an expanded non-empty section before the next status header (never doubled).
    - `boardMaxScroll`, `snapBoardScroll`, `clampBoardScroll`, `boardVisibleCount` (counting only fully visible selectable entries), `boardCursorForScroll` — treating `revealLine` as the sole stop for the first card of each group (never its `startLine`, and never blank spacers).
    - `drawWorkspaceSubheader(scr, r, x, spaceName, machine, mp, pole)` truncating `spaceName` before `" ◦ <machine>"` with `>= 3.0:1` muted contrast.
- `tui/modal_board.go` —
  - Add `spaceKey`, `spaceLabel`, `spaceOrder`, `tabName` to `boardCard` (16 → 20 fields).
  - Add `spaceKey`, `spaceLabel` to `boardAccRow` (populated in `accordionRows()` from `m.buckets[b][i]`).
  - Update `refresh()` / `buildCard()` to use `buildLocations()` while keeping `breadcrumb` in `haystack`.
  - Update `cardTextStartX(r, accordion bool)` (or helper) so desktop cards indent at `Min.X + 3` (`+2` under `Min.X + 1` workspace subheader) and mobile cards indent at `Min.X + 5` (`+2` under `Min.X + 3` workspace subheader, compacting to `Min.X + 3` when `Dx < 24` and `Min.X + 1` when `Dx <= 6`).
- `tui/modal_board_render.go` —
  - Update `drawKanbanColumnCards`, `registerColumnControls`, and `makeColDragHandlers` to use `buildColumnLayout`, `clampBoardScroll`, `boardMaxScroll`, `snapBoardScroll`, `boardCursorForScroll`, `drawWorkspaceSubheader`, exact `[minY, maxY)` drawn card spans (`drawnColSpan`), and visual-line scrollbar (`effTotal = maxScroll + viewH`).
  - Render every card with `cardH = 1` across desktop (4-col & 2×2) and mobile accordion; hide workspace subheaders only when `viewH < 2` (`viewH < cardH + 1`, using the exact same check in draw and `onScroll`).
  - Simplify `drawCard` to a clean 1-row pane entry: left-aligned `c.icon + " "` (when present and width allows) + `c.name` (bold when selected) and right-aligned optional `★` (`c.pinned`, bold `mp.warnFg`) + muted `c.localAddr` (with `" ◦ " + c.machine` when unmounted remote, and `<spaceLabel> · ` prefix ONLY when the card's workspace subheader is scrolled off-screen or hidden and width permits). Remove tab-name line, `•` dot, age, status snippet, and dead `drawCardMetaRows`.
- `tui/modal_board_mobile.go` —
  - Wire `drawMobileAccordion` and `registerMobileControls` to render workspace subheaders from `lay.headers` at `Min.X + 3` (`Min.X + 1` when `Dx <= 6`), skip subheader/spacer hits, and reuse the shared `boardVisualLayout` scroll/clamp/drag helpers.
- `tui/modal_board_grouping_test.go` *(new)* — Comprehensive unit tests covering:
  - Grouping & ordering: active workspace first, remaining workspaces in `SPACES` order, `unmounted` last; pinned-first then newest-first preserved within each workspace group; remote peer spaces labeled `"<space> ◦ <machine>"` and kept distinct from same-named local spaces.
  - Desktop 4-col and 2×2 Kanban: workspace subheaders rendered above each group with 0 blank rows after subheaders, 1-row blank spacer between workspace groups, `+2` card indent, card line 2 shows tab name (no `<workspace> /` prefix), clicking subheader/spacer is a no-op, clicking card focuses & closes, scrolling/dragging across multi-workspace columns never clips the selected card (including first card revealing its subheader and last card of long lists), tiny `body.Dy() == 1` degrades cleanly.
  - Mobile accordion: status header → workspace subheader (`+2`) → cards (`+2`, 0 blank rows after headers/subheaders), 1-row spacer between workspace groups, 1-row spacer between expanded status sections (never doubled), exact tap hit-testing, drag/scrollbar to very bottom, keyboard navigation skips subheaders and spacers.
  - Filter `/`: still matches workspace name, tab name, agent name, address, machine, and status text.
  - Contrast audit (`>= 3.0:1` muted contrast on workspace subheaders across all 13 built-in themes).
- Existing tests to audit and update where breadcrumb line-2 or flat card row coordinates changed:
  - `tui/modal_board_test.go`, `tui/modal_board_r2_test.go`, `tui/modal_board_r3_test.go`, `tui/modal_board_r4_test.go`, `tui/modal_board_r5_test.go`, `tui/mobile_nits_test.go`, `tui/mobile_nits_review_test.go` (check if any assertion assumes no workspace subheader rows).
- `specs/tui/modal.md` & `specs/006-modals-and-board/spec.md` — Sync Agent Board documentation and sort-order wording for workspace grouping.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before local install & commit).
