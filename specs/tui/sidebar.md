# TUI Sidebar & Code Drawer Design Specification

Canonical layout, visual, grouping, scrolling, filtering, viewer, and mobile navigation specification for the **left sidebar** (`SPACES`, `HERD`), **right code drawer** (`FILES`, `CHANGES`, `FILE VIEWER`, `DIFF VIEWER`), and **mobile bottom menu bar** in **ship** (`tui/sidebar.go`, `tui/spaces_tree.go`, `tui/herd.go`, `tui/drawer.go`, `tui/changes_tree.go`, `tui/viewer*.go`, `tui/diff_*.go`, `tui/list_filter.go`, `tui/panel_nav.go`, `tui/mobile.go`, `tui/surface.go`).

---

## 1. Columns, Responsive Breakpoints & Resizing

### 1.1 Outer Column Layout (`tui/surface.go`)
- Side columns render only when `bodyH >= minColumnRows (6)`.
- **Left Sidebar (`SPACES` + `HERD`):**
  - Default width `28` cols (`cfg.SidebarWidth`), shown when `SidebarVisible && SidebarWidth > 0 && availW >= SidebarWidth + 1 + 24`.
  - Separated from the main column by a 1-col `sideGap`.
  - **2-col drag-resize zone:** Spans `[side.Max.X - 1 .. side.Max.X + 1)` (sidebar right border + 1-col gap), clamping `SidebarWidth` to **`[18, min(60, width - 25)]`**. A click without horizontal movement focuses `SPACES` or `HERD` according to press Y.
- **Right Code Drawer (`FILES` + `CHANGES`):**
  - Default width `28` cols (`drawerWidth`, clamped **`[20, 56]`**), shown when `drawerOpen && min(drawerWidth, availW - 1 - 28) >= 20`.
  - Separated from the main column by a 1-col `drawerGap`.
  - **2-col drag-resize zone:** Spans `[drawerGap.Min.X .. drawerGap.Min.X + 2)` (1-col gap + drawer left border). Non-drag clicks focus `FILES` or `CHANGES`.

### 1.2 Responsive Breakpoints (When `FILE VIEWER` or `DIFF VIEWER` Is Open)

| Viewport Width | Tier | Column Layout |
| --- | --- | --- |
| `>= 140` cols (`desktopRailViewerMin`) | **Desktop Wide** | `[Left Rail]` \| `[TabBar + Panes (>= 28)]` \| `[Drawer List (24..28)]` \| `[Viewer (~44%, min 32/24)]` (left rail kept when `SidebarVisible` and `availW >= SidebarWidth + 1 + 90`) |
| `110 .. 139` cols (`desktopViewerMinCols` .. `139`) | **Desktop Auto-Tuck** | Left rail auto-tucks; `[TabBar + Panes (>= 28)]` \| `[Drawer List (24..28)]` \| `[Viewer]` |
| `80 .. 109` cols (`mobileBreakpointCols` .. `109`) | **Tablet Split** | `[Drawer List (24..26)]` \| 1-col gap \| `[Viewer (remaining)]` (main panes yield while viewer is open) |
| `< 80` cols (or `layout_mode = "mobile"`) | **Mobile** | Single full-body `mobilePanel` above the mobile bottom menu bar (`3` rows when `full.Dy() >= 14` with 1-row `BarBg` top and bottom spacers; `1` row at `5..13`; omitted below `5`); opening a file or diff replaces the list with full-screen `FILE VIEWER` / `DIFF VIEWER` |

### 1.3 Vertical Box Allocation & Fold Chevrons
- Each desktop/tablet column stacks two rounded Bento boxes (`SPACES`/`HERD` on the left; `FILES`/`CHANGES` on the right).
- **Fold chevrons (`" < "` expanded, `" > "` folded; omitted on mobile):** Right-aligned 3-col hitboxes at `innerX + innerW - 3` on each box's header row (`box.Min.Y + 1`). Folded boxes collapse to **3 rows** (`foldedH = 3`).
- **Unfolded split (`h >= 6`):**
  - Left column (`allocateSidebarBoxes`): `SPACES` takes `minBox .. max(minBox, h*2/5)` sized to `visualRowCount + padChrome` (`minBox = 5, padChrome = 4` when `h < 19`; `minBox = 6, padChrome = 5` when `h >= 19`), reserving at least `minBox` for `HERD`.
  - Right column (`allocateDrawerBoxes`): `FILES` takes `max(minBox, h*3/5)` (`minBox = 5`, or `6` when `h >= 19`), reserving at least `minBox` for `CHANGES`.
  - When `h < 6`, only the top box (`SPACES` or `FILES`) draws.

