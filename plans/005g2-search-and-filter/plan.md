# Plan: `005g-2` Inline `/` List Filter & Source/Text Viewer Search

## Objective

Add fast, vim-ergonomic `/` search/filtering to:
1. **`FILES` (and `CHANGES`) lists** — live case-insensitive substring filtering of entries with an inline `/ <query>` bar, match counts `(N/M)`, and clean `Enter`/`Esc` workflows.
2. **`FILE VIEWER` contents (when in Source/Text/Code mode)** — live case-insensitive substring search across visible (wrapped or unwrapped) lines with highlighted match spans, `n`/`N` next/prev match jumping, `(idx/total)` counter, and clean `Enter`/`Esc` semantics.

Designed as clean reusable collaborators (`listFilterState` and `viewerSearchState`) so `005h` (`CHANGES` diff reviewer) inherits both with zero duplication.

---

## Architecture & AST Budget Discipline

- `tui.App`: `0` new fields/methods.
- `fileViewerState` is at `28/29` fields — house search state on a dedicated collaborator `viewerSearchState` attached via `v.cache` (or `search *viewerSearchState`) in a new file `tui/viewer_search.go` (`<= 800` LOC).
- `drawerState` (`18/29` fields) holds a dedicated `filter listFilterState` collaborator in `tui/list_filter.go`.
- **Important input routing check (`tui/input.go`):** When a list filter or viewer search input is actively editing (`isInlineFilterEditing()`), route ALL printable keys, `Backspace`, `Ctrl+U`, `Enter`, `Esc`, and `PasteEvent` directly into the inline query buffer — NEVER firing prefix chords, global direct keybinds, or panel navigation keys like `j`/`k`/`q`/`r`/`w`/`v`/`e` while typing a query!

---

## 1. Inline `/` List Filter (`FILES` & `CHANGES`, `tui/list_filter.go`)

- **Trigger:** While focused on `panelFiles` or `panelChanges`, press `/` to open the inline filter bar inside that box (keeping per-panel filter queries independent for `FILES` and `CHANGES`).
- **Editing mode (`/ <query>▏  N/M`):**
  - Typing printable runes appends to query (capped at 128 runes, rejecting control chars); `Backspace` deletes last rune; `Ctrl+U` clears query; paste inserts sanitized text (stripping newlines/control chars).
  - Live case-insensitive match against `relPath` / `name` (in `FILES`) or `path` / `code` (in `CHANGES`).
  - Clamps cursor to `0..len(filtered)-1` and resets scroll to show cursor; when `FILES` viewer is open on Desktop/Tablet, live-previews the top/highlighted filtered file on the RHS!
  - `Enter` exits editing mode while keeping the filter **active** (returning to `hjkl`/arrows/`Enter`/`@`/`e`/`Shift+O` over the filtered slice, with a visible `/<query> ×` chip in the box header/filter row and clickable `×` to clear!).
  - `Esc` clears the filter query and exits editing mode (restoring the full list).
- **Active (non-editing) filter:**
  - Pressing `/` re-enters editing mode with the current query intact.
  - Pressing `Esc` in `FILES`/`CHANGES` clears the active filter first (before leaving the panel on a second `Esc`).
  - Clicking `×` on the filter bar clears the filter immediately.
  - Clicking a row, pressing `Enter`, `l`, `@`, `e`, `Shift+O`, or wheel scrolling operates cleanly on the **filtered** entry slice (never indexing raw `d.files`/`d.changes` with a filtered cursor!).
  - Switching active folder (`cwd`) or remote state clears stale filters cleanly.

---

## 2. Inline `/` Content Search in `FILE VIEWER` (`tui/viewer_search.go`, `tui/viewer_render.go`)

- **Scope:** Enabled in Source/Text/Code/Dir modes (`!v.isRenderedMode() && Kind != KindImage && Kind != KindBinary`).
  - Pressing `/` while in Rendered Markdown/HTML mode shows a concise toast: `"Press v for Source mode to search"`.
  - Pressing `/` on Image/Binary shows `"Search unavailable for this file"`.
- **Editing mode (replaces viewer footer row: `/ <query>▏  2/14` or `0 matches`):**
  - Live case-insensitive search across all visible lines returned by `v.activeLines(wrapW)`, collecting `[]viewerSearchMatch{visIdx, startCol, endCol}` (display-column offsets computed with `ansi.GraphemeWidth` so wide UTF-8 / CJK / emoji align accurately!).
  - Cached by `(gen, wrapW, wrapOn, sourceMode, query)` so scrolling & frame renders stay `< 1 ms`.
  - As you type, automatically jumps `cursor` and `scroll` to the first match at or after the pre-search cursor row (wrapping to match 0 if none below).
  - `Enter` locks the query, exits editing mode, and keeps all matches highlighted with `n`/`N` navigation active.
  - `Esc` cancels input, clears the query & highlights, and restores the normal footer.
- **Active search navigation (`Enter` confirmed):**
  - **`n`** jumps to the next match (wrapping cleanly to match 0); **`N`** (`Shift+n`) jumps to the previous match (wrapping to last match).
  - Footer displays `/<query>  <cur>/<total> · n/N next/prev · Esc clear` alongside the line/selection info (and clickable `×` to clear!).
  - **First `Esc`** clears active search highlights without closing the viewer; **second `Esc`** closes the viewer (or returns to `FILES` list on mobile).
  - **Match highlighting & contrast (`tui/viewer_render.go`):**
    - Active match (on current match index): `Bg = a.pal.Focus`, `Fg = contrastInk(a.pal.Focus)`, `Bold` (`>= 4.5` contrast across all 43 themes).
    - Other matches: `Bg = a.pal.SurfaceHi` (or distinct subtle highlight `a.theme.YellowSubtle`), `Fg = ensureContrast(a.pal.Text, bg, contrastInk(bg), contrastInk(bg), minMutedContrast)` (`>= 3.0` contrast across all 43 themes).
  - Toggling `w` (wrap) recomputes match positions cleanly on the newly wrapped lines; toggling `v` (into Rendered mode) or switching to another file clears search cleanly.
  - Works identically across Desktop, Tablet, and Mobile!

---

## Verification

- Sync `specs/005-tui-shell/spec.md` and status-bar hints (`statusbar.go` adding `/ search` hint in `FILES`/`CHANGES`/`VIEWER`).
- Unit tests in `tui/viewer_search_test.go`:
  - `FILES` & `CHANGES` `/` live filter: typing, Backspace, Ctrl+U, paste sanitization, `Enter` lock + `j`/`k`/click/`Enter`/`@` operating on exact filtered rows (not raw indices!), `Esc` clear-first then exit, `×` click clear, live RHS preview on filtered `FILES`, cwd-change clear.
  - Viewer `/` search: typing, live jump, `Enter` lock, `n`/`N` next/prev with wrap-around, `0 matches`, wide UTF-8 / wrapped-line match column highlighting, drawn-cell contrast `>= 4.5` active / `>= 3.0` other across themes, first-`Esc` clear vs second-`Esc` close, toast when pressing `/` in Rendered mode, `w` wrap recomputation, file-switch clear, and Mobile single-view `/` search & filter!
  - Also close the 1-line `t9v` note from `005g` Pass 3 (`assert !mdInFlight` right after `renderFrame()` before `waitBG` in `tui/viewer_r2_test.go`).
- Gates: `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
