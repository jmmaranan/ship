package tui

import (
	"container/list"
	"encoding/base64"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

const (
	kittyMaxHostID      uint32 = 0x00FFFFFD
	kittyDirectProbeID  uint32 = 0x00FFFFFE
	kittyShmProbeID     uint32 = 0x00FFFFFF
	kittyBudgetBytes    int    = 512 << 20
	kittyShmProbeTTL           = 2 * time.Second
	kittyShmGraceDelay         = 200 * time.Millisecond
	syntheticPlaceStart uint32 = 0x400000
)

var (
	kittyDirectProbeSeq = []byte("\x1b_Gi=16777214,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\")
	// Minimal valid 1x1 transparent PNG for t=s local /dev/shm probe.
	tiny1x1PNG = []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
)

type lruImageEntry struct {
	hostID uint32
	size   int
}

type placementKey struct {
	hostID      uint32
	placementID uint32
}

type shmGraceEntry struct {
	deadline time.Time
	owner    *vt.PaneVT
}

type placedState struct {
	col, row   int
	cols, rows int
	srcX, srcY int
	srcW, srcH int
	offsetX    int
	offsetY    int
	z          int
	gen        uint64
	natural    bool
}

// hostGraphics implements vt.GraphicsSink with lock-free 24-bit host ID
// allocation, separate t=d / t=s probes, 512 MiB live-placement-aware LRU,
// put-before-delete separation, coalesced SHM grace cleanup, and pixel-exact
// direct placement clipping/occlusion stripping.
type hostGraphics struct {
	nextID atomic.Uint32

	mu             sync.Mutex
	enabled        bool
	confirmed      bool
	shmConfirmed   bool
	shmProbeName   string
	shmProbeTmr    *time.Timer
	preGfxBytes    []byte
	delGfxBytes    []byte
	pendingHostShm []string
	totalBytes     int
	lru            *list.List
	lruIndex       map[uint32]*list.Element
	owners         map[uint32]*vt.PaneVT
	activePlaced   map[uint32]bool
	uploaded       map[uint32]bool
	rehydSeen      map[uint32]bool
	shmGrace       map[string]shmGraceEntry
	shmGraceTmr    *time.Timer
	onDirty        func()

	// Owned exclusively by the single-writer render loop.
	prevPlacements map[placementKey]placedState
	stripIDs       map[stripKey]uint32
	nextStripID    uint32
	nextSynthSlot  uint32
	viewerPlace    *viewerImagePlacement
}

type viewerImagePlacement struct {
	dp    vt.DirectPlacement
	inner uv.Rectangle
}

func newHostGraphics(enabled bool, onDirty func()) *hostGraphics {
	return &hostGraphics{
		enabled:        enabled,
		lru:            list.New(),
		lruIndex:       make(map[uint32]*list.Element),
		owners:         make(map[uint32]*vt.PaneVT),
		activePlaced:   make(map[uint32]bool),
		uploaded:       make(map[uint32]bool),
		shmGrace:       make(map[string]shmGraceEntry),
		onDirty:        onDirty,
		prevPlacements: make(map[placementKey]placedState),
		stripIDs:       make(map[stripKey]uint32),
	}
}

type paneGraphicsSink struct {
	hg   *hostGraphics
	addr string
	pane *vt.PaneVT
}

func (s paneGraphicsSink) AllocHostID() uint32 {
	id := s.hg.AllocHostID()
	s.hg.mu.Lock()
	s.hg.owners[id] = s.pane
	s.hg.mu.Unlock()
	return id
}

func (s paneGraphicsSink) SendGraphics(batch vt.HostGraphicBatch) { //nolint:gocritic // hugeParam: vt.GraphicsSink interface signature
	s.hg.sendGraphicsFor(s.pane, &batch)
}

func (hg *hostGraphics) releaseOwner(pane *vt.PaneVT) {
	if pane == nil {
		return
	}
	hg.mu.Lock()
	for id, owner := range hg.owners {
		if owner == pane {
			delete(hg.owners, id)
			delete(hg.activePlaced, id)
			delete(hg.uploaded, id)
			hg.dropUsageLocked(id)
		}
	}
	hg.mu.Unlock()
}

// AllocHostID allocates a globally unique 24-bit host ID (1..0x00FFFFFD)
// without acquiring any lock. 0x00FFFFFE and 0x00FFFFFF are reserved for probes.
func (hg *hostGraphics) AllocHostID() uint32 {
	for {
		cur := hg.nextID.Add(1)
		if cur >= 1 && cur <= kittyMaxHostID {
			return cur
		}
		hg.nextID.CompareAndSwap(cur, 0)
	}
}

// SendGraphics queues host APC bytes when confirmed (separating uploads from
// deletes for put-before-delete ordering), schedules dropped /dev/shm names
// through a coalesced 200ms grace queue (immediate on ClearAll), and enforces
// the 512 MiB live-placement-aware LRU budget outside hg.mu.
func (hg *hostGraphics) SendGraphics(batch vt.HostGraphicBatch) { //nolint:gocritic // hugeParam: vt.GraphicsSink interface signature
	hg.sendGraphicsFor(nil, &batch)
}

func (hg *hostGraphics) sendGraphicsFor(owner *vt.PaneVT, batch *vt.HostGraphicBatch) {
	hg.handleDroppedShm(owner, batch)
	if len(batch.Data) == 0 {
		cleanupUnflushedShm(batch.HostShmName)
		return
	}
	var evicted []uint32
	var evictTargets []*vt.PaneVT

	hg.mu.Lock()
	if !hg.enabled || !hg.confirmed {
		hg.mu.Unlock()
		cleanupUnflushedShm(batch.HostShmName)
		return
	}
	hg.queueBatchLocked(batch)
	evicted = hg.trackBatchUsageLocked(batch)
	for _, id := range evicted {
		hg.delGfxBytes = vt.AppendHostDeleteSeq(hg.delGfxBytes, id)
		evictTargets = append(evictTargets, hg.owners[id])
		delete(hg.owners, id)
		delete(hg.activePlaced, id)
		delete(hg.uploaded, id)
	}
	dirtyFn := hg.onDirty
	hg.mu.Unlock()

	for i, id := range evicted {
		if evictTargets[i] != nil {
			evictTargets[i].EvictHostGraphicsID(id)
		}
	}
	if dirtyFn != nil {
		dirtyFn()
	}
}

func (hg *hostGraphics) queueBatchLocked(batch *vt.HostGraphicBatch) {
	if batch.Delete {
		hg.delGfxBytes = append(hg.delGfxBytes, batch.Data...)
		return
	}
	hg.preGfxBytes = append(hg.preGfxBytes, batch.Data...)
	if batch.HostID != 0 {
		hg.uploaded[batch.HostID] = true
		if hg.rehydSeen != nil {
			hg.rehydSeen[batch.HostID] = true
		}
	}
	if batch.HostShmName != "" {
		hg.pendingHostShm = append(hg.pendingHostShm, batch.HostShmName)
	}
}

func (hg *hostGraphics) handleDroppedShm(owner *vt.PaneVT, batch *vt.HostGraphicBatch) {
	if len(batch.DroppedShm) == 0 && !batch.ClearAll {
		return
	}
	if !batch.ClearAll {
		hg.enqueueDroppedShm(owner, batch.DroppedShm)
		return
	}
	hg.flushShmGraceForOwner(owner)
	for _, name := range batch.DroppedShm {
		cleanupUnflushedShm(name)
	}
}

func cleanupUnflushedShm(name string) {
	if name != "" {
		_ = vt.CleanupDroppedShm(name)
	}
}

func (hg *hostGraphics) enqueueDroppedShm(owner *vt.PaneVT, names []string) {
	deadline := time.Now().Add(kittyShmGraceDelay)
	hg.mu.Lock()
	added := false
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, exists := hg.shmGrace[name]; !exists {
			hg.shmGrace[name] = shmGraceEntry{deadline: deadline, owner: owner}
			added = true
		}
	}
	if added && hg.shmGraceTmr == nil {
		hg.shmGraceTmr = time.AfterFunc(kittyShmGraceDelay, hg.drainExpiredShmGrace)
	}
	hg.mu.Unlock()
}

func (hg *hostGraphics) drainExpiredShmGrace() {
	now := time.Now()
	var due []string
	var nextDelay time.Duration

	hg.mu.Lock()
	hg.shmGraceTmr = nil
	for name, ent := range hg.shmGrace {
		if !now.Before(ent.deadline) {
			due = append(due, name)
			delete(hg.shmGrace, name)
			continue
		}
		rem := ent.deadline.Sub(now)
		if nextDelay == 0 || rem < nextDelay {
			nextDelay = rem
		}
	}
	if nextDelay > 0 {
		hg.shmGraceTmr = time.AfterFunc(nextDelay, hg.drainExpiredShmGrace)
	}
	hg.mu.Unlock()

	for _, name := range due {
		_ = vt.CleanupDroppedShm(name)
	}
}

func (hg *hostGraphics) flushShmGraceForOwner(owner *vt.PaneVT) {
	if owner == nil {
		hg.flushShmGraceQueue()
		return
	}
	var due []string
	hg.mu.Lock()
	for id, own := range hg.owners {
		if own == owner {
			delete(hg.uploaded, id)
			delete(hg.activePlaced, id)
		}
	}
	for name, ent := range hg.shmGrace {
		if ent.owner == owner {
			due = append(due, name)
			delete(hg.shmGrace, name)
		}
	}
	if len(hg.shmGrace) == 0 {
		stopTimer(hg.shmGraceTmr)
		hg.shmGraceTmr = nil
	}
	hg.mu.Unlock()
	for _, name := range due {
		_ = vt.CleanupDroppedShm(name)
	}
}

func (hg *hostGraphics) flushShmGraceQueue() {
	hg.mu.Lock()
	stopTimer(hg.shmGraceTmr)
	hg.shmGraceTmr = nil
	if len(hg.shmGrace) == 0 {
		hg.mu.Unlock()
		return
	}
	names := make([]string, 0, len(hg.shmGrace))
	for name := range hg.shmGrace {
		names = append(names, name)
	}
	clear(hg.shmGrace)
	hg.mu.Unlock()

	for _, name := range names {
		_ = vt.CleanupDroppedShm(name)
	}
}

func (hg *hostGraphics) trackBatchUsageLocked(batch *vt.HostGraphicBatch) []uint32 {
	if batch.HostID == 0 || batch.HostID == kittyDirectProbeID || batch.HostID == kittyShmProbeID {
		return nil
	}
	if batch.Delete {
		hg.dropUsageLocked(batch.HostID)
		delete(hg.owners, batch.HostID)
		delete(hg.activePlaced, batch.HostID)
		delete(hg.uploaded, batch.HostID)
		return nil
	}
	if batch.PayloadBytes <= 0 {
		// Control/follow-up batch (a=f, a=p,U=1, d=i) for an already-tracked image:
		// touch LRU without overwriting the image's retained byte cost.
		if elem, ok := hg.lruIndex[batch.HostID]; ok {
			hg.lru.MoveToFront(elem)
			return nil
		}
	}
	size := batch.PayloadBytes
	if size <= 0 {
		size = len(batch.Data)
	}
	return hg.recordUsageLocked(batch.HostID, size)
}

func (hg *hostGraphics) recordUsageLocked(hostID uint32, size int) []uint32 {
	if elem, ok := hg.lruIndex[hostID]; ok {
		ent := elem.Value.(*lruImageEntry)
		hg.totalBytes += size - ent.size
		ent.size = size
		hg.lru.MoveToFront(elem)
	} else {
		ent := &lruImageEntry{hostID: hostID, size: size}
		hg.lruIndex[hostID] = hg.lru.PushFront(ent)
		hg.totalBytes += size
	}
	var evicted []uint32
	for hg.totalBytes > kittyBudgetBytes && hg.lru.Len() > 1 {
		victim := hg.pickEvictElementLocked()
		if victim == nil {
			break
		}
		ent := victim.Value.(*lruImageEntry)
		hg.lru.Remove(victim)
		delete(hg.lruIndex, ent.hostID)
		hg.totalBytes -= ent.size
		evicted = append(evicted, ent.hostID)
	}
	return evicted
}

func (hg *hostGraphics) pickEvictElementLocked() *list.Element {
	for e := hg.lru.Back(); e != nil; e = e.Prev() {
		if !hg.activePlaced[e.Value.(*lruImageEntry).hostID] {
			return e
		}
	}
	return hg.lru.Back()
}

func (hg *hostGraphics) dropUsageLocked(hostID uint32) {
	if elem, ok := hg.lruIndex[hostID]; ok {
		ent := elem.Value.(*lruImageEntry)
		hg.lru.Remove(elem)
		delete(hg.lruIndex, ent.hostID)
		hg.totalBytes -= ent.size
		if hg.totalBytes < 0 {
			hg.totalBytes = 0
		}
	}
}

func (hg *hostGraphics) startProbes() []byte {
	out := append([]byte(nil), kittyDirectProbeSeq...)
	name := fmt.Sprintf("ship-p-%d-%x", os.Getpid(), uint32(time.Now().UnixNano())) //nolint:gosec // G115: low 32 bits used for compact unique suffix (<= 26B for macOS PSHMNAMLEN)
	if err := vt.CreateLocalShmProbe(name, tiny1x1PNG); err == nil {
		hg.mu.Lock()
		hg.shmProbeName = name
		hg.shmProbeTmr = time.AfterFunc(kittyShmProbeTTL, hg.cleanupShmProbe)
		hg.mu.Unlock()
		enc := base64.StdEncoding.EncodeToString([]byte(name))
		out = fmt.Appendf(out, "\x1b_Gi=%d,a=q,t=s,f=100;%s\x1b\\", kittyShmProbeID, enc)
	}
	return out
}

func (hg *hostGraphics) cleanupShmProbe() {
	hg.mu.Lock()
	name := hg.shmProbeName
	hg.shmProbeName = ""
	stopTimer(hg.shmProbeTmr)
	hg.shmProbeTmr = nil
	hg.mu.Unlock()
	if name != "" {
		_ = vt.CleanupDroppedShm(name)
	}
}

func (hg *hostGraphics) setEnabled(enabled bool) {
	var unflushed []string
	hg.mu.Lock()
	hg.enabled = enabled
	if !enabled {
		hg.preGfxBytes = nil
		hg.delGfxBytes = nil
		clear(hg.uploaded)
		unflushed = hg.pendingHostShm
		hg.pendingHostShm = nil
	}
	hg.mu.Unlock()
	for _, name := range unflushed {
		cleanupUnflushedShm(name)
	}
}

func (hg *hostGraphics) discardPendingHostShm() {
	hg.mu.Lock()
	unflushed := hg.pendingHostShm
	hg.pendingHostShm = nil
	hg.preGfxBytes = nil
	hg.mu.Unlock()
	for _, name := range unflushed {
		cleanupUnflushedShm(name)
	}
}

func (hg *hostGraphics) confirmDirect() bool {
	hg.mu.Lock()
	defer hg.mu.Unlock()
	if hg.confirmed {
		return false
	}
	hg.confirmed = true
	return true
}

func (hg *hostGraphics) confirmShm() bool {
	hg.mu.Lock()
	changed := !hg.shmConfirmed
	hg.shmConfirmed = true
	hg.mu.Unlock()
	hg.cleanupShmProbe()
	return changed
}

func (hg *hostGraphics) isConfirmed() bool {
	hg.mu.Lock()
	defer hg.mu.Unlock()
	return hg.confirmed && hg.enabled
}

func (hg *hostGraphics) isShmConfirmed() bool {
	hg.mu.Lock()
	defer hg.mu.Unlock()
	return hg.shmConfirmed && hg.confirmed && hg.enabled
}

func (hg *hostGraphics) clearPrevPlacements() {
	clear(hg.prevPlacements)
}

func (hg *hostGraphics) beginRehydrate() {
	hg.mu.Lock()
	hg.rehydSeen = make(map[uint32]bool)
	hg.mu.Unlock()
}

// endRehydrate drops pre-existing uploaded host IDs that were skipped during
// rehydration (e.g. unlinked t=s shm objects) so computePlacementDiff never
// emits a=p or d=i for images missing on the outer host after resize/clear.
func (hg *hostGraphics) endRehydrate() []byte {
	hg.mu.Lock()
	seen := hg.rehydSeen
	hg.rehydSeen = nil
	if seen != nil {
		for id := range hg.uploaded {
			if !seen[id] {
				delete(hg.uploaded, id)
				delete(hg.activePlaced, id)
			}
		}
	}
	var out []byte
	if len(hg.preGfxBytes) > 0 {
		out = hg.preGfxBytes
		hg.preGfxBytes = nil
		hg.pendingHostShm = nil
	}
	hg.mu.Unlock()
	return out
}

func (hg *hostGraphics) takePreBytes() []byte {
	hg.mu.Lock()
	defer hg.mu.Unlock()
	if len(hg.preGfxBytes) == 0 {
		return nil
	}
	out := hg.preGfxBytes
	hg.preGfxBytes = nil
	hg.pendingHostShm = nil
	return out
}

func (hg *hostGraphics) takeDelBytes() []byte {
	hg.mu.Lock()
	defer hg.mu.Unlock()
	if len(hg.delGfxBytes) == 0 {
		return nil
	}
	out := hg.delGfxBytes
	hg.delGfxBytes = nil
	return out
}

type visiblePanePlacement struct {
	rt    *paneRuntime
	inner uv.Rectangle
}

func (hg *hostGraphics) computePlacementDiff(
	panes []visiblePanePlacement,
	occluders []uv.Rectangle,
	cellPxW, cellPxH uint32,
) (preDeletes, postPuts []byte) {
	if !hg.isConfirmed() {
		return nil, nil
	}
	next := make(map[placementKey]placedState)
	placedHosts := make(map[uint32]bool)
	activeStrips := make(map[stripKey]bool)
	hg.nextSynthSlot = 0

	hg.mu.Lock()
	uploadedSnap := make(map[uint32]bool, len(hg.uploaded))
	for k, v := range hg.uploaded {
		uploadedSnap[k] = v
	}
	hg.mu.Unlock()

	for _, vp := range panes {
		for _, vid := range vp.rt.vt.GraphicsSnapshot().HostIDs() {
			placedHosts[vid] = true
		}
		scroll := vp.rt.vt.ScrollOffset()
		dps := vp.rt.vt.DirectPlacementsSnapshot()
		for i := range dps {
			// Skip placements whose upload batch has not yet been queued into preGfxBytes
			// or was already deleted/evicted, preventing Ghostty ENOENT: image not found.
			if !uploadedSnap[dps[i].HostID] {
				continue
			}
			strips := clipAndSubtractPlacement(&dps[i], vp.inner, scroll, occluders, cellPxW, cellPxH)
			postPuts = hg.emitPlacementStrips(strips, next, placedHosts, activeStrips, postPuts)
		}
	}

	if hg.viewerPlace != nil && uploadedSnap[hg.viewerPlace.dp.HostID] {
		strips := clipAndSubtractPlacement(&hg.viewerPlace.dp, hg.viewerPlace.inner, 0, occluders, cellPxW, cellPxH)
		postPuts = hg.emitPlacementStrips(strips, next, placedHosts, activeStrips, postPuts)
	}

	for k := range hg.stripIDs {
		if !activeStrips[k] {
			delete(hg.stripIDs, k)
		}
	}

	hg.mu.Lock()
	hg.activePlaced = placedHosts
	hg.mu.Unlock()

	for key := range hg.prevPlacements {
		if _, stillVisible := next[key]; !stillVisible && uploadedSnap[key.hostID] {
			preDeletes = vt.AppendHostDirectPlacementDeleteSeq(preDeletes, key.hostID, key.placementID)
		}
	}
	hg.prevPlacements = next
	return preDeletes, postPuts
}

func (hg *hostGraphics) emitPlacementStrips(
	strips []vt.DirectPlacement,
	next map[placementKey]placedState,
	placedHosts map[uint32]bool,
	activeStrips map[stripKey]bool,
	postPuts []byte,
) []byte {
	for sIdx := range strips {
		clipped := &strips[sIdx]
		baseID := clipped.PlacementID
		if baseID == 0 {
			baseID = clipped.SynthID
		}
		if baseID == 0 {
			baseID = syntheticPlaceStart + hg.nextSynthSlot
			hg.nextSynthSlot++
		}
		if len(strips) > 1 {
			sk := stripKey{hostID: clipped.HostID, basePlaceID: baseID, stripIdx: uint8(sIdx)}
			activeStrips[sk] = true
			clipped.PlacementID = hg.allocStripID(clipped.HostID, baseID, uint8(sIdx))
		} else {
			clipped.PlacementID = baseID
		}
		placedHosts[clipped.HostID] = true
		postPuts = hg.emitPlacementIfChanged(next, postPuts, clipped)
	}
	return postPuts
}

func (hg *hostGraphics) emitPlacementIfChanged(next map[placementKey]placedState, postPuts []byte, clipped *vt.DirectPlacement) []byte {
	key := placementKey{hostID: clipped.HostID, placementID: clipped.PlacementID}
	st := placedState{
		col: clipped.Col, row: clipped.Row,
		cols: clipped.Cols, rows: clipped.Rows,
		srcX: clipped.SrcX, srcY: clipped.SrcY,
		srcW: clipped.SrcW, srcH: clipped.SrcH,
		offsetX: clipped.OffsetX, offsetY: clipped.OffsetY,
		z:       clipped.Z,
		gen:     clipped.Gen,
		natural: clipped.Natural,
	}
	next[key] = st
	if prev, existed := hg.prevPlacements[key]; !existed || prev != st {
		postPuts = fmt.Appendf(postPuts, "\x1b[%d;%dH", clipped.Row+1, clipped.Col+1)
		postPuts = vt.AppendHostDirectPutSeq(postPuts, clipped)
	}
	return postPuts
}

func effectivePlacementSrc(dp, out *vt.DirectPlacement, rect, clipped uv.Rectangle) (srcW, srcH int) {
	srcW = dp.SrcW
	if srcW <= 0 && dp.ImgW > 0 {
		srcW = max(1, dp.ImgW-dp.SrcX)
	}
	srcH = dp.SrcH
	if srcH <= 0 && dp.ImgH > 0 {
		srcH = max(1, dp.ImgH-dp.SrcY)
	}
	if srcW > 0 && out.SrcW <= 0 && clipped.Dx() < rect.Dx() {
		out.SrcW = srcW
	}
	if srcH > 0 && out.SrcH <= 0 && clipped.Dy() < rect.Dy() {
		out.SrcH = srcH
	}
	return srcW, srcH
}

func cropPlacementSrc(out *vt.DirectPlacement, rect, clipped uv.Rectangle, srcW, srcH int) {
	origCols, origRows := max(1, rect.Dx()), max(1, rect.Dy())
	if srcW > 0 {
		if dx := clipped.Min.X - rect.Min.X; dx > 0 {
			crop := (dx * srcW) / origCols
			out.SrcX += crop
			out.SrcW = max(1, out.SrcW-crop)
		}
		if clipped.Dx() < rect.Dx() {
			out.SrcW = max(1, (clipped.Dx()*out.SrcW)/max(1, rect.Dx()-(clipped.Min.X-rect.Min.X)))
		}
	}
	if srcH > 0 {
		if dy := clipped.Min.Y - rect.Min.Y; dy > 0 {
			crop := (dy * srcH) / origRows
			out.SrcY += crop
			out.SrcH = max(1, out.SrcH-crop)
		}
		if clipped.Dy() < rect.Dy() {
			out.SrcH = max(1, (clipped.Dy()*out.SrcH)/max(1, rect.Dy()-(clipped.Min.Y-rect.Min.Y)))
		}
	}
}
