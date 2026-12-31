package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
)

func TestKeybindsAddAlternateShortcutAndReplace(t *testing.T) {
	var savedCfg ship.Config
	a, _ := setupHubTestApp(t, nil)
	a.cfg.Keybinds = []ship.Keybind{
		{Key: "prefix+z", Action: "toggle_zoom"},
		{Key: "prefix+v", Action: actSplitRight},
	}
	a.opts.DefaultKeybinds = func() []ship.Keybind {
		return []ship.Keybind{
			{Key: "prefix+z", Action: "toggle_zoom"},
			{Key: "prefix+v", Action: actSplitRight},
		}
	}
	a.opts.ValidActions = func() []string { return []string{"toggle_zoom", actSplitRight} }
	a.opts.OnSaveConfig = func(nc ship.Config) error {
		savedCfg = nc.Clone()
		return nil
	}

	_, _ = a.dispatchAction("open_help", nil)
	h := a.input.modals[0].modal.(*hubModal)
	kb := &h.keybinds
	a.comp.renderFrame()
	if _, foot := kb.statusBar(); !strings.Contains(foot, "a add") {
		t.Fatalf("Keybinds footer missing 'a add': %q", foot)
	}

	// Select toggle_zoom row (index 0) and press 'a' for ADD capture mode.
	zoomIdx := findKeybindRowIdx(kb.rows, "toggle_zoom")
	if zoomIdx < 0 {
		t.Fatal("missing toggle_zoom row")
	}
	kb.cursor = zoomIdx
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	if !kb.capturing || !kb.captureAdd {
		t.Fatalf("pressing 'a' did not enter add capture: capturing=%v captureAdd=%v", kb.capturing, kb.captureAdd)
	}
	a.comp.renderFrame()
	box := h.Bounds(uv.Rect(0, 0, 120, 32))
	banner := drawnRowSlice(a, box.Min.Y+3, box.Min.X+1, box.Max.X-1)
	if !strings.Contains(banner, "Add chord for toggle_zoom") {
		t.Fatalf("add capture banner mismatch: %q", banner)
	}

	// Adding exact same chord already bound to toggle_zoom is rejected cleanly.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'z', Text: "z"})
	if kb.pendingConflict != "" || !a.toast.isError || !strings.Contains(a.toast.text, "Already bound to toggle_zoom") {
		t.Fatalf("duplicate same-action chord not rejected cleanly: conflict=%q toast=%q err=%v",
			kb.pendingConflict, a.toast.text, a.toast.isError)
	}

	// Adding conflicting chord prefix+v prompts conflict replace.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'v', Text: "v"})
	if kb.pendingConflict != actSplitRight {
		t.Fatalf("expected conflict with %s, got %q", actSplitRight, kb.pendingConflict)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEscape})
	if kb.capturing || kb.captureAdd {
		t.Fatalf("Esc did not clear captureAdd: capturing=%v captureAdd=%v", kb.capturing, kb.captureAdd)
	}

	// Add non-conflicting alternate chord prefix+f -> preserves prefix+z!
	assertKeybindsAddAndReplace(t, a, h, &savedCfg)
}

func assertKeybindsAddAndReplace(t *testing.T, a *App, h *hubModal, savedCfg *ship.Config) {
	t.Helper()
	kb := &h.keybinds
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'f', Text: "f"})
	if kb.capturing || kb.captureAdd {
		t.Fatalf("commit did not clear capture/captureAdd: %v/%v", kb.capturing, kb.captureAdd)
	}
	if !hasZoomKeybind(a.cfg.Keybinds, "prefix+z") || !hasZoomKeybind(a.cfg.Keybinds, "prefix+f") {
		t.Fatalf("add did not preserve both shortcuts: %+v", a.cfg.Keybinds)
	}
	if !hasZoomKeybind(savedCfg.Keybinds, "prefix+z") || !hasZoomKeybind(savedCfg.Keybinds, "prefix+f") {
		t.Fatalf("saved config missing both shortcuts: %+v", savedCfg.Keybinds)
	}

	// Enter still replaces ONLY the targeted row (prefix+z -> prefix+g), keeping prefix+f.
	kb.cursor = findKeybindRowWithChord(kb.rows, "toggle_zoom", "prefix+z")
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnter})
	if kb.captureAdd {
		t.Fatal("Enter replace mode left captureAdd=true")
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'g', Text: "g"})
	if hasZoomKeybind(a.cfg.Keybinds, "prefix+z") {
		t.Fatalf("Enter replace kept old chord prefix+z: %+v", a.cfg.Keybinds)
	}
	if !hasZoomKeybind(a.cfg.Keybinds, "prefix+g") || !hasZoomKeybind(a.cfg.Keybinds, "prefix+f") {
		t.Fatalf("Enter replace broke expected chords: %+v", a.cfg.Keybinds)
	}

	// switchTab clears captureAdd.
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'a', Text: "a"})
	h.switchTab(hubTabSearch)
	if kb.captureAdd || kb.capturing {
		t.Fatal("switchTab did not clear captureAdd/capturing")
	}
}

