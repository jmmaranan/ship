package tui

import (
	"strconv"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

const (
	maxBurstKeys    = 64
	maxBurstBytes   = 4096
	doubleClickSpan = 400 * time.Millisecond
)

// inputState owns keybinding dispatch, modal overlay stack, prefix/resize/scroll
// modes, HitMap mouse routing, drag latches, and text selection state.
type inputState struct {
	app          *App
	keymap       *compiledKeymap
	prefixArmed  bool
	resizeMode   bool
	scrollMode   bool
	modals       []modalEntry
	nextModalSeq uint64
	hitmap       HitMap
	drag         dragLatch
	sel          selectionState
}

func (in *inputState) pushModalNow(m Modal) {
	in.nextModalSeq++
	in.modals = append(in.modals, modalEntry{seq: in.nextModalSeq, modal: m})
	in.prefixArmed = false
	in.app.loop.markFrameDirty()
}

func (in *inputState) popModalNow(id string) bool {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if id == "" || in.modals[i].modal.ID() == id {
			in.modals = append(in.modals[:i], in.modals[i+1:]...)
			in.app.loop.markFrameDirty()
			return true
		}
	}
	return false
}

func (in *inputState) popModalBySeq(seq uint64) {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if in.modals[i].seq == seq {
			in.modals = append(in.modals[:i], in.modals[i+1:]...)
			in.app.loop.markFrameDirty()
			return
		}
	}
}

func (in *inputState) handleEvent(ev uv.Event) {
	a := in.app
	switch e := ev.(type) {
	case uv.WindowSizeEvent:
		a.comp.handleWindowResize(e.Width, e.Height)
	case uv.KittyGraphicsEvent:
		a.comp.handleKittyProbeReply(&e)
	case uv.FocusEvent:
		a.comp.uiDirty = true
		in.handleFocusChange(true)
	case uv.BlurEvent:
		a.comp.uiDirty = true
		in.handleFocusChange(false)
	case uv.KeyPressEvent:
		in.handleKeyPress(e)
	case uv.KeyReleaseEvent:
		in.forwardKeyRelease(e)
	case uv.PasteEvent:
		in.handlePaste(e)
	case uv.MouseClickEvent:
		in.handleMouseClick(e)
	case uv.MouseMotionEvent:
		in.handleMouseMotion(e)
	case uv.MouseReleaseEvent:
		in.handleMouseRelease(e)
	case uv.MouseWheelEvent:
		in.handleMouseWheel(e)
	}
}

func (in *inputState) handleFocusChange(focused bool) {
	a := in.app
	a.comp.outerFocused = focused
	if focused {
		a.reclaimOwnedSizes()
		a.syncPaneSizes()
	}
	// S4: herdr-core emits ESC[I / ESC[O itself on stream.Focus(bool).
	if rt := a.activeRuntime(); rt != nil {
		if s := rt.getStream(); s != nil {
			_ = s.Focus(focused)
		}
	}
}

func (in *inputState) forwardKeyRelease(e uv.KeyReleaseEvent) {
	// S6: never forward or cancel prefix chords on key release events.
	if len(in.modals) > 0 || in.prefixArmed || in.resizeMode || in.scrollMode || in.app.panels.focus != panelNone {
		return
	}
	if rt := in.app.activeRuntime(); rt != nil {
		if b := rt.vt.EncodeKey(e); len(b) > 0 {
			rt.sendInput(b)
		}
	}
}

func (in *inputState) drainPendingEvents() {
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
		case ev, ok := <-in.app.comp.backend.Events():
			if !ok {
				flushBurst()
				return
			}
			var handled bool
			burstRT, burst, handled = in.tryCoalesceEvent(ev, burstRT, burst, flushBurst)
			if handled {
				continue
			}
			flushBurst()
			in.handleEvent(ev)
		default:
			flushBurst()
			return
		}
	}
	flushBurst()
}

