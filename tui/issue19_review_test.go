package tui

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
)

func seedIssue19DiffApp(t *testing.T) (*App, string, *stubInputStream) {
	t.Helper()
	a, dir, st := seedViewerApp(t, 140, 30)
	d := &a.panels.drawer
	d.repoRoot = dir
	d.diff.open = true
	d.diff.repoRoot, d.diff.relPath, d.diff.displayPath = dir, "main.go", "main.go"
	lines := make([]preview.DiffLine, 60)
	for i := range lines {
		lines[i] = preview.DiffLine{Kind: preview.DiffContext, NewLine: i + 1, Raw: fmt.Sprintf("line %d", i+1)}
	}
	d.diff.content = &preview.DiffContent{RepoRoot: dir, RelPath: "main.go", Lines: lines}
	_, _ = a.activeRuntime().vt.Write([]byte("\x1b[?2004h"))
	return a, dir, st
}

// Custom and Omarchy themes can use any color, so the mode pill must keep its
// contrast floor on every background, including mid-tones where neither
// #11111b nor #ffffff reaches 4.5:1. The built-in palettes are covered by
// TestIssue19StatusBarModePillsAndToastContrast.
func TestIssue19ReviewModePillContrastOnAnyBackground(t *testing.T) {
	channel := []uint8{0, 15, 30, 45, 60, 75, 90, 105, 120, 135, 150, 165, 180, 195, 210, 225, 240, 255}
	for _, r := range channel {
		for _, g := range channel {
			for _, b := range channel {
				bg := color.RGBA{R: r, G: g, B: b, A: 0xff}
				if c := contrastRatio(modePillFg(bg), bg); c < 4.5 {
					t.Fatalf("modePillFg on %v = %.2f, want >= 4.5", bg, c)
				}
			}
		}
	}
}

// Sending review comments counts as looking at the pane; a refused send does not.
func TestIssue19ReviewCommentSendAdvancesSeenOnlyWhenDelivered(t *testing.T) {
	a, dir, st := seedIssue19DiffApp(t)
	a.sync.client = &modalOpsMockClient{}
	a.session.ApplyInitial(1, []ship.Terminal{{Address: "t1", State: "live", Cwd: dir, Turn: 5}})
	d := &a.panels.drawer
	store := d.diff.commentStore()
	store.setRepo(dir)
	store.composer = diffCommentComposer{active: true, repoRoot: dir, repoPath: "main.go", displayPath: "main.go", newStart: 1, body: "check this"}
	store.saveFromComposer()

	stream := a.activeRuntime().getStream()
	a.activeRuntime().detachStream()
	d.sendAllReviewComments()
	if got := a.sync.seenSentTurn["t1"]; got != 0 || store.total() != 1 {
		t.Fatalf("refused send: seen turn=%d comments=%d, want 0 and 1", got, store.total())
	}

	a.activeRuntime().setStream(stream)
	d.sendAllReviewComments()
	if !strings.Contains(st.inputString(), "check this") {
		t.Fatalf("comments were not delivered: %q", st.inputString())
	}
	if got := a.sync.seenSentTurn["t1"]; got != 5 {
		t.Fatalf("delivered send: seen turn=%d, want 5", got)
	}
}

func TestIssue19ReviewDiffWheelThroughRenderedHitMap(t *testing.T) {
	a, _, _ := seedIssue19DiffApp(t)
	d := &a.panels.drawer.diff
	a.comp.renderFrame()
	if d.lastRect.Empty() {
		t.Fatal("diff viewer was not rendered")
	}
	x, y := d.lastRect.Min.X+d.lastRect.Dx()/2, d.lastRect.Min.Y+3
	a.input.hitmap.dispatchWheel(x, y, -1)
	if d.scroll != 1 {
		t.Fatalf("one wheel-down step scrolled to %d, want 1", d.scroll)
	}
	a.input.hitmap.dispatchWheel(x, y, 1)
	a.input.hitmap.dispatchWheel(x, y, 1)
	if d.scroll != 0 {
		t.Fatalf("wheel-up past the top left scroll at %d, want 0", d.scroll)
	}
	for range 200 {
		a.input.hitmap.dispatchWheel(x, y, -3)
	}
	if want := 60 - d.lastVisible; d.scroll != want {
		t.Fatalf("wheel-down past the end left scroll at %d, want %d", d.scroll, want)
	}
}

