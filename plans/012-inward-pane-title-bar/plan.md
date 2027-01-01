# Plan: `012` — Inward Pane Title Bar & Continuous Top Border (`#33`)

## Objective

Implement `specs/012-inward-pane-title-bar/spec.md` (GitHub issue `jmmaranan/ship#33`):
1. Keep every pane card's top border continuous on `card.Min.Y` (honoring `rounded`, `square`, and `none`).
2. Render the pane title bar inward on `card.Min.Y + 1` inside `[card.Min.X + 2 .. card.Max.X - 2)` with clean space separators (no `─` strokes), carrying icon, name, scroll badge, mobile `1/N` pill, and right-aligned `<addr>`.
3. Insert a 1-row `CanvasBg` spacer on `card.Min.Y + 2` when `card.Dy() >= 6`, degrading cleanly on compact (`Dy == 4..5`), framed-minimal (`Dy == 3`), and borderless (`Dx < 4 || Dy < 3`) tiles.
4. Keep PTY sizing, scrollback search, Kitty clipping, mouse hitboxes, and existing tests 100% consistent with `paneCardInner`.

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods, `14/29` fields):** Add **0 fields**, **0 methods**, and **0 free functions taking `App`/`*App`**.
2. **`border_style` geometry invariance:** `paneCardInner` must return the exact same `inner` rect for `rounded`, `square`, and `none`.
3. **Contrast (`>= 4.5:1`):** Focused `<addr>` uses `focusTextFg`, mobile `1/N` badge uses `modePillFg(pal.Focus)`, and scrollback badge uses `modePillFg(pal.Accent)`.
4. **Zero panics on tiny viewports:** Verify `40x5`, `60x6`, `1x1`, and deep splits.

---

## File Plan

- `tui/panes.go` —
  - Update `paneCardInner(tile, hasStackHeader)` to implement the 4 height tiers (`<3`, `==3`, `4..5`, `>=6`).
  - Update `drawPaneCardFrame`:
    - Leave `card.Min.Y` completely untouched after `drawStyledBox` (continuous top border).
    - Return early after drawing the box when `card.Dy() < 4` (no inward title bar).
    - Render `<addr>`, mobile `1/N` pill, scroll badge, and `<icon> <name>` on `titleY := card.Min.Y + 1` within `[card.Min.X + 2 .. card.Max.X - 2)` using single-space separators.
    - Register focus `hits.OnClick` over the top chrome rows (`card.Min.Y .. inner.Min.Y`), then register the mobile `1/N` pill `hits.OnClick` at `(badgeX, titleY, badgeW, 1)` afterward so tapping it cycles panes.
  - Update `drawScrollBadge` to use `modePillFg(a.pal.Accent)` and align right-edge spacing with the inward rail.
  - Update `drawCardTopLeft` to start at `card.Min.X + 2` (no leading `" "` inside `span` and single `" "` between icon and name; drop `sep` parameter).
- `tui/pane_runtime.go` —
  - Update fallback size calculations in `desiredPaneSize` (`lines 728, 738`) to call `paneCardInner(paneArea, false)` instead of hardcoded `paneArea.Dy() - 2`.
- `tui/actions_spawn.go` —
  - Update `initialSpawnSize` to use `a.currentBentoLayout()` and compute the split tile rect first before applying `paneCardInner` (keeping `max(20, ...)` / `max(6, ...)` clamps) so newly spawned terminals start with exact column and row counts across desktop, mobile, and open-viewer layouts.
- `tui/modal_scroll_search.go` —
  - Update `scrollSearchModal.paneInner` to compute `hasStackHeader` via `buildStackGroups(tiles)` (false on mobile) rather than `tp.StackNodeID != ""`, matching `drawPaneLayer` and `syncPaneSizesMode`.
- `tui/panes_inward_title_test.go` *(new)* — Unit tests covering:
  - Continuous top border (`╭───╮`, `┌───┐`, blank for `none`) with zero title text on `card.Min.Y`.
  - Inward title bar on `card.Min.Y + 1` (icon + space + name, scroll badge, mobile `1/2` pill, right-aligned `<addr>`) and 1-row blank spacer on `card.Min.Y + 2` when `card.Dy() >= 6`.
  - Compaction tiers: `Dy == 5` and `Dy == 4` (title, no spacer), `Dy == 3` (border only, 1 body row), `Dy < 3` / `Dx < 4` (borderless `inner = card`).
  - `border_style` (`rounded`, `square`, `none`) produces identical `inner` rects, identical title row positions, and identical hitboxes.
  - Clicking top border, inward title bar, and spacer focuses the pane; clicking mobile `1/2` pill on `card.Min.Y + 1` cycles panes; dragging horizontal split seam on `card.Min.Y` resizes and focuses lower pane.
  - `NodeStack` union header (`tile.Min.Y`) + continuous top border (`tile.Min.Y + 1`) + inward title (`tile.Min.Y + 2`) + spacer (`tile.Min.Y + 3`) + `inner` (`tile.Min.Y + 4`).
- Existing tests to audit and update where exact row coordinates or embedded `─` title assertions changed:
  - `tui/bento_test.go`, `tui/panes_stack_test.go`, `tui/settings_border_test.go`, `tui/kitty_browser_test.go`, `tui/kitty_browser_r2_test.go`, `tui/panel_nav_test.go`, `tui/option_a_test.go`, `tui/mobile_test.go` (plus any other test asserting `card.Min.Y` title text or `inner.Min.Y == card.Min.Y + 1`).
- `specs/tui/pane.md`, `specs/tui/responsive.md` — Sync canonical TUI specs to match the inward title bar + spacer geometry.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before local install & commit).
