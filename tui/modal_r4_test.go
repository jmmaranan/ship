package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestRound4ScrollSearchExactMonoRowTrimmingAndNoDrift(t *testing.T) {
	// (a) 100-line scrollback, match every 10 lines, 10 new lines between each N press.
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
	seen := map[string]bool{}
	for step := range 7 {
		for k := range 10 {
			if _, err := fmt.Fprintf(rt.vt, "noise-%d-%d\r\n", step, k); err != nil {
				t.Fatal(err)
			}
		}
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Mod: uv.ModShift, ShiftedCode: 'N', Text: "N"})
		row, ok := m.curAbsRow()
		if !ok {
			t.Fatalf("step %d: lost curMatch under 10-line bursts", step)
		}
		seen[rt.vt.LineText(row)] = true
	}
	if len(seen) < 6 {
		t.Fatalf("expected 7 N presses across 10-line bursts to visit distinct earlier matches, got %v", seen)
	}

	// (c) Passive output arriving with no key pressed does NOT drift curMatch.
	lockedRow, _ := m.curAbsRow()
	lockedText := rt.vt.LineText(lockedRow)
	for k := range 3 {
		if _, err := fmt.Fprintf(rt.vt, "passive-%d\r\n", k); err != nil {
			t.Fatal(err)
		}
	}
	m.currentMatches(true)
	afterRow, ok := m.curAbsRow()
	if !ok || rt.vt.LineText(afterRow) != lockedText {
		t.Fatalf("passive output drifted match from %q to %q (ok=%v)", lockedText, rt.vt.LineText(afterRow), ok)
	}
}

func TestRound4ScrollSearchEveryLineMatches(t *testing.T) {
	// (b) 100-line scrollback, EVERY line matches, 1 new line between each N press.
	a, _, _ := seedViewerApp(t, 120, 24)
	a.cfg.ScrollbackLines = 100
	rt := newPaneRuntime(a, "t1", 40, 12)
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	var buf strings.Builder
	for i := range 110 {
		fmt.Fprintf(&buf, "tok-%03d\r\n", i)
	}
	if _, err := rt.vt.Write([]byte(buf.String())); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	rt.vt.ScrollToBottom()
	a.comp.renderFrame()

	_, _ = a.dispatchAction("search_scrollback", nil)
	m := a.input.modals[0].modal.(*scrollSearchModal)
	typeKeys(a, "tok-")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	seen := map[string]bool{}
	for step := range 7 {
		if _, err := fmt.Fprintf(rt.vt, "tok-live-%d\r\n", step); err != nil {
			t.Fatal(err)
		}
		a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Mod: uv.ModShift, ShiftedCode: 'N', Text: "N"})
		row, ok := m.curAbsRow()
		if !ok {
			t.Fatalf("step %d: lost curMatch when every line matches", step)
		}
		seen[rt.vt.LineText(row)] = true
	}
	if len(seen) != 7 {
		t.Fatalf("expected 7 distinct matches across 7 N presses, got %d: %v", len(seen), seen)
	}
}

func TestRound4CapsLockRealDefaultKeymapAndSelectTabReset(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	// Put close_tab BEFORE close_pane so CapsLock+x unambiguously proves Shift is not inferred.
	a.cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+shift+x", Action: "close_tab"},
		{Key: "prefix+x", Action: "close_pane"},
		{Key: "prefix+v", Action: "split_right"},
		{Key: "prefix+1", Action: "select_tab", Args: map[string]string{"index": "1"}},
		{Key: "prefix+3", Action: "select_tab", Args: map[string]string{"index": "3"}},
	}
	defs := append([]ship.Keybind(nil), a.cfg.Keybinds...)
	a.opts.ValidActions = func() []string { return []string{"close_pane", "close_tab", "select_tab", "split_right"} }
	a.opts.DefaultKeybinds = func() []ship.Keybind { return append([]ship.Keybind(nil), defs...) }
	a.input.keymap = compileKeymap(a.cfg.PrefixKey, a.cfg.Keybinds)

	_, _ = a.dispatchAction("open_help", nil)
	hub := a.input.modals[0].modal.(*hubModal)

	// CapsLock+x (with uppercased Text="X" and ShiftedCode='X', NO ModShift) warns against close_pane, NOT close_tab!
	for i, r := range hub.keybinds.rows {
		if r.action == "split_right" {
			hub.keybinds.cursor = i
			break
		}
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'x', Mod: uv.ModCapsLock, ShiftedCode: 'X', Text: "X"})
	if hub.keybinds.pendingChord != "prefix+x" || hub.keybinds.pendingConflict != "close_pane" {
		t.Fatalf("CapsLock+x chord=%q conflict=%q, want prefix+x / close_pane", hub.keybinds.pendingChord, hub.keybinds.pendingConflict)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})

	// r reset on select_tab (index=3) restores prefix+3 with index=3 (never prefix+1).
	for i, r := range hub.keybinds.rows {
		if r.action == "select_tab" && r.args["index"] == "3" {
			hub.keybinds.cursor = i
			break
		}
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyF8})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'r', Text: "r"})
	found3 := false
	for _, b := range a.cfg.Keybinds {
		if b.Key == "prefix+3" && b.Action == "select_tab" && maps.Equal(b.Args, map[string]string{"index": "3"}) {
			found3 = true
		}
	}
	if !found3 {
		t.Fatalf("r reset on select_tab index=3 did not restore prefix+3: %+v", a.cfg.Keybinds)
	}
	// Same-action different-Args conflict: select_tab index=1 owning prefix+3 conflicts with resetting index=3.
	if chord, owner := findDefaultConflict(
		[]ship.Keybind{{Key: "prefix+3", Action: "select_tab", Args: map[string]string{"index": "1"}}},
		defs,
		"select_tab",
	); chord != "prefix+3" || owner != "select_tab" {
		t.Fatalf("same-action Args conflict = (%q, %q), want (prefix+3, select_tab)", chord, owner)
	}
}

