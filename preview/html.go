package preview

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

const (
	visualNoticeProseThreshold = 80
	maxHTMLTableCols           = 32
	maxHTMLTableCells          = 4096
	maxHTMLMarkdownBytes       = 128 << 10
	maxHTMLDepth               = 256
	tagBlockquote              = "blockquote"
	tagPre                     = "pre"
	tagTable                   = "table"
)

// RenderHTML converts an HTML document to GFM Markdown and renders it via
// charm.land/glamour/v2 at a default 80-column dark terminal style (emoji off).
func RenderHTML(src []byte) []StyledLine {
	return RenderHTMLWithOptions(src, 80, true)
}

// RenderHTMLWithOptions converts an HTML document to GFM Markdown and renders
// it via charm.land/glamour/v2 at the requested width and polarity with emoji
// disabled so literal ':name:' text in HTML is preserved verbatim.
func RenderHTMLWithOptions(src []byte, width int, dark bool) []StyledLine {
	md := HTMLToMarkdown(src)
	if strings.TrimSpace(md) == "" {
		return nil
	}
	lines, err := RenderMarkdownWithTimeout(context.Background(), []byte(md), width, dark, false, DefaultRenderTimeout)
	if err != nil {
		return plainStyledLines(md)
	}
	return lines
}

// HTMLToMarkdown converts an HTML5 document into structured GFM Markdown,
// stripping script/style/noscript/template/svg/canvas subtrees. It enforces
// column, cell, and output-size caps, escapes Markdown punctuation in prose,
// and appends a browser notice for SVG/canvas-only pages.
func HTMLToMarkdown(src []byte) string {
	md, _ := HTMLToMarkdownWithStatus(src)
	return md
}

// HTMLToMarkdownWithStatus converts HTML5 to GFM Markdown and reports whether
// deep DOM nesting exceeded maxHTMLDepth (so callers can fall back to source
// when conversion produces empty output on deeply nested HTML).
func HTMLToMarkdownWithStatus(src []byte) (string, bool) {
	if len(bytes.TrimSpace(src)) == 0 {
		return "", false
	}
	doc, err := html.Parse(bytes.NewReader(src))
	if err != nil {
		return "", false
	}
	meta := scanHTMLMeta(doc)
	c := &htmlMDConverter{hasBlock: buildHasBlockMap(doc, &meta.hitDepthLimit)}
	if meta.title != "" && !strings.EqualFold(meta.title, meta.firstH1) {
		if meta.firstH1 != "" {
			c.writeBlock("*" + escapeMDText(meta.title) + "*")
		} else {
			c.writeBlock("# " + escapeMDText(meta.title))
		}
	}
	c.walkBlocks(doc)
	if meta.hasVisual && c.proseBytes < visualNoticeProseThreshold && !c.truncated {
		c.writeBlock("> Visual SVG/interactive HTML — press b for terminal-browser or Shift+O for system browser")
	}
	out := strings.TrimSpace(c.out.String())
	if c.truncated {
		out += "\n\n> *(output truncated at 128 KiB)*"
	}
	return out, c.hitDepthLimit || meta.hitDepthLimit
}

type htmlMeta struct {
	title         string
	firstH1       string
	hasVisual     bool
	hitDepthLimit bool
}

func scanHTMLMeta(root *html.Node) htmlMeta {
	var m htmlMeta
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "title":
				if m.title == "" {
					m.title = strings.TrimSpace(collapseHTMLWS(collectPlainText(n)))
				}
				return
			case "h1":
				if m.firstH1 == "" {
					m.firstH1 = strings.TrimSpace(collapseHTMLWS(collectPlainText(n)))
				}
			case "svg", "canvas":
				m.hasVisual = true
				return
			case "script", "style", "noscript", "template":
				return
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(root)
	return m
}

func buildHasBlockMap(root *html.Node, hitLimit *bool) map[*html.Node]bool {
	m := make(map[*html.Node]bool)
	var walk func(*html.Node, int) bool
	walk = func(n *html.Node, depth int) bool {
		if depth > maxHTMLDepth {
			*hitLimit = true
			return false
		}
		if n.Type == html.ElementNode && skipHTMLElement(n.Data) {
			return false
		}
		contains := false
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if walk(ch, depth+1) {
				contains = true
			}
		}
		if contains && n.Type == html.ElementNode {
			m[n] = true
		}
		return contains || (n.Type == html.ElementNode && isBlockTag(n.Data))
	}
	walk(root, 0)
	return m
}

func collectPlainText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
			return
		}
		if cur.Type == html.ElementNode && skipHTMLElement(cur.Data) {
			return
		}
		for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

type listCtx struct {
	ordered bool
	index   int
	count   int
}

