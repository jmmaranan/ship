package preview_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jmmaranan/ship/preview"
)

func mustWrite(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConfinedPathAndReadSecurity(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	mustWrite(t, filepath.Join(outside, "secret.txt"), []byte("nope"))
	mustWrite(t, filepath.Join(dir, "ok.txt"), []byte("hello\r\nworld\n"))
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "ok.txt"), filepath.Join(dir, "inside_link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "missing.txt"), filepath.Join(dir, "dangling.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "sub"), filepath.Join(dir, "dir_link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "sub", "a.go"), []byte("package main\nfunc main() {}\n"))
	mustWrite(t, filepath.Join(dir, "bin.dat"), []byte{0x7f, 'E', 'L', 'F', 0x00, 0x01})

	for _, bad := range []string{"", "../secret.txt", "/etc/passwd", "a\x00b", "escape.txt", "inside_link.txt", "dangling.txt", "dir_link", "dir_link/a.go", "pipe.fifo"} {
		if c := preview.ReadWorkspaceFile(dir, bad, 400, 300); c.Err == "" {
			t.Fatalf("expected error for %q, got ok content: %+v", bad, c)
		}
		if _, _, err := preview.ConfinedPath(dir, bad, true); err == nil {
			t.Fatalf("ConfinedPath(%q, true) expected error", bad)
		}
	}
	if _, _, err := preview.ConfinedPath(dir, "sub", false); err == nil {
		t.Fatal("ConfinedPath(dir, allowDir=false) expected error")
	}
	if _, _, err := preview.ConfinedPath(dir, "sub", true); err != nil {
		t.Fatalf("ConfinedPath(dir, allowDir=true) unexpected error: %v", err)
	}
	for _, ctrl := range []string{"a\nb.txt", "a\rb.txt", "a\x7fb.txt", "a\u0085b.txt", "a\x1bb.txt"} {
		if err := preview.ValidateRefPath(ctrl); err == nil {
			t.Fatalf("ValidateRefPath(%q) expected error", ctrl)
		}
	}
	if err := preview.ValidateRefPath("dir/file-name_1.go"); err != nil {
		t.Fatalf("ValidateRefPath valid path failed: %v", err)
	}
	assertValidWorkspaceReads(t, dir)
}

func assertValidWorkspaceReads(t *testing.T, dir string) {
	t.Helper()
	if ok := preview.ReadWorkspaceFile(dir, "ok.txt", 400, 300); ok.Err != "" || ok.Kind != preview.KindText || ok.Lines != 2 {
		t.Fatalf("unexpected ok.txt content: %+v", ok)
	}
	if d := preview.ReadWorkspaceFile(dir, "sub", 400, 300); d.Err != "" || d.Kind != preview.KindDir || !strings.Contains(d.Summary, "1 files") {
		t.Fatalf("unexpected dir summary: %+v", d)
	}
	if b := preview.ReadWorkspaceFile(dir, "bin.dat", 400, 300); b.Err != "" || b.Kind != preview.KindBinary || !b.Binary {
		t.Fatalf("unexpected binary summary: %+v", b)
	}
}

func TestMarkdownHTMLAndHighlightRendering(t *testing.T) {
	md := "# Title\n\n## Sub\n\n- [x] done\n- [ ] todo\n\n~~old~~ and **bold** and `code` and [link](https://example.com)\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\n```go\npackage p\nfunc f() int { return 42 }\n```\n"
	lines := preview.RenderMarkdown([]byte(md))
	joined := flattenStyled(lines)
	if strings.Contains(joined, "# Title") || strings.Contains(joined, "## Sub") || strings.Contains(joined, "```") || strings.Contains(joined, "**bold**") {
		t.Fatalf("glamour markdown leaked raw syntax:\n%s", joined)
	}
	if strings.ContainsRune(joined, '\x1b') {
		t.Fatalf("glamour markdown leaked raw ANSI escapes:\n%q", joined)
	}
	for _, want := range []string{"Title", "Sub", "done", "todo", "bold", "code", "https://example.com", "A", "B", "1", "2", "func", "f()"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("markdown missing %q in:\n%s", want, joined)
		}
	}
	if !hasStyledSpan(lines) {
		t.Fatalf("expected styled Fg/Bold spans from glamour renderer")
	}
}

