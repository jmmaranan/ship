package tui

import (
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type hubTab uint8

const (
	hubTabSearch hubTab = iota
	hubTabKeybinds
	hubTabSettings
	hubTabCount
)

type hubModal struct {
	app      *App
	tab      hubTab
	search   hubSearchTab
	keybinds hubKeybindsTab
	settings hubSettingsTab
}

func (in *inputState) openHubModal(tab hubTab) {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if existing, ok := in.modals[i].modal.(*hubModal); ok {
			if existing.tab == tab && !existing.isCapturing() {
				in.popModalBySeq(in.modals[i].seq)
				return
			}
			existing.switchTab(tab)
			in.app.loop.markFrameDirty()
			return
		}
	}
	h := &hubModal{
		app: in.app,
		tab: tab,
	}
	h.search.init(in.app)
	h.keybinds.init(in.app)
	h.settings.init(in.app)
	h.switchTab(tab)
	in.pushModalNow(h)
}

func (in *inputState) hasHubModal() bool {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if _, ok := in.modals[i].modal.(*hubModal); ok {
			return true
		}
	}
	return false
}

func (in *inputState) isHubCapturing() bool {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if h, ok := in.modals[i].modal.(*hubModal); ok {
			return h.isCapturing()
		}
	}
	return false
}

func (in *inputState) dismissNonHubModals() {
	for i := len(in.modals) - 1; i >= 0; i-- {
		m := in.modals[i].modal
		if _, isHub := m.(*hubModal); isHub {
			continue
		}
		if sm, isScroll := m.(*scrollSearchModal); isScroll && !sm.locked {
			sm.restoreOffset()
		}
		in.modals = append(in.modals[:i], in.modals[i+1:]...)
	}
	in.drag = dragLatch{}
	in.app.loop.markFrameDirty()
}

func (h *hubModal) ID() string { return modalHubID }

func (h *hubModal) Bounds(full uv.Rectangle) uv.Rectangle {
	return modalBounds(full, h.app.isMobile(), 88, 26)
}

func (h *hubModal) isCapturing() bool {
	return h.keybinds.capturing || h.settings.capturingPrefix
}

func (h *hubModal) switchTab(tab hubTab) {
	h.tab = tab
	h.app.input.drag = dragLatch{}
	h.keybinds.capturing = false
	h.keybinds.captureAdd = false
	h.keybinds.filtering = false
	h.keybinds.confirmResetAll = false
	h.keybinds.pendingConflict = ""
	h.settings.capturingPrefix = false
	h.settings.filtering = false
	switch tab {
	case hubTabSearch:
		h.search.refresh(h.app)
	case hubTabKeybinds:
		h.keybinds.refresh(h.app)
	case hubTabSettings:
		h.settings.refresh(h.app)
	}
}

func (h *hubModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	mp := modalTextStyles(&h.app.pal, &h.app.theme)
	box := h.Bounds(full)
	drawModalFramedBox(scr, full, box, &mp, hits, func() {
		if !h.isCapturing() {
			h.app.input.popModalNow(modalHubID)
		}
	})
	inner := modalFramedInnerRect(full, box)
	if inner.Dy() < 4 || inner.Dx() < 16 {
		return nil
	}
	h.drawHeaderTabs(scr, inner, &mp, hits)
	mp.hlMinX, mp.hlMaxX = hubTabsSpan(inner)
	bodyY := inner.Min.Y + 1
	if inner.Dy() >= 7 {
		bodyY = inner.Min.Y + 2
	}
	body := uv.Rect(inner.Min.X, bodyY, inner.Dx(), max(1, inner.Max.Y-bodyY))
	switch h.tab {
	case hubTabSearch:
		h.search.draw(scr, body, &mp, h.app, hits)
	case hubTabKeybinds:
		h.keybinds.draw(scr, body, &mp, h.app, hits)
	case hubTabSettings:
		h.settings.draw(scr, body, &mp, h.app, hits)
	}
	return nil
}

