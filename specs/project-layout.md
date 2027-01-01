# Project Layout — Ben Johnson's Standard Package Layout

`ship` v2 follows Ben Johnson's **Standard Package Layout**: dependencies are organized by **external dependency boundary** rather than horizontal MVC layers (`models/`, `views/`, `controllers/`), and all dependencies point strictly inward toward the root domain package (`package ship`).

For the visual runtime & dependency schematic, see **[000-system-architecture/diagram.html](./000-system-architecture/diagram.html)**.

---

## 1. Core Principles

1. **Root package (`package ship` at repository root) owns pure domain types, pure domain logic, and boundary interfaces:**
   - Imports **only the Go standard library** (`context`, `crypto/rand`, `encoding/hex`, `encoding/json`, `errors`, `image/color`, `maps`, `math`, `path/filepath`, `slices`, `sort`, `strconv`, `strings`).
   - Zero imports of `ultraviolet`, `lipgloss`, `cvt`, `glamour`, `chroma`, `toml`, or any subpackage in this module.
   - Defines the shared domain vocabulary (`ship.Terminal`, `ship.Status`, `ship.Machine`, `ship.Template`, `ship.LayoutDoc`, `ship.Space`, `ship.Tab`, `ship.Node`, `ship.Session`, `ship.Config`, `ship.Palette`, `ship.Error`) and service contracts (`ship.CoreClient`, `ship.Stream`, `ship.EventStream`, `ship.Controller`).
2. **Subpackages wrap external dependencies and depend inward on `package ship`:**
   - `hc/` — `herdr-core` 9-byte framed wire protocol and OpenRPC 1.3.2 JSON-RPC client (`hc-schema.json`).
   - `vt/` — Virtual terminal pane engine wrapping `charm.land/cvt` and `github.com/charmbracelet/ultraviolet` cell buffers / Kitty graphics state.
   - `preview/` — Pure, UI-free workspace file/dir reader (`os.OpenRoot` + `O_NOFOLLOW`), Markdown (`charm.land/glamour/v2` with truecolor ANSI-to-`Span` parsing and light/dark styles), HTML reader (`x/net/html`), syntax highlighter (`chroma/v2`), safe image decoder/scaler/half-block renderer (`x/image/webp`), grapheme-aware soft wrapper, and safe editor/OS-opener command builders.
   - `tui/` — Multiplexer event loop and visual surfaces over `ultraviolet` (`uv.TerminalScreen`, `uv.Buffer`, `uv.Window`) and `charm.land/lipgloss/v2`.
   - `toml/` — TOML configuration parser, `image/color` theme palettes, and live Omarchy theme loader.
   - `control/` — Per-session single-instance file lock (`flock`) and Unix domain JSON control socket (`ship` CLI ↔ running TUI).
   - `termbrowser/` — Dedicated `TERMINAL_BROWSER_TERMINAL_SOCKET` v1 host bridge for `terminal-browser --split` integration.
   - `cli/` — CLI subcommand parser, `ship do` action client, headless fallback commands, and `bash`/`zsh`/`fish` dynamic completions.
3. **Shared `mock/` subpackage for deterministic testing:**
   - Provides in-memory implementations of `ship.CoreClient`, `ship.Stream`, `ship.EventStream`, and `ship.Controller` so `tui/`, `cli/`, and `control/` run fast table-driven unit tests without spawning daemons or binding sockets.
4. **`cmd/ship/main.go` is the sole composition root:**
   - Parses process entrypoint flags, instantiates top-level concrete subpackages (`toml`, `hc`, `control`, `termbrowser`, `tui`, `cli`), wires them together via `package ship` interfaces, and manages process lifecycle (`tui/` instantiates `vt/` and uses `preview/`; `cmd/ship` does not import `vt/`, `preview/`, or `mock/`).
   - **Build convention:** Always output local binaries to `bin/ship2` (`go build -o bin/ship2 ./cmd/ship`, with `/bin/` ignored in `.gitignore`) so root `package ship` `.go` source files stay separated from compiled artifacts and local v2 builds never collide on `PATH` with v1 `ship`.

---

## 2. Directory & Dependency DAG

