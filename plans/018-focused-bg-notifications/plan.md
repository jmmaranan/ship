# Plan `018`: Focused Background-Pane Notification Delivery (`gh#35`)

## Objective

Implement `specs/018-focused-bg-notifications/spec.md` so background-pane agent alerts are never silently swallowed by a focused host terminal (Ghostty, Kitty, WezTerm, foot, iTerm2) under `notifications = "auto"` or `"osc"`.

## Guardrails

- **0** new fields/methods on `tui.App` (`60/60m`) and `outerCompositor` (`65/65m`).
- Place new cached probe fields/helpers on `hostNotifier` (`tui/notify.go`).
- Never spawn real `notify-send` / `osascript` during unit tests (`customBackend == true` suppresses OS subprocesses unless `desktopHook != nil`).

## File Plan

- `tui/notify.go`:
  - Add `desktopAvail bool` to `hostNotifier`, computed once in `ensureProbed()` via pure helper `detectDesktopNotifierEnv(goos, sshConn, wayland, display string, lookPath func(string) (string, error)) bool`.
  - Add `(n *hostNotifier) canUseDesktop() bool` returning `true` when `n.desktopHook != nil || (!n.customBackend && n.desktopAvail)`.
  - Update `emitHostNotification(title, body, terminalAddr string, isError bool)` (updating all 2–3 callers in `tui/notify.go`, `tui/control_ops.go`, `tui/actions.go` as needed):
    - Preserve `"off"` short-circuit and focused active-pane suppression (`c.outerFocused && terminalAddr != "" && terminalAddr == a.activeTerminalAddr()`).
    - Compute `bgWhileFocused := c.outerFocused && terminalAddr != "" && terminalAddr != a.activeTerminalAddr()`.
    - When `bgWhileFocused`: show compact sanitized in-app toast via `a.showToastNow(formatAlertToast(title, body), isError)`.
    - When `mode == layoutModeAuto && bgWhileFocused && c.notifier.canUseDesktop()`: route to `c.dispatchDesktopNotification(title, body)` instead of OSC.
    - Keep `"osc"` strictly on OSC transport (no subprocess), `"desktop"` on desktop transport, and `!outerFocused` unchanged.
- `tui/notify_test.go`:
  - Add unit tests covering `detectDesktopNotifierEnv` (Linux Wayland/X11/headless/SSH, macOS local/SSH, missing binary).
  - Add unit tests covering the full focused background-pane matrix (`auto` with desktop available → desktop + toast, no OSC; `auto` headless/SSH → OSC + toast; `osc` → OSC + toast, no desktop; `desktop` → desktop + toast; `off` → silent; focused active pane → fully suppressed; unfocused window → OSC without toast; explicit `ship toast` with empty `terminalAddr` → no duplicate toast).
- `specs/009-notifications-errors-modal/spec.md` & `specs/tui/statusbar-and-toasts.md`:
  - Sync §4.3 focus-routing rules and in-app background alert toast behavior.

## Verification

- `mise exec -- task build && mise exec -- task check`
