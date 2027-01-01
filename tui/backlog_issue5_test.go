package tui

import (
	"context"
	"image/color"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

func TestBacklogShiftedCodeRequiresModShift(t *testing.T) {
	unshiftedStar := uv.Key{Code: '8', Mod: 0, ShiftedCode: '*'}
	unshiftedG := uv.Key{Code: 'g', Mod: 0, ShiftedCode: 'G'}
	if isKeyRune(unshiftedStar, '*') {
		t.Fatal("isKeyRune must ignore ShiftedCode without ModShift")
	}
	if isEndOrUpperG(unshiftedG) {
		t.Fatal("isEndOrUpperG must ignore ShiftedCode without ModShift")
	}
	shiftedG := uv.Key{Code: 'g', Mod: uv.ModShift, ShiftedCode: 'G'}
	if !isEndOrUpperG(shiftedG) {
		t.Fatal("isEndOrUpperG must accept ShiftedCode with ModShift")
	}
}

func TestBacklogKeyEventCandidatesTextOrderAndBaseCode(t *testing.T) {
	ev := uv.KeyPressEvent{Code: 'й', BaseCode: 'q', Mod: uv.ModCtrl}
	cands := keyEventCandidates(ev)
	found := false
	for _, c := range cands {
		if c == "ctrl+q" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected BaseCode fallback ctrl+q in %v", cands)
	}
	shifted := uv.KeyPressEvent{Code: '2', Mod: uv.ModShift, Text: "@", ShiftedCode: '"'}
	scands := keyEventCandidates(shifted)
	if len(scands) == 0 || scands[0] != "@" {
		t.Fatalf("expected Text candidate '@' before ShiftedCode, got %v", scands)
	}
}

func TestBacklogSuppressHeldRepeatOnDismiss(t *testing.T) {
	a, _, st := seedViewerApp(t, 120, 24)
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Text: "q"})
	if a.panels.focus != panelNone || a.input.suppressRepeatCode != 'q' {
		t.Fatalf("expected panel dismiss with suppressRepeatCode='q', got focus=%v code=%q", a.panels.focus, a.input.suppressRepeatCode)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Text: "q", IsRepeat: true})
	if st.inputString() != "" {
		t.Fatalf("held 'q' repeat leaked into PTY: %q", st.inputString())
	}
	a.input.forwardKeyRelease(uv.KeyReleaseEvent{Code: 'q'})
	if a.input.suppressRepeatCode != 0 {
		t.Fatal("matching KeyReleaseEvent must clear suppressRepeatCode")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Text: "q"})
	if !strings.Contains(st.inputString(), "q") {
		t.Fatalf("normal 'q' after release should reach PTY, got %q", st.inputString())
	}
}

func TestBacklogMachinesNarrowHeaderPriority(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 30, 14
	a.comp.scr.Resize(30, 14)
	m := &machinesModal{app: a, hasSelected: true}
	m.rebuildRows()
	a.input.pushModalNow(m)
	a.comp.renderFrame()
	text := dumpScreen(a.comp.scr)
	if !strings.Contains(text, "[a Add]") && !strings.Contains(text, "a Add") {
		t.Fatalf("narrow Machines modal dropped Add from both header and footer:\n%s", text)
	}
}

func TestBacklogFinishFetchMachinesAppliesBeforeRetry(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}

	// 1st superseded burst discards stale snapshot and retries.
	a.sync.machRefresh = machineRefreshState{run: true, again: true, mutGen: 1, fetchMutGen: 1}
	a.sync.finishFetchMachines([]ship.Machine{{Name: "stale1", State: "connecting"}}, nil)
	if len(a.session.Machines()) != 0 {
		t.Fatalf("1st superseded burst should discard stale reply: %+v", a.session.Machines())
	}

	// 2nd consecutive superseded burst applies received snapshot before retrying (no starvation).
	a.sync.machRefresh.again = true
	a.sync.finishFetchMachines([]ship.Machine{{Name: "vps1", State: "connected"}}, nil)
	if ms := a.session.Machines(); len(ms) != 1 || ms[0].Name != "vps1" {
		t.Fatalf("2nd superseded burst skipped applying snapshot before retry: %+v", ms)
	}
	if !a.sync.machRefresh.run {
		t.Fatal("expected follow-up fetchMachines to start after applying snapshot")
	}

	// Pre-mutation reply (fetchMutGen < mutGen) is ALWAYS discarded.
	a.sync.machRefresh = machineRefreshState{run: true, mutGen: 3, fetchMutGen: 2, supersededBurst: 5}
	a.sync.finishFetchMachines([]ship.Machine{{Name: "pre-rename", State: "connected"}}, nil)
	if ms := a.session.Machines(); len(ms) != 1 || ms[0].Name != "vps1" {
		t.Fatalf("pre-mutation reply must be discarded: %+v", ms)
	}
}

