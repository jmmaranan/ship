package preview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxDiffBytes caps raw git diff output retained per file.
	MaxDiffBytes = 256 << 10
	// MaxDiffLines caps parsed diff lines per file.
	MaxDiffLines = 4000
	// DiffTimeout bounds git diff subprocess execution.
	DiffTimeout = 2 * time.Second
)

// DiffLineKind classifies a single parsed line inside a DiffContent.
type DiffLineKind uint8

// Diff line categories rendered by the CHANGES diff viewer.
const (
	DiffContext DiffLineKind = iota
	DiffAdd
	DiffDel
	DiffHunk
	DiffMeta
)

// DiffRequest describes a git diff or untracked-file preview request.
type DiffRequest struct {
	RepoRoot    string
	RelPath     string
	OldPath     string
	DisplayPath string
	Code        string
	Staged      bool
	IsDir       bool
	DirFiles    []string
}

// DiffLine represents a single parsed unified diff line with dual old/new line numbers.
type DiffLine struct {
	Kind    DiffLineKind
	OldLine int
	NewLine int
	Spans   []Span
	Raw     string
}

// DiffContent holds a parsed unified diff or directory/binary/error notice.
type DiffContent struct {
	RepoRoot    string
	RelPath     string
	OldPath     string
	DisplayPath string
	Summary     string
	Staged      bool
	Binary      bool
	Truncated   bool
	IsDir       bool
	Err         string
	HunkIndices []int
	Lines       []DiffLine
}

// SanitizeControlAndTabs normalizes invalid UTF-8 to U+FFFD, strips ASCII
// (<0x20 except \t, 0x7f) and Unicode C1 (U+0080..U+009F) control characters
// without splicing adjacent bytes into new control sequences, and expands tabs
// to 4 spaces.
func SanitizeControlAndTabs(s string) string {
	if s == "" {
		return ""
	}
	valid := strings.ToValidUTF8(s, "\ufffd")
	var b strings.Builder
	b.Grow(len(valid))
	for _, r := range valid {
		switch {
		case r == '\t':
			b.WriteString("    ")
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ReadGitDiff loads a unified diff for a tracked git entry, synthesizes a '+'
// diff for an untracked regular file via ConfinedPath, or builds a summary for
// a directory row.
func ReadGitDiff(ctx context.Context, req *DiffRequest) DiffContent {
	display := req.DisplayPath
	if display == "" {
		display = req.RelPath
	}
	out := DiffContent{
		RepoRoot:    req.RepoRoot,
		RelPath:     req.RelPath,
		OldPath:     req.OldPath,
		DisplayPath: display,
		Staged:      req.Staged,
		IsDir:       req.IsDir,
	}
	if req.IsDir {
		buildDirDiffSummary(&out, req.DirFiles)
		return out
	}
	if req.RepoRoot == "" || req.RelPath == "" {
		out.Err = "Missing repository path"
		return out
	}
	if strings.TrimSpace(req.Code) == "??" && !req.Staged {
		readUntrackedDiff(&out)
		return out
	}
	runGitUnifiedDiff(ctx, &out)
	return out
}

func buildDirDiffSummary(out *DiffContent, files []string) {
	out.Summary = fmt.Sprintf("%d changed/untracked file(s)", len(files))
	disp := SanitizeControlAndTabs(out.DisplayPath) + "/"
	out.Lines = []DiffLine{
		{Kind: DiffMeta, Spans: []Span{{Text: disp, Role: RoleHeading, Bold: true}}, Raw: disp},
		{Kind: DiffMeta, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}, Raw: out.Summary},
		{Kind: DiffMeta, Spans: []Span{{Text: "Press Shift+O to open folder externally", Role: RoleMuted}}, Raw: "Press Shift+O to open folder externally"},
		{Kind: DiffContext},
	}
	limit := min(len(files), MaxDiffLines-4)
	for i := range limit {
		clean := SanitizeControlAndTabs(files[i])
		out.Lines = append(out.Lines, DiffLine{
			Kind:  DiffContext,
			Spans: []Span{{Text: "  " + clean, Role: RolePlain}},
			Raw:   "  " + clean,
		})
	}
	if len(files) > limit {
		out.Truncated = true
	}
}

func readUntrackedDiff(out *DiffContent) {
	if strings.HasSuffix(out.RelPath, "/") {
		out.Summary = "Nested repository or directory (not expanded)"
		out.Lines = []DiffLine{{Kind: DiffMeta, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}, Raw: out.Summary}}
		return
	}
	raw, size, err := readConfinedUntrackedBytes(out)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "symlink") {
			out.Summary = "Symlink (not followed)"
			out.Lines = []DiffLine{{Kind: DiffMeta, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}, Raw: out.Summary}}
			return
		}
		out.Err = err.Error()
		return
	}
	truncated := len(raw) > MaxDiffBytes
	if truncated {
		raw = raw[:MaxDiffBytes]
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		out.Binary = true
		out.Summary = fmt.Sprintf("Binary file (%s)", formatBytes(size))
		out.Lines = []DiffLine{{Kind: DiffMeta, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}, Raw: out.Summary}}
		return
	}
	out.Truncated = truncated
	synthesizeUntrackedDiff(out, raw)
}

