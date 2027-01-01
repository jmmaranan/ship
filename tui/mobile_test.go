package tui

import (
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func dumpScreen(scr uv.Screen) string {
	b := scr.Bounds()
	var sb strings.Builder
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if y > b.Min.Y {
			sb.WriteByte('\n')
		}
		for x := b.Min.X; x < b.Max.X; {
			c := scr.CellAt(x, y)
			if c == nil || c.Content == "" {
				sb.WriteByte(' ')
				x++
				continue
			}
			sb.WriteString(c.Content)
			x += max(1, c.Width)
		}
	}
	return sb.String()
}

func seedMobileTwoPaneApp(t *testing.T, w, h int) *App {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Argv: []string{"bash"}},
		{Address: "t2", State: "live", Cwd: "/tmp", Argv: []string{"agy"}, Status: &ship.Status{State: "blocked"}},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "alpha", "/tmp", "tb1", "1", "t1")
	_, _ = a.session.SplitFocused(ship.NodeRow, "t2")
	_ = a.session.FocusTerminal("t1")
	for _, addr := range []string{"t1", "t2"} {
		rt := newPaneRuntime(a, addr, 20, 10)
		t.Cleanup(rt.close)
		a.runtimes[addr] = rt
	}
	return a
}

func TestMobileBreakpointAndSetLayoutModeAction(t *testing.T) {
	cases := []struct {
		w    int
		mode string
		want bool
	}{
		{79, "auto", true},
		{80, "auto", false},
		{60, "", true},
		{0, "auto", false},
		{140, "mobile", true},
		{40, "desktop", false},
		{50, "  MOBILE ", true},
		{50, "Desktop", false},
	}
	for _, tc := range cases {
		if got := isMobileViewport(tc.w, 24, tc.mode); got != tc.want {
			t.Fatalf("isMobileViewport(%d, 24, %q) = %v, want %v", tc.w, tc.mode, got, tc.want)
		}
	}

	a := newTestAppInternal(t, ship.DefaultConfig())
	a.comp.width, a.comp.height = 100, 30
	// Cycle: auto -> mobile -> desktop -> auto.
	for _, want := range []string{"mobile", "desktop", "auto"} {
		res, err := a.dispatchAction("set_layout_mode", nil)
		if err != nil {
			t.Fatalf("set_layout_mode cycle: %v", err)
		}
		if m := res.(map[string]any)["layout_mode"]; m != want {
			t.Fatalf("cycle got %v, want %q", m, want)
		}
	}
	if _, err := a.dispatchAction("set_layout_mode", map[string]any{"mode": "mobile"}); err != nil {
		t.Fatalf("explicit mobile: %v", err)
	}
	if !a.isMobile() {
		t.Fatal("expected forced mobile at 100 cols")
	}
	if _, err := a.dispatchAction("set_layout_mode", map[string]any{"mode": "invalid"}); !ship.IsErrorKind(err, ship.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for invalid mode, got %v", err)
	}
}

func assertMobileButtonsClickable(t *testing.T, a *App, hits *HitMap, w int) {
	t.Helper()
	wantOrder := []mobileMenuAction{
		mobileActWorking, mobileActBlocked, mobileActDone,
		mobileActSearch, mobileActFiles, mobileActChanges,
	}
	st := mobileBarState{
		focus:   panelNone,
		counts:  mobileTriageCounts{blocked: 1},
		spinner: spinnerFrames[0],
	}
	innerW := w - 2*mobileMenuPadX
	btns, gap := buildMobileMenuButtons(innerW, &st)
	totalW := mobileButtonsTotalWidth(btns, gap)
	x := mobileMenuPadX
	if totalW < innerW {
		x += (innerW - totalW) / 2
	}
	for i, b := range btns {
		a.input.popModalNow(modalHubID)
		a.input.popModalNow(modalBoardID)
		a.panels.focus = panelSpaces
		clickX := min(x+b.width/2, w-mobileMenuPadX-1)
		if _, _, ok := hits.dispatchClick(clickX, 0); !ok {
			t.Fatalf("width %d button %d (%q) at x=%d not clickable", w, i, b.label, clickX)
		}
		assertMobileBtnResult(t, a, w, b.label, wantOrder[i])
		x += b.width + gap
	}
}

