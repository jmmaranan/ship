package tui

import (
	"sort"
	"strconv"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

type boardBucket uint8

const (
	boardBlocked boardBucket = iota
	boardWorking
	boardDone
	boardIdle
	boardBucketCount
)

type boardCard struct {
	addr       string
	machine    string
	localAddr  string
	name       string
	program    string
	icon       string
	iconColor  uvColor
	breadcrumb string
	statusText string
	ageText    string
	triage     string
	pinned     bool
	unseenDone bool
	turn       uint64
	sortMs     uint64
	haystack   string
}

type boardAccRow struct {
	isHeader bool
	bucket   boardBucket
	cardIdx  int
}

type boardLabelCall struct {
	trackKey string
	addr     string
	labelKey string
	val      string
	seq      uint64
	opName   string
}

type boardModal struct {
	app            *App
	filter         modalLineInput
	filtering      bool
	prefixArmed    bool
	buckets        [boardBucketCount][]boardCard
	totalAgents    int
	matchCount     int
	col            int
	row            [boardBucketCount]int
	scroll         [boardBucketCount]int
	colVisible     [boardBucketCount]int
	expanded       [boardBucketCount]bool
	expandedSeeded bool
	accCursor      int
	accScroll      int
	accVisible     int
	lastAccordion  bool
	selectedAddr   string
	selectedHeader int // -1 when on a card, 0..3 when on a mobile accordion header
	hasSelected    bool
}

func (in *inputState) openBoardModal() {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if existing, ok := in.modals[i].modal.(*boardModal); ok {
			existing.refresh()
			in.app.loop.markFrameDirty()
			return
		}
	}
	in.popModalNow(modalBoardID)
	m := &boardModal{
		app:            in.app,
		filter:         modalLineInput{maxRunes: maxModalQueryRunes},
		selectedHeader: -1,
	}
	m.refresh()
	in.pushModalNow(m)
}

func (in *inputState) hasBoardModal() bool {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if _, ok := in.modals[i].modal.(*boardModal); ok {
			return true
		}
	}
	return false
}

func (in *inputState) toggleBoardModal() {
	for i := len(in.modals) - 1; i >= 0; i-- {
		if _, ok := in.modals[i].modal.(*boardModal); ok {
			in.popModalBySeq(in.modals[i].seq)
			return
		}
	}
	in.openBoardModal()
}

func (m *boardModal) ID() string { return modalBoardID }

func cardTextStartX(r uv.Rectangle) int {
	if r.Dx() <= 6 {
		return r.Min.X + 1
	}
	return r.Min.X + 3
}

func (m *boardModal) Bounds(full uv.Rectangle) uv.Rectangle {
	if m.app.isMobile() {
		return modalBounds(full, true, 0, 0)
	}
	w := max(40, min(full.Dx()-4, 140))
	h := max(8, min(full.Dy()-2, 36))
	return modalBounds(full, false, w, h)
}

func (m *boardModal) isAccordionMode() bool {
	return m.app.isMobile() || m.lastAccordion
}

func boardBucketMeta(b boardBucket) (glyph, title string) {
	switch b {
	case boardBlocked:
		return "●", "BLOCKED"
	case boardWorking:
		return "◐", "WORKING"
	case boardDone:
		return "✓", "DONE"
	default:
		return "○", "IDLE"
	}
}

func (m *boardModal) refresh() {
	a := m.app
	crumbs := m.buildBreadcrumbs()
	terms := a.session.Terminals()
	tokens := boardFilterTokens(m.filter.text)
	nowMs := uint64(max(0, time.Now().UnixMilli()))

	var buckets [boardBucketCount][]boardCard
	total, matched := 0, 0
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() || !isAgentTerminal(t) {
			continue
		}
		total++
		card := m.buildCard(t, crumbs[t.Address], nowMs)
		if !boardMatchesTokens(card.haystack, tokens) {
			continue
		}
		matched++
		b := classifyBoardBucket(card.triage)
		buckets[b] = append(buckets[b], card)
	}
	for b := range boardBucketCount {
		sortBoardCards(buckets[b])
	}
	m.buckets = buckets
	m.totalAgents = total
	m.matchCount = matched
	if !m.expandedSeeded {
		m.expandedSeeded = true
		m.expanded[boardBlocked] = len(buckets[boardBlocked]) > 0
		m.expanded[boardWorking] = len(buckets[boardWorking]) > 0
		m.expanded[boardDone] = false
		m.expanded[boardIdle] = false
	}
	m.reconcileSelection(m.filtering && len(tokens) > 0)
}