func readConfinedUntrackedBytes(out *DiffContent) (raw []byte, size int64, err error) {
	cleanRel, _, err := ConfinedPath(out.RepoRoot, strings.TrimSuffix(out.RelPath, "/"), false)
	if err != nil {
		return nil, 0, err
	}
	root, err := os.OpenRoot(out.RepoRoot)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(cleanRel, os.O_RDONLY|openNoFollowFlag, 0)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxDiffBytes+1))
	return data, info.Size(), err
}

func synthesizeUntrackedDiff(out *DiffContent, raw []byte) {
	lines := splitDiffLinesStrictLF(string(raw))
	if len(lines) > MaxDiffLines {
		lines = lines[:MaxDiffLines]
		out.Truncated = true
	}
	cleanLines := make([]string, len(lines))
	for i, line := range lines {
		cleanLines[i] = sanitizeDiffLineText(line)
	}
	hl := HighlightCode(out.RelPath, strings.Join(cleanLines, "\n"))
	hdr := fmt.Sprintf("@@ -0,0 +1,%d @@", len(cleanLines))
	out.HunkIndices = []int{0}
	out.Lines = make([]DiffLine, 0, len(cleanLines)+1)
	out.Lines = append(out.Lines, DiffLine{Kind: DiffHunk, Spans: []Span{{Text: hdr, Role: RoleHeading, Bold: true}}, Raw: hdr})
	for i, clean := range cleanLines {
		var spans []Span
		if i < len(hl) && len(hl[i].Spans) > 0 {
			spans = sanitizeSpans(hl[i].Spans)
		} else if clean != "" {
			spans = []Span{{Text: clean, Role: RolePlain}}
		}
		out.Lines = append(out.Lines, DiffLine{
			Kind:    DiffAdd,
			NewLine: i + 1,
			Spans:   spans,
			Raw:     clean,
		})
	}
}

// buildGitDiffArgs constructs the safe, literal-pathspec git diff invocation.
func buildGitDiffArgs(out *DiffContent) []string {
	args := []string{
		"--literal-pathspecs",
		"--no-optional-locks", "-c", "core.fsmonitor=false",
		"-C", out.RepoRoot,
		"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--unified=3",
	}
	if out.Staged {
		args = append(args, "--cached")
	}
	args = append(args, "--")
	if out.OldPath != "" && out.OldPath != out.RelPath {
		args = append(args, out.OldPath)
	}
	args = append(args, out.RelPath)
	return args
}

func runGitUnifiedDiff(ctx context.Context, out *DiffContent) {
	gitCtx, cancel := context.WithTimeout(ctx, DiffTimeout)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", buildGitDiffArgs(out)...) //nolint:gosec // G204: fixed git binary and literal pathspecs
	cmd.WaitDelay = 200 * time.Millisecond
	buf := &diffCapBuffer{limit: MaxDiffBytes}
	cmd.Stdout = buf
	err := cmd.Run()
	if gitCtx.Err() != nil {
		out.Err = "git diff timed out"
		return
	}
	if errors.Is(err, exec.ErrNotFound) {
		out.Err = "git unavailable"
		return
	}
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		out.Err = "git diff failed"
		return
	}
	raw := buf.b.Bytes()
	out.Truncated = buf.cut
	if len(raw) == 0 {
		out.Summary = "No diff output"
		out.Lines = []DiffLine{{Kind: DiffMeta, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}, Raw: out.Summary}}
		return
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		out.Binary = true
		out.Summary = "Binary file differs"
		out.Lines = []DiffLine{{Kind: DiffMeta, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}, Raw: out.Summary}}
		return
	}
	parseUnifiedDiff(out, string(raw))
}

