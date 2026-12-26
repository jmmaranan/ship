package vt

import (
	"bytes"
	"encoding/base64"
	"fmt"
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
	case 'z':
		p.z = n
	case 'm':
		p.more = n
	case 'q':
		p.quiet = n
	}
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

func (g *kittyGraphics) handleChunk(kp *kittyParams, payload []byte, emu *cvt.Emulator) bool {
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
		g.sendReply(kp, "OK")
	case 'f', 't':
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
	seq := buildHostTransmitSeq(img, isVirt, cols, rows, kp.placement)
	g.queueBatchMeta(img.hostID, len(img.payload), seq, false)
	if kp.action == 'T' && !kp.virtual {
		img.directActive = true
		g.recordDirectPlacement(kp, img, cols, rows, emu)
		if !kp.doNotMoveCursor {
			g.queueCursorAdvance(cols, rows)
		}
	}
	g.sendReply(kp, "OK")
}

func (g *kittyGraphics) populateImagePayload(img *retainedImage, kp *kittyParams, payload []byte) string {
	switch kp.transType {
	case 's':
		return g.populateShmPayload(img, payload)
	case 'f', 't':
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
	return ""
}

func (g *kittyGraphics) populateShmPayload(img *retainedImage, payload []byte) string {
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
	img.isShm = true
	img.shmName = info.Name
	if info.IsPNG && img.width == 0 {
		img.width, img.height = info.Width, info.Height
	}
	// Keep a base64 backup when within budget so LRU tracks real byte cost and
	// RehydrateHostGraphics can fall back to t=d if the host already shm_unlinked.
	if info.Size > 0 && info.Size <= maxKittyChunkBytes {
		if raw, rErr := readShmObject(info.Name, maxKittyChunkBytes); rErr == nil && len(raw) > 0 {
			img.payload = []byte(base64.StdEncoding.EncodeToString(raw))
		}
	}
	return ""
}

func (g *kittyGraphics) storeRetainedImage(img *retainedImage) {
	if old, exists := g.images[img.paneID]; exists {
		g.queueBatchMeta(old.hostID, 0, AppendHostDeleteSeq(nil, old.hostID), true)
		g.removeImage(img.paneID)
	}
	for len(g.images) >= maxRetainedImages || g.retainedBytes+len(img.payload) > maxRetainedBytes {
		var oldestID uint32
		var oldest *retainedImage
		for id, cand := range g.images {
			if oldest == nil || cand.seq < oldest.seq {
				oldestID = id
				oldest = cand
			}
		}
		if oldest == nil {
			break
		}
		g.queueBatchMeta(oldest.hostID, 0, AppendHostDeleteSeq(nil, oldest.hostID), true)
		g.removeImage(oldestID)
	}
	g.nextSeq++
	img.seq = g.nextSeq
	g.images[img.paneID] = img
	g.hostToPane[img.hostID] = img.paneID
	if img.number != 0 {
		g.numberToPane[img.number] = img.paneID
	}
	g.retainedBytes += len(img.payload)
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
		seq := []byte("\x1b_Ga=p,U=1,q=2,i=" + strconv.FormatUint(uint64(img.hostID), 10) +
			",p=" + strconv.FormatUint(uint64(kp.placement), 10) +
			",c=" + strconv.Itoa(cols) + ",r=" + strconv.Itoa(rows) + "\x1b\\")
		g.queueBatch(seq, false)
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

func (g *kittyGraphics) recordDirectPlacement(kp *kittyParams, img *retainedImage, cols, rows int, emu *cvt.Emulator) {
	pos := emu.CursorPosition()
	dp := DirectPlacement{
		HostID:      img.hostID,
		ImageID:     img.paneID,
		PlacementID: kp.placement,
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

func (g *kittyGraphics) handleDelete(kp *kittyParams, emu *cvt.Emulator) {
	switch kp.deleteKey {
	case 'A':
		g.pendingBatches = append(g.pendingBatches, g.releaseAll()...)
	case 'a':
		// Lowercase 'a': remove placements only, retaining uploaded images.
		var buf []byte
		for _, img := range g.images {
			buf = AppendHostDirectPlacementDeleteSeq(buf, img.hostID, 0)
			img.directActive = false
			img.hasVirtual = false
		}
		clear(g.virtualByImg)
		clear(g.virtualByPair)
		g.direct = nil
		g.queueBatch(buf, true)
	case 'I', 'N':
		if img, paneID, ok := g.lookupImageForOp(kp); ok {
			g.queueBatch(AppendHostDeleteSeq(nil, img.hostID), true)
			g.removeImage(paneID)
		}
	case 'i', 'n', 'p', 'P', 'c', 'C', 'z', 'Z':
		g.handleScopedDelete(kp, emu)
	}
	// Per Kitty Graphics Protocol (and cvt), a=d never emits a client reply.
}

func (g *kittyGraphics) handleScopedDelete(kp *kittyParams, emu *cvt.Emulator) {
	if kp.imageID == 0 && kp.number == 0 {
		g.handlePositionalOrZDelete(kp, emu)
		return
	}
	img, paneID, ok := g.lookupImageForOp(kp)
	if !ok {
		return
	}
	uppercase := kp.deleteKey >= 'A' && kp.deleteKey <= 'Z'
	g.queueBatch(AppendHostDirectPlacementDeleteSeq(nil, img.hostID, kp.placement), true)
	g.dropDirectForImage(paneID, kp.placement)
	if kp.placement != 0 {
		delete(g.virtualByPair, gfxPair{imageID: paneID, placementID: kp.placement})
	} else {
		delete(g.virtualByImg, paneID)
		img.hasVirtual = false
	}
	if uppercase && !img.hasVirtual && !g.hasDirectForImage(paneID) {
		g.queueBatch(AppendHostDeleteSeq(nil, img.hostID), true)
		g.removeImage(paneID)
	}
}

func (g *kittyGraphics) handlePositionalOrZDelete(kp *kittyParams, emu *cvt.Emulator) {
	scr := activeScreenIdx(emu)
	pos := emu.CursorPosition()
	uppercase := kp.deleteKey >= 'A' && kp.deleteKey <= 'Z'
	var removed []DirectPlacement
	kept := g.direct[:0]
	for i := range g.direct {
		if g.direct[i].Screen == scr && matchDeleteSelector(kp, &g.direct[i], pos.X, pos.Y) {
			removed = append(removed, g.direct[i])
			continue
		}
		kept = append(kept, g.direct[i])
	}
	g.direct = kept
	for i := range removed {
		dp := &removed[i]
		g.queueBatch(AppendHostDirectPlacementDeleteSeq(nil, dp.HostID, dp.PlacementID), true)
		if !uppercase {
			continue
		}
		if img, ok := g.images[dp.ImageID]; ok && !img.hasVirtual && !g.hasDirectForImage(dp.ImageID) {
			g.queueBatch(AppendHostDeleteSeq(nil, img.hostID), true)
			g.removeImage(dp.ImageID)
		}
	}
}

func matchDeleteSelector(kp *kittyParams, dp *DirectPlacement, curX, curY int) bool {
	switch kp.deleteKey {
	case 'c', 'C':
		return curX >= dp.Col && curX < dp.Col+max(dp.Cols, 1) && curY >= dp.Row && curY < dp.Row+max(dp.Rows, 1)
	case 'p', 'P':
		tx, ty := kp.srcX-1, kp.srcY-1
		return tx >= dp.Col && tx < dp.Col+max(dp.Cols, 1) && ty >= dp.Row && ty < dp.Row+max(dp.Rows, 1)
	case 'z', 'Z':
		return dp.Z == kp.z
	default:
		return false
	}
}

func (g *kittyGraphics) hasDirectForImage(paneID uint32) bool {
	for i := range g.direct {
		if g.direct[i].ImageID == paneID {
			return true
		}
	}
	return false
}

func (g *kittyGraphics) handleAnimForward(kp *kittyParams, payload []byte) {
	img, _, ok := g.lookupImageForOp(kp)
	if !ok {
		g.sendReply(kp, "ENOENT:image not found")
		return
	}
	// Forward frame/animation keys verbatim while stripping i=/I=/q=/m=, rewriting hostID, forcing q=2,
	// and chunking payloads > 4096 bytes.
	hdr, frameVal := filterAnimHeader(kp.rawHdr, img.hostID)
	if len(payload) <= maxHostChunkB64 {
		var out []byte
		out = append(out, hdr...)
		if len(payload) > 0 {
			out = append(out, ';')
			out = append(out, payload...)
		}
		out = append(out, "\x1b\\"...)
		g.queueBatch(out, false)
		g.sendReply(kp, "OK")
		return
	}
	var out []byte
	for off := 0; off < len(payload); off += maxHostChunkB64 {
		end := min(off+maxHostChunkB64, len(payload))
		more := 0
		if end < len(payload) {
			more = 1
		}
		if off == 0 {
			out = append(out, hdr...)
			out = fmt.Appendf(out, ",m=%d;", more)
		} else {
			out = appendAnimContinuationHeader(out, kp.action, img.hostID, frameVal, more)
		}
		out = append(out, payload[off:end]...)
		out = append(out, "\x1b\\"...)
	}
	g.queueBatch(out, false)
	g.sendReply(kp, "OK")
}

func filterAnimHeader(rawHdr []byte, hostID uint32) (hdr, frameVal []byte) {
	var b strings.Builder
	b.WriteString("\x1b_G")
	first := true
	for _, field := range bytes.Split(rawHdr, []byte{','}) {
		k, v, hasEq := bytes.Cut(field, []byte{'='})
		if !hasEq || len(k) != 1 || k[0] == 'i' || k[0] == 'I' || k[0] == 'q' || k[0] == 'm' {
			continue
		}
		if k[0] == 'r' {
			frameVal = v
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.Write(field)
	}
	if !first {
		b.WriteByte(',')
	}
	b.WriteString("q=2,i=")
	b.WriteString(strconv.FormatUint(uint64(hostID), 10))
	return []byte(b.String()), frameVal
}

func appendAnimContinuationHeader(out []byte, action byte, hostID uint32, frameVal []byte, more int) []byte {
	out = fmt.Appendf(out, "\x1b_Ga=%c,q=2,i=%d", action, hostID)
	if len(frameVal) > 0 {
		out = append(out, ",r="...)
		out = append(out, frameVal...)
	}
	return fmt.Appendf(out, ",m=%d;", more)
}

func (g *kittyGraphics) sendReply(kp *kittyParams, msg string) {
	// Per Kitty protocol, suppress replies when neither image ID (i=) nor number (I=) was given.
	if kp.imageID == 0 && kp.number == 0 {
		return
	}
	isErr := msg != "OK"
	if kp.quiet == 2 || (kp.quiet == 1 && !isErr) {
		return
	}
	var b strings.Builder
	b.WriteString("\x1b_G")
	first := true
	if kp.imageID != 0 {
		b.WriteString("i=")
		b.WriteString(strconv.FormatUint(uint64(kp.imageID), 10))
		first = false
	}
	if kp.number != 0 {
		if !first {
			b.WriteByte(',')
		}
		b.WriteString("I=")
		b.WriteString(strconv.FormatUint(uint64(kp.number), 10))
	}
	if kp.placement != 0 {
		b.WriteString(",p=")
		b.WriteString(strconv.FormatUint(uint64(kp.placement), 10))
	}
	b.WriteByte(';')
	b.WriteString(msg)
	b.WriteString("\x1b\\")
	g.pendingReplies = append(g.pendingReplies, []byte(b.String()))
}
