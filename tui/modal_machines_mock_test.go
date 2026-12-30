package tui_test

import (
	"context"
	"testing"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/mock"
)

func TestMachinesMockCoreEmptyStateContract(t *testing.T) {
	core := mock.NewCoreClient()
	ctx := context.Background()
	s := ship.NewSession(ship.SessionOptions{})

	added, err := core.AddMachine(ctx, ship.MachineAddRequest{Target: "ssh://vps", Name: "vps"})
	if err != nil {
		t.Fatal(err)
	}
	if added.State != "" {
		t.Fatalf("mock AddMachine returned State=%q, want empty profile", added.State)
	}
	s.UpsertMachine(&added)
	// Connect marks live state connected.
	conn, err := core.ConnectMachine(ctx, "vps")
	if err != nil {
		t.Fatal(err)
	}
	s.UpsertMachine(&conn)

	// RenameMachine returns empty State profile; RenameMachineInSession preserves live state.
	renamed, err := core.RenameMachine(ctx, "vps", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.State != "" {
		t.Fatalf("mock RenameMachine returned State=%q, want empty profile", renamed.State)
	}
	s.RenameMachineInSession("vps", "prod")
	ms := s.Machines()
	if len(ms) != 1 || ms[0].Name != "prod" || ms[0].State != "connected" {
		t.Fatalf("live state lost across RenameMachineInSession: %+v", ms)
	}

	// RemoveMachine unlinks cleanly and ForgetMachine drops it from session.
	if err := core.RemoveMachine(ctx, "prod"); err != nil {
		t.Fatal(err)
	}
	s.ForgetMachine("prod")
	if len(s.Machines()) != 0 {
		t.Fatalf("expected 0 machines after ForgetMachine, got %+v", s.Machines())
	}
}
