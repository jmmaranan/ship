package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestKittyAlternateKeysUnshiftedVsShifted(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 100, 30
	a.comp.scr.Resize(100, 30)
	a.cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+[", Action: "scroll_mode"},
		{Key: "prefix+{", Action: "stack_prev"},
		{Key: "prefix+/", Action: "search_scrollback"},
		{Key: "prefix+?", Action: "open_help"},
		{Key: "prefix+5", Action: actSelectTab, Args: map[string]string{"index": "5"}},
		{Key: "prefix+%", Action: actSplitRight},
		{Key: "prefix+8", Action: actSelectTab, Args: map[string]string{"index": "8"}},
		{Key: "prefix+*", Action: "toggle_pin"},
		{Key: "prefix+9", Action: actSelectTab, Args: map[string]string{"index": "9"}},
		{Key: "prefix+(", Action: actPrevSpace},
	}
	km := compileKeymap("ctrl+b", a.cfg.Keybinds)

	unshifted := []struct {
		ev   uv.KeyPressEvent
		want string
	}{
		{uv.KeyPressEvent{Code: '[', Mod: 0, ShiftedCode: '{', Text: "["}, "scroll_mode"},
		{uv.KeyPressEvent{Code: '/', Mod: 0, ShiftedCode: '?', Text: "/"}, "search_scrollback"},
		{uv.KeyPressEvent{Code: '5', Mod: 0, ShiftedCode: '%', Text: "5"}, actSelectTab},
		{uv.KeyPressEvent{Code: '8', Mod: 0, ShiftedCode: '*', Text: "8"}, actSelectTab},
		{uv.KeyPressEvent{Code: '9', Mod: 0, ShiftedCode: '(', Text: "9"}, actSelectTab},
	}
	for _, tc := range unshifted {
		kb, ok := km.matchPrefixed(tc.ev)
		if !ok || kb.Action != tc.want {
			t.Fatalf("unshifted Kitty key %+v -> (%q, %v), want %q", tc.ev, kb.Action, ok, tc.want)
		}
	}

	// Shifted Kitty '[' still matches stack_prev.
	shifted := uv.KeyPressEvent{Code: '[', Mod: uv.ModShift, ShiftedCode: '{', Text: "{"}
	if kb, ok := km.matchPrefixed(shifted); !ok || kb.Action != "stack_prev" {
		t.Fatalf("shifted Kitty '[' -> (%q, %v), want stack_prev", kb.Action, ok)
	}
}

func TestScrollModeUXBadgeAltRefusalAndWheel(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.StatusBar = false
	a.cfg.SidebarVisible = false
	a.cfg.ScrollbackLines = 200
	a.comp.width, a.comp.height = 80, 20
	a.comp.scr.Resize(80, 20)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Argv: []string{"bash"}}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	rt := newPaneRuntime(a, "t1", 78, 15)
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	var sb strings.Builder
	for i := range 80 {
		fmt.Fprintf(&sb, "line %02d\r\n", i)
	}
	if _, err := rt.vt.Write([]byte(sb.String())); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	a.comp.renderFrame()

	// Entering scroll_mode clears panelFocus and shows SCROLL badge even with StatusBar=false.
	a.panels.focus = panelSpaces
	if _, err := a.dispatchAction("scroll_mode", nil); err != nil {
		t.Fatal(err)
	}
	if !a.input.scrollMode || a.panels.focus != panelNone {
		t.Fatalf("scroll_mode=%v focus=%v, want (true, panelNone)", a.input.scrollMode, a.panels.focus)
	}
	a.comp.renderFrame()
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "SCROLL") {
		t.Fatalf("missing SCROLL badge on pane header when StatusBar=false:\n%s", txt)
	}

	// k / Ctrl+U / j / Ctrl+D / g / G scroll cleanly.
	assertScrollModeKeysAndWheel(t, a, rt)
}

func assertScrollModeKeysAndWheel(t *testing.T, a *App, rt *paneRuntime) {
	t.Helper()
	a.input.handleScrollModeKey(uv.KeyPressEvent{Code: 'k', Text: "k"})
	if rt.vt.ScrollOffset() != 1 {
		t.Fatalf("k offset=%d, want 1", rt.vt.ScrollOffset())
	}
	a.input.handleScrollModeKey(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	off := rt.vt.ScrollOffset()
	if off <= 1 {
		t.Fatalf("Ctrl+U did not scroll up: %d", off)
	}
	a.comp.renderFrame()
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, fmt.Sprintf("SCROLL +%d", off)) {
		t.Fatalf("missing SCROLL +%d badge:\n%s", off, txt)
	}
	a.input.handleScrollModeKey(uv.KeyPressEvent{Code: 'd', Mod: uv.ModCtrl})
	if rt.vt.ScrollOffset() >= off {
		t.Fatalf("Ctrl+D did not scroll down: got=%d prev=%d", rt.vt.ScrollOffset(), off)
	}
	a.input.handleScrollModeKey(uv.KeyPressEvent{Code: 'g', Text: "g"})
	if rt.vt.ScrollOffset() <= 0 {
		t.Fatalf("g did not scroll to top: %d", rt.vt.ScrollOffset())
	}
	a.input.handleScrollModeKey(uv.KeyPressEvent{Code: 'g', Mod: uv.ModShift, ShiftedCode: 'G', Text: "G"})
	if rt.vt.ScrollOffset() != 0 {
		t.Fatalf("G did not jump to bottom: %d", rt.vt.ScrollOffset())
	}
	assertScrollModeWheelAndAltRefusal(t, a, rt)
}