func assertMobileBtnResult(t *testing.T, a *App, w int, label string, act mobileMenuAction) {
	t.Helper()
	triageTargets := map[mobileMenuAction]boardBucket{
		mobileActWorking: boardWorking,
		mobileActBlocked: boardBlocked,
		mobileActDone:    boardDone,
	}
	if want, isTriage := triageTargets[act]; isTriage {
		if bucket, ok := a.input.activeBoardBucket(); !ok || bucket != want {
			t.Fatalf("width %d %q got (%v,%v), want (%v,true)", w, label, bucket, ok, want)
		}
		return
	}
	switch act {
	case mobileActSearch:
		if !a.input.hasHubModal() {
			t.Fatalf("width %d %q did not open hub modal", w, label)
		}
	case mobileActFiles:
		if a.panels.focus != panelFiles {
			t.Fatalf("width %d %q set focus=%v, want panelFiles", w, label, a.panels.focus)
		}
	case mobileActChanges:
		if a.panels.focus != panelChanges {
			t.Fatalf("width %d %q set focus=%v, want panelChanges", w, label, a.panels.focus)
		}
	}
}

func TestMobileMenuBarButtonsClicksAndResponsiveTiers(t *testing.T) {
	widths := []struct {
		w          int
		wantLabels []string
	}{
		{16, []string{"0", "1", "0", "SRC", "FIL", "CHG"}},
		{20, []string{"0", "1", "0", "SRC", "FIL", "CHG"}},
		{32, []string{" 0 ", " 1 ", " 0 ", "SRC", "FIL", "CHG"}},
		{34, []string{"⠖ 0", "! 1", "● 0", "SEARCH", "FILES", "CHANGES"}},
		{46, []string{" ⠖ 0 ", " ! 1 ", " ● 0 ", " SEARCH ", " FILES ", " CHANGES "}},
		{60, []string{" ⠖ 0 ", " ! 1 ", " ● 0 ", " SEARCH ", " FILES ", " CHANGES "}},
		{79, []string{" ⠖ 0 ", " ! 1 ", " ● 0 ", " SEARCH ", " FILES ", " CHANGES "}},
	}
	for _, tc := range widths {
		a := seedMobileTwoPaneApp(t, tc.w, 10)
		a.cfg.StatusBar = false
		a.comp.renderFrame()
		buf := uv.NewScreenBuffer(tc.w, 1)
		var hits HitMap
		a.comp.drawMobileMenuBar(&buf, uv.Rect(0, 0, tc.w, 1), &hits)
		line := dumpBuf(&buf)
		for _, lbl := range tc.wantLabels {
			if !strings.Contains(line, lbl) {
				t.Fatalf("width %d menu bar missing %q in %q", tc.w, lbl, line)
			}
		}
		assertMobileButtonsClickable(t, a, &hits, tc.w)
	}
	lay5 := computeResponsiveLayout(uv.Rect(0, 0, 50, 5), &ship.Config{LayoutMode: "auto"}, false, 28)
	if lay5.bottom.Empty() || lay5.bottom.Min.Y != 4 {
		t.Fatalf("expected mobile menu bar at Y=4 for height 5, got %+v", lay5.bottom)
	}
	lay4 := computeResponsiveLayout(uv.Rect(0, 0, 50, 4), &ship.Config{LayoutMode: "auto"}, false, 28)
	if !lay4.bottom.Empty() {
		t.Fatalf("expected no mobile menu bar for height 4, got %+v", lay4.bottom)
	}
}

