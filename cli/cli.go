// Package cli implements ship's subcommand parser, formatters, headless fallback,
// embedded agent skill guide, and shell completion generators.
package cli

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jmmaranan/ship"
)

//go:embed skill.md
var embeddedSkill string

// GlobalOptions configures CLI subcommand execution.
// RawSession, RawSocket, and RawControlSocket preserve explicit CLI flag overrides
// separate from environment-resolved values so post-subcommand flags never inherit
// a stale env-derived socket when switching sessions.
type GlobalOptions struct {
	Session          string
	Socket           string
	Caller           string
	ControlSocket    string
	RawSession       string
	RawSocket        string
	RawControlSocket string
	JSONFlag         bool
	TextFlag         bool
	StdoutIsTTY      bool
	Controller       ship.Controller
	ConnectCore      func(ctx context.Context) (ship.CoreClient, error)
	Reconfigure      func(rawSession, rawSocket, rawControlSocket string)
}

func (o *GlobalOptions) useJSON() bool {
	if o.JSONFlag {
		return true
	}
	if o.TextFlag {
		return false
	}
	return !o.StdoutIsTTY
}

// CommandSpec describes a `ship do` action in the offline catalog.
type CommandSpec struct {
	Action string `json:"action"`
	Args   string `json:"args,omitempty"`
	Desc   string `json:"desc"`
}

const (
	cmdFocus     = "focus"
	cmdStatus    = "status"
	cmdSplit     = "split"
	cmdTab       = "tab"
	cmdWorkspace = "workspace"
	cmdToast     = "toast"
	cmdComplete  = "__complete"
	opCLIDo      = "cli.do"
	opCLISplit   = "cli.split"
	opCLIWS      = "cli.ws"
	flagCwd      = "--cwd"
	flagName     = "--name"
	flagNoFocus  = "--no-focus"
	argsSpaceOps = "--space_id --machine"
	keyTerm      = "terminal"
	keyName      = "name"
	keyStatus    = "status"
	keyFocus     = "focus"
	actSplitR    = "split_right"
	argsSplit    = "--pane --cwd --size --focus"
)

var commandCatalog = []CommandSpec{
	{Action: "new_space", Args: "--name --cwd --machine --tab --focus", Desc: "Create a new workspace"},
	{Action: "select_space", Args: argsSpaceOps, Desc: "Select a workspace"},
	{Action: "rename_space", Args: "--space_id --name --machine", Desc: "Rename a workspace"},
	{Action: "delete_space", Args: argsSpaceOps, Desc: "Delete a workspace"},
	{Action: "toggle_pin_space", Args: argsSpaceOps, Desc: "Pin or unpin a workspace"},
	{Action: "new_tab", Args: "--name --cwd --space --focus", Desc: "Open a new tab"},
	{Action: "close_tab", Args: "", Desc: "Close active tab"},
	{Action: actSplitR, Args: argsSplit, Desc: "Split pane to the right"},
	{Action: "split_down", Args: argsSplit, Desc: "Split pane downward"},
	{Action: "split_left", Args: argsSplit, Desc: "Split pane to the left"},
	{Action: "split_up", Args: argsSplit, Desc: "Split pane upward"},
	{Action: "stack_pane", Args: "", Desc: "Stack focused pane"},
	{Action: "unstack_pane", Args: "", Desc: "Unstack focused pane"},
	{Action: "focus_terminal", Args: "--terminal --pane --name --space --tab --alert", Desc: "Focus a pane, tab, workspace, or alert"},
	{Action: "jump_attention", Args: "", Desc: "Jump to highest-priority blocked/unseen agent"},
	{Action: "toggle_sidebar", Args: "", Desc: "Toggle left sidebar"},
	{Action: "toggle_drawer", Args: "", Desc: "Toggle right drawer"},
	{Action: "toggle_board", Args: "", Desc: "Toggle Agent Board modal"},
	{Action: "command_palette", Args: "", Desc: "Open unified Search/Keybinds/Settings dialog"},
	{Action: "set_layout_mode", Args: "--mode auto|desktop|mobile", Desc: "Set responsive layout mode"},
	{Action: "reload_config", Args: "", Desc: "Reload config and theme"},
	{Action: cmdToast, Args: "--message --error", Desc: "Show a floating toast banner"},
	{Action: "detach", Args: "", Desc: "Detach cleanly from the TUI session"},
}

