# Specification `015`: Clickable Tab Overflow Arrows & Tab Switcher Dropdown Menu

Tracks GitHub issue `jmmaranan/ship#26`.

## 1. Overview & Motivation

When a workspace has more tabs than fit in the top workspace tab bar (`tui/topbar.go`), `selectTabWindow` renders left (`‹ `) and right (` ›`) overflow indicators, but neither arrow is registered in `HitMap`, so clicking them does nothing on both mobile and desktop. In addition, users with many tabs—especially on narrow mobile screens—lack a fast way to see and pick from all tabs in the active workspace without stepping through them one by one.

Milestone `015` adds:
1. **Clickable `<` (`< `) and `>` (` >`) tab overflow arrows** on both **mobile** and **desktop**, stepping active tab focus left/right (clamped at first/last tab, with horizontal drag and horizontal wheel scrolling the viewport without changing focus).
2. **A mobile-only tab switcher dropdown button (`▾`)** (shown only when `isMobile() && len(items) > 1 && >= 13` cols remain) placed immediately to the right of the last visible tab (or right overflow arrow `>`) and immediately before `[+]`, opening a **vertical context menu** listing every tab in the active workspace for direct click or keyboard selection.

---

## 2. Tab Bar Layout & Width Reservation (`tui/topbar.go`)

### 2.1 Control Order (Left to Right)
- **Desktop / Tablet:** `[ << ]` `[ < ]` `[ visible tabs... ]` `[ > ]` `[ + ]` ... `[ >> ]` *(no dropdown button on desktop/tablet)*
- **Mobile:** `[ < ]` `[ visible tabs... ]` `[ > ]` `[ ▾ ]` `[ + ]`

### 2.2 Width Floors & Budget Accounting
Inside `[x .. leftMax)` (after the optional left toggle + 1-col breathing gap, and before the optional right drawer toggle):
- **New tab button (`" + "`, `plusW = 3`):** Reserved whenever `leftMax - x >= 10` (existing rule).
- **Dropdown arrow button (`" ▾ "` when closed, `" ▴ "` when menu is open, `dropW = 3` — mobile only):**
  - Reserved **only on mobile (`a.isMobile()`) when `len(items) > 1`** and `leftMax - x >= 13`. Omitted on desktop/tablet and whenever there is only 1 tab (`len(items) <= 1`), leaving zero empty gap before `" + "`. Any open `tabMenuModal` auto-closes if the viewport transitions to desktop (`!a.isMobile()`) or the tab count drops to `<= 1`.
  - Styled in `ensureContrast(a.pal.Subtext, a.theme.BarBg, a.pal.Text, pole, 3.0)` on `theme.BarBg` when closed; highlighted in bold `modePillFg(a.pal.Focus)` on `a.pal.Focus` when the tab switcher menu is currently open.
- **Remaining tab budget:** `tabBudget = leftMax - x - reservedPlus - reservedDrop`.
- **Overflow navigation arrows (`"< "` and `" >"`, `2` cols each) & fixed-rail overflow stability:**
  - Literal ASCII `<` and `>` glyphs (bold when enabled, dimmed `a.theme.BarMuted` when disabled at the boundary) for high visibility across all terminal fonts.
  - When all tabs fit without overflow (`len(items) <= 1` or `tabsTotalWidth(items) <= rawBudget`): no arrows render, and `" ▾ "` (if `len(items) > 1`) + `" + "` sit immediately after the last tab.
  - When tabs **overflow** (`len(items) > 1` and `tabsTotalWidth(items) > rawBudget`):
    - Reserve **both** arrow slots upfront (`4` cols total: `"< "` fixed at the left edge `x` and `" >"` fixed right-aligned beside `" ▾ "` and `" + "` at `leftMax - reservedTail - 2`) **before** allocating or truncating visible tab segments!
    - This guarantees: (1) repeated clicks on `"< "` or `" >"` never shift buttons horizontally (preventing accidental clicks on `" ▾ "` or `" + "`), and (2) even on narrow mobile (`<= 28` cols) or desktop (`<= 36` cols) bars with long tab labels, `" >"` is never pushed off-screen while tabs are hidden.
    - Enabled arrows (`activePos > 0 || startIdx > 0` for `"< "`, `activePos < len(items)-1 || endIdx < len(items)-1` for `" >"`) render in bold `ensureContrast(a.pal.Subtext, a.theme.BarBg, a.pal.Text, pole, 3.0)` and register `hits.OnClick`. Boundary/disabled arrows (`activePos == 0 && startIdx == 0` or `activePos == len(items)-1 && endIdx == len(items)-1`) render dimmed in `a.theme.BarMuted` with a click-absorbing no-op hitbox so clicking past the end never falls through to select an adjacent tab.

