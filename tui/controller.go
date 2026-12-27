package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/jmmaranan/ship"
)

// StatusSnapshot is the deterministic JSON payload returned by Execute("status").
type StatusSnapshot struct {
	ActiveMachine  string `json:"active_machine"`
	ActiveSpaceID  string `json:"active_space_id"`
	ActiveTabID    string `json:"active_tab_id"`
	ActiveNodeID   string `json:"active_node_id"`
	ActiveTerminal string `json:"active_terminal"`
	Zoomed         bool   `json:"zoomed"`
	SidebarVisible bool   `json:"sidebar_visible"`
	Theme          string `json:"theme"`
	SpaceCount     int    `json:"space_count"`
	TerminalCount  int    `json:"terminal_count"`
}

const (
	opExecute    = "tui.Execute"
	msgAppExited = "app has exited"
)

// Execute implements ship.Controller by marshaling ControlRequest execution onto
// the single-writer App.Run goroutine.
func (a *App) Execute(ctx context.Context, req ship.ControlRequest) (any, error) {
	if a.loop.isDone() {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opExecute, Message: msgAppExited}
	}
	type reply struct {
		val any
		err error
	}
	ch := make(chan reply, 1)
	a.loop.post(func() { //nolint:contextcheck // action loop dispatches async RPCs on App's bgCtx
		val, err := a.executeOnLoop(&req)
		ch <- reply{val: val, err: err}
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-a.loop.done:
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opExecute, Message: msgAppExited}
	case r := <-ch:
		return r.val, r.err
	}
}

func (a *App) executeOnLoop(req *ship.ControlRequest) (any, error) {
	switch req.Op {
	case "ping":
		return map[string]any{"ok": true}, nil
	case "status":
		return a.statusSnapshot(), nil
	case "do":
		if req.Action == "" {
			return nil, &ship.Error{
				Kind:    ship.ErrInvalid,
				Op:      opExecute,
				Message: "action is required for op=do",
			}
		}
		return a.dispatchAction(req.Action, req.Args)
	default:
		return nil, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opExecute,
			Message: fmt.Sprintf("unknown control op %q", req.Op),
		}
	}
}

// DumpScreen returns a plain-text snapshot of the rendered outer screen cells
// captured strictly on the single-writer App.Run goroutine.
func (a *App) DumpScreen(ctx context.Context) (string, error) {
	if a.loop.isDone() {
		return "", &ship.Error{Kind: ship.ErrUnavailable, Op: "tui.DumpScreen", Message: msgAppExited}
	}
	ch := make(chan string, 1)
	a.loop.post(func() {
		var sb strings.Builder
		for y := 0; y < a.comp.height; y++ {
			for x := 0; x < a.comp.width; {
				c := a.comp.scr.CellAt(x, y)
				if c == nil || c.Content == "" {
					sb.WriteByte(' ')
					x++
					continue
				}
				if c.Width == 0 {
					x++
					continue
				}
				sb.WriteString(c.Content)
				x += max(1, c.Width)
			}
			sb.WriteByte('\n')
		}
		ch <- sb.String()
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-a.loop.done:
		return "", &ship.Error{Kind: ship.ErrUnavailable, Op: "tui.DumpScreen", Message: msgAppExited}
	case out := <-ch:
		return out, nil
	}
}

func (a *App) statusSnapshot() StatusSnapshot {
	machine, spaceID, tabID, nodeID := a.session.ActiveCursor()
	activeTerm := ""
	if rt := a.activeRuntime(); rt != nil {
		activeTerm = rt.addr
	}
	return StatusSnapshot{
		ActiveMachine:  machine,
		ActiveSpaceID:  spaceID,
		ActiveTabID:    tabID,
		ActiveNodeID:   nodeID,
		ActiveTerminal: activeTerm,
		Zoomed:         a.session.IsZoomed(),
		SidebarVisible: a.cfg.SidebarVisible,
		Theme:          a.pal.Name,
		SpaceCount:     len(a.panels.sidebarSpacesList()),
		TerminalCount:  len(a.session.Terminals()),
	}
}
