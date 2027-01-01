package tui

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type boardGateMockClient struct {
	modalOpsMockClient
	mu    sync.Mutex
	calls map[string]chan error
	reqs  []boardLabelReq
}

func (c *boardGateMockClient) SetLabels(_ context.Context, terminal string, labels map[string]string) (ship.Terminal, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, boardLabelReq{addr: terminal, labels: maps.Clone(labels)})
	val := labels[ship.LabelPinned]
	var ch chan error
	if c.calls != nil {
		ch = c.calls[val]
	}
	c.mu.Unlock()
	if ch != nil {
		if err := <-ch; err != nil {
			return ship.Terminal{}, err
		}
	}
	return ship.Terminal{Address: terminal, State: "live", Labels: maps.Clone(labels)}, nil
}

func pressAndDraw(a *App, ev uv.KeyPressEvent) {
	a.input.handleKeyPress(ev)
	a.comp.renderFrame()
}

func TestBoardR2EmptyColumnNavPrefixToggleAndHeaderSingular(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 36)
	ms := uint64(3000)
	nBlk, nDn, nIdl := "BlkOnly", "DoneOnly", "IdleOnly"
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_b", Name: &nBlk, State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked, Message: "waiting"}, StatusMs: &ms},
		{Address: "t_d", Name: &nDn, State: "live", Argv: []string{"claude"}, Turn: 1, Status: &ship.Status{State: triageDone, Message: "secret done"}, StatusMs: &ms},
		{Address: "vps/t_i", Name: &nIdl, State: "live", Argv: []string{"agy"}, Status: &ship.Status{State: "idle", Message: "secret idle"}, StatusMs: &ms},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/repo", "tb1", "api", "t_b")

	// Real prefix+i opens Board, real prefix+i closes Board.
	pressAndDraw(a, uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	pressAndDraw(a, uv.KeyPressEvent{Code: 'i', Text: "i"})
	if len(a.input.modals) != 1 || a.input.modals[0].modal.ID() != modalBoardID {
		t.Fatalf("real prefix+i did not open Board: %+v", a.input.modals)
	}
	bm := a.input.modals[0].modal.(*boardModal)
	assertEmptyColumnNav(t, a, bm)

	// Uncluttered 1-row rendering: name + pane ID (+ remote host for unmounted remote); no status/dot clutter.
	screen := dumpScreen(a.comp.scr)
	for _, want := range []string{"BlkOnly", "t_b", "DoneOnly", "t_d", "IdleOnly", "t_i ◦ vps"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("missing expected 1-row entry text %q:\n%s", want, screen)
		}
	}
	for _, absent := range []string{"waiting", "•", "secret done", "secret idle"} {
		if strings.Contains(screen, absent) {
			t.Fatalf("clutter %q leaked onto 1-row board:\n%s", absent, screen)
		}
	}
	// OSC 7501 status text is still searchable even on DONE.
	pressAndDraw(a, uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "secret done")
	a.comp.renderFrame()
	if bm.matchCount != 1 || bm.col != int(boardDone) {
		t.Fatalf("DONE status text not searchable: count=%d col=%d", bm.matchCount, bm.col)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEscape})

	// Real prefix+i closes Board cleanly.
	pressAndDraw(a, uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	pressAndDraw(a, uv.KeyPressEvent{Code: 'i', Text: "i"})
	if len(a.input.modals) != 0 {
		t.Fatalf("real prefix+i did not close Board: %d modals left", len(a.input.modals))
	}

	// Singular "1 agent" header check.
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t_one", State: "live", Argv: []string{"claude"}}})
	_, _ = a.dispatchAction("toggle_board", nil)
	a.comp.renderFrame()
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "1 agent ") || strings.Contains(txt, "1 agents") {
		t.Fatalf("header pluralization wrong for 1 agent:\n%s", txt)
	}
}

