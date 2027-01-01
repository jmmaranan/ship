package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/jmmaranan/ship/cli"
	"github.com/jmmaranan/ship/toml"
)

// TestCommandCatalogMatchesValidActions keeps cli/commands synchronized with
// toml.ValidActions() without breaking the inward import DAG (cli/ cannot
// import toml/).
func TestCommandCatalogMatchesValidActions(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := cli.Run(context.Background(), []string{"commands"}, &cli.GlobalOptions{JSONFlag: true}, &out, &errBuf); code != 0 {
		t.Fatalf("cli commands exit=%d stderr=%q", code, errBuf.String())
	}
	var specs []cli.CommandSpec
	if err := json.Unmarshal(out.Bytes(), &specs); err != nil {
		t.Fatalf("unmarshal commands JSON: %v", err)
	}
	inCatalog := make(map[string]bool, len(specs))
	for _, s := range specs {
		if inCatalog[s.Action] {
			t.Fatalf("duplicate action %q in commandCatalog", s.Action)
		}
		inCatalog[s.Action] = true
	}

	valid := toml.ValidActions()
	validSet := make(map[string]bool, len(valid))
	for _, a := range valid {
		validSet[a] = true
		if !inCatalog[a] {
			t.Errorf("toml.ValidActions() entry %q missing from cli commandCatalog", a)
		}
	}

	// Control-only directional split actions handled directly by tui/control_ops.go.
	controlOnly := map[string]bool{
		"split_left": true,
		"split_up":   true,
	}
	for a := range inCatalog {
		if !validSet[a] && !controlOnly[a] {
			t.Errorf("cli commandCatalog entry %q not in toml.ValidActions() or controlOnly allowlist", a)
		}
	}
}