---

## 3. Clickable Tab Overflow Scrolling (`tui/topbar.go`)

### 3.1 Scroll State (`tabScrollState` on `outerCompositor`)
Store a compact `tabScrollState` struct on `outerCompositor` (`23/29` fields, `0` fields/methods added to `tui.App`):
- `spaceKey string` (`machine + "\x00" + spaceID`)
- `lastActiveID string`
- `manual bool`
- `startIdx int`

### 3.2 Automatic Reset & Window Selection
1. **Auto-snap on active tab or space change:** Whenever `spaceKey` or `activeTabID` differs from the stored values (from keyboard shortcuts `prefix+n`/`p`/`1..9`, clicking a tab, new/close tab, dropdown selection, or switching spaces), reset `manual = false` so `selectTabWindowFixed(items, activePos, budget)` centers/keeps the active tab visible.
2. **Overflow gate (`tabsOverflow(items, rawBudget)`):** Returns `len(items) > 1 && tabsTotalWidth(items) > rawBudget`. A single long tab never displays scroll arrows.
3. **Manual scroll window (`selectTabWindowFromFixed(items, startIdx, budget)`):**
   - Clamps `startIdx` into `[0, len(items)-1]` against the post-arrow budget (`rawBudget - 4`).
   - Expands rightward (`endIdx++`) while `used + 1 + items[endIdx+1].width <= budget`.
   - If `endIdx == len(items)-1` and slack remains, pulls `startIdx` leftward (`startIdx--`) while additional tabs fit so closing a trailing tab never leaves dead space on the right.
   - If all tabs fit (`startIdx == 0 && endIdx == len(items)-1`), clears `manual = false`.
4. **Click, horizontal drag, and horizontal wheel handlers (`HitMap`):**
   - **Left arrow `"< "` (`uv.Rect(leftX, y, 2, 1)`):** Disabled (dimmed in `BarMuted` with a click-absorbing no-op hitbox) when `activePos == 0 && startIdx == 0`; otherwise bold and moves tab focus to the previous tab (`items[activePos - 1]` via `selectTabAndSync`, resetting `manual = false` so the newly active tab is visible; if already on tab 0 after a manual rightward drag, snaps the viewport back to tab 0).
   - **Right arrow `" >"` (`uv.Rect(rightX, y, 2, 1)`):** Disabled when `activePos == len(items)-1 && endIdx == len(items)-1`; otherwise bold and moves tab focus to the next tab (`items[activePos + 1]` via `selectTabAndSync`, resetting `manual = false`; if already on the last tab after a manual leftward drag, snaps the viewport back to the last tab).
   - **Horizontal drag on overflowing tab strip (`HitMap.OnDrag`):** When `overflows == true`, dragging horizontally across the visible tab strip `[tabsStartX .. tabMaxX)` (crossing a 3-cell horizontal drag threshold) smoothly scrolls the tab window left or right (natural swipe: drag left reveals tabs toward `>`, drag right reveals tabs toward `<`, stepping once per 4 cells dragged) without selecting or closing any tab. Releasing without crossing the drag threshold executes the pressed tab selection or `"× "` close (only if release remains on that target). Non-overflowing tab bars continue using direct click-on-press.
   - **Horizontal wheel (`HitMap.OnHWheel`):** When `overflows == true`, horizontal wheel over the tab strip scrolls right (`delta > 0`) or left (`delta < 0`).
   - Clicking an off-screen tab that was scrolled into view selects that tab (`SelectTab`), reconciles attachments, resizes panes, and resets `manual = false`.

---

## 4. Tab Switcher Vertical Context Menu (`tui/modal_tab_menu.go`)

