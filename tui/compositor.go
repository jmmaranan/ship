package tui

import (
	"bytes"
	"fmt"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship/vt"
)

// outerCompositor owns the outer host terminal screen, Kitty graphics protocol
// compositor, outer cursor/mouse/keyboard modes, and frame flush state.
type outerCompositor struct {
	app               *App
	backend           TerminalBackend
	scr               *uv.TerminalScreen
	gfx               *hostGraphics
	width             int
	height            int
	cellPxW           uint32
	cellPxH           uint32
	winPxW            uint32
	winPxH            uint32
	outerFocused      bool
	outerMouseAny     bool
	outerMousePixel   bool
	outerKittyFlags   int
	lastCursor        cursorSnapshot
	cursorSaved       bool
	justResized       bool
	gfxNeedsRehydrate bool
	uiDirty           bool
	lastRenderAt      time.Time
	caps              outerCaps
	notifier          hostNotifier
	tabScroll         tabScrollState
}

func (c *outerCompositor) cellPixels() (w, h uint32) {
	w, h = c.cellPxW, c.cellPxH
	if w == 0 {
		w = vt.DefaultCellPxW
	}
	if h == 0 {
		h = vt.DefaultCellPxH
	}
	return w, h
}

func (c *outerCompositor) configureTerminal() {
	// Disable ultraviolet's internal Mode 2027 writer before Start() to avoid
	// racing TerminalScreen.Write against the reader goroutine.
	c.scr.SetWidthMethod(ansi.GraphemeWidth)
	c.scr.EnterAltScreen()
	// Keep TerminalScreen's own cursor hidden so Flush() never invokes its
	// broken MoveTo (which writes into s.rend.buf without flushing).
	// Outer cursor control is emitted explicitly in flushScreenAndGraphics.
	c.scr.HideCursor()
	c.scr.SetSynchronizedUpdates(true)
	c.scr.EnableBracketedPaste()
	c.scr.SetMouseEncoding(uv.MouseEncodingSGR)
	if c.app.cfg.Mouse {
		c.scr.SetMouseMode(uv.MouseModeDrag)
	}
	c.scr.SetKeyboardEnhancements(&uv.KeyboardEnhancements{
		DisambiguateEscapeCodes: true,
		ReportAlternateKeys:     true,
	})
}

func (c *outerCompositor) initSize() {
	ws, err := c.backend.GetWinsize()
	if err == nil && ws != nil && ws.Col > 0 && ws.Row > 0 {
		c.width = int(ws.Col)
		c.height = int(ws.Row)
		c.initCellPixels(ws)
	} else {
		c.width = max(1, c.scr.Width())
		c.height = max(1, c.scr.Height())
	}
	c.scr.Resize(c.width, c.height)
	c.justResized = true
	c.gfx.clearPrevPlacements()
}

func (c *outerCompositor) initCellPixels(ws *uv.Winsize) {
	if ws.Xpixel == 0 || ws.Ypixel == 0 || ws.Col == 0 || ws.Row == 0 {
		return
	}
	c.winPxW = uint32(ws.Xpixel)
	c.winPxH = uint32(ws.Ypixel)
	if pxW := uint32(ws.Xpixel) / uint32(ws.Col); pxW > 0 {
		c.cellPxW = pxW
	}
	if pxH := uint32(ws.Ypixel) / uint32(ws.Row); pxH > 0 {
		c.cellPxH = pxH
	}
}

func (c *outerCompositor) teardown() {
	if c.gfx != nil {
		c.gfx.cleanupShmProbe()
		c.gfx.discardPendingHostShm()
		c.gfx.flushShmGraceQueue()
		if c.gfx.isConfirmed() {
			_, _ = c.scr.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\")
		}
	}
	if mode2027 := c.caps.teardownMode2027(); mode2027 != "" {
		_, _ = c.scr.WriteString(mode2027)
	}
	_, _ = c.scr.WriteString("\x1b[?1004l\x1b[0 q\x1b]112\x07\x1b[?25h")
	c.scr.ShowCursor()
	c.scr.Reset()
	_ = c.scr.Flush()
	_ = c.backend.Stop()
	vt.CleanupOwnHostShm()
}

func (c *outerCompositor) handleWindowResize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	c.width = w
	c.height = h
	c.winPxW = 0
	c.winPxH = 0
	if c.app.isMobile() {
		c.app.input.resizeMode = false
	}
	c.scr.Resize(w, h)
	_, _ = c.scr.WriteString("\x1b[16t")
	c.app.panels.reconcileFocus()
	if c.outerFocused {
		c.app.reclaimOwnedSizes()
	}
	c.app.syncPaneSizesMode(false)
	c.justResized = true
	c.gfxNeedsRehydrate = true
	c.uiDirty = true
	c.caps.invalidateReanchor()
	c.gfx.clearPrevPlacements()
	c.app.timers.armResize()
}

