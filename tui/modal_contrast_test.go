package tui

import (
	"image/color"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func rgbC(hex uint32) color.RGBA {
	return color.RGBA{R: uint8((hex >> 16) & 0xff), G: uint8((hex >> 8) & 0xff), B: uint8(hex & 0xff), A: 0xff}
}

func TestAllBuiltinThemesModalDrawnCellContrast(t *testing.T) {
	palettes := []ship.Palette{
		{Name: "catppuccin", Bg: rgbC(0x1e1e2e), Surface: rgbC(0x181825), SurfaceHi: rgbC(0x313244), Border: rgbC(0x45475a), Focus: rgbC(0xfab387), Accent: rgbC(0x89b4fa), Text: rgbC(0xcdd6f4), Subtext: rgbC(0xbac2de), Muted: rgbC(0x6c7086), Green: rgbC(0xa6e3a1), Yellow: rgbC(0xf9e2af), Red: rgbC(0xf38ba8), Blue: rgbC(0x89b4fa)},
		{Name: "catppuccin_latte", Bg: rgbC(0xeff1f5), Surface: rgbC(0xe6e9ef), SurfaceHi: rgbC(0xdce0e8), Border: rgbC(0xbcc0cc), Focus: rgbC(0xfe640b), Accent: rgbC(0x1e66f5), Text: rgbC(0x4c4f69), Subtext: rgbC(0x5c5f77), Muted: rgbC(0x8c8fa1), Green: rgbC(0x40a02b), Yellow: rgbC(0xdf8e1d), Red: rgbC(0xd20f39), Blue: rgbC(0x1e66f5)},
		{Name: "tokyo_night", Bg: rgbC(0x1a1b26), Surface: rgbC(0x24283b), SurfaceHi: rgbC(0x2f3549), Border: rgbC(0x3b4261), Focus: rgbC(0xff9e64), Accent: rgbC(0x7aa2f7), Text: rgbC(0xc0caf5), Subtext: rgbC(0xa9b1d6), Muted: rgbC(0x565f89), Green: rgbC(0x9ece6a), Yellow: rgbC(0xe0af68), Red: rgbC(0xf7768e), Blue: rgbC(0x7aa2f7)},
		{Name: "tokyo_night_day", Bg: rgbC(0xe1e2e7), Surface: rgbC(0xd5d6db), SurfaceHi: rgbC(0xc8c9ce), Border: rgbC(0xa8aecb), Focus: rgbC(0xb15c00), Accent: rgbC(0x2e7de9), Text: rgbC(0x3760bf), Subtext: rgbC(0x6172b0), Muted: rgbC(0x848cb5), Green: rgbC(0x587539), Yellow: rgbC(0x8c6c3e), Red: rgbC(0xf52a65), Blue: rgbC(0x2e7de9)},
		{Name: "dracula", Bg: rgbC(0x282a36), Surface: rgbC(0x343746), SurfaceHi: rgbC(0x44475a), Border: rgbC(0x4f5266), Focus: rgbC(0xffb86c), Accent: rgbC(0xbd93f9), Text: rgbC(0xf8f8f2), Subtext: rgbC(0xd6d8e3), Muted: rgbC(0x6272a4), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x8be9fd)},
		{Name: "nord", Bg: rgbC(0x2e3440), Surface: rgbC(0x3b4252), SurfaceHi: rgbC(0x434c5e), Border: rgbC(0x4c566a), Focus: rgbC(0xd08770), Accent: rgbC(0x88c0d0), Text: rgbC(0xeceff4), Subtext: rgbC(0xd8dee9), Muted: rgbC(0x616e88), Green: rgbC(0xa3be8c), Yellow: rgbC(0xebcb8b), Red: rgbC(0xbf616a), Blue: rgbC(0x81a1c1)},
		{Name: "gruvbox", Bg: rgbC(0x282828), Surface: rgbC(0x32302f), SurfaceHi: rgbC(0x3c3836), Border: rgbC(0x504945), Focus: rgbC(0xfe8019), Accent: rgbC(0x83a598), Text: rgbC(0xebdbb2), Subtext: rgbC(0xd5c4a1), Muted: rgbC(0x928374), Green: rgbC(0xb8bb26), Yellow: rgbC(0xfabd2f), Red: rgbC(0xfb4934), Blue: rgbC(0x83a598)},
		{Name: "gruvbox_light", Bg: rgbC(0xfbf1c7), Surface: rgbC(0xf2e5bc), SurfaceHi: rgbC(0xebdbb2), Border: rgbC(0xd5c4a1), Focus: rgbC(0xaf3a03), Accent: rgbC(0x076678), Text: rgbC(0x3c3836), Subtext: rgbC(0x504945), Muted: rgbC(0x7c6f64), Green: rgbC(0x79740e), Yellow: rgbC(0xb57614), Red: rgbC(0x9d0006), Blue: rgbC(0x076678)},
		{Name: "one_dark", Bg: rgbC(0x282c34), Surface: rgbC(0x2c313c), SurfaceHi: rgbC(0x3e4451), Border: rgbC(0x4b5263), Focus: rgbC(0xd19a66), Accent: rgbC(0x61afef), Text: rgbC(0xabb2bf), Subtext: rgbC(0x9da5b4), Muted: rgbC(0x5c6370), Green: rgbC(0x98c379), Yellow: rgbC(0xe5c07b), Red: rgbC(0xe06c75), Blue: rgbC(0x61afef)},
		{Name: "solarized", Bg: rgbC(0x002b36), Surface: rgbC(0x073642), SurfaceHi: rgbC(0x0b4351), Border: rgbC(0x586e75), Focus: rgbC(0xcb4b16), Accent: rgbC(0x268bd2), Text: rgbC(0xeee8d5), Subtext: rgbC(0x93a1a1), Muted: rgbC(0x657b83), Green: rgbC(0x859900), Yellow: rgbC(0xb58900), Red: rgbC(0xdc322f), Blue: rgbC(0x268bd2)},
		{Name: "vantablack", Bg: rgbC(0x050505), Surface: rgbC(0x0c0c0c), SurfaceHi: rgbC(0x181818), Border: rgbC(0x2a2a2a), Focus: rgbC(0x5e9eff), Accent: rgbC(0x7ab4ff), Text: rgbC(0xe6e6e6), Subtext: rgbC(0x9e9e9e), Muted: rgbC(0x5c5c5c), Green: rgbC(0x50fa7b), Yellow: rgbC(0xf1fa8c), Red: rgbC(0xff5555), Blue: rgbC(0x7ab4ff)},
		{Name: "everforest", Bg: rgbC(0x2d353b), Surface: rgbC(0x343f44), SurfaceHi: rgbC(0x3d484d), Border: rgbC(0x4f585e), Focus: rgbC(0xe69875), Accent: rgbC(0x7fbbb3), Text: rgbC(0xd3c6aa), Subtext: rgbC(0x9da9a0), Muted: rgbC(0x7a8478), Green: rgbC(0xa7c080), Yellow: rgbC(0xdbbc7f), Red: rgbC(0xe67e80), Blue: rgbC(0x7fbbb3)},
		{Name: "rose_pine", Bg: rgbC(0x191724), Surface: rgbC(0x1f1d2e), SurfaceHi: rgbC(0x26233a), Border: rgbC(0x403d52), Focus: rgbC(0xebbcba), Accent: rgbC(0xc4a7e7), Text: rgbC(0xe0def4), Subtext: rgbC(0x908caa), Muted: rgbC(0x6e6a86), Green: rgbC(0x31748f), Yellow: rgbC(0xf6c177), Red: rgbC(0xeb6f92), Blue: rgbC(0x9ccfd8)},
	}
	for i := range palettes {
		pal := palettes[i]
		assertPaletteModalContrast(t, &pal)
	}
}

