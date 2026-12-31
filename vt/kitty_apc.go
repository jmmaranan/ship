package vt

import (
	"bytes"
	"encoding/base64"
	"strconv"
	"strings"

	"charm.land/cvt"
)

type kittyParams struct {
	action          byte
	format          string
	compression     byte
	transType       byte
	deleteKey       byte
	imageID         uint32
	number          uint32
	placement       uint32
	width           int
	height          int
	cols            int
	rows            int
	offsetX         int
	offsetY         int
	srcX            int
	srcY            int
	srcW            int
	srcH            int
	dataSize        int
	dataOffset      int
	z               int
	more            int
	quiet           int
	virtual         bool
	doNotMoveCursor bool
	rawHdr          []byte
}

func parseKittyHeader(hdr []byte) kittyParams {
	// Per Kitty Graphics Protocol, omitted a= defaults to 't' (transmit only).
	p := kittyParams{action: 't', transType: 'd', deleteKey: 'a', rawHdr: bytes.Clone(hdr)}
	for _, field := range bytes.Split(hdr, []byte{','}) {
		k, v, ok := bytes.Cut(field, []byte{'='})
		if !ok || len(k) != 1 {
			continue
		}
		applyKittyParam(&p, k[0], string(v))
	}
	return p
}

func applyKittyParam(p *kittyParams, key byte, val string) {
	switch key {
	case 'a':
		if val != "" {
			p.action = val[0]
		}
	case 'f':
		p.format = val
	case 'o':
		if val != "" {
			p.compression = val[0]
		}
	case 't':
		if val != "" {
			p.transType = val[0]
		}
	case 'd':
		if val != "" {
			p.deleteKey = val[0]
		}
	case 'i':
		p.imageID = parseUint32(val)
	case 'I':
		p.number = parseUint32(val)
	case 'p':
		p.placement = parseUint32(val)
	case 'U':
		p.virtual = val == "1"
	case 'C':
		p.doNotMoveCursor = val == "1"
	default:
		applyKittyIntParam(p, key, val)
	}
}

func applyKittyIntParam(p *kittyParams, key byte, val string) {
	n, err := strconv.Atoi(val)
	if err != nil {
		return
	}
	if applyKittyExtraIntParam(p, key, n) {
		return
	}
	switch key {
	case 's':
		p.width = max(n, 0)
	case 'v':
		p.height = max(n, 0)
	case 'c':
		p.cols = max(n, 0)
	case 'r':
		p.rows = max(n, 0)
	case 'X':
		p.offsetX = max(n, 0)
	case 'Y':
		p.offsetY = max(n, 0)
	case 'x':
		p.srcX = max(n, 0)
	case 'y':
		p.srcY = max(n, 0)
	case 'w':
		p.srcW = max(n, 0)
	case 'h':
		p.srcH = max(n, 0)
	}
}

func applyKittyExtraIntParam(p *kittyParams, key byte, n int) bool {
	switch key {
	case 'S':
		p.dataSize = max(n, 0)
	case 'O':
		p.dataOffset = max(n, 0)
	case 'z':
		p.z = n
	case 'm':
		p.more = n
	case 'q':
		p.quiet = n
	default:
		return false
	}
	return true
}

func parseUint32(s string) uint32 {
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(v)
}

// handleApc consumes Kitty Graphics APC G payloads, replacing cvt's heap PNG decoder.
func (g *kittyGraphics) handleApc(emu *cvt.Emulator, data []byte) bool {
	if len(data) == 0 || data[0] != 'G' {
		return false
	}
	if !g.enabled {
		return true
	}
	hdr, payload, _ := bytes.Cut(data[1:], []byte{';'})
	kp := parseKittyHeader(hdr)
	if kp.more == 1 || g.upload.active {
		return g.handleChunk(&kp, payload, emu)
	}
	g.dispatchKitty(&kp, payload, emu)
	return true
}

