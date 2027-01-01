package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/control"
	"github.com/jmmaranan/ship/termbrowser"
	"github.com/jmmaranan/ship/toml"
	"github.com/jmmaranan/ship/tui"
)

type stubCallerClient struct {
	ship.CoreClient
	valid map[string]bool
}

func (s *stubCallerClient) GetTerminal(_ context.Context, addr string) (ship.Terminal, error) {
	if s.valid[addr] {
		return ship.Terminal{Address: addr, State: "live"}, nil
	}
	return ship.Terminal{}, &ship.Error{Kind: ship.ErrNotFound, Op: "terminal.get", Message: "missing"}
}

func TestVersionFlag(t *testing.T) {
	oldVer, oldCommit, oldDate := version, commit, buildDate
	t.Cleanup(func() { version, commit, buildDate = oldVer, oldCommit, oldDate })

	version, commit, buildDate = "v2.0.0-dev", "none", "unknown"
	var out, errBuf bytes.Buffer
	code := run([]string{"--version"}, &out, &errBuf, func(string) string { return "" })
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, errBuf.String())
	}
	if out.String() != "ship v2.0.0-dev\n" {
		t.Fatalf("default --version = %q, want %q", out.String(), "ship v2.0.0-dev\n")
	}

	version, commit, buildDate = "v2.0.0", "abc1234", "2026-12-30T22:00:00Z"
	out.Reset()
	code = run([]string{"--version"}, &out, &errBuf, func(string) string { return "" })
	if code != 0 {
		t.Fatalf("stamped exit code = %d, want 0 (stderr=%q)", code, errBuf.String())
	}
	want := "ship v2.0.0 (abc1234, 2026-12-30T22:00:00Z)\n"
	if out.String() != want {
		t.Fatalf("stamped --version = %q, want %q", out.String(), want)
	}
}

func TestResolveVersionInfoBuildInfoFallback(t *testing.T) {
	// Release-injected version is never modified even if BuildInfo reports modified=true.
	rv, rc, rd := resolveVersionInfo("v0.2.0", "1234567", "2026-12-31T00:00:00Z", func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef01234567"},
			{Key: "vcs.time", Value: "2026-12-31T12:00:00Z"},
			{Key: "vcs.modified", Value: "true"},
		}}, true
	})
	if rv != "v0.2.0" || rc != "1234567" || rd != "2026-12-31T00:00:00Z" {
		t.Fatalf("release-injected version altered: (%q, %q, %q)", rv, rc, rd)
	}

	// Clean VCS fallback fills 7-char revision and time without -dirty.
	cv, cc, cd := resolveVersionInfo("v2.0.0-dev", "none", "unknown", func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "abcdef1234567890"},
			{Key: "vcs.time", Value: "2026-12-31T15:00:00Z"},
			{Key: "vcs.modified", Value: "false"},
		}}, true
	})
	if cv != "v2.0.0-dev" || cc != "abcdef1" || cd != "2026-12-31T15:00:00Z" {
		t.Fatalf("clean VCS fallback = (%q, %q, %q)", cv, cc, cd)
	}

	// Dirty VCS fallback appends -dirty (only once).
	dv, dc, dd := resolveVersionInfo("v2.0.0-dev", "none", "unknown", func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "998877665544"},
			{Key: "vcs.time", Value: "2026-12-31T16:00:00Z"},
			{Key: "vcs.modified", Value: "true"},
		}}, true
	})
	if dv != "v2.0.0-dev-dirty" || dc != "9988776" || dd != "2026-12-31T16:00:00Z" {
		t.Fatalf("dirty VCS fallback = (%q, %q, %q)", dv, dc, dd)
	}
	dv2, _, _ := resolveVersionInfo("v2.0.0-dirty", "none", "unknown", func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}}, true
	})
	if dv2 != "v2.0.0-dirty" {
		t.Fatalf("dirty suffix duplicated: %q", dv2)
	}
}

