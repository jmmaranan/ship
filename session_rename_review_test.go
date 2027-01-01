package ship_test

import (
	"testing"

	"github.com/jmmaranan/ship"
)

func TestRenameRoundTripIgnoresReplyFromBeforeRename(t *testing.T) {
	s := ship.NewSession(ship.SessionOptions{})
	s.ApplyMachines([]ship.Machine{{Name: "a", State: "connected"}})
	s.CreateSpace("a", "s1", "/tmp", "1", "t1")
	_, ver, gen, ok := s.SnapshotForSave("a")
	if !ok {
		t.Fatal("first save did not start")
	}
	s.RenameMachineInSession("a", "b")
	s.RenameMachineInSession("b", "a")
	s.MarkSaved("a", gen, ver+1)
	if md, exists := s.Doc("a"); !exists || !md.Dirty {
		t.Fatal("reply issued before the renames marked the layout saved")
	}
}
