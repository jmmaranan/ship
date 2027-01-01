package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type boardMockClient struct {
	modalOpsMockClient
	mu        sync.Mutex
	labelReqs []boardLabelReq
	labelErr  error
}

type boardLabelReq struct {
	addr   string
	labels map[string]string
}

func (c *boardMockClient) SetLabels(_ context.Context, terminal string, labels map[string]string) (ship.Terminal, error) {
	c.mu.Lock()
	c.labelReqs = append(c.labelReqs, boardLabelReq{addr: terminal, labels: maps.Clone(labels)})
	err := c.labelErr
	c.mu.Unlock()
	if err != nil {
		return ship.Terminal{}, err
	}
	return ship.Terminal{Address: terminal, State: "live", Labels: maps.Clone(labels)}, nil
}

func (c *boardMockClient) reqs() []boardLabelReq {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]boardLabelReq, len(c.labelReqs))
	copy(out, c.labelReqs)
	return out
}

func seedBoardTestApp(t *testing.T, w, h int) (*App, *boardMockClient) {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	mc := &boardMockClient{}
	a.sync.client = mc
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	a.cfg.Keybinds = append(a.cfg.Keybinds, ship.Keybind{Key: "prefix+i", Action: "toggle_board"})
	a.input.keymap = compileKeymap(a.cfg.PrefixKey, a.cfg.Keybinds)
	a.opts.ValidActions = func() []string { return []string{"toggle_board", actCloseTab, actSplitRight} }

	ms := uint64(1000)
	msNew := uint64(5000)
	msOld := uint64(2000)
	nBlocked := "AuthAgent"
	nError := "BuildAgent"
	nWork := "WorkerAgent"
	nWorkPin := "PinnedWorker"
	nDone1 := "DoneOne"
	nDone2 := "DoneTwo"
	nIdle := "IdleAgent"
	nShell := "PlainBash"
	a.session.ApplyMachines([]ship.Machine{{Name: "vps", Target: "ssh://vps", State: machineStateConn}})
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_blk", Name: &nBlocked, State: "live", Cwd: "/repo", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked, Title: "Need approval", Message: "Allow tool"}, StatusMs: &msOld, CreatedMs: ms},
		{Address: "t_err", Name: &nError, State: "live", Cwd: "/repo", Argv: []string{"codex"}, Status: &ship.Status{State: triageError, Message: "Compile failed"}, StatusMs: &msNew, CreatedMs: ms},
		{Address: "t_wrk", Name: &nWork, State: "live", Cwd: "/repo", Argv: []string{"agy"}, Status: &ship.Status{State: triageWorking, Message: "Editing files"}, StatusMs: &msNew, CreatedMs: ms},
		{Address: "t_wpn", Name: &nWorkPin, State: "live", Cwd: "/repo", Argv: []string{"claude"}, Labels: map[string]string{ship.LabelPinned: "1"}, Status: &ship.Status{State: triageWorking}, StatusMs: &msOld, CreatedMs: ms},
		{Address: "t_dn1", Name: &nDone1, State: "live", Cwd: "/repo", Argv: []string{"claude"}, Turn: 3, Status: &ship.Status{State: triageDone, Message: "All tests pass"}, StatusMs: &msNew, CreatedMs: ms},
		{Address: "t_dn2", Name: &nDone2, State: "live", Cwd: "/repo", Argv: []string{"agy"}, Turn: 0, Status: &ship.Status{State: triageDone, Message: "Finished draft"}, StatusMs: &msOld, CreatedMs: ms},
		{Address: "vps/t_idl", Name: &nIdle, State: "live", Cwd: "/srv", Argv: []string{"claude"}, Turn: 2, Labels: map[string]string{ship.LabelSeen: "2"}, Status: &ship.Status{State: triageDone}, StatusMs: &msOld, CreatedMs: ms},
		{Address: "t_shl", Name: &nShell, State: "live", Cwd: "/repo", Argv: []string{"/bin/bash"}, CreatedMs: msNew},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/repo", "tb1", "api", "t_blk")
	return a, mc
}