func findKeybindRowIdx(rows []keybindRow, action string) int {
	for i := range rows {
		if rows[i].action == action {
			return i
		}
	}
	return -1
}

func findKeybindRowWithChord(rows []keybindRow, action, chord string) int {
	for i := range rows {
		if rows[i].action == action && rows[i].chord == chord {
			return i
		}
	}
	return -1
}

func hasZoomKeybind(binds []ship.Keybind, chord string) bool {
	for _, b := range binds {
		if b.Key == chord && b.Action == "toggle_zoom" {
			return true
		}
	}
	return false
}

func TestSearchTabResolvedTabNamesAndFallback(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	md, _ := a.session.Doc("")
	doc := md.Doc.Clone()
	doc.Spaces[0].Tabs = []ship.Tab{
		{
			ID:   "tb_empty",
			Name: "1",
			Root: &ship.Node{ID: "n_empty", Type: ship.NodeBlock, Content: &ship.NodeContent{}},
		},
		{
			ID:   "tb_prog",
			Name: "2",
			Root: &ship.Node{ID: "n_prog", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t_bash"}},
		},
		{
			ID:   "tb_custom",
			Name: "custom-tab",
			Root: &ship.Node{ID: "n_custom", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t_dev"}},
		},
	}
	devName := "ship2-dev"
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t_bash", State: "live", Argv: []string{"/bin/bash"}},
		{Address: "t_dev", State: "live", Name: &devName},
	})
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.session.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2}); err != nil {
		t.Fatal(err)
	}

	a.input.openHubModal(hubTabSearch)
	h := a.input.modals[0].modal.(*hubModal)
	titles := searchTabTitles(h.search.items)
	for _, want := range []string{"1", "bash", "custom-tab"} {
		if !titles[want] {
			t.Fatalf("unfiltered Search missing resolved tab %q, got %v", want, titles)
		}
	}

	// Filtering by resolved name finds tab 2.
	typeKeys(a, "bash")
	if !searchTabTitles(h.search.items)["bash"] {
		t.Fatalf("filtered Search by resolved name missing 'bash': %+v", h.search.items)
	}
	// Filtering by numeric index "2" still finds resolved tab "bash".
	a.input.handleKeyPress(uv.KeyPressEvent{Code: 'u', Mod: uv.ModCtrl})
	typeKeys(a, "2")
	if !searchTabTitles(h.search.items)["bash"] {
		t.Fatalf("filtered Search by tab number '2' missing 'bash': %+v", h.search.items)
	}
}

func searchTabTitles(items []hubSearchItem) map[string]bool {
	out := make(map[string]bool)
	for i := range items {
		if items[i].kind == searchKindTab {
			out[items[i].title] = true
		}
	}
	return out
}

