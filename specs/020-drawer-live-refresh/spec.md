# Spec `020`: Live Refresh & Performance for `FILES` and `CHANGES` Drawer (`gh#9`)

> **Status:** Proposed  
> **GitHub Issue:** [`jmmaranan/ship#9`](https://github.com/jmmaranan/ship/issues/9)

---

## 1. Problem Statement

Today `drawerState.maybeRefresh()` returns immediately whenever `cwd == d.cwd && (d.inFlight || d.loaded)`. Once the initial snapshot arrives for a workspace directory, neither `FILES` nor `CHANGES` updates automatically when files are edited, created, deleted, staged, or committed by an agent or external editor—the user must manually press `r`, change directories, or close and reopen the drawer. Additionally, every full refresh forks **three** sequential `git` subprocesses (`git status`, `git rev-parse --show-toplevel`, `git rev-parse --show-prefix`) and unconditionally re-syncs scrollbars and marks frames dirty even when nothing changed.

---

## 2. Goals & Non-Goals

### Goals
1. **Prompt live updates** in `FILES` and `CHANGES` via low-overhead periodic polling while visible + fast debounced event-driven triggers (window focus regain, agent status/turn completion, drawer unfold).
2. **Zero idle CPU** when the drawer is hidden, both boxes are folded, the workspace is remote, or the outer terminal window is blurred (`!outerFocused`).
3. **Lower per-refresh cost** by eliminating redundant `git rev-parse` subprocesses on steady-state refreshes for the same `cwd` (1 `git status` call instead of 3).
4. **Zero UI churn / scroll jump** when a background poll produces an identical snapshot (no frame dirtying, no `"loading…"` flicker on empty directories, no yanking manual wheel scroll position).
5. **Adaptive backoff** on slow or huge repositories so a slow/timed-out `git status` never starves the system.

### Non-Goals
- Adding third-party filesystem watcher dependencies (`fsnotify`) or recursive inotify watches that exhaust Linux `max_user_watches` on large monorepos.
- Live polling of remote workspaces (`d.remote == true` remains disabled).
- Auto-reloading an open `FILE VIEWER` or `DIFF VIEWER` mid-scroll in a way that discards cursor/line selection or unsent diff review comments (open diff review continues using explicit `r` / `pendingStatusReload`).

---

## 3. Detailed Design

### 3.1 Visibility & Zero-Idle-CPU Gate (`drawerState.shouldAutoRefresh`)
`drawerState.shouldAutoRefresh() bool` returns `true` **only** when ALL hold:
1. `a.comp.outerFocused == true` (pause polling when user switches away from the terminal window).
2. Local workspace with non-empty `cwd` (`!d.remote && d.cwd != ""`).
3. At least one drawer panel is visibly rendered and showing live file/git lists:
   - **Desktop / Tablet (`!a.isMobile()`):** `a.panels.drawerOpen && (!a.panels.filesFolded || !a.panels.changesFolded)` and the drawer is actually rendered (`a.isDrawerRendered()` / non-empty drawer area, skipping tiny heights like `5` rows).
   - **Mobile (`a.isMobile()`):** `a.panels.focus == panelFiles || a.panels.focus == panelChanges` (with non-empty mobile panel area).

Whenever `shouldAutoRefresh()` is `false`, `a.timers.syncDrawerPoll(false)` stops the ticker completely (identical to `syncSpinner`), guaranteeing **0 wakeups and 0 subprocesses** while idle/hidden/blurred.

### 3.2 Polling Cadence & Adaptive Backoff (`tui/timers.go`, `tui/drawer.go`)
- **Base poll interval:** `drawerPollInterval = 2 * time.Second` (checked on `timerBank.drawerPollTick` inside `App.stepLoop`).
- **Overlap guard:** If `d.inFlight` is `true`, a poll tick is a no-op (never runs concurrent `git status` calls for the same drawer).
- **Adaptive backoff for slow repos:** Track refresh timing and backoff on `drawerState`:
  - After each background refresh completes, compute `backoff := min(drawerMaxBackoff, 4*dur)` (`drawerMaxBackoff = 15 * time.Second`).
  - Only set `d.nextPollAllowed = now.Add(backoff)` when `backoff > drawerPollInterval` (so fast repos hit every `2s` tick rather than skipping every second tick into `4s` intervals).
  - If `gitSnap.errMsg == "(git status timed out)"`, set `d.nextPollAllowed = now.Add(drawerMaxBackoff)` (`15s`).
  - On poll tick, skip if `!d.nextPollAllowed.IsZero() && time.Now().Before(d.nextPollAllowed)`.
- **Pending trigger coalescing:** If an event-driven trigger (`scheduleAutoRefresh`) arrives while `d.inFlight` is true, record a pending flag and arm the `250ms` refresh timer as soon as the in-flight refresh lands (respecting timeout backoff) so mid-poll agent completions are never dropped.
- **Non-blocking `Send` and `Reveal in FILES`:**
  - Track whether the in-flight refresh is automatic (`autoInFlight`). `canPasteToActivePane` (`diff_comments.go`) only refuses when an explicit/non-automatic refresh is in flight (`d.inFlight && !d.autoInFlight`), so background polls never block sending review comments.
  - Automatic refreshes read `d.filesGen` without incrementing it, so an in-flight `refreshFilesReveal` or directory expand is never discarded by a concurrent background poll.
- **`maybeRefresh()` contract preserved:** Existing `maybeRefresh()` behavior (`cwd == d.cwd && ((d.inFlight && !d.autoInFlight) || d.loaded)` is a no-op) keeps rapid render frames and `TestDrawerNoThrashOnEmptyDir` unchanged, while allowing an explicit manual refresh (`r`, which clears `d.loaded`) to supersede an in-flight automatic background poll (dropping the stale poll's result via `d.gen`). A second manual `r` still joins the first manual refresh. Automatic ticks call a dedicated `d.pollRefresh()` entry point.

### 3.3 Event-Driven Fast Triggers (Debounced)
In addition to the `2s` poll ticker, arm a one-shot debounced refresh timer (`drawerFastDebounce = 250 * time.Millisecond` on `timerBank`) when `d.shouldAutoRefresh()` is `true`:
1. **Outer terminal regains focus (`uv.FocusEvent`):** User saved edits in an external editor and returned to **ship** → if `d.shouldAutoRefresh()`, schedule debounced refresh (`250ms`).
2. **Agent status/turn completion (`checkAgentTransition` on `triageDone`, `triageBlocked`, or `triageError`):** An agent likely just created/modified files → if `d.shouldAutoRefresh()`, schedule debounced refresh (`250ms`) so edits appear promptly without waiting up to 2 seconds.
3. **Unfolding `FILES` or `CHANGES` (`filesFolded` / `changesFolded` transitioning `true -> false`):** Schedule debounced refresh (`250ms`) so edits made while folded appear promptly.

Multiple triggers within `250ms` coalesce into a single refresh. Event-driven triggers bypass `drawerPollInterval` (still respecting `d.inFlight` and slow-repo backoff if the previous `git status` timed out).

### 3.4 Eliminating Redundant Subprocesses (`tui/drawer_git.go`)
- Today `readDrawerGitStatus` runs 3 sequential `git` commands on every refresh (`status`, `rev-parse --show-toplevel`, `rev-parse --show-prefix`).
- Introduce cached repo metadata parameters (`cachedRoot, cachedPrefix string`) into `readDrawerGitStatusWithCache(ctx, cwd, cachedRoot, cachedPrefix)`:
  - Always run `git --no-optional-locks -c core.fsmonitor=false -C <cwd> status --porcelain=v1 -b -z -uall`.
  - If `git status` times out during an **automatic** refresh on the **same `cwd`** (`auto && sameCwd && gitSnap.errMsg == "(git status timed out)"`), preserve the last good `branch`, `repoRoot`, `gitPrefix`, and `changes` (applying only the `15s` backoff) so transient slowdowns never wipe `CHANGES` or hide saved diff comments. On other git errors (e.g., `(not a git repository)` or `(git unavailable)`) or manual/initial refreshes, clear `repoRoot` / `prefix` and surface `gitSnap.errMsg`.
  - Reuse `(cachedRoot, cachedPrefix)` ONLY on automatic refreshes when `cachedRoot != ""`, `os.Stat(filepath.Join(cachedRoot, ".git")) == nil`, AND no closer `.git` exists in any directory from `cwd` walking up to (but not including) `cachedRoot` (preventing nested `git init` from sticking to an outer repo root). Manual refreshes (`r` / `maybeRefresh`) always bypass the cache and re-run `git rev-parse --show-toplevel --show-prefix`.
  - Keep existing `readDrawerGitStatus(ctx, cwd)` wrapper calling `readDrawerGitStatusWithCache(ctx, cwd, "", "")` for full backward compatibility with tests.

### 3.5 Flicker-Free & Scroll-Safe Snapshot Diffing (`tui/drawer.go`)
- **No `"loading…"` flicker on background refreshes:** In `startRefresh`, only set `d.loading = !sameCwd || !d.loaded`. Subsequent background polls set `d.inFlight = true` while keeping `d.loading = false`, so empty directories never flash `"loading…"`.
- **Snapshot equality short-circuit in `applyFullSnapshot`:**
  - Compare incoming `files`/`fileErr` against current `d.files`/`d.fileErr` (`slices.Equal`), and incoming `branch`/`repoRoot`/`gitPrefix`/`changes`/`gitErr` against current state (`slices.Equal`).
  - If **nothing changed** (and `!d.diff.pendingStatusReload`): update timing/backoff bookkeeping and return **without** calling `a.loop.markFrameDirty()` and **without** setting `filesScroll.syncNext` or `changesScroll.syncNext`.
  - When `files` or `changes` **did** change during an automatic background refresh: only set `syncNext = true` if the panel's cursor was already within the visible scroll window before the update, so a user wheel-scrolling elsewhere in a long list is never yanked back when a file is inserted above the cursor.

### 3.6 Architecture & AST Constraints
- `tui.App` (`60/60m`), `outerCompositor` (`65/65m`), `panelState` (`65/65m`), and `coreSync` (`29/29f`, `65/65m`) are at AST cap: add **0** fields/methods to all four.
- Place all new state and methods on:
  - `tui.drawerState` (`21/29f`, `47/65m` → `+3f`, `+3–4m`, well under caps)
  - `tui.timerBank` (`14/29f`, `10/65m` → `+4f`, `+2–3m`, well under caps)
  - `tui.timerChans` (`+2` channels: `drawerPoll`, `drawerRefresh`)

---

## 4. Acceptance Criteria

1. With `FILES`/`CHANGES` open and focused, creating/modifying/deleting a file or staging a git change appears automatically within `<= 2.5s` without pressing `r`.
2. Regaining window focus (`uv.FocusEvent`) or an agent finishing a turn (`done`/`blocked`/`error`) updates visible `FILES`/`CHANGES` within `~250–500ms` (debounced).
3. Unfolding a folded `FILES` or `CHANGES` box triggers a prompt refresh when stale.
4. Zero idle CPU: when drawer is closed, both boxes are folded, workspace is remote, or outer window is blurred (`uv.BlurEvent`), `timers.drawerPollOn` is `false` and `drawerPollTick == nil`.
5. Unchanged background polls emit zero frame redraws (`frameDirty` remains `false`), do not flicker `"loading…"` on empty dirs, and do not disturb manual wheel scroll offsets.
6. Steady-state same-`cwd` git refreshes reuse validated `repoRoot`/`gitPrefix` (1 `git` command instead of 3), while re-initializing or removing `.git` recovers cleanly.
7. Slow/timed-out git refreshes apply adaptive backoff up to `15s` and never overlap (`d.inFlight` guard).
8. Existing `TestDrawerNoThrashOnEmptyDir` and all `tui` / `preview` tests pass with `-race`.
