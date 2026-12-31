package tui

import (
	"fmt"
	"strings"

	"github.com/jmmaranan/ship"
)

var lookupProcessTTY = processTTY

func (o controlOps) handleTB(method string, args map[string]any) (any, error) {
	switch method {
	case "getCurrentPane":
		return o.tbGetCurrentPane(args), nil
	case "split":
		return o.tbSplit(args)
	case "listPanes":
		return o.tbListPanes(), nil
	case "neighbor":
		return o.tbNeighbor(args), nil
	case "sendText":
		return o.tbSendText(args)
	case "pasteKey":
		return o.tbPasteKey(args)
	case "focusPane":
		return o.tbFocusPane(args)
	default:
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: "tui.tb", Message: fmt.Sprintf("unknown tb method %q", method)}
	}
}

const msgPaneIDRequired = "pane.id is required"

func termTTY(t *ship.Terminal) string {
	if t == nil || t.Machine() != "" {
		return ""
	}
	if t.Foreground != nil && t.Foreground.PID > 0 {
		if tty := lookupProcessTTY(int(t.Foreground.PID)); tty != "" {
			return tty
		}
	}
	if t.PID != nil && *t.PID > 0 {
		return lookupProcessTTY(int(*t.PID))
	}
	return ""
}

func (o controlOps) tbGetCurrentPane(args map[string]any) map[string]any {
	if tty := argString(args, "tty"); tty != "" {
		if match := o.findPaneByTTY(tty); match != nil {
			return map[string]any{keyPaneField: match}
		}
	}
	if match := o.findPaneByAncestors(argIntSlice(args, "ancestor_pids")); match != nil {
		return map[string]any{keyPaneField: match}
	}
	if cwd := argString(args, "caller_cwd"); cwd != "" {
		if match := o.uniquePaneByCwd(cwd); match != nil {
			return map[string]any{keyPaneField: match}
		}
	}
	return map[string]any{keyPaneField: nil}
}

func (o controlOps) findPaneByTTY(wantTTY string) map[string]any {
	terms := o.app.session.Terminals()
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() || t.Machine() != "" {
			continue
		}
		if termTTY(t) != wantTTY {
			continue
		}
		if _, _, tbID, ndID := o.findMountedTerminal(t.Address); ndID != "" {
			return map[string]any{"id": t.Address, hintLabelTab: tbID}
		}
	}
	return nil
}

func (o controlOps) findPaneByAncestors(ancestors []int) map[string]any {
	if len(ancestors) == 0 {
		return nil
	}
	pidSet := make(map[int]bool, len(ancestors))
	for _, p := range ancestors {
		pidSet[p] = true
	}
	terms := o.app.session.Terminals()
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() || t.Machine() != "" {
			continue
		}
		match := (t.PID != nil && pidSet[int(*t.PID)]) || (t.Foreground != nil && pidSet[int(t.Foreground.PID)])
		if !match {
			continue
		}
		if _, _, tbID, ndID := o.findMountedTerminal(t.Address); ndID != "" {
			return map[string]any{"id": t.Address, hintLabelTab: tbID}
		}
	}
	return nil
}

func (o controlOps) uniquePaneByCwd(cwd string) map[string]any {
	var found map[string]any
	terms := o.app.session.Terminals()
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() || t.EffectiveCwd() != cwd {
			continue
		}
		_, _, tbID, ndID := o.findMountedTerminal(t.Address)
		if ndID == "" {
			continue
		}
		if found != nil {
			return nil // ambiguous
		}
		found = map[string]any{"id": t.Address, hintLabelTab: tbID}
	}
	return found
}

