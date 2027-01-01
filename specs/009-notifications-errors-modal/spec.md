# Specification `009`: JSONL Activity Log, OS Notification Twintail & Tabbed Notifications / Errors Modal

Tracks GitHub issue `jmmaranan/ship#18`.

## 1. Overview & Motivation

Floating toasts auto-dismiss after 3 seconds and agent status transitions can occur while the user is focused on another space or away from the terminal. Runtime RPC, config, doc-sync, and git failures also disappear once their toast expires.

Milestone `009` introduces:
1. Bounded, private (`0600`) per-session JSONL persistence for notifications and runtime errors.
2. Optional host/OS notification fan-out ("twintail") decoupled from recording so disabling or silencing OS notifications never stops `ship` from recording events locally.
3. A canonical tabbed **`[ Notifications ] [ Errors ]`** modal built strictly to [`specs/tui/modal.md`](../tui/modal.md) and [`specs/tui/tabs.md`](../tui/tabs.md).

---

## 2. JSONL Persistence (`tui/activity_log.go`, `cmd/ship/main.go`)

### 2.1 File Location & Permissions
- Resolved in `cmd/ship/main.go` and passed via `tui.Options.ActivityLogPath`:
  - `$XDG_STATE_HOME/ship/activity-<hash>.jsonl` (fallback: `$HOME/.local/state/ship/activity-<hash>.jsonl`).
  - `<hash>` is the first 8 bytes (16 lowercase hex chars) of `sha256(control.NormalizeKey(effSession, effSocket, getenv))`, matching the per-session scoping convention of `control.SocketPath`.
- Parent directory is created with mode `0700`; the JSONL file and any atomic rewrite temp files are created/chmodded to mode `0600`.
- When `tui.Options.ActivityLogPath == ""` (e.g., unit tests or unresolvable home directory), `activityLog` operates purely in-memory with zero disk I/O so tests never touch real `~/`.

### 2.2 Record Schema (JSONL, `v: 1`)
Each line is a single UTF-8 JSON object:

```json
{
  "v": 1,
  "id": "1735678901234567890-42",
  "dedup_key": "agent:t9s:1735678000000:blocked:7:Waiting for approval on rm -rf",
  "ts": 1735678901234,
  "kind": "notification",
  "level": "blocked",
  "message": "Waiting for approval on rm -rf",
  "terminal": "t9s",
  "program": "claude",
  "space": "ship2",
  "tab": "1:shipv2",
  "read": false
}
```

```json
{
  "v": 1,
  "id": "1735678902345678901-43",
  "ts": 1735678902345,
  "kind": "error",
  "op": "doc.set",
  "err_kind": "conflict",
  "message": "Layout sync conflict persisted after 3 retries",
  "hint": "Refetching latest layout from herdr-core",
  "detail": "doc.set (conflict): version mismatch",
  "terminal": "",
  "count": 3
}
```

- `message` is single-line sanitized (control chars/newlines collapsed to spaces) and capped at `512` runes.
- `detail` is sanitized (ANSI escapes stripped; newlines preserved for diagnostic display) and capped at `2048` runes.
- `kind` is strictly `"notification"` or `"error"`.
- `level` (notifications): `"blocked"`, `"error"`, `"done"`, or `"info"`.
- `dedup_key` (optional): deterministic cross-viewer key for live agent transitions (`agent:<terminal>:<created_ms>:<level>:<turn>:<message>`) including `term.CreatedMs` so multiple viewers attached to the same session merge duplicate observations cleanly without colliding if a terminal ID is ever reused.
- `count` (errors, optional, omitted when `<= 1`): repeat counter incremented when matching `(op, err_kind, message, terminal)` errors recur (e.g., retry-loop failures), updating `ts` to last-seen time.

