package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestRound3ScrollSearchAutoCloseTrimmingAndBottomFlip(t *testing.T) {
	// R2: 100-line full scrollback with 1 new line printed between each N press.
	a, _, _ := seedViewerApp(t, 120, 24)
	a.cfg.ScrollbackLines = 100
	rt := newPaneRuntime(a, "t1", 40, 12)
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	var buf strings.Builder
	for i := range 120 {
		if i%10 == 0 {
			fmt.Fprintf(&buf, "row%03d HIT\r\n", i)
		} else {
			fmt.Fprintf(&buf, "row%03d filler\r\n", i)
		}
	}
	if _, err := rt.vt.Write([]byte(buf.String())); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	rt.vt.ScrollToBottom()
	a.comp.renderFrame()

	_, _ = a.dispatchAction("search_scrollback", nil)
	m := a.input.modals[0].modal.(*scrollSearchModal)
	typeKeys(a, "HIT")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	seenRows := map[string]bool{}
	for step := range 5 {
		if _, err := fmt.Fprintf(rt.vt, "live%d\r\n", step); err != nil {
			t.Fatal(err)
		}
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Mod: uv.ModShift, ShiftedCode: 'N', Text: "N"})
		a.comp.renderFrame()
		row, ok := m.curAbsRow()
		if !ok || m.curIdx < 0 {
			t.Fatalf("step %d: curIdx dropped to %d under trimming scrollback", step, m.curIdx)
		}
		seenRows[rt.vt.LineText(row)] = true
	}
	if len(seenRows) < 4 {
		t.Fatalf("expected 5 N presses to visit distinct earlier matches, got %v", seenRows)
	}

	// Non-zero originOffset restored on typing Esc (match is OFF-SCREEN so typing genuinely scrolls).
	a.input.popModalNow(modalScrollSearchID)
	rt.vt.ScrollToBottom()
	rt.vt.ScrollBy(5)
	wantOff := rt.vt.ScrollOffset()
	_, _ = a.dispatchAction("search_scrollback", nil)
	typeKeys(a, "row010 HIT")
	if rt.vt.ScrollOffset() == wantOff {
		t.Fatalf("typing off-screen match did not scroll from offset %d", wantOff)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if rt.vt.ScrollOffset() != wantOff {
		t.Fatalf("Esc did not restore non-zero offset: got %d want %d", rt.vt.ScrollOffset(), wantOff)
	}

	// R1: switching active pane auto-closes scrollback search on Draw and HandleKey.
	_, _ = a.dispatchAction("search_scrollback", nil)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t2", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp2", "other", "/tmp", "tb2", "2", "t2")
	a.comp.renderFrame()
	if len(a.input.modals) != 0 {
		t.Fatal("scrollSearchModal did not auto-close on Draw after active pane changed")
	}
	rt2 := newPaneRuntime(a, "t2", 40, 12)
	t.Cleanup(rt2.close)
	a.runtimes["t2"] = rt2
	_, _ = a.dispatchAction("search_scrollback", nil)
	delete(a.runtimes, "t2")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'x', Text: "x"})
	if len(a.input.modals) != 0 {
		t.Fatal("scrollSearchModal did not auto-close on HandleKey after runtime vanished")
	}
}

func TestRound3ScrollSearchBottomFlipNarrowPane(t *testing.T) {
	a, _, _ := seedViewerApp(t, 80, 16)
	rt := newPaneRuntime(a, "t1", 40, 10)
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	if _, err := rt.vt.Write([]byte("TOP_MATCH\r\nline1\r\nline2\r\n")); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	a.comp.renderFrame()

	_, _ = a.dispatchAction("search_scrollback", nil)
	m := a.input.modals[0].modal.(*scrollSearchModal)
	typeKeys(a, "TOP_MATCH")
	a.comp.renderFrame()
	inner, ok := m.paneInner()
	if !ok {
		t.Fatal("expected visible paneInner")
	}
	bar := m.Bounds(uv.Rect(0, 0, 80, 16))
	if bar.Min.Y != inner.Max.Y-1 {
		t.Fatalf("expected bar flipped to bottom row %d when match is at top row, got %v (inner=%v)", inner.Max.Y-1, bar, inner)
	}
}

