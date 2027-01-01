# Specification `012`: Inward Pane Title Bar & Continuous Top Border

Tracks GitHub issue `jmmaranan/ship#33`.

## 1. Overview & Motivation

Currently, pane cards (`tui/panes.go`) embed their icon, title, scroll/mobile badges, and terminal address directly into the top border line (`╭─ ❯ ─ bash ──── t1 ─╮`), breaking the horizontal top border stroke. Meanwhile, the workspace tab bar (`tui/topbar.go`) and side/drawer Bento cards (`SPACES`, `HERD`, `FILES`, `CHANGES`) keep a continuous top border and render their labels cleanly inside the box.

Milestone `012` aligns pane card chrome with the workspace tab bar and sidebar Bento cards by:
1. Rendering a **continuous top border** on its own row (`card.Min.Y`) with no embedded labels.
2. Moving the **pane title bar inward** onto the row immediately below the top border (`card.Min.Y + 1`), horizontally inset inside the vertical card borders with clean space separators (no `─` strokes).
3. Inserting a **1-row blank spacer** (`card.Min.Y + 2`, `theme.CanvasBg`) between the inward pane title bar and the terminal body whenever vertical height permits.

---

## 2. Card Vertical Geometry & Compaction Floors (`paneCardInner`)

`paneCardInner(tile uv.Rectangle, hasStackHeader bool) (card, inner uv.Rectangle)` remains the single source of truth for card and PTY geometry across rendering (`tui/panes.go`), PTY sizing (`tui/pane_runtime.go`, `tui/actions_spawn.go`), scrollback search (`tui/modal_scroll_search.go`), mouse/selection routing, and Kitty graphics clipping.

1. **Stack header inset (unchanged):** When `hasStackHeader && tile.Dy() >= 2`, row `tile.Min.Y` is claimed by the `NodeStack` union header and `card = uv.Rect(tile.Min.X, tile.Min.Y+1, tile.Dx(), tile.Dy()-1)`; otherwise `card = tile`.
2. **Height tiers inside `card`:**

| Condition | Card Chrome Rows | `inner` (Terminal Body) | Notes |
| --- | --- | --- | --- |
| `card.Dx() < 4 \|\| card.Dy() < 3` | None (borderless fallback) | `card` | Preserves output on ultra-tiny tiles without panicking |
| `card.Dy() == 3` | Top border (`Min.Y`), bottom border (`Max.Y-1`); no title bar, no spacer | `Rect(Min.X+1, Min.Y+1, Dx-2, 1)` | Preserves 1 usable PTY row on `40x5` tiny viewports |
| `card.Dy() == 4 \|\| card.Dy() == 5` | Top border (`Min.Y`), inward title bar (`Min.Y+1`), bottom border (`Max.Y-1`); **no spacer** | `Rect(Min.X+1, Min.Y+2, Dx-2, Dy-3)` | Preserves `1..2` PTY rows on compact splits & `60x6` |
| `card.Dy() >= 6` (standard) | Top border (`Min.Y`), inward title bar (`Min.Y+1`), 1-row blank spacer (`Min.Y+2`), bottom border (`Max.Y-1`) | `Rect(Min.X+1, Min.Y+3, Dx-2, Dy-4)` | Standard Bento pane card (`>= 2` PTY rows) |

3. **`border_style` geometry invariance:** `paneCardInner` MUST NOT depend on `cfg.BorderStyle`. Switching `border_style` between `rounded`, `square`, and `none` swaps only the outer frame strokes (`╭─╮│╰─╯` / `┌─┐│└─┘` / blank canvas) while preserving the exact same inward title bar row (`card.Min.Y + 1`), spacer row (`card.Min.Y + 2`), `inner` rect, PTY dimensions, and Kitty graphics crops.

---

## 3. Inward Pane Title Bar Layout & Styling (`drawPaneCardFrame`)

When `card.Dx() >= 4 && card.Dy() >= 4`, the title bar renders on `titleY := card.Min.Y + 1` inside the horizontal rail `[card.Min.X + 2 .. card.Max.X - 2)` (1-column inner left/right breathing margin inside the left/right `│` borders):

```text
╭──────────────────────────────────────────╮  <- card.Min.Y   (continuous top border)
│ ✦ claude             SCROLL +4  1/2  t1  │  <- card.Min.Y+1 (inward pane title bar)
│                                          │  <- card.Min.Y+2 (1-row CanvasBg spacer, Dy >= 6)
│ <terminal content...>                    │  <- inner.Min.Y .. inner.Max.Y-1
╰──────────────────────────────────────────╯  <- card.Max.Y-1 (continuous bottom border)
```

