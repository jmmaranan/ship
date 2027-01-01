# TUI Workspace Tab Bar Design Specification

Canonical layout, labeling, styling, overflow, and interaction specification for the **workspace tab bar** in **ship** (`tui/topbar.go`, `tui/surface.go`, `tui/actions.go`, `tui/mobile.go`).

> [!NOTE]
> Tabbed modal dialogs (`hubModal`: `[ Search ] [ Keybinds ] [ Settings ]`) are specified separately in [`specs/tui/tabs.md`](./tabs.md).

---

## 1. Frame, Placement & Responsive Height

- **Placement (`tui/surface.go`):**
  - Anchored at the top of the main workspace column (`layout.tabBar`), spanning `availW` between optional left `sideGap` and right `drawerGap` (or full viewport width on mobile).
  - Hidden (`0` rows; panes reclaim those rows cleanly on desktop and mobile) when `cfg.ShowTabBar == false`.
  - Skipped if `area.Empty() || area.Dx() < 4` (and omitted while tablet split-viewer mode yields the main column).
- **Responsive height:**
  - **3-row Bento box (`bodyH >= 7`, `boxed = area.Dy() >= 3`):** Draws a styled box (`drawStyledBox` honoring `cfg.BorderStyle`: `rounded`, `square`, or `none`, `theme.Hairline` border on `theme.BarBg`). Controls and tabs render on the center row (`area.Min.Y + 1`) inset horizontally to `[area.Min.X + 1 .. area.Max.X - 1)`.
  - **1-row compact fallback (`bodyH < 7`):** Draws a borderless 1-row `theme.BarBg` strip spanning the full `[area.Min.X .. area.Max.X)` on `area.Min.Y`.

---

## 2. Sidebar & Drawer Toggles (Desktop / Tablet)

Both edge toggles use `sidebarToggleW = 4` (`" << "` or `" >> "`) in `pal.Subtext` on `theme.BarBg` without vertical divider walls, and are **omitted on mobile**:

- **Left sidebar toggle (`drawTabBarLeftToggle`):**
  - Shown when `!isMobile() && frame.maxX - frame.minX >= 14`.
  - Displays `" << "` when the left sidebar is currently rendered (`isSidebarRendered()`), or `" >> "` when collapsed/hidden.
  - Clicking toggles `cfg.SidebarVisible`, calls `panels.reconcileFocus()`, and resizes panes.
  - Followed by a 1-column `theme.BarBg` breathing gap before the first tab so two spaces separate the toggle from the first tab label.
- **Right drawer toggle (`drawTabBarRight`):**
  - Shown when `!isMobile() && frame.maxX - frame.minX >= 5`, anchored flush to `frame.maxX - 4`.
  - Displays `" >> "` when the right drawer is currently rendered (`isDrawerRendered()`), or `" << "` when closed.
  - Clicking toggles `panels.drawerOpen` (forcing a fresh `drawer.maybeRefresh()` on open), reconciles panel focus, and resizes panes.

---

## 3. Tab Labels, Overrides & Zoom Indicator

### 3.1 Name Resolution (`resolvedTabName`, `resolvePaneShortLabel`)
1. **Explicit tab name (`tab.Name`):** Used directly whenever `tab.Name != ""` and `!isAllDigits(tab.Name)` (purely numeric names such as `"1"` fall through so live terminal titles/programs remain visible).
2. **Dynamic active-leaf resolution (`resolvePaneShortLabel`):** Resolves the tab's focused leaf (`tb.Root.DescendFocus()`) in priority order:
   1. `term.Labels[ship.LabelTitle]` (`herdr.title`, set via `rename_pane`)
   2. `*term.Name`
   3. Detected program `shortName` (`detectProgram`)
   4. `term.DisplayName()`
3. **Empty/unnamed fallback:** Falls back to the 1-based tab index string `num` (`"1"`, `"2"`, ...).

### 3.2 Compact Formatting (`segmentedTabLabel`)
- The resolved base name is truncated to **14 display columns** (`truncateText(name, 14)`).
- **Tabs 1–9 (`idx < 9`):** Prefixed as **`"<num>:<name>"`** (e.g., `1:claude`, `2:zsh`) when `name != num`.
- **Empty / index-only tab (`name == num`):** Renders **`"1"`** (never `"1:1"`).
- **Tabs 10+ (`idx >= 9`):** Omit the numeric index prefix and render `<name>` only (matching the `prefix+1..9` direct-jump keybindings).
- **Zoom suffix:** When `isActive && session.IsZoomed()`, appends **`" ⤢"`** to the active tab label.

---

## 4. Pill Styling, Contrast & Hitboxes

Tabs are separated by a **1-column `theme.BarBg` gap** with **no `│` separator walls**.