func (h *hubModal) drawHeaderTabs(scr uv.Screen, inner uv.Rectangle, mp *modalPalette, hits *HitMap) {
	bar := uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), 1)
	fillRect(scr, bar, uv.Style{Fg: mp.primaryFg, Bg: mp.headerBg})
	labels := [hubTabCount]string{" Search ", " Keybinds ", " Settings "}
	x := bar.Min.X + 1
	for i := range hubTabCount {
		label := labels[i]
		w := ansi.StringWidth(label)
		if x+w > bar.Max.X {
			break
		}
		st := uv.Style{Fg: mp.headerMutedFg, Bg: mp.headerBg}
		if i == h.tab {
			st = uv.Style{Fg: mp.activeFg, Bg: mp.activeBg, Attrs: uv.AttrBold}
		}
		drawTextAt(scr, x, bar.Min.Y, w, label, st)
		if hits != nil {
			target := i
			hits.OnClick(uv.Rect(x, bar.Min.Y, w, 1), func(_, _ int) {
				if !h.isCapturing() {
					h.switchTab(target)
					h.app.loop.markFrameDirty()
				}
			})
		}
		x += w + 1
	}
	if bar.Max.X-x >= 10 {
		closeLbl := " Esc "
		cw := ansi.StringWidth(closeLbl)
		cx := bar.Max.X - cw - 1
		drawTextAt(scr, cx, bar.Min.Y, cw, closeLbl, uv.Style{Fg: mp.headerMutedFg, Bg: mp.headerBg})
		if hits != nil {
			hits.OnClick(uv.Rect(cx, bar.Min.Y, cw, 1), func(_, _ int) {
				if !h.isCapturing() {
					h.app.input.popModalNow(modalHubID)
				}
			})
		}
	}
}

func hubTabsSpan(inner uv.Rectangle) (minX, maxX int) {
	minX = inner.Min.X + 1
	maxX = max(minX, inner.Max.X-1)
	return minX, maxX
}

func (h *hubModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	if !h.isCapturing() {
		if target, ok := hubTabShortcut(ev.Key()); ok {
			h.switchTab(target)
			return true, false
		}
		if delta := hubTabCycleDelta(ev.Key()); delta != 0 {
			h.handleHubTabCycle(ev.Key(), delta)
			return true, false
		}
	}
	switch h.tab {
	case hubTabSearch:
		return h.search.handleKey(h.app, ev)
	case hubTabKeybinds:
		return h.keybinds.handleKey(h.app, ev)
	case hubTabSettings:
		return h.settings.handleKey(h.app, ev)
	default:
		return true, false
	}
}

func (h *hubModal) handleHubTabCycle(k uv.Key, delta int) {
	plainMobile := h.app.isMobile() && !k.Mod.Contains(uv.ModCtrl) && !k.Mod.Contains(uv.ModAlt) && !k.Mod.Contains(uv.ModSuper)
	if plainMobile {
		if delta > 0 && h.tab == hubTabSettings {
			h.app.input.drag = dragLatch{}
			h.app.input.popModalNow(modalHubID)
			h.app.panels.focusMobilePanel(panelFiles)
			return
		}
		if delta < 0 && h.tab == hubTabSearch {
			h.app.input.drag = dragLatch{}
			h.app.input.popModalNow(modalHubID)
			h.app.input.openBoardModal()
			return
		}
	}
	next := (int(h.tab) + delta + int(hubTabCount)) % int(hubTabCount)
	h.switchTab(hubTab(next)) //nolint:gosec // next is bounded 0..2
}

func (h *hubModal) HandlePaste(ev uv.PasteEvent) bool {
	switch h.tab {
	case hubTabSearch:
		return h.search.handlePaste(h.app, ev.Content)
	case hubTabKeybinds:
		return h.keybinds.handlePaste(h.app, ev.Content)
	case hubTabSettings:
		return h.settings.handlePaste(h.app, ev.Content)
	default:
		return true
	}
}

func hubTabShortcut(k uv.Key) (hubTab, bool) {
	if !k.Mod.Contains(uv.ModAlt) || k.Mod.Contains(uv.ModCtrl) || k.Mod.Contains(uv.ModSuper) {
		return 0, false
	}
	switch k.Code {
	case '1':
		return hubTabSearch, true
	case '2':
		return hubTabKeybinds, true
	case '3':
		return hubTabSettings, true
	default:
		return 0, false
	}
}

func hubTabCycleDelta(k uv.Key) int {
	if k.Code != uv.KeyTab {
		return 0
	}
	if k.Mod.Contains(uv.ModShift) {
		return -1
	}
	return 1
}