func TestRound4MachinesSelectionByNameAndRenameAcceptedBase(t *testing.T) {
	entered1 := make(chan struct{})
	gate1 := make(chan struct{})
	gate2 := make(chan struct{})
	var callIdx atomic.Int32
	mc := &modalOpsMockClient{}
	a := setupOpsTestApp(t, mc)
	a.sync.client = &renameSeqMockClient{
		modalOpsMockClient: mc,
		onSet: func() error {
			if callIdx.Add(1) == 1 {
				close(entered1)
				<-gate1
				return nil
			}
			<-gate2
			return errors.New("rejected")
		},
	}
	a.session.ApplyMachines([]ship.Machine{{Name: "zeta", Target: "ssh://zeta", State: "connected"}})
	_, _ = a.dispatchAction("open_machines", nil)
	mm := a.input.modals[0].modal.(*machinesModal)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'j', Text: "j"})
	if mm.selectedName != "zeta" {
		t.Fatalf("selectedName = %q, want zeta", mm.selectedName)
	}
	// New machine inserted alphabetically before "zeta" keeps selection on "zeta".
	a.session.UpsertMachine(&ship.Machine{Name: "alpha", Target: "ssh://alpha", State: "connected"})
	a.comp.renderFrame()
	if mm.rows[mm.cursor].name != "zeta" {
		t.Fatalf("cursor shifted to %q after alpha inserted, want zeta", mm.rows[mm.cursor].name)
	}
	a.input.popModalNow(modalMachinesID)

	// Overlapping First (accepted) + Second (refused) -> rolls back to "First".
	setSingleTerminalLabel(a.session, "t1", ship.LabelTitle, "Orig", true)
	_, _ = a.dispatchAction("rename_pane", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "First")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	<-entered1
	_, _ = a.dispatchAction("rename_pane", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "Second")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	close(gate1)
	close(gate2)
	waitBG(a)
	term, _ := a.session.Terminal("t1")
	if term.Labels[ship.LabelTitle] != "First" {
		t.Fatalf("after overlapped First ok + Second err, LabelTitle = %q, want First", term.Labels[ship.LabelTitle])
	}
}