func TestScrollableModalsPgUpPgDnHomeEnd(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.comp.width, a.comp.height = 100, 14
	a.comp.scr.Resize(100, 14)
	actions := make([]string, 0, 20)
	for i := range 20 {
		actions = append(actions, fmt.Sprintf("act_%02d", i))
	}
	a.opts.ValidActions = func() []string { return actions }

	// Keybinds: PgDn/PgUp by lastVisible-1, End/Home.
	_, _ = a.dispatchAction("open_help", nil)
	h := a.input.modals[0].modal.(*hubModal)
	assertHubTabsPgNav(t, a, h)
	a.input.popModalNow(modalHubID)

	// Launcher: PgDn/PgUp/End/Home.
	tpls := make([]ship.Template, 0, 15)
	for i := range 15 {
		tpls = append(tpls, ship.Template{Name: fmt.Sprintf("tpl_%02d", i)})
	}
	a.sync.client = &modalOpsMockClient{templates: tpls}
	_, _ = a.dispatchAction("open_launcher", nil)
	waitBG(a)
	lm := a.input.modals[0].modal.(*launcherModal)
	a.comp.renderFrame()
	lPage := max(1, lm.lastVisible-1)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyPgDown})
	if lm.cursor != lPage {
		t.Fatalf("Launcher PgDn cursor=%d, want %d", lm.cursor, lPage)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnd})
	if lm.cursor != len(lm.entries)-1 {
		t.Fatalf("Launcher End cursor=%d, want %d", lm.cursor, len(lm.entries)-1)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyHome})
	if lm.cursor != 0 {
		t.Fatalf("Launcher Home cursor=%d, want 0", lm.cursor)
	}
	a.input.popModalNow(modalLauncherID)

	// Machines: PgDn/PgUp/End/Home keep selectedName in sync.
	ms := make([]ship.Machine, 0, 15)
	for i := range 15 {
		ms = append(ms, ship.Machine{Name: fmt.Sprintf("m%02d", i), Target: fmt.Sprintf("ssh://m%02d", i), State: machineStateConn})
	}
	a.session.ApplyMachines(ms)
	_, _ = a.dispatchAction("open_machines", nil)
	mm := a.input.modals[0].modal.(*machinesModal)
	a.comp.renderFrame()
	mPage := max(1, mm.lastVisible-1)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyPgDown})
	if mm.cursor != mPage || mm.selectedName != mm.rows[mm.cursor].name {
		t.Fatalf("Machines PgDn cursor=%d page=%d sel=%q", mm.cursor, mPage, mm.selectedName)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnd})
	if mm.cursor != len(mm.rows)-1 || mm.selectedName != mm.rows[mm.cursor].name {
		t.Fatalf("Machines End cursor=%d sel=%q", mm.cursor, mm.selectedName)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyHome})
	if mm.cursor != 0 || mm.selectedName != "" {
		t.Fatalf("Machines Home cursor=%d sel=%q", mm.cursor, mm.selectedName)
	}
}

func assertHubTabsPgNav(t *testing.T, a *App, h *hubModal) {
	t.Helper()
	a.comp.renderFrame()
	page := max(1, h.keybinds.lastVisible-1)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyPgDown})
	if h.keybinds.cursor != page {
		t.Fatalf("Keybinds PgDn cursor=%d, want %d", h.keybinds.cursor, page)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyPgUp})
	if h.keybinds.cursor != 0 {
		t.Fatalf("Keybinds PgUp cursor=%d, want 0", h.keybinds.cursor)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnd})
	if h.keybinds.cursor != len(h.keybinds.rows)-1 {
		t.Fatalf("Keybinds End cursor=%d, want %d", h.keybinds.cursor, len(h.keybinds.rows)-1)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyHome})
	if h.keybinds.cursor != 0 {
		t.Fatalf("Keybinds Home cursor=%d, want 0", h.keybinds.cursor)
	}

	// Search: PgDn/PgUp skip headers and never land on header rows.
	h.switchTab(hubTabSearch)
	a.comp.renderFrame()
	sPage := max(1, h.search.lastVisible-1)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyPgDown})
	if h.search.items[h.search.cursor].kind == searchKindHeader || h.search.cursor < sPage {
		t.Fatalf("Search PgDn landed badly: cursor=%d page=%d item=%+v", h.search.cursor, sPage, h.search.items[h.search.cursor])
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnd})
	if h.search.cursor != len(h.search.items)-1 || h.search.items[h.search.cursor].kind == searchKindHeader {
		t.Fatalf("Search End cursor=%d len=%d", h.search.cursor, len(h.search.items))
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyHome})
	if h.search.cursor != 1 || h.search.items[h.search.cursor].kind == searchKindHeader {
		t.Fatalf("Search Home cursor=%d, want 1", h.search.cursor)
	}

	// Settings: PgDn/PgUp/End/Home.
	h.switchTab(hubTabSettings)
	a.comp.renderFrame()
	stPage := max(1, h.settings.lastVisible-1)
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyPgDown})
	if h.settings.cursor != stPage {
		t.Fatalf("Settings PgDn cursor=%d, want %d", h.settings.cursor, stPage)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyEnd})
	if h.settings.cursor != len(h.settings.rows)-1 {
		t.Fatalf("Settings End cursor=%d, want %d", h.settings.cursor, len(h.settings.rows)-1)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyHome})
	if h.settings.cursor != 0 {
		t.Fatalf("Settings Home cursor=%d, want 0", h.settings.cursor)
	}
}