func TestResolveCallerCrossSessionGuard(t *testing.T) {
	cases := []struct {
		name        string
		env         map[string]string
		flagSession string
		flagSocket  string
		want        string
	}{
		{
			name: "ambient default with default.sock",
			env:  map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock"},
			want: "t9s",
		},
		{
			name:        "explicit default matching default.sock",
			env:         map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock"},
			flagSession: "default",
			want:        "t9s",
		},
		{
			name:        "--session test strips caller",
			env:         map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock"},
			flagSession: "test",
			want:        "",
		},
		{
			name:       "--socket /tmp/x.sock strips caller",
			env:        map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock"},
			flagSocket: "/tmp/x.sock",
			want:       "",
		},
		{
			name:       "matching --socket $HC_TERMINAL_SOCKET keeps caller",
			env:        map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock"},
			flagSocket: "/tmp/default.sock",
			want:       "t9s",
		},
		{
			name: "HC_SESSION=test strips caller",
			env:  map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock", "HC_SESSION": "test"},
			want: "",
		},
		{
			name: "HC_SOCKET=/tmp/x.sock strips caller",
			env:  map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock", "HC_SOCKET": "/tmp/x.sock"},
			want: "",
		},
		{
			name:        "--session default overrides HC_SOCKET when matching default.sock",
			env:         map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock", "HC_SOCKET": "/tmp/x.sock"},
			flagSession: "default",
			want:        "t9s",
		},
		{
			name:       "--socket matching HC_TERMINAL_SOCKET overrides HC_SOCKET",
			env:        map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/default.sock", "HC_SOCKET": "/tmp/x.sock"},
			flagSocket: "/tmp/default.sock",
			want:       "t9s",
		},
		{
			name:        "--session default against work.sock strips caller",
			env:         map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/work.sock"},
			flagSession: "default",
			want:        "",
		},
		{
			name:        "--session work against work.sock keeps caller",
			env:         map[string]string{"HC_TERMINAL_ID": "t9s", "HC_TERMINAL_SOCKET": "/tmp/work.sock"},
			flagSession: "work",
			want:        "t9s",
		},
		{
			name: "no term sock ambient default",
			env:  map[string]string{"HC_TERMINAL_ID": "t9s"},
			want: "t9s",
		},
		{
			name:        "no term sock explicit default",
			env:         map[string]string{"HC_TERMINAL_ID": "t9s"},
			flagSession: "default",
			want:        "t9s",
		},
		{
			name:        "no term sock --session test strips caller",
			env:         map[string]string{"HC_TERMINAL_ID": "t9s"},
			flagSession: "test",
			want:        "",
		},
		{
			name:       "no term sock --socket strips caller",
			env:        map[string]string{"HC_TERMINAL_ID": "t9s"},
			flagSocket: "/tmp/default.sock",
			want:       "",
		},
		{
			name: "no term sock HC_SESSION=test strips caller",
			env:  map[string]string{"HC_TERMINAL_ID": "t9s", "HC_SESSION": "test"},
			want: "",
		},
		{
			name: "no term sock HC_SOCKET set strips caller",
			env:  map[string]string{"HC_TERMINAL_ID": "t9s", "HC_SOCKET": "/tmp/x.sock"},
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveCaller(tc.flagSession, tc.flagSocket, func(k string) string { return tc.env[k] })
			if got != tc.want {
				t.Fatalf("resolveCaller(%q, %q) = %q, want %q", tc.flagSession, tc.flagSocket, got, tc.want)
			}
		})
	}
}

func TestVerifyCallerAndPrintError(t *testing.T) {
	core := &stubCallerClient{valid: map[string]bool{"t9s": true}}
	if got := verifyCaller(context.Background(), core, ""); got != "" {
		t.Fatalf("empty candidate = %q, want empty", got)
	}
	if got := verifyCaller(context.Background(), core, "t9s"); got != "t9s" {
		t.Fatalf("valid caller = %q, want t9s", got)
	}
	if got := verifyCaller(context.Background(), core, "missing"); got != "" {
		t.Fatalf("missing caller = %q, want empty", got)
	}

	var buf bytes.Buffer
	printError(&buf, &ship.Error{Kind: ship.ErrInvalid, Op: "test", Message: "bad", Hint: "fix it"})
	if !strings.Contains(buf.String(), "hint: fix it") {
		t.Fatalf("printError missing hint: %q", buf.String())
	}
	buf.Reset()
	printError(&buf, errors.New("plain"))
	if !strings.Contains(buf.String(), "plain") {
		t.Fatalf("printError missing plain error: %q", buf.String())
	}
}

