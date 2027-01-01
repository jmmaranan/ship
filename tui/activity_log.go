package tui

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	activitySchemaVersion  = 1
	activityKindNotif      = "notification"
	activityKindError      = "error"
	activityLevelBlocked   = "blocked"
	activityLevelError     = "error"
	activityLevelDone      = "done"
	activityLevelInfo      = "info"
	maxActivityPerKind     = 500
	maxActivityScanBytes   = 64 * 1024
	maxActivityMsgRunes    = 512
	maxActivityDetailRunes = 2048
	activityQueueSize      = 512
	maxPendingActivityOps  = 2 * maxActivityPerKind
)

// activityEntry represents one JSONL record stored in activity-<hash>.jsonl.
type activityEntry struct {
	V        int    `json:"v"`
	ID       string `json:"id"`
	TS       int64  `json:"ts"`
	Kind     string `json:"kind"`
	Level    string `json:"level,omitempty"`
	Message  string `json:"message"`
	Terminal string `json:"terminal,omitempty"`
	Program  string `json:"program,omitempty"`
	Space    string `json:"space,omitempty"`
	Tab      string `json:"tab,omitempty"`
	Read     bool   `json:"read,omitempty"`
	DedupKey string `json:"dedup_key,omitempty"`
	Op       string `json:"op,omitempty"`
	ErrKind  string `json:"err_kind,omitempty"`
	Hint     string `json:"hint,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Count    int    `json:"count,omitempty"`
}

// activityLog stores bounded notifications and runtime errors in memory and
// optionally persists them to a private (0600) per-session JSONL file using
// a file-as-truth delta-op model under a sidecar flock off the TUI loop.
type activityLog struct {
	path string

	mu               sync.RWMutex
	notifs           []activityEntry
	errs             []activityEntry
	pendingOps       []activityWriteOp
	opSeq            uint64
	seq              atomic.Uint64
	fileSize         int64
	suppressToastErr bool

	writerMu      sync.Mutex
	writerStarted bool
	writerCh      chan struct{}
	writerDone    chan struct{}
}

func newActivityLog(path string) *activityLog {
	al := &activityLog{path: strings.TrimSpace(path)}
	if al.path != "" {
		al.loadFromDisk()
	}
	return al
}

func (al *activityLog) start() {
	if al == nil || al.path == "" {
		return
	}
	al.writerMu.Lock()
	if al.writerStarted {
		al.writerMu.Unlock()
		return
	}
	al.writerCh = make(chan struct{}, 1)
	al.writerDone = make(chan struct{})
	al.writerStarted = true
	ch := al.writerCh
	done := al.writerDone
	al.writerMu.Unlock()

	go func() {
		defer close(done)
		al.runWriter(ch)
	}()
}

func (al *activityLog) close(timeout time.Duration) {
	if al == nil {
		return
	}
	al.writerMu.Lock()
	if !al.writerStarted {
		al.writerMu.Unlock()
		return
	}
	ch := al.writerCh
	done := al.writerDone
	al.writerStarted = false
	al.writerCh = nil
	al.writerDone = nil
	close(ch)
	al.writerMu.Unlock()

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

func (al *activityLog) nextID(now time.Time) string {
	n := al.seq.Add(1)
	return fmt.Sprintf("%d-%d", now.UnixNano(), n)
}

func (al *activityLog) commitOp(op *activityWriteOp) {
	al.mu.Lock()
	al.opSeq++
	op.seq = al.opSeq
	al.notifs, al.errs = applyActivityOp(al.notifs, al.errs, op)
	if al.path != "" {
		al.pendingOps = append(al.pendingOps, *op)
		if len(al.pendingOps) > maxPendingActivityOps {
			drop := len(al.pendingOps) - maxPendingActivityOps
			copy(al.pendingOps, al.pendingOps[drop:])
			clear(al.pendingOps[maxPendingActivityOps:])
			al.pendingOps = al.pendingOps[:maxPendingActivityOps]
		}
	}
	al.mu.Unlock()
	al.signalWriter()
}

func (al *activityLog) recordNotification(e activityEntry) activityEntry { //nolint:gocritic // value param matches ergonomic call sites
	if al == nil {
		return e
	}
	now := time.Now()
	e.V = activitySchemaVersion
	if e.ID == "" {
		e.ID = al.nextID(now)
	}
	if e.TS == 0 {
		e.TS = now.UnixMilli()
	}
	e.Kind = activityKindNotif
	if e.Level == "" {
		e.Level = activityLevelInfo
	}
	e.Message = sanitizeActivityMessage(e.Message, maxActivityMsgRunes)
	e.Program = sanitizeActivityMessage(e.Program, 64)
	e.Space = sanitizeActivityMessage(e.Space, 80)
	e.Tab = sanitizeActivityMessage(e.Tab, 80)
	e.Terminal = sanitizeActivityMessage(e.Terminal, 128)
	e.DedupKey = strings.TrimSpace(e.DedupKey)

	op := activityWriteOp{kind: opAddNotif, entry: e}
	al.commitOp(&op)
	return e
}

func (al *activityLog) recordError(opName, msg string, err error, terminal string) activityEntry {
	if al == nil {
		return activityEntry{}
	}
	now := time.Now()
	if opName == "" {
		opName = errOpTUI
	}
	e := activityEntry{
		V:        activitySchemaVersion,
		ID:       al.nextID(now),
		TS:       now.UnixMilli(),
		Kind:     activityKindError,
		Op:       sanitizeActivityMessage(opName, 64),
		Message:  sanitizeActivityMessage(msg, maxActivityMsgRunes),
		Terminal: sanitizeActivityMessage(terminal, 128),
	}
	if err != nil {
		e.Detail = sanitizeActivityDetail(err.Error(), maxActivityDetailRunes)
		var se *ship.Error
		if errors.As(err, &se) {
			e.ErrKind = sanitizeActivityMessage(string(se.Kind), 48)
			e.Hint = sanitizeActivityMessage(se.Hint, maxActivityMsgRunes)
		}
	}
	if e.Message == "" && err != nil {
		e.Message = sanitizeActivityMessage(err.Error(), maxActivityMsgRunes)
	}
	op := activityWriteOp{kind: opAddError, entry: e}
	al.commitOp(&op)
	return e
}

func (al *activityLog) recordErrorFromToast(msg string) {
	if al == nil || al.suppressToastErr {
		return
	}
	al.recordError(errOpTUI, msg, nil, "")
}

func (al *activityLog) recordErrorAndToast(op, msg string, err error, terminal string, show func(string, bool)) {
	if al != nil {
		al.recordError(op, msg, err, terminal)
		al.suppressToastErr = true
		defer func() { al.suppressToastErr = false }()
	}
	show(msg, true)
}

func (al *activityLog) setRead(id string, read bool) {
	if al == nil || id == "" {
		return
	}
	al.mu.RLock()
	var dk string
	found := false
	for i := range al.notifs {
		if al.notifs[i].ID == id {
			if al.notifs[i].Read == read {
				al.mu.RUnlock()
				return
			}
			dk = al.notifs[i].DedupKey
			found = true
			break
		}
	}
	al.mu.RUnlock()
	if !found {
		return
	}
	op := activityWriteOp{kind: opSetRead, id: id, dedupKey: dk, read: read}
	al.commitOp(&op)
}

func (al *activityLog) toggleRead(id string) (newRead, ok bool) {
	if al == nil || id == "" {
		return false, false
	}
	al.mu.RLock()
	var dk string
	for i := range al.notifs {
		if al.notifs[i].ID == id {
			newRead = !al.notifs[i].Read
			dk = al.notifs[i].DedupKey
			ok = true
			break
		}
	}
	al.mu.RUnlock()
	if !ok {
		return false, false
	}
	op := activityWriteOp{kind: opSetRead, id: id, dedupKey: dk, read: newRead}
	al.commitOp(&op)
	return newRead, true
}

func (al *activityLog) markAllRead() int {
	if al == nil {
		return 0
	}
	n := al.unreadCount()
	if n > 0 {
		op := activityWriteOp{kind: opMarkAllRead}
		al.commitOp(&op)
	}
	return n
}

func (al *activityLog) clearReadNotifications() int {
	if al == nil {
		return 0
	}
	al.mu.RLock()
	removed := 0
	for i := range al.notifs {
		if al.notifs[i].Read {
			removed++
		}
	}
	al.mu.RUnlock()
	if removed > 0 {
		op := activityWriteOp{kind: opClearRead}
		al.commitOp(&op)
	}
	return removed
}

func (al *activityLog) clearNotifications() int {
	if al == nil {
		return 0
	}
	al.mu.RLock()
	removed := len(al.notifs)
	al.mu.RUnlock()
	if removed > 0 {
		op := activityWriteOp{kind: opClearAll, clearKind: activityKindNotif}
		al.commitOp(&op)
	}
	return removed
}

func (al *activityLog) clearErrors() int {
	if al == nil {
		return 0
	}
	al.mu.RLock()
	removed := len(al.errs)
	al.mu.RUnlock()
	if removed > 0 {
		op := activityWriteOp{kind: opClearAll, clearKind: activityKindError}
		al.commitOp(&op)
	}
	return removed
}

func (al *activityLog) unreadCount() int {
	if al == nil {
		return 0
	}
	al.mu.RLock()
	defer al.mu.RUnlock()
	n := 0
	for i := range al.notifs {
		if !al.notifs[i].Read {
			n++
		}
	}
	return n
}

func (al *activityLog) errorCount() int {
	if al == nil {
		return 0
	}
	al.mu.RLock()
	defer al.mu.RUnlock()
	return len(al.errs)
}

// snapshotNotifications returns notifications sorted newest-first.
func (al *activityLog) snapshotNotifications() []activityEntry {
	if al == nil {
		return nil
	}
	al.mu.RLock()
	defer al.mu.RUnlock()
	return reverseCopy(al.notifs)
}

// snapshotErrors returns errors sorted newest-first.
func (al *activityLog) snapshotErrors() []activityEntry {
	if al == nil {
		return nil
	}
	al.mu.RLock()
	defer al.mu.RUnlock()
	return reverseCopy(al.errs)
}

func reverseCopy(src []activityEntry) []activityEntry {
	if len(src) == 0 {
		return nil
	}
	out := make([]activityEntry, len(src))
	for i := range src {
		out[i] = src[len(src)-1-i]
	}
	return out
}

func appendCapped(dst []activityEntry, e *activityEntry, capN int) []activityEntry {
	dst = append(dst, *e)
	if len(dst) > capN {
		copy(dst, dst[len(dst)-capN:])
		dst = dst[:capN]
	}
	return dst
}

func (al *activityLog) signalWriter() {
	if al.path == "" {
		return
	}
	al.writerMu.Lock()
	if al.writerStarted && al.writerCh != nil {
		select {
		case al.writerCh <- struct{}{}:
		default:
		}
	}
	al.writerMu.Unlock()
}

func (al *activityLog) runWriter(ch <-chan struct{}) {
	for range ch {
		al.flushPending()
	}
	al.flushPending()
}

func (al *activityLog) flushPending() {
	for {
		al.mu.RLock()
		if len(al.pendingOps) == 0 {
			al.mu.RUnlock()
			return
		}
		batch := make([]activityWriteOp, len(al.pendingOps))
		copy(batch, al.pendingOps)
		al.mu.RUnlock()

		if !al.flushBatch(batch) {
			return
		}
	}
}

func (al *activityLog) flushBatch(batch []activityWriteOp) bool {
	mergedN, mergedE, sz, err := al.applyBatchLocked(batch)
	if err != nil {
		return false
	}
	maxSeq := batch[len(batch)-1].seq
	al.mu.Lock()
	keep := al.pendingOps[:0]
	for i := range al.pendingOps {
		if al.pendingOps[i].seq > maxSeq {
			keep = append(keep, al.pendingOps[i])
		}
	}
	clear(al.pendingOps[len(keep):])
	al.pendingOps = keep
	for i := range al.pendingOps {
		mergedN, mergedE = applyActivityOp(mergedN, mergedE, &al.pendingOps[i])
	}
	al.notifs = mergedN
	al.errs = mergedE
	al.fileSize = sz
	al.mu.Unlock()
	return true
}

func sanitizeActivityMessage(raw string, maxRunes int) string {
	if raw == "" || maxRunes <= 0 {
		return ""
	}
	stripped := ansi.Strip(raw)
	var b strings.Builder
	b.Grow(min(len(stripped), maxRunes*4))
	count := 0
	prevSpace := false
	for _, r := range stripped {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			if !prevSpace && count > 0 {
				b.WriteByte(' ')
				count++
				prevSpace = true
			}
		} else {
			b.WriteRune(r)
			count++
			prevSpace = r == ' '
		}
		if count >= maxRunes {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func sanitizeActivityDetail(raw string, maxRunes int) string {
	if raw == "" || maxRunes <= 0 {
		return ""
	}
	stripped := ansi.Strip(raw)
	var b strings.Builder
	b.Grow(min(len(stripped), maxRunes*4))
	count := 0
	for _, r := range stripped {
		switch {
		case r == '\n':
			b.WriteByte('\n')
		case r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			continue
		default:
			b.WriteRune(r)
		}
		count++
		if count >= maxRunes {
			break
		}
	}
	return strings.TrimRight(b.String(), " \n")
}

func formatDiagnosticSnippet(e *activityEntry) string {
	if e == nil {
		return ""
	}
	ts := time.UnixMilli(e.TS).UTC().Format(time.RFC3339)
	op := e.Op
	if op == "" {
		op = "tui"
	}
	kind := e.ErrKind
	if kind == "" {
		kind = "error"
	}
	term := e.Terminal
	if term == "" {
		term = "-"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[%s] op=%s kind=%s terminal=%s", ts, op, kind, term)
	if e.Count > 1 {
		fmt.Fprintf(&b, " count=%d", e.Count)
	}
	b.WriteByte('\n')
	fmt.Fprintf(&b, "message: %s\n", e.Message)
	if e.Hint != "" {
		fmt.Fprintf(&b, "hint: %s\n", e.Hint)
	}
	if e.Detail != "" {
		fmt.Fprintf(&b, "detail: %s", e.Detail)
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatRelativeAge(tsMs int64, now time.Time) string {
	if tsMs <= 0 {
		return ""
	}
	d := max(0, now.Sub(time.UnixMilli(tsMs)))
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func truncateRunes(s string, maxR int) string {
	if maxR <= 0 || utf8.RuneCountInString(s) <= maxR {
		return s
	}
	return string([]rune(s)[:maxR])
}
