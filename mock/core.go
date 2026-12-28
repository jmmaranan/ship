package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"sync"

	"github.com/jmmaranan/ship"
)

// MaxDocBytes matches herdr-core's 1 MiB document payload ceiling.
const MaxDocBytes = 1 << 20

// MaxPutBytes matches herdr-core's 8 MiB file upload ceiling.
const MaxPutBytes = 8 << 20

const eventMethod = "event"

type docKey struct {
	machine string
	name    string
}

type docEntry struct {
	value   json.RawMessage
	version uint64
}

// UploadedFile records one PutFile call on a mock CoreClient.
type UploadedFile struct {
	Terminal string
	Name     string
	Path     string
	Data     []byte
}

// CoreClient is a stateful, hook-overridable in-memory implementation of ship.CoreClient.
type CoreClient struct {
	HelloInfoFunc      func() (string, ship.CoreInfo, []string)
	SubscribeFunc      func(ctx context.Context) (ship.EventStream, error)
	ListTerminalsFunc  func(ctx context.Context, all bool, labels map[string]string) ([]ship.Terminal, []ship.Machine, error)
	GetTerminalFunc    func(ctx context.Context, terminal string) (ship.Terminal, error)
	RunTerminalFunc    func(ctx context.Context, req ship.RunRequest) (ship.Terminal, error)
	ReadTerminalFunc   func(ctx context.Context, terminal string, lines uint32) (ship.ReadResult, error)
	AttachFunc         func(ctx context.Context, req ship.AttachRequest) (ship.Stream, error)
	SendFunc           func(ctx context.Context, req ship.SendRequest) (ship.SendResult, error)
	SendKeysFunc       func(ctx context.Context, terminal string, keys []string) (uint64, error)
	InterruptFunc      func(ctx context.Context, terminal string, timeoutSec *float64) (string, string, error)
	KillTerminalFunc   func(ctx context.Context, terminal string) (ship.Terminal, error)
	RemoveTerminalFunc func(ctx context.Context, terminal string) error
	SetKeepFunc        func(ctx context.Context, terminal string, keep bool) (ship.Terminal, error)
	SetLabelsFunc      func(ctx context.Context, terminal string, labels map[string]string) (ship.Terminal, error)
	PutFileFunc        func(ctx context.Context, terminal, name string, data []byte) (string, error)
	ListTemplatesFunc  func(ctx context.Context) ([]ship.Template, error)
	ListMachinesFunc   func(ctx context.Context) ([]ship.Machine, error)
	AddMachineFunc     func(ctx context.Context, req ship.MachineAddRequest) (ship.Machine, error)
	ConnectMachineFunc func(ctx context.Context, machine string) (ship.Machine, error)
	RenameMachineFunc  func(ctx context.Context, machine, newName string) (ship.Machine, error)
	RemoveMachineFunc  func(ctx context.Context, machine string) error
	DocGetFunc         func(ctx context.Context, name, machine string) (ship.DocSnapshot, error)
	DocSetFunc         func(ctx context.Context, name, machine string, value any, version uint64) (uint64, error)
	DocDeleteFunc      func(ctx context.Context, name, machine string, version uint64) (uint64, error)
	CloseFunc          func() error

	mu          sync.Mutex
	version     string
	core        ship.CoreInfo
	features    []string
	nextTerm    int
	nextChan    uint32
	seq         uint64
	terminals   map[string]ship.Terminal
	machines    map[string]ship.Machine
	templates   []ship.Template
	docs        map[docKey]docEntry
	streams     map[uint32]*Stream
	subscribers map[*EventStream]struct{}
	uploads     []UploadedFile
	closed      bool
}

var _ ship.CoreClient = (*CoreClient)(nil)

