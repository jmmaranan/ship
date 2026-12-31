# TUI Status Bars & Floating Toasts Design Specification

Canonical layout, mode-indicator, hint-clipping, modal-status, and toast-notification specification for **ship** (`tui/statusbar.go`, `tui/surface.go`, `tui/modal_vscroll.go`, `tui/modal_common.go`, `tui/timers.go`, `tui/lifecycle.go`, `tui/compositor.go`).

---

## 1. Desktop / Tablet Bottom Status Bar (`tui/statusbar.go`)

### 1.1 Visibility & Height Floor
- Drawn on row `full.Max.Y - 1` spanning `full.Dx()` on `theme.BarBg` whenever `!isMobile() && cfg.StatusBar && full.Dy() >= 12` (`tui/surface.go`).
- On mobile viewports (`isMobile()`), `full.Max.Y - 1` renders the mobile bottom menu bar when `full.Dy() >= 5` **except** when `prefixArmed`, `resizeMode`, or `scrollMode` is active (those transient modes take precedence in `drawStatusBar` even on mobile).

### 1.2 Mode Precedence & Pills (`drawStatusBar`)
Mode evaluation runs in strict top-down priority order:

| Priority | Condition | Pill Label | Pill Bg | Whole-Hint Set |
| --- | --- | --- | --- | --- |
| 1 | `input.prefixArmed` | `<^B> PREFIX` | `pal.Focus` | Dynamically resolved from active `cfg.Keybinds`: split, tab, tabs, focus, zoom, sidebar, resize, scroll, close, detach |
| 2 | `input.resizeMode` | `RESIZE` | `pal.Focus` | `h/← j/↓ k/↑ l/→ resize (2, Shift 6) · = equalize · Esc/Enter done` |
| 3 | `input.scrollMode` | `SCROLL` or `SCROLL +N` | `pal.Accent` | `j/k line · d/u half-page · g/G top/end · drag copy · Esc/q exit` |
| 4 | `isMobile()` | *(Mobile Menu Bar)* | — | Delegates to `drawMobileMenuBar` (see [`sidebar.md`](./sidebar.md) §8) |
| 5 | `panels.focus != panelNone` | `SPACES` / `HERD` / `FILES` / `CHANGES` / `VIEWER` / `DIFF` | `pal.Focus` | Contextual panel hints (`panelModeHints` + dynamic `Esc clear`/`Esc close`/`Esc/q hide` tail in `modeHints`) |
| 6 | Idle (`default`) | *(Idle Status Bar)* | `theme.BarBg` | Left workspace context + right shortcut hints + clickable triage badges |

- Mode pills render via `drawPill` (honoring `cfg.PillStyle`: `tonal`/`nerd`/`plain`) with bold text, followed by a 2-column gap.
- **Whole-hint clipping invariant (`drawModeStatusBar`, `drawIdleStatusRight`):** Each hint (`sep + key + " " + desc`) is measured in full before drawing; if remaining width `< fullW`, the loop breaks cleanly so **no hint ever clips mid-word**.

### 1.3 Idle Status Bar Anatomy (`drawIdleStatusBar`)
- **Left context (`drawIdleStatusLeft`, starting at `Min.X + 1`):**
  - `"◆"` (`pal.Accent` bold) + `" ship · "` (`pal.Subtext`)
  - Connection dot `"● "` (`GreenOnSubtle` for local or connected peer; `YellowOnSubtle` for non-connected peer) + machine name (`"local"` or peer name, truncated to 14 cols)
  - `" › "` (`BarMuted`) + active space name (bold `pal.Text`, truncated to 16 cols)
  - `" · "` (`BarMuted`) + active terminal CWD shortened via `shortenHomePath` (`~/` prefix, `BarMuted`), preferring `rt.vt.ReportedCwd()` over `term.EffectiveCwd()`.
- **Right triage badges (`drawStatusTriageBadges`, anchored at `Max.X - totalW - 1`, omitted if `totalW + 10 >= area.Dx()`):**
  - Blocked/error count: `"! N"` (`RedOnSubtle` on `RedSubtle`, bold) — **clickable** to invoke `actionJumpAttention()`.
  - Working count: `"<spinner> N"` (`BlueOnSubtle` on `BlueSubtle`, bold).
  - Unseen done count: `"● N"` (`GreenOnSubtle` on `GreenSubtle`, bold).
- **Middle-right shortcut summary (`drawIdleStatusRight`):**
  - Displays `<prefix> prefix │ <tab> tab · <split> split · <sidebar> sidebar · <files> files · <detach> detach` (all bound chords resolved dynamically from `cfg.Keybinds`), dropped entirely when `leftMax < Min.X + 8` so workspace identity stays readable.

---

## 2. Modal Status Bars (`tui/modal_vscroll.go`, `tui/modal_common.go`)

- Rendered on `inner.Max.Y - 1` spanning `[inner.Min.X + 1 .. inner.Max.X - 1)` on `mp.boxBg`, separated from scrollable lists above by a 1-row footer breathing spacer (`modalListVisibleRows` reserves 2 bottom rows when `rem >= 3`).
- **Canonical mode badges (`modalBadgeStyle`):**
  - `SEARCH`: `" SEARCH "` — `mp.activeFg` on `mp.activeBg` (`>= 4.5:1`, bold).
  - `FILTERED`: `" FILTERED "` — `mp.inputAccentFg` on `mp.inputBg` (`>= 4.5:1`, bold).
  - `CAPTURE`: `" CAPTURE "` — `mp.activeFg` on `mp.activeBg` (`>= 4.5:1`, bold).
  - `CONFIRM`: `" CONFIRM "` — `mp.inputErrFg` on `mp.inputBg` (`>= 4.5:1`, bold).
  - `None`: omits badge and begins hints at `inner.Min.X + 1`.
