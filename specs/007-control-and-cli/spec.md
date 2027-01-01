# Specification `007`: Control Unix Socket, CLI Subcommands & `terminal-browser` Host Bridge

Milestone `007` adds per-session IPC control between running `ship` TUI instances and external `ship` CLI invocations, complete CLI subcommands and dynamic shell completions, and a dedicated `termbrowser/` subpackage implementing the `TERMINAL_BROWSER_TERMINAL_SOCKET` v1 JSON-line host protocol.

---

## 1. Architecture & Package Boundaries (Ben Johnson Layout)

All new subpackages point strictly inward to root `package ship` (zero sideways subpackage-to-subpackage imports):

| Package | Imports Allowed | Responsibility |
| :--- | :--- | :--- |
| `control/` | stdlib + `ship` | Per-session Unix socket path hashing, exclusive non-blocking session `flock` (`lock_unix.go` / `lock_other.go`), atomic `0600` Unix `Server` exposing `ship.Controller`, and `Client` implementing `ship.Controller` |
| `termbrowser/` | stdlib + `ship` | Dedicated `TERMINAL_BROWSER_TERMINAL_SOCKET` v1 JSON-line Unix `Server` exposing the 8 `terminal-browser` host methods over `ship.Controller` (`tb.*` ops) |
| `cli/` | stdlib + `ship` | CLI subcommand parser & runner (`ls`, `status`, `do`, `commands`, `focus`, `split`, `tab`, `ws`, `toast`, `completion`, `--skill`), auto-JSON piped formatting, headless `CoreClient` fallback, and embedded `skill.md` |
| `mock/` | stdlib + `ship` | Adds `mock.Controller` for deterministic `control/`, `termbrowser/`, and `cli/` unit tests |
| `tui/` | existing DAG (unchanged) | Extends `App.Execute` via `controlOps` (`tui/control_ops.go` & `tui/control_tb.go`, **0 new fields/methods on `tui.App`**) and injects `TERMINAL_BROWSER_TERMINAL_SOCKET` into local spawned terminal envs |
| `cmd/ship/` | stdlib + `ship` + `hc` + `toml` + `tui` + `control` + `termbrowser` + `cli` | Sole composition root: dispatches CLI subcommands vs TUI startup, checks nested launch, acquires session lock, starts `control.Server` + `termbrowser.Server`, and tears them down cleanly |

`taskfile.yaml` `layout:check` must enforce these exact DAG rules on both host Linux and `GOOS=darwin GOARCH=arm64`.

---

## 2. Per-Session Control Socket & Single-Instance Lock (`control/`)

### 2.1 Socket Paths & macOS 104-Byte `sun_path` Safety
- **Canonical session resolution:** One shared resolver (`ResolveSessionKey(flagSession, flagSocket, getenv)`) picks the effective target in strict precedence: `--socket` → `--session` → `$HC_SOCKET` → `$HC_SESSION` → `$HC_TERMINAL_SOCKET` → `"default"`. All of `control.SocketPath`, `termbrowser.SocketPath`, `CheckNested`, and `hc.Connect` derive from this exact effective session/socket so `--session A`, `HC_SESSION=A`, and `--socket <A.sock>` always map to the same control and `termbrowser` sockets.
- `control.SocketPath(session, hcSocket, override string) string`:
  - If `override != ""` (from `--control-socket`), returns `filepath.Clean(override)`.
  - Otherwise hashes the normalized session key with SHA-256 (first 16 hex chars) into a private UID-scoped directory:
    - `$XDG_RUNTIME_DIR/ship/ctl-<hash>.sock` (when `$XDG_RUNTIME_DIR` is set and yields path `<= 96` bytes), falling back to `/tmp/ship-<uid>/ctl-<hash>.sock`.
  - Default runtime directory is verified real (no symlink, UID-owned, `0700`; never `chmod`s sticky `/tmp`, `/`, `$HOME`, or an existing user-supplied `--control-socket` parent directory).
