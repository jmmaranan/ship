# TUI Theme, Contrast & Iconography Design Specification

Canonical color-token, contrast-floor, iconography, dimming, and border-style specification for **ship** (`tui/theme.go`, `tui/modal_common.go`, `tui/programs.go`, `toml/themes.go`, `toml/omarchy.go`, `tui/modal_contrast_test.go`). Written as an evaluable consistency rubric across all 13 built-in palettes and live Omarchy themes.

---

## 1. Palette Resolution & Omarchy Live Overrides

### 1.1 Built-in Theme Slugs (`toml/themes.go`)
- `BuiltinThemes()` exposes 13 canonical slugs (`-` and `_` normalized equivalently):
  `auto`, `default`, `omarchy`, `catppuccin`, `catppuccin_latte`, `tokyo_night`, `tokyo_night_day`, `dracula`, `nord`, `gruvbox`, `gruvbox_light`, `one_dark`, `solarized`.
- `auto`, `default`, and `omarchy` probe the live Omarchy theme first and fall back cleanly to `catppuccin` when unavailable.
- `ensurePaletteComplete` (and `tui.normalizePalette`) guarantees every `ship.Palette` field (`Bg`, `Surface`, `SurfaceHi`, `Border`, `Focus`, `Accent`, `AccentFg`, `Text`, `Subtext`, `Muted`, `Green`, `Yellow`, `Red`, `Blue`) is a non-nil opaque `color.RGBA` (`A: 0xff`).

### 1.2 Omarchy Theme Discovery & Mapping (`toml/omarchy.go`)
- Probes `$XDG_STATE_HOME/omarchy/current/theme/colors.toml` (default `~/.local/state/…`), then `$XDG_CONFIG_HOME/omarchy/current/theme/colors.toml` (default `~/.config/…`), alongside sibling `theme.name` and `theme.generation` files.
- **Polarity detection (`detectOmarchyLight`):** Explicit `mode == "light"` / `"dark"` wins; otherwise falls back to `luminance(background) >= 135`. Base fallback palette is `catppuccin_latte` (light) or `catppuccin` (dark).
- **Distinct `Focus` selection (`pickDistinctFocus`):** Selects the first present key in `orange → color11 → magenta → color5 → color13 → red → color1 → yellow → color3` that differs from `pal.Accent`, ensuring focused chrome remains visually distinct from accent highlights.
- **Live watcher (`toml/watch.go`):** Polls stat + `theme.generation` + `theme.name` signatures every `1500ms` (default) so atomic symlink swaps reload without `fsnotify` descriptor breakage.

---

## 2. Semantic Color Tokens & Elevation Planes (`tui/theme.go`)

`deriveTheme(pal)` computes a 5-step tonal elevation model plus contrast-checked semantic tokens from `ship.Palette`:

### 2.1 Surface Elevation & Light/Dark Pole Derivation
- **Polarity (`isLight`):** `luminance(pal.Bg) >= 130` (Rec. 709 byte luminance `0.2126*R + 0.7152*G + 0.0722*B`).
- **Contrast pole:** Pure white `#ffffff` on dark themes; dark ink `#11111b` on light themes.
- **Base elevation planes (`deriveBasePlanes`):**
  - `CanvasBg = pal.Bg` (terminal panes, file/diff viewer bodies).
  - Light themes (`isLight`): darken downward — `RailBg = mix(Bg, black, 0.045)`, `BarBg = mix(Bg, black, 0.085)`.
  - Near-black dark themes (`luminance(Bg) < 24.0`, e.g. `vantablack`): elevate upward — `RailBg = mix(Bg, white, 0.045)`, `BarBg = mix(Bg, white, 0.075)`.
  - Standard dark themes: deepen chrome — `RailBg = mix(Bg, black, 0.20)`, `BarBg = mix(Bg, black, 0.30)`.
- **Derived interactive planes:**
  - `ChipBg = mix(BarBg, Text, 0.075)` (inactive pills, filter bars).
  - `ActiveRowBg = mix(RailBg, Accent, 0.16)` (active workspace/terminal row).
  - `CursorRowBg = mix(RailBg, Focus, 0.24)` — boosted to `mix(RailBg, Focus, 0.40)` whenever `rgbDistance(ActiveRowBg, CursorRowBg) < 18` so cursor and active rows stay distinguishable.
  - `Hairline = mix(Bg, Border, 0.60)` (unfocused card and panel borders).
  - Soft semantic containers on `BarBg` / `RailBg`: `AccentSubtle` (`0.20`), `FocusSubtle` (`0.22`), `GreenSubtle` (`0.18`), `BlueSubtle` (`0.18`), `YellowSubtle` (`0.18`), `RedSubtle` (`0.20`), `RailRedSubtle` (`0.16`).

