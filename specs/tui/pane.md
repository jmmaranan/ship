# TUI Pane & Stack Design Specification

Canonical visual, layout, interaction, graphics, and input specification for terminal **panes** and **`NodeStack` groups** in **ship** (`tui/panes.go`, `tui/surface.go`, `tui/input.go`, `tui/graphics.go`, `tui/graphics_clip.go`, `tui/programs.go`, `tui/mobile.go`).

---

## 1. Bento Card Chrome & Focus States

### 1.1 Card Geometry & Degradation (`paneCardInner`)
- Every visible terminal tile renders inside a styled Bento card (`drawStyledBox`, honoring `cfg.BorderStyle`: `rounded` `╭─╮│╰─╯`, `square` `┌─┐│└─┘`, or `none`) on `theme.CanvasBg`.
- `paneCardInner` is invariant across `cfg.BorderStyle` and enforces 4 height tiers inside `card`:
  - **`card.Dx() < 4 || card.Dy() < 3` (borderless fallback):** Skip borders and map `inner = card` so output remains visible without panicking.
  - **`card.Dy() == 3`:** Top border (`Min.Y`) and bottom border (`Max.Y-1`); no title bar, no spacer; `inner = Rect(Min.X + 1, Min.Y + 1, Dx - 2, 1)`.
  - **`card.Dy() == 4 || card.Dy() == 5`:** Top border (`Min.Y`), inward title bar (`Min.Y + 1`), bottom border (`Max.Y-1`); no spacer; `inner = Rect(Min.X + 1, Min.Y + 2, Dx - 2, Dy - 3)`.
  - **`card.Dy() >= 6` (standard):** Top border (`Min.Y`), inward title bar (`Min.Y + 1`), 1-row `CanvasBg` spacer (`Min.Y + 2`), bottom border (`Max.Y-1`); `inner = Rect(Min.X + 1, Min.Y + 3, Dx - 2, Dy - 4)`.
- **Stack header inset:** When a tile is top-aligned inside a `>= 2`-member `NodeStack` (`hasStackHeader && tile.Dy() >= 2`), row `tile.Min.Y` is claimed by the stack bar and the card starts at `tile.Min.Y + 1` (`Dy - 1`).
- **Empty tab placeholder:** When `solvePaneLayer` yields zero tiles, center the muted prompt `"No active pane. Press prefix+c to open a tab or prefix+shift+n for a space."` in `pal.Muted` on `theme.CanvasBg`.

### 1.2 Border & Dimming States
- **Focused pane (`tp.NodeID == activeNodeID`):**
  - Border color is `pal.Focus` when keyboard focus is in the pane layer (`panels.focus == panelNone`).
  - Border softens to `pal.Accent` when a sidebar, drawer, or viewer panel holds keyboard focus (`panels.focus != panelNone`), preserving visual continuity without competing with the active panel border.
- **Inactive pane:** Border color is `theme.Hairline`.
- **Inactive dimming (`cfg.DimInactivePanes`):**
  - Passed to `rt.vt.Blit` as `vt.BlitOptions{DimInactive: dimInactive && !focused}`.
- **Outer hardware cursor:**
  - Returned only for the focused pane when `cur.Visible` is true, and suppressed whenever any modal is open.

---

## 2. Card Top Header, Badges & Banners

### 2.1 Inward Title Bar Layout (`drawPaneCardFrame`)
The top border row (`card.Min.Y`) stays **continuous** with no embedded labels. When `card.Dx() >= 4 && card.Dy() >= 4`, the title bar renders inward on `titleY := card.Min.Y + 1` inside `[card.Min.X + 2 .. card.Max.X - 2)` on `theme.CanvasBg` with single-space separators (no `─` strokes):

- **Left inset (starting at `card.Min.X + 2`):**
  - Optional program/triage icon (`meta.icon`) followed by a single space `" "` when `x + 2 < rightLimit`, then display name truncated to `max(0, rightLimit - x)`.
  - Name style: bold `pal.Text` when focused; regular `pal.Subtext` when inactive.
- **Right-aligned address (`<addr>`):**
  - Truncated to `max(1, card.Dx() / 3)`, anchored flush at `railMaxX = card.Max.X - 2`, drawn only when `addrX > card.Min.X + 3`.
  - Address style: bold `focusTextFg(borderFg, theme.CanvasBg, pal.Text)` (`>= 4.5:1`) when focused; `theme.CanvasMuted` when inactive.
- **Spacer row (`card.Min.Y + 2`, when `card.Dy() >= 6`):** Blank `theme.CanvasBg` row framed by left/right borders separating the title bar from `inner`.
- **Click target:** Clicking anywhere on the top chrome rows (`card.Min.Y .. inner.Min.Y`, covering top border, inward title bar, and spacer when present) clears `panels.focus = panelNone` and focuses `nodeID`.

