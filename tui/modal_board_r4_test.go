package tui

import (
	"errors"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestBoardR4UToggleSeenUnseenAndGuards(t *testing.T) {
	a, mc := seedBoardTestApp(t, 128, 36)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_done", Name: strPtr("DoneTurn"), State: "live", Argv: []string{"claude"}, Turn: 3, Status: &ship.Status{State: triageDone}},
		{Address: "t_d0", Name: strPtr("DoneZero"), State: "live", Argv: []string{"claude"}, Turn: 0, Labels: map[string]string{ship.LabelSeen: "0"}, Status: &ship.Status{State: triageDone}},
		{Address: "t_fresh", Name: strPtr("FreshIdle"), State: "live", Argv: []string{"claude"}, Turn: 0},
		{Address: "t_blk", Name: strPtr("BlkAgent"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t_wrk", Name: strPtr("WrkAgent"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}},
	})
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// BLOCKED / WORKING: toast, 0 RPCs.
	assertNoOpSeenToast(t, a, bm, mc, boardBlocked, "t_blk")
	assertNoOpSeenToast(t, a, bm, mc, boardWorking, "t_wrk")

	// DONE -> IDLE (seen=3) -> DONE (seen=2, seenSentTurn cleared).
	a.sync.seenSentTurn["t_done"] = 3
	pressAndDraw(a, uv.KeyPressEvent{Code: '3', Text: "3"})
	pressAndDraw(a, uv.KeyPressEvent{Code: 'u', Text: "u"})
	waitBG(a)
	if term, _ := a.session.Terminal("t_done"); term.HasUnseenDone() || term.Labels[ship.LabelSeen] != "3" {
		t.Fatalf("DONE -> IDLE failed: labels=%+v", term.Labels)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: 'u', Text: "u"})
	waitBG(a)
	if term, _ := a.session.Terminal("t_done"); !term.HasUnseenDone() || term.Labels[ship.LabelSeen] != "2" {
		t.Fatalf("IDLE -> DONE failed: labels=%+v", term.Labels)
	}
	if _, exists := a.sync.seenSentTurn["t_done"]; exists {
		t.Fatal("seenSentTurn was not cleared on unseen toggle")
	}

	// Turn==0 with status="done" & seen="0" -> clears seen label & seenSentTurn -> moves to DONE.
	a.sync.seenSentTurn["t_d0"] = 1
	selectBoardAddr(a, bm, "t_d0")
	pressAndDraw(a, uv.KeyPressEvent{Code: 'u', Text: "u"})
	waitBG(a)
	if term, _ := a.session.Terminal("t_d0"); !term.HasUnseenDone() || term.Labels[ship.LabelSeen] != "" {
		t.Fatalf("turn-0 done unseen toggle failed: labels=%+v", term.Labels)
	}
	if _, exists := a.sync.seenSentTurn["t_d0"]; exists {
		t.Fatal("seenSentTurn was not cleared on turn-0 done unseen toggle")
	}

	// Fresh Turn==0 idle -> toast, 0 new RPCs.
	before := len(mc.reqs())
	selectBoardAddr(a, bm, "t_fresh")
	pressAndDraw(a, uv.KeyPressEvent{Code: 'u', Text: "u"})
	waitBG(a)
	if len(mc.reqs()) != before || !strings.Contains(a.toast.text, "No completed turn") {
		t.Fatalf("fresh idle should toast with 0 RPCs: reqs %d->%d toast=%q", before, len(mc.reqs()), a.toast.text)
	}

	// Unseen toggle RPC error rolls back to seen.
	mc.mu.Lock()
	mc.labelErr = errors.New("rpc fail")
	mc.mu.Unlock()
	pressAndDraw(a, uv.KeyPressEvent{Code: '4', Text: "4"})
	selectBoardAddr(a, bm, "t_done")
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_done", Name: strPtr("DoneTurn"), State: "live", Argv: []string{"claude"}, Turn: 3, Labels: map[string]string{ship.LabelSeen: "3"}, Status: &ship.Status{State: triageDone}},
	})
	a.comp.renderFrame()
	selectBoardAddr(a, bm, "t_done")
	pressAndDraw(a, uv.KeyPressEvent{Code: 'u', Text: "u"})
	waitBG(a)
	if term, _ := a.session.Terminal("t_done"); term.HasUnseenDone() || term.Labels[ship.LabelSeen] != "3" {
		t.Fatalf("unseen RPC error did not roll back to seen=3: labels=%+v", term.Labels)
	}
}

