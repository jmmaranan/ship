package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/tui"
)

// Quitting right after a focus change, before the delayed write is due, must
// still bring the next start back to that pane, without touching the layout.
func TestReattachOpensLastFocusedPane(t *testing.T) {
	core := seedVideoCore(t)
	path := filepath.Join(t.TempDir(), "ship", "state.json")
	start := func() *tui.App {
		cfg := ship.DefaultConfig()
		cfg.SidebarVisible = false
		app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: newHeadlessBackend(120, 36), NoAutoSpawn: true, SessionStatePath: path})
		waitCond(t, 3*time.Second, func() bool { return activeTerminal(t, app) != "" }, "layout loaded")
		return app
	}

	first := start()
	target := "t1y"
	if activeTerminal(t, first) == target {
		t.Fatalf("%s is already the default pane, the test would prove nothing", target)
	}
	before, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		t.Fatal(err)
	}
	mustDo(t, first, "focus_terminal", map[string]any{"terminal": target})
	if _, quitErr := first.Execute(context.Background(), ship.ControlRequest{Op: "release"}); quitErr != nil {
		t.Fatal(quitErr)
	}
	waitCond(t, 3*time.Second, func() bool {
		raw, readErr := os.ReadFile(path) //nolint:gosec // G304: file in this test's own temp dir
		return readErr == nil && strings.Contains(string(raw), `"`+target+`"`)
	}, "last pane written on exit")

	second := start()
	if got := activeTerminal(t, second); got != target {
		t.Fatalf("second start opened on %q, want %q", got, target)
	}
	after, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != before.Version {
		t.Fatalf("remembering the pane changed the shared layout: version %d -> %d", before.Version, after.Version)
	}
}

func activeTerminal(t *testing.T, app *tui.App) string {
	t.Helper()
	val, err := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
	if err != nil {
		t.Fatal(err)
	}
	st, ok := val.(tui.StatusSnapshot)
	if !ok {
		t.Fatalf("status returned %T", val)
	}
	return st.ActiveTerminal
}
