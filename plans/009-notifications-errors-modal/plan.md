# Plan: `009` — JSONL Activity Log, OS Notification Twintail & Tabbed Notifications / Errors Modal (`#18`)

## Objective

Implement `specs/009-notifications-errors-modal/spec.md` (GitHub issue `jmmaranan/ship#18`):
1. Build a bounded, private (`0600`), non-blocking per-session JSONL store (`tui/activity_log.go`) wired from `cmd/ship/main.go` (`$XDG_STATE_HOME/ship/activity-<hash>.jsonl`, in-memory when empty in tests).
2. Capture live post-bootstrap agent transitions (`blocked`, `error`, `working → done`), explicit `ship toast` messages, and structured runtime errors (with `op`, `err_kind`, `hint`, `detail`), always recording locally regardless of OS notification state.
3. Twintail recorded notifications to host/OS notifications (`tui/notify.go`): `notifications` (`auto` / `osc` / `desktop` / `off`) + `bell_on_alert` (`bool`) in `config.go`, `toml/config.go`, and `Settings`, emitting sanitized single-writer `OSC 9` / `OSC 99` / `OSC 777` (with tmux passthrough) or async `notify-send` / `osascript`, with focus suppression for active-pane alerts while keeping runtime errors in-app.
4. Build the `[ Notifications ] [ Errors ]` tabbed modal (`tui/modal_activity.go`) strictly conforming to `specs/tui/modal.md` and `specs/tui/tabs.md`, wired to `open_notifications` (`prefix+shift+o`) and `open_errors` (`prefix+shift+e`).

---

## Guardrails (STRICT)

1. **`tui.App` AST cap (`60/60` counted methods):** Add only `activity *activityLog` field (`14/29` fields), **0 methods**, and **0 free functions taking `App`/`*App`**. Put log methods on `*activityLog`, host notification emission on `*outerCompositor`, modal open/toggle on `*inputState`, and transition detection on `*coreSync`.
2. **Inward DAG (`task layout:check`):** Zero new packages; `config.go` stdlib-only; `tui/` imports only allowed packages; `cmd/ship/main.go` resolves the state-dir JSONL path via `control.NormalizeKey`.
3. **File LOC & complexity caps:** Every `.go` file `<= 800` LOC (split `modal_activity.go` and `modal_activity_render.go` if approaching 600 LOC); `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`; `gosec`/`bidichk`/`govulncheck` 0 issues.
4. **Non-blocking I/O & test isolation:** Disk writes and desktop `notify-send`/`osascript` run off `App.Run` (`spawnBG` / serialized writer flushed on teardown); when `Options.ActivityLogPath == ""`, zero files are created; when `Options.Backend != nil` (test harness), desktop subprocesses never run unless an explicit test hook is supplied.
5. **Contrast & responsiveness:** `>= 4.5:1` primary/active tab/selected row/badges, `>= 3.0:1` muted/timestamps/breadcrumbs/scrollbars across all 13 themes; panic-free on `40x5` and `60x6` viewports.

---

## File Plan

- `config.go` — Add `Notifications string` (default `"auto"`) and `BellOnAlert bool` (default `false`) to `Config` / `DefaultConfig()`.
- `toml/config.go` & `toml/toml_test.go` — Decode, validate (`auto | osc | desktop | off`, trimmed/lowercased, invalid -> `ErrInvalid`), and encode `notifications` and `bell_on_alert` with round-trip tests.
- `tui/modal_settings.go` — Add `setNotifications` (`auto / osc / desktop / off`) and `setBellOnAlert` (`on / off`) rows in `hubSettingsTab`.
- `tui/notify.go` *(new)* —
  - `notifyBackend` detection (`detectNotifyBackendEnv` for Ghostty/iTerm2/WezTerm → OSC 9, Kitty → OSC 99, foot → OSC 777), `sanitizeNotifyText`, `buildOSC9Notification`, `buildOSC99Notification`, `buildOSC777Notification`, `wrapTmuxPassthrough`.
  - `outerCompositor.emitHostNotification(title, body, terminalAddr string)`: checks `cfg.Notifications`, focus suppression (`c.outerFocused && terminalAddr != "" && terminalAddr == c.app.activeTerminalAddr()`), writes OSC + optional BEL safely on the single-writer loop (`c.scr.Write` + flush), or dispatches async `notify-send` / `osascript` via `spawnBG` (`2s` timeout, `LookPath`, suppressed under custom `Options.Backend` unless test hook is set).