### 2.3 Bounded Size, Rotation, Multi-Viewer Locking & Non-Blocking I/O
- **In-memory & persisted caps:** Maximum `500` notifications + `500` errors (`1000` total retained entries), compaction trigger at `512 KiB` file size, and compaction target size `<= 384 KiB` (75% of the `512 KiB` ceiling).
- **Startup load:** Reads existing JSONL line-by-line (scanner buffer up to `64 KiB`), ignoring malformed, unknown-version, or truncated lines without failing startup, collapsing distinct raw records sharing the same `dedup_key` (`read = a || b` only when deduplicating two separate records with the same `dedup_key`), and keeping the newest capped entries per kind.
- **Multi-viewer safety & delta-op persistence:**
  - All file reads-for-write, appends, and rewrites serialize behind a sidecar advisory lock (`activity-<hash>.jsonl.lock`, `0600`, stdlib `syscall.Flock` on Unix via `activity_lock_unix.go` + no-op fallback `activity_lock_other.go`).
  - **File-as-truth delta-op model (never merge whole memory over disk):** Under the lock, mutations and compactions treat the on-disk file as the source of truth and apply **only** this window's queued unsaved operations (`addNotification`, `addError` with `+delta` repeat count, `setRead(id, bool)`, `markAllRead`, `clearReadNotifications`, `clearKind(kind)`), enforce `<= 500` per kind **and** drop the oldest entries until serialized bytes are `<= 384 KiB`, atomically write temp (`0600`) + fsync + rename over the target path, and refresh this window's in-memory state from the committed result. This ensures `u` (mark unread) persists cleanly, entries cleared by window A are never resurrected by window B, and concurrent error repeats increment by exact delta (`+1` per window, never double-counted).
  - Pure notification appends that do not exceed the `> 1000` line or `> 512 KiB` compaction thresholds may fast-path via locked `O_APPEND` (`0600`) when no compaction/mutation is queued (re-reading and applying delta ops whenever a rewrite/compaction runs).
- **Concurrency:** All disk writes run off the `App.Run` event/render goroutine on a serialized background writer (started with `App.Run`, drained synchronously during `App.teardown` within `shutdownFlushBudget`).

---

## 3. Event Capture Rules (Always On)

Recording into `ship`'s JSONL log is strictly decoupled from OS/host alert delivery: even when `notifications = "off"` (silent), the OS is in Do Not Disturb, or the terminal is focused, `ship` **always** records notifications and errors locally.

### 3.1 Notification Capture
1. **Live agent transitions (`tui/sync.go`):**
   - `coreSync` maintains `prevAgentState map[string]agentNotifState` seeded silently during `ApplyInitial` (startup never floods the log with pre-existing idle/done agents).
   - On subsequent live terminal updates (`applyCoreEvent`) where `isAgentTerminal(&term)` is true:
     - Transition into `blocked` (or a new non-empty status message while `blocked`) → `level: "blocked"`.
     - Transition into `error` (or a new non-empty status message while `error`) → `level: "error"`.
     - `done` with `term.Turn > prev.turn` → `level: "done"` (waiting for the follow-up `turn` event prevents duplicate alerts when `herdr-core` emits `status` before `turn`).
   - Deduplicated by `(terminal, level, turn, message)` so repeated label/status heartbeats do not duplicate entries.
   - Records `terminal` (qualified address), `program` (`detectProgramSpec`), current `space` and `tab` labels (if mounted, else `"unmounted"`), and status `Message`/`Title` (falling back to `"Agent blocked"`, `"Agent error"`, or `"Agent finished turn"`).
   - Cleans up `prevAgentState[addr]` on terminal `removed`.
2. **Explicit `ship toast` (`actToast`, `error=false`):**
   - Records a notification entry (`level: "info"`, `message: msg`).

### 3.2 Error Capture & Deduplication
- Every error toast (`showToastNow(msg, true)`) automatically records an `"error"` entry (default `op: "tui"` when not logged through a structured helper), guaranteeing no user-visible TUI error is silently dropped.
- **Repeat deduplication:** When a newly recorded error matches an existing retained error with the same `(op, err_kind, message, terminal)`, merge it in place by incrementing `count` (starting at `2` on first repeat), updating `ts` (last-seen) and `detail`/`hint` if richer, and moving it to the top (newest-first) so retry storms (e.g., repeated `DocGet`/`DocSet` failures during an outage) never evict unrelated errors.
- Structured helper (`recordError` / `showErrorToast(op, msg, err, terminal)`) records `op`, `err_kind` (`ship.Error.Kind` when `*ship.Error`), `hint` (`ship.Error.Hint`), and `detail` (`err.Error()`) without double-recording, wired at core failure paths:
  - `doc.get`, `doc.set`, `doc.apply`, `event`, `core.disconnect` (`tui/sync.go`)
  - `terminal.run` (`tui/actions_spawn.go`)
  - `config.reload`, `config.save` (`tui/actions.go`, `tui/modal_common.go`)
  - `machine.list`, `machine.connect`, `machine.add`, `machine.rename`, `machine.remove` (`tui/modal_machines*.go`)
  - `label.set`, `rename`, `git.diff`, `viewer.open`, `toast` (`tui/modal_board_render.go`, `tui/modal_rename.go`, `tui/changes_tree.go`, `tui/viewer.go`, `tui/control_ops.go`).