func TestBoardAgentsOnlyBucketsSortingAndEntryPoints(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 36)
	a.comp.renderFrame()

	// Entry 1: prefix+i toggles open/closed.
	if _, err := a.dispatchAction("toggle_board", nil); err != nil {
		t.Fatalf("toggle_board open: %v", err)
	}
	bm, ok := a.input.modals[0].modal.(*boardModal)
	if !ok || bm.ID() != modalBoardID {
		t.Fatalf("expected boardModal, got %+v", a.input.modals)
	}
	assertBoardBuckets(t, bm)
	if _, err := a.dispatchAction("toggle_board", nil); err != nil {
		t.Fatalf("toggle_board close: %v", err)
	}
	if len(a.input.modals) != 0 {
		t.Fatalf("2nd toggle_board did not close modal: %d", len(a.input.modals))
	}

	// Entry 2: Search tab exposes toggle_board and launches Board.
	_, _ = a.dispatchAction("command_palette", nil)
	typeKeys(a, "toggle_board")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(a.input.modals) != 1 || a.input.modals[0].modal.ID() != modalBoardID {
		t.Fatalf("Search tab toggle_board did not open boardModal: %+v", a.input.modals)
	}
	a.input.popModalNow(modalBoardID)

	// Entry 3: HERD AGENTS (N) label click opens Board; chevron click collapses group.
	assertHerdAgentsSplitClick(t, a)
}

func assertBoardBuckets(t *testing.T, bm *boardModal) {
	t.Helper()
	if bm.totalAgents != 7 {
		t.Fatalf("totalAgents=%d, want 7 (shells excluded, pinned included)", bm.totalAgents)
	}
	if len(bm.buckets[boardBlocked]) != 2 || bm.buckets[boardBlocked][0].addr != "t_blk" || bm.buckets[boardBlocked][1].addr != "t_err" {
		t.Fatalf("BLOCKED bucket wrong (active workspace first, unmounted last): %+v", bm.buckets[boardBlocked])
	}
	if len(bm.buckets[boardWorking]) != 2 || bm.buckets[boardWorking][0].addr != "t_wpn" || bm.buckets[boardWorking][1].addr != "t_wrk" {
		t.Fatalf("WORKING bucket wrong (pinned must sort first): %+v", bm.buckets[boardWorking])
	}
	if len(bm.buckets[boardDone]) != 2 || bm.buckets[boardDone][0].addr != "t_dn1" || bm.buckets[boardDone][1].addr != "t_dn2" {
		t.Fatalf("DONE bucket wrong: %+v", bm.buckets[boardDone])
	}
	if len(bm.buckets[boardIdle]) != 1 || bm.buckets[boardIdle][0].addr != "vps/t_idl" {
		t.Fatalf("IDLE bucket wrong: %+v", bm.buckets[boardIdle])
	}
}

func assertHerdAgentsSplitClick(t *testing.T, a *App) {
	t.Helper()
	a.cfg.SidebarVisible = true
	a.panels.herdFolded = false
	a.panels.herdGroupCollapsed[groupKeyAgents] = false
	a.comp.renderFrame()
	layout := a.currentBentoLayout()
	ax, ay := -1, -1
	for y := layout.side.Min.Y; y < layout.side.Max.Y; y++ {
		line := drawnRowSlice(a, y, layout.side.Min.X, layout.side.Max.X)
		if idx := strings.Index(line, "AGENTS"); idx >= 0 {
			ax = layout.side.Min.X + idx
			ay = y
			break
		}
	}
	if ay < 0 {
		t.Fatal("HERD AGENTS header row not found")
	}
	// Clicking chevron region [d.x .. d.x+3) collapses AGENTS without opening Board.
	chevX := layout.side.Min.X + 2
	a.input.handleMouseClick(uv.MouseClickEvent{X: chevX, Y: ay, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: chevX, Y: ay, Button: uv.MouseLeft})
	if !a.panels.herdGroupCollapsed[groupKeyAgents] || len(a.input.modals) != 0 {
		t.Fatalf("chevron click: collapsed=%v modals=%d", a.panels.herdGroupCollapsed[groupKeyAgents], len(a.input.modals))
	}
	// Clicking AGENTS label opens Board directly WITHOUT collapsing AGENTS group.
	a.input.handleMouseClick(uv.MouseClickEvent{X: ax + 1, Y: ay, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: ax + 1, Y: ay, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || a.input.modals[0].modal.ID() != modalBoardID {
		t.Fatalf("AGENTS label click did not open Board: modals=%d", len(a.input.modals))
	}
	if !a.panels.herdGroupCollapsed[groupKeyAgents] {
		t.Fatal("AGENTS label click unexpectedly toggled collapsed state back off")
	}
	a.input.popModalNow(modalBoardID)
	a.panels.herdGroupCollapsed[groupKeyAgents] = false
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: ax + 1, Y: ay, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: ax + 1, Y: ay, Button: uv.MouseLeft})
	if a.panels.herdGroupCollapsed[groupKeyAgents] || len(a.input.modals) != 1 {
		t.Fatal("AGENTS label click on expanded group collapsed it")
	}
}