func (m *boardModal) buildBreadcrumbs() map[string]string {
	a := m.app
	out := make(map[string]string)
	machines := a.session.Machines()
	all := make([]string, 0, 1+len(machines))
	all = append(all, "")
	for i := range machines {
		all = append(all, machines[i].Name)
	}
	for _, mach := range all {
		md, ok := a.session.Doc(mach)
		if !ok {
			continue
		}
		m.collectDocBreadcrumbs(&md.Doc, mach, out)
	}
	return out
}

func (m *boardModal) collectDocBreadcrumbs(doc *ship.LayoutDoc, machine string, out map[string]string) {
	for i := range doc.Spaces {
		sp := &doc.Spaces[i]
		spName := spaceDisplayName(sp)
		for j := range sp.Tabs {
			tb := &sp.Tabs[j]
			tbName := m.app.comp.resolvedTabName(machine, tb, strconv.Itoa(j+1))
			crumb := spName + " / " + tbName
			var leaves []ship.TilePlacement
			collectLeafTiles(tb.Root, machine, &leaves)
			for _, lf := range leaves {
				if _, exists := out[lf.TerminalAddr]; !exists {
					out[lf.TerminalAddr] = crumb
				}
			}
		}
	}
}

func (m *boardModal) buildCard(t *ship.Terminal, crumb string, nowMs uint64) boardCard {
	a := m.app
	machine, localID := ship.SplitAddr(t.Address)
	icon, brand, shortProg := detectProgram(t, a.cfg.IconStyle, &a.theme, &a.pal)
	if crumb == "" {
		crumb = labelUnmounted
	}
	statusTxt := boardStatusSnippet(t)
	sortMs := t.CreatedMs
	if t.StatusMs != nil && *t.StatusMs > 0 {
		sortMs = *t.StatusMs
	}
	name := t.DisplayName()
	triage := t.TriageState()
	hay := strings.ToLower(strings.Join([]string{
		name, t.Address, shortProg, crumb, machine, statusTxt,
	}, " "))
	return boardCard{
		addr:       t.Address,
		machine:    machine,
		localAddr:  localID,
		name:       name,
		program:    shortProg,
		icon:       icon,
		iconColor:  brand,
		breadcrumb: crumb,
		statusText: statusTxt,
		ageText:    formatBoardAge(sortMs, nowMs),
		triage:     triage,
		pinned:     t.IsPinned(),
		unseenDone: t.HasUnseenDone(),
		turn:       t.Turn,
		sortMs:     sortMs,
		haystack:   hay,
	}
}

func boardStatusSnippet(t *ship.Terminal) string {
	if t.Status == nil {
		return ""
	}
	title := strings.TrimSpace(t.Status.Title)
	msg := strings.TrimSpace(t.Status.Message)
	switch {
	case title != "" && msg != "" && title != msg:
		return title + ": " + msg
	case msg != "":
		return msg
	default:
		return title
	}
}

func formatBoardAge(tsMs, nowMs uint64) string {
	if tsMs == 0 || nowMs <= tsMs {
		return "0s"
	}
	sec := (nowMs - tsMs) / 1000
	switch {
	case sec < 60:
		return strconv.FormatUint(sec, 10) + "s"
	case sec < 3600:
		return strconv.FormatUint(sec/60, 10) + "m"
	case sec < 86400:
		return strconv.FormatUint(sec/3600, 10) + "h"
	default:
		return strconv.FormatUint(sec/86400, 10) + "d"
	}
}

