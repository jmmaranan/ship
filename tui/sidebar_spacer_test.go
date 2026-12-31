package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestSidebarSpacesAndHerdSectionSpacersSkipAndNoOpClick(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.SidebarVisible = true
	a.panels.spacesFolded = false
	a.panels.herdFolded = false
	a.comp.width, a.comp.height = 120, 40
	a.comp.scr.Resize(120, 40)

	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_pin", Name: strPtr("PinAgent"), State: "live", Argv: []string{"claude"}, Labels: map[string]string{ship.LabelPinned: "1"}},
		{Address: "t_agt", Name: strPtr("WorkAgent"), State: "live", Argv: []string{"agy"}},
		{Address: "t_shl", Name: strPtr("Bash"), State: "live", Argv: []string{"/bin/bash"}},
	})
	a.session.CreateSpaceWithIDs("", "sp_pin", "pinned-ws", "/tmp", "tb1", "1", "t_pin")
	a.session.CreateSpaceWithIDs("", "sp_oth", "other-ws", "/tmp", "tb2", "1", "t_shl")
	a.session.SetSpacePinned("", "sp_pin", true)
	a.comp.renderFrame()

	lay := a.currentBentoLayout()
	// SPACES: blank spacer row directly above OTHERS.
	othersY := findRowInBox(a, lay.side, "OTHERS")
	if othersY < 2 {
		t.Fatalf("SPACES missing OTHERS header:\n%s", dumpScreen(a.comp.scr))
	}
	if sp := strings.TrimSpace(drawnRowSlice(a, othersY-1, lay.side.Min.X+1, lay.side.Max.X-1)); sp != "" {
		t.Fatalf("expected blank spacer above SPACES OTHERS at y=%d, got %q", othersY-1, sp)
	}
	// Clicking the SPACES spacer is a safe no-op (keeps focus & group states intact).
	a.panels.focus = panelNone
	a.input.handleMouseClick(uv.MouseClickEvent{X: lay.side.Min.X + 4, Y: othersY - 1, Button: uv.MouseLeft})
	if a.panels.focus != panelNone || a.panels.spaces.groupCollapsed[spacesGrpOthers] {
		t.Fatalf("clicking SPACES spacer mutated state: focus=%v collapsed=%v", a.panels.focus, a.panels.spaces.groupCollapsed[spacesGrpOthers])
	}
	// Navigating j through SPACES lands directly on OTHERS without landing on any spacer.
	a.panels.focus = panelSpaces
	a.panels.spaces.setCursor(a.panels.spaces.buildRows(a.panels.sidebarSpacesList()), 1) // sp_pin
	a.panels.handleKey(uv.KeyPressEvent{Code: 'j', Text: "j"})
	spRows := a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	if cur := a.panels.cursor[panelSpaces]; spRows[cur].kind != spacesRowGroup || spRows[cur].groupKey != spacesGrpOthers {
		t.Fatalf("j in SPACES did not land on OTHERS header: cur=%d row=%+v", cur, spRows[cur])
	}

	// HERD: blank spacer rows directly above AGENTS and TERMINALS.
	agentsY := findRowInBox(a, lay.side, "AGENTS")
	termsY := findRowInBox(a, lay.side, "TERMINALS")
	if agentsY < 2 || termsY < 2 {
		t.Fatalf("HERD missing AGENTS/TERMINALS headers (agentsY=%d termsY=%d):\n%s", agentsY, termsY, dumpScreen(a.comp.scr))
	}
	for _, tc := range []struct {
		name string
		y    int
	}{{"AGENTS", agentsY}, {"TERMINALS", termsY}} {
		if sp := strings.TrimSpace(drawnRowSlice(a, tc.y-1, lay.side.Min.X+1, lay.side.Max.X-1)); sp != "" {
			t.Fatalf("expected blank spacer above HERD %s at y=%d, got %q", tc.name, tc.y-1, sp)
		}
	}
	// Clicking the HERD spacer above TERMINALS is a safe no-op.
	a.panels.focus = panelNone
	a.input.handleMouseClick(uv.MouseClickEvent{X: lay.side.Min.X + 4, Y: termsY - 1, Button: uv.MouseLeft})
	if a.panels.focus != panelNone || a.panels.herdGroupCollapsed[groupKeyTerminals] {
		t.Fatalf("clicking HERD spacer mutated state: focus=%v collapsed=%v", a.panels.focus, a.panels.herdGroupCollapsed[groupKeyTerminals])
	}
	// Zero pinned spaces -> NO group headers and NO spacer rows in SPACES.
	a.session.SetSpacePinned("", "sp_pin", false)
	a.comp.renderFrame()
	if findRowInBox(a, lay.side, "OTHERS") >= 0 {
		t.Fatal("SPACES showed OTHERS header with 0 pinned spaces")
	}
}

