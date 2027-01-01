package tui

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

var triageBarTargets = map[mobileMenuAction]boardBucket{
	mobileActWorking: boardWorking,
	mobileActBlocked: boardBlocked,
	mobileActDone:    boardDone,
}

// setTriageAgents replaces every terminal with the given number of agents per
// state, keeping t1 and t2 (the mounted panes) in the list.
func setTriageAgents(a *App, working, blocked, done, idle int) {
	terms := []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
	}
	for _, g := range []struct {
		state string
		n     int
	}{{triageWorking, working}, {triageBlocked, blocked}, {triageDone, done}, {"idle", idle}} {
		for i := range g.n {
			turn := uint64(0)
			if g.state == triageDone {
				turn = 2
			}
			terms = append(terms, ship.Terminal{
				Address: fmt.Sprintf("a_%s%d", g.state, i), State: "live", Cwd: "/tmp",
				Argv: []string{"claude"}, Turn: turn, Status: &ship.Status{State: g.state},
			})
		}
	}
	a.session.ApplyInitial(0, terms)
}

func currentMobileBar(a *App) (btns []mobileBtnRender, gap, startX int) {
	bucket, open := a.input.activeBoardBucket()
	st := mobileBarState{
		focus: a.panels.focus, counts: mobileAgentTriageCounts(a.session), spinner: spinnerFrames[0],
		hubOpen: a.input.hasHubModal(), boardOpen: open, boardBucket: bucket,
	}
	innerW := a.comp.width - 2*mobileMenuPadX
	btns, gap = buildMobileMenuButtons(innerW, &st)
	return btns, gap, mobileMenuPadX + max(0, (innerW-mobileButtonsTotalWidth(btns, gap))/2)
}

// Leaving a scrollback search by tapping a triage pill must put the pane back
// where it was, exactly as tapping any other pill does, even when the Agent
// Board is still open underneath the search.
func TestTriageTapRestoresPaneScrollAfterSearch(t *testing.T) {
	for _, boardUnder := range []bool{false, true} {
		for _, act := range []mobileMenuAction{mobileActWorking, mobileActFiles} {
			a := seedMobileTwoPaneApp(t, 60, 24)
			initTestBG(t, &a.loop)
			a.sync.client = &modalOpsMockClient{}
			setTriageAgents(a, 1, 1, 1, 0)
			rt := a.runtimes["t1"]
			_, _ = rt.vt.Write([]byte("NEEDLE\r\n" + strings.Repeat("line\r\n", 60)))
			if boardUnder {
				a.input.openBoardModal()
			}
			a.input.openScrollSearchModal()
			sm, ok := a.input.modals[len(a.input.modals)-1].modal.(*scrollSearchModal)
			if !ok {
				t.Fatal("scrollback search did not open")
			}
			origin := rt.vt.ScrollOffset()
			sm.input.set("NEEDLE")
			sm.refreshMatches(true)
			if rt.vt.ScrollOffset() == origin {
				t.Fatal("search did not move the pane, so this test proves nothing")
			}
			a.panels.handleMobileBarTap(act)
			if got := rt.vt.ScrollOffset(); got != origin {
				t.Errorf("boardUnder=%v action=%v: pane left at scroll offset %d, want %d", boardUnder, act, got, origin)
			}
		}
	}
}

// Every cell of the bar must do exactly what is drawn there, on all of its
// rows, and the outer column on each side must stay empty and do nothing.
func TestMobileBarCellsMatchTaps(t *testing.T) {
	for _, c := range [][3]int{{0, 0, 0}, {1, 9, 10}, {12, 34, 56}, {100, 0, 7}} {
		a := seedMobileTwoPaneApp(t, 79, 24)
		initTestBG(t, &a.loop)
		a.sync.client = &modalOpsMockClient{}
		setTriageAgents(a, c[0], c[1], c[2], 1)
		for w := 5; w < mobileBreakpointCols; w++ {
			for _, h := range []int{24, 13} {
				a.comp.width, a.comp.height = w, h
				a.comp.scr.Resize(w, h)
				assertBarCells(t, a, c)
			}
		}
	}
}

// drawnBarActions returns the button expected in each column (-1 for none).
func drawnBarActions(t *testing.T, a *App, c [3]int) []int {
	t.Helper()
	w := a.comp.width
	btns, gap, x := currentMobileBar(a)
	want := make([]int, w)
	for i := range want {
		want[i] = -1
	}
	fits := mobileButtonsTotalWidth(btns, gap) <= w-2*mobileMenuPadX
	for i := range btns {
		if fits && i < len(c) && !strings.Contains(btns[i].label, strconv.Itoa(c[i])) {
			t.Fatalf("width %d: label %q does not show count %d", w, btns[i].label, c[i])
		}
		for k := 0; k < btns[i].width && x+k < w-mobileMenuPadX; k++ {
			want[x+k] = int(btns[i].act)
		}
		x += btns[i].width + gap
	}
	return want
}

