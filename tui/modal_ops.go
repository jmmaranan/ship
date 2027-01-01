package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

const modalRPCTimeout = 5 * time.Second

// --- Template Launcher Modal ---

type launcherEntry struct {
	name    string
	desc    string
	command string
	isShell bool
	errMsg  string
}

type launcherModal struct {
	app         *App
	input       modalLineInput
	templates   []ship.Template
	entries     []launcherEntry
	cursor      int
	scroll      int
	lastVisible int
	loading     bool
	errText     string
	gen         uint64
}

func (in *inputState) openLauncherModal() {
	in.popModalNow(modalLauncherID)
	m := &launcherModal{
		app:   in.app,
		input: modalLineInput{maxRunes: maxModalQueryRunes},
	}
	m.rebuildEntries()
	in.pushModalNow(m)
	m.fetchTemplates()
}

func (m *launcherModal) ID() string { return modalLauncherID }

func (m *launcherModal) Bounds(full uv.Rectangle) uv.Rectangle {
	return modalBounds(full, m.app.isMobile(), 76, 20)
}

func (m *launcherModal) fetchTemplates() {
	m.gen++
	gen := m.gen
	m.loading = true
	m.errText = ""
	client := m.app.sync.client
	a := m.app
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, modalRPCTimeout)
		defer cancel()
		tpls, err := client.ListTemplates(ctx)
		a.loop.post(func() {
			if m.gen != gen {
				return
			}
			m.loading = false
			if err != nil {
				m.errText = err.Error()
			} else {
				m.templates = tpls
			}
			m.rebuildEntries()
			a.loop.markFrameDirty()
		})
	})
}

func (m *launcherModal) rebuildEntries() {
	q := m.input.text
	entries := make([]launcherEntry, 0, len(m.templates)+1)
	if _, ok := fuzzyMatch(q, "default shell bash zsh sh terminal"); ok {
		entries = append(entries, launcherEntry{
			name:    "Default shell",
			desc:    "Open default login shell in a new tab",
			isShell: true,
		})
	}
	for _, t := range m.templates {
		errMsg := ""
		if t.Error != nil {
			errMsg = strings.TrimSpace(*t.Error)
		}
		hay := t.Name + " " + t.Description + " " + t.Command
		if _, ok := fuzzyMatch(q, hay); !ok {
			continue
		}
		entries = append(entries, launcherEntry{
			name:    t.Name,
			desc:    t.Description,
			command: t.Command,
			errMsg:  errMsg,
		})
	}
	m.entries = entries
	if m.cursor >= len(m.entries) {
		m.cursor = max(0, len(m.entries)-1)
	}
}

func (m *launcherModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	mp := modalTextStyles(&m.app.pal, &m.app.theme)
	mp.borderStyle = m.app.cfg.BorderStyle
	box := m.Bounds(full)
	drawModalBackdropAndBox(scr, full, box, &mp, hits, func() {
		m.app.input.popModalNow(modalLauncherID)
	})
	inner := modalInnerRect(full, box)
	if inner.Dy() < 4 || inner.Dx() < 16 {
		return nil
	}
	title := "Launch Template "
	if m.loading {
		title = "Launch Template (loading…) "
	}
	bar := uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), 1)
	fillRect(scr, bar, uv.Style{Fg: mp.headerAccentFg, Bg: mp.headerBg})
	drawTextAt(scr, bar.Min.X+1, bar.Min.Y, bar.Dx()-2, truncateText(title, bar.Dx()-2), uv.Style{Fg: mp.headerAccentFg, Bg: mp.headerBg, Attrs: uv.AttrBold})

	filterY, listTop := inner.Min.Y+2, inner.Min.Y+4
	if inner.Dy() < 8 {
		filterY, listTop = inner.Min.Y+1, inner.Min.Y+2
	}
	m.input.drawWithState(scr, uv.Rect(inner.Min.X+1, filterY, max(1, inner.Dx()-2), 1), &mp, hits, &modalFilterBarOpts{
		prefix:      "Filter: ",
		placeholder: "template or shell…",
		active:      true,
		countText:   fmt.Sprintf("%d/%d", len(m.entries), len(m.templates)+1),
		onClear: func() {
			m.input.clear()
			m.cursor = 0
			m.rebuildEntries()
			m.app.loop.markFrameDirty()
		},
	})

	visible := modalListVisibleRows(inner.Max.Y, listTop)
	m.drawList(scr, uv.Rect(inner.Min.X, listTop, inner.Dx(), visible), &mp, hits)
	footer := "↑/↓ move · Enter spawn · Ctrl+R refresh · Esc close"
	if m.errText != "" {
		footer = "Error: " + m.errText
	}
	drawModalStatusBar(scr, inner, modalBadgeSearch, footer, &mp)
	return nil
}

