package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"time"

	"github.com/jmmaranan/ship"
)

const maxDocConflictRetries = 3

type agentNotifState struct {
	state   string
	turn    uint64
	msg     string
	lastKey string
}

// coreSync owns herdr-core RPC synchronization, event subscription, reconnect
// loops, CAS layout document persistence with backoff, label/seen dedup, and
// terminal lifecycle/attachment reconciliation.
type coreSync struct {
	app                 *App
	client              ship.CoreClient
	evStream            ship.EventStream
	knownMachineIDs     map[string]string
	maxSeenDocVersion   map[string]uint64
	docFollowupTries    map[string]int
	docGetInFlight      map[string]bool
	docGetBackoff       map[string]time.Duration
	docGetRetryAt       map[string]time.Time
	docGetToasted       map[string]bool
	docSaveInFlight     int
	docConflictTries    map[string]int
	docSaveBackoff      map[string]time.Duration
	docSaveRetryAt      map[string]time.Time
	docSaveToasted      map[string]bool
	labelSyncInFlight   map[string]bool
	labelSyncSent       map[string]string
	pendingCloses       map[string]bool
	seenSentTurn        map[string]uint64
	prevAgentState      map[string]agentNotifState
	inFlightSpaceSpawns map[string]int
	pendingSpawns       []pendingSpawn
	hadSpaces           bool
	localDocLoaded      bool
	autoSpawned         bool
	machineRefreshRun   bool
	machineRefreshAgain bool
	reconnecting        bool
	remoteSizeYielded   bool
}

func newCoreSync(app *App, client ship.CoreClient) coreSync {
	return coreSync{
		app:                 app,
		client:              client,
		knownMachineIDs:     make(map[string]string),
		maxSeenDocVersion:   make(map[string]uint64),
		docFollowupTries:    make(map[string]int),
		docGetInFlight:      make(map[string]bool),
		docGetBackoff:       make(map[string]time.Duration),
		docGetRetryAt:       make(map[string]time.Time),
		docGetToasted:       make(map[string]bool),
		docConflictTries:    make(map[string]int),
		docSaveBackoff:      make(map[string]time.Duration),
		docSaveRetryAt:      make(map[string]time.Time),
		docSaveToasted:      make(map[string]bool),
		labelSyncInFlight:   make(map[string]bool),
		labelSyncSent:       make(map[string]string),
		seenSentTurn:        make(map[string]uint64),
		prevAgentState:      make(map[string]agentNotifState),
		inFlightSpaceSpawns: make(map[string]int),
	}
}

func (s *coreSync) closeEventStream() {
	if s.evStream != nil {
		_ = s.evStream.Close()
		s.evStream = nil
	}
}

func (s *coreSync) startBootstrap() {
	a := s.app
	client := s.client
	a.loop.spawnBG(func(ctx context.Context) {
		es, err := client.Subscribe(ctx)
		if err != nil {
			a.loop.post(func() { //nolint:contextcheck // disconnect handler runs on single-writer loop using App's bgCtx
				s.handleCoreDisconnect(err)
			})
			return
		}
		initSeq := es.InitialSeq()
		initTerms := es.InitialTerminals()
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			s.reconnecting = false
			s.evStream = es
			a.session.ApplyInitial(initSeq, initTerms)
			s.seedAgentNotifState()
			s.fetchMachines()
			s.fetchDoc("")
			s.reconcileAttachments()
			a.loop.markFrameDirty()
		})
		s.pumpEventStream(ctx, es)
	})
}

func (s *coreSync) pumpEventStream(ctx context.Context, es ship.EventStream) {
	a := s.app
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-es.Events():
			if !ok {
				<-es.Done()
				discErr := es.Err()
				if ctx.Err() == nil {
					a.loop.post(func() { //nolint:contextcheck // disconnect handler runs on single-writer loop using App's bgCtx
						if s.evStream == es {
							s.evStream = nil
							s.handleCoreDisconnect(discErr)
						}
					})
				}
				return
			}
			evCopy := ev
			a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
				s.applyCoreEvent(&evCopy)
			})
		}
	}
}

