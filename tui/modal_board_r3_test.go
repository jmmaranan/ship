package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func seedManyBoardAgents(t *testing.T, w, h, blockedCount, doneCount int) (*App, *boardMockClient) {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	mc := &boardMockClient{}
	a.sync.client = mc
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	a.cfg.Keybinds = append(a.cfg.Keybinds,
		ship.Keybind{Key: "prefix+i", Action: actToggleBoard},
		ship.Keybind{Key: "alt+b", Action: actToggleBoard},
	)
	a.input.keymap = compileKeymap(a.cfg.PrefixKey, a.cfg.Keybinds)

	terms := make([]ship.Terminal, 0, blockedCount+doneCount)
	for i := range blockedCount {
		nm := fmt.Sprintf("Blk%02d", i)
		ms := uint64(10000 - i*100)
		terms = append(terms, ship.Terminal{
			Address:  fmt.Sprintf("tb%02d", i),
			Name:     &nm,
			State:    "live",
			Argv:     []string{"claude"},
			Status:   &ship.Status{State: triageBlocked, Message: "need input"},
			StatusMs: &ms,
		})
	}
	for i := range doneCount {
		nm := fmt.Sprintf("Done%02d", i)
		ms := uint64(5000 - i*100)
		terms = append(terms, ship.Terminal{
			Address:  fmt.Sprintf("td%02d", i),
			Name:     &nm,
			State:    "live",
			Argv:     []string{"codex"},
			Turn:     1,
			Status:   &ship.Status{State: triageDone},
			StatusMs: &ms,
		})
	}
	a.session.ApplyInitial(0, terms)
	if len(terms) > 0 {
		a.session.CreateSpaceWithIDs("", "sp1", "work", "/repo", "tb1", "main", terms[0].Address)
	}
	return a, mc
}

func TestBoardR3FilteredNavMobileAndDesktop(t *testing.T) {
	// Desktop FILTERED nav with empty WORKING: l/3/End/wheel all leave BLOCKED cleanly.
	a, _ := seedBoardTestApp(t, 128, 36)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_b", Name: strPtr("BlkMatch"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t_d", Name: strPtr("DoneMatch"), State: "live", Argv: []string{"claude"}, Turn: 1, Status: &ship.Status{State: triageDone}},
		{Address: "t_w", Name: strPtr("OtherWork"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}},
	})
	pressAndDraw(a, uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "Match")
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEnter})
	if bm.filtering || bm.filter.text != "Match" {
		t.Fatalf("expected locked FILTERED state: filtering=%v text=%q", bm.filtering, bm.filter.text)
	}
	assertDesktopFilteredNav(t, a, bm)

	// Mobile FILTERED nav: j/l/h/3/End/wheel all leave BLOCKED cleanly.
	a.comp.width, a.comp.height = 60, 24
	a.comp.scr.Resize(60, 24)
	bm.selectedAddr = "t_b"
	bm.selectedHeader = -1
	bm.hasSelected = true
	a.comp.renderFrame()
	assertMobileFilteredNav(t, a, bm)
}

func assertDesktopFilteredNav(t *testing.T, a *App, bm *boardModal) {
	t.Helper()
	pressAndDraw(a, uv.KeyPressEvent{Code: 'l', Text: "l"})
	if bm.col != int(boardWorking) || bm.selectedAddr != "" {
		t.Fatalf("FILTERED desktop l into empty WORKING snapped back: col=%d addr=%q", bm.col, bm.selectedAddr)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: '3', Text: "3"})
	if bm.col != int(boardDone) || bm.selectedAddr != "t_d" {
		t.Fatalf("FILTERED desktop 3 failed: col=%d addr=%q", bm.col, bm.selectedAddr)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: 'h', Text: "h"})
	if bm.col != int(boardWorking) {
		t.Fatalf("FILTERED desktop h back to empty WORKING snapped: col=%d", bm.col)
	}
}

func assertMobileFilteredNav(t *testing.T, a *App, bm *boardModal) {
	t.Helper()
	pressAndDraw(a, uv.KeyPressEvent{Code: '3', Text: "3"})
	if bm.selectedHeader != int(boardDone) {
		t.Fatalf("FILTERED mobile 3 did not anchor DONE header: hdr=%d addr=%q", bm.selectedHeader, bm.selectedAddr)
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEnd})
	if bm.selectedHeader != int(boardIdle) {
		t.Fatalf("FILTERED mobile End did not stay on IDLE header: hdr=%d cur=%d", bm.selectedHeader, bm.accCursor)
	}
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: 10, Y: 6, Button: uv.MouseWheelUp})
	a.comp.renderFrame()
	if bm.selectedHeader == int(boardIdle) && bm.selectedAddr == "" {
		t.Fatalf("FILTERED mobile wheel up did not move off IDLE header")
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: '2', Text: "2"})
	if bm.selectedHeader != int(boardWorking) {
		t.Fatalf("FILTERED mobile 2 did not anchor empty WORKING header: hdr=%d", bm.selectedHeader)
	}
}