func (o controlOps) tbSplit(args map[string]any) (any, error) {
	fromMap, _ := args["from"].(map[string]any)
	fromID := argString(fromMap, "id")
	if fromID != "" {
		if _, _, _, rnd := o.resolvePaneRef(fromID); rnd == "" {
			return nil, &ship.Error{Kind: ship.ErrNotFound, Op: "tb.split", Message: fmt.Sprintf("pane %q not found", fromID)}
		}
	}
	size, err := parseStrictSize(args, "size")
	if err != nil {
		return nil, err
	}
	dir := strings.ToLower(argString(args, "direction"))
	var axis ship.NodeType
	var before bool
	switch dir {
	case "", dirRight:
		axis = ship.NodeRow
	case dirLeft:
		axis, before = ship.NodeRow, true
	case dirDown:
		axis = ship.NodeColumn
	case "up":
		axis, before = ship.NodeColumn, true
	default:
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: "tb.split", Message: fmt.Sprintf("invalid direction %q", dir)}
	}
	cwd := argString(args, keyCwdField)
	if cwd == "" && fromID != "" {
		if t, ok := o.app.session.Terminal(fromID); ok {
			cwd = t.EffectiveCwd()
		}
	}
	if cwd == "" {
		cwd = argString(args, "caller_cwd")
	}
	doArgs := map[string]any{
		keyPaneField: fromID,
		keyCwdField:  cwd,
		"argv":       argStringSlice(args, "command"),
		"focus":      true,
	}
	if size > 0 {
		doArgs["size"] = size
	}
	_, err = o.doSplit(&ship.ControlRequest{Op: "do", Args: doArgs}, axis, before)
	if err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (o controlOps) tbListPanes() map[string]any {
	panes := make([]map[string]any, 0)
	for _, mach := range o.allMachines() {
		md, ok := o.app.session.Doc(mach)
		if !ok {
			continue
		}
		for si := range md.Doc.Spaces {
			panes = o.appendSpaceTBPanes(panes, mach, &md.Doc.Spaces[si])
		}
	}
	return map[string]any{"panes": panes}
}

func (o controlOps) appendSpaceTBPanes(panes []map[string]any, mach string, sp *ship.Space) []map[string]any {
	a := o.app
	for ti := range sp.Tabs {
		tb := &sp.Tabs[ti]
		var leaves []ship.TilePlacement
		collectLeafTiles(tb.Root, mach, &leaves)
		for _, lf := range leaves {
			var cmd, tty any
			if t, exists := a.session.Terminal(lf.TerminalAddr); exists {
				if t.Foreground != nil && t.Foreground.Name != "" {
					cmd = t.Foreground.Name
				}
				if dev := termTTY(&t); dev != "" {
					tty = dev
				}
			}
			panes = append(panes, map[string]any{
				"id":         lf.TerminalAddr,
				hintLabelTab: tb.ID,
				"tty":        tty,
				"command":    cmd,
			})
		}
	}
	return panes
}

func (o controlOps) tbNeighbor(args map[string]any) map[string]any {
	fromMap, _ := args["from"].(map[string]any)
	fromID := argString(fromMap, "id")
	dir, ok := parseTBNavDir(argString(args, "direction"))
	if !ok {
		return map[string]any{keyPaneField: nil}
	}
	mach, spID, tbID, ndID := o.resolvePaneRef(fromID)
	tb := o.findTab(mach, spID, tbID)
	if ndID == "" || tb == nil || tb.Root == nil {
		return map[string]any{keyPaneField: nil}
	}
	w, h := max(100, o.app.comp.width), max(40, o.app.comp.height)
	tiles, _ := ship.SolveRects(tb.Root, ship.Rect{W: w, H: h}, ship.SolveOptions{Machine: mach})
	neighborID := neighborFromSolvedRects(tiles, ndID, dir)
	if neighborID == "" {
		neighborID = ship.Navigate(tb.Root, ndID, dir)
	}
	if neighborID == "" {
		return map[string]any{keyPaneField: nil}
	}
	n := tb.Root.FindByID(neighborID)
	if n == nil || n.Content == nil || n.Content.Terminal == "" {
		return map[string]any{keyPaneField: nil}
	}
	return map[string]any{keyPaneField: map[string]any{
		"id":         ship.QualifyAddr(n.Content.Terminal, mach),
		hintLabelTab: tbID,
	}}
}

func neighborFromSolvedRects(tiles []ship.TilePlacement, fromNodeID string, dir ship.NavDir) string {
	var cur *ship.TilePlacement
	for i := range tiles {
		if tiles[i].NodeID == fromNodeID {
			cur = &tiles[i]
			break
		}
	}
	if cur == nil {
		return ""
	}
	bestID := ""
	bestPrimary := 1 << 30
	bestCross := 1 << 30
	for i := range tiles {
		cand := &tiles[i]
		if cand.NodeID == cur.NodeID {
			continue
		}
		primary, cross, ok := tileNeighborScore(cur.Rect, cand.Rect, dir)
		if !ok {
			continue
		}
		if primary < bestPrimary || (primary == bestPrimary && cross < bestCross) {
			bestPrimary, bestCross = primary, cross
			bestID = cand.NodeID
		}
	}
	return bestID
}

