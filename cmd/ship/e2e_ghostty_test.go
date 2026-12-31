//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
)

func TestE2EGhosttyBentoChromeAndKittyImageSurvivesResize(t *testing.T) {
	h := newE2EHarness(t)
	h.launchGhosttyShip("ghostty-kitty")
	h.waitForWindows(1)

	term := h.waitForFirstLiveTerminal(12 * time.Second)
	h.waitForNonBlankFrame("01-bento-initial", 10*time.Second)
	origCols, origRows := term.Cols, term.Rows

	// Emit a 180x120 solid bright-green (#00ff44) Kitty Graphics image inside the active shell pane.
	scriptPath := writeKittyGreenEmitterScript(t, h.tmpDir)
	time.Sleep(600 * time.Millisecond)
	h.typeLine("sh " + scriptPath)

	greenBefore := 0
	h.waitCond(10*time.Second, "bright-green Kitty image rendered on Ghostty", func() bool {
		img := h.screenshot("02-kitty-image-before-resize")
		greenBefore = countMatchingPixels(img, isBrightGreenPixel)
		return greenBefore >= 2000
	})
	t.Logf("kitty green pixels before resize: %d (term=%dx%d)", greenBefore, origCols, origRows)

	// Resize Ghostty window via headless sway IPC and verify N1 rehydration + re-placement.
	if out, err := h.swayMsg("floating enable, resize set width 1040 px height 680 px"); err != nil {
		t.Fatalf("swaymsg resize: %v (%s)", err, out)
	}
	var resizedTerm ship.Terminal
	h.waitCond(10*time.Second, "terminal cols/rows shrink after sway resize", func() bool {
		cur, ok := h.getTerminal(term.Address)
		if !ok {
			return false
		}
		resizedTerm = cur
		return cur.Cols < origCols && cur.Rows < origRows
	})
	time.Sleep(350 * time.Millisecond)

	imgAfter := h.screenshot("03-kitty-image-after-resize")
	greenAfter := countMatchingPixels(imgAfter, isBrightGreenPixel)
	t.Logf("kitty green pixels after resize: %d (term=%dx%d)", greenAfter, resizedTerm.Cols, resizedTerm.Rows)
	if greenAfter < 1000 {
		t.Fatalf("N1 regression: Kitty image disappeared after Ghostty resize (green pixels before=%d, after=%d)", greenBefore, greenAfter)
	}
}

func pinDesktopLayout(t *testing.T, h *e2eHarness) {
	t.Helper()
	rawCfg, err := os.ReadFile(h.shipCfgPath)
	if err != nil {
		t.Fatalf("read ship.toml: %v", err)
	}
	if err := os.WriteFile(h.shipCfgPath, append(rawCfg, []byte("layout_mode = \"desktop\"\n")...), 0o600); err != nil { //nolint:gosec // G703: isolated test temp dir ship.toml
		t.Fatalf("write ship.toml: %v", err)
	}
}

