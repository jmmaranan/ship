package tui

import (
	"fmt"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
)

type activityTab uint8

const (
	activityTabNotifications activityTab = iota
	activityTabErrors
	activityTabCount
)

type activityTabState struct {
	filter      modalLineInput
	filtering   bool
	rows        []activityEntry
	totalRaw    int
	cursor      int
	scroll      int
	lastVisible int
	selectedID  string
}

type activityModal struct {
	app            *App
	tab            activityTab
	notifs         activityTabState
	errs           activityTabState
	expandedErrID  string
	lastNotifCount int
	lastErrCount   int
}

func (in *inputState) openActivityModal(tab activityTab) {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if existing, ok := in.modals[i].modal.(*activityModal); ok {
			if existing.tab == tab {
				in.popModalBySeq(in.modals[i].seq)
				return
			}
			existing.switchTab(tab)
			in.app.loop.markFrameDirty()
			return
		}
	}
	m := &activityModal{
		app: in.app,
		tab: tab,
		notifs: activityTabState{
			filter: modalLineInput{maxRunes: maxModalQueryRunes},
		},
		errs: activityTabState{
			filter: modalLineInput{maxRunes: maxModalQueryRunes},
		},
	}
	m.switchTab(tab)
	in.drag = dragLatch{}
	in.pushModalNow(m)
}

func (m *activityModal) ID() string { return modalActivityID }

func (m *activityModal) Bounds(full uv.Rectangle) uv.Rectangle {
	return modalBounds(full, m.app.isMobile(), 88, 26)
}

func (m *activityModal) activeState() *activityTabState {
	if m.tab == activityTabErrors {
		return &m.errs
	}
	return &m.notifs
}

func (m *activityModal) switchTab(tab activityTab) {
	m.tab = tab
	m.app.input.drag = dragLatch{}
	m.notifs.filtering = false
	m.errs.filtering = false
	m.expandedErrID = ""
	m.refresh(m.tab)
}

func (m *activityModal) refresh(tab activityTab) {
	var raw []activityEntry
	var st *activityTabState
	if tab == activityTabErrors {
		raw = m.app.activity.snapshotErrors()
		st = &m.errs
		m.lastErrCount = len(raw)
	} else {
		raw = m.app.activity.snapshotNotifications()
		st = &m.notifs
		m.lastNotifCount = len(raw)
	}
	st.totalRaw = len(raw)
	q := st.filter.text
	matched := make([]activityEntry, 0, len(raw))
	for i := range raw {
		if q == "" {
			matched = append(matched, raw[i])
			continue
		}
		hay := activitySearchText(&raw[i])
		if _, ok := fuzzyMatch(q, hay); ok {
			matched = append(matched, raw[i])
		}
	}
	st.rows = matched
	reconcileActivityCursor(st)
}

func activitySearchText(e *activityEntry) string {
	var b strings.Builder
	b.WriteString(e.Level)
	b.WriteByte(' ')
	b.WriteString(e.Op)
	b.WriteByte(' ')
	b.WriteString(e.ErrKind)
	b.WriteByte(' ')
	b.WriteString(e.Terminal)
	b.WriteByte(' ')
	b.WriteString(e.Program)
	b.WriteByte(' ')
	b.WriteString(e.Space)
	b.WriteByte(' ')
	b.WriteString(e.Tab)
	b.WriteByte(' ')
	b.WriteString(e.Message)
	if e.Hint != "" {
		b.WriteByte(' ')
		b.WriteString(e.Hint)
	}
	return b.String()
}

func reconcileActivityCursor(st *activityTabState) {
	if len(st.rows) == 0 {
		st.cursor = 0
		st.scroll = 0
		st.selectedID = ""
		return
	}
	if st.selectedID != "" {
		for i := range st.rows {
			if st.rows[i].ID == st.selectedID {
				st.cursor = i
				return
			}
		}
	}
	st.cursor = max(0, min(st.cursor, len(st.rows)-1))
	st.selectedID = st.rows[st.cursor].ID
}

func (m *activityModal) setCursor(st *activityTabState, idx int) {
	if len(st.rows) == 0 {
		st.cursor = 0
		st.selectedID = ""
		return
	}
	st.cursor = max(0, min(idx, len(st.rows)-1))
	st.selectedID = st.rows[st.cursor].ID
}

func (m *activityModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	if target, ok := activityTabShortcut(k); ok {
		m.switchTab(target)
		return true, false
	}
	if delta := activityTabCycleDelta(k); delta != 0 {
		next := (int(m.tab) + delta + int(activityTabCount)) % int(activityTabCount)
		m.switchTab(activityTab(next)) //nolint:gosec // next is bounded 0..1
		return true, false
	}
	st := m.activeState()
	if st.filtering {
		m.handleFilterKey(st, k)
		return true, false
	}
	if isPlainQ(k) {
		return true, true
	}
	return m.handleTabKey(st, k)
}

func (m *activityModal) handleFilterKey(st *activityTabState, k uv.Key) {
	changed, isEnter, isEsc := st.filter.handleKey(k)
	if isEsc {
		st.filtering = false
		if st.filter.text != "" {
			st.filter.clear()
			st.cursor = 0
			st.selectedID = ""
			m.refresh(m.tab)
		}
		return
	}
	if isEnter {
		st.filtering = false
		return
	}
	if changed {
		st.cursor = 0
		st.selectedID = ""
		m.refresh(m.tab)
	}
}

