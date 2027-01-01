# Specification `013`: Mobile UI Polish (Agent Board Spacing, Bottom Bar Spacer & Tap Reliability)

Tracks GitHub issue `jmmaranan/ship#28`.

## 1. Overview & Motivation

Three mobile UX polish issues were observed during live narrow-viewport use:
1. **Agent Board (`[AGENTS]`) mobile accordion row spacing:** `drawMobileAccordion` currently draws every row (both 1-row section headers and 2-row cards) on a fixed `rowH = 2` stride, leaving a stray blank row directly beneath each section header (`BLOCKED`, `WORKING`, `DONE`, `IDLE`) and zero separation after the last card of an expanded section.
2. **Mobile bottom menu bar bottom edge breathing room:** The mobile bottom menu bar renders flush against the terminal's last row (`full.Max.Y - 1`) with no bottom spacer.
3. **Intermittent missed/delayed taps on the mobile bottom menu bar:** Taps on the bottom menu pills can fail to register immediately due to floating toasts overlapping `bottom.Min.Y`, active `?1016h` SGR-Pixel rounding/unclamped coordinates on bottom window padding, stale `dragLatch` surviving focus loss or missed mouse releases, and modal dismissal toggling the target panel off when non-hub/non-board modals are open.

Milestone `013` resolves all three items cleanly while preserving tiny-viewport safety (`40x5`, `60x6`) and desktop behavior.

---

## 2. Mobile Agent Board (`[AGENTS]`) Accordion Spacing (`tui/modal_board_render.go`, `tui/modal_board.go`)

### 2.1 Variable-Height Section Layout
Replace the fixed `rowH` slot stride in `drawMobileAccordion` with exact per-row visual heights:

- **Section header row (`▸/▾ BLOCKED/WORKING/DONE/IDLE (N)`):** Height = **`1` row**.
  - **0 blank rows** immediately following a section header:
    - When expanded and non-empty, the section's first agent card starts immediately on `headerY + 1`.
    - When collapsed or empty, the next section header starts immediately on `headerY + 1`.
- **Agent card row:** Height = **`2` rows** when `area.Dy() >= 10` (`cardH = 2`), **`1` row** when `area.Dy() < 10` (`cardH = 1`).
  - Consecutive cards within the same section stack with 0 extra blank rows between them.
- **Section trailing spacer:** **`1` non-selectable blank row** (`mp.boxBg`) inserted immediately after the **last card** of each expanded non-empty section whenever another section follows (i.e., separating the end of an expanded section from the next section header).
  - Never inserted at the top of the list.
  - Never inserted after a collapsed or empty section header.
  - Not duplicated after the final section (`IDLE`), where `modalListVisibleRows` already reserves the 1-row footer spacer above the modal status bar.

### 2.2 Visual-Line Scrolling, Hit-Testing & Controls
Because accordion rows now have variable heights (1-row headers, 1–2-row cards, 1-row trailing spacers):

- **Visual line model:** Compute a lightweight visual layout of the accordion (total visual lines `totalLines` and exact `[startLine, startLine+height)` span for each selectable `boardAccRow` index, plus spacer lines).
- **Cursor visibility (`accScroll` as visual line offset snapped to entry starts):**
  - Compute `maxScroll` as the first entry start line `>= max(0, totalLines - area.Dy())` (allowing up to 1 blank row at the bottom when `totalLines - area.Dy()` falls mid-card so the last 2-row card is never clipped). Clamp `m.accScroll` into `[0, maxScroll]` snapped to entry start lines so `drawCard` never partially clips/overdraws at the top edge of `area`, and ensure the selected entry's entire vertical span `[selStart, selEnd)` is visible inside `[accScroll, accScroll + area.Dy())`.
  - Keyboard navigation (`j`/`k`/`Up`/`Down`/`PgUp`/`PgDn`/`1`–`4`) operates on selectable `accordionRows()` entries only and never lands on a spacer.
  - Update `m.accVisible` from the number of selectable entries visible in the current viewport (at least `1`) for `PgUp`/`PgDn` stepping.
- **Exact hit-testing (`registerMobileControls`):**
  - Record each drawn selectable entry's exact screen Y span `[minY, maxY)` (instead of dividing `(sy - rect.Min.Y) / rowH`).
  - Tapping a header toggles expand/collapse; tapping a card focuses & closes; tapping a trailing spacer row or empty area below the list is a clean no-op.