---

## 2. Bento Frame, Padding & Visual States

- **Borders & surfaces:**
  - `SPACES`, `HERD`, `FILES`, and `CHANGES` draw styled boxes (`drawStyledBox`, honoring `cfg.BorderStyle`: `rounded` `╭─╮│╰─╯`, `square` `┌─┐│└─┘`, or `none`) on `theme.RailBg`.
  - `FILE VIEWER` and `DIFF VIEWER` draw styled boxes (`drawStyledBox`, honoring `cfg.BorderStyle`) on `theme.CanvasBg`.
  - Focused panel uses `pal.Focus` for both border and bold header title; unfocused panels use `theme.Hairline` border and `pal.Text` title.
- **Inner content rect (`panelContentRect`):**
  - Horizontal inset: `x = box.Min.X + 2`, `w = box.Dx() - 4` when `box.Dx() >= 8` (1-col breathing margin inside borders); otherwise `box.Min.X + 1, box.Dx() - 2`.
  - Vertical inset: on normal viewports (`comp.height >= 20`), 1-row top spacer below the header (`y = box.Min.Y + 3`) and 1-row bottom spacer (`visible = (box.Max.Y - 2) - y` when `Dy >= 6`; omits bottom spacer when `Dy == 5`). On compact viewports (`comp.height < 20` or `Dy == 4`), content starts directly at `box.Min.Y + 2`.
- **Row highlight hierarchy:**
  1. `theme.CursorRowBg` (bold `pal.Text`, `theme.CursorMuted` subtitles) — keyboard cursor in focused panel.
  2. `theme.ActiveRowBg` (bold `pal.Text`, `theme.ActiveMuted` subtitles) — active space/tab/pane/terminal (or collapsed group containing the active item).
  3. `theme.RailRedSubtle` (`theme.RailRedFg` accents) — blocked/error live terminal in `HERD`.
  4. `theme.RailBg` — default rail row.

---

## 3. Grouped Lists, `+2` Indentation & Spacer-Aware Scrolling

### 3.1 Section Headers, `+2` Indent & Blank Spacers
Consistent with [`specs/tui/modal.md`](./modal.md), grouped sidebar sections follow a single indentation and spacing contract:

- **Group headers** start at **`d.x + 1`**: `"▾ "`/`"▸ "` chevron + optional category icon + bold uppercase label + `" (N)"` count.
- **Items under a group** indent **`+2` columns** relative to their header (**`d.x + 3`**):
  - In `SPACES`: `chevX = d.x + 1 + r.depth * 2` (`depth = 0` for group headers or flat unpinned spaces; `depth = 1` for spaces under `PINNED`/`OTHERS`; stepping `+2` for tabs and panes).
  - In `HERD`: item lead starts at `d.x + 3`, aligning each terminal's triage glyph vertically beneath the group header's category icon (`d.x + 1` `"▾ "` + `d.x + 3` icon).
- **Display-only 1-row blank spacers (`drawSidebarSpacer`):**
  - Every non-first group header (`i > start && isGroup(i)`) is preceded by a **1-row non-selectable blank spacer** filled with `theme.RailBg` that absorbs clicks.
  - Spacers are never cursor targets and never appear at the very top of the scroll viewport (`i == start`).

### 3.2 Spacer-Aware `listScroll` (`tui/sidebar.go`)
- `panelVisualFit(start, total, visible, isGroup)` accounts for spacer rows (charging `2` visual rows for every non-first group header) and reserves the bottom row for `"↓ +N more"` whenever remaining rows overflow.
- `panelMaxStart(total, visible, isGroup)` computes the smallest `start` index whose tail fits completely inside `visible`.
- `listScroll.syncWithSpacers` tracks `(offset, manual, syncNext, lastActive)`:
  - Resets `manual = false` when `activeKey` changes and ensures the active item is visible.
  - On keyboard navigation (`syncNext = true`), keeps the cursor visible above any `"↓ +N more"` footer (`ensureSpacerTarget`).
  - Preserves manual scroll offset during passive redraws when `manual == true`.
