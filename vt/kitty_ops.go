package vt

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"charm.land/cvt"
)

func (g *kittyGraphics) handleDelete(kp *kittyParams, emu *cvt.Emulator) {
	switch kp.deleteKey {
	case 'A':
		batches := g.releaseAll()
		if g.sync.held {
			g.sync.batches = append(g.sync.batches, batches...)
		} else {
			g.pendingBatches = append(g.pendingBatches, batches...)
		}
	case 'a':
		// Lowercase 'a': remove placements only, retaining uploaded images.
		// Direct placement removals are diffed by tui.computePlacementDiff
		// (preDeletes before postPuts); only U=1 virtual deletes go into preGfxBytes.
		for _, img := range g.images {
			if img.hasVirtual {
				g.queueBatchMeta(img.hostID, 0, AppendHostDirectPlacementDeleteSeq(nil, img.hostID, 0), false, "")
			}
			img.directActive = false
			img.hasVirtual = false
		}
		clear(g.virtualByImg)
		clear(g.virtualByPair)
		g.direct = nil
	case 'I', 'N':
		if kp.placement != 0 {
			g.handleScopedDelete(kp, emu)
			break
		}
		if img, paneID, ok := g.lookupImageForOp(kp); ok {
			if !g.cancelPendingUpload(img.hostID) {
				g.queueDeleteBatch(AppendHostDeleteSeq(nil, img.hostID), img.hostID)
			}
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
	g.dropDirectForImage(paneID, kp.placement)
	var wasVirt bool
	if kp.placement != 0 {
		pair := gfxPair{imageID: paneID, placementID: kp.placement}
		_, wasVirt = g.virtualByPair[pair]
		delete(g.virtualByPair, pair)
	} else {
		_, hasImg := g.virtualByImg[paneID]
		wasVirt = img.hasVirtual || hasImg
		delete(g.virtualByImg, paneID)
		img.hasVirtual = false
	}
	// Direct placement deletes are emitted by tui.computePlacementDiff as preDeletes.
	// Only U=1 virtual deletes emit into preGfxBytes (Delete:false) to stay ordered before a=p,U=1.
	if wasVirt {
		g.queueBatchMeta(img.hostID, 0, AppendHostDirectPlacementDeleteSeq(nil, img.hostID, kp.placement), false, "")
	}
	if uppercase && !img.hasVirtual && !g.hasDirectForImage(paneID) {
		if !g.cancelPendingUpload(img.hostID) {
			g.queueDeleteBatch(AppendHostDeleteSeq(nil, img.hostID), img.hostID)
		}
		g.removeImage(paneID)
	}
}

func (g *kittyGraphics) handlePositionalOrZDelete(kp *kittyParams, emu *cvt.Emulator) {
	scr := activeScreenIdx(emu)
	pos := g.liveCursor(emu)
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
	if !uppercase {
		return
	}
	for i := range removed {
		dp := &removed[i]
		if img, ok := g.images[dp.ImageID]; ok && !img.hasVirtual && !g.hasDirectForImage(dp.ImageID) {
			if !g.cancelPendingUpload(img.hostID) {
				g.queueDeleteBatch(AppendHostDeleteSeq(nil, img.hostID), img.hostID)
			}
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
		g.queueBatchMeta(img.hostID, 0, out, false, "")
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
	g.queueBatchMeta(img.hostID, 0, out, false, "")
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
