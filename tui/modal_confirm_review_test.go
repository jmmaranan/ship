package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

// TestConfirmNarrowScreenShowsWholeSummary checks that a phone-width dialog with
// free rows around it never cuts off what is about to be closed.
func TestConfirmNarrowScreenShowsWholeSummary(t *testing.T) {
	for _, name := range []string{"ship2", "notifications-and-errors"} {
		doc := &ship.LayoutDoc{Spaces: []ship.Space{{
			ID: "sp1", Name: name,
			Tabs: []ship.Tab{{ID: "tb1", Name: name, Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}}},
		}}}
		terms := []ship.Terminal{{Address: "t1", State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: "working"}}}
		a := seedConfirmApp(t, "smart", terms, doc)
		a.cfg.LayoutMode = "mobile"
		a.comp.width, a.comp.height = 40, 30
		a.comp.scr.Resize(40, 30)

		for _, open := range []func(){a.input.requestCloseFocusedPane, a.input.requestCloseActiveTab, a.input.requestDeleteActiveSpace} {
			open()
			m := a.input.modals[0].modal.(*confirmModal)
			a.comp.renderFrame()

			box := m.Bounds(uv.Rect(0, 0, 40, 30))
			rows := strings.Split(dumpScreen(a.comp.scr), "\n")
			var shown []string
			for _, row := range rows[box.Min.Y:box.Max.Y] {
				shown = append(shown, strings.Fields(strings.ReplaceAll(row, "│", " "))...)
			}
			if got := strings.Join(shown, " "); !strings.Contains(got, m.summary) {
				t.Errorf("summary cut off:\nwant %s\n%s", m.summary, strings.Join(rows[box.Min.Y:box.Max.Y], "\n"))
			}
			if box.Min.Y <= 0 || box.Max.Y >= 29 {
				t.Errorf("dialog is not a compact card: %v", box)
			}
		}
	}
}
