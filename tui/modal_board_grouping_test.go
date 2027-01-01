package tui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func seedGroupedBoardApp(t *testing.T, w, h int) *App {
	t.Helper()
	cfg := ship.DefaultConfig()
	a := newTestAppInternal(t, cfg)
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "u1", Name: strPtr("UnmAgent"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}, StatusMs: uint64Ptr(9000)},
		{Address: "a1", Name: strPtr("AlphaNew"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}, StatusMs: uint64Ptr(5000)},
		{Address: "a2", Name: strPtr("AlphaPin"), State: "live", Argv: []string{"codex"}, Labels: map[string]string{ship.LabelPinned: "1"}, Status: &ship.Status{State: triageWorking}, StatusMs: uint64Ptr(1000)},
		{Address: "b1", Name: strPtr("BetaAgent"), State: "live", Argv: []string{"agy"}, Status: &ship.Status{State: triageWorking}, StatusMs: uint64Ptr(7000)},
		{Address: "vps/r1", Name: strPtr("RemoteWork"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}, StatusMs: uint64Ptr(8000)},
	})
	a.session.ApplyMachines([]ship.Machine{{Name: "vps", State: "connected"}})
	a.session.CreateSpaceWithIDs("", "sp_alpha", "alpha", "/alpha", "tb_a1", "api", "a1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "a2")
	a.session.CreateSpaceWithIDs("", "sp_beta", "beta", "/beta", "tb_b1", "web", "b1")
	a.session.CreateSpaceWithIDs("vps", "sp_r1", "alpha", "/r1", "tb_r1", "ops", "vps/r1")
	// Active workspace is beta (must sort first despite alpha being first in SPACES).
	a.session.SelectSpace("", "sp_beta")
	return a
}

func TestBoardWorkspaceGroupingOrderAndLabels(t *testing.T) {
	a := seedGroupedBoardApp(t, 128, 36)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	got := bm.buckets[boardWorking]
	wantOrder := []string{"b1", "a2", "a1", "vps/r1", "u1"}
	if len(got) != len(wantOrder) {
		t.Fatalf("WORKING len=%d, want %d: %+v", len(got), len(wantOrder), got)
	}
	for i, wantAddr := range wantOrder {
		if got[i].addr != wantAddr {
			t.Fatalf("WORKING[%d] = %q, want %q (full=%+v)", i, got[i].addr, wantAddr, got)
		}
	}
	if got[0].spaceLabel != "beta" || got[0].spaceOrder != 0 || got[0].tabName != "web" {
		t.Fatalf("active space metadata wrong: %+v", got[0])
	}
	if got[3].spaceLabel != "alpha ◦ vps" || got[3].tabName != "ops" {
		t.Fatalf("remote peer space metadata wrong: %+v", got[3])
	}
	if got[4].spaceLabel != labelUnmounted || got[4].tabName != "" {
		t.Fatalf("unmounted metadata wrong: %+v", got[4])
	}

	// '/' filter still matches workspace name, tab name, and remote machine name.
	for _, tc := range []struct {
		query string
		want  int
	}{{"beta", 1}, {"ops", 1}, {"vps", 1}, {"alpha", 3}} {
		bm.filter.text = tc.query
		bm.refresh()
		if bm.matchCount != tc.want {
			t.Fatalf("filter %q matched %d, want %d", tc.query, bm.matchCount, tc.want)
		}
	}
}

