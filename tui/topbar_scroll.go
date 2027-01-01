package tui

import uv "github.com/charmbracelet/ultraviolet"

type tabStripPlan struct {
	reservePlus  bool
	reserveDrop  bool
	reservedTail int
	overflows    bool
	tabBudget    int
	tabsStartX   int
	tabMaxX      int
}

func planTabStrip(items []tabMeasure, x, leftMax int, mobile bool) tabStripPlan {
	const plusW, dropW, arrowW = 3, 3, 2
	p := tabStripPlan{
		reservePlus: leftMax-x >= 10,
		reserveDrop: mobile && len(items) > 1 && leftMax-x >= 13,
	}
	if p.reservePlus {
		p.reservedTail += plusW
	}
	if p.reserveDrop {
		p.reservedTail += dropW
	}
	rawBudget := leftMax - x - p.reservedTail
	p.overflows = tabsOverflow(items, rawBudget)
	p.tabBudget = max(0, rawBudget)
	p.tabsStartX = x
	if p.overflows {
		p.tabBudget = max(0, rawBudget-2*arrowW)
		p.tabsStartX = x + arrowW
		p.tabMaxX = min(p.tabsStartX+p.tabBudget, leftMax-p.reservedTail-arrowW)
		return p
	}
	p.tabMaxX = p.tabsStartX + p.tabBudget
	return p
}

// tabsOverflow reports whether scrolling can reveal more: one tab never can.
// Uses the invariant worst-case width across all possible active tabs (so
// switching off a zoomed tab never shrinks the bar and flickers arrows away).
func tabsOverflow(items []tabMeasure, budget int) bool {
	return len(items) > 1 && tabsMaxTotalWidth(items) > budget
}

func tabsMaxTotalWidth(items []tabMeasure) int {
	total := 0
	maxActiveDelta := 1
	for i := range items {
		baseW := items[i].width
		if items[i].isActive {
			baseW-- // remove active tab's +1 close-button delta
			if items[i].zoomed {
				baseW -= 2 // remove active tab's " ⤢" suffix
			}
		}
		total += baseW
		if i < len(items)-1 {
			total++ // 1-col BarBg gap between tabs
		}
		if items[i].zoomed {
			maxActiveDelta = 3 // +1 close-button delta + 2-col " ⤢" suffix
		}
	}
	return total + maxActiveDelta
}

func selectTabWindowFixed(items []tabMeasure, activePos, budget int) (startIdx, endIdx int) {
	if len(items) == 0 {
		return 0, -1
	}
	if activePos < 0 || activePos >= len(items) {
		activePos = 0
	}
	startIdx, endIdx = activePos, activePos
	used := items[activePos].width
	for {
		expanded := false
		if endIdx+1 < len(items) {
			nextW := 1 + items[endIdx+1].width
			if used+nextW <= budget {
				used += nextW
				endIdx++
				expanded = true
			}
		}
		if startIdx > 0 {
			prevW := 1 + items[startIdx-1].width
			if used+prevW <= budget {
				used += prevW
				startIdx--
				expanded = true
			}
		}
		if !expanded {
			break
		}
	}
	return startIdx, endIdx
}

func selectTabWindowFromFixed(items []tabMeasure, startIdx, budget int) (startOut, endOut int) {
	if len(items) == 0 {
		return 0, -1
	}
	startOut = max(0, min(len(items)-1, startIdx))
	endOut = startOut
	used := items[startOut].width
	for endOut+1 < len(items) {
		nextW := 1 + items[endOut+1].width
		if used+nextW > budget {
			break
		}
		used += nextW
		endOut++
	}
	if endOut == len(items)-1 {
		for startOut > 0 {
			prevW := 1 + items[startOut-1].width
			if used+prevW > budget {
				break
			}
			used += prevW
			startOut--
		}
	}
	return startOut, endOut
}

func nextTabScrollStartFixed(items []tabMeasure, startIdx, endIdx, budget int) int {
	if len(items) == 0 || endIdx >= len(items)-1 {
		return startIdx
	}
	target := endIdx + 1
	for s := startIdx + 1; s <= target; s++ {
		_, e := selectTabWindowFromFixed(items, s, budget)
		if e >= target {
			return s
		}
	}
	return target
}

type tabStripDragReq struct {
	items     []tabMeasure
	tabBudget int
	spans     []tabHitSpan
	onSelect  func(sp *tabHitSpan)
	onClose   func(sp *tabHitSpan)
	markDirty func()
}

func findTabHitSpan(spans []tabHitSpan, x int) (tabHitSpan, bool) {
	for i := range spans {
		sp := spans[i]
		if (x >= sp.bodyMinX && x < sp.bodyMaxX) || (sp.closeMaxX > sp.closeMinX && x >= sp.closeMinX && x < sp.closeMaxX) {
			return sp, true
		}
	}
	return tabHitSpan{}, false
}

