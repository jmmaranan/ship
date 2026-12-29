# 001: Core Domain Structs & Interfaces (`package ship`)

## Objective

Bootstrap the repository toolchain and implement the root domain package (`package ship`) with **zero external dependencies** (Go standard library only). This specification establishes the shared data structures, error taxonomy, shared `herdr-core` / `herdr-app` schema contracts, and service interfaces used by every subpackage (see **[project-layout.md](../project-layout.md)** for full dependency rules).

---

## Scope & Files to Create

```text
/home/jmmaranan/workspace/ship/
├── mise.toml           (pins go 1.27.5, task 3.55.0, golangci-lint 2.16.0, govulncheck 1.11.0)
├── .editorconfig       (UTF-8, LF, Go tabs, 2-space config/doc indentation)
├── .golangci.yml       (strict golangci-lint v2 config: security & code smells)
├── taskfile.yaml       (fmt, layout:check, vet, lint, sec, test, build:cross, check)
├── .gitignore          (ignores /bin/, /ship, *.test, *.out, coverage.*)
├── go.mod              (module github.com/jmmaranan/ship, go 1.27.5)
├── error.go            (ship.Error + ErrorKind taxonomy matching hc data.kind)
├── terminal.go         (Terminal, Status, Foreground, Machine, Template, labels, addr helpers)
├── layout.go           (HerdrAppDoc-compatible LayoutDoc, Space, Tab, Node, Rect, SplitDivider)
├── config.go           (pure Config, Palette using stdlib image/color.Color, Keybind types)
├── service.go          (CoreClient, Stream, EventStream, Controller interfaces & param/result types)
├── error_test.go       (unit tests for Error formatting, unwrapping, ErrorKindOf/IsErrorKind)
├── terminal_test.go    (hc-schema.json tag audit, address helpers, triage rules, JSON round-trips)
└── layout_test.go      (herdr-app LayoutDoc round-trip, FocusOrder omission, Clone isolation, Rect)
```

### How Subpackages Interact with These Root Files

- **`error.go`:** Produced by `hc/` (mapping JSON-RPC `error.data.kind`/`hint`) and `toml/` (config validation), transported across IPC by `control/`, and consumed by `tui/` (CAS `ErrConflict` retries, actionable error toasts) and `cli/` (exit codes & `stderr` hints).
- **`terminal.go`:** Unmarshaled/sent by `hc/` (`Terminal`, `Status`, `Foreground`, `Display`, `Machine`, `Template`); consumed by `vt/` (`Display` colors/cell metrics & dimensions), `tui/` (pane chrome, HERD triage, Kanban board, Launcher/Machines modals, `herdr.*`/`where` label updates), and `cli/` (`ship ls`, `ship status`, `<machine-name>/<terminal-id>` resolution, completions).
- **`layout.go`:** Persisted as JSON via `hc/` (`DocGet`/`DocSet`, omitting viewer-local `FocusOrder`); solved and mutated by `tui/` (`TilePlacement` pane windows, `SplitDivider` drag targets in `HitMap`, split/stack/focus operations); used by `vt/` for inner pane sizing and by `control/` + `cli/` for workspace/tab/pane inspection and mutations.
- **`config.go`:** Produced by `toml/` (TOML config + built-in/Omarchy themes using stdlib `image/color.Color`); consumed by `tui/` (`lipgloss/v2` + `ultraviolet` styling, prefix/sidebar/mouse options) and `vt/` (scrollback limit, Kitty graphics toggle, default `Display` colors).
- **`service.go`:** Implemented by `hc/` (`CoreClient`, `Stream`, `EventStream`), `tui/` & `control/` (`Controller` over the session Unix socket), and `mock/` (in-memory test doubles); consumed by `tui/` and `cli/`, and wired together in `cmd/ship/main.go`.

> **Note:** Pure i3 tree mutation algorithms (`InsertOrWrapSplit`, `FixWeights`, `ResizeAdjacent`, `Flatten`, `Navigate`, `SolveRects`) and `Session` event reduction (`session.go`) are specified in **`002-i3-layout-tree/spec.md`** so `001-core-domain/spec.md` stays declarative and focused strictly on core types and contracts.

---

## 1. Error Taxonomy (`error.go`)

Following Ben Johnson's `Error` pattern and mirroring `herdr-core` JSON-RPC `error.data.kind` (`hc-schema.json`):

