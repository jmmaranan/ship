# Plan: `011` — In-Progress Agent Indicator on Spaces & Workspace Tabs (`#32`)

## Objective

Implement `specs/011-spaces-tabs-working-indicator/spec.md` (GitHub issue `jmmaranan/ship#32`):
1. Add agent-only working-state detection helpers (`tabHasWorkingAgent`, `spaceHasWorkingAgent`, `workingSpinnerGlyph`, `workingSpinnerFg`) in a new `tui/working_indicator.go`.
2. Render the in-progress indicator on top-level `SPACES` rows and expanded `SPACES` tab rows (`tui/spaces_tree.go`), right-aligned beside the count with `>= 4.5:1` contrast.
3. Render the in-progress indicator on active and inactive workspace tabs (`tui/topbar.go`), accounting for `+2` cols in `measureTabs` so `selectTabWindow` and `"× "` close hitboxes remain exact across desktop and mobile.

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods, `14/29` fields):** Add **0 fields**, **0 methods**, and **0 free functions taking `App`/`*App`**.
2. **800 LOC file cap:** `tui/spaces_tree.go` is at `791` LOC — keep all working-scan and rendering helpers in `tui/working_indicator.go` (and extract small draw helpers if needed) so `tui/spaces_tree.go` stays `<= 800` LOC.
3. **Zero idle CPU:** Reuse existing `timerBank.spinnerTick` (`a.panels.spinnerFrame`, `100ms` only while `working > 0`).
4. **Contrast:** `>= 4.5:1` on `RailBg`, `ActiveRowBg`, `CursorRowBg`, `BarBg`, and `pal.Focus` across all 13 built-in themes.

---

## File Plan

- `tui/working_indicator.go` *(new)* —
  - `isWorkingAgentTerminal(sess *ship.Session, addr string) bool` (`IsLive() && !IsLost() && isAgentTerminal(&term) && TriageState() == triageWorking`).
  - `tabHasWorkingAgent(sess *ship.Session, machine string, tb *ship.Tab) bool`.
  - `spaceHasWorkingAgent(sess *ship.Session, machine string, sp *ship.Space) bool`.
  - `workingSpinnerGlyph(animate bool, frame int) string` (`spinnerFrames[frame%len]` when `animate`, else `spinnerFrames[0]`).
  - `workingSpinnerFg(pal *ship.Palette, th *themeTokens, bg uvColor) uvColor` (`ensureContrast(th.BlueOnSubtle, bg, pal.Text, contrastPole(pal), minPillContrast)`).
  - Small row-right draw helper for `SPACES` space/tab rows (`drawWorkingCountRight`) so `tui/spaces_tree.go` stays compact (`< 800` LOC).
- `tui/spaces_tree.go` —
  - Add `working bool` to `spacesRow`.
  - Populate `working: spaceHasWorkingAgent(...)` in `appendSpaceRows` and `working: tabHasWorkingAgent(...)` in `appendTabRows`.
  - Render working indicator right-aligned beside count in `drawSpaceRow` and `drawTabRow` (skipping cleanly when width `< 4` cols remain for the label, preserving chevron hitboxes).
- `tui/topbar.go` —
  - Add `working bool` to `tabMeasure` and `tabSegDraw`.
  - Populate `working: tabHasWorkingAgent(...)` in `measureTabs` and add `+2` to `w` when `working` is true.
  - Render leading `spinner + " "` inside `drawActiveTabSegment` (`contrastInk(pal.Focus)` bold on `pal.Focus`) and `drawInactiveTabSegment` (`workingSpinnerFg` bold on `BarBg`), dropping spinner under extreme narrow clamp (`segW < 7` active / `segW < 6` inactive) and preserving exact `"× "` hitbox.
- `tui/working_indicator_test.go` *(new)* — Comprehensive unit & integration tests:
  - Agents-only rule: working coding agent triggers space + tab indicator; idle/done/blocked agent does NOT; plain bash shell (even with status) does NOT; finished/lost agent does NOT.
  - `SPACES` top-level row (collapsed & expanded) and expanded tab row show spinner alongside counts without shifting chevron click hitboxes.
  - Workspace tab bar: both active tab and inactive tab show spinner, `measureTabs` accounts for `+2` cols, `"× "` click hitbox stays exact on a working active tab, zoom `" ⤢"` coexists cleanly, and overflow windowing (`selectTabWindow`) + narrow/mobile clamping never panic or clip `"× "`.
  - `animate_spinner = true` advances frames across spinner ticks; `animate_spinner = false` stays on `"⠖"`; `icon_style = "off"` still displays the working spinner.
  - 13-theme WCAG contrast audit (`>= 4.5:1`) on `SPACES` (`RailBg`, `ActiveRowBg`, `CursorRowBg`) and `TabBar` (`BarBg`, `pal.Focus`).
- `specs/tui/sidebar.md`, `specs/tui/tab.md` — Document working indicator placement, styling, and width accounting.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before local install & commit).
