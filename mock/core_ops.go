package mock

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sort"

	"github.com/jmmaranan/ship"
)

const errMachineNotFound = "machine not found"

// ListTemplates implements ship.CoreClient.
func (c *CoreClient) ListTemplates(ctx context.Context) ([]ship.Template, error) {
	if c.ListTemplatesFunc != nil {
		return c.ListTemplatesFunc(ctx)
	}
	if err := checkCtx(ctx, "templates.list"); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("templates.list"); err != nil {
		return nil, err
	}
	out := make([]ship.Template, len(c.templates))
	for i, tpl := range c.templates {
		cp := tpl
		cp.Error = clonePtr(tpl.Error)
		out[i] = cp
	}
	return out, nil
}

// ListMachines implements ship.CoreClient.
func (c *CoreClient) ListMachines(ctx context.Context) ([]ship.Machine, error) {
	if c.ListMachinesFunc != nil {
		return c.ListMachinesFunc(ctx)
	}
	if err := checkCtx(ctx, "machine.list"); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("machine.list"); err != nil {
		return nil, err
	}
	return c.sortedMachinesLocked(), nil
}

// AddMachine implements ship.CoreClient.
func (c *CoreClient) AddMachine(ctx context.Context, req ship.MachineAddRequest) (ship.Machine, error) {
	if c.AddMachineFunc != nil {
		return c.AddMachineFunc(ctx, req)
	}
	if err := checkCtx(ctx, "machine.add"); err != nil {
		return ship.Machine{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("machine.add"); err != nil {
		return ship.Machine{}, err
	}
	name := req.Name
	if name == "" {
		name = req.Target
	}
	if _, exists := c.machines[name]; exists {
		return ship.Machine{}, &ship.Error{Kind: ship.ErrNameTaken, Op: "machine.add", Message: "machine name taken"}
	}
	m := ship.Machine{
		Name:      name,
		Target:    req.Target,
		ID:        "machine-" + name,
		Temporary: req.Temporary,
		Via:       req.Via != "",
	}
	if req.Session != "" {
		sess := req.Session
		m.Session = &sess
	}
	c.machines[name] = cloneMachine(&m)
	profile := cloneMachine(&m)
	profile.State = ""
	return profile, nil
}

// ConnectMachine implements ship.CoreClient.
func (c *CoreClient) ConnectMachine(ctx context.Context, machine string) (ship.Machine, error) {
	if c.ConnectMachineFunc != nil {
		return c.ConnectMachineFunc(ctx, machine)
	}
	if err := checkCtx(ctx, "machine.connect"); err != nil {
		return ship.Machine{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("machine.connect"); err != nil {
		return ship.Machine{}, err
	}
	m, ok := c.machines[machine]
	if !ok {
		return ship.Machine{}, &ship.Error{Kind: ship.ErrMachineUnknown, Op: "machine.connect", Message: errMachineNotFound}
	}
	m.State = "connected"
	c.machines[machine] = cloneMachine(&m)
	return cloneMachine(&m), nil
}

// RenameMachine implements ship.CoreClient.
func (c *CoreClient) RenameMachine(ctx context.Context, machine, newName string) (ship.Machine, error) {
	if c.RenameMachineFunc != nil {
		return c.RenameMachineFunc(ctx, machine, newName)
	}
	if err := checkCtx(ctx, "machine.rename"); err != nil {
		return ship.Machine{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("machine.rename"); err != nil {
		return ship.Machine{}, err
	}
	m, ok := c.machines[machine]
	if !ok {
		return ship.Machine{}, &ship.Error{Kind: ship.ErrMachineUnknown, Op: "machine.rename", Message: errMachineNotFound}
	}
	if _, exists := c.machines[newName]; exists {
		return ship.Machine{}, &ship.Error{Kind: ship.ErrNameTaken, Op: "machine.rename", Message: "machine name taken"}
	}
	delete(c.machines, machine)
	m.Name = newName
	c.machines[newName] = cloneMachine(&m)
	profile := cloneMachine(&m)
	profile.State = ""
	return profile, nil
}

// RemoveMachine implements ship.CoreClient.
func (c *CoreClient) RemoveMachine(ctx context.Context, machine string) error {
	if c.RemoveMachineFunc != nil {
		return c.RemoveMachineFunc(ctx, machine)
	}
	if err := checkCtx(ctx, "machine.rm"); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("machine.rm"); err != nil {
		return err
	}
	if _, ok := c.machines[machine]; !ok {
		return &ship.Error{Kind: ship.ErrMachineUnknown, Op: "machine.rm", Message: errMachineNotFound}
	}
	delete(c.machines, machine)
	return nil
}

// DocGet implements ship.CoreClient.
func (c *CoreClient) DocGet(ctx context.Context, name, machine string) (ship.DocSnapshot, error) {
	if c.DocGetFunc != nil {
		return c.DocGetFunc(ctx, name, machine)
	}
	if err := checkCtx(ctx, "doc.get"); err != nil {
		return ship.DocSnapshot{}, err
	}
	if err := validateDocName("doc.get", name); err != nil {
		return ship.DocSnapshot{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("doc.get"); err != nil {
		return ship.DocSnapshot{}, err
	}
	if err := c.checkMachineLocked("doc.get", machine); err != nil {
		return ship.DocSnapshot{}, err
	}
	entry, ok := c.docs[docKey{machine: machine, name: name}]
	if !ok {
		return ship.DocSnapshot{Value: json.RawMessage("null"), Version: 0}, nil
	}
	return ship.DocSnapshot{Value: slices.Clone(entry.value), Version: entry.version}, nil
}

func encodeJSONNoEscape(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

// DocSet implements ship.CoreClient.
func (c *CoreClient) DocSet(ctx context.Context, name, machine string, value any, version uint64) (uint64, error) {
	if c.DocSetFunc != nil {
		return c.DocSetFunc(ctx, name, machine, value, version)
	}
	if err := checkCtx(ctx, "doc.set"); err != nil {
		return 0, err
	}
	if err := validateDocName("doc.set", name); err != nil {
		return 0, err
	}
	if value == nil {
		return 0, invalidErr("doc.set", "document value must not be nil")
	}
	raw, err := encodeJSONNoEscape(value)
	if err != nil {
		return 0, invalidErr("doc.set", "marshal document value")
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, invalidErr("doc.set", "document value must not be JSON null")
	}
	if len(raw) > MaxDocBytes {
		return 0, invalidErr("doc.set", "document value exceeds 1 MiB limit")
	}
	return c.writeDoc(name, machine, raw, version)
}

// DocDelete implements ship.CoreClient.
func (c *CoreClient) DocDelete(ctx context.Context, name, machine string, version uint64) (uint64, error) {
	if c.DocDeleteFunc != nil {
		return c.DocDeleteFunc(ctx, name, machine, version)
	}
	if err := checkCtx(ctx, "doc.set"); err != nil {
		return 0, err
	}
	if err := validateDocName("doc.set", name); err != nil {
		return 0, err
	}
	return c.writeDoc(name, machine, json.RawMessage("null"), version)
}

func (c *CoreClient) writeDoc(name, machine string, raw json.RawMessage, version uint64) (uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureOpenLocked("doc.set"); err != nil {
		return 0, err
	}
	if err := c.checkMachineLocked("doc.set", machine); err != nil {
		return 0, err
	}
	key := docKey{machine: machine, name: name}
	cur := c.docs[key]
	if cur.version != version {
		return 0, &ship.Error{
			Kind:    ship.ErrConflict,
			Op:      "doc.set",
			Message: "document version conflict",
		}
	}
	next := cur.version + 1
	c.docs[key] = docEntry{value: slices.Clone(raw), version: next}
	data, _ := json.Marshal(struct {
		Name    string `json:"name"`
		Version uint64 `json:"version"`
	}{Name: name, Version: next})
	c.emitEventLocked(&ship.Event{
		Method:  eventMethod,
		Type:    "doc",
		Machine: machine,
		Data:    data,
	})
	return next, nil
}

// Close implements ship.CoreClient.
func (c *CoreClient) Close() error {
	if c.CloseFunc != nil {
		return c.CloseFunc()
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	streams := make([]*Stream, 0, len(c.streams))
	for _, s := range c.streams {
		streams = append(streams, s)
	}
	subs := make([]*EventStream, 0, len(c.subscribers))
	for es := range c.subscribers {
		subs = append(subs, es)
	}
	c.mu.Unlock()

	errClosed := &ship.Error{Kind: ship.ErrUnavailable, Op: "mock.CoreClient.Close", Message: "client closed"}
	for _, s := range streams {
		s.Fail(errClosed)
		_ = s.Close()
	}
	for _, es := range subs {
		es.Fail(errClosed)
		_ = es.Close()
	}
	return nil
}

func (c *CoreClient) ensureOpenLocked(op string) error {
	if c.closed {
		return &ship.Error{Kind: ship.ErrUnavailable, Op: op, Message: "client closed"}
	}
	return nil
}

func (c *CoreClient) checkMachineLocked(op, machine string) error {
	if machine == "" {
		return nil
	}
	if _, ok := c.machines[machine]; !ok {
		return &ship.Error{Kind: ship.ErrMachineUnknown, Op: op, Message: errMachineNotFound}
	}
	return nil
}

func (c *CoreClient) lookupTerminalLocked(op, terminal string) (ship.Terminal, error) {
	machine, _ := ship.SplitAddr(terminal)
	if err := c.checkMachineLocked(op, machine); err != nil {
		return ship.Terminal{}, err
	}
	t, ok := c.terminals[terminal]
	if !ok {
		return ship.Terminal{}, termNotFoundErr(op)
	}
	return t, nil
}

func (c *CoreClient) lookupLiveTerminalLocked(op, terminal string) (ship.Terminal, error) {
	t, err := c.lookupTerminalLocked(op, terminal)
	if err != nil {
		return ship.Terminal{}, err
	}
	if !t.IsLive() {
		return ship.Terminal{}, &ship.Error{Kind: ship.ErrFinished, Op: op, Message: "terminal finished"}
	}
	return t, nil
}

func validateDocName(op, name string) error {
	if name == "" || len(name) > 32 {
		return invalidErr(op, "document name must be 1..32 characters")
	}
	if !isLowerAlnum(name[0]) {
		return invalidErr(op, "document name must start with [a-z0-9]")
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		if !isLowerAlnum(ch) && ch != '.' && ch != '_' && ch != '-' {
			return invalidErr(op, "document name contains invalid character")
		}
	}
	if looksLikeTerminalID(name) {
		return invalidErr(op, "document name must not match terminal id pattern")
	}
	return nil
}

func isLowerAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func looksLikeTerminalID(s string) bool {
	if len(s) < 2 || s[0] != 't' || s[1] < '1' || s[1] > '9' {
		return false
	}
	const alphabet = "0123456789bcdfghjkmnpqrstvwxyz"
	for i := 2; i < len(s); i++ {
		if !containsByte(alphabet, s[i]) {
			return false
		}
	}
	return true
}

func containsByte(s string, b byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return true
		}
	}
	return false
}

func (c *CoreClient) sortedTerminalsLocked(all bool, labels map[string]string) []ship.Terminal {
	out := make([]ship.Terminal, 0, len(c.terminals))
	for addr := range c.terminals {
		t := c.terminals[addr]
		if !all && !t.IsLive() {
			continue
		}
		if !matchesLabels(t.Labels, labels) {
			continue
		}
		out = append(out, t.Clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

func (c *CoreClient) sortedMachinesLocked() []ship.Machine {
	out := make([]ship.Machine, 0, len(c.machines))
	for name := range c.machines {
		m := c.machines[name]
		out = append(out, cloneMachine(&m))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func matchesLabels(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func cloneMachine(m *ship.Machine) ship.Machine {
	cp := *m
	cp.Why = clonePtr(m.Why)
	cp.SinceMs = clonePtr(m.SinceMs)
	cp.Session = clonePtr(m.Session)
	cp.KeepsRunningAfterLogout = clonePtr(m.KeepsRunningAfterLogout)
	cp.LogoutLingerUser = clonePtr(m.LogoutLingerUser)
	return cp
}

func checkCtx(ctx context.Context, op string) error {
	if ctx == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return &ship.Error{Kind: ship.ErrCancelled, Op: op, Err: err}
	}
	return nil
}

func invalidErr(op, msg string) *ship.Error {
	return &ship.Error{Kind: ship.ErrInvalid, Op: op, Message: msg}
}

func termNotFoundErr(op string) *ship.Error {
	return &ship.Error{Kind: ship.ErrNotFound, Op: op, Message: "terminal not found"}
}