```go
package ship

type ErrorKind string

const (
	ErrAlreadyAdded          ErrorKind = "already_added"
	ErrBlocked               ErrorKind = "blocked"
	ErrCancelled             ErrorKind = "cancelled"
	ErrConfig                ErrorKind = "config"
	ErrConflict              ErrorKind = "conflict"        // doc.set optimistic version mismatch
	ErrDenied                ErrorKind = "denied"          // permission denied (upstream herdr-core head)
	ErrEditFailed            ErrorKind = "edit_failed"
	ErrFinished              ErrorKind = "finished"        // terminal already exited
	ErrHCMissing             ErrorKind = "hc_missing"
	ErrIncompatible          ErrorKind = "incompatible"
	ErrInternal              ErrorKind = "internal"
	ErrInvalid               ErrorKind = "invalid_params"
	ErrInvalidTemplate       ErrorKind = "invalid_template"
	ErrIO                    ErrorKind = "io"
	ErrLive                  ErrorKind = "live"
	ErrMachineUnknown        ErrorKind = "machine_unknown"
	ErrNameTaken             ErrorKind = "name_taken"
	ErrNeedsFramed           ErrorKind = "needs_framed"
	ErrNeedsTarget           ErrorKind = "needs_target"
	ErrNeedsUpdate           ErrorKind = "needs_update"
	ErrNotFound              ErrorKind = "not_found"
	ErrNotText               ErrorKind = "not_text"
	ErrSpawnFailed           ErrorKind = "spawn_failed"
	ErrStatusMismatch        ErrorKind = "status_mismatch" // terminal.send `if` guard did not match
	ErrUnavailable           ErrorKind = "unavailable"
	ErrUnreachable           ErrorKind = "unreachable"
	ErrUnsupportedGeneration ErrorKind = "unsupported_generation"
)

type Error struct {
	Kind    ErrorKind // Machine-readable category
	Op      string    // Logical operation (e.g. "hc.DocSet", "layout.Split")
	Code    int       // Optional JSON-RPC code when originating from hc
	Message string    // Human-readable summary
	Hint    string    // Optional actionable recovery hint from hc
	Err     error     // Wrapped underlying error
}

func (e *Error) Error() string
func (e *Error) Unwrap() error
func ErrorKindOf(err error) ErrorKind
func IsErrorKind(err error, kind ErrorKind) bool
```

---

## 2. `herdr-core` Domain Types & Shared Label Contract (`terminal.go`)

`terminal.go` models the runtime entities owned by `herdr-core` (`hc`), the shared terminal label keys used across `herdr-app`, `hc ls`, and `ship`, and `<machine-name>/<terminal-id>` address helpers. All JSON tags and integer widths match `hc-schema.json` (`herdr-core` `0.1.23+`) exactly.

### Shared Terminal Label Constants

```go
const (
	// Canonical terminal labels shared between herdr-app, hc ls, and ship.
	// Do NOT add private per-prompt ship.* terminal labels.
	LabelSpace  = "herdr.space"  // Format: "<space-id>" on that machine (e.g. "sp-a1b2c3")
	LabelTab    = "herdr.tab"    // Format: "<tab-id>" on that machine (e.g. "tb-d4e5f6")
	LabelWhere  = "where"        // Format: "<Space Name> / <Tab Name>" displayed by `hc ls` (e.g. "ship / build")
	LabelSeen   = "herdr.seen"   // Format: base-10 uint64 last-seen turn (e.g. "4"); missing != "0"
	LabelPinned = "herdr.pinned" // Non-empty value marks terminal pinned across viewers (e.g. "1")
)
```

### Address Helpers (`<terminal-id>` vs. `<machine-name>/<terminal-id>`)

`hc` addresses local terminals by bare `<terminal-id>` (e.g. `"t7"`, `"t9s"`) and terminals on linked remote peer machines (`hc machine add <machine-name> <ssh-target>`) as `<machine-name>/<terminal-id>` (e.g. `"rohan/t7"`), whereas per-machine layout documents (`doc.get`/`doc.set` with `on: "<machine-name>"`) and `herdr.space`/`herdr.tab` labels always store **unqualified `<terminal-id>` values** local to that machine:

- `SplitAddr(addr string) (machine, localID string)` — splits `"<machine-name>/<terminal-id>"` on the first `'/'` into `("<machine-name>", "<terminal-id>")`; bare `"<terminal-id>"` or malformed strings with an empty side (e.g. `"/t7"`, `"rohan/"`) return `("", addr)`.
- `QualifyAddr(localID, machine string) string` — joins `("<terminal-id>", "<machine-name>")` into `"<machine-name>/<terminal-id>"` when `machine != ""`, or returns `"<terminal-id>"` for local terminals (e.g. `("t7", "rohan")` → `"rohan/t7"`; idempotent if already prefixed).
- `LocalID(id, machine string) string` — strips a leading `<machine-name>/` prefix when `machine != ""` (e.g. `("rohan/t7", "rohan")` → `"t7"`).

### Struct Catalog (`hc-schema.json` Exact Alignment)

