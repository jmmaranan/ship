package tui

import (
	"errors"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestBoardR5UBlocksWithTurnGTSeenAndOlderFailurePending(t *testing.T) {
	a, mc := seedBoardTestApp(t, 128, 36)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_blk", Name: strPtr("Blk"), State: "live", Argv: []string{"claude"}, Turn: 2, Labels: map[string]string{ship.LabelSeen: "1"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t_err", Name: strPtr("Err"), State: "live", Argv: []string{"claude"}, Turn: 2, Labels: map[string]string{ship.LabelSeen: "1"}, Status: &ship.Status{State: triageError}},
		{Address: "t_wrk", Name: strPtr("Wrk"), State: "live", Argv: []string{"claude"}, Turn: 2, Labels: map[string]string{ship.LabelSeen: "1"}, Status: &ship.Status{State: triageWorking}},
	})
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	assertNoOpSeenToast(t, a, bm, mc, boardBlocked, "t_blk")
	assertNoOpSeenToast(t, a, bm, mc, boardBlocked, "t_err")
	assertNoOpSeenToast(t, a, bm, mc, boardWorking, "t_wrk")

	// 3-toggle race from unpinned (#1 "1", #2 "", #3 "1"): leave #1 UNANSWERED when #2 fails
	// while #3 is still pending -> terminal MUST stay pinned ("1"), catching replacing the guard with true!
	ch1, ch2, ch3 := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	t.Cleanup(func() {
		for _, ch := range []chan error{ch1, ch2, ch3} {
			select {
			case ch <- nil:
			default:
			}
		}
	})
	entered := make(chan int, 3)
	a.sync.client = &boardSeqGateClient{chs: []chan error{ch1, ch2, ch3}, entered: entered}
	selectBoardAddr(a, bm, "t_blk")
	pressAndDraw(a, uv.KeyPressEvent{Code: '*', Text: "*"}) // #1 -> "1" (unanswered)
	<-entered
	pressAndDraw(a, uv.KeyPressEvent{Code: '*', Text: "*"}) // #2 -> ""
	<-entered
	pressAndDraw(a, uv.KeyPressEvent{Code: '*', Text: "*"}) // #3 -> "1" (still pending!)
	<-entered
	ch2 <- errors.New("older fail")
	waitFirstPost(t, a, func() bool {
		return a.input.renameTracks["t_blk\x00"+ship.LabelPinned].inFlight == 2
	})
	if term, _ := a.session.Terminal("t_blk"); !term.IsPinned() {
		t.Fatalf("older #2 failure reverted pending #3 pin write: labels=%+v", term.Labels)
	}
	ch1 <- nil
	ch3 <- nil
	waitBG(a)
	if term, _ := a.session.Terminal("t_blk"); !term.IsPinned() {
		t.Fatalf("final pin state after #1/#3 ok lost '1': labels=%+v", term.Labels)
	}
}

func TestBoardR5MobileOneActiveInvariantShellAlertAndHighlightSpan(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 24)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}

	// Blocked plain bash shell + 0 blocked agents -> ! 0 (NOT ! 1) on Blocked triage pill.
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"/bin/bash"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"agy"}},
	})
	a.comp.renderFrame()
	if bar := drawnRowSlice(a, 22, 0, 60); !strings.Contains(bar, "! 0") {
		t.Fatalf("blocked plain shell leaked into blocked agent count: %q", bar)
	}

	// FILES -> tap Blocked (! 0) -> ONLY Blocked active; 2nd tap Blocked -> panelNone, 0 active buttons.
	fx := findColInRow(drawnRowSlice(a, 22, 0, 60), "FILES")
	ax := findColInRow(drawnRowSlice(a, 22, 0, 60), "! 0")
	sx := findColInRow(drawnRowSlice(a, 22, 0, 60), "SEARCH")
	tapAt(a, fx+1, 22)
	if a.panels.focus != panelFiles {
		t.Fatalf("expected panelFiles, got %v", a.panels.focus)
	}
	tapAt(a, ax+1, 22)
	a.comp.renderFrame()
	assertSingleActiveMobileBtn(t, a, mobileActBlocked)
	assertMobileRoundedFrameAndHighlight(t, a)
	// assertMobileRoundedFrameAndHighlight moved Board onto IDLE; tap Blocked to jump back, then tap again to close.
	tapAt(a, ax+1, 22)
	if bucket, ok := a.input.activeBoardBucket(); !ok || bucket != boardBlocked {
		t.Fatalf("tapping Blocked from IDLE got (%v,%v), want (boardBlocked,true)", bucket, ok)
	}
	tapAt(a, ax+1, 22)
	if a.input.hasBoardModal() || a.panels.focus != panelNone {
		t.Fatalf("2nd blocked pill tap did not return to terminal pane: board=%v focus=%v", a.input.hasBoardModal(), a.panels.focus)
	}

	// FILES -> tap Blocked -> tap FILES -> closes Board and focuses FILES.
	tapAt(a, fx+1, 22)
	tapAt(a, ax+1, 22)
	tapAt(a, fx+1, 22)
	if a.input.hasBoardModal() || a.panels.focus != panelFiles {
		t.Fatalf("FILES->Blocked->FILES failed: board=%v focus=%v", a.input.hasBoardModal(), a.panels.focus)
	}

	// SPACES (via prefix+w / focusMobilePanel) -> tap SEARCH -> ONLY [SEARCH] active; 2nd tap SEARCH -> panelNone.
	a.panels.focusMobilePanel(panelSpaces)
	tapAt(a, sx+1, 22)
	a.comp.renderFrame()
	assertSingleActiveMobileBtn(t, a, mobileActSearch)
	if top := drawnRowSlice(a, 0, 0, 60); !strings.HasPrefix(top, "╭") || !strings.HasSuffix(top, "╮") {
		t.Fatalf("mobile hubModal missing rounded border: %q", top)
	}
	tapAt(a, sx+1, 22)
	if a.input.hasHubModal() || a.panels.focus != panelNone {
		t.Fatalf("2nd [SEARCH] tap did not return to terminal pane: hub=%v focus=%v", a.input.hasHubModal(), a.panels.focus)
	}
}

