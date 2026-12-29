//go:build e2e

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestE2EGhosttyFilesViewerImageAndClose(t *testing.T) {
	h := newE2EHarness(t)
	pinDesktopLayout(t, h)

	workDir := filepath.Join(h.tmpDir, "viewer-work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatalf("mkdir viewer-work: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 160, 120))
	for y := range 120 {
		for x := range 160 {
			img.SetRGBA(x, y, color.RGBA{R: 0, G: 255, B: 68, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
	pngPath := filepath.Join(workDir, "viewer-green.png")
	if err := os.WriteFile(pngPath, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write PNG: %v", err)
	}

	h.launchGhosttyShip("ghostty-viewer")
	h.waitForWindows(1)
	_ = h.waitForFirstLiveTerminal(12 * time.Second)
	h.waitForNonBlankFrame("18-viewer-initial", 10*time.Second)

	time.Sleep(500 * time.Millisecond)
	h.typeLine("cd " + workDir + " && printf '\\033]7;file://localhost" + workDir + "\\007'")
	time.Sleep(500 * time.Millisecond)

	// Open FILES drawer (prefix+f), wait for async listing, press Return to open viewer-green.png.
	h.sendPrefixChord("f")
	time.Sleep(600 * time.Millisecond)
	h.sendKeys("-k", "Return")

	greenOpen := 0
	h.waitCond(10*time.Second, "bright-green image rendered inside FILES viewer on Ghostty", func() bool {
		shot := h.screenshot("18-viewer-image-open")
		greenOpen = countMatchingPixels(shot, isBrightGreenPixel)
		return greenOpen >= 2000
	})
	t.Logf("viewer image green pixels while open: %d", greenOpen)

	// Press Escape to close viewer and assert 0 ghost green pixels remain.
	h.sendKeys("-k", "Escape")
	greenClosed := -1
	h.waitCond(10*time.Second, "viewer image cleared after closing viewer", func() bool {
		shot := h.screenshot("19-viewer-image-closed")
		greenClosed = countMatchingPixels(shot, isBrightGreenPixel)
		return greenClosed == 0
	})
	t.Logf("viewer image green pixels after close: %d", greenClosed)
}
