package ship

import (
	"context"
	"encoding/json"
)

// Wire frame kinds for attached PTY streams (matching herdr-core/src/wire.rs).
// Consumers in hc/ must ignore unknown future frame kinds (e.g. 7 = SIZE_CONTROL).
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
// The receiver owns Data once read from Events().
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
// Events() is always closed before Done(). Err() is valid once Done() closes and returns
// nil on a clean close/detach or non-nil on a transport drop or protocol error.
// TerminalSnapshot() returns a defensive copy. Consumers are responsible for calling
// SendCredit after processing FrameData bytes. Close() is non-blocking and succeeds
// even when no goroutine is reading Events().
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
// Machine is populated only on "doc" events (which omit Terminal).
// For "foreground" events, Data may be JSON null when no foreground process is reported.
type Event struct {
	Method    string          `json:"method"`
	Seq       uint64          `json:"seq,omitempty"`
	Type      string          `json:"type,omitempty"`
	Terminal  string          `json:"terminal,omitempty"`
	Machine   string          `json:"machine,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	Terminals []Terminal      `json:"terminals,omitempty"`
}

// EventStream delivers the initial terminal snapshot and subsequent live events.
// Events() is always closed before Done(). Err() is valid once Done() closes and returns
// nil on a clean close or non-nil on a transport drop or protocol error.
// InitialTerminals() returns a defensive copy. JSON-line flow-control credits are managed
// internally by the hc/ implementation.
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
	How      string  `json:"how"`
	Why      *string `json:"why,omitempty"`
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

// WaitResult maps to herdr-core's WaitResult schema.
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

// MarshalJSON ensures Children always serializes as [] rather than null.
//
//nolint:gocritic // hugeParam: value receiver required so encoding/json invokes MarshalJSON on non-addressable values
func (w WaitResult) MarshalJSON() ([]byte, error) {
	type alias WaitResult
	cp := alias(w)
	if cp.Children == nil {
		cp.Children = []WaitResult{}
	}
	return json.Marshal(cp)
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
	// SetLabels updates labels on terminal; passing "" as a label value removes that label.
	SetLabels(ctx context.Context, terminal string, labels map[string]string) (Terminal, error)
	PutFile(ctx context.Context, terminal, name string, data []byte) (remotePath string, err error)
	ListTemplates(ctx context.Context) ([]Template, error)
	ListMachines(ctx context.Context) ([]Machine, error)
	// AddMachine registers a peer machine. The returned Machine profile has an empty State
	// and must not clobber live connection state tracked by callers.
	AddMachine(ctx context.Context, req MachineAddRequest) (Machine, error)
	ConnectMachine(ctx context.Context, machine string) (Machine, error)
	// RenameMachine renames a peer machine. The returned Machine profile has an empty State
	// and must not clobber live connection state tracked by callers.
	RenameMachine(ctx context.Context, machine, newName string) (Machine, error)
	RemoveMachine(ctx context.Context, machine string) error
	DocGet(ctx context.Context, name, machine string) (DocSnapshot, error)
	// DocSet stores value at version using optimistic CAS. value must not be nil or JSON null;
	// implementations must reject null with ErrInvalid rather than deleting the document.
	DocSet(ctx context.Context, name, machine string, value any, version uint64) (uint64, error)
	// DocDelete sends JSON null to remove a document while preserving its CAS version sequence.
	DocDelete(ctx context.Context, name, machine string, version uint64) (uint64, error)
	Close() error
}

// ControlRequest is an IPC command sent from the ship CLI to a running ship TUI session.
type ControlRequest struct {
	Op     string         `json:"op"`
	Action string         `json:"action,omitempty"`
	Args   map[string]any `json:"args,omitempty"`
	Caller string         `json:"caller,omitempty"`
}

// Controller is the live TUI control contract served over the Unix control socket.
type Controller interface {
	Execute(ctx context.Context, req ControlRequest) (any, error)
}
