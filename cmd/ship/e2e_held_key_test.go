//go:build e2e

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestE2EHeldDismissKeyDoesNotReachPane holds a real key in Ghostty. Ghostty
// sends key repeats without a repeat marker, so unit tests that set IsRepeat
// cannot stand in for this.
func TestE2EHeldDismissKeyDoesNotReachPane(t *testing.T) {
	h := newE2EHarness(t)
	pinDesktopLayout(t, h)
	h.launchGhosttyShip("ghostty-held-key")
	h.waitForWindows(1)
	_ = h.waitForFirstLiveTerminal(12 * time.Second)
	h.waitForNonBlankFrame("held-key-initial", 10*time.Second)
	time.Sleep(500 * time.Millisecond)

	// hold returns what a cat running in the pane received while key was held.
	hold := func(name, key, openChord string) string {
		out := filepath.Join(h.tmpDir, name+".txt")
		h.typeLine("cat > " + out)
		time.Sleep(400 * time.Millisecond)
		if openChord != "" {
			h.sendPrefixChord(openChord)
			time.Sleep(900 * time.Millisecond)
		}
		h.sendKeys("-P", key, "-s", "1500", "-p", key)
		time.Sleep(400 * time.Millisecond)
		h.sendKeys("-k", "Return")
		time.Sleep(200 * time.Millisecond)
		h.sendKeys("-M", "ctrl", "-k", "c", "-m", "ctrl")
		time.Sleep(400 * time.Millisecond)
		raw, err := os.ReadFile(out) //nolint:gosec // G304: test temp dir file
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return strings.TrimSpace(string(raw))
	}

	if got := strings.Count(hold("control", "q", ""), "q"); got < 5 {
		t.Fatalf("control: held q reached the pane %d times; key repeat is not working here", got)
	}
	for _, tc := range []struct{ name, key, chord string }{
		{"files-q", "q", "f"},
		{"files-esc", "Escape", "f"},
		{"settings-esc", "Escape", ","},
	} {
		if got := hold(tc.name, tc.key, tc.chord); got != "" {
			t.Errorf("%s: dismissing key kept held leaked %d bytes into the pane: %.40q", tc.name, len(got), got)
		}
	}
}