var subcommands = []string{
	"ls", cmdStatus, "do", "commands", cmdFocus, cmdSplit, cmdTab,
	"ws", cmdWorkspace, cmdToast, "completion", cmdComplete, "skill", "help",
}

// IsSubcommand reports whether name is a recognized CLI subcommand.
func IsSubcommand(name string) bool {
	for _, s := range subcommands {
		if s == name {
			return true
		}
	}
	return false
}

// PrintUsage writes CLI usage text to w.
func PrintUsage(w io.Writer) {
	_, _ = io.WriteString(w, `Usage: ship [global flags] [subcommand] [args...]

Subcommands:
  ls                                    List spaces, tabs, panes, and unmounted terminals
  status                                Show active TUI session status
  do <action> [--k v ...] ['{...}']     Execute a TUI action
  commands                              List offline catalog of actions
  focus <target>                        Focus terminal, ws:<ref>, tab:<ref>, name, or alert
  split [dir] [flags] [-- cmd...]       Split caller/active pane
  tab [flags] [-- cmd...]               Open a new tab
  ws <new|ls|select|rename|pin|close>   Manage workspaces (alias: workspace)
  toast [--error] <message>             Show a floating toast banner
  completion <bash|zsh|fish>            Generate shell completion script
  skill                                 Print embedded agent skill guide
  help                                  Show this help text

Global flags:
  -s, --session <name>          Target herdr-core session
      --socket <path>           Explicit herdr-core Unix socket
      --control-socket <path>   Explicit ship control Unix socket
      --takeover                Take over primary control socket from running TUI
  -c, --config <path>           Path to config.toml
      --theme <slug>            Override theme palette
      --doc <name>              Layout document name
      --json                    Force JSON output
      --text                    Force human-readable text output
      --skill                   Print embedded agent skill guide and exit
  -v, --version                 Print version and exit
  -h, --help                    Show this help text
`)
}

// Run executes a CLI subcommand and returns the process exit code (0 ok, 1 runtime, 2 usage).
func Run(ctx context.Context, args []string, opts *GlobalOptions, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return usageError(stderr, "missing subcommand")
	}
	cmd, rest := args[0], args[1:]
	if cmd == "help" || cmd == "--help" || cmd == "-h" {
		PrintUsage(stdout)
		return 0
	}
	if opts == nil {
		opts = &GlobalOptions{}
	}
	filtered, err := extractPostGlobalFlags(cmd, rest, opts)
	if err != nil {
		return reportError(stderr, err)
	}
	if hasHelpFlag(cmd, filtered) {
		PrintUsage(stdout)
		return 0
	}
	if handled, code := handleBuiltinSubcommand(ctx, cmd, filtered, opts, stdout, stderr); handled {
		return code
	}
	data, err := dispatchSubcommand(ctx, cmd, filtered, opts)
	if err != nil {
		var se *ship.Error
		if errors.As(err, &se) && se.Op == "cli.unknown" {
			_, _ = fmt.Fprintf(stderr, "ship: %s\n", se.Message)
			_, _ = fmt.Fprintf(stderr, "hint: %s\n", se.Hint)
			return 2
		}
		return reportError(stderr, err)
	}
	return writeOutput(stdout, opts.useJSON(), data, func(w io.Writer, v any) {
		formatDefaultText(w, cmd, v)
	})
}

func handleBuiltinSubcommand(ctx context.Context, cmd string, filtered []string, opts *GlobalOptions, stdout, stderr io.Writer) (handled bool, code int) {
	switch cmd {
	case "skill":
		_, _ = io.WriteString(stdout, embeddedSkill)
		return true, 0
	case "completion":
		return true, runCompletion(filtered, stdout, stderr)
	case cmdComplete:
		return true, runDynamicComplete(ctx, filtered, opts, stdout)
	case "commands":
		if err := rejectUnexpectedArgs("cli.commands", filtered); err != nil {
			return true, reportError(stderr, err)
		}
		return true, writeOutput(stdout, opts.useJSON(), commandCatalog, formatCommandsText)
	default:
		return false, 0
	}
}