func TestHTMLAndHighlightRendering(t *testing.T) {
	doc := "<html><head><title>Demo</title><style>body{color:red}</style></head><body><script>evil()</script><h1>Head</h1><p>Hello <b>world</b></p><ul><li>item</li></ul><table><tr><th>K</th><td>V</td></tr></table><pre>x := 1</pre></body></html>"
	hLines := preview.RenderHTML([]byte(doc))
	hText := flattenStyled(hLines)
	if strings.Contains(hText, "evil()") || strings.Contains(hText, "color:red") {
		t.Fatalf("HTML reader leaked script/style:\n%s", hText)
	}
	if strings.Contains(hText, "# Head") || strings.Contains(hText, "K │ V") {
		t.Fatalf("HTML reader leaked raw markdown/pipe hack:\n%s", hText)
	}
	if strings.ContainsRune(hText, '\x1b') {
		t.Fatalf("HTML reader leaked raw ANSI escapes:\n%q", hText)
	}
	for _, want := range []string{"Demo", "Head", "Hello world", "item", "K", "V", "x := 1"} {
		if !strings.Contains(hText, want) {
			t.Fatalf("HTML reader missing %q in:\n%s", want, hText)
		}
	}
	if !hasStyledSpan(hLines) {
		t.Fatalf("expected styled Fg/Bold spans from glamour HTML renderer")
	}

	goLines := preview.HighlightCode("main.go", "package main\n// hi\nfunc main() {\n\ts := \"ok\"\n\tn := 7\n\t_ = s; _ = n\n}\n")
	if !hasRole(goLines, preview.RoleKeyword) || !hasRole(goLines, preview.RoleComment) || !hasRole(goLines, preview.RoleString) || !hasRole(goLines, preview.RoleNumber) {
		t.Fatalf("highlight missing expected semantic roles: %+v", goLines)
	}
}

func TestHTMLToMarkdownFeaturesSVGNoticeAndSample(t *testing.T) {
	sameTitle := "<html><head><title>Same</title></head><body><h1>Same</h1><p>ok</p></body></html>"
	if got := preview.HTMLToMarkdown([]byte(sameTitle)); strings.Count(got, "Same") != 1 {
		t.Fatalf("expected duplicate <title> omitted when equal to <h1>, got:\n%s", got)
	}
	rich := `<html><head><title>OnlyTitle</title></head><body>
		<h2>Section</h2><p><strong>B</strong> <em>I</em> <s>S</s> <code>x</code> <a href="https://example.com">Ex</a> <a href="#">Anchor</a> <a href="javascript:alert(1)">Bad</a></p>
		<blockquote><p>Quoted</p></blockquote><hr>
		<ol><li>One<ul><li>Nested</li></ul></li><li>Two</li></ol>
		<table><thead><tr><th>Col A</th><th>Col B</th></tr></thead><tbody><tr><td>a|b</td><td>c</td></tr></tbody></table>
		<pre><code class="language-go">func f() {}</code></pre>
	</body></html>`
	md := preview.HTMLToMarkdown([]byte(rich))
	for _, want := range []string{"# OnlyTitle", "## Section", "**B**", "*I*", "~~S~~", "`x`", "[Ex](https://example.com)", "Anchor", "> Quoted", "---", "1. One", "  - Nested", "2. Two", "| Col A | Col B |", `| a\|b | c |`, "```go", "func f() {}"} {
		if !strings.Contains(md, want) {
			t.Fatalf("HTMLToMarkdown missing %q in:\n%s", want, md)
		}
	}
	if strings.Contains(md, "javascript:") {
		t.Fatalf("HTMLToMarkdown leaked javascript: href:\n%s", md)
	}
	svgOnly := `<html><head><title>Arch</title></head><body><svg><rect width="10" height="10"/></svg></body></html>`
	if got := preview.HTMLToMarkdown([]byte(svgOnly)); !strings.Contains(got, "Visual SVG/interactive HTML") {
		t.Fatalf("expected SVG notice, got:\n%s", got)
	}
	raw, err := os.ReadFile("testdata/sample.html")
	if err != nil {
		t.Fatalf("read testdata/sample.html: %v", err)
	}
	sampleLines := preview.RenderHTMLWithOptions(raw, 80, true)
	sampleTxt := flattenStyled(sampleLines)
	for _, bad := range []string{"\x1b", "<table", "<div", "<script", "<style", "# ship v2", "## Feature"} {
		if strings.Contains(sampleTxt, bad) {
			t.Fatalf("sample.html rendered output contained %q:\n%s", bad, sampleTxt)
		}
	}
	for _, want := range []string{"ship v2 HTML Viewer Test", "Feature Matrix", "─┼─", "Toggle Rendered / Source", "RenderSample", "github.com/jmmaranan/ship"} {
		if !strings.Contains(sampleTxt, want) {
			t.Fatalf("sample.html rendered output missing %q:\n%s", want, sampleTxt)
		}
	}
}

