package tui

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/jmmaranan/ship"
)

// Clusters whose width differs between grapheme and per-codepoint terminals.
const (
	clusterFamily  = "\U0001F468\u200d\U0001F469\u200d\U0001F467\u200d\U0001F466"
	clusterThumb   = "\U0001F44D\U0001F3FD"
	clusterFlag    = "\U0001F1EF\U0001F1F5"
	clusterWarning = "\u26a0\ufe0f"
	clusterKeycap1 = "1\ufe0f\u20e3"
	clusterKeycap2 = "2\ufe0f\u20e3"
	clusterKeycap3 = "3\ufe0f\u20e3"
)

type wcHostCell struct {
	text  string // "" marks the trailing column of a wide glyph
	style uv.Style
}

// wcwidthHost models a terminal without DEC ?2027, such as Alacritty: every
// codepoint is measured on its own, and zero-width codepoints join the
// previous cell. It interprets the bytes ship really writes, so tests assert
// on what the user sees instead of on escape sequences.
type wcwidthHost struct {
	w, h         int
	cells        [][]wcHostCell
	x, y         int // x == w means a wrap is pending
	noWrap       bool
	pen          uv.Style
	savedX       int
	savedY       int
	savedPen     uv.Style
	last         rune
	unhandled    map[string]bool
	parser       *ansi.Parser
	decoderState byte
}

func newWcwidthHost(w, h int) *wcwidthHost {
	t := &wcwidthHost{w: w, h: h, parser: ansi.NewParser(), unhandled: map[string]bool{}}
	t.cells = make([][]wcHostCell, h)
	for y := range t.cells {
		t.cells[y] = make([]wcHostCell, w)
		t.erase(y, 0, w)
	}
	return t
}

func (t *wcwidthHost) erase(y, from, to int) {
	for x := max(0, from); x < min(t.w, to); x++ {
		t.cells[y][x] = wcHostCell{text: " ", style: uv.Style{Bg: t.pen.Bg}}
	}
}

func (t *wcwidthHost) write(p []byte) {
	for len(p) > 0 {
		seq, width, n, state := ansi.DecodeSequence(p, t.decoderState, t.parser)
		t.decoderState = state
		p = p[n:]
		switch {
		case width > 0 || seq[0] >= 0x80:
			for _, r := range string(seq) {
				t.print(r)
			}
		case bytes.HasPrefix(seq, []byte("\x1b[")):
			t.csi(seq)
		case seq[0] == 0x1b:
			t.esc(seq)
		default:
			t.control(seq[0])
		}
	}
}

func (t *wcwidthHost) print(r rune) {
	w := ansi.WcWidth.StringWidth(string(r))
	if w == 0 {
		x := t.x - 1
		if x > 0 && t.cells[t.y][x].text == "" {
			x--
		}
		if x >= 0 {
			t.cells[t.y][x].text += string(r)
		}
		return
	}
	if t.x+w > t.w {
		switch {
		case !t.noWrap:
			t.x = 0
			t.lineFeed()
		case t.x < t.w:
			t.x = t.w
			return
		default:
			t.x = t.w - w
		}
	}
	for i := range w {
		t.breakWide(t.x + i)
	}
	t.cells[t.y][t.x] = wcHostCell{text: string(r), style: t.pen}
	if w == 2 {
		t.cells[t.y][t.x+1] = wcHostCell{style: t.pen}
	}
	t.x += w
	t.last = r
}

// breakWide blanks the other half of a wide glyph that is about to be cut.
func (t *wcwidthHost) breakWide(x int) {
	row := t.cells[t.y]
	if row[x].text == "" && x > 0 {
		row[x-1].text = " "
	}
	if x+1 < t.w && row[x+1].text == "" {
		row[x+1].text = " "
	}
}

func (t *wcwidthHost) lineFeed() {
	if t.y < t.h-1 {
		t.y++
		return
	}
	first := t.cells[0]
	copy(t.cells, t.cells[1:])
	t.cells[t.h-1] = first
	t.erase(t.h-1, 0, t.w)
}