func classifyBoardBucket(triage string) boardBucket {
	switch triage {
	case triageBlocked, triageError:
		return boardBlocked
	case triageWorking:
		return boardWorking
	case triageDone:
		return boardDone
	default:
		return boardIdle
	}
}

func sortBoardCards(cards []boardCard) {
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].pinned != cards[j].pinned {
			return cards[i].pinned
		}
		if cards[i].sortMs != cards[j].sortMs {
			return cards[i].sortMs > cards[j].sortMs
		}
		return cards[i].addr < cards[j].addr
	})
}

func boardFilterTokens(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return strings.Fields(strings.ToLower(raw))
}

func boardMatchesTokens(haystack string, tokens []string) bool {
	for _, tok := range tokens {
		if !strings.Contains(haystack, tok) {
			return false
		}
	}
	return true
}

func (m *boardModal) accordionRows() []boardAccRow {
	searching := m.filter.text != ""
	rows := make([]boardAccRow, 0, int(boardBucketCount)+m.matchCount)
	for b := range boardBucketCount {
		rows = append(rows, boardAccRow{isHeader: true, bucket: b})
		exp := m.expanded[b]
		if searching {
			exp = len(m.buckets[b]) > 0
		}
		if !exp {
			continue
		}
		for i := range m.buckets[b] {
			rows = append(rows, boardAccRow{bucket: b, cardIdx: i})
		}
	}
	return rows
}

func (m *boardModal) reconcileSelection(searching bool) {
	if m.reconcileAnchored(searching) {
		return
	}
	for b := range boardBucketCount {
		if len(m.buckets[b]) == 0 {
			m.row[b] = 0
			m.scroll[b] = 0
		} else if m.row[b] >= len(m.buckets[b]) {
			m.row[b] = len(m.buckets[b]) - 1
		}
	}
	if (searching || !m.hasSelected) && len(m.buckets[m.col]) == 0 {
		m.col = m.firstNonEmptyBucket()
	}
	if m.isAccordionMode() {
		acc := m.accordionRows()
		if len(acc) > 0 && m.accCursor >= len(acc) {
			m.accCursor = len(acc) - 1
		}
		if searching {
			m.moveAccToFirstCard(acc)
		}
		m.syncSelectedFromAcc(acc)
		return
	}
	m.syncSelectedFromCol()
}

func (m *boardModal) reconcileAnchored(searching bool) bool {
	if !m.hasSelected {
		return false
	}
	if m.isAccordionMode() && m.selectedHeader >= 0 {
		if searching {
			acc := m.accordionRows()
			if m.moveAccToFirstCard(acc) {
				m.syncSelectedFromAcc(acc)
				return true
			}
		}
		return m.syncAccCursorToHeader(boardBucket(min(m.selectedHeader, int(boardBucketCount)-1)))
	}
	if m.selectedAddr == "" {
		return m.reconcileEmptyAnchor(searching)
	}
	if b, idx, ok := m.findCardAddr(m.selectedAddr); ok {
		if m.isAccordionMode() && !m.syncAccCursorToAddr(m.selectedAddr) {
			// Card moved into a collapsed section (e.g. 'u' DONE -> collapsed IDLE).
			m.selectedAddr = ""
			return false
		}
		m.col = int(b)
		m.row[b] = idx
		return true
	}
	m.selectedAddr = ""
	return false
}

func (m *boardModal) reconcileEmptyAnchor(searching bool) bool {
	if !m.isAccordionMode() {
		m.selectedHeader = -1
		if len(m.buckets[m.col]) > 0 {
			m.syncSelectedFromCol()
			return true
		}
	}
	if searching && len(m.buckets[m.col]) == 0 {
		m.col = m.firstNonEmptyBucket()
		m.syncSelectedFromCol()
	}
	return !m.isAccordionMode()
}

