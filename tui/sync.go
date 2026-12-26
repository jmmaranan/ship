package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmmaranan/ship"
)

const maxDocConflictRetries = 3

func (a *App) startBootstrap() {
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		es, err := client.Subscribe(ctx)
		if err != nil {
			a.post(func() { //nolint:contextcheck // disconnect handler runs on single-writer loop using App's bgCtx
				a.handleCoreDisconnect(err)
			})
			return
		}
		initSeq := es.InitialSeq()
		initTerms := es.InitialTerminals()
		a.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			a.reconnecting = false
			a.evStream = es
			a.session.ApplyInitial(initSeq, initTerms)
			a.fetchMachines()
			a.fetchDoc("")
			a.reconcileAttachments()
			a.markFrameDirty()
		})
		a.pumpEventStream(ctx, es)
	})
}

func (a *App) pumpEventStream(ctx context.Context, es ship.EventStream) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-es.Events():
			if !ok {
				<-es.Done()
				discErr := es.Err()
				if ctx.Err() == nil {
					a.post(func() { //nolint:contextcheck // disconnect handler runs on single-writer loop using App's bgCtx
						if a.evStream == es {
							a.evStream = nil
							a.handleCoreDisconnect(discErr)
						}
					})
				}
				return
			}
			evCopy := ev
			a.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
				a.applyCoreEvent(&evCopy)
			})
		}
	}
}

func (a *App) handleCoreDisconnect(err error) {
	for _, rt := range a.runtimes {
		rt.detachStream()
	}
	if a.opts.Reconnect == nil {
		a.requestQuit(err)
		return
	}
	if a.reconnecting {
		return
	}
	a.reconnecting = true
	a.showToastNow("herdr-core disconnected; reconnecting…", true)
	a.spawnBG(func(ctx context.Context) {
		a.runReconnectLoop(ctx)
	})
}

func (a *App) runReconnectLoop(ctx context.Context) {
	delay := reconnectMinDelay
	for ctx.Err() == nil {
		newClient, rErr := a.opts.Reconnect(ctx)
		if rErr == nil && newClient != nil {
			a.finishReconnect(newClient) //nolint:contextcheck // re-bootstrap runs on single-writer loop using App's bgCtx
			return
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			stopTimer(timer)
			return
		case <-timer.C:
		}
		delay = min(delay*2, reconnectMaxDelay)
	}
}

func (a *App) finishReconnect(newClient ship.CoreClient) {
	a.post(func() {
		old := a.client
		a.client = newClient
		a.reconnecting = false
		if old != nil && old != newClient {
			go func() { _ = old.Close() }()
		}
		// X2: clear dead-connection backoff state so reconnect recovery runs immediately.
		clear(a.docGetRetryAt)
		clear(a.docGetBackoff)
		clear(a.docGetToasted)
		clear(a.docSaveRetryAt)
		clear(a.docSaveBackoff)
		clear(a.docSaveToasted)
		for _, rt := range a.runtimes {
			rt.resetReattachBackoff()
		}
		a.showToastNow("Reconnected to herdr-core", false)
		a.startBootstrap()
	})
}

func (a *App) applyCoreEvent(ev *ship.Event) {
	notices, err := a.session.ApplyEvent(ev)
	if err != nil {
		a.showToastNow(fmt.Sprintf("Event error: %v", err), true)
		return
	}
	a.maybeFetchLatePeer(ev)
	for _, n := range notices {
		if n.Version > a.maxSeenDocVersion[n.Machine] {
			a.maxSeenDocVersion[n.Machine] = n.Version
			a.docFollowupTries[n.Machine] = 0
		}
		if n.Name == "" || n.Name == a.session.DocName() {
			a.fetchDoc(n.Machine)
		}
	}
	if ev.Method == "event" {
		a.handleCoreTerminalEvent(ev)
	}
	a.reconcileAttachments()
	a.syncTimers()
	a.markFrameDirty()
}

func (a *App) maybeFetchLatePeer(ev *ship.Event) {
	peer := ev.Machine
	if peer == "" && ev.Terminal != "" {
		peer, _ = ship.SplitAddr(ev.Terminal)
	}
	if peer == "" {
		return
	}
	if md, ok := a.session.Doc(peer); !ok || !md.Loaded {
		a.fetchMachines()
		a.fetchDoc(peer)
	}
}

