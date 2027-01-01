package tui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jmmaranan/ship"
)

const (
	actSplitDown   = "split_down"
	actRenameSpace = "rename_space"
	actToast       = "toast"
	keyStatusOp    = "status"
	keyNameField   = "name"
	keyCwdField    = "cwd"
	keyPaneField   = "pane"
	keySpaceID     = "space_id"
	dirLeft        = "left"
	dirRight       = "right"
	dirDown        = "down"
	minSplitSize   = 0.2
	maxSplitSize   = 0.95
	msgNoActiveSpc = "no active space"
)

type lsTabBuildCtx struct {
	mach     string
	activeM  string
	activeTb string
	activeNd string
	byAddr   map[string]ship.Terminal
	mounted  map[string]bool
}

type controlOps struct {
	app *App
}

func (o controlOps) execute(req *ship.ControlRequest) (any, error) {
	switch req.Op {
	case "ping":
		return o.handlePing(req.Caller), nil
	case "ls":
		return o.lsSnapshot(), nil
	case keyStatusOp:
		return o.richStatus(), nil
	case "release":
		o.app.loop.requestQuit(nil)
		return map[string]any{"ok": true, "pid": os.Getpid(), "version": o.app.opts.Version}, nil
	case "do":
		return o.handleDo(req)
	default:
		if strings.HasPrefix(req.Op, "tb.") {
			return o.handleTB(req.Op[3:], req.Args)
		}
		return nil, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opExecute,
			Message: fmt.Sprintf("unknown control op %q", req.Op),
		}
	}
}

func (o controlOps) handlePing(caller string) map[string]any {
	hasTerm := false
	if caller != "" {
		_, _, _, nodeID := o.findMountedTerminal(caller)
		hasTerm = nodeID != ""
	}
	return map[string]any{
		"ok":           true,
		"pid":          os.Getpid(),
		"version":      o.app.opts.Version,
		"has_terminal": hasTerm,
	}
}

func (o controlOps) findMountedTerminal(addr string) (machine, spaceID, tabID, nodeID string) {
	a := o.app
	mList := o.allMachines()
	for _, mach := range mList {
		md, ok := a.session.Doc(mach)
		if !ok {
			continue
		}
		local := ship.LocalID(addr, mach)
		if mach != "" && !strings.HasPrefix(addr, mach+"/") {
			if _, l, hasSlash := strings.Cut(addr, "/"); hasSlash && l != "" {
				continue
			}
		}
		if sp, tb, nd := md.Doc.FindTerminal(local); nd != nil && sp != nil && tb != nil {
			return mach, sp.ID, tb.ID, nd.ID
		}
	}
	return "", "", "", ""
}

func (o controlOps) allMachines() []string {
	peers := o.app.session.Machines()
	out := make([]string, 0, 1+len(peers))
	out = append(out, "")
	for i := range peers {
		out = append(out, peers[i].Name)
	}
	return out
}

func (o controlOps) lsSnapshot() map[string]any {
	a := o.app
	activeM, activeSp, activeTb, activeNd := a.session.ActiveCursor()
	terms := a.session.Terminals()
	byAddr := make(map[string]ship.Terminal, len(terms))
	mounted := make(map[string]bool)
	for i := range terms {
		byAddr[terms[i].Address] = terms[i]
	}
	spaces := make([]map[string]any, 0)
	idx := 0
	for _, mach := range o.allMachines() {
		md, ok := a.session.Doc(mach)
		if !ok {
			continue
		}
		for si := range md.Doc.Spaces {
			idx++
			sp := &md.Doc.Spaces[si]
			isActive := mach == activeM && sp.ID == activeSp
			spActiveTab := ""
			if isActive {
				spActiveTab = activeTb
			}
			tabs := o.buildLSTabs(sp, &lsTabBuildCtx{
				mach: mach, activeM: activeM, activeTb: activeTb, activeNd: activeNd,
				byAddr: byAddr, mounted: mounted,
			})
			spaces = append(spaces, map[string]any{
				"index":      idx,
				"id":         sp.ID,
				keyNameField: sp.Name,
				"machine":    mach,
				"pinned":     sp.Pinned,
				"active":     isActive,
				"active_tab": spActiveTab,
				"tabs":       tabs,
			})
		}
	}
	unmounted := o.buildLSUnmounted(terms, mounted)
	ver, _, _ := a.sync.client.HelloInfo()
	return map[string]any{
		"live_tui":        true,
		"core_version":    ver,
		"core_connected":  a.sync.client != nil,
		"active_machine":  activeM,
		"active_space_id": activeSp,
		"spaces":          spaces,
		labelUnmounted:    unmounted,
	}
}