func isChunkContinuation(kp, active *kittyParams) bool {
	if active == nil {
		return true
	}
	if hasKittyKey(kp.rawHdr, 'a') && kp.action != active.action {
		return false
	}
	for _, k := range [...]byte{'f', 's', 'v', 't'} {
		if hasKittyKey(kp.rawHdr, k) {
			return false
		}
	}
	if kp.imageID != 0 && kp.imageID != active.imageID {
		return false
	}
	if kp.number != 0 && kp.number != active.number {
		return false
	}
	return true
}

func hasKittyKey(rawHdr []byte, key byte) bool {
	for _, field := range bytes.Split(rawHdr, []byte{','}) {
		k, _, ok := bytes.Cut(field, []byte{'='})
		if ok && len(k) == 1 && k[0] == key {
			return true
		}
	}
	return false
}

func (g *kittyGraphics) handleChunk(kp *kittyParams, payload []byte, emu *cvt.Emulator) bool {
	if g.upload.active && !isChunkContinuation(kp, &g.upload.params) {
		// Different command or image ID interrupts and aborts the stale chunked upload.
		g.upload = kittyUploadState{}
		if kp.more != 1 {
			g.dispatchKitty(kp, payload, emu)
			return true
		}
	}
	if !g.upload.active {
		g.upload = kittyUploadState{active: true, params: *kp}
	}
	if g.upload.total+len(payload) > maxKittyChunkBytes {
		errParams := g.upload.params
		g.upload = kittyUploadState{}
		g.sendReply(&errParams, "EINVAL:payload exceeds 8 MiB limit")
		return true
	}
	g.upload.payload = append(g.upload.payload, payload...)
	g.upload.total += len(payload)
	if kp.more == 0 {
		final := g.upload.params
		data := g.upload.payload
		g.upload = kittyUploadState{}
		g.dispatchKitty(&final, data, emu)
	}
	return true
}

func (g *kittyGraphics) dispatchKitty(kp *kittyParams, payload []byte, emu *cvt.Emulator) {
	switch kp.action {
	case 'q':
		g.handleQuery(kp, payload)
	case 't', 'T':
		g.handleTransmit(kp, payload, emu)
	case 'p':
		g.handlePut(kp, emu)
	case 'd':
		g.handleDelete(kp, emu)
	case 'f', 'a', 'c':
		g.handleAnimForward(kp, payload)
	default:
		g.sendReply(kp, "OK")
	}
}

func (g *kittyGraphics) handleQuery(kp *kittyParams, payload []byte) {
	switch kp.transType {
	case 'd':
		g.sendReply(kp, "OK")
	case 's':
		if !g.shmEnabled {
			g.sendReply(kp, "ENOENT:shm passthrough disabled")
			return
		}
		name, err := decodeShmName(payload)
		if err != nil {
			g.sendReply(kp, "EINVAL:"+err.Error())
			return
		}
		if _, err = inspectShmObject(name); err != nil {
			g.sendReply(kp, "ENOENT:"+err.Error())
			return
		}
		_ = CleanupDroppedShm(name)
		g.sendReply(kp, "OK")
	case 't':
		if !g.shmEnabled {
			g.sendReply(kp, "ENOTSUP:file transmission not supported")
			return
		}
		dir, base, err := decodeTmpImagePath(payload)
		if err != nil {
			g.sendReply(kp, "EINVAL:"+err.Error())
			return
		}
		if _, err = readAndUnlinkTempImage(dir, base, kp.dataOffset, kp.dataSize, maxKittyChunkBytes); err != nil {
			g.sendReply(kp, "ENOENT:"+err.Error())
			return
		}
		g.sendReply(kp, "OK")
	case 'f':
		g.sendReply(kp, "ENOTSUP:file transmission not supported")
	default:
		g.sendReply(kp, "EINVAL:unknown transmission medium")
	}
}

func (g *kittyGraphics) resolvePaneID(kp *kittyParams) uint32 {
	if kp.imageID != 0 {
		return kp.imageID
	}
	if kp.number != 0 {
		if id, ok := g.numberToPane[kp.number]; ok {
			return id
		}
	}
	return g.allocHostID()
}

