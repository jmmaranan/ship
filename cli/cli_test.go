package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/cli"
	"github.com/jmmaranan/ship/mock"
)

func TestCLISubcommandsJSONAndText(t *testing.T) {
	mc := &mock.Controller{
		ExecuteFunc: func(_ context.Context, req ship.ControlRequest) (any, error) {
			if req.Op == "ls" {
				return map[string]any{
					"live_tui": true,
					"spaces": []any{
						map[string]any{
							"index": 1, "id": "sp1", "name": "work",
							"tabs": []any{
								map[string]any{
									"id": "tb1", "name": "main",
									"panes": []any{
										map[string]any{"terminal": "t1", "name": "api", "status": "idle"},
										map[string]any{"terminal": "t2a", "name": "agent", "status": "blocked"},
									},
								},
							},
						},
					},
				}, nil
			}
			if req.Op == "status" {
				return map[string]any{"active_space_id": "sp1", "active_tab_id": "tb1", "active_node_id": "nd1", "active_terminal": "t1", "theme": "tokyo_night"}, nil
			}
			return map[string]any{"ok": true}, nil
		},
	}
	opts := &cli.GlobalOptions{Controller: mc, Caller: "t1", StdoutIsTTY: false}

	// Piped auto-JSON for ls & status.
	var out, errBuf bytes.Buffer
	if code := cli.Run(context.Background(), []string{"ls"}, opts, &out, &errBuf); code != 0 {
		t.Fatalf("ls exit=%d stderr=%q", code, errBuf.String())
	}
	var lsResp map[string]any
	if err := json.Unmarshal(out.Bytes(), &lsResp); err != nil || lsResp["live_tui"] != true {
		t.Fatalf("expected JSON ls output, got %q (err=%v)", out.String(), err)
	}

	// Unknown flag / unexpected positional arg on status/ls MUST exit 2.
	errBuf.Reset()
	if code := cli.Run(context.Background(), []string{"status", "--extra"}, opts, &out, &errBuf); code != 2 {
		t.Fatalf("status --extra exit=%d, want 2", code)
	}
	errBuf.Reset()
	if code := cli.Run(context.Background(), []string{"ls", "--bogus"}, opts, &out, &errBuf); code != 2 {
		t.Fatalf("ls --bogus exit=%d, want 2", code)
	}
	errBuf.Reset()
	if code := cli.Run(context.Background(), []string{"ls", "extra"}, opts, &out, &errBuf); code != 2 {
		t.Fatalf("ls extra exit=%d, want 2", code)
	}

	// Post-subcommand --text and --session flags work.
	out.Reset()
	errBuf.Reset()
	var reconfigured string
	postOpts := &cli.GlobalOptions{
		Controller: mc, StdoutIsTTY: false,
		Reconfigure: func(session, _, _ string) { reconfigured = session },
	}
	if code := cli.Run(context.Background(), []string{"ls", "--text", "--session", "alpha"}, postOpts, &out, &errBuf); code != 0 {
		t.Fatalf("ls --text --session alpha exit=%d stderr=%q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "space 1: work") || reconfigured != "alpha" {
		t.Fatalf("post-subcommand flags failed: out=%q reconfigured=%q", out.String(), reconfigured)
	}

	// help / --help / -h exit 0 with usage on stdout; unknown subcommand exits 2.
	assertCLIHelpAndUnknown(t, opts, postOpts, mc)
	assertCLIBatchAndExactRequests(t, mc, opts)
}

func assertCLIHelpAndUnknown(t *testing.T, opts, postOpts *cli.GlobalOptions, _ *mock.Controller) {
	t.Helper()
	var out, errBuf bytes.Buffer
	for _, hArg := range [][]string{{"help"}, {"--help"}, {"-h"}, {"ls", "--help"}} {
		out.Reset()
		errBuf.Reset()
		if code := cli.Run(context.Background(), hArg, opts, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Fatalf("%v exit=%d out=%q", hArg, code, out.String())
		}
	}
	errBuf.Reset()
	if code := cli.Run(context.Background(), []string{"lss"}, opts, &out, &errBuf); code != 2 || !strings.Contains(errBuf.String(), "hint:") {
		t.Fatalf("unknown subcommand exit=%d stderr=%q", code, errBuf.String())
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"commands"}, postOpts, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "split_right") {
		t.Fatalf("commands failed: code=%d out=%q", code, out.String())
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"skill"}, opts, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "ship ls") {
		t.Fatalf("skill failed: code=%d out=%q", code, out.String())
	}
}