func (o controlOps) buildLSUnmounted(terms []ship.Terminal, mounted map[string]bool) []map[string]any {
	a := o.app
	unmounted := make([]map[string]any, 0)
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() || mounted[t.Address] {
			continue
		}
		_, _, prog := detectProgram(t, a.cfg.IconStyle, &a.theme, &a.pal)
		unmounted = append(unmounted, map[string]any{
			"terminal":   t.Address,
			keyNameField: t.DisplayName(),
			"program":    prog,
			"is_agent":   isAgentTerminal(t),
			keyStatusOp:  t.TriageState(),
			keyCwdField:  t.EffectiveCwd(),
		})
	}
	return unmounted
}

func (o controlOps) buildLSTabs(sp *ship.Space, c *lsTabBuildCtx) []map[string]any {
	a := o.app
	tabs := make([]map[string]any, 0, len(sp.Tabs))
	for ti := range sp.Tabs {
		tb := &sp.Tabs[ti]
		var leaves []ship.TilePlacement
		collectLeafTiles(tb.Root, c.mach, &leaves)
		panes := make([]map[string]any, 0, len(leaves))
		for _, lf := range leaves {
			c.mounted[lf.TerminalAddr] = true
			t := c.byAddr[lf.TerminalAddr]
			_, _, prog := detectProgram(&t, a.cfg.IconStyle, &a.theme, &a.pal)
			statusMsg := ""
			if t.Status != nil {
				statusMsg = t.Status.Message
			}
			panes = append(panes, map[string]any{
				"node_id":    lf.NodeID,
				"terminal":   lf.TerminalAddr,
				keyNameField: t.DisplayName(),
				"program":    prog,
				"is_agent":   isAgentTerminal(&t),
				keyStatusOp:  t.TriageState(),
				"status_msg": statusMsg,
				"pinned":     t.IsPinned(),
				"unseen":     t.HasUnseenDone(),
				"focused":    c.mach == c.activeM && tb.ID == c.activeTb && lf.NodeID == c.activeNd,
				keyCwdField:  t.EffectiveCwd(),
			})
		}
		tabs = append(tabs, map[string]any{
			"id":         tb.ID,
			keyNameField: a.comp.resolvedTabName(c.mach, tb, strconv.Itoa(ti+1)),
			"active":     c.mach == c.activeM && tb.ID == c.activeTb,
			"panes":      panes,
		})
	}
	return tabs
}

func (o controlOps) richStatus() StatusSnapshot {
	a := o.app
	base := a.statusSnapshot()
	if len(a.input.modals) > 0 {
		base.Modal = a.input.modals[len(a.input.modals)-1].modal.ID()
	}
	if base.ActiveTerminal != "" {
		if t, ok := a.session.Terminal(base.ActiveTerminal); ok {
			_, _, base.FocusedProgram = detectProgram(&t, a.cfg.IconStyle, &a.theme, &a.pal)
			base.FocusedStatus = t.TriageState()
		}
	}
	base.ControlSocket = a.opts.ControlSocket
	base.LayoutMode = a.cfg.LayoutMode
	base.MobileActive = a.isMobile()
	base.DrawerOpen = a.panels.drawerOpen
	return base
}