func assertNoOpSeenToast(t *testing.T, a *App, bm *boardModal, mc *boardMockClient, b boardBucket, addr string) {
	t.Helper()
	before := len(mc.reqs())
	bm.col = int(b)
	bm.selectedAddr = addr
	bm.hasSelected = true
	a.comp.renderFrame()
	pressAndDraw(a, uv.KeyPressEvent{Code: 'u', Text: "u"})
	waitBG(a)
	if len(mc.reqs()) != before || !strings.Contains(a.toast.text, "Only Done/Idle") {
		t.Fatalf("%s should toast with 0 RPCs: reqs %d->%d toast=%q", addr, before, len(mc.reqs()), a.toast.text)
	}
}

func selectBoardAddr(a *App, bm *boardModal, addr string) {
	bm.refresh()
	if b, idx, ok := bm.findCardAddr(addr); ok {
		bm.col = int(b)
		bm.row[b] = idx
		bm.selectedAddr = addr
		bm.selectedHeader = -1
		bm.hasSelected = true
	}
	a.comp.renderFrame()
}

func TestBoardR4MobileAgentsButtonCrossModalAndCapture(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	a.comp.renderFrame()

	// Tap [AGENTS] opens Board and lights [AGENTS] (no alert while open).
	ax := findColInRow(drawnRowSlice(a, 19, 0, 60), "AGENTS")
	if ax < 0 {
		t.Fatalf("missing AGENTS button in mobile bar:\n%s", drawnRowSlice(a, 19, 0, 60))
	}
	tapAt(a, ax+1, 19)
	if !a.input.hasBoardModal() {
		t.Fatal("[AGENTS] tap did not open Board")
	}
	a.comp.renderFrame()
	barOpen := drawnRowSlice(a, 19, 0, 60)
	if strings.Contains(barOpen, "!1") {
		t.Fatalf("expected !1 hidden while Board open: %q", barOpen)
	}
	// Verify [AGENTS] cell is rendered with active Focus background.
	c := a.comp.scr.CellAt(ax+1, 19)
	if c == nil || c.Style.Bg != a.pal.Focus {
		t.Fatalf("[AGENTS] button not highlighted active while Board open: cell=%+v", c)
	}
	// 2nd tap closes Board.
	tapAt(a, ax+1, 19)
	if a.input.hasBoardModal() {
		t.Fatal("2nd [AGENTS] tap did not close Board")
	}

	// [SEARCH] and [FILES] over Board close Board cleanly first.
	assertAgentsCrossModalSwitch(t, a, ax)

	// Capture guard in hub ignores [AGENTS] tap.
	_, _ = a.dispatchAction("command_palette", nil)
	h := a.input.modals[0].modal.(*hubModal)
	h.keybinds.capturing = true
	a.comp.renderFrame()
	tapAt(a, ax+1, 19)
	if !a.input.hasHubModal() || a.input.hasBoardModal() || !h.isCapturing() {
		t.Fatal("capture guard failed on [AGENTS] tap")
	}
	h.keybinds.capturing = false
}

