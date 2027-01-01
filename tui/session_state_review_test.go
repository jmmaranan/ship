package tui

import (
	"encoding/json"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func twoSpaceSnapshot(t *testing.T, version uint64) ship.DocSnapshot {
	t.Helper()
	s := ship.NewSession(ship.SessionOptions{})
	s.ApplyInitial(0, nil)
	s.CreateSpaceWithIDs("", "sp1", "one", "/tmp", "tb1", "a", "t1")
	s.CreateSpaceWithIDs("", "sp2", "two", "/tmp", "tb2", "b", "t2")
	md, _ := s.Doc("")
	raw, err := json.Marshal(md.Doc)
	if err != nil {
		t.Fatal(err)
	}
	return ship.DocSnapshot{Version: version, Value: raw}
}

// closePanesAfter frees the panes an app without a running loop has opened.
func closePanesAfter(t *testing.T, a *App) {
	t.Helper()
	t.Cleanup(func() {
		for _, rt := range a.runtimes {
			rt.close()
		}
	})
}

func restoringApp(t *testing.T, saved *savedSessionState) *App {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	closePanesAfter(t, a)
	a.stateStore = newSessionStateStore(writeTestSessionState(t, saved))
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live"}, {Address: "t2", State: "live"}})
	return a
}

// Input that arrives before any pane is on screen cannot mean "stay here", so
// typing ahead while ship starts must not lose the saved pane.
func TestInputBeforeLayoutLoadsKeepsRestore(t *testing.T) {
	for name, ev := range map[string]uv.Event{
		"key":   uv.KeyPressEvent{Code: 'l', Text: "l"},
		"paste": uv.PasteEvent{Content: "ls"},
		"wheel": uv.MouseWheelEvent{X: 5, Y: 5, Button: uv.MouseWheelUp},
	} {
		t.Run(name, func(t *testing.T) {
			a := restoringApp(t, &savedSessionState{V: 1, SpaceID: "sp2", TabID: "tb2", Terminal: "t2"})
			a.input.handleEvent(ev)
			a.sync.applyFetchedDoc("", twoSpaceSnapshot(t, 1))
			if got := a.session.ActiveTerminalAddr(); got != "t2" {
				t.Fatalf("opened on %q, want the saved pane t2", got)
			}
		})
	}
}

// Once a pane is on screen, any typing keeps the user there, also when the keys
// arrive in one burst behind an event that is not input.
func TestTypingStopsLateRemoteRestore(t *testing.T) {
	for name, burst := range map[string]bool{"single key": false, "burst": true} {
		t.Run(name, func(t *testing.T) {
			a := restoringApp(t, &savedSessionState{V: 1, Machine: "devbox", SpaceID: "sp2", TabID: "tb2", Terminal: "devbox/t2"})
			a.sync.applyFetchedDoc("", twoSpaceSnapshot(t, 1))
			if a.runtimes["t1"] == nil {
				a.runtimes["t1"] = newPaneRuntime(a, "t1", 80, 24)
			}
			key := uv.KeyPressEvent{Code: 'l', Text: "l"}
			if burst {
				if _, _, ok := a.input.tryCoalesceEvent(key, nil, nil, func() {}); !ok {
					t.Fatal("key did not take the burst path")
				}
			} else {
				a.input.handleEvent(key)
			}
			a.sync.applyFetchedDoc("devbox", twoSpaceSnapshot(t, 1))
			if got := a.session.ActiveTerminalAddr(); got != "t1" {
				t.Fatalf("focus moved to %q while typing in t1", got)
			}
		})
	}
}