func (m *activityModal) handleTabKey(st *activityTabState, k uv.Key) (handled, closeModal bool) {
	if next, ok := modalPageNavKey(k, st.cursor, len(st.rows), st.lastVisible, true); ok {
		m.setCursor(st, next)
		return true, false
	}
	switch {
	case k.Code == uv.KeyEscape:
		if st.filter.text != "" {
			st.filter.clear()
			st.cursor = 0
			st.selectedID = ""
			m.refresh(m.tab)
			return true, false
		}
		if m.tab == activityTabErrors && m.expandedErrID != "" {
			m.expandedErrID = ""
			return true, false
		}
		return true, true
	case isLockFreePlain(k, '/'):
		st.filtering = true
	case k.Code == uv.KeyUp || isLockFreePlain(k, 'k'):
		m.setCursor(st, st.cursor-1)
	case k.Code == uv.KeyDown || isLockFreePlain(k, 'j'):
		m.setCursor(st, st.cursor+1)
	default:
		if m.tab == activityTabNotifications {
			m.handleNotifActionKey(st, k)
		} else {
			m.handleErrorActionKey(st, k)
		}
	}
	return true, false
}

func (m *activityModal) handleNotifActionKey(st *activityTabState, k uv.Key) {
	switch {
	case isEnterKey(k):
		if len(st.rows) > 0 {
			m.activateNotification(st.rows[st.cursor].ID)
		}
	case isLockFreePlain(k, 'u'):
		m.toggleHighlightedNotifRead(st)
	case isShiftPlainRune(k, 'U', 'u'):
		n := m.app.activity.markAllRead()
		m.refresh(activityTabNotifications)
		if n > 0 {
			m.app.showToastNow(fmt.Sprintf("Marked %d notification(s) read", n), false)
		}
	case isLockFreePlain(k, 'c'):
		n := m.app.activity.clearReadNotifications()
		m.refresh(activityTabNotifications)
		m.app.showToastNow(fmt.Sprintf("Cleared %d read notification(s)", n), false)
	case isShiftPlainRune(k, 'C', 'c'):
		n := m.app.activity.clearNotifications()
		m.refresh(activityTabNotifications)
		m.app.showToastNow(fmt.Sprintf("Cleared %d notification(s)", n), false)
	}
}

func (m *activityModal) toggleHighlightedNotifRead(st *activityTabState) {
	if len(st.rows) == 0 {
		return
	}
	if _, ok := m.app.activity.toggleRead(st.rows[st.cursor].ID); ok {
		m.refresh(activityTabNotifications)
	}
}

func isShiftPlainRune(k uv.Key, upper, lower rune) bool {
	mods := k.Mod &^ (uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock)
	if mods == 0 {
		return k.Code == upper
	}
	return mods == uv.ModShift && (k.Code == upper || k.Code == lower || k.ShiftedCode == upper)
}

func (m *activityModal) handleErrorActionKey(st *activityTabState, k uv.Key) {
	switch {
	case isEnterKey(k):
		if len(st.rows) > 0 {
			m.toggleErrorDetail(st.rows[st.cursor].ID)
		}
	case isLockFreePlain(k, 'y'):
		if len(st.rows) > 0 {
			e := st.rows[st.cursor]
			m.app.comp.emitOSC52(formatDiagnosticSnippet(&e))
			m.app.showToastNow("Copied diagnostic snippet", false)
		}
	case isLockFreePlain(k, 'c'):
		n := m.app.activity.clearErrors()
		m.expandedErrID = ""
		m.refresh(activityTabErrors)
		m.app.showToastNow(fmt.Sprintf("Cleared %d error(s)", n), false)
	}
}

func (m *activityModal) activateNotification(id string) {
	m.refresh(activityTabNotifications)
	var target *activityEntry
	for i := range m.notifs.rows {
		if m.notifs.rows[i].ID == id {
			target = &m.notifs.rows[i]
			break
		}
	}
	if target == nil {
		return
	}
	m.app.activity.setRead(id, true)
	termAddr := target.Terminal
	m.app.input.popModalNow(modalActivityID)
	if termAddr == "" {
		return
	}
	term, ok := m.app.session.Terminal(termAddr)
	if !ok || !term.IsLive() {
		m.app.showToastNow(fmt.Sprintf("Terminal %s is no longer active", termAddr), false)
		return
	}
	m.app.panels.focus = panelNone
	m.app.focusOrMountTerminal(termAddr)
}

func (m *activityModal) toggleErrorDetail(id string) {
	if m.expandedErrID == id {
		m.expandedErrID = ""
		return
	}
	m.expandedErrID = id
}

func (m *activityModal) HandlePaste(ev uv.PasteEvent) bool {
	st := m.activeState()
	if !st.filtering {
		return true
	}
	if st.filter.handlePaste(ev.Content) {
		st.cursor = 0
		st.selectedID = ""
		m.refresh(m.tab)
	}
	return true
}

func activityTabShortcut(k uv.Key) (activityTab, bool) {
	if !k.Mod.Contains(uv.ModAlt) || k.Mod.Contains(uv.ModCtrl) || k.Mod.Contains(uv.ModSuper) {
		return 0, false
	}
	switch k.Code {
	case '1':
		return activityTabNotifications, true
	case '2':
		return activityTabErrors, true
	default:
		return 0, false
	}
}

func activityTabCycleDelta(k uv.Key) int {
	if k.Code != uv.KeyTab {
		return 0
	}
	if k.Mod.Contains(uv.ModAlt) || k.Mod.Contains(uv.ModSuper) {
		return 0
	}
	if k.Mod.Contains(uv.ModShift) {
		return -1
	}
	return 1
}
