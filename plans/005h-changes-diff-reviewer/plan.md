# Plan: `005h` — `CHANGES` Diff Reviewer & Multi-File Review Comments

## Objective

Extend `ship2`'s `CHANGES` drawer panel into an in-app diff reviewer and multi-file code review workflow across Desktop (`>= 110` cols), Tablet (`80..109` cols), and Mobile (`< 80` cols or `layout_mode="mobile"`), reusing `005g`'s responsive master-detail geometry and `005g2`'s inline `/` search/filter patterns.

---

## 1. Architecture & Guardrail Budget

- **`tui.App` is at `60/60` counted methods** — add **0 fields, 0 methods, and 0 free functions taking `*App`/`App`**.
- **`tui.fileViewerState` is at `28/29` fields and `tui/viewer.go` at `794/800` LOC** — keep `fileViewerState` untouched except for mutual exclusion (`diff.close()` when opening a file in `FILES`, and `viewer.close()` when opening a diff in `CHANGES`).
- **`tui/panel_nav.go` is at `800/800` LOC** — delegate `CHANGES` and `DIFF` panel key dispatch to `drawer.diff` methods in fresh files (net reduction in `panel_nav.go`).
- Add one new `panelID`: `panelDiffViewer` (`panelName = "DIFF"`), and one collaborator field `diff diffReviewState` on `drawerState` (`20/29` fields). Keep `diffReviewState <= 29` fields / `<= 65` methods (putting transient cache/search/comment sub-state on a `diffCache` / `diffCommentStore` struct pointer if needed).
- Every `.go` file must stay `<= 800` LOC; zero new external dependencies (`preview/` already has `chroma/v2` + stdlib).

### File Layout
- `preview/diff.go` — Pure, UI-free unified diff reader/parser, untracked `+` diff synthesizer, dual old/new line numbers, syntax-highlighted diff lines, hunk index, binary/symlink/truncation/timeout guards.
- `preview/diff_test.go` — Unit tests + real temp git repo tests (unstaged, staged, both `MM`, unborn `HEAD` staged `A`, rename `R`, deleted `D`, untracked file, untracked symlink refusal, binary file, truncation, timeout, control-char stripping).
- `tui/changes_tree.go` — Collapsible uncommitted files & folders tree for `CHANGES`, `filteredChangeRows()`, `CHANGES` panel rendering with comment count badges and `[Send N]`/`[Clear]` header actions, and `CHANGES` key/mouse navigation.
- `tui/diff_review.go` — `diffReviewState` lifecycle (open/preview/close, single-flight 1-slot semaphore + cancel + gen guard), `[Unstaged | Staged]` toggle (`s`), `]`/`[` hunk jumps, wrap (`w`), `/` in-diff search, visual selection (`V`/`Space`/drag), `@` exact new-file line ref, `e` editor (`+newLine`), `Shift+O` external opener, `r` refresh.
- `tui/diff_render.go` — Diff viewer box, responsive header (`[← Back]` on mobile, `[Unstaged | Staged]`, `[Wrap]`, `[@Ref]`, `[+Comment]`, `[Send N]`, `[Clear]`), dual old/new line gutter, `GreenSubtle`/`RedSubtle` diff line backgrounds with `ensureContrast >= 4.5`, hunk bands, inline comment cards, composer bar & search footer.
- `tui/diff_comments.go` — Multi-file `diffCommentStore` (`map[string][]diffReviewComment`), inline comment composer (`c` add/edit, `d` delete, `Enter` save, `Esc` cancel, `Ctrl+U` clear, sanitized paste capped at 500 runes), deterministic multi-file prompt formatter, single-go `Shift+S` / `[Send N]` delivery via `EncodePaste` to active pane, `[Clear]` action.
- `tui/diff_review_test.go` & `tui/diff_comments_test.go` — Unit & real isolated git repo tests covering Desktop/Tablet/Mobile layout, uncommitted folders, diff rendering, contrast across 43 themes, `/` search, multi-file comment authoring/editing/deletion/persistence/single-go send, and security confinement.

---

## 2. Uncommitted Files & Folders in `CHANGES`

1. **Git status & repo root (`tui/drawer_git.go`):**
   - Run `git --no-optional-locks -c core.fsmonitor=false -C <cwd> status --porcelain=v1 -b -z -uall` (caps: `maxGitStatusBytes = 128 << 10`, `maxDrawerChanges = 200`, `gitStatusTimeout = 2s`, `WaitDelay = 200ms`) so every non-ignored uncommitted file inside new untracked folders is discovered while natively respecting `.gitignore`.
   - Record `repoRoot` (`git rev-parse --show-toplevel`) alongside `prefix` (`git rev-parse --show-prefix`).
   - Enrich `drawerChangeEntry` with exact 2-byte `xy` (`line[:2]`), `code` (`strings.TrimSpace(xy)`), `path`, `oldPath` (for `R`/`C` records), `hasStaged` (`xy[0] != ' ' && xy[0] != '?'`), and `hasUnstaged` (`xy[1] != ' '`).
