package tui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestNotifyDialectDetectionAndSanitization(t *testing.T) {
	cases := []struct {
		tp, term, kitty string
		want            notifyBackend
	}{
		{"ghostty", "xterm-256color", "", notifyBackendOSC9},
		{"", "xterm-ghostty", "", notifyBackendOSC9},
		{"iTerm.app", "xterm-256color", "", notifyBackendOSC9},
		{"WezTerm", "xterm-256color", "", notifyBackendOSC9},
		{"", "wezterm", "", notifyBackendOSC9},
		{"", "xterm-256color", "1", notifyBackendOSC99},
		{"", "xterm-kitty", "", notifyBackendOSC99},
		{"foot", "foot", "", notifyBackendOSC777},
		{"", "foot-extra", "", notifyBackendOSC777},
		{"alacritty", "alacritty", "", notifyBackendNone},
	}
	for _, tc := range cases {
		if got := detectNotifyBackendEnv(tc.tp, tc.term, tc.kitty); got != tc.want {
			t.Fatalf("detect(%q,%q,%q) = %v, want %v", tc.tp, tc.term, tc.kitty, got, tc.want)
		}
	}

	dirty := "hi\x1b[31m\x07\x9c;line1\nline2\t!"
	osc9 := buildOSC9Notification(dirty, "body\x1b]9;inject\x07")
	if strings.Contains(osc9[5:len(osc9)-2], "\x1b") || strings.Contains(osc9, "\x07") || strings.Contains(osc9, "\x9c") {
		t.Fatalf("OSC 9 leaked control bytes: %q", osc9)
	}
	osc99 := buildOSC99Notification("Title", "Body")
	if !strings.HasPrefix(osc99, "\x1b]99;i=1:d=0;Title\x1b\\\x1b]99;i=1:p=body;Body\x1b\\") {
		t.Fatalf("unexpected OSC 99: %q", osc99)
	}
	osc777 := buildOSC777Notification("a;b", "c;d")
	if !strings.HasPrefix(osc777, "\x1b]777;notify;a b;c;d\x1b\\") {
		t.Fatalf("OSC 777 failed semicolon strip in title: %q", osc777)
	}
	tmux := wrapTmuxPassthrough(buildOSC9Notification("T", "B"))
	if !strings.HasPrefix(tmux, "\x1bPtmux;\x1b\x1b]9;") || !strings.HasSuffix(tmux, "\x1b\x1b\\\x1b\\") {
		t.Fatalf("unexpected tmux passthrough: %q", tmux)
	}
}

