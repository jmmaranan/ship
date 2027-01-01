package ship

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
)

const machineConnected = "connected"

// MachineDoc tracks one machine's LayoutDoc ("" for the local core) and its CAS state.
type MachineDoc struct {
	Machine   string
	MachineID string
	Doc       LayoutDoc
	Version   uint64
	Loaded    bool
	Dirty     bool

	gen                uint64
	inFlightGen        uint64
	inFlightTerminals  map[string]bool
	deferredVersion    uint64
	knownRemoteVersion uint64
	remoteTerminals    map[string]bool
}

// LabelSync describes desired herdr.space / herdr.tab / where labels to push via SetLabels.
type LabelSync struct {
	Terminal string
	Labels   map[string]string
}

// DocNotice reports a document event, deferred refetch, or missed-event resync notice.
type DocNotice struct {
	Machine string
	Name    string
	Version uint64
}

// SessionOptions configures a Session instance.
type SessionOptions struct {
	// DocName selects the layout document key (defaults to DocHerdrApp when empty).
	DocName string
	// IDFunc generates unique IDs with prefix ("sp", "tb", "nd"); defaults to crypto/rand hex IDs.
	IDFunc func(prefix string) string
}

// Session owns the pure in-memory workspace, terminal, and focus state for a ship viewer.
// All mutations must run on a single writer goroutine; Session performs zero I/O.
type Session struct {
	docName             string
	idFunc              func(prefix string) string
	seq                 uint64
	initialApplied      bool
	terminals           map[string]Terminal
	machines            map[string]Machine
	docs                map[string]*MachineDoc
	dismissed           map[string]bool
	pendingRemotePrunes map[string]map[string]bool

	activeMachine string
	activeSpaceID string
	activeTabID   string
	activeNodeID  string
	zoomNodeByTab map[string]string
}

// NewSession creates an initialized Session with default options applied.
func NewSession(opts SessionOptions) *Session {
	docName := opts.DocName
	if docName == "" {
		docName = DocHerdrApp
	}
	idFunc := opts.IDFunc
	if idFunc == nil {
		idFunc = defaultRandomID
	}
	return &Session{
		docName:             docName,
		idFunc:              idFunc,
		terminals:           make(map[string]Terminal),
		machines:            make(map[string]Machine),
		docs:                make(map[string]*MachineDoc),
		dismissed:           make(map[string]bool),
		pendingRemotePrunes: make(map[string]map[string]bool),
		zoomNodeByTab:       make(map[string]string),
	}
}

func defaultRandomID(prefix string) string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic("ship: crypto/rand unavailable: " + err.Error())
	}
	return prefix + "-" + hex.EncodeToString(buf[:])
}

func (s *Session) nextID(prefix string, doc *LayoutDoc) string {
	for range 64 {
		id := s.idFunc(prefix)
		if !idExistsInDoc(doc, id) {
			return id
		}
	}
	return defaultRandomID(prefix)
}

func idExistsInDoc(doc *LayoutDoc, id string) bool {
	if doc == nil || id == "" {
		return false
	}
	for i := range doc.Spaces {
		sp := &doc.Spaces[i]
		if sp.ID == id {
			return true
		}
		for j := range sp.Tabs {
			tb := &sp.Tabs[j]
			if tb.ID == id || tb.Root.FindByID(id) != nil {
				return true
			}
		}
	}
	return false
}

func (s *Session) ensureDoc(machine string) *MachineDoc {
	md, ok := s.docs[machine]
	if !ok {
		md = &MachineDoc{Machine: machine}
		if m, exists := s.machines[machine]; exists {
			md.MachineID = m.ID
		}
		s.docs[machine] = md
	} else if md.MachineID == "" {
		if m, exists := s.machines[machine]; exists && m.ID != "" {
			md.MachineID = m.ID
		}
	}
	return md
}

func (s *Session) markDirty(md *MachineDoc) {
	md.Dirty = true
	md.gen++
}

