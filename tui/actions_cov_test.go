package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

func TestActionsAndModesCoverage(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{
		Address: "t1", State: "live", Cwd: "/tmp",
		Status: &ship.Status{State: "working"},
	})
	core.SeedTerminal(&ship.Terminal{
		Address: "t2", State: "live", Cwd: "/tmp",
		Status: &ship.Status{State: "blocked"},
	})
	core.SeedTerminal(&ship.Terminal{
		Address: "t3", State: "live", Cwd: "/tmp",
		Status: &ship.Status{State: "done"}, Turn: 2,
	})
	core.SeedTerminal(&ship.Terminal{Address: "t4", State: "live", Cwd: "/tmp"})

	var nextTerm atomic.Int32
	nextTerm.Store(10)
	core.RunTerminalFunc = func(_ context.Context, req ship.RunRequest) (ship.Terminal, error) {
		addr := fmt.Sprintf("t%d", nextTerm.Add(1))
		term := ship.Terminal{Address: addr, State: "live", Cwd: req.Cwd, Labels: req.Labels}
		core.SeedTerminal(&term)
		return term, nil
	}

	doc := ship.LayoutDoc{
		Spaces: []ship.Space{
			{
				ID: "s1", Name: "one", Folder: "/tmp",
				Tabs: []ship.Tab{
					{
						ID: "tab1", Name: "a",
						Root: &ship.Node{
							ID: "tab1", Type: ship.NodeRow,
							Children: []*ship.Node{
								{ID: "b1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
								{ID: "b2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
							},
						},
					},
					{
						ID: "tab2", Name: "b",
						Root: &ship.Node{
							ID: "tab2", Type: ship.NodeRow,
							Children: []*ship.Node{{ID: "b3", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3"}}},
						},
					},
				},
			},
			{
				ID: "s2", Name: "two", Folder: "/tmp",
				Tabs: []ship.Tab{{
					ID: "tab3", Name: "c",
					Root: &ship.Node{
						ID: "tab3", Type: ship.NodeRow,
						Children: []*ship.Node{{ID: "b4", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t4"}}},
					},
				}},
			},
		},
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatal(err)
	}

	hb := newHeadlessBackend(120, 36)
	app := startApp(t, tui.Options{Client: core, Config: ship.DefaultConfig(), Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 4 }, "all 4 streams attached")

	// Exercise space/tab/pane/stack/focus/swap/triage actions via Execute.
	actions := []ship.ControlRequest{
		{Op: "do", Action: "toast", Args: map[string]any{"message": "hello", "error": "true"}},
		{Op: "do", Action: "next_space"},
		{Op: "do", Action: "prev_space"},
		{Op: "do", Action: "select_space", Args: map[string]any{"space_id": "s2"}},
		{Op: "do", Action: "select_space", Args: map[string]any{"space_id": "s1"}},
		{Op: "do", Action: "next_tab"},
		{Op: "do", Action: "prev_tab"},
		{Op: "do", Action: "select_tab", Args: map[string]any{"index": "2"}},
		{Op: "do", Action: "select_tab", Args: map[string]any{"tab_id": "tab1"}},
		{Op: "do", Action: "focus_right"},
		{Op: "do", Action: "focus_left"},
		{Op: "do", Action: "focus_down"},
		{Op: "do", Action: "focus_up"},
		{Op: "do", Action: "swap_right"},
		{Op: "do", Action: "swap_left"},
		{Op: "do", Action: "swap_down"},
		{Op: "do", Action: "swap_up"},
		{Op: "do", Action: "split_down"},
		{Op: "do", Action: "stack_pane"},
		{Op: "do", Action: "stack_next"},
		{Op: "do", Action: "stack_prev"},
		{Op: "do", Action: "unstack_pane"},
		{Op: "do", Action: "equalize_panes"},
		{Op: "do", Action: "toggle_zoom"},
		{Op: "do", Action: "toggle_zoom"},
		{Op: "do", Action: "toggle_pin"},
		{Op: "do", Action: "mark_seen"},
		{Op: "do", Action: "jump_attention"},
		{Op: "do", Action: "focus_sidebar"},
		{Op: "do", Action: "reload_config"},
	}
	for _, req := range actions {
		if _, err := app.Execute(context.Background(), req); err != nil {
			t.Fatalf("Execute(%+v): %v", req, err)
		}
	}
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "unknown_act"}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("unknown action err = %v, want ErrInvalid", err)
	}
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do"}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("missing action err = %v, want ErrInvalid", err)
	}

	// SidebarFocus keyboard navigation incl. Kitty '*' (S5).
	hb.send(uv.KeyPressEvent{Code: 'j'})
	hb.send(uv.KeyPressEvent{Code: 'k'})
	hb.send(uv.KeyPressEvent{Code: uv.KeyTab})
	hb.send(uv.KeyPressEvent{Code: '8', Mod: uv.ModShift, ShiftedCode: '*'})
	hb.send(uv.KeyPressEvent{Code: 'u'})
	hb.send(uv.KeyPressEvent{Code: uv.KeyEnter})

	// ScrollMode keys incl. g and Shift+G (S5).
	core.Streams()[0].PushData([]byte(strings.Repeat("line\r\n", 40)))
	time.Sleep(30 * time.Millisecond)
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "scroll_mode"})
	hb.send(uv.KeyPressEvent{Code: 'k'})
	hb.send(uv.KeyPressEvent{Code: 'j'})
	hb.send(uv.KeyPressEvent{Code: 'u'})
	hb.send(uv.KeyPressEvent{Code: 'd'})
	hb.send(uv.KeyPressEvent{Code: 'g'})
	hb.send(uv.KeyPressEvent{Code: 'g', Mod: uv.ModShift, ShiftedCode: 'G'})
	hb.send(uv.KeyPressEvent{Code: 'q'})

	// Focus/Blur, Paste, Wheel, Sidebar drag, and Divider drag.
	hb.send(uv.BlurEvent{})
	hb.send(uv.FocusEvent{})
	hb.send(uv.PasteEvent{Content: "pasted"})
	hb.send(uv.MouseWheelEvent{X: 40, Y: 5, Button: uv.MouseWheelUp})
	hb.send(uv.MouseWheelEvent{X: 40, Y: 5, Button: uv.MouseWheelDown})
	hb.send(uv.MouseClickEvent{X: 27, Y: 10, Button: uv.MouseLeft})
	hb.send(uv.MouseMotionEvent{X: 32, Y: 10, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 32, Y: 10, Button: uv.MouseLeft})

	// Close tab and delete space + ReloadConfig.
	app.ReloadConfig(ship.DefaultConfig(), ship.Palette{})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "close_tab"})
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "delete_space"})

	// Exercise DocGet error toast dedup/backoff (S3).
	var getErrs atomic.Int32
	core.DocGetFunc = func(_ context.Context, _, machine string) (ship.DocSnapshot, error) {
		if machine == "peer1" && getErrs.Add(1) == 1 {
			return ship.DocSnapshot{}, errors.New("peer down")
		}
		raw, _ := json.Marshal(ship.LayoutDoc{})
		return ship.DocSnapshot{Value: raw, Version: 1}, nil
	}
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "doc", Machine: "peer1", Data: json.RawMessage(`{"name":"herdr-app","version":1}`)})
	waitCond(t, 2*time.Second, func() bool { return getErrs.Load() >= 2 }, "DocGet backoff retry for peer1")

	// Drag-select across pane text -> emits OSC 52 (M9) and covers handleMouseMotion + paneAt.
	core.Streams()[0].PushData([]byte("dragselect\r\n"))
	time.Sleep(30 * time.Millisecond)
	hb.send(uv.MouseClickEvent{X: 29, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseMotionEvent{X: 36, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 36, Y: 2, Button: uv.MouseLeft})

	// Triple-click selects full line (lineMode == true) and click on pane header hits focusNodeByID.
	hb.send(uv.MouseClickEvent{X: 32, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 32, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseClickEvent{X: 32, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 32, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseClickEvent{X: 32, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 32, Y: 2, Button: uv.MouseLeft})
	hb.send(uv.MouseClickEvent{X: 35, Y: 1, Button: uv.MouseLeft})
	hb.send(uv.MouseReleaseEvent{X: 35, Y: 1, Button: uv.MouseLeft})

	// Mount an unmounted live terminal via focus_terminal and verify keymap aliases/function keys.
	core.SeedTerminal(&ship.Terminal{Address: "orphan1", State: "live", Cwd: "/tmp"})
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "created", Terminal: "orphan1", Data: json.RawMessage(`{"address":"orphan1","state":"live","cwd":"/tmp"}`)})
	time.Sleep(30 * time.Millisecond)
	_, _ = app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "focus_terminal", Args: map[string]any{"terminal": "orphan1"}})

	cfgAlias := ship.DefaultConfig()
	cfgAlias.Keybinds = []ship.Keybind{
		{Key: "prefix+escape", Action: "detach"},
		{Key: "prefix+return", Action: "toggle_zoom"},
		{Key: "prefix+pageup", Action: "scroll_mode"},
		{Key: "prefix+pagedown", Action: "scroll_mode"},
		{Key: "prefix+minus", Action: "split_down"},
		{Key: "prefix+plus", Action: "split_right"},
		{Key: "prefix+backtab", Action: "prev_tab"},
		{Key: "prefix+f1", Action: "toggle_zoom"},
		{Key: "prefix+f2", Action: "toggle_zoom"},
		{Key: "prefix+f12", Action: "toggle_zoom"},
	}
	app.ReloadConfig(cfgAlias, ship.Palette{})
	time.Sleep(30 * time.Millisecond)
}