func TestBoardR3SameFrameCountsAndEmptyColumnArrivalAnchor(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 36)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "7 agents") {
		t.Fatalf("expected initial 7 agents:\n%s", txt)
	}
	// Filter active: match count also updates on the VERY FIRST Draw after exit.
	pressAndDraw(a, uv.KeyPressEvent{Code: '/', Text: "/"})
	typeKeys(a, "Agent")
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEnter})
	before := dumpScreen(a.comp.scr)
	if !strings.Contains(before, "4/7 agents") {
		t.Fatalf("expected 4/7 agents before exit:\n%s", before)
	}
	// Remove AuthAgent (t_blk) directly in session and call Draw ONCE.
	_, _ = a.session.ApplyEvent(&ship.Event{Method: "event", Type: "removed", Terminal: "t_blk"})
	a.comp.renderFrame()
	after := dumpScreen(a.comp.scr)
	if !strings.Contains(after, "3/6 agents") {
		t.Fatalf("header/filter count was 1 frame stale after exit:\n%s", after)
	}

	// Blocker 3: Empty WORKING column -> AgentA arrives (Draw) -> AgentB arrives (Draw) -> Enter opens AgentA.
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_blk", Name: strPtr("Blk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
	})
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEscape}) // clear filter
	pressAndDraw(a, uv.KeyPressEvent{Code: '2', Text: "2"})
	if bm.col != int(boardWorking) || bm.selectedAddr != "" {
		t.Fatalf("expected empty WORKING col=1 addr='', got col=%d addr=%q", bm.col, bm.selectedAddr)
	}
	msA, msB := uint64(2000), uint64(9000)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_blk", Name: strPtr("Blk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t_a", Name: strPtr("AgentA"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}, StatusMs: &msA},
	})
	a.comp.renderFrame()
	if bm.selectedAddr != "t_a" {
		t.Fatalf("first arriving card AgentA not anchored: %q", bm.selectedAddr)
	}
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_blk", Name: strPtr("Blk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t_a", Name: strPtr("AgentA"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}, StatusMs: &msA},
		{Address: "t_b", Name: strPtr("AgentB"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}, StatusMs: &msB},
	})
	a.comp.renderFrame()
	if bm.selectedAddr != "t_a" || bm.row[boardWorking] != 1 {
		t.Fatalf("second arriving card AgentB stole focus from AgentA: addr=%q row=%d", bm.selectedAddr, bm.row[boardWorking])
	}
	pressAndDraw(a, uv.KeyPressEvent{Code: uv.KeyEnter})
	if len(a.input.modals) != 0 || a.activeTerminalAddr() != "t_a" {
		t.Fatalf("Enter did not open AgentA (t_a): modals=%d active=%q", len(a.input.modals), a.activeTerminalAddr())
	}
}