// A line reference must never be reported as sent when nothing could be
// delivered. DIFF VIEWER, FILE VIEWER, and FILES share this contract.
func TestIssue19ReviewLineRefNeverClaimsUndeliveredSend(t *testing.T) {
	senders := []struct {
		name string
		send func(a *App, dir string)
	}{
		{"diff viewer", func(a *App, _ string) { a.panels.drawer.diff.sendLineRef() }},
		{"file viewer", func(a *App, dir string) {
			v := &a.panels.drawer.viewer
			v.open, v.cwd, v.relPath = true, dir, "main.go"
			v.sendReference()
		}},
		{"files list", func(a *App, _ string) { a.panels.drawer.viewer.sendFileRefFromList("main.go") }},
	}
	breakages := []struct {
		name string
		do   func(a *App, dir string)
	}{
		{"no stream", func(a *App, _ string) { a.activeRuntime().detachStream() }},
		{"finished pane", func(a *App, dir string) {
			a.session.ApplyInitial(1, []ship.Terminal{{Address: "t1", State: "finished", Cwd: dir}})
		}},
	}
	for _, s := range senders {
		for _, b := range breakages {
			t.Run(s.name+"/"+b.name, func(t *testing.T) {
				a, dir, st := seedIssue19DiffApp(t)
				b.do(a, dir)
				s.send(a, dir)
				if got := st.inputString(); got != "" {
					t.Fatalf("sent %q to an unavailable pane", got)
				}
				if strings.HasPrefix(a.toast.text, "Sent ") {
					t.Fatalf("toast %q claims delivery, but nothing was sent", a.toast.text)
				}
			})
		}
	}
}

func TestIssue19ReviewLockBitsFromDecodedTerminalBytes(t *testing.T) {
	var dec uv.EventDecoder
	cases := []struct {
		seq, first string
		rejectAny  string
	}{
		{"\x1b[120;65;88u", "x", "shift+x"},          // CapsLock+x
		{"\x1b[120;193;88u", "x", "shift+x"},         // CapsLock+NumLock+x
		{"\x1b[120:88;66;120u", "shift+x", ""},       // CapsLock+Shift+x
		{"\x1b[120:88;2;88u", "shift+x", ""},         // Shift+x
		{"\x1b[98;69u", "ctrl+b", "ctrl+shift+b"},    // CapsLock+Ctrl+b
		{"\x1b[98:66;69u", "ctrl+b", "ctrl+shift+b"}, // same, with alternate key
	}
	for _, tc := range cases {
		_, ev := dec.Decode([]byte(tc.seq))
		kp, ok := ev.(uv.KeyPressEvent)
		if !ok {
			t.Fatalf("%q decoded to %T, want KeyPressEvent", tc.seq, ev)
		}
		cands := keyEventCandidates(kp)
		if len(cands) == 0 || cands[0] != tc.first {
			t.Errorf("%q candidates = %v, want first %q", tc.seq, cands, tc.first)
		}
		for _, c := range cands {
			if tc.rejectAny != "" && c == tc.rejectAny {
				t.Errorf("%q candidates = %v, must not include %q", tc.seq, cands, tc.rejectAny)
			}
		}
	}
}

func TestIssue19ReviewHubPlainQRespectsCapture(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	q := uv.KeyPressEvent{Code: 'q', Text: "q"}

	h := &hubModal{app: a}
	h.keybinds.init(a)
	h.settings.init(a)

	h.tab = hubTabKeybinds
	h.keybinds.beginCapture(&h.keybinds.rows[0])
	if _, closed := h.HandleKey(q); closed {
		t.Fatal("q closed the modal while a keybind was being captured")
	}
	h.keybinds.capturing = false
	if _, closed := h.HandleKey(uv.KeyPressEvent{Code: 'q', Text: "Q", Mod: uv.ModShift}); closed {
		t.Fatal("Shift+Q closed the Keybinds tab")
	}
	if _, closed := h.HandleKey(q); !closed {
		t.Fatal("q did not close the idle Keybinds tab")
	}

	h.tab = hubTabSettings
	h.settings.capturingPrefix = true
	if _, closed := h.HandleKey(q); closed {
		t.Fatal("q closed the modal while the prefix key was being captured")
	}
	h.settings.capturingPrefix = false
	if _, closed := h.HandleKey(q); !closed {
		t.Fatal("q did not close the idle Settings tab")
	}
}

