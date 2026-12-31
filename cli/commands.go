package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/jmmaranan/ship"
)

const (
	minSplitSize = 0.2
	maxSplitSize = 0.95
)

func runLS(ctx context.Context, opts *GlobalOptions) (any, error) {
	if opts.Controller != nil {
		res, err := opts.Controller.Execute(ctx, ship.ControlRequest{Op: "ls", Caller: opts.Caller})
		if err == nil {
			return res, nil
		}
		if !ship.IsErrorKind(err, ship.ErrUnavailable) {
			return nil, err
		}
	}
	if opts.ConnectCore == nil {
		return nil, &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      "cli.ls",
			Message: "no live ship TUI or herdr-core connection available",
		}
	}
	return runHeadlessLS(ctx, opts.ConnectCore)
}

func runHeadlessLS(ctx context.Context, connect func(context.Context) (ship.CoreClient, error)) (any, error) {
	core, err := connect(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = core.Close() }()
	terms, _, err := core.ListTerminals(ctx, false, nil)
	if err != nil {
		return nil, err
	}
	snap, err := core.DocGet(ctx, ship.DocHerdrApp, "")
	var doc ship.LayoutDoc
	if err == nil && len(snap.Value) > 0 && string(snap.Value) != "null" {
		_ = json.Unmarshal(snap.Value, &doc)
	}
	byAddr := make(map[string]ship.Terminal, len(terms))
	mounted := make(map[string]bool)
	for i := range terms {
		byAddr[terms[i].Address] = terms[i]
	}
	spaces := make([]map[string]any, 0, len(doc.Spaces))
	for si := range doc.Spaces {
		sp := &doc.Spaces[si]
		tabs := make([]map[string]any, 0, len(sp.Tabs))
		for ti := range sp.Tabs {
			tb := &sp.Tabs[ti]
			var addrs []string
			collectDocTerminals(tb.Root, &addrs)
			panes := make([]map[string]any, 0, len(addrs))
			for _, addr := range addrs {
				mounted[addr] = true
				t := byAddr[addr]
				panes = append(panes, map[string]any{
					keyTerm:   addr,
					keyName:   t.DisplayName(),
					keyStatus: t.TriageState(),
					"cwd":     t.EffectiveCwd(),
				})
			}
			tabs = append(tabs, map[string]any{"id": tb.ID, keyName: tb.Name, "panes": panes})
		}
		spaces = append(spaces, map[string]any{
			"index": si + 1, "id": sp.ID, keyName: sp.Name, "pinned": sp.Pinned, "tabs": tabs,
		})
	}
	unmounted := make([]map[string]any, 0)
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() || mounted[t.Address] {
			continue
		}
		unmounted = append(unmounted, map[string]any{
			keyTerm: t.Address, keyName: t.DisplayName(), keyStatus: t.TriageState(), "cwd": t.EffectiveCwd(),
		})
	}
	return map[string]any{
		"live_tui":  false,
		"spaces":    spaces,
		"unmounted": unmounted,
	}, nil
}

func collectDocTerminals(n *ship.Node, out *[]string) {
	if n == nil {
		return
	}
	if n.Type == ship.NodeBlock && n.Content != nil && n.Content.Terminal != "" {
		*out = append(*out, n.Content.Terminal)
		return
	}
	for _, ch := range n.Children {
		collectDocTerminals(ch, out)
	}
}

func formatLSText(w io.Writer, v any) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	for _, sp := range asMapSlice(m["spaces"]) {
		printSpaceText(w, sp)
	}
	unm := asMapSlice(m["unmounted"])
	if len(unm) > 0 {
		_, _ = fmt.Fprintln(w, "UNMOUNTED:")
		for _, t := range unm {
			_, _ = fmt.Fprintf(w, "  %v %v (%v)\n", t["terminal"], t["name"], t["status"])
		}
	}
}

func printSpaceText(w io.Writer, sp map[string]any) {
	_, _ = fmt.Fprintf(w, "space %v: %v (%v)\n", sp["index"], sp["name"], sp["id"])
	for _, tb := range asMapSlice(sp["tabs"]) {
		_, _ = fmt.Fprintf(w, "  tab %v (%v)\n", tb["name"], tb["id"])
		for _, pn := range asMapSlice(tb["panes"]) {
			_, _ = fmt.Fprintf(w, "    %v %v [%v]\n", pn["terminal"], pn["name"], pn["status"])
		}
	}
}