func TestRound3KeybindsDirectSafetyCapsLockResetConflictAndLegacyPrefix(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+v", Action: "split_right"},
		{Key: "prefix+?", Action: "open_help"},
		{Key: "prefix+x", Action: "close_pane"},
	}
	defs := append([]ship.Keybind(nil), a.cfg.Keybinds...)
	a.opts.ValidActions = func() []string { return []string{"close_pane", "open_help", "split_right"} }
	a.opts.DefaultKeybinds = func() []ship.Keybind { return append([]ship.Keybind(nil), defs...) }
	a.input.keymap = compileKeymap(a.cfg.PrefixKey, a.cfg.Keybinds)

	_, _ = a.dispatchAction("open_help", nil)
	hub := a.input.modals[0].modal.(*hubModal)

	// R4: select split_right row explicitly, then verify direct capture refuses bare 'e', Enter, Space.
	for i, r := range hub.keybinds.rows {
		if r.action == "split_right" {
			hub.keybinds.cursor = i
			break
		}
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'p', Mod: uv.ModAlt}) // prefix+ OFF
	for _, bad := range []uv.KeyPressEvent{
		{Code: 'e', Text: "e"},
		{Code: uv.KeyEnter},
		{Code: uv.KeySpace, Text: " "},
	} {
		a.input.handleKeyPress(bad)
		if !hub.keybinds.capturing || !a.toast.isError {
			t.Fatalf("direct capture accepted unsafe key %+v", bad)
		}
	}
	// CapsLock+x (no ModShift) with prefix+ ON stores prefix+x, NOT prefix+shift+x.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'p', Mod: uv.ModAlt}) // prefix+ ON
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'x', Mod: uv.ModCapsLock, Text: "X"})
	if hub.keybinds.pendingChord != "prefix+x" || hub.keybinds.pendingConflict != "close_pane" {
		t.Fatalf("CapsLock+x chord=%q conflict=%q, want prefix+x / close_pane", hub.keybinds.pendingChord, hub.keybinds.pendingConflict)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})

	// Explicit pendingChord == "prefix+?" check on Kitty Shift+/.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: '/', Mod: uv.ModShift, ShiftedCode: '?', Text: "?"})
	if hub.keybinds.pendingChord != "prefix+?" || hub.keybinds.pendingConflict != "open_help" {
		t.Fatalf("Shift+/ gave chord=%q conflict=%q, want prefix+? / open_help", hub.keybinds.pendingChord, hub.keybinds.pendingConflict)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})

	// resetAllArmed clears on tab switch.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Mod: uv.ModShift, ShiftedCode: 'R', Text: "R"})
	if !hub.keybinds.confirmResetAll {
		t.Fatal("expected confirmResetAll armed")
	}
	hub.switchTab(hubTabSettings)
	if hub.keybinds.confirmResetAll {
		t.Fatal("tab switch did not clear confirmResetAll")
	}

	// Legacy Ctrl+I, Ctrl+M, Ctrl+[ rejected as PrefixKey.
	hub.settings.cursor = int(setPrefixKey)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	for _, code := range []rune{'i', 'm', '['} {
		a.input.handleKeyPress(uv.KeyPressEvent{Code: code, Mod: uv.ModCtrl})
		if !hub.settings.capturingPrefix || !a.toast.isError {
			t.Fatalf("legacy prefix ctrl+%c was accepted", code)
		}
	}
}

