package vt_test

import (
	"image/color"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

func TestBlitOverlaysAndCursorVisibility(t *testing.T) {
	p := vt.New(vt.Options{Cols: 20, Rows: 4, ScrollbackLines: 50})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("line0\r\nline1 hello world\r\nline2\r\nline3\r\nline4\r\nline5"))
	sbLen := p.ScrollbackLen()
	if sbLen < 2 {
		t.Fatalf("expected scrollback lines, got %d", sbLen)
	}

	p.SetSelection(1, 0, 1, 4)
	r0, c0, r1, c1, ok := p.SelectionBounds()
	if !ok || r0 != 1 || c0 != 0 || r1 != 1 || c1 != 4 {
		t.Fatalf("unexpected SelectionBounds: (%d,%d,%d,%d,%v)", r0, c0, r1, c1, ok)
	}
	if got := p.ExtractSelection(1, 0, 1, 4, false); got != "line1" {
		t.Fatalf("ExtractSelection = %q, want line1", got)
	}

	matches := p.Search("hello")
	if len(matches) != 1 || p.CountMatches("HELLO") != 1 {
		t.Fatalf("unexpected search matches: %+v", matches)
	}
	assertSearchHelpers(t, p, matches)

	// Scroll to show row 1; cursor must be hidden when scrolled up.
	p.EnsureRowVisible(1)
	dst := uv.NewScreenBuffer(20, 4)
	cur := p.Blit(&dst, dst.Bounds(), vt.BlitOptions{
		DimInactive:   true,
		SearchMatches: matches,
		ActiveMatch:   &matches[0],
	})
	if cur.Visible {
		t.Fatalf("cursor must be hidden while scrolled up")
	}
	topCell := dst.CellAt(0, 1-p.ViewportTopAbsRow())
	if topCell == nil || topCell.Style.Attrs&uv.AttrReverse == 0 || topCell.Style.Attrs&uv.AttrFaint == 0 {
		t.Fatalf("expected reverse+faint overlay on selected cell, got %+v", topCell)
	}
	if !p.ClearSelection() {
		t.Fatalf("expected ClearSelection true")
	}
}

func assertSearchHelpers(t *testing.T, p *vt.PaneVT, matches []vt.SearchMatch) {
	t.Helper()
	if idx := p.SearchMatchIndex("hello", matches[0]); idx != 0 {
		t.Fatalf("SearchMatchIndex = %d, want 0", idx)
	}
	if _, found := p.SearchFrom("hello", 0, 0, true); !found {
		t.Fatalf("SearchFrom forward failed")
	}
	if _, found := p.SearchFrom("hello", p.TotalLines(), 0, false); !found {
		t.Fatalf("SearchFrom backward failed")
	}
}

func TestBlitRemapsKittyPlaceholderWithoutMutatingEmu(t *testing.T) {
	sink := &recordingSink{nextID: 0x00020304}
	p := vt.New(vt.Options{Cols: 10, Rows: 4, KittyGraphics: true, GraphicsSink: sink})
	defer func() { _ = p.Close() }()

	// Register virtual image paneID=7 with placementID=1 -> hostID=0x00020304.
	_, _ = p.Write([]byte("\x1b_Ga=T,U=1,f=100,i=7,p=1,c=1,r=1;AAAA\x1b\\"))
	// Emit U+10EEEE with row=0 diacritic and fg color 24-bit RGB(0,0,7).
	_, _ = p.Write([]byte("\x1b[1;1H\x1b[38;2;0;0;7m\U0010EEEE\u0305\x1b[0m"))

	dst := uv.NewScreenBuffer(10, 4)
	p.Blit(&dst, dst.Bounds(), vt.BlitOptions{})
	cell := dst.CellAt(0, 0)
	wantFg := color.RGBA{R: 0x02, G: 0x03, B: 0x04, A: 0xFF}
	if cell == nil || cell.Style.Fg != wantFg {
		t.Fatalf("blitted placeholder fg = %#v, want %#v", cell, wantFg)
	}
	// Verify internal emulator cell was NOT mutated.
	p.WithViewportRead(func(v *vt.ViewportView) {
		raw := v.CellAt(0, 0)
		if raw.Style.Fg == wantFg {
			t.Fatalf("internal emulator cell was mutated by Blit")
		}
	})
}