func assertScrollModeWheelAndAltRefusal(t *testing.T, a *App, rt *paneRuntime) {
	t.Helper()
	// Wheel in scroll_mode scrolls VT even when mouse tracking is enabled.
	if _, err := rt.vt.Write([]byte("\x1b[?1000h")); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: 10, Y: 6, Button: uv.MouseWheelUp})
	if rt.vt.ScrollOffset() <= 0 {
		t.Fatalf("wheel up in scroll_mode did not scroll mouse-tracking pane: offset=%d", rt.vt.ScrollOffset())
	}

	// Esc exits scroll_mode and resets offset to 0.
	a.input.handleScrollModeKey(uv.KeyPressEvent{Code: uv.KeyEscape})
	if a.input.scrollMode || rt.vt.ScrollOffset() != 0 {
		t.Fatalf("Esc left scrollMode=%v offset=%d", a.input.scrollMode, rt.vt.ScrollOffset())
	}

	// Alt-screen refuses scroll_mode cleanly with toast.
	if _, err := rt.vt.Write([]byte("\x1b[?1049h")); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	if _, err := a.dispatchAction("scroll_mode", nil); err != nil {
		t.Fatal(err)
	}
	if a.input.scrollMode || !a.toast.isError || !strings.Contains(a.toast.text, "alternate screen") {
		t.Fatalf("alt-screen scroll_mode not refused cleanly: mode=%v err=%v toast=%q", a.input.scrollMode, a.toast.isError, a.toast.text)
	}
}

func TestCompactTabAndStackLabels(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	devName := "ship2-dev"
	terms := []ship.Terminal{
		{Address: "t1", State: "live", Argv: []string{"agy"}},
		{Address: "t2", State: "live", Name: &devName},
		{Address: "t3", State: "live", Argv: []string{"/bin/bash"}},
		{Address: "t4", State: "live", Argv: []string{"/bin/bash"}},
	}
	for i := 6; i <= 10; i++ {
		terms = append(terms, ship.Terminal{Address: fmt.Sprintf("t%d", i), State: "live", Argv: []string{"/bin/bash"}})
	}
	a.session.ApplyInitial(0, terms)
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	a.session.CreateTabWithID("", "sp1", "tb2", "2", "t2")
	a.session.CreateTabWithID("", "sp1", "tb3", "3", "t3")
	a.session.CreateTabWithID("", "sp1", "tb4", "docs", "t4")
	a.session.CreateTabWithID("", "sp1", "tb5", "5", "")
	for i := 6; i <= 10; i++ {
		a.session.CreateTabWithID("", "sp1", fmt.Sprintf("tb%d", i), fmt.Sprintf("%d", i), fmt.Sprintf("t%d", i))
	}
	md, _ := a.session.Doc("")
	tabs := md.Doc.Spaces[0].Tabs
	want := []struct {
		idx  int
		want string
	}{
		{0, "1:agy"},
		{1, "2:ship2-dev"},
		{2, "3:bash"},
		{3, "4:docs"},
		{4, "5"},
		{9, "bash"},
	}
	for _, tc := range want {
		if got := a.comp.segmentedTabLabel("", &tabs[tc.idx], tc.idx, false, false); got != tc.want {
			t.Fatalf("tab %d label=%q, want %q", tc.idx+1, got, tc.want)
		}
	}
	if got := a.comp.segmentedTabLabel("", &tabs[0], 0, true, true); got != "1:agy ⤢" {
		t.Fatalf("zoomed active tab 1 label=%q, want %q", got, "1:agy ⤢")
	}

	// Stack labels: s1:agy, s2:ship2-dev, s3:bash, explicit title s1:paired.
	stDoc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID:   "sp1",
		Name: "work",
		Tabs: []ship.Tab{{
			ID: "tb1",
			Root: &ship.Node{
				ID:     "st",
				Type:   ship.NodeStack,
				Active: "n1",
				Children: []*ship.Node{
					{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
					{ID: "n2", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
					{ID: "n3", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t3"}},
					{ID: "n4", Type: ship.NodeBlock, Title: "paired", Content: &ship.NodeContent{Terminal: "t1"}},
				},
			},
		}},
	}}}
	for _, tc := range []struct {
		id   string
		num  int
		want string
	}{
		{"n1", 1, "s1:agy"},
		{"n2", 2, "s2:ship2-dev"},
		{"n3", 3, "s3:bash"},
		{"n4", 1, "s1:paired"},
	} {
		if got := a.comp.stackMemberLabel(&stDoc, "", tc.id, tc.num); got != tc.want {
			t.Fatalf("stackMemberLabel(%s,%d)=%q, want %q", tc.id, tc.num, got, tc.want)
		}
	}
}