- **Sibling `terminal-browser` socket path:** `termbrowser.SocketPath(session, hcSocket, override string) string` derives `tb-<hash>.sock` in the same private directory (or derives alongside `--control-socket` when overridden so a custom `--control-socket` never clobbers the session's default `tb` socket), verified on all Unix targets (`*_unix.go`, not Linux-only) and strictly `<= 96` bytes on macOS and Linux.

### 2.2 Multi-Viewer Primary Lock & `--takeover` (`lock_unix.go` / `lock_other.go`)
- Exclusive non-blocking `flock` (`LOCK_EX | LOCK_NB`) on `<sock>.lock` opened with `O_CREATE | O_RDWR | O_NOFOLLOW`, `0600`, verified regular file owned by current UID.
- **Primary vs Secondary Viewer (Multi-Viewer Safe):**
  - The first `ship` TUI on a session acquires the `flock` and serves both the control socket and the `termbrowser` socket as **primary**.
  - When a second `ship` TUI attaches to the same session and `control.Listen` returns `control.ErrAlreadyServing`:
    - **Without `--takeover`:** The second TUI attaches cleanly to `herdr-core` as a **secondary viewer** (preserving multi-viewer support), leaves the primary's control and `termbrowser` sockets untouched (still passing the session's `termbrowser` socket path to spawned local panes), and runs a lightweight background standby loop (`~1s` poll) that automatically promotes this viewer to primary if the primary exits or is killed.
    - **With `--takeover`:** The second TUI sends `{"op":"release"}` to the current primary, which responds `{ok: true, pid, version}` and gracefully closes its control + `termbrowser` listeners and releases the `flock` **without exiting** (stepping down to a secondary viewer with a brief handoff delay before re-entering standby). The new instance polls briefly (`<= 3s`, re-sending `release` if a standby viewer raced in), acquires the `flock`, binds both sockets, and becomes the new **primary** (showing a takeover toast; if takeover times out, shows a warning toast and runs as a secondary viewer in standby).
- If the previous primary crashed leaving a stale socket file, `control.Listen` acquires the lock, atomically binds a temp socket (`chmod 0600`) and `os.Rename`s it into place, and removes the socket & unlocks on `Close()`. `Close()` immediately closes all active/idle client connections so shutdown never blocks on idle clients.

### 2.3 Control Wire Protocol
- Newline-delimited JSON, one request/response per connection, bounded line limit (`1 MiB`), per-connection read/write deadlines, bounded concurrent handler workers (`64`).
- **Request:** `ship.ControlRequest` (`{"op": "ping"|"ls"|"status"|"do"|"release", "action": "...", "args": {...}, "caller": "..."}`).
- **Response:**
  - Success: `{"ok": true, "data": <json>}`
  - Error: `{"ok": false, "error": {"kind": "<ship.ErrorKind>", "op": "...", "message": "...", "hint": "..."}}`
- `control.Client` implements `ship.Controller` (`Execute(ctx, ship.ControlRequest)`), reconstructing typed `*ship.Error` values (`Kind`, `Op`, `Message`, `Hint`) so `ship.IsErrorKind` works identically across IPC.

### 2.4 Nested Launch Guard (`control.CheckNested`)
- Before starting a new TUI, `cmd/ship` resolves `$HC_TERMINAL_ID` (when matching the target session) and calls `ping` with `Caller: caller`.
- If a live `ship` TUI answers `has_terminal: true`, `cmd/ship` refuses to launch a nested TUI inside an already-mounted pane with exit code `1` and an actionable hint (suggesting `ship ls` / `ship split` / `ship tab` or `--session <other>`).

---

## 3. TUI Controller Operations (`tui/control_ops.go` & `tui/control_tb.go`)

All controller logic runs on `App.Run`'s single-writer loop via `App.Execute` delegating to a zero-allocation `controlOps{app: a}` helper (**0 new fields, 0 new methods, and 0 free functions taking `*App`/`App`**).