```text
ship/                         (package ship — stdlib only: domain types, i3 tree, session, interfaces)
├── hc-schema.json            (normative herdr-core OpenRPC 1.3.2 schema)
├── error.go                  (Error & ErrorKind taxonomy aligned with hc error.data.kind)
├── terminal.go               (Terminal, Status, Foreground, Machine, Template, herdr.* labels, addrs)
├── layout.go                 (LayoutDoc, Space, Tab, Node, lossless Extra JSON, Rect, TilePlacement, SplitDivider)
├── tree.go                   (pure i3 FocusOrder MRU, FixWeights, EqualizeWeights, Flatten)
├── tree_ops.go               (InsertOrWrapSplit, StackNode, UnstackNode, RemoveNode, SwapNodes, ResizeAdjacent/Px, Navigate, CycleStack)
├── solve.go                  (read-only fixed-Px-first cumulative-rounding SolveRects solver)
├── session.go                (Session store, crypto/rand IDs, Machine rename/forget, ApplyEvent reducer)
├── session_sync.go           (CAS save/in-flight/ForceApplyRemoteDoc, orphan adoption, PendingLabelSyncs)
├── session_ops.go            (Session read views and workspace/tab/pane/resize commands)
├── session_split.go          (targeted SplitTarget & StackTarget anchor/weight mounting)
├── session_focus.go          (ActiveCursor, SelectSpace/Tab, FocusNode/Terminal/Dir, CycleFocusedStack, zoom)
├── config.go                 (pure Config, stdlib image/color Palette, Keybind descriptors)
├── service.go                (CoreClient, Stream, EventStream, Controller interfaces & request types)
├── hc/                       (implements ship.CoreClient, ship.Stream, ship.EventStream)
├── vt/                       (PaneVT over charm.land/cvt + ultraviolet; uses ship.Display/Rect/Config)
├── preview/                  (confined file reader, markdown/html/chroma/image preview, safe opener builders)
├── toml/                     (parses config.toml + Omarchy colors.toml -> ship.Config & ship.Palette)
├── control/                  (Unix socket Server/Client wrapping ship.Controller + session flock)
├── termbrowser/              (TERMINAL_BROWSER_TERMINAL_SOCKET v1 host bridge for terminal-browser --split)
├── tui/                      (uv.TerminalScreen loop, HitMap, Surfaces/Modals; implements ship.Controller)
├── cli/                      (CLI commands & completions driving ship.Controller or ship.CoreClient)
├── mock/                     (in-memory test doubles for ship interfaces)
└── cmd/
    └── ship/
        └── main.go           (composition root wiring concrete subpackages together)
```

**Allowed import edges:**
- Every domain-facing subpackage (`hc/`, `vt/`, `toml/`, `control/`, `termbrowser/`, `tui/`, `cli/`, `mock/`) imports root `package ship`. `preview/` is a pure leaf package and imports nothing from this module (not even root `package ship`).
- `tui/` additionally imports `vt/` as its leaf virtual-terminal cell buffer and input encoder, and `preview/` for confined file viewing and safe opener builders.
- No other subpackage-to-subpackage imports are permitted (`tui/` never imports `hc/`, `toml/`, `control/`, or `termbrowser/`; `cli/` never imports `tui/` or `hc/` directly).
- `cmd/ship` imports root `package ship` and the top-level runtime subpackages (`toml/`, `hc/`, `control/`, `termbrowser/`, `tui/`, `cli/`) to wire them together (`cmd/ship` does not import `vt/`, `preview/`, or `mock/`).

---

## 3. Root Domain Files & Subpackage Responsibilities

Each file in root `package ship` defines a specific slice of the domain contract and serves distinct producers and consumers across the subpackages:

### 3.1 `error.go` — Domain Error Taxonomy (`ship.Error`, `ship.ErrorKind`)

Defines structured domain errors (`ErrNotFound`, `ErrConflict`, `ErrBlocked`, `ErrFinished`, `ErrStatusMismatch`, `ErrMachineUnknown`, `ErrUnavailable`, `ErrNeedsUpdate`, `ErrNeedsFramed`, `ErrInvalid`, `ErrInternal`) carrying `Op`, optional JSON-RPC `Code`, human `Message`, actionable `Hint`, and wrapped `Err`.

