package preview

import (
	"strings"

	"golang.org/x/net/html"
)

const tagButton = "button"

func nextSigTag(ch *html.Node, prev string) string {
	if ch.Type == html.TextNode && strings.TrimSpace(ch.Data) == "" {
		return prev
	}
	if ch.Type == html.ElementNode {
		return ch.Data
	}
	return ""
}

func appendSpaceIfNeeded(b *strings.Builder) {
	if s := b.String(); s != "" && !strings.HasSuffix(s, " ") && !strings.HasSuffix(s, "\n") {
		b.WriteByte(' ')
	}
}

func (c *htmlMDConverter) renderMixedInline(nodes []*html.Node) string {
	var b strings.Builder
	prevWasBlock := false
	prevTag := ""
	for _, ch := range nodes {
		if c.depth > maxHTMLDepth {
			c.hitDepthLimit = true
			break
		}
		if ch.Type == html.ElementNode && ch.Data == "br" {
			appendSpaceIfNeeded(&b)
			prevWasBlock, prevTag = true, "br"
			continue
		}
		if c.nodeIsBlock(ch) {
			if seg := c.renderChildBlockInline(ch); seg != "" {
				appendSpaceIfNeeded(&b)
				b.WriteString(seg)
				prevWasBlock, prevTag = true, ch.Data
			}
			continue
		}
		if (prevWasBlock || (prevTag == tagButton && ch.Type == html.ElementNode && ch.Data == tagButton)) &&
			(ch.Type != html.TextNode || strings.TrimSpace(ch.Data) != "") {
			appendSpaceIfNeeded(&b)
		}
		b.WriteString(c.renderInline(ch))
		if next := nextSigTag(ch, prevTag); next != prevTag || ch.Type != html.TextNode {
			prevWasBlock, prevTag = false, next
		}
	}
	return collapseSpacesPreserveNewlines(b.String())
}

func (c *htmlMDConverter) renderChildBlockInline(ch *html.Node) string {
	var sub []*html.Node
	for g := ch.FirstChild; g != nil; g = g.NextSibling {
		sub = append(sub, g)
	}
	c.depth++
	defer func() { c.depth-- }()
	return strings.TrimSpace(c.renderMixedInline(sub))
}

func (c *htmlMDConverter) renderChildMixedInline(parent *html.Node) string {
	var nodes []*html.Node
	for ch := parent.FirstChild; ch != nil; ch = ch.NextSibling {
		nodes = append(nodes, ch)
	}
	return c.renderMixedInline(nodes)
}

func (c *htmlMDConverter) emitTable(table *html.Node) {
	rows, maxCols, tableTruncated := c.collectTableRows(table)
	if len(rows) == 0 || maxCols == 0 {
		return
	}
	var b strings.Builder
	writeGFMRow(&b, rows[0], maxCols)
	b.WriteByte('\n')
	b.WriteByte('|')
	for range maxCols {
		b.WriteString(" --- |")
	}
	for _, row := range rows[1:] {
		b.WriteByte('\n')
		writeGFMRow(&b, row, maxCols)
	}
	c.writeBlock(b.String())
	if tableTruncated {
		c.writeBlock("> *(table truncated at 4096 cells / 32 columns)*")
	}
}

type tableAccum struct {
	conv       *htmlMDConverter
	rows       [][]string
	maxCols    int
	totalCells int
	truncated  bool
	cellsFull  bool
}

func (a *tableAccum) addSection(parent *html.Node) {
	for ch := parent.FirstChild; ch != nil && !a.cellsFull; ch = ch.NextSibling {
		if ch.Type != html.ElementNode || ch.Data != "tr" {
			continue
		}
		row, colTrunc, cellDropped := a.conv.extractTableRow(ch, maxHTMLTableCells-a.totalCells)
		if colTrunc || cellDropped {
			a.truncated = true
		}
		if cellDropped {
			a.cellsFull = true
		}
		if len(row) == 0 {
			continue
		}
		a.totalCells += len(row)
		a.rows = append(a.rows, row)
		a.maxCols = max(a.maxCols, len(row))
	}
}