type diffCapBuffer struct {
	b     bytes.Buffer
	limit int
	cut   bool
}

func (c *diffCapBuffer) Write(p []byte) (int, error) {
	n := min(len(p), c.limit-c.b.Len())
	c.b.Write(p[:n])
	c.cut = c.cut || n < len(p)
	return len(p), nil
}

// splitDiffLinesStrictLF splits strictly on '\n' (never bare '\r') and drops
// the single trailing empty element produced by a terminating newline.
func splitDiffLinesStrictLF(raw string) []string {
	if raw == "" {
		return nil
	}
	trimmed := strings.TrimSuffix(raw, "\n")
	if trimmed == "" {
		return []string{""}
	}
	return strings.Split(trimmed, "\n")
}

// sanitizeDiffLineText replaces trailing/embedded CR visibly only when a lone
// CR is present inside diff content so CRLF-only diffs stay legible.
func sanitizeDiffLineText(s string) string {
	s = strings.TrimSuffix(s, "\r")
	return SanitizeControlAndTabs(s)
}

func isDiffHeaderBinary(ln string) bool {
	return strings.HasPrefix(ln, "GIT binary patch") ||
		(strings.HasPrefix(ln, "Binary files ") && strings.HasSuffix(strings.TrimSuffix(ln, "\r"), " differ"))
}

func isDiffFileBoundary(ln string) bool {
	return strings.HasPrefix(ln, "diff --git ") ||
		strings.HasPrefix(ln, "diff --cc ") ||
		strings.HasPrefix(ln, "diff --combined ")
}

func isDiffMetaHeader(ln string) bool {
	for _, pfx := range []string{"diff ", "rename ", "copy ", "new file", "deleted file", "old mode", "new mode", "similarity ", "dissimilarity "} {
		if strings.HasPrefix(ln, pfx) {
			return true
		}
	}
	return false
}

func parseUnifiedDiff(out *DiffContent, raw string) {
	lines := splitDiffLinesStrictLF(raw)
	st := &diffParseState{}
	for _, ln := range lines {
		if len(out.Lines) >= MaxDiffLines {
			out.Truncated = true
			break
		}
		if st.step(out, ln) {
			return
		}
	}
	if st.hasMixedLineEndings() {
		appendCRLFNote(out)
	}
	highlightDiffLines(out.RelPath, out.Lines)
	if len(out.Lines) == 0 {
		out.Summary = "No diff output"
		out.Lines = []DiffLine{{Kind: DiffMeta, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}, Raw: out.Summary}}
	}
}

type diffParseState struct {
	oldNo    int
	newNo    int
	inHunk   bool
	combined bool
	delCRLF  bool
	delLF    bool
	addCRLF  bool
	addLF    bool
}

func (st *diffParseState) step(out *DiffContent, ln string) (stop bool) {
	if isDiffFileBoundary(ln) {
		st.inHunk = false
		st.combined = strings.HasPrefix(ln, "diff --cc ") || strings.HasPrefix(ln, "diff --combined ")
		clean := sanitizeDiffLineText(ln)
		out.Lines = append(out.Lines, DiffLine{Kind: DiffMeta, Spans: []Span{{Text: clean, Role: RoleMuted}}, Raw: clean})
		return false
	}
	if !st.inHunk && isDiffHeaderBinary(ln) {
		out.Binary = true
		out.Summary = "Binary file differs"
		out.HunkIndices = nil
		out.Lines = []DiffLine{{Kind: DiffMeta, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}, Raw: out.Summary}}
		return true
	}
	if strings.HasPrefix(ln, "@@@ ") || strings.HasPrefix(ln, "@@ ") {
		st.enterHunk(out, ln)
		return false
	}
	if !st.inHunk {
		if isDiffMetaHeader(ln) {
			clean := sanitizeDiffLineText(ln)
			out.Lines = append(out.Lines, DiffLine{Kind: DiffMeta, Spans: []Span{{Text: clean, Role: RoleMuted}}, Raw: clean})
		}
		return false
	}
	st.recordLineEnding(ln)
	var dl DiffLine
	if st.combined {
		dl, st.oldNo, st.newNo = parseCombinedBodyLine(ln, st.oldNo, st.newNo)
	} else {
		dl, st.oldNo, st.newNo = parseHunkBodyLine(ln, st.oldNo, st.newNo)
	}
	out.Lines = append(out.Lines, dl)
	return false
}