func (o controlOps) handleDo(req *ship.ControlRequest) (any, error) {
	if req.Action == "" {
		return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opExecute, Message: "action is required for op=do"}
	}
	o.app.stateStore.cancelPendingRestore()
	switch req.Action {
	case "split_right":
		return o.doSplit(req, ship.NodeRow, false)
	case "split_left":
		return o.doSplit(req, ship.NodeRow, true)
	case actSplitDown:
		return o.doSplit(req, ship.NodeColumn, false)
	case "split_up":
		return o.doSplit(req, ship.NodeColumn, true)
	case actNewSpace:
		return o.doNewSpace(req.Args)
	case actNewTab:
		return o.doNewTab(req)
	case actFocusTerminal:
		return o.doFocus(req.Args)
	case actDeleteSpace, actSelectSpace, actTogglePinSpace, actRenameSpace:
		return o.doSpaceOp(req.Action, req.Args)
	case actClosePane:
		o.app.sync.closeFocusedPane()
		return map[string]any{"ok": true}, nil
	case actCloseTab:
		o.app.sync.closeActiveTab()
		return map[string]any{"ok": true}, nil
	case actToast:
		msg := argString(req.Args, "message")
		isErr := argBool(req.Args, "error", false)
		if isErr {
			o.app.activity.recordError("toast", msg, nil, "")
			o.app.activity.suppressToastErr = true
			o.app.showToastNow(msg, true)
			o.app.activity.suppressToastErr = false
		} else {
			o.app.showToastNow(msg, false)
			if msg != "" {
				o.app.activity.recordNotification(activityEntry{Level: activityLevelInfo, Message: msg})
				o.app.comp.emitHostNotification("ship", msg, "", false)
			}
		}
		return map[string]any{"ok": true}, nil
	default:
		return o.app.dispatchAction(req.Action, req.Args)
	}
}

func (o controlOps) doSpaceOp(action string, args map[string]any) (any, error) {
	mach, spID, err := o.resolveDoSpaceTarget(action, args)
	if err != nil {
		return nil, err
	}
	return o.applySpaceOp(action, mach, spID, args)
}

func (o controlOps) resolveDoSpaceTarget(action string, args map[string]any) (mach, spID string, err error) {
	ref, hasExplicit := explicitSpaceRef(action, args)
	if !hasExplicit {
		mach, spID, _, _ = o.app.session.ActiveCursor()
		if spID == "" {
			return "", "", &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: msgNoActiveSpc}
		}
		return mach, spID, nil
	}
	mach, spID, err = o.resolveSpaceRefChecked(ref, action == actDeleteSpace)
	if err != nil {
		return "", "", err
	}
	if spID == "" {
		return "", "", &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("space %q not found", ref)}
	}
	if explicitMach := argString(args, "machine"); explicitMach != "" && mach != explicitMach {
		return "", "", &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("space %q not found on machine %q", ref, explicitMach)}
	}
	return mach, spID, nil
}

func (o controlOps) applySpaceOp(action, mach, spID string, args map[string]any) (any, error) {
	a := o.app
	switch action {
	case actDeleteSpace:
		if !a.sync.deleteSpaceByID(mach, spID) {
			return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("space %q not found", spID)}
		}
	case actSelectSpace:
		a.panels.focus = panelNone
		a.actionSelectSpace(mach, spID)
	case actTogglePinSpace:
		if _, ok := a.session.ToggleSpacePinned(mach, spID); !ok {
			return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("space %q not found", spID)}
		}
	case actRenameSpace:
		newName := strings.TrimSpace(argString(args, keyNameField))
		if newName == "" {
			a.input.dispatchModalAction(actRenameSpace, args)
			return map[string]any{"ok": true}, nil
		}
		if !a.session.RenameSpace(mach, spID, newName) {
			return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("space %q not found", spID)}
		}
	}
	a.loop.markFrameDirty()
	return map[string]any{"ok": true}, nil
}

func explicitSpaceRef(action string, args map[string]any) (string, bool) {
	if args == nil {
		return "", false
	}
	keys := []string{keySpaceID, "id", "index", "target"}
	if action != actRenameSpace {
		keys = append(keys, keyNameField)
	}
	for _, k := range keys {
		if raw, exists := args[k]; exists && raw != nil {
			s := strings.TrimSpace(fmt.Sprint(raw))
			return s, true
		}
	}
	return "", false
}