func (s *coreSync) handleCoreDisconnect(err error) {
	a := s.app
	for _, rt := range a.runtimes {
		rt.detachStream()
	}
	if a.opts.Reconnect == nil {
		a.loop.requestQuit(err)
		return
	}
	if s.reconnecting {
		return
	}
	s.reconnecting = true
	a.activity.recordErrorAndToast("core.disconnect", "herdr-core disconnected; reconnecting…", err, "", a.showToastNow)
	a.loop.spawnBG(func(ctx context.Context) {
		s.runReconnectLoop(ctx)
	})
}

func (s *coreSync) runReconnectLoop(ctx context.Context) {
	delay := reconnectMinDelay
	for ctx.Err() == nil {
		newClient, rErr := s.app.opts.Reconnect(ctx)
		if rErr == nil && newClient != nil {
			s.finishReconnect(newClient) //nolint:contextcheck // re-bootstrap runs on single-writer loop using App's bgCtx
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

func (s *coreSync) finishReconnect(newClient ship.CoreClient) {
	a := s.app
	a.loop.post(func() {
		old := s.client
		s.client = newClient
		s.reconnecting = false
		if old != nil && old != newClient {
			go func() { _ = old.Close() }()
		}
		// X2: clear dead-connection backoff state so reconnect recovery runs immediately.
		clear(s.docGetRetryAt)
		clear(s.docGetBackoff)
		clear(s.docGetToasted)
		clear(s.docSaveRetryAt)
		clear(s.docSaveBackoff)
		clear(s.docSaveToasted)
		for _, rt := range a.runtimes {
			rt.resetReattachBackoff()
		}
		a.showToastNow("Reconnected to herdr-core", false)
		s.startBootstrap()
	})
}

func (s *coreSync) applyCoreEvent(ev *ship.Event) {
	a := s.app
	checkLayout := ev.Method == "missed" || (ev.Method == eventMethodEvent && (ev.Type == eventTypeRemoved || ev.Type == "created" || ev.Type == eventTypeLabels))
	var beforeLayout string
	if checkLayout {
		beforeLayout = activeTileLayoutKey(a)
	}
	notices, err := a.session.ApplyEvent(ev)
	if err != nil {
		a.activity.recordErrorAndToast("event", fmt.Sprintf("Event error: %v", err), err, ev.Terminal, a.showToastNow)
		return
	}
	s.maybeFetchLatePeer(ev)
	for _, n := range notices {
		if n.Version > s.maxSeenDocVersion[n.Machine] {
			s.maxSeenDocVersion[n.Machine] = n.Version
			s.docFollowupTries[n.Machine] = 0
		}
		if n.Name == "" || n.Name == a.session.DocName() {
			s.fetchDoc(n.Machine)
		}
	}
	switch ev.Method {
	case eventMethodEvent:
		s.dispatchCoreTerminalEvent(ev)
	case "missed":
		s.checkAllAgentTransitions()
	}
	s.reconcileAttachments()
	if checkLayout && activeTileLayoutKey(a) != beforeLayout {
		syncLayoutAndModes(a)
	}
	a.syncTimers()
	a.loop.markFrameDirty()
}

func (s *coreSync) dispatchCoreTerminalEvent(ev *ship.Event) {
	s.handleCoreTerminalEvent(ev)
	if ev.Terminal != "" && ev.Type != eventTypeRemoved {
		s.checkAgentTransition(ev.Terminal)
	}
}

func (s *coreSync) maybeFetchLatePeer(ev *ship.Event) {
	if ev.Type == eventTypeRemoved {
		return
	}
	peer := ev.Machine
	if peer == "" && ev.Terminal != "" {
		peer, _ = ship.SplitAddr(ev.Terminal)
	}
	if peer == "" {
		return
	}
	if md, ok := s.app.session.Doc(peer); !ok || !md.Loaded {
		s.fetchMachines()
		s.fetchDoc(peer)
	}
}

func (s *coreSync) handleCoreTerminalEvent(ev *ship.Event) {
	a := s.app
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
		s.handleTerminalFinished(ev.Terminal)
	case eventTypeRemoved:
		delete(s.prevAgentState, ev.Terminal)
		s.dropPendingSpawn(ev.Terminal)
		if m, _ := ship.SplitAddr(ev.Terminal); m != "" {
			s.fetchMachines()
		}
		if rt, ok := a.runtimes[ev.Terminal]; ok {
			rt.close()
			delete(a.runtimes, ev.Terminal)
		}
		s.pruneEmptySpacesAndMaybeQuit()
	case "restarted":
		if rt, ok := a.runtimes[ev.Terminal]; ok {
			rt.close()
			delete(a.runtimes, ev.Terminal)
			a.attachTerminal(ev.Terminal, true)
		}
	}
}

func (s *coreSync) fetchMachines() {
	if s.machineRefreshRun {
		s.machineRefreshAgain = true
		return
	}
	s.machineRefreshRun = true
	a := s.app
	client := s.client
	a.loop.spawnBG(func(ctx context.Context) {
		machines, err := client.ListMachines(ctx)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			s.finishFetchMachines(machines, err)
		})
	})
}