func TestRound5RenameSecondRefusedBeforeFirstAccepted(t *testing.T) {
	entered1 := make(chan struct{})
	entered2 := make(chan struct{})
	gate1 := make(chan struct{})
	gate2 := make(chan struct{})
	var callIdx atomic.Int32
	mc := &modalOpsMockClient{}
	a := setupOpsTestApp(t, mc)
	a.sync.client = &renameSeqMockClient{
		modalOpsMockClient: mc,
		onSet: func() error {
			if callIdx.Add(1) == 1 {
				close(entered1)
				<-gate1
				return nil
			}
			close(entered2)
			<-gate2
			return errors.New("rejected")
		},
	}
	setSingleTerminalLabel(a.session, "t1", ship.LabelTitle, "Orig", true)
	_, _ = a.dispatchAction("rename_pane", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "First")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	<-entered1
	_, _ = a.dispatchAction("rename_pane", nil)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "Second")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	<-entered2
	// Release Second (refused) FIRST, wait for loop to process it, THEN release First (accepted).
	close(gate2)
	for range 20 {
		a.loop.drainPosts()
		if term, _ := a.session.Terminal("t1"); term.Labels[ship.LabelTitle] == "Orig" {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	close(gate1)
	waitBG(a)
	term, _ := a.session.Terminal("t1")
	if term.Labels[ship.LabelTitle] != "First" {
		t.Fatalf("after Second refused BEFORE First accepted, LabelTitle = %q, want First", term.Labels[ship.LabelTitle])
	}
}

type renameSeqMockClient struct {
	*modalOpsMockClient
	onSet func() error
}

func (c *renameSeqMockClient) SetLabels(_ context.Context, _ string, labels map[string]string) (ship.Terminal, error) {
	if err := c.onSet(); err != nil {
		return ship.Terminal{}, err
	}
	return ship.Terminal{Address: "t1", State: "live", Labels: labels}, nil
}

func TestRound5MachinesClickAndWheelUpdateSelectedName(t *testing.T) {
	mc := &modalOpsMockClient{}
	a := setupOpsTestApp(t, mc)
	a.session.ApplyMachines([]ship.Machine{
		{Name: "m", Target: "ssh://m", State: "connected"},
		{Name: "z", Target: "ssh://z", State: "connected"},
	})
	a.session.CreateSpaceWithIDs("z", "sp-z", "zspace", "/z", "tb-z", "1", "z1")
	a.actionSelectSpace("", "sp1")
	_, _ = a.dispatchAction("open_machines", nil)
	mm := a.input.modals[0].modal.(*machinesModal)
	a.comp.renderFrame()
	if mm.selectedName != "" {
		t.Fatalf("initial selectedName = %q, want local('')", mm.selectedName)
	}
	// Wheel down 2 notches -> lands on "z" and updates selectedName.
	box := mm.Bounds(uv.Rect(0, 0, 120, 30))
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: box.Min.X + 4, Y: box.Min.Y + 4, Button: uv.MouseWheelDown})
	a.input.handleMouseWheel(uv.MouseWheelEvent{X: box.Min.X + 4, Y: box.Min.Y + 4, Button: uv.MouseWheelDown})
	if mm.selectedName != "z" || mm.rows[mm.cursor].name != "z" {
		t.Fatalf("after 2 wheel downs: cursor=%d selectedName=%q, want z", mm.cursor, mm.selectedName)
	}
	// Move back to local, then click row "z" -> selects "z" and switches to sp-z.
	mm.setCursor(0)
	a.comp.renderFrame()
	a.input.handleMouseClick(uv.MouseClickEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	a.input.handleMouseRelease(uv.MouseReleaseEvent{X: box.Min.X + 4, Y: box.Min.Y + 5, Button: uv.MouseLeft})
	if mach, spID, _, _ := a.session.ActiveCursor(); mach != "z" || spID != "sp-z" {
		t.Fatalf("clicking z row switched to (%q, %q), want (z, sp-z)", mach, spID)
	}
}

func TestRound5ScrollSearchThrottleDeltaAndTrailingTimer(t *testing.T) {
	a, _, _ := seedViewerApp(t, 120, 24)
	a.cfg.ScrollbackLines = 100
	rt := newPaneRuntime(a, "t1", 40, 12)
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	var buf strings.Builder
	for i := range 110 {
		if i == 104 {
			buf.WriteString("target row\r\n")
		} else {
			fmt.Fprintf(&buf, "filler %03d\r\n", i)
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
	typeKeys(a, "target")
	a.comp.renderFrame()
	// Within the 150ms throttle window, print 2 lines that trim scrollback by 2 rows.
	if _, err := fmt.Fprint(rt.vt, "tail1\r\ntail2\r\n"); err != nil {
		t.Fatal(err)
	}
	a.comp.renderFrame()
	// Drawn highlight MUST still land on "target", NOT shifted onto "filler"!
	inner, _ := m.paneInner()
	row, ok := m.curAbsRow()
	if !ok {
		t.Fatal("expected curAbsRow valid during throttle")
	}
	if !strings.Contains(rt.vt.LineText(row), "target") {
		t.Fatalf("throttled curAbsRow pointed to %q instead of target", rt.vt.LineText(row))
	}
	y := inner.Min.Y + (row - rt.vt.ViewportTopAbsRow())
	c := a.comp.scr.CellAt(inner.Min.X, y)
	if c == nil || c.Content != "t" || c.Style.Attrs&uv.AttrBold == 0 {
		t.Fatalf("throttled highlight missed 't' of target: y=%d cell=%+v line=%q", y, c, drawnRowSlice(a, y, inner.Min.X, inner.Max.X))
	}
	// Trailing timer must fire and clear rescanArmed + post frameDirty.
	if !m.rescanArmed {
		t.Fatal("expected trailing rescan timer armed during throttle")
	}
	a.loop.frameDirty.Store(false)
	time.Sleep(scrollSearchRescanInterval + 30*time.Millisecond)
	a.loop.drainPosts()
	if m.rescanArmed {
		t.Fatal("trailing rescan timer did not fire and clear rescanArmed")
	}
	if !a.loop.frameDirty.Load() {
		t.Fatal("trailing rescan timer did not mark frameDirty")
	}
}
