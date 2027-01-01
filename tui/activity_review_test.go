//go:build unix

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func activityMessages(entries []activityEntry) string {
	msgs := make([]string, 0, len(entries))
	for i := range entries {
		msgs = append(msgs, entries[i].Message)
	}
	return strings.Join(msgs, ",")
}

// TestNotifyTextKeepsUnicode guards against filtering UTF-8 text byte by byte:
// continuation bytes overlap the C1 control range.
func TestNotifyTextKeepsUnicode(t *testing.T) {
	const text = "Freigabe nötig… “rm” → ✓ 日本語 😀"
	if got := sanitizeNotifyText(text, false); got != text {
		t.Errorf("sanitizeNotifyText = %q, want %q", got, text)
	}
	for _, backend := range []notifyBackend{notifyBackendOSC9, notifyBackendOSC99, notifyBackendOSC777} {
		seq := formatOSCNotification(backend, "ship", text, false)
		if !utf8.ValidString(seq) || !strings.Contains(seq, text) {
			t.Errorf("backend %d mangled the text: %q", backend, seq)
		}
	}
	// C1 controls encoded as UTF-8 and raw invalid bytes must still be removed.
	for _, bad := range []string{"a\u009cb", "a\u009d9;xb", "a\x9cb", "a\x1b]9;xb", "a\x07b"} {
		got := sanitizeNotifyText(bad, false)
		if !utf8.ValidString(got) || strings.ContainsAny(got, "\x1b\x07\u009c\u009d") {
			t.Errorf("sanitizeNotifyText(%q) = %q", bad, got)
		}
	}
}

// TestActivityEntriesSurviveFailedWrite covers a write failure that later
// clears up, such as a full disk: nothing recorded meanwhile may be lost.
func TestActivityEntriesSurviveFailedWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "activity.jsonl")
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // blocks MkdirAll
		t.Fatal(err)
	}
	al := newActivityLog(path)
	al.start()
	al.recordNotification(activityEntry{Message: "first"})
	al.close(2 * time.Second)

	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	al.start()
	al.recordNotification(activityEntry{Message: "second"})
	al.close(2 * time.Second)

	if got := activityMessages(al.snapshotNotifications()); got != "second,first" {
		t.Errorf("entries in memory = %q, want both", got)
	}
	if got := activityMessages(newActivityLog(path).snapshotNotifications()); got != "second,first" {
		t.Errorf("entries on disk = %q, want both", got)
	}
}

// TestActivityOversizedLineKeepsLaterEntries checks that one overlong line is
// skipped instead of ending the load, which the next rewrite makes permanent.
func TestActivityOversizedLineKeepsLaterEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.jsonl")
	line := func(id int) string {
		return fmt.Sprintf(`{"v":1,"id":"%d","ts":%d,"kind":"notification","message":"m%d"}`+"\n", id, id, id)
	}
	seed := line(1) + strings.Repeat("x", 2*maxActivityScanBytes) + "\n" + line(2)
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	al := newActivityLog(path)
	al.start()
	al.recordNotification(activityEntry{Message: "new"})
	al.close(2 * time.Second)
	if got := activityMessages(newActivityLog(path).snapshotNotifications()); got != "new,m2,m1" {
		t.Errorf("entries = %q, want new,m2,m1", got)
	}
}

// TestActivityRecordingNeverBlocksOnDisk holds the file lock the way a stalled
// second window would. Recording runs on the UI loop and must not wait for it.
func TestActivityRecordingNeverBlocksOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.jsonl")
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // G304: path under t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	al := newActivityLog(path)
	al.start()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 3 * activityQueueSize {
			al.recordNotification(activityEntry{Message: fmt.Sprint(i)})
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("recording blocked while another process held the file lock")
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	<-done
	al.close(5 * time.Second)
}

func newActivityModalApp(t *testing.T, tab activityTab) (*App, *activityModal) {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.input.openActivityModal(tab)
	m, ok := a.input.modals[len(a.input.modals)-1].modal.(*activityModal)
	if !ok {
		t.Fatal("activity modal is not open")
	}
	return a, m
}

// TestActivityShiftKeysRejectOtherModifiers: Shift+C deletes everything, so
// Ctrl+Shift+C (copy in most terminals) and similar chords must not trigger it.
func TestActivityShiftKeysRejectOtherModifiers(t *testing.T) {
	for _, mod := range []uv.KeyMod{uv.ModCtrl, uv.ModAlt, uv.ModSuper, uv.ModMeta, uv.ModHyper} {
		a, m := newActivityModalApp(t, activityTabNotifications)
		a.activity.recordNotification(activityEntry{Message: "keep"})
		m.refresh(activityTabNotifications)
		m.HandleKey(uv.KeyPressEvent{Code: 'u', ShiftedCode: 'U', Mod: uv.ModShift | mod})
		if a.activity.unreadCount() != 1 {
			t.Errorf("Shift+U with modifier %v marked everything read", mod)
		}
		m.HandleKey(uv.KeyPressEvent{Code: 'c', ShiftedCode: 'C', Mod: uv.ModShift | mod})
		if len(a.activity.snapshotNotifications()) != 1 {
			t.Errorf("Shift+C with modifier %v cleared all notifications", mod)
		}
	}
	a, m := newActivityModalApp(t, activityTabNotifications)
	a.activity.recordNotification(activityEntry{Message: "drop"})
	m.HandleKey(uv.KeyPressEvent{Code: 'c', ShiftedCode: 'C', Text: "C", Mod: uv.ModShift})
	if len(a.activity.snapshotNotifications()) != 0 {
		t.Error("plain Shift+C must still clear all notifications")
	}
}