func TestMachinesCleanFooterAndHeaderPills(t *testing.T) {
	a, _ := setupHubTestApp(t, nil)
	a.session.ApplyMachines([]ship.Machine{{Name: "vps", Target: "ssh://vps", State: machineStateConn}})
	_, _ = a.dispatchAction("open_machines", nil)
	mm := a.input.modals[0].modal.(*machinesModal)
	mm.setCursor(1)
	a.comp.renderFrame()
	box := mm.Bounds(uv.Rect(0, 0, 120, 32))
	footer := drawnRowSlice(a, box.Max.Y-2, box.Min.X+1, box.Max.X-1)
	for _, dup := range []string{"a add", "R ren", "d rm"} {
		if strings.Contains(footer, dup) {
			t.Fatalf("Machines footer still duplicates %q: %q", dup, footer)
		}
	}
	if !strings.Contains(footer, "Enter switch · c connect · r refresh · Esc close") {
		t.Fatalf("unexpected Machines footer: %q", footer)
	}
	for _, tc := range []struct {
		label string
		mode  machineModalMode
	}{
		{"[a Add]", machineModeAdd},
		{"[R Rename]", machineModeRename},
		{"[d Remove]", machineModeRemove},
	} {
		mm.cancelSubMode()
		a.comp.renderFrame()
		px := findTextInRow(a, box.Min.Y+1, box.Min.X+1, box.Max.X-1, tc.label)
		if px < 0 {
			t.Fatalf("Machines header missing %s: %q", tc.label, drawnRowSlice(a, box.Min.Y+1, box.Min.X, box.Max.X))
		}
		a.input.handleMouseClick(uv.MouseClickEvent{X: px + 1, Y: box.Min.Y + 1, Button: uv.MouseLeft})
		if mm.mode != tc.mode {
			t.Fatalf("clicking %s opened mode %v, want %v", tc.label, mm.mode, tc.mode)
		}
	}
}

func TestHubHeaderHasNoHorizontalSeparatorDesktopAndMobile(t *testing.T) {
	for _, tc := range []struct {
		name      string
		w, h      int
		wantBlank bool
	}{
		{"desktop", 120, 32, true},
		{"mobile", 60, 20, true},
		{"mobile-short", 60, 6, false},
	} {
		assertHubHeaderSpacing(t, tc.name, tc.w, tc.h, tc.wantBlank)
	}
}

