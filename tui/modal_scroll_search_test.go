package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestScrollbackSearchInclusiveWideAndHeadroom(t *testing.T) {
	a, _, _ := seedViewerApp(t, 120, 20)
	rt := a.runtimes["t1"]
	var buf strings.Builder
	for i := range 60 {
		switch i {
		case 3:
			buf.WriteString("row03 Z 日本語 alpha\r\n")
		case 40:
			buf.WriteString("row40 NEEDLE mid\r\n")
		case 58:
			buf.WriteString("row58 NEEDLE bottom\r\n")
		default:
			fmt.Fprintf(&buf, "row%02d filler\r\n", i)
		}
	}
	if _, err := rt.vt.Write([]byte(buf.String())); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	rt.vt.ScrollToBottom()
	a.comp.renderFrame()

	// B6(c): nearest-to-bottom jump when at live bottom picks row58, NOT row40.
	_, _ = a.dispatchAction("search_scrollback", nil)
	m := a.input.modals[0].modal.(*scrollSearchModal)
	if m.DimBackdrop() {
		t.Fatal("scrollSearchModal must not dim backdrop")
	}
	typeKeys(a, "NEEDLE")
	row58, ok58 := m.curAbsRow()
	if !ok58 || !strings.Contains(rt.vt.LineText(row58), "row58") {
		t.Fatalf("expected bottom-most match row58 when at live bottom, got row=%d ok=%v", row58, ok58)
	}

	// B6(b): dynamic recompute reflects live output growth.
	if _, err := rt.vt.Write([]byte("row60 NEEDLE live\r\n")); err != nil {
		t.Fatal(err)
	}
	matches, _ := m.currentMatches(true)
	if len(matches) != 3 {
		t.Fatalf("live match count = %d, want 3", len(matches))
	}

	// B5: inclusive EndCol for 1-char "Z" and wide CJK "日本語" not blanked.
	assertScrollSearchInclusiveAndCJK(t, a, rt, m)
}

func assertScrollSearchInclusiveAndCJK(t *testing.T, a *App, rt *paneRuntime, m *scrollSearchModal) {
	t.Helper()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "Z")
	a.comp.renderFrame()
	inner, _ := m.paneInner()
	zRow, _ := m.curAbsRow()
	// B6(a): match on row 3 must NOT sit under the top floating bar at inner.Min.Y!
	if zRow == rt.vt.ViewportTopAbsRow() {
		t.Fatalf("active match sits underneath top floating search bar (row %d)", zRow)
	}
	rowY := inner.Min.Y + (zRow - rt.vt.ViewportTopAbsRow())
	zCell := a.comp.scr.CellAt(inner.Min.X+m.curStartCol, rowY)
	if zCell == nil || zCell.Content != "Z" || zCell.Style.Attrs&uv.AttrBold == 0 {
		t.Fatalf("single-char match Z not highlighted: row=%d col=%d cell=%q", zRow, m.curStartCol, zCell)
	}

	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "日本語")
	a.comp.renderFrame()
	var rowSB strings.Builder
	for x := inner.Min.X; x < inner.Max.X; x++ {
		if c := a.comp.scr.CellAt(x, rowY); c != nil && c.Width != 0 {
			rowSB.WriteString(c.Content)
		}
	}
	if !strings.Contains(rowSB.String(), "日本語") {
		t.Fatalf("wide CJK match corrupted during highlight: %q", rowSB.String())
	}

	// B6(d): switching active terminal away suppresses highlight painting on other pane.
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t2", State: "live", Cwd: "/tmp"}})
	a.session.CreateSpaceWithIDs("", "sp2", "other", "/tmp", "tb2", "2", "t2")
	if _, visible := m.paneInner(); visible {
		t.Fatal("scrollSearchModal must not draw on a different active pane")
	}
}

func TestScrollbackSearchLockNavAndRestore(t *testing.T) {
	a, _, _ := seedViewerApp(t, 120, 24)
	rt := a.runtimes["t1"]
	var buf strings.Builder
	for i := range 60 {
		if i == 5 || i == 15 || i == 58 {
			fmt.Fprintf(&buf, "line %02d NEEDLE here\r\n", i)
		} else {
			fmt.Fprintf(&buf, "line %02d filler text\r\n", i)
		}
	}
	if _, err := rt.vt.Write([]byte(buf.String())); err != nil {
		t.Fatal(err)
	}
	rt.vt.FlushSync()
	rt.vt.ScrollToBottom()
	a.comp.renderFrame()

	_, _ = a.dispatchAction("search_scrollback", nil)
	typeKeys(a, "NEEDLE")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if len(a.input.modals) != 0 || rt.vt.ScrollOffset() != 0 {
		t.Fatalf("typing Esc restore failed: modals=%d off=%d", len(a.input.modals), rt.vt.ScrollOffset())
	}

	_, _ = a.dispatchAction("search_scrollback", nil)
	m := a.input.modals[0].modal.(*scrollSearchModal)
	typeKeys(a, "NEEDLE")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if !m.locked {
		t.Fatal("Enter should lock scroll search")
	}
	firstRow, _ := m.curAbsRow()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Text: "n"})
	if r, _ := m.curAbsRow(); r == firstRow {
		t.Fatal("n did not advance to another match")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Mod: uv.ModShift, ShiftedCode: 'N', Text: "N"})
	if r, _ := m.curAbsRow(); r != firstRow {
		t.Fatalf("N did not return to row %d (got %d)", firstRow, r)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'n', Text: "n"})
	savedOff := rt.vt.ScrollOffset()
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if len(a.input.modals) != 0 || rt.vt.ScrollOffset() != savedOff {
		t.Fatalf("locked Esc altered offset: got %d want %d", rt.vt.ScrollOffset(), savedOff)
	}
}
