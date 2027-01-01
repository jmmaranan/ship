# Plan: `013` — Mobile UI Polish (`#28`)

## Objective

Implement `specs/013-mobile-ui-nits/spec.md` (GitHub issue `jmmaranan/ship#28`):
1. Fix Mobile Agent Board (`[AGENTS]`) accordion section spacing: 0 blank rows after section headers, 1-row non-selectable blank spacer after the last item of each expanded non-empty section (before the next section), with accurate variable-height scrolling, hit-testing, drag-to-scroll, and scrollbar.
2. Add a 1-row `BarBg` bottom breathing spacer below the mobile bottom menu bar when `full.Dy() >= 14` (compacting to 1 row at `5..13` and hidden `< 5`), synchronized across `computeResponsiveLayout`, `modalBounds`, `isEdgeToEdgeModal`, `confirmModal.Bounds`, and `drawMobileMenuBar`, with each pill's click hitbox spanning the full `area.Dy()` height (2 rows when spacer is active; gaps and side margins remain no-ops).
3. Fix intermittent missed/delayed mobile bottom-bar taps: anchor mobile toasts above `bottom` (`bottom.Min.Y - 1`), track exact `winPxW`/`winPxH` for `?1016h` pixel-to-cell scaling (with pixel-mode-only clamping and no `?1016h` mode churn), clear stale `dragLatch`/`sel` on `BlurEvent` and non-drag clicks, and fix `hadModal := len(a.input.modals) > 0` in `handleMobileMenuTap`.

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods, `14/29` fields):** Add **0 fields**, **0 methods**, and **0 free functions taking `App`/`*App`**.
2. **800 LOC file cap:** `tui/modal_board_render.go` is `784` LOC and `tui/input.go` is `795` LOC — move mobile accordion helpers into **`tui/modal_board_mobile.go`** and mouse helpers into **`tui/input_mouse.go`** so every file stays well under `800` LOC.
3. **Tiny-viewport safety:** `40x5`, `60x6`, and `1x1` render cleanly with zero panics and zero out-of-bounds draws.
4. **Desktop behavior unchanged:** Desktop/tablet status bar, desktop toast anchor, desktop modals, and 4-col / 2×2 Kanban board remain untouched.

---

## File Plan

- `tui/modal_board_mobile.go` *(new — extracted from `tui/modal_board_render.go`)* —
  - Define pure visual-line layout helper (`buildAccordionLayout(acc, buckets, cardH)`) producing per-entry `{startLine, height}` spans and `totalLines`:
    - Header row: `height = 1`, 0 blank lines after header.
    - Card row: `height = cardH` (`2` when `area.Dy() >= 10`, else `1`).
    - Trailing spacer: `+1` blank line after the last card of an expanded non-empty section whenever another section follows.
  - Update `drawMobileAccordion`:
    - Clamp and snap `m.accScroll` to entry start lines so `drawCard` never clips above `area.Min.Y`, keeping the selected entry `[selStart, selEnd)` fully visible within `[accScroll, accScroll + area.Dy())`.
    - Draw headers (1 row) and cards (`cardH` rows, clipped cleanly if partially at viewport bottom) at `area.Min.Y + (entry.startLine - m.accScroll)`; skip spacer lines (leaving `mp.boxBg` blank).
    - Record drawn hit spans `[]drawnMobSpan{{minY, maxY, target, addr}}`.
  - Update `registerMobileControls` & `makeMobileDragHandlers`:
    - Hit-test taps against exact `drawnMobSpan` `[minY, maxY)` ranges (taps on spacer rows do nothing).
    - Drag-to-scroll adjusts `m.accScroll` snapped to entry starts and moves `m.accCursor` to a **fully visible** entry so the next redraw does not jump back.
    - Wire `drawModalVScroll` with `scroll: m.accScroll`, `total: totalLines`, `visible: area.Dy()`.
  - Update wheel handler so `m.accCursor` steps over selectable `accordionRows()` cleanly and snaps `m.accScroll` via redraw.
- `tui/modal_board_render.go` —
  - Remove moved mobile accordion functions (now in `tui/modal_board_mobile.go`), keeping file well below `800` LOC.