func assertCLIBatchAndExactRequests(t *testing.T, mc *mock.Controller, opts *cli.GlobalOptions) {
	t.Helper()
	cases := cliBatchCases()
	for _, tc := range cases {
		assertExactCLIReq(t, mc, opts, tc.argv, tc.wantOp, tc.wantAc, tc.check)
	}
	assertCLISplitAndToastEdgeCases(t, mc, opts)
	assertCLISizeAndHintErrors(t, opts)
}

type cliReqCase struct {
	argv   []string
	wantOp string
	wantAc string
	check  func(req ship.ControlRequest) bool
}

func cliBatchCases() []cliReqCase {
	return []cliReqCase{
		{
			argv:   []string{"split", "--left", "--size", "0.4", "--cwd", "/repo", "--no-focus", "--", "vim", "a.go"},
			wantOp: "do", wantAc: "split_left",
			check: func(r ship.ControlRequest) bool {
				return r.Caller == "t1" && r.Args["focus"] == false && r.Args["size"] == 0.4 && r.Args["cwd"] == "/repo"
			},
		},
		{
			argv:   []string{"ws", "new", "--no-focus", "nf"},
			wantOp: "do", wantAc: "new_space",
			check: func(r ship.ControlRequest) bool {
				return r.Args["focus"] == false && r.Args["name"] == "nf"
			},
		},
		{
			argv:   []string{"do", "rename_space", "--space_id", "sp1", "--name", "007"},
			wantOp: "do", wantAc: "rename_space",
			check: func(r ship.ControlRequest) bool {
				s, ok := r.Args["name"].(string)
				return ok && s == "007"
			},
		},
		{
			argv:   []string{"do", "new_space", "--name", "true"},
			wantOp: "do", wantAc: "new_space",
			check: func(r ship.ControlRequest) bool {
				s, ok := r.Args["name"].(string)
				return ok && s == "true"
			},
		},
		{
			argv:   []string{"do", "new_tab", "--name", "1.5", "--focus", "false"},
			wantOp: "do", wantAc: "new_tab",
			check: func(r ship.ControlRequest) bool {
				s, ok := r.Args["name"].(string)
				return ok && s == "1.5" && r.Args["focus"] == false
			},
		},
		{
			argv:   []string{"ws", "rename", "sp1", "core"},
			wantOp: "do", wantAc: "rename_space",
			check: func(r ship.ControlRequest) bool {
				return r.Args["space_id"] == "sp1" && r.Args["name"] == "core"
			},
		},
		{
			argv:   []string{"focus", "ws:work"},
			wantOp: "do", wantAc: "focus_terminal",
			check: func(r ship.ControlRequest) bool { return r.Args["space"] == "work" },
		},
		{
			argv:   []string{"ws", "close", "sp1"},
			wantOp: "do", wantAc: "delete_space",
			check: func(r ship.ControlRequest) bool { return r.Args["space_id"] == "sp1" },
		},
		{
			argv:   []string{"toast", "--error", "boom"},
			wantOp: "do", wantAc: "toast",
			check: func(r ship.ControlRequest) bool {
				return r.Args["message"] == "boom" && r.Args["error"] == true
			},
		},
	}
}

func assertCLISplitAndToastEdgeCases(t *testing.T, mc *mock.Controller, opts *cli.GlobalOptions) {
	t.Helper()
	assertExactCLIReq(t, mc, opts, []string{"split", "-h"}, "do", "split_down", func(r ship.ControlRequest) bool { return r.Caller == "t1" })
	assertExactCLIReq(t, mc, opts, []string{"split", "sleep", "79", "--text"}, "do", "split_right", func(r ship.ControlRequest) bool {
		argv, _ := r.Args["argv"].([]string)
		return len(argv) == 3 && argv[0] == "sleep" && argv[1] == "79" && argv[2] == "--text"
	})
	assertExactCLIReq(t, mc, opts, []string{"toast", "--", "-5C"}, "do", "toast", func(r ship.ControlRequest) bool {
		return r.Args["message"] == "-5C" && r.Args["error"] == false
	})
}

