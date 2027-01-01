# Plan `021`: Desktop Zoom for `FILES`/`CHANGES` Drawer & File/Diff Viewer (`gh#17`)

## Objective

Implement `specs/021-desktop-drawer-zoom/spec.md` (`jmmaranan/ship#17`) cleanly within all AST, LOC, and DAG guardrails.

## Guardrails

- **0** new methods on `tui.App` (`60/60m`), `outerCompositor` (`65/65m`), `panelState` (`65/65m`), `coreSync` (`65/65m`).
- **0** new fields on `fileViewerState` (`28/29f`) and `diffReviewState` (`28/29f`).
- Keep `computeLayoutWithViewer` parameter count `<= 6` (use a small `layoutSpec` struct or pass `drawerZoomed` via helper).
- Maintain 1:1 parity between `toml.ValidActions()` and `cli/cli.go` `commandCatalog` (`cmd/ship/catalog_test.go`).

## File Plan

- `toml/keybinds.go` & `cli/cli.go` & `tui/modal_search.go`:
  - Add `"toggle_drawer_zoom"` to `toml.ValidActions()`, `cli/cli.go` `commandCatalog`, and Command Palette (`tui/modal_search.go`).
- `tui/panel_nav.go`:
  - Add `drawerZoomed bool` field to `panelState` (`18/29f`).
  - Clear `p.drawerZoomed = false` whenever drawer closes or focus moves out of `{panelFiles, panelChanges, panelFileViewer, panelDiffViewer}` (in `focusPanel`, `hideDrawer`, `resetToTerminalPane`, `reconcileFocus`).
  - Handle unmodified `'z'` in `FILES`/`CHANGES` panel navigation (when not filtering) via `p.drawer.toggleZoom()`.
- `tui/drawer.go`:
  - Add `(d *drawerState) toggleZoom() bool` and `(d *drawerState) clearZoom()` (handles `!isMobile() && drawerOpen`, sets `comp.gfxNeedsRehydrate = true`, calls `syncPaneSizes()` on unzoom, marks frame dirty).
  - In `drawFilesBox`: on desktop (`!isMobile()`), render clickable 3-col zoom pill (`" ⤢ "` / `" Z "` when `icon_style == "off"`, highlighted in `pal.Focus` when zoomed) immediately left of the fold chevron when `innerW >= 12`.
- `tui/surface.go`:
  - Add zoomed desktop layout path inside `computeLayoutWithViewer` (keeping `<= 6` args via `drawerLayoutOpts` or passing `drawerZoomed`): when `!mobile && drawerOpen && drawerZoomed`, yield `side`/`sideGap`/`tabBar`/`panes`, expanding `drawer` (+ `viewer` when open) across `[full.Min.X .. full.Max.X)` × `[full.Min.Y .. bodyMaxY)`.
  - Ensure `drawDesktopBody` skips `drawPaneLayer` (and marks runtimes non-visible via `updateRuntimeVisibility(a.runtimes, nil)`) when `layout.panes.Empty()`.
- `tui/viewer.go` & `tui/viewer_render.go`:
  - Handle unmodified `'z'` in `fileViewerState.handleKey` (when not searching) via `v.app.panels.drawer.toggleZoom()`.
  - Add desktop zoom pill (`" ⤢ "` / `" Z "`, `active: v.app.panels.drawerZoomed`) before `" × "` in `headerPills()`.
- `tui/diff_review.go` & `tui/diff_render.go`:
  - Handle unmodified `'z'` in `diffReviewState.handleKey` (when not searching and not composing a comment) via `d.app.panels.drawer.toggleZoom()`.
  - Add desktop zoom pill (`" ⤢ "` / `" Z "` / compact `"⤢"` / `"Z"`, `active: d.app.panels.drawerZoomed`) before `" × "` in `headerPills(mode)`.
- `tui/actions.go` & `tui/controller.go` & `tui/statusbar.go`:
  - In `tui/actions.go`: add `case "toggle_drawer_zoom":` and route `case "toggle_zoom":` to `a.panels.drawer.toggleZoom()` when `!a.isMobile() && isDrawerOrViewerPanel(a.panels.focus)` (keeping terminal pane `a.session.ToggleZoom()` otherwise); clear `drawerZoomed` when `toggle_drawer` closes the drawer or when workspace/tab/pane focus actions run.
  - In `tui/controller.go`: add `DrawerZoomed bool` (`json:"drawer_zoomed,omitempty"`) to `StatusSnapshot`.
  - In `tui/statusbar.go`: include `z zoom` / `z unzoom` hint for desktop drawer/viewer focus modes.
- `tui/drawer_zoom_test.go` *(new)*:
  - Test zoomed layout geometry with and without open `FILE VIEWER` / `DIFF VIEWER` across desktop (`200x40`, `140x30`, `110x24`, `80x24`, `50x20`) and mobile (`60x24` no-op).
  - Test `z`, `prefix+z`, `toggle_drawer_zoom` action, and clicking `" ⤢ "` pills in `FILES`, `FILE VIEWER`, and `DIFF VIEWER` headers (`icon_style` unicode/nerd/off).
  - Test `z` inside filter bar, viewer `/` search, and diff comment composer types `'z'` without toggling zoom.
  - Test PTY dimensions remain untouched while zoomed, Kitty placements are occluded while zoomed and rehydrated on unzoom.
  - Test auto-unzoom on `Esc`/drawer close, focusing pane/`SPACES`/`HERD`, or selecting a terminal from modals.
- Docs sync: `specs/tui/sidebar.md`, `specs/tui/viewer-and-diff.md`, `specs/tui/responsive.md`, `specs/README.md`.

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`