func TestHTMLSecurityHardeningAndBlocks(t *testing.T) {
	// Wide 3000-cell table must finish quickly with bounded Markdown output.
	var tbl strings.Builder
	tbl.WriteString("<table><tr>")
	for range 3000 {
		tbl.WriteString("<td>cell</td>")
	}
	tbl.WriteString("</tr></table>")
	start := time.Now()
	gotMD := preview.HTMLToMarkdown([]byte(tbl.String()))
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("wide table took %v (>200ms)", elapsed)
	}
	if len(gotMD) > (128<<10)+256 || !strings.Contains(gotMD, "table truncated") {
		t.Fatalf("wide table not bounded/noted (len=%d)", len(gotMD))
	}

	assertHTMLMixedInlineAndTriggers(t)
	assertHTMLTableCapsAndDepth(t)
}

func assertHTMLMixedInlineAndTriggers(t *testing.T) {
	t.Helper()
	// Block separation, body inline grouping, dl/dt/dd, form, escaping, emoji off, links, ol start/split.
	doc := `<html><body>Hello <b>bold</b> <a href="my file(1).html">Doc</a> <a href="java	script:alert(1)">Bad</a> ` +
		`<a href="data:text/html,hi">Data</a> ` +
		`<ul><li><p>First</p><p>Second</p></li><li>Use <code>x</code>, then <b>y</b>.</li><li>un<b>believ</b>able H<sub>2</sub>O</li></ul>` +
		`<table><tr><td><p>one</p><p>two</p></td></tr></table>` +
		`<div><dl><dt>Term</dt><dd>Def</dd></dl></div>` +
		`<div><form><h2>Sign in</h2><p>User</p><button>Save</button><button>Cancel</button></form></div>` +
		`<p>a*b*c __init__ # not a heading :smile: &lt;div&gt;</p>` +
		`<p>---</p><p>a<br>- b</p>` +
		`<p><b><i>Note</i></b> text</p>` +
		`<ul><li>- x</li><li>1. y</li></ul>` +
		`<ol start="5"><li>Five</li><li>Six</li></ol><ol><li>One</li></ol>` +
		`</body></html>`
	md := preview.HTMLToMarkdown([]byte(doc))
	for _, want := range []string{"Hello **bold** [Doc](my%20file%281%29.html)", "First Second", "Use `x`, then **y**.", "un**believ**able H2O", "| one two |", "Save Cancel", `\---`, `\- b`, "***Note*** text", `- \- x`, `- 1\. y`, "5. Five", "6. Six", "<!-- -->", "1. One"} {
		if !strings.Contains(md, want) {
			t.Fatalf("HTMLToMarkdown missing %q in:\n%s", want, md)
		}
	}
	if strings.Contains(md, "javascript:") || strings.Contains(md, "data:") {
		t.Fatalf("dangerous link scheme leaked:\n%s", md)
	}
	rendered := flattenStyled(preview.RenderHTMLWithOptions([]byte(doc), 80, true))
	for _, want := range []string{"a*b*c", "__init__", "# not a heading", ":smile:", "<div>", "Term", "Def", "Sign in", "User", "First Second", "Use \u00a0x\u00a0, then y.", "unbelievable H2O", "one two", "Save Cancel", "---", "- b", "Note text", "- x", "1. y"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered HTML missing literal %q in:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "*Note*") {
		t.Fatalf("rendered HTML broke bold+italic into literal asterisks:\n%s", rendered)
	}

	// Control characters & tab expansion in SGR/Markdown output.
	ctrlLines := preview.RenderMarkdown([]byte("hi\x01\x07\x7f\u0085\tend"))
	assertNoControlRunesOrTabs(t, flattenStyled(ctrlLines))
}

