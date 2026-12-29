package vt

import (
	"encoding/base64"
	"fmt"
	"image/color"
	"maps"
	"slices"
	"strconv"
	"strings"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const (
	maxKittyChunkBytes  = 8 << 20
	maxHostChunkB64     = 4096 // 4-byte aligned <= 4096 per Kitty protocol
	maxRetainedImages   = 1024
	maxRetainedBytes    = 512 << 20
	maxDirectPlacements = 2048
	synthPlaceIDStart   = 0x400000
	synthPlaceIDSpan    = 0x400000 // [0x400000 .. 0x7FFFFF], 24-bit safe
)

// HostGraphicBatch holds pre-formatted outer-host Kitty graphics APC sequences
// emitted by a PaneVT during Write, Resize, or Close.
type HostGraphicBatch struct {
	HostID       uint32
	PayloadBytes int
	Data         []byte
	Delete       bool
	ClearAll     bool
	HostShmName  string
	DroppedShm   []string
}

// GraphicsSink receives virtualized outer-host Kitty graphics batches and
// allocates globally unique 24-bit host image IDs.
// AllocHostID is called while PaneVT.mu is held and must not call back into PaneVT.
// SendGraphics is always called after releasing PaneVT.mu.
type GraphicsSink interface {
	AllocHostID() uint32
	SendGraphics(batch HostGraphicBatch)
}

// DirectPlacement tracks a non-placeholder (non-U=1) Kitty graphics placement
// on either the main or alternate screen.
type DirectPlacement struct {
	HostID      uint32
	ImageID     uint32
	PlacementID uint32
	SynthID     uint32
	Gen         uint64
	Natural     bool
	Screen      int // 0 = main, 1 = alt
	Col         int
	Row         int
	Cols        int
	Rows        int
	OffsetX     int
	OffsetY     int
	SrcX        int
	SrcY        int
	SrcW        int
	SrcH        int
	ImgW        int
	ImgH        int
	Z           int
}

// GraphicsSnapshot is an immutable snapshot mapping pane virtual placeholder IDs
// to globally unique outer-host 24-bit image IDs.
type GraphicsSnapshot struct {
	virtualByImage map[uint32]uint32
	virtualByPair  map[gfxPair]uint32
}

type gfxPair struct {
	imageID     uint32
	placementID uint32
}

// LookupHostID resolves a pane (imageID, placementID) to its outer-host ID.
func (s *GraphicsSnapshot) LookupHostID(imageID, placementID uint32) (uint32, bool) {
	if s == nil {
		return 0, false
	}
	if placementID != 0 {
		if id, ok := s.virtualByPair[gfxPair{imageID: imageID, placementID: placementID}]; ok {
			return id, true
		}
	}
	id, ok := s.virtualByImage[imageID]
	return id, ok
}

// HostIDs returns the unique outer-host IDs referenced by active U=1 virtual placements.
func (s *GraphicsSnapshot) HostIDs() []uint32 {
	if s == nil || (len(s.virtualByImage) == 0 && len(s.virtualByPair) == 0) {
		return nil
	}
	seen := make(map[uint32]bool, len(s.virtualByImage)+len(s.virtualByPair))
	out := make([]uint32, 0, len(s.virtualByImage)+len(s.virtualByPair))
	for _, id := range s.virtualByImage {
		if id != 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range s.virtualByPair {
		if id != 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

type retainedImage struct {
	hostID       uint32
	paneID       uint32
	number       uint32
	transmitFmt  string
	compression  byte
	width        int
	height       int
	payload      []byte
	byteCost     int
	dataSize     int
	dataOffset   int
	isShm        bool
	shmName      string
	seq          uint64
	virtCols     int
	virtRows     int
	virtPlaceID  uint32
	hasVirtual   bool
	directActive bool
}

type kittyUploadState struct {
	active  bool
	params  kittyParams
	payload []byte
	total   int
}

type cursorAdvance struct {
	cols int
	rows int
}

type gfxSyncState struct {
	direct       []DirectPlacement
	directActive bool
	held         bool
	batches      []HostGraphicBatch
	droppedShm   []string
}

type kittyGraphics struct {
	enabled         bool
	shmEnabled      bool
	sink            GraphicsSink
	replyFn         func([]byte)
	images          map[uint32]*retainedImage // keyed by paneID
	hostToPane      map[uint32]uint32
	numberToPane    map[uint32]uint32
	virtualByImg    map[uint32]uint32
	virtualByPair   map[gfxPair]uint32
	direct          []DirectPlacement
	sync            gfxSyncState
	liveCur         [2]uv.Position
	inInternalReset bool
	margins         [2]marginState
	hookScrolledUp  int
	pendingCursor   []cursorAdvance
	retainedBytes   int
	upload          kittyUploadState
	droppedShm      []string
	nextLocalID     uint32
	nextSynthPlace  uint32
	nextDirectGen   uint64
	nextSeq         uint64
	pendingBatches  []HostGraphicBatch
	pendingReplies  [][]byte
	cellPxW         func() uint32
	cellPxH         func() uint32
}

func newKittyGraphics(enabled bool, sink GraphicsSink, pxW, pxH func() uint32) *kittyGraphics {
	return &kittyGraphics{
		enabled:       enabled,
		sink:          sink,
		images:        make(map[uint32]*retainedImage),
		hostToPane:    make(map[uint32]uint32),
		numberToPane:  make(map[uint32]uint32),
		virtualByImg:  make(map[uint32]uint32),
		virtualByPair: make(map[gfxPair]uint32),
		nextLocalID:   1,
		cellPxW:       pxW,
		cellPxH:       pxH,
	}
}

func (g *kittyGraphics) drainPending() (batches []HostGraphicBatch, replies [][]byte) {
	if len(g.pendingBatches) > 0 {
		batches = g.pendingBatches
		g.pendingBatches = nil
	}
	if len(g.droppedShm) > 0 {
		dropped := g.droppedShm
		g.droppedShm = nil
		if len(batches) > 0 {
			batches[len(batches)-1].DroppedShm = append(batches[len(batches)-1].DroppedShm, dropped...)
		} else {
			batches = []HostGraphicBatch{{Delete: true, DroppedShm: dropped}}
		}
	}
	if len(g.pendingReplies) > 0 {
		replies = g.pendingReplies
		g.pendingReplies = nil
	}
	return batches, replies
}

func (g *kittyGraphics) snapshot() *GraphicsSnapshot {
	if g == nil || (len(g.virtualByImg) == 0 && len(g.virtualByPair) == 0) {
		return nil
	}
	return &GraphicsSnapshot{
		virtualByImage: maps.Clone(g.virtualByImg),
		virtualByPair:  maps.Clone(g.virtualByPair),
	}
}

func (g *kittyGraphics) allocHostID() uint32 {
	if g.sink != nil {
		if id := g.sink.AllocHostID(); id != 0 {
			return id & 0x00FFFFFF
		}
	}
	id := g.nextLocalID
	g.nextLocalID++
	return id & 0x00FFFFFF
}

func (g *kittyGraphics) allocSynthPlaceID() uint32 {
	id := synthPlaceIDStart + (g.nextSynthPlace % synthPlaceIDSpan)
	g.nextSynthPlace++
	return id
}

func (g *kittyGraphics) liveCursor(emu *cvt.Emulator) uv.Position {
	scr := activeScreenIdx(emu)
	if !g.sync.held {
		pos := emu.CursorPosition()
		g.liveCur[scr] = pos
		return pos
	}
	return g.liveCur[scr]
}

func (g *kittyGraphics) queueBatchMeta(hostID uint32, payloadBytes int, data []byte, isDelete bool, hostShmName string) {
	if len(data) == 0 && hostShmName == "" {
		return
	}
	batch := HostGraphicBatch{
		HostID:       hostID,
		PayloadBytes: payloadBytes,
		Data:         data,
		Delete:       isDelete,
		HostShmName:  hostShmName,
	}
	if g.sync.held {
		g.sync.batches = append(g.sync.batches, batch)
		return
	}
	g.pendingBatches = append(g.pendingBatches, batch)
}

func (g *kittyGraphics) queueDeleteBatch(data []byte, hostID uint32) {
	if len(data) == 0 {
		return
	}
	g.queueBatchMeta(hostID, 0, data, true, "")
}

func (g *kittyGraphics) cancelPendingUpload(hostID uint32) bool {
	if hostID == 0 {
		return false
	}
	var c1, c2 bool
	g.pendingBatches, c1 = dropPendingForHost(g.pendingBatches, hostID)
	g.sync.batches, c2 = dropPendingForHost(g.sync.batches, hostID)
	return c1 || c2
}

func dropPendingForHost(batches []HostGraphicBatch, hostID uint32) ([]HostGraphicBatch, bool) {
	if len(batches) == 0 {
		return batches, false
	}
	canceled := false
	kept := batches[:0]
	for i := range batches {
		b := batches[i]
		if !b.Delete && b.HostID == hostID {
			if b.HostShmName != "" {
				_ = CleanupDroppedShm(b.HostShmName)
			}
			// Only cancel the caller's host d=I when the actual upload batch
			// (PayloadBytes > 0) was still pending and dropped here. Follow-up
			// batches (a=f/a=a/a=c, a=p,U=1, virtual d=i) carry PayloadBytes=0
			// and must still emit host d=I when the upload was already flushed.
			if b.PayloadBytes > 0 {
				canceled = true
			}
			continue
		}
		kept = append(kept, b)
	}
	return kept, canceled
}

func drainHeldForRelease(batches, dst []HostGraphicBatch) []HostGraphicBatch {
	for _, b := range batches {
		if b.Delete {
			dst = append(dst, b)
			continue
		}
		if b.HostShmName != "" {
			_ = CleanupDroppedShm(b.HostShmName)
		}
	}
	return dst
}

func (g *kittyGraphics) releaseAll() []HostGraphicBatch {
	// Preserve earlier Delete:true batches (e.g. d=I for already-removed images)
	// while immediately unlinking unflushed private hard-links from canceled uploads.
	var preserved []HostGraphicBatch
	preserved = drainHeldForRelease(g.pendingBatches, preserved)
	g.pendingBatches = nil
	preserved = drainHeldForRelease(g.sync.batches, preserved)
	g.sync.batches = nil
	if len(g.sync.droppedShm) > 0 {
		g.droppedShm = append(g.droppedShm, g.sync.droppedShm...)
		g.sync.droppedShm = nil
	}
	if len(g.images) == 0 {
		g.direct = nil
		g.upload = kittyUploadState{}
		if len(g.droppedShm) > 0 {
			dropped := g.droppedShm
			g.droppedShm = nil
			return append(preserved, HostGraphicBatch{Delete: true, ClearAll: true, DroppedShm: dropped})
		}
		return preserved
	}
	var buf []byte
	for _, img := range g.images {
		buf = AppendHostDeleteSeq(buf, img.hostID)
		if img.isShm && img.shmName != "" {
			g.droppedShm = append(g.droppedShm, img.shmName)
		}
	}
	dropped := g.droppedShm
	g.droppedShm = nil
	clear(g.images)
	clear(g.hostToPane)
	clear(g.numberToPane)
	clear(g.virtualByImg)
	clear(g.virtualByPair)
	g.direct = nil
	g.retainedBytes = 0
	g.upload = kittyUploadState{}
	return append(preserved, HostGraphicBatch{Data: buf, Delete: true, ClearAll: true, DroppedShm: dropped})
}

func (g *kittyGraphics) evictHostID(hostID uint32) bool {
	paneID, ok := g.hostToPane[hostID]
	if !ok {
		return false
	}
	g.removeImage(paneID)
	return true
}

func (g *kittyGraphics) removeImage(paneID uint32) {
	img, ok := g.images[paneID]
	if !ok {
		return
	}
	delete(g.images, paneID)
	delete(g.hostToPane, img.hostID)
	if img.number != 0 && g.numberToPane[img.number] == paneID {
		delete(g.numberToPane, img.number)
	}
	delete(g.virtualByImg, paneID)
	for k := range g.virtualByPair {
		if k.imageID == paneID {
			delete(g.virtualByPair, k)
		}
	}
	g.retainedBytes -= retainedByteCost(img)
	if g.retainedBytes < 0 {
		g.retainedBytes = 0
	}
	g.dropDirectForImage(paneID, 0)
	if img.isShm && img.shmName != "" {
		if g.sync.held {
			g.sync.droppedShm = append(g.sync.droppedShm, img.shmName)
		} else {
			g.droppedShm = append(g.droppedShm, img.shmName)
		}
	}
}

func retainedByteCost(img *retainedImage) int {
	if img == nil {
		return 0
	}
	if img.byteCost > 0 {
		return img.byteCost
	}
	return len(img.payload)
}

func (g *kittyGraphics) dropDirectForImage(paneID, placementID uint32) {
	kept := g.direct[:0]
	for i := range g.direct {
		if g.direct[i].ImageID == paneID && (placementID == 0 || g.direct[i].PlacementID == placementID) {
			continue
		}
		kept = append(kept, g.direct[i])
	}
	g.direct = kept
}

func (g *kittyGraphics) clearDirectOnScreen(screen int) {
	kept := g.direct[:0]
	for i := range g.direct {
		if g.direct[i].Screen != screen {
			kept = append(kept, g.direct[i])
		}
	}
	g.direct = kept
}

// AppendHostDeleteSeq appends a Kitty graphics delete sequence for hostID (d=I).
func AppendHostDeleteSeq(dst []byte, hostID uint32) []byte {
	return fmt.Appendf(dst, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", hostID)
}

// AppendHostDirectPlacementDeleteSeq appends a placement-only delete sequence (d=i[,p=]).
func AppendHostDirectPlacementDeleteSeq(dst []byte, hostID, placementID uint32) []byte {
	if placementID != 0 {
		return fmt.Appendf(dst, "\x1b_Ga=d,d=i,i=%d,p=%d,q=2\x1b\\", hostID, placementID)
	}
	return fmt.Appendf(dst, "\x1b_Ga=d,d=i,i=%d,q=2\x1b\\", hostID)
}

// AppendHostDirectPutSeq appends a Kitty graphics placement sequence (a=p) for dp.
func AppendHostDirectPutSeq(dst []byte, dp *DirectPlacement) []byte {
	var b strings.Builder
	b.WriteString("\x1b_Ga=p,q=2,i=")
	b.WriteString(strconv.FormatUint(uint64(dp.HostID), 10))
	if dp.PlacementID != 0 {
		b.WriteString(",p=")
		b.WriteString(strconv.FormatUint(uint64(dp.PlacementID), 10))
	}
	if !dp.Natural {
		if dp.Cols > 0 {
			b.WriteString(",c=")
			b.WriteString(strconv.Itoa(dp.Cols))
		}
		if dp.Rows > 0 {
			b.WriteString(",r=")
			b.WriteString(strconv.Itoa(dp.Rows))
		}
	}
	if dp.OffsetX > 0 {
		b.WriteString(",X=")
		b.WriteString(strconv.Itoa(dp.OffsetX))
	}
	if dp.OffsetY > 0 {
		b.WriteString(",Y=")
		b.WriteString(strconv.Itoa(dp.OffsetY))
	}
	if dp.SrcX > 0 {
		b.WriteString(",x=")
		b.WriteString(strconv.Itoa(dp.SrcX))
	}
	if dp.SrcY > 0 {
		b.WriteString(",y=")
		b.WriteString(strconv.Itoa(dp.SrcY))
	}
	if dp.SrcW > 0 {
		b.WriteString(",w=")
		b.WriteString(strconv.Itoa(dp.SrcW))
	}
	if dp.SrcH > 0 {
		b.WriteString(",h=")
		b.WriteString(strconv.Itoa(dp.SrcH))
	}
	if dp.Z != 0 {
		b.WriteString(",z=")
		b.WriteString(strconv.Itoa(dp.Z))
	}
	b.WriteString(",C=1\x1b\\")
	return append(dst, b.String()...)
}

func buildHostTransmitHeader(img *retainedImage, virtual bool, cols, rows int, placementID uint32) string {
	action := "t"
	if virtual {
		action = "T"
	}
	var b strings.Builder
	b.WriteString("\x1b_Ga=")
	b.WriteString(action)
	b.WriteString(",q=2,i=")
	b.WriteString(strconv.FormatUint(uint64(img.hostID), 10))
	if img.transmitFmt != "" {
		b.WriteString(",f=")
		b.WriteString(img.transmitFmt)
	}
	if img.compression != 0 {
		b.WriteString(",o=")
		b.WriteByte(img.compression)
	}
	if img.width > 0 {
		b.WriteString(",s=")
		b.WriteString(strconv.Itoa(img.width))
	}
	if img.height > 0 {
		b.WriteString(",v=")
		b.WriteString(strconv.Itoa(img.height))
	}
	if img.isShm {
		if img.dataSize > 0 {
			b.WriteString(",S=")
			b.WriteString(strconv.Itoa(img.dataSize))
		}
		if img.dataOffset > 0 {
			b.WriteString(",O=")
			b.WriteString(strconv.Itoa(img.dataOffset))
		}
	}
	if virtual {
		b.WriteString(",U=1")
		if placementID != 0 {
			b.WriteString(",p=")
			b.WriteString(strconv.FormatUint(uint64(placementID), 10))
		}
		if cols > 0 {
			b.WriteString(",c=")
			b.WriteString(strconv.Itoa(cols))
		}
		if rows > 0 {
			b.WriteString(",r=")
			b.WriteString(strconv.Itoa(rows))
		}
	}
	return b.String()
}

// buildHostTransmitSeq formats a host Kitty transmit APC, splitting base64 payloads
// larger than 4096 bytes into 4-byte-aligned m=1 .. m=0 chunks.
func buildHostTransmitSeq(img *retainedImage, virtual bool, cols, rows int, placementID uint32, shmEmitName string) []byte {
	hdr := buildHostTransmitHeader(img, virtual, cols, rows, placementID)
	if img.isShm {
		name := img.shmName
		if shmEmitName != "" {
			name = shmEmitName
		}
		var b strings.Builder
		b.WriteString(hdr)
		b.WriteString(",t=s;")
		b.WriteString(base64.StdEncoding.EncodeToString([]byte(name)))
		b.WriteString("\x1b\\")
		return []byte(b.String())
	}
	if len(img.payload) <= maxHostChunkB64 {
		var b strings.Builder
		b.WriteString(hdr)
		b.WriteByte(';')
		b.Write(img.payload)
		b.WriteString("\x1b\\")
		return []byte(b.String())
	}
	var out []byte
	for off := 0; off < len(img.payload); off += maxHostChunkB64 {
		end := min(off+maxHostChunkB64, len(img.payload))
		more := 0
		if end < len(img.payload) {
			more = 1
		}
		if off == 0 {
			out = append(out, hdr...)
			out = fmt.Appendf(out, ",m=%d;", more)
		} else {
			out = fmt.Appendf(out, "\x1b_Gm=%d;", more)
		}
		out = append(out, img.payload[off:end]...)
		out = append(out, "\x1b\\"...)
	}
	return out
}

// SetGraphicsConfig updates whether Kitty graphics are enabled and the GraphicsSink.
func (p *PaneVT) SetGraphicsConfig(enabled bool, sink GraphicsSink) {
	p.mu.Lock()
	var deletes []HostGraphicBatch
	if !enabled && p.gfx.enabled {
		p.gfx.endSyncSnapshot()
		deletes = p.gfx.releaseAll()
	}
	p.gfx.enabled = enabled
	p.gfx.sink = sink
	p.mu.Unlock()
	flushDeferredGraphics(sink, nil, deletes, nil)
}

// SetGraphicsShmEnabled toggles local POSIX shared-memory (t=s) passthrough.
// Never enable this for remote terminals.
func (p *PaneVT) SetGraphicsShmEnabled(enabled bool) {
	p.mu.Lock()
	p.gfx.shmEnabled = enabled
	p.mu.Unlock()
}

// SetGraphicsReplyHandler installs the callback that receives Kitty APC G client replies.
func (p *PaneVT) SetGraphicsReplyHandler(fn func([]byte)) {
	p.mu.Lock()
	p.gfx.replyFn = fn
	p.mu.Unlock()
}

// GraphicsSnapshot returns an immutable snapshot of virtual placeholder ID mappings.
func (p *PaneVT) GraphicsSnapshot() *GraphicsSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.gfx.snapshot()
}

func (p *PaneVT) graphicsSnapshotLocked() *GraphicsSnapshot {
	return p.gfx.snapshot()
}

// DirectPlacementsSnapshot returns a copy of currently visible direct placements.
// While DEC Mode 2026 sync is holding back the viewport, it returns the sync snapshot.
func (p *PaneVT) DirectPlacementsSnapshot() []DirectPlacement {
	p.mu.RLock()
	defer p.mu.RUnlock()
	src := p.gfx.direct
	if p.isSyncActiveLocked() && p.emu.ScrollOffset() == 0 && p.gfx.sync.directActive {
		src = p.gfx.sync.direct
	}
	if len(src) == 0 {
		return nil
	}
	return slices.Clone(src)
}

// RehydrateHostGraphics re-emits retained host image uploads (preserving
// virtual placeholder cols/rows/placementID metadata). For shm-backed images,
// it inspects the existing shm object and creates a fresh private hard-link on
// Linux (skipping silently if the source was already unlinked).
func (p *PaneVT) RehydrateHostGraphics() bool {
	p.mu.Lock()
	if !p.gfx.enabled || p.gfx.sink == nil || len(p.gfx.images) == 0 {
		p.mu.Unlock()
		return false
	}
	var batches []HostGraphicBatch
	for _, img := range p.gfx.images {
		emitShm := ""
		hostShm := ""
		if img.isShm {
			if _, err := inspectShmObject(img.shmName); err != nil {
				continue
			}
			if cloned, cerr := CloneLocalShmForHost(img.shmName); cerr == nil && cloned != "" && cloned != img.shmName {
				emitShm = cloned
				hostShm = cloned
			} else {
				emitShm = img.shmName
			}
		}
		seq := buildHostTransmitSeq(img, img.hasVirtual, img.virtCols, img.virtRows, img.virtPlaceID, emitShm)
		batches = append(batches, HostGraphicBatch{
			HostID:       img.hostID,
			PayloadBytes: retainedByteCost(img),
			Data:         seq,
			HostShmName:  hostShm,
		})
	}
	sink := p.gfx.sink
	p.mu.Unlock()
	if len(batches) == 0 {
		return false
	}
	flushDeferredGraphics(sink, nil, batches, nil)
	return true
}

// EvictHostGraphicsID drops retained metadata for hostID from this pane.
func (p *PaneVT) EvictHostGraphicsID(hostID uint32) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.gfx.evictHostID(hostID)
}

func remapKittyPlaceholderCell(cell *uv.Cell, snap *GraphicsSnapshot) {
	if snap == nil || !IsKittyPlaceholder(cell.Content) {
		return
	}
	paneImgID := colorToUint24(cell.Style.Fg)
	if _, _, idMSB := DecodeKittyPlaceholder(cell.Content); idMSB >= 0 && idMSB <= 255 {
		paneImgID |= uint32(idMSB) << 24
	}
	if paneImgID == 0 {
		return
	}
	var placementID uint32
	if cell.Style.UnderlineColor != nil {
		placementID = colorToUint24(cell.Style.UnderlineColor)
	}
	hostID, ok := snap.LookupHostID(paneImgID, placementID)
	if !ok || hostID == 0 {
		return
	}
	cell.Style.Fg = color.RGBA{
		R: uint8((hostID >> 16) & 0xFF),
		G: uint8((hostID >> 8) & 0xFF),
		B: uint8(hostID & 0xFF),
		A: 0xFF,
	}
	cell.Content = ReplaceKittyPlaceholderIDMSB(cell.Content, hostID)
}

func colorToUint24(c color.Color) uint32 {
	if c == nil {
		return 0
	}
	if idx, ok := c.(ansi.BasicColor); ok {
		return uint32(idx)
	}
	if idx, ok := c.(ansi.IndexedColor); ok {
		return uint32(idx)
	}
	r, g, b, a := c.RGBA()
	if a == 0 {
		return 0
	}
	return ((r >> 8) << 16) | ((g >> 8) << 8) | (b >> 8)
}
