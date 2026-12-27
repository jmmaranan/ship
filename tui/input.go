package tui

import (
	"strconv"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

const (
	maxBurstKeys    = 64
	maxBurstBytes   = 4096
	doubleClickSpan = 400 * time.Millisecond
)

func (a *App) handleEvent(ev uv.Event) {
	switch e := ev.(type) {
	case uv.WindowSizeEvent:
		if e.Width > 0 && e.Height > 0 {
			a.width = e.Width
			a.height = e.Height
			a.scr.Resize(e.Width, e.Height)
			if !a.isSidebarRendered() {
				a.sidebarFocus = false
			}
			a.justResized = true
			a.uiDirty = true
			a.gfx.clearPrevPlacements()
			a.scheduleResize()
		}
	case uv.KittyGraphicsEvent:
		a.handleKittyProbeReply(&e)
	case uv.FocusEvent:
		a.uiDirty = true
		a.handleFocusChange(true)
	case uv.BlurEvent:
		a.uiDirty = true
		a.handleFocusChange(false)
	case uv.KeyPressEvent:
		a.handleKeyPress(e)
	case uv.KeyReleaseEvent:
		a.forwardKeyRelease(e)
	case uv.PasteEvent:
		a.handlePaste(e)
	case uv.MouseClickEvent:
		a.handleMouseClick(e)
	case uv.MouseMotionEvent:
		a.handleMouseMotion(e)
	case uv.MouseReleaseEvent:
		a.handleMouseRelease(e)
	case uv.MouseWheelEvent:
		a.handleMouseWheel(e)
	}
}

func (a *App) handleKittyProbeReply(e *uv.KittyGraphicsEvent) {
	okPayload := len(e.Payload) == 0 || string(e.Payload) == "OK"
	if e.Options.ID == int(kittyShmProbeID) {
		a.handleKittyShmReply(okPayload)
		return
	}
	if !okPayload || !a.gfx.confirmDirect() {
		return
	}
	for _, rt := range a.runtimes {
		rt.vt.SetGraphicsConfig(a.cfg.KittyGraphics, paneGraphicsSink{hg: a.gfx, addr: rt.addr, pane: rt.vt})
		if rt.machine == "" && a.cfg.KittyGraphics && a.gfx.isShmConfirmed() {
			rt.vt.SetGraphicsShmEnabled(true)
		}
		rt.vt.RehydrateHostGraphics()
	}
	a.markFrameDirty()
}

func (a *App) handleKittyShmReply(okPayload bool) {
	if !okPayload || !a.gfx.confirmShm() {
		a.gfx.cleanupShmProbe()
		return
	}
	for _, rt := range a.runtimes {
		if rt.machine == "" && a.cfg.KittyGraphics && a.gfx.isConfirmed() {
			rt.vt.SetGraphicsShmEnabled(true)
		}
	}
}

func (a *App) handleFocusChange(focused bool) {
	a.outerFocused = focused
	// S4: herdr-core emits ESC[I / ESC[O itself on stream.Focus(bool).
	if rt := a.activeRuntime(); rt != nil {
		if s := rt.getStream(); s != nil {
			_ = s.Focus(focused)
		}
	}
	if focused {
		a.syncPaneSizes()
	}
}

func (a *App) forwardKeyRelease(e uv.KeyReleaseEvent) {
	// S6: never forward or cancel prefix chords on key release events.
	if len(a.modals) > 0 || a.prefixArmed || a.resizeMode || a.scrollMode || a.sidebarFocus {
		return
	}
	if rt := a.activeRuntime(); rt != nil {
		if b := rt.vt.EncodeKey(e); len(b) > 0 {
			rt.sendInput(b)
		}
	}
}

func (a *App) drainPendingEvents() {
	var burst []byte
	var burstRT *paneRuntime
	flushBurst := func() {
		if burstRT != nil && len(burst) > 0 {
			burstRT.sendInput(burst)
		}
		burst = burst[:0]
		burstRT = nil
	}
	for range maxBurstKeys {
		select {
		case ev, ok := <-a.backend.Events():
			if !ok {
				flushBurst()
				return
			}
			var handled bool
			burstRT, burst, handled = a.tryCoalesceEvent(ev, burstRT, burst, flushBurst)
			if handled {
				continue
			}
			flushBurst()
			a.handleEvent(ev)
		default:
			flushBurst()
			return
		}
	}
	flushBurst()
}

func (a *App) tryCoalesceEvent(
	ev uv.Event,
	burstRT *paneRuntime,
	burst []byte,
	flushBurst func(),
) (*paneRuntime, []byte, bool) {
	kp, isKey := ev.(uv.KeyPressEvent)
	if !isKey || !a.canCoalesceToPane(kp) {
		return burstRT, burst, false
	}
	rt := a.activeRuntime()
	if rt == nil {
		return burstRT, burst, false
	}
	b := rt.vt.EncodeKey(kp)
	if len(b) == 0 {
		return burstRT, burst, false
	}
	if burstRT != nil && burstRT != rt {
		flushBurst()
		burst = burst[:0]
	}
	burst = append(burst, b...)
	if len(burst) >= maxBurstBytes {
		rt.sendInput(burst)
		return nil, burst[:0], true
	}
	return rt, burst, true
}

func (a *App) canCoalesceToPane(ev uv.KeyPressEvent) bool {
	if len(a.modals) > 0 || a.prefixArmed || a.resizeMode || a.scrollMode || a.sidebarFocus {
		return false
	}
	if a.keymap.isPrefix(ev) {
		return false
	}
	if _, ok := a.keymap.matchDirect(ev); ok {
		return false
	}
	rt := a.activeRuntime()
	if rt == nil {
		return false
	}
	term, ok := a.session.Terminal(rt.addr)
	return ok && term.IsLive() && !term.IsLost()
}

func (a *App) handleKeyPress(ev uv.KeyPressEvent) {
	if len(a.modals) > 0 {
		a.uiDirty = true
		top := a.modals[len(a.modals)-1]
		topSeq := top.seq
		_, closeModal := top.modal.HandleKey(ev)
		if closeModal {
			a.popModalBySeq(topSeq)
		}
		return
	}
	if a.prefixArmed {
		a.uiDirty = true
		a.handlePrefixedKey(ev)
		return
	}
	if a.resizeMode {
		a.uiDirty = true
		a.handleResizeModeKey(ev)
		return
	}
	if a.scrollMode {
		a.uiDirty = true
		a.handleScrollModeKey(ev)
		return
	}
	if a.sidebarFocus {
		a.uiDirty = true
		a.handleSidebarKey(ev)
		return
	}
	if a.keymap.isPrefix(ev) {
		a.uiDirty = true
		a.prefixArmed = true
		return
	}
	if kb, ok := a.keymap.matchDirect(ev); ok {
		a.uiDirty = true
		_, _ = a.dispatchAction(kb.Action, stringMapToAny(kb.Args))
		return
	}
	a.forwardKeyToActivePane(ev)
}

func isModifierOnlyKey(code rune) bool {
	switch code {
	case uv.KeyLeftShift, uv.KeyRightShift,
		uv.KeyLeftCtrl, uv.KeyRightCtrl,
		uv.KeyLeftAlt, uv.KeyRightAlt,
		uv.KeyLeftSuper, uv.KeyRightSuper,
		uv.KeyLeftHyper, uv.KeyRightHyper,
		uv.KeyLeftMeta, uv.KeyRightMeta,
		uv.KeyCapsLock, uv.KeyNumLock, uv.KeyScrollLock:
		return true
	default:
		return false
	}
}

func (a *App) handlePrefixedKey(ev uv.KeyPressEvent) {
	if isModifierOnlyKey(ev.Key().Code) {
		return
	}
	a.prefixArmed = false
	if ev.Key().Code == uv.KeyEscape {
		return
	}
	if a.keymap.isPrefix(ev) {
		a.forwardKeyToActivePane(ev)
		return
	}
	if kb, ok := a.keymap.matchPrefixed(ev); ok {
		_, _ = a.dispatchAction(kb.Action, stringMapToAny(kb.Args))
	}
}

func (a *App) handleResizeModeKey(ev uv.KeyPressEvent) {
	k := ev.Key()
	step := 2
	if k.Mod.Contains(uv.ModShift) {
		step = 6
	}
	switch k.Code {
	case uv.KeyEscape, uv.KeyEnter, 'q':
		a.resizeMode = false
	case '=':
		a.session.EqualizeActiveTab()
		a.syncPaneSizes()
	case 'h', 'H', uv.KeyLeft:
		a.resizeFocusedPane(ship.NodeRow, -step)
	case 'l', 'L', uv.KeyRight:
		a.resizeFocusedPane(ship.NodeRow, step)
	case 'k', 'K', uv.KeyUp:
		a.resizeFocusedPane(ship.NodeColumn, -step)
	case 'j', 'J', uv.KeyDown:
		a.resizeFocusedPane(ship.NodeColumn, step)
	}
}

func (a *App) handleScrollModeKey(ev uv.KeyPressEvent) {
	rt := a.activeRuntime()
	if rt == nil {
		a.scrollMode = false
		return
	}
	k := ev.Key()
	_, rows := rt.vt.Size()
	half := max(1, rows/2)
	// S5: check shifted 'G' before unshifted 'g'.
	if k.Text == "G" || k.ShiftedCode == 'G' || k.Code == 'G' || (k.Code == 'g' && k.Mod.Contains(uv.ModShift)) {
		rt.vt.ScrollToBottom()
		return
	}
	switch k.Code {
	case 'q', uv.KeyEscape:
		rt.vt.ScrollToBottom()
		a.scrollMode = false
	case 'k', uv.KeyUp:
		rt.vt.ScrollBy(1)
	case 'j', uv.KeyDown:
		rt.vt.ScrollBy(-1)
	case 'u', uv.KeyPgUp:
		rt.vt.ScrollBy(half)
	case 'd', uv.KeyPgDown:
		rt.vt.ScrollBy(-half)
	case 'g':
		rt.vt.ScrollBy(rt.vt.ScrollbackLen())
	}
}

// handleSidebarFoldKey folds (h/←) or opens (l/→/Enter) the focused box and reports whether it used the key.
func (a *App) handleSidebarFoldKey(code rune) bool {
	folded := &a.spacesFolded
	if a.sidebarSec == 1 {
		folded = &a.herdFolded
	}
	switch code {
	case 'h', uv.KeyLeft:
		*folded = true
		return true
	case 'l', uv.KeyRight, uv.KeyEnter:
		if *folded {
			*folded = false
			return true
		}
	}
	// Nothing in a folded box is on screen to act on.
	return *folded && code != uv.KeyEscape && code != uv.KeyTab && code != 'n'
}

func (a *App) handleSidebarKey(ev uv.KeyPressEvent) {
	k := ev.Key()
	if a.handleSidebarFoldKey(k.Code) {
		return
	}
	// S5: match Kitty/legacy '*' before switch on k.Code.
	if k.Text == "*" || k.ShiftedCode == '*' || k.Code == '*' {
		a.sidebarPinSelected()
		return
	}
	switch k.Code {
	case uv.KeyEscape:
		a.sidebarFocus = false
	case uv.KeyTab:
		a.sidebarSec = 1 - a.sidebarSec
		a.sidebarCursor = 0
	case 'j', uv.KeyDown:
		a.sidebarCursor++
		a.clampSidebarCursor()
	case 'k', uv.KeyUp:
		a.sidebarCursor = max(0, a.sidebarCursor-1)
	case uv.KeyEnter:
		a.activateSidebarCursor()
	case 'n':
		a.actionNewSpace()
	case 'u':
		a.sidebarMarkSeenSelected()
	}
}

func (a *App) sidebarPinSelected() {
	if a.sidebarSec != 1 {
		return
	}
	terms := a.sortedHerdTerminals()
	if a.sidebarCursor >= 0 && a.sidebarCursor < len(terms) {
		a.togglePinTerminal(terms[a.sidebarCursor].Address)
	}
}

func (a *App) sidebarMarkSeenSelected() {
	if a.sidebarSec != 1 {
		return
	}
	terms := a.sortedHerdTerminals()
	if a.sidebarCursor >= 0 && a.sidebarCursor < len(terms) {
		a.maybeAdvanceSeen(terms[a.sidebarCursor].Address)
	}
}

func (a *App) clampSidebarCursor() {
	n := len(a.sidebarSpacesList())
	if a.sidebarSec == 1 {
		n = len(a.sortedHerdTerminals())
	}
	if n == 0 {
		a.sidebarCursor = 0
		return
	}
	if a.sidebarCursor >= n {
		a.sidebarCursor = n - 1
	}
}

func (a *App) activateSidebarCursor() {
	if a.sidebarSec == 0 {
		items := a.sidebarSpacesList()
		if a.sidebarCursor >= 0 && a.sidebarCursor < len(items) {
			it := items[a.sidebarCursor]
			a.session.SelectSpace(it.machine, it.space.ID)
			a.sidebarFocus = false
			a.reconcileAttachments()
			a.syncPaneSizes()
		}
		return
	}
	terms := a.sortedHerdTerminals()
	if a.sidebarCursor >= 0 && a.sidebarCursor < len(terms) {
		a.sidebarFocus = false
		a.focusOrMountTerminal(terms[a.sidebarCursor].Address)
	}
}

func (a *App) flushPendingResize() {
	if a.resizeArmed || a.remoteSizeYielded {
		if a.resizeArmed {
			a.resizeArmed = false
			stopTimer(a.resizeTimer)
		}
		a.remoteSizeYielded = false
		a.syncPaneSizes()
		a.uiDirty = true
	}
}

func (a *App) forwardKeyToActivePane(ev uv.KeyPressEvent) {
	addr := a.activeTerminalAddr()
	if addr == "" {
		return
	}
	term, ok := a.session.Terminal(addr)
	if !ok {
		return
	}
	// M5: handle finished/lost Enter (respawn) and x (close) even without a live Stream.
	if term.IsLost() || !term.IsLive() {
		a.uiDirty = true
		switch ev.Key().Code {
		case uv.KeyEnter:
			a.respawnFocusedPane()
		case 'x':
			a.closeFocusedPane()
		}
		return
	}
	rt := a.runtimes[addr]
	if rt == nil || rt.getStream() == nil {
		return
	}
	if rt.vt.ScrollOffset() > 0 && !rt.vt.IsAltScreen() {
		rt.vt.ScrollToBottom()
		a.uiDirty = true
	}
	if a.outerFocused {
		a.flushPendingResize()
	}
	a.maybeAdvanceSeen(rt.addr)
	if b := rt.vt.EncodeKey(ev); len(b) > 0 {
		rt.sendInput(b)
	}
}

func (a *App) activeTerminalAddr() string {
	return a.session.ActiveTerminalAddr()
}

func (a *App) handlePaste(ev uv.PasteEvent) {
	if len(a.modals) > 0 {
		a.uiDirty = true
		_ = a.modals[len(a.modals)-1].modal.HandlePaste(ev)
		return
	}
	rt := a.activeRuntime()
	if rt == nil {
		return
	}
	if rt.vt.ScrollOffset() > 0 && !rt.vt.IsAltScreen() {
		rt.vt.ScrollToBottom()
		a.uiDirty = true
	}
	if a.outerFocused {
		a.flushPendingResize()
	}
	a.maybeAdvanceSeen(rt.addr)
	if b := rt.vt.EncodePaste(ev.Content); len(b) > 0 {
		rt.sendInput(b)
	}
}

func (a *App) handleMouseClick(ev uv.MouseClickEvent) {
	m := ev.Mouse()
	if m.Button == uv.MouseLeft {
		if onMove, onEnd, ok := a.hitmap.dispatchDragStart(m.X, m.Y); ok {
			a.uiDirty = true
			a.drag = dragLatch{active: true, onMove: onMove, onEnd: onEnd}
			return
		}
	}
	hit := a.hitmap.dispatchClick
	if m.Button != uv.MouseLeft {
		hit = a.hitmap.paneAt // other buttons belong to programs; they must not press ship's own buttons
	}
	paneAddr, inner, handled := hit(m.X, m.Y)
	if !handled {
		return
	}
	if paneAddr == "" {
		a.uiDirty = true
		return
	}
	prevAddr := a.activeTerminalAddr()
	a.focusOrMountTerminal(paneAddr)
	if a.activeTerminalAddr() != prevAddr {
		a.uiDirty = true
	}
	rt := a.runtimes[paneAddr]
	if rt == nil {
		return
	}
	col, row := m.X-inner.Min.X, m.Y-inner.Min.Y
	if !m.Mod.Contains(uv.ModShift) && rt.vt.MouseTrackingEnabled() {
		if b := rt.vt.EncodeMouse(ev, col, row); len(b) > 0 {
			rt.sendInput(b)
		}
		return
	}
	if m.Button == uv.MouseLeft {
		a.uiDirty = true
		a.beginMouseSelection(rt, inner, m.X, m.Y)
	}
}

func (a *App) beginMouseSelection(rt *paneRuntime, inner uv.Rectangle, x, y int) {
	now := time.Now()
	if now.Sub(a.sel.lastClickT) <= doubleClickSpan && a.sel.lastClickX == x && a.sel.lastClickY == y {
		a.sel.clickCount++
	} else {
		a.sel.clickCount = 1
	}
	a.sel.lastClickT = now
	a.sel.lastClickX = x
	a.sel.lastClickY = y

	absRow := rt.vt.ViewportTopAbsRow() + (y - inner.Min.Y)
	col := x - inner.Min.X
	a.sel.active = true
	a.sel.dragMoved = false
	a.sel.paneAddr = rt.addr
	a.sel.paneInner = inner
	a.sel.lineMode = false

	switch a.sel.clickCount {
	case 2:
		if s, e, ok := rt.vt.WordBoundsAt(absRow, col); ok {
			a.sel.anchorRow, a.sel.endRow = absRow, absRow
			a.sel.anchorCol, a.sel.endCol = s, e
			rt.vt.SetSelection(absRow, s, absRow, e)
		}
	case 3:
		a.sel.lineMode = true
		if s, e, ok := rt.vt.LineBoundsAt(absRow); ok {
			a.sel.anchorRow, a.sel.endRow = absRow, absRow
			a.sel.anchorCol, a.sel.endCol = s, e
			rt.vt.SetSelection(absRow, s, absRow, e)
		}
	default:
		// M9: clear prior selection on plain single click without emitting OSC 52.
		a.sel.anchorRow, a.sel.endRow = absRow, absRow
		a.sel.anchorCol, a.sel.endCol = col, col
		rt.vt.ClearSelection()
	}
}

func (a *App) handleMouseMotion(ev uv.MouseMotionEvent) {
	m := ev.Mouse()
	if a.drag.active {
		a.uiDirty = true
		if a.drag.onMove != nil {
			a.drag.onMove(m.X, m.Y)
		}
		return
	}
	if a.sel.active {
		a.uiDirty = true
		a.updateSelectionMotion(m.X, m.Y)
		return
	}
	if paneAddr, inner, ok := a.hitmap.paneAt(m.X, m.Y); ok && !m.Mod.Contains(uv.ModShift) {
		if rt := a.runtimes[paneAddr]; rt != nil && rt.vt.MouseTrackingEnabled() {
			if b := rt.vt.EncodeMouse(ev, m.X-inner.Min.X, m.Y-inner.Min.Y); len(b) > 0 {
				rt.sendInput(b)
			}
		}
	}
}

func (a *App) updateSelectionMotion(x, y int) {
	rt := a.runtimes[a.sel.paneAddr]
	if rt == nil {
		return
	}
	inner := a.sel.paneInner
	if inner.Empty() {
		return
	}
	absRow := rt.vt.ViewportTopAbsRow() + max(0, min(inner.Dy()-1, y-inner.Min.Y))
	col := max(0, min(inner.Dx()-1, x-inner.Min.X))
	if absRow != a.sel.anchorRow || col != a.sel.anchorCol {
		a.sel.dragMoved = true
	}
	a.sel.endRow = absRow
	a.sel.endCol = col
	rt.vt.SetSelection(a.sel.anchorRow, a.sel.anchorCol, absRow, col)
}

func (a *App) handleMouseRelease(ev uv.MouseReleaseEvent) {
	m := ev.Mouse()
	if a.drag.active {
		a.uiDirty = true
		endFn := a.drag.onEnd
		a.drag = dragLatch{}
		if endFn != nil {
			endFn(m.X, m.Y)
		}
		return
	}
	if a.sel.active {
		a.uiDirty = true
		rt := a.runtimes[a.sel.paneAddr]
		shouldCopy := a.sel.dragMoved || a.sel.clickCount >= 2
		a.sel.active = false
		a.sel.dragMoved = false
		if rt != nil && shouldCopy {
			text := rt.vt.ExtractSelection(a.sel.anchorRow, a.sel.anchorCol, a.sel.endRow, a.sel.endCol, a.sel.lineMode)
			if text != "" {
				a.emitOSC52(text)
			}
		}
		return
	}
	if paneAddr, inner, ok := a.hitmap.paneAt(m.X, m.Y); ok && !m.Mod.Contains(uv.ModShift) {
		if rt := a.runtimes[paneAddr]; rt != nil && rt.vt.MouseTrackingEnabled() {
			if b := rt.vt.EncodeMouse(ev, m.X-inner.Min.X, m.Y-inner.Min.Y); len(b) > 0 {
				rt.sendInput(b)
			}
		}
	}
}

func (a *App) handleMouseWheel(ev uv.MouseWheelEvent) {
	m := ev.Mouse()
	delta := 0
	switch m.Button {
	case uv.MouseWheelUp:
		delta = 3
	case uv.MouseWheelDown:
		delta = -3
	}
	if delta == 0 {
		return
	}
	paneAddr, inner, handled := a.hitmap.dispatchWheel(m.X, m.Y, delta)
	if !handled {
		return
	}
	if paneAddr == "" {
		a.uiDirty = true
		return
	}
	rt := a.runtimes[paneAddr]
	if rt == nil {
		return
	}
	if !m.Mod.Contains(uv.ModShift) && (rt.vt.MouseTrackingEnabled() || rt.vt.IsAltScreen()) {
		if b := rt.vt.EncodeMouse(ev, m.X-inner.Min.X, m.Y-inner.Min.Y); len(b) > 0 {
			rt.sendInput(b)
		}
		return
	}
	a.uiDirty = true
	rt.vt.ScrollBy(delta)
}

func (a *App) emitOSC52(text string) {
	_, _ = a.scr.WriteString(ansi.SetClipboard(ansi.SystemClipboard, text))
}

func stringMapToAny(m map[string]string) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func argString(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	if v, ok := args[key]; ok {
		switch x := v.(type) {
		case string:
			return x
		case int:
			return strconv.Itoa(x)
		case float64:
			return strconv.Itoa(int(x))
		}
	}
	return ""
}
