package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

// TestRunningAppShowsNewFilesEveryPoll runs the real loop. The second file is
// written right after a refresh, so an app that skips every other tick needs
// about 4s to show it. Blurring must then stop updates completely.
func TestRunningAppShowsNewFilesEveryPoll(t *testing.T) {
	dir := t.TempDir()
	core := mock.NewCoreClient()
	core.SeedTerminal(&ship.Terminal{Address: "t1", State: "live", Cwd: dir, Argv: []string{"-zsh"}})
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("ship", "t1"), 0); err != nil {
		t.Fatal(err)
	}
	cfg := ship.DefaultConfig()
	cfg.LayoutMode = "desktop"
	hb := newHeadlessBackend(140, 30)
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(core.Streams()) >= 1 }, "attached")
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "toggle_drawer"}); err != nil {
		t.Fatal(err)
	}
	shows := func(name string) func() bool {
		return func() bool { return strings.Contains(screenText(t, app), name) }
	}
	add := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	waitCond(t, 2*time.Second, shows("FILES"), "drawer drawn")
	add("first.go")
	waitCond(t, 3500*time.Millisecond, shows("first.go"), "first file shown by background poll")
	add("second.go")
	waitCond(t, 3500*time.Millisecond, shows("second.go"), "second file shown one poll later")

	hb.send(uv.BlurEvent{})
	time.Sleep(100 * time.Millisecond)
	add("third.go")
	time.Sleep(2300 * time.Millisecond)
	if shows("third.go")() {
		t.Fatal("drawer kept polling while the window was blurred")
	}
	hb.send(uv.FocusEvent{})
	waitCond(t, 1500*time.Millisecond, shows("third.go"), "focus regain refreshed the drawer promptly")
}