func assertSingleActiveMobileBtn(t *testing.T, a *App, want mobileMenuAction) {
	t.Helper()
	bucket, boardOpen := a.input.activeBoardBucket()
	st := mobileBarState{
		focus:       a.panels.focus,
		counts:      mobileAgentTriageCounts(a.session),
		spinner:     spinnerFrames[0],
		hubOpen:     a.input.hasHubModal(),
		boardOpen:   boardOpen,
		boardBucket: bucket,
	}
	btns, _ := buildMobileMenuButtons(60, &st)
	active := 0
	for i := range btns {
		if btns[i].active {
			active++
			if btns[i].act != want {
				t.Fatalf("wrong active mobile button: got %v want %v", btns[i].act, want)
			}
		}
	}
	if active != 1 {
		t.Fatalf("expected exactly 1 active mobile button, got %d (%+v)", active, btns)
	}
}

func assertMobileRoundedFrameAndHighlight(t *testing.T, a *App) {
	t.Helper()
	if top := drawnRowSlice(a, 0, 0, 60); !strings.HasPrefix(top, "╭") || !strings.HasSuffix(top, "╮") {
		t.Fatalf("mobile boardModal missing rounded top border: %q", top)
	}
	if bot := drawnRowSlice(a, 20, 0, 60); !strings.HasPrefix(bot, "╰") || !strings.HasSuffix(bot, "╯") {
		t.Fatalf("mobile boardModal missing rounded bottom border: %q", bot)
	}
	mp := modalTextStyles(&a.pal, &a.theme)
	bm := a.input.modals[0].modal.(*boardModal)
	full := uv.Rect(0, 0, 60, 24)
	inner := modalFramedInnerRect(full, bm.Bounds(full))
	// Selected header row (first accordion row at inner.Min.Y + 4) has rowBg margins & cursorBg span.
	hdrY := inner.Min.Y + 4
	if got := a.comp.scr.CellAt(inner.Min.X, hdrY).Style.Bg; got != mp.rowBg {
		t.Fatalf("mobile selected header left margin bg=%v, want rowBg=%v", got, mp.rowBg)
	}
	if got := a.comp.scr.CellAt(inner.Min.X+1, hdrY).Style.Bg; got != mp.cursorBg {
		t.Fatalf("mobile selected header start bg=%v, want cursorBg=%v", got, mp.cursorBg)
	}
	if got := a.comp.scr.CellAt(inner.Max.X-1, hdrY).Style.Bg; got != mp.rowBg {
		t.Fatalf("mobile selected header right margin bg=%v, want rowBg=%v", got, mp.rowBg)
	}
	// Expand IDLE ('4') and move down ('j') to selected card row; assert aligned highlight span.
	pressAndDraw(a, uv.KeyPressEvent{Code: '4', Text: "4"})
	pressAndDraw(a, uv.KeyPressEvent{Code: 'j', Text: "j"})
	cardY := findRowContaining(a, 21, "t2")
	if cardY < 0 {
		t.Fatalf("missing expanded mobile card t2:\n%s", dumpScreen(a.comp.scr))
	}
	if got := a.comp.scr.CellAt(inner.Min.X, cardY).Style.Bg; got != mp.rowBg {
		t.Fatalf("mobile selected card left margin bg=%v, want rowBg=%v", got, mp.rowBg)
	}
	if got := a.comp.scr.CellAt(inner.Min.X+1, cardY).Style.Bg; got != mp.cursorBg {
		t.Fatalf("mobile selected card start bg=%v, want cursorBg=%v", got, mp.cursorBg)
	}
	if got := a.comp.scr.CellAt(inner.Max.X-1, cardY).Style.Bg; got != mp.rowBg {
		t.Fatalf("mobile selected card right margin bg=%v, want rowBg=%v", got, mp.rowBg)
	}
	// Assert +2 column card text indent relative to accordion header inside padX=1 rail.
	if got := a.comp.scr.CellAt(inner.Min.X, inner.Min.Y+4).Style.Bg; got != mp.boxBg {
		t.Fatalf("mobile header outer left margin bg=%v, want boxBg=%v", got, mp.boxBg)
	}
	assertFirstNonSpaceIndent(t, a, hdrY, inner.Min.X, inner.Max.X, 2, "mobile accordion header")
	assertFirstNonSpaceIndent(t, a, cardY, inner.Min.X, inner.Max.X, 6, "mobile accordion card")
}

