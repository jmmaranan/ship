package tui

import (
	"context"
	"image/color"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type stubResizeStream struct {
	ship.Stream
	mu      sync.Mutex
	resizes [][2]uint16
	ops     []string
}

func (s *stubResizeStream) Focus(focused bool) error {
	s.mu.Lock()
	if focused {
		s.ops = append(s.ops, "focus:true")
	} else {
		s.ops = append(s.ops, "focus:false")
	}
	s.mu.Unlock()
	return nil
}
func (s *stubResizeStream) Close() error { return nil }

func (s *stubResizeStream) Resize(cols, rows uint16) error {
	s.mu.Lock()
	s.resizes = append(s.resizes, [2]uint16{cols, rows})
	s.ops = append(s.ops, "resize")
	s.mu.Unlock()
	return nil
}

func (s *stubResizeStream) opsSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ops...)
}

func (s *stubResizeStream) resizeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.resizes)
}

func (s *stubResizeStream) lastResize() (cols, rows uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.resizes) == 0 {
		return 0, 0
	}
	last := s.resizes[len(s.resizes)-1]
	return last[0], last[1]
}

func TestOvernightSpacesHeaderCountAndWheelScroll(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 26
	var terms []ship.Terminal
	for i := 1; i <= 12; i++ {
		terms = append(terms, ship.Terminal{Address: "t" + strconv.Itoa(i), State: "live", Cwd: "/tmp", Argv: []string{"-zsh"}})
	}
	a.session.ApplyInitial(0, terms)
	a.session.CreateSpaceWithIDs("", "sp1", "alpha", "/tmp", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("", "sp2", "beta", "/tmp", "tb2", "1", "t2")

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 26)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	if !strings.Contains(lineText(&buf, 1), "SPACES 2 +") {
		t.Fatalf("expected 'SPACES 2 +' in header, got %q", lineText(&buf, 1))
	}

	for i := 3; i <= 10; i++ {
		id := strconv.Itoa(i)
		a.session.CreateSpaceWithIDs("", "sp"+id, "space-"+id, "/tmp", "tb"+id, "1", "t"+id)
	}
	a.session.SelectSpace("", "sp1")
	buf = uv.NewScreenBuffer(120, 26)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	if !strings.Contains(lineText(&buf, 1), "SPACES 10 +") {
		t.Fatalf("expected 'SPACES 10 +' in header, got %q", lineText(&buf, 1))
	}
	if !strings.Contains(dumpBuf(&buf), "↓ +") {
		t.Fatalf("expected overflow footer in SPACES/HERD:\n%s", dumpBuf(&buf))
	}

	spBox, herdBox := allocateSidebarBoxes(layout.side, 10, false, false)
	a.input.handleMouseWheel(uv.MouseWheelEvent(uv.Mouse{X: spBox.Min.X + 3, Y: spBox.Min.Y + 4, Button: uv.MouseWheelDown}))
	if a.panels.spacesScroll.offset != 3 {
		t.Fatalf("SPACES wheel down expected spacesScroll=3, got %d", a.panels.spacesScroll.offset)
	}
	a.input.handleMouseWheel(uv.MouseWheelEvent(uv.Mouse{X: herdBox.Min.X + 3, Y: herdBox.Min.Y + 4, Button: uv.MouseWheelDown}))
	if a.panels.herdScroll.offset != 3 {
		t.Fatalf("HERD wheel down expected herdScroll=3, got %d", a.panels.herdScroll.offset)
	}
}

