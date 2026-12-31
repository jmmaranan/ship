package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

func TestIssue19DiffWheelAndSendLineRefGuards(t *testing.T) {
	a, _, st := seedViewerApp(t, 120, 30)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live", Cwd: "/repo"}})
	d := &a.panels.drawer
	d.cwd, d.repoRoot, d.loaded = "/repo", "/repo", true
	d.diff.open = true
	d.diff.repoRoot = "/repo"
	d.diff.relPath = "main.go"
	d.diff.displayPath = "main.go"
	d.diff.lastVisible = 10
	lines := make([]preview.DiffLine, 40)
	for i := range lines {
		lines[i] = preview.DiffLine{Kind: preview.DiffContext, NewLine: i + 1, Raw: "line"}
	}
	d.diff.content = &preview.DiffContent{RepoRoot: "/repo", RelPath: "main.go", Lines: lines}

	// Wheel up (delta > 0) decreases scroll; wheel down (delta < 0) increases scroll.
	hits := &HitMap{}
	body := uv.Rect(0, 0, 60, 10)
	d.diff.scroll = 10
	d.diff.registerDiffBodyMouse(body, 40, hits)
	hits.dispatchWheel(10, 2, 3)
	if d.diff.scroll >= 10 {
		t.Fatalf("wheel up (delta=+3) must decrease diff scroll, got %d", d.diff.scroll)
	}
	afterUp := d.diff.scroll
	hits.dispatchWheel(10, 2, -3)
	if d.diff.scroll <= afterUp {
		t.Fatalf("wheel down (delta=-3) must increase diff scroll: %d -> %d", afterUp, d.diff.scroll)
	}

	// sendLineRef refuses when ?2004h is disabled (no raw bytes sent).
	rt := a.activeRuntime()
	_, _ = rt.vt.Write([]byte("\x1b[?2004l"))
	before := len(st.inputString())
	d.diff.sendLineRef()
	if len(st.inputString()) != before {
		t.Fatalf("sendLineRef must refuse when bracketed paste is disabled, sent %q", st.inputString()[before:])
	}

	// sendLineRef wraps in bracketed paste when ?2004h is enabled.
	_, _ = rt.vt.Write([]byte("\x1b[?2004h"))
	d.diff.sendLineRef()
	got := st.inputString()[before:]
	if !strings.HasPrefix(got, "\x1b[200~@main.go") || !strings.HasSuffix(got, "\x1b[201~") {
		t.Fatalf("sendLineRef must wrap in bracketed paste, got %q", got)
	}

	// sendLineRef refuses when workspace is stale/remote.
	before = len(st.inputString())
	d.remote = true
	d.diff.sendLineRef()
	if len(st.inputString()) != before {
		t.Fatalf("sendLineRef must refuse on remote workspace, sent %q", st.inputString()[before:])
	}
	d.remote = false
	d.loading = true
	d.diff.sendLineRef()
	if len(st.inputString()) != before {
		t.Fatalf("sendLineRef must refuse while reloading, sent %q", st.inputString()[before:])
	}
}

func TestIssue19StatusBarModePillsAndToastContrast(t *testing.T) {
	palettes := []ship.Palette{
		{Name: "catppuccin", Bg: rgbC(0x1e1e2e), Surface: rgbC(0x181825), SurfaceHi: rgbC(0x313244), Border: rgbC(0x45475a), Focus: rgbC(0xfab387), Accent: rgbC(0x89b4fa), AccentFg: rgbC(0xffffff), Text: rgbC(0xcdd6f4), Subtext: rgbC(0xbac2de), Muted: rgbC(0x6c7086), Green: rgbC(0xa6e3a1), Yellow: rgbC(0xf9e2af), Red: rgbC(0xf38ba8), Blue: rgbC(0x89b4fa)},
		{Name: "catppuccin_latte", Bg: rgbC(0xeff1f5), Surface: rgbC(0xe6e9ef), SurfaceHi: rgbC(0xdce0e8), Border: rgbC(0xbcc0cc), Focus: rgbC(0xfe640b), Accent: rgbC(0x1e66f5), AccentFg: rgbC(0xffffff), Text: rgbC(0x4c4f69), Subtext: rgbC(0x5c5f77), Muted: rgbC(0x8c8fa1), Green: rgbC(0x40a02b), Yellow: rgbC(0xdf8e1d), Red: rgbC(0xd20f39), Blue: rgbC(0x1e66f5)},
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
		assertStatusAndToastContrast(t, &pal)
	}
}