func runFocus(ctx context.Context, args []string, opts *GlobalOptions) (any, error) {
	if err := rejectUnexpectedFlags("cli.focus", args); err != nil {
		return nil, err
	}
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: "cli.focus", Message: "usage: ship focus <target>"}
	}
	target := strings.TrimSpace(args[0])
	fArgs := make(map[string]any)
	switch {
	case target == "alert":
		fArgs["alert"] = true
	case strings.HasPrefix(target, "ws:"):
		fArgs["space"] = strings.TrimPrefix(target, "ws:")
	case strings.HasPrefix(target, "tab:"):
		fArgs["tab"] = strings.TrimPrefix(target, "tab:")
	case isTerminalAddr(target):
		fArgs["terminal"] = target
	default:
		fArgs["name"] = target
	}
	return execLive(ctx, opts, ship.ControlRequest{
		Op: "do", Action: "focus_terminal", Args: fArgs, Caller: opts.Caller,
	})
}

func isTerminalAddr(s string) bool {
	local := s
	if _, l, ok := strings.Cut(s, "/"); ok {
		local = l
	}
	if len(local) < 2 || local[0] != 't' {
		return false
	}
	for i := 1; i < len(local); i++ {
		c := local[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

func runSplit(ctx context.Context, args []string, opts *GlobalOptions) (any, error) {
	action := actSplitR
	sArgs := map[string]any{keyFocus: true}
	var cmdArgv []string
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			cmdArgv = append(cmdArgv, args[i+1:]...)
			break
		}
		if nextAct, matched := matchSplitDir(tok); matched {
			action = nextAct
			continue
		}
		nextIdx, err := parseSplitOpt(tok, args, i, sArgs)
		if err != nil {
			if err.Error() == "positional" {
				cmdArgv = append(cmdArgv, args[i:]...)
				break
			}
			return nil, err
		}
		i = nextIdx
	}
	if len(cmdArgv) > 0 {
		sArgs["argv"] = cmdArgv
	}
	return execLive(ctx, opts, ship.ControlRequest{Op: "do", Action: action, Args: sArgs, Caller: opts.Caller})
}

func matchSplitDir(tok string) (string, bool) {
	switch tok {
	case "-v", "--right":
		return actSplitR, true
	case "-h", "--down":
		return "split_down", true
	case "--left":
		return "split_left", true
	case "--up":
		return "split_up", true
	default:
		return "", false
	}
}

func parseSplitOpt(tok string, args []string, i int, sArgs map[string]any) (int, error) {
	switch tok {
	case flagNoFocus:
		sArgs[keyFocus] = false
		return i, nil
	case flagCwd, "--pane":
		if i+1 >= len(args) {
			return i, &ship.Error{Kind: ship.ErrInvalid, Op: opCLISplit, Message: tok + " requires a value"}
		}
		sArgs[strings.TrimPrefix(tok, "--")] = args[i+1]
		return i + 1, nil
	case "--size":
		if i+1 >= len(args) {
			return i, &ship.Error{Kind: ship.ErrInvalid, Op: opCLISplit, Message: "--size requires a float in [0.2, 0.95]"}
		}
		sz, err := parseSizeFlag(opCLISplit, args[i+1])
		if err != nil {
			return i, err
		}
		sArgs["size"] = sz
		return i + 1, nil
	default:
		if strings.HasPrefix(tok, "-") {
			return i, &ship.Error{Kind: ship.ErrInvalid, Op: opCLISplit, Message: fmt.Sprintf("unknown flag %q", tok)}
		}
		return i, fmt.Errorf("positional")
	}
}

func parseSizeFlag(op, raw string) (float64, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return 0, &ship.Error{Kind: ship.ErrInvalid, Op: op, Message: fmt.Sprintf("invalid --size %q (want float in [0.2, 0.95])", raw)}
	}
	sz, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(sz) || math.IsInf(sz, 0) || sz < minSplitSize || sz > maxSplitSize {
		return 0, &ship.Error{Kind: ship.ErrInvalid, Op: op, Message: fmt.Sprintf("invalid --size %q (want float in [0.2, 0.95])", raw)}
	}
	return sz, nil
}