func (s *coreSync) finishFetchMachines(machines []ship.Machine, err error) {
	s.machineRefreshRun = false
	if s.machineRefreshAgain {
		s.machineRefreshAgain = false
		s.fetchMachines()
		return
	}
	if err != nil {
		return
	}
	a := s.app
	s.reconcilePeerVersions(machines)
	a.session.ApplyMachines(machines)
	if a.stateStore.handleMachinesLoaded(a.session, machines) {
		syncLayoutAndModes(a)
	}
	for i := range machines {
		if machines[i].State == machineStateConn {
			if md, ok := a.session.Doc(machines[i].Name); !ok || !md.Loaded {
				s.fetchDoc(machines[i].Name)
			}
		}
	}
	s.reconcileAttachments()
	a.syncTimers()
	a.loop.markFrameDirty()
}

func (s *coreSync) reconcilePeerVersions(machines []ship.Machine) {
	present := make(map[string]string, len(machines))
	for i := range machines {
		m := &machines[i]
		present[m.Name] = m.ID
		if prevID, ok := s.knownMachineIDs[m.Name]; ok && prevID != m.ID {
			s.maxSeenDocVersion[m.Name] = 0
			s.docFollowupTries[m.Name] = 0
		}
	}
	for name := range s.knownMachineIDs {
		if _, ok := present[name]; !ok {
			delete(s.maxSeenDocVersion, name)
			delete(s.docFollowupTries, name)
		}
	}
	s.knownMachineIDs = present
}

func (s *coreSync) fetchDoc(machine string) {
	if s.docGetInFlight[machine] {
		return
	}
	if retryAt, ok := s.docGetRetryAt[machine]; ok && retryAt.After(time.Now()) {
		return
	}
	s.docGetInFlight[machine] = true
	a := s.app
	docName := a.session.DocName()
	client := s.client
	a.loop.spawnBG(func(ctx context.Context) {
		snap, err := client.DocGet(ctx, docName, machine)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			s.docGetInFlight[machine] = false
			if err != nil {
				s.handleDocGetFailure(machine, err)
				return
			}
			delete(s.docGetBackoff, machine)
			delete(s.docGetRetryAt, machine)
			delete(s.docGetToasted, machine)
			s.applyFetchedDoc(machine, snap)
		})
	})
}

func (s *coreSync) clearMachineDocState(machine string) {
	delete(s.docGetBackoff, machine)
	delete(s.docGetRetryAt, machine)
	delete(s.docGetToasted, machine)
	delete(s.docSaveBackoff, machine)
	delete(s.docSaveRetryAt, machine)
	delete(s.docSaveToasted, machine)
	delete(s.docFollowupTries, machine)
	delete(s.docConflictTries, machine)
}

func (s *coreSync) handleDocGetFailure(machine string, err error) {
	if ship.IsErrorKind(err, ship.ErrMachineUnknown) {
		s.clearMachineDocState(machine)
		return
	}
	delay := s.docGetBackoff[machine]
	if delay <= 0 {
		delay = docBackoffMinDelay
	} else {
		delay = min(delay*2, docBackoffMaxDelay)
	}
	s.docGetBackoff[machine] = delay
	s.docGetRetryAt[machine] = time.Now().Add(delay)
	if !s.docGetToasted[machine] {
		s.docGetToasted[machine] = true
		s.app.activity.recordErrorAndToast("doc.get", fmt.Sprintf("DocGet %q failed: %v (retrying)", machine, err), err, "", s.app.showToastNow)
	}
	s.app.timers.armDocGet(delay)
}