### 4.1 Active Tab Segment (`drawActiveTabSegment`)
- **Width:** `ansi.StringWidth(label) + 5` (`" " + label + "  × "`), plus `+2` columns when the tab contains a live working coding agent (`workingSpinnerGlyph` + `" "`).
- **Styling & contrast:** Filled with `pal.Focus` background and bold `contrastInk(pal.Focus)` foreground (**`>= 4.5:1`** WCAG contrast across all themes). Leading spinner draws in bold `contrastInk(pal.Focus)` when `seg.w >= 7`.
- **Close button (`×`):** When `seg.w >= 5`, reserves the rightmost 2 columns (`closeW = 2`) for `"× "`; title draws after the left pad / optional spinner truncated to fit cleanly.
- **Split hitboxes:**
  - Body `[seg.x .. seg.x + max(1, seg.w - closeW))`: clears `panels.focus`, selects the tab (`SelectTab`), reconciles attachments, and resizes panes.
  - Close `[seg.x + seg.w - 2 .. seg.x + seg.w)`: closes that specific tab (`closeTabByID(machine, tabID)`).

### 4.2 Inactive Tab Segment (`drawInactiveTabSegment`)
- **Width:** `ansi.StringWidth(label) + 4` (`"  " + label + "  "`), plus `+2` columns when the tab contains a live working coding agent (`workingSpinnerGlyph` + `" "`).
- **Styling & contrast:** Filled with `theme.BarBg` background and regular `pal.Subtext` foreground (**`>= 3.0:1`** contrast). Leading spinner draws in bold `workingSpinnerFg` (`>= 4.5:1` against `BarBg`) when `seg.w >= 6`.
- **Padding:** 2-column left pad (degrading to 1 column when `seg.w < 5`).
- **Hitbox:** Full segment width selects the tab, clears `panels.focus`, reconciles attachments, and resizes panes.

### 4.3 New Tab Button (`+`)
- Reserved (`plusW = 3`, `" + "`) whenever at least **10 columns** remain (`leftMax - x >= 10`).
- Rendered immediately after the last visible tab (or right overflow indicator `" ›"`) in bold `theme.GreenOnSubtle` on `theme.BarBg`.
- Clicking invokes `sync.actionNewTab()`.

---

## 5. Horizontal Overflow & Sliding Window (`selectTabWindow`)

- When the active space's tabs exceed `tabBudget`, `selectTabWindow` anchors on `activePos` and expands outward—alternating right (`endIdx + 1`) then left (`startIdx - 1`)—until adding another tab plus required overflow indicators would exceed `tabBudget`.
- **Overflow indicators (`theme.BarMuted` on `theme.BarBg`):**
  - Left overflow (`startIdx > 0`): reserves 2 columns for `"‹ "` before the first visible tab.
  - Right overflow (`endIdx < len(items) - 1`): reserves 2 columns for `" ›"` after the last visible tab.
- **Extreme narrow clamp:** If even the active tab alone exceeds `tabBudget`, `segW` clamps to `tabMaxX - x` and truncates its label with `"…"`.

---

## 6. Mobile Tab Bar Behavior (`tui/mobile.go`, `tui/panes.go`)

- Rendered above the single active pane whenever `panels.focus == panelNone`; replaced by the full-screen panel or viewer when `SPACES`, `HERD`, `FILES`, `CHANGES`, `FILE VIEWER`, or `DIFF VIEWER` is open.
- Uses the same 3-row (`bodyH >= 7`) / 1-row (`bodyH < 7`) responsive height contract.
- Omits desktop left/right sidebar and drawer toggles (`<<`/`>>`) so the entire row is dedicated to workspace tabs and `" + "`.
- Multi-pane tabs on mobile surface their pane position (`"1/2"`, `"2/2"`) as a clickable pill in the pane card's top-right header (`specs/tui/pane.md` §2.3 & §7), cycling panes via `cycleMobilePane`.

---

## 7. Keyboard & Mouse Interactions

| Input | Action | Behavior |
| --- | --- | --- |
| `prefix+c` / click `" + "` | `new_tab` | Creates and focuses a new tab in the active space |
| `prefix+n` / `prefix+p` | `next_tab` / `prev_tab` | Cycles tabs in the active space with wrap-around (clears `panels.focus`) |
| `prefix+1` .. `prefix+9` | `select_tab` (`index: "1".."9"`) | Selects 1-based tab `1..9` in the active space (clears `panels.focus`) |
| `prefix+shift+x` | `close_tab` | Closes active tab (on mobile while a panel is focused, dismisses the panel back to `panelNone` instead) |
| `prefix+shift+t` | `rename_tab` | Opens rename modal to set or clear explicit `tab.Name` |
| `prefix+z` | `toggle_zoom` | Toggles active pane zoom, updating the `" ⤢"` suffix on the active tab |
| Click tab body | Select tab | Clears `panels.focus`, selects tab, reconciles attachments, resizes panes |
| Click active tab `"× "` | Close tab | Closes that tab by ID (`closeTabByID`) |
| Click `" << "` / `" >> "` | Toggle rail/drawer | Desktop/tablet only; toggles left sidebar or right drawer visibility |