func TestBoardResponsiveTiersNavAndSearch(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 36)
	if _, err := a.dispatchAction("toggle_board", nil); err != nil {
		t.Fatalf("toggle_board: %v", err)
	}
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// Desktop 4-col Kanban renders all 4 bucket headers on the same row.
	screen := dumpScreen(a.comp.scr)
	for _, hdr := range []string{"BLOCKED", "WORKING", "DONE", "IDLE"} {
		if !strings.Contains(screen, hdr) {
			t.Fatalf("Desktop Board missing %s header:\n%s", hdr, screen)
		}
	}
	// Bottom 1-row breathing spacer above status bar is blank.
	full := uv.Rect(0, 0, 128, 36)
	inner := modalInnerRect(full, bm.Bounds(full))
	if gap := drawnRowSlice(a, inner.Max.Y-2, inner.Min.X, inner.Max.X); strings.TrimSpace(gap) != "" {
		t.Fatalf("Desktop Board bottom spacer row not blank: %q", gap)
	}

	// Column nav + 1-4 jump + anchor across live refresh.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'l', Text: "l"})
	if bm.col != 1 {
		t.Fatalf("l moved col=%d, want 1", bm.col)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '3', Text: "3"})
	if bm.col != 2 || bm.selectedAddr != "t_dn1" {
		t.Fatalf("jump 3: col=%d addr=%q", bm.col, bm.selectedAddr)
	}
	// Live refresh promoting t_dn2 pinned keeps selection anchored on t_dn1.
	setSingleTerminalLabel(a.session, "t_dn2", ship.LabelPinned, "1", true)
	bm.refresh()
	if bm.selectedAddr != "t_dn1" || bm.row[boardDone] != 1 {
		t.Fatalf("selection drifted after refresh: addr=%q row=%d", bm.selectedAddr, bm.row[boardDone])
	}

	// Strict plain '/' rejects Ctrl+/ and '?'.
	assertBoardSearchAndTablet(t, a, bm, inner)
}

func assertBoardSearchAndTablet(t *testing.T, a *App, bm *boardModal, inner uv.Rectangle) {
	t.Helper()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Mod: uv.ModCtrl})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '?', Text: "?"})
	if bm.filtering {
		t.Fatal("non-plain slash entered Board filtering")
	}

	// Live multi-token '/' search auto-jumps to matching column (vps idle -> col 3).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "vps idle")
	a.comp.renderFrame()
	if bm.col != int(boardIdle) || bm.matchCount != 1 {
		t.Fatalf("filter 'vps idle': col=%d matches=%d, want (3, 1)", bm.col, bm.matchCount)
	}
	if bar := drawnRowSlice(a, inner.Max.Y-1, inner.Min.X, inner.Max.X); !strings.Contains(bar, " SEARCH ") {
		t.Fatalf("missing SEARCH badge: %q", bar)
	}
	// Enter locks -> FILTERED badge.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.comp.renderFrame()
	if bm.filtering || bm.filter.text != "vps idle" {
		t.Fatalf("Enter did not lock filter: filtering=%v text=%q", bm.filtering, bm.filter.text)
	}
	if bar := drawnRowSlice(a, inner.Max.Y-1, inner.Min.X, inner.Max.X); !strings.Contains(bar, " FILTERED ") {
		t.Fatalf("missing FILTERED badge: %q", bar)
	}
	// 1st Esc clears filter keeping Board open; plain q (with NumLock) closes.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if len(a.input.modals) != 1 || bm.filter.text != "" {
		t.Fatalf("1st Esc: modals=%d filter=%q", len(a.input.modals), bm.filter.text)
	}
	// Tablet 2x2 grid renders cleanly at 96x28.
	a.comp.width, a.comp.height = 96, 28
	a.comp.scr.Resize(96, 28)
	a.comp.renderFrame()
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "BLOCKED") || !strings.Contains(txt, "IDLE") {
		t.Fatalf("Tablet 2x2 Board missing quadrants:\n%s", txt)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'q', Mod: uv.ModNumLock})
	if len(a.input.modals) != 0 {
		t.Fatal("plain q (with NumLock) did not close Board")
	}
}