### 2.2 Icon, Program Detection & Name Resolution (`tui/programs.go`, `tui/panes.go`)
- **Icon selection (`resolvePaneCardMeta`):**
  - When the terminal is exited (`!IsLive()`), lost (`IsLost()`), or in an active triage state (`working`, `blocked`, `error`), the card displays the triage glyph (`×`, `?`, spinner `⠖⠒⠲⠰⠴⠤⠦⠆`, `!`) and triage color via `triageGlyphFor(&term, false)`.
  - Otherwise, `detectProgram` resolves the icon according to `cfg.IconStyle` (`unicode`, `nerd`, or `off`). Shell icons render in `theme.GreenOnSubtle` on the card frame; other programs use their brand color (`claude` `✦`/`\uf0e7` `Focus`, `agy` `◈`/`\uf135` `Accent`, `codex` `⬢`/`\uf121` `Green`, `gemini` `❖`/`\uf005` `GeminiColor`, other agents `◉`/`\uf544` `Blue`, editors `✎`/`\ue62b` `Green`, git tools `⎇`/`\ue702` `Focus`, shells `❯`/`\uf120`, generic CLI `▪`/`\uf489`).
  - Program classification priority: `Template` (non-shell) → `Foreground` process (OSC window title hints consulted **only** for runtime wrappers `node`/`bun`/`deno`/`python`/`python3`/`ruby`) → `Argv[0]` → `DisplayName()`. `matchHint` strips path/host tokens containing `/`, `\`, `~`, `@`, `:/`, or `:~` before whole-token matching.
- **Display name priority:**
  1. `term.Labels[ship.LabelTitle]` (`herdr.title`, set via `rename_pane`)
  2. `*term.Name`
  3. Detected program `shortName`
  4. `term.DisplayName()` (falling back to `addr` if terminal metadata is absent)

### 2.3 Inline Header Badges (Right-to-Left Before `<addr>`)
1. **Mobile Pane Counter (`"1/2"`, `placeMobileBadge`):**
   - Shown on mobile when the active tab contains `totalPanes > 1`, positioned immediately left of `<addr>` with a 1-column gap (`cand > card.Min.X + 2`) on `titleY := card.Min.Y + 1`.
   - Styled in bold `modePillFg(pal.Focus)` on `pal.Focus` (`>= 4.5:1`).
   - Hitbox is registered **after** the header click target so tapping it cycles panes (`cycleMobilePane(1)`).
2. **Scrollback Badge (`drawScrollBadge`, `paneScrollBadge`):**
   - Renders `" SCROLL +N "` whenever `rt.vt.ScrollOffset() > 0` (on focused or unfocused panes), or `" SCROLL "` when `focused && input.scrollMode` at offset `0`.
   - Styled in bold `modePillFg(pal.Accent)` on `pal.Accent` (`>= 4.5:1`), positioned left of the mobile badge (or `<addr>`) with a 1-column gap whenever `sx > card.Min.X + 2`.
   - Because it lives directly on the pane card title bar, scroll state stays visible even when `status_bar = false` or on mobile viewports.

### 2.4 Refusal & Recovery Overlays
- **Self-attach refusal (`rt.isRefused()`):** Renders `"[current ship host terminal — self-attach suppressed]"` vertically centered inside `inner` in `theme.YellowOnSubtle`.
- **Finished / lost banner (`drawPaneRecoveryBanner`):** Anchored on `inner.Max.Y - 1` for `!IsLive()` (`" [finished (exit N)] Enter: respawn shell · x: close pane "`) and `IsLost()` (`" [lost] Enter: respawn shell · x: close pane "`). Focused panes use bold `contrastInk(pal.Yellow)` on `pal.Yellow`; inactive panes use bold `theme.YellowOnSubtle` on `theme.YellowSubtle`. Pressing `Enter` respawns and `x` closes even without a live stream.

---

## 3. `NodeStack` Union Headers

- **Eligibility (`buildStackGroups`):**
  - Only stacks with **`len(tp.StackMembers) >= 2`** produce a `stackGroup` and header bar.
  - Stacks with `<= 1` member omit the stack header entirely (no redundant single-pill strip).
  - Suppressed on mobile viewports (`!mobile`).
- **Union Bar Geometry:**
  - Drawn across row `grp.union.Min.Y` spanning `grp.union.Dx()` on `theme.BarBg`, where `grp.union` is the bounding union of all visible tiles belonging to `StackNodeID`.
  - Any tile with `tp.Rect.Y == grp.union.Min.Y` yields its top row to this bar (`headerOwned[tp.NodeID] = true`).
- **Member Pills (`drawStackHeaders`, `stackMemberLabel`):**
  - Compact 1-indexed labels `"s1:<label>"`, `"s2:<label>"`, ..., truncated to **18 display columns**.
  - Label source priority: `node.Title` → `resolvePaneShortLabel` on active leaf terminal → local terminal ID → truncated `memberID` (12 cols).
  - Rendered via `drawPill` honoring `cfg.PillStyle` (`tonal` `▐`/`▌`, `nerd` `\ue0b6`/`\ue0b4`, `plain`), separated by a 1-column gap.
  - Active member: bold `contrastInk(pal.Focus)` on `pal.Focus`. Inactive members: `pal.Subtext` on `theme.ChipBg`.
  - Clicking any pill clears `panels.focus` and focuses that member (`focusNodeByID`).
- **Keyboard controls:** `prefix+s` (`stack_pane`), `prefix+shift+s` (`unstack_pane`), `prefix+}` / `prefix+]` (`stack_next`), `prefix+{` (`stack_prev`).

---

## 4. Split Dividers, Drag Resize & Resize Mode

- **Seam-based Bento splitting (`SolveActiveTabSeam`):**
  - Desktop/tablet pane layout solves with `DividerCells: -1` (0 dead canvas columns/rows between touching Bento cards) and `SeamDividers: true`, emitting 2-cell border-straddling `SplitDivider` hit zones (`[pos - 1 .. pos + 1)`) across adjacent borders. (The pure solver `SolveActiveTab(viewport, 1)` retains support for 1-cell explicit dividers where needed; outer chrome columns use 1-column breathing gutters between sidebar/drawer and the main column.)
- **Pointer drag resize (`registerSeamDrags`):**
  - `NodeRow` (vertical seam): `hits.OnDrag` adjusts sibling weights along X via `session.ResizeDivider` and immediately calls `syncPaneSizes()`.
  - `NodeColumn` (horizontal seam straddling upper `╰──╯` at `r.Min.Y` and lower `╭──╮` at `r.Min.Y + 1`): pressing on `lowerY` (`r.Min.Y + 1`) focuses the lower tile (`focusNodeByID`) **and** begins resizing on drag.
- **Keyboard resize mode (`prefix+r`, disabled on mobile):**
  - `h`/`j`/`k`/`l` or arrow keys resize by **2 cells** (`Shift` steps by **6 cells**); `=` equalizes splits (`EqualizeActiveTab`); `Esc`, `Enter`, or `q` exits resize mode.

---

## 5. Mouse Routing, Text Selection & SGR-Pixel (`?1016h`)

### 5.1 Click, Wheel & Mode Synchronization (`tui/input.go`, `tui/compositor.go`)
- **Outer mouse mode sync (`updateMouseMode`):** Dynamically toggles outer `MouseModeDrag` ↔ `MouseModeMotion` (`MouseAnyMotionEnabled`) and `MouseEncodingSGR` ↔ `MouseEncodingSGRPixel` (`?1016h`, `MousePixelEnabled` **and** host DECRPM `?1016` confirming `ModeSet`, `ModeReset`, or `ModePermanentlySet`) to match the active pane's VT state.
- **Left click vs. other buttons:** Left clicks check `HitMap.dispatchDragStart` first, then `dispatchClick`. Non-left buttons use `HitMap.paneAt` so right/middle clicks never activate ship chrome buttons.
- **Pane focus on click:** Clicking inside a pane body stops inline panel editing, clears `panels.focus`, and focuses/mounts the clicked terminal.
- **SGR-Pixel coordinate translation (`mouseCoords`, `encodePaneMouse`):**
  - When outer SGR-Pixel is enabled, incoming pixel coordinates convert to cells via `px / cellPixels()` for `HitMap` dispatch.
  - When forwarding to a pane with `?1016h` enabled, coordinates translate to pane-local pixels (`max(0, pxX - inner.Min.X*pw)`, `max(0, pxY - inner.Min.Y*ph)`, falling back to cell centers when outer pixel coordinates are unavailable).
- **Application passthrough:** When `!ModShift` and `rt.vt.MouseTrackingEnabled()`, click, motion, and release events forward directly to the pane. Mouse wheel (`delta = ±3`) forwards when `!ModShift && (MouseTrackingEnabled() || IsAltScreen())` unless the active pane is in `scrollMode`. Horizontal wheel (`MouseWheelLeft`/`Right` or `Shift+WheelUp`/`Down`) dispatches to `HitMap.OnHWheel` first, falling back to pane forwarding for `MouseWheelLeft`/`Right`.

### 5.2 Selection & OSC 52 Copy (`beginMouseSelection`)
- Active on left-button press inside a pane body when mouse tracking is off or `Shift` is held:
  - **Single click:** Clears any existing selection without emitting OSC 52.
  - **Double click** (`<= 400ms` at same cell): Selects word bounds (`WordBoundsAt`).
  - **Triple click:** Selects full line bounds (`LineBoundsAt`, `lineMode = true`).
  - **Drag:** Extends selection (`SetSelection`) clamped to `paneInner`, marking `dragMoved = true`.
  - **Release:** Extracts selection (`ExtractSelection`) and emits OSC 52 (`emitOSC52`) **only** when `dragMoved || clickCount >= 2`.

---

## 6. Kitty Graphics Clipping & Non-Destructive Occlusion

- **Protocol probes & budgets (`tui/graphics.go`):**
  - Sends separate direct (`t=d`, `kittyDirectProbeID = 0x00FFFFFE`) and local `/dev/shm` (`t=s`, `kittyShmProbeID = 0x00FFFFFF`, `2s` TTL) probes.
  - Allocates globally unique 24-bit host IDs (`1 .. 0x00FFFFFD`) lock-free.
  - Enforces a **512 MiB** live-placement-aware LRU (`kittyBudgetBytes`), preferring to evict unplaced images before placed ones, and drains dropped `/dev/shm` names via a coalesced **200ms** grace timer (flushed immediately on `ClearAll`).
- **Atomic frame ordering (`tui/compositor.go`):**
  - Inside a single outer DEC Mode 2026 (`?2026h..l`) flush: image uploads (`preGfx`) emit before `scr.Render()`, `\x1b7` saves renderer cursor/SGR, placement puts (`postGfx`) emit after `Render()`, and image deletes (`delGfx`) emit **after** `postGfx` (put-before-delete).
- **Non-destructive clipping & occlusion (`tui/graphics_clip.go`):**
  - `clipAndSubtractPlacement` computes each placement's screen cell rect (adding `scrollOffset` for primary screen `Screen == 0`), intersects it with `pane.inner`, and subtracts every active occluder rect (modal `Bounds(full)` and toast rect).
  - Subtraction splits occluded rectangles into non-overlapping top, bottom, left, and right strips, capped at **`maxOcclusionStrips = 64`** (retaining largest areas if exceeded), with stable 24-bit strip placement IDs in `[0xC00000 .. 0xFFFFFE]`.
  - Natural-size placements (`clipNatural`) crop `SrcX`/`SrcY`/`SrcW`/`SrcH` and sub-cell `OffsetX`/`OffsetY` pixel-exact; scaled placements (`clipScaledToTarget`) crop source bounds proportionally.
  - Underlying VT placement state is never mutated: closing a modal or dismissing a toast restores the full uncropped placement on the next frame.

---

## 7. Zoom, Scrollback & Mobile Single-Pane Behavior

- **Zoom (`prefix+z`, `session.ToggleZoom`):**
  - Per-tab `zoomNodeByTab` projects only the focused leaf across the full `panes` viewport with zero `SplitDividers`.
  - Active workspace tab displays `" ⤢"` suffix.
  - Focusing another pane (`FocusDir`, `CycleFocusedStack`, `FocusNode`) moves zoom to follow (`followZoom`); splitting or stacking clears zoom for that tab.
- **Scrollback mode (`prefix+[`, `toggleScrollMode`):**
  - Clears `panels.focus`. If the active runtime is absent or in alternate screen (`rt.vt.IsAltScreen()`), refuses entry and shows the error toast **`"Scrollback unavailable in alternate screen"`**.
  - Keybindings in scroll mode: `j`/`k`/`Up`/`Down` (±1 line), `u`/`d`/`PgUp`/`PgDn`/`Ctrl+u`/`Ctrl+d` (±half-page `max(1, rows/2)`), `g` (scrollback top), `G` (bottom), `q`/`Esc` (scroll to bottom and exit).
  - Typing or pasting into a live primary-screen pane while scrolled up automatically returns to the bottom before forwarding input.
- **Mobile single-pane view (`isMobile()`):**
  - `activeMobileTiles` renders only the single active leaf full-width/full-height (omitting split dividers and stack headers) and displays the clickable `"<activeIdx+1>/<totalPanes>"` pill in the card header whenever `totalPanes > 1`.
  - Directional focus actions (`focus_left`/`focus_up` → `-1`, `focus_right`/`focus_down` → `+1`) cycle through all leaves in the active tab (`cycleMobilePane`).