func (a *App) handleCoreTerminalEvent(ev *ship.Event) {
	switch ev.Type {
	case "size":
		var sz struct {
			Cols uint16 `json:"cols"`
			Rows uint16 `json:"rows"`
		}
		if json.Unmarshal(ev.Data, &sz) == nil && sz.Cols > 0 && sz.Rows > 0 {
			if rt, ok := a.runtimes[ev.Terminal]; ok {
				rt.syncRemoteSize(sz.Cols, sz.Rows)
			}
		}
	case "finished":
		a.handleTerminalFinished(ev.Terminal)
	case "removed":
		if m, _ := ship.SplitAddr(ev.Terminal); m != "" {
			a.fetchMachines()
		}
		if rt, ok := a.runtimes[ev.Terminal]; ok {
			rt.close()
			delete(a.runtimes, ev.Terminal)
		}
		a.pruneEmptySpacesAndMaybeQuit()
	case "restarted":
		if rt, ok := a.runtimes[ev.Terminal]; ok {
			rt.close()
			delete(a.runtimes, ev.Terminal)
			a.attachTerminal(ev.Terminal, true)
		}
	}
}

func (a *App) fetchMachines() {
	if a.machineRefreshRun {
		return
	}
	a.machineRefreshRun = true
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		machines, err := client.ListMachines(ctx)
		a.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			a.machineRefreshRun = false
			if err != nil {
				return
			}
			a.reconcilePeerVersions(machines)
			a.session.ApplyMachines(machines)
			for i := range machines {
				if machines[i].State == "connected" {
					if md, ok := a.session.Doc(machines[i].Name); !ok || !md.Loaded {
						a.fetchDoc(machines[i].Name)
					}
				}
			}
			a.reconcileAttachments()
			a.syncTimers()
			a.markFrameDirty()
		})
	})
}

func (a *App) reconcilePeerVersions(machines []ship.Machine) {
	present := make(map[string]string, len(machines))
	for i := range machines {
		m := &machines[i]
		present[m.Name] = m.ID
		if prevID, ok := a.knownMachineIDs[m.Name]; ok && prevID != m.ID {
			a.maxSeenDocVersion[m.Name] = 0
			a.docFollowupTries[m.Name] = 0
		}
	}
	for name := range a.knownMachineIDs {
		if _, ok := present[name]; !ok {
			delete(a.maxSeenDocVersion, name)
			delete(a.docFollowupTries, name)
		}
	}
	a.knownMachineIDs = present
}

func (a *App) fetchDoc(machine string) {
	if a.docGetInFlight[machine] {
		return
	}
	if retryAt, ok := a.docGetRetryAt[machine]; ok && retryAt.After(time.Now()) {
		return
	}
	a.docGetInFlight[machine] = true
	docName := a.session.DocName()
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		snap, err := client.DocGet(ctx, docName, machine)
		a.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			a.docGetInFlight[machine] = false
			if err != nil {
				a.handleDocGetFailure(machine, err)
				return
			}
			delete(a.docGetBackoff, machine)
			delete(a.docGetRetryAt, machine)
			delete(a.docGetToasted, machine)
			a.applyFetchedDoc(machine, snap)
		})
	})
}

func (a *App) handleDocGetFailure(machine string, err error) {
	delay := a.docGetBackoff[machine]
	if delay <= 0 {
		delay = docBackoffMinDelay
	} else {
		delay = min(delay*2, docBackoffMaxDelay)
	}
	a.docGetBackoff[machine] = delay
	a.docGetRetryAt[machine] = time.Now().Add(delay)
	if !a.docGetToasted[machine] {
		a.docGetToasted[machine] = true
		a.showToastNow(fmt.Sprintf("DocGet %q failed: %v (retrying)", machine, err), true)
	}
	a.armDocGetTimer(delay)
}

func (a *App) retryFailedDocGets() {
	now := time.Now()
	nextDelay := time.Duration(0)
	for machine, retryAt := range a.docGetRetryAt {
		if retryAt.After(now) {
			if rem := retryAt.Sub(now); nextDelay == 0 || rem < nextDelay {
				nextDelay = rem
			}
			continue
		}
		delete(a.docGetRetryAt, machine)
		a.fetchDoc(machine)
	}
	if nextDelay > 0 {
		a.armDocGetTimer(nextDelay)
	}
}

func (a *App) applyFetchedDoc(machine string, snap ship.DocSnapshot) {
	if _, err := a.session.ApplyRemoteDoc(machine, snap); err != nil {
		a.showToastNow(fmt.Sprintf("Doc apply error: %v", err), true)
		return
	}
	if snap.Version < a.maxSeenDocVersion[machine] {
		if a.docFollowupTries[machine] < maxDocFollowupTries {
			a.docFollowupTries[machine]++
			a.fetchDoc(machine)
		}
	} else {
		a.docFollowupTries[machine] = 0
	}
	if machine == "" {
		a.localDocLoaded = true
		a.maybeAutoSpawnInitial()
	}
	if a.totalSpacesCount() > 0 {
		a.hadSpaces = true
	}
	a.reconcileAttachments()
	a.syncTimers()
	a.markFrameDirty()
}

