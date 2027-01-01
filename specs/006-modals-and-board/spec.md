# Specification `006`: Modals, Unified Tabbed Dialog, Scrollback Search & Agent Board

## 1. Overview & Architecture

Milestone `006` completes `ship` v2's interactive overlay layer on top of `tui`'s native `Modal` stack (`PushModal`/`PopModal`), `HitMap` immediate-mode mouse router, `ultraviolet` compositor, and automatic Kitty graphics occlusion (`Modal.Bounds`).

### Architectural Invariants
- **Zero new external dependencies:** Everything renders natively with `ultraviolet`, `lipgloss/v2`, and `ship`'s theme/contrast tokens (`ensureContrast >= 4.5` on primary text/pills, `>= 3.0` on muted/secondary elements across all built-in themes).
- **Package DAG preservation (`taskfile.yaml` `layout:check`):** `tui/` NEVER imports `toml/`. Instead, `cmd/ship/main.go` injects config persistence, theme resolution, and keybind normalization callbacks through `tui.Options` (`OnSaveConfig`, `ThemeNames`, `ResolveTheme`, `DefaultKeybinds`, `NormalizeKey`).
- **AST & LOC budgets (`arch_test.go` + `taskfile.yaml`):** `tui.App` remains strictly `<= 22` fields and `<= 60` counted methods (add **0** fields, **0** methods, and **0** free functions taking `*App`/`App`; launch modals via methods on `*inputState` or dedicated modal structs). Every `.go` file stays `<= 800` LOC.
- **Exclusive input & Kitty occlusion:** Every modal implements `tui.Modal` (`Draw`, `ID`, `HandleKey`, `HandlePaste`) plus `Bounds(full uv.Rectangle) uv.Rectangle` so `drawModals` isolates clicks/wheel outside the card and clips any underlying Kitty graphics cleanly.
- **Backdrop dismiss:** Clicking outside `Bounds(full)` dismisses the topmost modal cleanly (unless an active key-capture prompt is listening).
- **Responsive sizing:** Centered framed card on Desktop/Tablet (`>= 80` cols) and borderless edge-to-edge layout on Mobile (`< 80` cols or `layout_mode="mobile"`), leaving the bottom mobile menu bar row visible and tappable above the dialog. On mobile, `modalInnerRect` reserves a 1-row click-absorbing, Kitty-occluding blank spacer (`boxBg`) between the dialog's bottom status bar and the mobile menu bar when `box.Dy() >= 7` (screen height `>= 8` rows), compacting below that so 5–6 row screens continue rendering items.
- **Scrollable modal spacing & highlight:** Scrollable modals (`Search`, `Keybinds`, `Settings`, `Launcher`, `Machines`) reserve a 1-row blank breathing spacer between the bottom of the list/scrollbar and the bottom dialog status/footer bar when vertical space permits (`rem >= 3`), compacting on tiny screens. Inside the Tabbed Dialog (`Search`, `Keybinds`, `Settings`), the selected row highlight (`cursorBg`) spans from `[ Search ]`'s left edge (`inner.Min.X+1`) to `[ Esc ]`'s right edge (`inner.Max.X-1`, clamped before the vertical scrollbar), keeping `rowBg` on the 1-col outer margins.

---

## 2. Milestone `006a`: Unified Tabbed Dialog, Utility Modals & Scrollback Search

### 2.1 Unified Tabbed Dialog (`Search | Keybinds | Settings`)

A single modal (`id = "hub"`) hosting three top-level tabs (`[ Search ] [ Keybinds ] [ Settings ]`) on a borderless header row (no horizontal `─` divider underneath; 1-row blank breathing space when `inner.Dy() >= 7`, compact `inner.Min.Y+1` on tiny 5–6 row mobile screens), switchable via:
- Clicking any tab pill in the dialog header
- `Ctrl+Tab` / `Ctrl+Shift+Tab` (or `Alt+1`, `Alt+2`, `Alt+3`, and `Tab`/`Shift+Tab` when not in key-capture)

Each entry action opens this same unified dialog pre-selected to its corresponding tab:
- `command_palette` (`prefix+ctrl+p`) → **Search** tab
- `open_help` (`prefix+?`) → **Keybinds** tab
- `open_settings` (`prefix+,`, newly added to `toml.ValidateAction` and `DefaultKeybinds`) → **Settings** tab