- **`CoreInfo`:** Permanent daemon identity (`ID`, `Name`) returned by `herdr-core` during the initial `hello` handshake (`CoreClient.HelloInfo()`).
- **`Display`:** Viewer foreground/background/cursor hex colors (`"#rrggbb"`) and optional `[width_px, height_px]` cell pixel dimensions sent on `terminal.run`, `terminal.attach`, and `FrameFacts` so `herdr-core` and `vt/` can answer terminal color and pixel-size queries (OSC 10/11/12, CSI 14t/16t) before or during attachment.
- **`InitialSize`:** Initial `(Cols, Rows)` PTY grid size passed to `terminal.run` so newly spawned programs start at the pane's exact dimensions instead of `hc`'s headless default (`200×120`).
- **`Status`:** An **OSC 7501 Program Status Protocol** record emitted by coding agents and tools (`State`: `"idle"`, `"working"`, `"done"`, `"blocked"`, `"error"`; optional `Kind`: `"permission"`, `"question"`, `"auth"`; `Progress` `0..100`; `App`, `Title`, `Message`). Drives HERD triage badges, Kanban columns, and alert notifications.
- **`Foreground`:** Snapshot of the PTY's active foreground process group leader (`PID` as `int32` per `hc-schema.json`, executable `Name`, `Argv`, and live `Cwd`). Used by `tui/` for automatic pane titles and spawning sibling panes in the active directory (`EffectiveCwd()`).
- **`FirstMessage`:** Tracks delivery of an initial task/message sent at launch (`Sent`, `Reason`, `Started`, `Turn`), mirroring `hc-schema.json`'s `Terminal.first_message`.
- **`Terminal`:** Authoritative metadata snapshot of one `herdr-core` terminal (`live` or `finished`), combining process lifecycle (`PID`, `ExitCode`, `Signal`, `Reason`, `Keep`, `Rm`), dimensions, `Labels`, prompt `Turn` counter, active `Status` / multi-app `Records`, `Parent` / `Template` lineage, and `Foreground` process info.
- **`Machine`:** Profile and live connection state of a linked remote `herdr-core` host (`hc-schema.json` `Machine` / `MachineView`), including its local alias (`Name`, e.g. `"rohan"`), SSH/command `Target`, `State` (`"connecting"`, `"connected"`, `"needs_login"`, `"unreachable"`), failure `Why`, `Temporary` sandbox flag, and systemd logout-linger status.
- **`Template`:** Launchable agent or tool template returned by `templates.list` (`hc-schema.json` `TemplateInfo`: `Name`, `Description`, `Command`, and optional parse/config `Error`). Populates `tui/`'s Agent/Tool Launcher modal and CLI completions.

```go
// CoreInfo identifies the connected herdr-core daemon instance (from hello).
type CoreInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Display reports viewer colors and cell pixel dimensions for terminal query replies.
type Display struct {
	Fg     *string    `json:"fg,omitempty"`     // "#rrggbb"
	Bg     *string    `json:"bg,omitempty"`     // "#rrggbb"
	Cursor *string    `json:"cursor,omitempty"` // "#rrggbb"
	Cell   *[2]uint32 `json:"cell,omitempty"`   // [width_px, height_px]
}

// InitialSize sets the starting PTY dimensions on terminal.run.
type InitialSize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// Status represents an OSC 7501 Program Status Protocol record.
type Status struct {
	State    string  `json:"state"`              // "idle", "working", "done", "blocked", "error"
	Kind     *string `json:"kind,omitempty"`     // "permission", "question", "auth"
	Progress *uint8  `json:"progress,omitempty"` // 0..100
	App      string  `json:"app,omitempty"`
	Title    string  `json:"title,omitempty"`
	Message  string  `json:"msg,omitempty"`
}

// Foreground represents the active foreground process group leader (PID is int32 in hc-schema.json).
type Foreground struct {
	PID  int32    `json:"pid"`
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd"`
}

// FirstMessage tracks initial prompt delivery on a newly spawned agent terminal.
type FirstMessage struct {
	Sent    bool    `json:"sent"`
	Reason  *string `json:"reason,omitempty"`
	Started *bool   `json:"started,omitempty"`
	Turn    *uint64 `json:"turn,omitempty"`
}

// Terminal is the full herdr-core terminal record (hc-schema.json #/components/schemas/Terminal).
type Terminal struct {
	Address       string             `json:"address"`
	Name          *string            `json:"name,omitempty"`
	Labels        map[string]string  `json:"labels"`
	Argv          []string           `json:"argv"`
	Cwd           string             `json:"cwd"`
	State         string             `json:"state"` // "live" or "finished"
	CreatedMs     uint64             `json:"created_ms"`
	FinishedMs    *uint64            `json:"finished_ms,omitempty"`
	Screen        string             `json:"screen"` // "exact" or "inexact"
	Cols          uint16             `json:"cols"`
	Rows          uint16             `json:"rows"`
	PID           *uint32            `json:"pid,omitempty"`
	ExitCode      *int32             `json:"exit_code,omitempty"`
	Signal        *int32             `json:"signal,omitempty"`
	Reason        *string            `json:"reason,omitempty"`
	Keep          bool               `json:"keep,omitempty"`
	DieWithParent bool               `json:"die_with_parent,omitempty"`
	Notify        bool               `json:"notify,omitempty"`
	Rm            bool               `json:"rm,omitempty"`
	Identity      string             `json:"identity,omitempty"`
	Title         string             `json:"title,omitempty"`
	Turn          uint64             `json:"turn,omitempty"`
	Reported      bool               `json:"reported,omitempty"`
	Status        *Status            `json:"status,omitempty"`
	StatusMs      *uint64            `json:"status_ms,omitempty"`
	Records       map[string]*Status `json:"records,omitempty"`
	Parent        *string            `json:"parent,omitempty"`
	Template      *string            `json:"template,omitempty"`
	Submit        *string            `json:"submit,omitempty"`
	Stop          *string            `json:"stop,omitempty"`
	PasteGapMs    *uint64            `json:"paste_gap_ms,omitempty"`
	Foreground    *Foreground        `json:"foreground,omitempty"`
	FirstMessage  *FirstMessage      `json:"first_message,omitempty"`
}