func (m *boardModal) moveAccToFirstCard(acc []boardAccRow) bool {
	if m.accCursor >= 0 && m.accCursor < len(acc) && !acc[m.accCursor].isHeader {
		return true
	}
	for i := range acc {
		if !acc[i].isHeader {
			m.accCursor = i
			return true
		}
	}
	return false
}

func (m *boardModal) firstNonEmptyBucket() int {
	for b := range boardBucketCount {
		if len(m.buckets[b]) > 0 {
			return int(b)
		}
	}
	return m.col
}

func (m *boardModal) findCardAddr(addr string) (bucket boardBucket, idx int, ok bool) {
	for b := range boardBucketCount {
		for i := range m.buckets[b] {
			if m.buckets[b][i].addr == addr {
				return b, i, true
			}
		}
	}
	return 0, 0, false
}

func (m *boardModal) syncSelectedFromCol() {
	m.selectedHeader = -1
	m.hasSelected = true
	cards := m.buckets[m.col]
	if len(cards) == 0 {
		m.selectedAddr = ""
		m.row[m.col] = 0
		return
	}
	m.row[m.col] = max(0, min(len(cards)-1, m.row[m.col]))
	m.selectedAddr = cards[m.row[m.col]].addr
}

func (m *boardModal) syncSelectedFromAcc(acc []boardAccRow) {
	m.hasSelected = true
	if len(acc) == 0 || m.accCursor < 0 || m.accCursor >= len(acc) {
		m.selectedAddr = ""
		m.selectedHeader = -1
		return
	}
	r := acc[m.accCursor]
	m.col = int(r.bucket)
	if r.isHeader || r.cardIdx >= len(m.buckets[r.bucket]) {
		m.selectedAddr = ""
		m.selectedHeader = int(r.bucket)
		return
	}
	m.row[r.bucket] = r.cardIdx
	m.selectedAddr = m.buckets[r.bucket][r.cardIdx].addr
	m.selectedHeader = -1
}

func (m *boardModal) syncAccCursorToHeader(target boardBucket) bool {
	acc := m.accordionRows()
	for i, r := range acc {
		if r.isHeader && r.bucket == target {
			m.accCursor = i
			m.col = int(target)
			return true
		}
	}
	return false
}

func (m *boardModal) syncAccCursorToAddr(addr string) bool {
	acc := m.accordionRows()
	for i, r := range acc {
		if !r.isHeader && r.cardIdx < len(m.buckets[r.bucket]) && m.buckets[r.bucket][r.cardIdx].addr == addr {
			m.accCursor = i
			return true
		}
	}
	return false
}

func (m *boardModal) activeCard() (boardCard, bool) {
	if m.isAccordionMode() {
		acc := m.accordionRows()
		if m.accCursor < 0 || m.accCursor >= len(acc) {
			return boardCard{}, false
		}
		r := acc[m.accCursor]
		if r.isHeader || r.cardIdx >= len(m.buckets[r.bucket]) {
			return boardCard{}, false
		}
		return m.buckets[r.bucket][r.cardIdx], true
	}
	cards := m.buckets[m.col]
	if len(cards) == 0 || m.row[m.col] < 0 || m.row[m.col] >= len(cards) {
		return boardCard{}, false
	}
	return cards[m.row[m.col]], true
}

func (m *boardModal) handleMobileBoardTab(k uv.Key) bool {
	if !m.app.isMobile() || k.Code != uv.KeyTab || k.Mod.Contains(uv.ModCtrl) || k.Mod.Contains(uv.ModAlt) || k.Mod.Contains(uv.ModSuper) {
		return false
	}
	m.filtering = false
	m.prefixArmed = false
	m.app.input.drag = dragLatch{}
	m.app.input.popModalNow(modalBoardID)
	if k.Mod.Contains(uv.ModShift) {
		m.app.panels.focusMobilePanel(panelSpaces)
	} else {
		m.app.input.openHubModal(hubTabSearch)
	}
	return true
}