func assertCLISizeAndHintErrors(t *testing.T, opts *cli.GlobalOptions) {
	t.Helper()
	var out, errBuf bytes.Buffer
	for _, bad := range []string{"9.9", "0.1", "NaN", "Inf", "-Inf", "0.5junk"} {
		errBuf.Reset()
		if code := cli.Run(context.Background(), []string{"split", "--size", bad}, opts, &out, &errBuf); code != 2 {
			t.Fatalf("invalid --size %q exit=%d, want 2", bad, code)
		}
	}
	hintCtrl := &mock.Controller{ExecuteFunc: func(context.Context, ship.ControlRequest) (any, error) {
		return nil, &ship.Error{Kind: ship.ErrNotFound, Op: "test", Message: "missing", Hint: "use ship ls"}
	}}
	errBuf.Reset()
	code := cli.Run(context.Background(), []string{"focus", "t99"}, &cli.GlobalOptions{Controller: hintCtrl}, &out, &errBuf)
	if code != 1 || !strings.Contains(errBuf.String(), "hint: use ship ls") {
		t.Fatalf("hint stderr wrong: code=%d stderr=%q", code, errBuf.String())
	}
}

func assertExactCLIReq(t *testing.T, mc *mock.Controller, opts *cli.GlobalOptions, argv []string, wantOp, wantAc string, check func(ship.ControlRequest) bool) {
	t.Helper()
	var out, errBuf bytes.Buffer
	before := len(mc.Requests())
	if code := cli.Run(context.Background(), argv, opts, &out, &errBuf); code != 0 {
		t.Fatalf("cmd %v exit=%d stderr=%q", argv, code, errBuf.String())
	}
	reqs := mc.Requests()
	if len(reqs) != before+1 {
		t.Fatalf("cmd %v emitted %d requests, want 1", argv, len(reqs)-before)
	}
	got := reqs[len(reqs)-1]
	if got.Op != wantOp || got.Action != wantAc || !check(got) {
		t.Fatalf("cmd %v sent unexpected request: %#v", argv, got)
	}
}

func newSeededMockCore(ctx context.Context) *mock.CoreClient {
	core := mock.NewCoreClient()
	_, _ = core.DocSet(ctx, ship.DocHerdrApp, "", ship.LayoutDoc{
		Spaces: []ship.Space{{
			ID: "sp1", Name: "alpha",
			Tabs: []ship.Tab{{
				ID: "tb1", Name: "1",
				Root: &ship.Node{ID: "nd1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1z"}},
			}},
		}},
	}, 0)
	core.SeedTerminal(&ship.Terminal{Address: "t1z", State: "live", Cwd: "/repo"})
	core.SeedTerminal(&ship.Terminal{Address: "t9a", State: "live", Cwd: "/tmp"})
	return core
}

func TestCLIHeadlessLSTextAndBashCompletionSafety(t *testing.T) {
	deadCtrl := &mock.Controller{
		ExecuteFunc: func(_ context.Context, _ ship.ControlRequest) (any, error) {
			return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: "test", Message: "offline"}
		},
	}
	opts := &cli.GlobalOptions{
		Controller: deadCtrl,
		TextFlag:   true,
		ConnectCore: func(ctx context.Context) (ship.CoreClient, error) {
			return newSeededMockCore(ctx), nil
		},
	}
	// Headless --text ls must render spaces, tabs, panes, AND unmounted terminals.
	var out, errBuf bytes.Buffer
	if code := cli.Run(context.Background(), []string{"ls"}, opts, &out, &errBuf); code != 0 {
		t.Fatalf("headless ls --text exit=%d stderr=%q", code, errBuf.String())
	}
	got := out.String()
	for _, want := range []string{"space 1: alpha", "tab 1 (tb1)", "t1z", "UNMOUNTED:", "t9a"} {
		if !strings.Contains(got, want) {
			t.Fatalf("headless ls --text missing %q:\n%s", want, got)
		}
	}

	// Completion scripts: zsh uses compadd (not _describe), bash does not use compgen -W "$(...)".
	out.Reset()
	if code := cli.Run(context.Background(), []string{"completion", "zsh"}, opts, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "compadd --") || strings.Contains(out.String(), "_describe") {
		t.Fatalf("zsh completion unsafe/invalid: %q", out.String())
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"completion", "fish"}, opts, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "__complete") {
		t.Fatalf("fish completion invalid: %q", out.String())
	}
	out.Reset()
	if code := cli.Run(context.Background(), []string{"completion", "bash"}, opts, &out, &errBuf); code != 0 || strings.Contains(out.String(), "compgen -W") {
		t.Fatalf("bash completion unsafe/invalid: %q", out.String())
	}
	assertBashCompletionNoInjection(t, out.String())
}