// Machine represents a linked remote herdr-core host (hc-schema.json Machine / MachineView).
type Machine struct {
	Name                    string  `json:"name"`
	Target                  string  `json:"target"`
	ID                      string  `json:"id"`
	Host                    string  `json:"host"`
	Version                 string  `json:"version"`
	State                   string  `json:"state,omitempty"` // "connecting", "connected", "needs_login", "unreachable"
	Why                     *string `json:"why,omitempty"`
	SinceMs                 *uint64 `json:"since_ms,omitempty"`
	Session                 *string `json:"session,omitempty"`
	Via                     bool    `json:"via,omitempty"`
	Temporary               bool    `json:"temporary,omitempty"`
	KeepsRunningAfterLogout *bool   `json:"keeps_running_after_logout,omitempty"`
	LogoutLingerUser        *string `json:"logout_linger_user,omitempty"`
}

// Template represents a launchable agent/tool template from templates.list (TemplateInfo).
type Template struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Command     string  `json:"command"`
	Error       *string `json:"error,omitempty"`
}
```

### Required Pure Methods on `*Terminal`

- `Machine() string` & `LocalAddress() string` (via `SplitAddr(t.Address)`)
- `IsLive() bool` (`t != nil && t.State == "live"`)
- `IsLost() bool` (`t.IsLive() && t.PID == nil && t.Reason != nil && *t.Reason != "spawn_pending"`)
- `EffectiveCwd() string` (`Foreground.Cwd` if non-empty, else `Cwd`)
- `DisplayName() string` (`Name` → `Template` → `Foreground.Name` → `filepath.Base(Argv[0])` excluding `"."`/`"/"` → `Address`)
- `SeenTurn() (uint64, bool)` — parses `Labels[LabelSeen]` as base-10 `uint64`; missing/empty returns `(0, false)` (missing is NOT turn 0).
- `ShouldAdvanceSeen(turn uint64) bool` — returns `true` only when `herdr.seen` is absent/invalid or `turn > seen` (reduces concurrent viewer races that would move `herdr.seen` backwards).
- `IsPinned() bool` — `strings.TrimSpace(t.Labels[LabelPinned]) != ""`
- `HasUnseenDone() bool` — returns `true` when `SeenTurn()` is present and `Turn > seen`, or when `SeenTurn()` is absent and `Status.State == "done"` (including `Turn == 0` programs reporting `"done"`, while unreported shells with `Status == nil` remain `false`). Note: because `herdr-core` emits `"status"` before `"turn"`, a completed turn can briefly read `"idle"` until its paired `"turn"` event arrives.
- `TriageState() string` — returns effective triage state (`"blocked"` and `"error"` always win; `"working"` next; `"done"` when `HasUnseenDone()`; `"idle"` once `seen >= Turn`). Same `"status"`-before-`"turn"` transient applies.
- `Clone() Terminal` — deep-copies `Labels`, `Argv`, all pointer fields, `Records`, `Foreground`, and `FirstMessage`.

---

## 3. Unified Layout Document Types (`layout.go`)

Matches `herdr-app`'s `Document` JSON schema (`doc("herdr-app")`) 1:1 while embedding ephemeral viewer-local MRU focus tracking (`json:"-"`).

### Layout Terminology Mapping

`herdr-core` (`hc`) itself has no built-in workspace, tab, or pane structs — it manages flat `Terminal` processes, string `Labels`, and named JSON documents (`doc.get` / `doc.set`). Workspace and pane hierarchy comes from `herdr-app`'s JSON layout document and i3's unified container tree (`struct Con`):

| Concept                     | `package ship` Type (`layout.go`)                           | Runtime Counterparts                                                                                           |
| :-------------------------- | :---------------------------------------------------------- | :------------------------------------------------------------------------------------------------------------- |
| **Workspace**               | `ship.Space` (`Name`, `Folder`, `Tabs`)                     | Tagged on terminals via `Labels["herdr.space"]`                                                                |
| **Tab**                     | `ship.Tab` (`Name`, `Root *Node`)                           | Tagged on terminals via `Labels["herdr.tab"]`                                                                  |
| **Split / Stack Container** | Interior `ship.Node` (`NodeRow`, `NodeColumn`, `NodeStack`) | Holds `2..N` child `*Node`s (`Content == nil`)                                                                 |
| **Pane**                    | Leaf `ship.Node` (`NodeBlock`)                              | `Content.Terminal` holds `<terminal-id>`; solved per frame into `ship.TilePlacement`; rendered via `vt.PaneVT` |

```go
// Document names stored in herdr-core via doc.get / doc.set (scoped per machine via `on`).
const (
	// DocHerdrApp is the shared workspace/tab/pane layout document read and written by herdr-app.
	DocHerdrApp = "herdr-app"
	// DocShipLayout is an isolated fallback/dogfood document key storing the identical LayoutDoc JSON schema
	// when running side-by-side without mutating herdr-app's live document.
	DocShipLayout = "ship-layout"
)

type NodeType string

const (
	NodeRow    NodeType = "row"    // i3 L_SPLITH: children arranged left -> right
	NodeColumn NodeType = "column" // i3 L_SPLITV: children arranged top -> bottom
	NodeStack  NodeType = "stack"  // i3 L_TABBED/L_STACKED: children share rect under header bar
	NodeBlock  NodeType = "block"  // Leaf Pane holding Content.Terminal
)

type NavDir uint8

const (
	NavLeft NavDir = iota
	NavDown
	NavUp
	NavRight
)

type LayoutDoc struct {
	Spaces []Space                    `json:"spaces"`
	Extra  map[string]json.RawMessage `json:"-"`
}