func assertPaletteModalContrast(t *testing.T, pal *ship.Palette) {
	t.Helper()
	th := deriveTheme(pal)
	mp := modalTextStyles(pal, &th)
	checks := []struct {
		label string
		fg    color.Color
		bg    color.Color
		min   float64
	}{
		{"primaryFg/boxBg", mp.primaryFg, mp.boxBg, 4.5},
		{"mutedFg/boxBg", mp.mutedFg, mp.boxBg, 3.0},
		{"headerAccentFg/headerBg", mp.headerAccentFg, mp.headerBg, 4.5},
		{"headerMutedFg/headerBg", mp.headerMutedFg, mp.headerBg, 3.0},
		{"inputFg/inputBg", mp.inputFg, mp.inputBg, 4.5},
		{"inputMutedFg/inputBg", mp.inputMutedFg, mp.inputBg, 3.0},
		{"inputAccentFg/inputBg", mp.inputAccentFg, mp.inputBg, 4.5},
		{"inputErrFg/inputBg", mp.inputErrFg, mp.inputBg, 4.5},
		{"activeFg/activeBg", mp.activeFg, mp.activeBg, 4.5},
	}
	for _, c := range checks {
		if r := contrastRatio(c.fg, c.bg); r < c.min {
			t.Fatalf("theme %s %s = %.2f < %.2f", pal.Name, c.label, r, c.min)
		}
	}
	// Render hub modal + scrollback search bar and verify actual drawn cells.
	a, _ := setupHubTestApp(t, nil)
	a.pal = *pal
	a.theme = th
	_, _ = a.dispatchAction("command_palette", nil)
	a.comp.renderFrame()
	box := a.input.modals[0].modal.(*hubModal).Bounds(uv.Rect(0, 0, 120, 32))
	for x := box.Min.X + 2; x < box.Max.X-2; x++ {
		cell := a.comp.scr.CellAt(x, box.Min.Y+1)
		if cell == nil || cell.Content == "" || cell.Content == " " {
			continue
		}
		if r := contrastRatio(cell.Style.Fg, cell.Style.Bg); r < 3.0 {
			t.Fatalf("theme %s header cell %q contrast %.2f < 3.0", pal.Name, cell.Content, r)
		}
	}
	assertHubSelectedRowContrast(t, a, pal, box)
	a.input.popModalNow(modalHubID)
	activeAddr := a.activeTerminalAddr()
	rt := newPaneRuntime(a, activeAddr, 60, 20)
	t.Cleanup(rt.close)
	a.runtimes[activeAddr] = rt
	_, _ = a.dispatchAction("search_scrollback", nil)
	m := a.input.modals[0].modal.(*scrollSearchModal)
	typeKeys(a, "nomatch")
	m.locked = true
	a.comp.renderFrame()
	bar := m.Bounds(uv.Rect(0, 0, 120, 32))
	for x := bar.Min.X + 1; x < bar.Max.X-1; x++ {
		cell := a.comp.scr.CellAt(x, bar.Min.Y)
		if cell == nil || cell.Content == "" || cell.Content == " " {
			continue
		}
		if r := contrastRatio(cell.Style.Fg, cell.Style.Bg); r < 4.5 {
			t.Fatalf("theme %s scroll bar cell %q contrast %.2f < 4.5", pal.Name, cell.Content, r)
		}
	}
	assertMachinesModalContrast(t, a, pal)
}

