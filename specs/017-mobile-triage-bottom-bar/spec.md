# Specification `017`: Mobile Bottom Bar Live Triage Badges

Tracks GitHub issue `jmmaranan/ship#36`.

## 1. Overview & Motivation

On desktop, the lower-right idle status bar displays live color-coded agent triage counters (working spinner, blocked count, done count) via `tui/statusbar.go`. On mobile (`< 80` cols or `layout_mode = "mobile"`), the bottom menu bar currently renders `[SPACES] [AGENTS] [SEARCH] [FILES] [CHANGES]`, surfacing only a blocked count when space allows (`>= 48` cols) and hiding working and done counts until the user opens the Agent Board.

Milestone `017` brings live agent triage visibility directly onto the mobile bottom bar with a 6-button layout:

```text
[⠖ N] [! N] [● N] [SEARCH] [FILES] [CHANGES]
```

- Replaces `[SPACES]` and `[AGENTS]` on the mobile bottom bar with three dedicated, color-coded triage buttons (**Working**, **Blocked**, **Done**), followed by `[SEARCH]`, `[FILES]`, and `[CHANGES]`.
- Tapping any triage button opens the Agent Board (`boardModal`) directly expanded and focused on that matching section (`WORKING`, `BLOCKED`, or `DONE`), or toggles it closed strictly when `boardModal` is the topmost dialog, focused on that section, and that section is expanded.
- Compacts cleanly to color-coded numeric counts (`[N]`) alongside `SRC`/`FIL`/`CHG` on very narrow mobile viewports.

---

## 2. Triage Counts & Parity With Agent Board (`tui/mobile.go`)

Compute mobile triage counts via a pure helper `mobileAgentTriageCounts(sess *ship.Session) (working, blocked, done int)`:
- Counts **live coding-agent terminals only** (`t.IsLive() && isAgentTerminal(&t)`), classified with the exact same `classifyBoardBucket(t.TriageState())` rules used by `boardModal`:
  - `working`: `boardWorking` (`triageWorking`)
  - `blocked`: `boardBlocked` (`triageBlocked` or `triageError`)
  - `done`: `boardDone` (`triageDone`, i.e., unseen completed turns)
- Guarantees 100% parity between the number on each mobile bar button and the count displayed in the corresponding Agent Board section header (`WORKING (N)`, `BLOCKED (N)`, `DONE (N)`).

---

## 3. Mobile Bottom Bar Layout, Responsive Tiers & Contrast

### 3.1 Button Order & Semantic Identity
Six centered buttons rendered inside `drawMobileMenuBar` within `[area.Min.X + 1 .. area.Max.X - 1)` (`mobileMenuPadX = 1`, `innerW = area.Dx() - 2`, keeping 1-col `BarBg` padding on left and right as click-absorbing no-ops; `mobileBottomBarHeight(fullH)`: `3` rows when `fullH >= 14` with a 1-row `BarBg` top spacer on `full.Max.Y - 3`, pills centered on `full.Max.Y - 2`, a 1-row `BarBg` bottom spacer on `full.Max.Y - 1`, and full 3-row pill click targets `uv.Rect(x, area.Min.Y, w, area.Dy())`; `1` row at `5..13`; omitted `< 5`; transient modes `PREFIX`/`RESIZE`/`SCROLL` center vertically on `area.Min.Y + 1` in the same 3-row strip):

| Slot | Target Action | Full Glyph Label | Narrow Numeric Label | Semantic Color (Active / Count > 0 / Count == 0) |
| --- | --- | --- | --- | --- |
| 1 | Working (`boardWorking`) | `<spinner> <N>` | `<N>` | Focus pill / `BlueOnSubtle` on `BlueSubtle` (bold) / `pal.Blue` on `ChipBg` |
| 2 | Blocked (`boardBlocked`) | `! <N>` | `<N>` | Focus pill / `RedOnSubtle` on `RedSubtle` (bold) / `pal.Red` on `ChipBg` |
| 3 | Done (`boardDone`) | `● <N>` | `<N>` | Focus pill / `GreenOnSubtle` on `GreenSubtle` (bold) / `pal.Green` on `ChipBg` |
| 4 | Search (`hubModal`) | `SEARCH` | `SRC` | Focus pill / `inactiveFg` on `ChipBg` |
| 5 | Files (`panelFiles`) | `FILES` | `FIL` | Focus pill / `inactiveFg` on `ChipBg` |
| 6 | Changes (`panelChanges`) | `CHANGES` | `CHG` | Focus pill / `inactiveFg` on `ChipBg` |