type Space struct {
	ID     string                     `json:"id"`
	Name   string                     `json:"name"`
	Folder string                     `json:"folder"`
	Pinned bool                       `json:"pinned,omitempty"`
	Tabs   []Tab                      `json:"tabs"`
	Extra  map[string]json.RawMessage `json:"-"`
}

type Tab struct {
	ID    string                     `json:"id"`
	Name  string                     `json:"name"`
	Root  *Node                      `json:"root"`
	Extra map[string]json.RawMessage `json:"-"`
}

type NodeSize struct {
	Weight *float64                   `json:"weight,omitempty"`
	Px     *float64                   `json:"px,omitempty"`
	Extra  map[string]json.RawMessage `json:"-"`
}

func WeightSize(w float64) *NodeSize
func PxSize(px float64) *NodeSize
func (s *NodeSize) IsZero() bool
func (s *NodeSize) Validate() error

type NodeContent struct {
	Terminal string                     `json:"terminal,omitempty"` // Unqualified "<terminal-id>" on the Space's machine (e.g. "t7")
	Extra    map[string]json.RawMessage `json:"-"`
}

func (c *NodeContent) IsZero() bool

type Node struct {
	ID       string       `json:"id"`
	Type     NodeType     `json:"type"`
	Title    string       `json:"title,omitempty"`
	Size     *NodeSize    `json:"size,omitempty"`
	Content  *NodeContent `json:"content,omitempty"`
	Children []*Node      `json:"children,omitempty"`

	// FocusOrder is the viewer-local MRU child ID order (i3 focus_head).
	// FocusOrder[0] is the active visible child when Type == NodeStack.
	// Never serialized to herdr-core layout docs.
	FocusOrder []string `json:"-"`
	// Extra preserves unknown herdr-app JSON keys losslessly across round-trips.
	Extra map[string]json.RawMessage `json:"-"`
}

// Rect is a cell-coordinate rectangle on the terminal screen.
type Rect struct {
	X, Y, W, H int
}

func (r Rect) Empty() bool
func (r Rect) Contains(x, y int) bool

// TilePlacement is a read-only solved visible pane/stack rectangle produced by SolveRects
// (unlike i3's mutable in-place con->rect, keeping Node pure and viewer-independent).
type TilePlacement struct {
	NodeID       string
	TerminalAddr string   // Qualified "<machine-name>/<terminal-id>" or local "<terminal-id>" (e.g. "rohan/t7" or "t7")
	Rect         Rect     // Outer tile bounds in terminal cells (including header/border chrome)
	StackNodeID  string   // Non-empty if inside a NodeStack
	StackMembers []string // Child NodeIDs when rendered inside a NodeStack header
	ActiveID     string
}

// SplitDivider is a solved 1-cell border between Children[Index] and Children[Index+1] of ParentID,
// emitted by SolveRects so tui/ can register mouse drag-resize hit targets directly in HitMap.
type SplitDivider struct {
	ParentID  string
	Index     int
	Axis      NodeType // NodeRow (vertical divider line) or NodeColumn (horizontal divider line)
	Rect      Rect
	SpanCells int      // Total cells shared along Axis by the parent container
}
```

Include `FindTerminal(localID string) (*Space, *Tab, *Node)` and `(*Node).FindByID(nodeID string) *Node` lookup helpers (noting returned `*Space`/`*Tab` pointers alias slice elements), value-receiver `MarshalJSON` (so `encoding/json` invokes them on non-addressable values for `LayoutDoc`, `Space`, `Tab`, `NodeSize`, `NodeContent`, and `Node`), `UnmarshalJSON` preserving `Extra` maps, non-null `"spaces":[]`/`"tabs":[]` slices and container `"children":[]`, JSON `null` document decoding, `NodeSize.Validate()` enforcement during `MarshalJSON`, `Node.MarshalJSON` omitting zero `Size`/`Content`, and deep `Clone()` methods on `LayoutDoc`, `*Space`, `Tab`, and `*Node` (including `*float64` sizing pointers and `Extra` byte slices).

---

## 4. Pure Config & Theme Types (`config.go`)

Uses standard library `image/color.Color` so `toml/`, `tui/`, and `lipgloss/v2` share colors without importing any TUI library in root `package ship`:

```go
type Palette struct {
	Name       string
	Bg         color.Color // nil means terminal default background
	Surface    color.Color
	SurfaceHi  color.Color
	Border     color.Color
	Focus      color.Color
	Accent     color.Color
	AccentFg   color.Color
	Text       color.Color
	Subtext    color.Color
	Muted      color.Color
	Green      color.Color
	Yellow     color.Color
	Red        color.Color
	Blue       color.Color
}

type Keybind struct {
	Key    string
	Action string
	Args   map[string]string
}

type Config struct {
	PrefixKey        string // e.g. "ctrl+b" or "ctrl+a"
	Theme            string // built-in name, "terminal", or "omarchy"
	SidebarVisible   bool
	SidebarWidth     int
	Mouse            bool
	AnimateSpinner   bool
	DimInactivePanes bool
	KittyGraphics    bool
	ScrollbackLines  int
	Keybinds         []Keybind
}