### 3.1 Core Ops
- **`ping`:** returns `{ok: true, pid, version, has_terminal}` (`has_terminal` true iff `req.Caller` is currently mounted in any space/tab of this session).
- **`ls`:** returns `ship.LSSnapshot` (or deterministic JSON structure):
  - `live_tui: true`, `core_version`, `core_connected`, `active_machine`, `active_space_id`, `spaces[]` (each with `index`, `id`, `name`, `machine`, `pinned`, `active`, `active_tab`, `tabs[]` -> `panes[]` with `node_id`, `terminal`, `name`, `program`, `is_agent`, `status`, `status_msg`, `pinned`, `unseen`, `focused`, `cwd`), and `unmounted[]` live terminals.
- **`status`:** preserves every existing `StatusSnapshot` JSON key (`active_machine`, `active_space_id`, `active_tab_id`, `active_node_id`, `active_terminal`, `zoomed`, `sidebar_visible`, `theme`, `space_count`, `terminal_count`) and adds `control_socket`, `layout_mode`, `mobile_active`, `drawer_open`, `modal`, `focused_program`, `focused_status`.
- **`release`:** gracefully steps down from primary control-socket ownership (`--takeover` handoff): replies `{ok: true, pid, version}` and closes the control + `termbrowser` listeners / releases `flock` while keeping the TUI alive as a secondary viewer.
- **`do`:** extends `dispatchAction` with structured CLI arguments while staying 100% backward-compatible with existing keybind calls:
  - `new_space`: optional `name`, `cwd`, `machine`, `tab`, `argv` (`[]string`), `focus` (`bool`, default `true`).
  - `new_tab`: optional `name`, `cwd`, `space` (ID/name/1-based index), `argv` (`[]string`), `focus` (`bool`, default `true`).
  - `split_right` / `split_down` / `split_left` / `split_up`: optional `pane` (terminal addr or node ID, defaulting to `req.Caller` if mounted else active pane), `cwd`, `argv` (`[]string`), `size` (`float64` in `[0.2, 0.95]`), `focus` (`bool`, default `true`).
    - `split_left` and `split_up` insert the new pane **before** the anchor pane in the parent `NodeRow` / `NodeColumn` (preserving exact visual direction).
  - `delete_space` / `select_space` / `toggle_pin_space` / `rename_space`: resolve space targets strictly in precedence **ID → exact name → 1-based index** (`ErrNotFound` on misses). `delete_space` refuses ambiguous duplicate space names with `ErrInvalid` and a hint to pass the space ID; `rename_space` renames directly when `name` is supplied.
  - `focus_terminal`: accepts `terminal` (qualified or local ID), `pane` (node ID), `name` (display name prefix/exact match), `space` (`ws:<id|name|index>`), `tab` (`tab:<id|name|index>`), or `alert` (jump to highest-priority blocked/unseen agent); returns `ErrNotFound` when an explicit target does not resolve.
  - `toast`: `message` (`string`), `error` (`bool` or `"true"`).

