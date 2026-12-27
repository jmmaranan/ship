package tui

import (
	"bytes"
	"context"
	"image/color"
	"os"
	"runtime"
	"strconv"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

func (a *App) teardown(panicking bool, bgCancel context.CancelFunc) {
	a.stopAllTimers()
	if a.evStream != nil {
		_ = a.evStream.Close()
		a.evStream = nil
	}
	if !panicking {
		a.waitInFlightDocSavesAndFlush()
	}

	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	if bgCancel != nil {
		bgCancel()
	}

	for _, rt := range a.runtimes {
		rt.close()
	}
	clear(a.runtimes)
	if a.gfx != nil {
		a.gfx.cleanupShmProbe()
		if a.gfx.isConfirmed() {
			_, _ = a.scr.WriteString("\x1b_Ga=d,d=A,q=2\x1b\\")
		}
	}
	_, _ = a.scr.WriteString("\x1b[?2027l\x1b[?1004l\x1b[0 q\x1b]112\x07\x1b[?25h")
	a.scr.ShowCursor()
	a.scr.Reset()
	_ = a.scr.Flush()
	_ = a.backend.Stop()
}

func (a *App) stopAllTimers() {
	stopTimer(a.frameTimer)
	a.frameArmed = false
	stopTimer(a.docSaveTimer)
	a.docSaveArmed = false
	a.docSaveFireAt = time.Time{}
	stopTimer(a.docGetTimer)
	a.docGetArmed = false
	stopTimer(a.reattachTimer)
	a.reattachArmed = false
	stopTimer(a.resizeTimer)
	a.resizeArmed = false
	stopTimer(a.toastTimer)
	a.toastTimer = nil
	if a.spinnerTick != nil {
		a.spinnerTick.Stop()
		a.spinnerTick = nil
	}
	a.spinnerOn = false
}

// post enqueues fn onto the unbounded single-writer FIFO queue so callers never
// block or self-deadlock on channel backpressure.
func (a *App) post(fn func()) {
	if fn == nil {
		return
	}
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return
	}
	a.postMu.Lock()
	a.postQueue = append(a.postQueue, fn)
	a.postMu.Unlock()
	select {
	case a.postWake <- struct{}{}:
	default:
	}
}