- **Vertical scrollbars (`023`, `tui/vscroll.go`):** `SPACES`, `HERD`, `FILES`, and `CHANGES` render a shared 1-col vertical scrollbar (`│` track + bold `┃` thumb, both `>= 3.0:1` on `RailBg`, reusing `modalVScrollGeometry`) at the rightmost column of the list body (`w >= 8`, below any active filter bar) whenever content overflows (`maxStart > 0`). Row content, cursor fills, badges, and `"↓ +N more"` shrink by 1 col (`rowW = w - 1`). Dragging the thumb maps proportionally to `[0 .. maxStart]` (using `panelMaxStart` on spacer-bearing `SPACES`/`HERD`), clicking the track pages by `max(1, visible - 1)`, and manual scrollbar moves clear `syncNext` (and mark `manual = true` on spacer-bearing lists) without triggering row clicks; mouse wheel covers the full panel including the scrollbar.
- `listScroll.wheelWithSpacers` sets `manual = true` and clamps `offset` within `[0, panelMaxStart]` using bounded step `max(1, min(3, visible - 1))`.

### 3.3 `SPACES` Tree (`tui/spaces_tree.go`)
- **Header:** `"SPACES"`, total space count, clickable `" + "` (`theme.GreenOnSubtle`) to run `actionNewSpace`, active space preview when folded, and fold chevron (desktop/tablet).
- **Grouping:** When any space has `Pinned == true`, renders collapsible `PINNED` (`★` / `\uf005`) and `OTHERS` groups; otherwise renders spaces flat at `depth = 0`.
- **Tree hierarchy:** `Group` → `Space` (remote spaces prefix `"◦ "`, right-aligned tab count + optional working agent spinner) → `Tab` (right-aligned pane count when `> 1` + optional working agent spinner) → `Pane` (triage glyph + program icon + name + right-aligned local ID when `w >= 16`).
- **Working agent indicator (`tui/working_indicator.go`):** Agents-only (`IsLive() && !IsLost() && isAgentTerminal && TriageState() == triageWorking`). Space and expanded tab rows render the bold Braille spinner (`workingSpinnerFg`, `>= 4.5:1` against `RailBg`/`ActiveRowBg`/`CursorRowBg`) immediately left of the count (or trailing edge on single-pane tabs) whenever `>= 4` label columns remain, even when `icon_style = "off"`, keeping chevron hitboxes untouched.
- **Click targets:** Clicking a space or tab's chevron (`[chevX .. chevEnd)`) toggles `spaceExpanded`/`tabExpanded` without switching tabs; clicking elsewhere on the row activates it (and exits the panel on mobile).
- **Keys:** `j`/`k`/`Up`/`Down`/`g`/`G`/`Home`/`End`, `h`/`Left` (collapse → parent → fold box), `l`/`Right` (expand → first child → activate), `Enter` (activate & focus pane), `*` (toggle pin), `n` (new space).

### 3.4 `HERD` Priority Triage List (`tui/herd.go`)
- **Header:** `"HERD"`, live terminal count, and fold chevron (desktop/tablet).
- **Sorting & grouping:** Includes all live terminals plus mounted exited panes, sorted by triage priority (`blocked/error` 10 → `done` 20 → `working` 30 → `lost` 40 → `idle` 50 → `exited` 60, with `-1` pin boost) into non-empty collapsible groups: `PINNED` (`★`), `AGENTS` (`◈`), `TERMINALS` (`❯`). Sub-terminals with an in-group `Parent` nest with `├ ` / `└ ` connectors up to `maxHerdNestDepth = 4` (cycle-safe).
- **Collapsed alert badge:** Collapsed groups with `blockedCount > 0` show right-aligned `"! N "` in bold `theme.RailRedFg`.
- **Row metadata:** Triage glyph (`!`, `●`, animated vertically-centered Braille spinner `⠖⠒⠲⠰⠴⠤⠦⠆`, `?`, `×`, `○`), program icon, name, and right tag (`" wait"` when blocked & `w >= 20`; `" N%"` when working with progress & `w >= 18`; `" <localID>"` when `w >= 18`).
- **`AGENTS (N)` chevron vs. label click split (`registerHerdGroupHits`):**
  - Clicking the chevron hitbox **`[d.x .. d.x + min(3, d.w))`** toggles `herdGroupCollapsed["agents"]`.
  - Clicking the label hitbox **`[d.x + 3 .. d.x + d.w)`** opens the Agents Kanban board modal (`openBoardModal()`).
  - `PINNED` and `TERMINALS` headers toggle collapse across the entire row width.
