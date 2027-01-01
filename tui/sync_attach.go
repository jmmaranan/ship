package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmmaranan/ship"
)

func (s *coreSync) handleTerminalFinished(addr string) {
	a := s.app
	term, ok := a.session.Terminal(addr)
	if !ok || !shouldAutoCloseFinished(&term) {
		return
	}
	machine, localID := ship.SplitAddr(addr)
	var nodeIDs []string
	if md, exists := a.session.Doc(machine); exists {
		for i := range md.Doc.Spaces {
			for j := range md.Doc.Spaces[i].Tabs {
				collectMatchingLeafIDs(md.Doc.Spaces[i].Tabs[j].Root, localID, addr, &nodeIDs)
			}
		}
	}
	// R1(a): never touch or remove unmounted terminals owned by other agents.
	if len(nodeIDs) == 0 {
		return
	}
	s.dropPendingSpawn(addr)
	for _, nodeID := range nodeIDs {
		_, _ = a.session.CloseNode(machine, nodeID)
	}
	if rt, exists := a.runtimes[addr]; exists {
		rt.close()
		delete(a.runtimes, addr)
	}
	s.pruneEmptySpacesAndMaybeQuit()
	s.reconcileAttachments()
	syncLayoutAndModes(a)
	a.syncTimers()
	a.loop.markFrameDirty()
	// R1(b): only remove records for mounted interactive shells.
	if !isInteractiveShell(&term) {
		return
	}
	client := s.client
	a.loop.spawnBG(func(ctx context.Context) {
		_ = client.RemoveTerminal(ctx, addr)
	})
}

// syncLayoutAndModes resizes surviving panes to their solved tile rects and
// syncs outer mouse/keyboard modes to the focused pane. resizeIfNeeded guards
// unfocused viewers that have yielded size ownership to another peer.
func syncLayoutAndModes(a *App) {
	a.syncPaneSizesMode(true)
	a.comp.updateMouseMode()
	a.comp.updateKeyboardMode()
}

func activeTileLayoutKey(a *App) string {
	paneArea := a.currentBentoLayout().panes
	tiles, _ := a.session.SolveActiveTabSeam(toShipRect(paneArea))
	var sb strings.Builder
	for _, tp := range tiles {
		fmt.Fprintf(&sb, "%s@%d,%d,%d,%d;", tp.TerminalAddr, tp.Rect.X, tp.Rect.Y, tp.Rect.W, tp.Rect.H)
	}
	return sb.String()
}

func collectMatchingLeafIDs(n *ship.Node, localID, addr string, out *[]string) {
	if n == nil {
		return
	}
	if n.Type == ship.NodeBlock && n.Content != nil {
		if n.Content.Terminal == localID || n.Content.Terminal == addr {
			*out = append(*out, n.ID)
		}
		return
	}
	for _, c := range n.Children {
		collectMatchingLeafIDs(c, localID, addr, out)
	}
}

func shouldAutoCloseFinished(t *ship.Terminal) bool {
	if t == nil || t.Reason == nil {
		return false
	}
	if t.Keep {
		return *t.Reason == "exited" && t.Signal == nil && !t.IsLost() && isInteractiveShell(t)
	}
	switch *t.Reason {
	case "killed", "signaled", "closed":
		return true
	case "exited":
		return (t.ExitCode != nil && *t.ExitCode == 0) || isInteractiveShell(t)
	default:
		return false
	}
}

func isInteractiveShell(t *ship.Terminal) bool {
	if t == nil || t.Template != nil {
		return false
	}
	if len(t.Argv) == 0 {
		return true
	}
	base := strings.TrimPrefix(filepath.Base(t.Argv[0]), "-")
	switch base {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "csh", "tcsh", "nu", "nushell", "elvish", "xonsh", "pwsh":
	default:
		return false
	}
	for _, arg := range t.Argv[1:] {
		switch arg {
		case "-l", "-i", "-il", "-li", "--login":
		default:
			return false
		}
	}
	return true
}