func TestBoardR3DrawnTimeCaptureAndHints(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 36)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// Verify full labelled desktop hints at 128 cols.
	screen := dumpScreen(a.comp.scr)
	for _, want := range []string{"Enter focus", "u seen", "U all seen", "* pin", "/ search", "Esc/q close"} {
		if !strings.Contains(screen, want) {
			t.Fatalf("desktop hints missing %q:\n%s", want, screen)
		}
	}

	// Row 0 of BLOCKED currently draws AuthAgent (t_blk, active workspace) below its workspace subheader at box.Min.Y+6.
	// Mutate session to bump BuildAgent (t_err) and refresh() WITHOUT redrawing.
	// Clicking card row 0 MUST open AuthAgent (t_blk), not BuildAgent.
	box := bm.Bounds(uv.Rect(0, 0, 128, 36))
	clickX, clickY := box.Min.X+4, box.Min.Y+7
	msNewest := uint64(99999)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_blk", Name: strPtr("AuthAgent"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}, StatusMs: uint64Ptr(1000)},
		{Address: "t_err", Name: strPtr("BuildAgent"), State: "live", Argv: []string{"codex"}, Status: &ship.Status{State: triageError}, StatusMs: &msNewest},
	})
	bm.refresh() // intentionally NO renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: clickX, Y: clickY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: clickX, Y: clickY, Button: uv.MouseLeft})
	if len(a.input.modals) != 0 || a.activeTerminalAddr() != "t_blk" {
		t.Fatalf("drawn-time click redirected away from AuthAgent (t_blk): modals=%d active=%q", len(a.input.modals), a.activeTerminalAddr())
	}

	// If drawn card (t_err) was removed before click, click is ignored (modal stays open, does NOT open AuthAgent).
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_err", Name: strPtr("BuildAgent"), State: "live", Argv: []string{"codex"}, Status: &ship.Status{State: triageError}, StatusMs: uint64Ptr(99999)},
		{Address: "t_blk", Name: strPtr("AuthAgent"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}, StatusMs: uint64Ptr(1000)},
		{Address: "t_home", Name: strPtr("Home"), State: "live", Argv: []string{"/bin/bash"}},
	})
	a.session.CreateSpaceWithIDs("", "sp_home", "home", "/repo", "tb_home", "home", "t_home")
	a.session.SelectSpace("", "sp_home")
	activeBefore := a.activeTerminalAddr()
	_, _ = a.dispatchAction(actToggleBoard, nil)
	a.comp.renderFrame()
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_err", Name: strPtr("BuildAgent"), State: "live", Argv: []string{"codex"}, Status: &ship.Status{State: triageError}, StatusMs: &msNewest},
		{Address: "t_home", Name: strPtr("Home"), State: "live", Argv: []string{"/bin/bash"}},
	})
	bm = a.input.modals[0].modal.(*boardModal)
	bm.refresh() // intentionally NO renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: clickX, Y: clickY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: clickX, Y: clickY, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || a.activeTerminalAddr() != activeBefore {
		t.Fatalf("click on removed drawn card did not ignore: modals=%d active=%q want=%q", len(a.input.modals), a.activeTerminalAddr(), activeBefore)
	}
}

func TestBoardR3MobileTapsWheelDragAndDesktopDrag(t *testing.T) {
	a, _ := seedManyBoardAgents(t, 60, 24, 14, 4)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// Real press+release on drawn mobile BLOCKED header collapses it; second tap expands it.
	hdrY := findRowContaining(a, 23, "BLOCKED (14)")
	if hdrY < 0 {
		t.Fatalf("missing mobile BLOCKED (14) header:\n%s", dumpScreen(a.comp.scr))
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: 10, Y: hdrY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 10, Y: hdrY, Button: uv.MouseLeft})
	if bm.expanded[boardBlocked] {
		t.Fatal("mobile header tap did not collapse BLOCKED")
	}
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: 10, Y: hdrY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 10, Y: hdrY, Button: uv.MouseLeft})
	if !bm.expanded[boardBlocked] {
		t.Fatal("2nd mobile header tap did not re-expand BLOCKED")
	}
	a.comp.renderFrame()

	// Mobile drag-scroll actually changes accScroll (drag 1 row so wheel still has room to scroll further).
	scroll0 := bm.accScroll
	a.input.handleMouseClick(uv.MouseClickEvent{X: 10, Y: hdrY + 10, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: 10, Y: hdrY + 9, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 10, Y: hdrY + 9, Button: uv.MouseLeft})
	a.comp.renderFrame()
	if bm.accScroll <= scroll0 {
		t.Fatalf("mobile drag-scroll did not advance accScroll: before=%d after=%d", scroll0, bm.accScroll)
	}

	// Mobile wheel down multiple times advances both accCursor and accScroll.
	cur0 := bm.accCursor
	ws0 := bm.accScroll
	for range 12 {
		a.input.handleMouseWheel(uv.MouseWheelEvent{X: 10, Y: hdrY + 5, Button: uv.MouseWheelDown})
		a.comp.renderFrame()
	}
	if bm.accCursor <= cur0 || bm.accScroll <= ws0 {
		t.Fatalf("mobile wheel did not advance cursor/scroll: cur %d->%d scroll %d->%d", cur0, bm.accCursor, ws0, bm.accScroll)
	}

	// Mobile card tap focuses drawn card & closes Board.
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: 10, Y: hdrY + 5, Button: uv.MouseWheelUp})
	a.comp.renderFrame()
	cardY := findRowContaining(a, 23, "Blk")
	if cardY < 0 {
		t.Fatalf("no mobile Blk card visible:\n%s", dumpScreen(a.comp.scr))
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: 10, Y: cardY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 10, Y: cardY, Button: uv.MouseLeft})
	if len(a.input.modals) != 0 {
		t.Fatal("mobile card tap did not focus & close Board")
	}

	// Desktop Kanban drag-scroll actually changes scroll[boardBlocked] (use compact height so 14 1-row items overflow).
	a.comp.width, a.comp.height = 128, 18
	a.comp.scr.Resize(128, 18)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm = a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()
	box := bm.Bounds(uv.Rect(0, 0, 128, 18))
	dScroll0 := bm.scroll[boardBlocked]
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 10, Button: uv.MouseLeft})
	a.input.handleMouseMotion(uv.MouseMotionEvent{X: box.Min.X + 4, Y: box.Min.Y + 6, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 6, Button: uv.MouseLeft})
	a.comp.renderFrame()
	if bm.scroll[boardBlocked] <= dScroll0 {
		t.Fatalf("desktop Kanban drag-scroll did not advance scroll: before=%d after=%d", dScroll0, bm.scroll[boardBlocked])
	}
}

