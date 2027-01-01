package tui

import (
	"testing"
)

// TestManualRefreshDuringBackgroundPollReadsAgain: the running poll may have
// read git before the edit the user wants to see, so r must not settle for it.
func TestManualRefreshDuringBackgroundPollReadsAgain(t *testing.T) {
	a := openLiveDrawer(t, t.TempDir())
	d := &a.panels.drawer
	d.pollRefresh(true)
	if !d.autoInFlight {
		t.Fatal("setup: no background poll running")
	}
	polled := d.gen
	a.panels.refreshDrawerForce()
	landDrawerRefresh(a)
	if d.gen == polled && !a.timers.drawerRefreshArmed {
		t.Fatal("r during a background poll neither started nor scheduled a fresh read")
	}
}