func TestNotifyTwintailDecouplingFocusSuppressionAndBell(t *testing.T) {
	var out strings.Builder
	a := newTestAppInternal(t, ship.DefaultConfig())
	_, runCancel, bgCancel := a.loop.beginRun(context.Background())
	t.Cleanup(func() {
		a.loop.closeAndCancelBG(bgCancel)
		a.loop.finishRun(runCancel)
	})
	a.comp.scr = uv.NewTerminalScreen(&out, uv.Environ{"TERM=xterm-256color"})
	a.comp.notifier = hostNotifier{customBackend: true, envProbed: true, backend: notifyBackendOSC9}

	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}},
		{Address: "t2", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	a.session.FocusTerminal("t1")
	a.sync.seedAgentNotifState()

	// Focused window + active terminal t1: suppresses OS alert, STILL records locally!
	a.comp.outerFocused = true
	a.cfg.Notifications = "auto"
	a.cfg.BellOnAlert = true
	if _, err := a.session.ApplyEvent(&ship.Event{
		Method: "event", Type: "status", Terminal: "t1",
		Data: []byte(`{"status":{"state":"blocked","message":"approve edit"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	a.sync.checkAgentTransition("t1")
	if out.Len() != 0 {
		t.Fatalf("active focused pane should suppress OSC/BEL, got %q", out.String())
	}
	if a.activity.unreadCount() != 1 {
		t.Fatalf("notification must still be recorded locally when focus-suppressed, got %d", a.activity.unreadCount())
	}

	// Background pane t2 while focused: emits OSC 9 + BEL.
	if _, err := a.session.ApplyEvent(&ship.Event{
		Method: "event", Type: "status", Terminal: "t2",
		Data: []byte(`{"status":{"state":"blocked","message":"bg alert"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	a.sync.checkAgentTransition("t2")
	if !strings.Contains(out.String(), "\x07") || !strings.Contains(out.String(), "\x1b]9;") {
		t.Fatalf("background pane should emit BEL + OSC 9, got %q", out.String())
	}

	// Unfocused window: active pane t1 DOES emit OSC 9.
	out.Reset()
	a.comp.outerFocused = false
	a.cfg.BellOnAlert = false
	if _, err := a.session.ApplyEvent(&ship.Event{
		Method: "event", Type: "status", Terminal: "t1",
		Data: []byte(`{"status":{"state":"error","message":"boom"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	a.sync.checkAgentTransition("t1")
	if strings.Contains(out.String(), "\x07") || !strings.Contains(out.String(), "\x1b]9;") {
		t.Fatalf("unfocused active pane should emit OSC 9 without BEL, got %q", out.String())
	}

	// notifications = "off" and desktop fallback.
	assertNotifyOffAndDesktopFallback(t, a, &out)
}

func assertNotifyOffAndDesktopFallback(t *testing.T, a *App, out *strings.Builder) {
	t.Helper()
	out.Reset()
	var mu sync.Mutex
	var desktopCalls []string
	a.comp.notifier.desktopHook = func(title, body string) {
		mu.Lock()
		desktopCalls = append(desktopCalls, title+":"+body)
		mu.Unlock()
	}
	a.cfg.Notifications = "off"
	a.cfg.BellOnAlert = true
	if _, err := a.session.ApplyEvent(&ship.Event{
		Method: "event", Type: "status", Terminal: "t2",
		Data: []byte(`{"status":{"state":"working"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	a.sync.checkAgentTransition("t2")
	if _, err := a.session.ApplyEvent(&ship.Event{
		Method: "event", Type: "status", Terminal: "t2",
		Data: []byte(`{"status":{"state":"done","message":"finished"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	// herdr-core always follows the status change with its own turn event.
	if _, err := a.session.ApplyEvent(&ship.Event{
		Method: "event", Type: "turn", Terminal: "t2", Data: []byte(`{"turn":1}`),
	}); err != nil {
		t.Fatal(err)
	}
	a.sync.checkAgentTransition("t2")
	if out.Len() != 0 || a.activity.unreadCount() != 4 {
		t.Fatalf("off mode wrote %q, unread=%d (want 4)", out.String(), a.activity.unreadCount())
	}

	// Desktop fallback when backend == none.
	a.cfg.Notifications = "auto"
	a.cfg.BellOnAlert = false
	a.comp.notifier.backend = notifyBackendNone
	a.comp.emitHostNotification("ship", "desktop fallback", "", false)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(desktopCalls)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	gotDesktop := len(desktopCalls)
	mu.Unlock()
	if gotDesktop != 1 {
		t.Fatalf("expected 1 desktop hook call, got %d", gotDesktop)
	}
}

func TestDetectDesktopNotifierEnv(t *testing.T) {
	found := func(want string) func(string) (string, error) {
		return func(bin string) (string, error) {
			if bin == want {
				return "/usr/bin/" + bin, nil
			}
			return "", context.DeadlineExceeded
		}
	}
	missing := func(string) (string, error) { return "", context.DeadlineExceeded }

	cases := []struct {
		name                  string
		goos, ssh, wayland, x string
		lookPath              func(string) (string, error)
		want                  bool
	}{
		{"linux wayland with notify-send", "linux", "", "wayland-0", "", found("notify-send"), true},
		{"linux x11 with notify-send", "linux", "", "", ":0", found("notify-send"), true},
		{"linux headless no display", "linux", "", "", "", found("notify-send"), false},
		{"linux ssh blocked", "linux", "1.2.3.4 22 5.6.7.8 22", "wayland-0", ":0", found("notify-send"), false},
		{"linux missing notify-send", "linux", "", "wayland-0", ":0", missing, false},
		{"darwin local with osascript", "darwin", "", "", "", found("osascript"), true},
		{"darwin ssh blocked", "darwin", "1.2.3.4 22 5.6.7.8 22", "", "", found("osascript"), false},
		{"darwin missing osascript", "darwin", "", "", "", missing, false},
		{"other os unsupported", "windows", "", "wayland-0", ":0", found("notify-send"), false},
		{"nil lookPath", "linux", "", "wayland-0", ":0", nil, false},
	}
	for _, tc := range cases {
		if got := detectDesktopNotifierEnv(tc.goos, tc.ssh, tc.wayland, tc.x, tc.lookPath); got != tc.want {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

type bgNotifyCase struct {
	name         string
	mode         string
	focused      bool
	addr         string
	isError      bool
	bell         bool
	desktopAvail bool
	backend      notifyBackend
	wantOSC      bool
	wantDesktop  bool
	wantToast    bool
	wantBell     bool
}

func runBgNotifyCase(t *testing.T, tc bgNotifyCase) {
	t.Helper()
	var out strings.Builder
	a := newTestAppInternal(t, ship.DefaultConfig())
	_, runCancel, bgCancel := a.loop.beginRun(context.Background())
	t.Cleanup(func() {
		a.loop.closeAndCancelBG(bgCancel)
		a.loop.finishRun(runCancel)
	})
	a.comp.scr = uv.NewTerminalScreen(&out, uv.Environ{"TERM=xterm-256color"})
	var mu sync.Mutex
	desktopCalls := 0
	var desktopHook func(string, string)
	if tc.desktopAvail {
		desktopHook = func(_, _ string) {
			mu.Lock()
			desktopCalls++
			mu.Unlock()
		}
	}
	a.comp.notifier = hostNotifier{
		customBackend: true,
		envProbed:     true,
		backend:       tc.backend,
		desktopHook:   desktopHook,
	}
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live"},
		{Address: "t2", State: "live"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	a.session.FocusTerminal("t1")
	a.comp.outerFocused = tc.focused
	a.cfg.Notifications = tc.mode
	a.cfg.BellOnAlert = tc.bell

	a.comp.emitHostNotification("ship · BLOCKED (claude)", "approve edit", tc.addr, tc.isError)
	if tc.wantDesktop {
		waitForDesktopCalls(t, &mu, &desktopCalls, 1)
	} else {
		time.Sleep(25 * time.Millisecond)
		mu.Lock()
		got := desktopCalls
		mu.Unlock()
		if got != 0 {
			t.Fatalf("%s: expected 0 desktop calls, got %d", tc.name, got)
		}
	}
	gotOSC := strings.Contains(out.String(), "\x1b]9;")
	if gotOSC != tc.wantOSC {
		t.Fatalf("%s: OSC=%v, want %v (out=%q)", tc.name, gotOSC, tc.wantOSC, out.String())
	}
	gotBell := strings.Contains(out.String(), "\x07")
	if gotBell != tc.wantBell {
		t.Fatalf("%s: bell=%v, want %v (out=%q)", tc.name, gotBell, tc.wantBell, out.String())
	}
	if a.toast.visible != tc.wantToast {
		t.Fatalf("%s: toast.visible=%v, want %v", tc.name, a.toast.visible, tc.wantToast)
	}
	if tc.wantToast && a.toast.isError != tc.isError {
		t.Fatalf("%s: toast.isError=%v, want %v", tc.name, a.toast.isError, tc.isError)
	}
	if tc.isError && a.activity.errorCount() != 0 {
		t.Fatalf("%s: background alert toast must not duplicate into Errors tab (got %d)", tc.name, a.activity.errorCount())
	}
}

func waitForDesktopCalls(t *testing.T, mu *sync.Mutex, count *int, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := *count
		mu.Unlock()
		if n >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("desktop calls = %d, want >= %d", *count, want)
}

func TestFocusedBackgroundPaneNotificationMatrix(t *testing.T) {
	cases := []bgNotifyCase{
		{
			name: "auto focused bg with desktop avail",
			mode: "auto", focused: true, addr: "t2", bell: true,
			desktopAvail: true, backend: notifyBackendOSC9,
			wantDesktop: true, wantToast: true, wantBell: true,
		},
		{
			name: "auto focused bg error toast without duplicate Errors entry",
			mode: "auto", focused: true, addr: "t2", isError: true,
			desktopAvail: true, backend: notifyBackendOSC9,
			wantDesktop: true, wantToast: true,
		},
		{
			name: "auto focused bg headless falls back to OSC and toast",
			mode: "auto", focused: true, addr: "t2",
			desktopAvail: false, backend: notifyBackendOSC9,
			wantOSC: true, wantToast: true,
		},
		{
			name: "osc focused bg stays OSC with toast",
			mode: "osc", focused: true, addr: "t2",
			desktopAvail: true, backend: notifyBackendOSC9,
			wantOSC: true, wantToast: true,
		},
		{
			name: "desktop focused bg uses desktop with toast",
			mode: "desktop", focused: true, addr: "t2",
			desktopAvail: true, backend: notifyBackendOSC9,
			wantDesktop: true, wantToast: true,
		},
		{
			name: "off focused bg silent",
			mode: "off", focused: true, addr: "t2", bell: true,
			desktopAvail: true, backend: notifyBackendOSC9,
		},
		{
			name: "auto focused active pane suppressed",
			mode: "auto", focused: true, addr: "t1", bell: true,
			desktopAvail: true, backend: notifyBackendOSC9,
		},
		{
			name: "auto unfocused uses OSC without toast",
			mode: "auto", focused: false, addr: "t2",
			desktopAvail: true, backend: notifyBackendOSC9,
			wantOSC: true,
		},
		{
			name: "explicit toast empty addr does not double toast",
			mode: "auto", focused: true, addr: "",
			desktopAvail: true, backend: notifyBackendOSC9,
			wantOSC: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runBgNotifyCase(t, tc)
		})
	}
}