func assertHTMLTableCapsAndDepth(t *testing.T) {
	t.Helper()
	// 40-col x 2-row table: truncates extra cols on each row while keeping row 2.
	var cols40 strings.Builder
	cols40.WriteString("<table>")
	for _, tag := range []string{"row1", "row2"} {
		cols40.WriteString("<tr>")
		for c := range 40 {
			cols40.WriteString("<td>" + tag + "c" + string(rune('a'+(c%26))) + "</td>")
		}
		cols40.WriteString("</tr>")
	}
	cols40.WriteString("</table>")
	colMD := preview.HTMLToMarkdown([]byte(cols40.String()))
	if !strings.Contains(colMD, "row2ca") || !strings.Contains(colMD, "table truncated") {
		t.Fatalf("expected 40-col table to keep row2 and note truncation:\n%s", colMD)
	}

	// Exact cell limit (128 rows x 32 cols = 4096 cells): NOT truncated.
	var exact strings.Builder
	exact.WriteString("<table>")
	for range 128 {
		exact.WriteString("<tr>")
		for range 32 {
			exact.WriteString("<td>x</td>")
		}
		exact.WriteString("</tr>")
	}
	exact.WriteString("</table>")
	exactMD := preview.HTMLToMarkdown([]byte(exact.String()))
	if strings.Contains(exactMD, "table truncated") {
		t.Fatalf("exact 4096-cell table should NOT be marked truncated")
	}

	// Limit + 1 cell (4097 cells): IS truncated.
	over := strings.Replace(exact.String(), "</table>", "<tr><td>extra</td></tr></table>", 1)
	overMD := preview.HTMLToMarkdown([]byte(over))
	if !strings.Contains(overMD, "table truncated") {
		t.Fatalf("4097-cell table SHOULD be marked truncated")
	}

	// Output cap (128 KiB).
	big := "<p>" + strings.Repeat("word ", 40000) + "</p>"
	bigMD := preview.HTMLToMarkdown([]byte(big))
	if len(bigMD) > (128<<10)+256 || !strings.Contains(bigMD, "output truncated") {
		t.Fatalf("128 KiB output cap failed (len=%d)", len(bigMD))
	}

	// Deep nesting (>256) with prose: falls back to HTML source (HasRendered=false).
	deep := "<html><body><p>intro</p>" + strings.Repeat("<div>", 300) + "deep" + strings.Repeat("</div>", 300) + "</body></html>"
	_, hitDepth := preview.HTMLToMarkdownWithStatus([]byte(deep))
	if !hitDepth {
		t.Fatal("expected hitDepthLimit=true on 300-level nested HTML")
	}
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "deep.html"), []byte(deep))
	deepContent := preview.ReadWorkspaceFile(dir, "deep.html", 0, 0)
	if deepContent.HasRendered {
		t.Fatal("expected deep HTML with prose to fall back to source (HasRendered=false)")
	}
}

func TestMarkdownWideTableRejectedPreGlamour(t *testing.T) {
	// 3000-col header + delimiter.
	hdr := "|" + strings.Repeat("a|", 3000) + "\n|" + strings.Repeat("---|", 3000) + "\n|" + strings.Repeat("b|", 3000)
	start := time.Now()
	_, err := preview.RenderMarkdownWithTimeout(context.Background(), []byte(hdr), 80, true, true, 2*time.Second)
	if !errors.Is(err, preview.ErrRenderTooComplex) {
		t.Fatalf("expected ErrRenderTooComplex on 3000-col md table, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("wide md table rejection took %v (>50ms)", elapsed)
	}

	// 250-col delimiter row without header, plus '> ' and '> > ' block-quoted wide tables.
	for _, prefix := range []string{"", "> ", "> > "} {
		delim := prefix + "|" + strings.Repeat("---|", 250) + "\n"
		if _, err := preview.RenderMarkdownWithTimeout(context.Background(), []byte(delim), 80, true, true, 2*time.Second); !errors.Is(err, preview.ErrRenderTooComplex) {
			t.Fatalf("expected ErrRenderTooComplex for prefix %q 250-col delim, got %v", prefix, err)
		}
	}

	// 101 cols x 201 rows with pipe-less body rows = 20,301 > 20,000 cells.
	var cells strings.Builder
	cells.WriteString("|" + strings.Repeat("h|", 101) + "\n|" + strings.Repeat("-|", 101) + "\n")
	for range 200 {
		cells.WriteString("plain row\n")
	}
	if _, err := preview.RenderMarkdownWithTimeout(context.Background(), []byte(cells.String()), 80, true, true, 2*time.Second); !errors.Is(err, preview.ErrRenderTooComplex) {
		t.Fatalf("expected ErrRenderTooComplex on 101x201 pipe-less md table, got %v", err)
	}
}

func assertNoControlRunesOrTabs(t *testing.T, s string) {
	t.Helper()
	for _, r := range s {
		if r != '\n' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)) {
			t.Fatalf("control rune %U leaked in Span.Text: %q", r, s)
		}
	}
	if strings.ContainsRune(s, '\t') {
		t.Fatalf("raw tab leaked in Span.Text: %q", s)
	}
}