func TestLinksAndWideGraphemeColumnsAndWordBounds(t *testing.T) {
	// CJK char '界' has width 2, so URL starts at cell column 3.
	line := "界 https://example.com/a(b). see vt/links.go:42:7"
	links := vt.ScanLineLinks(line)
	if len(links) != 2 {
		t.Fatalf("got %d links (%+v), want 2", len(links), links)
	}
	if links[0].Kind != vt.LinkURL || links[0].Target != "https://example.com/a(b)" || links[0].StartCol != 3 {
		t.Fatalf("unexpected URL link: %+v", links[0])
	}
	if links[1].Kind != vt.LinkFileLine || links[1].Target != "vt/links.go:42:7" {
		t.Fatalf("unexpected file:line link: %+v", links[1])
	}

	p := vt.New(vt.Options{Cols: 80, Rows: 4})
	defer func() { _ = p.Close() }()
	_, _ = p.Write([]byte("\x1b]8;;https://osc8.example\x07click here\x1b]8;;\x07  plain_word"))
	assertOSC8AndBounds(t, p)
}

func assertOSC8AndBounds(t *testing.T, p *vt.PaneVT) {
	t.Helper()
	l, ok := p.LinkAt(0, 2)
	if !ok || l.Kind != vt.LinkOSC8 || l.Target != "https://osc8.example" || l.StartCol != 0 || l.EndCol != 9 {
		t.Fatalf("unexpected OSC8 link: %+v ok=%v", l, ok)
	}
	s, e, wok := p.WordBoundsAt(0, 14)
	if !wok || s != 12 || e != 21 {
		t.Fatalf("WordBoundsAt = (%d,%d,%v), want (12,21,true)", s, e, wok)
	}
	ls, le, lok := p.LineBoundsAt(0)
	if !lok || ls != 0 || le != 21 {
		t.Fatalf("LineBoundsAt = (%d,%d,%v), want (0,21,true)", ls, le, lok)
	}
	if tail := p.TailLines(4); len(tail) != 4 || !strings.Contains(tail[0], "plain_word") {
		t.Fatalf("TailLines = %v", tail)
	}
	if dump := p.DumpPlainText(); !strings.Contains(dump, "click here") {
		t.Fatalf("DumpPlainText missing expected text: %q", dump)
	}
}

func TestSoftWrapSelectionSearchZeroAllocBlitAndWideClip(t *testing.T) {
	p := vt.New(vt.Options{Cols: 10, Rows: 4})
	defer func() { _ = p.Close() }()

	_, _ = p.Write([]byte("hello_wrapped_world"))
	// Soft-wrapped across row 0 and row 1 -> ExtractSelection must have no '\n'.
	got := p.ExtractSelection(0, 0, 1, 8, false)
	if strings.Contains(got, "\n") || got != "hello_wrapped_world" {
		t.Fatalf("soft-wrap ExtractSelection = %q, want unbroken line", got)
	}
	// Search spanning wrap boundary.
	matches := p.Search("wrapped")
	if len(matches) != 1 || matches[0].AbsRow != 0 || matches[0].EndAbsRow != 1 {
		t.Fatalf("expected wrapped search match across rows 0..1, got %+v", matches)
	}
	if rowMatches := p.FindRowMatches(1, "wrapped"); len(rowMatches) != 1 {
		t.Fatalf("expected FindRowMatches on continuation row 1, got %+v", rowMatches)
	}

	// Trailing wide cell clipped when blitting to a 1-col narrower area.
	_, _ = p.Write([]byte("\x1b[3;1Haaaa界"))
	narrow := uv.NewScreenBuffer(5, 4)
	p.Blit(&narrow, narrow.Bounds(), vt.BlitOptions{})
	if c := narrow.CellAt(4, 2); c != nil && c.Width > 1 {
		t.Fatalf("expected trailing wide cell clipped at area edge, got %+v", c)
	}

	// Steady-state Blit without search matches allocates 0 times.
	dst := uv.NewScreenBuffer(10, 4)
	allocs := testing.AllocsPerRun(100, func() {
		p.Blit(&dst, dst.Bounds(), vt.BlitOptions{})
	})
	if allocs != 0 {
		t.Fatalf("steady-state Blit allocated %.2f times per run, want 0", allocs)
	}
}