### 3.1 Horizontal Content Layout (Right-to-Left Reservation, Then Left)
- **Background:** `theme.CanvasBg` across the entire title row (matching card fill).
- **Right-aligned terminal address (`<addr>`):**
  - Truncated to `max(1, card.Dx() / 3)`, anchored flush at `railMaxX = card.Max.X - 2` (`addrX = railMaxX - addrW`), drawn only when `addrX > card.Min.X + 3`.
  - Style: bold `focusTextFg(borderFg, theme.CanvasBg, pal.Text)` (`>= 4.5:1`) when focused; `theme.CanvasMuted` when inactive.
  - Updates `rightLimit = addrX - 1` (1-column gap before left-neighboring badges/name).
- **Inline badges (right-to-left before `<addr>`, separated by a 1-column gap):**
  1. **Mobile pane counter (`"1/2"`):** Bold `modePillFg(pal.Focus)` on `pal.Focus` (`>= 4.5:1`), drawn at `titleY` when `cand > card.Min.X + 2`.
  2. **Scrollback badge (`" SCROLL +N "` / `" SCROLL "`):** Bold `modePillFg(pal.Accent)` on `pal.Accent` (`>= 4.5:1`), drawn at `titleY` when `sx > card.Min.X + 2`.
- **Left-aligned icon + name (`[card.Min.X + 2 .. rightLimit)`):**
  - Optional program/triage icon (`meta.icon` in `meta.iconColor`), followed by a single space `" "` (NO `" ─ "` border stroke) when `x + 2 < rightLimit`.
  - Display name truncated to `max(0, rightLimit - x)`: bold `pal.Text` when focused, regular `pal.Subtext` when inactive.
  - Identical layout across `border_style = "rounded"`, `"square"`, and `"none"`.

### 3.2 Spacer Row (`card.Min.Y + 2`, when `card.Dy() >= 6`)
- Filled with `theme.CanvasBg` by `drawStyledBox`, framed by left/right vertical borders (`│` on `rounded`/`square`, blank on `none`).
- Never overwritten by terminal output or recovery overlays (those render strictly within `inner`).

---

## 4. Mouse Hitboxes, Split Seams & Downstream Sync

1. **Pane header click focus:** Clicking anywhere on the top border (`card.Min.Y`), inward title bar (`card.Min.Y + 1`), or spacer row (`card.Min.Y + 2`, when present) clears `panels.focus = panelNone` and focuses `nodeID` (`focusNodeByID`).
2. **Mobile `1/2` pill priority:** Registered on `uv.Rect(badgeX, titleY, badgeW, 1)` **after** the header click hitbox so tapping it cycles panes (`cycleMobilePane(1)`).
3. **Horizontal split seam (`registerSeamDrags`):** Continues straddling upper `╰──╯` (`r.Min.Y`) and lower `╭──╮` (`r.Min.Y + 1`). Because `HitMap.dispatchDragStart` runs before `dispatchClick`, dragging the seam still resizes cleanly and pressing on `lowerY` (`r.Min.Y + 1`, the lower card's continuous top border) focuses the lower pane and begins resizing on drag.
4. **Spawn & resize parity:**
   - `syncPaneSizesMode` and `desiredPaneSize` (`tui/pane_runtime.go`) use `paneCardInner` (including the fallback path when a tile is not yet mounted).
   - `initialSpawnSize` (`tui/actions_spawn.go`) uses `a.currentBentoLayout()` (covering mobile and open-viewer layouts) and computes split tile rects first before applying `paneCardInner` so newly spawned shells start at the exact inner row/column count without an extra post-attach resize.
   - `scrollSearchModal.paneInner` (`tui/modal_scroll_search.go`) uses `buildStackGroups(tiles)` (with `hasStackHeader = false` on mobile) instead of `tp.StackNodeID != ""` so lower panes inside a stacked split match `drawPaneLayer` and `syncPaneSizesMode` exactly; Kitty graphics clipping (`visiblePanePlacement.inner`) and mouse/selection/SGR-Pixel translation automatically track the updated `inner` rect.

---

## 5. Architecture & Guardrails

- **AST & LOC budgets (`arch_test.go`, `task layout:check`):**
  - `tui.App`: **0 new fields, 0 new methods, 0 new free functions taking `App`/`*App`** (stays `14/29` fields, `60/60` methods).
  - `vt.PaneVT`: untouched (`29/29` fields, `155/155` methods).
  - All modified `.go` files remain `<= 800` LOC and `gocyclo <= 15` / `gocognit <= 20`.
- **Canonical spec sync:** Update `specs/tui/pane.md` (§1.1, §2.1, §2.3) and `specs/tui/responsive.md` (§2 Pane Cards compaction floor) alongside the implementation.
