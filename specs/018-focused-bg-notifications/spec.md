# Spec `018`: Focused Background-Pane Notification Delivery (`gh#35`)

> **Status:** Proposed  
> **GitHub Issue:** [`jmmaranan/ship#35`](https://github.com/jmmaranan/ship/issues/35)  
> **Extends:** [`specs/009-notifications-errors-modal/spec.md`](../009-notifications-errors-modal/spec.md) §4

---

## 1. Problem Statement

When `cfg.Notifications` is `"auto"` or `"osc"` inside Ghostty (and similar modern terminals such as Kitty, WezTerm, foot, and iTerm2), the host terminal intentionally suppresses OSC 9/99/777 OS desktop popups while its own OS window has focus. Because the host terminal is unaware that **ship** multiplexes multiple panes, tabs, and workspaces inside that single window, alerts emitted for a **background** pane (`outerFocused == true && terminalAddr != "" && terminalAddr != activeTerminalAddr()`) are silently dropped by the host terminal even though **ship** deliberately did not suppress them.

---

## 2. Requirements & Delivery Matrix

Recording into `activityLog` (`activity-<hash>.jsonl` + `[ Notifications ]`) remains **unconditional** regardless of focus or notification mode.

Define a **background-pane alert while focused** as:

```go
bgWhileFocused := c.outerFocused && terminalAddr != "" && terminalAddr != a.activeTerminalAddr()
```

### 2.1 Transport & In-App Toast Matrix

| Scenario | `notifications = "auto"` | `notifications = "osc"` | `notifications = "desktop"` | `notifications = "off"` |
| --- | --- | --- | --- | --- |
| **Focused + active pane** (`outerFocused && addr == active`) | Suppressed (JSONL only) | Suppressed (JSONL only) | Suppressed (JSONL only) | Suppressed (JSONL only) |
| **Focused + background pane** (`bgWhileFocused`) | **OS desktop** (`notify-send` / `osascript`) when local GUI notifier is available, else **OSC** fallback + **in-app toast** (+ optional BEL) | **OSC** (respects explicit transport; no subprocess) + **in-app toast** (+ optional BEL) | **OS desktop** + **in-app toast** (+ optional BEL) | Suppressed (JSONL only) |
| **Unfocused window** (`!outerFocused`, any pane) | **OSC** (when dialect detected) else **OS desktop** (+ optional BEL; no toast) | **OSC** (+ optional BEL; no toast) | **OS desktop** (+ optional BEL; no toast) | Suppressed (JSONL only) |
| **Explicit `ship toast`** (`terminalAddr == ""`) | Unchanged (caller already shows in-app toast; OSC/desktop per mode) | Unchanged | Unchanged | Suppressed (caller still shows explicit toast) |

### 2.2 Local Desktop Notifier Availability (`hostNotifier.canUseDesktop`)
- Probed once and cached in `hostNotifier.ensureProbed()` (never blocking the TUI loop on each alert):
  - **Tests / custom hook:** If `desktopHook != nil`, `canUseDesktop()` returns `true`. If `customBackend == true && desktopHook == nil`, `canUseDesktop()` returns `false` so unit tests never spawn real host popups.
  - **Linux:** `os.Getenv("SSH_CONNECTION") == "" && (os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "")` and `exec.LookPath("notify-send") == nil`.
  - **macOS (`darwin`):** `os.Getenv("SSH_CONNECTION") == ""` and `exec.LookPath("osascript") == nil`.
  - **Other OSes:** `false`.
- Over SSH or headless Linux (where `notify-send` cannot reach the user's display), `"auto"` falls back cleanly to OSC + in-app toast rather than silently dropping the alert into a dead local D-Bus session.

### 2.3 In-App Background Alert Toast
- Triggered only when `bgWhileFocused` and `mode != "off"`.
- Format: sanitized compact single-line string combining `<title>` and `<body>` (e.g. `"ship · BLOCKED (claude): approve edit"` or `<title>` if `body == ""`), displayed via existing `a.showToastNow(text, isError)` (`isError = level == activityLevelError`).
- Explicit `ship toast` (`terminalAddr == ""`) does **not** emit a second toast inside `emitHostNotification` (its callers already invoke `showToastNow`).
- Toasts never steal keyboard focus, auto-dismiss after `toastDuration` (`3s`), and honor all existing mobile/desktop toast positioning and contrast rules ([`specs/tui/statusbar-and-toasts.md`](../tui/statusbar-and-toasts.md)).

### 2.4 Architecture & AST Constraints
- `tui.App` (`60/60` methods) and `outerCompositor` (`65/65` methods) are at AST cap: add **0** new methods or fields to `App` or `outerCompositor`.
- Place desktop-availability probing state and helpers on `hostNotifier` (`5/29` fields, `1/65` methods) or package-private pure functions in `tui/notify.go`.
- Update `emitHostNotification` signature to accept `isError bool` (4 parameters, well within `argument-limit: 6`) or derive error styling cleanly without adding methods.

---

## 3. Acceptance Criteria

1. Focused window + active pane: zero OSC, zero desktop subprocess, zero BEL, zero in-app toast; JSONL notification still recorded.
2. Focused window + background pane under `"auto"` with local desktop notifier available: dispatches OS desktop notification (not OSC 9/99/777), shows in-app toast, and emits BEL if `bell_on_alert = true`.
3. Focused window + background pane under `"auto"` without local desktop notifier (e.g. SSH / headless): emits OSC fallback AND shows in-app toast.
4. Focused window + background pane under `"osc"`: emits OSC (no desktop subprocess) AND shows in-app toast.
5. Focused window + background pane under `"desktop"`: dispatches OS desktop notification AND shows in-app toast.
6. Focused window + background pane under `"off"`: emits nothing and shows no toast (JSONL still recorded).
7. Unfocused window (any pane) under `"auto"` with OSC dialect detected: continues emitting OSC (no desktop fallback, no redundant in-app toast).
8. Explicit `ship toast` (`terminalAddr == ""`): does not double-toast or alter existing `ship toast` behavior.
9. `specs/009-notifications-errors-modal/spec.md` §4.3 and `specs/tui/statusbar-and-toasts.md` updated to match.
