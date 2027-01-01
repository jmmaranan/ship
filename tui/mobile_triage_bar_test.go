package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmmaranan/ship"
)

func seedMobileTriageApp(t *testing.T, w, h int) *App {
	t.Helper()
	a := seedMobileTwoPaneApp(t, w, h)
	initTestBG(t, &a.loop)
	a.sync.client = &modalOpsMockClient{}
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"agy"}, Status: &ship.Status{State: triageWorking}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"claude"}, Status: &ship.Status{State: triageWorking}},
		{Address: "t3", State: "live", Cwd: "/tmp", Argv: []string{"codex"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t4", State: "live", Cwd: "/tmp", Argv: []string{"gemini"}, Status: &ship.Status{State: triageError}},
		{Address: "t5", State: "live", Cwd: "/tmp", Argv: []string{"agy"}, Turn: 2, Status: &ship.Status{State: triageDone}},
		{Address: "t6", State: "live", Cwd: "/tmp", Argv: []string{"agy"}}, // idle agent
		// Plain shells must never count toward mobile agent triage badges.
		{Address: "t7", State: "live", Cwd: "/tmp", Argv: []string{"/bin/bash"}, Status: &ship.Status{State: triageBlocked}},
		{Address: "t8", State: "live", Cwd: "/tmp", Argv: []string{"/bin/zsh"}, Status: &ship.Status{State: triageWorking}},
		// Exited agent must never count.
		{Address: "t9", State: "finished", Cwd: "/tmp", Argv: []string{"agy"}, Turn: 1, Status: &ship.Status{State: triageDone}},
	})
	return a
}

func TestMobileTriageCountsParityWithBoard(t *testing.T) {
	a := seedMobileTriageApp(t, 60, 24)
	counts := mobileAgentTriageCounts(a.session)
	if counts.working != 2 || counts.blocked != 2 || counts.done != 1 {
		t.Fatalf("mobileAgentTriageCounts = %+v, want {working:2 blocked:2 done:1}", counts)
	}
	a.input.openBoardModal()
	bm := a.input.modals[0].modal.(*boardModal)
	if counts.working != len(bm.buckets[boardWorking]) ||
		counts.blocked != len(bm.buckets[boardBlocked]) ||
		counts.done != len(bm.buckets[boardDone]) {
		t.Fatalf("triage counts %+v out of parity with boardModal (%d, %d, %d)",
			counts, len(bm.buckets[boardWorking]), len(bm.buckets[boardBlocked]), len(bm.buckets[boardDone]))
	}
	if mobileAgentTriageCounts(nil) != (mobileTriageCounts{}) {
		t.Fatal("nil session should yield zero triage counts")
	}
}

func TestMobileTriageFourTierCascadeAndTinyViewports(t *testing.T) {
	st := mobileBarState{
		counts:  mobileTriageCounts{working: 12, blocked: 3, done: 4},
		spinner: spinnerFrames[0],
	}
	cases := []struct {
		w       int
		wantLbl []string
		wantGap int
	}{
		{60, []string{" ⠖ 12 ", " ! 3 ", " ● 4 ", " SEARCH ", " FILES ", " CHANGES "}, 1},
		{44, []string{"⠖ 12", "! 3", "● 4", "SEARCH", "FILES", "CHANGES"}, 1},
		{30, []string{" 12 ", " 3 ", " 4 ", "SRC", "FIL", "CHG"}, 1},
		{20, []string{"12", "3", "4", "SRC", "FIL", "CHG"}, 1},
		{16, []string{"12", "3", "4", "SRC", "FIL", "CHG"}, 0},
	}
	for _, tc := range cases {
		btns, gap := buildMobileMenuButtons(tc.w, &st)
		if gap != tc.wantGap {
			t.Fatalf("width %d gap=%d, want %d", tc.w, gap, tc.wantGap)
		}
		got := make([]string, len(btns))
		for i := range btns {
			got[i] = btns[i].label
		}
		if !slices.Equal(got, tc.wantLbl) {
			t.Fatalf("width %d labels=%q, want %q", tc.w, got, tc.wantLbl)
		}
	}

	// Render cleanly without panics across ultra-narrow and tiny viewports.
	for _, sz := range [][2]int{{40, 5}, {60, 6}, {16, 10}, {79, 24}} {
		a := seedMobileTriageApp(t, sz[0], sz[1])
		a.comp.renderFrame()
	}
}