func (t *wcwidthHost) control(b byte) {
	switch b {
	case '\r':
		t.x = 0
	case '\n':
		t.lineFeed()
	case '\b':
		t.moveTo(min(t.x, t.w-1)-1, t.y)
	case '\t':
		t.moveTo((t.x/8+1)*8, t.y)
	}
}

func (t *wcwidthHost) esc(seq []byte) {
	switch string(seq) {
	case "\x1b7":
		t.savedX, t.savedY, t.savedPen = t.x, t.y, t.pen
	case "\x1b8":
		t.x, t.y, t.pen = t.savedX, t.savedY, t.savedPen
	case "\x1bM":
		t.moveTo(t.x, t.y-1)
	}
}

func (t *wcwidthHost) moveTo(x, y int) {
	t.x, t.y = min(max(x, 0), t.w-1), min(max(y, 0), t.h-1)
}

func (t *wcwidthHost) csi(seq []byte) {
	cmd := ansi.Cmd(t.parser.Command())
	params := t.parser.Params()
	arg := func(i, def int) int {
		v, _, ok := params.Param(i, def)
		if !ok || v == 0 {
			return def
		}
		return v
	}
	if cmd.Prefix() != 0 || cmd.Intermediate() != 0 {
		if cmd.Prefix() == '?' && arg(0, 0) == 7 {
			t.noWrap = cmd.Final() == 'l'
		}
		return
	}
	if cmd.Final() == 'm' {
		uv.ReadStyle(params, &t.pen)
		return
	}
	if !t.csiMove(cmd.Final(), arg) && !t.csiEdit(cmd.Final(), arg) {
		t.unhandled[fmt.Sprintf("%q", seq)] = true
	}
}

func (t *wcwidthHost) csiMove(final byte, arg func(i, def int) int) bool {
	n := arg(0, 1)
	switch final {
	case 'H', 'f':
		t.moveTo(arg(1, 1)-1, n-1)
	case 'A':
		t.moveTo(t.x, t.y-n)
	case 'B':
		t.moveTo(t.x, t.y+n)
	case 'C':
		t.moveTo(t.x+n, t.y)
	case 'D':
		t.moveTo(min(t.x, t.w-1)-n, t.y)
	case 'G', '`':
		t.moveTo(n-1, t.y)
	case 'd':
		t.moveTo(t.x, n-1)
	case 'I':
		t.moveTo((t.x/8+n)*8, t.y)
	default:
		return false
	}
	return true
}

func (t *wcwidthHost) csiEdit(final byte, arg func(i, def int) int) bool {
	switch final {
	case 'X':
		t.erase(t.y, t.x, t.x+arg(0, 1))
	case 'K':
		t.eraseLine(arg(0, 0))
	case 'J':
		t.eraseScreen(arg(0, 0))
	case 'b':
		for range arg(0, 1) {
			t.print(t.last)
		}
	case 't', 'q':
	default:
		return false
	}
	return true
}

func (t *wcwidthHost) eraseLine(mode int) {
	switch mode {
	case 0:
		t.erase(t.y, t.x, t.w)
	case 1:
		t.erase(t.y, 0, t.x+1)
	default:
		t.erase(t.y, 0, t.w)
	}
}

func (t *wcwidthHost) eraseScreen(mode int) {
	from := 0
	if mode == 0 {
		t.erase(t.y, t.x, t.w)
		from = t.y + 1
	}
	for y := from; y < t.h; y++ {
		t.erase(y, 0, t.w)
	}
}

// diff compares the modelled host screen with the screen ship meant to draw.
// Columns inside an emoji cluster may show any part of that cluster, but never
// text that belongs to another column.
func (t *wcwidthHost) diff(scr *uv.TerminalScreen) []string {
	var out []string
	for y := range t.h {
		for x := range t.w {
			if want := scr.CellAt(x, y); want != nil && want.Width > 0 {
				out = append(out, t.diffCell(x, y, want)...)
			}
		}
	}
	for s := range t.unhandled {
		out = append(out, "model does not implement "+s)
	}
	return out
}