2. **Collapsible Folder & File Tree (`tui/changes_tree.go`):**
   - Root-level files (`!strings.Contains(path, "/")`) stay at `depth: 0` with no synthetic folder row (preserving simple flat-list ergonomics and existing root-path tests).
   - Nested files (`dir/a.go`, `dir/sub/b.go`) synthesize collapsible parent folder rows (`isDir: true`, expanded by default, collapse state stored in `diff.changesCollapsed[dirPath]`), sorted directories-first then alphabetically at each level, indented `+2` cols per depth.
   - Folder rows show `▾`/`▸` chevron, status badge (`??` in green when all descendants are untracked), folder name, `(N)` file count, and aggregated comment badge (`◈ C` / `c:C`) when descendants have comments.
   - When `/` filter is active on `CHANGES`, `filteredChangeRows()` matches file entries by full `path` (case-insensitive) so uncommitted files inside collapsed folders are still discoverable immediately.
3. **`CHANGES` Interactions:**
   - **Folder row:** `Enter` / click toggles collapse/expand and live-previews a directory summary (changed/untracked file list & count + `Shift+O` hint) if diff viewer is open; `l`/`Right` expands or steps into first child; `h`/`Left` collapses or steps to parent folder (folding `CHANGES` on desktop only at depth 0, never on mobile); `Shift+O` opens folder in OS file explorer (`ConfinedPath(repoRoot, dirPath, true)`).
   - **File row:** `Enter` / `l` / `Right` / click opens the file in the Diff Viewer (`focusViewer = true` on `Enter`/`l`/mobile click); `j`/`k`/`Down`/`Up`/`g`/`G` live-previews in RHS diff viewer when already open; `f` reveals the file in `FILES` (preserving existing reveal behavior); `@` sends `@<relPath> `; `e` opens in terminal editor (new tab, focus `panelNone`); `Shift+O` opens with OS file handler; `Shift+S` sends all collected multi-file comments; `r` refreshes git status & reloads open diff; `/` filters list.

---

## 3. Diff Engine (`preview/diff.go`) & Viewer (`tui/diff_review.go`, `tui/diff_render.go`)

1. **Diff Loading (`preview.ReadGitDiff`):**
   - `git --no-optional-locks -c core.fsmonitor=false -C <repoRoot> diff --no-ext-diff --no-textconv --no-color --unified=3 [--cached] [-- <oldPath> <relPath> | -- <relPath>]` with `2s` timeout, `WaitDelay: 200ms`, `MaxDiffBytes = 256 << 10`, `MaxDiffLines = 4000`.
   - **Untracked files (`??`):** validate strictly via `preview.ConfinedPath(repoRoot, relPath, false)` (`os.OpenRoot` + per-segment `Lstat`, rejecting symlinks/FIFOs/devices/sockets/traversal). Symlinks report a safe non-followed notice (`Symlink (not followed)`). Binary files (NUL byte scan) report a clean binary notice. Text files synthesize a single unified hunk (`@@ -0,0 +1,N @@`) of `+` lines with chroma syntax highlighting.
   - **Deleted files (`D`):** render `HEAD` `-` diff cleanly; `e` and `Shift+O` refuse with a clear toast (`Cannot open deleted file`).
   - **Binary diffs:** detect `Binary files ... differ`, `GIT binary patch`, or NUL bytes and render a clean binary summary.
   - **Sanitization:** strip ASCII/C1 control characters (and expand tabs) on every diff line before rendering or referencing.
2. **Staged / Unstaged Modes (`s` / `[Unstaged | Staged]` pill):**
   - Files with unstaged changes default to **Unstaged**; files with ONLY staged changes (`M `, `A `, `D `, `R `) automatically default to **Staged** (including unborn `HEAD` repos).
   - Files with both (`MM`, `AM`, `MD`) show the clickable `[Unstaged | Staged]` pill and toggle via `s`. Pressing `s` on single-side files shows a clear toast.