func TestE2EGhosttyUnfocusedTilingResizeAndTwoViewers(t *testing.T) {
	h := newE2EHarness(t)
	// Pin desktop mode so halving the 1440px output (~78 cols) exercises desktop
	// 2-pane unfocused tiling resize rather than auto-switching to mobile single-pane mode.
	pinDesktopLayout(t, h)
	v1Proc := h.launchGhosttyShip("ghostty-v1")
	h.waitForWindows(1)

	t1 := h.waitForFirstLiveTerminal(12 * time.Second)
	h.waitForNonBlankFrame("04a-viewer1-full", 10*time.Second)

	// Split horizontally (Ctrl+B -) so Viewer 1 has 2 live panes before testing unfocused blur resize (E1).
	time.Sleep(400 * time.Millisecond)
	h.sendPrefixChord("-")
	t2 := h.waitForNthLiveTerminal(2, map[string]bool{t1.Address: true}, 12*time.Second)
	orig1, orig2 := t1.Cols, t2.Cols
	t.Logf("viewer1 initial 2-pane cols: %s=%d, %s=%d", t1.Address, orig1, t2.Address, orig2)

	// Open a tiled Ghostty running sleep — steals Wayland keyboard focus (real ESC[O] blur via E1!)
	// AND halves Viewer 1's width; assert BOTH panes shrink!
	plainWin := h.launchGhostty("ghostty-plain-tiler", "sh", "-c", "sleep 30")
	h.waitForWindows(2)
	h.waitCond(10*time.Second, "both panes in unfocused viewer1 shrink after Wayland tiling split", func() bool {
		c1, ok1 := h.getTerminal(t1.Address)
		c2, ok2 := h.getTerminal(t2.Address)
		return ok1 && ok2 && c1.Cols > 0 && c2.Cols > 0 && c1.Cols < (orig1*3)/4 && c2.Cols < (orig2*3)/4
	})
	killProcessGroup(plainWin)
	h.waitCond(8*time.Second, "viewer1 reclaims full width after tiler closes", func() bool {
		c1, ok := h.getTerminal(t1.Address)
		return ok && c1.Cols >= (orig1*4)/5
	})

	// Attach Ghostty #2 running a second bin/ship2 on the same HC_SESSION at a smaller floating size.
	v2Proc := h.launchGhosttyShip("ghostty-v2")
	h.waitForWindows(2)
	if out, err := h.swayMsg("floating enable, resize set width 720 px height 640 px"); err != nil {
		t.Fatalf("swaymsg float viewer2: %v (%s)", err, out)
	}
	time.Sleep(400 * time.Millisecond)
	h.assertViewersAlive(t, v1Proc, v2Proc)

	// S1 regression test: focus Viewer 1 (making Viewer 2 unfocused & yielded), split a 3rd pane
	// via Ctrl+B v, then open a plain tiler beside Viewer 1 and assert the newly spawned 3rd pane
	// shrinks cleanly instead of being hijacked by Viewer 2's attach!
	h.focusSwayPID(v1Proc.Process.Pid)
	h.sendPrefixChord("v")
	t3 := h.waitForNthLiveTerminal(3, map[string]bool{t1.Address: true, t2.Address: true}, 12*time.Second)
	orig3 := t3.Cols
	plainWin2 := h.launchGhostty("ghostty-plain-tiler2", "sh", "-c", "sleep 30")
	h.waitForWindows(3)
	h.waitCond(10*time.Second, "newly split 3rd pane shrinks with unfocused viewer1 (S1)", func() bool {
		c3, ok := h.getTerminal(t3.Address)
		return ok && c3.Cols > 0 && c3.Cols < (orig3*3)/4
	})
	killProcessGroup(plainWin2)
	time.Sleep(250 * time.Millisecond)

	// Run cursor-up redraw script in Viewer 1's active pane and assert N3 clean scrollback + 0 resize storm.
	h.focusSwayPID(v1Proc.Process.Pid)
	redrawScript := writeRedrawLoopScript(t, h.tmpDir)
	h.typeLine("sh " + redrawScript)
	var activeOut string
	h.waitCond(10*time.Second, "FRAME-5 and DONE rendered without duplicate LINE2 flood (N3)", func() bool {
		for _, addr := range []string{t3.Address, t2.Address, t1.Address} {
			out := h.hcRead(addr, 200)
			if strings.Contains(out, "FRAME-5") && strings.Contains(out, "DONE") {
				activeOut = out
				return true
			}
		}
		return false
	})
	if strings.Count(activeOut, "LINE2") >= 20 {
		t.Fatalf("N3 regression: excessive duplicate LINE2 lines in scrollback (%d)", strings.Count(activeOut, "LINE2"))
	}
	imgTwo := h.screenshot("04-two-ghostty-viewers")
	h.assertViewersAlive(t, v1Proc, v2Proc)
	if countRegionPixelDiff(imgTwo, image.NewRGBA(imgTwo.Bounds()), 0) < 5000 {
		t.Fatalf("04-two-ghostty-viewers screenshot appears blank")
	}

	assertNoResizeStorm(t, h, 600*time.Millisecond)
}

func (h *e2eHarness) waitForNthLiveTerminal(wantCount int, known map[string]bool, timeout time.Duration) ship.Terminal {
	h.t.Helper()
	var added ship.Terminal
	h.waitCond(timeout, "newly split live terminal in isolated herdr-core", func() bool {
		terms := h.listTerminals()
		live := 0
		for i := range terms {
			if terms[i].IsLive() && terms[i].Cols > 0 && terms[i].Rows > 0 {
				live++
				if !known[terms[i].Address] {
					added = terms[i]
				}
			}
		}
		return live >= wantCount && added.Address != ""
	})
	return added
}

func assertNoResizeStorm(t *testing.T, h *e2eHarness, window time.Duration) {
	t.Helper()
	evCtx, evCancel := context.WithTimeout(context.Background(), window+time.Second)
	defer evCancel()
	es, err := h.client.Subscribe(evCtx)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = es.Close() }()

	sizeEvents := 0
	settleTimer := time.NewTimer(window)
	defer settleTimer.Stop()
	for {
		select {
		case ev, ok := <-es.Events():
			if !ok {
				goto done
			}
			if ev.Type == "size" {
				sizeEvents++
			}
		case <-settleTimer.C:
			goto done
		}
	}
done:
	t.Logf("two-viewer settled size event count over %v: %d", window, sizeEvents)
	if sizeEvents > 2 {
		t.Fatalf("resize storm detected between two Ghostty viewers: %d size events in %v", sizeEvents, window)
	}
}