func assertBashCompletionNoInjection(t *testing.T, script string) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "PWNED")
	// Test with stock bash (--norc --noprofile, NO bash-completion loaded) where COMP_WORDBREAKS contains ':'.
	// Case A: "ship focus ws:<Tab>" splits COMP_WORDS=(ship focus ws :)
	stubA := `ship() {
  [[ "$2" == "focus" ]] || { printf 'BAD_KIND:%s\n' "$2"; return 0; }
  printf '%s\n' 'ws:$(touch ` + marker + `)'
  printf '%s\n' 'ws:main'
  printf '%s\n' 'ws:split-work'
  printf '%s\n' 'split'
}
` + script + `
COMP_WORDBREAKS=$' \t\n"\'><=;|&(:'
COMP_WORDS=(ship focus ws :)
COMP_CWORD=3
_ship_completions
printf 'A:%s\n' "${COMPREPLY[@]}"
`
	runBashCheck(t, stubA, marker, []string{`A:\$\(touch`, "A:main", "A:split-work"}, []string{"BAD_KIND", "A:split\n"})

	// Case B: "ship focus ws:sp<Tab>" splits COMP_WORDS=(ship focus ws : sp)
	stubB := `ship() {
  [[ "$2" == "focus" && "$3" == "ws:sp" ]] || { printf 'BAD_ARGS:%s|%s\n' "$2" "$3"; return 0; }
  printf '%s\n' 'ws:split-work'
  printf '%s\n' 'ws:main'
  printf '%s\n' 'split'
}
` + script + `
COMP_WORDBREAKS=$' \t\n"\'><=;|&(:'
COMP_WORDS=(ship focus ws : sp)
COMP_CWORD=4
_ship_completions
printf 'B:%s\n' "${COMPREPLY[@]}"
`
	runBashCheck(t, stubB, marker, []string{"B:split-work"}, []string{"BAD_ARGS", "B:main", "B:split\n"})
}

func runBashCheck(t *testing.T, script, marker string, want, forbid []string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "bash", "--norc", "--noprofile", "-c", script) //nolint:gosec // G204: testing generated bash completion script in isolated temp dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bash completion test failed: %v\n%s", err, string(out))
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatalf("SECURITY: bash completion executed command substitution inside space name (marker created)!")
	}
	txt := string(out)
	for _, w := range want {
		if !strings.Contains(txt, w) {
			t.Fatalf("bash completion missing %q:\n%s", w, txt)
		}
	}
	for _, f := range forbid {
		if strings.Contains(txt, f) {
			t.Fatalf("bash completion unexpectedly contained %q:\n%s", f, txt)
		}
	}
}

func TestCommandCatalogValidityAndCompleteness(t *testing.T) {
	var out, errBuf bytes.Buffer
	opts := &cli.GlobalOptions{JSONFlag: true}
	if code := cli.Run(context.Background(), []string{"commands"}, opts, &out, &errBuf); code != 0 {
		t.Fatalf("commands --json exit=%d stderr=%q", code, errBuf.String())
	}
	var specs []cli.CommandSpec
	if err := json.Unmarshal(out.Bytes(), &specs); err != nil {
		t.Fatalf("unmarshal commands JSON: %v\n%s", err, out.String())
	}
	seen := make(map[string]bool, len(specs))
	for _, s := range specs {
		if s.Action == "" || s.Desc == "" {
			t.Fatalf("incomplete catalog entry: %+v", s)
		}
		if seen[s.Action] {
			t.Fatalf("duplicate catalog action %q", s.Action)
		}
		seen[s.Action] = true
	}
	for _, want := range []string{
		"open_notifications", "open_errors", "toggle_board", "set_layout_mode",
		"open_settings", "open_help", "open_launcher", "open_machines",
		"search_scrollback", "rename_tab", "rename_pane", "select_tab",
		"focus_sidebar", "focus_drawer", "toggle_spaces", "toggle_herd",
		"toggle_files", "toggle_changes", "toggle_zoom", "close_pane",
		"scroll_mode", "toggle_pin", "mark_seen", "split_left", "split_up",
	} {
		if !seen[want] {
			t.Errorf("command catalog missing %q", want)
		}
	}
}