### 4.1 Modal Integration & Non-Destructive Kitty Occlusion
Implement the dropdown as a lightweight `Modal` (`tabMenuModal`, `ID() = "tab_menu"`):
- `DimBackdrop() bool { return false }` so the terminal remains crisp like a native context menu (matching `scrollSearchModal`).
- Clicking `" ▾ "` toggles `tabMenuModal` open/closed (capturing the button's screen anchor `(anchorX, anchorY)`).
- Automatically participates in `HitMap` Z-order isolation (clicking outside the menu dismisses it without clicking underlying panes/buttons) and `renderFrame()` Kitty graphics occlusion (`Bounds(full)` added to `occluders` and cleanly restored on dismiss).
- If the viewport transitions to desktop (`!a.isMobile()`), the active space changes, or the space has `<= 1` tab, `tabMenuModal` closes cleanly in both `Draw` and `HandleKey`.

### 4.2 Anchor, Geometry & Compaction
- **Available bounds (`avail`):** On mobile, respects `mobileBottomBarHeight(full.Dy())` (never overlapping the mobile bottom menu bar); on desktop, stays within `full` (above desktop status bar when visible).
- **Menu size:**
  - Width: `min(max(20, maxRowLabelW + 6), max(12, avail.Dx()))`.
  - Height: `min(len(tabs) + 2, max(3, avail.Dy()))` (when framed with `drawStyledBox`; falls back to borderless when `avail.Dx() < 6 || avail.Dy() < 4`).
- **Positioning:**
  - Recomputes the `" ▾ "` button's current rendered position dynamically on every draw (stored on `outerCompositor` during `drawSegmentedTabs`) so resizing the terminal while the menu is open keeps it cleanly anchored directly under `" ▾ "`.
  - Anchored vertically immediately below the tab bar (`y = tabBarBottomY`), flipping above or clamping into `[avail.Min.Y .. avail.Max.Y - h]` if space below is insufficient.
  - Anchored horizontally right-aligned with the `" ▾ "` button (`x = anchorRightX - w`), clamped into `[avail.Min.X .. avail.Max.X - w]`.

### 4.3 Menu Rows, Styling & Interaction
- Lists every tab in the active space in tab order:
  - Leading active marker (`"● "` or bold `mp.activeFg`/`mp.activeBg` indicator for the currently active tab; cursor row uses `mp.cursorBg`/`mp.cursorFg` `>= 4.5:1`).
  - Optional leading working-agent spinner (`workingSpinnerGlyph`, honoring `animate_spinner` and `icon_style = "off"`) when `tabHasWorkingAgent` is true.
  - Every row is 1-based numbered (`"<idx+1>:<name>"`, including tabs `10+` so multiple same-named tabs remain distinguishable) with full label up to menu width (plus `" ⤢"` when active & zoomed).
- Vertical scrolling (`listScroll` + `drawModalVScroll`) when `len(tabs) > visibleRows`.
- **Identity-safe mouse selection & wheel:** Captures `(machine, spaceID, tabID)` per drawn row; clicking selects the tab if it still exists (`SelectTab`, clears `panels.focus`, reconciles attachments, resizes panes) and closes the menu. Register `hits.OnWheel` **after** per-row `hits.OnClick` so wheel events work over menu rows, updating both `scroll` and `cursor` (`modalListScrollCursor`) so redraws never snap scroll back. Clicking the `" ▾ "` button while open closes the menu cleanly.
- **Keyboard navigation:**
  - `j`/`k` / `Down`/`Up` / `PgUp`/`PgDn` / `Home`/`End`: move highlight cursor.
  - `Enter` / `Space`: select highlighted tab and close menu.
  - `1`–`9` (lock-bit-safe plain digits): immediately select tab `1..9` (if present) and close menu.
  - `Esc` / `q`: close menu without changing tab.

---

## 5. Architecture & Guardrails

- **AST & LOC budgets (`arch_test.go`, `task layout:check`):**
  - `tui.App`: **0 new fields, 0 new methods, 0 new free functions taking `App`/`*App`** (`14/29` fields, `60/60` methods).
  - `outerCompositor`: `+1` field (`tabScroll tabScrollState`, `23/29` fields).
  - All `.go` files `<= 800` LOC (`tui/modal_tab_menu.go` new ~240 LOC; `tui/topbar.go` currently 434 LOC).
- **Canonical spec sync:** Update `specs/tui/tab.md` (§4.3, §5, §6, §7), `specs/tui/responsive.md` (§2 Workspace Tab Bar), and `specs/tui/input-and-mouse.md`.
