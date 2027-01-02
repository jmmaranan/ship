# TUI File Viewer & Diff Review Design Specification

Canonical rendering, security, scrolling, search, review-comment, and send-guardrail specification for **`FILE VIEWER`** and **`DIFF VIEWER`** (`tui/viewer.go`, `tui/viewer_render.go`, `tui/viewer_image.go`, `tui/viewer_search.go`, `tui/viewer_hscroll.go`, `tui/diff_review.go`, `tui/diff_render.go`, `tui/diff_search.go`, `tui/diff_comments.go`, `tui/drawer.go`, `tui/drawer_git.go`, `preview/`).

---

## 1. Shared Security & Async Loading Invariants

- **Workspace confinement (`preview.ConfinedPath`):** Every file read, untracked diff read, editor launch, and external open validates `relPath` strictly under `cwd` using `os.OpenRoot`, `O_NOFOLLOW`, and per-component `Lstat`—rejecting absolute paths, `..` traversal, NUL bytes, symlinks (and dangling links), FIFOs, sockets, and devices.
- **Bounded async loading:**
  - Both `fileViewerState` and `diffReviewState` serialize background loads behind a capacity-1 semaphore (`loadSem`), cancel superseded loads via `loadCancel`, and ignore stale completions via monotonic `gen` checks on the single-writer UI loop.
  - Hard resource caps (`preview/file.go`, `preview/diff.go`): `MaxTextBytes = 256 KiB`, `MaxTextLines = 4000`, `MaxDiffBytes = 256 KiB`, `MaxDiffLines = 4000`, `DiffTimeout = 2s`, `gitStatusTimeout = 2s`, `MaxImageBytes = 10 MiB`, `MaxImageDim = 8192`, `MaxImagePixels = 16,777,216` (16 MP).
- **Control-character sanitization (`preview.SanitizeControlAndTabs`, `preview.ValidateRefPath`):** Strips ASCII `< 0x20` (except tab → 4 spaces), `0x7f`, and Unicode C1 `U+0080..U+009F`; `@` file/line references refuse any path containing control characters.
- **Single viewer slot:** Opening `FILE VIEWER` closes `DIFF VIEWER` and vice versa (`drawViewerSlot`); switching to a remote workspace or changing active CWD closes both viewers and clears cached state.

---

## 2. `FILE VIEWER` (`tui/viewer*.go`, `preview/`)

### 2.1 Content Kinds & Rendering Pipeline
- **Code & text (`KindCode`, `KindText`):** Syntax-highlighted via `chroma/v2` (`preview/highlight.go`) mapping token categories onto semantic `preview.Role` values, which `viewer_render.go` resolves to theme colors with `ensureContrast(..., minMutedContrast)` against the row background. Line-number gutter width is `digits(Lines) + 2`.
- **Markdown (`KindMarkdown`):** Rendered asynchronously via `charm.land/glamour/v2` (`DefaultRenderTimeout = 2s`, emoji enabled, zero outer margin, heading bars `▌ ┃ │ ┆ ┊`). Pre-checks reject pathological tables (`> 200` cols or `> 20,000` cells) with `ErrRenderTooComplex`. On timeout or complexity refusal, flips automatically to `sourceMode = true` and emits error toast `"Render timed out or too complex — showing source"`. Re-renders asynchronously in background if width or dark/light polarity changes.
- **HTML (`KindHTML`):** Converts HTML5 to GFM Markdown (`preview/html.go`), stripping `script`/`style`/`noscript`/`template`/`svg`/`canvas`, capping tables at `32` cols / `4096` cells, DOM depth at `256`, and output at `128 KiB`, then renders via Glamour with emoji **disabled**. SVG/canvas-heavy pages (`proseBytes < 80`) append a browser hint; pressing `b` opens in `terminal-browser` (when on `PATH`) in a new tab.
- **Binary & Directory (`KindBinary`, `KindDir`):** Renders summary metadata without a line-number gutter (`gutterWidth() == 0`).
- **Image (`KindImage` — PNG, JPEG, GIF, WebP):**
  - Scales proportionally to viewport pixel bounds (`targetImagePixels()`) and reserves 1 bottom caption row (`content.Summary`) when `inner.Dy() > 2`.
  - **Kitty host confirmed (`gfx.isConfirmed()`):** Uploads scaled PNG in 4096-byte base64 chunks (`a=t,t=d,f=100,q=2`), centers aspect-preserving `DirectPlacement` (`viewerPlaceSlotID = 1`, `Screen = 1`, `Z = 10`), and routes through `computePlacementDiff` so modals/toasts non-destructively occlude the preview.
  - **Non-Kitty fallback:** Renders a centered 24-bit truecolor upper half-block (`'▀'`) mosaic (`ImageData.RenderHalfBlock`).
  - **Cleanup invariant:** `clearKittyImage()` clears `hg.viewerPlace` and emits `AppendHostDeleteSeq` on viewer close, file switch, non-image draw, mobile panel switch away from `panelFileViewer`, empty viewer rect, or resize rehydration.