func TestBoardMobileAccordionTinyScreenAndDismiss(t *testing.T) {
	a, _ := seedBoardTestApp(t, 60, 24)
	if _, err := a.dispatchAction("toggle_board", nil); err != nil {
		t.Fatalf("toggle_board: %v", err)
	}
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// Default expanded: BLOCKED & WORKING expanded, DONE & IDLE collapsed.
	if !bm.expanded[boardBlocked] || !bm.expanded[boardWorking] || bm.expanded[boardDone] || bm.expanded[boardIdle] {
		t.Fatalf("unexpected default mobile accordion expand state: %+v", bm.expanded)
	}
	// Rounded bottom border above 2-row mobile bottom bar (y=21).
	if bot := drawnRowSlice(a, 21, 0, 60); !strings.HasPrefix(bot, "╰") || !strings.HasSuffix(bot, "╯") {
		t.Fatalf("mobile Board bottom border at y=21 missing: %q", bot)
	}
	// Jump 3 expands DONE and moves cursor to DONE header; Space collapses it.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '3', Text: "3"})
	if !bm.expanded[boardDone] {
		t.Fatal("jumping to 3 on mobile did not expand DONE")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeySpace})
	if bm.expanded[boardDone] {
		t.Fatal("Space on DONE header did not collapse DONE")
	}
	// While searching, matching collapsed DONE section auto-expands without mutating saved expanded.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "DoneOne")
	acc := bm.accordionRows()
	if len(acc) < 5 || bm.expanded[boardDone] {
		t.Fatalf("mobile search auto-expand: acc=%+v savedExpanded=%+v", acc, bm.expanded)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})

	// Tiny 40x5 viewport renders without panic.
	a.comp.width, a.comp.height = 40, 5
	a.comp.scr.Resize(40, 5)
	a.comp.renderFrame()

	// Mobile bottom bar tap dismisses Board cleanly.
	a.comp.width, a.comp.height = 60, 24
	a.comp.scr.Resize(60, 24)
	a.comp.renderFrame()
	fx := findColInRow(drawnRowSlice(a, 22, 0, 60), "FILES")
	a.input.handleMouseClick(uv.MouseClickEvent{X: fx + 1, Y: 22, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: fx + 1, Y: 22, Button: uv.MouseLeft})
	if len(a.input.modals) != 0 || a.panels.focus != panelFiles {
		t.Fatalf("mobile bar tap over Board: modals=%d focus=%v", len(a.input.modals), a.panels.focus)
	}
}

func TestBoardActionsSeenAllDonePinRollbackAndFocus(t *testing.T) {
	a, mc := seedBoardTestApp(t, 128, 36)
	if _, err := a.dispatchAction("toggle_board", nil); err != nil {
		t.Fatalf("toggle_board: %v", err)
	}
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// 'u' marks single DONE agent seen (t_dn1, turn=3) -> moves to IDLE without closing Board.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '3', Text: "3"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Text: "u"})
	waitBG(a)
	if len(a.input.modals) != 1 || len(bm.buckets[boardDone]) != 1 || len(bm.buckets[boardIdle]) != 2 {
		t.Fatalf("'u' mark seen failed: modals=%d done=%d idle=%d", len(a.input.modals), len(bm.buckets[boardDone]), len(bm.buckets[boardIdle]))
	}

	// Shift+U (CSI-u 'u'+ModShift) marks remaining DONE agent seen (t_dn2, turn=0).
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModShift, ShiftedCode: 'U', Text: "U"})
	waitBG(a)
	if len(bm.buckets[boardDone]) != 0 || len(bm.buckets[boardIdle]) != 3 {
		t.Fatalf("Shift+U mark all done seen failed: done=%d idle=%d", len(bm.buckets[boardDone]), len(bm.buckets[boardIdle]))
	}

	// '*' pin toggle error rolls back ONLY herdr.pinned without clobbering concurrent herdr.seen or herdr.title.
	mc.mu.Lock()
	mc.labelErr = errors.New("core down")
	mc.mu.Unlock()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '1', Text: "1"})
	setSingleTerminalLabel(a.session, "t_err", ship.LabelTitle, "CustomTitle", true)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '*', Text: "*"})
	waitBG(a)
	cur, _ := a.session.Terminal("t_err")
	if cur.IsPinned() || cur.Labels[ship.LabelTitle] != "CustomTitle" || !a.toast.isError {
		t.Fatalf("pin rollback broken: pinned=%v title=%q toast=%q", cur.IsPinned(), cur.Labels[ship.LabelTitle], a.toast.text)
	}

	// Enter focuses/mounts selected agent and closes Board.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(a.input.modals) != 0 || a.panels.focus != panelNone {
		t.Fatalf("Enter on card did not close Board & release panel focus: modals=%d focus=%v", len(a.input.modals), a.panels.focus)
	}
	if got := len(mc.reqs()); got < 3 {
		t.Fatalf("expected >= 3 SetLabels RPCs (seen + allDone + pin), got %d", got)
	}
}