func TestInvalidFlagsAndConfigReturnExitCode2(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--no-such-flag"}, &out, &errBuf, func(string) string { return "" }); code != 2 {
		t.Fatalf("bad flag exit code = %d, want 2", code)
	}
	cfgPath := filepath.Join(t.TempDir(), "bad.toml")
	if err := os.WriteFile(cfgPath, []byte("unknown_option = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	errBuf.Reset()
	code := run([]string{"--config", cfgPath}, &out, &errBuf, func(string) string { return "" })
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errBuf.String(), "unknown_option") {
		t.Fatalf("stderr = %q, want mention of unknown_option", errBuf.String())
	}

	// Bad theme override also returns exit 2.
	validPath := filepath.Join(t.TempDir(), "ok.toml")
	_ = os.WriteFile(validPath, []byte("theme = \"catppuccin\"\n"), 0o600)
	errBuf.Reset()
	if code := run([]string{"--config", validPath, "--theme", "invalid_slug"}, &out, &errBuf, func(string) string { return "" }); code != 2 {
		t.Fatalf("bad theme exit code = %d, want 2", code)
	}

	// Unreachable explicit socket returns exit 1.
	badSock := filepath.Join(t.TempDir(), "nonexistent.sock")
	errBuf.Reset()
	if code := run([]string{"--config", validPath, "--socket", badSock}, &out, &errBuf, func(string) string { return "" }); code != 1 {
		t.Fatalf("unreachable socket exit code = %d, want 1", code)
	}
}

func TestThemeOverrideAndFlagParsing(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte("theme = \"catppuccin\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := parseFlags([]string{"-s", "ship-v2-dev", "-c", cfgPath, "--theme", "dracula", "--doc", "ship-layout"}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if f.session != "ship-v2-dev" || f.config != cfgPath || f.theme != "dracula" || f.doc != "ship-layout" {
		t.Fatalf("unexpected flags: %+v", f)
	}
	_, _, pal, err := loadConfigAndPalette(&f)
	if err != nil {
		t.Fatalf("loadConfigAndPalette: %v", err)
	}
	if pal.Name != "dracula" {
		t.Fatalf("palette name = %q, want dracula", pal.Name)
	}
}

func TestMainRunVersionAndErrorsCoverage(t *testing.T) {
	// Confirm tui.Options wiring compiles cleanly via direct constructor call.
	app, err := tui.New(tui.Options{
		Client:  &stubCallerClient{valid: map[string]bool{}},
		Config:  ship.DefaultConfig(),
		DocName: ship.DocShipLayout,
	})
	if err != nil || app == nil {
		t.Fatalf("tui.New = (%v, %v), want non-nil App", app, err)
	}
	// Empty config path with invalid theme.
	cfgPath := filepath.Join(t.TempDir(), "c.toml")
	_ = os.WriteFile(cfgPath, []byte("sidebar_width = 24\n"), 0o600)
	var out, errBuf bytes.Buffer
	if code := run([]string{"-c", cfgPath, "-v"}, &out, &errBuf, func(string) string { return "" }); code != 0 {
		t.Fatalf("version exit = %d, want 0", code)
	}
	// Empty doc defaults cleanly.
	f, err := parseFlags([]string{"-c", cfgPath, "--doc", ""}, &errBuf)
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if _, _, _, err := loadConfigAndPalette(&f); err != nil {
		t.Fatalf("loadConfigAndPalette: %v", err)
	}
	f.theme = "dracula"
	if code := runAppWithWatch(func(context.Context) error { return nil }, app, &f, cfgPath, &errBuf); code != 0 {
		t.Fatalf("runAppWithWatch ok exit = %d, want 0", code)
	}
	if code := runAppWithWatch(func(context.Context) error { return errors.New("boom") }, app, &f, cfgPath, &errBuf); code != 1 {
		t.Fatalf("runAppWithWatch err exit = %d, want 1", code)
	}
	// Verify 006a injected callbacks round-trip cleanly.
	var saved ship.Config
	opts := tui.Options{
		Client: &stubCallerClient{valid: map[string]bool{}},
		Config: ship.DefaultConfig(),
		OnSaveConfig: func(nc ship.Config) error {
			saved = nc
			return toml.Save(cfgPath, nc)
		},
		ThemeNames:      toml.BuiltinThemes,
		ResolveTheme:    toml.ResolvePalette,
		DefaultKeybinds: toml.DefaultKeybinds,
		NormalizeKey:    toml.NormalizeKeySpec,
		ValidActions:    toml.ValidActions,
	}
	if _, err := tui.New(opts); err != nil {
		t.Fatalf("tui.New with 006a callbacks: %v", err)
	}
	nc := ship.DefaultConfig()
	nc.Theme = "dracula"
	if err := opts.OnSaveConfig(nc); err != nil {
		t.Fatalf("OnSaveConfig: %v", err)
	}
	if saved.Theme != "dracula" {
		t.Fatalf("saved.Theme = %q, want dracula", saved.Theme)
	}
	if _, _, err := opts.NormalizeKey("prefix+R"); err != nil {
		t.Fatalf("NormalizeKey: %v", err)
	}
	if len(opts.ValidActions()) == 0 || len(opts.ThemeNames()) == 0 || len(opts.DefaultKeybinds()) == 0 {
		t.Fatal("expected non-empty injected action/theme/keybind providers")
	}
}