func DefaultConfig() Config
func (c *Config) Clone() Config
```

---

## 5. Boundary Service Interfaces (`service.go`)

`service.go` defines the transport-agnostic interfaces and request/response value structs that decouple I/O subpackages (`hc/`, `control/`) from domain consumers (`tui/`, `cli/`) and test doubles (`mock/`).

### Struct & Interface Catalog

- **`Frame*` constants & `StreamEvent`:** Represents one decoded binary frame arriving on an attached PTY channel from `herdr-core` (`FrameData` raw terminal output bytes, `FrameResize` server-side replacement-paint dimensions, or `FrameClose` stream termination reason). Produced by `hc/`'s read loop; consumed by `tui/` to feed `vt.PaneVT`.
- **`Stream` (interface):** Bidirectional handle to a single attached `herdr-core` terminal (`terminal.attach`). Carries output frames via `Events()`, replenishes flow-control byte credits (`SendCredit`), and sends user/automatic keystrokes (`SendInput`, `SendAutomaticInput`), resize frames (`Resize`), focus transitions (`Focus`), and viewer color/pixel metrics (`SendFacts`). Implemented by `hc/` and `mock/`.
- **`Event` & `EventStream` (interface):** Represents the real-time session event feed (`events.subscribe`). `EventStream` provides the atomic initial snapshot (`InitialSeq`, `InitialTerminals`) followed by live `Event` deltas (`created`, `lost`, `restarted`, `keep`, `finished`, `removed`, `status`, `turn`, `title`, `labels`, `size`, `foreground`, `doc`), `missed` resync snapshots, and `heartbeat` keepalives. Implemented by `hc/` and `mock/`; consumed by `tui/` to drive `ship.Session`.
- **`DocSnapshot`:** Holds the raw JSON `Value` and monotonic `uint64` CAS `Version` returned by `doc.get` (`Version == 0` when a document has never been written). Used by `tui/` and `session.go` for optimistic concurrency control on `LayoutDoc`.
- **`RunRequest`:** Parameters for `terminal.run` — spawns a shell (when both `Argv` and `Line` are empty), an explicit `Argv` command or template invocation, or a shell `Line` (`sh -c`), optionally targeting a remote peer machine (`On`), setting initial dimensions/colors (`Size`, `Display`), attaching `herdr.*`/`where` `Labels`, recording `Caller`/`Parent` lineage, and enabling `Keep` (OSC 7577 in-place recovery) or `Rm`.
- **`ReadResult`:** Plain-text screen + scrollback snapshot returned by `terminal.read` (`Text`, `Complete`, `How`: `"screen"`/`"history"`/`"stitched"`, and optional `Why` when full-screen scrolling is suppressed while `"working"`/`"blocked"`/`"error"`). Used by headless `cli/` helpers or lightweight previews without opening an attached PTY stream.
- **`AttachRequest`:** Parameters for `terminal.attach` — opens a framed PTY `Stream` at `(Cols, Rows)` cells with optional initial scrollback `History`, read-only `Observe` mode, `ResizeNotifications` opt-in, reconnect `Resumed` flag, and viewer `Display` colors/cell pixel size.
- **`SendRequest` & `SendResult`:** Parameters and result for `terminal.send` — delivers prompt/command `Text` to a target terminal (handling bracketed paste and submit sequences inside `hc`), with optional `If` status guard, `Force` override for blocked agents, and synchronous `Wait`/`Timeout`. Returns the resulting `Turn`, whether the program transitioned to `"working"` (`Started`), and observed `Status`.
- **`MachineAddRequest`:** Parameters for `machine.add` — registers a remote SSH host or custom `--via` transport command as a peer `Machine` in `herdr-core`.
- **`CoreClient` (interface):** Complete client contract for `herdr-core` RPCs (handshake info, event subscription, terminal lifecycle/attach/send/file-drop, templates, peer machines, and CAS documents). Implemented by `hc/` and `mock/`; consumed by `tui/` and headless `cli/`.
- **`ControlRequest` & `Controller` (interface):** Per-session IPC contract between `ship` CLI subcommands and a running `ship` TUI process over the Unix control socket. `tui/` implements `Controller` on its single-writer loop; `control/` transports `ControlRequest` over the socket; `cli/` calls it for `ship status` and `ship do`.

```go
// Wire frame kinds for attached PTY streams (matching herdr-core/src/wire.rs).
// hc/ must ignore unknown future frame kinds (e.g. 7 = SIZE_CONTROL).
const (
	FrameData           uint8 = 0 // Raw PTY output (core->viewer) or keyboard input (viewer->core)
	FrameCredit         uint8 = 1 // Flow-control byte credit grant (uint32 little-endian)
	FrameClose          uint8 = 2 // Channel closed (JSON {reason,exit_code,signal}, or empty on detach)
	FrameResize         uint8 = 3 // PTY cell size (cols, rows uint16 little-endian)
	FrameFocus          uint8 = 4 // Viewer focus state (1 byte: 0 or 1)
	FrameFacts          uint8 = 5 // Viewer Display JSON (fg, bg, cursor, pixel cell size)
	FrameAutomaticInput uint8 = 6 // Synthetic terminal query reply (OSC 10/11, DSR, DA1)
)