- **Drag-to-scroll & vertical scrollbar:**
  - `makeMobileDragHandlers` scrolls smoothly by visual line delta snapped to entry starts and moves `m.accCursor` to a **fully visible** entry after scrolling so the next redraw does not jump `accScroll` back, preserving the tap-vs-drag guard (`dragged` threshold) and identity safety (`sp.addr`).
  - `drawModalVScroll` receives `scroll: m.accScroll`, `total: maxScroll + area.Dy()`, `visible: area.Dy()` so the scrollbar thumb accurately reaches the final card and shows whenever `totalLines > area.Dy()`.

---

## 3. Mobile Bottom Menu Bar 1-Row Bottom Spacer

### 3.1 Centralized Height Helper (`mobileBottomBarHeight`)
Introduce a single pure helper `mobileBottomBarHeight(fullH int) int` in `tui/mobile.go`:

| Viewport Height `fullH` | Returned Height | Layout |
| --- | --- | --- |
| `fullH >= 14` (`minMobileMenuSpacerRows = 14`) | **`2`** | Row `full.Max.Y - 2`: 5 centered menu pills (or transient `PREFIX`/`SCROLL` bar); Row `full.Max.Y - 1`: 1-row blank `theme.BarBg` breathing spacer |
| `5 <= fullH <= 13` (`minMobileMenuRows = 5`) | **`1`** | Compact 1-row menu bar on `full.Max.Y - 1` (preserves terminal rows on short/keyboard-open phones and `40x5` / `60x6` tiny viewports) |
| `fullH < 5` | **`0`** | Omitted |

### 3.2 Synchronized Geometry Across All Mobile Callers
Every mobile layout calculation MUST use `mobileBottomBarHeight(full.Dy())`:
1. **`computeResponsiveLayout` (`tui/surface.go`):**
   - `botH := mobileBottomBarHeight(full.Dy())`
   - `bodyMaxY = full.Max.Y - botH`
   - `out.bottom = uv.Rect(full.Min.X, bodyMaxY, full.Dx(), botH)` (when `botH > 0`).
2. **`modalBounds` (`tui/modal_common.go`):**
   - On mobile, returns `uv.Rect(full.Min.X, full.Min.Y, full.Dx(), full.Dy()-mobileBottomBarHeight(full.Dy()))`.
3. **`isEdgeToEdgeModal` (`tui/modal_common.go`):**
   - Recognizes mobile edge-to-edge modals with `box.Max.Y >= full.Max.Y-mobileBottomBarHeight(full.Dy())` so edge-to-edge mobile modals never accidentally acquire desktop borders or lose `modalInnerRect` spacing.
4. **`confirmModal.Bounds` (`tui/modal_confirm.go`):**
   - Subtracts `mobileBottomBarHeight(full.Dy())` from `avail` height on mobile so the compact centered confirm card stays centered above the 2-row bottom bar.
5. **`drawStatusBar` / `drawMobileMenuBar` (`tui/statusbar.go`, `tui/mobile.go`):**
   - `fillRect(scr, area, uv.Style{Bg: a.theme.BarBg})` paints both the pill row (`area.Min.Y`) and the bottom spacer row (`area.Min.Y + 1`, when `area.Dy() >= 2`) cleanly with `BarBg`.
   - `hits.OnClick(area, func(_, _ int) {})` absorbs stray clicks on side margins and inter-pill gaps (and below gaps/margins in the spacer row) so clicks never fall through to underlying modals or panes.
   - Pills draw visually on `y := area.Min.Y`, while each pill's click hitbox spans the full height of `area` (`uv.Rect(x, area.Min.Y, w, area.Dy())`, i.e. 2 rows when the spacer is active) so tapping either the pill or the blank spacer cell directly beneath it activates that pill; gaps and side margins remain ignored.
   - Transient modes (`PREFIX`, `RESIZE`, `SCROLL`) also draw on `area.Min.Y` while retaining the `BarBg` fill on row `area.Min.Y + 1`.

---

## 4. Mobile Bottom Bar Immediate Tap Registration Fixes

Four concrete causes of missed or delayed mobile bottom-bar clicks are fixed:

1. **Toast overlap eliminated (`tui/surface.go` `drawToast`, `tui/compositor.go`):**
   - Pass `mobile bool` (or check `a.isMobile()`) in `drawToast`.
   - On **mobile**, when `!bottom.Empty() && bottom.Min.Y > full.Min.Y`, anchor the floating toast at **`y = bottom.Min.Y - 1`** (directly above the mobile bottom menu bar) instead of `bottom.Min.Y`.
   - Desktop toast vertical anchoring (`bottom.Min.Y` when desktop status bar is visible, else `full.Max.Y - 1`) remains unchanged.
   - Result: active 3-second toasts never overlap `[SEARCH]`, `[FILES]`, or `[CHANGES]` and never swallow mobile bottom bar taps.

2. **Exact `?1016h` SGR-Pixel-to-cell scaling & pixel-mode-only clamping (`tui/compositor.go`, `tui/input_mouse.go`):**
   - Store the exact reported window pixel dimensions (`winPxW`, `winPxH` `uint32`) on `outerCompositor` (`22/29` fields), populated from `ws.Xpixel`/`ws.Ypixel` in `initSize` and from `uv.PixelSizeEvent` (and cleared on `WindowSizeEvent` until refreshed, or cleared on `uv.CellSizeEvent` when exact per-cell pixel dimensions arrive).
   - In `inputState.mouseCoords()` when `outerMousePixel` is active: if `winPxW > 0 && winPxH > 0 && width > 0 && height > 0`, map `cellX = m.X * width / int(winPxW)` and `cellY = m.Y * height / int(winPxH)` instead of dividing by truncated `ws.Xpixel / ws.Col` (eliminating 1-row downward drift on non-integer-multiple window heights such as 47 rows × 1000 px); otherwise fall back to `m.X / max(int(pw), 1)` and `m.Y / max(int(ph), 1)`.
   - Clamp `cellX` to `[0, width-1]` and `cellY` to `[0, height-1]` **strictly when `outerMousePixel` is true** (never clamp out-of-range cell-mode events).
   - Do **not** toggle outer `?1016h` on every modal/panel open or close (avoids mid-flight encoding mismatches on slow links).

3. **Stale drag/selection latch cleanup (`tui/input.go`):**
   - On `handleFocusChange(false)` (`BlurEvent`), clear `in.drag = dragLatch{}` and `in.sel.active = false` so a mouse press whose release happened outside the window never strands a stale drag latch.
   - In `handleMouseClick`, when `dispatchDragStart` does not initiate a new drag, clear any stale `in.drag = dragLatch{}` before invoking `dispatchClick`, ensuring a subsequent `MouseReleaseEvent` cannot fire a stale `onEnd` callback from a prior list/scrollbar drag.

4. **All-modal dismissal in `handleMobileMenuTap` (`tui/mobile.go`):**
   - Replace `hadModal := a.input.hasBoardModal() || a.input.hasHubModal()` with `hadModal := len(a.input.modals) > 0` so tapping `[SPACES]`, `[FILES]`, or `[CHANGES]` while ANY modal (`activityModal`, `confirmModal`, `launcherModal`, `machinesModal`, `renameModal`, `scrollSearchModal`, `boardModal`, `hubModal`) is open dismisses the modal and focuses the tapped panel on the first tap instead of toggling it off.

---

## 5. Architecture & Guardrails

- **AST & LOC budgets (`arch_test.go`, `task layout:check`):**
  - `tui.App`: **0 new fields, 0 new methods, 0 new free functions taking `App`/`*App`** (stays `14/29` fields, `60/60` methods).
  - `boardModal` (`21/29` fields): keep any accordion visual layout ephemeral (computed per draw/scroll, no extra struct bloat).
  - `tui/modal_board_render.go` is currently `784/800` LOC — extract the mobile accordion layout/rendering helpers into a dedicated **`tui/modal_board_mobile.go`** file so every file stays comfortably `<= 800` LOC and `gocyclo <= 15` / `gocognit <= 20`.
- **Canonical spec sync:** Update `specs/tui/sidebar.md` (§8 Mobile Menu Bar), `specs/tui/responsive.md` (§1.2, §2), `specs/tui/statusbar-and-toasts.md` (§1.1, §3.2, §5 #4), and `specs/tui/modal.md` (mobile `boardModal` accordion spacing & `modalBounds`).