### 2.2 Modal Token Palette (`modalTextStyles` in `tui/modal_common.go`)
- `boxBg = RailBg`, `headerBg = BarBg`, `inputBg = ChipBg`, `cursorBg = CursorRowBg`, `activeBg = Focus`.
- Every foreground token (`primaryFg`, `headerAccentFg`, `inputFg`, `inputAccentFg`, `inputErrFg`, `activeFg`, `warnFg`, `errFg`, `okFg`, `cursorFg`, `mutedFg`, `headerMutedFg`, `inputMutedFg`, `borderFg`) is computed through `ensureContrast` against its actual surface background.

---

## 3. WCAG Contrast Ceilings

All foreground/background pairs MUST satisfy WCAG 2.1 relative-luminance contrast ratios (`contrastRatio(fg, bg)` in `tui/theme.go`) across every built-in and Omarchy palette (including `vantablack`, `everforest`, `rose_pine`, and light themes):

| UI Element Class | Minimum Ratio | Enforcement Mechanism |
| --- | --- | --- |
| Primary text, modal headers, active tab/mode/badge pills, selected row titles, diff code & `+`/`-` gutter markers, triage pill foregrounds (`*OnSubtle`, `RailRedFg`) | **`>= 4.5:1`** | `minPillContrast = 4.5`, `minModalTextContrast = 4.5`, `contrastInk(bg)` + `ensureContrast` |
| Muted subtitles, breadcrumbs, ages, inactive tab/menu pills, inactive filter prompts, scrollbar tracks & thumbs, viewer line-number gutter | **`>= 3.0:1`** (target `3.2:1`) | `minInactiveContrast = 3.0`, `minModalMutedContrast = 3.0`, `minMutedContrast = 3.2` via `ensureContrast` |
| Unfocused dialog/panel borders (`borderFg` on `boxBg`) | **`>= 2.0:1`** | `ensureContrast(pal.Border, boxBg, pal.Text, pole, 2.0)` |

- **`ensureContrast` progression:** Returns `fg` unchanged if already `>= minRatio`; otherwise steps `10%..100%` toward `text`, then `10%..100%` toward `pole` (`#ffffff` or `#11111b`).
- **`contrastInk(bg)`:** Evaluates WCAG contrast against `#11111b` and `#ffffff` and returns whichever produces the higher ratio.
- **Hardened floors (`022`):** Inactive tabs (`tui/topbar.go`) and inactive stack header pills (`tui/panes.go`) pass through `ensureContrast(..., minInactiveContrast)` (`>= 3.0:1`, covering `tokyo_night_day`), and `drawToast` (`tui/surface.go`) anchors fallback text to `contrastInk(bg)` so mid-tone custom `SurfaceHi` palettes stay `>= 4.5:1`.

---

## 4. Dimming, Iconography, Pills & Borders

### 4.1 Inactive Pane Dimming (`cfg.DimInactivePanes`)
- Default `true`. Passed into `rt.vt.Blit` as `vt.BlitOptions{DimInactive: dimInactive && !focused}`.
- Never alters focused pane colors or chrome contrast.

### 4.2 Icon Style (`cfg.IconStyle`: `unicode` | `nerd` | `off`)
- Default `unicode`. Live-switchable from Settings without restart.
- **`off`:** Suppresses all program icons (`detectProgram` returns `""`), group category icons (`PINNED`, `AGENTS`, `TERMINALS`), and switches diff comment badges/prefixes to ASCII (`c:N`, `c [L..]`). Triage status glyphs (`!`, `●`, `?`, `×`, `○`, spinner) remain visible so operational state is never lost.
- **Program icons (`tui/programs.go`):**
  - Agents: `claude` (`✦` / `\uf0e7`, `Focus`), `agy` (`◈` / `\uf135`, `Accent`), `codex` (`⬢` / `\uf121`, `Green`), `gemini` (`❖` / `\uf005`, `GeminiColor`), generic agent (`◉` / `\uf544`, `Blue`).
  - Tools: editor (`✎` / `\ue62b`, `Green`), git (`⎇` / `\ue702`, `Focus`), shell (`❯` / `\uf120`, `Subtext` / `GreenOnSubtle` on pane card), CLI (`▪` / `\uf489`, `Subtext`).
- **Triage spinner (`cfg.AnimateSpinner`):** 8-frame vertically-centered 2×2 middle-row Braille spinner (`⠖⠒⠲⠰⠴⠤⠦⠆`, matching v1 so it aligns dead-center with lowercase labels and dots) ticked at `100ms` (`spinnerInterval`) only while `workingTerminalCount() > 0`; freezes on `⠖` when `AnimateSpinner == false`.