func assertStatusAndToastContrast(t *testing.T, pal *ship.Palette) {
	t.Helper()
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.pal = normalizePalette(pal)
	a.theme = deriveTheme(&a.pal)
	a.comp.width, a.comp.height = 120, 30
	scr := uv.NewScreenBuffer(120, 30)
	bar := uv.Rect(0, 29, 120, 1)

	modes := []struct {
		name string
		set  func()
	}{
		{"prefix", func() { a.input.prefixArmed = true }},
		{"resize", func() { a.input.resizeMode = true }},
		{"scroll", func() { a.input.scrollMode = true }},
		{"spaces", func() { a.panels.focus = panelSpaces }},
		{"herd", func() { a.panels.focus = panelHerd }},
		{"files", func() { a.panels.focus = panelFiles }},
		{"changes", func() { a.panels.focus = panelChanges }},
	}
	for _, m := range modes {
		a.input.prefixArmed, a.input.resizeMode, a.input.scrollMode = false, false, false
		a.panels.focus = panelNone
		m.set()
		a.comp.drawStatusBar(scr, bar, &HitMap{})
		cell := scr.CellAt(2, 29)
		if cell == nil || cell.Style.Fg == nil || cell.Style.Bg == nil {
			t.Fatalf("%s/%s: missing status pill cell", pal.Name, m.name)
		}
		if r := contrastRatio(cell.Style.Fg, cell.Style.Bg); r < 4.5 {
			t.Fatalf("%s/%s: mode pill contrast %.2f < 4.5 (fg=%v bg=%v)", pal.Name, m.name, r, cell.Style.Fg, cell.Style.Bg)
		}
	}

	for _, isErr := range []bool{false, true} {
		a.toast = toastState{visible: true, text: "Hello toast", isError: isErr}
		rect := a.comp.drawToast(scr, uv.Rect(0, 0, 120, 30), bar, &HitMap{})
		barCell := scr.CellAt(rect.Min.X, rect.Min.Y)
		txtCell := scr.CellAt(rect.Min.X+2, rect.Min.Y)
		if r := contrastRatio(txtCell.Style.Fg, txtCell.Style.Bg); r < 4.5 {
			t.Fatalf("%s/toast(err=%v): text contrast %.2f < 4.5", pal.Name, isErr, r)
		}
		if r := contrastRatio(barCell.Style.Fg, barCell.Style.Bg); r < 3.0 {
			t.Fatalf("%s/toast(err=%v): accent bar contrast %.2f < 3.0", pal.Name, isErr, r)
		}
	}
}