func TestMobileMenuBarContrastAcrossPaletteMatrix(t *testing.T) {
	// Generate 40 distinct dark, light, near-black, vivid, and low-contrast palettes.
	bases := [][3]uint8{
		{0x00, 0x00, 0x00}, {0x0d, 0x11, 0x17}, {0x1e, 0x1e, 0x2e}, {0x28, 0x2a, 0x36},
		{0x2e, 0x34, 0x40}, {0x3c, 0x38, 0x36}, {0xf5, 0xf5, 0xf5}, {0xef, 0xf1, 0xf5},
		{0xfb, 0xf1, 0xc7}, {0xff, 0xff, 0xff},
	}
	focuses := [][3]uint8{
		{0xff, 0x9e, 0x64}, {0xfe, 0x64, 0x0b}, {0xfa, 0xb3, 0x87}, {0x88, 0xc0, 0xd0},
	}
	palettes := make([]ship.Palette, 0, len(bases)*len(focuses))
	for _, bg := range bases {
		isLight := bg[0] > 180
		txt := color.RGBA{R: 0xec, G: 0xef, B: 0xf4, A: 0xff}
		sub := color.RGBA{R: 0x40, G: 0x44, B: 0x55, A: 0xff} // intentionally dim to test ensureContrast
		if isLight {
			txt = color.RGBA{R: 0x22, G: 0x22, B: 0x33, A: 0xff}
			sub = color.RGBA{R: 0xc0, G: 0xc4, B: 0xd0, A: 0xff}
		}
		for _, fc := range focuses {
			palettes = append(palettes, normalizePalette(&ship.Palette{
				Name:    "test",
				Bg:      color.RGBA{R: bg[0], G: bg[1], B: bg[2], A: 0xff},
				Focus:   color.RGBA{R: fc[0], G: fc[1], B: fc[2], A: 0xff},
				Text:    txt,
				Subtext: sub,
				Red:     color.RGBA{R: 0x99, G: 0x11, B: 0x11, A: 0xff},
			}))
		}
	}
	if len(palettes) < 38 {
		t.Fatalf("expected >= 38 test palettes, got %d", len(palettes))
	}
	for i := range palettes {
		pal := &palettes[i]
		th := deriveTheme(pal)
		activeFg := contrastInk(pal.Focus)
		if r := contrastRatio(activeFg, pal.Focus); r < minPillContrast {
			t.Fatalf("palette %d active contrast %.2f < %.1f", i, r, minPillContrast)
		}
		inactiveFg := ensureContrast(pal.Subtext, th.ChipBg, pal.Text, contrastInk(th.ChipBg), minInactiveContrast)
		if r := contrastRatio(inactiveFg, th.ChipBg); r < minInactiveContrast {
			t.Fatalf("palette %d inactive contrast %.2f < %.1f", i, r, minInactiveContrast)
		}
		if r := contrastRatio(th.RedOnSubtle, th.RedSubtle); r < minPillContrast {
			t.Fatalf("palette %d alerted AGENTS contrast %.2f < %.1f", i, r, minPillContrast)
		}
	}
}