func tileNeighborScore(src, dst ship.Rect, dir ship.NavDir) (primary, cross int, ok bool) {
	switch dir {
	case ship.NavRight:
		if dst.X < src.X+src.W || !rangesOverlap(src.Y, src.Y+src.H, dst.Y, dst.Y+dst.H) {
			return 0, 0, false
		}
		return dst.X - (src.X + src.W), absInt(dst.Y - src.Y), true
	case ship.NavLeft:
		if dst.X+dst.W > src.X || !rangesOverlap(src.Y, src.Y+src.H, dst.Y, dst.Y+dst.H) {
			return 0, 0, false
		}
		return src.X - (dst.X + dst.W), absInt(dst.Y - src.Y), true
	case ship.NavDown:
		if dst.Y < src.Y+src.H || !rangesOverlap(src.X, src.X+src.W, dst.X, dst.X+dst.W) {
			return 0, 0, false
		}
		return dst.Y - (src.Y + src.H), absInt(dst.X - src.X), true
	case ship.NavUp:
		if dst.Y+dst.H > src.Y || !rangesOverlap(src.X, src.X+src.W, dst.X, dst.X+dst.W) {
			return 0, 0, false
		}
		return src.Y - (dst.Y + dst.H), absInt(dst.X - src.X), true
	default:
		return 0, 0, false
	}
}

func rangesOverlap(a0, a1, b0, b1 int) bool {
	return a0 < b1 && b0 < a1
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func parseTBNavDir(raw string) (ship.NavDir, bool) {
	switch strings.ToLower(raw) {
	case dirLeft:
		return ship.NavLeft, true
	case dirRight:
		return ship.NavRight, true
	case "up":
		return ship.NavUp, true
	case dirDown:
		return ship.NavDown, true
	default:
		return 0, false
	}
}

func (o controlOps) findTab(mach, spID, tbID string) *ship.Tab {
	md, ok := o.app.session.Doc(mach)
	if !ok {
		return nil
	}
	sp := findSpaceByID(md.Doc.Spaces, spID)
	if sp == nil {
		return nil
	}
	for i := range sp.Tabs {
		if sp.Tabs[i].ID == tbID {
			return &sp.Tabs[i]
		}
	}
	return nil
}

func (o controlOps) tbSendText(args map[string]any) (any, error) {
	const opSend = "tb.sendText"
	paneMap, _ := args[keyPaneField].(map[string]any)
	paneID := argString(paneMap, "id")
	text := argString(args, "text")
	if paneID == "" {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opSend, Message: msgPaneIDRequired}
	}
	rt := o.app.runtimes[paneID]
	term, ok := o.app.session.Terminal(paneID)
	if rt == nil || !ok || !term.IsLive() {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opSend, Message: fmt.Sprintf("pane %q is not live or attached", paneID)}
	}
	st := rt.getStream()
	if st == nil {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opSend, Message: fmt.Sprintf("pane %q has no active stream", paneID)}
	}
	payload := rt.vt.EncodePaste(text)
	if err := st.SendInput(payload); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (o controlOps) tbPasteKey(args map[string]any) (any, error) {
	const opPaste = "tb.pasteKey"
	paneMap, _ := args[keyPaneField].(map[string]any)
	paneID := argString(paneMap, "id")
	if paneID == "" {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opPaste, Message: msgPaneIDRequired}
	}
	rt := o.app.runtimes[paneID]
	term, ok := o.app.session.Terminal(paneID)
	if rt == nil || !ok || !term.IsLive() {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opPaste, Message: fmt.Sprintf("pane %q is not live or attached", paneID)}
	}
	st := rt.getStream()
	if st == nil {
		return nil, &ship.Error{Kind: ship.ErrUnavailable, Op: opPaste, Message: fmt.Sprintf("pane %q has no active stream", paneID)}
	}
	if err := st.SendInput([]byte{0x16}); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (o controlOps) tbFocusPane(args map[string]any) (any, error) {
	paneMap, _ := args[keyPaneField].(map[string]any)
	paneID := argString(paneMap, "id")
	if paneID == "" {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: "tb.focusPane", Message: msgPaneIDRequired}
	}
	if _, _, _, rnd := o.resolvePaneRef(paneID); rnd == "" {
		if _, exists := o.app.session.Terminal(paneID); !exists {
			return nil, &ship.Error{Kind: ship.ErrNotFound, Op: "tb.focusPane", Message: fmt.Sprintf("pane %q not found", paneID)}
		}
	}
	o.app.panels.focus = panelNone
	o.app.focusOrMountTerminal(paneID)
	return map[string]any{}, nil
}

func argIntSlice(args map[string]any, key string) []int {
	if args == nil {
		return nil
	}
	switch v := args[key].(type) {
	case []int:
		return v
	case []any:
		out := make([]int, 0, len(v))
		for _, item := range v {
			switch n := item.(type) {
			case float64:
				out = append(out, int(n))
			case int:
				out = append(out, n)
			}
		}
		return out
	}
	return nil
}