func (g *kittyGraphics) handleTransmit(kp *kittyParams, payload []byte, emu *cvt.Emulator) {
	paneID := g.resolvePaneID(kp)
	img := &retainedImage{
		hostID:      g.allocHostID(),
		paneID:      paneID,
		number:      kp.number,
		transmitFmt: kp.format,
		compression: kp.compression,
		width:       kp.width,
		height:      kp.height,
	}
	if errMsg := g.populateImagePayload(img, kp, payload); errMsg != "" {
		g.sendReply(kp, errMsg)
		return
	}
	emitShm, hostShm, errMsg := prepareTransmitShm(img)
	if errMsg != "" {
		g.sendReply(kp, errMsg)
		return
	}
	isVirt := kp.action == 'T' && kp.virtual
	if isVirt {
		img.hasVirtual = true
		img.virtCols = kp.cols
		img.virtRows = kp.rows
		img.virtPlaceID = kp.placement
	}
	g.storeRetainedImage(img)
	if isVirt {
		g.virtualByImg[paneID] = img.hostID
		if kp.placement != 0 {
			g.virtualByPair[gfxPair{imageID: paneID, placementID: kp.placement}] = img.hostID
		}
	}
	cols, rows := kp.cols, kp.rows
	if kp.action == 'T' && !kp.virtual {
		cols, rows = g.resolvePlacementCells(kp, img, g.cellPxW(), g.cellPxH())
	}
	seq := buildHostTransmitSeq(img, isVirt, cols, rows, kp.placement, emitShm)
	g.queueBatchMeta(img.hostID, max(retainedByteCost(img), 1), seq, false, hostShm)
	if kp.action == 'T' && !kp.virtual {
		img.directActive = true
		g.recordDirectPlacement(kp, img, cols, rows, emu)
		if !kp.doNotMoveCursor {
			g.queueCursorAdvance(cols, rows)
		}
	}
	g.sendReply(kp, "OK")
}

func prepareTransmitShm(img *retainedImage) (emitShm, hostShm, errMsg string) {
	if !img.isShm {
		return "", "", ""
	}
	cloned, cerr := CloneLocalShmForHost(img.shmName)
	switch {
	case cerr == nil && cloned != "" && cloned != img.shmName:
		return cloned, cloned, ""
	case cerr != nil && strings.Contains(cerr.Error(), "unsupported"):
		return img.shmName, "", ""
	case cerr != nil:
		return "", "", "ENOENT:" + cerr.Error()
	default:
		return img.shmName, "", ""
	}
}

func (g *kittyGraphics) populateImagePayload(img *retainedImage, kp *kittyParams, payload []byte) string {
	switch kp.transType {
	case 's':
		return g.populateShmPayload(img, kp, payload)
	case 't':
		return g.populateTmpPayload(img, kp, payload)
	case 'f':
		return "ENOTSUP:file transmission not supported"
	case 'd':
	default:
		return "EINVAL:unknown transmission medium"
	}
	if len(payload) == 0 {
		return "EINVAL:empty image payload"
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(payload)))
	if err != nil {
		return "EINVAL:invalid base64 payload"
	}
	if img.transmitFmt == "100" && img.compression == 0 && img.width == 0 {
		if w, h, ok := parsePNGDimensions(raw); ok {
			img.width, img.height = w, h
		}
	}
	img.payload = append([]byte(nil), payload...)
	img.byteCost = len(img.payload)
	return ""
}

func (g *kittyGraphics) populateTmpPayload(img *retainedImage, kp *kittyParams, payload []byte) string {
	if !g.shmEnabled {
		return "ENOTSUP:file transmission not supported"
	}
	dir, base, err := decodeTmpImagePath(payload)
	if err != nil {
		return "EINVAL:" + err.Error()
	}
	raw, err := readAndUnlinkTempImage(dir, base, kp.dataOffset, kp.dataSize, maxKittyChunkBytes)
	if err != nil {
		return "ENOENT:" + err.Error()
	}
	if img.transmitFmt == "100" && img.compression == 0 && img.width == 0 {
		if w, h, ok := parsePNGDimensions(raw); ok {
			img.width, img.height = w, h
		}
	}
	img.payload = []byte(base64.StdEncoding.EncodeToString(raw))
	img.byteCost = len(img.payload)
	return ""
}

