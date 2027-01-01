package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

// reviewGroupedCards builds one card slice with groups[i] cards in workspace i.
func reviewGroupedCards(groups []int) []boardCard {
	var cards []boardCard
	for g, n := range groups {
		for range n {
			name := fmt.Sprintf("ws%d", g)
			cards = append(cards, boardCard{addr: fmt.Sprintf("a%d", len(cards)), spaceKey: name, spaceName: name, spaceLabel: name})
		}
	}
	return cards
}

func reviewGroupedLayouts(groups []int, viewH int) map[string]boardVisualLayout {
	cards := reviewGroupedCards(groups)
	rows := make([]boardAccRow, 0, len(cards)+int(boardBucketCount))
	rows = append(rows, boardAccRow{isHeader: true}, boardAccRow{isHeader: true, bucket: boardWorking})
	for i := range cards {
		rows = append(rows, boardAccRow{bucket: boardWorking, cardIdx: i, spaceKey: cards[i].spaceKey, spaceLabel: cards[i].spaceLabel})
	}
	rows = append(rows, boardAccRow{isHeader: true, bucket: boardDone}, boardAccRow{isHeader: true, bucket: boardIdle})
	colH, accH := columnCardHeight(viewH), accordionCardHeight(viewH)
	return map[string]boardVisualLayout{
		"column":    buildColumnLayout(cards, colH, showBoardWsHeaders(viewH, colH)),
		"accordion": buildAccordionLayoutOpts(rows, accH, showBoardWsHeaders(viewH, accH)),
	}
}

var reviewGroupings = [][]int{{3, 3, 3}, {1, 1, 1, 1, 1, 1}, {6, 1, 2}, {1, 8}, {12}}

// A drag must come to rest on a status header, a card or a workspace subheader,
// and the next redraw must leave the view there.
func TestBoardDragRestsOnStopAndRedrawKeepsIt(t *testing.T) {
	for _, groups := range reviewGroupings {
		for viewH := 1; viewH <= 28; viewH++ {
			for name, lay := range reviewGroupedLayouts(groups, viewH) {
				if err := checkBoardDragStops(&lay, viewH); err != nil {
					t.Errorf("%s groups=%v height=%d: %v", name, groups, viewH, err)
				}
			}
		}
	}
}

func checkBoardDragStops(lay *boardVisualLayout, viewH int) error {
	stops := make(map[int]bool, len(lay.spans))
	for _, sp := range lay.spans {
		stops[sp.revealLine] = true
	}
	maxScroll := boardMaxScroll(lay, viewH)
	for want := 0; want <= maxScroll; want++ {
		rest := snapBoardScroll(want, lay, -1, maxScroll)
		if !stops[rest] {
			return fmt.Errorf("drag to line %d rests on blank line %d", want, rest)
		}
		cursor := boardCursorForScroll(0, rest, lay, viewH)
		if got := clampBoardScroll(cursor, rest, lay, viewH); got != rest {
			return fmt.Errorf("drag rests on line %d, redraw moves to %d", rest, got)
		}
	}
	return nil
}

// reviewBoardApp opens the Board with spaces[i] working agents in workspace i.
func reviewBoardApp(t *testing.T, mode string, w, h int, spaces []int) (*App, *boardModal) {
	t.Helper()
	cfg := ship.DefaultConfig()
	cfg.LayoutMode = mode
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	var terms []ship.Terminal
	for s, n := range spaces {
		for i := range n {
			addr := fmt.Sprintf("s%dx%d", s, i)
			terms = append(terms, ship.Terminal{
				Address: addr, Name: strPtr("N" + addr), State: "live", Argv: []string{"claude"},
				Status: &ship.Status{State: triageWorking},
			})
		}
	}
	a.session.ApplyInitial(0, terms)
	for s, n := range spaces {
		a.session.CreateSpaceWithIDs("", fmt.Sprintf("sp%d", s), fmt.Sprintf("WS%d", s), "/tmp", fmt.Sprintf("tb%d", s), "tab", fmt.Sprintf("s%dx0", s))
		for i := 1; i < n; i++ {
			if _, err := a.session.SplitFocused(ship.NodeRow, fmt.Sprintf("s%dx%d", s, i)); err != nil {
				t.Fatal(err)
			}
		}
	}
	a.session.SelectSpace("", "sp0")
	a.input.openBoardModal()
	bm := a.input.modals[0].modal.(*boardModal)
	bm.jumpToBucket(int(boardWorking))
	a.comp.renderFrame()
	return a, bm
}