func assertHubHeaderSpacing(t *testing.T, name string, w, h int, wantBlank bool) {
	t.Helper()
	a, _ := setupHubTestApp(t, nil)
	a.comp.width, a.comp.height = w, h
	a.comp.scr.Resize(w, h)
	_, _ = a.dispatchAction("command_palette", nil)
	hm := a.input.modals[0].modal.(*hubModal)
	a.comp.renderFrame()
	full := uv.Rect(0, 0, w, h)
	inner := modalFramedInnerRect(full, hm.Bounds(full))
	rowAfterHeader := drawnRowSlice(a, inner.Min.Y+1, inner.Min.X, inner.Max.X)
	if strings.Contains(rowAfterHeader, "─") {
		t.Fatalf("%s hub header still has ─ separator: %q", name, rowAfterHeader)
	}
	if !wantBlank {
		if !strings.Contains(rowAfterHeader, "Search:") {
			t.Fatalf("%s compact hub body did not start directly under header: %q", name, rowAfterHeader)
		}
		return
	}
	for _, tab := range []struct {
		t    hubTab
		want string
	}{
		{hubTabSearch, "Search:"},
		{hubTabKeybinds, "/ "},
		{hubTabSettings, "/ "},
	} {
		hm.switchTab(tab.t)
		a.comp.renderFrame()
		gap := drawnRowSlice(a, inner.Min.Y+1, inner.Min.X, inner.Max.X)
		if strings.TrimSpace(gap) != "" || strings.Contains(gap, "─") {
			t.Fatalf("%s tab %v gap row not blank: %q", name, tab.t, gap)
		}
		bar := drawnRowSlice(a, inner.Min.Y+2, inner.Min.X, inner.Max.X)
		if !strings.Contains(bar, tab.want) {
			t.Fatalf("%s tab %v body did not start at inner.Min.Y+2: %q", name, tab.t, bar)
		}
	}
}

func TestSearchRightColumnsAndSectionSpacer(t *testing.T) {
	a := seedSearchRightColApp(t)
	_, _ = a.dispatchAction("command_palette", nil)
	h := a.input.modals[0].modal.(*hubModal)
	s := &h.search
	a.comp.renderFrame()

	assertSearchRightCol(t, s.items, "local space", func(it *hubSearchItem) bool { return it.kind == searchKindSpace && it.spaceID == "sp_local" }, "2")
	assertSearchRightCol(t, s.items, "remote space", func(it *hubSearchItem) bool { return it.kind == searchKindSpace && it.spaceID == "sp_rem" }, "vps · 1")
	assertSearchRightCol(t, s.items, "1-pane tab", func(it *hubSearchItem) bool { return it.kind == searchKindTab && it.tabID == "tb1" }, "")
	assertSearchRightCol(t, s.items, "2-pane tab", func(it *hubSearchItem) bool { return it.kind == searchKindTab && it.tabID == "tb2" }, "2")
	assertSearchBlankSpacer(t, a, h)
	typeKeys(a, "one")
	assertSearchRightCol(t, s.items, "filtered tab", func(it *hubSearchItem) bool { return it.kind == searchKindTab && it.tabID == "tb1" }, "work")
}

func seedSearchRightColApp(t *testing.T) *App {
	t.Helper()
	a, _ := setupHubTestApp(t, nil)
	a.session.ApplyMachines([]ship.Machine{{Name: "vps", Target: "ssh://vps", State: machineStateConn}})
	a.session.ApplyInitial(0, []ship.Terminal{
		{Address: "t1", State: "live", Cwd: "/repo", Argv: []string{"bash"}},
		{Address: "t2", State: "live", Cwd: "/repo", Argv: []string{"zsh"}},
	})
	doc := ship.LayoutDoc{Spaces: []ship.Space{{
		ID:   "sp_local",
		Name: "work",
		Tabs: []ship.Tab{
			{ID: "tb1", Name: "one", Root: &ship.Node{ID: "n1", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}}},
			{ID: "tb2", Name: "two", Root: &ship.Node{ID: "n2", Type: ship.NodeRow, Children: []*ship.Node{
				{ID: "n2a", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t1"}},
				{ID: "n2b", Type: ship.NodeBlock, Content: &ship.NodeContent{Terminal: "t2"}},
			}}},
		},
	}}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.session.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 2}); err != nil {
		t.Fatal(err)
	}
	remoteDoc := ship.LayoutDoc{Spaces: []ship.Space{
		{ID: "sp_rem", Name: "cloud", Tabs: []ship.Tab{{ID: "tb_r", Name: "ops"}}},
	}}
	remRaw, err := json.Marshal(remoteDoc)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.session.ForceApplyRemoteDoc("vps", ship.DocSnapshot{Value: remRaw, Version: 1}); err != nil {
		t.Fatal(err)
	}
	a.opts.ValidActions = func() []string { return []string{actCloseTab, actSplitRight} }
	return a
}