### 4.3 Pill Style (`cfg.PillStyle`: `tonal` | `nerd` | `plain`)
- Used by `drawPill` (stack member pills, status bar mode pills, status triage badges):
  - `tonal` (default): half-block end caps `"▐"` / `"▌"` (`Fg: pillBg, Bg: outerBg`).
  - `nerd`: Powerline rounded caps `"\ue0b6"` / `"\ue0b4"`.
  - `plain`: space-padded rectangular fill (`" " + text + " "`); also used automatically when `maxW < 4`.

### 4.4 Border Style (`cfg.BorderStyle`: `rounded` | `square` | `none`) & `focus_color`
- **Border styles (`drawStyledBox` in `tui/surface.go`):** All framed Bento surfaces (pane cards, 3-row workspace tab bar, `SPACES`, `HERD`, `FILES`, `CHANGES`, `FILE VIEWER`, `DIFF VIEWER`, and framed/desktop modals) honor `cfg.BorderStyle`:
  - `rounded` *(default)*: `╭─╮│╰─╯`.
  - `square`: `┌─┐│└─┘`.
  - `none`: borderless solid fill keeping identical inner content geometry, hitboxes, and Kitty graphics clip rects so live toggles never shift layout (continuous top/bottom/side borders are omitted while inward pane title bars on `card.Min.Y + 1` stay aligned and rely on header contrast + `dim_inactive_panes`).
- **Tiny-viewport degradation:** `drawStyledBox` degrades to solid fill when `area.Dx() < 2 || area.Dy() < 2`; pane cards omit borders below `4x3`; framed modals omit borders below `6x6` when edge-to-edge.
- **Focus color override (`cfg.FocusColor`, `applyFocusColorOverride` in `tui/theme.go`):** Accepts `"theme"` (default), `"accent"`, 8 presets (`peach`, `coral`, `amber`, `ember`, `rose`, `lavender`, `sage`, `sky`), or `"#rrggbb"`, applied before `deriveTheme(&pal)` so all derived focus/cursor/pill contrast floors hold.

---

## 5. Consistency Eval Checklist

- [ ] Every built-in theme (all 13 slugs) plus near-black (`vantablack`) and light (`catppuccin_latte`, `tokyo_night_day`, `gruvbox_light`) palettes pass `>= 4.5:1` on primary text, active pills, headers, and selected titles.
- [ ] All muted subtitles, inactive pills, filter placeholders, and scrollbar thumbs pass `>= 3.0:1` against their actual rendered cell backgrounds.
- [ ] Modal and panel borders pass `>= 2.0:1` against `boxBg` / `RailBg` / `CanvasBg`.
- [ ] `CursorRowBg` and `ActiveRowBg` maintain `rgbDistance >= 18` so keyboard focus is always distinct from active selection.
- [ ] `icon_style = "off"` produces zero Unicode/Nerd decorative icons while keeping triage glyphs and ASCII `c:N` badges legible.
- [ ] `DimInactivePanes = true` dims only unfocused pane bodies and leaves focused pane + chrome unaffected.
- [ ] Live Omarchy theme swap updates `a.pal`, `a.theme`, and every live `PaneVT` palette on the next frame with zero restart.

---

## 6. Observed Drift (For Follow-Up)

1. ~~**Status bar mode pills use `pal.AccentFg` on `pal.Focus`:**~~ *(Resolved in Issue #19 — `tui/statusbar.go` now computes `modePillFg(bg)` via `contrastInk`/`ensureContrast(..., 4.5)` for all mode pills.)*
2. **Duplicate `contrastInk` algorithms:** `toml/themes.go` picks `#11111b`/`#f8f8f2` using Rec. 709 byte luminance (`>= 130`), while `tui/theme.go` picks `#11111b`/`#ffffff` using WCAG `contrastRatio`.
3. **Three light/dark polarity thresholds:** `tui/theme.go` uses `luminance >= 130`, `toml/omarchy.go` uses `luminance >= 135`, and `tui/viewer.go` (`isDarkColor`) uses `< 32768` (~`128` in 8-bit space).
4. ~~**Floating toast foreground not contrast-guarded:**~~ *(Resolved in Issue #19 — `tui/surface.go` `drawToast` now guards `fg` at `>= 4.5` and `barFg` at `>= 3.0`.)*
5. **Split muted contrast constants:** `minMutedContrast = 3.2` (`tui/theme.go`) vs. `minInactiveContrast = 3.0` (`tui/mobile.go`) vs. `minModalMutedContrast = 3.0` (`tui/modal_common.go`, with `+0.2` added selectively on some fields).