- **`hc/` (Producer):** Translates `herdr-core` JSON-RPC error envelopes (`error.code`, `error.message`, `error.data.kind`, `error.data.hint`) and framing/socket failures into `*ship.Error` values so raw wire errors never leak into callers.
- **`toml/` (Producer):** Wraps TOML syntax, keybind, and theme validation failures as `*ship.Error{Kind: ship.ErrInvalid}`.
- **`control/` (Transport):** Marshals `*ship.Error` (`Kind`, `Message`, `Hint`) over the Unix control socket and reconstructs `*ship.Error` in the CLI client so typed error semantics survive IPC.
- **`tui/` (Consumer):** Branches on `ship.IsErrorKind(err, ship.ErrConflict)` to reload and retry optimistic-CAS `DocSet` writes; inspects `ErrBlocked`, `ErrFinished`, and `Hint` to render actionable toasts and modal error banners without brittle string matching.
- **`cli/` (Consumer):** Maps `ship.ErrorKindOf(err)` to deterministic CLI exit codes and prints `Hint` to `stderr`.

### 3.2 `terminal.go` — `herdr-core` Entities, Labels & Addressing (`ship.Terminal`, `ship.Status`, `ship.Machine`, `ship.Template`)

Models live and finished `herdr-core` terminals (`Terminal`, `Status`, `Foreground`, `FirstMessage`, `Display`, `InitialSize`), connected peers (`Machine`), launchable agent/tool definitions (`Template`), shared `herdr.*`/`where` label constants, `<machine-name>/<terminal-id>` address helpers (`SplitAddr`, `QualifyAddr`, `LocalID`, e.g. `"rohan/t7"` vs. local `"t7"`), and pure triage methods (`IsLive`, `IsLost`, `TriageState`, `HasUnseenDone`, `SeenTurn`, `DisplayName`).

- **`hc/` (Producer & Consumer):** Unmarshals `terminal.list`, `terminal.get`, `terminal.run`, `templates.list`, `machines.list`, and `events.subscribe` payloads directly into `ship.Terminal`, `ship.Machine`, and `ship.Template`; serializes `ship.Display` and `ship.InitialSize` when calling `terminal.run` and `terminal.attach`.
- **`vt/` (Consumer):** Uses `ship.Display` (`Fg`, `Bg`, `Cursor`, pixel `Cell` dimensions) and terminal `Cols`/`Rows` to answer PTY terminal queries (OSC 10/11/12, CSI 14t/16t/18t) and compute Kitty graphics cell placement geometry without importing `hc/`.
- **`tui/` (Consumer & Label Mutator):** Renders pane headers, agent status badges, lost-terminal recovery prompts, the HERD triage sidebar, and the Kanban board directly from `ship.Terminal` (`DisplayName()`, `TriageState()`, `Status`, `Foreground`, `IsPinned()`); populates the Agent/Tool Launcher modal from `[]ship.Template` and the Machines modal from `[]ship.Machine`; updates `LabelSeen`, `LabelPinned`, `LabelSpace`, `LabelTab`, and `LabelWhere` via `CoreClient.SetLabels`.
- **`cli/` & `control/` (Consumer):** Formats `ship ls` and `ship status` tables/JSON, normalizes local `<terminal-id>` vs. remote `<machine-name>/<terminal-id>` arguments (e.g. `"t7"` vs. `"rohan/t7"`) via `SplitAddr`/`QualifyAddr`, and supplies dynamic terminal/machine/template candidates to shell completions.

### 3.3 `layout.go`, `tree.go` & `solve.go` — Unified N-ary Container Tree & Geometry (`ship.LayoutDoc`, `ship.Space`, `ship.Tab`, `ship.Node`, `ship.Rect`)

Split across three focused files under the 800-LOC ceiling: `layout.go` defines the `herdr-app`-compatible workspace hierarchy (`LayoutDoc` → `Space` → `Tab` → recursive `Node` of type `row`, `column`, `stack`, or `block`) with lossless `Extra` JSON preservation and viewer-local MRU `FocusOrder` (`json:"-"`); `tree.go` implements pure i3 container tree operations (`InsertOrWrapSplit`, `StackNode`, `UnstackNode`, `RemoveNode`, `FixWeights`, `ResizeAdjacent`, `Flatten`, `Navigate`, `CycleStack`, `CarryFocusOrder`); and `solve.go` implements the read-only gap-free cell rectangle solver (`SolveRects` → `[]TilePlacement`, `[]SplitDivider`).