// ApplyInitial replaces the terminal store with cloned snapshots, sets seq,
// prunes vanished local terminals, and adopts live non-dismissed orphans.
func (s *Session) ApplyInitial(seq uint64, terminals []Terminal) {
	s.seq = seq
	s.initialApplied = true
	s.terminals = make(map[string]Terminal, len(terminals))
	for i := range terminals {
		cp := terminals[i].Clone()
		s.terminals[cp.Address] = cp
	}
	s.reconcileAllDocs()
}

// ApplyMachines replaces the known peer machine map, reconciling Machine.ID renames
// or host replacements, forgetting removed machines (so queued old prunes never fire on
// re-add), and flushing pending remote prunes only when incoming State == "connected".
func (s *Session) ApplyMachines(machines []Machine) {
	incoming := make(map[string]string, len(machines))
	next := make(map[string]Machine, len(machines))
	for i := range machines {
		m := &machines[i]
		if m.Name == "" {
			continue
		}
		s.reconcileMachineIdentity(m)
		incoming[m.Name] = m.State
		next[m.Name] = s.mergeMachine(m)
	}
	s.machines = next
	s.forgetAbsentMachines(incoming)
	for name, rawState := range incoming {
		s.handlePostMachineUpdate(name, rawState)
	}
}

func (s *Session) forgetAbsentMachines(incoming map[string]string) {
	var gone []string
	for name := range s.docs {
		if name != "" {
			if _, ok := incoming[name]; !ok {
				gone = append(gone, name)
			}
		}
	}
	for name := range s.pendingRemotePrunes {
		if name != "" {
			if _, ok := incoming[name]; !ok {
				delete(s.pendingRemotePrunes, name)
			}
		}
	}
	for _, name := range gone {
		s.ForgetMachine(name)
	}
}

// UpsertMachine inserts or updates one peer machine profile, reconciling Machine.ID
// renames or host replacements, preserving live state when m.State is empty, and
// flushing pending remote prunes only when incoming m.State is "connected".
func (s *Session) UpsertMachine(m *Machine) {
	if m == nil || m.Name == "" {
		return
	}
	rawState := m.State
	s.reconcileMachineIdentity(m)
	s.machines[m.Name] = s.mergeMachine(m)
	s.handlePostMachineUpdate(m.Name, rawState)
}

func (s *Session) handlePostMachineUpdate(name, rawState string) {
	if rawState == machineConnected {
		s.flushPendingRemotePrunes(name)
		return
	}
	if rawState != "" || s.countMachineTerminals(name) == 0 {
		delete(s.pendingRemotePrunes, name)
	}
}

func (s *Session) countMachineTerminals(machine string) int {
	prefix := machine + "/"
	n := 0
	for addr := range s.terminals {
		if strings.HasPrefix(addr, prefix) {
			n++
		}
	}
	return n
}

func (s *Session) reconcileMachineIdentity(m *Machine) {
	if m.ID != "" {
		for oldName, md := range s.docs {
			if oldName != "" && oldName != m.Name && md.MachineID == m.ID {
				s.RenameMachineInSession(oldName, m.Name)
				break
			}
		}
	}
	md, ok := s.docs[m.Name]
	if !ok {
		return
	}
	if md.MachineID != "" && m.ID != "" && md.MachineID != m.ID {
		delete(s.docs, m.Name)
		delete(s.pendingRemotePrunes, m.Name)
		s.clearZoomPrefix(m.Name)
		if s.activeMachine == m.Name {
			s.activeMachine = ""
			s.activeSpaceID = ""
			s.activeTabID = ""
			s.activeNodeID = ""
			s.repairActiveCursor()
		}
		return
	}
	if md.MachineID == "" && m.ID != "" {
		md.MachineID = m.ID
	}
}

