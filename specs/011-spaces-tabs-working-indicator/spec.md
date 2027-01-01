# Specification `011`: In-Progress Agent Indicator on Spaces & Workspace Tabs

Tracks GitHub issue `jmmaranan/ship#32`.

## 1. Overview & Motivation

When multiple coding agents are running across different workspaces and tabs, users can see working counts in the status bar and `HERD`, but cannot tell at a glance from `SPACES` or the top workspace tab bar **which specific space or tab** currently has an agent actively working.

Milestone `011` adds a clean, low-noise in-progress (`working`) agent indicator to:
1. Top-level **Space** rows in `SPACES` (`tui/spaces_tree.go`).
2. Expanded **Tab** rows in `SPACES` (`tui/spaces_tree.go`).
3. Every **Tab** in the workspace tab bar (`tui/topbar.go`, both desktop and mobile).

---

## 2. Working-State Definition (`tui/working_indicator.go`)

- A mounted terminal leaf `addr` is **working** iff:
  1. `term, ok := sess.Terminal(addr)` exists,
  2. `term.IsLive() && !term.IsLost()`,
  3. `isAgentTerminal(&term)` is `true` (strictly coding agents — plain shells never trigger the indicator), and
  4. `term.TriageState() == triageWorking` (`"working"`).
- **Tab in-progress (`tabHasWorkingAgent(sess, machine, tb)`):** `true` iff at least one mounted leaf in `tb.Root` is working.
- **Space in-progress (`spaceHasWorkingAgent(sess, machine, sp)`):** `true` iff at least one tab in `sp.Tabs` has a working agent.
- **Indicator glyph (`workingSpinnerGlyph(cfg, spinnerFrame)`):**
  - When `cfg.AnimateSpinner == true`: `spinnerFrames[spinnerFrame % len(spinnerFrames)]` (v1's 8-frame vertically-centered 2×2 middle-row Braille spinner `⠖⠒⠲⠰⠴⠤⠦⠆`, identical to `HERD` and `StatusBar` so it aligns dead-center with lowercase text and dots instead of floating high).
  - When `cfg.AnimateSpinner == false`: static `spinnerFrames[0]` (`"⠖"`, matching `HERD` and `StatusBar`).
  - **Honors `icon_style = "off"`:** Per `specs/tui/theme-and-contrast.md` §4.2, triage status glyphs (including the working spinner) remain visible even when `icon_style = "off"` so operational agent state is never hidden.

---

## 3. Placement, Width Accounting & Contrast

### 3.1 `SPACES` Top-Level Space Rows & Expanded Tab Rows (`tui/spaces_tree.go`)
- **Placement (right-aligned beside count, preserving vertical name alignment):**
  - **Space row (`drawSpaceRow`):** Renders the working indicator immediately to the left of the right-aligned tab count (`"⠖ "` + `" 3 "`, 2 extra cols) whenever `r.working` is `true` and enough horizontal space remains (`avail >= 4` cols for the space label). Keeps all space names vertically aligned regardless of which spaces are working and leaves the chevron hitbox `[chevX .. chevEnd)` untouched.
  - **Expanded Tab row (`drawTabRow`):** Renders `"⠖ "` immediately to the left of the pane count (when `r.count > 1`) or right-aligned at the trailing edge (`" ⠖ "` when `r.count <= 1`) whenever `r.working` is `true` and at least 4 label columns remain.
- **Color & contrast (`>= 4.5:1` across all 13 built-in + Omarchy themes):**
  - Computed via `ensureContrast(a.theme.BlueOnSubtle, rowBg, a.pal.Text, pole, minPillContrast)` bold against the row's actual background (`RailBg`, `ActiveRowBg`, or `CursorRowBg`).

### 3.2 Workspace Tab Bar (`tui/topbar.go`)
- **Placement (leading inside the tab pill, before the tab label):**
  - **Active tab (`drawActiveTabSegment`):** `" " + spinner + " " + label + "  × "` (adds `+2` cols to `tabMeasure.width` when `working == true`).
    - Spinner foreground: bold `contrastInk(a.pal.Focus)` on `a.pal.Focus` (`>= 4.5:1`, avoiding blue-on-orange/peach contrast clashes).
  - **Inactive tab (`drawInactiveTabSegment`):** `"  " + spinner + " " + label + "  "` (adds `+2` cols to `tabMeasure.width` when `working == true`).
    - Spinner foreground: bold `ensureContrast(a.theme.BlueOnSubtle, a.theme.BarBg, a.pal.Text, pole, minPillContrast)` on `a.theme.BarBg` (`>= 4.5:1`) so working background tabs stand out clearly.
- **Width accounting & narrow/mobile safety:**
  - `measureTabs` computes `working: tabHasWorkingAgent(...)` and includes the `+2` col width in `tabMeasure.width` so `selectTabWindow` overflow slicing (`‹ ` / ` ›`), `" + "` reservation, and active `"× "` close hitboxes stay exact with zero clipping or off-by-one clicks.
  - Under extreme narrow clamp (`segW < 7` on active tab or `segW < 6` on inactive tab), omits the spinner so the tab label and `"× "` remain usable.
- **Zoom coexistence:** Working spinner leads the label (`" ⠖ 1:claude ⤢  × "`) while the zoom suffix (`" ⤢"`) stays trailing — zero collision.

---

## 4. Spinner Timer Efficiency

- Reuses the existing single `timerBank.spinnerTick` (`100ms`), driven by `App.syncTimers()` (`a.cfg.AnimateSpinner && a.workingTerminalCount() > 0`).
- Zero new timers; zero idle CPU when no agent is working (`workingTerminalCount() == 0` stops the ticker).
- Note: verify `workingTerminalCount()` in `tui/lifecycle.go` stays aligned (continues ticking whenever any live terminal is `working`, driving `HERD`, `StatusBar`, `SPACES`, and `TabBar` together on the same `a.panels.spinnerFrame`).

---

## 5. Architecture & Guardrails

- **Inward DAG (`task layout:check`):** All changes live in `tui/` using existing allowed imports (`ship`, `ultraviolet`, `x/ansi`, `lipgloss/v2`).
- **AST & LOC ceilings (`arch_test.go` + `taskfile.yaml`):**
  - `tui.App`: **0 new fields, 0 new methods, 0 new free functions taking `App`/`*App`** (stays `14/29` fields, `60/60` methods).
  - `tui/spaces_tree.go` is currently `791/800` LOC — place all new indicator/scan helpers in **`tui/working_indicator.go`** (new file) so `tui/spaces_tree.go` stays well under `800` LOC!
  - `spacesRow`, `tabMeasure`, `tabSegDraw` stay well under `29` fields.
- **Specs sync:** Update `specs/tui/sidebar.md` (§3.3 `SPACES` Tree) and `specs/tui/tab.md` (§3–§4 Tab Bar).