func (m *boardModal) HandleKey(ev uv.KeyPressEvent) (handled, closeModal bool) {
	k := ev.Key()
	if m.handleMobileBoardTab(k) {
		return true, false
	}
	if m.filtering {
		return m.handleFilterKey(k), false
	}
	if closeNow, consumed := m.handleToggleChord(ev); consumed {
		if closeNow {
			m.app.input.drag = dragLatch{}
		}
		return true, closeNow
	}
	if k.Code == uv.KeyEscape && k.Mod&^(uv.ModCapsLock|uv.ModNumLock|uv.ModScrollLock) == 0 {
		if m.filter.text != "" {
			m.filter.clear()
			m.refresh()
			return true, false
		}
		m.app.input.drag = dragLatch{}
		return true, true
	}
	if isPlainQ(k) {
		m.app.input.drag = dragLatch{}
		return true, true
	}
	if isLockFreePlain(k, '/') {
		m.prefixArmed = false
		m.filtering = true
		return true, false
	}
	if m.handleActionKey(k) {
		return true, false
	}
	if m.isAccordionMode() {
		m.handleMobileNavKey(k)
	} else {
		m.handleKanbanNavKey(k)
	}
	return true, false
}

func (m *boardModal) handleToggleChord(ev uv.KeyPressEvent) (closeModal, consumed bool) {
	km := m.app.input.keymap
	if m.prefixArmed {
		m.prefixArmed = false
		if km != nil {
			if kb, ok := km.matchPrefixed(ev); ok && kb.Action == actToggleBoard {
				return true, true
			}
		}
		return false, true
	}
	if km != nil && km.isPrefix(ev) {
		m.prefixArmed = true
		return false, true
	}
	if km != nil {
		if kb, ok := km.matchDirect(ev); ok && kb.Action == actToggleBoard {
			return true, true
		}
	}
	return false, false
}

func (m *boardModal) handleFilterKey(k uv.Key) bool {
	changed, isEnter, isEsc := m.filter.handleKey(k)
	switch {
	case isEsc:
		m.filtering = false
		if m.filter.text != "" {
			m.filter.clear()
			m.refresh()
		}
	case isEnter:
		m.filtering = false
		if m.isAccordionMode() {
			acc := m.accordionRows()
			m.moveAccToFirstCard(acc)
			m.syncSelectedFromAcc(acc)
		}
	case changed:
		m.refresh()
	}
	return true
}

func (m *boardModal) handleActionKey(k uv.Key) bool {
	switch {
	case k.Code >= '1' && k.Code <= '4' && k.Mod&^(uv.ModCapsLock|uv.ModNumLock|uv.ModScrollLock) == 0:
		m.jumpToBucket(int(k.Code - '1'))
		return true
	case isLockFreePlain(k, 'u'):
		m.toggleSelectedSeen()
		return true
	case isLockFreeShiftRune(k, 'u', 'U'):
		m.markAllDoneSeen()
		return true
	case isBoardPinKey(k):
		m.toggleSelectedPin()
		return true
	default:
		return false
	}
}

func isBoardPinKey(k uv.Key) bool {
	mods := k.Mod &^ (uv.ModCapsLock | uv.ModNumLock | uv.ModScrollLock)
	if mods&^uv.ModShift != 0 {
		return false
	}
	if k.Code == '*' || k.Code == uv.KeyKpMultiply || k.Text == "*" {
		return true
	}
	return mods.Contains(uv.ModShift) && (k.ShiftedCode == '*' || (k.ShiftedCode == 0 && k.Text == "" && k.Code == '8'))
}

func (m *boardModal) jumpToBucket(b int) {
	if b < 0 || b >= int(boardBucketCount) {
		return
	}
	m.col = b
	if !m.isAccordionMode() {
		m.syncSelectedFromCol()
		return
	}
	target := boardBucket(b)
	m.expanded[target] = true
	m.selectedAddr = ""
	m.selectedHeader = b
	m.hasSelected = true
	m.syncAccCursorToHeader(target)
}

