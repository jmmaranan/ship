# Implementation Plan — `001-core-domain` (Root `package ship`)

## Goal

Bootstrap the greenfield **`github.com/jmmaranan/ship`** repository toolchain (`mise.toml`, `taskfile.yaml`, `.editorconfig`, strict `.golangci.yml`) in `/home/jmmaranan/workspace/ship` and implement the zero-dependency root domain package (`package ship`) specified in [spec.md](file:///home/jmmaranan/workspace/ship/specs/001-core-domain/spec.md) ([UML diagram](file:///home/jmmaranan/workspace/ship/specs/001-core-domain/diagram.html), [system architecture](file:///home/jmmaranan/workspace/ship/specs/000-system-architecture/diagram.html), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md)).

> [!IMPORTANT]
> Root `package ship` must import **only the Go standard library** (zero `require` entries in `go.mod`) and keep every hand-written `.go` file `<= 800` LOC. All `herdr-core` JSON tags and integer widths must match [hc-schema.json](file:///home/jmmaranan/workspace/ship/hc-schema.json) (`herdr-core 0.1.23+`) 1:1.

---

## Architecture & Toolchain Decisions

- **Module Name:** `module github.com/jmmaranan/ship` (`ship-herdr` remains the v1 POC; `ship` is the clean-sheet production module).
- **Toolchain & Task Runner:** Pin exact latest versions in `mise.toml` (`go = "1.27.5"`, `task = "3.55.0"`, `golangci-lint = "2.16.0"`, `"go:golang.org/x/vuln/cmd/govulncheck" = "1.11.0"`), with `taskfile.yaml` scoping all formatting, architecture, lint, security, test, and cross-compile checks.
- **Specs Organization:** Reorganized under `specs/000-system-architecture/diagram.html` and `specs/001-core-domain/{spec.md,diagram.html}` to mirror `plans/001-core-domain/plan.md`.
- **Git Repository:** Run `git init -b main` in `/home/jmmaranan/workspace/ship` during Step 0, **without creating any Git commits** until the Commander reviews the completed implementation and gives the thumbs-up.

---

## File & Dependency Topology

```mermaid
flowchart LR
  subgraph Tooling["Step 0 · Toolchain & Quality Gates"]
    MISE["mise.toml (go 1.27.5, task 3.55.0, golangci-lint 2.16.0)"]
    TASK["taskfile.yaml (fmt, layout:check, vet, lint, sec, test, check)"]
    LINT[".golangci.yml (v2 security + code smells)"]
    EC[".editorconfig"]
  end

  subgraph Root["package ship (stdlib only)"]
    ERR["error.go (146 LOC)"]
    TERM["terminal.go (385 LOC)"]
    LAY["layout.go (507 LOC)"]
    CFG["config.go (77 LOC)"]
    SVC["service.go (231 LOC)"]
  end

  subgraph Tests["Unit & Schema Tests"]
    ET["error_test.go (127 LOC)"]
    TT["terminal_test.go (749 LOC)"]
    LT["layout_test.go (358 LOC)"]
  end

  MISE --> TASK
  LINT --> TASK
  TASK --> Root
  TASK --> Tests
  SCHEMA["hc-schema.json"] -. "reflect JSON tag check" .-> TT
  SVC --> TERM
  SVC --> ERR
  ET --> ERR
  TT --> TERM
  TT --> SVC
  LT --> LAY
```

| File | Est. LOC | Responsibility | Allowed Stdlib Imports |
| :--- | ---: | :--- | :--- |
| `mise.toml` | ~8 | Pin exact versions: `go 1.27.5`, `task 3.55.0`, `golangci-lint 2.16.0`, `govulncheck 1.11.0` | — |
| `.editorconfig` | ~22 | UTF-8, LF, tabs for `*.go`/`go.mod`, 2-space indent for YAML/TOML/JSON/HTML/MD | — |
| `.golangci.yml` | ~95 | Strict `golangci-lint` v2 config targeting security (`gosec`, `bidichk`) and code smells | — |
| `taskfile.yaml` | ~85 | Standard Go project tasks (`fmt`, `vet`, `lint`, `sec`, `layout:check`, `test`, `build:cross`, `check`) | — |
| `.gitignore` | ~16 | Ignore `/bin/`, `/ship`, `*.test`, `*.out`, `coverage.*` | — |
| `go.mod` | ~3 | `module github.com/jmmaranan/ship` (`go 1.27.5`, zero external dependencies) | — |
| `error.go` | 146 | 27 `ErrorKind` constants (`hc` RPC errors + `ErrDenied`), `*Error`, `ErrorKindOf` (nested/multi-unwrap + context cancel), `IsErrorKind` | `context`, `errors`, `strings` |
| `terminal.go` | 385 | `Label*` constants, address helpers, `Terminal`/`Status`/`Foreground`/`Machine`/`Template`, triage + `ShouldAdvanceSeen` | `maps`, `path/filepath`, `slices`, `strconv`, `strings` |
| `layout.go` | 507 | `Doc*` constants, lossless `Extra` JSON (value-receiver `MarshalJSON`), `*float64` `NodeSize`, non-null slices/containers, `Find*`, `Clone` | `encoding/json`, `slices` |
| `config.go` | 77 | `Palette` (`image/color.Color`), `Keybind` (`map[string]string`), `Config`, `DefaultConfig()`, `(*Config).Clone()` | `image/color`, `maps` |
| `service.go` | 231 | `Frame*` (LE wire docs), `Stream`/`EventStream` (`Err()`), `WaitResult` (value-receiver `MarshalJSON`), `CoreClient` (incl. `ReadTerminal`, `DocDelete`, `machine.*`), `Controller` | `context`, `encoding/json` |
| `error_test.go` | 127 | Error formatting, wrapping/unwrapping, nested/multi-unwrap `ErrorKindOf`, context cancellation & `IsErrorKind` tests | `context`, `errors`, `fmt`, `testing` |
| `terminal_test.go` | 749 | Two-way `hc-schema.json` tag/type/nullability/error audit, JSON round-trips, address helpers, triage/`ShouldAdvanceSeen` matrix | `bytes`, `encoding/json`, `os`, `reflect`, `strings`, `testing` |
| `layout_test.go` | 358 | Lossless `Extra` round-trip, value-receiver `MarshalJSON`, `FocusOrder` omission, `NodeSize` validation, `Clone`, `Rect`, `Config` tests | `bytes`, `encoding/json`, `reflect`, `strings`, `testing` |

---

## Implementation Steps

### Step 0 — Bootstrap `mise.toml`, `.editorconfig`, `.golangci.yml`, and `taskfile.yaml`
- Run `git init -b main` in `/home/jmmaranan/workspace/ship` (**do not run `git add` or `git commit`** — hold all commits until the Commander gives the explicit thumbs-up).
- **`mise.toml`:** Pin exact latest SemVer versions for Go, Task, `golangci-lint`, and `govulncheck`, then run `mise trust` / `mise install`:
  ```toml
  [tools]
  go = "1.27.5"
  task = "3.55.0"
  golangci-lint = "2.16.0"
  "go:golang.org/x/vuln/cmd/govulncheck" = "1.11.0"
  ```
- **`.editorconfig`:** Enforce `charset = utf-8`, `end_of_line = lf`, `insert_final_newline = true`, `trim_trailing_whitespace = true` (disabled on `*.md`), `tab` indentation on `*.go` / `go.mod`, and `2`-space indentation on `*.{yaml,yml,toml,json,html,md}`.
- **`.golangci.yml` (`version: "2"` schema):**
  - **Formatters:** `gofmt`, `goimports` (`local-prefixes: [github.com/jmmaranan/ship]`).
  - **Security linters:** `gosec` (excluding only `G602` SSA slice-bounds false positives while keeping `G115`, `G204`, `G301`, `G302`, `G304`, `G703`, `G704` active), `bidichk`, `bodyclose`, `noctx`.
  - **Code-smell & complexity linters:** `gocritic` (`diagnostic`, `style`, `performance`, `opinionated`), `revive`, `gocyclo` (`max-complexity: 15`), `gocognit` (`max-complexity: 20`), `nestif` (`min-complexity: 4`), `funlen`, `maintidx`, `dupl`, `goconst`.
  - **Error & concurrency hygiene:** `govet` (`enable-all`, excluding `fieldalignment` noise on schema structs), `staticcheck`, `errcheck`, `errorlint`, `errname`, `nilerr`, `nilnesserr`, `copyloopvar`, `durationcheck`, `fatcontext`, `contextcheck`, `unconvert`, `unparam`, `wastedassign`, `prealloc`, `misspell`, and `nolintlint` (`require-specific: true`, `require-explanation: true` so lint suppressions can never omit a justification).
- **`taskfile.yaml` (`version: "3"`):** Declare standard tasks covering the full project lifecycle:
  - `default` → lists available tasks (`task --list`)
  - `fmt` → formats code via `golangci-lint fmt ./...` / `gofmt -w .`
  - `fmt:check` → fails if `gofmt -l .` reports any unformatted `.go` files
  - `layout:check` → enforces v2 package-layout guardrails automatically:
    1. Root `package ship` imports only Go stdlib packages (no domain-qualified imports).
    2. Every hand-written `.go` file is `<= 800` lines.
  - `vet` → `go mod verify` + `go vet ./...`
  - `lint` → `golangci-lint run ./...`
  - `sec` → security audit (`golangci-lint run --enable-only=gosec,bidichk ./...` + `govulncheck ./...`)
  - `test` → `go test -race -shuffle=on -cover ./...`
  - `build` → compiles `./...` (and `go build -trimpath -o bin/ship ./cmd/ship` once `cmd/ship` lands)
  - `build:cross` → cross-compile verification for `linux/amd64`, `linux/arm64`, and `darwin/arm64`
  - `clean` → removes `bin/` and `coverage.*`
  - `check` → runs `fmt:check`, `layout:check`, `vet`, `lint`, `sec`, `test`, and `build:cross`

### Step 1 — Scaffold `.gitignore` and `go.mod`
- Create `/home/jmmaranan/workspace/ship/.gitignore` excluding `/bin/`, `/ship`, `*.test`, `*.out`, and `coverage.*` (preserving `bin/ship` as the sole local build target per [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md#L27)).
- Create `/home/jmmaranan/workspace/ship/go.mod`:
  ```go
  module github.com/jmmaranan/ship

  go 1.27.5
  ```

### Step 2 — Implement `error.go`
- Declare `ErrorKind` and all 27 constants (matching every `hc-schema.json` RPC error plus `ErrDenied`).
- Implement `Error`:
  - `Error() string`: Formats non-empty `Op`, `Message`, wrapped `Err`, or fallback `<Kind>` cleanly without trailing colons when fields are omitted.
  - `Unwrap() error`: Returns `e.Err` so `errors.Is` / `errors.As` traverse causal chains.
- Implement `ErrorKindOf(err error) ErrorKind` (`""` when `err == nil`, walks single and multi-error `Unwrap` chains for the first `*Error` with non-empty `Kind`, returns `ErrCancelled` for `context.Canceled`/`context.DeadlineExceeded`, otherwise `ErrInternal`) and `IsErrorKind(err error, kind ErrorKind) bool`.

### Step 3 — Implement `terminal.go`
- Declare shared terminal label constants (`LabelSpace`, `LabelTab`, `LabelWhere`, `LabelSeen`, `LabelPinned`).
- Implement `<machine-name>/<terminal-id>` address helpers:
  - `SplitAddr(addr string) (machine, localID string)`: Splits on the first `'/'`; if either side is empty (e.g. malformed `"/t7"` or `"rohan/"`), returns `("", addr)` rather than producing an empty `localID`.
  - `QualifyAddr(localID, machine string) string`: Returns `localID` unchanged when `machine == ""` or `localID == ""` or `localID` already starts with `machine + "/"`; otherwise returns `machine + "/" + localID`.
  - `LocalID(id, machine string) string`: Strips leading `machine + "/"` when `machine != ""`.
- Define `CoreInfo`, `Display`, `InitialSize`, `Status`, `Foreground` (`PID int32`), `FirstMessage`, `Terminal`, `Machine`, and `Template` with exact `hc-schema.json` tags.
- Implement pure methods on `*Terminal`:
  - `Machine() string` & `LocalAddress() string`
  - `IsLive() bool`: `t != nil && t.State == "live"`
  - `IsLost() bool`: `t.IsLive() && t.PID == nil && t.Reason != nil && *t.Reason != "spawn_pending"`
  - `EffectiveCwd() string`: Prefers non-empty `t.Foreground.Cwd`, falls back to `t.Cwd`.
  - `DisplayName() string`: First non-empty trimmed value in order: `*t.Name` → `*t.Template` → `t.Foreground.Name` → `filepath.Base(t.Argv[0])` (excluding `"."` and `"/"`) → `t.Address`.
  - `SeenTurn() (uint64, bool)`: Parses `t.Labels[LabelSeen]` with `strconv.ParseUint(s, 10, 64)`; missing, empty, or invalid returns `(0, false)`.
  - `ShouldAdvanceSeen(turn uint64) bool`: Returns `true` only when `herdr.seen` is absent/invalid or `turn > seen`.
  - `IsPinned() bool`: `strings.TrimSpace(t.Labels[LabelPinned]) != ""`
  - `HasUnseenDone() bool`: Returns `true` when `SeenTurn()` exists with `t.Turn > seen`, or when `SeenTurn()` is absent and `t.Status != nil && t.Status.State == "done"` (including `Turn == 0` programs reporting `"done"`, while unreported shells with `Status == nil` remain `false`).
  - `TriageState() string`:
    1. If `t == nil`, return `"idle"`.
    2. Inspect `t.Status.State` (when `t.Status != nil`): `"blocked"` and `"error"` return immediately (never masked by `herdr.seen`); `"working"` returns `"working"`.
    3. If `t.HasUnseenDone()`, return `"done"`.
    4. Otherwise return `"idle"` (covering `seen >= Turn`, `"idle"`, or unreported shells).
  - `Clone() Terminal`: Deep-copies `Labels`, `Argv`, pointer fields, `Records`, `Foreground`, and `FirstMessage` so `Session` and `mock/` snapshots cannot alias mutable maps/slices.

### Step 4 — Implement `layout.go`
- Declare `DocHerdrApp = "herdr-app"` and `DocShipLayout = "ship-layout"`.
- Declare `NodeType` (`NodeRow`, `NodeColumn`, `NodeStack`, `NodeBlock`) and `NavDir` (`NavLeft`, `NavDown`, `NavUp`, `NavRight`).
- Define `LayoutDoc`, `Space`, `Tab`, `NodeSize` (`Weight *float64`, `Px *float64`, `WeightSize`, `PxSize`, `IsZero`, `Validate` enforced in `MarshalJSON`), `NodeContent` (`IsZero`), and `Node` (`FocusOrder []string` tagged `json:"-"`, lossless `Extra map[string]json.RawMessage` with value-receiver `MarshalJSON` and non-null `spaces`/`tabs`/container `children` arrays).
- Define `Rect` (`Empty() bool` where `W <= 0 || H <= 0`; `Contains(x, y int) bool` where `!r.Empty() && x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H`), `TilePlacement`, and `SplitDivider`.
- Implement tree lookup & deep-copy helpers:
  - `(d LayoutDoc) FindTerminal(localID string) (*Space, *Tab, *Node)`: Depth-first search returning pointers to the enclosing `Space`, `Tab`, and leaf `NodeBlock` matching `Content.Terminal == localID` (or `nil, nil, nil`).
  - `(n *Node) FindByID(nodeID string) *Node`: Recursive lookup by `Node.ID`.
  - Deep `Clone()` methods on `LayoutDoc`, `*Space`, `Tab`, and `*Node` (copying `Size`, `Content`, `Children`, `FocusOrder`, and `Extra`).

### Step 5 — Implement `config.go`
- Define `Palette` (using `image/color.Color`), `Keybind` (`Key`, `Action`, `Args map[string]string`), and `Config` (`PrefixKey`, `Theme`, `SidebarVisible`, `SidebarWidth`, `Mouse`, `AnimateSpinner`, `DimInactivePanes`, `KittyGraphics`, `ScrollbackLines`, `Keybinds`).
- Provide `DefaultConfig() Config` returning deterministic baseline settings (`PrefixKey: "ctrl+b"`, `Theme: "default"`, `SidebarVisible: true`, `SidebarWidth: 28`, `Mouse: true`, `AnimateSpinner: true`, `DimInactivePanes: true`, `KittyGraphics: true`, `ScrollbackLines: 10000`) plus `(c *Config) Clone() Config` (pointer receiver to satisfy `gocritic` `hugeParam`, nil-safe).

### Step 6 — Implement `service.go`
- Declare `FrameData`..`FrameAutomaticInput` (`0..6`, little-endian `FrameCredit`/`FrameResize`, ignore unknown future frame kinds), `StreamEvent` (`Reason`/`ExitCode`/`Signal`), `Stream` (with `Err()`), `Event`, `EventStream` (with `Err()`), and `DocSnapshot`.
- Declare `RunRequest`, `ReadResult`, `AttachRequest`, `SendRequest`, `WaitResult`, `SendResult` (with `Wait *WaitResult`), and `MachineAddRequest` with exact `hc-schema.json` JSON tags.
- Declare `CoreClient` (24 RPC/helper methods including `ReadTerminal`, `DocDelete`, non-null `DocSet` contract, and full `machine.*` lifecycle, plus `Close()`) and `ControlRequest` + `Controller`.

### Step 7 — Write Contract & Unit Tests (`error_test.go`, `terminal_test.go`, `layout_test.go`)
- **`error_test.go`:** Table-driven tests covering `Error.Error()` formatting permutations, `errors.Is`/`errors.As` unwrapping, `ErrorKindOf`, and `IsErrorKind`.
- **`terminal_test.go`:**
  1. **Two-Way `hc-schema.json` Drift Check:** Load `hc-schema.json` and assert both directions on `CoreInfo`, `Display`, `InitialSize`, `Status`, `Foreground`, `FirstMessage`, `Terminal`, `Machine` (`Machine`+`MachineView`), `Template` (`TemplateInfo`), `ReadResult`, `SendResult`, `WaitResult`, `RunRequest` (explicit `allowedOmissions`: `die_with_parent`, `timeout`, `wait`), `AttachRequest`, `SendRequest`, and `MachineAddRequest`; check critical integer widths/nullability (`Foreground.PID` `int32`, `Terminal.PID` `*uint32`, `Terminal.ExitCode` `*int32`, `Terminal.Cols` `uint16`, `Status.Progress` `*uint8`); verify every RPC error message in `methods[].errors[].message` maps to a declared `ErrorKind`.
  2. **Strict JSON Round-Trip:** Decode realistic local (`"t9s"`) and remote (`"rohan/t7"`) `Terminal`, `Machine`, `Template`, and `SendResult`/`WaitResult` JSON fixtures using `json.NewDecoder` with `DisallowUnknownFields()`, re-encode, and compare deeply (including `WaitResult.Children` serializing as `[]`).
  3. **Address & Triage Matrix:** Table-driven tests for `SplitAddr`/`QualifyAddr`/`LocalID` idempotence, `IsLost()` (`"spawn_pending"` vs. `"holder_lost"`/`"signaled"`), `DisplayName()` fallback chain (incl. `""`, `"/"`, `"."`), `SeenTurn()` (`missing != 0`), `ShouldAdvanceSeen()`, `HasUnseenDone()` (incl. `Turn == 0`), and `TriageState()` precedence.
- **`layout_test.go`:**
  1. **`herdr-app` Document Round-Trip:** Unmarshal a multi-space `LayoutDoc` containing nested `row`, `column`, `stack`, and `block` nodes; populate `FocusOrder`; marshal back to JSON and assert `focusOrder` is absent from serialized bytes while all `spaces`/`tabs`/`root` fields round-trip intact.
  2. **Deep `Clone()` Isolation:** Mutate every slice and pointer (`Spaces`, `Tabs`, `Node.Size`, `Node.Content`, `Node.Children`, `Node.FocusOrder`) on a cloned `LayoutDoc` and assert zero mutation on the original.
  3. **Geometry & Lookups:** Test `FindTerminal`, `FindByID`, and `Rect.Empty` / `Rect.Contains` edge boundaries.

### Step 8 (Optional / Deviation Sync) — Reconcile Specs & Design Diagrams
- If any struct field, receiver method, or linter constraint deviates during Steps 0–7, update [spec.md](file:///home/jmmaranan/workspace/ship/specs/001-core-domain/spec.md), [project-layout.md](file:///home/jmmaranan/workspace/ship/specs/project-layout.md), and/or [diagram.html](file:///home/jmmaranan/workspace/ship/specs/001-core-domain/diagram.html) (re-verifying any edited `.html` schematic via `self_check.py` and `verify_geometry.py`) so specs and code never drift apart.

---

## Verification Gate

`taskfile.yaml` scopes the entire verification suite (`fmt:check`, `layout:check`, `vet`, `lint`, `sec`, `test`, `build:cross`). All checks run via `mise exec -- task` and must exit `0`:

```sh
# Install/activate pinned mise tools (go 1.27.5, task 3.55.0, golangci-lint 2.16.0, govulncheck 1.11.0)
mise install

# Full automated verification gate (runs fmt:check, layout:check, vet, lint, sec, test, build:cross)
mise exec -- task check
```