func (o controlOps) doSplit(req *ship.ControlRequest, axis ship.NodeType, before bool) (any, error) {
	a := o.app
	weight, err := parseStrictSize(req.Args, "size")
	if err != nil {
		return nil, err
	}
	m, spID, tbID, ndID := a.session.ActiveCursor()
	anchorTerm := ship.LocalID(a.activeTerminalAddr(), m)
	if paneArg := argString(req.Args, keyPaneField); paneArg != "" {
		rm, rsp, rtb, rnd := o.resolvePaneRef(paneArg)
		if rnd == "" {
			return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("pane %q not found", paneArg)}
		}
		m, spID, tbID, ndID = rm, rsp, rtb, rnd
		anchorTerm = ship.LocalID(paneArg, m)
	} else if req.Caller != "" {
		if rm, rsp, rtb, rnd := o.findMountedTerminal(req.Caller); rnd != "" {
			m, spID, tbID, ndID = rm, rsp, rtb, rnd
			anchorTerm = ship.LocalID(req.Caller, m)
		}
	}
	a.panels.focus = panelNone
	if ndID == "" {
		return o.doNewTab(req)
	}
	cwd := argString(req.Args, keyCwdField)
	if cwd == "" {
		cwd = a.sync.activeCwdOrDefault()
	}
	kind := spawnSplitRow
	if axis == ship.NodeColumn {
		kind = spawnSplitCol
	}
	a.sync.spawnTerminalForAction(&spawnTarget{
		machine:    m,
		spaceID:    spID,
		tabID:      tbID,
		nodeID:     ndID,
		anchorTerm: anchorTerm,
		cwd:        cwd,
		kind:       kind,
		before:     before,
		weight:     weight,
		noFocus:    !argBool(req.Args, "focus", true),
		argv:       argStringSlice(req.Args, "argv"),
	})
	return map[string]any{"ok": true}, nil
}

func (o controlOps) doNewSpace(args map[string]any) (any, error) {
	a := o.app
	a.panels.focus = panelNone
	mach, _, _, _ := a.session.ActiveCursor()
	if m := argString(args, "machine"); m != "" {
		mach = m
	}
	cwd := argString(args, keyCwdField)
	if cwd == "" {
		cwd = a.sync.activeCwdOrDefault()
	}
	name := argString(args, keyNameField)
	if name == "" {
		name = filepath.Base(cwd)
		if name == "" || name == "." || name == "/" {
			name = defaultSpaceName
		}
	}
	tabName := argString(args, "tab")
	if tabName == "" {
		tabName = "1"
	}
	a.sync.spawnTerminalForAction(&spawnTarget{
		machine:   mach,
		spaceID:   a.session.ReserveID(mach, "sp"),
		tabID:     a.session.ReserveID(mach, "tb"),
		cwd:       cwd,
		kind:      spawnNewSpace,
		spaceName: name,
		tabName:   tabName,
		noFocus:   !argBool(args, "focus", true),
		argv:      argStringSlice(args, "argv"),
	})
	return map[string]any{"ok": true}, nil
}

func (o controlOps) resolveTabSpace(req *ship.ControlRequest) (mach, spID string, err error) {
	if spRef := argString(req.Args, "space"); spRef != "" {
		rm, rsp := o.resolveSpaceRef(spRef)
		if rsp == "" {
			return "", "", &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("space %q not found", spRef)}
		}
		return rm, rsp, nil
	}
	if req.Caller != "" {
		if rm, rsp, _, rnd := o.findMountedTerminal(req.Caller); rnd != "" {
			return rm, rsp, nil
		}
	}
	mach, spID, _, _ = o.app.session.ActiveCursor()
	return mach, spID, nil
}

func (o controlOps) doNewTab(req *ship.ControlRequest) (any, error) {
	a := o.app
	args := req.Args
	a.panels.focus = panelNone
	mach, spID, err := o.resolveTabSpace(req)
	if err != nil {
		return nil, err
	}
	if spID == "" {
		return o.doNewSpace(args)
	}
	cwd := argString(args, keyCwdField)
	if cwd == "" {
		cwd = a.sync.activeCwdOrDefault()
	}
	tabName := argString(args, keyNameField)
	if tabName == "" {
		tabName = "1"
		if md, ok := a.session.Doc(mach); ok {
			if sp := findSpaceByID(md.Doc.Spaces, spID); sp != nil {
				tabName = strconv.Itoa(len(sp.Tabs) + 1)
			}
		}
	}
	a.sync.spawnTerminalForAction(&spawnTarget{
		machine: mach,
		spaceID: spID,
		tabID:   a.session.ReserveID(mach, "tb"),
		cwd:     cwd,
		kind:    spawnNewTab,
		tabName: tabName,
		noFocus: !argBool(args, "focus", true),
		argv:    argStringSlice(args, "argv"),
	})
	return map[string]any{"ok": true}, nil
}

