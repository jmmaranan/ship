# AGENTS.md

Guide for coding agents contributing to **ship** v2 (`module github.com/jmmaranan/ship`) — a Go terminal multiplexer TUI and CLI workspace controller for [`herdr-core`](https://github.com/herdrdev/herdr-core) (`hc`), built with Ben Johnson's Standard Package Layout over `charm.land/cvt`, `github.com/charmbracelet/ultraviolet`, and `charm.land/lipgloss/v2`.

---

## Agent & Artifact Rules

- **Never edit an approved artifact or plan:** Once the user approves a plan or artifact, do **not** call `edit_file` or `write_file` on that artifact file in the artifact directory (`<appDataDir>/brain/<conversation-id>/...`). Editing an approved artifact triggers a feedback/permission dialog that blocks incoming inter-agent messages (`hc send`) and stalls the workflow. Record any approved decisions in repo files (e.g. `plans/<milestone>/plan.md` or `specs/`) instead, leaving the approved artifact untouched.
- **Role separation:** Keep clear separation between coordination/planning, implementation/builds/tests, and independent adversarial review. The reviewer (`t9v`) is authorized to create or update `*_test.go` unit and E2E tests directly during review to lock down edge cases and regressions, reporting those test changes alongside its review findings; production non-test code stays with the implementer (`t9s`). Do not commit until the reviewer reports `LGTM` and the user directs the commit.
- **Reviewer & stress-test resource limits:** Always clean up test `paneRuntime` / `App` resources via `t.Cleanup` and verify flat memory in a single-process run (`-count=20`) before parallelizing any stress test. Cap concurrent Go `-race` test processes to **`6–8` workers** (never spawn 20–40 concurrent `-race` binaries) and wrap parallel stress/load runs in a memory-capped scope with higher OOM score so host desktop apps and agents are never OOM-killed:
  ```sh
  systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=2G -- choom -n 500 -- <cmd>
  ```
- **Pre-review local build & install:** Whenever asking the user to review a build, rebuild with `mise exec -- task build`, atomically update the user's local binary (`~/.local/bin/ship` via `install -m 0755 bin/ship2 ~/.local/bin/ship.tmp && mv -f ~/.local/bin/ship.tmp ~/.local/bin/ship`, or `mise exec -- task install`), and report `ship --version`. Official release builds (`.github/workflows/release.yml`) report the release version tag; local source builds must report the git-described / dirty source version (including `-dirty` when the working tree has uncommitted changes).
- **Keep code, comments, commit messages, and documentation professional and persona-free.**

---

## Repository & Package Map

- Root `package ship` (`*.go`) — Zero-dependency domain layer: errors (`error.go`), `hc-schema.json`-aligned terminal/machine/template types (`terminal.go`), `LayoutDoc` structs (`layout.go`), i3-style N-ary container tree (`tree.go`, `tree_ops.go`), gap-free cell solver (`solve.go`), session reducer (`session.go`, `session_ops.go`, `session_focus.go`, `session_split.go`, `session_sync.go`), config/palette (`config.go`), and `CoreClient`/`Stream`/`Controller` interfaces (`service.go`).
- `hc/` — 9-byte framed `herdr-core` wire transport, `hello` handshake, credit-conserving `Stream` & `EventStream` pumps, and JSON-RPC client.
- `mock/` — In-memory `ship.CoreClient` / `ship.Stream` / `ship.EventStream` contract doubles for deterministic tests.
- `vt/` — Virtual terminal engine (`PaneVT` over `charm.land/cvt` + `ultraviolet`): reflow & scrollback preservation, Mode 2026 collapse freeze guards, UTF-8 `REP` filter & emulator-level clamp, direct `uv.Screen` blitter, Copy-Mode links/search, Kitty graphics protocol virtualization (direct, `U=1` placeholders, local `/dev/shm` `t=s` + `t=t`), and native `uv` key/mouse/paste encoders.
- `preview/` — Pure, UI-free workspace file/dir reader (`os.OpenRoot` + `O_NOFOLLOW`), Glamour Markdown/HTML renderer, Chroma syntax highlighter, safe image decoder/half-block renderer, unified/combined git diff parser, and safe editor/OS-opener command builders.
- `tui/` — Single-writer `ultraviolet` TUI shell (`App` decomposed across `loopQueue`, `timerBank`, `outerCompositor`, `coreSync`, `panelState`, `drawerState`, `inputState`, `activityLog`, `sessionStateStore`), Bento card chrome, `SPACES`/`HERD`/`FILES`/`CHANGES` panels, `HitMap` mouse router, and Kitty graphics compositor.
- `toml/` — TOML config persistence, keybindings, built-in & Omarchy live themes.
- `control/` — Per-session single-instance file lock (`flock`) and Unix domain JSON control socket (`ship` CLI ↔ running TUI).
- `termbrowser/` — Dedicated `TERMINAL_BROWSER_TERMINAL_SOCKET` v1 host bridge for `terminal-browser --split`.
- `cli/` — CLI subcommand parser, headless `ls` fallback, embedded `skill.md`, and `bash`/`zsh`/`fish` shell completions.
- `cmd/ship/` — Binary entrypoint (`bin/ship2`) and `//go:build e2e` headless Sway + Ghostty E2E tests.
- `specs/` & `plans/` — Milestone specifications (`000`–`016` implemented), canonical TUI design specs (`specs/tui/*.md`), architecture diagrams, and implementation plans.
- `arch_test.go` — Stdlib AST budget gate enforced by `task layout:check`.

---

## TUI Design Specs & Consistency Rubrics (Mandatory for TUI Work)

All canonical TUI design specifications under `specs/tui/` double as evaluable consistency rubrics:

- [`specs/tui/modal.md`](specs/tui/modal.md) — Modal frame, borders, unified `padX = 1` content rail, spacers, `+2` item indent, workspace-grouped compact Agent Board, `confirmModal`/`activityModal`/`tabMenuModal`, scrollbars, identity-safe mouse handling, contrast, and async rollback rules.
- [`specs/tui/tabs.md`](specs/tui/tabs.md) — Tabbed-modal borderless tab strip (`hubModal`, `activityModal`), `hubTabsSpan` alignment, tab switching shortcuts, and state isolation rules.
- [`specs/tui/pane.md`](specs/tui/pane.md) — Bento pane cards, inward title bar, focus/dimming, `NodeStack` union headers (`s1:name`), split dividers, Kitty graphics clipping/occlusion, and `scroll_mode`.
- [`specs/tui/sidebar.md`](specs/tui/sidebar.md) — `SPACES`, `HERD`, `FILES`, `CHANGES`, grouped `+2` indent, working-agent spinners, display-only spacers, `listScroll`, `Esc`/`q` dismiss, and mobile bottom bar.
- [`specs/tui/tab.md`](specs/tui/tab.md) — Workspace tab bar (3-row/1-row responsive chrome, `1:name` labels, `<<`/`>>` toggles, `<`/`>` overflow arrows, mobile `▾` dropdown, zoom/close/`+`).
- [`specs/tui/theme-and-contrast.md`](specs/tui/theme-and-contrast.md) — Semantic color tokens, Omarchy themes, contrast floors (`>= 4.5` / `>= 3.0`), `icon_style`, and border styles.
- [`specs/tui/viewer-and-diff.md`](specs/tui/viewer-and-diff.md) — `FILE VIEWER` & `DIFF VIEWER` rendering, unwrapped horizontal scrollbars, `/` search, multi-file review comments, and `?2004h` Send guard.
- [`specs/tui/statusbar-and-toasts.md`](specs/tui/statusbar-and-toasts.md) — Desktop status bar, modal status bars, and floating toast contrast/occlusion rules.
- [`specs/tui/input-and-mouse.md`](specs/tui/input-and-mouse.md) — Event priority stack, Kitty CSI-u / `ShiftedCode` / lock-bit rules, `HitMap` Z-order, and `?1016h` SGR-Pixel passthrough.
- [`specs/tui/responsive.md`](specs/tui/responsive.md) — Viewport breakpoint matrix (`>= 140`, `110..139`, `80..109`, `< 80`, tiny `40x5`/`60x6`) and mobile preference preservation.

---

## Build, Test & Verification

Use `mise exec --` for pinned toolchains (`go`, `task`, `golangci-lint`, `govulncheck`):

```sh
# Local binary build with source/dirty version stamping (do NOT commit bin/ship2)
mise exec -- task build

# Atomically install local build to ~/.local/bin/ship for user review
mise exec -- task install

# Full pre-review / pre-commit gate (fmt, layout/AST budgets, vet, lint, gosec, bidichk, govulncheck, race tests, cross-builds)
mise exec -- task check

# Headless Wayland (sway) + real Ghostty E2E suite (strictly isolated)
mise exec -- task test:e2e
```

---

## Architecture, Linter & Concurrency Guardrails

1. **AST struct & method budgets (`arch_test.go`):**
   - `tui.App`: max `22` fields / `60` counted methods (free functions taking `App` / `*App` count toward `App`'s method budget).
   - Default production struct cap: max `29` fields / `65` methods, with explicit overrides (`ship.Terminal`: `36` fields, `mock.CoreClient`: `45` fields, `ship.Session`: `115` methods, `vt.PaneVT`: `155` methods; `vt.PaneVT` is at `29/29` fields — place new VT graphics/parser state on collaborators such as `vt.kittyGraphics`, never on `PaneVT`).
   - Walk covers all production packages automatically, including nested/embedded anonymous structs and cross-file type aliases.
2. **Linter caps (`.golangci.yml`):**
   - Every `.go` file `<= 800` LOC (`task layout:check`).
   - `gocyclo <= 15`, `gocognit <= 20`, `nestif <= 4`, `interfacebloat max: 12`, `revive` (`max-public-structs: 5`, `argument-limit: 6`, `function-result-limit: 4`).
   - `gosec` and `govulncheck` must pass with 0 issues across both default and `--build-tags=e2e` builds.
3. **Single-writer TUI loop & non-blocking I/O:**
   - Only `App.Run` mutates `tui` state and touches `uv.TerminalScreen`. Background goroutines post callbacks via `App.loop.post(...)`.
   - `vt.PaneVT` drains `cvt.Emulator` query replies eagerly and flushes Kitty graphics batches/replies strictly outside `PaneVT.mu`.
4. **Cross-platform builds:**
   - Keep Linux (`*_linux.go`), macOS (`*_darwin.go` / `*_darwin.s`), and fallback (`*_other.go`) pairs compiling cleanly for `linux/amd64`, `linux/arm64`, `darwin/amd64`, and `darwin/arm64`.
5. **macOS Unix socket path limit:**
   - Never bind Unix sockets inside `t.TempDir()` — use a short `os.MkdirTemp("/tmp", "sh-*")` with `t.Cleanup`.

---

## Session Isolation & Git Conventions

- **Never touch live sessions or real `~/` in tests or probes:** All live `herdr-core`, Ghostty, and `terminal-browser` tests must use an isolated temporary `HC_SESSION` (never `default`, `ship-v2`, or `ship-v2-dev`), private `HOME`, private `XDG_RUNTIME_DIR`/`XDG_CONFIG_HOME`/`XDG_DATA_HOME`/`XDG_STATE_HOME`/`XDG_CACHE_HOME`, and clean up every spawned process/daemon and `/dev/shm` object on teardown. *(Explicit exception: updating `~/.local/bin/ship` via `mise exec -- task install` when explicitly handing off a verified build for live user review per the Pre-review local build & install rule above — never during automated tests.)*
- **Signed commits:** Use Conventional Commit prefixes and signed commits (`git commit -S`). Never commit `bin/ship2` or temporary binaries (e.g. `vt.test`). Never `git push` unless explicitly ordered.
- **Keep specs in sync:** Update the relevant `specs/` files whenever behavior, protocol handling, or public APIs change.
- **GitHub Actions hardening:** Pin every `uses:` reference in `.github/workflows/` to a full 40-char commit SHA with a version comment, set `persist-credentials: false` on every `actions/checkout`, declare top-level `permissions: {}` with minimal job-level permissions, and pass `${{ ... }}` values via `env:` instead of interpolating them into shell strings.