func (c *htmlMDConverter) collectTableRows(table *html.Node) (rows [][]string, maxCols int, truncated bool) {
	acc := tableAccum{conv: c}
	for _, section := range []string{"thead", "tbody", "tfoot"} {
		for ch := table.FirstChild; ch != nil && !acc.cellsFull; ch = ch.NextSibling {
			if ch.Type == html.ElementNode && ch.Data == section {
				acc.addSection(ch)
			}
		}
	}
	if !acc.cellsFull {
		acc.addSection(table)
	}
	return acc.rows, min(acc.maxCols, maxHTMLTableCols), acc.truncated
}

func (c *htmlMDConverter) extractTableRow(tr *html.Node, cellBudget int) (cells []string, colTrunc, cellDropped bool) {
	prev := c.inTable
	c.inTable = true
	defer func() { c.inTable = prev }()
	for ch := tr.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type != html.ElementNode || (ch.Data != "td" && ch.Data != "th") {
			continue
		}
		if len(cells) >= maxHTMLTableCols {
			colTrunc = true
			continue
		}
		if len(cells) >= cellBudget {
			return cells, colTrunc, true
		}
		txt := strings.TrimSpace(c.renderChildMixedInline(ch))
		txt = strings.ReplaceAll(txt, "\n", " ")
		txt = escapeTablePipes(txt)
		cells = append(cells, txt)
	}
	return cells, colTrunc, false
}

func escapeTablePipes(s string) string {
	if !strings.ContainsRune(s, '|') {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '|' && (i == 0 || s[i-1] != '\\') {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func writeGFMRow(b *strings.Builder, row []string, cols int) {
	b.WriteByte('|')
	for i := range cols {
		val := ""
		if i < len(row) {
			val = row[i]
		}
		b.WriteByte(' ')
		b.WriteString(val)
		b.WriteString(" |")
	}
}

func (c *htmlMDConverter) renderInlineChildren(n *html.Node) string {
	var nodes []*html.Node
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		nodes = append(nodes, ch)
	}
	return c.renderInlineSlice(nodes)
}

func (c *htmlMDConverter) renderInlineSlice(nodes []*html.Node) string {
	var b strings.Builder
	prevTag := ""
	for _, ch := range nodes {
		if prevTag == tagButton && ch.Type == html.ElementNode && ch.Data == tagButton {
			appendSpaceIfNeeded(&b)
		}
		b.WriteString(c.renderInline(ch))
		prevTag = nextSigTag(ch, prevTag)
	}
	return collapseSpacesPreserveNewlines(b.String())
}

func (c *htmlMDConverter) renderInline(n *html.Node) string {
	if n.Type == html.TextNode {
		txt := collapseHTMLWS(n.Data)
		if tr := strings.TrimSpace(txt); tr != "" {
			c.proseBytes += len(tr)
		}
		return escapeMDText(txt)
	}
	if n.Type != html.ElementNode || skipHTMLElement(n.Data) {
		return ""
	}
	switch n.Data {
	case "br":
		if c.inTable {
			return " "
		}
		return "  \n"
	case "strong", "b":
		return wrapInlineDelim(c.renderInlineChildren(n), "**")
	case "em", "i":
		return wrapInlineDelim(c.renderInlineChildren(n), "*")
	case "s", "del", "strike":
		return wrapInlineDelim(c.renderInlineChildren(n), "~~")
	case "code":
		return formatInlineCode(collectPreText(n))
	case "a":
		return c.renderLink(n)
	case "img":
		if alt := strings.TrimSpace(attrValue(n, "alt")); alt != "" {
			return escapeMDText(alt)
		}
		return ""
	default:
		return c.renderInlineChildren(n)
	}
}

func (c *htmlMDConverter) renderLink(n *html.Node) string {
	inner := strings.TrimSpace(c.renderInlineChildren(n))
	href := strings.TrimSpace(attrValue(n, "href"))
	if href == "" || strings.HasPrefix(href, "#") || isDangerousScheme(href) {
		return inner
	}
	safeHref := encodeLinkURL(href)
	if inner == "" {
		inner = escapeMDText(href)
	}
	return "[" + inner + "](" + safeHref + ")"
}

func isDangerousScheme(href string) bool {
	var b strings.Builder
	for i := 0; i < len(href); i++ {
		ch := href[i]
		if ch <= 0x20 || ch == 0x7f {
			continue
		}
		if ch >= 'A' && ch <= 'Z' {
			ch += 'a' - 'A'
		}
		b.WriteByte(ch)
	}
	s := b.String()
	return strings.HasPrefix(s, "javascript:") || strings.HasPrefix(s, "vbscript:") || strings.HasPrefix(s, "data:")
}

func encodeLinkURL(href string) string {
	r := strings.NewReplacer(" ", "%20", "\t", "%20", "\n", "", "\r", "", "(", "%28", ")", "%29")
	return r.Replace(href)
}

func wrapInlineDelim(s, delim string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	idx := strings.Index(s, trimmed)
	if idx < 0 {
		return delim + trimmed + delim
	}
	return s[:idx] + delim + trimmed + delim + s[idx+len(trimmed):]
}

func formatInlineCode(raw string) string {
	code := strings.TrimSpace(strings.ReplaceAll(raw, "\n", " "))
	if code == "" {
		return ""
	}
	fence := backtickFence(code, 1)
	if strings.HasPrefix(code, "`") || strings.HasSuffix(code, "`") {
		return fence + " " + code + " " + fence
	}
	return fence + code + fence
}

func backtickFence(s string, minLen int) string {
	maxRun, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			run++
			maxRun = max(maxRun, run)
			continue
		}
		run = 0
	}
	return strings.Repeat("`", max(minLen, maxRun+1))
}

