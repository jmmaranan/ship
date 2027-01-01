# Plan: `010` — Expanded Settings & Configurable Border Style (`#7`)

## Objective

Implement `specs/010-settings-and-border-style/spec.md` (GitHub issue `jmmaranan/ship#7`):
1. Add `border_style` (`rounded` / `square` / `none`), `focus_color` (`theme` / presets / `#rrggbb`), `show_tab_bar`, `toast_duration_ms`, `keep_terminals`, and `drawer_width` to `ship.Config`, `toml/config.go`, and `hubSettingsTab`.
2. Route all Bento boxes (panes, stack headers, tab bar, sidebars/drawers, viewers, modals) through centralized `border_style` rendering with zero layout shift on live toggle.
3. Apply `focus_color` overrides cleanly before `deriveTheme(&pal)` so contrast floors hold across all built-in and Omarchy themes.

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods, `14/29` fields):** Add **0 fields**, **0 methods**, and **0 free functions taking `App`/`*App`**. Put helpers on `outerCompositor`, `hubSettingsTab`, or pure functions taking `borderStyle string` / `*ship.Palette`.
2. **`ship.Config` / `rawConfig` / `encodeConfig` field cap:** `23/29` fields.
3. **Inward DAG (`task layout:check`):** `config.go` stdlib-only; `tui/` never imports `toml/`.
4. **File LOC & complexity caps:** Every `.go` file `<= 800` LOC; `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`; `gosec`/`bidichk`/`govulncheck` 0 issues.
5. **Contrast:** `>= 4.5:1` primary/active pills/headers, `>= 3.0:1` muted, `>= 2.0:1` visible borders across all 13 built-in palettes and every `focus_color` preset.

---

## File Plan

- `config.go` — Add `BorderStyle`, `FocusColor`, `ShowTabBar`, `ToastDurationMs`, `KeepTerminals`, `DrawerWidth` to `Config` with canonical defaults in `DefaultConfig()`.
- `toml/config.go` — Decode, validate, clamp, and encode all 6 fields (`border_style`, `focus_color` presets + `#rrggbb`, `show_tab_bar`, `toast_duration_ms` `[1000, 15000]`, `keep_terminals`, `drawer_width` `[20, 56]`).
- `toml/config_010_test.go` *(new)* — Defaults, round-trip encode/decode, case normalization, clamping, `#rrggbb` validation, and invalid-value error checks.
- `tui/theme.go` — Add pure `applyFocusColorOverride(pal *ship.Palette, focusColor string)` handling `"theme"`, `"accent"`, 8 named presets, and `"#rrggbb"`. Call it alongside `normalizePalette` + `deriveTheme` in `New` (`tui/app.go`) and `applyConfig` (`tui/lifecycle.go`).
- `tui/surface.go` —
  - Add `drawStyledBox(scr, area, borderStyle, borderSt, fillSt)` supporting `"rounded"` (`╭─╮│╰─╯`), `"square"` (`┌─┐│└─┘`), and `"none"` (borderless fill).
  - Pass `showTabBar bool` into `computeBentoLayout` (omitting `layout.tabBar` when `!showTabBar` so panes reclaim those rows cleanly).
- `tui/panes.go` — Honor `a.cfg.BorderStyle` on pane card boxes, top header corners/rules (`╭─`/`┌─`/borderless), and split seam visuals without changing inner content rects or drag hitboxes.
- `tui/topbar.go`, `tui/spaces_tree.go`, `tui/herd.go`, `tui/drawer.go`, `tui/changes_tree.go`, `tui/viewer_render.go`, `tui/diff_render.go` — Route box drawing through `drawStyledBox(..., a.cfg.BorderStyle, ...)`.
- `tui/modal_common.go` — Pass `borderStyle` into `drawModalBackdropAndBox` / `drawModalFramedBox` (or store `borderStyle string` on `modalPalette`, currently `25/29` fields -> `26/29`!) so all modals automatically honor `rounded` / `square` / `none` without changing modal call signatures!
- `tui/timers.go` & `tui/lifecycle.go` & `tui/app.go` —
  - Pass toast duration (`time.Duration(a.cfg.ToastDurationMs) * time.Millisecond`, default `3s`) to `a.timers.armToast(dur)`.
  - Sync `a.panels.drawerWidth` from `cfg.DrawerWidth` on startup (`newPanelState`) and when `cfg.DrawerWidth` changes in `applyConfig`.
- `tui/actions_spawn.go` & `tui/sync_attach.go` — Set `req.Keep = a.cfg.KeepTerminals` in `spawnTerminalForAction`; allow normal interactive-shell exits (`Reason == "exited" && isInteractiveShell(t)`, matching non-kept panes) to auto-close even when `term.Keep == true` (retaining recovery banner for signals, crashes, lost terminals, and non-shell commands).
- `tui/modal_settings.go` — Add `setBorderStyle`, `setFocusColor`, `setShowTabBar`, `setDrawerWidth`, `setToastDuration`, `setKeepTerminals` rows, live theme display `<slug> (<pal.Name>)` for dynamic slugs, and adjust/save handlers.
- `tui/settings_border_test.go` *(new)* — Comprehensive unit & integration tests:
  - `border_style = "rounded"` renders `╭╮╰╯`, `"square"` renders `┌┐└┘`, `"none"` renders zero box-drawing corners across panes, sidebars, tab bar, viewers, and modals while keeping identical inner rects & click hitboxes.
  - `focus_color` presets + `#rrggbb` + `"accent"` + `"theme"` update `pal.Focus` live and pass `>= 4.5:1` / `>= 3.0:1` contrast across all 13 built-in themes.
  - `show_tab_bar = false` hides tab bar and expands pane viewport cleanly (desktop & mobile).
  - `drawer_width` updates right drawer width live; `toast_duration_ms` controls toast expiry; `keep_terminals = true` sets `RunRequest.Keep = true` on spawn.
  - Settings tab cycles and persists all 6 new rows cleanly and searches them via `/`.
- `specs/tui/theme-and-contrast.md`, `specs/tui/tab.md`, `specs/tui/statusbar-and-toasts.md`, `specs/tui/modal.md`, `specs/005-tui-shell/spec.md` — Sync docs.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before local install & commit).