func TestKeybindAlternateShortcutPersistsThroughTOML(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	cfg := ship.DefaultConfig()
	cfg.Keybinds = append(toml.DefaultKeybinds(), ship.Keybind{Key: "prefix+f", Action: "toggle_zoom"})
	if err := toml.Save(cfgPath, cfg); err != nil {
		t.Fatalf("toml.Save: %v", err)
	}
	reloaded, err := toml.Load(cfgPath)
	if err != nil {
		t.Fatalf("toml.Load: %v", err)
	}
	var gotOrig, gotAlt bool
	for _, kb := range reloaded.Keybinds {
		if kb.Action == "toggle_zoom" && kb.Key == "prefix+z" {
			gotOrig = true
		}
		if kb.Action == "toggle_zoom" && kb.Key == "prefix+f" {
			gotAlt = true
		}
	}
	if !gotOrig || !gotAlt {
		t.Fatalf("alternate shortcut did not survive toml.Save+Load: orig=%v alt=%v binds=%+v", gotOrig, gotAlt, reloaded.Keybinds)
	}
}

func TestHelpUnknownSubcommandAndTakeover(t *testing.T) {
	var out, errBuf bytes.Buffer
	for _, argv := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		out.Reset()
		errBuf.Reset()
		if code := run(argv, &out, &errBuf, func(string) string { return "" }); code != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Fatalf("%v exit=%d out=%q", argv, code, out.String())
		}
	}
	errBuf.Reset()
	if code := run([]string{"lss"}, &out, &errBuf, func(string) string { return "" }); code != 2 || !strings.Contains(errBuf.String(), "unknown subcommand") {
		t.Fatalf("unknown subcommand exit=%d stderr=%q", code, errBuf.String())
	}

	// Primary / secondary / --takeover handoff over short /tmp/sh-* Unix sockets.
	dir, err := os.MkdirTemp("/tmp", "sh-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctlSock := filepath.Join(dir, "ctl.sock")
	tbSock := termbrowser.SocketPathForControl(ctlSock, "s", "")

	pc1 := &primaryControl{version: "v1"}
	isPrimary, _, _, err := acquirePrimary(ctlSock, tbSock, false, pc1)
	if err != nil || !isPrimary {
		t.Fatalf("pc1 acquirePrimary = (%v, %v), want (true, nil)", isPrimary, err)
	}
	defer pc1.closeServers()

	// Without --takeover, second viewer attaches cleanly as secondary (no error, sockets untouched).
	pc2 := &primaryControl{version: "v2"}
	isPrimary2, _, _, err := acquirePrimary(ctlSock, tbSock, false, pc2)
	if err != nil || isPrimary2 {
		t.Fatalf("pc2 secondary acquirePrimary = (%v, %v), want (false, nil)", isPrimary2, err)
	}
	// With --takeover, pc3 requests release from pc1 and takes over both sockets cleanly.
	pc3 := &primaryControl{version: "v3"}
	isPrimary3, tookFrom, _, err := acquirePrimary(ctlSock, tbSock, true, pc3)
	if err != nil || !isPrimary3 || tookFrom == 0 {
		t.Fatalf("pc3 takeover = (primary=%v tookFrom=%d err=%v)", isPrimary3, tookFrom, err)
	}
	defer pc3.closeServers()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, pErr := control.NewClient(ctlSock).Execute(ctx, ship.ControlRequest{Op: "release"}); pErr != nil {
		t.Fatalf("release on pc3 failed: %v", pErr)
	}
}