func TestIssue19ReviewHintClippingKeepsWholeSegments(t *testing.T) {
	const hints = "↑/↓ move · Enter spawn · Ctrl+R refresh · Esc close"
	parts := strings.Split(hints, hintSepDot)
	for w := range ansi.StringWidth(hints) + 2 {
		got := clipHintsOnDotBoundary(hints, w)
		if gw := ansi.StringWidth(got); gw > w {
			t.Fatalf("width %d: %q is %d cells wide", w, got, gw)
		}
		if w < ansi.StringWidth(parts[0]) {
			continue
		}
		whole := false
		for n := 1; n <= len(parts); n++ {
			whole = whole || got == strings.Join(parts[:n], hintSepDot)
		}
		if !whole {
			t.Fatalf("width %d: %q is not a run of whole hints", w, got)
		}
	}
}

// Removing a machine is destructive, so phone-width screens must still show how
// to back out.
func TestIssue19ReviewRemoveConfirmShowsCancelOnPhones(t *testing.T) {
	for _, w := range []int{40, 44, 48, 60, 100} {
		a := newTestAppInternal(t, ship.DefaultConfig())
		a.sync.client = &modalOpsMockClient{}
		a.comp.width, a.comp.height = w, 20
		m := &machinesModal{app: a, hasSelected: true, targetName: "production-vps", rows: []machineRow{{name: "production-vps", state: "online"}}, mode: machineModeRemove}
		scr := uv.NewScreenBuffer(w, 20)
		m.Draw(scr, uv.Rect(0, 0, w, 20), &HitMap{})
		if txt := dumpBuf(&scr); !strings.Contains(txt, "cancel") {
			t.Errorf("width %d: remove confirmation shows no cancel hint:\n%s", w, txt)
		}
	}
}

func TestIssue19ReviewLauncherShowsEntriesAtEveryHeight(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.sync.client = &modalOpsMockClient{}
	for h := 4; h <= 24; h++ {
		a.comp.width, a.comp.height = 60, h
		m := &launcherModal{app: a, input: modalLineInput{maxRunes: maxModalQueryRunes}, templates: []ship.Template{{Name: "devshell"}}}
		m.rebuildEntries()
		scr := uv.NewScreenBuffer(60, h)
		m.Draw(scr, uv.Rect(0, 0, 60, h), &HitMap{})
		txt := dumpBuf(&scr)
		for _, want := range []string{"Launch Template", "Filter:", "Default shell", "Enter spawn"} {
			if !strings.Contains(txt, want) {
				t.Fatalf("height %d: missing %q:\n%s", h, want, txt)
			}
		}
		if h >= 7 && !strings.Contains(txt, "devshell") {
			t.Fatalf("height %d: second entry missing:\n%s", h, txt)
		}
	}
}

// An error that contains " · " must not lose its tail without a visible mark:
// "Error: dial tcp" alone reads like the complete message.
func TestIssue19ReviewErrorFooterMarksTruncation(t *testing.T) {
	a := newTestAppInternal(t, ship.DefaultConfig())
	a.sync.client = &modalOpsMockClient{}
	m := &launcherModal{app: a, input: modalLineInput{maxRunes: maxModalQueryRunes}, errText: "dial tcp · connection refused by remote host after several attempts · see log"}
	scr := uv.NewScreenBuffer(60, 14)
	m.Draw(scr, uv.Rect(0, 0, 60, 14), &HitMap{})
	for line := range strings.SplitSeq(dumpBuf(&scr), "\n") {
		if strings.Contains(line, "Error:") {
			if !strings.Contains(line, "…") {
				t.Fatalf("error footer was cut with no ellipsis: %q", strings.TrimSpace(line))
			}
			return
		}
	}
	t.Fatal("launcher did not render its error footer")
}
