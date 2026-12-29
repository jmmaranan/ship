# Plan: Mobile Responsive TUI & Bottom Menu Bar (`005e-mobile-responsive`)

## Objective

Make `ship2` fully usable on narrow/mobile viewports (`w < 80` cols in `"auto"` mode, or forced via `layout_mode = "mobile"`): show only **one** view at a time (`SPACES`, `HERD`, `SHIP` active pane, `FILES`, or `CHANGES`) and render a clickable filled-button bottom menu bar:

`[SPACES] [HERD] [SHIP] [FILES] [CHANGES]`

---

## Design

### 1. Config & Responsive Breakpoint (`config.go`, `toml/config.go`, `toml/keybinds.go`)
- Add `LayoutMode string` to `ship.Config` (`DefaultConfig().LayoutMode = "auto"`), persisted as `layout_mode = "auto" | "desktop" | "mobile"` in `toml/config.go` (strict validation in `Decode`/`Encode`).
- Add `set_layout_mode` action to `toml/keybinds.go` and `tui/actions.go` (`mode` arg `"auto"|"desktop"|"mobile"`, or cycle `auto -> mobile -> desktop` when omitted).
- Breakpoint helper `isMobileViewport(w, h int, mode string) bool`:
  - `"mobile"` -> `true`
  - `"desktop"` -> `false`
  - `"auto"` (or `""`) -> `w > 0 && w < 80`

### 2. Mobile Single-View Layout (`tui/surface.go`, `tui/mobile.go`)
- Extend `bentoLayout` with `mobile bool` and `mobileView uv.Rectangle` (or reuse `side`/`drawer`/`panes` cleanly via explicit `mobile bool` + `mobilePanel uv.Rectangle` so desktop layout math at `>= 80` cols stays 100% unchanged).
- On mobile (`mobile == true`):
  - Reserve the bottom row (`full.Max.Y - 1`, when `full.Dy() >= 5`) for `bottom` (the mobile menu bar, or active `PREFIX`/`RESIZE`/`SCROLL` mode bar when armed).
  - Active view is driven directly by `a.panels.focus` (zero duplicate state):
    - `panelNone` -> **`SHIP`**: compact Tab Bar (omitting desktop `<<` / `>>` sidebar/drawer toggle buttons) + full-width active pane card.
    - `panelSpaces` -> **`SPACES`**: full body area (`mobilePanel`) rendering a single full-height rounded `SPACES` box (unfolded, no fold chevron).
    - `panelHerd` -> **`HERD`**: full body area rendering a single full-height rounded `HERD` box (unfolded, no fold chevron).
    - `panelFiles` -> **`FILES`**: full body area rendering a single full-height rounded `FILES` box (auto-refreshes via `drawer.maybeRefresh()`, unfolded, no fold chevron).
    - `panelChanges` -> **`CHANGES`**: full body area rendering a single full-height rounded `CHANGES` box (auto-refreshes via `drawer.maybeRefresh()`, unfolded, no fold chevron).
  - Desktop preferences (`cfg.SidebarVisible`, `panels.drawerOpen`, fold flags) are **preserved untouched** across desktop <-> mobile transitions so resizing back to `>= 80` cols restores the user's exact desktop workspace!

### 3. Single-Pane Projection Inside `SHIP` on Mobile (`tui/panes.go`, `tui/pane_runtime.go`)
- When `mobile == true` and the active tab has multiple split panes:
  - Project **only the focused pane** full-width into `layout.panes` (pure view-layer projection — never mutates persisted `LayoutDoc` or `zoomNodeByTab`).
  - `desiredPaneSize` and `syncPaneSizesMode` size the active pane to the full-width `panes` inner rect on mobile (and re-sync all split panes automatically when returning to desktop!).
  - When the active tab has `N > 1` panes in mobile `SHIP`, display a compact clickable pane indicator (e.g. `1/2`) in the card header top bar so mouse/touch users can cycle panes, while `prefix+h/j/k/l` switches focus between sibling panes and immediately updates the displayed pane + PTY size.
  - When switching away from `SHIP` (`panelSpaces`/`panelHerd`/`panelFiles`/`panelChanges`), `drawPaneLayer` is skipped (`visPanes` empty), so `hostGraphics.computePlacementDiff` cleanly removes visible Kitty placements until returning to `SHIP` (no graphics bleeding over panels).

