package tui

import (
	"context"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

// Ghostty reports key releases but sends held-key repeats as ordinary presses,
// so the repeats after a dismissal carry no IsRepeat marker.
func TestBacklogReviewHeldDismissKeyWithUnmarkedRepeats(t *testing.T) {
	for _, key := range []uv.Key{{Code: 'q', Text: "q"}, {Code: uv.KeyEscape}} {
		a, _, st := seedViewerApp(t, 120, 24)
		a.panels.drawerOpen = true
		a.panels.focus = panelFiles
		a.comp.renderFrame()
		// Both ways a terminal can show that it reports releases.
		a.input.handleEvent(uv.KeyboardEnhancementsEvent{Flags: 7})
		a.input.handleEvent(uv.KeyPressEvent{Code: 'j', Text: "j"})
		a.input.handleEvent(uv.KeyReleaseEvent{Code: 'j'})
		for range 6 {
			a.input.handleEvent(uv.KeyPressEvent(key))
			a.comp.renderFrame()
		}
		if got := st.inputString(); got != "" {
			t.Errorf("held %q leaked %q into the pane after dismissal", key.Code, got)
		}
		a.input.handleEvent(uv.KeyReleaseEvent(key))
		a.input.handleEvent(uv.KeyPressEvent(key))
		if st.inputString() == "" {
			t.Errorf("%q pressed again after release never reached the pane", key.Code)
		}
	}
}

func TestBacklogReviewDismissKeyUsableWithoutReleaseEvents(t *testing.T) {
	a, _, st := seedViewerApp(t, 120, 24)
	a.panels.drawerOpen = true
	a.panels.focus = panelFiles
	a.comp.renderFrame()
	a.input.handleEvent(uv.KeyPressEvent{Code: 'q', Text: "q"})
	a.comp.renderFrame()
	a.input.handleEvent(uv.KeyPressEvent{Code: 'q', Text: "q"})
	if st.inputString() != "q" {
		t.Fatalf("second q on a terminal without release events = %q, want it delivered", st.inputString())
	}
}

// The decoder copies the base-layout key over ShiftedCode, so a shifted key on
// a non-US layout must not resolve to the unshifted US key first.
func TestBacklogReviewShiftedKeysOnAlternateLayouts(t *testing.T) {
	var dec uv.EventDecoder
	cases := []struct{ name, seq, first, reject string }{
		{"dvorak shift+n", "\x1b[110:78:108;2;78u", "shift+n", "l"},
		{"azerty shift+a", "\x1b[97:65:113;2;65u", "shift+a", "q"},
		{"qwertz ctrl+shift+z", "\x1b[122:90:121;6u", "ctrl+shift+z", "ctrl+y"},
		{"qwertz shift+7", "\x1b[55:47:55;2;47u", "/", "7"},
		{"us shift+n", "\x1b[110:78;2;78u", "shift+n", "n"},
	}
	for _, tc := range cases {
		_, ev := dec.Decode([]byte(tc.seq))
		kp, ok := ev.(uv.KeyPressEvent)
		if !ok {
			t.Fatalf("%s decoded to %T", tc.name, ev)
		}
		cands := keyEventCandidates(kp)
		if len(cands) == 0 || cands[0] != tc.first || slices.Contains(cands, tc.reject) {
			t.Errorf("%s candidates = %v, want %q first and no %q", tc.name, cands, tc.first, tc.reject)
		}
	}
}

func drawnContrast(a *App, y, minX, maxX int, content string) (ratio float64, ok bool) {
	for x := minX; x < maxX; x++ {
		if c := a.comp.scr.CellAt(x, y); c != nil && c.Content == content {
			return contrastRatio(c.Style.Fg, c.Style.Bg), true
		}
	}
	return 0, false
}

func TestBacklogReviewDrawnToastContrastOnMidtones(t *testing.T) {
	a, _, _ := seedViewerApp(t, 120, 24)
	for _, isErr := range []bool{false, true} {
		for v := 0x60; v <= 0xa0; v++ {
			grey := color.RGBA{R: uint8(v), G: uint8(v), B: uint8(v), A: 255}
			a.pal.SurfaceHi, a.theme.RedSubtle = grey, grey
			a.showToastNow("XYZZY", isErr)
			a.comp.renderFrame()
			ratio, ok := drawnContrast(a, a.comp.height-1, 60, 120, "Z")
			if !ok {
				t.Fatalf("toast not drawn:\n%s", dumpScreen(a.comp.scr))
			}
			if ratio < 4.5 {
				t.Fatalf("toast (error=%v) on grey %#x drawn at %.2f:1, want >= 4.5", isErr, v, ratio)
			}
		}
	}
}

func TestBacklogReviewDrawnInactiveTabAndStackContrast(t *testing.T) {
	doc := &ship.LayoutDoc{Spaces: []ship.Space{{ID: "s1", Name: "ws", Tabs: []ship.Tab{
		{ID: "tb1", Name: "one", Root: &ship.Node{ID: "tb1", Type: ship.NodeStack, Active: "n1", Children: []*ship.Node{
			{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
			{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
		}}},
		{ID: "tb2", Name: "QQQ", Root: &ship.Node{ID: "tb2", Type: ship.NodeRow, Children: []*ship.Node{
			{ID: "n3", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3"}},
		}}},
	}}}}
	a := seedStackDocApp(t, doc, []ship.Terminal{
		{Address: "t1", State: "live", Name: strPtr("alpha")},
		{Address: "t2", State: "live", Name: strPtr("WWW")},
		{Address: "t3", State: "live", Name: strPtr("gamma")},
	})
	// tokyo_night_day, the built-in palette that used to fall below 3.0.
	a.pal = ship.Palette{
		Name: "tokyo_night_day", Bg: rgbC(0xe1e2e7), Surface: rgbC(0xd5d6db), SurfaceHi: rgbC(0xc8c9ce), Border: rgbC(0xa8aecb),
		Focus: rgbC(0xb15c00), Accent: rgbC(0x2e7de9), Text: rgbC(0x3760bf), Subtext: rgbC(0x6172b0), Muted: rgbC(0x848cb5),
		Green: rgbC(0x587539), Yellow: rgbC(0x8c6c3e), Red: rgbC(0xf52a65), Blue: rgbC(0x2e7de9),
	}
	a.theme = deriveTheme(&a.pal)
	a.comp.renderFrame()
	for _, want := range []string{"Q", "W"} {
		found := false
		for y := range 8 {
			if ratio, ok := drawnContrast(a, y, 0, 100, want); ok {
				found = true
				if ratio < 3.0 {
					t.Errorf("inactive label %q drawn at %.2f:1, want >= 3.0", want, ratio)
				}
			}
		}
		if !found {
			t.Fatalf("inactive label %q not drawn:\n%s", want, dumpScreen(a.comp.scr))
		}
	}
}

func TestBacklogReviewRenameSurvivesStaleMachineList(t *testing.T) {
	list := func(name string) []ship.Machine {
		return []ship.Machine{{ID: "m1", Name: name, Target: "ssh://box", State: machineStateConn}}
	}
	mc := &machinesR2MockClient{listResp: list("old")}
	a, mm := setupMachinesR2App(t, mc)
	t.Cleanup(func() {
		a.timers.stopAll()
		for _, rt := range a.runtimes {
			rt.close()
		}
	})
	// One reply has already been superseded, which uses up the re-fetch allowance.
	a.sync.fetchMachines()
	a.sync.fetchMachines()
	a.sync.finishFetchMachines(list("old"), nil)
	a.sync.pendingCloses = map[string]bool{"old/t5": true}
	mm.mutGen++
	mm.finishRename(mm.mutGen, mm.formSeq, "old", "new", nil)
	// The list requested before the rename lands now and still says "old".
	a.sync.finishFetchMachines(list("old"), nil)
	for _, m := range a.session.Machines() {
		if m.Name == "old" {
			t.Fatal("machine list requested before the rename reverted it")
		}
	}
	if !a.sync.pendingCloses["new/t5"] || len(a.sync.pendingCloses) != 1 {
		t.Fatalf("pending closes after rename = %v, want only new/t5", a.sync.pendingCloses)
	}
	mc.mu.Lock()
	mc.listResp = list("new")
	mc.mu.Unlock()
	waitBGAll(a)
}

func TestBacklogReviewScrollSearchReanchorsAfterResize(t *testing.T) {
	a, _, _ := seedViewerApp(t, 120, 24)
	var buf strings.Builder
	for i := range 200 {
		mark := "filler"
		if i%40 == 0 {
			mark = "HIT"
		}
		fmt.Fprintf(&buf, "row%03d %s %s\r\n", i, strings.Repeat("x", 70), mark)
	}
	rt := a.runtimes["t1"]
	if _, err := rt.vt.Write([]byte(buf.String())); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	a.comp.renderFrame()
	if _, err := a.dispatchAction("search_scrollback", nil); err != nil {
		t.Fatal(err)
	}
	m := a.input.modals[0].modal.(*scrollSearchModal)
	for _, r := range "HIT" {
		a.input.handleKeyPress(uv.KeyPressEvent{Code: r, Text: string(r)})
	}
	a.comp.renderFrame()
	if m.curIdx < 0 {
		t.Fatal("no current match before the resize")
	}
	// Move to an older match so the reflow shifts it a long way.
	for range 2 {
		a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	}
	a.comp.renderFrame()
	for _, width := range []int{90, 70, 120} {
		a.comp.handleWindowResize(width, 20)
		a.comp.renderFrame()
		row, ok := m.curAbsRow()
		if !ok {
			t.Fatalf("width %d: current match lost after the pane reflowed", width)
		}
		if !slices.ContainsFunc(rt.vt.Search("HIT"), func(sm vt.SearchMatch) bool { return sm.AbsRow == row }) {
			t.Fatalf("width %d: current match points at row %d, which holds no match", width, row)
		}
		top := rt.vt.ViewportTopAbsRow()
		if _, rows := rt.vt.Size(); row < top || row >= top+rows {
			t.Fatalf("width %d: current match row %d is outside the viewport %d..%d", width, row, top, top+rows-1)
		}
	}
}

func TestBacklogReviewSpacesRevealsActiveFirstOthersRow(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	t.Cleanup(a.timers.stopAll)
	a.cfg.SidebarVisible = true
	a.comp.width, a.comp.height = 120, 24
	a.comp.scr.Resize(120, 24)
	terms := make([]ship.Terminal, 0, 8)
	for i := range 8 {
		argv := []string{"bash"}
		if i >= 2 && i < 5 {
			argv = []string{"claude"}
		}
		terms = append(terms, ship.Terminal{Address: fmt.Sprintf("t%d", i), State: "live", Argv: argv})
	}
	a.session.ApplyInitial(0, terms)
	for i := range 8 {
		id := fmt.Sprintf("sp%d", i)
		a.session.CreateSpaceWithIDs("", id, "space-"+id, "/tmp", fmt.Sprintf("tb%d", i), "1", fmt.Sprintf("t%d", i))
		if i < 2 {
			a.session.SetSpacePinned("", id, true)
		}
	}
	a.panels.focus = panelNone
	a.session.SelectSpace("", "sp2")
	a.comp.renderFrame()
	side := a.currentBentoLayout().side
	if findRowInBox(a, side, "space-sp2") < 0 {
		t.Fatalf("active first OTHERS space is not visible:\n%s", dumpScreen(a.comp.scr))
	}
}

func TestBacklogReviewLauncherHeaderAlignment(t *testing.T) {
	a := setupOpsTestApp(t, &modalOpsMockClient{})
	t.Cleanup(a.timers.stopAll)
	if _, err := a.dispatchAction("open_launcher", nil); err != nil {
		t.Fatal(err)
	}
	waitBGAll(a)
	m := a.input.modals[0].modal.(*launcherModal)
	a.comp.renderFrame()
	full := uv.Rect(0, 0, a.comp.width, a.comp.height)
	inner := modalInnerRect(full, m.Bounds(full))
	hdr := drawnRowSlice(a, inner.Min.Y, inner.Min.X, inner.Max.X)
	if m.loading || !strings.HasPrefix(hdr, " Launch Template ") || strings.Contains(hdr, "loading") {
		t.Fatalf("loaded launcher header = %q (loading=%v), want the title one column in", hdr, m.loading)
	}
}

// endedLoopContext finishes the queued request and then ends the loop at the
// moment Execute starts waiting, so the reply and the exit are both ready.
type endedLoopContext struct {
	context.Context
	app *App
}

func (c endedLoopContext) Done() <-chan struct{} {
	c.app.loop.drainPosts()
	c.app.loop.doneOnce.Do(func() { close(c.app.loop.done) })
	return nil
}

func TestBacklogReviewExecuteKeepsReplyWhenLoopEnds(t *testing.T) {
	for range 40 {
		a := newTestAppInternal(t, ship.DefaultConfig())
		_, runCancel, bgCancel := a.loop.beginRun(context.Background())
		_, err := a.Execute(endedLoopContext{context.Background(), a}, ship.ControlRequest{Op: "status"})
		a.loop.closeAndCancelBG(bgCancel)
		a.loop.finishRun(runCancel)
		if err != nil {
			t.Fatalf("completed request lost its reply when the loop ended: %v", err)
		}
	}
}

// Every dialog that Esc closes must arm the repeat guard, whichever way it
// closes itself.
func TestBacklogReviewEveryDialogArmsRepeatGuard(t *testing.T) {
	for _, action := range []string{
		"command_palette", "open_settings", "open_help", "open_launcher", "open_machines",
		"toggle_board", "open_notifications", "rename_space", "rename_tab", "rename_pane", "search_scrollback",
	} {
		a, _, st := seedViewerApp(t, 120, 30)
		initTestBG(t, &a.loop)
		a.sync.client = &modalOpsMockClient{}
		if _, err := a.dispatchAction(action, nil); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if len(a.input.modals) == 0 {
			t.Fatalf("%s opened no dialog", action)
		}
		a.comp.renderFrame()
		for i := range 8 {
			a.input.handleEvent(uv.KeyPressEvent{Code: uv.KeyEscape, IsRepeat: i > 0})
			a.comp.renderFrame()
		}
		if got := st.inputString(); len(a.input.modals) != 0 || got != "" {
			t.Errorf("%s: %d dialogs left, marked Esc repeats leaked %q into the pane", action, len(a.input.modals), got)
		}
		waitBGAll(a)
	}
}