- **Keys:** `j`/`k`/`Up`/`Down`/`g`/`G`, `h`/`Left` (jump to parent group → collapse group → fold box), `l`/`Right` (expand/descend group or focus terminal), `Enter` (toggle group or focus/mount terminal & return to pane), `Space` (toggle group), `*` (toggle pin), `u` (mark seen).

---

## 4. Right Code Drawer: `FILES`, `CHANGES` & Viewers

### 4.1 `FILES` & `CHANGES` Panels (`tui/drawer.go`, `tui/changes_tree.go`)
- **Context & scoping:** Async snapshots track the active local terminal's reported/effective CWD (with generation guards `gen`/`filesGen` and cursor retention across reloads). Switching to a remote machine closes open viewers, resets drawer state, and displays `"(remote workspace)"`.
- **Desktop drawer & viewer zoom (`021`, `gh#17`):** On desktop/tablet (`!isMobile()`), pressing unmodified `z`, invoking `prefix+z` (`toggle_zoom`) while focused in `FILES`/`CHANGES`/`FILE VIEWER`/`DIFF VIEWER`, running `toggle_drawer_zoom`, or clicking the `" ⤢ "` (`" Z "` when `icon_style = "off"`) header pill expands the drawer (+ open viewer) across the full workspace width, yielding left rail, tab bar, and terminal panes while preserving unzoomed PTY dimensions and occluding terminal Kitty placements. Closing the drawer or moving focus back to a pane/`SPACES`/`HERD` automatically clears `drawerZoomed` and rehydrates Kitty graphics.
- **Live auto-refresh (`020`, `gh#9`):** While the outer window is focused, local `cwd` is non-empty, and at least one drawer panel is visibly unfolded (desktop/tablet: `drawerOpen && (!filesFolded || !changesFolded)`; mobile: `focus == panelFiles || focus == panelChanges`), `drawerState` polls every `2s` (`drawerPollInterval`) with adaptive backoff up to `15s` (`drawerMaxBackoff`) on slow/timed-out repos and caches validated `repoRoot`/`gitPrefix` (1 `git status` subprocess instead of 3 on steady-state refreshes). Debounced (`250ms`) event triggers also fire on outer focus regain (`uv.FocusEvent`), agent transitions (`done`/`blocked`/`error`), and unfolding `FILES`/`CHANGES`. When hidden, both boxes folded, remote, or blurred, the poll ticker stops completely (zero idle CPU). Unchanged background polls suppress frame redraws, never flicker `"loading…"`, and preserve manual wheel scroll offsets.
- **`FILES`:** Expandable directory tree (`▸ `/`▾ `, `+2` cols per depth). Clicking a directory toggles expansion (and updates an already-open viewer); clicking a file opens `FILE VIEWER` (focusing it on mobile). Keys: `h`/`l`/`Enter`, `/` filter, `@` send `@relPath` ref, `e` open in `$VISUAL`/`$EDITOR` in a new tab, `O` open externally, `r` force refresh.
- **`CHANGES`:** Hierarchical git status tree (flattened while `/` filter is active). Header displays `"CHANGES"`, truncated branch name, and—when review comments exist (`total > 0` and width permits)—clickable `" Send N "` (`pal.Focus` pill) and `"Clear"` controls. Directory rows show chevron, optional `"?? "` when all descendants are untracked, `"name (count)"`, and right-aligned comment badge; file rows show colored status code (`A`/`?` green, `D` red, others yellow), name, and comment badge. Keys: `Enter`/`l` open `DIFF VIEWER`, `h` collapse/parent/fold, `f` reveal in `FILES` (auto-expanding parent dirs), `@` send ref, `e` edit, `O` open external, `/` filter, `S` send all review comments, `r` refresh.

