# Specification `014`: Workspace-Grouped Agent Board (Desktop & Mobile)

Tracks GitHub issue `jmmaranan/ship#34`.

## 1. Overview & Motivation

When coding agents are active across multiple workspaces, each status column (`BLOCKED`, `WORKING`, `DONE`, `IDLE`) on desktop Kanban and each expanded section on the mobile Agent Board currently mixes agents from different workspaces in a flat timestamp-sorted list, making it hard to scan which workspace owns which agents.

Milestone `014` groups agent cards **by workspace** within every status section on **both desktop (4-column and 2×2 Kanban) and mobile (accordion)** while preserving status-first triage, keyboard/mouse ergonomics, and variable-height scroll safety.

---

## 2. Workspace Metadata, Grouping & Ordering (`tui/modal_board.go`, `tui/modal_board_layout.go`)

### 2.1 Card Workspace Resolution (`buildLocations`)
For each live agent terminal in `boardModal.refresh()`:
- Walk all machines (`""` local first, then `a.session.Machines()` in session order) and each machine's `doc.Spaces` in `SPACES` order, collecting for each mounted leaf `addr` (first occurrence wins):
  - `spaceKey`: stable grouping key `machine + "\x00" + sp.ID` (empty `""` for unmounted terminals).
  - `spaceLabel`: `spaceDisplayName(sp)` for local spaces (`machine == ""`), or `spaceDisplayName(sp) + " ◦ " + machine` for remote peer spaces (`machine != ""`).
  - `spaceOrder`: deterministic workspace rank:
    - **`0`** for the currently active workspace (`activeMachine`, `activeSpaceID` from `a.session.ActiveCursor()`).
    - **`1..N`** for all other mounted workspaces in `SPACES` order across local and peer machines.
    - **`math.MaxInt`** for unmounted terminals (`spaceKey == ""`, `spaceLabel = "unmounted"`).
  - `tabName`: resolved tab name (`resolvedTabName(machine, tb, strconv.Itoa(j+1))`), or `""` for unmounted.
  - `breadcrumb`: `spName + " / " + tabName` (or `"unmounted"`), retained in `card.haystack` so `/` filter queries continue matching workspace names, tab names, machine names, agent names, addresses, and status text.

### 2.2 Card Ordering Within Each Status Bucket (`sortBoardCards`)
Within each status bucket (`BLOCKED`, `WORKING`, `DONE`, `IDLE`), cards are sorted strictly by:
1. `spaceOrder` ascending (active workspace first → remaining workspaces in `SPACES` order → `unmounted` last).
2. `spaceKey` ascending (deterministic tie-break).
3. `pinned` descending (pinned agents first within their workspace group).
4. `sortMs` descending (newest status/creation timestamp first within their workspace group).
5. `addr` ascending (deterministic final tie-break).

Because `m.buckets[b]` is sorted in grouped order, every workspace group forms a contiguous slice in `m.buckets[b]`, so keyboard navigation (`j`/`k`/`Up`/`Down`) naturally traverses cards in visual order without indirection.

---

## 3. Visual Layout & Rendering (Desktop Kanban & Mobile Accordion)

### 3.1 Workspace Subheaders & Indentation
Inside every non-empty status bucket (both Desktop Kanban columns and expanded Mobile Accordion sections), contiguous runs of cards sharing the same `spaceKey` are preceded by a **1-row non-selectable workspace subheader**, omitted whenever `viewH < cardH + 1` (e.g., 2-row 2×2 Kanban columns at `109x20` with 2-row cards, or 1-row tiny bodies) so the selected card always fits completely in view (using the exact same `showHeaders` condition in both draw and scroll handlers):

- **Subheader content & styling (`drawWorkspaceSubheader`):**
  - Displays `<spaceLabel>` in bold muted text (`ensureContrast(mp.mutedFg, mp.rowBg, mp.primaryFg, pole, minModalMutedContrast)` on `mp.rowBg`). For remote spaces (`machine != ""`), truncate the space name first so `" ◦ <machine>"` stays visible on narrow 4-column Kanban cards.
  - **Desktop Kanban (4-col & 2×2):**
    - Status header (`● BLOCKED (3)`): `Min.X + 1`.
    - Workspace subheader: `Min.X + 1` (muted bold `<spaceLabel>`).
    - Agent card text: `Min.X + 3` (`+2` indent via `cardTextStartX`; falls back to `Min.X + 1` when `Dx <= 6`).
  - **Mobile Accordion:**
    - Status section header (`▾ WORKING (3)`): `Min.X + 1`.
    - Workspace subheader: `Min.X + 3` (`+2` indent inside status section; falls back to `Min.X + 1` when `Dx <= 6`).
    - Agent card text: `Min.X + 5` (`+2` indent inside workspace group; compacts to `Min.X + 3` when `Dx < 24`, and `Min.X + 1` when `Dx <= 6`).
- **Spacing rules:**
  - **0 blank rows** immediately below a status header or a workspace subheader (first workspace subheader sits directly below the status header; first card sits directly below its workspace subheader).
  - **0 extra blank rows** between cards within the same workspace group.
  - **1 non-selectable blank spacer row** (`mp.boxBg`) after the **last card** of a workspace group whenever another workspace group follows in the same column/section.
  - **1 non-selectable blank spacer row** after the **last card** of an expanded non-empty mobile accordion status section whenever another status section follows (existing `013` invariant, never doubled).