func TestRound3ResetConflictUTF8C1DoubleRenameAndLiveMachines(t *testing.T) {
	// Reset conflict check when another action owns the default chord.
	a, _ := setupHubTestApp(t, nil)
	a.cfg.Keybinds = []ship.Keybind{{Key: "prefix+v", Action: "toggle_zoom"}}
	a.opts.ValidActions = func() []string { return []string{"split_right", "toggle_zoom"} }
	a.opts.DefaultKeybinds = func() []ship.Keybind {
		return []ship.Keybind{
			{Key: "prefix+v", Action: "split_right"},
			{Key: "prefix+z", Action: "toggle_zoom"},
		}
	}
	_, _ = a.dispatchAction("open_help", nil)
	hub := a.input.modals[0].modal.(*hubModal)
	hub.keybinds.cursor = 0 // split_right (unbound; default prefix+v owned by toggle_zoom)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Text: "r"})
	if !hub.keybinds.capturing || hub.keybinds.pendingChord != "prefix+v" || hub.keybinds.pendingConflict != "toggle_zoom" {
		t.Fatalf("r reset conflict failed: cap=%v chord=%q conflict=%q", hub.keybinds.capturing, hub.keybinds.pendingChord, hub.keybinds.pendingConflict)
	}
	a.input.popModalNow(modalHubID)

	// Real UTF-8 C1 U+0085 stripped in modalLineInput.
	inp := modalLineInput{maxRunes: 80}
	inp.handlePaste("a\u0085b")
	if inp.text != "ab" {
		t.Fatalf("U+0085 not stripped: %q", inp.text)
	}

	// Double failed pane rename restores original core title (not "First").
	mc := &modalOpsMockClient{labelsErr: errors.New("denied"), labelGate: make(chan struct{})}
	opsApp := setupOpsTestApp(t, mc)
	setSingleTerminalLabel(opsApp.session, "t1", ship.LabelTitle, "Orig", true)
	_, _ = opsApp.dispatchAction("rename_pane", nil)
	opsApp.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(opsApp, "First")
	opsApp.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	_, _ = opsApp.dispatchAction("rename_pane", nil)
	opsApp.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(opsApp, "Second")
	opsApp.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	close(mc.labelGate)
	waitBG(opsApp)
	term, _ := opsApp.session.Terminal("t1")
	if term.Labels[ship.LabelTitle] != "Orig" {
		t.Fatalf("double failed rename = %q, want Orig", term.Labels[ship.LabelTitle])
	}

	// Machines modal reads live session state dynamically on Draw/Enter.
	opsApp.session.ApplyMachines([]ship.Machine{{Name: "edge", Target: "ssh://edge", State: "unreachable"}})
	_, _ = opsApp.dispatchAction("open_machines", nil)
	mm := opsApp.input.modals[0].modal.(*machinesModal)
	opsApp.session.UpsertMachine(&ship.Machine{Name: "edge", Target: "ssh://edge", State: "connected"})
	opsApp.comp.renderFrame()
	if mm.rows[1].state != "connected" {
		t.Fatalf("machines modal did not reflect live connected state: %q", mm.rows[1].state)
	}
	opsApp.input.popModalNow(modalMachinesID)

	// Search palette row click: start on sp1, click sp2 row, verify active space becomes sp2.
	sa, _ := setupHubTestApp(t, nil)
	sa.actionSelectSpace("", "sp1")
	_, _ = sa.dispatchAction("command_palette", nil)
	typeKeys(sa, "frontend")
	sa.comp.renderFrame()
	sh := sa.input.modals[0].modal.(*hubModal)
	sBox := sh.Bounds(uv.Rect(0, 0, 120, 32))
	// Row at sBox.Min.Y+5 is the non-selectable SESSIONS header; frontend sits at +6.
	sa.input.handleMouseClick(uv.MouseClickEvent{X: sBox.Min.X + 4, Y: sBox.Min.Y + 6, Button: uv.MouseLeft})
	sa.input.handleMouseRelease(uv.MouseReleaseEvent{X: sBox.Min.X + 4, Y: sBox.Min.Y + 6, Button: uv.MouseLeft})
	if len(sa.input.modals) != 0 {
		t.Fatal("clicking Search row did not close hub")
	}
	if _, spID, _, _ := sa.session.ActiveCursor(); spID != "sp2" {
		t.Fatalf("clicking frontend row selected space %q, want sp2", spID)
	}
}