// RenameMachineInSession renames oldName to newName across machines, docs, terminals,
// dismissed tracking, zoom state, and active cursor, discarding queued oldName prunes.
func (s *Session) RenameMachineInSession(oldName, newName string) {
	if oldName == "" || newName == "" || oldName == newName {
		return
	}
	delete(s.pendingRemotePrunes, oldName)
	if m, ok := s.machines[oldName]; ok {
		delete(s.machines, oldName)
		m.Name = newName
		s.machines[newName] = m
	}
	if md, ok := s.docs[oldName]; ok {
		delete(s.docs, oldName)
		md.Machine = newName
		// Bump gen and clear inFlightGen so an in-flight save issued under oldName
		// (even across an A->B->A rename) can never match the new doc state.
		md.gen++
		if md.inFlightGen != 0 {
			md.inFlightGen = 0
			md.Dirty = true
		}
		s.docs[newName] = md
	}
	prefix := oldName + "/"
	nextTerms := make(map[string]Terminal, len(s.terminals))
	for addr := range s.terminals {
		t := s.terminals[addr]
		if strings.HasPrefix(addr, prefix) {
			t.Address = newName + "/" + strings.TrimPrefix(addr, prefix)
		}
		nextTerms[t.Address] = t
	}
	s.terminals = nextTerms
	nextDismissed := make(map[string]bool, len(s.dismissed))
	for addr, v := range s.dismissed {
		if strings.HasPrefix(addr, prefix) {
			addr = newName + "/" + strings.TrimPrefix(addr, prefix)
		}
		nextDismissed[addr] = v
	}
	s.dismissed = nextDismissed
	zoomPrefix := oldName + "\x00"
	nextZoom := make(map[string]string, len(s.zoomNodeByTab))
	for k, v := range s.zoomNodeByTab {
		if strings.HasPrefix(k, zoomPrefix) {
			k = newName + "\x00" + strings.TrimPrefix(k, zoomPrefix)
		}
		nextZoom[k] = v
	}
	s.zoomNodeByTab = nextZoom
	if s.activeMachine == oldName {
		s.activeMachine = newName
	}
}

// ForgetMachine removes a peer machine, its cached doc, pending prunes, and terminals
// without marking any LayoutDoc dirty.
func (s *Session) ForgetMachine(name string) {
	if name == "" {
		return
	}
	delete(s.machines, name)
	delete(s.docs, name)
	delete(s.pendingRemotePrunes, name)
	prefix := name + "/"
	for addr := range s.terminals {
		if strings.HasPrefix(addr, prefix) {
			delete(s.terminals, addr)
		}
	}
	for addr := range s.dismissed {
		if strings.HasPrefix(addr, prefix) {
			delete(s.dismissed, addr)
		}
	}
	s.clearZoomPrefix(name)
	if s.activeMachine == name {
		s.activeMachine = ""
		s.activeSpaceID = ""
		s.activeTabID = ""
		s.activeNodeID = ""
	}
	s.repairActiveCursor()
}

func (s *Session) clearZoomPrefix(machine string) {
	zoomPrefix := machine + "\x00"
	for k := range s.zoomNodeByTab {
		if strings.HasPrefix(k, zoomPrefix) {
			delete(s.zoomNodeByTab, k)
		}
	}
}

func (s *Session) mergeMachine(m *Machine) Machine {
	cp := cloneMachine(m)
	if cp.State == "" {
		if prev, ok := s.machines[cp.Name]; ok {
			cp.State = prev.State
			cp.Why = clonePtr(prev.Why)
			cp.SinceMs = clonePtr(prev.SinceMs)
		}
	}
	return cp
}

// ApplyEvent applies one events.subscribe notification to the Session.
func (s *Session) ApplyEvent(ev *Event) ([]DocNotice, error) {
	if ev == nil {
		return nil, nil
	}
	switch ev.Method {
	case "heartbeat":
		return nil, nil
	case "missed":
		s.ApplyInitial(ev.Seq, ev.Terminals)
		return s.missedDocNotices(), nil
	case "event":
		if ev.Seq != 0 && ev.Seq <= s.seq {
			return nil, nil
		}
		if ev.Seq != 0 {
			s.seq = ev.Seq
		}
		return s.applyDelta(ev)
	default:
		return nil, nil
	}
}