func assertFirstNonSpaceIndent(t *testing.T, a *App, y, x0, x1, wantOff int, label string) {
	t.Helper()
	for x := x0; x < x1; x++ {
		if c := a.comp.scr.CellAt(x, y); c != nil && strings.TrimSpace(c.Content) != "" {
			if got := x - x0; got != wantOff {
				t.Fatalf("%s first non-space col=%d, want %d (row=%q)", label, got, wantOff, drawnRowSlice(a, y, x0, x1))
			}
			return
		}
	}
	t.Fatalf("%s row %d is completely blank", label, y)
}

func TestBoardR5DesktopKanbanCardPlus2Indent(t *testing.T) {
	a, _ := seedBoardTestApp(t, 128, 36)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()
	inner := modalFramedInnerRect(uv.Rect(0, 0, 128, 36), bm.Bounds(uv.Rect(0, 0, 128, 36)))
	area := modalContentRail(inner, inner.Min.Y+4, 1)
	hdrY := inner.Min.Y + 4
	wsY := hdrY + 1
	cardY := hdrY + 2
	mp := modalTextStyles(&a.pal, &a.theme)
	// Header title "Agent Board" starts at inner.Min.X+1.
	assertFirstNonSpaceIndent(t, a, inner.Min.Y, inner.Min.X, inner.Max.X, 1, "desktop modal header")
	// Outer padX=1 margins stay clean boxBg alongside Kanban columns.
	if got := a.comp.scr.CellAt(inner.Min.X, hdrY).Style.Bg; got != mp.boxBg {
		t.Fatalf("desktop left margin bg=%v, want boxBg=%v", got, mp.boxBg)
	}
	if got := a.comp.scr.CellAt(inner.Max.X-1, hdrY).Style.Bg; got != mp.boxBg {
		t.Fatalf("desktop right margin bg=%v, want boxBg=%v", got, mp.boxBg)
	}
	assertFirstNonSpaceIndent(t, a, hdrY, area.Min.X, area.Min.X+28, 1, "desktop kanban header")
	assertFirstNonSpaceIndent(t, a, wsY, area.Min.X, area.Min.X+28, 1, "desktop workspace subheader")
	assertFirstNonSpaceIndent(t, a, cardY, area.Min.X, area.Min.X+28, 3, "desktop kanban card")
	// Empty column "— empty" sits directly under header at +2 indent.
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_b", Name: strPtr("Blk"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageBlocked}},
	})
	a.comp.renderFrame()
	avail := area.Dx() - 3
	col0W := avail / 4
	if avail%4 > 0 {
		col0W++
	}
	emptyX0 := area.Min.X + col0W + 1
	assertFirstNonSpaceIndent(t, a, hdrY, emptyX0, emptyX0+avail/4, 1, "desktop empty col header")
	assertFirstNonSpaceIndent(t, a, hdrY+1, emptyX0, emptyX0+avail/4, 3, "desktop empty col placeholder")
	assertUtilityModalHeaderRail(t, a)
}

func assertUtilityModalHeaderRail(t *testing.T, a *App) {
	t.Helper()
	a.input.popModalNow(modalBoardID)
	full := uv.Rect(0, 0, 128, 36)
	for _, tc := range []struct {
		action string
		want   string
	}{
		{"open_launcher", "Launch Template"},
		{"open_machines", "Machines"},
		{"rename_space", "Rename Space"},
	} {
		_, _ = a.dispatchAction(tc.action, nil)
		a.comp.renderFrame()
		m := a.input.modals[len(a.input.modals)-1].modal
		var box uv.Rectangle
		switch bm := m.(type) {
		case *launcherModal:
			box = bm.Bounds(full)
		case *machinesModal:
			box = bm.Bounds(full)
		case *renameModal:
			box = bm.Bounds(full)
		}
		inner := modalInnerRect(full, box)
		hdr := drawnRowSlice(a, inner.Min.Y, inner.Min.X, inner.Max.X)
		if !strings.HasPrefix(hdr, " "+tc.want) {
			t.Fatalf("%s header does not start at inner.Min.X+1 (no double space): %q", tc.action, hdr)
		}
		a.input.popModalNow(m.ID())
	}
}