type htmlMDConverter struct {
	out           strings.Builder
	hasBlock      map[*html.Node]bool
	lists         []listCtx
	quoteDepth    int
	depth         int
	proseBytes    int
	inTable       bool
	truncated     bool
	hitDepthLimit bool
	prevTopBlock  string
}

func skipHTMLElement(tag string) bool {
	switch tag {
	case "script", "style", "noscript", "svg", "canvas", "template", "head":
		return true
	default:
		return false
	}
}

func (c *htmlMDConverter) nodeIsBlock(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	return isBlockTag(n.Data) || c.hasBlock[n]
}

func (c *htmlMDConverter) linePrefix() string {
	if c.quoteDepth <= 0 {
		return ""
	}
	return strings.Repeat("> ", c.quoteDepth)
}

func (c *htmlMDConverter) writeBlock(block string) {
	if block == "" || c.truncated {
		return
	}
	if c.out.Len()+len(block)+2 > maxHTMLMarkdownBytes {
		c.truncated = true
		return
	}
	if c.out.Len() > 0 {
		if c.quoteDepth > 0 {
			c.out.WriteString("\n" + c.linePrefix() + "\n")
		} else {
			c.out.WriteString("\n\n")
		}
	}
	prefix := c.linePrefix()
	if prefix == "" {
		c.out.WriteString(block)
		return
	}
	lines := strings.Split(block, "\n")
	for i, ln := range lines {
		if i > 0 {
			c.out.WriteByte('\n')
		}
		c.out.WriteString(prefix)
		c.out.WriteString(ln)
	}
}

func (c *htmlMDConverter) writeListLine(line string) {
	if c.truncated {
		return
	}
	if c.out.Len()+len(line)+1 > maxHTMLMarkdownBytes {
		c.truncated = true
		return
	}
	if c.out.Len() > 0 {
		c.out.WriteByte('\n')
	}
	c.out.WriteString(c.linePrefix())
	c.out.WriteString(line)
}

func (c *htmlMDConverter) walkBlocks(n *html.Node) {
	if c.truncated {
		return
	}
	if c.depth > maxHTMLDepth {
		c.hitDepthLimit = true
		return
	}
	c.depth++
	defer func() { c.depth-- }()
	if n.Type == html.ElementNode {
		if skipHTMLElement(n.Data) {
			return
		}
		if c.handleBlockTag(n) {
			return
		}
	}
	if n.Type == html.TextNode {
		txt := strings.TrimSpace(collapseHTMLWS(n.Data))
		if txt != "" {
			c.proseBytes += len(txt)
			c.prevTopBlock = "p"
			c.writeBlock(escapeLeadingMDMarker(escapeMDText(txt)))
		}
		return
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		c.walkBlocks(ch)
	}
}

func (c *htmlMDConverter) handleBlockTag(n *html.Node) bool {
	if c.handleStructuredBlock(n) {
		return true
	}
	if isContainerTag(n.Data) {
		c.emitContainer(n)
		return true
	}
	if c.hasBlock[n] {
		c.emitContainer(n)
		return true
	}
	return false
}

func (c *htmlMDConverter) handleStructuredBlock(n *html.Node) bool {
	switch n.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		c.emitHeading(n)
		c.prevTopBlock = n.Data
	case "p":
		c.emitParagraph(n)
		c.prevTopBlock = "p"
	case "hr":
		c.writeBlock("---")
		c.prevTopBlock = "hr"
	case tagBlockquote:
		c.quoteDepth++
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			c.walkBlocks(ch)
		}
		c.quoteDepth--
		c.prevTopBlock = tagBlockquote
	case tagPre:
		c.emitPre(n)
		c.prevTopBlock = tagPre
	case "ul", "ol":
		c.emitList(n, n.Data == "ol")
	case tagTable:
		c.emitTable(n)
		c.prevTopBlock = tagTable
	case "br":
		// Standalone <br> between blocks acts as a paragraph break.
	default:
		return false
	}
	return true
}

func isContainerTag(tag string) bool {
	switch tag {
	case "body", "div", "section", "article", "header", "footer", "main",
		"aside", "nav", "figure", "figcaption", "dl", "dt", "dd", "form",
		"details", "summary", "fieldset", "address":
		return true
	default:
		return false
	}
}

func (c *htmlMDConverter) emitHeading(n *html.Node) {
	level := max(1, min(6, int(n.Data[1]-'0')))
	text := strings.TrimSpace(c.renderInlineChildren(n))
	if text == "" {
		return
	}
	c.writeBlock(strings.Repeat("#", level) + " " + text)
}

func (c *htmlMDConverter) emitParagraph(n *html.Node) {
	text := strings.TrimSpace(c.renderInlineChildren(n))
	if text == "" {
		return
	}
	c.writeBlock(escapeLeadingMDMarker(text))
}