// TestActivityTabKeysWorkWhileFiltering follows specs/tui/tabs.md section 4:
// tab shortcuts are suppressed only during key capture.
func TestActivityTabKeysWorkWhileFiltering(t *testing.T) {
	for name, key := range map[string]uv.KeyPressEvent{
		"ctrl+tab": {Code: uv.KeyTab, Mod: uv.ModCtrl},
		"tab":      {Code: uv.KeyTab},
		"alt+2":    {Code: '2', Mod: uv.ModAlt},
	} {
		_, m := newActivityModalApp(t, activityTabNotifications)
		m.HandleKey(uv.KeyPressEvent{Code: '/', Text: "/"})
		if !m.notifs.filtering {
			t.Fatal("filter typing did not start")
		}
		m.HandleKey(key)
		if m.tab != activityTabErrors || m.notifs.filtering {
			t.Errorf("%s while typing a filter: tab=%d filtering=%v", name, m.tab, m.notifs.filtering)
		}
	}
}

// TestActivityRepeatedErrorKeepsSelection: an error that repeats while its
// detail is open must stay selected and expanded.
func TestActivityRepeatedErrorKeepsSelection(t *testing.T) {
	a, m := newActivityModalApp(t, activityTabErrors)
	a.activity.recordError("doc.get", "timeout", nil, "")
	a.activity.recordError("other", "other", nil, "")
	m.refresh(activityTabErrors)
	m.setCursor(&m.errs, 1)
	m.HandleKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.activity.recordError("doc.get", "timeout", nil, "")
	m.refresh(activityTabErrors)
	if got := m.errs.rows[m.errs.cursor].Message; got != "timeout" {
		t.Errorf("selection moved to %q after a repeat", got)
	}
	if h, e := m.expandedDetailHeight(20); h == 0 || e.Message != "timeout" {
		t.Error("open detail closed when the error repeated")
	}
}

// TestActivityAlertAfterMissedEvents: when the event stream drops events, the
// "missed" resync carries the only sign that an agent is now blocked.
func TestActivityAlertAfterMissedEvents(t *testing.T) {
	a := seedActivityApp(t, 100, 30)
	a.sync.applyCoreEvent(&ship.Event{Method: "missed", Seq: 50, Terminals: []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "blocked", Message: "approve?"}},
		{Address: "t2", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "idle"}},
	}})
	if got := activityMessages(a.activity.snapshotNotifications()); got != "approve?" {
		t.Errorf("notifications after resync = %q, want approve?", got)
	}
}

// TestActivityFinishedTurnAlertsOnce replays the core's real event order: the
// status change arrives first and the turn counter follows as its own event.
func TestActivityFinishedTurnAlertsOnce(t *testing.T) {
	for name, seen := range map[string]string{"earlier turns seen": "1", "earlier turns unseen": "0"} {
		a := seedActivityApp(t, 120, 36)
		seq := uint64(10)
		send := func(kind, data string) {
			seq++
			a.sync.applyCoreEvent(&ship.Event{Method: "event", Type: kind, Seq: seq, Terminal: "t2", Data: []byte(data)})
		}
		send("turn", `{"turn":1}`)
		send("labels", `{"labels":{"herdr.seen":"`+seen+`"}}`)
		_ = a.activity.clearNotifications()

		for turn := 2; turn <= 3; turn++ {
			send("status", `{"status":{"state":"working"}}`)
			send("status", `{"status":{"state":"done","msg":"ready"}}`)
			send("turn", fmt.Sprintf(`{"turn":%d}`, turn))
			if got := len(a.activity.snapshotNotifications()); got != turn-1 {
				t.Errorf("%s: %d alerts after %d finished turns", name, got, turn-1)
			}
		}

		_ = a.activity.clearNotifications()
		send("status", `{"status":{"state":"working"}}`)
		send("status", `{"status":{"state":"blocked","msg":"approve?"}}`)
		send("turn", `{"turn":4}`)
		if got := len(a.activity.snapshotNotifications()); got != 1 {
			t.Errorf("%s: %d alerts for one blocked agent", name, got)
		}
	}
}
