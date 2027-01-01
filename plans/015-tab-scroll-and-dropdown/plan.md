# Plan: `015` — Clickable Tab Overflow Arrows & Tab Switcher Dropdown Menu (`#26`)

## Objective

Implement `specs/015-tab-scroll-and-dropdown/spec.md` (GitHub issue `jmmaranan/ship#26`):
1. Make `"< "` and `" >"` tab overflow arrows clickable on both mobile and desktop to step active tab focus (`activePos - 1` / `activePos + 1`, resetting manual drag offset so the newly focused tab stays visible), while horizontal drag and horizontal wheel scroll the overflowing tab viewport without changing focus.
2. Add the `" ▾ "` / `" ▴ "` tab switcher button immediately right of the last visible tab (or `" ›"`) and immediately left of `" + "`.
3. Implement `tabMenuModal` (`tui/modal_tab_menu.go`) as a non-dimming anchored vertical context menu with keyboard navigation, click/wheel selection, vertical scrollbar for long tab lists, identity safety, and automatic Kitty graphics occlusion.

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods):** Add **0 fields**, **0 methods**, and **0 free functions taking `App`/`*App`**.
2. **`outerCompositor` fields:** `22/29` → `23/29` (add `tabScroll tabScrollState` only).
3. **All `.go` files `<= 800` LOC**, `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`.
4. **Tiny-viewport safety:** `40x5`, `60x6`, `1x1`, and `10..13`-col narrow tab bars degrade cleanly with zero panics or clipped `[+]`.

---

## File Plan

- `tui/topbar.go` —
  - Add `tabScrollState` (`spaceKey`, `lastActiveID`, `manual`, `startIdx`) and wire `tabScroll tabScrollState` onto `outerCompositor` (`tui/compositor.go`).
  - Add `selectTabWindowFrom(items, startIdx, budget)` and `nextTabScrollStart(items, startIdx, endIdx, budget)` pure windowing helpers.
  - Update `drawSegmentedTabs`:
    - Reserve `dropW = 3` (`" ▾ "` / `" ▴ "`) **only on mobile (`a.isMobile()`) when `len(items) > 1 && leftMax - x >= 13`** (omitted on desktop/tablet and when only 1 tab exists, with zero empty gap before `" + "`), keeping `plusW = 3` (`" + "`) when `leftMax - x >= 10`. Auto-close `tabMenuModal` in both `Draw` and `HandleKey` if `!a.isMobile() || len(rows) <= 1`.
    - Reset `tabScroll.manual = false` whenever `(spaceKey, activeTabID)` changes.
    - Detect overflow up front (`len(items) > 1 && tabsTotalWidth(items) > rawBudget`); when overflowing, reserve fixed `"< "` (left edge) and `" >"` + `" ▾ "` + `" + "` (right edge) **before** clamping visible tab segments, rendering literal `<` / `>` bold when enabled and dimmed in `BarMuted` with click-absorbing no-ops at boundaries. When not overflowing, keep `" ▾ "` (if `len(items) > 1`) + `" + "` immediately after the last tab.
    - When overflowing, register `hits.OnDrag` (3-cell horizontal drag threshold, 4-cell step size: drag left reveals tabs toward `>`, drag right reveals tabs toward `<`; tap-without-drag runs captured tab select or `"× "` close on release) and `hits.OnHWheel` over the visible tab strip `[tabsStartX .. tabMaxX)`.
    - Record the current rendered `" ▾ "` button anchor (`dropRightX`, `dropAnchorY`) on `tabScrollState` every frame so `tabMenuModal` tracks window resizes live.
- `tui/modal_tab_menu.go` *(new)* —
  - Implement `tabMenuModal` (`Modal` with `ID() = "tab_menu"`, `DimBackdrop() = false`):
    - Stores `app *App`, `cursor int`, `scroll int`, `visible int`, `selectedTabID string` (reading current dropdown anchor dynamically from `app.comp.tabScroll`).
    - `Bounds(full)`: computes dynamic width/height clamped inside available viewport (above `mobileBottomBarHeight` on mobile and desktop status bar on desktop).
    - `Draw(scr, full, hits)`: backdrop click dismisses; draws `drawStyledBox` (`cfg.BorderStyle`), lists all tabs of active space with 1-based numbering on **every** row (including `10+`), active marker, optional working spinner, full label + zoom `" ⤢"`, registers identity-safe `OnClick` per drawn row, then registers `OnWheel` **after** row clicks (updating `scroll` and `cursor` via `modalListScrollCursor`), and `drawModalVScroll` when overflowing.
    - `HandleKey`: `j`/`k`/`Up`/`Down`/`PgUp`/`PgDn`/`Home`/`End`, `Enter`/`Space`, `1`–`9` (lock-bit-safe), `Esc`/`q`.
    - `inputState.toggleTabMenuModal(anchorRightX, anchorY int)` and `hasTabMenuModal() bool`.
- `tui/modal_common.go` —
  - Add `modalTabMenuID = "tab_menu"` constant.
- `tui/topbar_dropdown_test.go` *(new)* — Comprehensive unit tests covering:
  - Clicking `" ›"` and `"‹ "` scrolls hidden tabs into view on both mobile (`48x20`, `60x24`) and desktop (`100x30`, `140x36`), reveals previously hidden tabs, allows clicking a scrolled-in tab to activate it, and resets manual scroll when active tab/space changes.
  - `" ▾ "` placement immediately right of last tab / `" ›"` and left of `" + "` across desktop & mobile widths, hiding cleanly below `13` cols while keeping `" + "` intact down to `10` cols.
  - Opening/toggling `tabMenuModal`, clicking any tab row switches to that tab and closes the menu, clicking outside dismisses without clicking underlying panes, keyboard navigation (`j`/`k`/`Enter`/`1`–`9`/`Esc`/`q`), long tab lists scroll with `drawModalVScroll`, working spinner renders inside menu rows, identity safety when a tab closes while menu is open, Kitty graphics occlusion & restoration on dismiss, and tiny-viewport zero-panic draws (`40x5`, `60x6`, `1x1`).
- `specs/tui/tab.md`, `specs/tui/responsive.md`, `specs/tui/input-and-mouse.md` — Sync canonical specs.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before local install & commit).
