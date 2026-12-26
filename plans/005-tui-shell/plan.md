# Implementation Plan — `005-tui-shell` (`tui/`, `toml/`, `cmd/ship`)

## Goal

Implement the first interactive runnable milestone of `ship` v2 (`bin/ship2 --session ship-v2-dev`) across **`toml/`** (`github.com/BurntSushi/toml v1.6.0`), **`tui/`** (`github.com/charmbracelet/ultraviolet` + `charm.land/lipgloss/v2 v2.1.1`), and **`cmd/ship/main.go`** per [spec.md](file:///home/jmmaranan/workspace/ship/specs/005-tui-shell/spec.md) ([diagram.html](file:///home/jmmaranan/workspace/ship/specs/005-tui-shell/diagram.html), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md)).

> [!IMPORTANT]
> **Guardrails:**
> 1. **Strict inward import DAG (`task layout:check`):** `toml/` imports only stdlib, `ship`, and `BurntSushi/toml`; `tui/` production code imports only stdlib, `ship`, `ship/vt`, `ultraviolet`, `x/ansi`, and `lipgloss/v2` (zero imports of `hc/`, `toml/`, `control/`, `cli/`, `cvt`, or `tcell`); `cmd/ship` wires `ship`, `hc`, `toml`, and `tui`.
> 2. **Live `herdr-core` session isolation:** Automated tests (`HC_SESSION=ship-v2-test` / temp `XDG_STATE_HOME` + `HC_SOCKET=""`) and dogfood builds (`bin/ship2 --session ship-v2-dev`) must **never** stop or mutate the user's active `default` `herdr-core` daemon.
> 3. **Push-based peer coordination & commit gate:** `t9s` (`ship-v2-dev`) and `t9v` (`ship-v2-reviewer`) push completion reports directly via `hc send t9m "SITREP: ..."`. Every `.go` file stays `<= 800` LOC, `bin/ship2` is built via `mise exec -- task build`, and **no Git commit** is created until `t9v` stamps **FINAL LGTM** and the Commander approves.

---

## File & Dependency Topology

```mermaid
flowchart LR
  subgraph Root["Root Domain (package ship)"]
    DOM["config.go / service.go / session*.go / solve.go"]
  end

  subgraph Deps["External Dependencies"]
    BTOML["BurntSushi/toml v1.6.0"]
    UV["charmbracelet/ultraviolet"]
    LG["charm.land/lipgloss/v2 v2.1.1"]
  end

  subgraph Subpkgs["Adapter Subpackages (<= 800 LOC per file)"]
    TOML["toml/ (config, keybinds, themes, omarchy, watch)"]
    VT["vt/ (004 PaneVT & GraphicsSink)"]
    HC["hc/ (003 CoreClient & Streams)"]
    TUI["tui/ (App loop, HitMap, Surfaces, Mode 2026 flush)"]
  end

  subgraph Cmd["Composition Root"]
    MAIN["cmd/ship/main.go (bin/ship2)"]
  end

  TOML --> DOM
  TOML --> BTOML
  TUI --> DOM
  TUI --> VT
  TUI --> UV
  TUI --> LG
  MAIN --> DOM
  MAIN --> HC
  MAIN --> TOML
  MAIN --> TUI
```

| File | Est. LOC | Responsibility | Allowed Non-Stdlib Imports |
| :--- | ---: | :--- | :--- |
| `error.go` | ~148 | Add `ErrRefused ErrorKind = "refused"` for `herdr-core` self-attach refusal handling | — |
| `vt/freeze.go` & `vt/kitty_gfx.go` | +35 | Export `SyncActive()` / `ExpireTimers()` (sync timeout never drops `collapseHold`); add `HostID`/`PayloadBytes`/`DroppedShm` to `HostGraphicBatch` and `ImgW`/`ImgH` to `DirectPlacement` | `cvt`, `uv`, `x/ansi` |
| `go.mod` / `go.sum` | ~32 | Add `github.com/BurntSushi/toml v1.6.0` and `charm.land/lipgloss/v2 v2.1.1` | — |
| `taskfile.yaml` | ~255 | Extend `layout:check` for `./toml`, `./tui`, and `./cmd/ship` on Linux & `darwin/arm64` | — |
| `toml/config.go` | ~240 | `DefaultPath`, `Load`, `Decode`, `Encode`, atomic `0700`/`0600` `Save`, unknown-key rejection, partial `[[keybinds]]` override/unbind merge | `ship`, `BurntSushi/toml` |
| `toml/keybinds.go` | ~260 | `DefaultKeybinds`, `NormalizeKeySpec` (canonical modifier ordering & shifted ASCII normalization), `ValidateAction` (005 + reserved 006 actions) | `ship` |
| `toml/themes.go` | ~320 | `BuiltinThemes`, `ResolvePalette`, Rec. 709 contrast `AccentFg`, 11 built-in `image/color.Color` palettes + `"auto"` / `"default"` | `ship` |
| `toml/omarchy.go` | ~230 | XDG state/config Omarchy `colors.toml` resolver, semantic + legacy `color0..15` mapping, distinct `Focus` picker, `OmarchySignature` | `ship`, `BurntSushi/toml` |
| `toml/watch.go` | ~150 | Symlink-swap-safe stat/generation `Watch(ctx, opts)` for `config.toml` + Omarchy `colors.toml` with single-shot error reporting | `ship` |
| `toml/toml_test.go` | ~420 | `Load`/`Save` `0600` perms, unknown-key/invalid-chord `ErrInvalid`, keybind merge/unbind, all themes, Omarchy symlink swap, `Watch` | `ship`, `toml` |
| `tui/app.go` | ~430 | `TerminalBackend` (real `uv.Terminal` + headless buffer backend), `Options`, `App`, `Run`, `post` FIFO, `4ms` frame coalescer, dynamic zero-idle-CPU spinner, panic-safe terminal restore | `ship`, `vt`, `uv` |
| `tui/graphics.go` | ~380 | `hostGraphics` (`vt.GraphicsSink`), atomic 24-bit `AllocHostID`, outer Kitty `0xFFFFFF` probe, 64 MiB LRU, local-only `/dev/shm` `t=s`, direct `a=p` clip/modal-occlusion/diff, Mode 2026 flush | `vt`, `uv` |
| `tui/sync.go` | ~390 | Race-free `Subscribe` + `ListMachines` + `DocGet` (`maxSeenDocVersion` guard), empty-session shell bootstrap, `50ms` debounced CAS `DocSet` + `ErrConflict` `ForceApplyRemoteDoc` retry, deduplicated `PendingLabelSyncs` | `ship` |
| `tui/pane_runtime.go` | ~360 | Per-terminal `Stream` + `*vt.PaneVT` lifecycle, off-thread `VT.Write` + hidden-pane `SendCredit` drain, `DrainReplies` → kind `6`, focus-aware PTY resize, `1050ms`/`1550ms` one-shot sync/freeze watchdogs | `ship`, `vt` |
| `tui/surface.go` | ~220 | `Surface` & `Modal` interfaces, `Modal` stack (`PushModal`/`PopModal`), backdrop dimming, `Toast` one-shot timer & floating renderer, outer viewport splitter | `ship`, `uv`, `lipgloss/v2` |
| `tui/hitmap.go` | ~190 | `HitMap` immediate-mode Z-ordered click/wheel/drag/pane-body registry + active pointer drag capture latch | `uv` |
| `tui/topbar.go` | ~250 | 1-row `TopBar` surface: brand, machine state dot, space & numbered tab pills, `[Z]` zoom badge, `[+]` tab target, Herd counters, mode pill (`PREFIX`/`RESIZE`/`SCROLL`/`SIDEBAR`) | `ship`, `uv`, `lipgloss/v2` |
| `tui/sidebar.go` | ~380 | Responsive `Sidebar` (`SPACES` machine/space tree + `HERD` triage-sorted terminal list, Braille spinner, draggable right border, keyboard navigation mode) | `ship`, `uv`, `lipgloss/v2` |
| `tui/panes.go` | ~390 | `PaneLayer` (`SolveActiveTab`): 1-cell `SplitDivider` box-drawing & drag handles, `NodeStack` union-rect tab strips, tile headers, `PaneVT.Blit`, `IsLost`/`finished` respawn banner | `ship`, `vt`, `uv`, `lipgloss/v2` |
| `tui/input.go` | ~420 | Compiled `uv.KeyPressEvent` keymap (Kitty + legacy shifted key parity), modal/prefix/resize/scroll/sidebar dispatch, 64-key burst `SendInput` coalescing, mouse forwarding vs. scroll/word/line selection + OSC 52 copy | `ship`, `vt`, `uv`, `x/ansi` |
| `tui/actions.go` | ~340 | Canonical multiplexer actions (space/tab/split/stack/focus/swap/zoom/equalize/resize), `Keep`/`Caller`-safe `close_pane`, `herdr.seen` auto-acknowledge | `ship` |
| `tui/controller.go` | ~190 | `ship.Controller` `Execute(ctx, req)` (`"ping"`, `"status"`, `"do"`) marshaled onto single-writer loop | `ship` |
| `tui/app_test.go` | ~460 | Headless `TerminalBackend` + `mock.CoreClient`: bootstrap doc/event races, CAS `ErrConflict` recovery, hidden-pane credit drain, `1550ms` collapse-freeze integrity, zero-idle ticker stop, `Controller` under `-race` | `ship`, `mock`, `tui`, `uv` |
| `tui/render_test.go` | ~380 | `TerminalScreen` output tests: `TopBar`, `Sidebar`, nested `NodeStack` union tab header, `Modal` backdrop & direct `a=p` placement suppression/diffing, Kitty probe gating | `ship`, `mock`, `tui`, `vt`, `uv` |
| `tui/input_test.go` | ~390 | Kitty vs. legacy shifted chords (`prefix+shift+r`, `prefix+?`, `prefix+{`), sticky `ResizeMode`, `ScrollMode`, `HitMap` divider drag, double/triple-click OSC 52 selection, `Keep`/`Caller`-safe `close_pane` | `ship`, `mock`, `tui`, `uv` |
| `tui/live_hc_test.go` | ~260 | Isolated temp `HC_SESSION` end-to-end test: live `hc.Client` + headless `tui.App`, auto-spawn shell, `split_right`, PTY typing/blit, persisted `DocGet`, clean detach & temp daemon teardown | `ship`, `hc`, `tui`, `uv` |
| `cmd/ship/main.go` | ~210 | `--session`/`-s`, `--socket`, `--config`/`-c`, `--theme`, `--doc`, `--version`/`-v`, cross-session `resolveCaller` guard, `toml.Load` + `hc.Connect` + `toml.Watch` + `app.Run` | `ship`, `hc`, `toml`, `tui` |
| `cmd/ship/main_test.go` | ~180 | Flag parsing, `--version`, cross-session `$HC_TERMINAL_ID` stripping vs. same-session preservation, invalid-config exit code `2` | `main` |

---

## Implementation Steps

### Step 0 — Pin Dependencies & Extend `task layout:check` (`go.mod`, `taskfile.yaml`)
- Add `github.com/BurntSushi/toml v1.6.0` and `charm.land/lipgloss/v2 v2.1.1` to `go.mod` / `go.sum` (verifying MVS retains `ultraviolet v0.0.0-20261216112014-4a8c41abade1` and `x/ansi v0.12.1`).
- Extend `task layout:check` in [taskfile.yaml](file:///home/jmmaranan/workspace/ship/taskfile.yaml) to enforce `./toml`, `./tui`, and `./cmd/ship` import boundaries on both host Linux and `GOOS=darwin GOARCH=arm64`, alongside the `<= 800` LOC cap.

### Step 1 — `toml/` Configuration, Palettes, Omarchy & Symlink-Safe Watcher (`toml/*.go`)
- Implement `DefaultPath`, `Load`, `Decode`, `Encode`, and atomic `0700`/`0600` `Save` in `toml/config.go`, rejecting undecoded TOML keys with `*ship.Error{Kind: ship.ErrInvalid}` and merging partial `[[keybinds]]` overrides (`action = "none"` / `""` unbinds).
- Implement `DefaultKeybinds`, `NormalizeKeySpec`, and `ValidateAction` in `toml/keybinds.go`.
- Implement 11 built-in `image/color.Color` palettes + `"auto"`/`"default"` in `toml/themes.go`, XDG state/config Omarchy `colors.toml` resolution in `toml/omarchy.go`, and stat/symlink-generation `Watch` in `toml/watch.go`.
- Verify with `toml/toml_test.go`.

### Step 2 — Single-Writer `App` Loop, Atomic Mode 2026 + Kitty Compositor & `herdr-core` Sync (`tui/app.go`, `tui/graphics.go`, `tui/sync.go`, `tui/pane_runtime.go`)
- Add `ErrRefused = "refused"` to `error.go`, export `SyncActive()` / `ExpireTimers()` in `vt/freeze.go` (so `1050ms` Mode 2026 sync timeout never clears an unexpired `1500ms` `collapseHold`), and add `HostID`/`PayloadBytes`/`DroppedShm` on `vt.HostGraphicBatch` + `ImgW`/`ImgH` on `vt.DirectPlacement` in `vt/kitty_gfx.go`.
- Build `TerminalBackend` (`uvTerminalBackend` + `HeadlessBackend` with `TTY_FORCE=1`), `App.Run(ctx)` single-writer loop (`outerFocused = true` initial), mutex-guarded unbounded FIFO `a.post` slice, `scr.SetWidthMethod(ansi.GraphemeWidth)` before `Backend.Start()` (eliminating `ultraviolet`'s Mode 2027 reader data race while `App` toggles `?2027h`/`?2027l` itself), `4ms` frame coalescing timer, dynamic outer mouse (`?1002h` ↔ `?1003h`) and Kitty keyboard (`flags 7` ↔ `flags 31`) upgrades, zero-idle-CPU spinner gating, in-flight + final dirty `DocSet` flush before `bgCtx` cancel, and panic-safe terminal restoration (`scr.ShowCursor()` before `scr.Reset()`).
- Implement per-pane `paneGraphicsSink` + `hostGraphics`: lock-free 24-bit `AllocHostID` (`1..0xFFFFFD`), keep pane `KittyGraphics: false` until `0xFFFFFE` `t=d` probe confirms outer support, separate `0xFFFFFF` `t=s` probe via `vt.CreateLocalShmProbe` / `vt.CleanupDroppedShm` enabling `SetGraphicsShmEnabled(true)` strictly on local (`machine == ""`) panes, 64 MiB LRU eviction outside lock, `prevPlacements` clear on `scr.Resize`, `ImgW`/`ImgH`-proportional direct `a=p` cropping + modal/toast occlusion + synthetic `p=` diffing, and cursor-diffed `\x1b7` + `postGfxBytes` + `\x1b8` inside `TerminalScreen`'s Mode 2026 `Flush()`.
- Implement race-free `Subscribe` → `ListMachines` → `DocGet` bootstrap (`maxSeenDocVersion` reset on `Machine.ID` change + 3-refetch cap), late-connecting peer `ListMachines`+`DocGet` trigger, `Options.Reconnect` backoff / clean disconnect exit, placement labels (`herdr.space`/`herdr.tab`/`where`) on every `RunTerminal` spawn, `50ms`-debounced CAS `DocSet` with `250ms..5s` backoff retry after `AbortSave`, self-attach `ErrRefused` non-retrying placeholder, hidden-pane `SendCredit` draining, authoritative `"size"` event synchronization (`FreezeForResize` + `ResizeWithFreeze` without echoing `stream.Resize`), and `1050ms`/`1550ms` one-shot `ExpireTimers()` watchdogs.

### Step 3 — `HitMap`, Composable Surfaces, Input Modes & `ship.Controller` (`tui/surface.go` .. `tui/controller.go`)
- Implement `Surface`, `Modal` stack (with backdrop hit isolation and dimming), floating `Toast`, and reverse-Z `HitMap` with pointer-drag capture latch.
- Implement `TopBar`, `Sidebar` (`SPACES` + priority-sorted `HERD` with draggable border and keyboard focus mode), and `PaneLayer` (`SolveActiveTab` 1-cell dividers, `NodeStack` union-rect tab headers, tile headers, `PaneVT.Blit`, and `IsLost`/`finished` respawn overlay).
- Implement Kitty + legacy shifted keymap matching, prefix/resize/scroll/sidebar input modes, 64-event keystroke burst coalescing, mouse forwarding vs. scrollback/word/line selection + OSC 52 clipboard emission, `herdr.seen` auto-acknowledge, `Keep`/`Caller`-safe `close_pane`, and `App.Execute` (`ship.Controller`).

### Step 4 — Initial `cmd/ship/main.go` (`bin/ship2`) & Test Suites (`tui/*_test.go`, `cmd/ship/main_test.go`)
- Implement `cmd/ship/main.go` (`--session`, `--socket`, `--config`, `--theme`, `--doc`, `--version`) with `resolveCaller` (stripping cross-session `$HC_TERMINAL_ID`, matching `--socket` against `$HC_TERMINAL_SOCKET`/`$HC_SOCKET`, and verifying `client.GetTerminal` ownership), `Options.Reconnect` wiring to `hc.Connect`, live `toml.Watch` → `app.ReloadConfig`, and clean exit codes.
- Write `tui/app_test.go`, `tui/render_test.go`, `tui/input_test.go`, `tui/live_hc_test.go` (isolated temp `HC_SESSION`), and `cmd/ship/main_test.go`.
- Build `bin/ship2` via `mise exec -- task build` so Commander can test `bin/ship2 --session ship-v2-dev` interactively right away.

### Step 5 (Optional / Deviation Sync) — Reconcile Specs & Schematic
- Update [spec.md](file:///home/jmmaranan/workspace/ship/specs/005-tui-shell/spec.md), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md), `plans/005-tui-shell/plan.md`, and [diagram.html](file:///home/jmmaranan/workspace/ship/specs/005-tui-shell/diagram.html) if any API detail is refined during implementation or `t9v` peer review.

---

## Verification Gate

All tasks run with `HC_SESSION` isolated from `default` and must exit `0`:

```sh
mise exec -- task check
mise exec -- task build
```