func (s *coreSync) retryFailedDocGets() {
	now := time.Now()
	nextDelay := time.Duration(0)
	for machine, retryAt := range s.docGetRetryAt {
		if retryAt.After(now) {
			if rem := retryAt.Sub(now); nextDelay == 0 || rem < nextDelay {
				nextDelay = rem
			}
			continue
		}
		delete(s.docGetRetryAt, machine)
		s.fetchDoc(machine)
	}
	if nextDelay > 0 {
		s.app.timers.armDocGet(nextDelay)
	}
}

func (s *coreSync) applyFetchedDoc(machine string, snap ship.DocSnapshot) {
	a := s.app
	beforeLayout := activeTileLayoutKey(a)
	focused := a.session.ActiveTerminalAddr()
	applied, err := a.session.ApplyRemoteDoc(machine, snap)
	if err != nil {
		a.activity.recordErrorAndToast("doc.apply", fmt.Sprintf("Doc apply error: %v", err), err, "", a.showToastNow)
		return
	}
	if applied {
		reapplyPendingLayout(s, machine, focused)
	}
	if _, done := a.stateStore.tryRestore(a.session, machine); done {
		applied = true
	}
	if snap.Version < s.maxSeenDocVersion[machine] {
		if s.docFollowupTries[machine] < maxDocFollowupTries {
			s.docFollowupTries[machine]++
			s.fetchDoc(machine)
		}
	} else {
		s.docFollowupTries[machine] = 0
	}
	if machine == "" {
		s.localDocLoaded = true
		s.maybeAutoSpawnInitial()
	}
	if s.totalSpacesCount() > 0 {
		s.hadSpaces = true
	}
	s.reconcileAttachments()
	if applied && activeTileLayoutKey(a) != beforeLayout {
		syncLayoutAndModes(a)
	}
	a.syncTimers()
	a.loop.markFrameDirty()
}

// reapplyPendingLayout puts unsaved closes and spawns back onto a newer layout.
func reapplyPendingLayout(s *coreSync, machine, focused string) {
	reappliedClose := s.reapplyPendingCloses(machine)
	reappliedSpawn := s.reapplyPendingSpawns(machine)
	if !reappliedClose && !reappliedSpawn {
		return
	}
	if focused != "" {
		s.app.session.FocusTerminal(focused)
	}
	s.pruneEmptySpacesAndMaybeQuit()
	s.flushDirtyDocs()
}

func (s *coreSync) maybeAutoSpawnInitial() {
	a := s.app
	if a.opts.NoAutoSpawn || s.autoSpawned {
		return
	}
	md, ok := a.session.Doc("")
	if !ok || !md.Loaded || len(md.Doc.Spaces) > 0 {
		return
	}
	s.autoSpawned = true
	cwd := defaultWorkingDir()
	spaceName := filepath.Base(cwd)
	if spaceName == "" || spaceName == "." || spaceName == "/" {
		spaceName = "main"
	}
	s.spawnTerminalForAction(&spawnTarget{
		machine:   "",
		spaceID:   a.session.ReserveID("", "sp"),
		tabID:     a.session.ReserveID("", "tb"),
		cwd:       cwd,
		kind:      spawnNewSpace,
		spaceName: spaceName,
		tabName:   "1",
	})
}

func (s *coreSync) scheduleDocSave() {
	now := time.Now()
	best := time.Duration(0)
	found := false
	for _, m := range s.app.session.DirtyMachines() {
		delay := docSaveDebounce
		if retryAt, ok := s.docSaveRetryAt[m]; ok && retryAt.After(now) {
			delay = retryAt.Sub(now)
		}
		if !found || delay < best {
			best = delay
			found = true
		}
	}
	if found {
		s.app.timers.armDocSave(best)
	}
}

func (s *coreSync) flushDirtyDocs() {
	now := time.Now()
	for _, machine := range s.app.session.DirtyMachines() {
		if retryAt, ok := s.docSaveRetryAt[machine]; ok && retryAt.After(now) {
			s.app.timers.armDocSave(retryAt.Sub(now))
			continue
		}
		doc, ver, saveGen, ok := s.app.session.SnapshotForSave(machine)
		if !ok {
			continue
		}
		s.saveDocAsync(machine, doc, ver, saveGen)
	}
}