func TestBoardDesktopGroupingSubheadersSpacersAndNoClip(t *testing.T) {
	a := seedGroupedBoardApp(t, 128, 36)
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	betaY := findRowContaining(a, 34, "beta")
	b1Y := findRowContaining(a, 34, "BetaAgent")
	alphaY := findRowContaining(a, 34, "alpha")
	a2Y := findRowContaining(a, 34, "AlphaPin")
	if betaY < 0 || b1Y != betaY+1 || alphaY <= b1Y {
		t.Fatalf("desktop group layout wrong: beta=%d b1=%d alpha=%d\n%s", betaY, b1Y, alphaY, dumpScreen(a.comp.scr))
	}
	// 1-row pane item: agent icon + name + optional ★ + right-aligned addr (no tab name, • dot, age, or status).
	assertDesktopItemUncluttered(t, a, b1Y, a2Y)
	// 1-row blank spacer between beta group and alpha group.
	inner := modalFramedInnerRect(uv.Rect(0, 0, 128, 36), bm.Bounds(uv.Rect(0, 0, 128, 36)))
	area := modalContentRail(inner, inner.Min.Y+4, 1)
	colW := (area.Dx() - 3) / 4
	wrkX := area.Min.X + colW + 1
	if spacer := strings.TrimSpace(drawnRowSlice(a, alphaY-1, wrkX, wrkX+colW)); spacer != "" {
		t.Fatalf("expected blank spacer before alpha subheader, got %q", spacer)
	}
	if a2Y != alphaY+1 {
		t.Fatalf("expected 0 blank rows after alpha subheader: alpha=%d a2=%d", alphaY, a2Y)
	}
	// Clicking workspace subheader is a no-op; clicking card closes Board.
	tapAt(a, wrkX+2, alphaY)
	if !a.input.hasBoardModal() {
		t.Fatal("clicking desktop workspace subheader should be a no-op")
	}

	// Short 1-row desktop body omits subheaders so selected card stays visible.
	cards := bm.buckets[boardWorking]
	tinyLay := buildColumnLayout(cards, 1, false)
	if len(tinyLay.headers) != 0 || tinyLay.totalLines != len(cards) {
		t.Fatalf("1-row body should omit subheaders: headers=%+v total=%d", tinyLay.headers, tinyLay.totalLines)
	}

	// Sweep scroll across multi-workspace column: selected card is never clipped & first card reveals subheader.
	assertColumnScrollNeverClips(t, cards)
}

func assertDesktopItemUncluttered(t *testing.T, a *App, b1Y, a2Y int) {
	t.Helper()
	itemLine := drawnRowSlice(a, b1Y, 0, 128)
	if !strings.Contains(itemLine, "◈") || !strings.Contains(itemLine, "BetaAgent") || !strings.Contains(itemLine, "b1") {
		t.Fatalf("1-row item missing icon/name/addr: %q", itemLine)
	}
	for _, clutter := range []string{"web", "beta /", "•"} {
		if strings.Contains(itemLine, clutter) {
			t.Fatalf("1-row item leaked clutter %q: %q", clutter, itemLine)
		}
	}
	pinLine := drawnRowSlice(a, a2Y, 0, 128)
	if !strings.Contains(pinLine, "★") || !strings.Contains(pinLine, "AlphaPin") {
		t.Fatalf("pinned 1-row item missing ★ badge: %q", pinLine)
	}
}

func assertColumnScrollNeverClips(t *testing.T, cards []boardCard) {
	t.Helper()
	for viewH := 2; viewH <= 18; viewH++ {
		cardH := columnCardHeight(viewH)
		lay := buildColumnLayout(cards, cardH, showBoardWsHeaders(viewH, cardH))
		for cur := range lay.spans {
			for from := 0; from <= lay.totalLines; from++ {
				sc := clampBoardScroll(cur, from, &lay, viewH)
				sp := lay.spans[cur]
				if sp.startLine < sc || sp.startLine+sp.height > sc+viewH {
					t.Fatalf("desktop viewH=%d cur=%d from=%d clipped: [%d,%d) vs [%d,%d)", viewH, cur, from, sp.startLine, sp.startLine+sp.height, sc, sc+viewH)
				}
			}
		}
	}
}

func TestBoardDesktopScrollDragAndSubheaderContrastAll13Themes(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 128, 22
	a.comp.scr.Resize(128, 22)
	terms := make([]ship.Terminal, 0, 10)
	for i := range 10 {
		terms = append(terms, ship.Terminal{
			Address: fmt.Sprintf("w%d", i), State: "live", Argv: []string{"claude"},
			Status: &ship.Status{State: triageWorking},
		})
	}
	a.session.ApplyInitial(0, terms)
	a.session.CreateSpaceWithIDs("", "sp1", "dev", "/tmp", "tb1", "1", "w0")
	_, _ = a.dispatchAction(actToggleBoard, nil)
	bm := a.input.modals[0].modal.(*boardModal)
	a.comp.renderFrame()

	// Drag column to bottom: last card must be fully visible.
	inner := modalFramedInnerRect(uv.Rect(0, 0, 128, 22), bm.Bounds(uv.Rect(0, 0, 128, 22)))
	area := modalContentRail(inner, inner.Min.Y+4, 1)
	colW := (area.Dx() - 3) / 4
	wrkX := area.Min.X + colW + 2
	mv, end, ok := a.input.hitmap.dispatchDragStart(wrkX, inner.Min.Y+8)
	if !ok || mv == nil {
		t.Fatal("expected drag handler on desktop WORKING column")
	}
	mv(wrkX, -100)
	end(wrkX, -100)
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "w9") {
		t.Fatalf("drag to bottom of WORKING column did not show last card w9:\n%s", dumpScreen(a.comp.scr))
	}

	// Workspace subheader contrast >= 3.0 across all built-in palettes.
	for _, pal := range testBuiltInPalettes() {
		p := normalizePalette(&pal)
		th := deriveTheme(&p)
		mp := modalTextStyles(&p, &th)
		pole := colorPole(th.isLight)
		fg := ensureContrast(mp.mutedFg, mp.rowBg, mp.primaryFg, pole, minModalMutedContrast)
		if r := contrastRatio(fg, mp.rowBg); r < 3.0 {
			t.Fatalf("theme %s workspace subheader contrast %.2f < 3.0", pal.Name, r)
		}
	}
}

