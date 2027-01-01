# Plan `020`: Live Refresh & Performance for `FILES` and `CHANGES` Drawer (`gh#9`)

## Objective

Implement `specs/020-drawer-live-refresh/spec.md` so `FILES` and `CHANGES` stay live with prompt periodic + event-driven refreshes, lower `git` subprocess overhead, zero scroll jump / flicker, and zero idle CPU when hidden or blurred.

## Guardrails

- **0** new fields/methods on `tui.App` (`60/60m`), `outerCompositor` (`65/65m`), `panelState` (`65/65m`), and `coreSync` (`29/29f`, `65/65m`).
- Put new state/methods on `drawerState` (`21/29f`, `47/65m`) and `timerBank` (`14/29f`, `10/65m`).
- Preserve `drawerState.maybeRefresh()` no-op semantics when `cwd == d.cwd && (d.inFlight || d.loaded)` (`TestDrawerNoThrashOnEmptyDir`).
- Keep `tui/drawer.go` (`610` LOC) and `tui/drawer_git.go` (`194` LOC) well under `800` LOC with `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`.

## File Plan

- `tui/app.go`:
  - Add constants `drawerPollInterval = 2 * time.Second`, `drawerFastDebounce = 250 * time.Millisecond`, `drawerMaxBackoff = 15 * time.Second`.
  - Handle `<-tc.drawerPoll` and `<-tc.drawerRefresh` cases in `App.stepLoop` (calling `a.panels.drawer.pollRefresh(false)` / `a.panels.drawer.pollRefresh(true)`).
- `tui/timers.go`:
  - Add `drawerPoll` and `drawerRefresh` channels to `timerChans`.
  - Add `drawerPollTick *time.Ticker`, `drawerPollOn bool`, `drawerRefreshTimer *time.Timer`, `drawerRefreshArmed bool` to `timerBank`.
  - Add `syncDrawerPoll(want bool)`, `armDrawerRefresh(delay time.Duration)`, `cancelDrawerRefresh()` and clean up in `stopAll()`.
- `tui/lifecycle.go`:
  - In `syncTimers()`: call `a.timers.syncDrawerPoll(a.panels.drawer.shouldAutoRefresh())`.
- `tui/drawer_git.go`:
  - Add `readDrawerGitStatusWithCache(ctx context.Context, cwd, cachedRoot, cachedPrefix string) drawerGitSnapshot`:
    - Reuses `(cachedRoot, cachedPrefix)` when `cachedRoot != ""` and `os.Stat(filepath.Join(cachedRoot, ".git")) == nil`.
    - Falls back to single `git rev-parse --show-toplevel --show-prefix` call when uncached or invalidated.
  - Keep `readDrawerGitStatus(ctx, cwd)` delegating to `readDrawerGitStatusWithCache(ctx, cwd, "", "")`.
- `tui/drawer.go`:
  - Add `lastRefreshAt time.Time`, `nextPollAllowed time.Time`, `lastTimedOut bool` to `drawerState`.
  - Add `(d *drawerState) shouldAutoRefresh() bool`, `(d *drawerState) scheduleAutoRefresh()`, and `(d *drawerState) pollRefresh(fast bool)`.
  - Update `startRefresh(cwd)` to keep `d.loading = !sameCwd || !d.loaded`, pass cached `(d.repoRoot, d.gitPrefix)` into `readDrawerGitStatusWithCache`, measure wall duration, and record `dur` on `drawerFullSnapshot`.
  - Update `applyFullSnapshot`:
    - Record `d.lastRefreshAt`, adaptive `d.nextPollAllowed`, and `d.lastTimedOut`.
    - Compare incoming files/git snapshot against current state (`slices.Equal`); when unchanged and `!d.diff.pendingStatusReload`, return without marking frame dirty or touching `syncNext`.
    - When changed on background refresh, only set `syncNext = true` if cursor moved/clamped.
  - On `FILES` / `CHANGES` unfold click (in `tui/drawer.go` & `tui/changes_tree.go`) and keyboard unfold (`tui/panel_nav.go`), call `d.scheduleAutoRefresh()` when unfolding (`!*folded`).
- `tui/input.go` & `tui/notify.go`:
  - On `uv.FocusEvent` (`tui/input.go` focus handler): call `a.panels.drawer.scheduleAutoRefresh()` and sync drawer poll timer.
  - On agent alert transition (`checkAgentTransition` in `tui/notify.go` when `level != ""`): call `a.panels.drawer.scheduleAutoRefresh()`.
- `tui/drawer_refresh_test.go` *(new)*:
  - Test `shouldAutoRefresh()` gate across desktop open/closed/both-folded/blurred/remote and mobile `panelFiles`/`panelChanges`/`panelNone`.
  - Test `syncDrawerPoll` turns ticker ON/OFF cleanly (zero idle ticker when hidden/blurred/folded/remote).
  - Test live file creation/deletion and git status modification picked up by `pollRefresh` and debounced `FocusEvent` / agent-done triggers.
  - Test unchanged background poll does NOT mark `frameDirty`, does NOT flicker `loading` on empty dir, and preserves manual wheel scroll offset.
  - Test `readDrawerGitStatusWithCache` reuses valid `repoRoot`/`gitPrefix`, recovers when `.git` is removed or newly initialized, and single `rev-parse --show-toplevel --show-prefix` works both at repo root and in a subdirectory.
  - Test adaptive backoff calculation (fast repo → `2s`, slow `1s` repo → `4s`, timed-out repo → `15s`, capped at `15s`) and `inFlight` overlap suppression.
- `specs/tui/sidebar.md` & `specs/README.md`:
  - Document automatic refresh cadence, triggers, and zero-idle-CPU gate.

## Verification

- `mise exec -- task build && mise exec -- task check`