func TestIssue19KeyLockBitsAndPlainQ(t *testing.T) {
	// CapsLock + x must match "x", NOT "shift+x".
	cands := keyEventCandidates(uv.KeyPressEvent{Code: 'x', Text: "X", Mod: uv.ModCapsLock})
	if len(cands) == 0 || cands[0] != "x" {
		t.Fatalf("CapsLock+x candidates=%v, want [x ...]", cands)
	}
	for _, c := range cands {
		if c == "shift+x" {
			t.Fatalf("CapsLock+x must not infer shift+x: %v", cands)
		}
	}

	// isSlashTriggerKey accepts lock bits and rejects Ctrl/Alt/Shift+'?'.
	for _, mod := range []uv.KeyMod{uv.ModNumLock, uv.ModCapsLock, uv.ModScrollLock} {
		if !isSlashTriggerKey(uv.Key{Code: '/', Text: "/", Mod: mod}) {
			t.Fatalf("isSlashTriggerKey rejected '/' with lock mod %v", mod)
		}
	}
	if isSlashTriggerKey(uv.Key{Code: '?', Text: "?", Mod: uv.ModShift | uv.ModNumLock}) {
		t.Fatal("isSlashTriggerKey must reject '?'")
	}

	// Plain q closes Keybinds and Settings tabs when idle, NOT while filtering/capturing/confirming.
	a := newTestAppInternal(t, ship.DefaultConfig())
	kb := &hubKeybindsTab{}
	kb.init(a)
	if _, closeModal := kb.handleKey(a, uv.KeyPressEvent{Code: 'q', Mod: uv.ModNumLock}); !closeModal {
		t.Fatal("plain q (with NumLock) should close Keybinds tab when idle")
	}
	kb.confirmResetAll = true
	if _, closeModal := kb.handleKey(a, uv.KeyPressEvent{Code: 'q'}); closeModal {
		t.Fatal("plain q must not close Keybinds tab during reset-all confirm")
	}
	kb.confirmResetAll = false
	kb.filtering = true
	if _, closeModal := kb.handleKey(a, uv.KeyPressEvent{Code: 'q'}); closeModal {
		t.Fatal("plain q must not close Keybinds tab while filtering")
	}

	st := &hubSettingsTab{}
	st.init(a)
	if _, closeModal := st.handleKey(a, uv.KeyPressEvent{Code: 'q', Mod: uv.ModCapsLock}); !closeModal {
		t.Fatal("plain q (with CapsLock) should close Settings tab when idle")
	}
	st.filtering = true
	if _, closeModal := st.handleKey(a, uv.KeyPressEvent{Code: 'q'}); closeModal {
		t.Fatal("plain q must not close Settings tab while filtering")
	}
}

func TestIssue19ModalHintsConfirmAndLauncher60x6(t *testing.T) {
	// Whole-hint clipping drops complete " · " segments instead of cutting mid-word.
	got := clipHintsOnDotBoundary("Enter save · Ctrl+U clear · Esc cancel", 20)
	if got != "Enter save" {
		t.Fatalf("clipHintsOnDotBoundary = %q, want %q", got, "Enter save")
	}
	// First segment alone wider than budget falls back to truncateText.
	if first := clipHintsOnDotBoundary("VeryLongFirstSegment · Esc", 8); !strings.Contains(first, "…") {
		t.Fatalf("expected truncated first segment, got %q", first)
	}

	// machinesModal shows CONFIRM badge during Remove confirmation.
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.sync.client = &modalOpsMockClient{}
	mm := &machinesModal{app: a, hasSelected: true, rows: []machineRow{{name: "vps", state: "online"}}, mode: machineModeRemove}
	scr := uv.NewScreenBuffer(80, 24)
	mm.Draw(scr, uv.Rect(0, 0, 80, 24), &HitMap{})
	if txt := dumpBuf(&scr); !strings.Contains(txt, "CONFIRM") {
		t.Fatalf("machinesModal Remove mode missing CONFIRM badge:\n%s", txt)
	}

	// launcherModal renders entries cleanly at 60x6.
	lm := &launcherModal{app: a, input: modalLineInput{maxRunes: maxModalQueryRunes}, templates: []ship.Template{{Name: "devshell"}}}
	lm.rebuildEntries()
	tiny := uv.NewScreenBuffer(60, 6)
	lm.Draw(tiny, uv.Rect(0, 0, 60, 6), &HitMap{})
	if txt := dumpBuf(&tiny); !strings.Contains(txt, "devshell") && !strings.Contains(txt, "Default") {
		t.Fatalf("launcherModal rendered no entry rows at 60x6:\n%s", txt)
	}
}