- **`hc/` (Persistence Transport):** Reads and writes `ship.LayoutDoc` JSON documents per machine via `DocGet` / `DocSet` (`DocHerdrApp` or `DocShipLayout`); `FocusOrder` is automatically omitted from JSON while remaining intact in memory.
- **`tui/` (Primary Consumer):** Runs `SolveRects` against the active `ship.Tab.Root` for the current pane viewport `ship.Rect`, blits each solved `TilePlacement` (`uv.Window`) and `NodeStack` tab header, registers each `SplitDivider.Rect` in the frame's `HitMap` for mouse drag-resizing, and invokes pure `ship.Node` tree mutations on split, close, move, preset, stack, and directional focus actions.
- **`vt/` (Consumer):** Receives inner pane cell dimensions computed from `TilePlacement.Rect` (minus border/header chrome) to resize `PaneVT` grids and enforce multi-viewer resize-freeze guards.
- **`control/` & `cli/` (Consumer):** Queries spaces, tabs, and focused panes for `ship status` / completions and dispatches layout mutations (`new-tab`, `split`, `focus`, `move-pane`, `stack`) through `ship.Controller`.

### 3.4 `session.go` & `session_ops.go` — Pure Session Store & Event Reducer (`ship.Session`)

Aggregates per-machine `LayoutDoc` snapshots (with their CAS `uint64` versions and dirty flags), the live `map[string]ship.Terminal` index, `[]ship.Machine`, active space/tab/pane selection, and pure state transitions reconciling `ship.Event` streams (`created`, `status`, `turn`, `lost`, `finished`, `removed`, `labels`, `doc`) with the layout tree (including adopting labeled orphan terminals and pruning removed ones).

- **`tui/` (Owner):** Holds the single live `*ship.Session` on the single-writer `uv.TerminalScreen` event loop (background goroutines never mutate `Session` directly). Feeds `EventStream` notifications and user input into `Session`, renders surfaces from `Session` read views, and flushes dirty `LayoutDoc.Clone()` snapshots asynchronously via `CoreClient.DocSet`.
- **`control/` (Consumer via `tui/`):** Routes `ship do` commands onto the TUI event loop where they execute deterministically against `Session`.
- **`mock/` & Unit Tests (Consumer):** Exercises multi-machine layout reconciliation, CAS conflict recovery, and triage state transitions purely in memory with zero goroutines, sockets, or terminal I/O.

### 3.5 `config.go` — Pure Configuration & Theme Contracts (`ship.Config`, `ship.Palette`, `ship.Keybind`)

Holds decoded runtime preferences (`PrefixKey`, `Theme`, `SidebarVisible`, `SidebarWidth`, `Mouse`, `AnimateSpinner`, `DimInactivePanes`, `KittyGraphics`, `ScrollbackLines`, `IconStyle`, `PillStyle`, `LayoutMode`, `StatusBar`, `ConfirmClose`, `Notifications`, `BellOnAlert`, `BorderStyle`, `FocusColor`, `ShowTabBar`, `ToastDurationMs`, `KeepTerminals`, `DrawerWidth`), keybinding mappings, and semantic color tokens (`ship.Palette`) typed with stdlib `image/color.Color`.

- **`toml/` (Producer):** Parses `~/.config/ship/config.toml`, resolves built-in themes or live Omarchy `colors.toml` palettes into `image/color.Color` values, validates keybindings, and emits `ship.Config` + `ship.Palette` snapshots on startup and live file-watch reload.
- **`tui/` (Consumer):** Styles borders, headers, status pills, modals, and dimmed panes directly from `ship.Palette` (`image/color.Color` interoperates natively with `charm.land/lipgloss/v2` and `ultraviolet`) and configures prefix/mouse/spinner/sidebar behavior from `ship.Config`.
- **`vt/` (Consumer):** Applies `Config.ScrollbackLines` and `Config.KittyGraphics`, and derives default `ship.Display` (`Fg`, `Bg`, `Cursor`) hex strings from `ship.Palette`.
- **`cmd/ship` (Coordinator):** Loads `ship.Config` and `ship.Palette` from `toml/`, applies CLI flag overrides, and passes them into `tui/` and `vt/`.

### 3.6 `service.go` — Boundary Service Interfaces (`ship.CoreClient`, `ship.Stream`, `ship.EventStream`, `ship.Controller`)

