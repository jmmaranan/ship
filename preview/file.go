// Package preview provides confined, UI-free workspace file reading,
// Markdown/HTML rendering, syntax highlighting, safe image loading/scaling,
// grapheme-aware soft wrapping, and safe editor/OS-opener command builders.
package preview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// MaxTextBytes caps raw text reads to protect memory and frame latency.
	MaxTextBytes = 256 << 10
	// MaxTextLines caps rendered/source lines emitted for a single file.
	MaxTextLines = 4000
	// MaxImageBytes caps image file reads before decoding.
	MaxImageBytes = 10 << 20
	// MaxImageDim caps image width and height before decoding pixels.
	MaxImageDim = 8192
	// MaxImagePixels caps total decoded pixel count (16 MP) to prevent OOM on 16-bit images.
	MaxImagePixels = 16_777_216

	binaryScanBytes = 8192
	maxDirEntries   = 500
)

// ReadOptions configures async workspace file loading and Markdown rendering.
type ReadOptions struct {
	ImgMaxPxW int
	ImgMaxPxH int
	MDWidth   int
	MDDark    bool
}

// FileKind classifies a previewed workspace entry.
type FileKind uint8

// Supported preview entry kinds.
const (
	KindText FileKind = iota
	KindCode
	KindMarkdown
	KindHTML
	KindImage
	KindBinary
	KindDir
)

// Role identifies semantic styling mapped by the TUI layer onto the active palette.
type Role uint8

// Semantic token and markup styling roles.
const (
	RolePlain Role = iota
	RoleMuted
	RoleHeading
	RoleBold
	RoleItalic
	RoleCode
	RoleCodeBlock
	RoleLink
	RoleQuote
	RoleBorder
	RoleTaskDone
	RoleTaskOpen
	RoleKeyword
	RoleString
	RoleComment
	RoleNumber
	RoleType
	RoleFunc
	RoleOperator
	RoleTag
	RoleAttr
	RoleError
)

// Span is a styled slice of text inside a StyledLine.
type Span struct {
	Text      string
	Role      Role
	Fg        color.Color
	Bg        color.Color
	Bold      bool
	Italic    bool
	Strike    bool
	Underline bool
}

// StyledLine represents one visual or source line of preview output.
// SourceLine is 1-based for first visual rows and 0 on soft-wrapped continuations.
// OrigLine always preserves the 1-based source line number for range referencing.
type StyledLine struct {
	SourceLine int
	OrigLine   int
	Spans      []Span
}

// Content holds a loaded workspace file or directory preview.
type Content struct {
	RelPath        string
	AbsPath        string
	Name           string
	Kind           FileKind
	Size           int64
	Lines          int
	Truncated      bool
	Binary         bool
	Summary        string
	StyledLines    []StyledLine
	SourceLines    []StyledLine
	RawMarkdown    string
	HasRendered    bool
	RenderTimedOut bool
	Image          *ImageData
	Err            string
}

// ValidateRefPath rejects filenames containing ASCII control chars (< 0x20 or 0x7f)
// or Unicode C1 control chars (U+0080..U+009F) so '@' references cannot inject commands.
func ValidateRefPath(relPath string) error {
	for _, r := range relPath {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return errors.New("path contains control character")
		}
	}
	return nil
}

// ConfinedPath validates relPath strictly under cwd using os.OpenRoot and
// Lstat on every path component (rejecting symlinks, dangling links, traversal,
// absolute paths, FIFOs, devices, and sockets). When allowDir is false, only
// regular files are accepted; when true, regular files and directories are allowed.
func ConfinedPath(cwd, relPath string, allowDir bool) (cleanRel, absPath string, err error) {
	if cwd == "" {
		return "", "", errors.New("workspace folder is empty")
	}
	if relPath == "" {
		return "", "", errors.New("path is empty")
	}
	if strings.ContainsRune(relPath, 0) {
		return "", "", errors.New("path contains NUL byte")
	}
	if filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") {
		return "", "", errors.New("absolute paths are not allowed")
	}
	cleanRel = path.Clean(filepath.ToSlash(relPath))
	if cleanRel == ".." || strings.HasPrefix(cleanRel, "../") {
		return "", "", errors.New("path escapes workspace")
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return "", "", err
	}
	root, err := os.OpenRoot(absCwd)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = root.Close() }()

	info, err := checkNoSymlinkChain(root, cleanRel)
	if err != nil {
		return "", "", err
	}
	if err := checkAllowedMode(info.Mode(), allowDir); err != nil {
		return "", "", err
	}
	return cleanRel, filepath.Join(absCwd, filepath.FromSlash(cleanRel)), nil
}

