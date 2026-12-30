package tui_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/hc"
	"github.com/jmmaranan/ship/mock"
	"github.com/jmmaranan/ship/tui"
)

func streamForTerminal(core *mock.CoreClient, addr string) *mock.Stream {
	for _, s := range core.Streams() {
		if s.TerminalSnapshot().Address == addr {
			return s
		}
	}
	return nil
}

func streamsForTerminal(core *mock.CoreClient, addr string) []*mock.Stream {
	var out []*mock.Stream
	for _, s := range core.Streams() {
		if s.TerminalSnapshot().Address == addr {
			out = append(out, s)
		}
	}
	return out
}

func lastStreamCols(s *mock.Stream) int {
	rs := s.Resizes()
	if len(rs) == 0 {
		return 0
	}
	return int(rs[len(rs)-1].Cols)
}

func TestExitFinishedResizesSiblingAndSyncsModes(t *testing.T) {
	core := seedSinglePaneCore(t)
	installSequentialSpawner(t, core, "t2")

	var mu sync.Mutex
	var removed []string
	core.RemoveTerminalFunc = func(_ context.Context, addr string) error {
		mu.Lock()
		removed = append(removed, addr)
		mu.Unlock()
		return nil
	}

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	hb := newHeadlessBackend(120, 30)
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return streamForTerminal(core, "t1") != nil }, "t1 attached")
	const wantFullCols = 118 // 120 cols minus 2 card border cells
	s1 := streamForTerminal(core, "t1")

	mustDo(t, app, "split_right", nil)
	waitCond(t, 2*time.Second, func() bool {
		return streamForTerminal(core, "t2") != nil && lastStreamCols(s1) > 0 && lastStreamCols(s1) < 80
	}, "t2 attached and t1 shrank to half width")

	// Enable mouse any-motion on focused t2 so outer screen enters Motion mode.
	s2 := streamForTerminal(core, "t2")
	s2.PushData([]byte("\x1b[?1003h"))
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(hb.out.String(), "\x1b[?1003h")
	}, "outer screen enabled mouse motion for t2")
	hb.out.Reset()
	resizesBefore := len(s1.Resizes())

	// Simulate shell exit in t2.
	exited := "exited"
	zero := int32(0)
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "finished", Cwd: "/tmp/ship", Argv: []string{"-zsh"}, Reason: &exited, ExitCode: &zero})
	core.BroadcastEvent(&ship.Event{
		Method:   "event",
		Type:     "finished",
		Terminal: "t2",
		Data:     json.RawMessage(`{"reason":"exited","exit_code":0}`),
	})

	waitCond(t, 2*time.Second, func() bool {
		rs := s1.Resizes()
		return len(rs) > resizesBefore && int(rs[len(rs)-1].Cols) == wantFullCols
	}, "surviving sibling t1 resized back to full width on shell exit")
	waitCond(t, 2*time.Second, func() bool {
		out := hb.out.String()
		return strings.Contains(out, "\x1b[?1003l") || strings.Contains(out, "\x1b[?1002h")
	}, "outer mouse motion reset after focus returned to t1")
	waitCond(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(removed) == 1 && removed[0] == "t2"
	}, "RemoveTerminal called for exited shell t2")
	waitCond(t, 2*time.Second, func() bool {
		return !coreHasTerminalInDoc(core, "t2")
	}, "exited shell t2 removed from persisted LayoutDoc")
}

func TestExternalRemovedResizesSibling(t *testing.T) {
	core := seedSinglePaneCore(t)
	installSequentialSpawner(t, core, "t2")

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: newHeadlessBackend(120, 30), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return streamForTerminal(core, "t1") != nil }, "t1 attached")
	const wantFullCols = 118 // 120 cols minus 2 card border cells
	s1 := streamForTerminal(core, "t1")

	mustDo(t, app, "split_right", nil)
	waitCond(t, 2*time.Second, func() bool {
		return streamForTerminal(core, "t2") != nil && lastStreamCols(s1) > 0 && lastStreamCols(s1) < 80
	}, "t2 attached and t1 shrank")
	resizesBefore := len(s1.Resizes())

	core.BroadcastEvent(&ship.Event{Method: "event", Type: "removed", Terminal: "t2"})
	waitCond(t, 2*time.Second, func() bool {
		rs := s1.Resizes()
		return len(rs) > resizesBefore && int(rs[len(rs)-1].Cols) == wantFullCols
	}, "surviving sibling t1 resized back to full width on external removed event")
}

