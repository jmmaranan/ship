package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jmmaranan/ship"
)

const (
	sessionStateSchemaVersion = 1
	maxSessionStateBytes      = 64 * 1024
	maxSavedSpaceTabs         = 128
	sessionStateDebounce      = 500 * time.Millisecond
	machineStateConnecting    = "connecting"
)

type savedSpaceTab struct {
	Machine string `json:"machine,omitempty"`
	SpaceID string `json:"space_id"`
	TabID   string `json:"tab_id"`
}

type savedSessionState struct {
	V         int             `json:"v"`
	Machine   string          `json:"machine,omitempty"`
	SpaceID   string          `json:"space_id,omitempty"`
	TabID     string          `json:"tab_id,omitempty"`
	NodeID    string          `json:"node_id,omitempty"`
	Terminal  string          `json:"terminal,omitempty"`
	SpaceTabs []savedSpaceTab `json:"space_tabs,omitempty"`
}

type cursorKey struct {
	machine  string
	spaceID  string
	tabID    string
	nodeID   string
	terminal string
}

// sessionStateStore persists viewer-local cursor focus and per-space last-tab
// memory to a private (0700/0600) JSON file off the single-writer TUI loop.
// When path is empty, it runs strictly in memory with zero disk I/O.
type sessionStateStore struct {
	path string

	mu              sync.Mutex
	saved           savedSessionState
	restorePending  bool
	localLoaded     bool // input before the first layout is on screen does not cancel a restore
	spaceTabs       []savedSpaceTab
	currentCursor   cursorKey
	lastQueuedBytes []byte
	dirty           bool

	writerMu      sync.Mutex
	writerStarted bool
	writerCh      chan struct{}
	writerDone    chan struct{}
}

func newSessionStateStore(path string) *sessionStateStore {
	s := &sessionStateStore{path: strings.TrimSpace(path)}
	if s.path != "" {
		s.loadFromDisk()
	}
	return s
}

func (s *sessionStateStore) loadFromDisk() {
	cleanPath := filepath.Clean(s.path)
	f, err := os.Open(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		return
	}
	defer func() { _ = f.Close() }()

	raw, err := io.ReadAll(io.LimitReader(f, maxSessionStateBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxSessionStateBytes {
		return
	}
	var st savedSessionState
	if json.Unmarshal(raw, &st) != nil || st.V != sessionStateSchemaVersion {
		return
	}
	s.spaceTabs = sanitizeSavedSpaceTabs(st.SpaceTabs)
	st.SpaceTabs = s.spaceTabs
	if st.SpaceID != "" || st.Terminal != "" {
		s.saved = st
		s.restorePending = true
	}
}

func sanitizeSavedSpaceTabs(in []savedSpaceTab) []savedSpaceTab {
	if len(in) == 0 {
		return nil
	}
	out := make([]savedSpaceTab, 0, min(len(in), maxSavedSpaceTabs))
	seen := make(map[string]int, len(in))
	for _, entry := range in {
		if entry.SpaceID == "" || entry.TabID == "" {
			continue
		}
		k := entry.Machine + "\x00" + entry.SpaceID
		if idx, ok := seen[k]; ok {
			out[idx].TabID = entry.TabID
			continue
		}
		seen[k] = len(out)
		out = append(out, entry)
	}
	if len(out) > maxSavedSpaceTabs {
		out = out[len(out)-maxSavedSpaceTabs:]
	}
	return out
}

func (s *sessionStateStore) start() {
	if s == nil || s.path == "" {
		return
	}
	s.writerMu.Lock()
	if s.writerStarted {
		s.writerMu.Unlock()
		return
	}
	s.writerCh = make(chan struct{}, 1)
	s.writerDone = make(chan struct{})
	s.writerStarted = true
	ch := s.writerCh
	done := s.writerDone
	s.writerMu.Unlock()

	go func() {
		defer close(done)
		s.runWriter(ch)
	}()
}

func (s *sessionStateStore) close(timeout time.Duration) {
	if s == nil {
		return
	}
	s.writerMu.Lock()
	if !s.writerStarted {
		s.writerMu.Unlock()
		if s.path != "" && timeout > 0 {
			s.flushNow()
		}
		return
	}
	ch := s.writerCh
	done := s.writerDone
	s.writerStarted = false
	s.writerCh = nil
	s.writerDone = nil
	close(ch)
	s.writerMu.Unlock()

	if timeout <= 0 {
		timeout = shutdownFlushBudget
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (s *sessionStateStore) runWriter(ch <-chan struct{}) {
	var timer *time.Timer
	var timerC <-chan time.Time
	stopDebounce := func() {
		if timer != nil {
			stopTimer(timer)
			timer = nil
			timerC = nil
		}
	}
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				stopDebounce()
				s.flushNow()
				return
			}
			if timer == nil {
				timer = time.NewTimer(sessionStateDebounce)
				timerC = timer.C
			} else {
				stopTimer(timer)
				timer.Reset(sessionStateDebounce)
				timerC = timer.C
			}
		case <-timerC:
			timer = nil
			timerC = nil
			s.flushNow()
		}
	}
}

func (s *sessionStateStore) signalWriter() {
	s.writerMu.Lock()
	ch := s.writerCh
	if s.writerStarted && ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.writerMu.Unlock()
}

func (s *sessionStateStore) flushNow() {
	if s == nil || s.path == "" {
		return
	}
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return
	}
	payload := s.encodeLocked()
	s.dirty = false
	s.mu.Unlock()

	if len(payload) == 0 {
		return
	}
	_, _ = atomicWrite0600(s.path, payload)
}