func TestBacklogKeybindsCursorAnchorAndUnboundSelectTab(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+1", Action: "select_tab", Args: map[string]string{"index": "1"}},
		{Key: "prefix+2", Action: "select_tab", Args: map[string]string{"index": "2"}},
		{Key: "prefix+d", Action: "toggle_changes"},
		{Key: "prefix+e", Action: "toggle_drawer"},
	}
	a := newTestAppInternal(t, cfg)
	a.opts.DefaultKeybinds = func() []ship.Keybind {
		return []ship.Keybind{
			{Key: "prefix+1", Action: "select_tab", Args: map[string]string{"index": "1"}},
			{Key: "prefix+2", Action: "select_tab", Args: map[string]string{"index": "2"}},
		}
	}
	kb := &hubKeybindsTab{}
	kb.refresh(a)

	// Unbound select_tab index=2 stays visible when removed from cfg.
	a.cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+1", Action: "select_tab", Args: map[string]string{"index": "1"}},
		{Key: "prefix+d", Action: "toggle_changes"},
		{Key: "prefix+e", Action: "toggle_drawer"},
	}
	kb.refresh(a)
	foundUnbound2 := false
	for _, r := range kb.rows {
		if r.action == "select_tab" && r.args["index"] == "2" && r.chord == "" {
			foundUnbound2 = true
		}
	}
	if !foundUnbound2 {
		t.Fatal("unbound default parameterized select_tab index=2 row disappeared")
	}

	// Stealing prefix+d for toggle_drawer keeps cursor anchored on toggle_drawer.
	target := keybindRow{action: "toggle_drawer", chord: "prefix+e"}
	kb.applyChord(a, &target, "prefix+d")
	cur := kb.rows[kb.cursor]
	if cur.action != "toggle_drawer" || cur.chord != "prefix+d" {
		t.Fatalf("cursor shifted off edited row after chord steal: got %+v", cur)
	}
}