func assertEmptyColumnNav(t *testing.T, a *App, bm *boardModal) {
	t.Helper()
	pressAndDraw(a, uv.KeyPressEvent{Code: 'l', Text: "l"})
	if bm.col != int(boardWorking) || bm.selectedAddr != "" {
		t.Fatalf("l into empty WORKING snapped back: col=%d addr=%q", bm.col, bm.selectedAddr)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: 'l', Text: "l"})
	if bm.col != int(boardDone) || bm.selectedAddr != "t_d" {
		t.Fatalf("l past empty WORKING failed: col=%d addr=%q", bm.col, bm.selectedAddr)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: 'h', Text: "h"})
	if bm.col != int(boardWorking) {
		t.Fatalf("h back to empty WORKING snapped: col=%d", bm.col)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: 'h', Text: "h"})
	if bm.col != int(boardBlocked) || bm.selectedAddr != "t_b" {
		t.Fatalf("h back to BLOCKED failed: col=%d addr=%q", bm.col, bm.selectedAddr)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: '2', Text: "2"})
	if bm.col != int(boardWorking) {
		t.Fatalf("jump 2 to empty WORKING snapped: col=%d", bm.col)
	}
}

func waitFirstPost(t *testing.T, a *App, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.loop.drainPosts()
		if pred() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out waiting for async callback")
}

func TestBoardR2FastDoublePinRaceAndKeys(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	gc := &boardGateMockClient{}
	a.sync.client = gc
	a.comp.width, a.comp.height = 128, 36
	a.comp.scr.Resize(128, 36)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
	})
	_, _ = a.dispatchAction("toggle_board", nil)
	a.comp.renderFrame()

	// Case 1: First '*' accepted ("1"), second '*' refused ("") -> MUST keep "1"!
	ch1, ch2 := make(chan error, 1), make(chan error, 1)
	gc.mu.Lock()
	gc.calls = map[string]chan error{"1": ch1, "": ch2}
	gc.mu.Unlock()
	pressAndDraw(a, uv.KeyPressEvent{Code: '8', Mod: uv.ModShift, ShiftedCode: '*', Text: "*"})
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyKpMultiply})
	ch1 <- nil
	waitFirstPost(t, a, func() bool {
		tr := a.input.renameTracks["t1\x00"+ship.LabelPinned]
		return tr != nil && tr.lastAcceptedSeq == 1
	})
	ch2 <- errors.New("denied")
	waitBG(a)
	if cur, _ := a.session.Terminal("t1"); !cur.IsPinned() {
		t.Fatalf("1st accepted + 2nd refused did not keep 1st pin value: pinned=%v labels=%+v", cur.IsPinned(), cur.Labels)
	}

	// Case 2: Older failure arriving after newer success MUST NOT clobber newer toggle.
	ch3, ch4 := make(chan error, 1), make(chan error, 1)
	gc.mu.Lock()
	gc.calls = map[string]chan error{"": ch3, "1": ch4}
	gc.mu.Unlock()
	pressAndDraw(a, uv.KeyPressEvent{Code: '*', Text: "*"}) // optimistic ""
	pressAndDraw(a, uv.KeyPressEvent{Code: '*', Text: "*"}) // optimistic "1"
	ch4 <- nil
	waitFirstPost(t, a, func() bool {
		tr := a.input.renameTracks["t1\x00"+ship.LabelPinned]
		return tr != nil && tr.lastAcceptedSeq == tr.seq
	})
	ch3 <- errors.New("stale fail")
	waitBG(a)
	if cur, _ := a.session.Terminal("t1"); !cur.IsPinned() {
		t.Fatalf("older failure clobbered newer pin: pinned=%v labels=%+v", cur.IsPinned(), cur.Labels)
	}
}