### 3.2 `terminal-browser` Host Bridge Ops (`tb.*`)
Handled on the same single-writer loop via `controlOps`:
- **`tb.getCurrentPane`:** `{pid, cwd, tty}` → `{pane: {id, tab} | null}`. Resolves caller pane by walking `caller.pid` ancestors (Linux `/proc/<pid>/stat` with cross-platform fallback) against live mounted `Terminal.PID` / `Terminal.Foreground.PID`, falling back to matching `tty` or unique `cwd` / active pane when unambiguous.
- **`tb.split`:** `{from: {id, tab}, direction: "right"|"left"|"down"|"up", command: string[], size: float64|null, cwd: string}` → `{}`. Splits `from.id` along `direction` with optional `size` weight (`[0.2, 0.95]`), spawns `command` argv in `cwd` (or `from` terminal's `EffectiveCwd()`), and sets `TERMINAL_BROWSER_TERMINAL_SOCKET` in `RunRequest.Env`.
- **`tb.listPanes`:** `{tty}` → `{panes: [{id, tab, tty, command}]}` for mounted live panes in the session.
- **`tb.neighbor`:** `{from: {id, tab}, direction: "left"|"right"|"up"|"down"}` → `{pane: {id, tab} | null}`. Solves current tab layout via `ship.SolveRects` and navigates with `ship.Navigate` to return the adjacent pane.
- **`tb.sendText`:** `{pane: {id, tab}, text}` → `{}`. Sends `text` to the target pane's live stream (using `EncodePaste` when `?2004h` is enabled, or `CoreClient.Send` / stream input; refuses non-live/unattached targets cleanly).
- **`tb.pasteKey`:** `{pane: {id, tab}}` → `{}`. Sends raw `0x16` (`Ctrl+V`) to the target pane's live stream so coding agents trigger clipboard paste cleanly.
- **`tb.focusPane`:** `{pane: {id, tab}}` → `{}`. Focuses/mounts `pane.id`.

---

## 4. `termbrowser/` Dedicated Host Socket Subpackage

Implements `terminal-browser` v0.19+ `shared/src/terminal-socket.ts` protocol version `1`:

- **Environment variable:** When `tui.Options.TerminalBrowserSocket != ""`, every **local** terminal spawned by `tui/actions_spawn.go` receives `TERMINAL_BROWSER_TERMINAL_SOCKET=<path>` in `RunRequest.Env`. `ship` MUST NEVER set `HERDR_PANE_ID` or `TMUX`.
- **Wire format (newline-delimited JSON, 1 request/reply per connection):**
  - Request: `{"id": "<uuid>", "method": "<name>", "params": {...}, "caller": {"pid": 1234, "cwd": "/..."}}`
  - Success reply: `{"id": "<uuid>", "result": {...}}`
  - Error reply: `{"id": "<uuid>", "error": {"message": "..."}}`
- **Methods:**
  - `hello` (`{protocol: 1}`) → `{name: "ship", methods: ["getCurrentPane","split","listPanes","neighbor","sendText","pasteKey","focusPane"]}` (rejects unsupported protocol versions cleanly with `{error: {message: ...}}`).
  - `getCurrentPane`, `split`, `listPanes`, `neighbor`, `sendText`, `pasteKey`, `focusPane` → translated to `ship.ControlRequest{Op: "tb.<method>", Args: ...}` and executed on `ship.Controller`, returning the exact Zod-validated result object shapes (`{pane}`, `{}`, `{panes}`).
- **Security & hygiene:** Atomic `0600` socket creation in UID-scoped dir, bounded `1 MiB` request size, per-request timeout (`7s`, safely inside `terminal-browser`'s `8s` client timeout), rejects unknown methods cleanly, removes socket file on `Close()`.

---

## 5. CLI Subcommands & Completions (`cli/`)

### 5.1 Output Mode & Exit Codes
- **Auto-JSON:** Outputs JSON automatically when `!StdoutIsTTY` (piped); `--json` forces JSON on a TTY; `--text` forces human-readable output when piped.
- **Exit codes:** `0` success, `1` runtime / core / socket unavailable (`ErrUnavailable`, `ErrNotFound`, `ErrConflict`, `ErrBlocked`, `ErrFinished`, `ErrHCMissing`), `2` CLI usage / invalid flags or arguments (`ErrInvalid`). Structured `ship.Error.Hint` is always printed to `stderr`.

### 5.2 Subcommands
| Command | Behavior |
| :--- | :--- |
| `ship ls` | Prints spaces → tabs → panes + unmounted terminals. Uses live `Controller` (`op="ls"`) when a TUI is running; falls back to headless `CoreClient` (`ListTerminals` + `DocGet`) when no TUI is attached. |
| `ship status` | Prints active space/tab/pane, layout mode, sidebar/drawer/zoom/modal state, and control socket from live `Controller` (`op="status"`). |
| `ship do <action> [--k v ...] ['{...}']` | Executes any action on the live TUI (`op="do"`). Parses typed `--key value` flags (bools/ints/floats/JSON arrays/strings) or a single JSON object argument. |
| `ship commands` | Prints offline catalog of supported `ship do` actions and arguments (no running TUI or `hc` required). |
| `ship focus <target>` | Focuses a terminal (`t7`, `host/t7`), pane ID, space (`ws:<name|idx|id>`), tab (`tab:<name|idx|id>`), agent name, or `alert` (next attention agent). |
| `ship split [-v\|-h\|--left\|--right\|--up\|--down] [--size 0.2..0.95] [--cwd dir] [--no-focus] [--] [cmd...]` | Splits caller/active pane (`-v` / right default) and runs optional command argv. |
| `ship tab [--name label] [--cwd dir] [--space target] [--no-focus] [--] [cmd...]` | Opens a new tab in caller/targeted/active space and runs optional command argv. |
| `ship ws <new\|ls\|select\|rename\|pin\|close> ...` (alias `workspace`) | Creates, lists, switches, renames, pins/unpins, or closes spaces. |
| `ship toast [--error] <message>` | Displays a floating toast banner in the live TUI. |
| `ship completion <bash\|zsh\|fish>` | Emits shell completion scripts wired to `ship __complete <context> <prefix>` for dynamic completion of subcommands, actions, space names, and base-36 terminal IDs (`t[0-9a-z]+`). |
| `ship --skill` / `ship skill` | Prints embedded `cli/skill.md` runtime orchestration guide for coding agents. |

---

## 6. Composition Root (`cmd/ship/main.go`)

- **Global Flags:** `--session`/`-s`, `--socket`, `--control-socket`, `--takeover`, `--config`/`-c`, `--theme`, `--doc`, `--json`, `--text`, `--version`/`-v`, `--skill`, `--help`/`-h` (accepted both before AND after subcommands; for `split` and `tab`, flag scanning stops at the first positional argument or `--` so flags intended for the launched command are passed through untouched; for `ws new`, `--` stops the scan; for `split`, `-h` means split-down and only `--help` prints help; unknown flags fail with exit code `2`).
- **`--help` / `-h` / `ship help`:** Prints CLI usage to `stdout` and exits `0`; unknown subcommand tokens (e.g. `ship lss`) print an error + hint to `stderr` and exit `2` instead of silently launching the TUI!
- If `--skill` or a recognized CLI subcommand is present, invokes `cli.Run(...)` without initializing a TUI terminal backend.
- For interactive TUI launch:
  1. Checks `control.CheckNested` against the target session's control socket; aborts cleanly if already mounted.
  2. Connects to `herdr-core` (`hc.Connect`).
  3. Starts `control.Listen` (acquiring exclusive session `flock`) and `termbrowser.Listen` (bound to `tb-<hash>.sock`), passing both paths—along with per-session `$XDG_STATE_HOME/ship/activity-<hash>.jsonl` and `state-<hash>.json` derived via the shared `stateDirFile` helper using `control.NormalizeKey`—into `tui.Options`.
  4. Runs `app.Run` with config watcher; on exit/signal, cleanly closes `termbrowser.Server` and `control.Server` (removing sockets and releasing `flock`).

---

## 7. Verification Requirements

- `mise exec -- task build && mise exec -- task check` passes with 0 lint/sec/vuln issues, AST budgets intact (`tui.App <= 29f/60m`, `vt.PaneVT <= 29f/155m`), all `.go` files `<= 800` LOC, and `linux/amd64`, `linux/arm64`, `darwin/arm64` cross-builds green.
- All Unix socket tests use short `os.MkdirTemp("/tmp", "sh-*")` directories (never `t.TempDir()`, preventing macOS 104-byte `sun_path` failures).
- Isolated live tests verify:
  - Single-instance lock rejection + stale-socket recovery + typed `ship.Error` round-trip over `control/`.
  - Live `ship ls`, `status`, `do`, `focus`, `split`, `tab`, `ws`, `toast`, headless `ship ls`, `completion`, and `--skill` via `cli/`.
  - `termbrowser.Server` full 8-method protocol (`hello`, `getCurrentPane`, `split`, `listPanes`, `neighbor`, `sendText`, `pasteKey`, `focusPane`), including real `terminal-browser open --split right` in isolated E2E (or full wire-protocol test matching `terminal-browser 0.19.0`'s Zod schemas!).
- Independent adversarial review by `t9v` (`LGTM` required before commit).