func assertHubSelectedRowContrast(t *testing.T, a *App, pal *ship.Palette, box uv.Rectangle) {
	t.Helper()
	hm := a.input.modals[0].modal.(*hubModal)
	inner := modalInnerRect(uv.Rect(0, 0, 120, 32), box)
	_, hlMaxX := hubTabsSpan(inner)
	for _, tab := range []hubTab{hubTabSearch, hubTabKeybinds, hubTabSettings} {
		hm.switchTab(tab)
		a.comp.renderFrame()
		rowY := inner.Min.Y + 4
		if tab == hubTabSearch {
			rowY = inner.Min.Y + 5
		}
		for x := inner.Min.X + 2; x < inner.Max.X-2; x++ {
			cell := a.comp.scr.CellAt(x, rowY)
			if cell == nil || cell.Content == "" || cell.Content == " " {
				continue
			}
			minR := 3.0
			if x < inner.Min.X+24 && x < hlMaxX {
				minR = 4.5
			}
			if r := contrastRatio(cell.Style.Fg, cell.Style.Bg); r < minR {
				t.Fatalf("theme %s tab %v cell (%d,%d) %q contrast %.2f < %.1f (hlMaxX=%d)", pal.Name, tab, x, rowY, cell.Content, r, minR, hlMaxX)
			}
		}
	}
}

func assertMachinesModalContrast(t *testing.T, a *App, pal *ship.Palette) {
	t.Helper()
	a.input.popModalNow(modalScrollSearchID)
	a.session.ApplyMachines([]ship.Machine{{Name: "build", Target: "ssh://build", State: "connected"}})
	_, _ = a.dispatchAction("open_machines", nil)
	mm := a.input.modals[0].modal.(*machinesModal)
	mm.cursor = 1
	mm.selectedName = "build"
	states := []struct {
		name string
		mode machineModalMode
	}{
		{"add", machineModeAdd},
		{"rename", machineModeRename},
		{"remove", machineModeRemove},
	}
	full := uv.Rect(0, 0, 120, 32)
	for _, st := range states {
		mm.mode = st.mode
		mm.targetName = "build"
		mm.renameInput.set("build")
		mm.addForm.reset()
		mm.addForm.target.set("vps")
		mm.errText = "name taken"
		a.comp.renderFrame()
		box := mm.Bounds(full)
		for y := box.Min.Y + 1; y < box.Max.Y-1; y++ {
			for x := box.Min.X + 2; x < box.Max.X-2; x++ {
				cell := a.comp.scr.CellAt(x, y)
				if cell == nil || cell.Content == "" || cell.Content == " " || cell.Content == "▏" {
					continue
				}
				if r := contrastRatio(cell.Style.Fg, cell.Style.Bg); r < 3.0 {
					t.Fatalf("theme %s machines(%s) cell (%d,%d) %q contrast %.2f < 3.0", pal.Name, st.name, x, y, cell.Content, r)
				}
			}
		}
	}
	a.input.popModalNow(modalMachinesID)
}
