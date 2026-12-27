package tui

import (
	"bytes"
	"fmt"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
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
	outerFocused      bool
	outerMouseAny     bool
	outerKittyFlags   int
	lastCursor        cursorSnapshot
	cursorSaved       bool
	justResized       bool
	gfxNeedsRehydrate bool
	uiDirty           bool
	lastRenderAt      time.Time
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
	} else {
		c.width = max(1, c.scr.Width())
		c.height = max(1, c.scr.Height())
	}
	c.scr.Resize(c.width, c.height)
	c.justResized = true
	c.gfx.clearPrevPlacements()
}

func (c *outerCompositor) teardown() {
	if c.gfx != nil {
		c.gfx.cleanupShmProbe()
		if c.gfx.isConfirmed() {
			_, _ = c.scr.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\")
		}
	}
	_, _ = c.scr.WriteString("\x1b[?2027l\x1b[?1004l\x1b[0 q\x1b]112\x07\x1b[?25h")
	c.scr.ShowCursor()
	c.scr.Reset()
	_ = c.scr.Flush()
	_ = c.backend.Stop()
}

func (c *outerCompositor) handleWindowResize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	c.width = w
	c.height = h
	c.scr.Resize(w, h)
	c.app.panels.reconcileFocus()
	if c.outerFocused {
		c.app.reclaimOwnedSizes()
	}
	c.app.syncPaneSizesMode(false)
	c.justResized = true
	c.gfxNeedsRehydrate = true
	c.uiDirty = true
	c.gfx.clearPrevPlacements()
	c.app.timers.armResize()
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

func (c *outerCompositor) updateMouseMode() {
	if !c.app.cfg.Mouse {
		return
	}
	wantAny := false
	if rt := c.app.activeRuntime(); rt != nil {
		wantAny = rt.vt.MouseAnyMotionEnabled()
	}
	if wantAny == c.outerMouseAny {
		return
	}
	c.outerMouseAny = wantAny
	if wantAny {
		c.scr.SetMouseMode(uv.MouseModeMotion)
	} else {
		c.scr.SetMouseMode(uv.MouseModeDrag)
	}
}

func (c *outerCompositor) updateKeyboardMode() {
	wantFlags := 0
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

	layout := a.currentBentoLayout()
	a.panels.reconcileFocus()
	if !layout.side.Empty() {
		a.panels.drawSidebar(c.scr, layout.side, layout.sideGap, &a.input.hitmap)
	}
	c.drawTabBar(c.scr, layout.tabBar, &a.input.hitmap)
	visPanes, cur := c.drawPaneLayer(c.scr, layout.panes, &a.input.hitmap)
	if !layout.drawer.Empty() {
		a.panels.drawer.maybeRefresh()
		a.panels.drawer.drawDrawer(c.scr, layout.drawer, layout.drawerGap, &a.input.hitmap)
	}
	if !layout.bottom.Empty() {
		c.drawStatusBar(c.scr, layout.bottom, &a.input.hitmap)
	}

	var occluders []uv.Rectangle
	if len(a.input.modals) > 0 {
		cur = nil
		occluders = c.drawModals(c.scr, full, &a.input.hitmap)
	}
	if toastRect := c.drawToast(c.scr, full, layout.bottom); !toastRect.Empty() {
		occluders = append(occluders, toastRect)
	}

	justResized := c.justResized
	c.justResized = false
	rehydrateNow := (c.gfxNeedsRehydrate || justResized) && !a.timers.resizeArmed
	preGfx, postGfx := c.prepareFrameGraphics(rehydrateNow, visPanes, occluders)

	c.updateMouseMode()
	c.updateKeyboardMode()

	c.flushScreenAndGraphics(justResized, rehydrateNow, preGfx, postGfx, cur)
	c.lastRenderAt = time.Now()
}

func (c *outerCompositor) prepareFrameGraphics(rehydrateNow bool, visPanes []visiblePanePlacement, occluders []uv.Rectangle) (preGfx, postGfx []byte) {
	if !c.gfx.isConfirmed() {
		return nil, nil
	}
	preGfx = c.gfx.takePreBytes()
	switch {
	case rehydrateNow:
		c.gfx.clearPrevPlacements()
		_, postGfx = c.gfx.computePlacementDiff(visPanes, occluders)
	case !c.gfxNeedsRehydrate || !c.app.timers.resizeArmed:
		delBytes, putBytes := c.gfx.computePlacementDiff(visPanes, occluders)
		if len(delBytes) > 0 {
			preGfx = append(preGfx, delBytes...)
		}
		postGfx = putBytes
	}
	return preGfx, postGfx
}

func (c *outerCompositor) flushScreenAndGraphics(justResized, rehydrateNow bool, preGfx, postGfx []byte, cur *uv.Cursor) {
	c.renderOuterScreen(justResized, rehydrateNow, preGfx)
	// Save s.rend's post-Render cursor + SGR once before postGfx and explicit cursor bytes.
	_, _ = c.scr.WriteString("\x1b7")
	c.cursorSaved = true
	if len(postGfx) > 0 {
		_, _ = c.scr.Write(postGfx)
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
		if rehydrateNow {
			c.gfxNeedsRehydrate = false
			c.writePostResizeGraphics(preGfx)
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
	if rehydrateNow {
		c.gfxNeedsRehydrate = false
		c.writePostResizeGraphics(preGfx)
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

func (c *outerCompositor) writePostResizeGraphics(preGfx []byte) {
	if !c.gfx.isConfirmed() {
		return
	}
	for _, rt := range c.app.runtimes {
		rt.vt.RehydrateHostGraphics()
	}
	rehydrated := c.gfx.takePreBytes()
	if len(preGfx) > 0 {
		_, _ = c.scr.Write(preGfx)
	}
	if len(rehydrated) > 0 {
		_, _ = c.scr.Write(rehydrated)
	}
}
