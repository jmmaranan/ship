# TUI Modal Design Specification

Canonical visual, layout, interaction, and accessibility standard for every modal dialog in **ship** (`tui/modal_*.go`). All new and existing modals must conform to this specification so dialogs share one consistent look and feel across desktop, tablet, and mobile viewports.

---

## 1. Frame, Bounds & Responsive Chrome

### 1.1 Sizing & Kitty Occlusion
- Every modal MUST implement `Bounds(full uv.Rectangle) uv.Rectangle` so the Kitty graphics compositor occludes underlying terminal images cleanly behind the dialog.
- **Desktop / Tablet (`!isMobile()`):** Centered box (`modalBounds`) inset by at least 2 cells on each edge when space permits.
- **Mobile (`isMobile()`):** Full-width box spanning `[full.Min.X .. full.Max.X)` and `[full.Min.Y .. full.Max.Y - mobileBottomBarHeight(full.Dy()))` (reserving `3` rows when `full.Dy() >= 14`, `1` row at `5..13`, and `0` below `5`). `isEdgeToEdgeModal` compares against `full.Max.Y - mobileBottomBarHeight(full.Dy())`.

### 1.2 Borders
- **Borders honor `cfg.BorderStyle`** (`drawStyledBox`): `rounded` (`╭─╮│╰─╯`, default), `square` (`┌─┐│└─┘`), or `none` (borderless filled box keeping identical `inner` rail margins and `" x "` close pill alignment).
- **Primary Full Dialogs (`hubModal`, `boardModal`, `activityModal`):**
  - Draw a focus-colored border (`pal.Focus` on `boxBg`, matching `SPACES`, `FILES`, and `CHANGES` in mobile mode) whenever `box.Dx() >= 6 && box.Dy() >= 6` (`drawModalFramedBox` / `modalFramedInnerRect`).
  - Degrade to borderless fill only on ultra-tiny viewports (`box.Dx() < 6 || box.Dy() < 6`, e.g., `40x5`, `60x6`) so content remains visible with zero panics.
- **Compact Utility Modals (`launcherModal`, `machinesModal`, `renameModal`):**
  - Desktop: muted border (`borderFg` on `boxBg`, honoring `cfg.BorderStyle`).
  - Mobile: edge-to-edge above the bottom menu bar with a 1-row blank bottom breathing spacer (`modalInnerRect`) when `box.Dy() >= 7`.
- **Confirmation Modal (`confirmModal`):**
  - Compact centered card on **both** Desktop and Mobile (up to `58` cols × `8` rows, taller when wrapped summary text needs more rows, clamped inside the area above the mobile bottom menu bar; never stretched full-height on mobile), muted border honoring `cfg.BorderStyle` when space permits, degrading cleanly on tiny viewports (`40x5`, `60x6`).
  - Omits the bottom modal status bar; right-aligned `" Cancel "` and `" Confirm/y "` pills sit at `inner.Max.Y - 1` flush with `inner.Max.X - 1`.
- **Floating Overlays (`scrollSearchModal`, `tabMenuModal`):**
  - `scrollSearchModal`: non-dimming 1-row bar anchored to top or bottom of the active pane so underlying matches stay visible.
  - `tabMenuModal`: mobile-only non-dimming vertical tab switcher dropdown (`ID() = "tab_menu"`) anchored right-aligned below the workspace tab bar (clamped above the mobile bottom bar, dropping borders below `6x4`).

### 1.3 Backdrop & Mobile Bottom Bar Interop
- Clicking the backdrop outside `Bounds(full)` dismisses the modal (suppressed during active key-chord capture).
- On mobile, the bottom menu bar draws **above** open modals (3 rows when `full.Dy() >= 14` with symmetric 1-row `BarBg` top and bottom spacers, pills on `full.Max.Y - 2`, 3-row pill hitboxes, and full-bar click absorption on margins/gaps).
- All 6 mobile menu pills (`[⠖ N] [! N] [● N] [SEARCH] [FILES] [CHANGES]`) enforce a **strict 1-active-pill invariant**: at most one pill is active at any time (highlighting the matching triage pill only when `boardModal` is the topmost modal on that bucket), opening/switching triage buckets or `[SEARCH]` clears underlying panel focus, and tapping any active expanded pill closes it and returns directly to the active terminal pane (`panelNone`).

---

## 2. Unified Padding Grid & Vertical Rhythm

Every modal uses a single consistent padding grid inside `inner`:

### 2.1 Horizontal Padding (`padX = 1`)
- **Outer content rail:** Every element inside `inner` — Header title/tabs, `" x "` close pill, Search/Filter bar, Body (`Kanban` columns, `Accordion` rows, list highlight span, scrollbars), and Status bar — aligns cleanly to **`[inner.Min.X + 1 .. inner.Max.X - 1)`** (a uniform **1-column horizontal margin** inside the dialog border).
- **Inner row padding:** Inside the `[inner.Min.X + 1 .. inner.Max.X - 1)` rail (or inside each Kanban column `[col.Min.X .. col.Max.X)`):
  - Text starts **1 column inside** the highlight/column edge (`rail.Min.X + 1`, i.e., `inner.Min.X + 2` for single-column modals; `col.Min.X + 1` for Kanban column headers) and leaves **1 column** on the right (`rail.Max.X - 1`) so text never touches the highlight edge or scrollbar.

### 2.2 Vertical Rhythm & Spacers (`padY = 1`)
1. **Header Row (`inner.Min.Y`):** Full-width `headerBg` strip.
   - Left title / tab strip starts at `inner.Min.X + 1`.
   - Right close pill `" x "` (borderless, subtle pale pastel-red tint from `headerBg` toward `pal.Red`, `>= 4.5:1` contrast across all 13 themes) ends at `inner.Max.X - 1` (clickable to dismiss when not capturing).
2. **Header Breathing Spacer (`inner.Min.Y + 1`):** 1-row blank spacer below the header / tab bar (above the Search bar or body) when vertical space permits (`inner.Dy() >= 7` for hub tabs; `inner.Dy() >= 8` for Board).
3. **Always-Visible Search Bar (searchable modals):**
   - Aligned strictly to `[inner.Min.X + 1 .. inner.Max.X - 1)`.
   - Inactive state: muted prompt (`Search: / to filter…`), clickable anywhere to activate search; when a locked filter is active, displays a clickable `×` clear pill and right-aligned `N/M` match count.
   - Active state: accent prompt, visible caret (`▏`), right-aligned `N/M` match count, sanitized paste.
4. **Post-Search Breathing Spacer:** 1-row blank spacer between the Search bar and the list / columns when vertical space permits (`inner.Dy() >= 9` on Board; `body.Dy() > 3` on hub tabs).
5. **Body Region:** Scrollable list, Kanban columns, or Mobile Accordion, aligned horizontally to `[inner.Min.X + 1 .. inner.Max.X - 1)`.
6. **Footer Breathing Spacer:** 1-row blank spacer between the bottom of the list/scrollbar and the modal status bar (`modalListVisibleRows`: active when `rem >= 3`, compacting on tiny screens).
7. **Status Bar (`inner.Max.Y - 1`):**
   - Aligned to `[inner.Min.X + 1 .. inner.Max.X - 1)`.
   - Optional lower-left mode badge (`SEARCH`, `FILTERED`, `CAPTURE`, `CONFIRM`) with `>= 4.5` contrast.
   - Width-aware labelled keyboard hints (`Enter focus · ... · Esc/q close`), degrading cleanly on narrow viewports without clipping mid-word.

---

## 3. Indentation, Grouping & Active Highlight

### 3.1 Section & Item Indentation (Consistent with `SPACES` & `HERD`)
- **Section / Column / Accordion Headers:** Text starts 1 column inside the content rail (`inner.Min.X + 2` in single-column modals such as `Search` and Mobile Accordion; `col.Min.X + 1` in Desktop/Tablet Kanban columns; `boxInner.Min.X + 1` in `SPACES`/`HERD`).
- **Workspace-Grouped Agent Board (`014`, `tui/modal_board_layout.go`):**
  - Within each status bucket (`BLOCKED`, `WORKING`, `DONE`, `IDLE`), cards order by active workspace first (`spaceOrder = 0`), remaining workspaces in `SPACES` order across local then peer machines (`1..N`), and `unmounted` last (`math.MaxInt`), keeping pinned-first then newest-first then `addr` order within each workspace group.
  - Each contiguous workspace group renders under a 1-row non-selectable bold muted workspace subheader (`<spaceLabel>`, truncating the space name before `" ◦ <machine>"`, `>= 3.0:1` contrast; omitted only when `viewH < 2`), with `0` blank rows after status headers or workspace subheaders, `1` blank spacer row between workspace groups, and `1` blank spacer row between expanded mobile status sections (never doubled).
  - **Desktop Kanban (4-col & 2×2):** Status header `Min.X + 1` → workspace subheader `Min.X + 1` → pane item `Min.X + 3` (`Min.X + 1` when `Dx <= 6`).
  - **Mobile Accordion:** Status header `Min.X + 1` → workspace subheader `Min.X + 3` (`Min.X + 1` when `Dx <= 6`) → pane item `Min.X + 5` (`Min.X + 3` when `Dx < 24`, `Min.X + 1` when `Dx <= 6`).
  - Every pane item is a compact **1-row** entry (`cardH = 1`): left-aligned optional program icon (`c.icon + " "`, honoring `cfg.IconStyle`, omitted if `maxX - x <= 6`) + display name (bold when selected); right-aligned optional bold `★` (when pinned) + muted pane ID (`c.localAddr`, or `c.localAddr + " ◦ " + c.machine` for unmounted remote panes; when its workspace subheader is scrolled off-screen or hidden, `<space> · <addr>` or `<space> ◦ <machine> · <addr>` falling back cleanly to `<addr>` when tight; omitted when `maxX - x <= 4`). No tab name line, no `•` unseen dot, no age, and no status snippet. `haystack` still indexes workspace, tab, program, address, machine, and status text for `/` filtering.
  - Both desktop columns and mobile accordion treat a workspace subheader and its first card as one scroll unit (`revealLine`), use entry-aligned `boardMaxScroll`, count only fully visible entries for `PgUp`/`PgDn`, hit-test exact `[minY, maxY)` card spans (subheader/spacer clicks are no-ops), and pass `total = maxScroll + viewH`.