func checkNoSymlinkChain(root *os.Root, cleanRel string) (fs.FileInfo, error) {
	if cleanRel == "." {
		return root.Lstat(".")
	}
	parts := strings.Split(cleanRel, "/")
	cur := ""
	var info fs.FileInfo
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur += "/" + seg
		}
		st, err := root.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("symlink not followed")
		}
		info = st
	}
	if info == nil {
		return nil, errors.New("invalid path")
	}
	return info, nil
}

func checkAllowedMode(mode fs.FileMode, allowDir bool) error {
	if mode&os.ModeSymlink != 0 {
		return errors.New("symlink not followed")
	}
	if mode.IsRegular() {
		return nil
	}
	if allowDir && mode.IsDir() {
		return nil
	}
	if mode.IsDir() {
		return errors.New("path is a directory")
	}
	return errors.New("non-regular file rejected")
}

// ReadWorkspaceFile opens relPath strictly confined under cwd via os.OpenRoot
// and O_NOFOLLOW, returning a bounded preview Content structure.
func ReadWorkspaceFile(cwd, relPath string, imgMaxPxW, imgMaxPxH int) Content {
	return ReadWorkspaceFileWithOptions(context.Background(), cwd, relPath, ReadOptions{
		ImgMaxPxW: imgMaxPxW,
		ImgMaxPxH: imgMaxPxH,
		MDWidth:   80,
		MDDark:    true,
	})
}

// ReadWorkspaceFileWithOptions loads relPath confined under cwd with context
// cancellation and Markdown rendering width/polarity options.
func ReadWorkspaceFileWithOptions(ctx context.Context, cwd, relPath string, opts ReadOptions) Content {
	if ctx != nil && ctx.Err() != nil {
		return Content{RelPath: relPath, Name: path.Base(relPath), Err: ctx.Err().Error()}
	}
	cleanRel, absPath, err := ConfinedPath(cwd, relPath, true)
	if err != nil {
		return Content{RelPath: relPath, Name: path.Base(relPath), Err: err.Error()}
	}
	out := Content{
		RelPath: cleanRel,
		AbsPath: absPath,
		Name:    path.Base(cleanRel),
	}
	if cleanRel == "." {
		out.Name = filepath.Base(cwd)
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat(cleanRel)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	if err = checkAllowedMode(info.Mode(), true); err != nil {
		out.Err = err.Error()
		return out
	}
	out.Size = info.Size()
	if info.IsDir() {
		readDirSummary(root, &out)
		return out
	}
	f, err := root.OpenFile(cleanRel, os.O_RDONLY|openNoFollowFlag, 0)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	defer func() { _ = f.Close() }()
	if isImageExt(cleanRel) {
		readImageContent(ctx, f, &out, opts.ImgMaxPxW, opts.ImgMaxPxH)
		return out
	}
	readTextOrBinary(ctx, f, &out, opts)
	return out
}

func readDirSummary(root *os.Root, out *Content) {
	out.Kind = KindDir
	f, err := root.OpenFile(out.RelPath, os.O_RDONLY|openNoFollowFlag, 0)
	if err != nil {
		out.Err = err.Error()
		return
	}
	defer func() { _ = f.Close() }()

	entries, err := f.ReadDir(maxDirEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		out.Err = err.Error()
		return
	}
	summary, names := summarizeDirEntries(entries)
	out.Summary = summary
	lines := []StyledLine{
		{SourceLine: 1, OrigLine: 1, Spans: []Span{{Text: out.Name + "/", Role: RoleHeading, Bold: true}}},
		{SourceLine: 2, OrigLine: 2, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}},
		{SourceLine: 3, OrigLine: 3, Spans: []Span{{Text: out.RelPath, Role: RoleMuted}}},
	}
	if len(names) > 0 {
		lines = append(lines, StyledLine{SourceLine: 4, OrigLine: 4})
		for i, nm := range names {
			role := RolePlain
			if strings.HasSuffix(nm, "/") {
				role = RoleLink
			}
			ln := 5 + i
			lines = append(lines, StyledLine{SourceLine: ln, OrigLine: ln, Spans: []Span{{Text: nm, Role: role}}})
		}
	}
	out.StyledLines = lines
	out.SourceLines = lines
	out.Lines = len(lines)
}

func summarizeDirEntries(entries []fs.DirEntry) (summary string, names []string) {
	capped := len(entries) > maxDirEntries
	if capped {
		entries = entries[:maxDirEntries]
	}
	dirs, files := 0, 0
	names = make([]string, 0, min(len(entries), 16))
	for _, e := range entries {
		if e.IsDir() {
			dirs++
		} else {
			files++
		}
		if len(names) < 16 {
			suffix := ""
			if e.IsDir() {
				suffix = "/"
			}
			names = append(names, e.Name()+suffix)
		}
	}
	slices.Sort(names)
	suffix := ""
	if capped {
		suffix = "+"
	}
	return fmt.Sprintf("%d%s entries (%d dirs, %d files)", len(entries), suffix, dirs, files), names
}

