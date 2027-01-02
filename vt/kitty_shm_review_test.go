//go:build linux

package vt_test

import (
	"os"
	"testing"

	"github.com/jmmaranan/ship/vt"
)

// TestSweepDeadShmFilesCoversShortProbeName keeps the startup sweep in step
// with the short probe name that macOS needs.
func TestSweepDeadShmFilesCoversShortProbeName(t *testing.T) {
	const dead = "ship-p-999999999-ab12cd"
	if err := vt.CreateLocalShmProbe(dead, []byte("x")); err != nil {
		t.Skipf("no /dev/shm here: %v", err)
	}
	t.Cleanup(func() { _ = vt.CleanupDroppedShm(dead) })
	vt.SweepDeadShmFiles()
	if _, err := os.Stat("/dev/shm/" + dead); !os.IsNotExist(err) {
		t.Errorf("%s from a dead process was not swept (err=%v)", dead, err)
	}
}