- **Working spinner glyph:** Uses `workingSpinnerGlyph(a.cfg.AnimateSpinner && counts.working > 0, a.panels.spinnerFrame)` (v1's 8-frame middle-row Braille spinner `⠖⠒⠲⠰⠴⠤⠦⠆` animated strictly when `working > 0 && a.cfg.AnimateSpinner`, static `"⠖"` when `working == 0` or `!a.cfg.AnimateSpinner` so zero-count buttons never freeze on a stale frame or animate from plain shells; remains visible even when `icon_style = "off"`).

### 3.2 Dynamic Width-Fit Compaction Cascade
Rather than brittle width cutoffs that can clip on 2-digit counts, `buildMobileMenuButtons` selects the richest tier whose measured `mobileButtonsTotalWidth(btns, gap) <= availW`:

1. **Tier 1 (Full Padded, `gap = 1`):** `" ⠖ 2 "`, `" ! 1 "`, `" ● 3 "`, `" SEARCH "`, `" FILES "`, `" CHANGES "`
2. **Tier 2 (Full Unpadded, `gap = 1`):** `"⠖ 2"`, `"! 1"`, `"● 3"`, `"SEARCH"`, `"FILES"`, `"CHANGES"`
3. **Tier 3 (Compact Padded Numeric + Short Panels, `gap = 1`):** `" 2 "`, `" 1 "`, `" 3 "`, `"SRC"`, `"FIL"`, `"CHG"`
4. **Tier 4 (Compact Unpadded Numeric + Short Panels, `gap = 1` → `gap = 0` fallback):** `"2"`, `"1"`, `"3"`, `"SRC"`, `"FIL"`, `"CHG"`

### 3.3 Contrast Floors (All 13 Built-In + Omarchy Themes)
- **Active pill** (`boardModal` open with active section matching that triage slot, or `SEARCH`/`FILES`/`CHANGES` active): bold `modePillFg(a.pal.Focus)` on `a.pal.Focus` (`>= 4.5:1`).
- **Count `> 0` triage pill (inactive):** bold `ensureContrast(semanticOnSubtle, semanticSubtle, pal.Text, contrastInk(semanticSubtle), 4.5)` on `BlueSubtle` / `RedSubtle` / `GreenSubtle` (`>= 4.5:1`).
- **Count `== 0` triage pill (inactive):** color-coded `ensureContrast(pal.Blue/pal.Red/pal.Green, ChipBg, pal.Text, contrastInk(ChipBg), minContrast)` on `ChipBg` (starting from the theme's `pal.Blue`/`pal.Red`/`pal.Green` hues so light themes like `catppuccin_latte` preserve clear blue/red/green hue separation; `>= 4.5:1` bold in compact numeric Tiers 3–4, `>= 3.0:1` in glyph Tiers 1–2).
- **Inactive panel pill (`SEARCH`/`FILES`/`CHANGES`):** `ensureContrast(pal.Subtext, ChipBg, pal.Text, contrastInk(ChipBg), 3.0)` on `ChipBg`.

---

## 4. Tap Interaction & Agent Board Section Focus (`tui/mobile.go`, `tui/modal_board.go`)

1. **Tapping a triage button (`handleMobileTriageTap(target boardBucket)`):**
   - No-op when `a.input.isHubCapturing()`.
   - **Toggle closed** strictly when `boardModal` is the **topmost** modal, its active bucket equals `target` (`bm.col == int(target)`), AND `bm.expanded[target]` is `true`: closes `boardModal` (`popModalNow(modalBoardID)`), resets `drag`, calls `resetToTerminalPane()`, and marks frame dirty.
   - **Switch / expand in place** when `boardModal` is open (either on a different bucket, collapsed on `target`, or buried underneath another modal — in which case modals above `boardModal` are dismissed first): clears `drag`, `bm.prefixArmed`, `bm.filtering`, and any stale `bm.filter.text` (refreshing buckets so displayed counts match the mobile bar 1:1), expands `target`, and jumps cursor & scroll directly to `target`'s section header at the top of the viewport (`bm.accScroll = math.MaxInt` before `syncAccCursorToHeader` so `clampBoardScroll` brings the header and its cards into view).
   - **Open fresh** when `boardModal` is not open: dismisses non-hub modals and hub modal, calls `resetToTerminalPane()`, opens `boardModal`, and jumps to `target` with `accScroll = math.MaxInt` so the section header and its workspace-grouped cards appear immediately at the top of the list.
2. **Active highlight tracking:**
   - When `boardModal` is the **topmost** modal, whichever bucket matches `bm.col` (`boardWorking`, `boardBlocked`, or `boardDone`) renders as the active Focus pill on the mobile bottom bar (if the user navigates inside the Agent Board to `IDLE`, or another modal sits on top of `boardModal`, none of the 3 triage pills highlights as active, while tapping any of the 3 dismisses covering modals and jumps directly to that section).
3. **Accessing `SPACES` on mobile:**
   - While `[SPACES]` is removed from the mobile bottom bar, workspaces remain directly accessible via `prefix+w` (`toggle_spaces`), `prefix+(` / `prefix+)` (`prev_space` / `next_space`), `[SEARCH]` (Command Palette workspace switching), and `Tab` / `Shift+Tab` (`cycleMobileFocus`, which still supports `panelSpaces`).

---

## 5. Architecture & Guardrails

- **AST & LOC budgets (`arch_test.go`, `task layout:check`):**
  - `tui.App`: **0 new fields, 0 new methods, 0 new free functions taking `App`/`*App`** (`15/29` fields, `60/60` methods — AT CAP).
  - `outerCompositor`: **0 new fields, 0 new methods** (`23/29` fields, `65/65` methods — AT CAP; `drawMobileMenuBar` already exists).
  - `coreSync`: **0 new fields, 0 new methods** (`29/29` fields, `65/65` methods — AT CAP).
  - Place new helpers as pure package functions or methods on `*panelState` / `*inputState` / `*boardModal` (all well below caps).
  - All `.go` files `<= 800` LOC, `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`.
- **Canonical spec sync:** Update `specs/tui/sidebar.md` (§8 Mobile Menu Bar), `specs/tui/responsive.md` (§1.2, §2 Mobile Menu Bar), and `specs/tui/statusbar-and-toasts.md` (§1.1, §1.2).
