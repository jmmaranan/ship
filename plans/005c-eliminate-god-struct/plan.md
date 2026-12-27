# Implementation Plan — `005c-eliminate-god-struct` (`tui/`, `vt/`, `.golangci.yml`, `arch_test.go`)

## Goal

Eliminate the `tui.App` God struct (**`105` fields / `249` methods** across 17 files in [tui/app.go](file:///home/jmmaranan/workspace/ship/tui/app.go)) before `006` (Modals / Command Palette / Search) and `007` (Control Socket / CLI / Recipes) land, and install mechanical CI gates so no struct or receiver type can silently grow back into a God object.

> [!IMPORTANT]
> **Why `golangci-lint` missed `tui.App` (and how we close the gap):**
> - Stock `golangci-lint v2` enforces **per-function** (`funlen`, `gocyclo`, `gocognit`, `nestif`, `maintidx`), **per-file** (`revive.max-public-structs`), and **per-interface** (`interfacebloat`) limits, **not** concrete `struct` field counts or package-wide receiver method counts across multiple files. Splitting `*App` across 17 `< 740`-LOC files satisfied every function/file linter while `App` accumulated `105` fields and `249` methods.
> - We combine **`.golangci.yml` hardening** (`interfacebloat` + `revive` signature/struct rules) with a **zero-dependency `go/ast` budget verifier** (`arch_test.go` wired into `task layout:check` and `task test`) that enforces strict field-count and receiver-method-count ceilings on every package in `< 15ms` without requiring a custom-compiled `golangci-lint` plugin binary.

---

## Measured Repo Baseline & Target Ceilings

| Package / Type | Current Fields | Current Methods | Disposition & Target Ceiling |
| :--- | ---: | ---: | :--- |
| **`tui.App`** ([tui/app.go](file:///home/jmmaranan/workspace/ship/tui/app.go)) | **`105`** | **`249`** | **Refactor → `<= 18` fields, `<= 55` methods** |
| **`vt.freezeState`** ([vt/freeze.go](file:///home/jmmaranan/workspace/ship/vt/freeze.go)) | **`33`** | `0` | **Split → `freezeState` (`<= 18`) + `sbGuardState` (`<= 18`)** |
| `tui.drawerState` ([tui/drawer.go](file:///home/jmmaranan/workspace/ship/tui/drawer.go)) | `18` | `0` | Embed shared `listScroll` → `<= 16` fields |
| `tui.paneRuntime` ([tui/pane_runtime.go](file:///home/jmmaranan/workspace/ship/tui/pane_runtime.go)) | `24` | `34` | Keep (`<= 26` fields, `<= 45` methods) |
| `hc.Client` ([hc/client.go](file:///home/jmmaranan/workspace/ship/hc/client.go)) | `27` | `58` | Keep (`<= 28` fields, `<= 65` methods) |
| `ship.Session` ([session.go](file:///home/jmmaranan/workspace/ship/session.go)) | `14` | `108` | Keep (`<= 20` fields, ratchet `<= 115` methods) |
| `vt.PaneVT` ([vt/pane.go](file:///home/jmmaranan/workspace/ship/vt/pane.go)) | `29` | `149` | Keep (`<= 29` fields, ratchet `<= 155` methods) |
| `ship.Terminal` / `tui.themeTokens` / `mock.CoreClient` | `33` / `28` / `40` | `12` / `0` / `39` | Explicit data-DTO / token-table / mock allowlist (`0` controller logic) |

---

## Target `tui` Internal Architecture

All extracted types remain unexported inside `package tui` — zero new subpackages, zero changes to exported `tui.Options` / `tui.New` / `tui.App` signatures (`Run`, `Execute`, `PushModal`, `PopModal`), and zero changes to the single-writer event loop invariant.

```mermaid
flowchart TD
  APP["tui.App (<= 18 fields, <= 55 methods)<br/>Top-level coordinator & single-writer stepLoop"]
  LOOP["loopQueue (tui/loop.go)<br/>FIFO post queue, frameDirty, bgCtx, wg, quit/done"]
  TMR["timerBank (tui/timers.go)<br/>7 one-shot/dynamic timers & activeChans()"]
  COMP["outerCompositor (tui/compositor.go + graphics.go)<br/>uv.TerminalScreen, hostGraphics, cursor, outer modes, resize flags"]
  SYNC["coreSync (tui/sync.go)<br/>CoreClient, EventStream, reconnect, CAS DocGet/DocSet backoff, labels, seen"]
  PNL["panelState + listScroll (tui/panel_nav.go, sidebar.go, herd.go, drawer.go)<br/>4-panel focus, unified listScroll, folds, herd grouping, drawerState"]
  INP["inputState (tui/input.go)<br/>compiledKeymap, prefix/resize/scroll modes, modal stack, HitMap, drag, selection"]

  APP --> LOOP
  APP --> TMR
  APP --> COMP
  APP --> SYNC
  APP --> PNL
  APP --> INP
```

---

## Mechanical Lint & AST Enforcement Gates

1. **`.golangci.yml` Additions:**
   - Enable `interfacebloat` (`max: 12`, excluding `^service\.go$` where `ship.CoreClient` and `ship.Stream` mirror `herdr-core` OpenRPC / wire contracts).
   - Enable `revive` rules: `max-public-structs` (`5`), `argument-limit` (`6`), `function-result-limit` (`4`), refactoring any internal helper exceeding 6 parameters into a small parameter struct.
2. **Pure-Stdlib AST Budget Gate (`arch_test.go` + `task layout:check`):**
   - `TestArchitectureNoGodStructs` in `arch_test.go` (`package ship_test`, stdlib `go/ast` only) enforces:
     - `tui.App`: `<= 22` fields and `<= 60` methods.
     - Default max across all production structs: `<= 29` fields (with explicit data-DTO/mock allowlist only for `ship.Terminal` `<= 36` and `mock.CoreClient` `<= 45`).
     - Default max across all receiver types in `tui/`, `hc/`, `toml/`, `cmd/ship`: `<= 65` methods (`ship.Session` `<= 115`, `vt.PaneVT` `<= 155`).
   - Invoked automatically in `task layout:check` and `task test`.