func (c *outerCompositor) handleCellPixelSize(pxW, pxH uint32) {
	if pxW == 0 || pxH == 0 {
		return
	}
	oldW, oldH := c.cellPixels()
	if pxW == oldW && pxH == oldH {
		return
	}
	c.cellPxW = pxW
	c.cellPxH = pxH
	a := c.app
	disp := envDisplay(&a.pal, pxW, pxH)
	for _, rt := range a.runtimes {
		rt.vt.SetCellPixels(pxW, pxH)
		if s := rt.getStream(); s != nil {
			_ = s.SendFacts(disp)
		}
	}
	c.gfx.clearPrevPlacements()
	c.uiDirty = true
}

func (c *outerCompositor) handleKittyProbeReply(e *uv.KittyGraphicsEvent) {
	okPayload := len(e.Payload) == 0 || string(e.Payload) == "OK"
	if e.Options.ID == int(kittyShmProbeID) {
		c.handleKittyShmReply(okPayload)
		return
	}
	if !okPayload || !c.gfx.confirmDirect() {
		return
	}
	for _, rt := range c.app.runtimes {
		rt.vt.SetGraphicsConfig(c.app.cfg.KittyGraphics, paneGraphicsSink{hg: c.gfx, addr: rt.addr, pane: rt.vt})
		if rt.machine == "" && c.app.cfg.KittyGraphics && c.gfx.isShmConfirmed() {
			rt.vt.SetGraphicsShmEnabled(true)
		}
		rt.vt.RehydrateHostGraphics()
	}
	c.app.loop.markFrameDirty()
}

func (c *outerCompositor) handleKittyShmReply(okPayload bool) {
	if !okPayload || !c.gfx.confirmShm() {
		c.gfx.cleanupShmProbe()
		return
	}
	for _, rt := range c.app.runtimes {
		if rt.machine == "" && c.app.cfg.KittyGraphics && c.gfx.isConfirmed() {
			rt.vt.SetGraphicsShmEnabled(true)
		}
	}
}

func (c *outerCompositor) handleModeReport(ev *uv.ModeReportEvent) {
	pixelChanged, graphemeChanged, enableGrapheme := c.caps.handleModeReport(ev)
	if enableGrapheme && c.scr != nil {
		_, _ = c.scr.WriteString("\x1b[?2027h")
		_ = c.scr.Flush()
		if c.width > 0 && c.height > 0 {
			c.scr.Resize(c.width, c.height)
		}
		c.justResized = true
		c.uiDirty = true
		c.app.loop.markFrameDirty()
	}
	if pixelChanged {
		c.updateMouseMode()
		c.app.loop.markFrameDirty()
	}
	if graphemeChanged {
		c.uiDirty = true
		c.app.loop.markFrameDirty()
	}
}

func (c *outerCompositor) updateMouseMode() {
	if !c.app.cfg.Mouse {
		return
	}
	wantAny, wantPixel := false, false
	if rt := c.app.activeRuntime(); rt != nil {
		wantAny = rt.vt.MouseAnyMotionEnabled()
		wantPixel = rt.vt.MousePixelEnabled() && c.caps.pixelMouseSupported()
	}
	if wantAny != c.outerMouseAny {
		c.outerMouseAny = wantAny
		if wantAny {
			c.scr.SetMouseMode(uv.MouseModeMotion)
		} else {
			c.scr.SetMouseMode(uv.MouseModeDrag)
		}
	}
	if wantPixel != c.outerMousePixel {
		c.outerMousePixel = wantPixel
		if wantPixel {
			c.scr.SetMouseEncoding(uv.MouseEncodingSGRPixel)
		} else {
			c.scr.SetMouseEncoding(uv.MouseEncodingSGR)
		}
	}
}

func (c *outerCompositor) updateKeyboardMode() {
	wantFlags := 0
	if c.app.panels.focus != panelNone || len(c.app.input.modals) > 0 || c.app.input.suppressRepeatCode != 0 {
		wantFlags |= ansi.KittyReportEventTypes
	}
	if rt := c.app.activeRuntime(); rt != nil {
		kf, _ := rt.vt.KeyboardState()
		if kf&ansi.KittyReportEventTypes != 0 {
			wantFlags |= ansi.KittyReportEventTypes
		}
		if kf&ansi.KittyReportAllKeysAsEscapeCodes != 0 {
			wantFlags |= ansi.KittyReportAllKeysAsEscapeCodes | ansi.KittyReportAssociatedKeys
		}
	}
	if wantFlags == c.outerKittyFlags {
		return
	}
	c.outerKittyFlags = wantFlags
	c.scr.SetKeyboardEnhancements(&uv.KeyboardEnhancements{
		DisambiguateEscapeCodes:    true,
		ReportAlternateKeys:        true,
		ReportEventTypes:           wantFlags&ansi.KittyReportEventTypes != 0,
		ReportAllKeysAsEscapeCodes: wantFlags&ansi.KittyReportAllKeysAsEscapeCodes != 0,
		ReportAssociatedText:       wantFlags&ansi.KittyReportAssociatedKeys != 0,
	})
	if wantFlags&ansi.KittyReportEventTypes != 0 && !c.app.input.sawRelease {
		_, _ = c.scr.WriteString(ansi.RequestKittyKeyboard)
	}
}

