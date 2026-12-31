# Plan: `007` — Control Unix Socket, CLI Subcommands & `termbrowser/` Host Bridge

## Objective

Implement Milestone `007` from `specs/007-control-and-cli/spec.md` (tracked by `jmmaranan/ship#3`):
1. **`control/` subpackage:** Per-session Unix control socket (`Server` + `Client` implementing `ship.Controller`), SHA-256 macOS-safe socket paths, single-instance `flock` (`lock_unix.go` / `lock_other.go`), typed `*ship.Error` IPC round-trip, and `CheckNested`.
2. **`termbrowser/` subpackage:** Dedicated `TERMINAL_BROWSER_TERMINAL_SOCKET` v1 JSON-line host socket server (`hello`, `getCurrentPane`, `split`, `listPanes`, `neighbor`, `sendText`, `pasteKey`, `focusPane`) wired cleanly to `ship.Controller` (`tb.*` ops).
3. **`tui/` controller expansion:** `tui/control_ops.go` & `tui/control_tb.go` (`controlOps{app: a}`, **0 new fields/methods on `tui.App`**) handling `ping`, `ls`, rich `status`, `release`, CLI-parameterized `do` actions (`split_left`/`split_up`/`size`/`argv`/`cwd`/`focus`), `tb.*` ops, and injecting `TERMINAL_BROWSER_TERMINAL_SOCKET` into local spawned terminal envs.
4. **`cli/` subpackage:** Full CLI subcommand runner (`ls` with headless fallback, `status`, `do`, `commands`, `focus`, `split`, `tab`, `ws`, `toast`, `completion {bash,zsh,fish}` + `__complete`, `--skill` with embedded `cli/skill.md`), auto-JSON piped output, and deterministic exit codes.
5. **`mock/` & `cmd/ship/main.go` & `taskfile.yaml`:** Add `mock.Controller`, wire everything in `cmd/ship/main.go`, and enforce inward Ben Johnson DAG checks for `control/`, `termbrowser/`, `cli/`, and `cmd/ship` in `taskfile.yaml`.

---

## Guardrails (STRICT)

1. **AST ceilings (`arch_test.go`):**
   - `tui.App`: MUST stay at **`13/29` fields, `60/60` counted methods** (0 new fields, 0 new methods, 0 free functions taking `*App`/`App`!). All new controller logic lives on `type controlOps struct { app *App }` or existing collaborators (`*coreSync`, `*panelState`, `*inputState`).
   - `vt.PaneVT`: MUST stay at **`29/29` fields, `155/155` methods**.
   - Every new struct across `control/`, `termbrowser/`, `cli/`, `tui/` stays `<= 29` fields and `<= 65` methods.
2. **Package DAG (`taskfile.yaml` `layout:check`):**
   - `control/`, `termbrowser/`, `cli/`, `mock/`: import ONLY Go stdlib + `github.com/jmmaranan/ship`! Never import each other, `hc/`, `tui/`, `vt/`, or `toml/`.
   - `tui/`: unchanged DAG (never imports `control/`, `termbrowser/`, `cli/`, `hc/`, or `toml/`).
   - `cmd/ship`: sole composition root allowed to import `hc`, `toml`, `tui`, `control`, `termbrowser`, `cli`.
   - Zero new external dependencies in `go.mod`.
3. **File LOC & linter caps:** Every `.go` file `<= 800` LOC; `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`, `gosec` & `govulncheck` 0 issues across default + `e2e` builds; cross-compile green on `linux/amd64`, `linux/arm64`, `darwin/arm64`.
4. **Security & OS hygiene:**
   - macOS 104-byte `sun_path` limit: production socket paths hashed to `<= 96` bytes; every test socket allocated under `os.MkdirTemp("/tmp", "sh-*")` (NEVER `t.TempDir()`).
   - Atomic `0600` temp-socket bind + `os.Rename`; UID-owned `0700` dir checks; `O_NOFOLLOW` + regular-file + UID checks on `.lock`; never `chmod` `/tmp`, `/`, or `$HOME`.
   - Bounded `1 MiB` JSON request line reads (`io.LimitReader`) + per-connection deadlines + bounded concurrent worker semaphore.
   - Never set `HERDR_PANE_ID` or `TMUX` on spawned terminals; only inject `TERMINAL_BROWSER_TERMINAL_SOCKET` for local terminals when configured.
   - Never touch live `hc` sessions or real `~/` in tests; leave `/dev/shm` clean.

---

## File Plan

### 1. Build DAG & Mock (`taskfile.yaml`, `mock/`)
- `taskfile.yaml` — Add `layout:check` inward DAG enforcement for `./control`, `./termbrowser`, `./cli`, and expand `cmd/ship` allowlist to `hc|toml|tui|control|termbrowser|cli`.
- `mock/controller.go` — In-memory `mock.Controller` implementing `ship.Controller` (recording requests, programmable handler/replies) for `control/`, `termbrowser/`, and `cli/` tests.