func (m *launcherModal) drawList(scr uv.Screen, fullList uv.Rectangle, mp *modalPalette, hits *HitMap) {
	visible := fullList.Dy()
	m.lastVisible = visible
	contentRect, vscrollRect, hasBar := splitModalListRect(fullList, len(m.entries), visible)
	m.scroll = clampListScroll(m.cursor, m.scroll, len(m.entries), visible)
	for row := range visible {
		idx := m.scroll + row
		if idx >= len(m.entries) {
			break
		}
		m.drawEntryRow(scr, uv.Rect(contentRect.Min.X, fullList.Min.Y+row, contentRect.Dx(), 1), &m.entries[idx], idx == m.cursor, mp)
	}
	drawModalListControls(scr, hits, mp, &modalListControls{
		full: fullList, content: contentRect, vscroll: vscrollRect, hasBar: hasBar,
		scroll: m.scroll, total: len(m.entries), totalFn: func() int { return len(m.entries) }, visible: visible,
		onScroll: func(next int) {
			m.scroll = next
			m.cursor = modalListScrollCursor(m.cursor, next, len(m.entries), visible)
		},
		onPress: func(idx int) func() {
			name, isShell := m.entries[idx].name, m.entries[idx].isShell
			return func() {
				for i := range m.entries {
					if m.entries[i].name == name && m.entries[i].isShell == isShell {
						entry := m.entries[i]
						m.launch(&entry)
						return
					}
				}
			}
		},
		onWheel: func(delta int) {
			if delta > 0 {
				m.cursor = max(0, m.cursor-1)
			} else {
				m.cursor = min(max(0, len(m.entries)-1), m.cursor+1)
			}
			m.app.loop.markFrameDirty()
		},
		onRedraw: m.app.loop.markFrameDirty,
	})
}

func (m *launcherModal) drawEntryRow(scr uv.Screen, r uv.Rectangle, e *launcherEntry, sel bool, mp *modalPalette) {
	bg, fg := mp.rowBg, mp.primaryFg
	if sel {
		bg, fg = mp.cursorBg, mp.cursorFg
	}
	fillRect(scr, r, uv.Style{Fg: fg, Bg: bg})
	x, maxX := r.Min.X+2, r.Max.X-2
	sub := e.desc
	if e.errMsg != "" {
		sub = "error: " + e.errMsg
	} else if sub == "" && e.command != "" {
		sub = e.command
	}
	nw := drawTextAt(scr, x, r.Min.Y, max(1, maxX-x), truncateText(e.name, max(1, maxX-x)), uv.Style{Fg: fg, Bg: bg, Attrs: uv.AttrBold})
	if sub != "" && x+nw+2 < maxX {
		subFg := ensureContrast(mp.mutedFg, bg, fg, fg, minModalMutedContrast)
		if e.errMsg != "" {
			subFg = ensureContrast(mp.errFg, bg, fg, fg, minModalTextContrast)
		}
		drawTextAt(scr, x+nw+2, r.Min.Y, maxX-(x+nw+2), truncateText(sub, maxX-(x+nw+2)), uv.Style{Fg: subFg, Bg: bg})
	}
}

func (m *launcherModal) launch(e *launcherEntry) {
	a := m.app
	if e.errMsg != "" {
		a.showToastNow(fmt.Sprintf("Template %s error: %s", e.name, e.errMsg), true)
		return
	}
	a.input.popModalNow(modalLauncherID)
	a.panels.focus = panelNone
	machine, spaceID, _, _ := a.session.ActiveCursor()
	cwd := a.sync.activeCwdOrDefault()
	if machine != "" {
		cwd = ""
	}
	tabName := e.name
	var argv []string
	if e.isShell {
		tabName = "shell"
	} else {
		// B3: herdr-core terminal.run binds template=name when Argv is []string{name} (no Line).
		argv = []string{e.name}
	}
	target := &spawnTarget{
		machine: machine,
		spaceID: spaceID,
		tabID:   a.session.ReserveID(machine, "tb"),
		cwd:     cwd,
		kind:    spawnNewTab,
		tabName: tabName,
		argv:    argv,
	}
	if spaceID == "" {
		target.kind = spawnNewSpace
		target.spaceID = a.session.ReserveID(machine, "sp")
		target.spaceName = tabName
	}
	a.sync.spawnTerminalForAction(target)
	a.loop.markFrameDirty()
}

func (m *launcherModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	if m.handleNavKey(k) {
		return true, false
	}
	changed, isEnter, isEsc := m.input.handleKey(k)
	if isEsc {
		if m.input.text != "" {
			m.input.clear()
			m.cursor = 0
			m.rebuildEntries()
			return true, false
		}
		return true, true
	}
	if isEnter {
		if m.cursor >= 0 && m.cursor < len(m.entries) {
			entry := m.entries[m.cursor]
			m.launch(&entry)
		}
		return true, false
	}
	if changed {
		m.cursor = 0
		m.rebuildEntries()
	}
	return true, false
}

func (m *launcherModal) handleNavKey(k uv.Key) bool {
	if next, ok := modalPageNavKey(k, m.cursor, len(m.entries), m.lastVisible, m.input.text == ""); ok {
		m.cursor = next
		return true
	}
	switch {
	case k.Code == uv.KeyUp || (k.Code == 'p' && k.Mod.Contains(uv.ModCtrl)):
		m.cursor = max(0, m.cursor-1)
		return true
	case k.Code == uv.KeyDown || (k.Code == 'n' && k.Mod.Contains(uv.ModCtrl)):
		m.cursor = min(max(0, len(m.entries)-1), m.cursor+1)
		return true
	case k.Code == 'r' && k.Mod.Contains(uv.ModCtrl):
		m.fetchTemplates()
		return true
	default:
		return false
	}
}

func (m *launcherModal) HandlePaste(ev uv.PasteEvent) bool {
	if m.input.handlePaste(ev.Content) {
		m.cursor = 0
		m.rebuildEntries()
	}
	return true
}
