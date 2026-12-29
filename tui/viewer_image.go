package tui

import (
	"encoding/base64"
	"fmt"
	"image/color"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/preview"
	"github.com/jmmaranan/ship/vt"
)

const (
	kittyUploadChunkSize = 4096
	viewerPlaceSlotID    = 1
)

func appendHostPNGUpload(dst []byte, hostID uint32, pngBytes []byte) []byte {
	if hostID == 0 || len(pngBytes) == 0 {
		return dst
	}
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	first := true
	for b64 != "" {
		chunk := b64
		more := 0
		if len(chunk) > kittyUploadChunkSize {
			chunk = chunk[:kittyUploadChunkSize]
			more = 1
		}
		b64 = b64[len(chunk):]
		if first {
			dst = fmt.Appendf(dst, "\x1b_Gi=%d,a=t,t=d,f=100,q=2,m=%d;%s\x1b\\", hostID, more, chunk)
			first = false
		} else {
			dst = fmt.Appendf(dst, "\x1b_Gm=%d,q=2;%s\x1b\\", more, chunk)
		}
	}
	return dst
}

func (v *fileViewerState) clearKittyImage() {
	hg := v.app.comp.gfx
	if hg != nil {
		hg.viewerPlace = nil
	}
	if v.imgHostID != 0 && hg != nil {
		id := v.imgHostID
		v.imgHostID = 0
		v.imgUploaded = false
		v.imgPlaced = false
		v.imgLastKey = ""
		v.imgLastRect = uv.Rectangle{}
		var del []byte
		del = vt.AppendHostDeleteSeq(del, id)
		hg.SendGraphics(vt.HostGraphicBatch{HostID: id, Data: del, Delete: true})
	}
}

func (v *fileViewerState) rehydrateKittyImage() {
	if !v.open || v.content == nil || v.content.Kind != preview.KindImage || v.content.Image == nil {
		return
	}
	hg := v.app.comp.gfx
	if hg == nil || !hg.isConfirmed() || v.imgLastRect.Empty() {
		return
	}
	v.imgUploaded = false
	v.imgLastKey = ""
	v.syncKittyImage(v.imgLastRect)
}

func (v *fileViewerState) syncKittyImage(inner uv.Rectangle) {
	hg := v.app.comp.gfx
	if hg == nil || !hg.isConfirmed() || v.content == nil || v.content.Image == nil || inner.Empty() {
		if hg != nil {
			hg.viewerPlace = nil
		}
		return
	}
	img := v.content.Image
	pxW, pxH := v.app.comp.cellPixels()
	key := fmt.Sprintf("%s:%d:%d:%d:%d", v.content.AbsPath, img.ScaledW, img.ScaledH, inner.Dx(), inner.Dy())
	if !v.imgUploaded || v.imgLastKey != key || v.imgHostID == 0 {
		v.uploadViewerPNG(hg, img, key)
	}
	v.imgLastRect = inner
	cols, rows := fitCellsPreserveAspect(img.ScaledW, img.ScaledH, int(pxW), int(pxH), inner.Dx(), inner.Dy())
	col := max(0, (inner.Dx()-cols)/2)
	row := max(0, (inner.Dy()-rows)/2)
	hg.viewerPlace = &viewerImagePlacement{
		inner: inner,
		dp: vt.DirectPlacement{
			HostID:      v.imgHostID,
			PlacementID: viewerPlaceSlotID,
			Screen:      1,
			Col:         col,
			Row:         row,
			Cols:        cols,
			Rows:        rows,
			ImgW:        img.ScaledW,
			ImgH:        img.ScaledH,
			Z:           10,
			Gen:         v.gen,
		},
	}
	v.imgPlaced = true
}

func fitCellsPreserveAspect(imgW, imgH, cellPxW, cellPxH, maxCols, maxRows int) (cols, rows int) {
	if imgW <= 0 || imgH <= 0 || maxCols <= 0 || maxRows <= 0 {
		return max(1, maxCols), max(1, maxRows)
	}
	pw := float64(max(cellPxW, 1))
	ph := float64(max(cellPxH, 1))
	maxPxW := float64(maxCols) * pw
	maxPxH := float64(maxRows) * ph
	scale := min(1.0, maxPxW/float64(imgW), maxPxH/float64(imgH))
	fitW := float64(imgW) * scale
	fitH := float64(imgH) * scale
	cols = max(1, min(maxCols, int((fitW+pw-0.01)/pw)))
	rows = max(1, min(maxRows, int((fitH+ph-0.01)/ph)))
	return cols, rows
}

func (v *fileViewerState) uploadViewerPNG(hg *hostGraphics, img *preview.ImageData, key string) {
	if v.imgHostID != 0 {
		oldID := v.imgHostID
		hg.SendGraphics(vt.HostGraphicBatch{
			HostID: oldID,
			Data:   vt.AppendHostDeleteSeq(nil, oldID),
			Delete: true,
		})
	}
	id := hg.AllocHostID()
	data := appendHostPNGUpload(nil, id, img.PNG)
	hg.SendGraphics(vt.HostGraphicBatch{
		HostID:       id,
		Data:         data,
		PayloadBytes: len(img.PNG),
	})
	v.imgHostID = id
	v.imgUploaded = true
	v.imgLastKey = key
}

func (v *fileViewerState) drawImageBody(scr uv.Screen, inner uv.Rectangle) {
	a := v.app
	if v.content == nil || v.content.Image == nil || inner.Empty() {
		return
	}
	img := v.content.Image
	captionH := 1
	imgRect := inner
	if inner.Dy() > 2 {
		imgRect = uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), inner.Dy()-captionH)
		capY := inner.Max.Y - 1
		capText := truncateText(v.content.Summary, max(1, inner.Dx()-2))
		drawTextAt(scr, inner.Min.X+1, capY, max(1, inner.Dx()-2), capText, uv.Style{Fg: a.theme.RailMuted, Bg: a.theme.CanvasBg})
	}
	if a.comp.gfx != nil && a.comp.gfx.isConfirmed() {
		v.syncKittyImage(imgRect)
		return
	}
	// Non-Kitty fallback: 24-bit truecolor upper half-block '▀' mosaic.
	grid := img.RenderHalfBlock(imgRect.Dx(), imgRect.Dy())
	if len(grid) == 0 {
		return
	}
	startY := imgRect.Min.Y + max(0, (imgRect.Dy()-len(grid))/2)
	startX := imgRect.Min.X + max(0, (imgRect.Dx()-len(grid[0]))/2)
	for r, row := range grid {
		for c, px := range row {
			st := uv.Style{
				Fg: color.RGBA{R: px.Fg.R, G: px.Fg.G, B: px.Fg.B, A: 255},
				Bg: color.RGBA{R: px.Bg.R, G: px.Bg.G, B: px.Bg.B, A: 255},
			}
			cell := uv.Cell{Content: "▀", Style: st, Width: 1}
			scr.SetCell(startX+c, startY+r, &cell)
		}
	}
}