func TestKeymapFunctionKeysAndDirectPlacementCrop(t *testing.T) {
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: "/tmp"})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("crop", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	cfg := ship.DefaultConfig()
	cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+f1", Action: "toggle_zoom"},
		{Key: "prefix+f2", Action: "toggle_zoom"},
		{Key: "prefix+f3", Action: "toggle_zoom"},
		{Key: "prefix+f4", Action: "toggle_zoom"},
		{Key: "prefix+f5", Action: "toggle_zoom"},
		{Key: "prefix+f6", Action: "toggle_zoom"},
		{Key: "prefix+f7", Action: "toggle_zoom"},
		{Key: "prefix+f8", Action: "toggle_zoom"},
		{Key: "prefix+f9", Action: "toggle_zoom"},
		{Key: "prefix+f10", Action: "toggle_zoom"},
		{Key: "prefix+f11", Action: "toggle_zoom"},
		{Key: "prefix+f12", Action: "toggle_zoom"},
	}
	hb := newHeadlessBackend(60, 20)
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")

	// Send Kitty direct + shm OK and trigger a clipped scaled placement under a toast.
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF1})
	hb.send(uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF2})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF3})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF4})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF5})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF6})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF7})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF8})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF9})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF10})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF11})
	hb.send(uv.KeyPressEvent{Code: uv.KeyF12})
	hb.send(uv.KeyPressEvent{Code: uv.KeyHome})
	hb.send(uv.KeyPressEvent{Code: uv.KeyEnd})
	hb.send(uv.KeyPressEvent{Code: uv.KeyDelete})
	hb.send(uv.KeyPressEvent{Code: uv.KeyInsert})
	hb.send(uv.KeyPressEvent{Code: uv.KeyBackspace})
	app.ShowToast("occlusion check", false)
	time.Sleep(40 * time.Millisecond)

	// Reconcile peer machines add/rename/remove (reconcilePeerVersions).
	core.SeedMachine(&ship.Machine{Name: "m1", ID: "id1", State: "connected"})
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "doc", Machine: "m1", Data: json.RawMessage(`{"name":"herdr-app","version":1}`)})
	time.Sleep(40 * time.Millisecond)
	core.SeedMachine(&ship.Machine{Name: "m1", ID: "id2", State: "connected"})
	core.BroadcastEvent(&ship.Event{Method: "event", Type: "doc", Machine: "m1", Data: json.RawMessage(`{"name":"herdr-app","version":1}`)})
	time.Sleep(40 * time.Millisecond)
}