func (g *kittyGraphics) populateShmPayload(img *retainedImage, kp *kittyParams, payload []byte) string {
	if !g.shmEnabled {
		return "ENOENT:shm passthrough disabled"
	}
	name, err := decodeShmName(payload)
	if err != nil {
		return "EINVAL:" + err.Error()
	}
	info, err := inspectShmObject(name)
	if err != nil {
		return "ENOENT:" + err.Error()
	}
	if (kp.dataOffset > 0 || kp.dataSize > 0) && info.Size > 0 {
		off, sz := int64(kp.dataOffset), int64(kp.dataSize)
		if off > info.Size || sz > info.Size-off {
			return "EINVAL:shm offset/size exceeds object bounds"
		}
	}
	img.isShm = true
	img.shmName = info.Name
	img.dataSize = kp.dataSize
	img.dataOffset = kp.dataOffset
	if info.IsPNG && img.width == 0 {
		img.width, img.height = info.Width, info.Height
	}
	switch {
	case kp.dataSize > 0:
		img.byteCost = min(kp.dataSize, maxRetainedBytes)
	case info.Size > 0:
		img.byteCost = int(min(info.Size, int64(maxRetainedBytes)))
	case img.width > 0 && img.height > 0:
		img.byteCost = img.width * img.height * 4
	}
	return ""
}

func (g *kittyGraphics) isImagePlaced(paneID uint32, img *retainedImage) bool {
	return img.hasVirtual || g.hasDirectForImage(paneID)
}

func (g *kittyGraphics) pickEvictionCandidate() (uint32, *retainedImage) {
	var oldestUnplacedID, oldestPlacedID uint32
	var oldestUnplaced, oldestPlaced *retainedImage
	for id, cand := range g.images {
		if !g.isImagePlaced(id, cand) {
			if oldestUnplaced == nil || cand.seq < oldestUnplaced.seq {
				oldestUnplacedID, oldestUnplaced = id, cand
			}
			continue
		}
		if oldestPlaced == nil || cand.seq < oldestPlaced.seq {
			oldestPlacedID, oldestPlaced = id, cand
		}
	}
	if oldestUnplaced != nil {
		return oldestUnplacedID, oldestUnplaced
	}
	return oldestPlacedID, oldestPlaced
}

func (g *kittyGraphics) storeRetainedImage(img *retainedImage) {
	if old, exists := g.images[img.paneID]; exists {
		if !g.cancelPendingUpload(old.hostID) {
			g.queueDeleteBatch(AppendHostDeleteSeq(nil, old.hostID), old.hostID)
		}
		g.removeImage(img.paneID)
	}
	cost := retainedByteCost(img)
	for len(g.images) >= maxRetainedImages || g.retainedBytes+cost > maxRetainedBytes {
		oldestID, oldest := g.pickEvictionCandidate()
		if oldest == nil {
			break
		}
		if !g.cancelPendingUpload(oldest.hostID) {
			g.queueDeleteBatch(AppendHostDeleteSeq(nil, oldest.hostID), oldest.hostID)
		}
		g.removeImage(oldestID)
	}
	g.nextSeq++
	img.seq = g.nextSeq
	g.images[img.paneID] = img
	g.hostToPane[img.hostID] = img.paneID
	if img.number != 0 {
		g.numberToPane[img.number] = img.paneID
	}
	g.retainedBytes += cost
}

func (g *kittyGraphics) lookupImageForOp(kp *kittyParams) (*retainedImage, uint32, bool) {
	if kp.imageID != 0 {
		img, ok := g.images[kp.imageID]
		return img, kp.imageID, ok
	}
	if kp.number != 0 {
		if paneID, ok := g.numberToPane[kp.number]; ok {
			img, exists := g.images[paneID]
			return img, paneID, exists
		}
	}
	return nil, 0, false
}

