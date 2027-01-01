package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestMobileBarDismissesAllNonHubModalsAndRestoresScrollSearch(t *testing.T) {
	openCases := []struct {
		name   string
		action string
	}{
		{"launcher", "open_launcher"},
		{"machines", "open_machines"},
		{"rename", "rename_space"},
		{"scroll_search", "search_scrollback"},
	}
	for _, tc := range openCases {
		assertMobileBarOverNonHubModal(t, tc.name, tc.action, "FILES", panelFiles, false)
		assertMobileBarOverNonHubModal(t, tc.name, tc.action, "SEARCH", panelNone, true)
	}
}

func assertMobileBarOverNonHubModal(t *testing.T, modalName, openAct, btnLbl string, wantPanel panelID, wantHub bool) {
	t.Helper()
	a := seedMobileTwoPaneApp(t, 60, 20)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	a.cfg.ScrollbackLines = 100
	rt := a.runtimes["t1"]
	var sb strings.Builder
	for i := range 60 {
		if i == 2 {
			sb.WriteString("NEEDLE_TOP\r\n")
		} else {
			fmt.Fprintf(&sb, "line %02d\r\n", i)
		}
	}
	if _, err := rt.vt.Write([]byte(sb.String())); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	rt.vt.ScrollToBottom()
	origOff := rt.vt.ScrollOffset()

	_, _ = a.dispatchAction(openAct, nil)
	if openAct == "search_scrollback" {
		typeKeys(a, "NEEDLE_TOP")
	}
	waitBG(a)
	a.comp.renderFrame()
	if len(a.input.modals) != 1 {
		t.Fatalf("%s/%s: expected 1 open modal, got %d", modalName, btnLbl, len(a.input.modals))
	}
	barY := 18
	bx := findColInRow(drawnRowSlice(a, barY, 0, 60), btnLbl)
	if bx < 0 {
		t.Fatalf("%s/%s: bottom bar missing %q", modalName, btnLbl, btnLbl)
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: bx + 1, Y: barY, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: bx + 1, Y: barY, Button: uv.MouseLeft})

	if wantHub {
		if len(a.input.modals) != 1 || !a.input.hasHubModal() {
			t.Fatalf("%s->SEARCH: expected exactly 1 hub modal (no stacking), got %+v", modalName, a.input.modals)
		}
	} else if len(a.input.modals) != 0 || a.panels.focus != wantPanel {
		t.Fatalf("%s->%s: expected 0 modals & focus=%v, got modals=%d focus=%v", modalName, btnLbl, wantPanel, len(a.input.modals), a.panels.focus)
	}
	if openAct == "search_scrollback" && rt.vt.ScrollOffset() != origOff {
		t.Fatalf("%s->%s: scroll offset not restored: got=%d want=%d", modalName, btnLbl, rt.vt.ScrollOffset(), origOff)
	}
}

func TestMobileEdgeToEdge60x6BarGapAbsorbAndActiveToggle(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 6)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	a.opts.ValidActions = func() []string { return []string{actCloseTab, actSplitRight} }
	_, _ = a.dispatchAction("command_palette", nil)
	h := a.input.modals[0].modal.(*hubModal)
	full := uv.Rect(0, 0, 60, 6)
	box := h.Bounds(full)
	if got := modalInnerRect(full, box); got != box {
		t.Fatalf("60x6 mobile modal not borderless edge-to-edge: box=%v inner=%v", box, got)
	}
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "alpha") {
		t.Fatalf("60x6 mobile Search did not render items cleanly:\n%s", dumpScreen(a.comp.scr))
	}

	// Capture-guard keeps hub capturing after bar tap.
	h.keybinds.capturing = true
	sx := findColInRow(drawnRowSlice(a, 5, 0, 60), "SEARCH")
	a.input.handleMouseClick(uv.MouseClickEvent{X: sx + 1, Y: 5, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: sx + 1, Y: 5, Button: uv.MouseLeft})
	if !h.isCapturing() || !a.input.hasHubModal() {
		t.Fatal("bottom bar tap during capture cleared capturing or closed hub")
	}
	h.keybinds.capturing = false
	a.input.popModalNow(modalHubID)

	// Side-margin click on bottom bar while Machines Add form is open MUST NOT close modal.
	_, _ = a.dispatchAction("open_machines", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: 0, Y: 5, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 0, Y: 5, Button: uv.MouseLeft})
	if len(a.input.modals) != 1 || a.input.modals[0].modal.(*machinesModal).mode != machineModeAdd {
		t.Fatal("bottom bar margin click fell through and closed Machines Add form")
	}
	a.input.popModalNow(modalMachinesID)

	// 2nd tap on active [FILES] through the drawn bottom bar returns to panelNone.
	a.comp.renderFrame()
	fx := findColInRow(drawnRowSlice(a, 5, 0, 60), "FILES")
	a.input.handleMouseClick(uv.MouseClickEvent{X: fx + 1, Y: 5, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: fx + 1, Y: 5, Button: uv.MouseLeft})
	if a.panels.focus != panelFiles {
		t.Fatalf("1st [FILES] tap focus=%v, want panelFiles", a.panels.focus)
	}
	a.input.handleMouseClick(uv.MouseClickEvent{X: fx + 1, Y: 5, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: fx + 1, Y: 5, Button: uv.MouseLeft})
	if a.panels.focus != panelNone {
		t.Fatalf("2nd [FILES] tap focus=%v, want panelNone", a.panels.focus)
	}
}

func TestMobileDialogBottomSpacerAboveMenuBar(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 24)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	_, _ = a.dispatchAction("command_palette", nil)
	a.comp.renderFrame()

	full := uv.Rect(0, 0, 60, 24)
	box := a.input.modals[0].modal.(*hubModal).Bounds(full)
	if box.Max.Y != 21 {
		t.Fatalf("expected mobile modal box Max.Y=21, got %v", box)
	}
	if top := drawnRowSlice(a, 0, 0, 60); !strings.HasPrefix(top, "╭") || !strings.HasSuffix(top, "╮") {
		t.Fatalf("expected rounded top border at y=0 on mobile hubModal, got %q", top)
	}
	if status := drawnRowSlice(a, 19, 0, 60); !strings.Contains(status, "SEARCH") {
		t.Fatalf("expected dialog status bar at y=19, got %q", status)
	}
	if bot := drawnRowSlice(a, 20, 0, 60); !strings.HasPrefix(bot, "╰") || !strings.HasSuffix(bot, "╯") {
		t.Fatalf("expected rounded bottom border at y=20 above mobile bar, got %q", bot)
	}
	if topSpacer := drawnRowSlice(a, 21, 0, 60); strings.TrimSpace(topSpacer) != "" {
		t.Fatalf("expected blank mobile top spacer at y=21, got %q", topSpacer)
	}
	if menu := drawnRowSlice(a, 22, 0, 60); !strings.Contains(menu, "SEARCH") || !strings.Contains(menu, "FILES") || !strings.Contains(menu, "CHANGES") {
		t.Fatalf("expected mobile menu bar at y=22, got %q", menu)
	}
	if spacer := drawnRowSlice(a, 23, 0, 60); strings.TrimSpace(spacer) != "" {
		t.Fatalf("expected blank mobile bottom spacer at y=23, got %q", spacer)
	}
	// Tapping the bottom border row (y=20) MUST NOT dismiss the modal.
	a.input.handleMouseClick(uv.MouseClickEvent{X: 30, Y: 20, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: 30, Y: 20, Button: uv.MouseLeft})
	if !a.input.hasHubModal() {
		t.Fatal("tapping mobile bottom border row dismissed the modal")
	}
}