- **Hint text:** Drawn in `mp.mutedFg` (`>= 3.0:1`) starting 1 column after the badge. `boardModal.statusBar(availW)` selects progressively shorter whole-hint strings by width tier so hints do not clip mid-word.

---

## 3. Floating Toasts (`tui/surface.go`, `tui/timers.go`, `tui/lifecycle.go`)

### 3.1 Lifecycle & Auto-Dismiss Timing
- Triggered on the single-writer loop via `showToastNow(msg, isError)` (or cross-goroutine via `ShowToast(msg, isError)` which posts to `a.loop`).
- Arms/resets a single `timers.toastTimer` with **`toastDuration = 3 * time.Second`**. Replacing an active toast resets the 3s countdown cleanly; expiry clears `toast.visible` and marks the frame dirty.
- `ReloadConfig` suppresses redundant `"Config reloaded"` toasts within `toastDuration` of an in-app Settings/Keybinds save (`time.Since(a.input.lastSaveAt) > toastDuration`).

### 3.2 Geometry, Styling & Kitty Occlusion (`drawToast`, `renderFrame`)
- **Guards:** Skipped when `!visible || text == "" || full.Dx() < 10 || full.Dy() < 3`.
- **Sizing & anchor:** Message is wrapped in 1-space padding and truncated to `max(6, full.Dx() - 5)`; total width `w = ansi.StringWidth(msg) + 1` (1-col left accent bar `"▎"` + padded message). Right-aligned at `x = max(full.Min.X, full.Max.X - w - 2)`.
- **Vertical anchor:** Row `bottom.Min.Y` when the bottom bar is present, otherwise `full.Max.Y - 1`.
- **Colors:**
  - Info (`!isError`): `barFg = pal.Accent`, `bg = pal.SurfaceHi`, `fg = pal.Text`, bold.
  - Error (`isError`): `barFg = pal.Red`, `bg = theme.RedSubtle`, `fg = pal.Text`, bold.
- **Z-order, click absorption & Kitty occlusion (`tui/compositor.go`):**
  - Drawn **last** in `renderFrame()` — above panes, desktop status bar, modals, and mobile menu bar.
  - Registers a no-op `hits.OnClick(rect, ...)` so clicking a toast does not fall through to underlying chrome or panes.
  - Its returned `toastRect` is appended to `occluders` before `prepareFrameGraphics`, so Kitty images behind the toast are non-destructively occluded and cleanly restored when the toast auto-dismisses.

---

## 4. Consistency Eval Checklist

- [ ] Desktop status bar drops whole hints at narrow widths and never truncates a hint mid-word.
- [ ] Every desktop status bar chord (`prefix`, `tab`, `split`, `sidebar`, `files`, `detach`, and `PREFIX` mode hints) reflects live user overrides in `cfg.Keybinds`.
- [ ] Clicking `! N` in the idle status bar jumps directly to the highest-priority attention terminal (`actionJumpAttention`).
- [ ] Transient modes (`PREFIX`, `RESIZE`, `SCROLL`) override idle/panel/mobile bottom bars and disappear immediately on exit.
- [ ] Floating toasts auto-dismiss after `3s`, reset cleanly on consecutive toasts, absorb clicks, and register as Kitty graphics occluders.
- [ ] All modal badges (`SEARCH`, `FILTERED`, `CAPTURE`, `CONFIRM`) achieve `>= 4.5:1` contrast across all 13 themes.

---

## 5. Observed Drift (For Follow-Up)

1. **Mode pill foreground uses `pal.AccentFg` on `pal.Focus`:** `tui/statusbar.go:34..56` draws `PREFIX`, `RESIZE`, and panel mode pills with `a.pal.AccentFg` on `a.pal.Focus` instead of `contrastInk(a.pal.Focus)`, risking low contrast on themes where `Accent` and `Focus` have opposite luminance.
2. **Legacy `drawModalFooter` in `machinesModal` and `renameModal`:** `hubModal`, `boardModal`, and `launcherModal` use `drawModalStatusBar` with mode badges, whereas `machinesModal` (including its `machineModeRemove` confirmation state) and `renameModal` still call `drawModalFooter` without mode badges.
3. **Mid-word truncation in `drawModalStatusBar`:** Outside `boardModal` (which chooses width-tiered hint strings), `drawModalStatusBar` calls `truncateText(hints, rem)` and can clip hints mid-word on narrow modals instead of whole-hint dropping like `drawModeStatusBar`.
4. **Toast overlap when `status_bar = false` or on mobile:** When `bottom.Empty()` (`status_bar = false` or `full.Dy() < 12`), `drawToast` draws on `full.Max.Y - 1`, overlapping the bottom pane card border; on mobile, `bottom.Min.Y` shares the row with the mobile bottom menu bar (`[CHANGES]` pill).
5. **Toast foreground not `ensureContrast`-checked:** `drawToast` paints raw `a.pal.Text` on `pal.SurfaceHi` / `theme.RedSubtle` without verifying `>= 4.5:1` contrast.
