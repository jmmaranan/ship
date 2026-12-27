package tui

import (
	"bytes"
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
	kittyBudgetBytes    int    = 64 << 20
	kittyShmProbeTTL           = 2 * time.Second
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

type placedState struct {
	col, row   int
	cols, rows int
	srcX, srcY int
	srcW, srcH int
	offsetX    int
	offsetY    int
	z          int
}

// hostGraphics implements vt.GraphicsSink with lock-free 24-bit host ID
// allocation, separate t=d / t=s probes, 64 MiB LRU eviction, and direct
// placement clipping and diffing.
type hostGraphics struct {
	nextID atomic.Uint32

	mu           sync.Mutex
	enabled      bool
	confirmed    bool
	shmConfirmed bool
	shmProbeName string
	shmProbeTmr  *time.Timer
	preGfxBytes  []byte
	totalBytes   int
	lru          *list.List
	lruIndex     map[uint32]*list.Element
	owners       map[uint32]*vt.PaneVT
	onDirty      func()

	// Owned exclusively by the single-writer render loop.
	prevPlacements map[placementKey]placedState
	nextSynthSlot  uint32
}

func newHostGraphics(enabled bool, onDirty func()) *hostGraphics {
	return &hostGraphics{
		enabled:        enabled,
		lru:            list.New(),
		lruIndex:       make(map[uint32]*list.Element),
		owners:         make(map[uint32]*vt.PaneVT),
		onDirty:        onDirty,
		prevPlacements: make(map[placementKey]placedState),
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

func (s paneGraphicsSink) SendGraphics(batch vt.HostGraphicBatch) {
	s.hg.SendGraphics(batch)
}

func (hg *hostGraphics) releaseOwner(pane *vt.PaneVT) {
	if pane == nil {
		return
	}
	hg.mu.Lock()
	for id, owner := range hg.owners {
		if owner == pane {
			delete(hg.owners, id)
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

// SendGraphics queues host APC bytes when confirmed, cleans up any dropped
// /dev/shm names, and enforces the 64 MiB LRU budget outside hg.mu.
func (hg *hostGraphics) SendGraphics(batch vt.HostGraphicBatch) {
	for _, name := range batch.DroppedShm {
		if name != "" {
			_ = vt.CleanupDroppedShm(name)
		}
	}
	if len(batch.Data) == 0 {
		return
	}
	var evicted []uint32
	var evictTargets []*vt.PaneVT

	hg.mu.Lock()
	if !hg.enabled || !hg.confirmed {
		hg.mu.Unlock()
		return
	}
	hg.preGfxBytes = append(hg.preGfxBytes, batch.Data...)
	evicted = hg.trackBatchUsageLocked(&batch)
	for _, id := range evicted {
		hg.preGfxBytes = vt.AppendHostDeleteSeq(hg.preGfxBytes, id)
		evictTargets = append(evictTargets, hg.owners[id])
		delete(hg.owners, id)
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

func (hg *hostGraphics) trackBatchUsageLocked(batch *vt.HostGraphicBatch) []uint32 {
	if batch.HostID == 0 || batch.HostID == kittyDirectProbeID || batch.HostID == kittyShmProbeID {
		return nil
	}
	if batch.Delete {
		hg.dropUsageLocked(batch.HostID)
		return nil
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
		ent.size += size
		hg.totalBytes += size
		hg.lru.MoveToFront(elem)
	} else {
		ent := &lruImageEntry{hostID: hostID, size: size}
		hg.lruIndex[hostID] = hg.lru.PushFront(ent)
		hg.totalBytes += size
	}
	var evicted []uint32
	for hg.totalBytes > kittyBudgetBytes && hg.lru.Len() > 1 {
		back := hg.lru.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*lruImageEntry)
		hg.lru.Remove(back)
		delete(hg.lruIndex, ent.hostID)
		hg.totalBytes -= ent.size
		evicted = append(evicted, ent.hostID)
	}
	return evicted
}

func (hg *hostGraphics) dropUsageLocked(hostID uint32) {
	if elem, ok := hg.lruIndex[hostID]; ok {
		ent := elem.Value.(*lruImageEntry)
		hg.lru.Remove(elem)
		delete(hg.lruIndex, ent.hostID)
		hg.totalBytes -= ent.size
	}
}

func (hg *hostGraphics) startProbes() []byte {
	out := append([]byte(nil), kittyDirectProbeSeq...)
	name := fmt.Sprintf("ship-shm-probe-%d-%d", os.Getpid(), time.Now().UnixNano())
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
	hg.mu.Lock()
	hg.enabled = enabled
	if !enabled {
		hg.preGfxBytes = nil
	}
	hg.mu.Unlock()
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

func (hg *hostGraphics) takePreBytes() []byte {
	hg.mu.Lock()
	defer hg.mu.Unlock()
	if len(hg.preGfxBytes) == 0 {
		return nil
	}
	out := hg.preGfxBytes
	hg.preGfxBytes = nil
	return out
}

type visiblePanePlacement struct {
	rt    *paneRuntime
	inner uv.Rectangle
}

func (hg *hostGraphics) computePlacementDiff(
	panes []visiblePanePlacement,
	occluders []uv.Rectangle,
) (preDeletes, postPuts []byte) {
	if !hg.isConfirmed() {
		return nil, nil
	}
	next := make(map[placementKey]placedState)
	hg.nextSynthSlot = 0

	for _, vp := range panes {
		scroll := vp.rt.vt.ScrollOffset()
		dps := vp.rt.vt.DirectPlacementsSnapshot()
		for i := range dps {
			clipped, ok := clipDirectPlacement(&dps[i], vp.inner, scroll, occluders)
			if !ok {
				continue
			}
			if clipped.PlacementID == 0 {
				clipped.PlacementID = syntheticPlaceStart + hg.nextSynthSlot
				hg.nextSynthSlot++
			}
			key := placementKey{hostID: clipped.HostID, placementID: clipped.PlacementID}
			st := placedState{
				col: clipped.Col, row: clipped.Row,
				cols: clipped.Cols, rows: clipped.Rows,
				srcX: clipped.SrcX, srcY: clipped.SrcY,
				srcW: clipped.SrcW, srcH: clipped.SrcH,
				offsetX: clipped.OffsetX, offsetY: clipped.OffsetY,
				z: clipped.Z,
			}
			next[key] = st
			if prev, existed := hg.prevPlacements[key]; !existed || prev != st {
				postPuts = fmt.Appendf(postPuts, "\x1b[%d;%dH", clipped.Row+1, clipped.Col+1)
				postPuts = vt.AppendHostDirectPutSeq(postPuts, &clipped)
			}
		}
	}

	for key := range hg.prevPlacements {
		if _, stillVisible := next[key]; !stillVisible {
			preDeletes = vt.AppendHostDirectPlacementDeleteSeq(preDeletes, key.hostID, key.placementID)
		}
	}
	hg.prevPlacements = next
	return preDeletes, postPuts
}

func clipDirectPlacement(
	dp *vt.DirectPlacement,
	inner uv.Rectangle,
	scrollOffset int,
	occluders []uv.Rectangle,
) (vt.DirectPlacement, bool) {
	if dp.HostID == 0 || inner.Dx() <= 0 || inner.Dy() <= 0 {
		return vt.DirectPlacement{}, false
	}
	out := *dp
	out.Col = inner.Min.X + dp.Col
	out.Row = inner.Min.Y + dp.Row
	if dp.Screen == 0 {
		out.Row += scrollOffset
	}
	out.Cols = max(1, out.Cols)
	out.Rows = max(1, out.Rows)
	rect := uv.Rect(out.Col, out.Row, out.Cols, out.Rows)
	clipped := rect.Intersect(inner)
	if clipped.Empty() || overlapsAny(clipped, occluders) {
		return vt.DirectPlacement{}, false
	}
	srcW, srcH := effectivePlacementSrc(dp, &out, rect, clipped)
	cropPlacementSrc(&out, rect, clipped, srcW, srcH)
	out.Col = clipped.Min.X
	out.Row = clipped.Min.Y
	out.Cols = clipped.Dx()
	out.Rows = clipped.Dy()
	return out, true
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

func overlapsAny(r uv.Rectangle, rects []uv.Rectangle) bool {
	for _, mr := range rects {
		if !r.Intersect(mr).Empty() {
			return true
		}
	}
	return false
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

func (a *App) renderFrame() {
	if a.width <= 0 || a.height <= 0 {
		return
	}
	a.hitmap.Reset()
	full := uv.Rect(0, 0, a.width, a.height)
	fillRect(a.scr, full, uv.Style{Bg: a.theme.CanvasBg})

	layout := a.currentBentoLayout()
	a.reconcilePanelFocus()
	if !layout.side.Empty() {
		a.drawSidebar(a.scr, layout.side, layout.sideGap, &a.hitmap)
	}
	a.drawTabBar(a.scr, layout.tabBar, &a.hitmap)
	visPanes, cur := a.drawPaneLayer(a.scr, layout.panes, &a.hitmap)
	if !layout.drawer.Empty() {
		a.maybeRefreshDrawer()
		a.drawDrawer(a.scr, layout.drawer, layout.drawerGap, &a.hitmap)
	}
	if !layout.bottom.Empty() {
		a.drawStatusBar(a.scr, layout.bottom, &a.hitmap)
	}

	var occluders []uv.Rectangle
	if len(a.modals) > 0 {
		cur = nil
		occluders = a.drawModals(a.scr, full, &a.hitmap)
	}
	if toastRect := a.drawToast(a.scr, full, layout.bottom); !toastRect.Empty() {
		occluders = append(occluders, toastRect)
	}

	justResized := a.justResized
	a.justResized = false
	rehydrateNow := (a.gfxNeedsRehydrate || justResized) && !a.resizeArmed
	preGfx, postGfx := a.prepareFrameGraphics(rehydrateNow, visPanes, occluders)

	a.updateOuterMouseMode()
	a.updateOuterKeyboardMode()

	a.flushScreenAndGraphics(justResized, rehydrateNow, preGfx, postGfx, cur)
	a.lastRenderAt = time.Now()
}

func (a *App) prepareFrameGraphics(rehydrateNow bool, visPanes []visiblePanePlacement, occluders []uv.Rectangle) (preGfx, postGfx []byte) {
	if !a.gfx.isConfirmed() {
		return nil, nil
	}
	preGfx = a.gfx.takePreBytes()
	switch {
	case rehydrateNow:
		a.gfx.clearPrevPlacements()
		_, postGfx = a.gfx.computePlacementDiff(visPanes, occluders)
	case !a.gfxNeedsRehydrate || !a.resizeArmed:
		delBytes, putBytes := a.gfx.computePlacementDiff(visPanes, occluders)
		if len(delBytes) > 0 {
			preGfx = append(preGfx, delBytes...)
		}
		postGfx = putBytes
	}
	return preGfx, postGfx
}

func (a *App) flushScreenAndGraphics(justResized, rehydrateNow bool, preGfx, postGfx []byte, cur *uv.Cursor) {
	a.renderOuterScreen(justResized, rehydrateNow, preGfx)
	// Save s.rend's post-Render cursor + SGR once before postGfx and explicit cursor bytes.
	_, _ = a.scr.WriteString("\x1b7")
	a.cursorSaved = true
	if len(postGfx) > 0 {
		_, _ = a.scr.Write(postGfx)
	}
	a.writeOuterCursor(cur)
	_ = a.scr.Flush()
}

func (a *App) renderOuterScreen(justResized, rehydrateNow bool, preGfx []byte) {
	if justResized {
		// scr.Resize resets s.rend's cursor/SGR model and emits ESC[2J.
		a.cursorSaved = false
		a.lastCursor = cursorSnapshot{}
		a.scr.Render()
		if rehydrateNow {
			a.gfxNeedsRehydrate = false
			a.writePostResizeGraphics(preGfx)
		}
		return
	}
	if a.cursorSaved {
		_, _ = a.scr.WriteString("\x1b8")
		a.cursorSaved = false
	}
	if len(preGfx) > 0 && !rehydrateNow {
		_, _ = a.scr.Write(preGfx)
	}
	a.scr.Render()
	if rehydrateNow {
		a.gfxNeedsRehydrate = false
		a.writePostResizeGraphics(preGfx)
	}
}

func (a *App) writeOuterCursor(cur *uv.Cursor) {
	if cur == nil || cur.Hidden {
		if !a.lastCursor.valid || a.lastCursor.visible {
			_, _ = a.scr.WriteString("\x1b[?25l")
		}
		a.lastCursor = cursorSnapshot{valid: true, visible: false}
		return
	}
	prev := a.lastCursor
	var buf bytes.Buffer
	if !prev.valid || prev.shape != cur.Shape || prev.blink != cur.Blink {
		_ = uv.EncodeCursorStyle(&buf, cur.Shape, cur.Blink)
	}
	if cur.Color != nil && (!prev.valid || !sameColor(prev.color, cur.Color)) {
		_ = uv.EncodeCursorColor(&buf, cur.Color)
	}
	// Always emit CUP on every rendered frame because scr.Render() and postGfx
	// leave the physical cursor stranded on the last modified cell.
	_, _ = fmt.Fprintf(&buf, "\x1b[%d;%dH", cur.Y+1, cur.X+1)
	if !prev.valid || !prev.visible {
		buf.WriteString("\x1b[?25h")
	}
	if buf.Len() > 0 {
		_, _ = a.scr.Write(buf.Bytes())
	}
	a.lastCursor = cursorSnapshot{
		valid:   true,
		visible: true,
		x:       cur.X,
		y:       cur.Y,
		shape:   cur.Shape,
		blink:   cur.Blink,
		color:   cur.Color,
	}
}

func (a *App) writePostResizeGraphics(preGfx []byte) {
	if !a.gfx.isConfirmed() {
		return
	}
	for _, rt := range a.runtimes {
		rt.vt.RehydrateHostGraphics()
	}
	rehydrated := a.gfx.takePreBytes()
	if len(preGfx) > 0 {
		_, _ = a.scr.Write(preGfx)
	}
	if len(rehydrated) > 0 {
		_, _ = a.scr.Write(rehydrated)
	}
}