func colorPole(isLight bool) uvColor {
	if isLight {
		return rgbC(0x11111b)
	}
	return rgbC(0xffffff)
}

func TestBoardGroupingAddendumInvariants(t *testing.T) {
	// Point #2: short viewport threshold viewH < cardH+1 hides workspace subheaders.
	if showBoardWsHeaders(2, 2) || !showBoardWsHeaders(3, 2) || showBoardWsHeaders(3, 3) || !showBoardWsHeaders(4, 3) {
		t.Fatal("showBoardWsHeaders threshold wrong")
	}

	// Point #4: long remote workspace subheader truncates space name first and keeps " ◦ <machine>".
	got := formatWithHostSuffix("very-long-workspace-name", "vps", 22)
	if !strings.HasSuffix(got, " ◦ vps") {
		t.Fatalf("formatWithHostSuffix dropped host suffix: %q", got)
	}

	// Point #1 & #5: header + first card form one scroll unit; boardVisibleCount counts only fully visible cards.
	cards := []boardCard{
		{addr: "a1", spaceKey: "s1", spaceLabel: "alpha", spaceName: "alpha"},
		{addr: "b1", spaceKey: "s2", spaceLabel: "beta", spaceName: "beta"},
		{addr: "b2", spaceKey: "s2", spaceLabel: "beta", spaceName: "beta"},
	}
	lay := buildColumnLayout(cards, 2, true)
	// Lines: 0=alpha, 1..2=a1, 3=spacer, 4=beta, 5..6=b1, 7..8=b2 (total=9).
	// With viewH=5 (maxSc=4), landing on line 5 (b1.startLine, cutting off beta subheader at line 4) snaps back to 4.
	maxSc := boardMaxScroll(&lay, 5)
	if sc := snapBoardScroll(5, &lay, -1, maxSc); sc != 4 {
		t.Fatalf("snapBoardScroll(5) = %d, want 4 (keep beta subheader attached to first card)", sc)
	}
	// At scroll=0, viewH=6: a1 ([1,3)) is fully visible, b1 ([5,7)) is clipped at bottom -> count == 1.
	if vis := boardVisibleCount(&lay, 0, 6); vis != 1 {
		t.Fatalf("boardVisibleCount(0, 6) = %d, want 1 (fully visible only)", vis)
	}

	// Point #3: unmounted remote pane keeps " ◦ <machine>" on its single uncluttered row.
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 128, 28
	a.comp.scr.Resize(128, 28)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "devbox/t5", Name: strPtr("RemAgent"), State: "live", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "local", "/tmp", "tb1", "1", "sh1")
	_, _ = a.dispatchAction(actToggleBoard, nil)
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "t5 ◦ devbox") {
		t.Fatalf("expected unmounted remote pane to keep host suffix:\n%s", dumpScreen(a.comp.scr))
	}
	// Scrolled-off subheader fallback renders "<space> · <addr>" (or "<space> ◦ <machine> · <addr>").
	scCard := &boardCard{spaceKey: "vps\x00sp1", spaceName: "alpha", spaceLabel: "alpha ◦ vps", localAddr: "r1", machine: "vps"}
	if gotID := boardCardRightID(scCard, false, 30); gotID != "r1" {
		t.Fatalf("visible-header id = %q, want %q", gotID, "r1")
	}
	if gotID := boardCardRightID(scCard, true, 30); gotID != "alpha ◦ vps · r1" {
		t.Fatalf("hidden-header id = %q, want %q", gotID, "alpha ◦ vps · r1")
	}
	if gotID := boardCardRightID(scCard, true, 8); gotID != "r1" {
		t.Fatalf("tight hidden-header id = %q, want fallback %q", gotID, "r1")
	}
}
