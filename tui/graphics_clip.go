package tui

import (
	"slices"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship/vt"
)

const (
	maxOcclusionStrips = 64
	stripPlaceIDStart  = 0xC00000
	stripPlaceIDSpan   = 0x3FFFFF // [0xC00000 .. 0xFFFFFE], 24-bit safe
)

type stripKey struct {
	hostID      uint32
	basePlaceID uint32
	stripIdx    uint8
}

func (hg *hostGraphics) allocStripID(hostID, basePlaceID uint32, stripIdx uint8) uint32 {
	if hg.stripIDs == nil {
		hg.stripIDs = make(map[stripKey]uint32)
	}
	k := stripKey{hostID: hostID, basePlaceID: basePlaceID, stripIdx: stripIdx}
	if id, ok := hg.stripIDs[k]; ok {
		return id
	}
	id := stripPlaceIDStart + (hg.nextStripID % stripPlaceIDSpan)
	hg.nextStripID++
	hg.stripIDs[k] = id
	return id
}

type clipCtx struct {
	inner        uv.Rectangle
	rect         uv.Rectangle
	target       uv.Rectangle
	scrollOffset int
	pxW          int
	pxH          int
}

func clipAndSubtractPlacement(
	dp *vt.DirectPlacement,
	inner uv.Rectangle,
	scrollOffset int,
	occluders []uv.Rectangle,
	cellPxW, cellPxH uint32,
) []vt.DirectPlacement {
	if dp.HostID == 0 || inner.Dx() <= 0 || inner.Dy() <= 0 {
		return nil
	}
	pxW := max(int(cellPxW), 1)
	pxH := max(int(cellPxH), 1)

	rect := placementCellRect(dp, inner, scrollOffset, pxW, pxH)
	vis := rect.Intersect(inner)
	if vis.Empty() {
		return nil
	}
	targets := subtractOccluders(vis, occluders)
	if len(targets) == 0 {
		return nil
	}
	out := make([]vt.DirectPlacement, 0, len(targets))
	for _, tgt := range targets {
		ctx := clipCtx{inner: inner, rect: rect, target: tgt, scrollOffset: scrollOffset, pxW: pxW, pxH: pxH}
		if clipped, ok := clipDirectToTarget(dp, &ctx); ok {
			out = append(out, clipped)
		}
	}
	return out
}

func placementCellRect(dp *vt.DirectPlacement, inner uv.Rectangle, scrollOffset, pxW, pxH int) uv.Rectangle {
	col := inner.Min.X + dp.Col
	row := inner.Min.Y + dp.Row
	if dp.Screen == 0 {
		row += scrollOffset
	}
	cols, rows := max(1, dp.Cols), max(1, dp.Rows)
	if dp.Natural {
		srcW, srcH := resolvedSrcSize(dp)
		if srcW > 0 {
			cols = max(1, (dp.OffsetX+srcW+pxW-1)/pxW)
		}
		if srcH > 0 {
			rows = max(1, (dp.OffsetY+srcH+pxH-1)/pxH)
		}
	}
	return uv.Rect(col, row, cols, rows)
}

func resolvedSrcSize(dp *vt.DirectPlacement) (srcW, srcH int) {
	srcW = dp.SrcW
	if srcW <= 0 && dp.ImgW > 0 {
		srcW = max(1, dp.ImgW-dp.SrcX)
	}
	srcH = dp.SrcH
	if srcH <= 0 && dp.ImgH > 0 {
		srcH = max(1, dp.ImgH-dp.SrcY)
	}
	return srcW, srcH
}

func subtractOccluders(base uv.Rectangle, occluders []uv.Rectangle) []uv.Rectangle {
	if len(occluders) == 0 {
		return []uv.Rectangle{base}
	}
	rects := []uv.Rectangle{base}
	for _, occ := range occluders {
		if occ.Empty() {
			continue
		}
		var next []uv.Rectangle
		for _, r := range rects {
			inter := r.Intersect(occ)
			if inter.Empty() {
				next = append(next, r)
				continue
			}
			next = appendSubtractedStrips(next, r, inter)
		}
		rects = next
		if len(rects) == 0 {
			return nil
		}
	}
	if len(rects) > maxOcclusionStrips {
		slices.SortFunc(rects, func(a, b uv.Rectangle) int {
			return b.Dx()*b.Dy() - a.Dx()*a.Dy()
		})
		rects = rects[:maxOcclusionStrips]
	}
	return rects
}