var mdTextEscaper = strings.NewReplacer(
	`\`, `\\`,
	"`", "\\`",
	`*`, `\*`,
	`_`, `\_`,
	`[`, `\[`,
	`]`, `\]`,
	`<`, `\<`,
	`>`, `\>`,
	`#`, `\#`,
	`~`, `\~`,
	`|`, `\|`,
	`&`, `\&`,
)

func escapeMDText(s string) string {
	if !strings.ContainsAny(s, "\\`*_[]<>#~|&") {
		return s
	}
	return mdTextEscaper.Replace(s)
}

func escapeLeadingMDMarker(s string) string {
	if !strings.ContainsRune(s, '\n') {
		return escapeLeadingLine(s)
	}
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = escapeLeadingLine(ln)
	}
	return strings.Join(lines, "\n")
}

func escapeLeadingLine(s string) string {
	if strings.HasPrefix(s, "---") ||
		strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "+ ") || strings.HasPrefix(s, "= ") {
		return `\` + s
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(s) && (s[i] == '.' || s[i] == ')') && s[i+1] == ' ' {
		return s[:i] + `\` + s[i:]
	}
	return s
}

func attrValue(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func isBlockTag(tag string) bool {
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6", "p", "div", "section", "article",
		"header", "footer", "main", "aside", "nav", "figure", "figcaption",
		"ul", "ol", "li", "dl", "dt", "dd", "form", "details", "summary",
		"fieldset", "address", tagTable, tagPre, tagBlockquote, "hr", "body":
		return true
	default:
		return false
	}
}

func collapseSpacesPreserveNewlines(s string) string {
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		var b strings.Builder
		inSpace := false
		for j := 0; j < len(ln); j++ {
			if ln[j] == ' ' {
				if !inSpace {
					b.WriteByte(' ')
					inSpace = true
				}
				continue
			}
			inSpace = false
			b.WriteByte(ln[j])
		}
		lines[i] = b.String()
	}
	return strings.Join(lines, "\n")
}

func collapseHTMLWS(s string) string {
	var b strings.Builder
	inWS := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\f' {
			if !inWS {
				b.WriteByte(' ')
				inWS = true
			}
			continue
		}
		inWS = false
		b.WriteByte(ch)
	}
	return b.String()
}