func assertBarCells(t *testing.T, a *App, c [3]int) {
	t.Helper()
	w, h := a.comp.width, a.comp.height
	a.input.modals = nil
	a.panels.resetToTerminalPane()
	a.comp.renderFrame()
	pillRow, top := h-1, h-1
	if h >= minMobileMenuSpacerRows {
		pillRow, top = h-2, h-3
	}
	want := drawnBarActions(t, a, c)
	if want[0] != -1 || want[w-1] != -1 {
		t.Fatalf("width %d: a button reaches the edge column: %v", w, want)
	}
	for row := top; row < h; row++ {
		for col, act := range want {
			cell := a.comp.scr.CellAt(col, row)
			isPill := cell != nil && cell.Style.Bg != a.theme.BarBg
			if isPill != (row == pillRow && act >= 0) {
				t.Fatalf("counts %v size %dx%d cell (%d,%d): drawn as pill=%v, expected button %d on row %d", c, w, h, col, row, isPill, act, pillRow)
			}
			// The click map stays the one from the frame rendered above.
			tapAt(a, col, row)
			if got := tappedAction(a); got != act {
				t.Fatalf("counts %v size %dx%d cell (%d,%d): tap did %d, drawn button is %d", c, w, h, col, row, got, act)
			}
			a.input.modals = nil
			a.panels.focus = panelNone
		}
	}
}

// At every height the pane area and dialogs must end exactly where the bar
// starts, and the temporary mode text must sit on the same row as the pills.
func TestMobileBarRowsAtEveryHeight(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 24)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	for h := minMobileMenuRows; h <= 40; h++ {
		a.comp.width, a.comp.height = 60, h
		a.comp.scr.Resize(60, h)
		top, pillRow := h-1, h-1
		if h >= minMobileMenuSpacerRows {
			top, pillRow = h-3, h-2
		}
		lay := a.currentBentoLayout()
		if lay.bottom != uv.Rect(0, top, 60, h-top) || lay.panes.Max.Y != top || lay.mobilePanel.Max.Y != top {
			t.Fatalf("height %d: bar %v, panes %v, panel %v; bar should start at row %d", h, lay.bottom, lay.panes, lay.mobilePanel, top)
		}
		if mb := modalBounds(uv.Rect(0, 0, 60, h), true, 0, 0); mb.Max.Y != top {
			t.Fatalf("height %d: dialog %v does not end at row %d", h, mb, top)
		}
		assertBarText(t, a, top, pillRow, "SEARCH")
		a.input.prefixArmed = true
		assertBarText(t, a, top, pillRow, "PREFIX")
		a.input.prefixArmed = false
		a.input.scrollMode = true
		assertBarText(t, a, top, pillRow, "SCROLL")
		a.input.scrollMode = false
	}
}

// assertBarText checks that want is on textRow and every other bar row is blank.
func assertBarText(t *testing.T, a *App, top, textRow int, want string) {
	t.Helper()
	a.comp.renderFrame()
	for row := top; row < a.comp.height; row++ {
		text := strings.TrimSpace(drawnRowSlice(a, row, 0, a.comp.width))
		if row == textRow && !strings.Contains(text, want) {
			t.Fatalf("height %d: bar row %d shows %q, want %q", a.comp.height, row, text, want)
		}
		if row != textRow && text != "" {
			t.Fatalf("height %d %s: bar row %d should be blank, shows %q", a.comp.height, want, row, text)
		}
	}
}

func tappedAction(a *App) int {
	if b, ok := a.input.activeBoardBucket(); ok {
		for act, bucket := range triageBarTargets {
			if bucket == b {
				return int(act)
			}
		}
	}
	switch {
	case a.input.hasHubModal():
		return int(mobileActSearch)
	case a.panels.focus == panelFiles:
		return int(mobileActFiles)
	case a.panels.focus == panelChanges:
		return int(mobileActChanges)
	default:
		return -1
	}
}

// After a tap the section header and at least its first agent must be on
// screen whenever the list has room for both.
func TestTriageTapShowsSectionAgentsAtEveryHeight(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 50, 40)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	for _, c := range [][3]int{{5, 30, 6}, {30, 30, 30}, {1, 40, 1}, {3, 0, 2}} {
		setTriageAgents(a, c[0], c[1], c[2], 20)
		for h := 12; h <= 40; h++ {
			a.comp.height = h
			a.comp.scr.Resize(50, h)
			a.input.modals = nil
			for _, act := range []mobileMenuAction{mobileActDone, mobileActWorking, mobileActBlocked, mobileActDone} {
				a.panels.handleMobileBarTap(act)
				a.comp.renderFrame()
				assertSectionInView(t, a, triageBarTargets[act], fmt.Sprintf("counts %v height %d", c, h))
			}
		}
	}
}