- `tui/mobile.go` —
  - Add `minMobileMenuSpacerRows = 14` and `mobileBottomBarHeight(fullH int) int`.
  - In `handleMobileMenuTap`: use `hadModal := len(a.input.modals) > 0` instead of `hasBoardModal() || hasHubModal()`.
  - In `drawMobileMenuBar`: keep `fillRect(scr, area, ...)` + `hits.OnClick(area, noop)` over full `area`, draw pills on `y := area.Min.Y`, and register each pill's click hitbox as `uv.Rect(x, y, w, area.Dy())` (2 rows when spacer is active; gaps/margins remain absorbed).
- `tui/surface.go` —
  - Update `computeResponsiveLayout` to use `botH := mobileBottomBarHeight(full.Dy())`.
  - Update `drawToast`: when `a.isMobile() && !bottom.Empty() && bottom.Min.Y > full.Min.Y`, anchor at `y = bottom.Min.Y - 1`.
- `tui/modal_common.go` —
  - Update `modalBounds` (mobile branch) and `isEdgeToEdgeModal` to use `mobileBottomBarHeight(full.Dy())`.
- `tui/modal_confirm.go` —
  - Update `confirmModal.Bounds` (mobile branch) to subtract `mobileBottomBarHeight(full.Dy())`.
- `tui/compositor.go` —
  - Store `winPxW, winPxH uint32` on `outerCompositor` (`22/29` fields), set from `ws.Xpixel`/`ws.Ypixel` in `initSize` and from `PixelSizeEvent`, cleared on `WindowSizeEvent` / `CellSizeEvent`.
- `tui/input.go` & `tui/input_mouse.go` *(new — extracted from `tui/input.go`)* —
  - Move mouse handlers to `tui/input_mouse.go` so `tui/input.go` stays well below `800` LOC.
  - In `mouseCoords`: when `outerMousePixel` is true, use `m.X * width / int(winPxW)` / `m.Y * height / int(winPxH)` when `winPxW > 0 && winPxH > 0` (else `m.X / max(int(pw), 1)`), and clamp to `[0, width-1]` / `[0, height-1]` **only** when `outerMousePixel` is true.
  - In `handleFocusChange(false)`: clear `in.drag = dragLatch{}` and `in.sel.active = false`.
  - In `handleMouseClick`: clear stale `in.drag = dragLatch{}` when `dispatchDragStart` does not start a new drag.
- `tui/mobile_nits_test.go` *(new)* — Unit tests covering:
  - Agent Board mobile accordion spacing: exact Y rows for collapsed `BLOCKED (0)` -> expanded `WORKING (2)` (card 0 directly below header at `headerY+1`, card 1 at `headerY+3`, blank spacer at `headerY+5`, `DONE` header at `headerY+6`); tapping header, card, and spacer; keyboard nav skips spacers; drag-to-scroll and scrollbar on long lists; `area.Dy() < 10` compact 1-row card mode.
  - Mobile bottom bar 1-row bottom spacer: `full.Dy() >= 7` gives `bottom.Dy() == 2` (`full.Max.Y - 2` pills + `full.Max.Y - 1` `BarBg` spacer absorbing clicks); `full.Dy() == 5` and `6` compact to `bottom.Dy() == 1`; `full.Dy() < 5` omits bar; `modalBounds`, `isEdgeToEdgeModal`, and `confirmModal.Bounds` all stay above `bottom.Min.Y`.
  - Mobile tap reliability:
    - Active toast on mobile draws at `bottom.Min.Y - 1` and does NOT block clicks on `[SEARCH]` / `[FILES]` / `[CHANGES]`.
    - `?1016h` outer pixel mouse disables while modals/mobile panels are open and restores on dismiss; out-of-bounds pixel Y (`height*ph + 5`) clamps cleanly to `height-1`.
    - Stale `in.drag` cleared on `BlurEvent` and non-drag click (subsequent `MouseReleaseEvent` does not fire stale `onEnd`).
    - Tapping `[SPACES]` while `activityModal` or `confirmModal` is open over `panelSpaces` dismisses the modal and keeps `SPACES` focused on the first tap.
- Existing tests to audit and update where `full.Max.Y - 1` mobile bottom bar Y was hardcoded:
  - `tui/mobile_test.go`, `tui/modal_mobile_r3_test.go`, `tui/modal_board_test.go`, `tui/modal_board_r2_test.go`, `tui/modal_board_r3_test.go`, `tui/modal_confirm_test.go`, `tui/modal_confirm_review_test.go`, etc.
- `specs/tui/sidebar.md`, `specs/tui/responsive.md`, `specs/tui/statusbar-and-toasts.md`, `specs/tui/modal.md` — Sync canonical TUI specs.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before local install & commit).