func (o controlOps) doFocus(args map[string]any) (any, error) {
	a := o.app
	if argBool(args, "alert", false) {
		a.panels.focus = panelNone
		a.actionJumpAttention()
		return map[string]any{"ok": true}, nil
	}
	if spRef := argString(args, "space"); spRef != "" {
		rm, rsp := o.resolveSpaceRef(spRef)
		if rsp == "" {
			return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("space %q not found", spRef)}
		}
		a.panels.focus = panelNone
		a.actionSelectSpace(rm, rsp)
		return map[string]any{"ok": true}, nil
	}
	if tbRef := argString(args, "tab"); tbRef != "" {
		a.panels.focus = panelNone
		return o.focusTabByRef(tbRef)
	}
	if term := argString(args, "terminal"); term != "" {
		if _, exists := a.session.Terminal(term); !exists {
			if _, _, _, rnd := o.findMountedTerminal(term); rnd == "" {
				return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("terminal %q not found", term)}
			}
		}
		a.panels.focus = panelNone
		a.focusOrMountTerminal(term)
		return map[string]any{"ok": true}, nil
	}
	if pane := argString(args, keyPaneField); pane != "" {
		rm, rsp, rtb, rnd := o.resolvePaneRef(pane)
		if rnd == "" {
			return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("pane %q not found", pane)}
		}
		a.panels.focus = panelNone
		a.session.FocusNode(rm, rsp, rtb, rnd)
		a.sync.reconcileAttachments()
		a.syncPaneSizes()
		a.loop.markFrameDirty()
		return map[string]any{"ok": true}, nil
	}
	if name := argString(args, keyNameField); name != "" {
		a.panels.focus = panelNone
		return o.focusByName(name)
	}
	return nil, &ship.Error{Kind: ship.ErrInvalid, Op: opTuiDo, Message: "focus_terminal requires terminal, pane, name, space, tab, or alert"}
}

func (o controlOps) focusTabByRef(ref string) (any, error) {
	a := o.app
	m, spID, _, _ := a.session.ActiveCursor()
	md, ok := a.session.Doc(m)
	if !ok {
		return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: msgNoActiveSpc}
	}
	sp := findSpaceByID(md.Doc.Spaces, spID)
	if sp == nil {
		return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: msgNoActiveSpc}
	}
	if idx, err := strconv.Atoi(ref); err == nil && idx >= 1 && idx <= len(sp.Tabs) {
		a.session.SelectTab(m, sp.ID, sp.Tabs[idx-1].ID)
		a.syncPaneSizes()
		a.loop.markFrameDirty()
		return map[string]any{"ok": true}, nil
	}
	lower := strings.ToLower(ref)
	for i := range sp.Tabs {
		if sp.Tabs[i].ID == ref || strings.EqualFold(sp.Tabs[i].Name, ref) || strings.HasPrefix(strings.ToLower(sp.Tabs[i].Name), lower) {
			a.session.SelectTab(m, sp.ID, sp.Tabs[i].ID)
			a.syncPaneSizes()
			a.loop.markFrameDirty()
			return map[string]any{"ok": true}, nil
		}
	}
	return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("tab %q not found", ref)}
}

func (o controlOps) focusByName(name string) (any, error) {
	lower := strings.ToLower(name)
	terms := o.app.session.Terminals()
	for i := range terms {
		if terms[i].IsLive() && strings.EqualFold(terms[i].DisplayName(), name) {
			o.app.focusOrMountTerminal(terms[i].Address)
			return map[string]any{"ok": true}, nil
		}
	}
	for i := range terms {
		if terms[i].IsLive() && strings.HasPrefix(strings.ToLower(terms[i].DisplayName()), lower) {
			o.app.focusOrMountTerminal(terms[i].Address)
			return map[string]any{"ok": true}, nil
		}
	}
	return nil, &ship.Error{Kind: ship.ErrNotFound, Op: opTuiDo, Message: fmt.Sprintf("terminal named %q not found", name)}
}

func (o controlOps) resolveSpaceRef(ref string) (machine, spaceID string) {
	m, s, _ := o.resolveSpaceRefChecked(ref, false)
	return m, s
}