func assertSearchRightCol(t *testing.T, items []hubSearchItem, label string, pred func(*hubSearchItem) bool, wantSub string) {
	t.Helper()
	for i := range items {
		if pred(&items[i]) {
			if items[i].subtitle != wantSub {
				t.Fatalf("%s subtitle=%q, want %q", label, items[i].subtitle, wantSub)
			}
			return
		}
	}
	t.Fatalf("missing %s in %+v", label, items)
}

func assertSearchBlankSpacer(t *testing.T, a *App, h *hubModal) {
	t.Helper()
	s := &h.search
	spacerIdx := -1
	for i := 1; i < len(s.items)-1; i++ {
		if s.items[i].kind == searchKindHeader && s.items[i].title == "" {
			spacerIdx = i
			break
		}
	}
	if spacerIdx < 0 || s.items[spacerIdx+1].title != "ACTIONS" {
		t.Fatalf("expected blank spacer before ACTIONS header, items=%+v", s.items)
	}
	if s.pressItem(a, spacerIdx) != nil {
		t.Fatal("blank spacer pressItem must return nil")
	}
	if s.selectableCount() != len(s.items)-3 {
		t.Fatalf("N/M count included blank spacer: sel=%d len=%d", s.selectableCount(), len(s.items))
	}
	box := h.Bounds(uv.Rect(0, 0, 120, 32))
	listTop := modalInnerRect(uv.Rect(0, 0, 120, 32), box).Min.Y + 4
	spacerRow := drawnRowSlice(a, listTop+spacerIdx-s.scroll, box.Min.X+1, box.Max.X-1)
	if strings.TrimSpace(spacerRow) != "" {
		t.Fatalf("blank spacer rendered text: %q", spacerRow)
	}
	s.cursor = spacerIdx - 1
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyDown})
	if s.cursor != spacerIdx+2 {
		t.Fatalf("Down did not skip spacer+ACTIONS: cursor=%d want=%d", s.cursor, spacerIdx+2)
	}
	a.input.handleKeyPress(uv.KeyPressEvent{Code: uv.KeyUp})
	if s.cursor != spacerIdx-1 {
		t.Fatalf("Up did not skip ACTIONS+spacer: cursor=%d want=%d", s.cursor, spacerIdx-1)
	}
	// Wheel down/up from adjacent rows skips spacer+ACTIONS too.
	s.wheelCursor(a, -1)
	if s.cursor != spacerIdx+2 {
		t.Fatalf("wheel down did not skip spacer+ACTIONS: cursor=%d want=%d", s.cursor, spacerIdx+2)
	}
	s.wheelCursor(a, 1)
	if s.cursor != spacerIdx-1 {
		t.Fatalf("wheel up did not skip ACTIONS+spacer: cursor=%d want=%d", s.cursor, spacerIdx-1)
	}
}