func TestMobileTriageTapOpenSwitchToggleAndTwoRowHitbox(t *testing.T) {
	a := seedMobileTriageApp(t, 60, 24)
	a.comp.renderFrame()
	row := drawnRowSlice(a, 22, 0, 60)
	wx := findColInRow(row, "⠖ 2")
	bx := findColInRow(row, "! 2")
	dx := findColInRow(row, "● 1")
	if wx < 0 || bx < 0 || dx < 0 {
		t.Fatalf("missing triage pills in bar: %q", row)
	}

	// Tap bottom spacer row (y=23) directly under Working pill -> opens Board on WORKING.
	tapAt(a, wx+1, 23)
	assertBoardSectionOpen(t, a, boardWorking)
	a.comp.renderFrame()
	assertSingleActiveMobileBtn(t, a, mobileActWorking)

	// Tap Blocked while Board is open on WORKING -> switches directly to BLOCKED without closing.
	tapAt(a, bx+1, 22)
	assertBoardSectionOpen(t, a, boardBlocked)
	a.comp.renderFrame()
	assertSingleActiveMobileBtn(t, a, mobileActBlocked)

	// Tap Done while filtering was active -> clears filtering and jumps to DONE.
	bm := a.input.modals[0].modal.(*boardModal)
	bm.filtering = true
	tapAt(a, dx+1, 22)
	assertBoardSectionOpen(t, a, boardDone)
	if bm.filtering {
		t.Fatal("tapping triage pill did not clear bm.filtering")
	}

	// Navigating to IDLE highlights zero triage pills active.
	bm.jumpToBucket(int(boardIdle))
	a.comp.renderFrame()
	btns, _ := buildMobileMenuButtons(60, &mobileBarState{
		counts: mobileAgentTriageCounts(a.session), boardOpen: true, boardBucket: boardIdle,
	})
	for i := range btns {
		if btns[i].active {
			t.Fatalf("expected 0 active triage pills on boardIdle, got %+v", btns[i])
		}
	}

	// Re-open DONE via tap, then tap DONE again -> toggles Board closed back to panelNone.
	tapAt(a, dx+1, 22)
	assertBoardSectionOpen(t, a, boardDone)
	tapAt(a, dx+1, 22)
	if a.input.hasBoardModal() || a.panels.focus != panelNone {
		t.Fatalf("2nd Done tap did not close Board: board=%v focus=%v", a.input.hasBoardModal(), a.panels.focus)
	}

	// Margin/gap click is an absorbed no-op.
	tapAt(a, 0, 22)
	if a.input.hasBoardModal() || a.input.hasHubModal() || a.panels.focus != panelNone {
		t.Fatal("margin tap triggered an action")
	}
}

func TestMobileBottomBarCenteredTransientModeSpacers(t *testing.T) {
	a := seedMobileTriageApp(t, 60, 24)
	a.input.prefixArmed = true
	a.comp.renderFrame()
	if top := drawnRowSlice(a, 21, 0, 60); strings.TrimSpace(top) != "" {
		t.Fatalf("expected blank BarBg top spacer at y=21 under PREFIX, got %q", top)
	}
	if mid := drawnRowSlice(a, 22, 0, 60); !strings.Contains(mid, "PREFIX") {
		t.Fatalf("expected PREFIX mode bar centered on y=22, got %q", mid)
	}
	if bot := drawnRowSlice(a, 23, 0, 60); strings.TrimSpace(bot) != "" {
		t.Fatalf("expected blank BarBg bottom spacer at y=23 under PREFIX, got %q", bot)
	}
	for _, sy := range []int{21, 23} {
		if c := a.comp.scr.CellAt(2, sy); c == nil || c.Style.Bg != a.theme.BarBg {
			t.Fatalf("PREFIX spacer y=%d bg=%+v, want BarBg=%v", sy, c, a.theme.BarBg)
		}
	}
}