func (m *boardModal) handleKanbanNavKey(k uv.Key) {
	if next, ok := modalPageNavKey(k, m.row[m.col], len(m.buckets[m.col]), m.colVisible[m.col], true); ok {
		m.row[m.col] = next
		m.syncSelectedFromCol()
		return
	}
	switch {
	case k.Code == uv.KeyLeft || isLockFreePlain(k, 'h'):
		m.col = max(0, m.col-1)
		m.syncSelectedFromCol()
	case k.Code == uv.KeyRight || isLockFreePlain(k, 'l'):
		m.col = min(int(boardBucketCount)-1, m.col+1)
		m.syncSelectedFromCol()
	case k.Code == uv.KeyUp || isLockFreePlain(k, 'k'):
		m.row[m.col] = max(0, m.row[m.col]-1)
		m.syncSelectedFromCol()
	case k.Code == uv.KeyDown || isLockFreePlain(k, 'j'):
		m.row[m.col] = min(max(0, len(m.buckets[m.col])-1), m.row[m.col]+1)
		m.syncSelectedFromCol()
	case isEnterKey(k):
		if card, ok := m.activeCard(); ok {
			m.focusCardAndClose(card.addr)
		}
	}
}

func (m *boardModal) handleMobileNavKey(k uv.Key) {
	acc := m.accordionRows()
	if len(acc) == 0 {
		return
	}
	if next, ok := modalPageNavKey(k, m.accCursor, len(acc), m.accVisible, true); ok {
		m.accCursor = next
		m.syncSelectedFromAcc(acc)
		return
	}
	switch {
	case k.Code == uv.KeyUp || isLockFreePlain(k, 'k'):
		m.accCursor = max(0, m.accCursor-1)
		m.syncSelectedFromAcc(acc)
	case k.Code == uv.KeyDown || isLockFreePlain(k, 'j'):
		m.accCursor = min(len(acc)-1, m.accCursor+1)
		m.syncSelectedFromAcc(acc)
	case k.Code == uv.KeyLeft || isLockFreePlain(k, 'h'):
		m.collapseOrJumpHeader(acc)
	case k.Code == uv.KeyRight || isLockFreePlain(k, 'l'), isEnterKey(k), k.Code == uv.KeySpace:
		m.activateMobileRow(acc, k.Code == uv.KeySpace)
	}
}

func (m *boardModal) collapseOrJumpHeader(acc []boardAccRow) {
	if m.accCursor < 0 || m.accCursor >= len(acc) {
		return
	}
	cur := acc[m.accCursor]
	if cur.isHeader {
		m.expanded[cur.bucket] = false
		m.selectedAddr = ""
		m.selectedHeader = int(cur.bucket)
		m.hasSelected = true
		return
	}
	for i := m.accCursor - 1; i >= 0; i-- {
		if !acc[i].isHeader || acc[i].bucket != cur.bucket {
			continue
		}
		m.accCursor = i
		m.selectedAddr = ""
		m.selectedHeader = int(cur.bucket)
		m.hasSelected = true
		return
	}
}

func (m *boardModal) activateMobileRow(acc []boardAccRow, spaceOnly bool) {
	if m.accCursor < 0 || m.accCursor >= len(acc) {
		return
	}
	cur := acc[m.accCursor]
	if cur.isHeader {
		m.expanded[cur.bucket] = !m.expanded[cur.bucket]
		m.selectedAddr = ""
		m.selectedHeader = int(cur.bucket)
		m.hasSelected = true
		return
	}
	if !spaceOnly && cur.cardIdx < len(m.buckets[cur.bucket]) {
		m.focusCardAndClose(m.buckets[cur.bucket][cur.cardIdx].addr)
	}
}

func (m *boardModal) HandlePaste(ev uv.PasteEvent) bool {
	if !m.filtering {
		return true
	}
	if m.filter.handlePaste(ev.Content) {
		m.refresh()
	}
	return true
}