func TestMobileExclusiveSingleViewAndKittyGraphicsHideRestore(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	a.cfg.KittyGraphics = true
	a.comp.gfx.confirmDirect()
	rt1 := a.runtimes["t1"]
	rt1.vt.SetGraphicsConfig(true, paneGraphicsSink{hg: a.comp.gfx, addr: "t1", pane: rt1.vt})
	_, _ = rt1.vt.Write([]byte("\x1b[1;1H\x1b_Ga=T,f=32,s=20,v=20,i=1,p=1,C=1;AAAA\x1b\\"))
	_ = a.comp.gfx.takePreBytes()

	// In SHIP view: TabBar omits desktop << / >> toggles, Kitty placement is visible.
	a.panels.focus = panelNone
	a.comp.renderFrame()
	if strings.Contains(dumpScreen(a.comp.scr), " << ") || strings.Contains(dumpScreen(a.comp.scr), " >> ") {
		t.Fatalf("mobile SHIP tab bar must omit desktop << / >> toggles:\n%s", dumpScreen(a.comp.scr))
	}
	if len(a.comp.gfx.prevPlacements) != 1 {
		t.Fatalf("expected 1 active Kitty placement in mobile SHIP, got %d", len(a.comp.gfx.prevPlacements))
	}

	// Switch to SPACES/HERD/FILES/CHANGES -> only that single panel renders and Kitty placements clear.
	for _, tc := range []struct {
		id      panelID
		heading string
		absent  string
	}{
		{panelSpaces, "SPACES", "HERD 2"},
		{panelHerd, "HERD", "alpha"},
		{panelFiles, "FILES", "CHANGES"},
		{panelChanges, "CHANGES", "SPACES 1"},
	} {
		a.panels.focusMobilePanel(tc.id)
		a.comp.renderFrame()
		body := dumpScreen(a.comp.scr)
		// Exclude bottom menu bar rows when checking exclusive single-view heading.
		rows := strings.Split(body, "\n")
		upper := strings.Join(rows[:len(rows)-mobileBottomBarHeight(len(rows))], "\n")
		if !strings.Contains(upper, tc.heading) {
			t.Fatalf("mobile view %v missing heading %q:\n%s", tc.id, tc.heading, upper)
		}
		if strings.Contains(upper, tc.absent) {
			t.Fatalf("mobile view %v leaked sibling %q:\n%s", tc.id, tc.absent, upper)
		}
		if len(a.comp.gfx.prevPlacements) != 0 {
			t.Fatalf("mobile view %v did not hide Kitty placements: %+v", tc.id, a.comp.gfx.prevPlacements)
		}
	}

	// Returning to SHIP restores Kitty placement cleanly.
	a.panels.focusMobilePanel(panelNone)
	a.comp.renderFrame()
	if len(a.comp.gfx.prevPlacements) != 1 {
		t.Fatalf("returning to mobile SHIP did not restore Kitty placement: %d", len(a.comp.gfx.prevPlacements))
	}
}

func assertDesktopPrefsUnchanged(t *testing.T, a *App) {
	t.Helper()
	p := &a.panels
	if !a.cfg.SidebarVisible || !p.drawerOpen || !p.spacesFolded || !p.herdFolded || !p.filesFolded || !p.changesFolded {
		t.Fatal("desktop sidebar/drawer/fold flags were mutated across mobile round-trip")
	}
}

func TestMobileSplitProjectionCycleAndDesktopRestore(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	a.cfg.SidebarVisible, a.panels.drawerOpen = true, true
	a.panels.spacesFolded, a.panels.herdFolded = true, true
	a.panels.filesFolded, a.panels.changesFolded = true, true
	a.syncPaneSizes()

	if w1, _ := a.runtimes["t1"].vt.Size(); w1 != 58 {
		t.Fatalf("mobile focused pane t1 width = %d, want 58", w1)
	}
	if a.session.IsZoomed() {
		t.Fatal("mobile projection must not mutate session zoom state")
	}

	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "1/2") {
		t.Fatalf("expected 1/2 badge on mobile split header:\n%s", dumpScreen(a.comp.scr))
	}
	a.comp.cycleMobilePane(1)
	if a.activeTerminalAddr() != "t2" {
		t.Fatalf("cycleMobilePane(1) focused %q, want t2", a.activeTerminalAddr())
	}
	if w2, _ := a.runtimes["t2"].vt.Size(); w2 != 58 {
		t.Fatalf("mobile focused pane t2 width = %d, want 58", w2)
	}
	a.comp.renderFrame()
	if !strings.Contains(dumpScreen(a.comp.scr), "2/2") {
		t.Fatalf("expected 2/2 badge after cycling:\n%s", dumpScreen(a.comp.scr))
	}

	_, _ = a.dispatchAction("focus_left", nil)
	if a.activeTerminalAddr() != "t1" {
		t.Fatalf("focus_left focused %q, want t1", a.activeTerminalAddr())
	}

	a.input.prefixArmed = true
	a.comp.renderFrame()
	if row := strings.Split(dumpScreen(a.comp.scr), "\n")[18]; !strings.Contains(row, "PREFIX") {
		t.Fatalf("expected PREFIX mode bar on mobile bottom bar row, got %q", row)
	}
	a.input.prefixArmed = false
	a.comp.renderFrame()
	if row := strings.Split(dumpScreen(a.comp.scr), "\n")[18]; !strings.Contains(row, "SEARCH") {
		t.Fatalf("expected mobile menu bar restored after prefix cleared, got %q", row)
	}

	a.comp.width, a.comp.height = 120, 30
	a.comp.scr.Resize(120, 30)
	a.syncPaneSizes()
	assertDesktopPrefsUnchanged(t, a)
	dw1, _ := a.runtimes["t1"].vt.Size()
	dw2, _ := a.runtimes["t2"].vt.Size()
	if dw1 >= 58 || dw2 >= 58 || dw1 <= 0 || dw2 <= 0 {
		t.Fatalf("desktop split widths not restored: t1=%d t2=%d", dw1, dw2)
	}
}