func assertAgentsCrossModalSwitch(t *testing.T, a *App, ax int) {
	t.Helper()
	a.input.openBoardModal()
	a.comp.renderFrame()
	sx := findColInRow(drawnRowSlice(a, 19, 0, 60), "SEARCH")
	tapAt(a, sx+1, 19)
	if a.input.hasBoardModal() || !a.input.hasHubModal() {
		t.Fatalf("[SEARCH] over Board failed: board=%v hub=%v", a.input.hasBoardModal(), a.input.hasHubModal())
	}
	// [AGENTS] over Search closes Hub and opens Board.
	tapAt(a, ax+1, 19)
	if a.input.hasHubModal() || !a.input.hasBoardModal() {
		t.Fatalf("[AGENTS] over Search failed: hub=%v board=%v", a.input.hasHubModal(), a.input.hasBoardModal())
	}
	// [FILES] over Board closes Board and focuses FILES.
	fx := findColInRow(drawnRowSlice(a, 19, 0, 60), "FILES")
	tapAt(a, fx+1, 19)
	if a.input.hasBoardModal() || a.panels.focus != panelFiles {
		t.Fatalf("[FILES] over Board failed: board=%v focus=%v", a.input.hasBoardModal(), a.panels.focus)
	}
	// [AGENTS] over Machines closes Machines and opens Board.
	_, _ = a.dispatchAction("open_machines", nil)
	a.comp.renderFrame()
	tapAt(a, ax+1, 19)
	if len(a.input.modals) != 1 || !a.input.hasBoardModal() {
		t.Fatalf("[AGENTS] over Machines failed: modals=%+v", a.input.modals)
	}
	a.input.popModalNow(modalBoardID)
}

func tapAt(a *App, x, y int) {
	a.input.handleMouseClick(uv.MouseClickEvent{X: x, Y: y, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: x, Y: y, Button: uv.MouseLeft})
}

func TestBoardR4AlwaysVisibleSearchSpacerAndTinyScreens(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 36)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	inner := modalFramedInnerRect(uv.Rect(0, 0, 128, 36), bm.Bounds(uv.Rect(0, 0, 128, 36)))
	if strings.TrimSpace(drawnRowSlice(a, inner.Min.Y+1, inner.Min.X, inner.Max.X)) != "" {
		t.Fatalf("expected 1-row blank spacer above search bar")
	}
	searchRow := drawnRowSlice(a, inner.Min.Y+2, inner.Min.X, inner.Max.X)
	if !strings.Contains(searchRow, "Search: / to filter") {
		t.Fatalf("always-visible inactive search bar missing: %q", searchRow)
	}
	spacerRow := drawnRowSlice(a, inner.Min.Y+3, inner.Min.X, inner.Max.X)
	if strings.TrimSpace(spacerRow) != "" {
		t.Fatalf("expected 1-row blank spacer below search bar, got %q", spacerRow)
	}

	// Click search bar activates typing mode; type query; click × clears.
	tapAt(a, inner.Min.X+5, inner.Min.Y+2)
	if !bm.filtering {
		t.Fatal("clicking Board search bar did not activate filtering")
	}
	typeKeys(a, "Auth")
	a.comp.renderFrame()
	if bm.matchCount != 1 {
		t.Fatalf("expected matchCount=1 for Auth, got %d", bm.matchCount)
	}
	sLine := drawnRowSlice(a, inner.Min.Y+2, inner.Min.X, inner.Max.X)
	cx := findColInRow(sLine, "×")
	if cx < 0 {
		t.Fatalf("missing × clear button on search bar: %q", sLine)
	}
	tapAt(a, inner.Min.X+cx, inner.Min.Y+2)
	if bm.filter.text != "" || bm.filtering {
		t.Fatalf("clicking × did not clear/deactivate search: text=%q filtering=%v", bm.filter.text, bm.filtering)
	}

	// Mobile 60x24 also shows rounded border + Search bar + spacers above & below.
	a.comp.width, a.comp.height = 60, 24
	a.comp.scr.Resize(60, 24)
	a.comp.renderFrame()
	mInner := modalFramedInnerRect(uv.Rect(0, 0, 60, 24), bm.Bounds(uv.Rect(0, 0, 60, 24)))
	if strings.TrimSpace(drawnRowSlice(a, mInner.Min.Y+1, mInner.Min.X, mInner.Max.X)) != "" {
		t.Fatal("mobile Board missing 1-row blank spacer above search bar")
	}
	if !strings.Contains(drawnRowSlice(a, mInner.Min.Y+2, mInner.Min.X, mInner.Max.X), "Search: / to filter") {
		t.Fatal("mobile Board missing always-visible search bar")
	}
	if strings.TrimSpace(drawnRowSlice(a, mInner.Min.Y+3, mInner.Min.X, mInner.Max.X)) != "" {
		t.Fatal("mobile Board missing 1-row blank spacer below search bar")
	}

	// Tiny screens 40x5 and 60x6 compact cleanly without panicking and still render header/search.
	for _, sz := range []struct{ w, h int }{{40, 5}, {60, 6}} {
		a.comp.width, a.comp.height = sz.w, sz.h
		a.comp.scr.Resize(sz.w, sz.h)
		a.comp.renderFrame()
		if !strings.Contains(dumpScreen(a.comp.scr), "Agent Board") {
			t.Fatalf("%dx%d tiny Board missing header", sz.w, sz.h)
		}
	}
}