func (g *kittyGraphics) handlePut(kp *kittyParams, emu *cvt.Emulator) {
	img, paneID, ok := g.lookupImageForOp(kp)
	if !ok {
		g.sendReply(kp, "ENOENT:image not found")
		return
	}
	cols, rows := g.resolvePlacementCells(kp, img, g.cellPxW(), g.cellPxH())
	if kp.virtual {
		img.hasVirtual = true
		img.virtCols, img.virtRows, img.virtPlaceID = cols, rows, kp.placement
		g.virtualByImg[paneID] = img.hostID
		if kp.placement != 0 {
			g.virtualByPair[gfxPair{imageID: paneID, placementID: kp.placement}] = img.hostID
		}
		seq := appendHostVirtualPutSeq(img.hostID, kp, cols, rows)
		g.queueBatchMeta(img.hostID, 0, seq, false, "")
		g.sendReply(kp, "OK")
		return
	}
	img.directActive = true
	g.recordDirectPlacement(kp, img, cols, rows, emu)
	if !kp.doNotMoveCursor {
		g.queueCursorAdvance(cols, rows)
	}
	g.sendReply(kp, "OK")
}

func appendHostVirtualPutSeq(hostID uint32, kp *kittyParams, cols, rows int) []byte {
	var b strings.Builder
	b.WriteString("\x1b_Ga=p,U=1,q=2,i=")
	b.WriteString(strconv.FormatUint(uint64(hostID), 10))
	if kp.placement != 0 {
		b.WriteString(",p=")
		b.WriteString(strconv.FormatUint(uint64(kp.placement), 10))
	}
	if cols > 0 {
		b.WriteString(",c=")
		b.WriteString(strconv.Itoa(cols))
	}
	if rows > 0 {
		b.WriteString(",r=")
		b.WriteString(strconv.Itoa(rows))
	}
	appendVirtualCropAndZ(&b, kp)
	b.WriteString("\x1b\\")
	return []byte(b.String())
}

func appendVirtualCropAndZ(b *strings.Builder, kp *kittyParams) {
	pairs := [...]struct {
		key byte
		val int
	}{
		{'x', kp.srcX},
		{'y', kp.srcY},
		{'w', kp.srcW},
		{'h', kp.srcH},
		{'X', kp.offsetX},
		{'Y', kp.offsetY},
		{'z', kp.z},
	}
	for _, p := range pairs {
		if p.val != 0 {
			b.WriteByte(',')
			b.WriteByte(p.key)
			b.WriteByte('=')
			b.WriteString(strconv.Itoa(p.val))
		}
	}
}

func (g *kittyGraphics) recordDirectPlacement(kp *kittyParams, img *retainedImage, cols, rows int, emu *cvt.Emulator) {
	g.nextDirectGen++
	pos := g.liveCursor(emu)
	dp := DirectPlacement{
		HostID:      img.hostID,
		ImageID:     img.paneID,
		PlacementID: kp.placement,
		Gen:         g.nextDirectGen,
		Natural:     kp.cols == 0 && kp.rows == 0,
		Screen:      activeScreenIdx(emu),
		Col:         pos.X,
		Row:         pos.Y,
		Cols:        cols,
		Rows:        rows,
		OffsetX:     kp.offsetX,
		OffsetY:     kp.offsetY,
		SrcX:        kp.srcX,
		SrcY:        kp.srcY,
		SrcW:        kp.srcW,
		SrcH:        kp.srcH,
		ImgW:        img.width,
		ImgH:        img.height,
		Z:           kp.z,
	}
	if kp.placement == 0 {
		dp.SynthID = g.allocSynthPlaceID()
	}
	if kp.placement != 0 {
		for i := range g.direct {
			if g.direct[i].ImageID == img.paneID && g.direct[i].PlacementID == kp.placement && g.direct[i].Screen == dp.Screen {
				g.direct[i] = dp
				return
			}
		}
	}
	if len(g.direct) >= maxDirectPlacements {
		g.direct = g.direct[1:]
	}
	g.direct = append(g.direct, dp)
}
