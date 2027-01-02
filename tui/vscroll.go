package tui

import (
	"image/color"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type surfaceVScrollColors struct {
	bg         color.Color
	trackBase  color.Color
	thumbBase  color.Color
	fallbackFg color.Color
}

type surfaceVScrollSpec struct {
	rect      uv.Rectangle
	scroll    int
	total     int
	visible   int
	maxScroll int
	colors    surfaceVScrollColors
	onScroll  func(nextScroll int)
	onRedraw  func()
}

type surfaceVScrollDrag struct {
	minY      int
	startY    int
	grabOff   int
	travel    int
	maxScroll int
	onScroll  func(int)
	onRedraw  func()
}

type panelVScrollOpts struct {
	wheelBox   uv.Rectangle
	bar        uv.Rectangle
	scroll     *listScroll
	maxStart   int
	visible    int
	markManual bool
	pal        *ship.Palette
	th         *themeTokens
	onWheel    func(delta int)
	onRedraw   func()
}

func splitSurfaceVScrollRect(rect uv.Rectangle, hasBar bool, minW int) (content, vscroll uv.Rectangle) {
	if !hasBar || rect.Dx() < minW || rect.Dy() <= 0 {
		return rect, uv.Rectangle{}
	}
	content = uv.Rect(rect.Min.X, rect.Min.Y, rect.Dx()-1, rect.Dy())
	vscroll = uv.Rect(rect.Max.X-1, rect.Min.Y, 1, rect.Dy())
	return content, vscroll
}

func panelVScrollColors(pal *ship.Palette, bg, muted color.Color) surfaceVScrollColors {
	return surfaceVScrollColors{
		bg:         bg,
		trackBase:  muted,
		thumbBase:  pal.Focus,
		fallbackFg: pal.Text,
	}
}

func drawPanelListVScroll(scr uv.Screen, hits *HitMap, opts *panelVScrollOpts) {
	if opts == nil {
		return
	}
	if !opts.bar.Empty() && opts.maxStart > 0 && opts.visible > 0 {
		maxStart := opts.maxStart
		sc := opts.scroll
		markManual := opts.markManual
		drawSurfaceVScroll(scr, hits, &surfaceVScrollSpec{
			rect:      opts.bar,
			scroll:    sc.offset,
			total:     maxStart + opts.visible,
			visible:   opts.visible,
			maxScroll: maxStart,
			colors:    panelVScrollColors(opts.pal, opts.th.RailBg, opts.th.RailMuted),
			onScroll: func(next int) {
				sc.offset = max(0, min(maxStart, next))
				sc.syncNext = false
				if markManual {
					sc.manual = true
				}
			},
			onRedraw: opts.onRedraw,
		})
	}
	if hits != nil && opts.onWheel != nil && !opts.wheelBox.Empty() {
		fn := opts.onWheel
		redraw := opts.onRedraw
		hits.OnWheel(opts.wheelBox, func(_, _, delta int) {
			fn(delta)
			if redraw != nil {
				redraw()
			}
		})
	}
}

func drawSurfaceVScroll(scr uv.Screen, hits *HitMap, spec *surfaceVScrollSpec) {
	if spec == nil || spec.rect.Empty() || spec.visible <= 0 {
		return
	}
	total := spec.total
	if spec.maxScroll > 0 {
		total = spec.maxScroll + spec.visible
	}
	if total <= spec.visible {
		return
	}
	trackH := spec.rect.Dy()
	thumbTop, thumbH, maxScroll := modalVScrollGeometry(trackH, spec.scroll, total, spec.visible)
	if maxScroll <= 0 {
		return
	}
	pole := contrastInk(spec.colors.bg)
	trackFg := ensureContrast(spec.colors.trackBase, spec.colors.bg, spec.colors.fallbackFg, pole, minModalMutedContrast)
	thumbFg := ensureContrast(spec.colors.thumbBase, spec.colors.bg, spec.colors.fallbackFg, pole, minModalMutedContrast)
	trackSt := uv.Style{Fg: trackFg, Bg: spec.colors.bg}
	thumbSt := uv.Style{Fg: thumbFg, Bg: spec.colors.bg, Attrs: uv.AttrBold}
	for i := range trackH {
		ch, st := "│", trackSt
		if i >= thumbTop && i < thumbTop+thumbH {
			ch, st = "┃", thumbSt
		}
		drawTextAt(scr, spec.rect.Min.X, spec.rect.Min.Y+i, 1, ch, st)
	}
	registerSurfaceVScrollDrag(hits, spec, thumbTop, thumbH, maxScroll)
}

func registerSurfaceVScrollDrag(hits *HitMap, spec *surfaceVScrollSpec, thumbTop, thumbH, maxScroll int) {
	if hits == nil || spec.onScroll == nil {
		return
	}
	rect := spec.rect
	travel := max(0, rect.Dy()-thumbH)
	curScroll := spec.scroll
	page := max(1, spec.visible-1)
	onScroll, onRedraw := spec.onScroll, spec.onRedraw
	hits.OnDrag(rect, func(_, sy int) (onMove, onEnd func(x, y int)) {
		relY := sy - rect.Min.Y
		grabOff := thumbH / 2
		if relY >= thumbTop && relY < thumbTop+thumbH {
			grabOff = relY - thumbTop
		} else {
			pageSurfaceVScroll(curScroll, page, maxScroll, relY < thumbTop, onScroll, onRedraw)
		}
		return makeSurfaceVScrollMoveFn(&surfaceVScrollDrag{
			minY:      rect.Min.Y,
			startY:    sy,
			grabOff:   grabOff,
			travel:    travel,
			maxScroll: maxScroll,
			onScroll:  onScroll,
			onRedraw:  onRedraw,
		}), nil
	})
}

func pageSurfaceVScroll(curScroll, page, maxScroll int, up bool, onScroll func(int), onRedraw func()) {
	next := curScroll + page
	if up {
		next = curScroll - page
	}
	onScroll(max(0, min(maxScroll, next)))
	if onRedraw != nil {
		onRedraw()
	}
}

func makeSurfaceVScrollMoveFn(d *surfaceVScrollDrag) func(int, int) {
	started := false
	return func(_, my int) {
		if d.travel <= 0 || (!started && my == d.startY) {
			return
		}
		started = true
		targetTop := max(0, min(d.travel, my-d.minY-d.grabOff))
		next := (targetTop*d.maxScroll + d.travel/2) / d.travel
		d.onScroll(max(0, min(d.maxScroll, next)))
		if d.onRedraw != nil {
			d.onRedraw()
		}
	}
}

type codeVScrollOpts struct {
	rect     uv.Rectangle
	scroll   int
	total    int
	visible  int
	pal      *ship.Palette
	th       *themeTokens
	current  func() int
	onScroll func(next int)
	onRedraw func()
}

func drawCodeVScroll(scr uv.Screen, hits *HitMap, opts *codeVScrollOpts) {
	if opts == nil || opts.rect.Empty() || opts.total <= opts.visible || opts.visible <= 0 {
		return
	}
	hits.OnWheel(opts.rect, func(_, _, delta int) {
		cur := opts.scroll
		if opts.current != nil {
			cur = opts.current()
		}
		opts.onScroll(clampScroll(cur-wheelScrollDelta(delta, opts.visible), opts.total, opts.visible))
		if opts.onRedraw != nil {
			opts.onRedraw()
		}
	})
	drawSurfaceVScroll(scr, hits, &surfaceVScrollSpec{
		rect:     opts.rect,
		scroll:   opts.scroll,
		total:    opts.total,
		visible:  opts.visible,
		colors:   panelVScrollColors(opts.pal, opts.th.CanvasBg, opts.th.CanvasMuted),
		onScroll: opts.onScroll,
		onRedraw: opts.onRedraw,
	})
}

func dirChevron(expanded bool) string {
	if expanded {
		return "▾ "
	}
	return "▸ "
}