func TestMultiViewerExitResizesOnceNoUnfocusedStorm(t *testing.T) {
	core := seedSinglePaneCore(t)
	installSequentialSpawner(t, core, "t2")

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	hbA := newHeadlessBackend(120, 30)
	hbB := newHeadlessBackend(80, 24)
	viewerA := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hbA, NoAutoSpawn: true})
	_ = startApp(t, tui.Options{Client: core, Config: cfg, Backend: hbB, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return len(streamsForTerminal(core, "t1")) == 2 }, "both viewers attached to t1")

	// Mark Viewer B unfocused before splitting so it yields size ownership.
	hbB.send(uv.BlurEvent{})
	time.Sleep(30 * time.Millisecond)

	mustDo(t, viewerA, "split_right", nil)
	waitCond(t, 2*time.Second, func() bool {
		return len(streamsForTerminal(core, "t2")) == 2 && coreHasTerminalInDoc(core, "t2")
	}, "both viewers attached to split t2")
	time.Sleep(60 * time.Millisecond)

	// Identify Viewer A's (120-col) and Viewer B's (80-col) streams for t1.
	t1Streams := streamsForTerminal(core, "t1")
	sA, sB := t1Streams[0], t1Streams[1]
	beforeA, beforeB := len(sA.Resizes()), len(sB.Resizes())

	exited := "exited"
	zero := int32(0)
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "finished", Cwd: "/tmp/ship", Argv: []string{"-zsh"}, Reason: &exited, ExitCode: &zero})
	core.BroadcastEvent(&ship.Event{
		Method:   "event",
		Type:     "finished",
		Terminal: "t2",
		Data:     json.RawMessage(`{"reason":"exited","exit_code":0}`),
	})

	waitCond(t, 2*time.Second, func() bool {
		return len(sA.Resizes()) > beforeA || len(sB.Resizes()) > beforeB
	}, "focused viewer resized surviving sibling t1")
	time.Sleep(100 * time.Millisecond)

	newA := sA.Resizes()[beforeA:]
	newB := sB.Resizes()[beforeB:]
	if len(newA)+len(newB) != 1 {
		t.Fatalf("expected exactly 1 Resize across both viewers on exit, got viewerA=%v viewerB=%v", newA, newB)
	}
	got := append(newA, newB...)[0]
	if got.Cols < 110 {
		t.Fatalf("expected focused 120-col viewer to own full-width resize (>=110), got %+v", got)
	}
}

func connectIsolatedSingle(t *testing.T) *hc.Client {
	t.Helper()
	bin, ok := hc.ResolveBinary("hc")
	if !ok {
		t.Skip("hc binary not installed; skipping isolated live exit resize test")
	}
	session, rtDir, cfgDir, stateDir := setupIsolatedTUIHCSession(t)
	homeDir := filepath.Join(filepath.Dir(rtDir), "home")
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		t.Fatalf("MkdirAll home: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	client, err := hc.Connect(ctx, hc.ConnectOptions{
		HCBinary: bin,
		Session:  session,
		ExtraEnv: []string{
			"HC_SOCKET=",
			"HOME=" + homeDir,
			"XDG_RUNTIME_DIR=" + rtDir,
			"XDG_CONFIG_HOME=" + cfgDir,
			"XDG_STATE_HOME=" + stateDir,
		},
	})
	if err != nil {
		t.Fatalf("hc.Connect: %v", err)
	}
	_, coreInfo, _ := client.HelloInfo()
	assertTempTUICoreID(t, stateDir, coreInfo.ID)
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = client.Call(stopCtx, "server.stop", []any{}, nil)
		_ = client.Close()
	})
	return client
}

func waitLiveTerminalCols(t *testing.T, client *hc.Client, addr string, pred func(uint16) bool, msg string) uint16 {
	t.Helper()
	var got uint16
	waitCond(t, 5*time.Second, func() bool {
		term, gErr := client.GetTerminal(context.Background(), addr)
		if gErr != nil || !pred(term.Cols) {
			return false
		}
		got = term.Cols
		return true
	}, msg)
	return got
}