- `tui/activity_log.go`, `tui/activity_lock_unix.go`, `tui/activity_lock_other.go` *(new)* —
  - `activityEntry` JSONL record (`v: 1`, `id`, `dedup_key`, `ts`, `kind`, `level`, `message`, `terminal`, `program`, `space`, `tab`, `read`, `op`, `err_kind`, `hint`, `detail`, `count`).
  - `activityLog` struct with mutex-protected ring buffers (`500` notifications + `500` errors), startup loader (64 KiB scanner, skips malformed lines, merges duplicates by `id`/`dedup_key`), error repeat deduplication by `(op, err_kind, message, terminal)` incrementing `count` & updating `ts`, `recordNotification`, `recordError`, `setRead`, `toggleRead`, `markAllRead`, `clearReadNotifications`, `clearNotifications`, `clearErrors`, `unreadCount`, `errorCount`, `snapshotNotifications`, `snapshotErrors`.
  - Serialized background writer using a sidecar advisory lock (`activity-<hash>.jsonl.lock`, `0600`, stdlib `syscall.Flock` in `activity_lock_unix.go` + fallback `activity_lock_other.go`), `0700` dir, `0600` file, and a **file-as-truth delta-op persistence model** (under the lock, re-read disk as truth and apply only this window's queued unsaved ops: add notification/error with exact `+delta` count, set `read=true|false`, clear read/all, then enforce `<= 500`/kind AND `<= 384 KiB` target serialized size, atomically temp+rename, and refresh memory from committed state — never merging whole memory over disk), plus `close(timeout)` flush hook called from `App.teardown`. `dedup_key` includes `term.CreatedMs` (`agent:<terminal>:<created_ms>:<level>:<turn>:<message>`).
  - Sanitization (`512` single-line runes for `message`, `2048` ANSI-stripped runes for `detail`) and `formatDiagnosticSnippet`.
- `tui/app.go` & `tui/lifecycle.go` —
  - Add `ActivityLogPath string` to `tui.Options` and `activity *activityLog` field to `App` (initialized in `tui.New`, writer started in `App.Run`, flushed/closed in `App.teardown`).
  - In `showToastNow(msg, isError)`: record errors automatically when `isError` (unless already recorded by a structured call), avoiding double-recording.
- `tui/sync.go` —
  - Add `prevAgentState map[string]agentNotifState` on `coreSync`; seed silently in `startBootstrap` after `ApplyInitial`; detect live transitions (`blocked`, `error`, and `done` when `term.Turn > prev.turn`) with `(terminal, level, turn, message)` dedup, record to `activityLog`, twintail via `a.comp.emitHostNotification(...)`, and clean up on `removed`.
  - Wire structured error recording (`op`, `err_kind`, `hint`, `detail`) on `doc.get`, `doc.set`, `doc.apply`, `event`, `core.disconnect`.
- `tui/actions.go`, `tui/actions_spawn.go`, `tui/control_ops.go`, `tui/modal_common.go`, `tui/modal_machines.go`, `tui/modal_machines_forms.go`, `tui/modal_board_render.go`, `tui/modal_rename.go`, `tui/changes_tree.go`, `tui/viewer.go` —
  - Route `actToast` info (`error=false`) to `activity.recordNotification` (`level: "info"`) + `emitHostNotification`, and `error=true` to `activity.recordError` (`op: "toast"`).
  - Record structured `op`/`err_kind`/`hint`/`detail` at key RPC/config/spawn/machine/git/viewer failure sites without double-logging via `showToastNow`.
- `tui/modal_activity.go` *(new; split `tui/modal_activity_render.go` if >500 LOC)* —
  - `activityModal` (`ID() = "activity"`, `Bounds`, `Draw`, `HandleKey`, `HandlePaste`) with `activityTabNotifications` and `activityTabErrors`.
  - Borderless tab header with unread/error counts and clickable `" x "` pill, 1-row breathing spacer, always-visible `/` search bar with `×` clear and `N/M` count, `hubTabsSpan` highlight rail, `drawModalVScroll`, `drawModalListControls` (drag-to-scroll, wheel after click, draw-time `ID` capture), 1-row footer spacer, `drawModalStatusBar`.
  - Notifications tab: `Enter`/click mark read + jump (toast if terminal gone), `u` toggle read, `Shift+U` mark all read, `c` clear read, `Shift+C` clear all.
  - Errors tab: `Enter`/click toggle inline detail panel, `y` OSC 52 copy diagnostic snippet + toast, `c` clear errors.
  - Tab switching (`Ctrl+Tab`/`Ctrl+Shift+Tab`, `Tab`/`Shift+Tab` wrapping cleanly on both desktop and mobile, `Alt+1..2`, tab clicks) with `in.drag` & transient state cleanup.
- `tui/modal_common.go` & `tui/modal_search.go` — Register `modalActivityID = "activity"`, `open_notifications`, and `open_errors` in `dispatchModalAction` and Command Palette actions.
- `toml/keybinds.go` — Add `open_notifications` (`prefix+shift+o`) and `open_errors` (`prefix+shift+e`) to `validActions` and `DefaultKeybinds()`.
- `cmd/ship/main.go` — Compute `$XDG_STATE_HOME/ship/activity-<hash>.jsonl` (fallback `~/.local/state/ship/...`) using `control.NormalizeKey` and wire `opts.ActivityLogPath`.
- `tui/notify_test.go` *(new)* —
  - Dialect detection (`ghostty`, `iTerm.app`, `WezTerm`, `kitty`, `foot`, unknown), OSC 9 / OSC 99 / OSC 777 formatting, ESC/BEL/ST/semicolon sanitization, tmux passthrough escaping.
  - Twintail decoupling: `notifications = "off"` emits zero OSC/BEL/desktop calls while STILL recording to `activityLog` and rendering in `[ Notifications ]`.
  - Focus suppression: focused outer window + active pane suppresses OS alert (still records); unfocused window or background pane delivers OS alert; runtime errors never fire OS alerts; `bell_on_alert` emits `\x07` only when enabled and `notifications != "off"`.
- `tui/activity_log_test.go` *(new)* —
  - JSONL persistence round-trip, `0700`/`0600` mode verification, malformed-line tolerance, bounded `500`/kind and `<= 384 KiB` compaction target (verifying 500 large-detail errors drop oldest to `<= 384 KiB` without thrashing), mark-as-unread survives close+reload, two-viewer shared-file delta-op tests (A clears + B adds -> cleared stays gone; A and B each add 1 error repeat -> count increases by exactly 2; same `dedup_key` with `CreatedMs` collapses cleanly without colliding across different `CreatedMs`), and zero-disk-I/O check when `ActivityLogPath == ""`.
- `tui/modal_activity_test.go` *(new)* —
  - Startup silent seeding (no flood) + live `blocked` / `error` / `working → done` transition capture + dedup + `ship toast` capture + structured error capture (no double-logging).
  - Tab switching (`Ctrl+Tab`, `Tab`, `Alt+1..2`, click, mobile self-contained wrap + bottom-bar dismissal), `/` filtering + `×` clear + `N/M` count, layered `Esc`, `isPlainQ`.
  - Notifications `Enter`/click jump + mark read (live & stale terminal), `u`, `Shift+U`, `c`, `Shift+C`.
  - Errors `Enter`/click inline detail expand/collapse, `y` OSC 52 copy verification, `c` clear.
  - Identity-safe mouse clicks across mutations, Kitty `Bounds` occlusion, mobile/tiny viewports (`40x5`, `60x6`), and 13-theme contrast audit.
- `specs/tui/tabs.md`, `specs/005-tui-shell/spec.md` — Sync tabbed-modal list (incl. mobile self-contained `Tab` rule for non-bottom-bar tabbed modals), keybinds, `notifications`/`bell_on_alert`, and `ActivityLogPath`.

---

## Verification

- `mise exec -- task build && mise exec -- task check && mise exec -- task test:e2e`.
- Independent adversarial review by `t9v` (`LGTM` required before signed commit).