func (s *coreSync) waitInFlightDocSavesAndFlush() {
	a := s.app
	deadline := time.Now().Add(shutdownFlushBudget)
	for s.docSaveInFlight > 0 {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		timer := time.NewTimer(rem)
		select {
		case <-a.loop.postWake:
			stopTimer(timer)
			a.loop.drainPosts()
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
		newVer, err := s.client.DocSet(ctx, a.session.DocName(), machine, doc, ver)
		if err == nil {
			s.clearCommittedPendingSpawns(machine, &doc)
			s.flushPendingCloses(machine, &doc)
			a.session.MarkSaved(machine, saveGen, newVer)
		} else {
			a.session.AbortSave(machine, saveGen)
		}
	}
	for i := range s.pendingSpawns {
		labels := pendingSpawnFallbackLabels(a.session, &s.pendingSpawns[i])
		_, _ = s.client.SetLabels(ctx, s.pendingSpawns[i].addr, labels)
	}
}

func pendingSpawnFallbackLabels(sess *ship.Session, ps *pendingSpawn) map[string]string {
	spID, tbID := ps.target.spaceID, ps.target.tabID
	spName := fallbackSpaceName(&ps.target)
	tbName := ps.target.tabName
	if tbName == "" {
		tbName = "1"
	}
	if md, ok := sess.Doc(ps.target.machine); ok {
		spID, tbID, spName, tbName = resolveMountedLabels(&md.Doc, ps.localID, spID, tbID, spName, tbName)
	}
	return map[string]string{
		ship.LabelSpace: spID,
		ship.LabelTab:   tbID,
		ship.LabelWhere: spName + " / " + tbName,
	}
}

func resolveMountedLabels(doc *ship.LayoutDoc, localID, spID, tbID, spName, tbName string) (outSpID, outTbID, outSpName, outTbName string) {
	sp, tb, n := doc.FindTerminal(localID)
	if n == nil || sp == nil || tb == nil {
		return spID, tbID, spName, tbName
	}
	if sp.Name != "" {
		spName = sp.Name
	}
	if tb.Name != "" {
		tbName = tb.Name
	}
	return sp.ID, tb.ID, spName, tbName
}

func (s *coreSync) saveDocAsync(machine string, doc ship.LayoutDoc, ver, saveGen uint64) {
	a := s.app
	docName := a.session.DocName()
	client := s.client
	s.docSaveInFlight++
	a.loop.spawnBG(func(ctx context.Context) {
		newVer, err := client.DocSet(ctx, docName, machine, doc, ver)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			s.docSaveInFlight--
			if err != nil {
				if ship.IsErrorKind(err, ship.ErrConflict) {
					s.handleDocConflict(machine, saveGen)
					return
				}
				s.handleDocSaveFailure(machine, saveGen, err)
				return
			}
			s.docConflictTries[machine] = 0
			delete(s.docSaveBackoff, machine)
			delete(s.docSaveRetryAt, machine)
			delete(s.docSaveToasted, machine)
			s.clearCommittedPendingSpawns(machine, &doc)
			s.flushPendingCloses(machine, &doc)
			if notice := a.session.MarkSaved(machine, saveGen, newVer); notice != nil {
				if notice.Version > s.maxSeenDocVersion[machine] {
					s.maxSeenDocVersion[machine] = notice.Version
				}
				s.fetchDoc(machine)
			} else if s.hasPendingSpawnsForMachine(machine) {
				s.flushDirtyDocs()
			}
			a.syncTimers()
		})
	})
}

func (s *coreSync) handleDocSaveFailure(machine string, saveGen uint64, err error) {
	s.app.session.AbortSave(machine, saveGen)
	delay := s.docSaveBackoff[machine]
	if delay <= 0 {
		delay = docBackoffMinDelay
	} else {
		delay = min(delay*2, docBackoffMaxDelay)
	}
	s.docSaveBackoff[machine] = delay
	s.docSaveRetryAt[machine] = time.Now().Add(delay)
	if !s.docSaveToasted[machine] {
		s.docSaveToasted[machine] = true
		s.app.activity.recordErrorAndToast("doc.set", fmt.Sprintf("Doc save failed: %v (retrying)", err), err, "", s.app.showToastNow)
	}
	s.app.timers.armDocSave(delay)
}