func TestBoardR4ExternalLabelPreservedGermanPinMobileCaptureAnd82ColHint(t *testing.T) {
	// 1. Concurrent external herdr.seen="9" preserved when local u RPC fails.
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	ch1 := make(chan error, 1)
	entered := make(chan int, 1)
	a.sync.client = &boardSeqGateClient{chs: []chan error{ch1}, entered: entered}
	a.comp.width, a.comp.height = 128, 36
	a.comp.scr.Resize(128, 36)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", Name: strPtr("One"), State: "live", Argv: []string{"claude"}, Turn: 3, Labels: map[string]string{ship.LabelSeen: "3"}, Status: &ship.Status{State: triageDone}},
	})
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()
	pressAndDraw(a, uv.KeyPressEvent{Code: 'u', Text: "u"}) // optimistic seen="2"
	<-entered
	// Simulate concurrent external client setting herdr.seen="9".
	setSingleTerminalLabel(a.session, "t1", ship.LabelSeen, "9", true)
	ch1 <- errors.New("network fail")
	waitBG(a)
	if term, _ := a.session.Terminal("t1"); term.Labels[ship.LabelSeen] != "9" {
		t.Fatalf("failed local RPC clobbered concurrent external seen='9': %+v", term.Labels)
	}

	// 2. German Shift+8 with Text:"(" MUST NOT pin.
	pressAndDraw(a, uv.KeyPressEvent{Code: '8', Mod: uv.ModShift, Text: "("})
	waitBG(a)
	if term, _ := a.session.Terminal("t1"); term.IsPinned() {
		t.Fatal("Shift+8 with Text='(' (non-US layout) accidentally pinned card")
	}

	// 3. FILTERED status-bar hint fits cleanly at 82 cols without clipping.
	a.comp.width, a.comp.height = 82, 24
	a.comp.scr.Resize(82, 24)
	bm.filter.set("One")
	bm.filtering = false
	a.comp.renderFrame()
	inner := modalInnerRect(uv.Rect(0, 0, 82, 24), bm.Bounds(uv.Rect(0, 0, 82, 24)))
	bar := drawnRowSlice(a, inner.Max.Y-1, inner.Min.X, inner.Max.X)
	if !strings.Contains(bar, "Esc clear") || strings.Contains(bar, "…") {
		t.Fatalf("FILTERED status hint clipped at 82 cols: %q", bar)
	}

	// 4. Mobile draw-time address capture: reorder session without redraw, tap still opens drawn card.
	a.comp.width, a.comp.height = 60, 24
	a.comp.scr.Resize(60, 24)
	bm.filter.clear()
	msNew, msOld := uint64(9000), uint64(1000)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_first", Name: strPtr("FirstBlk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}, StatusMs: &msNew},
		{Address: "t_second", Name: strPtr("SecondBlk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}, StatusMs: &msOld},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/repo", "tb1", "main", "t_second")
	bm.expanded[boardBlocked] = true
	a.comp.renderFrame()
	cardY := findRowContaining(a, 23, "FirstBlk")
	if cardY < 0 {
		t.Fatalf("missing mobile FirstBlk card:\n%s", dumpScreen(a.comp.scr))
	}
	msHuge := uint64(99999)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_second", Name: strPtr("SecondBlk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}, StatusMs: &msHuge},
		{Address: "t_first", Name: strPtr("FirstBlk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}, StatusMs: &msOld},
	})
	bm.refresh() // intentionally NO renderFrame
	tapAt(a, 10, cardY)
	if a.input.hasBoardModal() || a.activeTerminalAddr() != "t_first" {
		t.Fatalf("mobile draw-time capture redirected click: board=%v active=%q", a.input.hasBoardModal(), a.activeTerminalAddr())
	}
}
