package tui

import (
	"context"
	"image/color"
	"os"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/vt"
)

func (a *App) teardown(panicking bool, bgCancel context.CancelFunc) {
	a.timers.stopAll()
	a.sync.closeEventStream()
	if !panicking {
		a.sync.waitInFlightDocSavesAndFlush()
	}
	a.loop.closeAndCancelBG(bgCancel)

	for _, rt := range a.runtimes {
		rt.close()
	}
	clear(a.runtimes)
	a.activity.close(shutdownFlushBudget)
	if !panicking {
		a.stateStore.observe(a.session)
		a.stateStore.close(shutdownFlushBudget)
	} else {
		a.stateStore.close(0)
	}
	a.comp.teardown()
}

func (a *App) renderOrScheduleFrame() {
	if a.timers.frameArmed {
		return
	}
	elapsed := time.Since(a.comp.lastRenderAt)
	if a.comp.lastRenderAt.IsZero() || elapsed >= frameCoalesceDelay {
		a.loop.frameDirty.Store(false)
		a.syncTimers()
		a.comp.renderFrame()
		return
	}
	a.timers.armFrame(max(time.Millisecond, frameCoalesceDelay-elapsed))
}

func (a *App) syncTimers() {
	a.stateStore.observe(a.session)
	working := a.workingTerminalCount()
	a.timers.syncSpinner(a.cfg.AnimateSpinner && working > 0)
	a.timers.syncDrawerPoll(a.panels.drawer.shouldAutoRefresh())
	if len(a.session.DirtyMachines()) > 0 {
		a.sync.scheduleDocSave()
	}
	if len(a.session.PendingLabelSyncs()) > 0 {
		a.sync.dispatchLabelSyncs()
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
	a.loop.post(func() {
		a.applyConfig(&cp, &p)
		if time.Since(a.input.lastSaveAt) > toastDuration {
			a.ShowToast("Config reloaded", false)
		}
		a.loop.markFrameDirty()
	})
}

func (a *App) applyConfig(cfg *ship.Config, pal *ship.Palette) {
	prevMouse := a.cfg.Mouse
	prevDrawerW := a.cfg.DrawerWidth
	a.cfg = *cfg
	if cfg.DrawerWidth > 0 && cfg.DrawerWidth != prevDrawerW {
		a.panels.drawerWidth = max(20, min(56, cfg.DrawerWidth))
	}
	if a.isMobile() {
		a.input.resizeMode = false
	}
	p := *pal
	baseFocus := p.Focus
	applyFocusColorOverride(&p, cfg.FocusColor)
	a.pal = p
	th := deriveTheme(&a.pal)
	th.BaseFocus = baseFocus
	a.theme = th
	a.input.keymap = compileKeymap(cfg.PrefixKey, cfg.Keybinds)
	a.comp.gfx.setEnabled(cfg.KittyGraphics)
	gfxOn := cfg.KittyGraphics && a.comp.gfx.isConfirmed()
	shmOn := gfxOn && a.comp.gfx.isShmConfirmed()
	for _, rt := range a.runtimes {
		rt.vt.ApplyPalette(&a.pal)
		rt.vt.SetGraphicsConfig(gfxOn, paneGraphicsSink{hg: a.comp.gfx, addr: rt.addr, pane: rt.vt})
		rt.vt.SetGraphicsShmEnabled(shmOn && rt.machine == "")
	}
	if prevMouse != cfg.Mouse {
		if cfg.Mouse {
			a.comp.updateMouseMode()
		} else {
			a.comp.scr.SetMouseMode(uv.MouseModeNone)
			a.comp.scr.SetMouseEncoding(uv.MouseEncodingSGR)
			a.comp.outerMouseAny = false
			a.comp.outerMousePixel = false
		}
	}
	a.panels.reconcileFocus()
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
	if a.loop.onLoop() {
		a.input.pushModalNow(m)
		return
	}
	a.loop.mu.Lock()
	if !a.loop.started.Load() {
		a.input.pushModalNow(m)
		a.loop.mu.Unlock()
		return
	}
	a.loop.mu.Unlock()
	a.loop.post(func() {
		a.input.pushModalNow(m)
	})
}

// PopModal removes the topmost modal matching id (or the top modal if id == "").
// It runs inline when called on the App.Run goroutine or before Run starts, and
// waits synchronously (bounded by App exit) when called from another goroutine.
func (a *App) PopModal(id string) bool {
	if a.loop.onLoop() {
		return a.input.popModalNow(id)
	}
	a.loop.mu.Lock()
	if !a.loop.started.Load() {
		ok := a.input.popModalNow(id)
		a.loop.mu.Unlock()
		return ok
	}
	a.loop.mu.Unlock()
	select {
	case <-a.loop.done:
		return false
	default:
	}
	res := make(chan bool, 1)
	a.loop.post(func() {
		res <- a.input.popModalNow(id)
	})
	select {
	case ok := <-res:
		return ok
	case <-a.loop.done:
		return false
	}
}

// ShowToast displays a transient status or error notification banner.
func (a *App) ShowToast(msg string, isError bool) {
	a.loop.post(func() {
		a.showToastNow(msg, isError)
	})
}

func (a *App) showToastNow(msg string, isError bool) {
	a.toast = toastState{visible: true, text: msg, isError: isError}
	if isError {
		a.activity.recordErrorFromToast(msg)
	}
	dur := toastDuration
	if a.cfg.ToastDurationMs > 0 {
		dur = time.Duration(a.cfg.ToastDurationMs) * time.Millisecond
	}
	a.timers.armToast(dur)
	a.loop.markFrameDirty()
}

func (a *App) activeRuntime() *paneRuntime {
	addr := a.session.ActiveTerminalAddr()
	if addr == "" {
		return nil
	}
	return a.runtimes[addr]
}

func (a *App) activeTerminalAddr() string {
	return a.session.ActiveTerminalAddr()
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