func (s *Session) applyDelta(ev *Event) ([]DocNotice, error) {
	switch ev.Type {
	case "created", "restarted":
		return nil, s.applyCreated(ev)
	case "lost":
		return nil, s.applyLost(ev)
	case "keep":
		return nil, s.applyKeep(ev)
	case "finished":
		return nil, s.applyFinished(ev)
	case "removed":
		s.applyRemoved(ev.Terminal)
		return nil, nil
	case "status":
		return nil, s.applyStatus(ev)
	case "turn":
		return nil, s.applyTurn(ev)
	case "title":
		return nil, s.applyTitle(ev)
	case "labels":
		return nil, s.applyLabels(ev)
	case "size":
		return nil, s.applySize(ev)
	case "foreground":
		return nil, s.applyForeground(ev)
	case "doc":
		notice, err := s.applyDocEvent(ev)
		if err != nil || notice == nil {
			return nil, err
		}
		return []DocNotice{*notice}, nil
	default:
		return nil, nil
	}
}

func (s *Session) applyCreated(ev *Event) error {
	var term Terminal
	if err := json.Unmarshal(ev.Data, &term); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyCreated", Err: err}
	}
	if term.Address == "" {
		term.Address = ev.Terminal
	}
	cp := term.Clone()
	s.terminals[cp.Address] = cp
	if m, localID := SplitAddr(cp.Address); m != "" && s.pendingRemotePrunes[m] != nil {
		delete(s.pendingRemotePrunes[m], localID)
	}
	if cp.IsLive() {
		s.adoptTerminal(&cp)
	}
	return nil
}