### 2.2 Header, Wrap, Line Selection & Actions
- **Header (`box.Min.Y + 1`):** Mobile prepends clickable `" ← Back "` (`contrastInk(pal.Focus)` on `pal.Focus`). Title shows filename (`pal.Focus` bold when focused, else `pal.Text`). Right pills: `Rendered`/`Source` (`v`), `Browser` (`b`), `Wrap` (`w`), `@Ref` (`@`), plus desktop zoom pill `" ⤢ "` (`" Z "` when `icon_style = "off"`, highlighted when `drawerZoomed`; toggled via `z` / `prefix+z` / `toggle_drawer_zoom`).
- **Wrap default (`effectiveWrap`):** `false` on desktop/tablet; `true` on mobile until explicitly toggled (`wrapSet = true`). Toggling wrap or source mode resets cursor, vertical scroll, selection, and horizontal scroll offset.
- **Line references (`@`) & selection (`V` / `Space` / mouse drag):** Highlights `[selAnchor .. cursor]` in `pal.SurfaceHi` and sends `@<relPath>`, `@<relPath>:L<n>`, or `@<relPath>:L<start>-L<end>` via `rt.vt.EncodePaste` (refusing on remote or stale CWD via `isRemoteOrStale()`).
- **Editor & external open (`e`, `Shift+O`):** `e` opens `$VISUAL`/`$EDITOR` at current source line in a new tab (closing viewer on mobile/tablet); `Shift+O` launches detached OS opener.

---

## 3. `DIFF VIEWER` (`tui/diff_*.go`, `preview/diff.go`)

### 3.1 Supported Diff Modes
- **Staged & unstaged tracked diffs (`runGitUnifiedDiff`):** Runs `git --literal-pathspecs --no-optional-locks -c core.fsmonitor=false -C <repoRoot> diff --no-ext-diff --no-textconv --no-color --unified=3 [--cached] -- [oldPath] <relPath>`. Toggles between `Staged` and `Unstaged` via `s` (showing informational toasts when a file is untracked, staged-only, or unstaged-only).
- **Untracked files (`code == "??"`):** Reads via `ConfinedPath` + `O_NOFOLLOW` (detecting binary NUL bytes and symlinks) and synthesizes a syntax-highlighted `@@ -0,0 +1,N @@` all-add diff.
- **Merge-conflict combined diffs (`UU` / `diff --cc` / `diff --combined`):** Recognizes `@@@ -a,b -c,d +new,cnt @@@` headers (`parseCombinedHunkHeader`) and 2-column prefix markers (`parseCombinedBodyLine`) without corrupting line numbers or hunk navigation.
- **Mixed line endings & binary headers:** Detects `GIT binary patch` / `Binary files ... differ`, marks lone trailing `\r` visibly as `␍`, and prepends `"Note: line ending difference (CRLF/CR)"` when deleted/added sides mix CRLF and LF.
- **Directory summaries (`isDir`):** Lists changed/untracked paths under the folder with `Shift+O` external-open hint.

### 3.2 Visual Layout, Responsive Pills & Navigation
- **Dual gutter (`formatDualGutter`):** `<oldLine> <newLine> <sep> ` where `<sep>` is `+` (green), `-` (red), or `│` (muted), with contrast-checked foregrounds (`>= 4.5:1` for `+`/`-` and diff code spans; `>= 3.2:1` for muted metadata).
- **Row tints (`rowBg`):** `GreenSubtle` (add, boosted to `mix(CanvasBg, Green, 0.24)` if `rgbDistance < 12`), `RedSubtle` (delete, boosted to `0.26` if `< 12`), `FocusSubtle` (hunk), `CursorRowBg` (cursor), `SurfaceHi` (selection). Active cursor over add/del blends `0.16` toward `pal.Focus`.
- **Responsive header pills (`pickFittingPills`):** Degrades cleanly across `pillFull` (`" Staged "`, `" Wrap "`, `" @Ref "`, `" +Comment "`, `" Send N "`, `" Clear "`) → `pillTight` (unpadded) → `pillCompact` (`" S "`/`" U "`, `" + "`, `" Send N "`, compact `" ← "` back pill) to preserve `>= 8` title columns.
- **Initial cursor landing (`firstDiffLandRow`):** Lands on the first `DiffAdd`/`DiffDel` line (falling back to first `DiffContext`, then row `0`) on fresh open; preserves cursor on `r` reload (`keepCursorOnLoad`). `[/]` jump between `DiffHunk` rows.

