package tui

import (
	"context"
	"testing"

	"github.com/jmmaranan/ship"
)

func TestSelectMountSpaceID(t *testing.T) {
	doc := &ship.LayoutDoc{
		Spaces: []ship.Space{
			{ID: "sp-first", Name: "claude-ing", Folder: "/work/claude"},
			{ID: "sp-ship", Name: "ship", Folder: "/work/ship"},
			{ID: "sp-other", Name: "other", Folder: "/work/other"},
			{ID: "sp-ship2", Name: "ship-copy", Folder: "/work/ship"},
		},
	}

	// Active space matches folder -> wins over earlier matching space.
	if got := selectMountSpaceID(doc, "", "sp-ship2", "", "/work/ship/"); got != "sp-ship2" {
		t.Fatalf("active+folder match = %q, want sp-ship2", got)
	}
	// Non-active folder match wins over non-matching active space.
	if got := selectMountSpaceID(doc, "", "sp-other", "", "/work/ship"); got != "sp-ship" {
		t.Fatalf("folder match = %q, want sp-ship", got)
	}
	// Active space fallback when no folder matches.
	if got := selectMountSpaceID(doc, "", "sp-other", "", "/work/unmatched"); got != "sp-other" {
		t.Fatalf("active fallback = %q, want sp-other", got)
	}
	// Spaces[0] fallback when active space is on another machine or missing.
	if got := selectMountSpaceID(doc, "remote", "sp-other", "", "/work/unmatched"); got != "sp-first" {
		t.Fatalf("Spaces[0] fallback = %q, want sp-first", got)
	}
	// Empty doc returns "".
	if got := selectMountSpaceID(&ship.LayoutDoc{}, "", "", "", "/work/ship"); got != "" {
		t.Fatalf("empty doc = %q, want empty", got)
	}
}

func TestFocusOrMountTerminalSpaceSelection(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/work/claude"},
		{Address: "t2", State: "live", Cwd: "/work/ship"},
		{Address: "t3", State: "live", Cwd: "/work/ship"},
		{Address: "t4", State: "live", Cwd: "/work/elsewhere"},
		{Address: "t5", State: "live", Cwd: "/work/active"},
	})
	a.session.CreateSpaceWithIDs("", "sp-first", "claude-ing", "/work/claude", "tb1", "1", "t1")
	a.session.CreateSpaceWithIDs("", "sp-ship", "ship", "/work/ship", "tb2", "1", "t2")
	a.session.CreateSpaceWithIDs("", "sp-active", "active", "/work/active", "tb3", "1", "t5")
	a.session.SelectSpace("", "sp-active")

	// t3 cwd matches sp-ship -> mounts in sp-ship (not sp-first or sp-active).
	a.focusOrMountTerminal("t3")
	md, _ := a.session.Doc("")
	sp3, _, _ := md.Doc.FindTerminal("t3")
	if sp3 == nil || sp3.ID != "sp-ship" {
		t.Fatalf("t3 mounted in %+v, want sp-ship", sp3)
	}

	// Re-select sp-active; t4 has no folder match -> mounts in sp-active (not sp-first).
	a.session.SelectSpace("", "sp-active")
	a.focusOrMountTerminal("t4")
	md, _ = a.session.Doc("")
	sp4, _, _ := md.Doc.FindTerminal("t4")
	if sp4 == nil || sp4.ID != "sp-active" {
		t.Fatalf("t4 mounted in %+v, want sp-active", sp4)
	}
}

func TestCallerUnmountDefersLabelClearAndCancelsOnRemount(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.opts.Caller = "t1"
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/tmp", Labels: map[string]string{
			ship.LabelSpace: "sp1", ship.LabelTab: "tb1", ship.LabelWhere: "main / 1",
		}},
		{Address: "t2", State: "live", Cwd: "/tmp"},
	})
	a.session.CreateSpaceWithIDs("", "sp1", "main", "/tmp", "tb1", "1", "t1")
	a.session.CreateTabWithID("", "sp1", "tb2", "2", "t2")
	a.session.FocusTerminal("t1")

	// Queue unmount-only dispose directly without DocSet completion.
	a.sync.disposeTerminals([]string{"t1"})
	if !a.sync.pendingCloses["t1"] {
		t.Fatal("expected t1 queued in pendingCloses with clearLabels=true")
	}

	// Re-mount t1 before DocSet commits -> pending clear MUST be canceled!
	a.focusOrMountTerminal("t1")
	if _, ok := a.sync.pendingCloses["t1"]; ok {
		t.Fatal("pendingCloses should be cleared when t1 is re-mounted")
	}

	// Closing t1 node now and flushing savedDoc WITH t1 still mounted skips clear.
	a.sync.pendingCloses = map[string]bool{"t1": true}
	md, _ := a.session.Doc("")
	a.sync.flushPendingCloses("", &md.Doc)
	if _, ok := a.sync.pendingCloses["t1"]; ok {
		t.Fatal("expected pendingCloses entry consumed when savedDoc still mounts t1")
	}

	// CAS conflict replay must re-remove pending closed panes so conflicts never revive them.
	a.sync.pendingCloses = map[string]bool{"t1": false}
	if !a.sync.reapplyPendingCloses("") {
		t.Fatal("expected reapplyPendingCloses to re-remove resurrected t1")
	}
	md, _ = a.session.Doc("")
	if _, _, n := md.Doc.FindTerminal("t1"); n != nil {
		t.Fatal("t1 must stay removed after reapplyPendingCloses")
	}
	_ = context.Background()
}
