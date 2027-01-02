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
	app                *App
	keymap             *compiledKeymap
	prefixArmed        bool
	prefixReleaseCode  rune
	prefixChordRelease rune
	suppressRepeatCode rune
	sawRelease         bool
	resizeMode         bool
	scrollMode         bool
	modals             []modalEntry
	nextModalSeq       uint64
	hitmap             HitMap
	drag               dragLatch
	sel                selectionState
	swallowLinkRelease bool
	lastSaveAt         time.Time
	renameTracks       map[string]*paneRenameTrack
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
			in.drag = dragLatch{}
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
			in.drag = dragLatch{}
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
	case uv.CellSizeEvent, uv.PixelSizeEvent:
		in.handleCellOrPixelEvent(e)
	case uv.KittyGraphicsEvent:
		a.comp.handleKittyProbeReply(&e)
	case uv.ModeReportEvent:
		a.comp.handleModeReport(&e)
	case uv.FocusEvent, uv.BlurEvent:
		a.comp.uiDirty = true
		_, isFocus := ev.(uv.FocusEvent)
		in.handleFocusChange(isFocus)
	case uv.KeyPressEvent:
		in.handleKeyPress(e)
	case uv.KeyboardEnhancementsEvent:
		in.sawRelease = in.sawRelease || e.SupportsKeyReleases()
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

func (in *inputState) handleCellOrPixelEvent(ev uv.Event) {
	a := in.app
	switch e := ev.(type) {
	case uv.CellSizeEvent:
		if e.Width > 0 && e.Height > 0 {
			a.comp.winPxW = 0
			a.comp.winPxH = 0
			a.comp.handleCellPixelSize(safeUint32(e.Width), safeUint32(e.Height))
		}
	case uv.PixelSizeEvent:
		if a.comp.width > 0 && a.comp.height > 0 && e.Width > 0 && e.Height > 0 {
			a.comp.winPxW = safeUint32(e.Width)
			a.comp.winPxH = safeUint32(e.Height)
			pxW := safeUint32(e.Width / a.comp.width)
			pxH := safeUint32(e.Height / a.comp.height)
			if pxW > 0 && pxH > 0 {
				a.comp.handleCellPixelSize(pxW, pxH)
			}
		}
	}
}

func (in *inputState) handleFocusChange(focused bool) {
	a := in.app
	a.comp.outerFocused = focused
	if focused {
		a.reclaimOwnedSizes()
		a.syncPaneSizes()
		a.timers.syncDrawerPoll(a.panels.drawer.shouldAutoRefresh())
		a.panels.drawer.scheduleAutoRefresh()
	} else {
		in.drag = dragLatch{}
		in.sel.active = false
		in.suppressRepeatCode = 0
		a.timers.syncDrawerPoll(false)
	}
	// S4: herdr-core emits ESC[I / ESC[O itself on stream.Focus(bool).
	if rt := a.activeRuntime(); rt != nil {
		if s := rt.getStream(); s != nil {
			_ = s.Focus(focused)
		}
	}
}

func (in *inputState) forwardKeyRelease(e uv.KeyReleaseEvent) {
	code := e.Key().Code
	if in.prefixReleaseCode != 0 && code == in.prefixReleaseCode {
		in.prefixReleaseCode = 0
		return
	}
	if in.prefixChordRelease != 0 && code == in.prefixChordRelease {
		in.prefixChordRelease = 0
		return
	}
	if in.suppressRepeatCode != 0 && code == in.suppressRepeatCode {
		in.suppressRepeatCode = 0
		return
	}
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
	// Match handleKeyPress: clear any pending suppressed releases when a
	// non-prefixed key press is forwarded through the coalesced fast path.
	in.prefixReleaseCode = 0
	in.prefixChordRelease = 0
	in.app.stateStore.cancelPendingRestore()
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

func shouldSuppressRepeat(in *inputState, k uv.Key) bool {
	if in.suppressRepeatCode != 0 {
		if k.Code == in.suppressRepeatCode && (k.IsRepeat || in.sawRelease) {
			return true
		}
		in.suppressRepeatCode = 0
	}
	if !in.prefixArmed {
		// Clear any pending suppressed releases on the next KeyPressEvent so an
		// unreported key release never eats a later legitimate release.
		in.prefixReleaseCode = 0
		in.prefixChordRelease = 0
	}
	return false
}

func (in *inputState) handleKeyPress(ev uv.KeyPressEvent) {
	a := in.app
	a.stateStore.cancelPendingRestore()
	if shouldSuppressRepeat(in, ev.Key()) {
		return
	}
	if len(in.modals) > 0 {
		a.comp.uiDirty = true
		in.handleModalKey(ev)
		return
	}
	if a.panels.isInlineFilterEditing() {
		a.comp.uiDirty = true
		a.panels.handleInlineEditKey(ev)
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
		in.prefixReleaseCode = ev.Key().Code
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

func (in *inputState) handleModalKey(ev uv.KeyPressEvent) {
	top := in.modals[len(in.modals)-1]
	topSeq := top.seq
	before := len(in.modals)
	_, closeModal := top.modal.HandleKey(ev)
	if closeModal {
		in.popModalBySeq(topSeq)
	}
	if k := ev.Key(); len(in.modals) < before && (k.Code == uv.KeyEscape || isPlainQ(k)) {
		in.suppressRepeatCode = k.Code
	}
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
		in.prefixChordRelease = ev.Key().Code
		return
	}
	if in.keymap.isPrefix(ev) {
		in.prefixReleaseCode = 0
		in.prefixChordRelease = 0
		in.forwardKeyToActivePane(ev)
		return
	}
	in.prefixChordRelease = ev.Key().Code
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

func isScrollModeBottomKey(k uv.Key, mods uv.KeyMod) bool {
	if k.Code == 'G' {
		return true
	}
	return mods == uv.ModShift && (k.Code == 'g' || k.ShiftedCode == 'G' || k.Text == "G")
}

func (in *inputState) handleScrollModeKey(ev uv.KeyPressEvent) {
	rt := in.app.activeRuntime()
	if rt == nil {
		in.scrollMode = false
		return
	}
	k := ev.Key()
	mods := k.Mod &^ (uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock)
	_, rows := rt.vt.Size()
	half := max(1, rows/2)
	// S5: check shifted 'G' before unshifted 'g' (only trust ShiftedCode when ModShift is held).
	if isScrollModeBottomKey(k, mods) {
		rt.vt.ScrollToBottom()
		return
	}
	if mods == uv.ModCtrl {
		switch k.Code {
		case 'u':
			rt.vt.ScrollBy(half)
		case 'd':
			rt.vt.ScrollBy(-half)
		}
		return
	}
	if mods != 0 {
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
	a.stateStore.cancelPendingRestore()
	if len(in.modals) > 0 {
		a.comp.uiDirty = true
		_ = in.modals[len(in.modals)-1].modal.HandlePaste(ev)
		return
	}
	if a.panels.isInlineFilterEditing() {
		a.comp.uiDirty = true
		a.panels.handleInlineEditPaste(ev)
		return
	}
	if a.panels.focus != panelNone {
		// Never forward pasted bytes/newlines into an unfocused or hidden pane.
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