func (s *sessionStateStore) encodeLocked() []byte {
	st := savedSessionState{
		V:         sessionStateSchemaVersion,
		Machine:   s.currentCursor.machine,
		SpaceID:   s.currentCursor.spaceID,
		TabID:     s.currentCursor.tabID,
		NodeID:    s.currentCursor.nodeID,
		Terminal:  s.currentCursor.terminal,
		SpaceTabs: append([]savedSpaceTab(nil), s.spaceTabs...),
	}
	b, err := json.Marshal(st)
	if err != nil {
		return nil
	}
	return b
}

func (s *sessionStateStore) recordSpaceTabLocked(machine, spaceID, tabID string) {
	if spaceID == "" || tabID == "" {
		return
	}
	entry := savedSpaceTab{Machine: machine, SpaceID: spaceID, TabID: tabID}
	for i := range s.spaceTabs {
		if s.spaceTabs[i].Machine == machine && s.spaceTabs[i].SpaceID == spaceID {
			if s.spaceTabs[i].TabID == tabID && i == len(s.spaceTabs)-1 {
				return
			}
			s.spaceTabs = append(s.spaceTabs[:i], s.spaceTabs[i+1:]...)
			break
		}
	}
	s.spaceTabs = append(s.spaceTabs, entry)
	if len(s.spaceTabs) > maxSavedSpaceTabs {
		s.spaceTabs = s.spaceTabs[len(s.spaceTabs)-maxSavedSpaceTabs:]
	}
}

func readCursorKey(sess *ship.Session) cursorKey {
	m, sp, tb, nd := sess.ActiveCursor()
	return cursorKey{
		machine:  m,
		spaceID:  sp,
		tabID:    tb,
		nodeID:   nd,
		terminal: sess.ActiveTerminalAddr(),
	}
}

func (s *sessionStateStore) cancelPendingRestore() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.localLoaded {
		s.restorePending = false
	}
	s.mu.Unlock()
}

func (s *sessionStateStore) observe(sess *ship.Session) {
	if s == nil || sess == nil {
		return
	}
	cur := readCursorKey(sess)
	if cur.spaceID == "" && cur.terminal == "" {
		return
	}
	s.mu.Lock()
	if s.restorePending {
		s.mu.Unlock()
		return
	}
	s.currentCursor = cur
	s.recordSpaceTabLocked(cur.machine, cur.spaceID, cur.tabID)
	payload := s.encodeLocked()
	if len(payload) == 0 || bytes.Equal(payload, s.lastQueuedBytes) {
		s.mu.Unlock()
		return
	}
	s.lastQueuedBytes = payload
	s.dirty = true
	s.mu.Unlock()

	s.signalWriter()
}

func (s *sessionStateStore) tryRestore(sess *ship.Session, loadedMachine string) (restored, done bool) {
	if s == nil || sess == nil {
		return false, false
	}
	s.mu.Lock()
	s.localLoaded = s.localLoaded || loadedMachine == ""
	if !s.restorePending || s.saved.Machine != loadedMachine {
		s.mu.Unlock()
		return false, false
	}
	saved := s.saved
	s.restorePending = false
	s.mu.Unlock()

	restored = runRestoreCascade(sess, &saved)
	s.syncAfterRestore(sess)
	return restored, true
}

func runRestoreCascade(sess *ship.Session, saved *savedSessionState) bool {
	if saved.NodeID != "" && saved.SpaceID != "" && saved.TabID != "" {
		if sess.FocusNode(saved.Machine, saved.SpaceID, saved.TabID, saved.NodeID) {
			return true
		}
	}
	if saved.Terminal != "" && sess.FocusTerminal(saved.Terminal) {
		return true
	}
	if saved.SpaceID != "" && saved.TabID != "" && sess.SelectTab(saved.Machine, saved.SpaceID, saved.TabID) {
		return true
	}
	if saved.SpaceID != "" && sess.SelectSpace(saved.Machine, saved.SpaceID) {
		return true
	}
	return false
}

func (s *sessionStateStore) handleMachinesLoaded(sess *ship.Session, machines []ship.Machine) bool {
	if s == nil || sess == nil {
		return false
	}
	s.mu.Lock()
	if !s.restorePending || s.saved.Machine == "" {
		s.mu.Unlock()
		return false
	}
	target := s.saved.Machine
	for i := range machines {
		if machines[i].Name == target && (machines[i].State == machineStateConn || machines[i].State == machineStateConnecting) {
			s.mu.Unlock()
			return false
		}
	}
	savedTerm := s.saved.Terminal
	s.restorePending = false
	s.mu.Unlock()

	if savedTerm != "" {
		sess.FocusTerminal(savedTerm)
	}
	s.syncAfterRestore(sess)
	return true
}

func (s *sessionStateStore) syncAfterRestore(sess *ship.Session) {
	cur := readCursorKey(sess)
	s.mu.Lock()
	if cur.spaceID != "" || cur.terminal != "" {
		s.currentCursor = cur
		s.recordSpaceTabLocked(cur.machine, cur.spaceID, cur.tabID)
		s.lastQueuedBytes = s.encodeLocked()
		s.dirty = false
	}
	s.mu.Unlock()
}

func (s *sessionStateStore) selectSpace(sess *ship.Session, machine, spaceID string) {
	s.observe(sess) // remember the tab being left, also when no frame was drawn since it was picked
	if tabID := s.lastTabForSpace(machine, spaceID); tabID != "" && sess.SelectTab(machine, spaceID, tabID) {
		return
	}
	sess.SelectSpace(machine, spaceID)
}

func (s *sessionStateStore) lastTabForSpace(machine, spaceID string) string {
	if s == nil || spaceID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.spaceTabs) - 1; i >= 0; i-- {
		if s.spaceTabs[i].Machine == machine && s.spaceTabs[i].SpaceID == spaceID {
			return s.spaceTabs[i].TabID
		}
	}
	return ""
}
