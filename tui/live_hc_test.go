package tui_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/hc"
	"github.com/jmmaranan/ship/tui"
)

func setupIsolatedTUIHCSession(t *testing.T) (session, rtDir, cfgDir, stateDir string) {
	t.Helper()
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	suffix := hex.EncodeToString(rnd[:])
	session = "ship-v2-tui-test-" + suffix
	parent := os.Getenv("HC_SESSION")
	if session == "default" || session == parent {
		t.Fatalf("refusing to touch live session %q", session)
	}
	base := "/tmp/sh-tui-" + suffix
	rtDir = filepath.Join(base, "rt")
	cfgDir = filepath.Join(base, "cfg")
	stateDir = filepath.Join(base, "state")
	for _, d := range []string{base, rtDir, cfgDir, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("MkdirAll %s: %v", d, err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	return session, rtDir, cfgDir, stateDir
}

func assertTempTUICoreID(t *testing.T, stateDir, wantID string) {
	t.Helper()
	var found string
	_ = filepath.WalkDir(stateDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || d.Name() != "core.json" {
			return nil //nolint:nilerr // best-effort directory scan skips unreadable entries
		}
		raw, err := os.ReadFile(p) //nolint:gosec // G304: reading temp core.json created by this test
		if err != nil {
			return nil //nolint:nilerr // unreadable candidate file is skipped during scan
		}
		var doc struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &doc) == nil && doc.ID != "" {
			found = doc.ID
			return fs.SkipAll
		}
		return nil
	})
	if found == "" || found != wantID {
		t.Fatalf("temp core.json id = %q, want %q", found, wantID)
	}
}