### 4.2 `FILE VIEWER` (`tui/viewer.go`, `tui/viewer_render.go`, `tui/viewer_image.go`)
- **Content modes:** Syntax-highlighted source (with line-number gutter), async Glamour-rendered Markdown/HTML (auto-falling back to Source mode with an error toast on timeout/complexity limit), binary/directory summaries, and image preview (aspect-preserving Kitty graphics `DirectPlacement` at `Z = 10` when confirmed, or 24-bit half-block `'▀'` mosaic fallback).
- **Header:** Mobile prepends a clickable `" ← Back "` pill (`contrastInk(pal.Focus)` on `pal.Focus`). Right-aligned pills: `Rendered`/`Source` (`v`), `Browser` (`b`, HTML when `terminal-browser` is available), `Wrap` (`w`, default `false` on desktop/tablet and `true` on mobile), `@Ref` (`@`).
- **Selection & footer:** `V`/`Space` or vertical mouse drag highlights a line range (`pal.SurfaceHi`) and sends `@relPath:L<start>-L<end>` via bracketed paste on `@`. Footer (`inner.Dy() >= 4`) displays `L<cur>/<total>` (or `Rendered · N% · v source for :L`), `· truncated`, `· sel L..-L..`, and `· col +N`.

### 4.3 `DIFF VIEWER` (`tui/diff_review.go`, `tui/diff_render.go`, `tui/diff_comments.go`)
- **Rendering:** Dual old/new line-number gutter with `+`/`-`/`│` markers, tinted add (`GreenSubtle`), delete (`RedSubtle`), and hunk (`FocusSubtle`) rows with contrast-checked syntax spans (`minPillContrast = 4.5` for diff text/markers, `minMutedContrast = 3.2` for muted metadata).
- **Responsive header pills (`pillFull` → `pillTight` → `pillCompact`):** Automatically compacts (`" Staged "` → `"Staged"` → `" S "`, `" ← Back "` → `" ← "`) so at least 8 title columns remain. Pills cover `Staged`/`Unstaged` (`s`), `Wrap` (`w`), `@Ref` (`@`), `+Comment` (`c`), `Send N` (`S`), and `Clear`.
- **Inline review comments:** `c` opens an inline composer bar in the footer (up to `500` runes, with draft persistence); saved comments render as wrapped `FocusSubtle` cards (`◈ [L..]`) beneath anchored diff lines; `d` deletes at cursor; `S` sends all comments to the active pane; `[/]` jumps between hunks.

---

## 5. Inline `/` Filter & Search Bars

### 5.1 `FILES` & `CHANGES` Filter Bars (`tui/list_filter.go`)
- Independent per-panel buffers capped at `maxInlineQueryRunes = 128`; control characters are stripped on key and paste input.
- Rendered on the top row of the panel list whenever `editing || query != ""`:
  - **Editing (`CursorRowBg`):** Bold `"/ <query>▏"` on the left, right-aligned `matched/total`.
  - **Locked (`ChipBg`):** Bold `"/<query>"`, `matched/total`, and clickable `" ×"` clear control.
- **Lifecycle:** `/` opens editing (refusing with an informational toast if remote, folded, empty, errored, or too short); `Enter` locks the filter; `Ctrl+U` clears input; `Esc` while editing cancels and restores `originPath` cursor (and file preview); `Esc` while locked (or clicking `" ×"`) clears the filter while preserving the currently highlighted item.

### 5.2 Viewer & Diff Inline Search (`tui/viewer_search.go`, `tui/diff_render.go`)
- Rendered in the 1-row footer (`inner.Max.Y - 1`) whenever `editing || query != ""`.
- Active match highlights in bold `contrastInk(pal.Focus)` on `pal.Focus`; other matches use underlined `YellowSubtle`.
- `n`/`N` cycle matches (wrapping around and scrolling horizontally via `ensureVisibleCols` when unwrapped); `Esc` while editing restores `(originRow, originScroll, originHOffset)`; `Esc` while locked (or clicking ` × `) clears search.
- Searching rendered Markdown/HTML refuses with `"Press v for Source mode to search"`.

---

## 6. Unwrapped Horizontal Scrollbars (`tui/viewer_hscroll.go`)

