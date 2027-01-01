# TUI Responsive Layout & Resize Invariants Specification

Canonical viewport breakpoint matrix, layout-mode overrides, desktop-state preservation, tiny-viewport compaction floors, and zero-panic resize specification for **ship** (`tui/surface.go`, `tui/mobile.go`, `tui/panel_nav.go`, `tui/modal_common.go`, `tui/modal_board.go`, `tui/modal_board_render.go`, `tui/modal_hub.go`, `tui/compositor.go`, `tui/panes.go`).

---

## 1. Layout Mode & Viewport Breakpoint Matrix

### 1.1 `cfg.LayoutMode` Evaluation (`isMobileViewport` in `tui/mobile.go`)
- `"mobile"`: Forces mobile layout at any width.
- `"desktop"`: Forces desktop/tablet layout even below `80` cols.
- `"auto"` (default): Enters mobile layout iff **`w > 0 && w < 80`** (`mobileBreakpointCols = 80`).
- Changing `layout_mode` via `set_layout_mode` or Settings immediately cancels `resizeMode` when entering mobile, runs `panels.reconcileFocus()`, and calls `syncPaneSizes()`.

### 1.2 Unified Breakpoint Matrix

| Tier | Condition | Chrome & Pane Layout | Viewer / Diff Open Behavior | Agent Board (`boardModal`) | Bottom Bar |
| --- | --- | --- | --- | --- | --- |
| **Wide Desktop** | `!mobile && w >= 140` (`desktopRailViewerMin`) | `[Left Rail]` \| `[TabBar + Panes]` \| `[Right Drawer]` | Keeps left rail (when `SidebarVisible && availW >= SidebarWidth + 1 + 90`) + Panes (`>= 28`) + Drawer (`24..28`) + Viewer (`~44%`, min `32`/`24`) | 4-column Kanban (`drawKanban4Col`) | Desktop status bar (`StatusBar && h >= 12`) |
| **Auto-Tuck Desktop** | `!mobile && 110 <= w <= 139` (`desktopViewerMinCols`..`139`) | Same as Wide Desktop when viewer is closed | **Auto-tucks left rail**; shows `[TabBar + Panes (>= 28)]` \| `[Drawer (24..28)]` \| `[Viewer]` | 4-column Kanban (`full.Dx() >= 110`) | Desktop status bar (`StatusBar && h >= 12`) |
| **Tablet** | `!mobile && 80 <= w <= 109` | Side rail renders if `availW >= SidebarWidth + 1 + 24`; drawer renders if `min(drawerWidth, availW-1-28) >= 20` | Full-width split `[Drawer (24..26)]` \| 1-col gap \| `[Viewer (remaining)]`; main panes yield | 2×2 Kanban (`drawKanban2x2`; degrades to Accordion if `area.Dy() < 5` or `topH < 2 \|\| botH < 2`) | Desktop status bar (`StatusBar && h >= 12`) |
| **Mobile** | `w < 80` (in `auto`) or `layout_mode = "mobile"` | Single full-body `mobilePanel`: either `[TabBar + 1 active pane]` or full-screen `SPACES`/`HERD`/`FILES`/`CHANGES` | Full-screen `FILE VIEWER` / `DIFF VIEWER` with `" ← Back "` pill; replaces list | Full-width Mobile Accordion (`drawMobileAccordion`, workspace-grouped compact 1-row cards `cardH = 1`, 1-row headers/subheaders, 0 blank rows after headers/subheaders, 1-row spacer between workspace groups and expanded non-empty sections) | Centered 6-pill mobile menu bar (`[⠖ N] [! N] [● N] [SEARCH] [FILES] [CHANGES]`; `3` rows when `h >= 14` with 1-row `BarBg` top & bottom spacers; `1` row at `h = 5..13`) |
| **Tiny Floors** | e.g. `40x5`, `60x6`, `< 16x4` | Compaction thresholds engage smoothly (see §2) | Viewers/drawers degrade without panicking; Kitty image cleared on empty/tiny boxes | Borderless fill below `6x6`; drops spacers below `8`/`9` rows | Omitted below `h < 5` (mobile) or `h < 12` (desktop) |
| **Desktop Zoomed Drawer (`021`)** | `!mobile && drawerOpen && drawerZoomed` | Left rail, tab bar, and terminal panes yield (PTY sizes preserved; terminal Kitty placements occluded) | Full-width `[Drawer (24..28)]` \| 1-col gap \| `[Viewer (remaining)]` (viewer-only `< 45` cols; full-width drawer when no viewer is open) | — | Desktop status bar preserved (`StatusBar && h >= 12`), showing `z unzoom` |