func TestPostSubcommandSessionReconfigureAndStandbyPromotion(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "sh-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)

	// Start two live control servers for sessions "sess-a" and "sess-b".
	sockA := control.SocketPath("sess-a", "", "")
	sockB := control.SocketPath("sess-b", "", "")
	var gotA, gotB []ship.ControlRequest
	srvA, err := control.Listen(sockA, &recordCtrl{fn: func(r ship.ControlRequest) { gotA = append(gotA, r) }})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srvA.Close() }()
	srvB, err := control.Listen(sockB, &recordCtrl{fn: func(r ship.ControlRequest) { gotB = append(gotB, r) }})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srvB.Close() }()

	env := map[string]string{
		"HC_SESSION":         "sess-b",
		"HC_SOCKET":          filepath.Join(dir, "herdr-core", "sess-b.sock"),
		"HC_TERMINAL_ID":     "t_from_b",
		"HC_TERMINAL_SOCKET": filepath.Join(dir, "herdr-core", "sess-b.sock"),
	}
	getenv := func(k string) string { return env[k] }
	var out, errBuf bytes.Buffer
	if code := run([]string{"ls", "--session", "sess-a"}, &out, &errBuf, getenv); code != 0 {
		t.Fatalf("ls --session sess-a exit=%d stderr=%q", code, errBuf.String())
	}
	if code := run([]string{"ws", "close", "in-B", "--session", "sess-a"}, &out, &errBuf, getenv); code != 0 {
		t.Fatalf("ws close --session sess-a exit=%d stderr=%q", code, errBuf.String())
	}
	if len(gotA) != 2 || len(gotB) != 0 {
		t.Fatalf("post-subcommand --session routed wrong: gotA=%d gotB=%d", len(gotA), len(gotB))
	}
	if gotA[0].Caller != "" || gotA[1].Action != "delete_space" {
		t.Fatalf("unexpected requests on A: %+v", gotA)
	}

	// Standby auto-promotion: primary closes -> secondary acquires lock and serves control ops.
	assertStandbyAutoPromotion(t, dir)
}

func assertStandbyAutoPromotion(t *testing.T, dir string) {
	t.Helper()
	oldPoll := standbyPoll
	standbyPoll = 25 * time.Millisecond
	t.Cleanup(func() { standbyPoll = oldPoll })
	pSock := filepath.Join(dir, "standby.sock")
	tbSock := termbrowser.SocketPathForControl(pSock, "s", "")
	p1 := &primaryControl{version: "p1", ctlSock: pSock, tbSock: tbSock}
	if ok, _, _, lErr := acquirePrimary(pSock, tbSock, false, p1); !ok || lErr != nil {
		t.Fatalf("p1 acquire failed: ok=%v err=%v", ok, lErr)
	}
	p2 := &primaryControl{version: "p2", ctlSock: pSock, tbSock: tbSock}
	if ok, _, _, lErr := acquirePrimary(pSock, tbSock, false, p2); ok || lErr != nil {
		t.Fatalf("p2 should start secondary: ok=%v err=%v", ok, lErr)
	}
	var secOpts tui.Options
	configureViewerRole(&secOpts, pSock, tbSock, false, p2)
	if secOpts.ControlSocket != pSock || secOpts.TerminalBrowserSocket != tbSock {
		t.Fatalf("secondary viewer missing sockets: ctl=%q tb=%q", secOpts.ControlSocket, secOpts.TerminalBrowserSocket)
	}
	defer p2.closeServers()
	p1.closeServers()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		res, pErr := control.NewClient(pSock).Execute(ctx, ship.ControlRequest{Op: "release"})
		cancel()
		if pErr == nil {
			if m, ok := res.(map[string]any); ok && m["version"] == "p2" {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("standby secondary viewer did not auto-promote after primary closed")
}

type recordCtrl struct {
	fn func(ship.ControlRequest)
}

func (r *recordCtrl) Execute(_ context.Context, req ship.ControlRequest) (any, error) {
	r.fn(req)
	return map[string]any{"ok": true}, nil
}
