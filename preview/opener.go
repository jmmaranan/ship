package preview

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// SplitEditorCommand tokenizes an editor command string (e.g. $VISUAL / $EDITOR)
// respecting single/double quotes and backslash escapes without invoking a shell.
func SplitEditorCommand(raw string) []string {
	var args []string
	var cur strings.Builder
	inToken := false
	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if escaped {
			cur.WriteByte(ch)
			inToken = true
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
			inToken = true
		case ch == '"' && !inSingle:
			inDouble = !inDouble
			inToken = true
		case (ch == ' ' || ch == '\t') && !inSingle && !inDouble:
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args
}

// DefaultEditorArgv resolves the user's preferred terminal editor command.
// Order: $VISUAL -> $EDITOR -> omarchy-launch-editor --inline -> nvim -> vim -> nano -> vi.
func DefaultEditorArgv() []string {
	for _, env := range []string{"VISUAL", "EDITOR"} {
		if val := strings.TrimSpace(os.Getenv(env)); val != "" {
			if parts := SplitEditorCommand(val); len(parts) > 0 {
				return parts
			}
		}
	}
	if p, err := exec.LookPath("omarchy-launch-editor"); err == nil {
		return []string{p, "--inline"}
	}
	for _, ed := range []string{"nvim", "vim", "nano", "vi"} {
		if p, err := exec.LookPath(ed); err == nil {
			return []string{p}
		}
	}
	return nil
}

// BuildEditorArgv constructs an exec-safe argv opening filePath (at optional
// 1-based line) with editorParts, prefixing relative names starting with '-' or
// '+' with "./" and avoiding shell interpolation.
func BuildEditorArgv(editorParts []string, filePath string, line int) ([]string, error) {
	if len(editorParts) == 0 {
		return nil, errors.New("no terminal editor found")
	}
	if filePath == "" || strings.ContainsRune(filePath, 0) {
		return nil, errors.New("invalid file path")
	}
	safePath := filePath
	if !filepath.IsAbs(safePath) && (strings.HasPrefix(safePath, "-") || strings.HasPrefix(safePath, "+")) {
		safePath = "./" + safePath
	}
	argv := make([]string, 0, len(editorParts)+2)
	argv = append(argv, editorParts...)
	if line > 0 && supportsPlusLine(filepath.Base(editorParts[0])) {
		argv = append(argv, "+"+strconv.Itoa(line))
	}
	argv = append(argv, safePath)
	return argv, nil
}

func supportsPlusLine(base string) bool {
	switch strings.ToLower(base) {
	case "nvim", "vim", "vi", "nano", "less", "kak", "hx", "micro":
		return true
	default:
		return false
	}
}

const cmdOpen = "open"

// BuildOpenExternalCommand builds a detached OS opener command for absPath
// without shell interpolation.
func BuildOpenExternalCommand(absPath string, _ bool) (name string, args []string, err error) {
	if absPath == "" || strings.ContainsRune(absPath, 0) {
		return "", nil, errors.New("invalid path")
	}
	safePath := absPath
	if !filepath.IsAbs(safePath) && strings.HasPrefix(safePath, "-") {
		safePath = "./" + safePath
	}
	if runtime.GOOS == "darwin" {
		return cmdOpen, []string{"--", safePath}, nil
	}
	if p, err := exec.LookPath("xdg-open"); err == nil {
		return p, []string{safePath}, nil
	}
	if p, err := exec.LookPath("gio"); err == nil {
		return p, []string{cmdOpen, "--", safePath}, nil
	}
	return "", nil, errors.New("no OS opener found (xdg-open/gio)")
}

// BuildOpenURLCommand builds a detached OS opener command for an http/https URL
// without shell interpolation, rejecting unsafe schemes and control/bidi runes.
func BuildOpenURLCommand(rawURL string) (name string, args []string, err error) {
	if rawURL == "" || strings.HasPrefix(rawURL, "-") || hasUnsafeURLRune(rawURL) {
		return "", nil, errors.New("invalid URL")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return "", nil, errors.New("invalid URL")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "", nil, errors.New("unsupported URL scheme")
	}
	if runtime.GOOS == "darwin" {
		return cmdOpen, []string{"--", rawURL}, nil
	}
	if p, err := exec.LookPath("xdg-open"); err == nil {
		return p, []string{rawURL}, nil
	}
	if p, err := exec.LookPath("gio"); err == nil {
		return p, []string{cmdOpen, "--", rawURL}, nil
	}
	return "", nil, errors.New("no OS opener found (xdg-open/gio)")
}

func hasUnsafeURLRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return true
		}
		if (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200e || r == 0x200f || r == 0x061c {
			return true
		}
	}
	return false
}

// BuildBrowserCommand resolves terminal-browser for opening local HTML files.
func BuildBrowserCommand(absPath string) (name string, args []string, ok bool) {
	if absPath == "" || strings.ContainsRune(absPath, 0) {
		return "", nil, false
	}
	p, err := exec.LookPath("terminal-browser")
	if err != nil {
		return "", nil, false
	}
	return p, []string{cmdOpen, absPath}, true
}