func (ts *tabScrollState) step(items []tabMeasure, budget, dir int, markDirty func()) {
	curStart, curEnd := selectTabWindowFromFixed(items, ts.startIdx, budget)
	nextStart := curStart
	if dir > 0 {
		nextStart = nextTabScrollStartFixed(items, curStart, curEnd, budget)
	} else if dir < 0 {
		nextStart = max(0, curStart-1)
	}
	if nextStart == curStart {
		return
	}
	ts.manual = true
	ts.startIdx = nextStart
	markDirty()
}

func maxTabScrollStartFixed(items []tabMeasure, budget int) int {
	if len(items) == 0 {
		return 0
	}
	s, _ := selectTabWindowFromFixed(items, len(items)-1, max(1, budget))
	return s
}

func findTabHitSpanByID(spans []tabHitSpan, machine, spaceID, tabID string) (tabHitSpan, bool) {
	for i := range spans {
		sp := spans[i]
		if sp.machine == machine && sp.spaceID == spaceID && sp.tabID == tabID {
			return sp, true
		}
	}
	return tabHitSpan{}, false
}

type tabStripDragSession struct {
	ts           *tabScrollState
	stripY       int
	pressX       int
	anchorX      int
	anchorStart  int
	maxStart     int
	dragged      bool
	pressed      tabHitSpan
	pressedClose bool
	hasPressed   bool
	req          *tabStripDragReq
}

func (ds *tabStripDragSession) move(mx, _ int) {
	const (
		dragThreshold = 3
		dragStep      = 4
	)
	if !ds.dragged {
		diff := mx - ds.pressX
		if diff < 0 {
			diff = -diff
		}
		if diff < dragThreshold {
			return
		}
		ds.dragged = true
	}
	rawTarget := ds.anchorStart + (ds.anchorX-mx)/dragStep
	target := rawTarget
	if rawTarget < 0 {
		target = 0
		ds.anchorStart = 0
		ds.anchorX = mx
	} else if rawTarget > ds.maxStart {
		target = ds.maxStart
		ds.anchorStart = ds.maxStart
		ds.anchorX = mx
	}
	if target == ds.ts.startIdx && ds.ts.manual {
		return
	}
	ds.ts.manual = true
	ds.ts.startIdx = target
	ds.req.markDirty()
}

func (ds *tabStripDragSession) end(ex, ey int) {
	if ds.dragged || ey != ds.stripY || !ds.hasPressed {
		return
	}
	// Re-check against the CURRENT frame's drawn spans by captured identity.
	cur, ok := findTabHitSpanByID(ds.ts.lastSpans, ds.pressed.machine, ds.pressed.spaceID, ds.pressed.tabID)
	if !ok {
		return
	}
	if ds.pressedClose {
		if cur.closeMaxX > cur.closeMinX && ex >= cur.closeMinX && ex < cur.closeMaxX {
			ds.req.onClose(&cur)
		}
		return
	}
	if ex >= cur.bodyMinX && ex < cur.bodyMaxX {
		ds.req.onSelect(&cur)
	}
}

func (ts *tabScrollState) bindOverflowStrip(y int, plan *tabStripPlan, req *tabStripDragReq, hits *HitMap) {
	stripRect := uv.Rect(plan.tabsStartX, y, max(0, max(plan.tabsStartX, plan.tabMaxX)-plan.tabsStartX), 1)
	ts.registerDragAndWheel(stripRect, req, hits)
}

func (ts *tabScrollState) registerDragAndWheel(strip uv.Rectangle, req *tabStripDragReq, hits *HitMap) {
	if hits == nil || strip.Empty() {
		return
	}
	maxStart := maxTabScrollStartFixed(req.items, req.tabBudget)
	hits.OnDrag(strip, func(startX, _ int) (onMove, onEnd func(x, y int)) {
		pressed, hasPressed := findTabHitSpan(req.spans, startX)
		pressedClose := hasPressed && pressed.closeMaxX > pressed.closeMinX && startX >= pressed.closeMinX && startX < pressed.closeMaxX
		ds := &tabStripDragSession{
			ts:           ts,
			stripY:       strip.Min.Y,
			pressX:       startX,
			anchorX:      startX,
			anchorStart:  ts.startIdx,
			maxStart:     maxStart,
			pressed:      pressed,
			pressedClose: pressedClose,
			hasPressed:   hasPressed,
			req:          req,
		}
		return ds.move, ds.end
	})
	hits.OnHWheel(strip, func(_, _, delta int) {
		if delta > 0 {
			ts.step(req.items, req.tabBudget, 1, req.markDirty)
		} else if delta < 0 {
			ts.step(req.items, req.tabBudget, -1, req.markDirty)
		}
	})
}
