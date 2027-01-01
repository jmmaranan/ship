# Plan: `017` — Mobile Bottom Bar Live Triage Badges (`#36`)

## Objective

Implement `specs/017-mobile-triage-bottom-bar/spec.md` (GitHub issue `jmmaranan/ship#36`):
1. Replace `[SPACES]` and `[AGENTS]` on the mobile bottom menu bar with 3 live color-coded triage buttons (`[spinner N]`, `[! N]`, `[● N]`) followed by `[SEARCH]`, `[FILES]`, `[CHANGES]`.
2. Wire tapping any triage button to open (or switch within) the Agent Board (`boardModal`) expanded and focused directly on that matching section (`WORKING`, `BLOCKED`, or `DONE`), or toggle closed if already focused on that section.
3. Implement a 4-tier responsive compaction cascade down to color-coded numeric `[N]` pills + `SRC`/`FIL`/`CHG` on very narrow mobile screens, preserving `>= 4.5:1` / `>= 3.0:1` contrast across all themes, 1-col horizontal `BarBg` padding, and 3-row pill click hitboxes.

---

## Guardrails (STRICT)

1. **`tui.App` (`60/60` methods), `outerCompositor` (`65/65` methods), `coreSync` (`29/29` fields, `65/65` methods):** Add **0 fields**, **0 methods**, and **0 free functions taking `App`/`*App`** on all three! Keep all new helpers as pure functions or methods on `*panelState` / `*inputState` / `*boardModal`.
2. **800 LOC / complexity caps:** Keep `tui/mobile.go` (currently 487 LOC) and `tui/modal_board.go` (currently 742 LOC) well under `800` LOC with `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`.
3. **Spinner timer efficiency:** Reuse existing `timerBank.spinnerTick` (`100ms` while `workingTerminalCount() > 0`, zero idle CPU).
4. **Preserve mobile invariants:** `mobileBottomBarHeight(fullH)` (`3` rows `>= 14` with top and bottom `BarBg` spacers, `1` row `5..13`, `0` `< 5`), 1-col left/right `BarBg` padding (`mobileMenuPadX = 1`), 3-row pill click targets, click-absorbing gaps/margins, and mobile toasts floating at `bottom.Min.Y - 1`.

---

## File Plan

- `tui/modal_board.go` —
  - Add `inputState.activeBoardBucket() (boardBucket, bool)` (returns the open `boardModal`'s `boardBucket(m.col)` so `drawMobileMenuBar` can highlight the matching triage pill) and `inputState.openBoardBucket(b boardBucket)` (opens `boardModal` if needed or refreshes existing, clears `filtering`, and calls `m.jumpToBucket(int(b))`).
- `tui/mobile.go` —
  - Define `mobileMenuAction` (`mobileActWorking`, `mobileActBlocked`, `mobileActDone`, `mobileActSearch`, `mobileActFiles`, `mobileActChanges`) and `mobileTriageCounts` (`working`, `blocked`, `done`).
  - Add pure `mobileAgentTriageCounts(sess *ship.Session) mobileTriageCounts` using `t.IsLive() && isAgentTerminal(&t)` + `classifyBoardBucket(t.TriageState())` (replacing unused `countBlockedAgents`).
  - Implement 4-tier width-fit cascade (`buildMobileMenuButtons(availW, focus, counts, spinnerGlyph, hubOpen, boardOpen, boardBucket)`):
    1. Padded glyphs + padded full labels (`" ⠖ 2 "`, `" ! 1 "`, `" ● 3 "`, `" SEARCH "`, `" FILES "`, `" CHANGES "`, `gap = 1`)
    2. Unpadded glyphs + unpadded full labels (`"⠖ 2"`, `"! 1"`, `"● 3"`, `"SEARCH"`, `"FILES"`, `"CHANGES"`, `gap = 1`)
    3. Padded numeric-only triage + unpadded short panel labels (`" 2 "`, `" 1 "`, `" 3 "`, `"SRC"`, `"FIL"`, `"CHG"`, `gap = 1`)
    4. Unpadded numeric-only triage + unpadded short panel labels (`"2"`, `"1"`, `"3"`, `"SRC"`, `"FIL"`, `"CHG"`, `gap = 1` → `0`)
  - Update `drawMobileMenuBar`: render semantic colors (Focus pill when active; bold `Blue/Red/GreenOnSubtle` on `Blue/Red/GreenSubtle` `>= 4.5:1` when triage count `> 0`; color-coded `pal.Blue`/`pal.Red`/`pal.Green` on `ChipBg` when count `== 0`, `>= 4.5:1` in compact numeric tiers; `inactiveFg` on `ChipBg` for inactive panels) within `[area.Min.X+1 .. area.Max.X-1)` with full `uv.Rect(x, area.Min.Y, w, area.Dy())` click hitboxes.
  - Update `panelState.handleMobileMenuTap` (or dispatch via `handleMobileBarTap(act mobileMenuAction)`) to handle `mobileActWorking`/`mobileActBlocked`/`mobileActDone` (toggle closed if `boardModal` already on that bucket, switch bucket if `boardModal` open on another bucket, else open `boardModal` focused & expanded on that bucket) plus `SEARCH`, `FILES`, `CHANGES`.
  - Keep `prefix+w` (`toggle_spaces`) and `cycleMobileFocus` working cleanly so workspaces remain reachable on mobile.
- `tui/mobile_triage_bar_test.go` *(new)* — Comprehensive unit tests covering:
  - Agent-only triage counts parity with `boardModal` buckets (`working`, `blocked`+`error`, `done`; plain shells ignored; idle agents not counted in `working`/`blocked`/`done`).
  - All 4 responsive compaction tiers across widths `16..79` (incl. 2-digit counts `12`), verifying compact numeric `[N]` mode on very narrow phones and zero clipping/panics at `40x5`, `60x6`, `16x10`.
  - Click behavior on all 6 buttons (including all 3 rows of the 3-row bottom bar):
    - Tapping Working/Blocked/Done opens `boardModal` expanded & focused on that exact section (`WORKING`, `BLOCKED`, `DONE`).
    - Tapping a second triage button while `boardModal` is open switches directly to that section without closing.
    - Tapping the already-active section's triage button toggles `boardModal` closed.
    - Tapping `SEARCH`, `FILES`, `CHANGES` works cleanly from panes and while `boardModal` or other modals are open.
    - Clicking gaps/margins remains a no-op; keybind capture suppresses taps.
  - Spinner animation advances across spinner ticks when `working > 0 && animate_spinner` and stays visible when `icon_style = "off"`.
  - Contrast audit across all 13 built-in palettes + light/dark matrix (`>= 4.5:1` active & non-zero triage & compact numeric zero pills; `>= 3.0:1` inactive glyph pills).
- Existing tests to audit and update where the old 5-button `[SPACES] [AGENTS] [SEARCH] [FILES] [CHANGES]` labels or button indices were asserted:
  - `tui/mobile_test.go`, `tui/mobile_r2_test.go`, `tui/mobile_nits_test.go`, `tui/modal_board_test.go`, `tui/modal_mobile_r3_test.go`, etc.
- `specs/tui/sidebar.md`, `specs/tui/responsive.md`, `specs/tui/statusbar-and-toasts.md` — Sync canonical TUI specs.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before local install & commit).