func (c *outerCompositor) emitOSC52(text string) {
	_, _ = c.scr.WriteString(ansi.SetClipboard(ansi.SystemClipboard, text))
}

func (c *outerCompositor) renderFrame() {
	if c.width <= 0 || c.height <= 0 {
		return
	}
	a := c.app
	a.input.hitmap.Reset()
	full := uv.Rect(0, 0, c.width, c.height)
	fillRect(c.scr, full, uv.Style{Bg: a.theme.CanvasBg})

	wasZoomed := a.panels.drawerZoomed
	a.panels.reconcileFocus()
	if wasZoomed && !a.panels.drawerZoomed {
		c.gfxNeedsRehydrate = true
		a.syncPaneSizes()
	}
	layout := a.currentBentoLayout()
	var visPanes []visiblePanePlacement
	var cur *uv.Cursor
	if layout.mobile {
		visPanes, cur = c.drawMobileView(c.scr, &layout, &a.input.hitmap)
	} else {
		visPanes, cur = c.drawDesktopBody(&layout, &a.input.hitmap)
	}
	if !layout.mobile && !layout.bottom.Empty() {
		c.drawStatusBar(c.scr, layout.bottom, &a.input.hitmap)
	}

	var occluders []uv.Rectangle
	if len(a.input.modals) > 0 {
		cur = nil
		occluders = c.drawModals(c.scr, full, &a.input.hitmap)
	}
	if layout.mobile && !layout.bottom.Empty() {
		c.drawStatusBar(c.scr, layout.bottom, &a.input.hitmap)
	}
	if toastRect := c.drawToast(c.scr, full, layout.bottom, &a.input.hitmap); !toastRect.Empty() {
		occluders = append(occluders, toastRect)
	}

	justResized := c.justResized
	c.justResized = false
	rehydrateNow := (c.gfxNeedsRehydrate || justResized) && !a.timers.resizeArmed
	preGfx, postGfx, delGfx := c.prepareFrameGraphics(rehydrateNow, visPanes, occluders)

	c.updateMouseMode()
	c.updateKeyboardMode()

	c.flushScreenAndGraphics(justResized, rehydrateNow, preGfx, postGfx, delGfx, cur)
	c.lastRenderAt = time.Now()
}

func (c *outerCompositor) drawDesktopBody(layout *bentoLayout, hits *HitMap) (visPanes []visiblePanePlacement, cur *uv.Cursor) {
	a := c.app
	if !layout.side.Empty() {
		a.panels.drawSidebar(c.scr, layout.side, layout.sideGap, hits)
	}
	c.drawTabBar(c.scr, layout.tabBar, hits)
	if layout.panes.Empty() {
		updateRuntimeVisibility(a.runtimes, nil)
	} else {
		visPanes, cur = c.drawPaneLayer(c.scr, layout.panes, hits)
	}
	if !layout.drawer.Empty() {
		a.panels.drawer.maybeRefresh()
		a.panels.drawer.drawDrawer(c.scr, layout.drawer, layout.drawerGap, hits)
	}
	c.drawViewerSlot(layout.viewer, hits)
	return visPanes, cur
}

func (c *outerCompositor) drawViewerSlot(rect uv.Rectangle, hits *HitMap) {
	d := &c.app.panels.drawer
	if rect.Empty() {
		if d.viewer.imgHostID != 0 {
			d.viewer.clearKittyImage()
		}
		return
	}
	if d.diff.open {
		if d.viewer.imgHostID != 0 {
			d.viewer.clearKittyImage()
		}
		d.diff.drawBox(c.scr, rect, hits)
		return
	}
	d.viewer.drawBox(c.scr, rect, hits)
}