func TestLiveIsolatedHCSessionEndToEnd(t *testing.T) {
	bin, ok := hc.ResolveBinary("hc")
	if !ok {
		t.Skip("hc binary not installed; skipping isolated live TUI test")
	}
	session, rtDir, cfgDir, stateDir := setupIsolatedTUIHCSession(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	client, err := hc.Connect(ctx, hc.ConnectOptions{
		HCBinary: bin,
		Session:  session,
		ExtraEnv: []string{
			"HC_SOCKET=",
			"XDG_RUNTIME_DIR=" + rtDir,
			"XDG_CONFIG_HOME=" + cfgDir,
			"XDG_STATE_HOME=" + stateDir,
		},
	})
	if err != nil {
		t.Fatalf("hc.Connect isolated session: %v", err)
	}
	_, core, _ := client.HelloInfo()
	assertTempTUICoreID(t, stateDir, core.ID)
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = client.Call(stopCtx, "server.stop", []any{}, nil)
		_ = client.Close()
	})

	hb := newHeadlessBackend(100, 30)
	app, err := tui.New(tui.Options{
		Client:  client,
		Config:  ship.DefaultConfig(),
		Backend: hb,
	})
	if err != nil {
		t.Fatalf("tui.New: %v", err)
	}
	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()
	appDone := make(chan error, 1)
	go func() {
		appDone <- app.Run(appCtx)
	}()

	waitCond(t, 5*time.Second, func() bool {
		stVal, stErr := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		if stErr != nil {
			return false
		}
		st, ok := stVal.(tui.StatusSnapshot)
		return ok && st.SpaceCount >= 1 && st.ActiveTerminal != ""
	}, "auto-spawned initial space and shell")

	// Split right to open a second live shell.
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "split_right"}); err != nil {
		t.Fatalf("split_right: %v", err)
	}
	waitCond(t, 5*time.Second, func() bool {
		stVal, stErr := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		if stErr != nil {
			return false
		}
		st, ok := stVal.(tui.StatusSnapshot)
		return ok && st.TerminalCount >= 2
	}, "second split pane created")

	// Type a marker into the focused pane and verify PTY echo is blitted.
	verifyLiveEchoAndSplitPersist(t, client, app, hb)

	// Clean detach.
	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "detach"}); err != nil {
		t.Fatalf("detach: %v", err)
	}
	appCancel()
	select {
	case err := <-appDone:
		if err != nil {
			t.Fatalf("App.Run returned error on detach: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("App.Run did not exit cleanly after detach")
	}
}

func verifyLiveEchoAndSplitPersist(t *testing.T, client *hc.Client, app *tui.App, hb *headlessBackend) {
	t.Helper()
	marker := "SHIP_TUI_LIVE_OK"
	cmdText := "echo " + marker
	for _, r := range cmdText {
		hb.send(uv.KeyPressEvent{Code: r, Text: string(r)})
	}
	hb.send(uv.KeyPressEvent{Code: uv.KeyEnter})

	waitCond(t, 5*time.Second, func() bool {
		return strings.Contains(screenText(t, app), marker)
	}, "live PTY echo blitted into TerminalScreen")

	// Verify layout doc persisted cleanly via DocGet.
	waitCond(t, 5*time.Second, func() bool {
		snap, gErr := client.DocGet(context.Background(), ship.DocHerdrApp, "")
		if gErr != nil || snap.Version == 0 {
			return false
		}
		var doc ship.LayoutDoc
		if json.Unmarshal(snap.Value, &doc) != nil || len(doc.Spaces) == 0 || len(doc.Spaces[0].Tabs) == 0 {
			return false
		}
		return doc.Spaces[0].Tabs[0].Root != nil && len(doc.Spaces[0].Tabs[0].Root.Children) >= 2
	}, "persisted LayoutDoc reflects split")
}

func TestLiveIsolatedHCKeepClose(t *testing.T) {
	bin, ok := hc.ResolveBinary("hc")
	if !ok {
		t.Skip("hc binary not installed; skipping isolated live keep-close test")
	}
	session, rtDir, cfgDir, stateDir := setupIsolatedTUIHCSession(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	client, err := hc.Connect(ctx, hc.ConnectOptions{
		HCBinary: bin,
		Session:  session,
		ExtraEnv: []string{
			"HC_SOCKET=",
			"XDG_RUNTIME_DIR=" + rtDir,
			"XDG_CONFIG_HOME=" + cfgDir,
			"XDG_STATE_HOME=" + stateDir,
		},
	})
	if err != nil {
		t.Fatalf("hc.Connect isolated session: %v", err)
	}
	_, core, _ := client.HelloInfo()
	assertTempTUICoreID(t, stateDir, core.ID)
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = client.Call(stopCtx, "server.stop", []any{}, nil)
		_ = client.Close()
	})

	kept, err := client.RunTerminal(ctx, ship.RunRequest{
		Argv: []string{"sh", "-c", "sleep 60"},
		Cwd:  "/tmp",
		Keep: true,
	})
	if err != nil {
		t.Fatalf("RunTerminal keep=true: %v", err)
	}
	if !kept.Keep {
		t.Fatalf("expected kept terminal Keep=true, got %+v", kept)
	}

	doc := ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "s1", Name: "keep", Folder: "/tmp",
			Tabs: []ship.Tab{{
				ID: "tb1", Name: "1",
				Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: kept.Address}},
			}},
		}},
	}
	if _, err = client.DocSet(ctx, ship.DocHerdrApp, "", doc, 0); err != nil {
		t.Fatalf("DocSet: %v", err)
	}

	hb := newHeadlessBackend(100, 30)
	app, err := tui.New(tui.Options{
		Client:      client,
		Config:      ship.DefaultConfig(),
		Backend:     hb,
		NoAutoSpawn: true,
	})
	if err != nil {
		t.Fatalf("tui.New: %v", err)
	}
	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()
	appDone := make(chan error, 1)
	go func() { appDone <- app.Run(appCtx) }()

	waitCond(t, 5*time.Second, func() bool {
		stVal, stErr := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		if stErr != nil {
			return false
		}
		st, ok := stVal.(tui.StatusSnapshot)
		return ok && st.ActiveTerminal == kept.Address
	}, "keep=true terminal mounted and focused")

	if _, err := app.Execute(context.Background(), ship.ControlRequest{Op: "do", Action: "close_pane"}); err != nil {
		t.Fatalf("close_pane: %v", err)
	}
	waitLiveTerminalRemoved(t, client, kept.Address)

	appCancel()
	select {
	case err := <-appDone:
		if err != nil {
			t.Fatalf("App.Run returned error on keep=true close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("App.Run did not exit cleanly after keep=true close")
	}
}

func waitLiveTerminalRemoved(t *testing.T, client *hc.Client, addr string) {
	t.Helper()
	var lastTerms []ship.Terminal
	var lastErr error
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		lastTerms, _, lastErr = client.ListTerminals(context.Background(), false, nil)
		if lastErr == nil && !containsTerminalAddr(lastTerms, addr) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("keep=true terminal %q still present (err=%v): %+v", addr, lastErr, lastTerms)
}

func containsTerminalAddr(terms []ship.Terminal, addr string) bool {
	for i := range terms {
		if terms[i].Address == addr {
			return true
		}
	}
	return false
}
