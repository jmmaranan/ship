package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type renameKind uint8

const (
	renameKindSpace renameKind = iota + 1
	renameKindTab
	renameKindPane
)

type renameModal struct {
	app        *App
	kind       renameKind
	machine    string
	target     string // spaceID, tabID, or terminal addr
	initialVal string
	input      modalLineInput
}

type paneRenameTrack struct {
	seq             uint64
	lastAcceptedSeq uint64
	inFlight        int
	baseVal         string
	hasBase         bool
	lastWrittenVal  string
	lastWrittenHas  bool
}

func (in *inputState) openRenameModal(kind renameKind, args map[string]any) {
	a := in.app
	machine, spaceID, tabID, _ := a.session.ActiveCursor()
	if args != nil {
		if _, hasM := args["machine"]; hasM {
			machine = argString(args, "machine")
		}
	}
	target, initial, errMsg := in.resolveRenameTarget(kind, machine, spaceID, tabID, args)
	if errMsg != "" {
		a.showToastNow(errMsg, true)
		return
	}
	in.popModalNow(modalRenameID)
	inp := modalLineInput{maxRunes: maxRenameRunes}
	inp.set(initial)
	in.pushModalNow(&renameModal{
		app:        a,
		kind:       kind,
		machine:    machine,
		target:     target,
		initialVal: strings.TrimSpace(inp.text),
		input:      inp,
	})
}

func (in *inputState) resolveRenameTarget(kind renameKind, machine, spaceID, tabID string, args map[string]any) (target, initial, errMsg string) {
	a := in.app
	switch kind {
	case renameKindSpace:
		if s := argString(args, "space_id"); s != "" {
			spaceID = s
		}
		if spaceID == "" {
			return "", "", "No active space to rename"
		}
		return spaceID, lookupSpaceName(a.session, machine, spaceID), ""
	case renameKindTab:
		if t := argString(args, "tab_id"); t != "" {
			tabID = t
		}
		if tabID == "" {
			return "", "", "No active tab to rename"
		}
		return tabID, lookupTabName(a.session, machine, tabID), ""
	case renameKindPane:
		target = argString(args, "terminal")
		if target == "" {
			target = a.activeTerminalAddr()
		}
		if target == "" {
			return "", "", "No active pane to rename"
		}
		if term, ok := a.session.Terminal(target); ok {
			initial = term.Labels[ship.LabelTitle]
			if initial == "" {
				initial = term.DisplayName()
			}
		}
		return target, initial, ""
	default:
		return "", "", "Unknown rename target"
	}
}

func lookupSpaceName(sess *ship.Session, machine, spaceID string) string {
	md, ok := sess.Doc(machine)
	if !ok {
		return ""
	}
	for i := range md.Doc.Spaces {
		if md.Doc.Spaces[i].ID == spaceID {
			return md.Doc.Spaces[i].Name
		}
	}
	return ""
}

func lookupTabName(sess *ship.Session, machine, tabID string) string {
	md, ok := sess.Doc(machine)
	if !ok {
		return ""
	}
	for i := range md.Doc.Spaces {
		for j := range md.Doc.Spaces[i].Tabs {
			if md.Doc.Spaces[i].Tabs[j].ID == tabID {
				return md.Doc.Spaces[i].Tabs[j].Name
			}
		}
	}
	return ""
}

func (m *renameModal) ID() string { return modalRenameID }

func (m *renameModal) Bounds(full uv.Rectangle) uv.Rectangle {
	return modalBounds(full, m.app.isMobile(), 58, 7)
}

func (m *renameModal) Draw(scr uv.Screen, full uv.Rectangle, hits *HitMap) *uv.Cursor {
	mp := modalTextStyles(&m.app.pal, &m.app.theme)
	mp.borderStyle = m.app.cfg.BorderStyle
	box := m.Bounds(full)
	drawModalBackdropAndBox(scr, full, box, &mp, hits, func() {
		m.app.input.popModalNow(modalRenameID)
	})
	inner := modalInnerRect(full, box)
	if inner.Dy() < 3 || inner.Dx() < 12 {
		return nil
	}
	title := "Rename Space"
	switch m.kind {
	case renameKindTab:
		title = "Rename Tab"
	case renameKindPane:
		title = "Rename Pane"
	}
	bar := uv.Rect(inner.Min.X, inner.Min.Y, inner.Dx(), 1)
	fillRect(scr, bar, uv.Style{Fg: mp.headerAccentFg, Bg: mp.headerBg})
	drawTextAt(scr, bar.Min.X+1, bar.Min.Y, bar.Dx()-2, title, uv.Style{Fg: mp.headerAccentFg, Bg: mp.headerBg, Attrs: uv.AttrBold})

	m.input.draw(scr, uv.Rect(inner.Min.X+1, inner.Min.Y+2, max(1, inner.Dx()-2), 1), "", &mp, "enter name (empty clears pane title)…")
	drawModalStatusBar(scr, inner, modalBadgeNone, "Enter save · Ctrl+U clear · Esc cancel", &mp)
	return nil
}

