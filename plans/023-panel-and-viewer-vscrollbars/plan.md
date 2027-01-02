# Plan `023`: Vertical Scrollbars for Sidebar Panels, `FILE VIEWER`, and `DIFF VIEWER` (`gh#38`)

## Objective

Implement `specs/023-panel-and-viewer-vscrollbars/spec.md` (`jmmaranan/ship#38`) using one shared vertical scrollbar primitive across modals, sidebar/drawer panels, `FILE VIEWER`, and `DIFF VIEWER`.

## Guardrails

- **0** new fields and **0** new methods on `tui.App`, `outerCompositor`, `panelState`, `drawerState`, `fileViewerState`, and `diffReviewState`.
- Put all shared vertical scrollbar helpers in a new file `tui/vscroll.go` (pure functions + small value struct `surfaceVScrollSpec`).
- Keep `tui/drawer.go` (`789/800`), `tui/viewer.go` (`795/800`), `tui/diff_review.go` (`796/800`), and `tui/spaces_tree.go` strictly `<= 800` LOC.

## File Plan

- `tui/vscroll.go` *(new)*:
  - Define `surfaceVScrollColors{bg, trackBase, thumbBase, fallbackFg color.Color}` and `surfaceVScrollSpec{rect uv.Rectangle, scroll, total, visible, maxScroll int, colors surfaceVScrollColors, onScroll func(int), onRedraw func()}`.
  - Implement pure `splitSurfaceVScrollRect(rect uv.Rectangle, hasBar bool, minW int) (content, vscroll uv.Rectangle, show bool)` and `drawSurfaceVScroll(scr uv.Screen, hits *HitMap, spec *surfaceVScrollSpec)` (using `modalVScrollGeometry` + custom `maxScroll` override for spacer-bearing panels, `ensureContrast(..., 3.0)`, `│`/`┃` rendering, and drag/track-click paging).
  - Add pure helper `panelVScrollColors(pal *ship.Palette, th *themeTokens, bg, muted color.Color) surfaceVScrollColors`.
- `tui/modal_vscroll.go`:
  - Delegate `drawModalVScroll` to `drawSurfaceVScroll` so modal and panel scrollbars share one tested engine.
- `tui/spaces_tree.go` (`SPACES`):
  - Compute `maxStart := panelMaxStart(len(rows), visible, isGroup)`; when `maxStart > 0 && innerW >= 8`, shrink content width by 1 column and draw `drawSurfaceVScroll` at `innerX + innerW - 1` (`scroll = start`, `maxScroll = maxStart`, `total = maxStart + visible`, `visible = visible`; `onScroll` updates `p.spacesScroll.offset = next; p.spacesScroll.syncNext = false`).
- `tui/herd.go` (`HERD`):
  - Same integration using `panelMaxStart(len(rows), visible, isGroup)` and `p.herdScroll`.
- `tui/drawer.go` (`FILES`):
  - In `drawFilesList`: when `len(files) > visible && w >= 8`, shrink row/click/overflow width to `w - 1` and draw `drawSurfaceVScroll` at `x + w - 1` updating `d.filesScroll.offset` with `syncNext = false`.
- `tui/changes_tree.go` (`CHANGES`):
  - In `drawChangesList`: when `len(rows) > visible && w >= 8`, shrink row/click/overflow width to `w - 1` and draw `drawSurfaceVScroll` at `x + w - 1` updating `d.changesScroll.offset` with `syncNext = false`.
- `tui/viewer_render.go` (`FILE VIEWER`):
  - In `drawTextBody`: determine `showVScroll := total > bodyRows && inner.Dx() >= 10` (re-wrapping once if `v.effectiveWrap()` narrows `viewW` by 1 col, and checking `showHScroll` with the final `viewW`).
  - Shrink `bodyRect`, `drawStyledLine` rect, and `hs.drawBar` rect width by 1 col when `showVScroll`; bind `registerViewerBodyMouse` to `contentRect` and full-width `OnWheel` to `uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), bodyRows)`; draw `drawSurfaceVScroll` at `uv.Rect(inner.Max.X-1, inner.Min.Y, 1, bodyRows)` updating `v.scroll`.
- `tui/diff_render.go` (`DIFF VIEWER`):
  - Mirror `FILE VIEWER` in `drawBody` (re-wrapping `displayRows` if `d.effectiveWrap()` narrows `viewW`, shrinking row/selection/`hs.drawBar` width by 1 col, drawing `drawSurfaceVScroll` updating `d.scroll`).
- `tui/vscroll_panels_test.go` *(new)*:
  - Test scrollbar visibility (hidden when fitting, shown when overflowing), thumb position at top/mid/bottom, track-click paging, and thumb-drag scrolling across all 6 surfaces (`SPACES`, `HERD`, `FILES`, `CHANGES`, `FILE VIEWER`, `DIFF VIEWER`) on desktop and mobile.
  - Test wrapped lines and simultaneous horizontal + vertical scrollbars in `FILE VIEWER` and `DIFF VIEWER` (zero overlap, drag on scrollbar does not start text/diff selection).
  - Contrast audit across all 13 built-in palettes (`>= 3.0:1` track & thumb on `RailBg` and `CanvasBg`).
- Docs sync: `specs/tui/sidebar.md`, `specs/tui/viewer-and-diff.md`, `specs/README.md`.

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`