- **Items / Cards Under a Section:** Indented **+2 columns** relative to their section header (`inner.Min.X + 4` in `Search` and nested panels, stepping by `+2` per depth; `boxInner.Min.X + 3` in `SPACES` and `HERD`).
- **Non-First Grouped Sections:** Separated from the preceding section by a **1-row non-selectable blank spacer** above the section header (in `Search` between `SESSIONS` and `ACTIONS`, in `SPACES` above `OTHERS`, and in `HERD` above non-first `AGENTS`/`TERMINALS` groups). In the Mobile Agent Board accordion (`tui/modal_board_mobile.go`), status headers, workspace subheaders, and pane cards are all `1` row with `0` blank rows immediately below headers/subheaders, and a `1`-row non-selectable blank spacer separates workspace groups and expanded non-empty status sections (never doubled).

### 3.2 Active Row Highlight Alignment
- In single-column modals (`hubModal` tabs, `boardModal` Mobile Accordion), the active row highlight (`cursorBg`) spans strictly across the content rail: **`[inner.Min.X + 1 .. min(inner.Max.X - 1, content.Max.X))`** (left edge of header title / first tab to right edge of `" x "`, clamped before any vertical scrollbar), leaving `rowBg` on the 1-col outer margins.

---

## 4. Scrolling, Mouse & Identity Safety

- **Vertical Scrollbar (`drawModalVScroll`):** 1-col right-edge track (`│`), contrast-checked thumb (`┃`, min 2 rows). Clicking track outside thumb pages; dragging thumb uses grab-offset (no jump on press) and ignores horizontal-only jitter.
- **List Drag-to-Scroll (`registerModalListDrag`):** Natural drag moves scroll offset without activating the row; release activates only if not dragged and release point remains inside the list rect.
- **Draw-Time Identity Capture:** Click/tap handlers capture the drawn item's stable identity (e.g., terminal `Address`, setting ID, `(action, chord, args)`, machine name) at draw/press time and re-verify it against live state on release — never indexing by a stale press-time slice index.
- **HitMap Z-Order:** Always register `hits.OnWheel` **after** row `OnClick`/`OnDrag` handlers so row regions never swallow wheel events.
- **Drag Cleanup:** Clear `in.drag` whenever a modal closes, switches tabs, or opens an inline sub-form.

---

## 5. Keyboard, Contrast & Concurrency Standards

- **Layered `Esc`:** Cancel capture/sub-form → exit filter typing → clear locked filter → close modal.
- **Plain `q`:** Must use `isPlainQ(k)` (ignores `CapsLock`/`NumLock`/`ScrollLock`; rejects `Shift`/`Ctrl`/`Alt`/`Super`/`Meta`/`Hyper`) and never fires while typing in a text/filter input.
- **Paging:** All scrollable modals support `PgUp`/`PgDn` (by `visible - 1`), `Home`/`End` (when not typing), and `Up`/`Down`/`j`/`k`.
- **Contrast (all 13 built-in themes):**
  - `>= 4.5:1` for primary text, headers, active tab/mode pills, and selected row titles.
  - `>= 3.0:1` for muted subtitles, breadcrumbs, ages, inactive filter prompts, and scrollbar thumbs.
- **Async RPCs:** Run via `a.loop.spawnBG` with cancellable timeout (`5s` default; `30s` for SSH machine add), marshal state updates back via `a.loop.post`, and guard optimistic rollbacks with `lastAcceptedSeq` + `lastWrittenVal` so concurrent external updates and rapid multi-toggles never corrupt state.
