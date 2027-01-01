# Specification `010`: Expanded Settings & Configurable Border Style

Tracks GitHub issue `jmmaranan/ship#7`.

## 1. Overview & Motivation

`ship` v2 currently exposes 16 settings in `Settings` (`prefix+,`) and hardcodes rounded box-drawing borders (`╭─╮│╰─╯`) across all Bento panes, sidebars, tab bars, viewers, and modals.

Milestone `010` adds a live-previewed, persisted `border_style` (`rounded` / `square` / `none`) across all Bento surfaces and carries over the highest-value visual and ergonomics settings from `ship` v1 (`ship-herdr`) without introducing legacy v1-only bloat.

---

## 2. New Configuration Fields (`config.go`, `toml/config.go`)

All fields are added to `ship.Config` (bringing it to `23/29` fields, stdlib-only), `toml.rawConfig`, and `toml.encodeConfig`, with strict decode/encode validation (`*ship.Error{Kind: ship.ErrInvalid}` on unknown or invalid values) and backward-compatible defaults when omitted from `config.toml`:

| Config Key (`toml`) | Go Field & Type | Default | Valid Values / Clamping | Behavior |
| --- | --- | --- | --- | --- |
| `border_style` | `BorderStyle string` | `"rounded"` | `"rounded"`, `"square"`, `"none"` (trimmed, lowercased; empty → `"rounded"`) | Controls frame glyphs on Bento panes, 3-row workspace tab bar, sidebars/drawers, viewers, and framed/compact modals. |
| `focus_color` | `FocusColor string` | `"theme"` | `"theme"`, `"peach"`, `"coral"`, `"amber"`, `"ember"`, `"rose"`, `"lavender"`, `"sage"`, `"sky"`, `"accent"`, or `"#rrggbb"` (case-insensitive; empty → `"theme"`) | Overrides `Palette.Focus` live (adjusted via `ensureContrast(..., 3.0)` on `CanvasBg` so borders stay legible on light themes; focused titles enforce `>= 4.5:1`); `"theme"` restores the unmodified theme/Omarchy focus color (`BaseFocus`); `"accent"` mirrors `Palette.Accent`. Re-runs `deriveTheme(&pal)` so all derived focus/cursor/pill contrast floors hold. |
| `show_tab_bar` | `ShowTabBar bool` | `true` | `bool` | Shows or hides the top workspace tab bar (mirroring `status_bar`; tab switching via `SPACES` and `prefix+n`/`p`/`1..9` remains available when hidden). |
| `toast_duration_ms` | `ToastDurationMs int` | `3000` | Clamped `[1000, 15000]` ms (when `<= 0`, defaults to `3000`) | Controls floating toast auto-dismiss duration (`timerBank.armToast`). |
| `keep_terminals` | `KeepTerminals bool` | `false` | `bool` | Sets `RunRequest.Keep` when spawning new terminals in `tui/actions_spawn.go` (opt-in `herdr-core` in-place crash/restart recovery; normal interactive-shell exits with `Reason == "exited"` auto-close regardless of exit code, while crashes/signals/lost/non-shell exits keep the recovery banner; explicit closes prompt under `smart` and kill cleanly per `#30`). |
| `drawer_width` | `DrawerWidth int` | `28` | Clamped `[20, 56]` cols (when `<= 0`, defaults to `28`) | Default right code drawer (`FILES`/`CHANGES`) width in columns, matching `sidebar_width`. |

### 2.1 Focus Color Preset Table (`tui/theme.go` & `toml/config.go`)
Named `focus_color` presets resolve deterministically to opaque sRGB colors (matching `ship` v1):
- `"peach"`: `#fab387`, `"coral"`: `#f38ba8`, `"amber"`: `#f9e2af`, `"ember"`: `#e78284`, `"rose"`: `#f5c2e7`, `"lavender"`: `#b4befe`, `"sage"`: `#a6e3a1`, `"sky"`: `#89dceb`.
- `"accent"`: copies `pal.Accent`.
- `"#rrggbb"`: parsed as 24-bit RGB.
- `"theme"`: leaves `pal.Focus` untouched from `ResolvePalette`.

---

## 3. Border Style Rendering Contract (`rounded` / `square` / `none`)

### 3.1 Centralized Box Drawing (`tui/surface.go`)
Replace hardcoded corner glyphs in `drawRoundedBox` with a centralized `drawStyledBox(scr, area, borderStyle, borderSt, fillSt)` helper (retaining `drawRoundedBox` as a thin wrapper if helpful):
- **`"rounded"` *(default)*:** `╭`, `╮`, `╰`, `╯`, `─`, `│` (identical to existing behavior).
- **`"square"`:** `┌`, `┐`, `└`, `┘`, `─`, `│`.
- **`"none"`:** Fills `area` cleanly with `fillSt` and draws **no** border glyphs, keeping the exact same inner content geometry (`panelContentRect`, `modalInnerRect`, `modalFramedInnerRect`, `paneCardInner`, `HitMap` rects, Kitty graphics clip rects) so toggling `border_style` live in `Settings` never causes layout jumps, PTY reflow storms, or misaligned hitboxes.