func (s *Session) applyLost(ev *Event) error {
	var delta struct {
		Reason   *string `json:"reason"`
		ExitCode *int32  `json:"exit_code"`
		Signal   *int32  `json:"signal"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyLost", Err: err}
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.Reason = clonePtr(delta.Reason)
	term.ExitCode = clonePtr(delta.ExitCode)
	term.Signal = clonePtr(delta.Signal)
	term.PID = nil
	term.Foreground = nil
	s.terminals[ev.Terminal] = term
	return nil
}

func (s *Session) applyKeep(ev *Event) error {
	var delta struct {
		Keep bool `json:"keep"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyKeep", Err: err}
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.Keep = delta.Keep
	s.terminals[ev.Terminal] = term
	return nil
}

func (s *Session) applyFinished(ev *Event) error {
	var delta struct {
		Reason     *string `json:"reason"`
		ExitCode   *int32  `json:"exit_code"`
		Signal     *int32  `json:"signal"`
		FinishedMs *uint64 `json:"finished_ms"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyFinished", Err: err}
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.State = "finished"
	term.Reason = clonePtr(delta.Reason)
	term.ExitCode = clonePtr(delta.ExitCode)
	term.Signal = clonePtr(delta.Signal)
	term.FinishedMs = clonePtr(delta.FinishedMs)
	term.PID = nil
	term.Foreground = nil
	s.terminals[ev.Terminal] = term
	return nil
}

func (s *Session) applyRemoved(addr string) {
	delete(s.terminals, addr)
	delete(s.dismissed, addr)
	machine, localID := SplitAddr(addr)
	if localID == "" {
		return
	}
	if machine != "" {
		// Queue remote prunes until a fresh machine snapshot confirms same host & connected state.
		if s.pendingRemotePrunes[machine] == nil {
			s.pendingRemotePrunes[machine] = make(map[string]bool)
		}
		s.pendingRemotePrunes[machine][localID] = true
		return
	}
	s.pruneLocalIDs("", []string{localID})
}

func (s *Session) applyStatus(ev *Event) error {
	var delta struct {
		Status   *Status            `json:"status"`
		StatusMs *uint64            `json:"status_ms"`
		Records  map[string]*Status `json:"records"`
		Reported bool               `json:"reported"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyStatus", Err: err}
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.Status = cloneStatus(delta.Status)
	if delta.Status == nil {
		term.StatusMs = nil
	} else if delta.StatusMs != nil {
		term.StatusMs = clonePtr(delta.StatusMs)
	}
	term.Reported = delta.Reported
	if delta.Records != nil {
		term.Records = make(map[string]*Status, len(delta.Records))
		for k, v := range delta.Records {
			term.Records[k] = cloneStatus(v)
		}
	}
	s.terminals[ev.Terminal] = term
	return nil
}

func (s *Session) applyTurn(ev *Event) error {
	var delta struct {
		Turn uint64 `json:"turn"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyTurn", Err: err}
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.Turn = delta.Turn
	s.terminals[ev.Terminal] = term
	return nil
}

func (s *Session) applyTitle(ev *Event) error {
	var delta struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyTitle", Err: err}
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.Title = delta.Title
	s.terminals[ev.Terminal] = term
	return nil
}

func (s *Session) applyLabels(ev *Event) error {
	var delta struct {
		Labels map[string]string `json:"labels"`
		Record *Terminal         `json:"record"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyLabels", Err: err}
	}
	if delta.Record != nil {
		cp := delta.Record.Clone()
		if cp.Address == "" {
			cp.Address = ev.Terminal
		}
		s.terminals[cp.Address] = cp
		if cp.IsLive() {
			s.adoptTerminal(&cp)
		}
		return nil
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.Labels = maps.Clone(delta.Labels)
	s.terminals[ev.Terminal] = term
	if term.IsLive() {
		s.adoptTerminal(&term)
	}
	return nil
}

func (s *Session) applySize(ev *Event) error {
	var delta struct {
		Cols uint16 `json:"cols"`
		Rows uint16 `json:"rows"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applySize", Err: err}
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.Cols = delta.Cols
	term.Rows = delta.Rows
	s.terminals[ev.Terminal] = term
	return nil
}

func (s *Session) applyForeground(ev *Event) error {
	var fg *Foreground
	if err := json.Unmarshal(ev.Data, &fg); err != nil {
		return &Error{Kind: ErrInvalid, Op: "session.applyForeground", Err: err}
	}
	term, ok := s.terminals[ev.Terminal]
	if !ok {
		return nil
	}
	term.Foreground = cloneForeground(fg)
	s.terminals[ev.Terminal] = term
	return nil
}

func (s *Session) applyDocEvent(ev *Event) (*DocNotice, error) {
	var delta struct {
		Name    string `json:"name"`
		Version uint64 `json:"version"`
	}
	if err := json.Unmarshal(ev.Data, &delta); err != nil {
		return nil, &Error{Kind: ErrInvalid, Op: "session.applyDocEvent", Err: err}
	}
	if delta.Name != s.docName {
		return nil, nil
	}
	if !recordRemoteDocVersion(s.docs[ev.Machine], delta.Version) {
		return nil, nil
	}
	return &DocNotice{
		Machine: ev.Machine,
		Name:    delta.Name,
		Version: delta.Version,
	}, nil
}

func recordRemoteDocVersion(md *MachineDoc, version uint64) bool {
	if md == nil {
		return version != 0
	}
	if version > md.knownRemoteVersion {
		md.knownRemoteVersion = version
	}
	if !md.Loaded {
		return version != 0
	}
	if version <= md.Version {
		return false
	}
	if (md.Dirty || md.inFlightGen != 0) && version > md.deferredVersion {
		md.deferredVersion = version
	}
	return true
}

func cloneMachine(m *Machine) Machine {
	cp := *m
	cp.Why = clonePtr(m.Why)
	cp.SinceMs = clonePtr(m.SinceMs)
	cp.Session = clonePtr(m.Session)
	cp.KeepsRunningAfterLogout = clonePtr(m.KeepsRunningAfterLogout)
	cp.LogoutLingerUser = clonePtr(m.LogoutLingerUser)
	return cp
}

func zoomKey(machine, tabID string) string {
	return machine + "\x00" + tabID
}

func findSpaceIndex(doc *LayoutDoc, spaceID string) int {
	for i := range doc.Spaces {
		if doc.Spaces[i].ID == spaceID {
			return i
		}
	}
	return -1
}

func findTabIndex(sp *Space, tabID string) int {
	for i := range sp.Tabs {
		if sp.Tabs[i].ID == tabID {
			return i
		}
	}
	return -1
}
