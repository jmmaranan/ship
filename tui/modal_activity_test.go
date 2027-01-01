package tui

import (
	"encoding/json"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func seedActivityApp(t *testing.T, w, h int) *App {
	t.Helper()
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	cfg.StatusBar = true
	cfg.Notifications = "off" // Recording must stay ON even when OS alerts are off.
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)

	terms := []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}},
		{Address: "t2", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "idle"}},
	}
	a.session.ApplyInitial(0, terms)
	doc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID: "sp1", Name: "ship2",
		Tabs: []ship.Tab{{ID: "tb1", Name: "work", Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}}},
	}}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.session.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2}); err != nil {
		t.Fatal(err)
	}
	a.sync.seedAgentNotifState()
	a.comp.renderFrame()
	return a
}

func TestActivityStartupSilentSeedAndTransitionsAndDedup(t *testing.T) {
	a := seedActivityApp(t, 100, 30)
	if a.activity.unreadCount() != 0 || a.activity.errorCount() != 0 {
		t.Fatalf("startup should not flood activity log: notif=%d err=%d", a.activity.unreadCount(), a.activity.errorCount())
	}

	// Transition t1 working -> blocked, then duplicate heartbeat.
	if _, err := a.session.ApplyEvent(&ship.Event{
		Method: "event", Type: "status", Terminal: "t1",
		Data: []byte(`{"status":{"state":"blocked","message":"approve rm"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	a.sync.checkAgentTransition("t1")
	a.sync.checkAgentTransition("t1")
	if got := a.activity.unreadCount(); got != 1 {
		t.Fatalf("dedup failed: unread=%d, want 1", got)
	}

	// Explicit toast info records notification; error toast records error once.
	_, _ = a.dispatchAction("toast", map[string]any{"message": "build done"})
	a.activity.recordErrorAndToast("doc.set", "sync conflict", &ship.Error{Kind: ship.ErrConflict, Hint: "refetching"}, "", a.showToastNow)
	if a.activity.unreadCount() != 2 || a.activity.errorCount() != 1 {
		t.Fatalf("counts = (notif:%d, err:%d), want (2, 1)", a.activity.unreadCount(), a.activity.errorCount())
	}
}

func TestActivityModalTabsNotificationsErrorsAndMobile(t *testing.T) {
	var oscOut strings.Builder
	a := seedActivityApp(t, 100, 30)
	a.comp.scr = uv.NewTerminalScreen(&oscOut, uv.Environ{"TERM=xterm-256color"})
	a.comp.scr.Resize(100, 30)

	n1 := a.activity.recordNotification(activityEntry{Level: activityLevelBlocked, Message: "approve edit", Terminal: "t1", Program: "claude", Space: "ship2", Tab: "work"})
	a.activity.recordNotification(activityEntry{Level: activityLevelDone, Message: "finished task", Terminal: "gone99", Program: "codex"})
	a.activity.recordError("machine.add", "ssh refused", &ship.Error{Kind: ship.ErrIO, Hint: "check ssh config", Message: "conn refused"}, "")
	a.activity.recordError("machine.add", "ssh refused", &ship.Error{Kind: ship.ErrIO, Hint: "check ssh config", Message: "conn refused"}, "")

	// open_notifications opens modal on Notifications tab; 2nd call toggles closed.
	_, _ = a.dispatchAction("open_notifications", nil)
	if len(a.input.modals) != 1 || a.input.modals[0].modal.ID() != modalActivityID {
		t.Fatal("open_notifications did not open activityModal")
	}
	m := a.input.modals[0].modal.(*activityModal)
	if m.tab != activityTabNotifications {
		t.Fatalf("expected Notifications tab, got %v", m.tab)
	}
	a.comp.renderFrame()
	scr := dumpScreen(a.comp.scr)
	for _, want := range []string{"Notifications (2)", "Errors (1)", "approve edit", "BLOCKED"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("activity modal missing %q:\n%s", want, scr)
		}
	}

	// Switch tabs with Alt+2, Tab, Shift+Tab.
	m.HandleKey(uv.KeyPressEvent{Code: '2', Mod: uv.ModAlt})
	if m.tab != activityTabErrors {
		t.Fatalf("Alt+2 did not switch to Errors")
	}
	a.comp.renderFrame()
	if errScr := dumpScreen(a.comp.scr); !strings.Contains(errScr, "×2") {
		t.Fatalf("Errors tab missing ×2 repeat badge:\n%s", errScr)
	}

	// Enter toggles inline error detail; y copies OSC 52 diagnostic snippet.
	m.HandleKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	if m.expandedErrID == "" {
		t.Fatal("Enter on Errors row did not expand detail pane")
	}
	oscOut.Reset()
	m.HandleKey(uv.KeyPressEvent{Code: 'y'})
	_ = a.comp.scr.Flush()
	if !strings.Contains(oscOut.String(), "\x1b]52;c;") {
		t.Fatalf("y on Errors row did not emit OSC 52 clipboard: %q", oscOut.String())
	}

	// c clears errors.
	m.HandleKey(uv.KeyPressEvent{Code: 'c'})
	if a.activity.errorCount() != 0 {
		t.Fatalf("c did not clear errors: %d", a.activity.errorCount())
	}

	// Mobile Tab stays self-contained inside Notifications <-> Errors.
	a.cfg.LayoutMode = "mobile"
	a.comp.width, a.comp.height = 60, 20
	a.comp.scr.Resize(60, 20)
	m.HandleKey(uv.KeyPressEvent{Code: uv.KeyTab})
	if m.tab != activityTabNotifications || len(a.input.modals) != 1 {
		t.Fatalf("mobile Tab escaped activityModal: tab=%v modals=%d", m.tab, len(a.input.modals))
	}

	// Filter notifications, u toggles read, U marks all read, Enter on gone99 marks read and shows toast.
	assertActivityFilterAndBulkOps(t, a, m, n1.ID)
}

func assertActivityFilterAndBulkOps(t *testing.T, a *App, m *activityModal, n1ID string) {
	t.Helper()
	m.HandleKey(uv.KeyPressEvent{Code: '/'})
	m.HandlePaste(uv.PasteEvent{Content: "finished"})
	m.HandleKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(m.notifs.rows) != 1 || m.notifs.rows[0].Terminal != "gone99" {
		t.Fatalf("filter mismatch: %+v", m.notifs.rows)
	}
	m.HandleKey(uv.KeyPressEvent{Code: uv.KeyEnter}) // Activate gone99 -> closes modal, marks read, toast.
	if len(a.input.modals) != 0 || !strings.Contains(a.toast.text, "gone99") {
		t.Fatalf("stale terminal activate unexpected: modals=%d toast=%q", len(a.input.modals), a.toast.text)
	}
	if a.activity.unreadCount() != 1 {
		t.Fatalf("expected 1 unread left (n1=%s), got %d", n1ID, a.activity.unreadCount())
	}

	// Re-open, mark all read (Shift+U), clear read (c), check tiny viewports & toggle closed.
	_, _ = a.dispatchAction("open_notifications", nil)
	m = a.input.modals[0].modal.(*activityModal)
	m.HandleKey(uv.KeyPressEvent{Code: 'U', Mod: uv.ModShift})
	if a.activity.unreadCount() != 0 {
		t.Fatalf("Shift+U did not mark all read: %d", a.activity.unreadCount())
	}
	m.HandleKey(uv.KeyPressEvent{Code: 'c'})
	if len(a.activity.snapshotNotifications()) != 0 {
		t.Fatalf("c did not clear read notifications")
	}
	for _, sz := range [][2]int{{40, 5}, {60, 6}, {80, 24}} {
		a.comp.width, a.comp.height = sz[0], sz[1]
		a.comp.scr.Resize(sz[0], sz[1])
		a.comp.renderFrame()
		if m.Bounds(uv.Rect(0, 0, sz[0], sz[1])).Empty() {
			t.Fatalf("empty activityModal bounds at %dx%d", sz[0], sz[1])
		}
	}
	_, _ = a.dispatchAction("open_notifications", nil)
	if len(a.input.modals) != 0 {
		t.Fatal("2nd open_notifications did not toggle modal closed")
	}
}