func seedGroupedHerdApp(t *testing.T) *App {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 120, 32
	parentT2 := "t2"
	prog45 := uint8(45)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"claude"}, Labels: map[string]string{ship.LabelPinned: "1"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"agy"}, Status: &ship.Status{State: "working", Progress: &prog45}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"claude"}, Parent: &parentT2, Status: &ship.Status{State: "blocked"}},
		{Address: "t4", State: "live", Cwd: "/tmp", Argv: []string{"-zsh"}},
		{Address: "t5", State: "live", Cwd: "/tmp", Argv: []string{"nvim"}},
		{Address: "t6", State: "finished", Cwd: "/tmp", Argv: []string{"claude"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	a.session.CreateTabWithID("", "sp1", "tb2", "2", "t6")
	return a
}

func TestOvernightHerdGroupingClassificationAndNesting(t *testing.T) {
	a := seedGroupedHerdApp(t)
	rows := a.panels.buildHerdRows()
	if len(rows) != 9 || rows[0].title != "PINNED" || rows[1].term.Address != "t1" {
		t.Fatalf("unexpected PINNED rows: %+v", rows)
	}
	if rows[2].title != "AGENTS" || rows[3].term.Address != "t2" || rows[4].term.Address != "t3" || !strings.Contains(rows[4].treePrefix, "└ ") {
		t.Fatalf("unexpected AGENTS / sub-agent rows: %+v", rows[2:5])
	}
	if rows[5].title != "TERMINALS" || rows[5].count != 3 {
		t.Fatalf("unexpected TERMINALS group: %+v", rows[5])
	}

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(120, 32)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	assertContainsAll(t, "grouped HERD", dumpBuf(&buf), "PINNED (1)", "AGENTS (2)", "TERMINALS (3)", "45%", "wait", "└ ")
	for y := 0; y < buf.Height(); y++ {
		line := lineText(&buf, y)
		if strings.Contains(line, "t1") && strings.Contains(line, "★") {
			t.Fatalf("row inside PINNED group must omit redundant per-row ★: %q", line)
		}
	}

	a.session.ApplyInitial(1, []ship.Terminal{{Address: "t4", State: "live", Cwd: "/tmp", Argv: []string{"-zsh"}}})
	if only := a.panels.buildHerdRows(); len(only) != 2 || only[0].title != "TERMINALS" {
		t.Fatalf("expected only TERMINALS group when PINNED/AGENTS empty, got %+v", only)
	}
}

func TestOvernightHerdGroupCollapseAndNavigation(t *testing.T) {
	a := seedGroupedHerdApp(t)
	layout := a.currentBentoLayout()

	a.panels.focusPanel(panelHerd)
	a.panels.setCursor(panelHerd, 2) // AGENTS header
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: uv.KeyEnter}))
	if !a.panels.herdGroupCollapsed[groupKeyAgents] {
		t.Fatal("Enter on AGENTS header must collapse AGENTS")
	}
	buf := uv.NewScreenBuffer(120, 32)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	if !strings.Contains(dumpBuf(&buf), "! 1") {
		t.Fatalf("collapsed AGENTS with 1 blocked agent must show '! 1':\n%s", dumpBuf(&buf))
	}

	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	if a.panels.herdGroupCollapsed[groupKeyAgents] {
		t.Fatal("l on collapsed AGENTS must expand it")
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'l'}))
	if a.panels.herdCursorKey != "t2" {
		t.Fatalf("second l on expanded AGENTS must step into t2, got %q", a.panels.herdCursorKey)
	}
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: 'h'}))
	if a.panels.herdCursorKey != herdGroupKey(groupKeyAgents) {
		t.Fatalf("h on terminal row must jump to parent group header, got %q", a.panels.herdCursorKey)
	}
}

func TestOvernightUnfocusedWMResizeAndImmediateReflow(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = 100, 30
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	rt := newPaneRuntime(a, "t1", 98, 25)
	st := &stubResizeStream{}
	rt.setStream(st)
	a.runtimes["t1"] = rt

	a.input.handleEvent(uv.BlurEvent{})
	a.input.handleEvent(uv.WindowSizeEvent{Width: 80, Height: 24})
	if !a.timers.resizeArmed || !a.comp.gfxNeedsRehydrate {
		t.Fatalf("expected resizeArmed & gfxNeedsRehydrate set: armed=%v rehydrate=%v", a.timers.resizeArmed, a.comp.gfxNeedsRehydrate)
	}
	if w, _ := rt.vt.Size(); w != 78 || st.resizeCount() != 0 {
		t.Fatalf("expected 0ms local reflow to 78 and debounced remote resize, got w=%d count=%d", w, st.resizeCount())
	}
	a.timers.resizeArmed = false
	a.syncPaneSizes()
	if gotC, _ := st.lastResize(); st.resizeCount() != 1 || gotC != 78 {
		t.Fatalf("expected 1 remote s.Resize(78) on settle, got count=%d cols=%d", st.resizeCount(), gotC)
	}
}