func TestBacklogContrastFloorsAllPalettesAndMidtoneToast(t *testing.T) {
	pals := []ship.Palette{
		{Name: "catppuccin", Bg: rgbC(0x1e1e2e), Surface: rgbC(0x181825), SurfaceHi: rgbC(0x313244), Border: rgbC(0x45475a), Focus: rgbC(0xfab387), Accent: rgbC(0x89b4fa), Text: rgbC(0xcdd6f4), Subtext: rgbC(0xbac2de), Muted: rgbC(0x6c7086), Green: rgbC(0xa6e3a1), Yellow: rgbC(0xf9e2af), Red: rgbC(0xf38ba8), Blue: rgbC(0x89b4fa)},
		{Name: "catppuccin_latte", Bg: rgbC(0xeff1f5), Surface: rgbC(0xe6e9ef), SurfaceHi: rgbC(0xdce0e8), Border: rgbC(0xbcc0cc), Focus: rgbC(0xfe640b), Accent: rgbC(0x1e66f5), Text: rgbC(0x4c4f69), Subtext: rgbC(0x5c5f77), Muted: rgbC(0x8c8fa1), Green: rgbC(0x40a02b), Yellow: rgbC(0xdf8e1d), Red: rgbC(0xd20f39), Blue: rgbC(0x1e66f5)},
		{Name: "tokyo_night", Bg: rgbC(0x1a1b26), Surface: rgbC(0x24283b), SurfaceHi: rgbC(0x2f3549), Border: rgbC(0x3b4261), Focus: rgbC(0xff9e64), Accent: rgbC(0x7aa2f7), Text: rgbC(0xc0caf5), Subtext: rgbC(0xa9b1d6), Muted: rgbC(0x565f89), Green: rgbC(0x9ece6a), Yellow: rgbC(0xe0af68), Red: rgbC(0xf7768e), Blue: rgbC(0x7aa2f7)},
		{Name: "tokyo_night_day", Bg: rgbC(0xe1e2e7), Surface: rgbC(0xd5d6db), SurfaceHi: rgbC(0xc8c9ce), Border: rgbC(0xa8aecb), Focus: rgbC(0xb15c00), Accent: rgbC(0x2e7de9), Text: rgbC(0x3760bf), Subtext: rgbC(0x6172b0), Muted: rgbC(0x848cb5), Green: rgbC(0x587539), Yellow: rgbC(0x8c6c3e), Red: rgbC(0xf52a65), Blue: rgbC(0x2e7de9)},
		{Name: "dracula", Bg: rgbC(0x282a36), Surface: rgbC(0x343746), SurfaceHi: rgbC(0x44475a), Border: rgbC(0x4f5266), Focus: rgbC(0xffb86c), Accent: rgbC(0xbd93f9), Text: rgbC(0xf8f8f2), Subtext: rgbC(0xd6d8e3), Muted: rgbC(0x6272a4), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x8be9fd)},
		{Name: "nord", Bg: rgbC(0x2e3440), Surface: rgbC(0x3b4252), SurfaceHi: rgbC(0x434c5e), Border: rgbC(0x4c566a), Focus: rgbC(0xd08770), Accent: rgbC(0x88c0d0), Text: rgbC(0xeceff4), Subtext: rgbC(0xd8dee9), Muted: rgbC(0x616e88), Green: rgbC(0xa3be8c), Yellow: rgbC(0xebcb8b), Red: rgbC(0xbf616a), Blue: rgbC(0x81a1c1)},
		{Name: "gruvbox", Bg: rgbC(0x282828), Surface: rgbC(0x32302f), SurfaceHi: rgbC(0x3c3836), Border: rgbC(0x504945), Focus: rgbC(0xfe8019), Accent: rgbC(0x83a598), Text: rgbC(0xebdbb2), Subtext: rgbC(0xd5c4a1), Muted: rgbC(0x928374), Green: rgbC(0xb8bb26), Yellow: rgbC(0xfabd2f), Red: rgbC(0xfb4934), Blue: rgbC(0x83a598)},
		{Name: "gruvbox_light", Bg: rgbC(0xfbf1c7), Surface: rgbC(0xf2e5bc), SurfaceHi: rgbC(0xebdbb2), Border: rgbC(0xd5c4a1), Focus: rgbC(0xaf3a03), Accent: rgbC(0x076678), Text: rgbC(0x3c3836), Subtext: rgbC(0x504945), Muted: rgbC(0x7c6f64), Green: rgbC(0x79740e), Yellow: rgbC(0xb57614), Red: rgbC(0x9d0006), Blue: rgbC(0x076678)},
		{Name: "one_dark", Bg: rgbC(0x282c34), Surface: rgbC(0x2c313c), SurfaceHi: rgbC(0x3e4451), Border: rgbC(0x4b5263), Focus: rgbC(0xd19a66), Accent: rgbC(0x61afef), Text: rgbC(0xabb2bf), Subtext: rgbC(0x9da5b4), Muted: rgbC(0x5c6370), Green: rgbC(0x98c379), Yellow: rgbC(0xe5c07b), Red: rgbC(0xe06c75), Blue: rgbC(0x61afef)},
		{Name: "solarized", Bg: rgbC(0x002b36), Surface: rgbC(0x073642), SurfaceHi: rgbC(0x0b4351), Border: rgbC(0x586e75), Focus: rgbC(0xcb4b16), Accent: rgbC(0x268bd2), Text: rgbC(0xeee8d5), Subtext: rgbC(0x93a1a1), Muted: rgbC(0x657b83), Green: rgbC(0x859900), Yellow: rgbC(0xb58900), Red: rgbC(0xdc322f), Blue: rgbC(0x268bd2)},
		{Name: "vantablack", Bg: rgbC(0x050505), Surface: rgbC(0x0c0c0c), SurfaceHi: rgbC(0x181818), Border: rgbC(0x2a2a2a), Focus: rgbC(0x5e9eff), Accent: rgbC(0x7ab4ff), Text: rgbC(0xe6e6e6), Subtext: rgbC(0x9e9e9e), Muted: rgbC(0x5c5c5c), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x7ab4ff)},
		{Name: "everforest", Bg: rgbC(0x2d353b), Surface: rgbC(0x343f44), SurfaceHi: rgbC(0x3d484d), Border: rgbC(0x4f585e), Focus: rgbC(0xe69875), Accent: rgbC(0x7fbbb3), Text: rgbC(0xd3c6aa), Subtext: rgbC(0x9da9a0), Muted: rgbC(0x7a8478), Green: rgbC(0xa7c080), Yellow: rgbC(0xdbbc7f), Red: rgbC(0xe67e80), Blue: rgbC(0x7fbbb3)},
		{Name: "rose_pine", Bg: rgbC(0x191724), Surface: rgbC(0x1f1d2e), SurfaceHi: rgbC(0x26233a), Border: rgbC(0x403d52), Focus: rgbC(0xebbcba), Accent: rgbC(0xc4a7e7), Text: rgbC(0xe0def4), Subtext: rgbC(0x908caa), Muted: rgbC(0x6e6a86), Green: rgbC(0x31748f), Yellow: rgbC(0xf6c177), Red: rgbC(0xeb6f92), Blue: rgbC(0x9ccfd8)},
	}
	for i := range pals {
		p := &pals[i]
		th := deriveTheme(p)
		tabFg := ensureContrast(p.Subtext, th.BarBg, p.Text, contrastInk(th.BarBg), minInactiveContrast)
		if r := contrastRatio(tabFg, th.BarBg); r < 3.0 {
			t.Fatalf("%s inactive tab contrast = %.2f (< 3.0)", p.Name, r)
		}
		stkFg := ensureContrast(p.Subtext, th.ChipBg, p.Text, contrastInk(th.ChipBg), minInactiveContrast)
		if r := contrastRatio(stkFg, th.ChipBg); r < 3.0 {
			t.Fatalf("%s inactive stack pill contrast = %.2f (< 3.0)", p.Name, r)
		}
	}
	// Mid-tone custom SurfaceHi toast must still meet >= 4.5:1.
	midBg := color.RGBA{R: 0x7f, G: 0x7f, B: 0x7f, A: 0xff}
	pole := contrastInk(midBg)
	fg := ensureContrast(color.RGBA{R: 0x90, G: 0x90, B: 0x90, A: 0xff}, midBg, pole, pole, 4.5)
	if r := contrastRatio(fg, midBg); r < 4.5 {
		t.Fatalf("mid-tone toast contrast = %.2f (< 4.5)", r)
	}
}

