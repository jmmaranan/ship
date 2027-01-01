package tui

import (
	"context"
	"strings"

	"github.com/jmmaranan/ship"
)

type machineRefreshState struct {
	run             bool
	again           bool
	mutGen          uint64
	fetchMutGen     uint64
	supersededBurst int
}

func (s *coreSync) fetchMachines() {
	if s.machRefresh.run {
		s.machRefresh.again = true
		return
	}
	s.machRefresh.run = true
	s.machRefresh.fetchMutGen = s.machRefresh.mutGen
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
	s.machRefresh.run = false
	again := s.machRefresh.again
	s.machRefresh.again = false
	if s.machRefresh.fetchMutGen != s.machRefresh.mutGen {
		s.machRefresh.supersededBurst = 0
		s.fetchMachines()
		return
	}
	if again && s.machRefresh.supersededBurst < 1 {
		s.machRefresh.supersededBurst++
		s.fetchMachines()
		return
	}
	s.machRefresh.supersededBurst = 0
	if err != nil {
		if again {
			s.fetchMachines()
		}
		return
	}
	a := s.app
	s.reconcilePeerVersions(machines)
	a.session.ApplyMachines(machines)
	if a.stateStore.handleMachinesLoaded(a.session, machines) {
		syncLayoutAndModes(a)
	}
	fetchMissingMachineDocs(a.session, machines, s.fetchDoc)
	s.reconcileAttachments()
	a.syncTimers()
	a.loop.markFrameDirty()
	if again {
		s.fetchMachines()
	}
}

func fetchMissingMachineDocs(sess *ship.Session, machines []ship.Machine, fetch func(string)) {
	for i := range machines {
		if machines[i].State == machineStateConn {
			if md, ok := sess.Doc(machines[i].Name); !ok || !md.Loaded {
				fetch(machines[i].Name)
			}
		}
	}
}

func (s *coreSync) reconcilePeerVersions(machines []ship.Machine) {
	present := make(map[string]string, len(machines))
	oldByID := make(map[string]string, len(s.knownMachineIDs))
	for name, id := range s.knownMachineIDs {
		if id != "" {
			oldByID[id] = name
		}
	}
	for i := range machines {
		m := &machines[i]
		present[m.Name] = m.ID
		if prevName, ok := oldByID[m.ID]; ok && m.ID != "" && prevName != m.Name {
			migratePendingMachineKeys(s.pendingCloses, s.pendingSpawns, prevName, m.Name)
		}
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

func migratePendingMachineKeys(pendingCloses map[string]bool, pendingSpawns []pendingSpawn, oldName, newName string) {
	if oldName == "" || newName == "" || oldName == newName {
		return
	}
	prefix := oldName + "/"
	var moved []string
	for addr := range pendingCloses {
		if strings.HasPrefix(addr, prefix) {
			moved = append(moved, addr)
		}
	}
	for _, addr := range moved {
		v := pendingCloses[addr]
		delete(pendingCloses, addr)
		pendingCloses[newName+"/"+strings.TrimPrefix(addr, prefix)] = v
	}
	for i := range pendingSpawns {
		ps := &pendingSpawns[i]
		if ps.target.machine == oldName {
			ps.target.machine = newName
		}
		if strings.HasPrefix(ps.addr, prefix) {
			ps.addr = newName + "/" + strings.TrimPrefix(ps.addr, prefix)
		}
		if strings.HasPrefix(ps.disposeAddr, prefix) {
			ps.disposeAddr = newName + "/" + strings.TrimPrefix(ps.disposeAddr, prefix)
		}
	}
}