func (o controlOps) resolveSpaceRefChecked(ref string, rejectAmbiguous bool) (machine, spaceID string, err error) {
	if ref == "" {
		return "", "", nil
	}
	if m, id := o.findSpaceByID(ref); id != "" {
		return m, id, nil
	}
	if m, id, hits := o.findSpaceByName(ref); hits > 0 {
		if hits > 1 && rejectAmbiguous {
			return "", "", &ship.Error{
				Kind:    ship.ErrInvalid,
				Op:      opTuiDo,
				Message: fmt.Sprintf("ambiguous space name %q (%d matches)", ref, hits),
				Hint:    "specify the space ID instead",
			}
		}
		return m, id, nil
	}
	m, id := o.findSpaceByIndex(ref)
	return m, id, nil
}

func (o controlOps) findSpaceByID(ref string) (machine, spaceID string) {
	for _, mach := range o.allMachines() {
		md, ok := o.app.session.Doc(mach)
		if !ok {
			continue
		}
		for i := range md.Doc.Spaces {
			if md.Doc.Spaces[i].ID == ref {
				return mach, md.Doc.Spaces[i].ID
			}
		}
	}
	return "", ""
}

func (o controlOps) findSpaceByName(ref string) (machine, spaceID string, hits int) {
	for _, mach := range o.allMachines() {
		md, ok := o.app.session.Doc(mach)
		if !ok {
			continue
		}
		for i := range md.Doc.Spaces {
			if strings.EqualFold(md.Doc.Spaces[i].Name, ref) {
				if hits == 0 {
					machine, spaceID = mach, md.Doc.Spaces[i].ID
				}
				hits++
			}
		}
	}
	return machine, spaceID, hits
}

func (o controlOps) findSpaceByIndex(ref string) (machine, spaceID string) {
	wantIdx, isNum := strconv.Atoi(ref)
	if isNum != nil || wantIdx < 1 {
		return "", ""
	}
	idx := 0
	for _, mach := range o.allMachines() {
		md, ok := o.app.session.Doc(mach)
		if !ok {
			continue
		}
		for i := range md.Doc.Spaces {
			idx++
			if idx == wantIdx {
				return mach, md.Doc.Spaces[i].ID
			}
		}
	}
	return "", ""
}

func (o controlOps) resolvePaneRef(ref string) (machine, spaceID, tabID, nodeID string) {
	if ref == "" {
		return "", "", "", ""
	}
	if rm, rsp, rtb, rnd := o.findMountedTerminal(ref); rnd != "" {
		return rm, rsp, rtb, rnd
	}
	for _, mach := range o.allMachines() {
		md, ok := o.app.session.Doc(mach)
		if !ok {
			continue
		}
		for si := range md.Doc.Spaces {
			sp := &md.Doc.Spaces[si]
			for ti := range sp.Tabs {
				tb := &sp.Tabs[ti]
				if tb.Root != nil && tb.Root.FindByID(ref) != nil {
					return mach, sp.ID, tb.ID, ref
				}
			}
		}
	}
	return "", "", "", ""
}

func parseStrictSize(args map[string]any, key string) (float64, error) {
	if args == nil {
		return 0, nil
	}
	raw, ok := args[key]
	if !ok || raw == nil {
		return 0, nil
	}
	var sz float64
	switch v := raw.(type) {
	case float64:
		sz = v
	case int:
		sz = float64(v)
	case int64:
		sz = float64(v)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, &ship.Error{Kind: ship.ErrInvalid, Op: opTuiDo, Message: fmt.Sprintf("invalid %s %q (want float in [0.2, 0.95])", key, v)}
		}
		sz = parsed
	default:
		return 0, &ship.Error{Kind: ship.ErrInvalid, Op: opTuiDo, Message: fmt.Sprintf("invalid %s value %v (want float in [0.2, 0.95])", key, raw)}
	}
	if math.IsNaN(sz) || math.IsInf(sz, 0) || sz < minSplitSize || sz > maxSplitSize {
		return 0, &ship.Error{Kind: ship.ErrInvalid, Op: opTuiDo, Message: fmt.Sprintf("invalid %s %v (want float in [0.2, 0.95])", key, sz)}
	}
	return sz, nil
}

func argBool(args map[string]any, key string, def bool) bool {
	if args == nil {
		return def
	}
	switch v := args[key].(type) {
	case bool:
		return v
	case string:
		if v == "true" {
			return true
		}
		if v == "false" {
			return false
		}
	}
	return def
}

func argStringSlice(args map[string]any, key string) []string {
	if args == nil {
		return nil
	}
	switch v := args[key].(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