func dispatchSubcommand(ctx context.Context, cmd string, filtered []string, opts *GlobalOptions) (any, error) {
	switch cmd {
	case "ls":
		if err := rejectUnexpectedArgs("cli.ls", filtered); err != nil {
			return nil, err
		}
		return runLS(ctx, opts)
	case cmdStatus:
		if err := rejectUnexpectedArgs("cli.status", filtered); err != nil {
			return nil, err
		}
		return execLive(ctx, opts, ship.ControlRequest{Op: cmdStatus, Caller: opts.Caller})
	case "do":
		return runDo(ctx, filtered, opts)
	case cmdFocus:
		return runFocus(ctx, filtered, opts)
	case cmdSplit:
		return runSplit(ctx, filtered, opts)
	case cmdTab:
		return runTab(ctx, filtered, opts)
	case "ws", cmdWorkspace:
		return runWS(ctx, filtered, opts)
	case cmdToast:
		return runToast(ctx, filtered, opts)
	default:
		return nil, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      "cli.unknown",
			Message: fmt.Sprintf("unknown subcommand %q", cmd),
			Hint:    "run ship help to list available subcommands",
		}
	}
}

func hasHelpFlag(cmd string, args []string) bool {
	stopOnPositional := cmd == cmdSplit || cmd == cmdTab
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return false
		}
		if a == "--help" {
			return true
		}
		if a == "-h" && cmd != cmdSplit {
			return true
		}
		if stopOnPositional {
			if subcommandFlagTakesValue(cmd, a) {
				i++
				continue
			}
			if !strings.HasPrefix(a, "-") {
				return false
			}
		}
	}
	return false
}

func subcommandFlagTakesValue(cmd, tok string) bool {
	switch cmd {
	case cmdSplit:
		return tok == flagCwd || tok == "--pane" || tok == "--size"
	case cmdTab:
		return tok == flagName || tok == flagCwd || tok == "--space"
	case "ws", cmdWorkspace:
		return tok == flagName || tok == flagCwd || tok == "--machine" || tok == "--tab"
	default:
		return false
	}
}

func extractPostGlobalFlags(cmd string, args []string, opts *GlobalOptions) ([]string, error) {
	out := make([]string, 0, len(args))
	changed := false
	stopOnPos := cmd == cmdSplit || cmd == cmdTab
	takesVal := stopOnPos || cmd == "ws" || cmd == cmdWorkspace
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			out = append(out, args[i:]...)
			break
		}
		consumed, cChange, err := consumeGlobalFlag(args, i, opts)
		if err != nil {
			return nil, err
		}
		if consumed > 0 {
			i += consumed - 1
			changed = changed || cChange
			continue
		}
		out = append(out, tok)
		if nextIdx, stop := advanceSubcommandToken(cmd, args, i, takesVal, stopOnPos, &out); stop {
			break
		} else {
			i = nextIdx
		}
	}
	if changed && opts.Reconfigure != nil {
		opts.Reconfigure(opts.RawSession, opts.RawSocket, opts.RawControlSocket)
	}
	return out, nil
}

func advanceSubcommandToken(cmd string, args []string, i int, takesVal, stopOnPos bool, out *[]string) (nextIdx int, stop bool) {
	tok := args[i]
	if takesVal && subcommandFlagTakesValue(cmd, tok) && i+1 < len(args) {
		*out = append(*out, args[i+1])
		return i + 1, false
	}
	if stopOnPos && !strings.HasPrefix(tok, "-") {
		*out = append(*out, args[i+1:]...)
		return i, true
	}
	return i, false
}

func consumeGlobalFlag(args []string, i int, opts *GlobalOptions) (consumed int, reconfig bool, err error) {
	tok := args[i]
	if tok == "--json" || tok == "--text" {
		opts.JSONFlag = tok == "--json"
		opts.TextFlag = tok == "--text"
		return 1, false, nil
	}
	return consumeValueGlobalFlag(args, i, tok, opts)
}