func TestBoardR3Tablet2x2FallbackHeaderAnchorSearchJumpKeysAnd3PinRace(t *testing.T) {
	a, _ := seedBoardTestApp(t, 90, 28)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// Tablet 90x28 asserts 2x2 geometry (DONE/IDLE drawn below BLOCKED/WORKING).
	blkY := findRowContaining(a, 27, "BLOCKED")
	wrkY := findRowContaining(a, 27, "WORKING")
	dnY := findRowContaining(a, 27, "DONE")
	idlY := findRowContaining(a, 27, "IDLE")
	if blkY < 0 || blkY != wrkY || dnY <= blkY || dnY != idlY {
		t.Fatalf("tablet 90x28 is not 2x2: blkY=%d wrkY=%d dnY=%d idlY=%d\n%s", blkY, wrkY, dnY, idlY, dumpScreen(a.comp.scr))
	}

	// Short tablet 90x12 fallback renders visible cards (active workspace first: AuthAgent).
	a.comp.width, a.comp.height = 90, 12
	a.comp.scr.Resize(90, 12)
	a.comp.renderFrame()
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "AuthAgent") {
		t.Fatalf("short tablet 90x12 fallback drew no card:\n%s", txt)
	}

	// Accordion header anchoring across live updates: cursor on DONE header stays on DONE after BLOCKED insert.
	a.comp.width, a.comp.height = 60, 24
	a.comp.scr.Resize(60, 24)
	a.comp.renderFrame()
	pressAndDraw(a, uv.KeyPressEvent{Code: '3', Text: "3"})
	msNew := uint64(88888)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_new1", Name: strPtr("NewBlk1"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}, StatusMs: &msNew},
		{Address: "t_new2", Name: strPtr("NewBlk2"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}, StatusMs: &msNew},
		{Address: "t_dn1", Name: strPtr("DoneOne"), State: "live", Argv: []string{"claude"}, Turn: 1, Status: &ship.Status{State: triageDone}},
	})
	a.comp.renderFrame()
	if bm.selectedHeader != int(boardDone) || bm.accordionRows()[bm.accCursor].bucket != boardDone {
		t.Fatalf("DONE header anchor lost after BLOCKED inserts: hdr=%d cur=%d", bm.selectedHeader, bm.accCursor)
	}

	// Mobile search jump during redraw: cursor moves off empty BLOCKED (0) onto first match.
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_dn1", Name: strPtr("DoneOne"), State: "live", Argv: []string{"claude"}, Turn: 1, Status: &ship.Status{State: triageDone}},
	})
	bm.selectedHeader = int(boardBlocked)
	bm.selectedAddr = ""
	bm.hasSelected = true
	bm.filtering = true
	bm.filter.set("DoneOne")
	a.comp.renderFrame()
	if bm.selectedAddr != "t_dn1" {
		t.Fatalf("mobile search redraw did not jump off empty BLOCKED to t_dn1: addr=%q hdr=%d", bm.selectedAddr, bm.selectedHeader)
	}
	bm.filtering = false
	bm.filter.clear()

	// prefix + unrelated key swallows next key instead of acting on Board.
	a.comp.width, a.comp.height = 128, 36
	a.comp.scr.Resize(128, 36)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_blk", Name: strPtr("Blk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t_dn1", Name: strPtr("DoneOne"), State: "live", Argv: []string{"claude"}, Turn: 1, Status: &ship.Status{State: triageDone}},
	})
	bm.col = int(boardBlocked)
	bm.selectedAddr = "t_blk"
	bm.selectedHeader = -1
	bm.hasSelected = true
	a.comp.renderFrame()
	pressAndDraw(a, uv.KeyPressEvent{Code: 'b', Mod: uv.ModCtrl})
	pressAndDraw(a, uv.KeyPressEvent{Code: 'l', Text: "l"})
	if bm.col != int(boardBlocked) {
		t.Fatalf("prefix + unrelated 'l' acted on Board: col=%d", bm.col)
	}

	// Direct-bound toggle_board key (alt+b) closes Board.
	a.cfg.Keybinds = append(a.cfg.Keybinds, ship.Keybind{Key: "alt+b", Action: actToggleBoard})
	a.input.keymap = compileKeymap(a.cfg.PrefixKey, a.cfg.Keybinds)
	pressAndDraw(a, uv.KeyPressEvent{Code: 'b', Mod: uv.ModAlt})
	if len(a.input.modals) != 0 {
		t.Fatalf("direct-bound alt+b did not close Board: %d modals", len(a.input.modals))
	}
}