// NewCoreClient constructs an initialized in-memory CoreClient.
func NewCoreClient() *CoreClient {
	return &CoreClient{
		version:     "0.1.23-mock",
		core:        ship.CoreInfo{ID: "mock-core", Name: "mock"},
		features:    []string{"resize_notifications", "automatic_input"},
		nextTerm:    1,
		nextChan:    1,
		terminals:   make(map[string]ship.Terminal),
		machines:    make(map[string]ship.Machine),
		docs:        make(map[docKey]docEntry),
		streams:     make(map[uint32]*Stream),
		subscribers: make(map[*EventStream]struct{}),
	}
}

// SeedTerminal inserts or replaces a cloned terminal record in state.
func (c *CoreClient) SeedTerminal(t *ship.Terminal) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.terminals[t.Address] = t.Clone()
}

// SeedMachine inserts or replaces a cloned machine record in state.
func (c *CoreClient) SeedMachine(m *ship.Machine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.machines[m.Name] = cloneMachine(m)
}

// SeedTemplates replaces the in-memory template list with cloned entries.
func (c *CoreClient) SeedTemplates(tpls []ship.Template) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.templates = make([]ship.Template, len(tpls))
	for i, tpl := range tpls {
		cp := tpl
		cp.Error = clonePtr(tpl.Error)
		c.templates[i] = cp
	}
}

// BroadcastEvent pushes ev to every active EventStream subscriber, assigning the next seq if 0.
func (c *CoreClient) BroadcastEvent(ev *ship.Event) {
	c.mu.Lock()
	c.emitEventLocked(ev)
	c.mu.Unlock()
}

func (c *CoreClient) emitEventLocked(ev *ship.Event) {
	cp := *ev
	if cp.Seq == 0 && cp.Method == eventMethod {
		c.seq++
		cp.Seq = c.seq
	}
	for es := range c.subscribers {
		es.PushEvent(&cp)
	}
}

// Uploads returns cloned copies of all files uploaded via PutFile.
func (c *CoreClient) Uploads() []UploadedFile {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]UploadedFile, len(c.uploads))
	for i, u := range c.uploads {
		cp := u
		cp.Data = slices.Clone(u.Data)
		out[i] = cp
	}
	return out
}

// Streams returns all currently registered active mock Streams.
func (c *CoreClient) Streams() []*Stream {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*Stream, 0, len(c.streams))
	for _, s := range c.streams {
		out = append(out, s)
	}
	return out
}