- **Activation (`shouldShowHScroll`):** Displayed in `FILE VIEWER` and `DIFF VIEWER` **only** when unwrapped (`canHScroll()`), `inner.Dy() >= 5` (>= 3 body rows + 1 scrollbar + 1 footer), and `maxWidth > viewWidth`.
- **Geometry & glyphs:** Drawn on row `inner.Max.Y - 2` aligned to the text column `[inner.Min.X + gutterW .. inner.Max.X)` (minimum width `5` cols):
  - Left arrow `"◂"`, track `"─"` (`CanvasMuted`), bold thumb `"━"` (`pal.Focus`, min width `2` cols, or `1` when `trackW <= 2`), right arrow `"▸"`. All glyphs pass `>= 3.2:1` contrast against `CanvasBg`.
- **Mouse interaction:**
  - Click `◂`/`▸`: scroll by `±4` cols (`hScrollStepCols = 4`).
  - Click track outside thumb: page by `±max(4, viewWidth/2)`.
  - Drag thumb: uses grab-offset (`sx - thumbStart`) with zero jump on press and ignores clicks without horizontal motion.
  - Wheel: `HitMap.OnHWheel` covers body + scrollbar rows for `MouseWheelLeft`/`Right` and `Shift+WheelUp`/`Down` (`±4` cols).
- **Keyboard interaction:** `l`/`Right` (+4), `h`/`Left` (-4 while `offset > 0`, otherwise exits focus left to `FILES`/`CHANGES` or closes on mobile), `L`/`Shift+Right` (+half-view), `H`/`Shift+Left` (-half-view), `0` (col 0), `$` (`maxOffset`). Footer appends `" · col +N"` when `offset > 0`.

---

## 7. Dismiss Rules & Focus Navigation (`tui/list_filter.go`, `tui/panel_nav.go`)

- **Lock-bit-safe `isPlainQ(k)`:** Matches `k.Code == 'q'` only when `k.Mod &^ (ModCapsLock | ModNumLock | ModScrollLock) == 0` (rejects `Shift`/`Ctrl`/`Alt`/`Super`/`Meta`/`Hyper`), and is never evaluated while an inline filter, search, or comment editor is active.
- **Layered `Esc` vs. `q` on Desktop / Tablet:**
  - In `FILE VIEWER` / `DIFF VIEWER`: `Esc` cancels inline edit → clears locked search → closes viewer (focus returns to `FILES`/`CHANGES`); plain `q` closes the viewer immediately.
  - In `FILES` / `CHANGES`: `Esc` cancels active filter edit (restoring origin) → clears locked filter (preserving selection) → closes any open desktop/tablet viewer/diff → hides the drawer (`drawerOpen = false`, `focus = panelNone`); plain `q` hides the drawer and closes any open viewer immediately.
  - In `SPACES` / `HERD`: `Esc` or plain `q` hides the left sidebar (`SidebarVisible = false`, `focus = panelNone`).
- **1-press dismiss on Mobile:**
  - After clearing any active filter/search on `Esc`, `Esc` or plain `q` in any panel closes it (and any open viewer) directly back to `panelNone` without modifying desktop `SidebarVisible` or `drawerOpen`.
  - `Backspace` inside mobile `FILE VIEWER` or `DIFF VIEWER` closes the viewer back to `FILES` or `CHANGES`.
- **Desktop/Tablet `Tab` / `Shift+Tab`:** Cycles `visiblePanels()` in order: `SPACES → HERD → FILES → [FILE VIEWER] → CHANGES → [DIFF VIEWER]`.

---

## 8. Mobile Bottom Menu Bar (`tui/mobile.go`, `tui/compositor.go`)