3. **Rendering & Navigation:**
   - Reuses `computeLayoutWithViewer` (`viewerOpen = d.viewer.open || d.diff.open`) across Desktop (`>= 140` / `110..139`), Tablet (`80..109`), and Mobile (`< 80` with `[← Back]` returning to `panelChanges`).
   - Dual old/new line-number gutter (`old new │`), blank on hunk headers, wrapped continuations, and inline comment cards.
   - `GreenSubtle` (`+`) and `RedSubtle` (`-`) backgrounds with chroma spans checked via `ensureContrast(..., 4.5)` so all 43 themes remain crisp and readable.
   - `]` / `[` jump to next / previous hunk header (`@@ ... @@`).
   - `w` toggles soft wrap (default ON on mobile); wrapped continuations preserve `OldLine` and `NewLine` metadata so `@`, `e`, and `c` target exact source lines.
   - `/` opens in-diff search (`n`/`N`, `Esc` restores origin row/scroll, clickable `×`, grapheme-safe O(visibleCols) highlight, `UnderlineSingle` on non-active matches, active contrast `>= 4.5`, allowed while `loading == true` even when `lastRect` is empty).
   - `@`: sends exact new-file line(s) `@<displayPath>:L<start>[-L<end>] ` (using workspace-relative path when inside `gitPrefix`, falling back to plain `@<displayPath> ` on deleted-only lines — never `:L0`, and validating `ValidateRefPath`).
   - `e`: opens file at exact `NewLine` (or nearest hunk `NewLine`) in new `ship2` tab via `RunTerminal` and moves focus to `panelNone`.
   - `Shift+O`: detached OS opener (`Setsid: true`, `ConfinedPath`).
   - `Tab` / `Shift+Tab`: cycles between `CHANGES` and `DIFF` (and other visible panels).
   - Single-flight async loading (`loadSem` capacity 1 + `loadCancel` + `gen` guard).

---

## 4. Multi-File Review Comment Collector (`tui/diff_comments.go`)

1. **Data Model & Persistence:**
   - `diffReviewComment`: `ID`, `RepoPath`, `DisplayPath`, `Staged`, `OldStart`, `OldEnd`, `NewStart`, `NewEnd`, `LineKind`, `Excerpt` (sanitized 1-line diff snippet), `Body` (sanitized, max `500` runes).
   - Persists in `diffCommentStore` keyed by `repoRoot` (`map[repoRoot]map[repoPath][]diffReviewComment`) across file switches, same-`cwd` git refreshes, subfolder `cd`, and temporary pane/tab/remote switches; cleared only on successful `[Send N]` for that `repoRoot` or explicit `[Clear]`.
2. **Authoring (`c` / `[+Comment]`, `d` delete):**
   - On any diff line or visual selection (`V`/`Space`/drag), `c` (or clicking `[+Comment]`) opens an inline composer at the bottom of the diff viewer (`Comment L42-L48: <text>▏  [Enter save · Esc cancel]`).
   - Pressing `c` on a line/card with an existing comment pre-fills that comment for editing; `d` deletes the comment on the cursor line/card.
   - While composer is active, `panelState.isInlineFilterEditing()` returns `true` so all keys and pastes route exclusively to the composer (`Backspace`, `Ctrl+U`, printable runes, sanitized paste capped at `500` runes, `Enter` save, `Esc` cancel). Focus changes stop editing via `reconcileInlineEditing()`.
3. **Inline Display & Badges:**
   - Comments render inline immediately beneath their target diff line (`◈ [L42-L48] <body...>`), wrapped to viewer width, clickable to select/edit.
   - `CHANGES` list shows per-file and per-folder comment badges (`◈ N`, Nerd icon, or `c:N` when `icon_style="off"`).
   - Both `CHANGES` and `DIFF` headers show clickable **`[Send N]`** (`Shift+S`) and **`[Clear]`** pills whenever total comments `> 0`.
4. **Single-Go Send (`Shift+S` / `[Send N]`):**
   - Refuses cleanly (keeping comments intact) if `total == 0`, no active terminal pane exists, or any path fails `ValidateRefPath`.
   - Formats all comments deterministically (sorted by path, then line start, then ID):
     ```text
     Review comments (N):

     1. @<displayPath>:L<start>[-L<end>][ (staged)]
        > <excerpt>
        <body>
     ```
     (For deleted-only comments where `NewStart == 0 && OldStart > 0`: `@<displayPath> (deleted L<oldStart>[-L<oldEnd>])` — never `:L0`.)
   - Delivers in a single `rt.sendInput(rt.vt.EncodePaste([]byte(prompt)))`, clears the comment store, moves focus to `panelNone` (closing mobile/tablet viewer so the chat pane is immediately ready), and shows toast `Sent N review comments to <pane>`.

---

## 5. Verification Gates

- Sync `specs/005-tui-shell/spec.md` with `005h` behaviors, keys, `git status -uall`, `git diff`, and multi-file review comment workflow.
- Run `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (must pass `LGTM` before committing).