func TestBoardContrastAll13ThemesAndBackdropDismiss(t *testing.T) {
	palettes := []ship.Palette{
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
	a, _ := seedBoardTestApp(t, 128, 36)
	if _, err := a.dispatchAction("toggle_board", nil); err != nil {
		t.Fatalf("toggle_board: %v", err)
	}
	bm := a.input.modals[0].modal.(*boardModal)
	for i := range palettes {
		pal := palettes[i]
		a.pal = pal
		a.theme = deriveTheme(&pal)
		a.comp.renderFrame()
		box := bm.Bounds(uv.Rect(0, 0, 128, 36))
		for y := box.Min.Y + 1; y < box.Max.Y-1; y++ {
			for x := box.Min.X + 1; x < box.Max.X-1; x++ {
				cell := a.comp.scr.CellAt(x, y)
				if cell == nil || cell.Content == "" || cell.Content == " " {
					continue
				}
				if r := contrastRatio(cell.Style.Fg, cell.Style.Bg); r < 3.0 {
					t.Fatalf("theme %s board cell (%d,%d) %q contrast %.2f < 3.0", pal.Name, x, y, cell.Content, r)
				}
			}
		}
	}
	// Backdrop click outside Bounds dismisses Board.
	a.input.handleMouseClick(uv.MouseClickEvent{X: 0, Y: 0, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 0, Y: 0, Button: uv.MouseLeft})
	if len(a.input.modals) != 0 {
		t.Fatal("backdrop click did not dismiss Board")
	}
}

func TestBoardPerColumnScrollAndIdentitySafeMouse(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 20)
	extra := make([]ship.Terminal, 0, 12)
	for i := range 12 {
		nm := fmt.Sprintf("Blk%02d", i)
		extra = append(extra, ship.Terminal{
			Address:   fmt.Sprintf("t_bx_%02d", i),
			Name:      &nm,
			State:     "live",
			Argv:      []string{"claude"},
			Status:    &ship.Status{State: triageBlocked},
			CreatedMs: uint64(100 + i),
		})
	}
	a.session.ApplyInitial(0, extra)
	if _, err := a.dispatchAction("toggle_board", nil); err != nil {
		t.Fatalf("toggle_board: %v", err)
	}
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()
	if bm.colVisible[boardBlocked] >= len(bm.buckets[boardBlocked]) {
		t.Fatalf("expected BLOCKED column overflow: vis=%d total=%d", bm.colVisible[boardBlocked], len(bm.buckets[boardBlocked]))
	}
	// PgDn / End / Home page within active column.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyPgDown})
	if bm.row[boardBlocked] == 0 {
		t.Fatal("PgDn did not move within BLOCKED column")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnd})
	if bm.row[boardBlocked] != len(bm.buckets[boardBlocked])-1 {
		t.Fatalf("End row=%d, want %d", bm.row[boardBlocked], len(bm.buckets[boardBlocked])-1)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyHome})
	if bm.row[boardBlocked] != 0 {
		t.Fatalf("Home row=%d, want 0", bm.row[boardBlocked])
	}
	// Release outside card rect does NOT focus or close.
	box := bm.Bounds(uv.Rect(0, 0, 128, 20))
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 6, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Max.X - 2, Y: box.Max.Y - 2, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 {
		t.Fatal("release outside card rect closed Board")
	}
}