func TestBoardR2MobileNavSearchLockSeenAndDragWheel(t *testing.T) {
	a, _ := seedBoardTestApp(t, 60, 24)
	_, _ = a.dispatchAction("toggle_board", nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// Real j/k/h/l/1-4 with renderFrame after every key.
	pressAndDraw(a, uv.KeyPressEvent{Code: '3', Text: "3"})
	if !bm.expanded[boardDone] || bm.selectedHeader != int(boardDone) {
		t.Fatalf("mobile 3 did not expand & anchor DONE header: exp=%v hdr=%d", bm.expanded, bm.selectedHeader)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: 'j', Text: "j"})
	if bm.selectedAddr != "t_dn1" {
		t.Fatalf("mobile j into DONE did not select t_dn1: %q", bm.selectedAddr)
	}
	// 'u' moves t_dn1 to collapsed IDLE -> selectedAddr re-syncs off hidden card.
	pressAndDraw(a, uv.KeyPressEvent{Code: 'u', Text: "u"})
	waitBG(a)
	a.comp.renderFrame()
	if bm.selectedAddr == "t_dn1" && !bm.expanded[boardIdle] {
		t.Fatalf("mobile 'u' left selectedAddr pointing at hidden card t_dn1: cur=%d hdr=%d", bm.accCursor, bm.selectedHeader)
	}
	// h jumps to header and collapses DONE by keyboard.
	pressAndDraw(a, uv.KeyPressEvent{Code: '3', Text: "3"})
	pressAndDraw(a, uv.KeyPressEvent{Code: 'h', Text: "h"})
	if bm.expanded[boardDone] {
		t.Fatal("mobile h on DONE header did not collapse DONE")
	}

	// Mobile wheel down/up & drag-to-scroll stay safe and update cursor/scroll.
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: 10, Y: 6, Button: uv.MouseWheelDown})
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: 10, Y: 8, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: 10, Y: 4, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 10, Y: 4, Button: uv.MouseLeft})
	a.comp.renderFrame()

	// Mobile search lands on first matching card; Enter locks & 2nd Enter opens it.
	pressAndDraw(a, uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "IdleAgent")
	a.comp.renderFrame()
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEnter})
	if bm.filtering || bm.selectedAddr != "vps/t_idl" {
		t.Fatalf("mobile search Enter lock did not land on card vps/t_idl: filt=%v addr=%q hdr=%d", bm.filtering, bm.selectedAddr, bm.selectedHeader)
	}
	// Metadata unmounted remote host & addr rendered on mobile card line 2.
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "◦ vps") || !strings.Contains(txt, "t_idl") {
		t.Fatalf("mobile card missing remote host/addr metadata:\n%s", txt)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(a.input.modals) != 0 || a.panels.focus != panelNone {
		t.Fatalf("2nd Enter on locked mobile match did not open & close Board: modals=%d focus=%v", len(a.input.modals), a.panels.focus)
	}
}

