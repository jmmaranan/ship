package ship

import (
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Canonical terminal label keys shared between herdr-app, hc ls, and ship.
const (
	LabelSpace  = "herdr.space"
	LabelTab    = "herdr.tab"
	LabelWhere  = "where"
	LabelSeen   = "herdr.seen"
	LabelPinned = "herdr.pinned"
	LabelTitle  = "herdr.title"
)

const (
	triageIdle    = "idle"
	triageWorking = "working"
	triageDone    = "done"
	triageBlocked = "blocked"
	triageError   = "error"
)

// SplitAddr splits "<machine-name>/<terminal-id>" into its machine alias and local ID.
// Bare IDs or malformed strings with an empty side return ("", addr).
func SplitAddr(addr string) (machine, localID string) {
	m, id, ok := strings.Cut(addr, "/")
	if !ok || m == "" || id == "" {
		return "", addr
	}
	return m, id
}

// QualifyAddr returns "<machine>/<localID>" when machine is non-empty and localID
// is not already prefixed with "<machine>/".
func QualifyAddr(localID, machine string) string {
	if machine == "" || localID == "" {
		return localID
	}
	prefix := machine + "/"
	if strings.HasPrefix(localID, prefix) {
		return localID
	}
	return prefix + localID
}

// LocalID strips a leading "<machine>/" prefix from id when machine is non-empty.
func LocalID(id, machine string) string {
	if machine == "" {
		return id
	}
	return strings.TrimPrefix(id, machine+"/")
}

// CoreInfo identifies the connected herdr-core daemon instance (from hello).
type CoreInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Display reports viewer colors and cell pixel dimensions for terminal query replies.
type Display struct {
	Fg     *string    `json:"fg,omitempty"`
	Bg     *string    `json:"bg,omitempty"`
	Cursor *string    `json:"cursor,omitempty"`
	Cell   *[2]uint32 `json:"cell,omitempty"`
}

// InitialSize sets the starting PTY dimensions on terminal.run.
type InitialSize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// Status represents an OSC 7501 Program Status Protocol record.
type Status struct {
	State    string  `json:"state"`
	Kind     *string `json:"kind,omitempty"`
	Progress *uint8  `json:"progress,omitempty"`
	App      string  `json:"app,omitempty"`
	Title    string  `json:"title,omitempty"`
	Message  string  `json:"msg,omitempty"`
}

// Foreground represents the active foreground process group leader.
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

// Terminal is the full herdr-core terminal record.
type Terminal struct {
	Address       string             `json:"address"`
	Name          *string            `json:"name,omitempty"`
	Labels        map[string]string  `json:"labels"`
	Argv          []string           `json:"argv"`
	Cwd           string             `json:"cwd"`
	State         string             `json:"state"`
	CreatedMs     uint64             `json:"created_ms"`
	FinishedMs    *uint64            `json:"finished_ms,omitempty"`
	Screen        string             `json:"screen"`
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

// Machine represents a linked remote herdr-core host (Machine / MachineView).
type Machine struct {
	Name                    string  `json:"name"`
	Target                  string  `json:"target"`
	ID                      string  `json:"id"`
	Host                    string  `json:"host"`
	Version                 string  `json:"version"`
	State                   string  `json:"state,omitempty"`
	Why                     *string `json:"why,omitempty"`
	SinceMs                 *uint64 `json:"since_ms,omitempty"`
	Session                 *string `json:"session,omitempty"`
	Via                     bool    `json:"via,omitempty"`
	Temporary               bool    `json:"temporary,omitempty"`
	KeepsRunningAfterLogout *bool   `json:"keeps_running_after_logout,omitempty"`
	LogoutLingerUser        *string `json:"logout_linger_user,omitempty"`
}

// Template represents a launchable agent or tool template from templates.list.
type Template struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Command     string  `json:"command"`
	Error       *string `json:"error,omitempty"`
}

// Machine returns the remote machine alias parsed from Address, or "" for local terminals.
func (t *Terminal) Machine() string {
	if t == nil {
		return ""
	}
	m, _ := SplitAddr(t.Address)
	return m
}

// LocalAddress returns the unqualified terminal ID parsed from Address.
func (t *Terminal) LocalAddress() string {
	if t == nil {
		return ""
	}
	_, id := SplitAddr(t.Address)
	return id
}

// IsLive reports whether the terminal state is "live".
func (t *Terminal) IsLive() bool {
	return t != nil && t.State == "live"
}

// IsLost reports whether a live terminal lost its underlying process.
func (t *Terminal) IsLost() bool {
	return t.IsLive() && t.PID == nil && t.Reason != nil && *t.Reason != "spawn_pending"
}

// EffectiveCwd returns the foreground process working directory if known, else Cwd.
func (t *Terminal) EffectiveCwd() string {
	if t == nil {
		return ""
	}
	if t.Foreground != nil && t.Foreground.Cwd != "" {
		return t.Foreground.Cwd
	}
	return t.Cwd
}

// DisplayName returns the first non-empty trimmed label among Labels[LabelTitle],
// Name, Template, Foreground.Name, basename of Argv[0], and Address.
func (t *Terminal) DisplayName() string {
	if t == nil {
		return ""
	}
	if t.Labels != nil {
		if s := strings.TrimSpace(t.Labels[LabelTitle]); s != "" {
			return s
		}
	}
	if s := trimmedPtr(t.Name); s != "" {
		return s
	}
	if s := trimmedPtr(t.Template); s != "" {
		return s
	}
	if t.Foreground != nil {
		if s := strings.TrimSpace(t.Foreground.Name); s != "" {
			return s
		}
	}
	if len(t.Argv) > 0 {
		if s := strings.TrimSpace(t.Argv[0]); s != "" {
			if base := filepath.Base(s); base != "." && base != "/" {
				return base
			}
		}
	}
	return t.Address
}

// SeenTurn parses herdr.seen as a base-10 uint64. Missing, empty, or invalid returns (0, false).
func (t *Terminal) SeenTurn() (uint64, bool) {
	if t == nil {
		return 0, false
	}
	raw, ok := t.Labels[LabelSeen]
	if !ok {
		return 0, false
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ShouldAdvanceSeen reports whether herdr.seen should be updated to turn.
// It returns true only when herdr.seen is absent/invalid or turn exceeds the current value,
// reducing concurrent viewer races that would otherwise move herdr.seen backwards.
func (t *Terminal) ShouldAdvanceSeen(turn uint64) bool {
	if t == nil {
		return false
	}
	seen, ok := t.SeenTurn()
	return !ok || turn > seen
}

// IsPinned reports whether the terminal carries a non-empty herdr.pinned label.
func (t *Terminal) IsPinned() bool {
	if t == nil {
		return false
	}
	return strings.TrimSpace(t.Labels[LabelPinned]) != ""
}

// HasUnseenDone reports whether a turn completed without having been marked seen.
// A turn-0 terminal reporting status "done" counts as unseen until herdr.seen="0" is set,
// while unreported shells with Status == nil remain false. Because herdr-core emits
// "status" before "turn", a completed turn can briefly read "idle" until its paired
// "turn" event arrives.
func (t *Terminal) HasUnseenDone() bool {
	if t == nil {
		return false
	}
	if seen, ok := t.SeenTurn(); ok {
		return t.Turn > seen
	}
	return t.Status != nil && t.Status.State == triageDone
}

// TriageState computes the effective triage state: blocked/error > working > unseen done > idle.
// Because herdr-core emits "status" before "turn", a completed turn can briefly read "idle"
// until its paired "turn" event arrives.
func (t *Terminal) TriageState() string {
	if t == nil {
		return triageIdle
	}
	if t.Status != nil {
		switch t.Status.State {
		case triageBlocked:
			return triageBlocked
		case triageError:
			return triageError
		case triageWorking:
			return triageWorking
		}
	}
	if t.HasUnseenDone() {
		return triageDone
	}
	return triageIdle
}

// Clone returns a deep copy of the Terminal with independent maps, slices, and pointers.
func (t *Terminal) Clone() Terminal {
	if t == nil {
		return Terminal{}
	}
	cp := *t
	cp.Name = clonePtr(t.Name)
	cp.Labels = maps.Clone(t.Labels)
	cp.Argv = slices.Clone(t.Argv)
	cp.FinishedMs = clonePtr(t.FinishedMs)
	cp.PID = clonePtr(t.PID)
	cp.ExitCode = clonePtr(t.ExitCode)
	cp.Signal = clonePtr(t.Signal)
	cp.Reason = clonePtr(t.Reason)
	cp.Status = cloneStatus(t.Status)
	cp.StatusMs = clonePtr(t.StatusMs)
	if t.Records != nil {
		cp.Records = make(map[string]*Status, len(t.Records))
		for k, v := range t.Records {
			cp.Records[k] = cloneStatus(v)
		}
	}
	cp.Parent = clonePtr(t.Parent)
	cp.Template = clonePtr(t.Template)
	cp.Submit = clonePtr(t.Submit)
	cp.Stop = clonePtr(t.Stop)
	cp.PasteGapMs = clonePtr(t.PasteGapMs)
	cp.Foreground = cloneForeground(t.Foreground)
	cp.FirstMessage = cloneFirstMessage(t.FirstMessage)
	return cp
}

func trimmedPtr(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneStatus(s *Status) *Status {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Kind = clonePtr(s.Kind)
	cp.Progress = clonePtr(s.Progress)
	return &cp
}

func cloneForeground(f *Foreground) *Foreground {
	if f == nil {
		return nil
	}
	cp := *f
	cp.Argv = slices.Clone(f.Argv)
	return &cp
}

func cloneFirstMessage(fm *FirstMessage) *FirstMessage {
	if fm == nil {
		return nil
	}
	cp := *fm
	cp.Reason = clonePtr(fm.Reason)
	cp.Started = clonePtr(fm.Started)
	cp.Turn = clonePtr(fm.Turn)
	return &cp
}