### 3.3 Multi-File `repoRoot`-Keyed Review Comments & Send Guardrails (`tui/diff_comments.go`)
- **Storage model (`diffCommentStore`):** Keyed by `byRepo[repoRoot][repoPath]`, retaining comments across file switches within the same repository (isolated per `repoRoot`) and tracking live comment counts on both file and directory rows in `CHANGES`.
- **Composer & draft retention (`c`, `d`):**
  - `c` opens a 1-row inline composer in the footer (`maxCommentRunes = 500`, newlines/tabs normalized to spaces, control chars stripped). Pressing `c` on a hunk header advances to the next commentable line in that hunk (`resolveCommentTargetRow`). Refuses when `lastRect.Dy() < 4` or entry is dir/binary/error.
  - Clicking away or switching panels calls `stopEditing()`, stashing non-empty drafts keyed by `(repoRoot, repoPath, staged, oldStart:oldEnd, newStart:newEnd)` for automatic restore on reopen; explicit `Esc` cancels and discards the draft.
  - Saved comments render inline as wrapped `FocusSubtle` cards (`◈ [L..] <body...>`, or `c [L..]` when `icon_style = "off"`) beneath their anchored `NewEnd` (or deleted `OldEnd`) line; `d` deletes at cursor.
- **Send guardrail (`canSendReviewComments` / `sendAllReviewComments`, key `S` or `" Send N "` pill):**
  1. Rejects when comment count is `0`.
  2. Rejects on remote workspaces (`machine != "" || d.remote`).
  3. **Stale-folder refusal:** Rejects when `!d.loaded || d.loading || d.inFlight || cwd != d.cwd` (triggering `d.maybeRefresh()` and showing `"Refreshing workspace status — try again"`).
  4. Rejects when active runtime is nil, terminal is not live, or stream is unavailable.
  5. **`?2004h` bracketed-paste guardrail:** Requires `rt.vt.BracketedPasteEnabled() == true`; otherwise refuses with error toast **`"Active pane does not support bracketed paste — focus an agent/editor pane"`** so multi-line review prompts are never injected raw into a bare shell.
  6. Validates every path with `ValidateRefPath`, formats a numbered Markdown prompt sorted by `(displayPath, startLine, ID)`, transmits via `rt.vt.EncodePaste(prompt)`, clears the repo's comment store, closes diff viewer on mobile/tablet, returns focus to `panelNone`, and shows a confirmation toast.

---

## 4. Wrap vs. Unwrapped Horizontal Scrollbar & Inline Search

- **Unwrapped horizontal & vertical scrollbars (`tui/viewer_hscroll.go`, `tui/vscroll.go`):**
  - **Horizontal:** Visible in both `FILE VIEWER` and `DIFF VIEWER` strictly when `canHScroll() && inner.Dy() >= 5 && maxWidth > viewWidth` (leaving `>= 3` body rows + `1` scrollbar row at `inner.Max.Y - 2` + `1` footer row at `inner.Max.Y - 1`).
  - **Vertical (`023`, `gh#38`):** Visible in both viewers on the rightmost column of the body (`uv.Rect(inner.Max.X - 1, inner.Min.Y, 1, bodyRows)`) strictly when `total > bodyRows && inner.Dx() >= 10 && bodyRows > 0` (omitted on image/binary/empty views). Uses shared `│` track + bold `┃` thumb (`>= 3.0:1` contrast on `CanvasBg`). `viewW`, `wrapW`, and `contentWrapWidth()` stay unchanged—the scrollbar occupies the blank right-margin column `inner.Max.X - 1` so wrapped Markdown never enters re-render loops and diff comment/`@ref` lines stay aligned. When both horizontal and vertical scrollbars are active, the horizontal bar shrinks to `[inner.Min.X + gutterW .. inner.Max.X - 1)` so the bottom-right corner never overlaps. Drag-selection binds strictly to `contentRect` (`inner.Dx() - 1`), scrollbar thumb drags/track clicks scroll without mutating `cursor` or selection, and wheel scrolling covers the full body including the scrollbar.