func (a *App) maybeAutoSpawnInitial() {
	if a.opts.NoAutoSpawn || a.autoSpawned {
		return
	}
	md, ok := a.session.Doc("")
	if !ok || !md.Loaded || len(md.Doc.Spaces) > 0 {
		return
	}
	a.autoSpawned = true
	cwd := defaultWorkingDir()
	spaceName := filepath.Base(cwd)
	if spaceName == "" || spaceName == "." || spaceName == "/" {
		spaceName = "main"
	}
	a.spawnTerminalForAction(&spawnTarget{
		machine:   "",
		spaceID:   a.session.ReserveID("", "sp"),
		tabID:     a.session.ReserveID("", "tb"),
		cwd:       cwd,
		kind:      spawnNewSpace,
		spaceName: spaceName,
		tabName:   "1",
	})
}

func (a *App) flushDirtyDocs() {
	now := time.Now()
	for _, machine := range a.session.DirtyMachines() {
		if retryAt, ok := a.docSaveRetryAt[machine]; ok && retryAt.After(now) {
			a.armDocSaveTimer(retryAt.Sub(now))
			continue
		}
		doc, ver, saveGen, ok := a.session.SnapshotForSave(machine)
		if !ok {
			continue
		}
		a.saveDocAsync(machine, doc, ver, saveGen)
	}
}

func (a *App) waitInFlightDocSavesAndFlush() {
	deadline := time.Now().Add(shutdownFlushBudget)
	for a.docSaveInFlight > 0 {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		timer := time.NewTimer(rem)
		select {
		case <-a.postWake:
			stopTimer(timer)
			a.drainPosts()
		case <-timer.C:
		}
	}
	rem := time.Until(deadline)
	if rem <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), rem)
	defer cancel()
	for _, machine := range a.session.DirtyMachines() {
		doc, ver, saveGen, ok := a.session.SnapshotForSave(machine)
		if !ok {
			continue
		}
		newVer, err := a.client.DocSet(ctx, a.session.DocName(), machine, doc, ver)
		if err == nil {
			a.session.MarkSaved(machine, saveGen, newVer)
		} else {
			a.session.AbortSave(machine, saveGen)
		}
	}
}

func (a *App) saveDocAsync(machine string, doc ship.LayoutDoc, ver, saveGen uint64) {
	docName := a.session.DocName()
	client := a.client
	a.docSaveInFlight++
	a.spawnBG(func(ctx context.Context) {
		newVer, err := client.DocSet(ctx, docName, machine, doc, ver)
		a.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			a.docSaveInFlight--
			if err == nil {
				a.docConflictTries[machine] = 0
				delete(a.docSaveBackoff, machine)
				delete(a.docSaveRetryAt, machine)
				delete(a.docSaveToasted, machine)
				if notice := a.session.MarkSaved(machine, saveGen, newVer); notice != nil {
					if notice.Version > a.maxSeenDocVersion[machine] {
						a.maxSeenDocVersion[machine] = notice.Version
					}
					a.fetchDoc(machine)
				}
				a.syncTimers()
				return
			}
			if ship.IsErrorKind(err, ship.ErrConflict) {
				a.handleDocConflict(machine, saveGen)
				return
			}
			a.handleDocSaveFailure(machine, saveGen, err)
		})
	})
}

func (a *App) handleDocSaveFailure(machine string, saveGen uint64, err error) {
	a.session.AbortSave(machine, saveGen)
	delay := a.docSaveBackoff[machine]
	if delay <= 0 {
		delay = docBackoffMinDelay
	} else {
		delay = min(delay*2, docBackoffMaxDelay)
	}
	a.docSaveBackoff[machine] = delay
	a.docSaveRetryAt[machine] = time.Now().Add(delay)
	if !a.docSaveToasted[machine] {
		a.docSaveToasted[machine] = true
		a.showToastNow(fmt.Sprintf("Doc save failed: %v (retrying)", err), true)
	}
	a.armDocSaveTimer(delay)
}