#### Tab 1: Search & Commands
- Live search input focused immediately on open (supports typing, `Backspace`, `Ctrl+U`, sanitized paste capped at `128` runes; `Esc` clears query first, second `Esc` closes dialog). `N/M` match count counts only selectable items (excluding section headers).
- Results are grouped under two non-selectable section headers (bold uppercase title + muted ` (N)` count, hiding empty sections):
  1. **`SESSIONS (N)`** — indented `+2` cols under the header: Spaces (`+2`, right-aligned tab count on local or `machine · count` on remote, matching `SPACES`), Tabs (`+4`, showing resolved tab names matching the tab bar: explicit non-digit name, else focused leaf's detected program/display name, falling back to tab number; filterable by both resolved name and tab number; unfiltered tree shows pane count only when `> 1` without repeating space name, filtered results keep parent space name), and mounted Panes/Agents (`+6`), with unmounted live terminals at base item indent (`+2` in both unfiltered and filtered results). No bullet icons (`★`, `◦`, `●`, program icons) and no `SPACE`/`TAB`/`PANE` badges.
  2. **`ACTIONS (M)`** — separated from `SESSIONS` by 1 non-selectable blank spacer row when both sections are non-empty; canonical action names (`close_tab`, `open_settings`, `split_right`, …) indented `+2` under the header with bound key chord right-aligned and no verbose descriptions or icons.
- Keyboard (`Up`/`Down`, `Ctrl+N`/`Ctrl+P`, `PgUp`/`PgDn` by `visible-1`, `Home`/`End` when query is empty, `Enter`) and mouse wheel skip section header rows automatically and keep the header above row 0 visible when scrolled to the top; tapping a header row is a safe no-op.

#### Tab 2: Keybinds
- Filterable table of all recognized multiplexer actions (`validActions`), displaying action name, category, and active key chord(s) (with user-customized bindings subtly badged).
- `/` or direct filter input narrows actions by name, category, or key chord.
- **Live Chord Capture (`Enter` replaces, `a` adds alternate shortcut):**
  - `Enter` enters replace capture (`" Press chord for <action> (prefix+: ...)"`); `a` enters add capture (`" Add chord for <action> (prefix+: ...)"`), preserving the row's existing chord(s) and appending the new shortcut.
  - Converts the pressed `uv.KeyPressEvent` into a canonical key spec (supporting `prefix+<key>` toggle or direct chords like `alt+1`, `ctrl+k`, normalized through `Options.NormalizeKey`).
  - Detects and warns clearly on duplicate chord conflicts (rejects adding a chord already bound to the exact same action+args with `"Already bound to <action>"`; replaces another binding on confirm or shows conflict warning toast).
  - Applies live via `applyConfig` and persists atomically via `Options.OnSaveConfig` (preserving default tombstones).
- `x` / `Delete` unbinds custom override; `r` resets selected action to default (`Options.DefaultKeybinds`); `Shift+R` resets all keybinds to defaults.
- Supports `PgUp`/`PgDn` (by `visible-1`) and `Home`/`End` when not filtering or capturing.

#### Tab 3: Settings
- Interactive settings list covering every `ship.Config` field:
  - `Theme` (cycles or opens inline picker over `Options.ThemeNames()` with **instant live palette preview** via `Options.ResolveTheme`!)
  - `IconStyle` (`unicode` / `nerd` / `off`)
  - `PillStyle` (`tonal` / `nerd` / `plain`)
  - `LayoutMode` (`auto` / `desktop` / `mobile`)
  - `StatusBar` (bool toggle)
  - `SidebarVisible` (bool toggle)
  - `SidebarWidth` (`18..60`, `h`/`l` or `←`/`→` adjust `±2`)
  - `DimInactivePanes` (bool toggle)
  - `AnimateSpinner` (bool toggle)
  - `Mouse` (bool toggle)
  - `KittyGraphics` (bool toggle)
  - `ScrollbackLines` (`100..100000`, step adjustment)
  - `PrefixKey` (live capture chord, e.g. `ctrl+b`, `ctrl+a`, `ctrl+space`)
- Every change applies immediately to the running TUI (`applyConfig`) and persists atomically to `config.toml` via `Options.OnSaveConfig` (showing an error toast and reverting on validation/IO error).
- Supports inline `/` search across setting label, description, and current value (active caret `▏`, `N/M` match count, clickable `×` clear button, click-to-activate bar, sanitized paste, `Enter` to lock, 1st `Esc` to clear keeping dialog open, 2nd `Esc` to close).

#### Scrollable Modal Chrome (`Search`, `Keybinds`, `Settings`, `Launcher`, `Machines`)
- Renders a contrast-checked vertical scrollbar on the right edge when `total > visible` (min 2-row thumb, track click paging, grab-offset thumb drag without jump on press).
- Supports `PgUp`/`PgDn` (paging by `visible-1`), `Home`/`End` (when not typing text), and natural vertical drag-to-scroll on the list body (`startY - my`, clamped to viewport and updating `selectedName` in `Machines`); releasing without dragging activates the tapped row.
- `Search`, `Keybinds`, `Settings`, and `Launcher` render a bottom modal status bar with a lower-left mode badge pill (`SEARCH`, `FILTERED`, `CAPTURE`, `CONFIRM`) followed by context-aware hints.

### 2.2 Focused Utility Modals

1. **Template Launcher (`open_launcher` / `prefix+t`):**
   - Asynchronously calls `CoreClient.ListTemplates(ctx)` (bounded timeout, shows `"loading…"` while fetching).
   - Lists `hc` templates (name, description, command/argv summary) plus a `"Default shell"` entry, with live filter, `Enter` spawns into a new tab in the active space via `RunTerminal` (respecting active machine and cwd), and `Esc` closes.
2. **Machines Modal (`open_machines` / `prefix+m`):**
   - Lists `local` plus all peer machines from `session.Machines()` (name, connection state badge `connected`/`connecting`/`unreachable`, target, live terminal count, error `Why` if unreachable), keeping selection anchored by machine name.
   - Clickable header pills `[a Add]`, `[R Rename]`, and `[d Remove]` trigger the corresponding inline forms; the bottom footer stays clean (`Enter switch · c connect · r refresh · Esc close`) without duplicating those labels.
   - `Enter` (or row click) switches to that machine's workspace (or spawns a new space in remote `$HOME` omitting local `Cwd`, refusing unreachable/unloaded peers); `c` triggers `ConnectMachine`; `r` refreshes via `ListMachines`; `a` opens an inline **Add Machine** form (`Target` required, optional `Name` & `Session` capped at 32 runes -> `AddMachine` with a 30s timeout followed by an automatic non-blocking `ConnectMachine` so newly added peers transition to `connected` without manual refresh); `R` opens an inline **Rename Machine** prompt (`RenameMachine` + `session.RenameMachineInSession`, preserving live connection state); `d` opens a 2-step **Remove Machine** confirmation (`RemoveMachine`, noting remote terminals keep running); `a`/`R`/`d`/`c` refuse `"local"` safely; `Esc` cancels any active sub-form first, then closes the modal.
3. **Inline Rename Modal (`rename_space` `prefix+shift+w`, `rename_tab` `prefix+shift+t`, `rename_pane` `prefix+shift+p`):**
   - Compact single-line input modal pre-filled with the active space, tab, or pane name (`Backspace`, `Ctrl+U`, cursor/typing, sanitized paste capped at `80` runes, `Enter` commits, `Esc` cancels).
   - `rename_space` → `session.RenameSpace` (persists via `doc.set`).
   - `rename_tab` → `session.RenameTab` (persists via `doc.set`).
   - `rename_pane` → `CoreClient.SetLabels` setting `ship.LabelTitle = "herdr.title"` (and `Terminal.DisplayName()` checks `Labels[LabelTitle]` first, falling back to `Name` → `Template` → `Foreground.Name` → `Argv[0]` → `Address`; empty string clears custom title).
4. **Scrollback Search (`search_scrollback` / `prefix+/`):**
   - Compact floating search bar anchored at the top/bottom of the active pane (does NOT cover the full terminal so matches stay visible!), backed by `vt.PaneVT.Search`, `SearchFrom`, and `FindRowMatches`.
   - Live query typing jumps to nearest match (`cur/total` counter); `Enter` locks query for `n`/`N` navigation (scrolling `rt.vt` cleanly to bring each match into view); `Esc` while typing restores the pre-search scroll offset; `Esc` when locked closes the search bar.

---

## 3. Milestone `006b`: Agent Board (Kanban & Mobile Accordion)

### 3.1 Scope & Entry Points
- **Agents only:** Displays every live agent terminal (`isAgentTerminal(t)`, including pinned agents — never plain shells).
- **`prefix+i`** (`toggle_board` action): opens or closes the Agent Board modal (`id = "board"`), also discoverable via the Search tab (`toggle_board` action).
- **1-Click from `HERD` (`AGENTS (N)`):** In `HERD` (`tui/herd.go`), clicking the left `▾`/`▸` chevron (`[x .. x+3)`) on the `AGENTS (N)` group header continues to collapse/expand the group in `HERD`, while clicking the **`AGENTS (N)`** label region (`[x+3 .. x+w)`) opens the Agent Board directly.
- **Mobile Bottom Bar (Triage Pills):** On mobile (`< 80` cols or `layout_mode="mobile"`), the bottom menu bar shows 3 live color-coded triage buttons (`[⠖ N] [! N] [● N]`, compacting to numeric `[N]` alongside `SRC`/`FIL`/`CHG` on narrow widths) followed by `[SEARCH] [FILES] [CHANGES]` (see Milestone `017`). Tapping any triage pill expands and jumps to the top of that matching section (`WORKING`, `BLOCKED`, or `DONE`), clears any filter text/focus, dismisses modals covering a buried `boardModal`, and toggles `boardModal` closed only when it is topmost on that expanded bucket. All 6 bottom-bar pills are strictly mutually exclusive (at most one active pill at any time).
- **Framed Focus Border:** Both the Agent Board (`boardModal`) and the Tabbed Dialog (`hubModal`) draw a rounded focus-colored border (`╭─╮│╰─╯`, matching `SPACES`, `FILES`, and `CHANGES` in mobile mode) sitting cleanly above the mobile menu bar whenever `box.Dx() >= 6 && box.Dy() >= 6`, degrading to borderless only on ultra-tiny viewports.

### 3.2 Triage Buckets (4 Lists Only)
Every live agent terminal is classified into one of 4 buckets via `Terminal.TriageState()` (no settled, shelved, or snooze states):
1. **`● BLOCKED`** (`triageBlocked` or `triageError`) — Red accent
2. **`◐ WORKING`** (`triageWorking`) — Blue/Accent
3. **`✓ DONE`** (`triageDone`, i.e., finished & unseen: `HasUnseenDone()`) — Green accent
4. **`○ IDLE`** (`triageIdle`, i.e., seen or idle) — Muted

Within each bucket, cards are grouped by workspace (`014`: active workspace first, remaining workspaces in `SPACES` order, `unmounted` last); within each workspace group, pinned agents (`★`) sort first, followed by recency (`StatusMs` / `CreatedMs` descending) with address as a deterministic tie-breaker.

### 3.3 Responsive 3-Tier Layout
- **Desktop (`>= 110` cols):** 4-column Kanban (`BLOCKED | WORKING | DONE | IDLE`), full height devoted to cards (no live tail preview or inline reply drawer), with per-column vertical scrollbar when overflowing and click/drag/wheel scrolling.
- **Tablet (`80..109` cols):** 2×2 Kanban grid (`BLOCKED | WORKING` top row, `DONE | IDLE` bottom row) with per-column scrollbars.
- **Mobile (`< 80` cols or `layout_mode="mobile"`):** **Vertical Accordion** (edge-to-edge above the mobile bottom bar with the standard 1-row bottom breathing spacer):
  - Stacked collapsible sections: `▾ ● BLOCKED (N)` and `▾ ◐ WORKING (N)` expanded by default (when non-empty), `▸ ✓ DONE (N)` and `▸ ○ IDLE (N)` collapsed by default.
  - Tap/Enter/Space on a section header expands or collapses it; tap/Enter on a card focuses/mounts that agent pane and closes the Board; quick inline/footer actions (`u` toggle seen, `*` pin) act on the highlighted card.

### 3.4 Navigation, Search & Card Actions
- **Navigation:**
  - Desktop / Tablet: `h`/`l` or `Left`/`Right` move between columns; `j`/`k` or `Up`/`Down` move between cards within the active column; `PgUp`/`PgDn`/`Home`/`End` page/jump within the active column; `1`–`4` jump directly to bucket 1–4.
  - Mobile Accordion: `j`/`k`/`Up`/`Down`/`PgUp`/`PgDn`/`Home`/`End` move linearly across visible section headers and expanded cards; `Left`/`h` collapses an expanded section (or jumps to its header); `Right`/`l`/`Enter`/`Space` on a header toggles expand/collapse; `1`–`4` jump to and expand bucket 1–4.
  - Selection stays anchored by terminal `Address` across live updates; mouse click, drag-scroll, and wheel use identity-safe press/release matching (no stale-index panics).
- **Always-Visible Live `/` Search:**
  - The search bar is always displayed below the Board header (matching `Search` / `Keybinds` / `Settings` tabs — muted clickable `Search: / to filter...` when inactive, active accent prompt + caret + `N/M` count when typing, clickable `×` clear when filtered), with a **1-row blank breathing spacer above** the search bar (below the header, when `inner.Dy() >= 8`) and a **1-row blank breathing spacer below** the search bar (above the columns/accordion, when `inner.Dy() >= 9`), compacting cleanly on short screens.
  - Plain `/` (or clicking/tapping the search bar) enters search mode (displays lower-left `SEARCH` status-bar badge).
  - Case-insensitive multi-token filter across terminal display name, address, detected program name, space/tab breadcrumb, machine name, and OSC 7501 status title/message.
  - On Desktop/Tablet, typing auto-jumps focus to the first column with matches if the current column becomes empty; on Mobile, matching sections auto-expand while searching.
  - `Enter` locks the filter (switches badge to `FILTERED` so navigation and card actions work on matching cards); 1st `Esc` clears the active/locked filter while keeping the Board open; 2nd `Esc` (or `q` when not typing, using `isPlainQ`) closes the Board.
- **Card Actions:**
  - `Enter` (or card click/tap): focuses/mounts the agent terminal (switching machine/space/tab if needed) and closes the Board.
  - `u`: **toggles seen / unseen** without closing the Board (checked against `TriageState()` first so `BLOCKED`/`ERROR`/`WORKING` agents never write `herdr.seen` even when `Turn > seen`):
    - On `BLOCKED` / `ERROR` / `WORKING` cards: shows a descriptive toast with 0 RPCs.
    - On an unseen `DONE` card (`HasUnseenDone()`): advances `herdr.seen = turn` (`DONE` → `IDLE`).
    - On a seen `IDLE` card with a completed turn (`Turn > 0`, or `Turn == 0` with `Status.State == "done"`): sets `herdr.seen = turn - 1` (or clears `herdr.seen` when `Turn == 0`) and clears local `seenSentTurn[addr]` so focusing later re-marks it seen (`IDLE` → `DONE`).
    - On a fresh `Turn == 0` idle agent with no completed turn: shows a descriptive toast with 0 RPCs.
    - On Mobile Accordion, if the card moves into a collapsed section, the cursor stays in the current section so consecutive `u` presses can triage remaining cards cleanly.
  - `Shift+U`: **Mark all Done seen** (bulk-advances `herdr.seen` on every unseen `DONE` agent currently visible — respecting an active filter if set — with a summary toast).
  - `*`: toggles `herdr.pinned` (`SetLabels`, updating `★` optimistically with rollback on error).
- **Card Metadata:** Compact 1-row pane entry (`014`): left-aligned optional program icon (`cfg.IconStyle`) + display name (bold when selected); right-aligned optional pin star `★` + muted pane ID (`localAddr`, or `localAddr ◦ host` for unmounted remotes; `<space> · <addr>` / `<space> ◦ host · <addr>` when its workspace subheader is scrolled off-screen or hidden, truncating workspace/host before dropping the ID). No tab-name line, no `•` unseen dot, no age, and no status snippet line; `haystack` still indexes workspace, tab, program, address, machine, and status text for `/` filtering.
- **Visual & Chrome Consistency:** Follows `006a`/`006a2` modal standards — Kitty occlusion via `Bounds(full)`, backdrop click dismiss, 1-row blank breathing spacers above and below the always-visible search bar and above the modal status bar, active row highlight on mobile accordion aligned from the left edge of `Agent Board` (`inner.Min.X+1`) to the right edge of `Esc` (`inner.Max.X-1`, clamped before scrollbar), lower-left mode pills (`SEARCH` / `FILTERED`, `>= 4.5` contrast), primary text `>= 4.5` and muted text `>= 3.0` contrast across all 13 built-in themes.