func (m *renameModal) commit() bool {
	val := strings.TrimSpace(sanitizeModalText(m.input.text, maxRenameRunes))
	if val == m.initialVal {
		return true
	}
	a := m.app
	switch m.kind {
	case renameKindSpace:
		if val == "" {
			a.showToastNow("Space name cannot be empty", true)
			return false
		}
		a.session.RenameSpace(m.machine, m.target, val)
	case renameKindTab:
		if val == "" {
			a.showToastNow("Tab name cannot be empty", true)
			return false
		}
		a.session.RenameTab(m.machine, m.target, val)
	case renameKindPane:
		m.commitPaneTitle(val)
	}
	a.loop.markFrameDirty()
	return true
}

func (m *renameModal) commitPaneTitle(val string) {
	a := m.app
	addr := m.target
	if a.input.renameTracks == nil {
		a.input.renameTracks = make(map[string]*paneRenameTrack)
	}
	tracks := a.input.renameTracks
	tr := tracks[addr]
	if tr == nil || tr.inFlight == 0 {
		var baseVal string
		var hasBase bool
		if term, ok := a.session.Terminal(addr); ok && term.Labels != nil {
			baseVal, hasBase = term.Labels[ship.LabelTitle]
		}
		tr = &paneRenameTrack{baseVal: baseVal, hasBase: hasBase}
		tracks[addr] = tr
	}
	tr.seq++
	tr.inFlight++
	mySeq := tr.seq
	setSingleTerminalLabel(a.session, addr, ship.LabelTitle, val, val != "")

	client := a.sync.client
	a.loop.spawnBG(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, modalRPCTimeout)
		defer cancel()
		_, err := client.SetLabels(ctx, addr, map[string]string{ship.LabelTitle: val})
		a.loop.post(func() {
			m.finishPaneRename(addr, val, mySeq, err)
		})
	})
}

func (m *renameModal) finishPaneRename(addr, val string, mySeq uint64, err error) {
	a := m.app
	tracks := a.input.renameTracks
	tr := tracks[addr]
	if tr != nil {
		tr.inFlight--
	}
	if err != nil {
		// Only revert if this request is still the latest rename (and its
		// optimistic value wasn't superseded), rolling back to the last accepted core title.
		cur, ok := a.session.Terminal(addr)
		if ok && tr != nil && tr.seq == mySeq && cur.Labels[ship.LabelTitle] == val {
			setSingleTerminalLabel(a.session, addr, ship.LabelTitle, tr.baseVal, tr.hasBase)
		}
		a.activity.recordErrorAndToast("rename", fmt.Sprintf("Rename failed: %v", err), err, addr, a.showToastNow)
		a.loop.markFrameDirty()
	} else if tr != nil && mySeq > tr.lastAcceptedSeq {
		tr.lastAcceptedSeq = mySeq
		tr.baseVal = val
		tr.hasBase = val != ""
		if tr.inFlight == 0 && mySeq < tr.seq {
			setSingleTerminalLabel(a.session, addr, ship.LabelTitle, val, val != "")
			a.loop.markFrameDirty()
		}
	}
	if tr != nil && tr.inFlight <= 0 {
		delete(tracks, addr)
	}
}

func setSingleTerminalLabel(sess *ship.Session, addr, key, val string, present bool) {
	var labels map[string]string
	if term, ok := sess.Terminal(addr); ok && term.Labels != nil {
		labels = maps.Clone(term.Labels)
	} else {
		labels = make(map[string]string)
	}
	if present {
		labels[key] = val
	} else {
		delete(labels, key)
	}
	payload, err := json.Marshal(map[string]any{eventTypeLabels: labels})
	if err != nil {
		return
	}
	_, _ = sess.ApplyEvent(&ship.Event{
		Method:   eventMethodEvent,
		Type:     eventTypeLabels,
		Terminal: addr,
		Data:     payload,
	})
}

func (m *renameModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	_, isEnter, isEsc := m.input.handleKey(ev.Key())
	if isEsc {
		return true, true
	}
	if isEnter {
		return true, m.commit()
	}
	return true, false
}

func (m *renameModal) HandlePaste(ev uv.PasteEvent) bool {
	_ = m.input.handlePaste(ev.Content)
	return true
}
