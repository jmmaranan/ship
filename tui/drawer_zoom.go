package tui

import (
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

const (
	actToggleDrawerZoom = "toggle_drawer_zoom"
	respDrawerZoomed    = "drawer_zoomed"
)

func isDrawerOrViewerPanel(id panelID) bool {
	switch id {
	case panelFiles, panelChanges, panelFileViewer, panelDiffViewer:
		return true
	default:
		return false
	}
}

func drawerZoomPillLabel(iconStyle string, compact bool) string {
	if iconStyle == iconStyleOff {
		if compact {
			return "Z"
		}
		return " Z "
	}
	if compact {
		return "⤢"
	}
	return " ⤢ "
}

func (d *drawerState) toggleZoom() bool {
	a := d.app
	if a.isMobile() || !a.panels.drawerOpen {
		return false
	}
	a.panels.drawerZoomed = !a.panels.drawerZoomed
	if a.panels.drawerZoomed && !isDrawerOrViewerPanel(a.panels.focus) {
		switch {
		case d.diff.open:
			a.panels.focus = panelDiffViewer
		case d.viewer.open:
			a.panels.focus = panelFileViewer
		default:
			a.panels.focus = panelFiles
		}
	}
	if a.panels.drawerZoomed && a.comp.width < 45 && a.panels.focus != panelDiffViewer && d.viewer.open {
		a.panels.focus = panelFileViewer
	}
	if c := d.viewer.content; d.viewer.open && c != nil && c.Image != nil {
		d.viewer.loadPath(d.viewer.cwd, d.viewer.relPath)
	}
	a.comp.gfxNeedsRehydrate = true
	if !a.panels.drawerZoomed {
		a.syncPaneSizes()
	}
	a.loop.markFrameDirty()
	return a.panels.drawerZoomed
}

func (d *drawerState) clearZoom() {
	a := d.app
	if !a.panels.drawerZoomed {
		return
	}
	a.panels.drawerZoomed = false
	a.comp.gfxNeedsRehydrate = true
	a.syncPaneSizes()
	a.loop.markFrameDirty()
}

func (d *drawerState) drawZoomControl(scr uv.Screen, x, y int, hits *HitMap) {
	a := d.app
	lbl := drawerZoomPillLabel(a.cfg.IconStyle, false)
	bg := a.theme.ChipBg
	fg := ensureContrast(a.pal.Subtext, bg, a.pal.Text, contrastInk(bg), minInactiveContrast)
	if a.panels.drawerZoomed {
		bg = a.pal.Focus
		fg = modePillFg(bg)
	}
	drawTextAt(scr, x, y, 3, lbl, uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
	if hits != nil {
		hits.OnClick(uv.Rect(x, y, 3, 1), func(_, _ int) {
			d.toggleZoom()
		})
	}
}

func computeZoomedDesktopLayout(full uv.Rectangle, cfg *ship.Config, drawerWidth int, viewerOpen bool) bentoLayout {
	var out bentoLayout
	bodyMaxY := full.Max.Y
	if cfg.StatusBar && full.Dy() >= 12 {
		bodyMaxY = full.Max.Y - 1
		out.bottom = uv.Rect(full.Min.X, bodyMaxY, full.Dx(), 1)
	}
	bodyH := max(0, bodyMaxY-full.Min.Y)
	if bodyH == 0 {
		return out
	}
	if !viewerOpen {
		out.drawer = uv.Rect(full.Min.X, full.Min.Y, full.Dx(), bodyH)
		return out
	}
	if full.Dx() < 45 {
		out.viewer = uv.Rect(full.Min.X, full.Min.Y, full.Dx(), bodyH)
		return out
	}
	listW := max(24, min(28, drawerWidth))
	if full.Dx() < 49 {
		listW = max(20, full.Dx()-1-24)
	}
	out.drawer = uv.Rect(full.Min.X, full.Min.Y, listW, bodyH)
	out.drawerGap = uv.Rect(full.Min.X+listW, full.Min.Y, 1, bodyH)
	out.viewer = uv.Rect(full.Min.X+listW+1, full.Min.Y, max(0, full.Dx()-listW-1), bodyH)
	return out
}

func (d *drawerState) handleToggleZoomAction() {
	a := d.app
	if !a.isMobile() && isDrawerOrViewerPanel(a.panels.focus) {
		d.toggleZoom()
		return
	}
	a.session.ToggleZoom()
	a.syncPaneSizes()
}

func (d *drawerState) unzoomedPaneArea() uv.Rectangle {
	a := d.app
	full := uv.Rect(0, 0, a.comp.width, a.comp.height)
	viewerOpen := d.viewer.open || d.diff.open
	return computeLayoutWithViewer(full, &a.cfg, a.panels.drawerOpen, a.panels.drawerWidth, viewerOpen).panes
}

func (d *drawerState) handleZoomShortcut(k uv.Key) bool {
	if k.Code == 'z' && !hasNonShiftMod(k) && !k.Mod.Contains(uv.ModShift) {
		d.toggleZoom()
		return true
	}
	return false
}

func handlePanelFoldedKey(p *panelState, k uv.Key) bool {
	if p.app.isMobile() {
		return false
	}
	folded := p.foldedPtr(p.focus)
	if folded == nil || !*folded {
		return false
	}
	if (p.focus == panelFiles || p.focus == panelChanges) && p.drawer.handleZoomShortcut(k) {
		return true
	}
	switch k.Code {
	case 'l', uv.KeyRight, 'j', uv.KeyDown, uv.KeyEnter:
		*folded = false
		if p.focus == panelFiles || p.focus == panelChanges {
			p.drawer.scheduleAutoRefresh()
		}
	case 'n':
		if p.focus == panelSpaces {
			p.app.sync.actionNewSpace()
		}
	case 'r':
		if p.focus == panelFiles || p.focus == panelChanges {
			p.refreshDrawerForce()
		}
	}
	return true
}

func (d *drawerState) beginPanelFilter(id panelID, curPath string) {
	if ok, reason := d.canEditFilter(id); ok {
		d.filter.begin(id, curPath)
	} else if reason != "" {
		d.app.showToastNow(reason, false)
	}
}

func appendZoomStatusHint(hints []statusHint, zoomed bool) []statusHint {
	desc := "zoom"
	if zoomed {
		desc = "unzoom"
	}
	idx := max(0, len(hints)-1)
	out := make([]statusHint, 0, len(hints)+1)
	out = append(out, hints[:idx]...)
	out = append(out, statusHint{"z", desc})
	out = append(out, hints[idx:]...)
	return out
}