func assertSectionInView(t *testing.T, a *App, bucket boardBucket, where string) {
	t.Helper()
	_, title := boardBucketMeta(bucket)
	lines := strings.Split(dumpScreen(a.comp.scr), "\n")
	head := -1
	for i, ln := range lines {
		if strings.Contains(ln, title+" (") {
			head = i
		}
	}
	if head < 0 {
		t.Fatalf("%s: %s header not on screen", where, title)
	}
	bm := a.input.modals[0].modal.(*boardModal)
	if len(bm.buckets[bucket]) == 0 || bm.accVisible < 3 {
		return
	}
	if below := strings.Join(lines[head+1:min(len(lines), head+3)], "\n"); !strings.Contains(below, "claude") {
		t.Fatalf("%s: jumped to %s but no agent visible:\n%s", where, title, strings.Join(lines, "\n"))
	}
}

// Random taps, keys, dialogs, resizes and agent changes must never break the
// tap rules, the one-active-pill rule, or the match between bar and Board.
func TestMobileTriageRandomUse(t *testing.T) {
	for seed := range int64(12) {
		rng := rand.New(rand.NewSource(seed)) //nolint:gosec // G404: deterministic test input
		a := seedMobileTwoPaneApp(t, 60, 24)
		initTestBG(t, &a.loop)
		a.sync.client = &modalOpsMockClient{}
		for step := range 120 {
			where := fmt.Sprintf("seed %d step %d", seed, step)
			switch rng.Intn(6) {
			case 0, 1:
				randomTriageTap(t, a, rng, where)
			case 2:
				keys := []rune{'j', 'k', 'h', 'l', '1', '2', '3', '4', '/', 'x', uv.KeyEscape, uv.KeyEnter, uv.KeyTab}
				k := keys[rng.Intn(len(keys))]
				ev := uv.KeyPressEvent{Code: k}
				if k > ' ' && k < 0x7f {
					ev.Text = string(k)
				}
				if len(a.input.modals) > 0 {
					a.input.handleEvent(ev)
				}
			case 3:
				setTriageAgents(a, rng.Intn(14), rng.Intn(14), rng.Intn(14), rng.Intn(4))
			case 4:
				openers := []func(){
					a.input.openBoardModal,
					func() { a.input.openHubModal(hubTabSearch) },
					func() { a.input.openActivityModal(activityTabErrors) },
					a.input.openScrollSearchModal,
				}
				openers[rng.Intn(len(openers))]()
			case 5:
				a.comp.width, a.comp.height = 5+rng.Intn(75), 5+rng.Intn(30)
				a.comp.scr.Resize(a.comp.width, a.comp.height)
			}
			a.comp.renderFrame()
			assertBarAgreesWithBoard(t, a, where)
		}
	}
}

func randomTriageTap(t *testing.T, a *App, rng *rand.Rand, where string) {
	t.Helper()
	act := mobileMenuAction(rng.Intn(6)) //nolint:gosec // G115: 0..5
	target, isTriage := triageBarTargets[act]
	cur, expanded, top := a.input.topBoardBucket()
	a.panels.handleMobileBarTap(act)
	if !isTriage {
		return
	}
	if a.panels.focus != panelNone {
		t.Fatalf("%s: triage tap left panel focus %v", where, a.panels.focus)
	}
	got, nowExpanded, open := a.input.topBoardBucket()
	if top && cur == target && expanded {
		if a.input.hasBoardModal() {
			t.Fatalf("%s: tapping the open section did not close the Board", where)
		}
		return
	}
	if !open || got != target || !nowExpanded {
		t.Fatalf("%s: tap on bucket %d gave bucket %d expanded=%v open=%v", where, target, got, nowExpanded, open)
	}
}

func assertBarAgreesWithBoard(t *testing.T, a *App, where string) {
	t.Helper()
	btns, _, _ := currentMobileBar(a)
	active := 0
	for i := range btns {
		if btns[i].active {
			active++
		}
	}
	if active > 1 {
		t.Fatalf("%s: %d pills active at once", where, active)
	}
	for i := range a.input.modals {
		bm, ok := a.input.modals[i].modal.(*boardModal)
		if !ok || bm.filter.text != "" {
			continue
		}
		bm.refresh()
		c := mobileAgentTriageCounts(a.session)
		if c.working != len(bm.buckets[boardWorking]) || c.blocked != len(bm.buckets[boardBlocked]) || c.done != len(bm.buckets[boardDone]) {
			t.Fatalf("%s: bar %+v disagrees with Board %d/%d/%d", where, c,
				len(bm.buckets[boardWorking]), len(bm.buckets[boardBlocked]), len(bm.buckets[boardDone]))
		}
	}
}