func (c *outerCompositor) prepareFrameGraphics(rehydrateNow bool, visPanes []visiblePanePlacement, occluders []uv.Rectangle) (preGfx, postGfx, delGfx []byte) {
	if !c.gfx.isConfirmed() {
		return nil, nil, nil
	}
	pxW, pxH := c.cellPixels()
	// Take image-free deletes BEFORE diffing so a concurrent d=I cannot race ahead of a put.
	delGfx = c.gfx.takeDelBytes()
	switch {
	case rehydrateNow:
		c.gfx.clearPrevPlacements()
		c.gfx.beginRehydrate()
		for _, rt := range c.app.runtimes {
			rt.vt.RehydrateHostGraphics()
		}
		c.app.panels.drawer.viewer.rehydrateKittyImage()
		preGfx = c.gfx.endRehydrate()
		_, postGfx = c.gfx.computePlacementDiff(visPanes, occluders, pxW, pxH)
		return preGfx, postGfx, delGfx
	case !c.gfxNeedsRehydrate || !c.app.timers.resizeArmed:
		preDeletes, putBytes := c.gfx.computePlacementDiff(visPanes, occluders, pxW, pxH)
		if len(preDeletes) > 0 {
			preGfx = append(preGfx, preDeletes...)
		}
		postGfx = putBytes
	}
	// Take uploads AFTER computePlacementDiff so every emitted a=p is preceded by its upload.
	if uploads := c.gfx.takePreBytes(); len(uploads) > 0 {
		preGfx = append(uploads, preGfx...)
	}
	return preGfx, postGfx, delGfx
}

func (c *outerCompositor) flushScreenAndGraphics(justResized, rehydrateNow bool, preGfx, postGfx, delGfx []byte, cur *uv.Cursor) {
	c.renderOuterScreen(justResized, rehydrateNow, preGfx)
	// Save s.rend's post-Render cursor + SGR once before postGfx, delGfx, and explicit cursor bytes.
	// Emit uploads (preGfx) before scr.Render, new placements (postGfx) after Render,
	// and deletes (delGfx) AFTER postGfx — all inside the same outer ?2026h..l flush.
	_, _ = c.scr.WriteString("\x1b7")
	c.cursorSaved = true
	if len(postGfx) > 0 {
		_, _ = c.scr.Write(postGfx)
	}
	if len(delGfx) > 0 {
		_, _ = c.scr.Write(delGfx)
	}
	c.writeOuterCursor(cur)
	_ = c.scr.Flush()
}

func (c *outerCompositor) renderOuterScreen(justResized, rehydrateNow bool, preGfx []byte) {
	if justResized {
		// scr.Resize resets s.rend's cursor/SGR model and emits ESC[2J.
		c.cursorSaved = false
		c.lastCursor = cursorSnapshot{}
		c.scr.Render()
		c.caps.writeReanchor(c.scr, c.width, c.height, true)
		if rehydrateNow {
			c.gfxNeedsRehydrate = false
			if len(preGfx) > 0 {
				_, _ = c.scr.Write(preGfx)
			}
		}
		return
	}
	if c.cursorSaved {
		_, _ = c.scr.WriteString("\x1b8")
		c.cursorSaved = false
	}
	if len(preGfx) > 0 && !rehydrateNow {
		_, _ = c.scr.Write(preGfx)
	}
	c.scr.Render()
	c.caps.writeReanchor(c.scr, c.width, c.height, false)
	if rehydrateNow {
		c.gfxNeedsRehydrate = false
		if len(preGfx) > 0 {
			_, _ = c.scr.Write(preGfx)
		}
	}
}

func (c *outerCompositor) writeOuterCursor(cur *uv.Cursor) {
	if cur == nil || cur.Hidden {
		if !c.lastCursor.valid || c.lastCursor.visible {
			_, _ = c.scr.WriteString("\x1b[?25l")
		}
		c.lastCursor = cursorSnapshot{valid: true, visible: false}
		return
	}
	prev := c.lastCursor
	var buf bytes.Buffer
	if !prev.valid || prev.shape != cur.Shape || prev.blink != cur.Blink {
		_ = uv.EncodeCursorStyle(&buf, cur.Shape, cur.Blink)
	}
	if cur.Color != nil && (!prev.valid || !sameColor(prev.color, cur.Color)) {
		_ = uv.EncodeCursorColor(&buf, cur.Color)
	}
	// Always emit CUP on every rendered frame because scr.Render() and postGfx
	// leave the physical cursor stranded on the last modified cell.
	_, _ = fmt.Fprintf(&buf, "\x1b[%d;%dH", cur.Y+1, cur.X+1)
	if !prev.valid || !prev.visible {
		buf.WriteString("\x1b[?25h")
	}
	if buf.Len() > 0 {
		_, _ = c.scr.Write(buf.Bytes())
	}
	c.lastCursor = cursorSnapshot{
		valid:   true,
		visible: true,
		x:       cur.X,
		y:       cur.Y,
		shape:   cur.Shape,
		blink:   cur.Blink,
		color:   cur.Color,
	}
}