func (t *wcwidthHost) diffCell(x, y int, want *uv.Cell) []string {
	got := t.cells[y][x]
	if want.Width == 1 && ansi.WcWidth.StringWidth(want.Content) == 1 {
		if got.text != want.Content {
			return []string{fmt.Sprintf("(%d,%d) shows %q, want %q", x, y, got.text, want.Content)}
		}
		gs, ws := visibleStyle(got.text, got.style), visibleStyle(want.Content, want.Style)
		if !gs.Equal(&ws) {
			return []string{fmt.Sprintf("(%d,%d) %q has style %q, want %q", x, y, got.text, gs.String(), ws.String())}
		}
		return nil
	}
	var out []string
	for i := range want.Width {
		g := strings.TrimSpace(t.cells[y][x+i].text)
		if g != "" && !strings.Contains(want.Content, g) {
			out = append(out, fmt.Sprintf("(%d,%d) shows stray %q inside %q", x+i, y, g, want.Content))
		}
	}
	return out
}

// visibleStyle drops attributes that cannot be seen on a blank cell.
func visibleStyle(text string, st uv.Style) uv.Style {
	if text != " " || st.Attrs&uv.AttrReverse != 0 || st.Underline != 0 {
		return st
	}
	return uv.Style{Bg: st.Bg}
}

type wcHostRig struct {
	app  *App
	out  *bytes.Buffer
	host *wcwidthHost
}