func TestMobileBottomBarHorizontalPadding(t *testing.T) {
	// Verify 1-col horizontal BarBg padding on left (x=0) and right (x=w-1) even at tight widths.
	for _, w := range []int{14, 16, 20, 44, 60} {
		pa := seedMobileTriageApp(t, w, 24)
		pa.comp.renderFrame()
		for _, sx := range []int{0, w - 1} {
			for _, sy := range []int{21, 22, 23} {
				c := pa.comp.scr.CellAt(sx, sy)
				if c == nil || c.Style.Bg != pa.theme.BarBg || strings.TrimSpace(c.Content) != "" {
					t.Fatalf("w=%d pad cell (%d,%d) = %+v, want blank BarBg=%v", w, sx, sy, c, pa.theme.BarBg)
				}
			}
			_, _, handled := pa.input.hitmap.dispatchClick(sx, 22)
			if !handled || pa.input.hasBoardModal() || pa.input.hasHubModal() || pa.panels.focus != panelNone {
				t.Fatalf("w=%d pad col x=%d click triggered action (handled=%v focus=%v)", w, sx, handled, pa.panels.focus)
			}
		}
	}
}

func TestMobileTriageAddendumEdgeCases(t *testing.T) {
	a := seedMobileTriageApp(t, 60, 14)
	a.comp.renderFrame()
	row := drawnRowSlice(a, 12, 0, 60)
	wx := findColInRow(row, "⠖ 2")
	bx := findColInRow(row, "! 2")
	dx := findColInRow(row, "● 1")
	if wx < 0 || bx < 0 || dx < 0 {
		t.Fatalf("missing triage pills in bar: %q", row)
	}

	// 1. Jumping to DONE places the DONE header at the top of the accordion list (not stranded at bottom).
	tapAt(a, dx+1, 12)
	a.comp.renderFrame()
	bm := a.input.modals[len(a.input.modals)-1].modal.(*boardModal)
	acc := bm.accordionRows()
	if bm.accScroll <= 0 || bm.accCursor >= len(acc) || !acc[bm.accCursor].isHeader || acc[bm.accCursor].bucket != boardDone {
		t.Fatalf("jump to DONE did not anchor header: scroll=%d cursor=%d", bm.accScroll, bm.accCursor)
	}
	if lay := buildAccordionLayoutOpts(acc, accordionCardHeight(6), true); lay.spans[bm.accCursor].startLine != bm.accScroll {
		t.Fatalf("DONE header startLine=%d, want topLine=%d", lay.spans[bm.accCursor].startLine, bm.accScroll)
	}

	// 2. Stale filter text is cleared on triage tap so counts stay in 1:1 parity with the bar.
	bm.filter.set("nonexistent-query")
	bm.filtering = true
	bm.refresh()
	if bm.matchCount != 0 {
		t.Fatalf("expected 0 matches under stale filter, got %d", bm.matchCount)
	}
	tapAt(a, wx+1, 12)
	if bm.filter.text != "" || bm.filtering || len(bm.buckets[boardWorking]) != 2 {
		t.Fatalf("triage tap did not clear stale filter: text=%q filtering=%v working=%d",
			bm.filter.text, bm.filtering, len(bm.buckets[boardWorking]))
	}
	assertMobileTriageCollapsedBuriedAndLightHues(t, a, bm, wx, bx)
}