func TestOvernightR2N3UnfocusedYieldedViewerNoLocalReflow(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = 80, 24
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	rt := newPaneRuntime(a, "t1", 78, 18)
	st := &stubResizeStream{}
	rt.setStream(st)
	a.runtimes["t1"] = rt
	a.input.handleEvent(uv.BlurEvent{})

	// N3: Unfocused yielded viewer keeps remote PTY size (40x12) without reflowing locally
	// or duplicating cursor-up redraws, until FocusEvent(true) reclaims 88 cols.
	rt.syncRemoteSize(40, 12)
	a.comp.width, a.comp.height = 90, 24
	a.syncPaneSizes()
	if w, h := rt.vt.Size(); w != 40 || h != 12 || st.resizeCount() != 0 {
		t.Fatalf("N3: unfocused yielded viewer must stay at remote 40x12 without fighting s.Resize: got %dx%d count=%d", w, h, st.resizeCount())
	}
	for range 3 {
		_, _ = rt.vt.Write([]byte("\x1b[H" + strings.Repeat("a", 38) + "\r\n" + strings.Repeat("b", 38) + "\r\n\x1b[2A"))
	}
	if sb := rt.vt.ScrollbackLen(); sb != 0 {
		t.Fatalf("N3: cursor-up redraw at remote width 40 must not leak into scrollback, got sb=%d", sb)
	}
	a.input.handleFocusChange(true)
	if w, _ := rt.vt.Size(); w != 88 || st.resizeCount() != 1 || rt.ownedByOther || a.sync.remoteSizeYielded {
		t.Fatalf("FocusEvent(true) must reclaim 88 cols + s.Resize: w=%d count=%d owned=%v yielded=%v", w, st.resizeCount(), rt.ownedByOther, a.sync.remoteSizeYielded)
	}
}

func TestOvernightTwoPhaseAltScreenResize(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = 90, 24
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	rt := newPaneRuntime(a, "t1", 88, 19)
	st := &stubResizeStream{}
	rt.setStream(st)
	a.runtimes["t1"] = rt

	_, _ = rt.vt.Write([]byte("\x1b[?1049hALT-APP"))
	a.comp.width, a.comp.height = 70, 24
	a.syncPaneSizes()
	if w, _ := rt.vt.Size(); w != 88 {
		t.Fatalf("two-phase alt-screen must hold emu at 88 before size echo, got %d", w)
	}
	c, r := st.lastResize()
	rt.syncRemoteSize(c, r)
	if w, _ := rt.vt.Size(); w != int(c) || a.sync.remoteSizeYielded || rt.ownedByOther {
		t.Fatalf("own-echo syncRemoteSize failed: w=%d want=%d yielded=%v owned=%v", w, c, a.sync.remoteSizeYielded, rt.ownedByOther)
	}

	// M5: alt-screen exit between 0ms WindowSizeEvent and 16ms settle resizes rt.vt immediately at settle.
	a.input.handleEvent(uv.WindowSizeEvent{Width: 64, Height: 24})
	_, _ = rt.vt.Write([]byte("\x1b[?1049lBACK-MAIN"))
	a.timers.resizeArmed = false
	a.syncPaneSizes()
	if w, _ := rt.vt.Size(); w != 62 {
		t.Fatalf("M5: alt-screen exit before 16ms settle must resize rt.vt immediately to 62, got %d", w)
	}

	// 40ms fallback timer completes alt-screen resize when no 'size' echo arrives.
	_, _ = rt.vt.Write([]byte("\x1b[?1049hALT-AGAIN"))
	a.comp.width, a.comp.height = 60, 24
	a.syncPaneSizes()
	time.Sleep(altResizeFallbackDelay + 25*time.Millisecond)
	a.loop.drainPosts()
	if w, _ := rt.vt.Size(); w != 58 {
		t.Fatalf("40ms alt-screen fallback timer must complete resize to 58, got %d", w)
	}
}