func consumeValueGlobalFlag(args []string, i int, tok string, opts *GlobalOptions) (consumed int, reconfig bool, err error) {
	switch {
	case tok == "--session" || tok == "-s":
		return readFlagValue(args, i, tok, func(v string) {
			opts.RawSession, opts.RawSocket, opts.Session = v, "", v
		})
	case strings.HasPrefix(tok, "--session="), strings.HasPrefix(tok, "-s="):
		_, v, _ := strings.Cut(tok, "=")
		opts.RawSession, opts.RawSocket, opts.Session = v, "", v
		return 1, true, nil
	case tok == "--socket":
		return readFlagValue(args, i, tok, func(v string) {
			opts.RawSocket, opts.RawSession, opts.Socket = v, "", v
		})
	case strings.HasPrefix(tok, "--socket="):
		v := strings.TrimPrefix(tok, "--socket=")
		opts.RawSocket, opts.RawSession, opts.Socket = v, "", v
		return 1, true, nil
	case tok == "--control-socket":
		return readFlagValue(args, i, tok, func(v string) {
			opts.RawControlSocket, opts.ControlSocket = v, v
		})
	case strings.HasPrefix(tok, "--control-socket="):
		v := strings.TrimPrefix(tok, "--control-socket=")
		opts.RawControlSocket, opts.ControlSocket = v, v
		return 1, true, nil
	default:
		return 0, false, nil
	}
}

func readFlagValue(args []string, i int, flag string, assign func(string)) (consumed int, reconfig bool, err error) {
	if i+1 >= len(args) {
		return 0, false, &ship.Error{Kind: ship.ErrInvalid, Op: "cli", Message: flag + " requires a value"}
	}
	assign(args[i+1])
	return 2, true, nil
}

func rejectUnexpectedArgs(op string, args []string) error {
	for _, a := range args {
		if a == "--" {
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			return &ship.Error{Kind: ship.ErrInvalid, Op: op, Message: fmt.Sprintf("unknown flag %q", a)}
		}
		return &ship.Error{Kind: ship.ErrInvalid, Op: op, Message: fmt.Sprintf("unexpected argument %q", a)}
	}
	return nil
}

func rejectUnexpectedFlags(op string, args []string) error {
	for _, a := range args {
		if a == "--" {
			return nil
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			return &ship.Error{Kind: ship.ErrInvalid, Op: op, Message: fmt.Sprintf("unknown flag %q", a)}
		}
	}
	return nil
}

func execLive(ctx context.Context, opts *GlobalOptions, req ship.ControlRequest) (any, error) {
	if opts.Controller == nil {
		return nil, &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      "cli",
			Message: "no live ship TUI controller is connected",
			Hint:    "start ship in this session first, or use ship ls for headless inspection",
		}
	}
	return opts.Controller.Execute(ctx, req)
}

func runDo(ctx context.Context, args []string, opts *GlobalOptions) (any, error) {
	if len(args) == 0 {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIDo, Message: "missing action name", Hint: "run ship commands to list available actions"}
	}
	action := args[0]
	parsed, err := parseDoArgs(args[1:])
	if err != nil {
		return nil, err
	}
	return execLive(ctx, opts, ship.ControlRequest{
		Op:     "do",
		Action: action,
		Args:   parsed,
		Caller: opts.Caller,
	})
}

func parseDoArgs(args []string) (map[string]any, error) {
	if len(args) == 0 {
		return nil, nil
	}
	if len(args) == 1 && strings.HasPrefix(strings.TrimSpace(args[0]), "{") {
		var m map[string]any
		if err := json.Unmarshal([]byte(args[0]), &m); err != nil {
			return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIDo, Message: fmt.Sprintf("invalid JSON args: %v", err)}
		}
		return m, nil
	}
	out := make(map[string]any)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if !strings.HasPrefix(tok, "--") {
			return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIDo, Message: fmt.Sprintf("unexpected argument %q (expected --key value or JSON object)", tok)}
		}
		key := strings.TrimPrefix(tok, "--")
		var valStr string
		if k, v, hasEq := strings.Cut(key, "="); hasEq {
			key, valStr = k, v
		} else if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
			i++
			valStr = args[i]
		} else {
			out[key] = true
			continue
		}
		val, err := parseTypedDoValue(key, valStr)
		if err != nil {
			return nil, err
		}
		out[key] = val
	}
	return out, nil
}

