# Spec `023`: Vertical Scrollbars for Sidebar Panels, `FILE VIEWER`, and `DIFF VIEWER` (`gh#38`)

> **Status:** Proposed  
> **GitHub Issue:** [`jmmaranan/ship#38`](https://github.com/jmmaranan/ship/issues/38)

---

## 1. Problem Statement

Modal lists (`hubModal`, `boardModal`, `activityModal`, `machinesModal`, `launcherModal`, `tabMenuModal`) already render a clean 1-column vertical scrollbar (`│` track + bold `┃` thumb with proportional sizing, track-click paging, and thumb-drag scrolling via `tui/modal_vscroll.go`), whereas the four sidebar/drawer list panels (`SPACES`, `HERD`, `FILES`, `CHANGES`) and both code viewers (`FILE VIEWER`, `DIFF VIEWER`) have no vertical scrollbar—making scroll position and total document length hard to gauge and preventing direct mouse thumb-dragging.

---

## 2. Shared Vertical Scrollbar Component (`tui/vscroll.go`)

Extract a shared, palette-agnostic vertical scrollbar renderer (delegated to by `drawModalVScroll` so modal and panel/viewer scrollbars share one implementation with zero visual or behavioral drift):

- **Glyphs:** 1-column bar at the rightmost column of the scrollable region (`rect.Dx() == 1`):
  - Track: `"│"` on surface `bg` (`RailBg` for sidebar/drawer panels, `CanvasBg` for `FILE VIEWER` and `DIFF VIEWER`, `boxBg` for modals).
  - Thumb: bold `"┃"` on surface `bg`.
- **Contrast (`specs/tui/theme-and-contrast.md`):**
  - Track foreground: `ensureContrast(mutedFg, bg, textFg, contrastInk(bg), 3.0)` (`>= 3.0:1`).
  - Thumb foreground: `ensureContrast(accentFg, bg, textFg, contrastInk(bg), 3.0)` (`>= 3.0:1`, bold).
  - Verified across all 13 built-in palettes (light & dark) on both `RailBg` and `CanvasBg`.
- **Thumb geometry (`modalVScrollGeometry`):**
  - Shown **only** when content overflows (`maxScroll > 0`) and container width meets minimum width (`>= 8` cols for sidebar panels, `>= 10` cols for viewers) and height `>= 1`.
  - Proportional thumb height `thumbH = max(2, min(trackH, (trackH*visible + total/2)/total))` (clamped to `trackH` when `trackH < 2`).
  - For spacer-bearing grouped lists (`SPACES`, `HERD`), `maxScroll = panelMaxStart(len(rows), visible, isGroup)` and `total = maxScroll + visible` so dragging the thumb to the bottom reaches the exact maximum scroll offset without undershooting or overshooting.
- **Mouse interaction (`HitMap`):**
  - **Thumb drag (`OnDrag` on `vscroll` rect):** Dragging the thumb maps vertical pointer delta proportionally across `[0 .. maxScroll]`.
  - **Track click (above/below thumb):** Jumps up/down by one page (`max(1, visible-1)`), clamped to `[0 .. maxScroll]`.
  - **Registration order:** Registered on `vscroll` AFTER row click/drag hitboxes (or on a disjoint `vscroll` column excluded from row/selection hitboxes) so dragging the thumb never triggers row selection, diff line selection, or text drag-selection. Mouse wheel remains bound to the full panel/viewer rect so wheel scrolling works everywhere including over the scrollbar.

---

## 3. Panel & Viewer Integration

### 3.1 Sidebar & Drawer Panels (`SPACES`, `HERD`, `FILES`, `CHANGES`)
- **Placement:** Rightmost column of the list body (`x + w - 1`, spanning the visible list rows below any active filter bar), inside the Bento border on desktop and flush with the inner rail on mobile.
- **Content clipping:** When `hasBar == true`, row text, cursor highlight fills, badges, and `"↓ +N more"` overflow indicator shrink to `w - 1` columns so nothing ever overwrites the scrollbar column.
- **Manual scroll preservation:** Dragging/clicking the scrollbar updates `scroll.offset`, sets `scroll.syncNext = false`, and for `SPACES`/`HERD` sets `scroll.manual = true` so the user's scrolled position is not immediately snapped back to the cursor on the next frame (matching wheel scroll behavior).
- **Zero regressions:** Existing `"↓ +N more"` overflow count, fold chevrons, group spacers, and box click-to-focus remain intact.

### 3.2 `FILE VIEWER` (`tui/viewer_render.go`)
- **Placement:** Rightmost column of the text body (`uv.Rect(inner.Max.X - 1, inner.Min.Y, 1, bodyRows)`), which is already reserved right-edge padding—stopping cleanly **above** the horizontal scrollbar row (when `showHScroll`) and **above** the status/search footer row (when `showFooter`).
- **Zero re-wrap churn:** Leave `viewW`, `wrapW`, and `contentWrapWidth()` **unchanged** (no two-width re-wrap!), keeping text clipped at `inner.Max.X - 1` so wrapped Markdown/source caches never thrash and cursor/selection/`@ref` line numbers stay 100% aligned with drawn rows.
- **Horizontal scrollbar coexistence:** When both `showVScroll` and `showHScroll` are active, the horizontal scrollbar spans `[inner.Min.X + gutterW .. inner.Max.X - 1)` so the bottom-right corner cell stays clean and non-overlapping.
- **Mouse isolation:** `registerViewerBodyMouse` drag-selection binds strictly to `contentRect` (`inner.Dx() - 1`), keeping `vscrollRect` free for thumb drag/track click; wheel binds to the full `inner` body width. Dragging the scrollbar updates `v.scroll` cleanly without clobbering `v.cursor` or active line selection.
- **Image / binary / empty views:** Do not show a vertical scrollbar.

### 3.3 `DIFF VIEWER` (`tui/diff_render.go`)
- Exact same rules as `FILE VIEWER`:
  - Rightmost column over `bodyRows` (`uv.Rect(inner.Max.X - 1, inner.Min.Y, 1, bodyRows)`), above horizontal scrollbar (`[inner.Min.X + gutterW .. inner.Max.X - 1)`) and footer/search bar.
  - Leave `viewW`, `wrapW`, and `contentWrapWidth()` **unchanged** (no re-wrap), keeping diff lines, hunk headers, and inline review comment cards clipped before `inner.Max.X - 1` so comment line targets match drawn rows 1:1.
  - `registerDiffBodyMouse` drag-selection binds strictly to `contentRect`; thumb drag updates `d.scroll` without mutating `d.cursor` or active diff selection.

### 3.4 Architecture & AST Constraints
- `tui.App` (`60/60m`), `outerCompositor` (`65/65m`), and `panelState` (`65/65m`) are at AST cap; `diffReviewState` (`28/29f, 64/65m`), `drawerState` (`25/29f, 62/65m`), and `fileViewerState` (`28/29f, 59/65m`) are near cap.
- Implement ALL shared scrollbar types and helpers as pure functions in a new `tui/vscroll.go` (**0** new fields and **0** new methods on `App`, `outerCompositor`, `panelState`, `drawerState`, `fileViewerState`, and `diffReviewState`).
- Keep every `.go` file `<= 800` LOC.

---

## 4. Acceptance Criteria

1. `SPACES`, `HERD`, `FILES`, and `CHANGES` display a 1-column `│`/`┃` vertical scrollbar when overflowing (on both desktop and mobile), and hide it when all items fit.
2. `FILE VIEWER` and `DIFF VIEWER` display a 1-column `│`/`┃` vertical scrollbar when lines/rows exceed `bodyRows` (including wrapped lines, rendered Markdown/HTML, syntax-highlighted source, and diff review comments), and hide it when content fits.
3. Track clicks page up/down and thumb drags scroll smoothly to the exact top (`0`) and bottom (`maxScroll`) on all 6 surfaces without triggering row clicks or text/diff drag-selection.
4. Horizontal and vertical scrollbars coexist cleanly in `FILE VIEWER` and `DIFF VIEWER` with zero overlap at the bottom-right corner.
5. Track and thumb contrast strictly meet `>= 3.0:1` across all 13 built-in palettes on both `RailBg` and `CanvasBg`.
6. Zero regressions in `"↓ +N more"`, modal scrollbars, or AST/LOC budgets.
