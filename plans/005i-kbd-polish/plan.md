# Plan: `005i` — Sidebar Keyboard Polishing (`Esc` & `q`)

## Objective

Make `Esc` and `q` in the sidebars (`SPACES`, `HERD`, `FILES`, `CHANGES`) behave with a predictable, layered dismiss model:

1. **`Esc` in `FILES` / `CHANGES` (layered unpeel):**
   - Layer 1 (filter editing): cancel edit and restore original selection/preview (existing `005g2`).
   - Layer 2 (locked `/` filter active): clear filter preserving selection, stay in panel (existing `005g2`).
   - Layer 3 (a viewed file or diffed file is open — `d.viewer.open || d.diff.open`): close the open File Viewer or Diff Viewer first, **keeping focus in `FILES` / `CHANGES`**, and call `syncPaneSizes()` (reclaiming desktop pane width and restoring panes on Tablet).
   - Layer 4 (nothing open): hide the right drawer (`p.drawerOpen = false` on desktop/tablet; mobile preserves desktop `drawerOpen`), return focus to `SHIP` (`panelNone`), and call `syncPaneSizes()`.
2. **`Esc` in `SPACES` / `HERD` (left sidebar):**
   - Hide the left sidebar (`a.cfg.SidebarVisible = false` on desktop/tablet; mobile preserves desktop `SidebarVisible`), return focus to `SHIP` (`panelNone`), and call `syncPaneSizes()`.
3. **`q` in `SPACES`, `HERD`, `FILES`, `CHANGES` (immediate sidebar hide):**
   - Plain `'q'` (ignoring `Ctrl`/`Alt`/`Super`/`Meta` modifiers, e.g. `Ctrl+Q` does not hide) immediately hides that sidebar/drawer (`SidebarVisible = false` for `SPACES`/`HERD`; closes any open file/diff viewer + clears Kitty image + `drawerOpen = false` for `FILES`/`CHANGES`), returns focus to `SHIP` (`panelNone`), and calls `syncPaneSizes()`.
   - On mobile, `q` returns to `SHIP` (`panelNone`) and closes any open viewer without mutating desktop `SidebarVisible` or `drawerOpen`.
4. **Modifier hygiene & hints/spec sync:**
   - Guard `'q'` in `panel_nav.go` and `viewer.go` with `!hasNonShiftMod(k)` so `Ctrl+Q`/`Alt+Q`/`Super+Q` do not trigger close/hide.
   - Update `tui/statusbar.go` panel mode hints (`Esc/q hide`) and sync `specs/005-tui-shell/spec.md`.

## Guardrails

- Zero new fields/methods on `tui.App` (`60/60`); keep `tui/panel_nav.go <= 800` LOC and all other files `<= 800` LOC.
- Update any existing panel `Esc`/`q` unit tests whose assertions reflected the old leave-sidebar-open behavior, and add dedicated regression tests covering every layer across Desktop, Tablet, and Mobile (`SPACES`, `HERD`, `FILES` with/without filter/viewer, `CHANGES` with/without filter/diff, `q` direct hide, `Ctrl+Q` ignored, Kitty image cleanup, and PTY pane resize).
- Run `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`, followed by `t9v` review.

---

## Addition: Horizontal Scrollbar for Unwrapped Contents (`FILES` Viewer & `CHANGES` Diff Viewer)

1. **Shared State (`tui/viewer_hscroll.go`, zero new fields on `App`/`fileViewerState`/`diffReviewState`):**
   - Add `hScrollState` (`offset`, `maxWidth`, `viewWidth`, `cacheGen`, `cacheSource`, `cacheWrapOn`, `cacheRowsVer`) on `viewerCache` and `diffCache`.
   - Compute and cache `maxLineWidth` (with ASCII fast path + `ansi.FirstGraphemeCluster` for wide/CJK/emoji) once per loaded file/diff.
   - Reset `offset = 0` on file switch, `close()`, toggling wrap ON (`w`), toggling Rendered/Source (`v`), or toggling Staged/Unstaged (`s`).
2. **Horizontal Scrollbar Rendering & Interaction (`tui/viewer_hscroll.go`, `tui/viewer_render.go`, `tui/diff_render.go`):**
   - Show a 1-row horizontal scrollbar right above the footer (`y = inner.Max.Y - 2`, aligned with content area `[inner.Min.X+gutterW .. inner.Max.X-1]`) ONLY when unwrapped (`!effectiveWrap()`, not Rendered/Image/Binary), `maxLineWidth > viewWidth`, and `inner.Dy() >= 5`.
   - Reserve `bodyRows = inner.Dy() - 2` (1 footer + 1 scrollbar) when visible; clamp vertical `scroll` and body mouse hitboxes to `bodyRows` so the final line (`G`) is never obscured by the scrollbar or footer.
   - Render `◂` left button, muted track, contrast-checked proportional thumb (`min 2` cells, `>= 3.0` contrast), and `▸` right button.
   - Interactive controls: click `◂`/`▸` (±4 cols), click track left/right of thumb (page left/right), drag thumb/track (`HitMap.OnDrag`) to scrub smoothly across `[0 .. maxOffset]`.
   - Add `HitMap.OnHWheel` (`tui/hitmap.go` + `tui/input.go`) so `MouseWheelLeft`/`MouseWheelRight` and `Shift+WheelUp/Down` scroll horizontally over unwrapped viewers while preserving `terminal-browser` horizontal wheel passthrough when not handled by a UI widget.
3. **Grapheme-Safe Slicing & Search Integration:**
   - Render unwrapped spans starting at `skipCols = hscroll.offset` using fast ASCII skip + grapheme-safe slicing (wide 2-cell glyph straddling `skipCols` emits a styled 1-cell padding space so columns stay aligned; never overflows `maxX`).
   - Keep search match highlight columns (`hlSpanCursor`) aligned with `skipCols`, and auto-scroll `hscroll.offset` to reveal matched columns on `/` live jump and `n`/`N`.
4. **Keyboard Controls (`FILE VIEWER` & `DIFF VIEWER` when unwrapped & overflowing):**
   - `l` / `Right`: scroll right 4 cols.
   - `h` / `Left`: scroll left 4 cols when `offset > 0`; when `offset == 0`, keep existing focus-back-to-list / mobile-close behavior.
   - `0` / `$`: jump to left (`0`) / right (`maxOffset`) edge.
   - `Shift+Left` / `Shift+Right` (and `H` / `L`): half-page horizontal scroll without ejecting out of the viewer.
   - Show subtle `col +N` indicator in viewer/diff footer when `offset > 0`.