func TestLiveExitShellResizesSiblingIsolatedHC(t *testing.T) {
	client := connectIsolatedSingle(t)
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	hb := newHeadlessBackend(120, 30)
	app := startApp(t, tui.Options{Client: client, Config: cfg, Backend: hb})

	doc := waitLiveDocCond(t, client, func(d *ship.LayoutDoc) bool {
		return len(d.Spaces) == 1 && len(d.Spaces[0].Tabs) == 1 &&
			d.Spaces[0].Tabs[0].Root != nil && len(d.Spaces[0].Tabs[0].Root.Children) == 1
	}, "initial live shell mounted")
	t1 := doc.Spaces[0].Tabs[0].Root.Children[0].Content.Terminal

	fullCols := waitLiveTerminalCols(t, client, t1, func(c uint16) bool { return c >= 110 }, "initial live shell sized to full width")

	mustDo(t, app, "split_right", nil)
	waitLiveTerminalCols(t, client, t1, func(c uint16) bool { return c < fullCols-20 }, "t1 shrank to half width after split_right")
	var t2 string
	waitCond(t, 5*time.Second, func() bool {
		stVal, sErr := app.Execute(context.Background(), ship.ControlRequest{Op: "status"})
		st, okType := stVal.(tui.StatusSnapshot)
		if sErr == nil && okType && st.ActiveTerminal != "" && st.ActiveTerminal != t1 {
			t2 = st.ActiveTerminal
			return true
		}
		return false
	}, "focus moved to newly split shell")

	if _, sErr := client.Send(context.Background(), ship.SendRequest{Terminal: t2, Text: "exit"}); sErr != nil {
		t.Fatalf("send exit to %s: %v", t2, sErr)
	}
	if _, kErr := client.SendKeys(context.Background(), t2, []string{"Enter"}); kErr != nil && !ship.IsErrorKind(kErr, ship.ErrFinished) {
		t.Fatalf("send Enter to %s: %v", t2, kErr)
	}

	waitLiveDocCond(t, client, func(d *ship.LayoutDoc) bool {
		return len(d.Spaces) == 1 && len(d.Spaces[0].Tabs) == 1 &&
			d.Spaces[0].Tabs[0].Root != nil && len(d.Spaces[0].Tabs[0].Root.Children) == 1
	}, "split shell closed after typing exit")

	waitLiveTerminalCols(t, client, t1, func(c uint16) bool { return c == fullCols }, "surviving live sibling t1 resized back to fullCols after shell exit")
}

func TestUnfocusedSingleViewerExitResizesSibling(t *testing.T) {
	core := seedSinglePaneCore(t)
	installSequentialSpawner(t, core, "t2")

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	hb := newHeadlessBackend(120, 30)
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: hb, NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return streamForTerminal(core, "t1") != nil }, "t1 attached")
	const wantFullCols = 118
	s1 := streamForTerminal(core, "t1")

	mustDo(t, app, "split_right", nil)
	waitCond(t, 2*time.Second, func() bool {
		return streamForTerminal(core, "t2") != nil && lastStreamCols(s1) > 0 && lastStreamCols(s1) < 80
	}, "t2 attached and t1 shrank")

	// Blur the sole viewer (not yielded to any peer).
	hb.send(uv.BlurEvent{})
	time.Sleep(30 * time.Millisecond)
	resizesBefore := len(s1.Resizes())

	exited := "exited"
	zero := int32(0)
	core.SeedTerminal(&ship.Terminal{Address: "t2", State: "finished", Cwd: "/tmp/ship", Argv: []string{"-zsh"}, Reason: &exited, ExitCode: &zero})
	core.BroadcastEvent(&ship.Event{
		Method:   "event",
		Type:     "finished",
		Terminal: "t2",
		Data:     json.RawMessage(`{"reason":"exited","exit_code":0}`),
	})

	waitCond(t, 2*time.Second, func() bool {
		rs := s1.Resizes()
		return len(rs) > resizesBefore && int(rs[len(rs)-1].Cols) == wantFullCols
	}, "unfocused unyielded single viewer resized surviving sibling PTY to full width")

	term, err := core.GetTerminal(context.Background(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	if int(term.Cols) != wantFullCols {
		t.Fatalf("core terminal t1 cols = %d, want %d", term.Cols, wantFullCols)
	}
}

func TestPeerCloseViaApplyFetchedDocResizesSibling(t *testing.T) {
	core := seedSinglePaneCore(t)
	installSequentialSpawner(t, core, "t2")

	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	app := startApp(t, tui.Options{Client: core, Config: cfg, Backend: newHeadlessBackend(120, 30), NoAutoSpawn: true})
	waitCond(t, 2*time.Second, func() bool { return streamForTerminal(core, "t1") != nil }, "t1 attached")
	const wantFullCols = 118
	s1 := streamForTerminal(core, "t1")

	mustDo(t, app, "split_right", nil)
	waitCond(t, 2*time.Second, func() bool {
		return streamForTerminal(core, "t2") != nil && coreHasTerminalInDoc(core, "t2") && lastStreamCols(s1) > 0 && lastStreamCols(s1) < 80
	}, "split committed and t1 shrank")
	resizesBefore := len(s1.Resizes())

	// Peer removes t2 via DocSet -> applyFetchedDoc must resize surviving t1 back to full width.
	snap, err := core.DocGet(context.Background(), ship.DocHerdrApp, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.DocSet(context.Background(), ship.DocHerdrApp, "", singlePaneDoc("ship", "t1"), snap.Version); err != nil {
		t.Fatal(err)
	}

	waitCond(t, 2*time.Second, func() bool {
		rs := s1.Resizes()
		return len(rs) > resizesBefore && int(rs[len(rs)-1].Cols) == wantFullCols
	}, "applyFetchedDoc peer close resized surviving sibling t1 to full width")
}