func assertMobileTriageCollapsedBuriedAndLightHues(t *testing.T, a *App, bm *boardModal, wx, bx int) {
	t.Helper()
	// 3. Collapsed active section expands instead of closing on tap.
	bm.expanded[boardWorking] = false
	tapAt(a, wx+1, 12)
	if !a.input.hasBoardModal() || !bm.expanded[boardWorking] {
		t.Fatalf("tapping collapsed active section closed board instead of expanding: open=%v expanded=%v",
			a.input.hasBoardModal(), bm.expanded[boardWorking])
	}

	// 4. Buried boardModal (under activityModal) never highlights active and is brought to top on tap.
	a.input.openActivityModal(activityTabNotifications)
	if _, ok := a.input.activeBoardBucket(); ok {
		t.Fatal("buried boardModal reported activeBoardBucket ok=true")
	}
	a.comp.renderFrame()
	tapAt(a, bx+1, 12)
	if len(a.input.modals) != 1 || !a.input.hasBoardModal() {
		t.Fatalf("tap over buried boardModal did not bring board to top: modals=%d", len(a.input.modals))
	}
	assertBoardSectionOpen(t, a, boardBlocked)

	// 5. Zero-count pills keep distinct semantic hues on light themes (catppuccin_latte).
	latte := ship.Palette{
		Name: "catppuccin_latte", Bg: rgbC(0xeff1f5), Surface: rgbC(0xe6e9ef), SurfaceHi: rgbC(0xdce0e8),
		Border: rgbC(0xbcc0cc), Focus: rgbC(0xfe640b), Accent: rgbC(0x1e66f5), Text: rgbC(0x4c4f69),
		Subtext: rgbC(0x5c5f77), Muted: rgbC(0x8c8fa1), Green: rgbC(0x40a02b), Yellow: rgbC(0xdf8e1d),
		Red: rgbC(0xd20f39), Blue: rgbC(0x1e66f5),
	}
	th := deriveTheme(&latte)
	btns, _ := buildMobileMenuButtons(60, &mobileBarState{counts: mobileTriageCounts{}})
	sW := mobileBtnStyle(&btns[0], &latte, &th).Fg
	sB := mobileBtnStyle(&btns[1], &latte, &th).Fg
	sD := mobileBtnStyle(&btns[2], &latte, &th).Fg
	if sW == sB || sB == sD || sW == sD {
		t.Fatalf("catppuccin_latte zero-count pills lost distinct hues: W=%v B=%v D=%v", sW, sB, sD)
	}
}

func assertBoardSectionOpen(t *testing.T, a *App, want boardBucket) {
	t.Helper()
	got, open := a.input.activeBoardBucket()
	if !open || got != want {
		t.Fatalf("activeBoardBucket = (%v,%v), want (%v,true)", got, open, want)
	}
	bm := a.input.modals[0].modal.(*boardModal)
	if !bm.expanded[want] {
		t.Fatalf("target section %v was not expanded", want)
	}
	if bm.selectedHeader != int(want) {
		t.Fatalf("selectedHeader=%d, want %d", bm.selectedHeader, want)
	}
}

func TestMobileTriageSpinnerAndIconStyleOff(t *testing.T) {
	a := seedMobileTriageApp(t, 60, 24)
	a.cfg.IconStyle = "off"
	a.cfg.AnimateSpinner = true
	a.panels.spinnerFrame = 0
	a.comp.renderFrame()
	if !strings.Contains(drawnRowSlice(a, 22, 0, 60), spinnerFrames[0]+" 2") {
		t.Fatalf("expected animated spinner frame 0 with icon_style=off: %q", drawnRowSlice(a, 22, 0, 60))
	}
	a.panels.spinnerFrame = 3
	a.comp.renderFrame()
	if !strings.Contains(drawnRowSlice(a, 22, 0, 60), spinnerFrames[3]+" 2") {
		t.Fatalf("expected animated spinner frame 3 with icon_style=off: %q", drawnRowSlice(a, 22, 0, 60))
	}
	// Static frame[0] when working == 0 even if spinnerFrame > 0.
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"agy"}},
	})
	a.comp.renderFrame()
	if !strings.Contains(drawnRowSlice(a, 22, 0, 60), spinnerFrames[0]+" 0") {
		t.Fatalf("expected static spinner frame 0 when working==0: %q", drawnRowSlice(a, 22, 0, 60))
	}
}