func TestOvernightR2N1KittyImageRePlacedAfterResizeSettle(t *testing.T) {
	var out strings.Builder
	scr := uv.NewTerminalScreen(&out, uv.Environ{"TERM=xterm-256color"})
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	cfg.KittyGraphics = true
	a, err := New(Options{Client: &noopCoreClient{}, Config: cfg, Backend: &stubBackend{scr: scr}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.comp.width, a.comp.height = 100, 30
	a.comp.scr.Resize(100, 30)
	a.comp.gfx.confirmDirect()
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	rt := newPaneRuntime(a, "t1", 98, 25)
	rt.releaseAttachHold()
	a.runtimes["t1"] = rt

	_, _ = rt.vt.Write([]byte("\x1b_Ga=T,f=24,s=1,v=1;AAAA\x1b\\"))
	a.comp.renderFrame()

	// Intermediate WindowSizeEvent frame (resizeArmed=true) must NOT stall settle re-placement.
	a.input.handleEvent(uv.WindowSizeEvent{Width: 90, Height: 28})
	a.comp.renderFrame()

	// Settle frame (!resizeArmed): must emit BOTH a=t rehydration AND a=p placement!
	out.Reset()
	a.timers.resizeArmed = false
	a.comp.renderFrame()
	settled := out.String()
	if !strings.Contains(settled, "a=t") || !strings.Contains(settled, "a=p") {
		t.Fatalf("N1: settle frame after resize must emit both a=t rehydration and a=p placement, got %q", settled)
	}
}

func TestOvernightR2N2PreAttachEchoAndStaleMultiStepResize(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = 100, 30
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")

	// attachTerminal records desiredPaneSize synchronously before spawnBG calls Attach.
	wantC, wantR := a.desiredPaneSize("t1")
	a.attachTerminal("t1", false)
	rt := a.runtimes["t1"]
	if rt == nil {
		t.Fatal("expected runtime created by attachTerminal")
	}
	st := &stubResizeStream{}
	rt.setStream(st)

	// Initial core 'size' event matching AttachRequest arrives before Attach post runs -> own echo!
	rt.syncRemoteSize(safeUint16(wantC), safeUint16(wantR))
	if rt.ownedByOther || a.sync.remoteSizeYielded {
		t.Fatalf("N2: initial Attach size echo must NOT mark ownedByOther/remoteSizeYielded: owned=%v yielded=%v", rt.ownedByOther, a.sync.remoteSizeYielded)
	}

	// Multi-step resizes 93 -> 84 -> 63; stale echo 93 arrives after 63 -> ignored completely!
	for _, w := range []int{95, 86, 65} {
		a.comp.width = w
		a.syncPaneSizes()
	}
	rt.syncRemoteSize(93, safeUint16(wantR))
	if w, _ := rt.vt.Size(); w != 63 || rt.ownedByOther || a.sync.remoteSizeYielded {
		t.Fatalf("N2: stale own echo 93 must be ignored: w=%d owned=%v yielded=%v", w, rt.ownedByOther, a.sync.remoteSizeYielded)
	}
}

func TestOvernightR2M1M2M3M4FoldedHerdWheelStepAndContrast(t *testing.T) {
	a := seedGroupedHerdApp(t)

	// M2: prefix+a with active terminal t4 inside folded TERMINALS lands on TERMINALS header (not row 0).
	a.session.CreateTabWithID("", "sp1", "tb3", "3", "t4")
	a.session.SelectTab("", "sp1", "tb3")
	a.panels.herdGroupCollapsed[groupKeyTerminals] = true
	a.panels.actionTogglePanel(panelHerd)
	if a.panels.herdCursorKey != herdGroupKey(groupKeyTerminals) {
		t.Fatalf("M2: prefix+a with active terminal in folded TERMINALS expected %q, got %q", herdGroupKey(groupKeyTerminals), a.panels.herdCursorKey)
	}

	// M1: pressing '*' on unpinned t4 while PINNED is collapsed lands cursor on PINNED header.
	a.panels.herdGroupCollapsed[groupKeyTerminals] = false
	a.panels.herdGroupCollapsed[groupKeyPinned] = true
	a.panels.herdCursorKey = "t4"
	a.input.handleKeyPress(uv.KeyPressEvent(uv.Key{Code: '*', Text: "*"}))
	if a.panels.herdCursorKey != herdGroupKey(groupKeyPinned) {
		t.Fatalf("M1: pinning with collapsed PINNED expected cursor on %q, got %q", herdGroupKey(groupKeyPinned), a.panels.herdCursorKey)
	}

	// M3: 1-row and 2-row list boxes clamp wheel step to 1; >=4 rows scrolls by 3.
	if got := wheelScrollDelta(-3, 1); got != -1 {
		t.Fatalf("M3: wheelScrollDelta(-3, 1) = %d, want -1", got)
	}
	if got := wheelScrollDelta(-3, 2); got != -1 {
		t.Fatalf("M3: wheelScrollDelta(-3, 2) = %d, want -1", got)
	}
	if got := wheelScrollDelta(-3, 6); got != -3 {
		t.Fatalf("M3: wheelScrollDelta(-3, 6) = %d, want -3", got)
	}

	// M4: FocusOnCursor, CursorMuted, and ActiveMuted satisfy >= 3.0 contrast on light & dark palettes.
	pals := []ship.Palette{
		normalizePalette(&ship.Palette{
			Name:  "catppuccin_latte",
			Bg:    color.RGBA{R: 0xef, G: 0xf1, B: 0xf5, A: 255},
			Text:  color.RGBA{R: 0x4c, G: 0x4f, B: 0x69, A: 255},
			Focus: color.RGBA{R: 0xfe, G: 0x64, B: 0x0b, A: 255},
		}),
		normalizePalette(&ship.Palette{Name: "dark", Bg: color.RGBA{R: 0x1e, G: 0x1e, B: 0x2e, A: 255}}),
	}
	for _, pal := range pals {
		th := deriveTheme(&pal)
		if r := contrastRatio(th.FocusOnCursor, th.CursorRowBg); r < 3.0 {
			t.Fatalf("M4: %s FocusOnCursor contrast %.2f < 3.0", pal.Name, r)
		}
		if r := contrastRatio(th.CursorMuted, th.CursorRowBg); r < 3.0 {
			t.Fatalf("M4: %s CursorMuted contrast %.2f < 3.0", pal.Name, r)
		}
		if r := contrastRatio(th.ActiveMuted, th.ActiveRowBg); r < 3.0 {
			t.Fatalf("M4: %s ActiveMuted contrast %.2f < 3.0", pal.Name, r)
		}
	}
}

func TestOvernightR3R1ConsumeOldSentResizesAndR2ResizeBeforeFocus(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = 89, 24
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	rt := newPaneRuntime(a, "t1", 87, 18)
	st := &stubResizeStream{}
	rt.setStream(st)
	a.runtimes["t1"] = rt

	// R1: drag 87 -> 83 -> 79, receive own echo 79 (pruning 87 & 83), then foreign 83 yields!
	_, wantR := a.desiredPaneSize("t1")
	for _, w := range []int{89, 85, 81} {
		a.comp.width = w
		a.syncPaneSizes()
	}
	rt.syncRemoteSize(79, safeUint16(wantR))
	if rt.ownedByOther || a.sync.remoteSizeYielded {
		t.Fatal("own echo 79 must not yield")
	}
	rt.syncRemoteSize(83, safeUint16(wantR))
	if w, _ := rt.vt.Size(); w != 83 || !rt.ownedByOther || !a.sync.remoteSizeYielded {
		t.Fatalf("R1: foreign 83 after 79 echo must yield & resize to 83: w=%d owned=%v yielded=%v", w, rt.ownedByOther, a.sync.remoteSizeYielded)
	}

	// R2: handleFocusChange(true) must call Stream.Resize BEFORE Stream.Focus(true).
	a.input.handleEvent(uv.BlurEvent{})
	a.comp.width = 75
	st.mu.Lock()
	st.ops = nil
	st.mu.Unlock()
	a.input.handleFocusChange(true)
	ops := st.opsSnapshot()
	if len(ops) < 2 || ops[0] != "resize" || ops[1] != "focus:true" {
		t.Fatalf("R2: handleFocusChange(true) must send resize before focus:true, got %v", ops)
	}

	// Oscillating slow-link drag A, B, A, B with delayed FIFO events matches oldest-first without false yield.
	for _, w := range []int{92, 82, 92, 82} {
		a.comp.width = w
		a.syncPaneSizes()
	}
	for _, echoC := range []uint16{90, 80, 90, 80} {
		rt.syncRemoteSize(echoC, safeUint16(wantR))
	}
	if w, _ := rt.vt.Size(); w != 80 || rt.ownedByOther || a.sync.remoteSizeYielded {
		t.Fatalf("oscillating A,B,A,B echoes must settle at 80 without yielding: w=%d owned=%v yielded=%v", w, rt.ownedByOther, a.sync.remoteSizeYielded)
	}
}

func assertBoxContentPadding(t *testing.T, label string, buf *uv.ScreenBuffer, box uv.Rectangle, railBg color.Color) {
	t.Helper()
	for x := box.Min.X + 1; x < box.Max.X-1; x++ {
		for _, padY := range []int{box.Min.Y + 2, box.Max.Y - 2} {
			c := buf.CellAt(x, padY)
			if c == nil || strings.TrimSpace(c.Content) != "" || !sameColor(c.Style.Bg, railBg) {
				t.Fatalf("%s vertical pad (%d,%d) expected blank RailBg, got %+v", label, x, padY, c)
			}
		}
	}
	for y := box.Min.Y + 3; y < box.Max.Y-2; y++ {
		for _, padX := range []int{box.Min.X + 1, box.Max.X - 2} {
			c := buf.CellAt(padX, y)
			if c == nil || strings.TrimSpace(c.Content) != "" || !sameColor(c.Style.Bg, railBg) {
				t.Fatalf("%s horizontal pad (%d,%d) expected blank RailBg, got %+v", label, padX, y, c)
			}
		}
	}
}

func TestOvernightSidebarDrawerPaddingIconAlignAndCollapsedActiveGroup(t *testing.T) {
	a := seedGroupedHerdApp(t)
	a.session.SelectTab("", "sp1", "tb1")
	a.comp.width, a.comp.height = 130, 34
	a.panels.drawerOpen = true
	a.panels.drawer.loaded = true
	a.panels.drawer.files = []drawerFileEntry{{relPath: "tui", name: "tui", isDir: true}, {relPath: "go.mod", name: "go.mod"}}
	a.panels.drawer.changes = []drawerChangeEntry{{code: "M", path: "tui/herd.go"}}

	layout := a.currentBentoLayout()
	buf := uv.NewScreenBuffer(130, 34)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	a.panels.drawer.drawDrawer(&buf, layout.drawer, layout.drawerGap, &a.input.hitmap)

	spBox, herdBox := allocateSidebarBoxes(layout.side, 1, false, false)
	filesBox, changesBox := allocateDrawerBoxes(layout.drawer, false, false)
	assertBoxContentPadding(t, "SPACES", &buf, spBox, a.theme.RailBg)
	assertBoxContentPadding(t, "HERD", &buf, herdBox, a.theme.RailBg)
	assertBoxContentPadding(t, "FILES", &buf, filesBox, a.theme.RailBg)
	assertBoxContentPadding(t, "CHANGES", &buf, changesBox, a.theme.RailBg)

	// Zero left '▎' border highlighters across SPACES, HERD, FILES, and CHANGES (both active and focused cursor rows).
	a.panels.focus = panelHerd
	a.panels.herdCursorKey = "t2"
	buf = uv.NewScreenBuffer(130, 34)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf, layout.side, layout.sideGap, &a.input.hitmap)
	a.panels.drawer.drawDrawer(&buf, layout.drawer, layout.drawerGap, &a.input.hitmap)
	if strings.Contains(dumpBuf(&buf), "▎") {
		t.Fatalf("expected zero left '▎' border highlighters in sidebars/drawer:\n%s", dumpBuf(&buf))
	}
	spLead := buf.CellAt(spBox.Min.X+2, spBox.Min.Y+3)
	herdLead := buf.CellAt(herdBox.Min.X+2, herdBox.Min.Y+4)
	if !sameColor(spLead.Style.Bg, a.theme.ActiveRowBg) || !sameColor(herdLead.Style.Bg, a.theme.ActiveRowBg) {
		t.Fatalf("active workspace/pane must keep ActiveRowBg fill: sp=%+v herd=%+v", spLead, herdLead)
	}
	if strings.Contains(lineText(&buf, herdBox.Min.Y+3)[:herdBox.Max.X], "─") {
		t.Fatalf("HERD section header must not draw horizontal leader rule: %q", lineText(&buf, herdBox.Min.Y+3)[:herdBox.Max.X])
	}

	// HERD item status icon aligns vertically with group category icon at box.Min.X+5 (x+3).
	grpIcon := buf.CellAt(herdBox.Min.X+5, herdBox.Min.Y+3)
	itemStatus := buf.CellAt(herdBox.Min.X+5, herdBox.Min.Y+4)
	if grpIcon.Content != "★" || itemStatus.Content != "○" {
		t.Fatalf("expected item status icon '○' aligned under group icon '★' at col %d: got grp=%q item=%q",
			herdBox.Min.X+5, grpIcon.Content, itemStatus.Content)
	}

	// Collapsing PINNED (which contains active pane t1) highlights the PINNED section row with ActiveRowBg.
	a.panels.herdGroupCollapsed[groupKeyPinned] = true
	a.panels.herdGroupCollapsed[groupKeyTerminals] = true
	buf2 := uv.NewScreenBuffer(130, 34)
	a.input.hitmap.Reset()
	a.panels.drawSidebar(&buf2, layout.side, layout.sideGap, &a.input.hitmap)
	pinnedHdr := buf2.CellAt(herdBox.Min.X+2, herdBox.Min.Y+3)
	if pinnedHdr.Content == "▎" || !sameColor(pinnedHdr.Style.Bg, a.theme.ActiveRowBg) {
		t.Fatalf("collapsed section with active pane must use ActiveRowBg without '▎': %+v", pinnedHdr)
	}

	// U1: even when Accent == Focus (e.g. lumon), CursorRowBg and ActiveRowBg stay >= 18 RGB apart.
	lumon := a.pal
	lumon.Accent = lumon.Focus
	th := deriveTheme(&lumon)
	if d := rgbDistance(th.ActiveRowBg, th.CursorRowBg); d < 18 {
		t.Fatalf("U1: expected ActiveRowBg/CursorRowBg RGB distance >= 18 when Accent==Focus, got %.1f", d)
	}

	// U2: compact windows (< 20 rows) drop top/bottom vertical padding so HERD shows >= 4 rows at height 16.
	a.comp.height = 16
	compactLayout := a.currentBentoLayout()
	_, compactHerd := allocateSidebarBoxes(compactLayout.side, 1, false, false)
	_, _, _, compactVis := panelContentRect(compactHerd, a.comp.height < 20)
	if compactVis < 4 {
		t.Fatalf("U2: expected >= 4 visible HERD rows in 16-row compact window, got %d (box=%v)", compactVis, compactHerd)
	}
}

type stubAttachClient struct {
	ship.CoreClient
	reqs chan ship.AttachRequest
}

func (c *stubAttachClient) Attach(_ context.Context, req ship.AttachRequest) (ship.Stream, error) {
	c.reqs <- req
	return nil, &ship.Error{Kind: ship.ErrRefused, Message: "test stop"}
}

func TestOvernightS1UnfocusedYieldedAttachPreservesForeignTerminalSize(t *testing.T) {
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	a := newTestAppInternal(t, cfg)
	initTestBG(t, &a.loop)
	client := &stubAttachClient{reqs: make(chan ship.AttachRequest, 1)}
	a.sync.client = client
	a.comp.width, a.comp.height = 44, 18 // local tile ~42x12, deliberately smaller than foreign 80x24
	a.comp.outerFocused = false
	a.sync.remoteSizeYielded = true
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Cols: 80, Rows: 24},
		{Address: "t2", State: "live", Cwd: "/tmp", Cols: 80, Rows: 24},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")

	a.attachTerminal("t2", false)
	select {
	case req := <-client.reqs:
		if req.Cols != 80 || req.Rows != 24 {
			t.Fatalf("S1: unfocused yielded viewer must attach newly spawned pane at its existing 80x24 size, got %dx%d", req.Cols, req.Rows)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("S1: timed out waiting for Attach call")
	}
	rt := a.runtimes["t2"]
	if rt == nil || !rt.ownedByOther {
		t.Fatalf("S1: unfocused yielded attach must keep rt.ownedByOther=true (rt=%v)", rt)
	}

	// Nested split initial spawn size must match the target pane's half-height, not full paneArea height.
	a.comp.width, a.comp.height = 132, 44
	a.session.CreateSpaceWithIDs("", "sp2", "nested", "/tmp", "tb2", "1", "t1")
	_, _ = a.session.SplitFocused(ship.NodeColumn, "t2")
	curC, curR := a.desiredPaneSize("t2")
	spawnC, spawnR := a.sync.initialSpawnSize(&spawnTarget{kind: spawnSplitRow})
	if spawnR != curR || spawnC >= curC {
		t.Fatalf("nested spawnSplitRow must keep target pane rows (%d) and split cols (<%d), got %dx%d", curR, curC, spawnC, spawnR)
	}
}