func TestModalBottomSpacerAboveStatusBar(t *testing.T) {
	a := seedSearchRightColApp(t)
	actions := make([]string, 0, 24)
	for i := range 24 {
		actions = append(actions, fmt.Sprintf("act_%02d", i))
	}
	a.opts.ValidActions = func() []string { return actions }
	a.comp.width, a.comp.height = 100, 18
	a.comp.scr.Resize(100, 18)

	_, _ = a.dispatchAction("command_palette", nil)
	h := a.input.modals[0].modal.(*hubModal)
	full := uv.Rect(0, 0, 100, 18)
	for _, tab := range []hubTab{hubTabSearch, hubTabKeybinds, hubTabSettings} {
		h.switchTab(tab)
		a.comp.renderFrame()
		inner := modalInnerRect(full, h.Bounds(full))
		gapY := inner.Max.Y - 2
		gap := drawnRowSlice(a, gapY, inner.Min.X, inner.Max.X)
		if strings.TrimSpace(gap) != "" {
			t.Fatalf("hub tab %v bottom spacer row %d not blank (or leaked scrollbar): %q", tab, gapY, gap)
		}
	}
	a.input.popModalNow(modalHubID)

	tpls := make([]ship.Template, 0, 20)
	for i := range 20 {
		tpls = append(tpls, ship.Template{Name: fmt.Sprintf("tpl_%02d", i)})
	}
	a.sync.client = &modalOpsMockClient{templates: tpls}
	_, _ = a.dispatchAction("open_launcher", nil)
	waitBG(a)
	lm := a.input.modals[0].modal.(*launcherModal)
	a.comp.renderFrame()
	lInner := modalInnerRect(full, lm.Bounds(full))
	if gap := drawnRowSlice(a, lInner.Max.Y-2, lInner.Min.X, lInner.Max.X); strings.TrimSpace(gap) != "" {
		t.Fatalf("launcher bottom spacer row not blank: %q", gap)
	}
	a.input.popModalNow(modalLauncherID)

	ms := make([]ship.Machine, 0, 20)
	for i := range 20 {
		ms = append(ms, ship.Machine{Name: fmt.Sprintf("m%02d", i), Target: fmt.Sprintf("ssh://m%02d", i), State: machineStateConn})
	}
	a.session.ApplyMachines(ms)
	_, _ = a.dispatchAction("open_machines", nil)
	mm := a.input.modals[0].modal.(*machinesModal)
	a.comp.renderFrame()
	mInner := modalInnerRect(full, mm.Bounds(full))
	if gap := drawnRowSlice(a, mInner.Max.Y-2, mInner.Min.X, mInner.Max.X); strings.TrimSpace(gap) != "" {
		t.Fatalf("machines bottom spacer row not blank: %q", gap)
	}
	a.input.popModalNow(modalMachinesID)

	// Tiny 40x5 viewport still renders at least 1 row in Search.
	a.comp.width, a.comp.height = 40, 5
	a.comp.scr.Resize(40, 5)
	_, _ = a.dispatchAction("command_palette", nil)
	a.comp.renderFrame()
	if h2 := a.input.modals[0].modal.(*hubModal); h2.search.lastVisible < 1 {
		t.Fatalf("40x5 Search lastVisible=%d, want >= 1", h2.search.lastVisible)
	}
}

func TestHubActiveRowHighlightAlignedToTabsSpan(t *testing.T) {
	a := seedSearchRightColApp(t)
	_, _ = a.dispatchAction("command_palette", nil)
	h := a.input.modals[0].modal.(*hubModal)
	full := uv.Rect(0, 0, 120, 32)
	inner := modalInnerRect(full, h.Bounds(full))
	hlMinX, hlMaxX := hubTabsSpan(inner)
	mp := modalTextStyles(&a.pal, &a.theme)
	for _, tab := range []hubTab{hubTabSearch, hubTabKeybinds, hubTabSettings} {
		h.switchTab(tab)
		a.comp.renderFrame()
		rowY := inner.Min.Y + 4
		if tab == hubTabSearch {
			rowY = inner.Min.Y + 5 // row 0 is SESSIONS header; row 1 is selected
		}
		assertHubRowHLRanges(t, a, tab, rowY, inner, hlMinX, hlMaxX, hubContentMaxX(h, tab, inner.Max.X), &mp)
	}
}

func hubContentMaxX(h *hubModal, tab hubTab, maxX int) int {
	hasBar := (tab == hubTabSearch && len(h.search.items) > h.search.lastVisible) ||
		(tab == hubTabKeybinds && len(h.keybinds.rows) > h.keybinds.lastVisible) ||
		(tab == hubTabSettings && len(h.settings.rows) > h.settings.lastVisible)
	if hasBar {
		return maxX - 1
	}
	return maxX
}