func (st *diffParseState) hasMixedLineEndings() bool {
	return (st.delCRLF && st.addLF) || (st.delLF && st.addCRLF)
}

func (st *diffParseState) recordLineEnding(ln string) {
	if st.combined || ln == "" || (ln[0] != '+' && ln[0] != '-') {
		return
	}
	isCRLF := strings.HasSuffix(ln, "\r")
	if ln[0] == '-' {
		if isCRLF {
			st.delCRLF = true
		} else {
			st.delLF = true
		}
		return
	}
	if isCRLF {
		st.addCRLF = true
	} else {
		st.addLF = true
	}
}

func (st *diffParseState) enterHunk(out *DiffContent, ln string) {
	if strings.HasPrefix(ln, "@@@ ") {
		st.oldNo, st.newNo = parseCombinedHunkHeader(ln)
		st.combined = true
	} else {
		st.oldNo, st.newNo = parseHunkHeader(ln)
		st.combined = false
	}
	st.inHunk = true
	clean := sanitizeDiffLineText(ln)
	out.HunkIndices = append(out.HunkIndices, len(out.Lines))
	out.Lines = append(out.Lines, DiffLine{Kind: DiffHunk, Spans: []Span{{Text: clean, Role: RoleHeading, Bold: true}}, Raw: clean})
}

func appendCRLFNote(out *DiffContent) {
	note := "Note: line ending difference (CRLF/CR)"
	out.Lines = append([]DiffLine{{Kind: DiffMeta, Spans: []Span{{Text: note, Role: RoleMuted}}, Raw: note}}, out.Lines...)
	for i := range out.HunkIndices {
		out.HunkIndices[i]++
	}
}

func parseHunkBodyLine(ln string, oldNo, newNo int) (dl DiffLine, nextOld, nextNew int) {
	if ln == "" {
		return DiffLine{Kind: DiffContext, OldLine: oldNo, NewLine: newNo}, oldNo + 1, newNo + 1
	}
	crSuffix := ""
	if strings.HasSuffix(ln, "\r") {
		ln = strings.TrimSuffix(ln, "\r")
		crSuffix = "␍"
	}
	switch ln[0] {
	case '+':
		clean := SanitizeControlAndTabs(ln[1:]) + crSuffix
		return DiffLine{Kind: DiffAdd, NewLine: newNo, Spans: []Span{{Text: clean, Role: RolePlain}}, Raw: clean}, oldNo, newNo + 1
	case '-':
		clean := SanitizeControlAndTabs(ln[1:]) + crSuffix
		return DiffLine{Kind: DiffDel, OldLine: oldNo, Spans: []Span{{Text: clean, Role: RolePlain}}, Raw: clean}, oldNo + 1, newNo
	case ' ':
		clean := SanitizeControlAndTabs(ln[1:]) + crSuffix
		return DiffLine{Kind: DiffContext, OldLine: oldNo, NewLine: newNo, Spans: []Span{{Text: clean, Role: RolePlain}}, Raw: clean}, oldNo + 1, newNo + 1
	default:
		clean := SanitizeControlAndTabs(ln)
		return DiffLine{Kind: DiffMeta, Spans: []Span{{Text: clean, Role: RoleMuted}}, Raw: clean}, oldNo, newNo
	}
}

func isCombinedPrefix(ch byte) bool {
	return ch == '+' || ch == '-' || ch == ' '
}