func TestBoardR2TabletShortHeightsClickWheelDragAndFilterAllDone(t *testing.T) {
	a, _ := seedBoardTestApp(t, 90, 16)
	_, _ = a.dispatchAction("toggle_board", nil)
	bm := a.input.modals[0].modal.(*boardModal)
	for _, sz := range []struct{ w, h int }{{90, 16}, {80, 10}, {109, 12}} {
		a.comp.width, a.comp.height = sz.w, sz.h
		a.comp.scr.Resize(sz.w, sz.h)
		a.comp.renderFrame()
		full := uv.Rect(0, 0, sz.w, sz.h)
		inner := modalInnerRect(full, bm.Bounds(full))
		if gap := drawnRowSlice(a, inner.Max.Y-2, inner.Min.X, inner.Max.X); strings.TrimSpace(gap) != "" {
			t.Fatalf("%dx%d tablet Board leaked into bottom spacer row: %q", sz.w, sz.h, gap)
		}
		if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "BuildAgent") && !strings.Contains(txt, "AuthAgent") {
			t.Fatalf("%dx%d tablet Board drew zero cards:\n%s", sz.w, sz.h, txt)
		}
	}

	// Shift+U respects active filter scope (does NOT mark filtered-out DONE agents seen).
	a.comp.width, a.comp.height = 128, 36
	a.comp.scr.Resize(128, 36)
	pressAndDraw(a, uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "DoneOne")
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEnter})
	pressAndDraw(a, uv.KeyPressEvent{Code: 'U', Mod: uv.ModShift, Text: "U"})
	waitBG(a)
	d1, _ := a.session.Terminal("t_dn1")
	d2, _ := a.session.Terminal("t_dn2")
	if d1.HasUnseenDone() || !d2.HasUnseenDone() {
		t.Fatalf("filtered Shift+U scope wrong: d1Unseen=%v d2Unseen=%v", d1.HasUnseenDone(), d2.HasUnseenDone())
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEscape})

	// Desktop wheel + card click (skip workspace subheader at box.Min.Y+6; card 0 sits at box.Min.Y+7).
	a.comp.renderFrame()
	box := bm.Bounds(uv.Rect(0, 0, 128, 36))
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: box.Min.X + 4, Y: box.Min.Y + 7, Button: uv.MouseWheelDown})
	a.comp.renderFrame()
	if bm.row[boardBlocked] != 1 {
		t.Fatalf("Desktop wheel down did not move row: %d", bm.row[boardBlocked])
	}
	// Clicking workspace subheader is a no-op; clicking card 0 closes Board.
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 6, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 6, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 {
		t.Fatal("Desktop workspace subheader click should be a no-op")
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 7, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 7, Button: uv.MouseLeft})
	if len(a.input.modals) != 0 {
		t.Fatal("Desktop card click did not close Board")
	}
}

func TestBoardR2ContrastStrongAll13Themes(t *testing.T) {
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
	_, _ = a.dispatchAction("toggle_board", nil)
	bm := a.input.modals[0].modal.(*boardModal)
	bm.filtering = true
	for i := range palettes {
		pal := palettes[i]
		a.pal = pal
		a.theme = deriveTheme(&pal)
		a.comp.renderFrame()
		assertBoardTheme45(t, a, bm, pal.Name)
	}
}

func assertBoardTheme45(t *testing.T, a *App, bm *boardModal, name string) {
	t.Helper()
	inner := modalInnerRect(uv.Rect(0, 0, 128, 36), bm.Bounds(uv.Rect(0, 0, 128, 36)))
	// Active column header row (inner.Min.Y+4: blank +1, search bar +2, blank +3) title "BLOCKED" >= 4.5.
	hdrRow := inner.Min.Y + 4
	line := drawnRowSlice(a, hdrRow, inner.Min.X, inner.Max.X)
	bx := findColInRow(line, "BLOCKED")
	if bx < 0 {
		t.Fatalf("theme %s missing BLOCKED header: %q", name, line)
	}
	for x := inner.Min.X + bx; x < inner.Min.X+bx+7; x++ {
		c := a.comp.scr.CellAt(x, hdrRow)
		if r := contrastRatio(c.Style.Fg, c.Style.Bg); r < 4.5 {
			t.Fatalf("theme %s active col title %q contrast %.2f < 4.5", name, c.Content, r)
		}
	}
	// Active SEARCH badge >= 4.5.
	barY := inner.Max.Y - 1
	sLine := drawnRowSlice(a, barY, inner.Min.X, inner.Max.X)
	sx := findColInRow(sLine, "SEARCH")
	if sx < 0 {
		t.Fatalf("theme %s missing SEARCH pill: %q", name, sLine)
	}
	for x := inner.Min.X + sx; x < inner.Min.X+sx+6; x++ {
		c := a.comp.scr.CellAt(x, barY)
		if r := contrastRatio(c.Style.Fg, c.Style.Bg); r < 4.5 {
			t.Fatalf("theme %s SEARCH pill %q contrast %.2f < 4.5", name, c.Content, r)
		}
	}
}