func TestMobileTriageContrastAllThemesAndTiers(t *testing.T) {
	palettes := []ship.Palette{
		{Name: "catppuccin", Bg: rgbC(0x1e1e2e), Surface: rgbC(0x181825), SurfaceHi: rgbC(0x313244), Border: rgbC(0x45475a), Focus: rgbC(0xfab387), Accent: rgbC(0x89b4fa), Text: rgbC(0xcdd6f4), Subtext: rgbC(0xbac2de), Muted: rgbC(0x6c7086), Green: rgbC(0xa6e3a1), Yellow: rgbC(0xf9e2af), Red: rgbC(0xf38ba8), Blue: rgbC(0x89b4fa)},
		{Name: "catppuccin_latte", Bg: rgbC(0xeff1f5), Surface: rgbC(0xe6e9ef), SurfaceHi: rgbC(0xdce0e8), Border: rgbC(0xbcc0cc), Focus: rgbC(0xfe640b), Accent: rgbC(0x1e66f5), Text: rgbC(0x4c4f69), Subtext: rgbC(0x5c5f77), Muted: rgbC(0x8c8fa1), Green: rgbC(0x40a02b), Yellow: rgbC(0xdf8e1d), Red: rgbC(0xd20f39), Blue: rgbC(0x1e66f5)},
		{Name: "tokyo_night", Bg: rgbC(0x1a1b26), Surface: rgbC(0x24283b), SurfaceHi: rgbC(0x2f3549), Border: rgbC(0x3b4261), Focus: rgbC(0xff9e64), Accent: rgbC(0x7aa2f7), Text: rgbC(0xc0caf5), Subtext: rgbC(0xa9b1d6), Muted: rgbC(0x565f89), Green: rgbC(0x9ece6a), Yellow: rgbC(0xe0af68), Red: rgbC(0xf7768e), Blue: rgbC(0x7aa2f7)},
		{Name: "tokyo_night_day", Bg: rgbC(0xe1e2e7), Surface: rgbC(0xd5d6db), SurfaceHi: rgbC(0xc8c9ce), Border: rgbC(0xa8aecb), Focus: rgbC(0xb15c00), Accent: rgbC(0x2e7de9), Text: rgbC(0x3760bf), Subtext: rgbC(0x6172b0), Muted: rgbC(0x848cb5), Green: rgbC(0x587539), Yellow: rgbC(0x8c6c3e), Red: rgbC(0xf52a65), Blue: rgbC(0x2e7de9)},
		{Name: "dracula", Bg: rgbC(0x282a36), Surface: rgbC(0x343746), SurfaceHi: rgbC(0x44475a), Border: rgbC(0x4f5266), Focus: rgbC(0xffb86c), Accent: rgbC(0xbd93f9), Text: rgbC(0xf8f8f2), Subtext: rgbC(0xd6d8e3), Muted: rgbC(0x6272a4), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x8be9fd)},
		{Name: "nord", Bg: rgbC(0x2e3440), Surface: rgbC(0x3b4252), SurfaceHi: rgbC(0x434c5e), Border: rgbC(0x4c566a), Focus: rgbC(0xd08770), Accent: rgbC(0x88c0d0), Text: rgbC(0xeceff4), Subtext: rgbC(0xd8dee9), Muted: rgbC(0x616e88), Green: rgbC(0xa3be8c), Yellow: rgbC(0xebcb8b), Red: rgbC(0xbf616a), Blue: rgbC(0x81a1c1)},
		{Name: "gruvbox", Bg: rgbC(0x282828), Surface: rgbC(0x32302f), SurfaceHi: rgbC(0x3c3836), Border: rgbC(0x504945), Focus: rgbC(0xfe8019), Accent: rgbC(0x83a598), Text: rgbC(0xebdbb2), Subtext: rgbC(0xd5c4a1), Muted: rgbC(0x928374), Green: rgbC(0xb8bb26), Yellow: rgbC(0xfabd2f), Red: rgbC(0xfb4934), Blue: rgbC(0x83a598)},
		{Name: "gruvbox_light", Bg: rgbC(0xfbf1c7), Surface: rgbC(0xf2e5bc), SurfaceHi: rgbC(0xebdbb2), Border: rgbC(0xd5c4a1), Focus: rgbC(0xaf3a03), Accent: rgbC(0x076678), Text: rgbC(0x3c3836), Subtext: rgbC(0x504945), Muted: rgbC(0x7c6f64), Green: rgbC(0x79740e), Yellow: rgbC(0xb57614), Red: rgbC(0x9d0006), Blue: rgbC(0x076678)},
		{Name: "one_dark", Bg: rgbC(0x282c34), Surface: rgbC(0x2c313c), SurfaceHi: rgbC(0x3e4451), Border: rgbC(0x4b5263), Focus: rgbC(0xd19a66), Accent: rgbC(0x61afef), Text: rgbC(0xabb2bf), Subtext: rgbC(0x9da5b4), Muted: rgbC(0x5c6370), Green: rgbC(0x98c379), Yellow: rgbC(0xe5c07b), Red: rgbC(0xe06c75), Blue: rgbC(0x61afef)},
		{Name: "solarized", Bg: rgbC(0x002b36), Surface: rgbC(0x073642), SurfaceHi: rgbC(0x0b4351), Border: rgbC(0x586e75), Focus: rgbC(0xcb4b16), Accent: rgbC(0x268bd2), Text: rgbC(0xeee8d5), Subtext: rgbC(0x93a1a1), Muted: rgbC(0x657b83), Green: rgbC(0x859900), Yellow: rgbC(0xb58900), Red: rgbC(0xdc322f), Blue: rgbC(0x268bd2)},
		{Name: "vantablack", Bg: rgbC(0x050505), Surface: rgbC(0x0c0c0c), SurfaceHi: rgbC(0x181818), Border: rgbC(0x2a2a2a), Focus: rgbC(0x5e9eff), Accent: rgbC(0x7ab4ff), Text: rgbC(0xe6e6e6), Subtext: rgbC(0x9e9e9e), Muted: rgbC(0x5c5c5c), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x7ab4ff)},
		{Name: "everforest", Bg: rgbC(0x2d353b), Surface: rgbC(0x343f44), SurfaceHi: rgbC(0x3d484d), Border: rgbC(0x4f585e), Focus: rgbC(0xe69875), Accent: rgbC(0x7fbbb3), Text: rgbC(0xd3c6aa), Subtext: rgbC(0x9da9a0), Muted: rgbC(0x7a8478), Green: rgbC(0xa7c080), Yellow: rgbC(0xdbbc7f), Red: rgbC(0xe67e80), Blue: rgbC(0x7fbbb3)},
		{Name: "rose_pine", Bg: rgbC(0x191724), Surface: rgbC(0x1f1d2e), SurfaceHi: rgbC(0x26233a), Border: rgbC(0x403d52), Focus: rgbC(0xebbcba), Accent: rgbC(0xc4a7e7), Text: rgbC(0xe0def4), Subtext: rgbC(0x908caa), Muted: rgbC(0x6e6a86), Green: rgbC(0x31748f), Yellow: rgbC(0xf6c177), Red: rgbC(0xeb6f92), Blue: rgbC(0x9ccfd8)},
	}
	states := []mobileBarState{
		{counts: mobileTriageCounts{working: 0, blocked: 0, done: 0}},
		{counts: mobileTriageCounts{working: 2, blocked: 1, done: 3}},
		{counts: mobileTriageCounts{working: 2, blocked: 1, done: 3}, boardOpen: true, boardBucket: boardBlocked},
	}
	for i := range palettes {
		assertPaletteMobileBarContrast(t, &palettes[i], states)
	}
}

func assertPaletteMobileBarContrast(t *testing.T, pal *ship.Palette, states []mobileBarState) {
	t.Helper()
	th := deriveTheme(pal)
	for _, w := range []int{20, 60} {
		for _, st := range states {
			st.spinner = spinnerFrames[0]
			btns, _ := buildMobileMenuButtons(w, &st)
			for j := range btns {
				style := mobileBtnStyle(&btns[j], pal, &th)
				cr := contrastRatio(style.Fg, style.Bg)
				isTriage := btns[j].act == mobileActWorking || btns[j].act == mobileActBlocked || btns[j].act == mobileActDone
				want := minInactiveContrast
				if btns[j].active || (isTriage && (btns[j].count > 0 || btns[j].compact)) {
					want = minPillContrast
				}
				if cr < want {
					t.Errorf("%s w=%d btn=%q active=%v count=%d compact=%v: contrast %.2f < %.1f",
						pal.Name, w, btns[j].label, btns[j].active, btns[j].count, btns[j].compact, cr, want)
				}
			}
		}
	}
}