func (in *inputState) tryCoalesceEvent(
	ev uv.Event,
	burstRT *paneRuntime,
	burst []byte,
	flushBurst func(),
) (*paneRuntime, []byte, bool) {
	kp, isKey := ev.(uv.KeyPressEvent)
	if !isKey || !in.canCoalesceToPane(kp) {
		return burstRT, burst, false
	}
	rt := in.app.activeRuntime()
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

func (in *inputState) canCoalesceToPane(ev uv.KeyPressEvent) bool {
	if len(in.modals) > 0 || in.prefixArmed || in.resizeMode || in.scrollMode || in.app.panels.focus != panelNone {
		return false
	}
	if in.keymap.isPrefix(ev) {
		return false
	}
	if _, ok := in.keymap.matchDirect(ev); ok {
		return false
	}
	rt := in.app.activeRuntime()
	if rt == nil {
		return false
	}
	term, ok := in.app.session.Terminal(rt.addr)
	return ok && term.IsLive() && !term.IsLost()
}

func (in *inputState) handleKeyPress(ev uv.KeyPressEvent) {
	a := in.app
	if len(in.modals) > 0 {
		a.comp.uiDirty = true
		top := in.modals[len(in.modals)-1]
		topSeq := top.seq
		_, closeModal := top.modal.HandleKey(ev)
		if closeModal {
			in.popModalBySeq(topSeq)
		}
		return
	}
	if in.prefixArmed {
		a.comp.uiDirty = true
		in.handlePrefixedKey(ev)
		return
	}
	if in.resizeMode {
		a.comp.uiDirty = true
		in.handleResizeModeKey(ev)
		return
	}
	if in.scrollMode {
		a.comp.uiDirty = true
		in.handleScrollModeKey(ev)
		return
	}
	if in.keymap.isPrefix(ev) {
		a.comp.uiDirty = true
		in.prefixArmed = true
		return
	}
	if a.panels.focus != panelNone {
		a.comp.uiDirty = true
		a.panels.handleKey(ev)
		return
	}
	if kb, ok := in.keymap.matchDirect(ev); ok {
		a.comp.uiDirty = true
		_, _ = a.dispatchAction(kb.Action, stringMapToAny(kb.Args))
		return
	}
	in.forwardKeyToActivePane(ev)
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

func (in *inputState) handlePrefixedKey(ev uv.KeyPressEvent) {
	if isModifierOnlyKey(ev.Key().Code) {
		return
	}
	in.prefixArmed = false
	if ev.Key().Code == uv.KeyEscape {
		return
	}
	if in.keymap.isPrefix(ev) {
		in.forwardKeyToActivePane(ev)
		return
	}
	if kb, ok := in.keymap.matchPrefixed(ev); ok {
		_, _ = in.app.dispatchAction(kb.Action, stringMapToAny(kb.Args))
	}
}

func (in *inputState) handleResizeModeKey(ev uv.KeyPressEvent) {
	a := in.app
	k := ev.Key()
	step := 2
	if k.Mod.Contains(uv.ModShift) {
		step = 6
	}
	switch k.Code {
	case uv.KeyEscape, uv.KeyEnter, 'q':
		in.resizeMode = false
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

func (in *inputState) handleScrollModeKey(ev uv.KeyPressEvent) {
	rt := in.app.activeRuntime()
	if rt == nil {
		in.scrollMode = false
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
		in.scrollMode = false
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

func (in *inputState) flushPendingResize() {
	a := in.app
	if a.timers.cancelResize() || a.sync.remoteSizeYielded {
		a.reclaimOwnedSizes()
		a.syncPaneSizes()
		a.comp.uiDirty = true
	}
}

func (in *inputState) forwardKeyToActivePane(ev uv.KeyPressEvent) {
	a := in.app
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
		a.comp.uiDirty = true
		switch ev.Key().Code {
		case uv.KeyEnter:
			a.sync.respawnFocusedPane()
		case 'x':
			a.sync.closeFocusedPane()
		}
		return
	}
	rt := a.runtimes[addr]
	if rt == nil || rt.getStream() == nil {
		return
	}
	if rt.vt.ScrollOffset() > 0 && !rt.vt.IsAltScreen() {
		rt.vt.ScrollToBottom()
		a.comp.uiDirty = true
	}
	if a.comp.outerFocused {
		in.flushPendingResize()
	}
	a.sync.maybeAdvanceSeen(rt.addr)
	if b := rt.vt.EncodeKey(ev); len(b) > 0 {
		rt.sendInput(b)
	}
}

func (in *inputState) handlePaste(ev uv.PasteEvent) {
	a := in.app
	if len(in.modals) > 0 {
		a.comp.uiDirty = true
		_ = in.modals[len(in.modals)-1].modal.HandlePaste(ev)
		return
	}
	rt := a.activeRuntime()
	if rt == nil {
		return
	}
	if rt.vt.ScrollOffset() > 0 && !rt.vt.IsAltScreen() {
		rt.vt.ScrollToBottom()
		a.comp.uiDirty = true
	}
	if a.comp.outerFocused {
		in.flushPendingResize()
	}
	a.sync.maybeAdvanceSeen(rt.addr)
	if b := rt.vt.EncodePaste(ev.Content); len(b) > 0 {
		rt.sendInput(b)
	}
}

func (in *inputState) handleMouseClick(ev uv.MouseClickEvent) {
	a := in.app
	m := ev.Mouse()
	if m.Button == uv.MouseLeft {
		if onMove, onEnd, ok := in.hitmap.dispatchDragStart(m.X, m.Y); ok {
			a.comp.uiDirty = true
			in.drag = dragLatch{active: true, onMove: onMove, onEnd: onEnd}
			return
		}
	}
	hit := in.hitmap.dispatchClick
	if m.Button != uv.MouseLeft {
		hit = in.hitmap.paneAt // other buttons belong to programs; they must not press ship's own buttons
	}
	paneAddr, inner, handled := hit(m.X, m.Y)
	if !handled {
		return
	}
	if paneAddr == "" {
		a.comp.uiDirty = true
		return
	}
	if a.panels.focus != panelNone {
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
	col, row := m.X-inner.Min.X, m.Y-inner.Min.Y
	if !m.Mod.Contains(uv.ModShift) && rt.vt.MouseTrackingEnabled() {
		if b := rt.vt.EncodeMouse(ev, col, row); len(b) > 0 {
			rt.sendInput(b)
		}
		return
	}
	if m.Button == uv.MouseLeft {
		a.comp.uiDirty = true
		in.beginMouseSelection(rt, inner, m.X, m.Y)
	}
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
	if in.drag.active {
		a.comp.uiDirty = true
		if in.drag.onMove != nil {
			in.drag.onMove(m.X, m.Y)
		}
		return
	}
	if in.sel.active {
		a.comp.uiDirty = true
		in.updateSelectionMotion(m.X, m.Y)
		return
	}
	if paneAddr, inner, ok := in.hitmap.paneAt(m.X, m.Y); ok && !m.Mod.Contains(uv.ModShift) {
		if rt := a.runtimes[paneAddr]; rt != nil && rt.vt.MouseTrackingEnabled() {
			if b := rt.vt.EncodeMouse(ev, m.X-inner.Min.X, m.Y-inner.Min.Y); len(b) > 0 {
				rt.sendInput(b)
			}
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
	if in.drag.active {
		a.comp.uiDirty = true
		endFn := in.drag.onEnd
		in.drag = dragLatch{}
		if endFn != nil {
			endFn(m.X, m.Y)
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
	if paneAddr, inner, ok := in.hitmap.paneAt(m.X, m.Y); ok && !m.Mod.Contains(uv.ModShift) {
		if rt := a.runtimes[paneAddr]; rt != nil && rt.vt.MouseTrackingEnabled() {
			if b := rt.vt.EncodeMouse(ev, m.X-inner.Min.X, m.Y-inner.Min.Y); len(b) > 0 {
				rt.sendInput(b)
			}
		}
	}
}

func (in *inputState) handleMouseWheel(ev uv.MouseWheelEvent) {
	a := in.app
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
	paneAddr, inner, handled := in.hitmap.dispatchWheel(m.X, m.Y, delta)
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
	if !m.Mod.Contains(uv.ModShift) && (rt.vt.MouseTrackingEnabled() || rt.vt.IsAltScreen()) {
		if b := rt.vt.EncodeMouse(ev, m.X-inner.Min.X, m.Y-inner.Min.Y); len(b) > 0 {
			rt.sendInput(b)
		}
		return
	}
	a.comp.uiDirty = true
	rt.vt.ScrollBy(delta)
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