---

## 2. Tiny-Viewport Compaction Floors

Every surface enforces explicit geometric floors so ultra-small viewports (including `40x5`, `60x6`, and `1x1`) render cleanly with zero panics or negative-dimension slices:

| Surface | Compaction Thresholds & Fallback Behavior |
| --- | --- |
| **Workspace Tab Bar (`tui/surface.go`, `tui/topbar.go`, `tui/modal_tab_menu.go`)** | 3-row Bento box when `bodyH >= 7`; 1-row borderless fallback when `bodyH < 7`; skipped when `Dx < 4`. Left toggle hidden when `< 14` cols; right toggle hidden when `< 5` cols; `" ▾ "` dropdown switcher is mobile-only (hidden on desktop/tablet, when `len(items) <= 1`, or when `< 13` cols remain); `" + "` hidden when `< 10` cols remain. `tabMenuModal` clamps inside viewport above the mobile bottom bar and drops borders below `6x4`. |
| **Pane Cards (`tui/panes.go`)** | Borderless `inner = card` below `4x3`. `Dy == 3`: borders only (`1` body row, no title/spacer). `Dy == 4..5`: continuous top border + inward title (`Dy - 3` body rows, no spacer). `Dy >= 6`: continuous top border + inward title + 1-row `CanvasBg` spacer (`Dy - 4` body rows). Invariant across `border_style`. Stack header row inset only when `tile.Dy() >= 2`. |
| **Side & Drawer Columns (`tui/surface.go`, `tui/sidebar.go`, `tui/drawer.go`)** | Columns omitted when `bodyH < minColumnRows (6)`. `panelContentRect` omits 1-row top/bottom vertical padding when `comp.height < 20` or `box.Dy() == 4`, and omits 1-col horizontal margin when `box.Dx() < 8`. Only top box draws if column `h < 6`. |
| **Viewers (`tui/viewer_render.go`, `tui/diff_render.go`)** | Box skipped (`clearKittyImage` / `stopEditing`) when `Dy < 3 \|\| Dx < 10`. Footer hidden when `inner.Dy() < 4`. Horizontal scrollbar hidden when `inner.Dy() < 5`. Diff header pills compact `pillFull → pillTight → pillCompact → none`. |
| **Modals (`tui/modal_common.go`, `tui/modal_hub.go`, `tui/modal_board_render.go`)** | Desktop `modalBounds` falls back to `full` when `Dx < 24 \|\| Dy < 10`. Framed modals (`hubModal`, `boardModal`) drop rounded border when edge-to-edge and `Dx < 6 \|\| Dy < 6`. `hubModal` drops header spacer below `inner.Dy() < 7`, search spacer below `body.Dy() <= 3`, footer spacer when `rem < 3`. `boardModal` drops header spacer below `inner.Dy() < 8`, post-search spacer below `inner.Dy() < 9`. Compact modals (`modalInnerRect`) drop bottom mobile breathing spacer below `box.Dy() < 7`. |
| **Mobile Menu Bar (`tui/mobile.go`)** | `mobileBottomBarHeight(fullH)`: `3` rows when `h >= 14` (`BarBg` top spacer on `Max.Y - 3`, pills / transient mode row on `Max.Y - 2`, `BarBg` bottom spacer on `Max.Y - 1`), `1` row at `h = 5..13`, omitted when `h < 5` or `Dx < 5`; reserves `mobileMenuPadX = 1` horizontal `BarBg` padding on left and right (`innerW = area.Dx() - 2`). Dynamic 4-tier width-fit cascade: padded glyphs + full labels → unpadded glyphs + full labels → padded numeric `[N]` + `SRC/FIL/CHG` → unpadded numeric `N` + `SRC/FIL/CHG` (`gap = 1` → `0`). |

---

## 3. Desktop Preference Preservation Across Mobile Transitions

Transitioning desktop ↔ mobile (by resizing across `80` cols or toggling `layout_mode`) MUST NOT destroy desktop user preferences:

- **Preserved flags:** `cfg.SidebarVisible`, `cfg.SidebarWidth`, `panels.drawerOpen`, `panels.drawerWidth`, `panels.spacesFolded`, `panels.herdFolded`, `panels.filesFolded`, and `panels.changesFolded` are **never mutated** by mobile panel toggles, mobile 1-press `Esc`/`q` dismiss (`dismissFocusedPanel`), mobile menu taps, or mobile `close_pane`/`close_tab` panel dismissal.
- **Unfolded mobile rendering:** On mobile, fold flags (`spacesFolded`, `herdFolded`, `filesFolded`, `changesFolded`) are ignored when rendering and handling keys so full-screen mobile panels are always expanded without overwriting the saved desktop fold state.
- **Focus reconciliation (`panels.reconcileFocus`):**
  - Tracks `wasMobile = p.lastMobile`.
  - When moving from mobile → desktop (`wasMobile == true`), if the previously focused mobile panel is not rendered on desktop, focus returns cleanly to `panelNone` rather than jumping unexpectedly to an opposite desktop column.
  - When resizing on desktop (`wasMobile == false`), if an active side/drawer column becomes hidden (e.g., auto-tuck at `110..139`), focus reconciles to a remaining visible panel or `panelNone`, and `reconcileInlineEditing()` stops any editing belonging to an unfocused panel.
- **Viewer wrap preservation:** `effectiveWrap()` defaults to `true` on mobile and `false` on desktop/tablet automatically while `wrapSet == false`, preserving explicit user toggles once `wrapSet == true`.

---

## 4. Zero-Panic Resize & Graphics Rehydration Invariants (`tui/compositor.go`)

On every `uv.WindowSizeEvent(w, h)` (`handleWindowResize`):

1. **Non-positive guard:** Ignores `w <= 0 || h <= 0` immediately; `renderFrame` repeats the guard.
2. **Mode cleanup:** Clears `input.resizeMode` when entering mobile.
3. **Screen & cell-pixel refresh:** Resizes `uv.TerminalScreen`, queries outer cell pixel size (`\x1b[16t`), runs `panels.reconcileFocus()`, reclaims owned pane sizes if `outerFocused`, and runs `syncPaneSizesMode(false)`.
4. **Debounced PTY & Kitty rehydration:** Sets `justResized = true`, `gfxNeedsRehydrate = true`, clears `gfx.prevPlacements`, and arms `timers.armResize()` (`resizeDebounce = 16ms`). Kitty graphics rehydration waits until `!timers.resizeArmed`, preventing redundant image re-uploads mid-drag and pruning skipped unlinked `/dev/shm` host IDs via `beginRehydrate`/`endRehydrate`.
5. **Solver clamping (`solve.go`):** `SolveRects` clamps tight splits (`totalSpan < count`) to 1-cell slices without negative widths/heights, drops `DividerCells` to `0` before overflowing, and guarantees every emitted `TilePlacement.Rect` has positive `W` and `H`.

---

## 5. Consistency Eval Checklist

- [ ] Breakpoints transition deterministically at `140`, `110`, and `80` cols across `auto`, `desktop`, and `mobile` layout modes.
- [ ] Resizing `160x40 → 60x24 → 160x40` (including opening/closing mobile panels via taps and `Esc`/`q`) preserves `SidebarVisible`, `drawerOpen`, and all 4 fold flags verbatim.
- [ ] Rendering every surface (panes, stacks, sidebars, viewers, diffs, `hubModal`, `boardModal`, `activityModal`, `confirmModal`, `tabMenuModal`, `launcherModal`, `machinesModal`, `renameModal`, `scrollSearchModal`) at `40x5`, `60x6`, `79x24`, `80x24`, `109x24`, `110x24`, `139x24`, and `140x32` produces zero panics and zero out-of-bounds draws.
- [ ] Entering mobile cancels `resizeMode` and switches active pane view to single-pane mode with clickable `1/N` badge.
- [ ] Window resize clears `prevPlacements` and rehydrates Kitty images once after the `16ms` debounce without emitting `ENOENT` puts for evicted/unlinked images.

---

## 6. Observed Drift (For Follow-Up)

1. ~~**`launcherModal` lacks compact-height spacer dropping:**~~ *(Resolved in Issue #19 — `tui/modal_ops.go` compacts `filterY`/`listTop` to `inner.Min.Y+1`/`inner.Min.Y+2` when `inner.Dy() < 8` so entries remain visible at `60x6`.)*
2. **Header `" x "` hide thresholds diverge across modals:** `hubModal` and `activityModal` omit `" x "` when `< 10` cols remain after the last tab, `boardModal` omits `" x "` below `bar.Dx() < 22`, and `launcherModal` omits `" x "` from its header altogether.
3. **Asymmetric bottom-bar height floors:** Desktop/tablet hides the bottom status bar below `full.Dy() < 12`, whereas mobile retains the bottom menu bar down to `full.Dy() >= 5` (and at `bodyH == 6`, desktop sidebars/drawers remain visible while the workspace tab bar compacts to 1 row at `bodyH < 7`).