func readImageContent(ctx context.Context, f *os.File, out *Content, maxPxW, maxPxH int) {
	out.Kind = KindImage
	if ctx != nil && ctx.Err() != nil {
		out.Err = ctx.Err().Error()
		return
	}
	img, err := LoadImage(f, out.Size, maxPxW, maxPxH)
	if err != nil {
		out.Err = err.Error()
		return
	}
	out.Image = img
	out.Summary = fmt.Sprintf("%s  %dx%d  %s", strings.ToUpper(img.Format), img.OrigW, img.OrigH, formatBytes(out.Size))
}

func readTextOrBinary(ctx context.Context, f *os.File, out *Content, opts ReadOptions) {
	raw, err := io.ReadAll(io.LimitReader(f, MaxTextBytes+1))
	if err != nil {
		out.Err = err.Error()
		return
	}
	if ctx != nil && ctx.Err() != nil {
		out.Err = ctx.Err().Error()
		return
	}
	if len(raw) > MaxTextBytes {
		raw = raw[:MaxTextBytes]
		out.Truncated = true
	}
	scan := raw
	if len(scan) > binaryScanBytes {
		scan = scan[:binaryScanBytes]
	}
	if bytes.IndexByte(scan, 0) >= 0 {
		setBinaryContent(out)
		return
	}

	text := normalizeNewlines(string(raw))
	srcLines, truncated := trimLines(text, MaxTextLines)
	if truncated {
		out.Truncated = true
	}
	out.Lines = len(srcLines)
	out.Kind = DetectKind(out.RelPath)
	joined := strings.Join(srcLines, "\n")
	out.SourceLines = HighlightCode(out.RelPath, joined)
	populateRenderedText(ctx, out, joined, opts)
}

func populateRenderedText(ctx context.Context, out *Content, joined string, opts ReadOptions) {
	mdW := opts.MDWidth
	if mdW <= 0 {
		mdW = 80
	}
	switch out.Kind {
	case KindMarkdown:
		out.HasRendered = true
		out.RawMarkdown = joined
		lines, err := RenderMarkdownWithTimeout(ctx, []byte(joined), mdW, opts.MDDark, true, 0)
		if err != nil {
			out.RenderTimedOut = errors.Is(err, ErrRenderTimeout) || errors.Is(err, ErrRenderTooComplex)
			out.StyledLines = out.SourceLines
			return
		}
		out.StyledLines = lines
	case KindHTML:
		var hitDepth bool
		out.RawMarkdown, hitDepth = HTMLToMarkdownWithStatus([]byte(joined))
		if hitDepth {
			out.HasRendered = false
			out.RawMarkdown = ""
			out.StyledLines = out.SourceLines
			return
		}
		if out.RawMarkdown == "" {
			out.HasRendered = true
			return
		}
		out.HasRendered = true
		lines, err := RenderMarkdownWithTimeout(ctx, []byte(out.RawMarkdown), mdW, opts.MDDark, false, 0)
		if err != nil {
			out.RenderTimedOut = errors.Is(err, ErrRenderTimeout) || errors.Is(err, ErrRenderTooComplex)
			out.StyledLines = out.SourceLines
			return
		}
		out.StyledLines = lines
	default:
		out.StyledLines = out.SourceLines
	}
}

func setBinaryContent(out *Content) {
	out.Kind = KindBinary
	out.Binary = true
	out.Summary = fmt.Sprintf("Binary file (%s)", formatBytes(out.Size))
	out.StyledLines = []StyledLine{
		{SourceLine: 1, OrigLine: 1, Spans: []Span{{Text: out.Name, Role: RoleHeading, Bold: true}}},
		{SourceLine: 2, OrigLine: 2, Spans: []Span{{Text: out.Summary, Role: RoleMuted}}},
	}
	out.SourceLines = out.StyledLines
	out.Lines = len(out.StyledLines)
}

// DetectKind returns the preview FileKind inferred from a path extension.
func DetectKind(relPath string) FileKind {
	switch strings.ToLower(path.Ext(relPath)) {
	case ".md", ".markdown", ".mdx":
		return KindMarkdown
	case ".html", ".htm":
		return KindHTML
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return KindImage
	case ".txt", ".log", ".env", "":
		return KindText
	default:
		return KindCode
	}
}

func isImageExt(relPath string) bool {
	return DetectKind(relPath) == KindImage
}

func normalizeNewlines(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func trimLines(text string, maxLines int) (lines []string, truncated bool) {
	if text == "" {
		return []string{}, false
	}
	lines = strings.Split(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > maxLines {
		return lines[:maxLines], true
	}
	return lines, false
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// IsNotExist reports whether err represents a missing workspace entry.
func IsNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}