func TestE2EGhosttyAgyCLIIntegration(t *testing.T) {
	requireE2EBinaries(t, "agy")
	shmBefore := snapshotShipShmFiles()

	h := newE2EHarness(t)
	wsDir := filepath.Join(h.tmpDir, "agy-workspace")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll wsDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "README.md"), []byte("# ship e2e\n"), 0o600); err != nil {
		t.Fatalf("write README.md: %v", err)
	}

	h.workDir = wsDir
	ghosttyProc := h.launchGhosttyShip("ghostty-agy")
	h.waitForWindows(1)
	term := h.waitForFirstLiveTerminal(12 * time.Second)
	h.waitForNonBlankFrame("05a-agy-prelaunch", 10*time.Second)

	// Launch real agy CLI with --no-server inside private HOME so it never connects to real ~/.gemini (E2/E4).
	time.Sleep(600 * time.Millisecond)
	h.typeLine("agy --no-server")
	imgPostConfirm := advanceAgyOnboarding(h, term.Address)

	// Exercise Wayland prefix chords: Ctrl+B a (focus HERD) and Ctrl+B f (open FILES drawer)
	// and assert visible pixel delta in the right-hand FILES drawer region (X >= 1050).
	h.sendPrefixChord("a")
	time.Sleep(250 * time.Millisecond)
	h.sendPrefixChord("f")
	time.Sleep(450 * time.Millisecond)
	imgPanels := h.screenshot("06-agy-panels-open")
	if diff := countRegionPixelDiff(imgPostConfirm, imgPanels, 1050); diff < 500 {
		t.Fatalf("E4: expected FILES drawer pixels to change in X>=1050 after Ctrl+B f, got diff=%d", diff)
	}

	// Resize Ghostty window with agy + panels open and assert PTY cols/rows update in herdr-core.
	beforeResize, _ := h.getTerminal(term.Address)
	if out, err := h.swayMsg("floating enable, resize set width 1100 px height 720 px"); err != nil {
		t.Fatalf("swaymsg resize agy: %v (%s)", err, out)
	}
	h.waitCond(10*time.Second, "agy terminal cols/rows shrink after sway resize", func() bool {
		cur, ok := h.getTerminal(term.Address)
		return ok && cur.Cols < beforeResize.Cols && cur.Rows < beforeResize.Rows
	})
	time.Sleep(350 * time.Millisecond)
	h.screenshot("07-agy-resized")

	// Detach ship2 via Ctrl+B q and verify Ghostty exits cleanly with zero leaked /dev/shm/ship-*.
	h.sendPrefixChord("q")
	exited := make(chan error, 1)
	go func() { exited <- ghosttyProc.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("Ghostty exited with error after Ctrl+B q detach: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Ghostty did not exit within 10s after Ctrl+B q detach")
	}

	assertNoLeakedShipShm(t, shmBefore)
}

func advanceAgyOnboarding(h *e2eHarness, addr string) image.Image {
	h.t.Helper()
	h.waitCond(20*time.Second, "agy foreground process reported by herdr-core", func() bool {
		cur, ok := h.getTerminal(addr)
		return ok && isAgyForeground(&cur)
	})
	var initialScreen string
	h.waitCond(15*time.Second, "agy interactive onboarding or trust prompt rendered on screen", func() bool {
		screen := h.hcRead(addr, 0)
		if strings.Contains(screen, "Welcome to Antigravity CLI") || strings.Contains(screen, "Do you trust") {
			initialScreen = screen
			return true
		}
		return false
	})
	h.screenshot("05-agy-initial-tui")

	h.sendKeys("-s", "40", "-k", "Return", "-s", "80")
	var postScreen string
	h.waitCond(20*time.Second, "agy transitions past initial prompt screen", func() bool {
		screen := h.hcRead(addr, 0)
		if strings.TrimSpace(screen) != "" && screen != initialScreen && !strings.Contains(screen, "Choose your color scheme") {
			postScreen = screen
			return true
		}
		return false
	})
	if strings.Contains(postScreen, "Do you trust") {
		h.sendKeys("-s", "40", "-k", "Return", "-s", "80")
		h.waitCond(20*time.Second, "agy transitions past folder trust prompt", func() bool {
			screen := h.hcRead(addr, 0)
			return strings.TrimSpace(screen) != "" && !strings.Contains(screen, "Do you trust")
		})
	}
	time.Sleep(500 * time.Millisecond)
	return h.screenshot("05b-agy-post-confirm")
}

func isAgyForeground(term *ship.Terminal) bool {
	if term == nil || term.Foreground == nil {
		return false
	}
	if name := strings.ToLower(term.Foreground.Name); strings.Contains(name, "agy") || strings.Contains(name, "antigravity") {
		return true
	}
	for _, a := range term.Foreground.Argv {
		if strings.Contains(strings.ToLower(a), "agy") {
			return true
		}
	}
	return false
}

func assertNoLeakedShipShm(t *testing.T, before map[string]bool) {
	t.Helper()
	var leaked []string
	for name := range snapshotShipShmFiles() {
		if !before[name] {
			leaked = append(leaked, name)
		}
	}
	if len(leaked) > 0 {
		raw, _ := json.Marshal(leaked)
		t.Fatalf("leaked /dev/shm/ship-* files after detach: %s", raw)
	}
}