func (c *htmlMDConverter) emitContainer(n *html.Node) {
	var inlineBuf []*html.Node
	flushInline := func() {
		if len(inlineBuf) == 0 {
			return
		}
		txt := strings.TrimSpace(c.renderInlineSlice(inlineBuf))
		inlineBuf = nil
		if txt != "" {
			c.prevTopBlock = "p"
			c.writeBlock(escapeLeadingMDMarker(txt))
		}
	}
	for ch := n.FirstChild; ch != nil && !c.truncated; ch = ch.NextSibling {
		if c.nodeIsBlock(ch) {
			flushInline()
			c.walkBlocks(ch)
			continue
		}
		inlineBuf = append(inlineBuf, ch)
	}
	flushInline()
}

func (c *htmlMDConverter) emitPre(n *html.Node) {
	lang := detectCodeLang(n)
	raw := strings.TrimRight(strings.ReplaceAll(collectPreText(n), "\r\n", "\n"), "\n")
	if raw == "" {
		return
	}
	c.proseBytes += len(strings.TrimSpace(raw))
	fence := backtickFence(raw, 3)
	var b strings.Builder
	b.WriteString(fence)
	b.WriteString(lang)
	b.WriteByte('\n')
	b.WriteString(raw)
	b.WriteByte('\n')
	b.WriteString(fence)
	c.writeBlock(b.String())
}

func detectCodeLang(pre *html.Node) string {
	for ch := pre.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type != html.ElementNode || ch.Data != "code" {
			continue
		}
		for _, cls := range strings.Fields(attrValue(ch, "class")) {
			if lang, ok := strings.CutPrefix(cls, "language-"); ok {
				return sanitizeLang(lang)
			}
			if lang, ok := strings.CutPrefix(cls, "lang-"); ok {
				return sanitizeLang(lang)
			}
		}
	}
	return ""
}

func sanitizeLang(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' || ch == '+' || ch == '#' {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func collectPreText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(strings.ReplaceAll(cur.Data, "\t", "    "))
			return
		}
		if cur.Type == html.ElementNode {
			if skipHTMLElement(cur.Data) {
				return
			}
			if cur.Data == "br" {
				b.WriteByte('\n')
				return
			}
		}
		for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return b.String()
}

func (c *htmlMDConverter) emitList(n *html.Node, ordered bool) {
	if len(c.lists) == 0 && ordered && c.prevTopBlock == "ol" {
		c.writeBlock("<!-- -->")
	}
	startIdx := 0
	if ordered {
		if raw := strings.TrimSpace(attrValue(n, "start")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 0 {
				startIdx = parsed - 1
			}
		}
	}
	c.lists = append(c.lists, listCtx{ordered: ordered, index: startIdx})
	for ch := n.FirstChild; ch != nil && !c.truncated; ch = ch.NextSibling {
		if ch.Type == html.ElementNode && ch.Data == "li" {
			c.emitListItem(ch)
		}
	}
	c.lists = c.lists[:len(c.lists)-1]
	if len(c.lists) == 0 {
		if ordered {
			c.prevTopBlock = "ol"
		} else {
			c.prevTopBlock = "ul"
		}
	}
}

func (c *htmlMDConverter) listItemBullet() (indent, bullet string) {
	depth := len(c.lists)
	indent = strings.Repeat("  ", max(0, depth-1))
	bullet = "- "
	if depth > 0 {
		c.lists[depth-1].count++
		if c.lists[depth-1].ordered {
			c.lists[depth-1].index++
			bullet = fmt.Sprintf("%d. ", c.lists[depth-1].index)
		}
	}
	return indent, bullet
}

func isListNestedBlock(tag string) bool {
	return tag == "ul" || tag == "ol" || tag == tagPre || tag == tagBlockquote || tag == tagTable
}

func (c *htmlMDConverter) emitListItem(li *html.Node) {
	depth := len(c.lists)
	indent, bullet := c.listItemBullet()
	var nested []*html.Node
	var inlineNodes []*html.Node
	for ch := li.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type == html.ElementNode && isListNestedBlock(ch.Data) {
			nested = append(nested, ch)
			continue
		}
		inlineNodes = append(inlineNodes, ch)
	}
	text := escapeLeadingMDMarker(strings.TrimSpace(c.renderMixedInline(inlineNodes)))
	if text != "" || len(nested) == 0 {
		line := indent + bullet + text
		if depth == 1 && c.lists[0].count == 1 {
			c.writeBlock(line)
		} else {
			c.writeListLine(line)
		}
	}
	for _, ch := range nested {
		if ch.Data == "ul" || ch.Data == "ol" {
			c.emitList(ch, ch.Data == "ol")
			continue
		}
		c.walkBlocks(ch)
	}
}
