package tui

import (
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

type mousePos struct {
	cellX, cellY int
	pxX, pxY     int
	hasPixel     bool
}

func (in *inputState) mouseCoords(m uv.Mouse) mousePos {
	c := in.app.comp
	if !c.outerMousePixel {
		return mousePos{cellX: m.X, cellY: m.Y}
	}
	var cellX, cellY int
	if c.winPxW > 0 && c.winPxH > 0 && c.width > 0 && c.height > 0 {
		cellX = m.X * c.width / int(c.winPxW)
		cellY = m.Y * c.height / int(c.winPxH)
	} else {
		pw, ph := c.cellPixels()
		cellX = m.X / max(int(pw), 1)
		cellY = m.Y / max(int(ph), 1)
	}
	if c.width > 0 {
		cellX = max(0, min(c.width-1, cellX))
	}
	if c.height > 0 {
		cellY = max(0, min(c.height-1, cellY))
	}
	return mousePos{
		cellX:    cellX,
		cellY:    cellY,
		pxX:      m.X,
		pxY:      m.Y,
		hasPixel: true,
	}
}

func (in *inputState) encodePaneMouse(rt *paneRuntime, ev uv.MouseEvent, inner uv.Rectangle, mp mousePos) []byte {
	if rt.vt.MousePixelEnabled() {
		pw, ph := in.app.comp.cellPixels()
		ipw, iph := max(int(pw), 1), max(int(ph), 1)
		var panePxX, panePxY int
		if mp.hasPixel {
			panePxX = max(0, mp.pxX-inner.Min.X*ipw)
			panePxY = max(0, mp.pxY-inner.Min.Y*iph)
		} else {
			panePxX = max(0, (mp.cellX-inner.Min.X)*ipw+ipw/2)
			panePxY = max(0, (mp.cellY-inner.Min.Y)*iph+iph/2)
		}
		return rt.vt.EncodeMousePixel(ev, panePxX, panePxY)
	}
	return rt.vt.EncodeMouse(ev, mp.cellX-inner.Min.X, mp.cellY-inner.Min.Y)
}

func (in *inputState) handleMouseClick(ev uv.MouseClickEvent) {
	a := in.app
	a.stateStore.cancelPendingRestore()
	m := ev.Mouse()
	mp := in.mouseCoords(m)
	if m.Button == uv.MouseLeft {
		in.swallowLinkRelease = false
		if onMove, onEnd, ok := in.hitmap.dispatchDragStart(mp.cellX, mp.cellY); ok {
			a.comp.uiDirty = true
			in.drag = dragLatch{active: true, onMove: onMove, onEnd: onEnd}
			return
		}
		in.drag = dragLatch{}
	}
	hit := in.hitmap.dispatchClick
	if m.Button != uv.MouseLeft {
		hit = in.hitmap.paneAt // other buttons belong to programs; they must not press ship's own buttons
	}
	paneAddr, inner, handled := hit(mp.cellX, mp.cellY)
	if !handled {
		return
	}
	if paneAddr == "" {
		a.comp.uiDirty = true
		return
	}
	if tryHandlePaneLinkClick(in, m, paneAddr, inner, mp) {
		return
	}
	if a.panels.focus != panelNone {
		a.panels.stopInlineEditing()
		a.panels.focus = panelNone
		a.comp.uiDirty = true
	}
	prevAddr := a.activeTerminalAddr()
	a.focusOrMountTerminal(paneAddr)
	if a.activeTerminalAddr() != prevAddr {
		a.comp.uiDirty = true
	}
	rt := a.runtimes[paneAddr]
	if rt == nil {
		return
	}
	if !m.Mod.Contains(uv.ModShift) && rt.vt.MouseTrackingEnabled() {
		if b := in.encodePaneMouse(rt, ev, inner, mp); len(b) > 0 {
			rt.sendInput(b)
		}
		return
	}
	if m.Button == uv.MouseLeft {
		a.comp.uiDirty = true
		in.beginMouseSelection(rt, inner, mp.cellX, mp.cellY)
	}
}

func tryHandlePaneLinkClick(in *inputState, m uv.Mouse, paneAddr string, inner uv.Rectangle, mp mousePos) bool {
	if !isPaneLinkClick(m) {
		return false
	}
	rt := in.app.runtimes[paneAddr]
	if rt == nil {
		return false
	}
	absRow := rt.vt.ViewportTopAbsRow() + (mp.cellY - inner.Min.Y)
	if !tryOpenPaneLink(rt, absRow, mp.cellX-inner.Min.X) {
		return false
	}
	in.swallowLinkRelease = true
	in.app.comp.uiDirty = true
	return true
}

func (in *inputState) beginMouseSelection(rt *paneRuntime, inner uv.Rectangle, x, y int) {
	now := time.Now()
	if now.Sub(in.sel.lastClickT) <= doubleClickSpan && in.sel.lastClickX == x && in.sel.lastClickY == y {
		in.sel.clickCount++
	} else {
		in.sel.clickCount = 1
	}
	in.sel.lastClickT = now
	in.sel.lastClickX = x
	in.sel.lastClickY = y

	absRow := rt.vt.ViewportTopAbsRow() + (y - inner.Min.Y)
	col := x - inner.Min.X
	in.sel.active = true
	in.sel.dragMoved = false
	in.sel.paneAddr = rt.addr
	in.sel.paneInner = inner
	in.sel.lineMode = false

	switch in.sel.clickCount {
	case 2:
		if s, e, ok := rt.vt.WordBoundsAt(absRow, col); ok {
			in.sel.anchorRow, in.sel.endRow = absRow, absRow
			in.sel.anchorCol, in.sel.endCol = s, e
			rt.vt.SetSelection(absRow, s, absRow, e)
		}
	case 3:
		in.sel.lineMode = true
		if s, e, ok := rt.vt.LineBoundsAt(absRow); ok {
			in.sel.anchorRow, in.sel.endRow = absRow, absRow
			in.sel.anchorCol, in.sel.endCol = s, e
			rt.vt.SetSelection(absRow, s, absRow, e)
		}
	default:
		// M9: clear prior selection on plain single click without emitting OSC 52.
		in.sel.anchorRow, in.sel.endRow = absRow, absRow
		in.sel.anchorCol, in.sel.endCol = col, col
		rt.vt.ClearSelection()
	}
}

func (in *inputState) handleMouseMotion(ev uv.MouseMotionEvent) {
	a := in.app
	m := ev.Mouse()
	mp := in.mouseCoords(m)
	if in.swallowLinkRelease {
		if m.Button == uv.MouseLeft {
			return
		}
		in.swallowLinkRelease = false
	}
	if in.drag.active {
		a.comp.uiDirty = true
		if in.drag.onMove != nil {
			in.drag.onMove(mp.cellX, mp.cellY)
		}
		return
	}
	if in.sel.active {
		a.comp.uiDirty = true
		in.updateSelectionMotion(mp.cellX, mp.cellY)
		return
	}
	in.forwardPaneMouse(ev, mp, m.Mod)
}

func (in *inputState) forwardPaneMouse(ev uv.MouseEvent, mp mousePos, mod uv.KeyMod) {
	if mod.Contains(uv.ModShift) {
		return
	}
	paneAddr, inner, ok := in.hitmap.paneAt(mp.cellX, mp.cellY)
	if !ok {
		return
	}
	if rt := in.app.runtimes[paneAddr]; rt != nil && rt.vt.MouseTrackingEnabled() {
		if b := in.encodePaneMouse(rt, ev, inner, mp); len(b) > 0 {
			rt.sendInput(b)
		}
	}
}

func (in *inputState) updateSelectionMotion(x, y int) {
	rt := in.app.runtimes[in.sel.paneAddr]
	if rt == nil {
		return
	}
	inner := in.sel.paneInner
	if inner.Empty() {
		return
	}
	absRow := rt.vt.ViewportTopAbsRow() + max(0, min(inner.Dy()-1, y-inner.Min.Y))
	col := max(0, min(inner.Dx()-1, x-inner.Min.X))
	if absRow != in.sel.anchorRow || col != in.sel.anchorCol {
		in.sel.dragMoved = true
	}
	in.sel.endRow = absRow
	in.sel.endCol = col
	rt.vt.SetSelection(in.sel.anchorRow, in.sel.anchorCol, absRow, col)
}

func (in *inputState) handleMouseRelease(ev uv.MouseReleaseEvent) {
	a := in.app
	m := ev.Mouse()
	mp := in.mouseCoords(m)
	if in.swallowLinkRelease && m.Button == uv.MouseLeft {
		in.swallowLinkRelease = false
		return
	}
	if in.drag.active {
		a.comp.uiDirty = true
		endFn := in.drag.onEnd
		in.drag = dragLatch{}
		if endFn != nil {
			endFn(mp.cellX, mp.cellY)
		}
		return
	}
	if in.sel.active {
		a.comp.uiDirty = true
		rt := a.runtimes[in.sel.paneAddr]
		shouldCopy := in.sel.dragMoved || in.sel.clickCount >= 2
		in.sel.active = false
		in.sel.dragMoved = false
		if rt != nil && shouldCopy {
			text := rt.vt.ExtractSelection(in.sel.anchorRow, in.sel.anchorCol, in.sel.endRow, in.sel.endCol, in.sel.lineMode)
			if text != "" {
				a.comp.emitOSC52(text)
			}
		}
		return
	}
	in.forwardPaneMouse(ev, mp, m.Mod)
}

func (in *inputState) tryHWheel(mp mousePos, button uv.MouseButton, mod uv.KeyMod) bool {
	var hdelta int
	switch {
	case button == uv.MouseWheelLeft:
		hdelta = -hScrollStepCols
	case button == uv.MouseWheelRight:
		hdelta = hScrollStepCols
	case mod.Contains(uv.ModShift) && button == uv.MouseWheelUp:
		hdelta = -hScrollStepCols
	case mod.Contains(uv.ModShift) && button == uv.MouseWheelDown:
		hdelta = hScrollStepCols
	default:
		return false
	}
	if in.hitmap.dispatchHWheel(mp.cellX, mp.cellY, hdelta) {
		in.app.comp.uiDirty = true
		return true
	}
	return false
}

func (in *inputState) handleMouseWheel(ev uv.MouseWheelEvent) {
	a := in.app
	a.stateStore.cancelPendingRestore()
	m := ev.Mouse()
	mp := in.mouseCoords(m)
	if in.tryHWheel(mp, m.Button, m.Mod) {
		return
	}
	if m.Button == uv.MouseWheelLeft || m.Button == uv.MouseWheelRight {
		in.forwardPaneMouse(ev, mp, m.Mod)
		return
	}
	var delta int
	switch m.Button {
	case uv.MouseWheelUp:
		delta = 3
	case uv.MouseWheelDown:
		delta = -3
	default:
		return
	}
	paneAddr, inner, handled := in.hitmap.dispatchWheel(mp.cellX, mp.cellY, delta)
	if !handled {
		return
	}
	if paneAddr == "" {
		a.comp.uiDirty = true
		return
	}
	rt := a.runtimes[paneAddr]
	if rt == nil {
		return
	}
	if in.scrollMode && paneAddr == a.activeTerminalAddr() {
		a.comp.uiDirty = true
		rt.vt.ScrollBy(delta)
		return
	}
	if !m.Mod.Contains(uv.ModShift) && (rt.vt.MouseTrackingEnabled() || rt.vt.IsAltScreen()) {
		if b := in.encodePaneMouse(rt, ev, inner, mp); len(b) > 0 {
			rt.sendInput(b)
		}
		return
	}
	a.comp.uiDirty = true
	rt.vt.ScrollBy(delta)
}