func (a *App) drainPosts() {
	for {
		a.postMu.Lock()
		if len(a.postQueue) == 0 {
			a.postMu.Unlock()
			return
		}
		batch := a.postQueue
		a.postQueue = nil
		a.postMu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
}

func (a *App) markFrameDirty() {
	a.frameDirty.Store(true)
	select {
	case a.frameWake <- struct{}{}:
	default:
	}
}

func (a *App) renderOrScheduleFrame() {
	if a.frameArmed {
		return
	}
	elapsed := time.Since(a.lastRenderAt)
	if a.lastRenderAt.IsZero() || elapsed >= frameCoalesceDelay {
		a.frameDirty.Store(false)
		a.syncTimers()
		a.renderFrame()
		return
	}
	a.scheduleFrameDelay(max(time.Millisecond, frameCoalesceDelay-elapsed))
}

func (a *App) scheduleFrameDelay(delay time.Duration) {
	if a.frameArmed {
		return
	}
	if a.frameTimer == nil {
		a.frameTimer = time.NewTimer(delay)
	} else {
		resetTimer(a.frameTimer, delay)
	}
	a.frameArmed = true
}

func (a *App) scheduleDocSave() {
	now := time.Now()
	best := time.Duration(0)
	found := false
	for _, m := range a.session.DirtyMachines() {
		delay := docSaveDebounce
		if retryAt, ok := a.docSaveRetryAt[m]; ok && retryAt.After(now) {
			delay = retryAt.Sub(now)
		}
		if !found || delay < best {
			best = delay
			found = true
		}
	}
	if found {
		a.armDocSaveTimer(best)
	}
}

func (a *App) armDocSaveTimer(delay time.Duration) {
	fireAt := time.Now().Add(delay)
	if a.docSaveArmed && !a.docSaveFireAt.IsZero() && !fireAt.Before(a.docSaveFireAt) {
		return
	}
	if a.docSaveTimer == nil {
		a.docSaveTimer = time.NewTimer(delay)
	} else {
		resetTimer(a.docSaveTimer, delay)
	}
	a.docSaveFireAt = fireAt
	a.docSaveArmed = true
}

func (a *App) armDocGetTimer(delay time.Duration) {
	if a.docGetArmed {
		return
	}
	if a.docGetTimer == nil {
		a.docGetTimer = time.NewTimer(delay)
	} else {
		resetTimer(a.docGetTimer, delay)
	}
	a.docGetArmed = true
}

func (a *App) armReattachTimer(delay time.Duration) {
	if a.reattachArmed {
		return
	}
	if a.reattachTimer == nil {
		a.reattachTimer = time.NewTimer(delay)
	} else {
		resetTimer(a.reattachTimer, delay)
	}
	a.reattachArmed = true
}

func (a *App) scheduleResize() {
	if a.resizeTimer == nil {
		a.resizeTimer = time.NewTimer(resizeDebounce)
	} else {
		resetTimer(a.resizeTimer, resizeDebounce)
	}
	a.resizeArmed = true
}

func (a *App) syncTimers() {
	working := a.workingTerminalCount()
	wantSpinner := a.cfg.AnimateSpinner && working > 0
	if wantSpinner && !a.spinnerOn {
		a.spinnerTick = time.NewTicker(spinnerInterval)
		a.spinnerOn = true
	} else if !wantSpinner && a.spinnerOn {
		if a.spinnerTick != nil {
			a.spinnerTick.Stop()
			a.spinnerTick = nil
		}
		a.spinnerOn = false
	}
	if len(a.session.DirtyMachines()) > 0 {
		a.scheduleDocSave()
	}
	if len(a.session.PendingLabelSyncs()) > 0 {
		a.dispatchLabelSyncs()
	}
}

func (a *App) workingTerminalCount() int {
	terms := a.session.Terminals()
	n := 0
	for i := range terms {
		if terms[i].IsLive() && terms[i].TriageState() == triageWorking {
			n++
		}
	}
	return n
}

// ReloadConfig updates config and palette safely on the App loop.
//
//nolint:gocritic // hugeParam: signature fixed by 005-tui-shell spec
func (a *App) ReloadConfig(cfg ship.Config, pal ship.Palette) {
	cp := cfg.Clone()
	p := normalizePalette(&pal)
	a.post(func() {
		a.applyConfig(&cp, &p)
		a.ShowToast("Config reloaded", false)
		a.markFrameDirty()
	})
}

func (a *App) applyConfig(cfg *ship.Config, pal *ship.Palette) {
	prevMouse := a.cfg.Mouse
	a.cfg = *cfg
	a.pal = *pal
	a.theme = deriveTheme(&a.pal)
	a.keymap = compileKeymap(cfg.PrefixKey, cfg.Keybinds)
	a.gfx.setEnabled(cfg.KittyGraphics)
	gfxOn := cfg.KittyGraphics && a.gfx.isConfirmed()
	shmOn := gfxOn && a.gfx.isShmConfirmed()
	for _, rt := range a.runtimes {
		rt.vt.ApplyPalette(&a.pal)
		rt.vt.SetGraphicsConfig(gfxOn, paneGraphicsSink{hg: a.gfx, addr: rt.addr, pane: rt.vt})
		rt.vt.SetGraphicsShmEnabled(shmOn && rt.machine == "")
	}
	if prevMouse != cfg.Mouse {
		if cfg.Mouse {
			a.updateOuterMouseMode()
		} else {
			a.scr.SetMouseMode(uv.MouseModeNone)
			a.outerMouseAny = false
		}
	}
	if !a.isSidebarRendered() {
		a.sidebarFocus = false
	}
	a.syncPaneSizes()
	a.syncTimers()
}

// PushModal pushes a Modal onto the overlay stack. It runs inline when called
// on the App.Run goroutine or before Run starts so an immediate PopModal
// observes it consistently.
func (a *App) PushModal(m Modal) {
	if m == nil {
		return
	}
	if a.onLoop() {
		a.pushModalNow(m)
		return
	}
	a.mu.Lock()
	if !a.started.Load() {
		a.pushModalNow(m)
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	a.post(func() {
		a.pushModalNow(m)
	})
}

func (a *App) pushModalNow(m Modal) {
	a.nextModalSeq++
	a.modals = append(a.modals, modalEntry{seq: a.nextModalSeq, modal: m})
	a.prefixArmed = false
	a.markFrameDirty()
}

// PopModal removes the topmost modal matching id (or the top modal if id == "").
// It runs inline when called on the App.Run goroutine or before Run starts, and
// waits synchronously (bounded by App exit) when called from another goroutine.
func (a *App) PopModal(id string) bool {
	if a.onLoop() {
		return a.popModalNow(id)
	}
	a.mu.Lock()
	if !a.started.Load() {
		ok := a.popModalNow(id)
		a.mu.Unlock()
		return ok
	}
	a.mu.Unlock()
	select {
	case <-a.done:
		return false
	default:
	}
	res := make(chan bool, 1)
	a.post(func() {
		res <- a.popModalNow(id)
	})
	select {
	case ok := <-res:
		return ok
	case <-a.done:
		return false
	}
}

func (a *App) popModalNow(id string) bool {
	for i := len(a.modals) - 1; i >= 0; i-- {
		if id == "" || a.modals[i].modal.ID() == id {
			a.modals = append(a.modals[:i], a.modals[i+1:]...)
			a.markFrameDirty()
			return true
		}
	}
	return false
}

func (a *App) popModalBySeq(seq uint64) {
	for i := len(a.modals) - 1; i >= 0; i-- {
		if a.modals[i].seq == seq {
			a.modals = append(a.modals[:i], a.modals[i+1:]...)
			a.markFrameDirty()
			return
		}
	}
}

func (a *App) onLoop() bool {
	gid := a.loopGID.Load()
	return gid != 0 && gid == currentGoroutineID()
}

func (a *App) isDone() bool {
	select {
	case <-a.done:
		return true
	default:
		return false
	}
}

func currentGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	fields := bytes.Fields(buf[:n])
	if len(fields) < 2 {
		return 0
	}
	id, err := strconv.ParseUint(string(fields[1]), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// ShowToast displays a transient status or error notification banner.
func (a *App) ShowToast(msg string, isError bool) {
	a.post(func() {
		a.showToastNow(msg, isError)
	})
}

func (a *App) showToastNow(msg string, isError bool) {
	a.toast = toastState{visible: true, text: msg, isError: isError}
	if a.toastTimer == nil {
		a.toastTimer = time.NewTimer(toastDuration)
	} else {
		resetTimer(a.toastTimer, toastDuration)
	}
	a.markFrameDirty()
}

func (a *App) spawnBG(fn func(ctx context.Context)) {
	a.mu.Lock()
	ctx := a.bgCtx
	if a.closed || ctx == nil {
		a.mu.Unlock()
		return
	}
	a.wg.Add(1)
	a.mu.Unlock()
	go func() {
		defer a.wg.Done()
		fn(ctx)
	}()
}

func (a *App) updateOuterMouseMode() {
	if !a.cfg.Mouse {
		return
	}
	wantAny := false
	if rt := a.activeRuntime(); rt != nil {
		wantAny = rt.vt.MouseAnyMotionEnabled()
	}
	if wantAny == a.outerMouseAny {
		return
	}
	a.outerMouseAny = wantAny
	if wantAny {
		a.scr.SetMouseMode(uv.MouseModeMotion)
	} else {
		a.scr.SetMouseMode(uv.MouseModeDrag)
	}
}

func (a *App) updateOuterKeyboardMode() {
	wantFlags := 0
	if rt := a.activeRuntime(); rt != nil {
		kf, _ := rt.vt.KeyboardState()
		if kf&ansi.KittyReportEventTypes != 0 {
			wantFlags |= ansi.KittyReportEventTypes
		}
		if kf&ansi.KittyReportAllKeysAsEscapeCodes != 0 {
			wantFlags |= ansi.KittyReportAllKeysAsEscapeCodes | ansi.KittyReportAssociatedKeys
		}
	}
	if wantFlags == a.outerKittyFlags {
		return
	}
	a.outerKittyFlags = wantFlags
	a.scr.SetKeyboardEnhancements(&uv.KeyboardEnhancements{
		DisambiguateEscapeCodes:    true,
		ReportAlternateKeys:        true,
		ReportEventTypes:           wantFlags&ansi.KittyReportEventTypes != 0,
		ReportAllKeysAsEscapeCodes: wantFlags&ansi.KittyReportAllKeysAsEscapeCodes != 0,
		ReportAssociatedText:       wantFlags&ansi.KittyReportAssociatedKeys != 0,
	})
}

func (a *App) requestQuit(err error) {
	a.lastErr = err
	a.quitReq = true
}

func (a *App) activeRuntime() *paneRuntime {
	addr := a.session.ActiveTerminalAddr()
	if addr == "" {
		return nil
	}
	return a.runtimes[addr]
}

func stopTimer(t *time.Timer) {
	if t == nil {
		return
	}
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
}

func resetTimer(t *time.Timer, d time.Duration) {
	stopTimer(t)
	t.Reset(d)
}

func envDisplay(pal *ship.Palette, cellW, cellH uint32) ship.Display {
	return vt.DisplayFromPalette(pal, cellW, cellH)
}

func defaultWorkingDir() string {
	wd, err := os.Getwd()
	if err != nil {
		return "/"
	}
	return wd
}

func sameColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == b
	}
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

func normalizePalette(p *ship.Palette) ship.Palette {
	out := *p
	fb := color.RGBA{R: 0x1e, G: 0x1e, B: 0x2e, A: 0xff}
	def := func(c, fallback color.Color) color.Color {
		if c == nil {
			return fallback
		}
		return c
	}
	out.Bg = def(out.Bg, fb)
	out.Surface = def(out.Surface, color.RGBA{R: 0x18, G: 0x18, B: 0x25, A: 0xff})
	out.SurfaceHi = def(out.SurfaceHi, color.RGBA{R: 0x31, G: 0x32, B: 0x44, A: 0xff})
	out.Border = def(out.Border, color.RGBA{R: 0x45, G: 0x47, B: 0x5a, A: 0xff})
	out.Focus = def(out.Focus, color.RGBA{R: 0xfa, G: 0xb3, B: 0x87, A: 0xff})
	out.Accent = def(out.Accent, color.RGBA{R: 0x89, G: 0xb4, B: 0xfa, A: 0xff})
	out.AccentFg = def(out.AccentFg, color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 0xff})
	out.Text = def(out.Text, color.RGBA{R: 0xcd, G: 0xd6, B: 0xf4, A: 0xff})
	out.Subtext = def(out.Subtext, out.Text)
	out.Muted = def(out.Muted, color.RGBA{R: 0x6c, G: 0x70, B: 0x86, A: 0xff})
	out.Green = def(out.Green, color.RGBA{R: 0xa6, G: 0xe3, B: 0xa1, A: 0xff})
	out.Yellow = def(out.Yellow, color.RGBA{R: 0xf9, G: 0xe2, B: 0xaf, A: 0xff})
	out.Red = def(out.Red, color.RGBA{R: 0xf3, G: 0x8b, B: 0xa8, A: 0xff})
	out.Blue = def(out.Blue, out.Accent)
	return out
}