// StreamEvent is a decoded core-to-viewer frame emitted by an attached Stream.
// Receiver owns Data once read from Events().
type StreamEvent struct {
	Kind     uint8
	Data     []byte // Populated for FrameData; owned by receiver
	Cols     uint16 // Populated for FrameResize
	Rows     uint16 // Populated for FrameResize
	Reason   string // Populated on FrameClose (e.g. "exited", "signaled", "holder_lost"; empty on detach)
	ExitCode *int32 // Optional process exit code on FrameClose
	Signal   *int32 // Optional terminating signal on FrameClose
}

// Stream is a live framed binary PTY attachment to one herdr-core terminal.
// Events() closes before Done(). Err() is valid once Done() closes (nil on clean close/detach).
// TerminalSnapshot() returns a defensive copy; consumer calls SendCredit after processing FrameData.
// Close() is non-blocking and succeeds even when no goroutine is reading Events().
type Stream interface {
	ChannelID() uint32
	TerminalSnapshot() Terminal
	SupportsResizeNotifications() bool
	SupportsAutomaticInput() bool
	Events() <-chan StreamEvent
	Done() <-chan struct{}
	Err() error
	SendInput(data []byte) error
	SendAutomaticInput(data []byte) error
	SendCredit(n uint32) error
	Resize(cols, rows uint16) error
	Focus(focused bool) error
	SendFacts(d Display) error
	Close() error
}

// Event represents one notification from events.subscribe ("event", "missed", or "heartbeat").
// Machine appears only on "doc" events (which omit Terminal); "foreground" Data may be null.
type Event struct {
	Method    string          `json:"method"`              // "event", "missed", or "heartbeat"
	Seq       uint64          `json:"seq,omitempty"`       // Monotonic event sequence number
	Type      string          `json:"type,omitempty"`      // "created", "lost", "restarted", "keep", "finished", "removed", "status", "turn", "title", "labels", "size", "foreground", "doc"
	Terminal  string          `json:"terminal,omitempty"`  // Qualified "<machine-name>/<terminal-id>" or "<terminal-id>"
	Machine   string          `json:"machine,omitempty"`   // Peer machine name for doc events
	Data      json.RawMessage `json:"data,omitempty"`      // Type-specific JSON payload
	Terminals []Terminal      `json:"terminals,omitempty"` // Full replacement snapshot when Method == "missed"
}

// EventStream delivers the initial terminal snapshot and subsequent live events from events.subscribe.
// Events() closes before Done(). Err() is valid once Done() closes.
// InitialTerminals() returns a defensive copy; hc/ manages JSON-line credits internally.
type EventStream interface {
	InitialSeq() uint64
	InitialTerminals() []Terminal
	Events() <-chan Event
	Done() <-chan struct{}
	Err() error
	Close() error
}

// DocSnapshot is a versioned JSON document returned by doc.get (Version == 0 when never written).
type DocSnapshot struct {
	Value   json.RawMessage `json:"value"`
	Version uint64          `json:"version"`
}