// newWcHostRig renders one full-width pane through the real compositor.
func newWcHostRig(t *testing.T, w, h int) *wcHostRig {
	t.Helper()
	out := &bytes.Buffer{}
	scr := uv.NewTerminalScreen(out, uv.Environ{"TERM=alacritty", "COLORTERM=truecolor", "TTY_FORCE=1"})
	cfg := ship.DefaultConfig()
	cfg.SidebarVisible = false
	cfg.LayoutMode = "desktop"
	a, err := New(Options{Client: &modalOpsMockClient{}, Config: cfg, Backend: &stubBackend{scr: scr}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	initTestBG(t, &a.loop)
	a.comp.width, a.comp.height = w, h
	scr.EnterAltScreen()
	scr.Resize(w, h)
	a.session.ApplyInitial(0, []ship.Terminal{{Address: "t1", State: "live"}})
	a.session.CreateSpaceWithIDs("", "sp1", "work", "/tmp", "tb1", "1", "t1")
	cols, rows := a.desiredPaneSize("t1")
	rt := newPaneRuntime(a, "t1", cols, rows)
	t.Cleanup(rt.close)
	a.runtimes["t1"] = rt
	rt.releaseAttachHold() // otherwise the pane stays blank and every check passes
	a.comp.handleModeReport(&uv.ModeReportEvent{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeNotRecognized})
	return &wcHostRig{app: a, out: out, host: newWcwidthHost(w, h)}
}

func (r *wcHostRig) frame(t *testing.T, paneBytes string) []string {
	t.Helper()
	if _, err := r.app.runtimes["t1"].vt.Write([]byte(paneBytes)); err != nil {
		t.Fatal(err)
	}
	r.out.Reset()
	r.app.comp.renderFrame()
	r.host.write(r.out.Bytes())
	return r.host.diff(r.app.comp.scr)
}

func TestNonGraphemeHostShowsExactScreen(t *testing.T) {
	cases := []struct{ name, pane, see string }{
		{"ascii", "plain text\r\n", "plain text"},
		{"zwj family", clusterFamily + " |END|", "|END|"},
		{"skin tone", clusterThumb + " |END|", "|END|"},
		{"flag", clusterFlag + " |END|", "|END|"},
		{"vs16 then space", clusterWarning + " |END|", "|END|"},
		{"vs16 then text", clusterWarning + "END|", "END|"},
		{"keycaps then text", clusterKeycap1 + clusterKeycap2 + clusterKeycap3 + "|END|", "|END|"},
		{"bold does not leak", clusterThumb + " \x1b[1;31mBOLD\x1b[22;32mthin|", "thin|"},
		{"background does not leak", clusterThumb + " \x1b[41;37mRED\x1b[49;32mplain|", "plain|"},
		{"reverse and underline do not leak", clusterThumb + " \x1b[7;4mREV\x1b[27;24;36mplain|", "plain|"},
		{"cluster at the right edge", "\x1b[1;75H" + clusterFamily, clusterFamily},
		{"cluster in the last columns", "\x1b[1;77H" + clusterFamily + "\r\nnext row", "next row"},
		{"last row", "\x1b[99;1H" + clusterFamily + " " + clusterThumb + " bottom", "bottom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newWcHostRig(t, 80, 20)
			d := r.frame(t, tc.pane)
			if drawn := dumpScreen(r.app.comp.scr); !strings.Contains(drawn, tc.see) {
				t.Fatalf("pane text %q was not drawn:\n%s", tc.see, drawn)
			}
			if len(d) > 0 {
				t.Fatalf("host screen differs in %d places:\n%s", len(d), strings.Join(d[:min(4, len(d))], "\n"))
			}
		})
	}
}

// TestNonGraphemeHostRandomEdits also covers modals and toasts drawn over
// emoji, scrolled rows, and scripts whose clusters the two width models
// measure differently. Each seed is reproducible.
func TestNonGraphemeHostRandomEdits(t *testing.T) {
	words := []string{
		"abc", " ", clusterFamily, clusterThumb, clusterFlag, clusterWarning, clusterKeycap1,
		"\u6f22\u5b57", "\U0001F600", "\u00e9", "\u0915\u094d\u0937\u093f", "\u1112\u1161\u11ab", "\U0001F1EF",
		"\x1b[1m", "\x1b[31m", "\x1b[42m", "\x1b[7m", "\x1b[m", "\r\n", "\x1b[K", "\x1b[2K", "\x1b[L", "\x1b[M",
	}
	for seed := range uint64(20) {
		rng := rand.New(rand.NewPCG(seed, 19)) //nolint:gosec // G404: reproducible test input
		r := newWcHostRig(t, 60, 16)
		for step := range 25 {
			var b strings.Builder
			fmt.Fprintf(&b, "\x1b[%d;%dH", 1+rng.IntN(12), 1+rng.IntN(58))
			for range 1 + rng.IntN(8) {
				b.WriteString(words[rng.IntN(len(words))])
			}
			r.toggleOverlay(rng.IntN(9))
			if d := r.frame(t, b.String()); len(d) > 0 {
				t.Fatalf("seed %d step %d after %q: %d differences:\n%s", seed, step, b.String(), len(d), strings.Join(d[:min(4, len(d))], "\n"))
			}
		}
	}
}

func (r *wcHostRig) toggleOverlay(n int) {
	switch n {
	case 0:
		r.app.input.pushModalNow(&launcherModal{app: r.app, input: modalLineInput{maxRunes: maxModalQueryRunes}})
	case 1:
		r.app.input.popModalNow(modalLauncherID)
	case 2:
		r.app.toast.visible, r.app.toast.text = true, "note "+clusterThumb+" text"
	case 3:
		r.app.toast.visible = false
	}
}

// BenchmarkNonGraphemeIdleFrame measures the per-frame scan on a large screen
// that holds no emoji at all.
func BenchmarkNonGraphemeIdleFrame(b *testing.B) {
	for _, m := range []struct {
		name string
		v    ansi.ModeSetting
	}{{"grapheme", ansi.ModeSet}, {"wcwidth", ansi.ModeNotRecognized}} {
		b.Run(m.name, func(b *testing.B) {
			scr := uv.NewTerminalScreen(&bytes.Buffer{}, uv.Environ{"TERM=alacritty", "COLORTERM=truecolor", "TTY_FORCE=1"})
			scr.Resize(220, 60)
			row := "\x1b[1;38;2;200;100;50;48;2;20;20;30m" + strings.Repeat("x", 220) + "\n"
			uv.NewStyledString(strings.Repeat(row, 60)).Draw(scr, uv.Rect(0, 0, 220, 60))
			oc := outerCaps{graphemeReported: true, graphemeVal: m.v}
			b.ReportAllocs()
			for b.Loop() {
				oc.buildNonGraphemeReanchor(scr, 220, 60, false)
			}
		})
	}
}