func TestScanLineLinksFilePathsAndTrimming(t *testing.T) {
	// Plain path, #L fragment, bare filename, numeric dotted token ignored.
	links := vt.ScanLineLinks("open README.md and ./specs/tui/modal.md#L10-L20 at 127.0.0.1 or foo.go:7:2")
	got := make([]string, 0, len(links))
	for _, l := range links {
		got = append(got, l.Target)
	}
	joined := strings.Join(got, "|")
	for _, want := range []string{"README.md", "./specs/tui/modal.md#L10-L20", "foo.go:7:2"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("ScanLineLinks missing %q in %+v", want, links)
		}
	}
	for _, l := range links {
		if l.Target == "127.0.0.1" {
			t.Fatalf("numeric dotted token should not match as file path: %+v", links)
		}
	}
	pLinks := vt.ScanLineLinks("(specs/tui/modal.md), `go.mod`, node_modules/@types/x.d.ts app/[id]/page.tsx")
	if len(pLinks) != 4 || pLinks[0].Target != "specs/tui/modal.md" || pLinks[1].Target != "go.mod" ||
		pLinks[2].Target != "node_modules/@types/x.d.ts" || pLinks[3].Target != "app/[id]/page.tsx" {
		t.Fatalf("unexpected trimmed/special file paths: %+v", pLinks)
	}
	uLinks := vt.ScanLineLinks("[https://example.com/a[1]] {https://example.com/b}")
	if len(uLinks) != 2 || uLinks[0].Target != "https://example.com/a[1]" || uLinks[1].Target != "https://example.com/b" {
		t.Fatalf("unexpected trimmed URLs: %+v", uLinks)
	}
}

func TestSoftWrappedURLAndOSC8Precedence(t *testing.T) {
	p := vt.New(vt.Options{Cols: 10, Rows: 24})
	defer func() { _ = p.Close() }()
	// > 16 wrapped rows (20 rows = 200 bytes) resolves whole URL from first, middle, and last rows.
	wantURL := "https://example.com/" + strings.Repeat("abcdefghij", 18)
	_, _ = p.Write([]byte(wantURL))
	for _, row := range []int{0, 10, 19} {
		l, ok := p.LinkAt(row, 2)
		if !ok || l.Kind != vt.LinkURL || l.Target != wantURL {
			t.Fatalf("wrapped row %d LinkAt = (%+v, %v), want %q", row, l, ok, wantURL)
		}
	}
	// Logical line exceeding 8 KiB cap returns no truncated link.
	pBig := vt.New(vt.Options{Cols: 80, Rows: 120})
	defer func() { _ = pBig.Close() }()
	_, _ = pBig.Write([]byte("https://example.com/" + strings.Repeat("x", 9000)))
	if l, ok := pBig.LinkAt(pBig.ViewportTopAbsRow(), 2); ok {
		t.Fatalf("expected >8 KiB wrapped line to return no link, got %+v", l)
	}
	p2 := vt.New(vt.Options{Cols: 10, Rows: 6})
	defer func() { _ = p2.Close() }()
	_, _ = p2.Write([]byte("\x1b]8;;https://osc.example/full\x07https://plain.example/x\x1b]8;;\x07"))
	l, ok := p2.LinkAt(1, 1)
	if !ok || l.Kind != vt.LinkOSC8 || l.Target != "https://osc.example/full" {
		t.Fatalf("wrapped OSC8 precedence failed: (%+v, %v)", l, ok)
	}
}
