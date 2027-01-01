package tui_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

func TestInputKittyAndLegacyShiftedPrefixChords(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "keys", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
				},
			}},
		}},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	var reloads atomic.Int32
	cfg := ship.DefaultConfig()
	cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+shift+r", Action: "reload_config"},
		{Key: "prefix+?", Action: "toggle_sidebar"},
		{Key: "prefix+{", Action: "resize_mode"},
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{
		Client:      core,
		Config:      cfg,
		Backend:     hb,
		NoAutoSpawn: true,
		OnReload: func() (ship.Config, ship.Palette, error) {
			reloads.Add(1)
			return cfg, ship.Palette{}, nil
		},
	})

	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "keys")
	}, "initial render")

	// Kitty-style Shift+R (Code:'r', Mod:ModShift, ShiftedCode:'R')
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: 'r', Mod: uv.ModShift, ShiftedCode: 'R'})
	waitCond(t, 2*time.Second, func() bool { return reloads.Load() == 1 }, "Kitty prefix+shift+r reload")

	// Legacy-style Shift+R (Code:'R', Text:"R", Mod:0)
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: 'R', Text: "R"})
	waitCond(t, 2*time.Second, func() bool { return reloads.Load() == 2 }, "Legacy prefix+shift+r reload")

	// Kitty-style '?' (Code:'/', Mod:ModShift, ShiftedCode:'?')
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: '/', Mod: uv.ModShift, ShiftedCode: '?'})
	waitCond(t, 2*time.Second, func() bool {
		return !strings.Contains(screenText(t, app), "SPACES")
	}, "Kitty prefix+? toggled sidebar off")

	// Legacy-style '?' (Code:'?', Text:"?")
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: '?', Text: "?"})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "SPACES")
	}, "Legacy prefix+? toggled sidebar on")

	// Kitty-style '{' enters sticky ResizeMode
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: '[', Mod: uv.ModShift, ShiftedCode: '{'})
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "RESIZE")
	}, "Kitty prefix+{ entered resize mode")
	hb.send(uv.KeyPressEvent{Code: uv.KeyEscape})
	waitCond(t, 2*time.Second, func() bool {
		return !strings.Contains(screenText(t, app), "RESIZE")
	}, "Esc exited resize mode")
}

func TestInputClosePaneCallerAndKeepSafety(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp", Keep: false})
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "live", Cwd: "/tmp", Keep: true})
	core.SeedTerminal(&ship.Terminal{Address: "t3", State: "live", Cwd: "/tmp", Keep: false})

	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "safe", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{
						{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
						{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
						{ID: "b3", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3"}},
					},
				},
			}},
		}},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var events []string
	var killed []string
	var removed []string
	var setKeepOff []string
	var clearedLabels []string
	core.SetKeepFunc = func(_ context.Context, addr string, keep bool) (ship.Terminal, error) {
		mu.Lock()
		events = append(events, fmt.Sprintf("keep:%s:%v", addr, keep))
		if !keep {
			setKeepOff = append(setKeepOff, addr)
		}
		mu.Unlock()
		return ship.Terminal{Address: addr, State: "live", Keep: keep}, nil
	}
	core.KillTerminalFunc = func(_ context.Context, addr string) (ship.Terminal, error) {
		mu.Lock()
		events = append(events, "kill:"+addr)
		killed = append(killed, addr)
		mu.Unlock()
		return ship.Terminal{Address: addr, State: "finished"}, nil
	}
	core.RemoveTerminalFunc = func(_ context.Context, addr string) error {
		mu.Lock()
		events = append(events, "rm:"+addr)
		removed = append(removed, addr)
		mu.Unlock()
		return nil
	}
	core.SetLabelsFunc = func(_ context.Context, addr string, labels map[string]string) (ship.Terminal, error) {
		if v, ok := labels[ship.LabelSpace]; ok && v == "" {
			mu.Lock()
			clearedLabels = append(clearedLabels, addr)
			mu.Unlock()
		}
		return ship.Terminal{Address: addr, State: "live", Labels: labels}, nil
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{
		Client:      core,
		Config:      ship.DefaultConfig(),
		Caller:      "t1", // Our own host terminal: must never be killed.
		Backend:     hb,
		NoAutoSpawn: true,
	})

	waitCond(t, 2*time.Second, func() bool {
		return len(core.Streams()) >= 3
	}, "all 3 streams attached")

	// Focus and close t1 (Caller) -> labels cleared, NOT killed.
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "t1"}})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "close_pane"})

	// Focus and close t2 (Keep==true) -> SetKeep(false), then killed and removed.
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "t2"}})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "close_pane"})

	// Focus and close t3 (normal) -> killed and removed without SetKeep.
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "t3"}})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "close_pane"})

	waitCond(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(clearedLabels) == 1 && len(setKeepOff) == 1 && len(killed) == 2 && len(removed) == 2
	}, "Caller preserved while Keep and normal panes killed and removed")
	mu.Lock()
	defer mu.Unlock()
	if clearedLabels[0] != "t1" {
		t.Fatalf("unexpected cleared labels target: %v", clearedLabels)
	}
	if setKeepOff[0] != "t2" {
		t.Fatalf("unexpected SetKeep(false) target: %v", setKeepOff)
	}
	idxKeep := slices.Index(events, "keep:t2:false")
	idxKill := slices.Index(events, "kill:t2")
	idxRm := slices.Index(events, "rm:t2")
	if idxKeep < 0 || idxKill <= idxKeep || idxRm <= idxKill {
		t.Fatalf("expected t2 sequence keep:false -> kill -> rm, got %v", events)
	}
	if slices.Contains(events, "kill:t1") || slices.Contains(events, "rm:t1") {
		t.Fatalf("Caller t1 must never be killed or removed: %v", events)
	}
}

func TestInputMouseSelectionAndOSC52Copy(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "sel", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tab1", Name: "1",
				Root: &ship.Node{
					ID: "tab1", Type: ship.NodeRow,
					Children: []*ship.Node{{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
				},
			}},
		}},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	hb := newHeadlessBackend(100, 30)
	app := startApp(t, tui.Options{
		Client:      core,
		Config:      ship.DefaultConfig(),
		Backend:     hb,
		NoAutoSpawn: true,
	})

	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "stream attached")
	core.Streams()[0].PushData([]byte("hello shipworld\r\n"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(screenText(t, app), "shipworld")
	}, "pane text blitted")
	lines := strings.Split(screenText(t, app), "\n")
	row := -1
	for i, l := range lines {
		if strings.Contains(l, "shipworld") {
			row = i
			t.Logf("shipworld row=%d line=%q", i, strings.TrimSpace(l))
		}
	}
	if row < 0 {
		t.Fatal("shipworld missing")
	}

	// Double-click inside inner pane on the row containing "shipworld".
	idx := strings.Index(lines[row], "shipworld")
	if idx < 0 {
		t.Fatal("shipworld missing on matched row")
	}
	col := len([]rune(lines[row][:idx])) + 2
	hb.send(uv.MouseClickEvent{X: col, Y: row, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: col, Y: row, Button: uv.MouseLeft})
	hb.send(uv.MouseClickEvent{X: col, Y: row, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: col, Y: row, Button: uv.MouseLeft})

	wantEnc := base64.StdEncoding.EncodeToString([]byte("shipworld"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b]52;c;"+wantEnc)
	}, "OSC 52 clipboard sequence emitted for double-clicked word")
}