func runTab(ctx context.Context, args []string, opts *GlobalOptions) (any, error) {
	tArgs := map[string]any{keyFocus: true}
	var cmdArgv []string
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			cmdArgv = append(cmdArgv, args[i+1:]...)
			break
		}
		switch tok {
		case flagNoFocus:
			tArgs[keyFocus] = false
		case flagName, flagCwd, "--space":
			if i+1 >= len(args) {
				return nil, &ship.Error{Kind: ship.ErrInvalid, Op: "cli.tab", Message: tok + " requires a value"}
			}
			i++
			tArgs[strings.TrimPrefix(tok, "--")] = args[i]
		default:
			if strings.HasPrefix(tok, "-") {
				return nil, &ship.Error{Kind: ship.ErrInvalid, Op: "cli.tab", Message: fmt.Sprintf("unknown flag %q", tok)}
			}
			cmdArgv = append(cmdArgv, args[i:]...)
			i = len(args)
		}
	}
	if len(cmdArgv) > 0 {
		tArgs["argv"] = cmdArgv
	}
	return execLive(ctx, opts, ship.ControlRequest{Op: "do", Action: "new_tab", Args: tArgs, Caller: opts.Caller})
}

func runWS(ctx context.Context, args []string, opts *GlobalOptions) (any, error) {
	if len(args) == 0 {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIWS, Message: "usage: ship ws <new|ls|select|rename|pin|close> ..."}
	}
	const keySpaceID = "space_id"
	sub, rest := args[0], args[1:]
	switch sub {
	case "ls":
		if err := rejectUnexpectedFlags(opCLIWS, rest); err != nil {
			return nil, err
		}
		return runLS(ctx, opts)
	case "new":
		wsArgs, err := parseWSNewArgs(rest)
		if err != nil {
			return nil, err
		}
		return execLive(ctx, opts, ship.ControlRequest{Op: "do", Action: "new_space", Args: wsArgs, Caller: opts.Caller})
	case "select", "rename", "pin", "close":
		return runWSMutate(ctx, sub, rest, keySpaceID, opts)
	default:
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIWS, Message: fmt.Sprintf("unknown ws subcommand %q", sub)}
	}
}

func runWSMutate(ctx context.Context, sub string, rest []string, keySpaceID string, opts *GlobalOptions) (any, error) {
	if err := rejectUnexpectedFlags(opCLIWS, rest); err != nil {
		return nil, err
	}
	switch sub {
	case "select":
		if len(rest) == 0 {
			return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIWS, Message: "usage: ship ws select <target>"}
		}
		return execLive(ctx, opts, ship.ControlRequest{Op: "do", Action: "select_space", Args: map[string]any{keySpaceID: rest[0]}, Caller: opts.Caller})
	case "rename":
		if len(rest) < 2 {
			return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIWS, Message: "usage: ship ws rename <target> <name>"}
		}
		return execLive(ctx, opts, ship.ControlRequest{Op: "do", Action: "rename_space", Args: map[string]any{keySpaceID: rest[0], keyName: rest[1]}, Caller: opts.Caller})
	case "pin":
		return execLive(ctx, opts, ship.ControlRequest{Op: "do", Action: "toggle_pin_space", Args: optSpaceArg(rest, keySpaceID), Caller: opts.Caller})
	default:
		return execLive(ctx, opts, ship.ControlRequest{Op: "do", Action: "delete_space", Args: optSpaceArg(rest, keySpaceID), Caller: opts.Caller})
	}
}

func parseWSNewArgs(rest []string) (map[string]any, error) {
	wsArgs := map[string]any{}
	for i := 0; i < len(rest); i++ {
		tok := rest[i]
		if tok == "--" {
			if i+1 < len(rest) {
				wsArgs["argv"] = append([]string(nil), rest[i+1:]...)
			}
			break
		}
		switch tok {
		case flagNoFocus:
			wsArgs[keyFocus] = false
		case flagName, flagCwd, "--machine", "--tab":
			if i+1 >= len(rest) {
				return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIWS, Message: tok + " requires a value"}
			}
			wsArgs[strings.TrimPrefix(tok, "--")] = rest[i+1]
			i++
		default:
			if strings.HasPrefix(tok, "-") {
				return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opCLIWS, Message: fmt.Sprintf("unknown flag %q", tok)}
			}
			if wsArgs[keyName] == nil {
				wsArgs[keyName] = tok
			}
		}
	}
	return wsArgs, nil
}

func optSpaceArg(rest []string, key string) map[string]any {
	if len(rest) > 0 {
		return map[string]any{key: rest[0]}
	}
	return map[string]any{}
}