func TestSidebarSpacerScrollWheelAndEndAndUnfocusedActive(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.cfg.SidebarVisible = true
	a.panels.spacesFolded = false
	a.panels.herdFolded = false
	a.comp.width, a.comp.height = 120, 18
	a.comp.scr.Resize(120, 18)

	// HERD with 2 spacers (PINNED, AGENTS, TERMINALS) + enough items to scroll.
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_p1", Name: strPtr("Pin1"), State: "live", Argv: []string{"claude"}, Labels: map[string]string{ship.LabelPinned: "1"}},
		{Address: "t_a1", Name: strPtr("Agt1"), State: "live", Argv: []string{"agy"}},
		{Address: "t_a2", Name: strPtr("Agt2"), State: "live", Argv: []string{"agy"}},
		{Address: "t_s1", Name: strPtr("Shl1"), State: "live", Argv: []string{"/bin/bash"}},
		{Address: "t_s2", Name: strPtr("Shl2"), State: "live", Argv: []string{"/bin/bash"}},
		{Address: "t_s3", Name: strPtr("Shl3"), State: "live", Argv: []string{"/bin/bash"}},
	})
	a.session.CreateSpaceWithIDs("", "sp_p", "pin", "/tmp", "tb1", "1", "t_p1")
	a.session.CreateSpaceWithIDs("", "sp_o1", "oth1", "/tmp", "tb2", "1", "t_s1")
	a.session.CreateSpaceWithIDs("", "sp_o2", "oth2", "/tmp", "tb3", "1", "t_s2")
	a.session.CreateSpaceWithIDs("", "sp_o3", "oth3", "/tmp", "tb4", "1", "t_s3")
	a.session.SetSpacePinned("", "sp_p", true)
	a.comp.renderFrame()

	// Focused HERD: G/End reaches last row with zero "more" indicator & zero empty bottom row.
	a.panels.focus = panelHerd
	a.panels.handleKey(uv.KeyPressEvent{Code: uv.KeyEnd})
	a.comp.renderFrame()
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "Shl3") || strings.Contains(txt, "↓ +") {
		t.Fatalf("HERD End did not show last item cleanly with 0 more:\n%s", txt)
	}

	// Wheel-up from last row (focused) reaches row 0 (PINNED) without snapping back!
	for range 12 {
		a.input.handleMouseWheel(uv.MouseWheelEvent{X: 10, Y: 14, Button: uv.MouseWheelUp})
		a.comp.renderFrame()
	}
	if a.panels.herdScroll.offset != 0 {
		t.Fatalf("HERD wheel-up with cursor on last row did not reach 0: offset=%d", a.panels.herdScroll.offset)
	}
	// Wheel-down reaches last item with more==0.
	for range 12 {
		a.input.handleMouseWheel(uv.MouseWheelEvent{X: 10, Y: 14, Button: uv.MouseWheelDown})
		a.comp.renderFrame()
	}
	if txt := dumpScreen(a.comp.scr); !strings.Contains(txt, "Shl3") {
		t.Fatalf("HERD wheel-down did not reach last item Shl3:\n%s", txt)
	}
	// Unfocused panel: focusing terminal t_s3 keeps t_s3 visible on screen.
	a.panels.focus = panelNone
	a.panels.herdScroll.offset = 0
	_ = a.session.FocusTerminal("t_s3")
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "Shl3") {
		t.Fatalf("unfocused HERD did not keep active t_s3 visible:\n%s", dumpScreen(a.comp.scr))
	}

	// Verify exact +N more count & panelMaxStart math on SPACES with 1 spacer.
	spRows := a.panels.spaces.buildRows(a.panels.sidebarSpacesList())
	isSpGrp := func(i int) bool { return spRows[i].kind == spacesRowGroup }
	end, more := panelVisualFit(0, len(spRows), 4, isSpGrp)
	if end+more != len(spRows) || more <= 0 {
		t.Fatalf("SPACES panelVisualFit mismatch: total=%d end=%d more=%d", len(spRows), end, more)
	}
	ms := panelMaxStart(len(spRows), 4, isSpGrp)
	if endMax, moreMax := panelVisualFit(ms, len(spRows), 4, isSpGrp); endMax != len(spRows) || moreMax != 0 {
		t.Fatalf("SPACES panelMaxStart=%d did not reach end: end=%d more=%d total=%d", ms, endMax, moreMax, len(spRows))
	}
	// Wheel-up from last row in SPACES reaches offset 0 cleanly.
	a.panels.focus = panelSpaces
	a.panels.spaces.setCursor(spRows, len(spRows)-1)
	a.comp.renderFrame()
	for range 10 {
		a.input.handleMouseWheel(uv.MouseWheelEvent{X: 10, Y: 4, Button: uv.MouseWheelUp})
		a.comp.renderFrame()
	}
	if a.panels.spacesScroll.offset != 0 {
		t.Fatalf("SPACES wheel-up with cursor on last row did not reach 0: offset=%d", a.panels.spacesScroll.offset)
	}
}

func findRowInBox(a *App, box uv.Rectangle, substr string) int {
	for y := box.Min.Y; y < box.Max.Y; y++ {
		if strings.Contains(drawnRowSlice(a, y, box.Min.X, box.Max.X), substr) {
			return y
		}
	}
	return -1
}