### 2. Control Socket Subpackage (`control/`)
- `control/path.go` — `SocketPath(session, hcSocket, override)`, `DirPath()`, macOS-safe SHA-256 naming, and private dir validation.
- `control/lock_unix.go` & `control/lock_other.go` — Cross-platform non-blocking exclusive `flock` with `O_NOFOLLOW`/UID/regular-file guards (`ErrAlreadyServing`).
- `control/protocol.go` — Wire `Envelope`/`ErrorWire` types, typed `*ship.Error` encode/decode helpers, `Server` (`Listen`, bounded concurrency, atomic `0600` bind+rename, graceful `Close`), `Client` (`NewClient` implementing `ship.Controller`), and `CheckNested`.
- `control/control_test.go` — Single-instance lock contention, stale socket reclaim, typed `ship.Error` round-trip (`ErrInvalid`/`ErrNotFound`/`ErrConflict`/`ErrUnavailable`), concurrency/timeout/oversize-line rejection, `CheckNested`, short `/tmp/sh-*` paths.

### 3. Dedicated `terminal-browser` Host Bridge (`termbrowser/`)
- `termbrowser/protocol.go` — `SocketPath(session, hcSocket, override)`, `Server` (`Listen`, atomic `0600` bind+rename, `1 MiB` line cap, `7s` timeout, graceful `Close`), exact `terminal-browser` v0.19+ JSON-line schema (`hello`, `getCurrentPane`, `split`, `listPanes`, `neighbor`, `sendText`, `pasteKey`, `focusPane`), and `ship.Controller` (`tb.*`) dispatch.
- `termbrowser/proc_linux.go` & `termbrowser/proc_other.go` — Ancestor PID walker (`/proc/<pid>/stat` on Linux; safe fallback on macOS/other) for resolving caller PIDs cleanly.
- `termbrowser/termbrowser_test.go` — Full 8-method protocol contract tests (including unknown method, bad protocol version, bad JSON, ID echo verification, error envelope shape, timeout, concurrent calls, short `/tmp/sh-*` paths).

### 4. TUI Controller & Spawn Env Wiring (`tui/`)
- `tui/app.go` — Add `ControlSocket string` and `TerminalBrowserSocket string` to `tui.Options` (0 new fields on `tui.App`).
- `tui/actions_spawn.go` — Inject `TERMINAL_BROWSER_TERMINAL_SOCKET` into local `RunRequest.Env` when `a.opts.TerminalBrowserSocket != ""`; support `spawnSplitBefore` (`split_left`/`split_up`) and optional `size` weight ratio + `argv`/`cwd`/`focus` overrides.
- `tui/controller.go` — Route `Execute` through `controlOps{app: a}.execute(req)` (keeping `tui.App` at `13f/60m`).
- `tui/control_ops.go` — `ping` (with `has_terminal`), `ls` (`LSSnapshot` with spaces/tabs/panes/unmounted), expanded `status`, `release`, and CLI-parameterized `do` (`new_space`, `new_tab`, `split_*`, `focus_terminal`, `toast`).
- `tui/control_tb.go` — `tb.getCurrentPane`, `tb.split`, `tb.listPanes`, `tb.neighbor` (via `ship.SolveRects` + `ship.Navigate`), `tb.sendText` (bracketed-paste aware), `tb.pasteKey` (raw `0x16`), `tb.focusPane`.
- `tui/control_ops_test.go` — Comprehensive tests for `ping`, `ls`, `status`, `release`, `split_left`/`split_up`/`size`, `focus_terminal` (ID/name/ws/tab/alert), and all 7 `tb.*` ops + `TERMINAL_BROWSER_TERMINAL_SOCKET` spawn env propagation.

### 5. CLI Subpackage (`cli/`)
- `cli/cli.go` — `GlobalOptions`, `IsSubcommand`, `Run(ctx, args, opts, stdout, stderr) int`, auto-JSON/text output, `ship.ErrorKind` -> exit code + hint formatting, `commands`, `status`, `do`, `toast`, `skill`/`--skill`.
- `cli/commands.go` — `ls` (live + headless `CoreClient` fallback), `focus`, `split`, `tab`, `ws` (`new`/`ls`/`select`/`rename`/`pin`/`close`).
- `cli/completion.go` — `completion {bash,zsh,fish}` script generators + `__complete` dynamic candidate engine (subcommands, actions, spaces, base-36 terminal IDs `t[0-9a-z]+`).
- `cli/skill.md` — Embedded (`//go:embed skill.md`) concise runtime guide for coding agents driving `ship` v2.
- `cli/cli_test.go` — Table-driven unit tests using `mock.Controller` and `mock.CoreClient` covering every subcommand, JSON vs text output, headless `ls` fallback, flag parsing, exit codes, completions (`bash`/`zsh`/`fish` + `__complete`), and `--skill`.

### 6. Composition Root & Docs (`cmd/ship/`, `specs/`)
- `cmd/ship/main.go` & `cmd/ship/main_test.go` — Parse global flags (`--control-socket`, `--json`, `--text`, `--skill`, etc.), dispatch CLI subcommands to `cli.Run`, enforce `control.CheckNested` on TUI launch, start & teardown `control.Server` + `termbrowser.Server`, and wire paths into `tui.Options`.
- `specs/README.md` — Link `007-control-and-cli/spec.md` and mark `006` complete.

---

## Verification

- `mise exec -- task build && mise exec -- task check` (fmt, layout/AST budgets, vet, lint, gosec, bidichk, govulncheck, `-race -shuffle=on`, cross-builds `linux/amd64`, `linux/arm64`, `darwin/arm64`).
- `mise exec -- task test:e2e` (5/5 existing Ghostty E2E suites + verify live CLI control + `terminal-browser --split` integration in isolated session).
- Independent adversarial review by `t9v` (`LGTM` required before commit).