func appendSubtractedStrips(dst []uv.Rectangle, r, inter uv.Rectangle) []uv.Rectangle {
	// Top strip
	if inter.Min.Y > r.Min.Y {
		dst = append(dst, uv.Rect(r.Min.X, r.Min.Y, r.Dx(), inter.Min.Y-r.Min.Y))
	}
	// Bottom strip
	if r.Max.Y > inter.Max.Y {
		dst = append(dst, uv.Rect(r.Min.X, inter.Max.Y, r.Dx(), r.Max.Y-inter.Max.Y))
	}
	// Left strip (middle band)
	if inter.Min.X > r.Min.X && inter.Dy() > 0 {
		dst = append(dst, uv.Rect(r.Min.X, inter.Min.Y, inter.Min.X-r.Min.X, inter.Dy()))
	}
	// Right strip (middle band)
	if r.Max.X > inter.Max.X && inter.Dy() > 0 {
		dst = append(dst, uv.Rect(inter.Max.X, inter.Min.Y, r.Max.X-inter.Max.X, inter.Dy()))
	}
	return dst
}

func clipDirectToTarget(dp *vt.DirectPlacement, ctx *clipCtx) (vt.DirectPlacement, bool) {
	if ctx.target.Empty() {
		return vt.DirectPlacement{}, false
	}
	if dp.Natural {
		if clipped, ok := clipNatural(dp, ctx); ok {
			return clipped, true
		}
		if srcW, srcH := resolvedSrcSize(dp); srcW > 0 && srcH > 0 {
			return vt.DirectPlacement{}, false
		}
	}
	return clipScaledToTarget(dp, ctx.rect, ctx.target)
}

func clipNatural(dp *vt.DirectPlacement, ctx *clipCtx) (vt.DirectPlacement, bool) {
	inner, target, scrollOffset, pxW, pxH := ctx.inner, ctx.target, ctx.scrollOffset, ctx.pxW, ctx.pxH
	srcW, srcH := resolvedSrcSize(dp)
	if srcW <= 0 || srcH <= 0 {
		return vt.DirectPlacement{}, false
	}
	baseRow := dp.Row
	if dp.Screen == 0 {
		baseRow += scrollOffset
	}
	// Placement pixel bounds relative to inner.Min.
	relX0 := dp.Col*pxW + dp.OffsetX
	relY0 := baseRow*pxH + dp.OffsetY
	relX1 := relX0 + srcW
	relY1 := relY0 + srcH

	// Target pixel bounds relative to inner.Min.
	tgtX0 := (target.Min.X - inner.Min.X) * pxW
	tgtY0 := (target.Min.Y - inner.Min.Y) * pxH
	tgtX1 := (target.Max.X - inner.Min.X) * pxW
	tgtY1 := (target.Max.Y - inner.Min.Y) * pxH

	visX0 := max(relX0, tgtX0)
	visY0 := max(relY0, tgtY0)
	visX1 := min(relX1, tgtX1)
	visY1 := min(relY1, tgtY1)
	if visX0 >= visX1 || visY0 >= visY1 {
		return vt.DirectPlacement{}, false
	}

	out := *dp
	out.Natural = true
	out.SrcX = dp.SrcX + (visX0 - relX0)
	out.SrcY = dp.SrcY + (visY0 - relY0)
	out.SrcW = visX1 - visX0
	out.SrcH = visY1 - visY0

	screenPxX := inner.Min.X*pxW + visX0
	screenPxY := inner.Min.Y*pxH + visY0
	out.Col = screenPxX / pxW
	out.OffsetX = screenPxX % pxW
	out.Row = screenPxY / pxH
	out.OffsetY = screenPxY % pxH
	out.Cols = max(1, (out.OffsetX+out.SrcW+pxW-1)/pxW)
	out.Rows = max(1, (out.OffsetY+out.SrcH+pxH-1)/pxH)
	return out, true
}

func clipScaledToTarget(dp *vt.DirectPlacement, rect, target uv.Rectangle) (vt.DirectPlacement, bool) {
	clipped := rect.Intersect(target)
	if clipped.Empty() {
		return vt.DirectPlacement{}, false
	}
	out := *dp
	srcW, srcH := effectivePlacementSrc(dp, &out, rect, clipped)
	cropPlacementSrc(&out, rect, clipped, srcW, srcH)
	out.Col = clipped.Min.X
	out.Row = clipped.Min.Y
	out.Cols = clipped.Dx()
	out.Rows = clipped.Dy()
	return out, true
}