func assertMobileToggleChords(t *testing.T, a *App) {
	t.Helper()
	for _, tc := range []struct {
		act  string
		want panelID
	}{
		{"toggle_spaces", panelSpaces},
		{"toggle_herd", panelHerd},
		{"toggle_files", panelFiles},
		{"toggle_changes", panelChanges},
		{"toggle_drawer", panelFiles},
	} {
		_, _ = a.dispatchAction(tc.act, nil)
		if a.panels.focus != tc.want {
			t.Fatalf("%s set focus=%v, want %v", tc.act, a.panels.focus, tc.want)
		}
		_, _ = a.dispatchAction(tc.act, nil)
		if a.panels.focus != panelNone {
			t.Fatalf("second %s did not return to SHIP, got %v", tc.act, a.panels.focus)
		}
	}
}

func TestMobileChordsTabEscFoldGuardAndDrawerRefresh(t *testing.T) {
	a := seedMobileTwoPaneApp(t, 60, 20)
	a.cfg.SidebarVisible, a.panels.drawerOpen = false, false

	assertMobileToggleChords(t, a)
	if a.cfg.SidebarVisible || a.panels.drawerOpen {
		t.Fatal("mobile chords mutated desktop SidebarVisible or drawerOpen")
	}

	assertMobileTabRingRotation(t, a)
	a.panels.focusMobilePanel(panelSpaces)
	a.panels.handleKey(uv.KeyPressEvent{Code: 'h'})
	if a.panels.spacesFolded {
		t.Fatal("mobile h/Left must not fold SPACES box")
	}
	a.panels.handleKey(uv.KeyPressEvent{Code: uv.KeyEscape})
	if a.panels.focus != panelNone {
		t.Fatalf("Esc did not return to SHIP, got %v", a.panels.focus)
	}

	a.panels.focusMobilePanel(panelSpaces)
	a.comp.renderFrame()
	a.panels.handleKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	if a.panels.focus != panelNone {
		t.Fatalf("SPACES Enter did not return to SHIP, got %v", a.panels.focus)
	}

	initTestBG(t, &a.loop)
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "hello.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: tmp}})
	a.panels.focusMobilePanel(panelFiles)
	a.panels.drawer.maybeRefresh()
	a.loop.wg.Wait()
	a.loop.drainPosts()
	if !a.panels.drawer.loaded || len(a.panels.drawer.files) == 0 {
		t.Fatalf("mobile FILES failed to refresh: loaded=%v files=%d", a.panels.drawer.loaded, len(a.panels.drawer.files))
	}

	a.panels.focus = panelChanges
	a.panels.drawer.changes = []drawerChangeEntry{{code: "M", path: "hello.txt"}}
	a.panels.drawer.applyFilesOnlySnapshot(&drawerFilesSnapshot{
		targetRel: "hello.txt", isReveal: true, files: a.panels.drawer.files,
	})
	if a.panels.focus != panelFiles || a.panels.drawerOpen {
		t.Fatalf("CHANGES reveal got focus=%v drawerOpen=%v", a.panels.focus, a.panels.drawerOpen)
	}
}