- **Position & layering:** Height comes from `mobileBottomBarHeight(full.Dy())`: `3` rows when `full.Dy() >= minMobileMenuSpacerRows (14)` (1-row `theme.BarBg` top breathing spacer on `full.Max.Y - 3`, centered pills on `full.Max.Y - 2`, 1-row `theme.BarBg` bottom breathing spacer on `full.Max.Y - 1`), `1` row when `full.Dy()` is `5..13` (`full.Max.Y - 1`), and omitted below `5`. Horizontal padding reserves `mobileMenuPadX = 1` cell of `theme.BarBg` on both left and right (`innerW = area.Dx() - 2`), so pills never paint into `area.Min.X` or `area.Max.X - 1`. Each pill's hitbox spans `uv.Rect(x, area.Min.Y, w, area.Dy())` across all 3 rows so tapping the spacer cell directly above or below a pill activates it, while side margins/padding columns and inter-pill gaps remain absorbed no-ops. Drawn **above** open modals.
- **All-modal tap handling:** Tapping `FILES`/`CHANGES` while ANY modal (`len(a.input.modals) > 0`) is open dismisses the modal and focuses the tapped panel on the first tap instead of toggling it off.
- **Centered 6-pill bar:** `[⠖ N] [! N] [● N] [SEARCH] [FILES] [CHANGES]` (replaces `[SPACES]` and `[AGENTS]`).
  - Dynamic 4-tier width-fit cascade (`buildMobileMenuButtons`, picking the richest tier fitting `availW`):
    1. Tier 1 (`gap = 1`): `" ⠖ 2 "`, `" ! 1 "`, `" ● 3 "`, `" SEARCH "`, `" FILES "`, `" CHANGES "`
    2. Tier 2 (`gap = 1`): `"⠖ 2"`, `"! 1"`, `"● 3"`, `"SEARCH"`, `"FILES"`, `"CHANGES"`
    3. Tier 3 (`gap = 1`): `" 2 "`, `" 1 "`, `" 3 "`, `"SRC"`, `"FIL"`, `"CHG"`
    4. Tier 4 (`gap = 1` → `0`): `"2"`, `"1"`, `"3"`, `"SRC"`, `"FIL"`, `"CHG"`
  - Agent-only triage counts via `mobileAgentTriageCounts(sess)` (`t.IsLive() && isAgentTerminal(&t)` + `classifyBoardBucket`), matching `boardModal`'s `WORKING (N)`, `BLOCKED (N)`, and `DONE (N)` headers 1:1.
  - Working spinner uses `workingSpinnerGlyph(a.cfg.AnimateSpinner && counts.working > 0, a.panels.spinnerFrame)` (remains visible when `icon_style = "off"`).
- **Strict 1-active-pill invariant (`isMobileBarActionActive`):**
  - At most one pill is active (`modePillFg(pal.Focus)` on `pal.Focus`, bold, `>= 4.5:1`): the matching triage pill (`WORKING`/`BLOCKED`/`DONE`) when `boardModal` is open on that bucket (`bm.col`; none active if on `IDLE`), `SEARCH` when `hubModal` is open, `FILES` for `panelFiles`/`panelFileViewer`, `CHANGES` for `panelChanges`/`panelDiffViewer`.
  - Inactive triage pills with count `> 0` render bold `Blue`/`Red`/`GreenOnSubtle` on `Blue`/`Red`/`GreenSubtle` (`>= 4.5:1`). Inactive count `== 0` triage pills render color-coded `pal.Blue`/`pal.Red`/`pal.Green` on `theme.ChipBg` (`>= 4.5:1` bold in compact numeric Tiers 3–4; `>= 3.0:1` in glyph Tiers 1–2). Inactive panel pills use `pal.Subtext` on `theme.ChipBg` (`>= 3.0:1`).
  - Tapping a triage pill opens `boardModal` expanded and focused at the top of that section (or switches/expands in place if open on another section, collapsed, or buried under another modal), and toggles closed back to `panelNone` strictly when `boardModal` is the topmost modal on that expanded section. Tapping active `SEARCH`/`FILES`/`CHANGES` closes it back to `panelNone`. Taps are ignored during active hub key-chord capture (`isHubCapturing()`).
- **Accessing `SPACES` on mobile:** Remains directly reachable via `prefix+w` (`toggle_spaces`), `prefix+(`/`prefix+)`, `[SEARCH]`, and `Tab`/`Shift+Tab` (`cycleMobileFocus`).
- **Mobile `Tab` / `Shift+Tab` ring (`cycleMobileFocus`):**
  - Forward (`Tab`): `SPACES` → `AGENTS` (`boardModal`) → `SEARCH` (`hubModal`: `Search → Keybinds → Settings`) → `FILES` → `CHANGES` → `SPACES`.
  - Backward (`Shift+Tab`): reverses the exact ring, entering `hubModal` on `Settings` when stepping back from `FILES`.