// HelloInfo implements ship.CoreClient.
func (c *CoreClient) HelloInfo() (version string, core ship.CoreInfo, features []string) {
	if c.HelloInfoFunc != nil {
		return c.HelloInfoFunc()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version, c.core, slices.Clone(c.features)
}

// Subscribe implements ship.CoreClient.
func (c *CoreClient) Subscribe(ctx context.Context) (ship.EventStream, error) {
	if c.SubscribeFunc != nil {
		return c.SubscribeFunc(ctx)
	}
	if err := checkCtx(ctx, "events.subscribe"); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("events.subscribe"); err != nil {
		return nil, err
	}
	es := NewEventStream(c.seq, c.sortedTerminalsLocked(false, nil))
	es.onClose = func(target *EventStream) {
		c.mu.Lock()
		delete(c.subscribers, target)
		c.mu.Unlock()
	}
	c.subscribers[es] = struct{}{}
	return es, nil
}

// ListTerminals implements ship.CoreClient.
func (c *CoreClient) ListTerminals(ctx context.Context, all bool, labels map[string]string) ([]ship.Terminal, []ship.Machine, error) {
	if c.ListTerminalsFunc != nil {
		return c.ListTerminalsFunc(ctx, all, maps.Clone(labels))
	}
	if err := checkCtx(ctx, "terminal.list"); err != nil {
		return nil, nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.list"); err != nil {
		return nil, nil, err
	}
	return c.sortedTerminalsLocked(all, labels), c.sortedMachinesLocked(), nil
}

// GetTerminal implements ship.CoreClient.
func (c *CoreClient) GetTerminal(ctx context.Context, terminal string) (ship.Terminal, error) {
	if c.GetTerminalFunc != nil {
		return c.GetTerminalFunc(ctx, terminal)
	}
	if err := checkCtx(ctx, "terminal.get"); err != nil {
		return ship.Terminal{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.get"); err != nil {
		return ship.Terminal{}, err
	}
	t, err := c.lookupTerminalLocked("terminal.get", terminal)
	if err != nil {
		return ship.Terminal{}, err
	}
	return t.Clone(), nil
}

// RunTerminal implements ship.CoreClient.
func (c *CoreClient) RunTerminal(ctx context.Context, req ship.RunRequest) (ship.Terminal, error) { //nolint:gocritic // hugeParam: interface signature fixed in ship.CoreClient
	if c.RunTerminalFunc != nil {
		return c.RunTerminalFunc(ctx, req)
	}
	if err := checkCtx(ctx, "terminal.run"); err != nil {
		return ship.Terminal{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.run"); err != nil {
		return ship.Terminal{}, err
	}
	if err := c.checkMachineLocked("terminal.run", req.On); err != nil {
		return ship.Terminal{}, err
	}
	localID := fmt.Sprintf("t%d", c.nextTerm)
	c.nextTerm++
	addr := ship.QualifyAddr(localID, req.On)
	cols, rows := uint16(80), uint16(24)
	if req.Size != nil {
		cols, rows = req.Size.Cols, req.Size.Rows
	}
	t := ship.Terminal{
		Address: addr,
		Labels:  maps.Clone(req.Labels),
		Argv:    slices.Clone(req.Argv),
		Cwd:     req.Cwd,
		State:   "live",
		Cols:    cols,
		Rows:    rows,
		Keep:    req.Keep,
		Rm:      req.Rm,
		Notify:  !req.NoNotify,
	}
	if t.Labels == nil {
		t.Labels = map[string]string{}
	}
	if req.Name != "" {
		name := req.Name
		t.Name = &name
	}
	if req.Parent != "" {
		parent := req.Parent
		t.Parent = &parent
	}
	c.terminals[addr] = t.Clone()
	createdData, _ := json.Marshal(t)
	c.emitEventLocked(&ship.Event{Method: eventMethod, Type: "created", Terminal: addr, Data: createdData})
	return t.Clone(), nil
}

// ReadTerminal implements ship.CoreClient.
func (c *CoreClient) ReadTerminal(ctx context.Context, terminal string, lines uint32) (ship.ReadResult, error) {
	if c.ReadTerminalFunc != nil {
		return c.ReadTerminalFunc(ctx, terminal, lines)
	}
	if err := checkCtx(ctx, "terminal.read"); err != nil {
		return ship.ReadResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.read"); err != nil {
		return ship.ReadResult{}, err
	}
	if _, err := c.lookupTerminalLocked("terminal.read", terminal); err != nil {
		return ship.ReadResult{}, err
	}
	return ship.ReadResult{Complete: true, How: "buffer"}, nil
}

// Attach implements ship.CoreClient.
func (c *CoreClient) Attach(ctx context.Context, req ship.AttachRequest) (ship.Stream, error) {
	if c.AttachFunc != nil {
		return c.AttachFunc(ctx, req)
	}
	if err := checkCtx(ctx, "terminal.attach"); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.attach"); err != nil {
		return nil, err
	}
	t, err := c.lookupLiveTerminalLocked("terminal.attach", req.Terminal)
	if err != nil {
		return nil, err
	}
	ch := c.nextChan
	c.nextChan++
	resizeNotes := req.Observe && req.ResizeNotifications
	s := NewStream(ch, &t, resizeNotes, true)
	s.onClose = func(id uint32) {
		c.mu.Lock()
		delete(c.streams, id)
		c.mu.Unlock()
	}
	addr := t.Address
	s.onResize = func(cols, rows uint16) {
		data, _ := json.Marshal(map[string]uint16{"cols": cols, "rows": rows})
		c.mu.Lock()
		if cur, ok := c.terminals[addr]; ok {
			cur.Cols = cols
			cur.Rows = rows
			c.terminals[addr] = cur
		}
		c.emitEventLocked(&ship.Event{Method: eventMethod, Type: "size", Terminal: addr, Data: data})
		c.mu.Unlock()
	}
	c.streams[ch] = s
	return s, nil
}

// Send implements ship.CoreClient.
func (c *CoreClient) Send(ctx context.Context, req ship.SendRequest) (ship.SendResult, error) { //nolint:gocritic // hugeParam: interface signature fixed in ship.CoreClient
	if c.SendFunc != nil {
		return c.SendFunc(ctx, req)
	}
	if err := checkCtx(ctx, "terminal.send"); err != nil {
		return ship.SendResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.send"); err != nil {
		return ship.SendResult{}, err
	}
	t, err := c.lookupLiveTerminalLocked("terminal.send", req.Terminal)
	if err != nil {
		return ship.SendResult{}, err
	}
	t.Turn++
	c.terminals[req.Terminal] = t
	return ship.SendResult{Turn: t.Turn}, nil
}

// SendKeys implements ship.CoreClient.
func (c *CoreClient) SendKeys(ctx context.Context, terminal string, keys []string) (uint64, error) {
	if c.SendKeysFunc != nil {
		return c.SendKeysFunc(ctx, terminal, slices.Clone(keys))
	}
	if err := checkCtx(ctx, "terminal.keys"); err != nil {
		return 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.keys"); err != nil {
		return 0, err
	}
	t, err := c.lookupLiveTerminalLocked("terminal.keys", terminal)
	if err != nil {
		return 0, err
	}
	t.Turn++
	c.terminals[terminal] = t
	return t.Turn, nil
}

// Interrupt implements ship.CoreClient.
func (c *CoreClient) Interrupt(ctx context.Context, terminal string, timeoutSec *float64) (outcome, key string, err error) {
	if c.InterruptFunc != nil {
		return c.InterruptFunc(ctx, terminal, clonePtr(timeoutSec))
	}
	if callErr := checkCtx(ctx, "terminal.interrupt"); callErr != nil {
		return "", "", callErr
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if callErr := c.ensureOpenLocked("terminal.interrupt"); callErr != nil {
		return "", "", callErr
	}
	if _, err = c.lookupLiveTerminalLocked("terminal.interrupt", terminal); err != nil {
		return "", "", err
	}
	return "sent", "ctrl-c", nil
}

// KillTerminal implements ship.CoreClient.
func (c *CoreClient) KillTerminal(ctx context.Context, terminal string) (ship.Terminal, error) {
	if c.KillTerminalFunc != nil {
		return c.KillTerminalFunc(ctx, terminal)
	}
	if err := checkCtx(ctx, "terminal.kill"); err != nil {
		return ship.Terminal{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.kill"); err != nil {
		return ship.Terminal{}, err
	}
	t, err := c.lookupTerminalLocked("terminal.kill", terminal)
	if err != nil {
		return ship.Terminal{}, err
	}
	wasLive := t.IsLive()
	t.State = "finished"
	if wasLive {
		sig := int32(1)
		reason := "killed"
		t.Signal = &sig
		t.Reason = &reason
	}
	c.terminals[terminal] = t.Clone()
	if wasLive {
		for _, s := range c.streams {
			if s.terminal.Address == terminal {
				s.PushRemoteClose("killed", nil, t.Signal)
			}
		}
		finData, _ := json.Marshal(struct {
			Reason     *string `json:"reason"`
			ExitCode   *int32  `json:"exit_code"`
			Signal     *int32  `json:"signal"`
			FinishedMs *uint64 `json:"finished_ms"`
		}{Reason: t.Reason, ExitCode: t.ExitCode, Signal: t.Signal, FinishedMs: t.FinishedMs})
		c.emitEventLocked(&ship.Event{Method: eventMethod, Type: "finished", Terminal: terminal, Data: finData})
	}
	return t.Clone(), nil
}

// RemoveTerminal implements ship.CoreClient.
func (c *CoreClient) RemoveTerminal(ctx context.Context, terminal string) error {
	if c.RemoveTerminalFunc != nil {
		return c.RemoveTerminalFunc(ctx, terminal)
	}
	if err := checkCtx(ctx, "terminal.rm"); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.rm"); err != nil {
		return err
	}
	t, err := c.lookupTerminalLocked("terminal.rm", terminal)
	if err != nil {
		return err
	}
	if t.IsLive() {
		return &ship.Error{Kind: ship.ErrLive, Op: "terminal.rm", Message: "terminal is still live"}
	}
	delete(c.terminals, terminal)
	c.emitEventLocked(&ship.Event{Method: eventMethod, Type: "removed", Terminal: terminal})
	return nil
}

// SetKeep implements ship.CoreClient.
func (c *CoreClient) SetKeep(ctx context.Context, terminal string, keep bool) (ship.Terminal, error) {
	if c.SetKeepFunc != nil {
		return c.SetKeepFunc(ctx, terminal, keep)
	}
	if err := checkCtx(ctx, "terminal.keep"); err != nil {
		return ship.Terminal{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.keep"); err != nil {
		return ship.Terminal{}, err
	}
	t, err := c.lookupTerminalLocked("terminal.keep", terminal)
	if err != nil {
		return ship.Terminal{}, err
	}
	if !t.IsLive() {
		return ship.Terminal{}, invalidErr("terminal.keep", "cannot set keep on finished terminal")
	}
	t.Keep = keep
	c.terminals[terminal] = t.Clone()
	keepData, _ := json.Marshal(struct {
		Keep bool `json:"keep"`
	}{Keep: keep})
	c.emitEventLocked(&ship.Event{Method: eventMethod, Type: "keep", Terminal: terminal, Data: keepData})
	return t.Clone(), nil
}

// SetLabels implements ship.CoreClient.
func (c *CoreClient) SetLabels(ctx context.Context, terminal string, labels map[string]string) (ship.Terminal, error) {
	if c.SetLabelsFunc != nil {
		return c.SetLabelsFunc(ctx, terminal, maps.Clone(labels))
	}
	if err := checkCtx(ctx, "terminal.label"); err != nil {
		return ship.Terminal{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.label"); err != nil {
		return ship.Terminal{}, err
	}
	t, err := c.lookupTerminalLocked("terminal.label", terminal)
	if err != nil {
		return ship.Terminal{}, err
	}
	if t.Labels == nil {
		t.Labels = map[string]string{}
	}
	for k, v := range labels {
		if v == "" {
			delete(t.Labels, k)
		} else {
			t.Labels[k] = v
		}
	}
	c.terminals[terminal] = t.Clone()
	labelData, _ := json.Marshal(struct {
		Labels map[string]string `json:"labels"`
	}{Labels: t.Labels})
	c.emitEventLocked(&ship.Event{Method: eventMethod, Type: "labels", Terminal: terminal, Data: labelData})
	return t.Clone(), nil
}

// PutFile implements ship.CoreClient.
func (c *CoreClient) PutFile(ctx context.Context, terminal, name string, data []byte) (string, error) {
	if c.PutFileFunc != nil {
		return c.PutFileFunc(ctx, terminal, name, slices.Clone(data))
	}
	if err := checkCtx(ctx, "terminal.put"); err != nil {
		return "", err
	}
	if terminal == "" {
		return "", invalidErr("terminal.put", "terminal address must not be empty")
	}
	if len(data) > MaxPutBytes {
		return "", invalidErr("terminal.put", "file exceeds 8 MiB limit")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("terminal.put"); err != nil {
		return "", err
	}
	if _, err := c.lookupLiveTerminalLocked("terminal.put", terminal); err != nil {
		return "", err
	}
	clean := path.Base(name)
	if clean == "" || clean == "." || clean == "/" {
		clean = "file"
	}
	remotePath := "/tmp/mock-uploads/" + clean
	c.uploads = append(c.uploads, UploadedFile{
		Terminal: terminal,
		Name:     clean,
		Path:     remotePath,
		Data:     slices.Clone(data),
	})
	return remotePath, nil
}