func (s *coreSync) handleDocConflictCap(machine string, saveGen uint64) {
	a := s.app
	notice := a.session.AbortConflictCap(machine, saveGen)
	s.docConflictTries[machine] = 0
	a.activity.recordErrorAndToast("doc.set", "Layout sync conflict persisted after 3 retries", &ship.Error{
		Kind:    ship.ErrConflict,
		Op:      "doc.set",
		Message: "version mismatch after 3 retries",
		Hint:    "Pending changes will reapply on next layout sync",
	}, "", a.showToastNow)
	if notice != nil {
		if notice.Version > s.maxSeenDocVersion[machine] {
			s.maxSeenDocVersion[machine] = notice.Version
		}
		s.fetchDoc(machine)
	}
}

func (s *coreSync) handleDocConflict(machine string, saveGen uint64) {
	a := s.app
	tries := s.docConflictTries[machine] + 1
	s.docConflictTries[machine] = tries
	if tries > maxDocConflictRetries {
		s.handleDocConflictCap(machine, saveGen)
		return
	}
	docName := a.session.DocName()
	client := s.client
	a.loop.spawnBG(func(ctx context.Context) {
		snap, err := client.DocGet(ctx, docName, machine)
		a.loop.post(func() { //nolint:contextcheck // single-writer loop dispatches RPCs on App's bgCtx
			if err != nil {
				a.session.AbortSave(machine, saveGen)
				a.activity.recordErrorAndToast("doc.get", fmt.Sprintf("Conflict refetch failed: %v", err), err, "", a.showToastNow)
				return
			}
			beforeLayout := activeTileLayoutKey(a)
			focused := a.session.ActiveTerminalAddr()
			if err := a.session.ForceApplyRemoteDoc(machine, snap); err != nil {
				a.activity.recordErrorAndToast("doc.apply", fmt.Sprintf("ForceApplyRemoteDoc failed: %v", err), err, "", a.showToastNow)
				return
			}
			reappliedClose := s.reapplyPendingCloses(machine)
			reappliedSpawn := s.reapplyPendingSpawns(machine)
			if reappliedClose || reappliedSpawn {
				if focused != "" {
					a.session.FocusTerminal(focused)
				}
				s.flushDirtyDocs()
			}
			s.pruneEmptySpacesAndMaybeQuit()
			s.reconcileAttachments()
			if activeTileLayoutKey(a) != beforeLayout {
				syncLayoutAndModes(a)
			}
			a.syncTimers()
			a.loop.markFrameDirty()
		})
	})
}

func (s *coreSync) dispatchLabelSyncs() {
	a := s.app
	client := s.client
	for _, ls := range a.session.PendingLabelSyncs() {
		if _, pending := s.pendingCloses[ls.Terminal]; pending {
			continue
		}
		machine, _ := ship.SplitAddr(ls.Terminal)
		if md, ok := a.session.Doc(machine); ok && (md.Dirty || md.Version < s.maxSeenDocVersion[machine] || s.hasPendingSpawnsForMachine(machine)) {
			continue
		}
		if s.labelSyncInFlight[ls.Terminal] {
			continue
		}
		sig := labelMapSignature(ls.Labels)
		if s.labelSyncSent[ls.Terminal] == sig {
			continue
		}
		s.labelSyncInFlight[ls.Terminal] = true
		addr := ls.Terminal
		labels := maps.Clone(ls.Labels)
		a.loop.spawnBG(func(ctx context.Context) {
			_, err := client.SetLabels(ctx, addr, labels)
			a.loop.post(func() {
				delete(s.labelSyncInFlight, addr)
				// Record attempted signature on both success and failure to avoid
				// busy-looping until labels or layout change.
				_ = err
				s.labelSyncSent[addr] = sig
			})
		})
	}
}

func labelMapSignature(m map[string]string) string {
	return m[ship.LabelSpace] + "\x00" + m[ship.LabelTab] + "\x00" + m[ship.LabelWhere]
}

func (s *coreSync) maybeAdvanceSeen(addr string) {
	a := s.app
	term, ok := a.session.Terminal(addr)
	if !ok || !term.ShouldAdvanceSeen(term.Turn) || s.seenSentTurn[addr] == term.Turn {
		return
	}
	s.seenSentTurn[addr] = term.Turn
	labels := map[string]string{ship.LabelSeen: fmt.Sprintf("%d", term.Turn)}
	client := s.client
	a.loop.spawnBG(func(ctx context.Context) {
		_, _ = client.SetLabels(ctx, addr, labels)
	})
}