func combinedLineKind(p0, p1 byte) DiffLineKind {
	switch {
	case p0 == '+' || p1 == '+':
		return DiffAdd
	case p0 == '-' || p1 == '-':
		return DiffDel
	default:
		return DiffContext
	}
}

func parseCombinedBodyLine(ln string, oldNo, newNo int) (dl DiffLine, nextOld, nextNew int) {
	if len(ln) < 2 {
		return DiffLine{Kind: DiffContext, OldLine: oldNo, NewLine: newNo}, oldNo + 1, newNo + 1
	}
	crSuffix := ""
	if strings.HasSuffix(ln, "\r") {
		ln = strings.TrimSuffix(ln, "\r")
		crSuffix = "␍"
	}
	p0, p1 := ln[0], ln[1]
	if !isCombinedPrefix(p0) || !isCombinedPrefix(p1) {
		clean := SanitizeControlAndTabs(ln)
		return DiffLine{Kind: DiffMeta, Spans: []Span{{Text: clean, Role: RoleMuted}}, Raw: clean}, oldNo, newNo
	}
	clean := SanitizeControlAndTabs(ln[2:]) + crSuffix
	oldVal, newVal := 0, 0
	nextOld, nextNew = oldNo, newNo
	if p0 == '-' || (p0 == ' ' && p1 != '-') {
		oldVal, nextOld = oldNo, oldNo+1
	}
	if p0 != '-' && p1 != '-' {
		newVal, nextNew = newNo, newNo+1
	}
	return DiffLine{Kind: combinedLineKind(p0, p1), OldLine: oldVal, NewLine: newVal, Spans: []Span{{Text: clean, Role: RolePlain}}, Raw: clean}, nextOld, nextNew
}

func parseHunkHeader(line string) (oldStart, newStart int) {
	// Format: @@ -oldStart[,oldCount] +newStart[,newCount] @@
	rest, ok := strings.CutPrefix(line, "@@ ")
	if !ok {
		return 1, 1
	}
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return 1, 1
	}
	oldStart = parseHunkRangeStart(fields[0], '-')
	newStart = parseHunkRangeStart(fields[1], '+')
	return oldStart, newStart
}

func parseCombinedHunkHeader(line string) (oldStart, newStart int) {
	// Format: @@@ -a,b -c,d +newStart,newCount @@@
	rest, ok := strings.CutPrefix(line, "@@@ ")
	if !ok {
		return 1, 1
	}
	fields := strings.Fields(rest)
	oldStart, newStart = 1, 1
	hasOld := false
	for _, f := range fields {
		if f == "@@@" {
			break
		}
		if strings.HasPrefix(f, "+") {
			newStart = parseHunkRangeStart(f, '+')
		} else if !hasOld && strings.HasPrefix(f, "-") {
			oldStart = parseHunkRangeStart(f, '-')
			hasOld = true
		}
	}
	return oldStart, newStart
}

func parseHunkRangeStart(tok string, prefix byte) int {
	if len(tok) < 2 || tok[0] != prefix {
		return 1
	}
	num, _, _ := strings.Cut(tok[1:], ",")
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 {
		return 1
	}
	return n
}

func highlightDiffLines(relPath string, lines []DiffLine) {
	var body strings.Builder
	var idxs []int
	for i := range lines {
		if lines[i].Kind == DiffAdd || lines[i].Kind == DiffDel || lines[i].Kind == DiffContext {
			if len(idxs) > 0 {
				body.WriteByte('\n')
			}
			body.WriteString(lines[i].Raw)
			idxs = append(idxs, i)
		}
	}
	if len(idxs) == 0 {
		return
	}
	hl := HighlightCode(relPath, body.String())
	for pos, lineIdx := range idxs {
		if pos < len(hl) && len(hl[pos].Spans) > 0 {
			lines[lineIdx].Spans = sanitizeSpans(hl[pos].Spans)
		}
	}
}

func sanitizeSpans(spans []Span) []Span {
	out := make([]Span, len(spans))
	for i := range spans {
		sp := spans[i]
		sp.Text = SanitizeControlAndTabs(sp.Text)
		out[i] = sp
	}
	return out
}