// cardsSeenPaging presses key until the list stops and counts the cards drawn.
func cardsSeenPaging(a *App, bm *boardModal, key rune) int {
	seen := make(map[string]bool)
	for range 30 {
		screen := dumpScreen(a.comp.scr)
		cards := bm.buckets[boardWorking]
		for i := range cards {
			if strings.Contains(screen, cards[i].name+" ") {
				seen[cards[i].addr] = true
			}
		}
		bm.HandleKey(uv.KeyPressEvent{Code: key})
		a.comp.renderFrame()
	}
	return len(seen)
}

func TestBoardPageKeysShowEveryCard(t *testing.T) {
	for _, tc := range []struct {
		mode string
		w, h int
	}{{layoutModeDesktop, 120, 32}, {layoutModeDesktop, 120, 25}, {layoutModeDesktop, 160, 45}, {layoutModeMobile, 60, 20}, {layoutModeMobile, 60, 24}} {
		for _, spaces := range [][]int{{7, 1, 2, 1, 1}, {6, 1, 2}, {1, 8}, {1, 1, 1, 1, 1, 1}, {3, 3, 3}} {
			a, bm := reviewBoardApp(t, tc.mode, tc.w, tc.h, spaces)
			want := len(bm.buckets[boardWorking])
			if got := cardsSeenPaging(a, bm, uv.KeyPgDown); got != want {
				t.Errorf("%s %dx%d spaces=%v PgDn showed %d of %d cards", tc.mode, tc.w, tc.h, spaces, got, want)
			}
			if got := cardsSeenPaging(a, bm, uv.KeyPgUp); got != want {
				t.Errorf("%s %dx%d spaces=%v PgUp showed %d of %d cards", tc.mode, tc.w, tc.h, spaces, got, want)
			}
		}
	}
}

// boardRowOf returns the drawn row holding text inside the Board box.
func boardRowOf(a *App, bm *boardModal, text string) string {
	box := bm.Bounds(uv.Rect(0, 0, a.comp.width, a.comp.height))
	for y := box.Min.Y + 1; y < box.Max.Y-1; y++ {
		if row := drawnRowSlice(a, y, box.Min.X, box.Max.X); strings.Contains(row, text) {
			return row
		}
	}
	return ""
}

// A card names its workspace on its own row exactly while its subheader is
// scrolled away, also when the workspace name is too long to fit in full.
func TestBoardCardNamesWorkspaceOnlyWhileSubheaderIsHidden(t *testing.T) {
	for _, tc := range []struct {
		mode string
		w, h int
	}{{layoutModeDesktop, 110, 24}, {layoutModeDesktop, 120, 24}, {layoutModeDesktop, 160, 24}, {layoutModeDesktop, 100, 24}, {layoutModeMobile, 60, 20}, {layoutModeMobile, 40, 16}} {
		for _, space := range []string{"qz", "qz-persona", "qz-customer-portal-api"} {
			a, bm := reviewBoardApp(t, tc.mode, tc.w, tc.h, []int{20})
			a.session.RenameSpace("", "sp0", space)
			bm.refresh()
			a.comp.renderFrame()
			if row := boardRowOf(a, bm, "s0x19"); strings.Contains(row, "qz") {
				t.Errorf("%s %dx%d: subheader is visible, row still names the workspace: %q", tc.mode, tc.w, tc.h, row)
			}
			for range 20 {
				bm.HandleKey(uv.KeyPressEvent{Code: uv.KeyDown})
			}
			a.comp.renderFrame()
			card, ok := bm.activeCard()
			if !ok {
				continue // mobile: the cursor moved on to the next status header
			}
			row := boardRowOf(a, bm, card.localAddr)
			if !strings.Contains(row, "qz") || !strings.Contains(row, "· "+card.localAddr) {
				t.Errorf("%s %dx%d workspace %q: row does not name it: %q", tc.mode, tc.w, tc.h, space, row)
			}
		}
	}
}

// Local and remote panes can share an ID, so an unmounted remote card keeps its
// machine with or without a visible subheader, and never loses its pane ID.
func TestBoardUnmountedRemoteCardKeepsMachineAndID(t *testing.T) {
	remote := &boardCard{name: "Agent", localAddr: "t5", machine: "vps", spaceName: labelUnmounted, spaceLabel: labelUnmounted}
	for _, hidden := range []bool{false, true} {
		if got := boardCardRightID(remote, hidden, 40); !strings.Contains(got, "vps") || !strings.Contains(got, "t5") {
			t.Errorf("subheader hidden=%v: remote card shows %q, want its machine and ID", hidden, got)
		}
	}
	remote.machine = "build-server-eu-west"
	for avail := 12; avail <= 40; avail++ {
		got := boardCardRightID(remote, false, avail)
		if !strings.Contains(got, "t5") {
			t.Errorf("width %d: long machine name drops the pane ID: %q", avail, got)
		}
	}
}