// RunRequest maps to herdr-core's terminal.run parameters.
// Leaving both Argv and Line empty launches the target machine's default login shell.
type RunRequest struct {
	Argv          []string          `json:"argv,omitempty"`
	Line          string            `json:"line,omitempty"`
	Cwd           string            `json:"cwd,omitempty"`
	On            string            `json:"on,omitempty"`
	Name          string            `json:"name,omitempty"`
	Caller        string            `json:"caller,omitempty"`
	Size          *InitialSize      `json:"size,omitempty"`
	Display       *Display          `json:"display,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	Parent        string            `json:"parent,omitempty"`
	NoParent      bool              `json:"no_parent,omitempty"`
	NoNotify      bool              `json:"no_notify,omitempty"`
	OutliveParent bool              `json:"outlive_parent,omitempty"`
	Rm            bool              `json:"rm,omitempty"`
	Keep          bool              `json:"keep,omitempty"`
}

// ReadResult maps to herdr-core's terminal.read response.
type ReadResult struct {
	Text     string  `json:"text"`
	Complete bool    `json:"complete"`
	How      string  `json:"how"`           // "screen", "history", or "stitched"
	Why      *string `json:"why,omitempty"` // Set when restricted to screen ("working", "blocked", "error")
}

// AttachRequest maps to herdr-core's terminal.attach parameters.
type AttachRequest struct {
	Terminal            string   `json:"terminal"`
	Caller              string   `json:"caller,omitempty"`
	Observe             bool     `json:"observe,omitempty"`
	ResizeNotifications bool     `json:"resize_notifications,omitempty"`
	History             uint32   `json:"history,omitempty"`
	Cols                uint16   `json:"cols"`
	Rows                uint16   `json:"rows"`
	Display             *Display `json:"display,omitempty"`
	Resumed             bool     `json:"resumed,omitempty"`
}

// SendRequest maps to herdr-core's terminal.send parameters.
type SendRequest struct {
	Terminal string   `json:"terminal"`
	Text     string   `json:"text"`
	Caller   string   `json:"caller,omitempty"`
	Force    bool     `json:"force,omitempty"`
	If       string   `json:"if,omitempty"`
	Wait     bool     `json:"wait,omitempty"`
	Timeout  *float64 `json:"timeout,omitempty"`
}

// WaitResult maps to herdr-core's WaitResult response schema.
// Value-receiver MarshalJSON ensures Children always serializes as [] even on non-addressable values.
type WaitResult struct {
	Terminal string       `json:"terminal"`
	Ended    bool         `json:"ended"`
	Reason   string       `json:"reason"`
	Turn     uint64       `json:"turn"`
	Status   *string      `json:"status,omitempty"`
	ExitCode *int32       `json:"exit_code,omitempty"`
	Signal   *int32       `json:"signal,omitempty"`
	From     *string      `json:"from,omitempty"`
	Children []WaitResult `json:"children"`
}

// SendResult maps to herdr-core's terminal.send response.
type SendResult struct {
	Turn    uint64      `json:"turn"`
	Started *bool       `json:"started,omitempty"`
	Status  *string     `json:"status,omitempty"`
	Wait    *WaitResult `json:"wait,omitempty"`
}

// MachineAddRequest maps to herdr-core's machine.add parameters.
type MachineAddRequest struct {
	Name      string `json:"name,omitempty"`
	Target    string `json:"target,omitempty"`
	Session   string `json:"session,omitempty"`
	Via       string `json:"via,omitempty"`
	Temporary bool   `json:"temporary,omitempty"`
}

// CoreClient is the transport-agnostic client contract for herdr-core.
type CoreClient interface {
	HelloInfo() (version string, core CoreInfo, features []string)
	Subscribe(ctx context.Context) (EventStream, error)
	ListTerminals(ctx context.Context, all bool, labels map[string]string) ([]Terminal, []Machine, error)
	GetTerminal(ctx context.Context, terminal string) (Terminal, error)
	RunTerminal(ctx context.Context, req RunRequest) (Terminal, error)
	ReadTerminal(ctx context.Context, terminal string, lines uint32) (ReadResult, error)
	Attach(ctx context.Context, req AttachRequest) (Stream, error)
	Send(ctx context.Context, req SendRequest) (SendResult, error)
	SendKeys(ctx context.Context, terminal string, keys []string) (uint64, error)
	Interrupt(ctx context.Context, terminal string, timeoutSec *float64) (outcome, key string, err error)
	KillTerminal(ctx context.Context, terminal string) (Terminal, error)
	RemoveTerminal(ctx context.Context, terminal string) error
	SetKeep(ctx context.Context, terminal string, keep bool) (Terminal, error)
	SetLabels(ctx context.Context, terminal string, labels map[string]string) (Terminal, error) // "" removes label
	PutFile(ctx context.Context, terminal, name string, data []byte) (remotePath string, err error)
	ListTemplates(ctx context.Context) ([]Template, error)
	ListMachines(ctx context.Context) ([]Machine, error)
	AddMachine(ctx context.Context, req MachineAddRequest) (Machine, error)       // Profile has empty State
	ConnectMachine(ctx context.Context, machine string) (Machine, error)
	RenameMachine(ctx context.Context, machine, newName string) (Machine, error)  // Profile has empty State
	RemoveMachine(ctx context.Context, machine string) error
	DocGet(ctx context.Context, name, machine string) (DocSnapshot, error)
	DocSet(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) // Rejects nil/null with ErrInvalid
	DocDelete(ctx context.Context, name, machine string, version uint64) (uint64, error)         // Sends JSON null retaining CAS version
	Close() error
}

// ControlRequest is an IPC command sent from the `ship` CLI to a running `ship` TUI session.
type ControlRequest struct {
	Op     string         `json:"op"`               // e.g. "status", "do"
	Action string         `json:"action,omitempty"` // e.g. "new-tab", "split", "focus", "toast"
	Args   map[string]any `json:"args,omitempty"`   // Action-specific arguments
	Caller string         `json:"caller,omitempty"` // Caller's HC_TERMINAL_ID when invoked inside a pane
}

// Controller is the live TUI control contract served over the Unix control socket to `ship` CLI calls.
type Controller interface {
	Execute(ctx context.Context, req ControlRequest) (any, error)
}
```

---

## Acceptance Criteria & Verification

1. **Zero external dependencies in root package:** `go list -f '{{.Imports}}' .` lists ONLY Go standard library packages (`context`, `encoding/json`, `errors`, `image/color`, `maps`, `path/filepath`, `slices`, `strconv`, `strings`).
2. **`hc-schema.json` contract & unit tests (`error_test.go`, `terminal_test.go`, `layout_test.go`):**
   - Reflection audit against `hc-schema.json` plus sample `Terminal` payloads (including `Foreground.PID` as `int32`, nullable `Status.Kind`/`Progress`, `FirstMessage`, `Records`, and remote `<machine-name>/<terminal-id>` addresses, e.g. `"rohan/t7"`) with zero field loss.
   - Verify `SplitAddr`, `QualifyAddr`, and `LocalID` across local `<terminal-id>` (e.g. `"t7"`) and remote `<machine-name>/<terminal-id>` (e.g. `"rohan/t7"`) inputs, including idempotence.
   - Verify `SeenTurn()` treats missing `herdr.seen` as `(_, false)` rather than `0`, and `TriageState()` orders `blocked`/`error` > `working` > unseen `done` (`Turn > seen`) > `idle` (`seen >= Turn`).
   - Round-trip a `herdr-app` JSON document (`Spaces` → `Tabs` → nested `row`/`column`/`stack`/`block` `Node`s) through `LayoutDoc` while confirming `FocusOrder` is omitted from serialized JSON and preserved by `Clone()`.
3. **Full `taskfile.yaml` verification gate passes cleanly:**
   ```sh
   mise install
   mise exec -- task check
   ```