func assertHubRowHLRanges(t *testing.T, a *App, tab hubTab, rowY int, inner uv.Rectangle, hlMinX, hlMaxX, maxRowX int, mp *modalPalette) {
	t.Helper()
	if hlMinX != inner.Min.X+1 || hlMaxX != inner.Max.X-1 {
		t.Fatalf("hubTabsSpan=(%d,%d), want (%d,%d)", hlMinX, hlMaxX, inner.Min.X+1, inner.Max.X-1)
	}
	if c := a.comp.scr.CellAt(inner.Min.X, rowY); c == nil || c.Style.Bg != mp.rowBg {
		t.Fatalf("tab %v left of [Search] got cell=%+v want rowBg=%v", tab, c, mp.rowBg)
	}
	hlEnd := min(hlMaxX, maxRowX)
	for x := hlMinX; x < hlEnd; x++ {
		if c := a.comp.scr.CellAt(x, rowY); c == nil || c.Style.Bg != mp.cursorBg {
			t.Fatalf("tab %v col %d inside tab/Esc span [%d..%d) got cell=%+v want cursorBg=%v", tab, x, hlMinX, hlEnd, c, mp.cursorBg)
		}
	}
	for x := hlEnd; x < maxRowX; x++ {
		if c := a.comp.scr.CellAt(x, rowY); c == nil || c.Style.Bg != mp.rowBg {
			t.Fatalf("tab %v col %d right of [Esc] got cell=%+v want rowBg=%v", tab, x, c, mp.rowBg)
		}
	}
}

func TestSearchPgDnPgUpRowBasedNeverSkipsAcrossSections(t *testing.T) {
	a := seedSearchRightColApp(t)
	addExtraSearchSpaces(t, a, 10)
	actions := make([]string, 0, 20)
	for i := range 20 {
		actions = append(actions, fmt.Sprintf("act_%02d", i))
	}
	a.opts.ValidActions = func() []string { return actions }

	for _, sz := range []struct{ w, h int }{{100, 12}, {120, 32}} {
		a.comp.width, a.comp.height = sz.w, sz.h
		a.comp.scr.Resize(sz.w, sz.h)
		a.input.popModalNow(modalHubID)
		_, _ = a.dispatchAction("command_palette", nil)
		h := a.input.modals[0].modal.(*hubModal)
		s := &h.search
		a.comp.renderFrame()

		seen := make(map[int]bool)
		recordVisible(s, seen)
		stepSearchPage(t, a, s, uv.KeyPgDown, seen)
		if s.cursor != len(s.items)-1 {
			t.Fatalf("%dx%d PgDn did not reach end: cursor=%d len=%d", sz.w, sz.h, s.cursor, len(s.items))
		}
		for i := range s.items {
			if s.items[i].kind != searchKindHeader && !seen[i] {
				t.Fatalf("%dx%d PgDn end-to-end skipped selectable item %d (%+v)", sz.w, sz.h, i, s.items[i])
			}
		}
		stepSearchPage(t, a, s, uv.KeyPgUp, nil)
		if s.cursor != 1 {
			t.Fatalf("%dx%d PgUp did not return to first selectable row: cursor=%d", sz.w, sz.h, s.cursor)
		}
	}
}

func addExtraSearchSpaces(t *testing.T, a *App, n int) {
	t.Helper()
	md, _ := a.session.Doc("")
	doc := md.Doc.Clone()
	for i := range n {
		doc.Spaces = append(doc.Spaces, ship.Space{
			ID:   fmt.Sprintf("sp_extra_%02d", i),
			Name: fmt.Sprintf("extra-%02d", i),
			Tabs: []ship.Tab{{ID: fmt.Sprintf("tb_extra_%02d", i), Name: "tab"}},
		})
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.session.ForceApplyRemoteDoc("", ship.DocSnapshot{Value: raw, Version: 3}); err != nil {
		t.Fatal(err)
	}
}

func recordVisible(s *hubSearchTab, seen map[int]bool) {
	for i := s.scroll; i < min(len(s.items), s.scroll+s.lastVisible); i++ {
		if s.items[i].kind != searchKindHeader {
			seen[i] = true
		}
	}
}

func stepSearchPage(t *testing.T, a *App, s *hubSearchTab, key rune, seen map[int]bool) {
	t.Helper()
	limit := len(s.items) + 2
	for range limit {
		prev := s.cursor
		a.input.handleKeyPress(uv.KeyPressEvent{Code: key})
		a.comp.renderFrame()
		if seen != nil {
			recordVisible(s, seen)
		}
		if s.items[s.cursor].kind == searchKindHeader {
			t.Fatalf("page key %v landed on header/blank row %d: %+v", key, s.cursor, s.items[s.cursor])
		}
		if s.cursor == prev {
			return
		}
	}
}