### 3.2 Uncluttered 1-Row Pane Items (`drawCard`)
To keep the Agent Board clean and fast to scan on both desktop and mobile, every agent card renders as a **single uncluttered indented row** (`cardH = 1` across desktop 4-col, desktop 2×2, and mobile accordion):
- **Left:** Program/agent icon (`c.icon` in `c.iconColor`, honoring `cfg.IconStyle`, omitted only when `c.icon == ""` or width `<= 6`) + `" "` + pane display name (`c.name`, bold when selected, truncated cleanly to available width) — **no** tab-name line, **no** `•` unseen dot, **no** age, and **no** status snippet line.
- **Right:** Optional pin glyph (`"★"`, bold `mp.warnFg` when `c.pinned`) + muted right-aligned pane ID (`c.localAddr`, or `c.localAddr + " ◦ " + c.machine` for unmounted remote agents where `c.spaceKey == "" && c.machine != ""` so local and remote unmounted panes remain distinguishable; omitted when remaining width is too narrow).
- **Scrolled-off subheader fallback:** Only when a card's workspace subheader is scrolled off-screen above the top of the viewport (or hidden because `viewH < 2`), prepend `<spaceLabel> · ` to the muted right-side ID (`"<space> · <addr>"` or `"<space> ◦ <machine> · <addr>"`) when width permits so every card remains traceable to its workspace while keeping all normal rows strictly `<icon> <name>   [★ ]<addr>`.
- **Behavior preserved:** Pinning (`*`) still sorts pinned agents first within their workspace group and displays `★`, seen/unseen toggling (`u`/`U`) still transitions agents between `DONE` and `IDLE`, and `/` filtering still matches workspace name, tab name, agent name, program, address, machine, and status text.

---

## 4. Variable-Height Scrolling, Keyboard Nav & Pointer Controls

Both **Desktop Kanban columns** (`m.scroll[b]`) and the **Mobile Accordion** (`m.accScroll`) share the same variable-height visual-line layout engine (`tui/modal_board_layout.go`):

1. **Visual layout model (`boardVisualLayout`):**
   - Tracks selectable entry spans (`startLine`, `height`, plus `revealLine` pointing to the workspace subheader row immediately above the first card of a workspace group when `1 + height <= viewH`) and non-selectable workspace subheader markers (`line`, `label`) alongside `totalLines`.
2. **Atomic subheader+first-card scroll stops & zero clipped selected cards:**
   - A workspace subheader and its first card form **one scroll unit**: the valid scroll stop for the first card of a workspace group is `revealLine` (its subheader line), never that card's `startLine`, and blank spacer rows are never scroll stops.
   - `maxScroll` is the first valid scroll stop `>= max(0, totalLines - viewH)`, allowing up to 1–2 blank rows at the bottom when `totalLines - viewH` lands mid-card so the final card is never clipped.
   - Clamping keeps the selected entry's full `[revealLine, startLine+height)` unit visible, snapped cleanly to valid scroll stops so no card is split at the top edge and dragging never jumps back on the next redraw.
   - `colVisible[b]` / `accVisible` count **fully visible** selectable entries (min `1`) so `PgUp`/`PgDn` never skip an unseen card; keyboard navigation moves exclusively across selectable entries (`m.buckets[b]` on desktop; status headers + cards in `accordionRows()` on mobile) and never lands on workspace subheaders or spacers.
3. **Exact `[minY, maxY)` click/tap hit-testing & drag-to-scroll:**
   - Desktop Kanban column controls (`registerColumnControls` / `makeColDragHandlers`) and Mobile Accordion controls (`registerMobileControls` / `makeMobileDragHandlers`) both record exact drawn screen spans `[minY, maxY)` for each rendered selectable entry.
   - Clicking/tapping a card focuses & closes (preserving identity safety via `sp.addr`); clicking a workspace subheader or spacer row is a clean no-op (on desktop, clicking a non-active column's subheader/spacer does not trigger a focus jump).
   - Drag-to-scroll and `drawModalVScroll` operate on visual lines (`scroll`, `total: maxScroll + viewH`, `visible: viewH`), moving the cursor to a fully visible selectable entry after drag so the next redraw never jumps back.

---

## 5. Architecture & Guardrails

- **AST & LOC budgets (`arch_test.go`, `task layout:check`):**
  - `tui.App`: **0 new fields, 0 new methods, 0 new free functions taking `App`/`*App`** (`14/29` fields, `60/60` methods).
  - `boardModal`: **0 new fields** (`21/29` fields; `m.scroll[b]` stores column visual line offsets just like `m.accScroll`).
  - `boardCard`: `<= 29` fields (currently 16 → ~20 fields).
  - `tui/modal_board.go` is `792/800` LOC — place workspace location/sort helpers and the shared visual-line layout engine in **`tui/modal_board_layout.go`** (new) so every file stays comfortably `<= 800` LOC and `gocyclo <= 15` / `gocognit <= 20`.
- **Canonical spec sync:** Update `specs/tui/modal.md` (Agent Board workspace grouping on desktop Kanban & mobile accordion) and `specs/006-modals-and-board/spec.md` (line 108 sort order: workspace-grouped, pinned first within each workspace).