func (s *coreSync) scheduleReattach(rt *paneRuntime) {
	if rt == nil || rt.isRefused() || rt.isAttachingOrAttached() {
		return
	}
	t, ok := s.app.session.Terminal(rt.addr)
	if !ok || !t.IsLive() || t.IsLost() {
		return
	}
	if _, mounted := s.mountedLiveAddrs()[rt.addr]; !mounted {
		return
	}
	rt.mu.Lock()
	delay := rt.reattachBackoff
	if delay <= 0 {
		delay = reattachMinDelay
	} else {
		delay = min(delay*2, reattachMaxDelay)
	}
	rt.reattachBackoff = delay
	rt.reattachAt = time.Now().Add(delay)
	rt.mu.Unlock()
	s.app.timers.armReattach(delay)
}

func (s *coreSync) retryDroppedStreams() {
	now := time.Now()
	live := s.mountedLiveAddrs()
	nextDelay := time.Duration(0)
	for addr, rt := range s.app.runtimes {
		if !live[addr] || rt.isRefused() || rt.isAttachingOrAttached() {
			continue
		}
		rt.mu.Lock()
		at := rt.reattachAt
		rt.mu.Unlock()
		if at.IsZero() {
			continue
		}
		if at.After(now) {
			if rem := at.Sub(now); nextDelay == 0 || rem < nextDelay {
				nextDelay = rem
			}
			continue
		}
		rt.mu.Lock()
		rt.reattachAt = time.Time{}
		rt.mu.Unlock()
		s.app.attachTerminal(addr, true)
	}
	if nextDelay > 0 {
		s.app.timers.armReattach(nextDelay)
	}
}

func (s *coreSync) reconcileAttachments() {
	a := s.app
	mountedAll, mountedLive := s.mountedAddrSets()
	for addr, rt := range a.runtimes {
		if !mountedAll[addr] {
			rt.close()
			delete(a.runtimes, addr)
			continue
		}
		if !mountedLive[addr] {
			// M5: keep PaneVT scrollback visible for finished/lost mounted panes.
			rt.detachStream()
		}
	}
	now := time.Now()
	for addr := range mountedLive {
		rt, ok := a.runtimes[addr]
		if ok && (rt.isAttachingOrAttached() || rt.isRefused() || rt.inReattachCooldown(now)) {
			continue
		}
		a.attachTerminal(addr, false)
	}
}

func (s *coreSync) mountedLiveAddrs() map[string]bool {
	_, live := s.mountedAddrSets()
	return live
}

func (s *coreSync) mountedAddrSets() (all, live map[string]bool) {
	all = make(map[string]bool)
	live = make(map[string]bool)
	sess := s.app.session
	peers := sess.Machines()
	machines := make([]string, 1, 1+len(peers))
	for i := range peers {
		machines = append(machines, peers[i].Name)
	}
	for _, m := range machines {
		md, ok := sess.Doc(m)
		if !ok {
			continue
		}
		for i := range md.Doc.Spaces {
			for j := range md.Doc.Spaces[i].Tabs {
				collectMountedLeaves(md.Doc.Spaces[i].Tabs[j].Root, m, sess, all, live)
			}
		}
	}
	return all, live
}

func collectMountedLeaves(n *ship.Node, machine string, s *ship.Session, all, live map[string]bool) {
	if n == nil {
		return
	}
	if n.Type == ship.NodeBlock && n.Content != nil && n.Content.Terminal != "" {
		addr := ship.QualifyAddr(n.Content.Terminal, machine)
		all[addr] = true
		if t, ok := s.Terminal(addr); ok && t.IsLive() && !t.IsLost() {
			live[addr] = true
		}
		return
	}
	for _, c := range n.Children {
		collectMountedLeaves(c, machine, s, all, live)
	}
}