- Drawn across `[inner.Min.X + gutterW .. inner.Max.X)` (min 5 cols): `"◂"` + `"─"` track + bold `"━"` thumb (min 2 cols, 1 if `trackW <= 2`) + `"▸"`, all `>= 3.2:1` contrast.
- **Controls:** Click `◂`/`▸` (`±4` cols), click track outside thumb (`±max(4, viewWidth/2)`), drag thumb (grab-offset `sx - thumbStart`, no press jump), `HitMap.OnHWheel` across body+bar (`MouseWheelLeft`/`Right` and `Shift+WheelUp`/`Down`, `±4` cols), and keys `h`/`l`/`←`/`→` (`±4`, with `h`/`←` at col `0` stepping focus back to `FILES`/`CHANGES` or closing on mobile), `H`/`L`/`Shift+←`/`Shift+→` (half-view), `0`/`$`. Footer appends `" · col +N"` when `offset > 0`.

### 4.2 Inline `/` Search (`tui/viewer_search.go`, `tui/diff_search.go`)
- Anchored on the footer row (`inner.Max.Y - 1`) whenever `editing || query != ""`.
- Case-insensitive grapheme-accurate matching across styled spans (and comment card rows in `DIFF VIEWER`), highlighting the active match in bold `contrastInk(pal.Focus)` on `pal.Focus` and other matches in underlined `YellowSubtle`.
- `Enter` locks search; `n`/`N` cycle matches with horizontal auto-scroll (`ensureVisibleCols`); `Esc` while editing restores `(originRow, originScroll, originHOffset)`; `Esc` while locked (or clicking `" × "`) clears search.
- Rendered Markdown/HTML in `FILE VIEWER` refuses search with `"Press v for Source mode to search"`.

---

## 5. Consistency Eval Checklist

- [ ] `ConfinedPath` rejects symlinks, `..` traversal, absolute paths, and non-regular files for both viewers, untracked diffs, editor launches, and external opens.
- [ ] Kitty image preview cleans up `hg.viewerPlace` and emits host image delete on every close/switch/panel-change path.
- [ ] `DIFF VIEWER` parses staged, unstaged, untracked (`??`), and merge-conflict (`UU` / `diff --cc`) diffs with accurate dual gutter numbers.
- [ ] Review comments persist across file switches inside the same `repoRoot`, isolate across distinct `repoRoot`s, and preserve drafts on accidental click-away.
- [ ] `sendAllReviewComments` refuses remote workspaces, stale/in-flight CWDs, dead panes, and panes without `?2004h` bracketed paste.
- [ ] Unwrapped horizontal scrollbar appears iff `canHScroll() && inner.Dy() >= 5 && maxWidth > viewWidth`, and supports arrow click, track page, grab-offset thumb drag, `OnHWheel`, and `h/l/H/L/0/$`.
- [ ] Inline `/` search highlights active vs. secondary matches with `>= 4.5:1` / `>= 3.2:1` contrast, restores origin on `Esc` during editing, and auto-scrolls horizontally to off-screen matches.

---

## 6. Observed Drift (For Follow-Up)

1. ~~**Inverted mouse-wheel vertical direction in `DIFF VIEWER`:**~~ *(Resolved in Issue #19 — `tui/diff_render.go` `registerDiffBodyMouse` now subtracts `wheelScrollDelta(delta, max(1, d.lastVisible))`, matching `FILE VIEWER`.)*
2. ~~**`diffReviewState.sendLineRef` bypasses stale/remote and bracketed-paste guards:**~~ *(Resolved in Issue #19 — `tui/diff_review.go` `sendLineRef` now shares `drawerState.canPasteToActivePane`, calls `maybeAdvanceSeen`, and encodes via `rt.vt.EncodePaste`. `tui/viewer.go` `sendTextToActivePane` now checks `drawerState.activeLiveRuntime()` (live terminal + non-nil stream) before `maybeAdvanceSeen`, sending, or showing `"Sent"`; single-line `FILE VIEWER`/`FILES` `@ref` intentionally does NOT require `?2004h` because `ValidateRefPath` rejects control/newline bytes and single-line refs remain safe in plain shells as well as agents, whereas `DIFF VIEWER` `sendLineRef` and `sendAllReviewComments` require `?2004h`.)*
3. **Missing short-viewport guard on `diffReviewState.beginSearch`:** `tui/viewer_search.go:70` checks `lastRect.Dy() < 4 || lastRect.Dx() < 8` before entering search editing, whereas `tui/diff_search.go:15` enters `s.editing = true` unconditionally and relies on `drawBody` silently clearing `s.editing` on the next frame when `!showFooter`.
4. **Clear button padding mismatch:** Viewer/diff search footers render `" × "` (`modalClearLabel`, 3 cols), while `FILES`/`CHANGES` filter bars render `" ×"` (2 cols).