func (a *App) handleDocConflict(machine string, saveGen uint64) {
	tries := a.docConflictTries[machine] + 1
	a.docConflictTries[machine] = tries
	if tries > maxDocConflictRetries {
		a.session.AbortSave(machine, saveGen)
		a.docConflictTries[machine] = 0
		a.showToastNow("Layout sync conflict persisted after 3 retries", true)
		return
	}
	docName := a.session.DocName()
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		snap, err := client.DocGet(ctx, docName, machine)
		a.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			if err != nil {
				a.session.AbortSave(machine, saveGen)
				a.showToastNow(fmt.Sprintf("Conflict refetch failed: %v", err), true)
				return
			}
			if err := a.session.ForceApplyRemoteDoc(machine, snap); err != nil {
				a.showToastNow(fmt.Sprintf("ForceApplyRemoteDoc failed: %v", err), true)
				return
			}
			a.reconcileAttachments()
			a.syncTimers()
			a.markFrameDirty()
		})
	})
}

func (a *App) dispatchLabelSyncs() {
	client := a.client
	for _, ls := range a.session.PendingLabelSyncs() {
		if a.labelSyncInFlight[ls.Terminal] {
			continue
		}
		sig := labelMapSignature(ls.Labels)
		if a.labelSyncSent[ls.Terminal] == sig {
			continue
		}
		a.labelSyncInFlight[ls.Terminal] = true
		addr := ls.Terminal
		labels := maps.Clone(ls.Labels)
		a.spawnBG(func(ctx context.Context) {
			_, err := client.SetLabels(ctx, addr, labels)
			a.post(func() {
				delete(a.labelSyncInFlight, addr)
				// Record attempted signature on both success and failure to avoid
				// busy-looping until labels or layout change.
				_ = err
				a.labelSyncSent[addr] = sig
			})
		})
	}
}

func labelMapSignature(m map[string]string) string {
	return m[ship.LabelSpace] + "\x00" + m[ship.LabelTab] + "\x00" + m[ship.LabelWhere]
}

func (a *App) maybeAdvanceSeen(addr string) {
	term, ok := a.session.Terminal(addr)
	if !ok || !term.ShouldAdvanceSeen(term.Turn) || a.seenSentTurn[addr] == term.Turn {
		return
	}
	a.seenSentTurn[addr] = term.Turn
	labels := map[string]string{ship.LabelSeen: fmt.Sprintf("%d", term.Turn)}
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		_, _ = client.SetLabels(ctx, addr, labels)
	})
}

func (a *App) handleTerminalFinished(addr string) {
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
	for _, nodeID := range nodeIDs {
		_, _ = a.session.CloseNode(machine, nodeID)
	}
	if rt, exists := a.runtimes[addr]; exists {
		rt.close()
		delete(a.runtimes, addr)
	}
	a.pruneEmptySpacesAndMaybeQuit()
	// R1(b): only remove records for mounted interactive shells.
	if !isInteractiveShell(&term) {
		return
	}
	client := a.client
	a.spawnBG(func(ctx context.Context) {
		_ = client.RemoveTerminal(ctx, addr)
	})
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
	if t == nil || t.Keep || t.Reason == nil {
		return false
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

func (a *App) scheduleReattach(rt *paneRuntime) {
	if rt == nil || rt.isRefused() || rt.isAttachingOrAttached() {
		return
	}
	t, ok := a.session.Terminal(rt.addr)
	if !ok || !t.IsLive() || t.IsLost() {
		return
	}
	if _, mounted := a.mountedLiveAddrs()[rt.addr]; !mounted {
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
	a.armReattachTimer(delay)
}

func (a *App) retryDroppedStreams() {
	now := time.Now()
	live := a.mountedLiveAddrs()
	nextDelay := time.Duration(0)
	for addr, rt := range a.runtimes {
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
		a.attachTerminal(addr, true)
	}
	if nextDelay > 0 {
		a.armReattachTimer(nextDelay)
	}
}

func (a *App) reconcileAttachments() {
	mountedAll, mountedLive := a.mountedAddrSets()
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

func (a *App) mountedLiveAddrs() map[string]bool {
	_, live := a.mountedAddrSets()
	return live
}

func (a *App) mountedAddrSets() (all, live map[string]bool) {
	all = make(map[string]bool)
	live = make(map[string]bool)
	peers := a.session.Machines()
	machines := make([]string, 1, 1+len(peers))
	for i := range peers {
		machines = append(machines, peers[i].Name)
	}
	for _, m := range machines {
		md, ok := a.session.Doc(m)
		if !ok {
			continue
		}
		for i := range md.Doc.Spaces {
			for j := range md.Doc.Spaces[i].Tabs {
				collectMountedLeaves(md.Doc.Spaces[i].Tabs[j].Root, m, a.session, all, live)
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