Defines the transport-agnostic interfaces and request/response value types (`RunRequest`, `AttachRequest`, `SendRequest`, `SendResult`, `DocSnapshot`, `Event`, `StreamEvent`, `Frame*` constants) separating I/O adapters from domain consumers.

- **`hc/` (Implementer):** Implements `ship.CoreClient`, `ship.Stream` (attached PTY binary channel with `Err()`, little-endian credit/resize framing, consumer-driven `SendCredit`, defensive `TerminalSnapshot()`, and `Events()` closed before `Done()`), and `ship.EventStream` (`events.subscribe` notification stream with `Err()`, internal JSON-line credit management, defensive `InitialTerminals()`, and `Events()` closed before `Done()`).
- **`tui/` (Consumer & Implementer):** Consumes `ship.CoreClient`, `ship.Stream`, and `ship.EventStream` to drive `herdr-core` without importing `hc/`, pumps `Stream.Events()` bytes into `vt.PaneVT` and `PaneVT` encoded input back into `Stream.SendInput`, and **implements** `ship.Controller` to service live CLI control commands on the main loop.
- **`control/` (Transport Adapter):** `control.Server` exposes a `ship.Controller` (implemented by `tui/`) over the session's Unix domain socket; `control.Client` implements `ship.Controller` over that socket for `cli/`.
- **`cli/` (Consumer):** Talks to `ship.Controller` (via `control.Client`) when a live TUI holds the session lock, or talks directly to `ship.CoreClient` (via `hc.Client`) for headless subcommands when no TUI is running.
- **`mock/` (Implementer):** Implements `ship.CoreClient`, `ship.Stream`, `ship.EventStream`, and `ship.Controller` for unit tests across `tui/`, `cli/`, and `control/`.
- **`cmd/ship` (Composition Root):** Wires concrete `hc.Client`, `control.Server`/`Client`, `tui.App`, and `cli.Runner` instances to these interfaces.

---

## 4. Root File × Subpackage Matrix

| Root File | Key `package ship` Types | Implemented / Produced By | Consumed By |
| :--- | :--- | :--- | :--- |
| `error.go` | `Error`, `ErrorKind`, `IsErrorKind` | `hc/`, `toml/`, `control/`, `ship` | `tui/`, `cli/`, `control/` |
| `terminal.go` | `Terminal`, `Status`, `Foreground`, `Display`, `Machine`, `Template`, `Label*` | `hc/` | `tui/`, `vt/`, `cli/`, `control/`, `session.go` |
| `layout.go`, `tree.go`, `tree_ops.go`, `solve.go` | `LayoutDoc`, `Space`, `Tab`, `Node` (`Active`), `Rect`, `TilePlacement`, `SplitDivider`, `SolveOptions` | `ship` (i3 ops & solver), `hc/` (`DocGet`/`DocSet`) | `tui/`, `vt/`, `cli/`, `control/`, `session.go` |
| `session.go`, `session_sync.go`, `session_ops.go`, `session_split.go`, `session_focus.go` | `Session`, `MachineDoc` (`MachineID`), `SplitSpec`, `LabelSync`, `DocNotice` | `ship` (pure reducer), owned by `tui/` | `tui/`, `control/` (via `Controller`), tests |
| `config.go` | `Config`, `Palette` (`color.Color`), `Keybind` | `toml/`, `cmd/ship` | `tui/`, `vt/` |
| `service.go` | `CoreClient`, `Stream`, `EventStream`, `Controller`, `*Request` | `hc/` (`CoreClient`, streams), `tui/` & `control/` (`Controller`), `mock/` | `tui/`, `cli/`, `control/`, `cmd/ship` |

---

## 5. Engineering Guardrails

- **Zero circular dependencies:** Subpackages depend inward on `package ship` (plus `tui/` → `vt/` for leaf terminal buffers), never sideways across sibling adapters.
- **File-size ceiling:** Keep every hand-written `.go` file `<= 800` LOC. Split large vertical surfaces by component (`tui/pane`, `tui/sidebar`, `tui/modals`) rather than creating horizontal God files.
- **Incremental verification:** Each specification milestone must compile and pass `mise exec -- task check` (`fmt:check`, `layout:check`, `vet`, `golangci-lint`, `gosec`/`govulncheck`, `go test -race`, and cross-OS builds) before moving to the next milestone.
