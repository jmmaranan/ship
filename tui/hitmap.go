package tui

import uv "github.com/charmbracelet/ultraviolet"

type hitKind uint8

const (
	hitClick hitKind = iota + 1
	hitWheel
	hitHWheel
	hitDrag
	hitPaneBody
)

type hitRegion struct {
	rect     uv.Rectangle
	kind     hitKind
	onClick  func(x, y int)
	onWheel  func(x, y, delta int)
	onDrag   func(startX, startY int) (onMove, onEnd func(x, y int))
	paneAddr string
	inner    uv.Rectangle
}

// HitMap is an immediate-mode Z-ordered mouse routing table rebuilt on every frame.
type HitMap struct {
	regions []hitRegion
}

// Reset clears all registered hit regions before drawing the next frame.
func (h *HitMap) Reset() {
	h.regions = h.regions[:0]
}

// OnClick registers a click handler over rect.
func (h *HitMap) OnClick(rect uv.Rectangle, fn func(x, y int)) {
	if rect.Empty() || fn == nil {
		return
	}
	h.regions = append(h.regions, hitRegion{rect: rect, kind: hitClick, onClick: fn})
}

// OnWheel registers a wheel handler over rect (delta > 0 scrolls up).
func (h *HitMap) OnWheel(rect uv.Rectangle, fn func(x, y, delta int)) {
	if rect.Empty() || fn == nil {
		return
	}
	h.regions = append(h.regions, hitRegion{rect: rect, kind: hitWheel, onWheel: fn})
}

// OnHWheel registers a horizontal wheel handler over rect (delta > 0 scrolls right, < 0 scrolls left).
func (h *HitMap) OnHWheel(rect uv.Rectangle, fn func(x, y, delta int)) {
	if rect.Empty() || fn == nil {
		return
	}
	h.regions = append(h.regions, hitRegion{rect: rect, kind: hitHWheel, onWheel: fn})
}

// OnDrag registers a pointer-drag factory invoked when a left press lands inside rect.
func (h *HitMap) OnDrag(rect uv.Rectangle, start func(startX, startY int) (onMove, onEnd func(x, y int))) {
	if rect.Empty() || start == nil {
		return
	}
	h.regions = append(h.regions, hitRegion{rect: rect, kind: hitDrag, onDrag: start})
}

// OnPaneBody registers a terminal viewport region for forwarding, scrolling, and selection.
func (h *HitMap) OnPaneBody(rect uv.Rectangle, addr string) {
	if rect.Empty() || addr == "" {
		return
	}
	h.regions = append(h.regions, hitRegion{rect: rect, kind: hitPaneBody, paneAddr: addr, inner: rect})
}

func (h *HitMap) dispatchClick(x, y int) (paneAddr string, inner uv.Rectangle, handled bool) {
	pos := uv.Pos(x, y)
	for i := len(h.regions) - 1; i >= 0; i-- {
		r := h.regions[i]
		if !pos.In(r.rect) {
			continue
		}
		switch r.kind {
		case hitClick:
			r.onClick(x, y)
			return "", uv.Rectangle{}, true
		case hitPaneBody:
			return r.paneAddr, r.inner, true
		}
	}
	return "", uv.Rectangle{}, false
}

func (h *HitMap) dispatchDragStart(x, y int) (onMove, onEnd func(x, y int), ok bool) {
	pos := uv.Pos(x, y)
	for i := len(h.regions) - 1; i >= 0; i-- {
		r := h.regions[i]
		if !pos.In(r.rect) {
			continue
		}
		if r.kind == hitDrag {
			mv, end := r.onDrag(x, y)
			return mv, end, true
		}
		if r.kind == hitClick || r.kind == hitPaneBody {
			// Topmost click/pane occludes drags beneath it.
			return nil, nil, false
		}
	}
	return nil, nil, false
}

func (h *HitMap) dispatchWheel(x, y, delta int) (paneAddr string, inner uv.Rectangle, handled bool) {
	pos := uv.Pos(x, y)
	for i := len(h.regions) - 1; i >= 0; i-- {
		r := h.regions[i]
		if !pos.In(r.rect) {
			continue
		}
		switch r.kind {
		case hitWheel:
			r.onWheel(x, y, delta)
			return "", uv.Rectangle{}, true
		case hitPaneBody:
			return r.paneAddr, r.inner, true
		case hitClick:
			return "", uv.Rectangle{}, true
		}
	}
	return "", uv.Rectangle{}, false
}

func (h *HitMap) dispatchHWheel(x, y, delta int) bool {
	pos := uv.Pos(x, y)
	for i := len(h.regions) - 1; i >= 0; i-- {
		r := h.regions[i]
		if !pos.In(r.rect) {
			continue
		}
		if r.kind == hitHWheel {
			r.onWheel(x, y, delta)
			return true
		}
		if r.kind == hitPaneBody || r.kind == hitClick {
			return false
		}
	}
	return false
}

func (h *HitMap) paneAt(x, y int) (paneAddr string, inner uv.Rectangle, ok bool) {
	pos := uv.Pos(x, y)
	for i := len(h.regions) - 1; i >= 0; i-- {
		r := h.regions[i]
		if !pos.In(r.rect) {
			continue
		}
		if r.kind == hitPaneBody {
			return r.paneAddr, r.inner, true
		}
		if r.kind == hitClick {
			return "", uv.Rectangle{}, false
		}
	}
	return "", uv.Rectangle{}, false
}