### 3.2 Pane Cards, Stack Headers & Seams (`tui/panes.go`)
- **`"rounded"`:** `╭─ <icon> ─ <name> ... <addr> ─╮`, `╰─╯`, `│` (existing behavior).
- **`"square"`:** `┌─ <icon> ─ <name> ... <addr> ─┐`, `└─┘`, `│`.
- **`"none"`:** Draws the pane header text (triage/icon, name, address, stack pills, mobile `1/N` badge) on row `card.Min.Y` on `CanvasBg` without `╭`/`╮`/`─` box strokes, omits left/right/bottom border strokes, and relies on focused/unfocused header contrast (`pal.Focus` bold vs. muted) plus `dim_inactive_panes` to distinguish focus. Split seams remain draggable along the same 2-cell seam hitbox without drawing corner glyphs.

### 3.3 Modals (`tui/modal_common.go`)
- `drawModalBackdropAndBox` and `drawModalFramedBox` honor `cfg.BorderStyle`:
  - `"rounded"`: `╭─╮│╰─╯` (`>= 2.0:1` border contrast on `boxBg`).
  - `"square"`: `┌─┐│└─┘` (`>= 2.0:1` border contrast on `boxBg`).
  - `"none"`: borderless filled card on `boxBg` separated visually from the dimmed backdrop / underlying canvas (keeping identical `inner` rail margins and `" x "` close pill alignment).

### 3.4 Workspace Tab Bar (`tui/topbar.go`)
- When `cfg.ShowTabBar == false`: `layout.tabBar` is empty (0 rows) and panes reclaim those rows cleanly on desktop and mobile.
- When `cfg.ShowTabBar == true` and `bodyH >= 7` (3-row Bento box): honors `cfg.BorderStyle` (`rounded` / `square` / `none`, with `"none"` filling `BarBg` cleanly without box lines).

---

## 4. Settings Tab Expansion (`tui/modal_settings.go`)

Add the 6 new settings to `hubSettingsTab` with live preview (`applyConfig`) and atomic persistence (`Options.OnSaveConfig`):
1. **Border Style:** `rounded` ↔ `square` ↔ `none` (live-previewed immediately on the open Settings dialog and underlying panes/sidebars).
2. **Focus Color:** cycles `theme` → `peach` → `coral` → `amber` → `ember` → `rose` → `lavender` → `sage` → `sky` → `accent` (preserving a custom `#rrggbb` in display when configured in TOML; stepping `←`/`→` cycles presets cleanly).
3. **Show Tab Bar:** `on` / `off`.
4. **Drawer Width:** `20..56` cols (`±2` per step; also updates live `a.panels.drawerWidth` when changed via Settings or config reload).
5. **Toast Duration:** `1000..15000 ms` (`±1000 ms` per step, displayed as e.g. `3000 ms`).
6. **Keep Terminals:** `on` / `off` (description: `"Recover on loss (--keep; prompts on close)"`).
7. **Theme display polish:** When `cfg.Theme` is `"auto"`, `"default"`, or `"omarchy"` and `a.pal.Name != ""`, display `<slug> (<resolved>)` (e.g., `omarchy (tokyo-night)`) so the user sees which Omarchy/fallback palette is active.

All rows remain searchable via `/` filter, scroll cleanly with `drawModalVScroll`, and pass `>= 4.5:1` / `>= 3.0:1` contrast across all 13 built-in palettes and Omarchy themes.

---

## 5. Architecture & Guardrails

- **Inward DAG (`task layout:check`):** `config.go` stays stdlib-only; `toml/` imports only stdlib + `ship` + `BurntSushi/toml`; `tui/` never imports `toml/`.
- **AST & LOC ceilings (`arch_test.go` + `taskfile.yaml`):**
  - `ship.Config`: `23/29` fields.
  - `tui.App`: **0 new fields, 0 new methods, 0 new free functions taking `App`/`*App`** (stays `14/29` fields, `60/60` methods).
  - `vt.PaneVT`: untouched (`29/29` fields, `155/155` methods).
  - Every `.go` file `<= 800` LOC.
- **Specs sync:** Update `specs/tui/theme-and-contrast.md` (§4.4), `specs/tui/tab.md` (`show_tab_bar`), `specs/tui/statusbar-and-toasts.md` (`toast_duration_ms`), `specs/tui/modal.md` (`border_style`), and `specs/005-tui-shell/spec.md`.