### 4. Bottom Mobile Menu Bar (`tui/mobile.go`, `tui/statusbar.go`, `tui/compositor.go`)
- Drawn in `bottom` whenever `layout.mobile == true` (unless `prefixArmed`, `resizeMode`, or `scrollMode` is active, in which case `drawModeStatusBar` temporarily displays mode hints and restores the menu bar immediately on exit).
- Renders 5 filled-background pill buttons centered (or left-aligned when tight) with 1-cell spacing:
  - `[SPACES] [HERD] [SHIP] [FILES] [CHANGES]`
  - **Active button:** `Bg = a.pal.Focus`, `Fg = contrastInk(a.pal.Focus)`, `Bold` (`>= 4.5` WCAG contrast across all 38 themes).
  - **Inactive button:** `Bg = a.theme.ChipBg`, `Fg = a.pal.Subtext` (or `a.pal.Text` where needed for `>= 3.0` contrast across all 38 themes).
  - **HERD attention cue:** when `blocked > 0` and `HERD` is inactive, show compact `!N` (when width fits) or red-tinted pill (`a.theme.RedSubtle` / `a.theme.RedOnSubtle`).
  - **Narrow width tiers:**
    - `>= 42` cols: full padded pills (`" SPACES "`, `" HERD "`, `" SHIP "`, `" FILES "`, `" CHANGES "` + 1-col gaps = 40 cols; plus optional `!N` on `HERD` when `>= 46` cols).
    - `32..41` cols: tight full labels (`"SPACES"`, `"HERD"`, `"SHIP"`, `"FILES"`, `"CHANGES"` with 1-col gaps = 34 cols, or 0-gap alternating contrast / compact pad).
    - `< 32` cols: compact abbreviated pills (`"SPC"`, `"HRD"`, `"SHP"`, `"FIL"`, `"CHG"` with 1-col gaps = 19 cols) so all 5 buttons remain clickable down to 20 cols.
- Each button registers an exact `HitMap.OnClick` covering its entire filled rect, switching `panels.focus` to that view, triggering `initCursorToActive` (`SPACES`/`HERD`) or `drawer.maybeRefresh()` (`FILES`/`CHANGES`), syncing pane sizes on return to `SHIP`, and marking the frame dirty.

### 5. Mobile Panel Navigation & Chords (`tui/panel_nav.go`, `tui/drawer.go`, `tui/sidebar.go`, `tui/herd.go`)
- `prefix+w/a/f/d` (`toggle_spaces`/`toggle_herd`/`toggle_files`/`toggle_changes`) on mobile: switch to that panel if not active, or return to `SHIP` (`panelNone`) if already active (never mutating desktop `cfg.SidebarVisible` / `panels.drawerOpen`).
- `prefix+e` (`toggle_drawer`) on mobile: toggle between `FILES` and `SHIP`.
- `Tab` / `Shift+Tab` while in any mobile panel: cycle across `[SPACES, HERD, FILES, CHANGES]`.
- `Esc` / `q` in any mobile panel: return to `SHIP` (`panelNone`).
- Clicking/pressing `Enter` on a `SPACES` row or `HERD` terminal row on mobile: selects the space/terminal AND switches view back to `SHIP` (`panelNone`).
- `CHANGES` reveal (`Enter`/`l`) on mobile: switches view to `FILES` and highlights the revealed file.
- Folding (`h`/`Left` collapsing the box itself) is disabled on mobile so a single full-screen panel never collapses to a 3-row stub; `FILES` directory collapse/parent navigation still works normally.

---

## Guardrails & Verification
- Respect `arch_test.go` budgets (`tui.App <= 29f / 60m`, `panelState <= 29f / 65m`), `.golangci.yml` (`<= 800` LOC per file, `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`), `gosec`, `govulncheck`, cross-builds (`linux/amd64`, `linux/arm64`, `darwin/arm64`).
- Sync `specs/005-tui-shell/spec.md` with `layout_mode`, mobile single-view mode, and the bottom mobile menu bar.
- Add comprehensive unit tests (`tui/mobile_test.go` + `toml/toml_test.go`):
  - Breakpoint (`auto` at 79 vs 80, forced `mobile`, forced `desktop`), TOML round-trip & invalid value rejection.
  - All 5 mobile menu bar buttons render with filled bg, `>= 4.5` active contrast & `>= 3.0` inactive contrast across all 38 themes, clickable at widths 20, 35, 44, 60, 79.
  - Exclusive single-view rendering (only one of `SPACES`/`HERD`/`SHIP`/`FILES`/`CHANGES` visible at a time; Kitty placements cleared when switching away from `SHIP` and restored on return).
  - Multi-pane split in `SHIP` shows only active pane full-width, cycles via header click and `prefix+h/l`, resizes PTY to full width, and restores desktop splits untouched on resize to `>= 80`.
  - Mobile chords (`prefix+w/a/f/d/e`), `Tab`/`Shift+Tab`, `Esc`, `SPACES`/`HERD` row click returning to `SHIP`, `CHANGES` reveal switching to `FILES`, desktop `SidebarVisible`/`drawerOpen` preserved across mobile round-trip.
- Gates: `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