func TestRenderMarkdownTimeoutPathologicalInput(t *testing.T) {
	pathological := strings.Repeat("*a_", 40000) // ~120 KB
	start := time.Now()
	_, err := preview.RenderMarkdownWithTimeout(context.Background(), []byte(pathological), 80, true, true, 150*time.Millisecond)
	elapsed := time.Since(start)
	if !errors.Is(err, preview.ErrRenderTimeout) {
		t.Fatalf("expected ErrRenderTimeout on pathological input, got %v (in %v)", err, elapsed)
	}
	if elapsed > time.Second {
		t.Fatalf("RenderMarkdownWithTimeout took %v (expected ~150ms)", elapsed)
	}
}

func encodeTestImages(t *testing.T) map[string][]byte {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			src.SetRGBA(x, y, color.RGBA{R: 20, G: 200, B: 80, A: 255})
		}
	}
	var pngBuf, jpgBuf, gifBuf bytes.Buffer
	if err := png.Encode(&pngBuf, src); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgBuf, src, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gifBuf, src, nil); err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{"png": pngBuf.Bytes(), "jpeg": jpgBuf.Bytes(), "gif": gifBuf.Bytes()}
}

func makePNGHeaderBomb(w, h uint32) []byte {
	var ihdr bytes.Buffer
	ihdr.WriteString("IHDR")
	_ = binary.Write(&ihdr, binary.BigEndian, w)
	_ = binary.Write(&ihdr, binary.BigEndian, h)
	ihdr.Write([]byte{8, 6, 0, 0, 0}) // 8-bit RGBA, non-interlaced
	var out bytes.Buffer
	out.Write([]byte("\x89PNG\r\n\x1a\n"))
	_ = binary.Write(&out, binary.BigEndian, uint32(13))
	out.Write(ihdr.Bytes())
	_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(ihdr.Bytes()))
	return out.Bytes()
}

func assertImageBombGuards(t *testing.T) {
	t.Helper()
	if _, err := preview.LoadImage(bytes.NewReader(nil), preview.MaxImageBytes+1, 100, 100); err == nil {
		t.Fatal("expected size bomb rejection")
	}
	dimBomb := makePNGHeaderBomb(9000, 100)
	if _, err := preview.LoadImage(bytes.NewReader(dimBomb), int64(len(dimBomb)), 100, 100); err == nil || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("expected dimension bomb rejection, got %v", err)
	}
	mpBomb := makePNGHeaderBomb(5000, 4000)
	if _, err := preview.LoadImage(bytes.NewReader(mpBomb), int64(len(mpBomb)), 100, 100); err == nil || !strings.Contains(err.Error(), "pixel count") {
		t.Fatalf("expected 16 MP total-pixel bomb rejection, got %v", err)
	}
}

func TestImageLoadingBombsFormatsAndHalfBlock(t *testing.T) {
	assertImageBombGuards(t)
	// Cancelled context returns promptly in ReadWorkspaceFileWithOptions.
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if c := preview.ReadWorkspaceFileWithOptions(cCtx, t.TempDir(), "x.txt", preview.ReadOptions{}); c.Err == "" {
		t.Fatal("expected cancelled context error")
	}
	// Verify SetDetached sets Setsid on Unix.
	cmd := exec.CommandContext(context.Background(), "true")
	preview.SetDetached(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Fatal("expected SetDetached to set SysProcAttr.Setsid")
	}

	for name, data := range encodeTestImages(t) {
		img, err := preview.LoadImage(bytes.NewReader(data), int64(len(data)), 40, 40)
		if err != nil {
			t.Fatalf("%s LoadImage: %v", name, err)
		}
		if img.Format != name || img.ScaledW != 40 || img.ScaledH != 20 || len(img.PNG) == 0 {
			t.Fatalf("%s unexpected scaled image: fmt=%s orig=%dx%d scaled=%dx%d", name, img.Format, img.OrigW, img.OrigH, img.ScaledW, img.ScaledH)
		}
		if grid := img.RenderHalfBlock(10, 5); len(grid) == 0 || len(grid[0]) == 0 {
			t.Fatalf("%s empty half-block grid", name)
		}
	}
}

