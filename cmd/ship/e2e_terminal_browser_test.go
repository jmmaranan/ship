//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const terminalBrowserTestHTML = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<style>
  html, body { margin: 0; padding: 0; background: #0044ff; color: #ffffff; font-family: sans-serif; }
  .banner { height: 140px; background: #ff5500; display: flex; align-items: center; padding: 16px; gap: 16px; }
  button { font-size: 20px; padding: 12px 24px; background: #00ee55; color: #000000; border: none; }
  button.clicked { background: #ff00cc; color: #ffffff; }
  input { font-size: 20px; padding: 10px; width: 280px; }
  #pulse { width: 120px; height: 80px; background: #ffee00; animation: p 0.6s infinite alternate; }
  @keyframes p { from { opacity: 0.4; } to { opacity: 1.0; } }
  .scrollband { height: 900px; background: linear-gradient(#0044ff 0%, #0044ff 45%, #00ffdd 55%, #00ffdd 100%); }
</style>
</head>
<body>
  <div class="banner">
    <button id="btn" onclick="this.classList.toggle('clicked'); document.body.style.background='#cc00ff';">CLICK ME</button>
    <input id="inp" placeholder="type here" oninput="document.title='VAL:'+this.value">
    <div id="pulse"></div>
  </div>
  <div class="scrollband"></div>
</body>
</html>`

func TestE2EGhosttyTerminalBrowserRenderingAndTwoViewers(t *testing.T) {
	tbBin := requireE2EBinaries(t, "terminal-browser")["terminal-browser"]
	shmBefore := snapshotBrowserAndShipShm()

	h := newE2EHarness(t)
	configureIsolatedTerminalBrowser(t, h, tbBin)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(terminalBrowserTestHTML))
	}))
	defer srv.Close()

	t.Cleanup(func() {
		stopIsolatedTerminalBrowser(h, tbBin)
	})

	v1Proc := h.launchGhosttyShip("ghostty-tb-v1")
	h.waitForWindows(1)
	_ = h.waitForFirstLiveTerminal(15 * time.Second)
	h.waitForNonBlankFrame("10-tb-initial-shell", 12*time.Second)

	// Launch terminal-browser inside ship2's active pane against the local test page.
	time.Sleep(500 * time.Millisecond)
	h.typeLine("terminal-browser open " + srv.URL)

	// Wait until the bright orange banner (#ff5500) and blue body (#0044ff) render crisply on Ghostty.
	h.waitCond(25*time.Second, "terminal-browser orange banner and blue body rendered", func() bool {
		img := h.screenshot("11-tb-rendered")
		orange := countMatchingPixels(img, isBrightOrangePixel)
		blue := countMatchingPixels(img, isBrightBluePixel)
		return orange >= 3000 && blue >= 5000
	})

	// Drive click, typing (via real Wayland wtype -> Ghostty -> ship2!), and scroll
	// via isolated terminal-browser action -- (asserted strictly with t.Fatalf).
	// Note: headless sway with WLR_LIBINPUT_NO_DEVICES=1 has no wl_pointer device
	// (seat0 capabilities=2, keyboard only), so pointer click/scroll use action --.
	bKey := firstBrowserKey(t, h, tbBin)
	runBrowserAction(t, h, tbBin, bKey, "click", "#btn")
	h.waitCond(10*time.Second, "click on #btn turned button magenta", func() bool {
		img := h.screenshot("12-tb-clicked")
		return countMatchingPixels(img, isBrightMagentaPixel) >= 3000
	})

	runBrowserAction(t, h, tbBin, bKey, "click", "#inp")
	time.Sleep(150 * time.Millisecond)
	h.focusSwayPID(v1Proc.Process.Pid)
	h.typeText("ship-v2")
	h.waitCond(10*time.Second, "Wayland typing through ship2 updated page title to VAL:ship-v2", func() bool {
		return strings.Contains(getBrowserTitle(t, h, tbBin, bKey), "VAL:ship-v2")
	})
	imgTyped := h.screenshot("13-tb-typed")

	runBrowserAction(t, h, tbBin, bKey, "scroll", "down", "600")
	h.waitCond(10*time.Second, "scroll revealed cyan lower band and scrolled orange banner offscreen", func() bool {
		img := h.screenshot("14-tb-scrolled")
		return countMatchingPixels(img, isBrightOrangePixel) < 500 && countRegionPixelDiff(imgTyped, img, 0) >= 2000
	})

	// Resize Ghostty window and verify browser remains crisply rendered.
	if out, err := h.swayMsg("floating enable, resize set width 1080 px height 720 px"); err != nil {
		t.Fatalf("swaymsg resize tb: %v (%s)", err, out)
	}
	time.Sleep(700 * time.Millisecond)
	imgResized := h.screenshot("15-tb-resized")
	if countMatchingPixels(imgResized, isBrightCyanPixel) < 1000 && countMatchingPixels(imgResized, isBrightOrangePixel) < 1000 {
		t.Fatalf("terminal-browser image vanished after Ghostty resize")
	}

	// Font zoom via Ghostty Ctrl+= (triggers CellSizeEvent -> SendFacts).
	h.focusSwayPID(v1Proc.Process.Pid)
	h.sendKeys("-s", "40", "-M", "ctrl", "-k", "equal", "-m", "ctrl")
	time.Sleep(600 * time.Millisecond)
	imgZoom := h.screenshot("16-tb-zoomed")
	if countMatchingPixels(imgZoom, isBrightCyanPixel) < 3000 {
		t.Fatalf("terminal-browser image lost after font zoom (cyan=%d)", countMatchingPixels(imgZoom, isBrightCyanPixel))
	}

	// Re-tile v1 so v1 and v2 render side by side on the 1440x900 output.
	_, _ = h.swayMsg("floating disable")
	time.Sleep(300 * time.Millisecond)

	// Open second Ghostty viewer on the same HC_SESSION simultaneously (Option A SHM hard-links).
	v2Proc := h.launchGhosttyShip("ghostty-tb-v2")
	h.waitForWindows(2)
	h.waitCond(15*time.Second, "second viewer renders terminal-browser simultaneously", func() bool {
		img := h.screenshot("17-tb-two-viewers")
		left := countRegionMatching(img, 0, img.Bounds().Dx()/2, isBrightCyanPixel)
		right := countRegionMatching(img, img.Bounds().Dx()/2, img.Bounds().Dx(), isBrightCyanPixel)
		return left >= 1500 && right >= 1500
	})

	// Clean teardown: verify both Ghostty viewers stayed alive, then stop daemon & detach gracefully.
	h.assertViewersAlive(t, v1Proc, v2Proc)
	stopIsolatedTerminalBrowser(h, tbBin)
	h.focusSwayPID(v2Proc.Process.Pid)
	h.sendPrefixChord("q")
	_ = v2Proc.Wait()
	h.focusSwayPID(v1Proc.Process.Pid)
	h.sendPrefixChord("q")
	_ = v1Proc.Wait()

	assertNoGhosttyKittyErrors(t, h, "ghostty-tb-v1.log", "ghostty-tb-v2.log")

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(diffShm(shmBefore, snapshotBrowserAndShipShm())) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	if leaked := diffShm(shmBefore, snapshotBrowserAndShipShm()); len(leaked) > 0 {
		raw, _ := json.Marshal(leaked)
		t.Fatalf("leaked /dev/shm files after teardown: %s", raw)
	}
}

func getBrowserTitle(t *testing.T, h *e2eHarness, tbBin, browserKey string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tbBin, "action", "--browser", browserKey, "--", "get", "title") //nolint:gosec // G204: fixed terminal-browser action command in isolated env
	cmd.Env = h.isolatedEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func assertNoGhosttyKittyErrors(t *testing.T, h *e2eHarness, logNames ...string) {
	t.Helper()
	for _, name := range logNames {
		raw, err := os.ReadFile(filepath.Join(h.tmpDir, name)) //nolint:gosec // G304: test temp dir ghostty log
		if err != nil {
			continue
		}
		txt := string(raw)
		if strings.Contains(txt, "unable to open shared memory") {
			t.Fatalf("%s contains 'unable to open shared memory':\n%s", name, txt)
		}
		if strings.Contains(txt, "image not found") {
			t.Fatalf("%s contains 'image not found':\n%s", name, txt)
		}
	}
}

func configureIsolatedTerminalBrowser(t *testing.T, h *e2eHarness, tbBin string) {
	t.Helper()
	settingsDir := filepath.Join(h.homeDir, ".config", "terminal-browser")
	if err := os.MkdirAll(settingsDir, 0o700); err != nil {
		t.Fatalf("MkdirAll terminal-browser config dir: %v", err)
	}
	settings := map[string]any{
		"telemetry": map[string]any{
			"usage":        false,
			"crashReports": false,
		},
		"updates": map[string]any{
			"check": false,
		},
	}
	raw, err := json.MarshalIndent(settings, "", "  ")
	if err == nil {
		_ = os.WriteFile(filepath.Join(settingsDir, "settings.json"), raw, 0o600)
	}
	for _, kv := range [][2]string{
		{"telemetry.usage", "off"},
		{"telemetry.crashReports", "off"},
		{"updates.check", "off"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, tbBin, "config", "set", kv[0], kv[1]) //nolint:gosec // G204: fixed terminal-browser config command
		cmd.Env = h.isolatedEnv()
		_ = cmd.Run()
		cancel()
	}
}

func firstBrowserKey(t *testing.T, h *e2eHarness, tbBin string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tbBin, "ls", "--all")
	cmd.Env = h.isolatedEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("terminal-browser ls: %v (%s)", err, string(out))
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.Contains(fields[0], "-") && fields[0][0] >= '0' && fields[0][0] <= '9' {
			return fields[0]
		}
	}
	t.Fatalf("no browser key found in terminal-browser ls output:\n%s", string(out))
	return ""
}

func runBrowserAction(t *testing.T, h *e2eHarness, tbBin, browserKey string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	full := append([]string{"action", "--browser", browserKey, "--"}, args...)
	cmd := exec.CommandContext(ctx, tbBin, full...) //nolint:gosec // G204: fixed terminal-browser action command in isolated env
	cmd.Env = h.isolatedEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("terminal-browser %v: %v (%s)", full, err, strings.TrimSpace(string(out)))
	}
}

func stopIsolatedTerminalBrowser(h *e2eHarness, tbBin string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tbBin, "shutdown")
	cmd.Env = h.isolatedEnv()
	_ = cmd.Run()
}

func snapshotBrowserAndShipShm() map[string]bool {
	out := make(map[string]bool)
	entries, err := os.ReadDir("/dev/shm")
	if err != nil {
		return out
	}
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, "ship-") || strings.HasPrefix(name, "px-") {
			out[name] = true
		}
	}
	return out
}

func diffShm(before, after map[string]bool) []string {
	var leaked []string
	for name := range after {
		if !before[name] {
			leaked = append(leaked, name)
		}
	}
	return leaked
}

func isBrightOrangePixel(r, g, b uint8) bool {
	return r >= 210 && g >= 50 && g <= 130 && b <= 40
}

func isBrightBluePixel(r, g, b uint8) bool {
	return b >= 200 && r <= 50 && g <= 110
}

func isBrightMagentaPixel(r, g, b uint8) bool {
	return r >= 180 && b >= 180 && g <= 60
}

func isBrightCyanPixel(r, g, b uint8) bool {
	return g >= 200 && b >= 180 && r <= 60
}

func countRegionMatching(img image.Image, minX, maxX int, pred func(r, g, b uint8) bool) int {
	b := img.Bounds()
	x0 := max(minX, b.Min.X)
	x1 := min(maxX, b.Max.X)
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := x0; x < x1; x++ {
			if pred(pixelRGB(img, x, y)) {
				n++
			}
		}
	}
	return n
}