var (
	doBoolKeys = map[string]bool{
		keyFocus: true, "error": true, "alert": true,
	}
	doFloatKeys = map[string]bool{
		"size": true,
	}
	doIntKeys = map[string]bool{
		"index": true,
	}
	doSliceKeys = map[string]bool{
		"argv": true, "command": true,
	}
)

func parseTypedDoValue(key, raw string) (any, error) {
	switch {
	case doBoolKeys[key]:
		switch raw {
		case "true":
			return true, nil
		case "false":
			return false, nil
		default:
			return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIDo, Message: fmt.Sprintf("invalid bool for --%s: %q", key, raw)}
		}
	case doFloatKeys[key]:
		if key == "size" {
			return parseSizeFlag(opCLIDo, raw)
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIDo, Message: fmt.Sprintf("invalid float for --%s: %q", key, raw)}
		}
		return f, nil
	case doIntKeys[key]:
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIDo, Message: fmt.Sprintf("invalid int for --%s: %q", key, raw)}
		}
		return n, nil
	case doSliceKeys[key]:
		var v []string
		if err := json.Unmarshal([]byte(raw), &v); err == nil {
			return v, nil
		}
		return []string{raw}, nil
	default:
		// Preserve string types (e.g. --name 007, --name 1.5, --name true).
		return raw, nil
	}
}

func runToast(ctx context.Context, args []string, opts *GlobalOptions) (any, error) {
	isErr := false
	parts := make([]string, 0, len(args))
	endFlags := false
	for _, a := range args {
		if !endFlags && a == "--" {
			endFlags = true
			continue
		}
		if !endFlags && (a == "--error" || a == "-e") {
			isErr = true
			continue
		}
		if !endFlags && strings.HasPrefix(a, "-") && a != "-" {
			return nil, &ship.Error{Kind: ship.ErrInvalid, Op: "cli.toast", Message: fmt.Sprintf("unknown flag %q", a)}
		}
		parts = append(parts, a)
	}
	msg := strings.TrimSpace(strings.Join(parts, " "))
	if msg == "" {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: "cli.toast", Message: "message is required"}
	}
	return execLive(ctx, opts, ship.ControlRequest{
		Op:     "do",
		Action: cmdToast,
		Args:   map[string]any{"message": msg, "error": isErr},
		Caller: opts.Caller,
	})
}

func writeOutput(w io.Writer, asJSON bool, data any, textFn func(io.Writer, any)) int {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(data)
		return 0
	}
	textFn(w, data)
	return 0
}

func formatCommandsText(w io.Writer, v any) {
	specs, _ := v.([]CommandSpec)
	for _, s := range specs {
		if s.Args != "" {
			_, _ = fmt.Fprintf(w, "%-18s %-38s %s\n", s.Action, s.Args, s.Desc)
		} else {
			_, _ = fmt.Fprintf(w, "%-18s %-38s %s\n", s.Action, "", s.Desc)
		}
	}
}

func formatDefaultText(w io.Writer, cmd string, v any) {
	if v == nil {
		return
	}
	if cmd == "ls" {
		formatLSText(w, v)
		return
	}
	if m, ok := v.(map[string]any); ok {
		if cmd == cmdStatus {
			_, _ = fmt.Fprintf(w, "space=%v tab=%v pane=%v terminal=%v theme=%v\n",
				m["active_space_id"], m["active_tab_id"], m["active_node_id"], m["active_terminal"], m["theme"])
			return
		}
		if okVal, has := m["ok"].(bool); has && okVal && len(m) == 1 {
			return
		}
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err == nil {
		_, _ = fmt.Fprintf(w, "%s\n", b)
	}
}

func reportError(stderr io.Writer, err error) int {
	var se *ship.Error
	exitCode := 1
	if errors.As(err, &se) {
		if se.Kind == ship.ErrInvalid {
			exitCode = 2
		}
		_, _ = fmt.Fprintf(stderr, "ship: %s\n", se.Error())
		if se.Hint != "" {
			_, _ = fmt.Fprintf(stderr, "hint: %s\n", se.Hint)
		}
		return exitCode
	}
	_, _ = fmt.Fprintf(stderr, "ship: %v\n", err)
	return exitCode
}

func usageError(stderr io.Writer, msg string) int {
	_, _ = fmt.Fprintf(stderr, "ship: %s\n", msg)
	return 2
}
