# Spec `021`: Desktop Zoom for `FILES`/`CHANGES` Drawer & File/Diff Viewer (`gh#17`)

> **Status:** Proposed  
> **GitHub Issue:** [`jmmaranan/ship#17`](https://github.com/jmmaranan/ship/issues/17)

---

## 1. Problem Statement

On desktop viewports (`>= 110` cols), opening `FILE VIEWER` or `DIFF VIEWER` splits the horizontal budget across the left rail (`SPACES`/`HERD` at `>= 140`), terminal panes (`tabBar + panes`), the `FILES`/`CHANGES` list, and the viewer (`~44%` of remaining width). Engineers reading long source files, wide tables, or side-by-side/unified diffs need a one-key / one-click way to zoom the right-hand code drawer and viewer across the full workspace width without losing split terminal dimensions or review context.

---

## 2. Requirements & Behavior

### 2.1 Zoomed Desktop Layout (`tui/surface.go`)
Applies strictly on desktop/tablet (`!isMobile()`) when `panels.drawerOpen == true && panels.drawerZoomed == true`:
- **Status bar:** Preserved at `full.Max.Y - 1` when `cfg.StatusBar && full.Dy() >= 12` (`bodyMaxY = full.Max.Y - 1`, `bodyH = bodyMaxY - full.Min.Y`).
- **Yielded chrome:** `out.side`, `out.sideGap`, `out.tabBar`, and `out.panes` are **empty** (left rail, tab bar, and terminal panes yield completely).
- **When `FILE VIEWER` or `DIFF VIEWER` is open (`viewerOpen == true`):**
  - Renders full-width `[FILES/CHANGES list]` | `1-col drawerGap` | `[Viewer (remaining width)]` spanning `[full.Min.X .. full.Max.X)` × `[full.Min.Y .. bodyMaxY)`:
    - `listW := max(24, min(28, drawerWidth))`, clamped so the viewer always gets at least `24` cols (if `full.Dx() < 49`, clamp `listW = max(20, full.Dx()-1-24)`; if `full.Dx() < 45`, `out.drawer` and `out.drawerGap` are empty and `out.viewer` takes the full body).
    - Keeps `FILES`/`CHANGES` list visible alongside the zoomed viewer so engineers can switch files, browse changed trees, and use multi-file `Send N` / `Clear` review comments effortlessly.
- **When no viewer is open (`viewerOpen == false`):**
  - `out.drawer` spans the full body `[full.Min.X .. full.Max.X)` × `[full.Min.Y .. bodyMaxY)` (`out.drawerGap` is empty).
- **Mobile (`isMobile()`):** Mobile drawer and viewers are already full-screen; `drawerZoomed` has no effect on mobile layout and `toggle_drawer_zoom` is a clean no-op on mobile.

### 2.2 Kitty Graphics Occlusion & PTY Size Preservation
- While `drawerZoomed == true`, `out.panes` is empty, so `drawDesktopBody` does not render terminal panes and `updateRuntimeVisibility(a.runtimes, nil)` marks terminal panes non-visible—cleanly occluding/deleting host Kitty placements belonging to terminal panes while allowing Kitty images inside `FILE VIEWER` to render at the full zoomed viewer width.
- **PTY dimensions preserved:** `desiredPaneSize`, `initialSpawnSize`, and `syncPaneSizesMode` compute terminal pane geometry from the **unzoomed** desktop layout (never from the empty zoomed `layout.panes`), so terminals already mounted, newly spawned, or re-attached while zoomed keep their true desktop dimensions—including across outer window resizes while zoomed. On unzoom, `out.panes` returns, `syncPaneSizes()` reconciles, and Kitty placements rehydrate cleanly (`gfxNeedsRehydrate = true`).
- **Hidden active-pane alerts while zoomed:** Because the active terminal pane is visually hidden behind the zoomed drawer/viewer on desktop, `emitHostNotification` does not suppress alerts for the active terminal while `drawerZoomed && !isMobile()` (routing them through the focused background-pane alert path so agent alerts remain visible via in-app toast / desktop banner).

### 2.3 Controls, Keybinds & Clickable Header Pill
1. **New action `toggle_drawer_zoom`:**
   - Registered in `toml.ValidActions()`, `cli/cli.go` (`commandCatalog`), `tui/actions.go`, and `tui/modal_search.go` (Command Palette).
   - No-op when `isMobile()` or `!panels.drawerOpen`; otherwise flips `panels.drawerZoomed`, marks `comp.gfxNeedsRehydrate = true`, calls `syncPaneSizes()` when unzooming, and marks frame dirty.
   - Returns `{"drawer_zoomed": a.panels.drawerZoomed}` from `dispatchAction`.
2. **Contextual `z` and `prefix+z` (`toggle_zoom`):**
   - Pressing unmodified **`z`** while focused in `panelFiles`, `panelChanges`, `panelFileViewer`, or `panelDiffViewer` (when NOT filtering, NOT searching, and NOT composing a diff comment) calls `toggleDrawerZoom()` on desktop (`!isMobile()`).
   - Invoking **`toggle_zoom`** (`prefix+z`) while focused in `panelFiles`, `panelChanges`, `panelFileViewer`, or `panelDiffViewer` on desktop (`!isMobile()`) toggles `drawerZoomed` (without mutating `session.ToggleZoom()`). When focused in `panelNone`, `panelSpaces`, or `panelHerd`, `toggle_zoom` continues toggling terminal pane zoom unchanged.
3. **Clickable header zoom pill (desktop only, `!isMobile()`):**
   - Glyph honors `cfg.IconStyle`: `" ⤢ "` when icons enabled (`unicode`/`nerd`), `" Z "` when `icon_style == "off"` (compact diff mode: `"⤢"` / `"Z"`).
   - Active styling: highlighted with `pal.Focus` background + `modePillFg(pal.Focus)` bold ink when `drawerZoomed == true`; inactive `ChipBg` pill (`>= 3.0:1` contrast) when unzoomed.
   - Placed in:
     - **`FILE VIEWER` header (`tui/viewer_render.go`):** immediately before `" × "` in `headerPills()`. When header space is tight (e.g. HTML files at `110`/`140` cols), drop lower-priority action pills one at a time rather than dropping all pills at once, keeping `" ⤢ "` and `" × "` last.
     - **`DIFF VIEWER` header (`tui/diff_render.go`):** immediately before `" × "` in `headerPills(mode)`.
     - **`FILES` box header (`tui/drawer.go`):** clickable 3-col control immediately left of the fold chevron (`chevX - 3`) when `innerW >= 12` (so users can zoom/unzoom the drawer even before opening a file).
4. **Status bar hints & `StatusSnapshot`:**
   - Desktop mode status bar hints for `panelFiles`, `panelChanges`, `panelFileViewer`, and `panelDiffViewer` include `z zoom` (or `z unzoom` when `drawerZoomed`).
   - Add `DrawerZoomed bool` (`json:"drawer_zoomed,omitempty"`) to `tui.StatusSnapshot`.

### 2.4 Auto-Unzoom Rules (No Focus Trap)
`panels.drawerZoomed` MUST automatically clear to `false` (and rehydrate Kitty / sync panes) whenever:
1. The drawer closes (`toggle_drawer`, `q`, `Esc` layer 4).
2. Focus leaves the drawer/viewer family (`panelFiles`, `panelChanges`, `panelFileViewer`, `panelDiffViewer`) to `panelNone`, `panelSpaces`, or `panelHerd` (via `Esc`, `focusPanel`, `focus_left`, `focus_sidebar`, `toggle_sidebar`, clicking/selecting a space/tab/terminal from a modal/Board/Notifications, or `select_space`/`select_tab`/`focus_terminal`).
3. `renderFrame()` runs `a.panels.reconcileFocus()` **before** computing `currentBentoLayout()` so any direct `panels.focus = panelNone` transition clears `drawerZoomed`, marks `gfxNeedsRehydrate = true`, syncs pane sizes, and renders unzoomed on the very same frame.
4. While zoomed, drawer left-border drag-resize is disabled so dragging an edge never corrupts saved `DrawerWidth`.

### 2.5 Architecture & AST Constraints
- `tui.App` (`60/60m`), `outerCompositor` (`65/65m`), `panelState` (`65/65m`), `coreSync` (`29/29f 65/65m`) are at AST cap: add **0** new methods to all four.
- `drawerZoomed bool` lives on `panelState` (`18/29f`), with toggle/clear helpers on `drawerState` (`25/29f`, `50/65m`) or pure functions.
- `fileViewerState` (`28/29f`) and `diffReviewState` (`28/29f`): add **0** new fields and **0** new methods.

---

## 3. Acceptance Criteria

1. On desktop (`>= 80` cols), pressing `z` or `prefix+z` or clicking the `" ⤢ "` header pill while in `FILES`, `CHANGES`, `FILE VIEWER`, or `DIFF VIEWER` expands the drawer/viewer across the full desktop width (yielding left sidebar, tab bar, and terminal panes).
2. Zoomed `FILE VIEWER` / `DIFF VIEWER` displays `[FILES/CHANGES list] | 1-col gap | [wide Viewer]` with multi-file review comments (`Send N`, `Clear`, inline composer) and horizontal/vertical scrolling intact.
3. Terminal panes keep their exact unzoomed PTY dimensions while zoomed (no `0x0` resize) and terminal Kitty placements are occluded while zoomed and rehydrated on unzoom.
4. Closing the drawer or moving focus to a terminal pane / `SPACES` / `HERD` (including `Esc` or picking an agent from the Board) automatically unzooms the drawer cleanly.
5. Typing `z` inside a filter bar, viewer `/` search bar, or diff comment composer inserts the letter `'z'` and does NOT toggle zoom.
6. `toggle_drawer_zoom` is in `toml.ValidActions()`, `cli/cli.go` `commandCatalog` (passing `TestCommandCatalogMatchesValidActions`), Command Palette, and `StatusSnapshot`.
7. Mobile viewports ignore `drawerZoomed` and omit the desktop zoom pill.
8. Canonical specs (`specs/tui/sidebar.md`, `specs/tui/viewer-and-diff.md`, `specs/tui/responsive.md`) updated.