func TestBoardR3Shift8Pure3PinRaceAndTrackPersist(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	initTestBG(t, &a.loop)
	gc := &boardGateMockClient{}
	a.sync.client = gc
	a.comp.width, a.comp.height = 128, 36
	a.comp.scr.Resize(128, 36)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
	})
	_, _ = a.dispatchAction(actToggleBoard, nil)
	a.comp.renderFrame()

	// Pure Shift+8 WITHOUT Text:"*" or ShiftedCode toggles pin.
	pressAndDraw(a, uv.KeyPressEvent{Code: '8', Mod: uv.ModShift})
	waitBG(a)
	if cur, _ := a.session.Terminal("t1"); !cur.IsPinned() {
		t.Fatal("pure Shift+8 (empty Text, no ShiftedCode) did not pin t1")
	}

	// Reset to unpinned for 3-toggle out-of-order race: 3 err, 1 ok, 2 err -> MUST keep "1"!
	pressAndDraw(a, uv.KeyPressEvent{Code: '8', Mod: uv.ModShift})
	waitBG(a)
	if cur, _ := a.session.Terminal("t1"); cur.IsPinned() {
		t.Fatal("failed to unpin t1 before 3-toggle race")
	}
	ch1, ch2, ch3 := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	entered := make(chan int, 3)
	fifo := &boardSeqGateClient{chs: []chan error{ch1, ch2, ch3}, entered: entered}
	a.sync.client = fifo

	pressAndDraw(a, uv.KeyPressEvent{Code: '*', Text: "*"}) // #1 -> "1"
	<-entered
	pressAndDraw(a, uv.KeyPressEvent{Code: '*', Text: "*"}) // #2 -> ""
	<-entered
	pressAndDraw(a, uv.KeyPressEvent{Code: '*', Text: "*"}) // #3 -> "1"
	<-entered

	// Pin track persists across Board close & reopen while in flight!
	a.input.popModalNow(modalBoardID)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	a.comp.renderFrame()
	if tr := a.input.renameTracks["t1\x00"+ship.LabelPinned]; tr == nil || tr.inFlight != 3 {
		t.Fatalf("pin track did not persist across close/reopen: %+v", tr)
	}

	ch3 <- errors.New("fail 3")
	waitFirstPost(t, a, func() bool {
		return a.input.renameTracks["t1\x00"+ship.LabelPinned].inFlight == 2
	})
	ch1 <- nil
	waitFirstPost(t, a, func() bool {
		tr := a.input.renameTracks["t1\x00"+ship.LabelPinned]
		return tr.inFlight == 1 && tr.lastAcceptedSeq == 1
	})
	ch2 <- errors.New("fail 2")
	waitBG(a)
	if cur, _ := a.session.Terminal("t1"); !cur.IsPinned() {
		t.Fatalf("3-toggle out-of-order race (3 err, 1 ok, 2 err) lost '1': pinned=%v labels=%+v", cur.IsPinned(), cur.Labels)
	}
}

type boardSeqGateClient struct {
	modalOpsMockClient
	mu      sync.Mutex
	idx     int
	chs     []chan error
	entered chan int
}

func (c *boardSeqGateClient) SetLabels(_ context.Context, terminal string, labels map[string]string) (ship.Terminal, error) {
	c.mu.Lock()
	i := c.idx
	c.idx++
	var ch chan error
	if i < len(c.chs) {
		ch = c.chs[i]
	}
	c.mu.Unlock()
	if c.entered != nil {
		c.entered <- i
	}
	if ch != nil {
		if err := <-ch; err != nil {
			return ship.Terminal{}, err
		}
	}
	return ship.Terminal{Address: terminal, State: "live", Labels: labels}, nil
}

func strPtr(s string) *string    { return &s }
func uint64Ptr(v uint64) *uint64 { return &v }

func findRowContaining(a *App, maxY int, substr string) int {
	for y := 0; y <= maxY && y < a.comp.height; y++ {
		if strings.Contains(drawnRowSlice(a, y, 0, a.comp.width), substr) {
			return y
		}
	}
	return -1
}