func TestWrapLinesPreservesOrigLineAndBlankContinuation(t *testing.T) {
	lines := []preview.StyledLine{
		{SourceLine: 7, OrigLine: 7, Spans: []preview.Span{{Text: "abcdefghij", Role: preview.RolePlain}}},
	}
	wrapped := preview.WrapLines(lines, 4)
	if len(wrapped) != 3 {
		t.Fatalf("expected 3 wrapped lines, got %d: %+v", len(wrapped), wrapped)
	}
	if wrapped[0].SourceLine != 7 || wrapped[1].SourceLine != 0 || wrapped[2].SourceLine != 0 {
		t.Fatalf("unexpected continuation gutters: %+v", wrapped)
	}
	for i := range wrapped {
		if wrapped[i].OrigLine != 7 {
			t.Fatalf("wrapped line %d lost OrigLine=7: %+v", i, wrapped[i])
		}
	}
}

func TestSplitEditorCommandAndBuildArgvAndExternal(t *testing.T) {
	parts := preview.SplitEditorCommand(`"/opt/my editor/nvim" -u 'clean init.lua' --cmd "set nu"`)
	want := []string{"/opt/my editor/nvim", "-u", "clean init.lua", "--cmd", "set nu"}
	if !reflect.DeepEqual(parts, want) {
		t.Fatalf("SplitEditorCommand got %#v, want %#v", parts, want)
	}

	argv, err := preview.BuildEditorArgv([]string{"nvim"}, "-weird.txt", 42)
	if err != nil {
		t.Fatalf("BuildEditorArgv: %v", err)
	}
	if !reflect.DeepEqual(argv, []string{"nvim", "+42", "./-weird.txt"}) {
		t.Fatalf("unexpected editor argv: %#v", argv)
	}

	argvPlus, err := preview.BuildEditorArgv([]string{"vim"}, "+plus.md", 3)
	if err != nil || !reflect.DeepEqual(argvPlus, []string{"vim", "+3", "./+plus.md"}) {
		t.Fatalf("unexpected plus-file argv: %#v err=%v", argvPlus, err)
	}

	if _, _, err := preview.BuildOpenExternalCommand("a\x00b", false); err == nil {
		t.Fatal("expected error for NUL byte in external command")
	}
	if _, _, ok := preview.BuildBrowserCommand(""); ok {
		t.Fatal("expected false for empty browser path")
	}
}

func TestBuildOpenURLCommand(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	// Create fake xdg-open so Linux tests never depend on host tools.
	fake := filepath.Join(os.Getenv("PATH"), "xdg-open")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // G306: executable test stub on PATH
		t.Fatal(err)
	}
	for _, raw := range []string{"https://example.com/path?a=1#frag", "http://localhost:8080/ok"} {
		name, args, err := preview.BuildOpenURLCommand(raw)
		if err != nil || name == "" || len(args) == 0 || args[len(args)-1] != raw {
			t.Fatalf("BuildOpenURLCommand(%q) = (%q, %#v, %v)", raw, name, args, err)
		}
	}
	for _, bad := range []string{
		"",
		"-x",
		"--help",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"data:text/html,<h1>x</h1>",
		"ssh://example.com",
		"mailto:a@b.com",
		"https://",
		"http://:80",
		"https://example.com/\x00evil",
		"https://example.com/\nevil",
		"https://example.com/\x7fevil",
		"https://example.com/\u0085evil",
		"https://example.com/\u009bevil",
		"https://example.com/\u202eevil",
		"https://example.com/\u2066evil",
		"https://example.com/\u200fevil",
		"https://example.com/\u061cevil",
	} {
		if _, _, err := preview.BuildOpenURLCommand(bad); err == nil {
			t.Fatalf("expected error for unsafe/invalid URL %q", bad)
		}
	}
}

func flattenStyled(lines []preview.StyledLine) string {
	var b strings.Builder
	for i := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		for _, sp := range lines[i].Spans {
			b.WriteString(sp.Text)
		}
	}
	return b.String()
}

func hasStyledSpan(lines []preview.StyledLine) bool {
	for i := range lines {
		for _, sp := range lines[i].Spans {
			if sp.Fg != nil || sp.Bold {
				return true
			}
		}
	}
	return false
}

func hasRole(lines []preview.StyledLine, want preview.Role) bool {
	for i := range lines {
		for _, sp := range lines[i].Spans {
			if sp.Role == want {
				return true
			}
		}
	}
	return false
}