func TestBacklogExecutePrefersReplyOnDone(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	_, runCancel, bgCancel := a.loop.beginRun(context.Background())
	t.Cleanup(func() {
		a.loop.closeAndCancelBG(bgCancel)
		a.loop.finishRun(runCancel)
	})
	a.loop.post(func() {
		a.loop.doneOnce.Do(func() { close(a.loop.done) })
	})
	go func() {
		a.loop.drainPosts()
	}()
	_, _ = a.Execute(context.Background(), ship.ControlRequest{Op: "status"})
	// Verify closed loop still returns ErrUnavailable cleanly.
	if _, err := a.Execute(context.Background(), ship.ControlRequest{Op: "status"}); !ship.IsErrorKind(err, ship.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable after exit, got %v", err)
	}
}

func TestBacklogBoardDesktopTabNoOp(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 36)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	origCol := bm.col
	_, closeModal := bm.HandleKey(uv.KeyPressEvent{Code: uv.KeyTab})
	if closeModal || bm.col != origCol {
		t.Fatalf("desktop Board Tab must be a no-op: close=%v col=%v->%v", closeModal, origCol, bm.col)
	}
}

func TestBacklogKeyboardModeRequestsEventTypesWhilePanelFocused(t *testing.T) {
	a, _, _ := seedViewerApp(t, 120, 24)
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	a.comp.updateKeyboardMode()
	if a.comp.outerKittyFlags&ansi.KittyReportEventTypes == 0 {
		t.Fatalf("expected KittyReportEventTypes requested while panel focused (flags=%d)", a.comp.outerKittyFlags)
	}
}

func TestBacklogMigratePendingMachineKeys(t *testing.T) {
	closes := map[string]bool{"old/t1": true, "other/t2": false}
	spawns := []pendingSpawn{{addr: "old/t3", disposeAddr: "old/t4", target: spawnTarget{machine: "old"}}}
	migratePendingMachineKeys(closes, spawns, "old", "new")
	_, keepOther := closes["other/t2"]
	if !closes["new/t1"] || closes["old/t1"] || !keepOther {
		t.Fatalf("pendingCloses migration failed: %+v", closes)
	}
	if spawns[0].addr != "new/t3" || spawns[0].disposeAddr != "new/t4" || spawns[0].target.machine != "new" {
		t.Fatalf("pendingSpawns migration failed: %+v", spawns)
	}
}