---

## 4. Host / OS Notification Twintail Delivery (`tui/notify.go`)

Every newly recorded **notification** entry (agent alerts and explicit non-error `ship toast`) optionally fans out ("twintails") to the host terminal or OS desktop notification system, while **runtime errors stay in-app** (floating toast + `Errors` tab) so transient RPC/git failures never spam OS banners.

### 4.1 Configuration (`config.go`, `toml/config.go`, `tui/modal_settings.go`)
- `ship.Config.Notifications` (`toml:"notifications,omitempty"`), defaulting to `"auto"` in `ship.DefaultConfig()`.
  - Valid values (trimmed, lowercased; empty defaults to `"auto"`):
    - `"auto"` *(default)* — Emit terminal OSC notification if a supported host dialect is detected; otherwise fall back to OS desktop notifier (`notify-send` / `osascript`).
    - `"osc"` — Emit terminal OSC notification only (no desktop subprocess fallback).
    - `"desktop"` — Invoke OS desktop notifier only (`notify-send` / `osascript`).
    - `"off"` — Silent: emit zero OS/OSC/bell alerts (notifications are still recorded to `ship`'s JSONL log and displayed in `[ Notifications ]`).
  - Invalid values fail validation with `*ship.Error{Kind: ship.ErrInvalid, Op: "toml.Decode"}`.
- `ship.Config.BellOnAlert` (`toml:"bell_on_alert,omitempty"`), defaulting to `false`. When `true` (and `notifications != "off"`), also emits an audible/visual BEL (`\x07`) on the outer terminal alongside the notification.
- Both **`Notifications`** (`auto / osc / desktop / off`) and **`Alert Bell`** (`on / off`) are exposed in `hubSettingsTab` (`tui/modal_settings.go`) and persisted atomically via `Options.OnSaveConfig`.

### 4.2 Terminal Dialects, Sanitization & Non-Blocking Delivery
- **Dialect detection (`detectNotifyBackendEnv(termProgram, term, kittyWindowID)`):**
  - `TERM_PROGRAM == "ghostty"` or `TERM == "xterm-ghostty"` → **OSC 9** (`\x1b]9;<title>: <body>\x1b\\`)
  - `TERM_PROGRAM == "iTerm.app"` or `"WezTerm"` or `TERM` containing `"wezterm"` → **OSC 9**
  - `KITTY_WINDOW_ID != ""` or `TERM == "xterm-kitty"` → **OSC 99** (`\x1b]99;i=1:d=0;<title>\x1b\\\x1b]99;i=1:p=body;<body>\x1b\\`)
  - `TERM_PROGRAM == "foot"` or `TERM` starting with `"foot"` → **OSC 777** (`\x1b]777;notify;<title>;<body>\x1b\\`)
  - Otherwise → `notifyBackendNone` (falls back to `desktop` under `"auto"`).
- **tmux passthrough:** When `$TMUX` is non-empty, wraps OSC sequences in `\x1bPtmux;...\x1b\\` (doubling inner `ESC` bytes).
- **Sanitization (`sanitizeNotifyText`):** Strips `ESC` (`0x1b`), `BEL` (`0x07`), `ST` (`0x9c`), C0/C1 control characters, and semicolons in OSC 777 title fields, collapsing newlines/tabs to spaces so untrusted agent text can never inject terminal escape sequences.
- **Single-writer OSC delivery:** OSC sequences and optional BEL are written exclusively through `outerCompositor` (`c.scr.Write(...)` + `Flush()` on the `App.Run` goroutine) — never by opening `/dev/tty` directly from a background goroutine.
- **Async desktop delivery:** On Linux (`notify-send -a ship -- <title> [<body>]`) and macOS (`osascript` with argv-passed notification text), resolved via `exec.LookPath` and invoked asynchronously via `a.loop.spawnBG` with a `2s` timeout. Desktop subprocess execution is suppressed automatically when running with a custom test `Options.Backend` unless an explicit test hook is provided, so unit tests never fire host OS popups.

### 4.3 Focus Routing & Background-Pane Alerts (`018`, `gh#35`)
- Recording into `ship`'s JSONL log is **never** suppressed by focus.
- OS/OSC/bell/toast delivery **is** suppressed when `outerCompositor.outerFocused == true` **and** the notification belongs to the currently active focused terminal (`entry.Terminal != "" && entry.Terminal == a.activeTerminalAddr()`), avoiding redundant alerts for a pane the user is actively viewing.
- When `outerCompositor.outerFocused == true` and the alert belongs to a **background** pane (`entry.Terminal != "" && entry.Terminal != a.activeTerminalAddr()`), **ship** displays a compact sanitized in-app toast (`showToastNow`, with `isError = level == activityLevelError` and `suppressToastErr = true` so agent errors do not duplicate into `[ Errors ]`) **and** routes transport as follows:
  - `notifications = "auto"`: invokes the local OS desktop notifier (`notify-send` on local Linux Wayland/X11, `osascript` on local macOS) when available, falling back to OSC over SSH or headless sessions (because focused host terminals suppress OSC popups while their own OS window has focus).
  - `notifications = "osc"`: emits OSC strictly (no desktop subprocess).
  - `notifications = "desktop"`: invokes OS desktop notifier.
  - `notifications = "off"`: emits nothing and shows no toast (JSONL still recorded).
- Notifications while the outer terminal window is unfocused (`!outerFocused`) deliver normally without an in-app toast. Explicit `ship toast` (`entry.Terminal == ""`) does not double-toast inside `emitHostNotification`.

---

## 5. Tabbed Modal: `[ Notifications ] [ Errors ]` (`tui/modal_activity.go`)

### 5.1 Chrome & Layout (`specs/tui/modal.md` + `specs/tui/tabs.md`)
- Modal ID: `modalActivityID = "activity"`.
- Primary full dialog: `modalBounds(full, isMobile(), 88, 26)` with rounded focus-colored border (`drawModalFramedBox` / `modalFramedInnerRect`) and Kitty occlusion via `Bounds(full)`.
- **Borderless tab header (`inner.Min.Y`):**
  - Tabs: `" Notifications "` (or `" Notifications (N) "` when unread count `> 0`) and `" Errors "` (or `" Errors (E) "` when error count `> 0`), starting at `inner.Min.X + 1` with 1-col gap.
  - Right-aligned clickable borderless `" x "` pill ending at `inner.Max.X - 1` (pastel-red tint, `>= 4.5:1` contrast).
- **Vertical rhythm:**
  - `inner.Min.Y + 1`: 1-row blank breathing spacer when `inner.Dy() >= 7` (dropped on tiny viewports `40x5`, `60x6`).
  - Always-visible `/` search bar aligned to `[inner.Min.X + 1 .. inner.Max.X - 1)`, clickable to activate, clickable `×` clear pill when filtered, right-aligned `N/M` match count, sanitized paste (`maxModalQueryRunes`).
  - 1-row post-search spacer when space permits (`body.Dy() > 3`).
  - Scrollable list aligned to `hubTabsSpan(inner)`, with `drawModalVScroll`, `drawModalListControls` (drag-to-scroll, wheel registered after clicks, draw-time entry `ID` capture).
  - 1-row footer breathing spacer + `drawModalStatusBar` with lower-left mode badges (`SEARCH`, `FILTERED`) and whole-segment width-aware hints.
- **Idle status bar:** Kept untouched (continues using existing `! N` / `<spinner> N` / `● N` triage badges; modal is opened via keybinds and Command Palette).

### 5.2 Tab Switching & State Isolation
- Matches `hubModal` ([`specs/tui/tabs.md`](../tui/tabs.md) §4):
  - `Ctrl+Tab` / `Ctrl+Shift+Tab`: cycle forward / backward with wrap-around on both desktop and mobile.
  - `Tab` / `Shift+Tab`: cycle forward / backward with wrap-around (`Notifications ↔ Errors`) on **both** desktop and mobile. *(Note: unlike `hubModal`, which is anchored to the mobile bottom-bar `[SEARCH]` pill and therefore flows out into the Agent Board / `[FILES]`, `activityModal` is not one of the 6 mobile bottom-bar pills, so plain `Tab`/`Shift+Tab` stays self-contained inside `Notifications ↔ Errors` on mobile while tapping any mobile bottom-bar pill dismisses `activityModal` via `dismissNonHubModals()`.)*
  - `Alt+1` / `Alt+2` (rejecting `Ctrl`/`Super`): jump directly to Notifications or Errors.
  - Clicking tab pills switches immediately.
- On every tab switch: clears `a.input.drag`, exits filter typing, resets expanded error detail, and refreshes the destination tab's filtered dataset.

### 5.3 Notifications Tab
- Sorted newest-first; each row displays unread indicator (`●` in semantic level color vs muted read glyph), relative age (`12s`, `4m`, `2h`), level tag (`BLOCKED` / `ERROR` / `DONE` / `INFO`), terminal/program + `space / tab` breadcrumb, and message.
- **Keys & clicks:**
  - `Enter` or row click: marks entry read (`read = true`, persisted), closes modal, and jumps to `entry.Terminal` via existing focus/mount flow. If the terminal is no longer live/present, still marks read and shows toast `"Terminal <addr> is no longer active"`.
  - `u`: toggles read/unread on the highlighted entry (persisted).
  - `Shift+U`: marks all notifications read (persisted + toast).
  - `c`: clears all read notifications (persisted + toast).
  - `Shift+C`: clears all notifications (persisted + toast).
  - `/`, `Up`/`Down`/`j`/`k`, `PgUp`/`PgDn`, `Home`/`End`, layered `Esc`, `isPlainQ(k)` per `specs/tui/modal.md`.

### 5.4 Errors Tab
- Sorted newest-first; each row displays relative age, `[op]` / `err_kind` tag, optional `×N` repeat badge when `count > 1`, and error message.
- **Keys & clicks:**
  - `Enter` or row click: toggles an inline detail pane below the list (within the modal rail, height-capped so the list remains visible) displaying full RFC3339 timestamp, `op`, `err_kind`, `message`, `hint`, and wrapped `detail`.
  - `y`: copies a formatted diagnostic snippet (`[RFC3339] op=<op> kind=<kind> terminal=<term>\nmessage: ...\nhint: ...\ndetail: ...`) via OSC 52 (`a.comp.emitOSC52`) and shows `"Copied diagnostic snippet"` toast.
  - `c`: clears the errors log (persisted + toast).
  - `/`, `Up`/`Down`/`j`/`k`, `PgUp`/`PgDn`, `Home`/`End`, layered `Esc`, `isPlainQ(k)` per `specs/tui/modal.md`.

### 5.5 Actions & Default Keybindings
- New actions registered in `toml/keybinds.go` (`validActions`), `tui/modal_common.go` (`dispatchModalAction`), and `tui/modal_search.go` (Command Palette):
  - `open_notifications` — default keybind **`prefix+shift+o`** (opens modal on Notifications tab; toggles closed if already open on Notifications, switches tab if open on Errors).
  - `open_errors` — default keybind **`prefix+shift+e`** (opens modal on Errors tab; toggles closed if already open on Errors, switches tab if open on Notifications).

---

## 6. Architecture & Guardrails

- **Ben Johnson inward DAG:** Zero new packages; `config.go` stays stdlib-only; `tui/` never imports `toml/` or `control/`; `cmd/ship/main.go` computes `ActivityLogPath` using `control.NormalizeKey` and passes a plain string in `tui.Options`.
- **AST & LOC ceilings (`arch_test.go` + `taskfile.yaml`):**
  - `tui.App`: add at most 1 field (`activity *activityLog`, `14/29` fields), **0 new methods**, and **0 new free functions taking `*App`/`App`** (remains at `60/60` counted methods).
  - `vt.PaneVT`: untouched (`29/29` fields, `155/155` methods).
  - Every `.go` file stays `<= 800` LOC (split `tui/modal_activity.go` and `tui/modal_activity_render.go` if needed).
- **Specs sync:** Update `specs/tui/tabs.md` (reference `activityModal` alongside `hubModal`, including the mobile self-contained `Tab` rule for non-bottom-bar tabbed modals) and `specs/005-tui-shell/spec.md` (new actions, `notifications`/`bell_on_alert` config fields, and `ActivityLogPath`).
