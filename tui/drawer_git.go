package tui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	maxDrawerFiles    = 200
	maxDirScan        = 5000
	maxDrawerChanges  = 200
	maxGitStatusBytes = 128 << 10
	gitStatusTimeout  = 2 * time.Second
)

type drawerFileEntry struct {
	relPath string
	name    string
	depth   int
	isDir   bool
}

type drawerChangeEntry struct {
	xy          string
	code        string
	path        string
	oldPath     string
	hasStaged   bool
	hasUnstaged bool
}

func readDrawerFiles(cwd string, expanded map[string]bool) (files []drawerFileEntry, errMsg string) {
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, "(unreadable directory)"
	}
	defer func() { _ = root.Close() }()

	var out []drawerFileEntry
	appendDirEntries(root, ".", 0, expanded, &out)
	return out, ""
}

func appendDirEntries(root *os.Root, relDir string, depth int, expanded map[string]bool, out *[]drawerFileEntry) {
	if len(*out) >= maxDrawerFiles || depth > 4 {
		return
	}
	f, err := root.Open(relDir)
	if err != nil {
		return
	}
	entries, err := f.ReadDir(maxDirScan) // sort a big folder before cutting it to maxDrawerFiles
	_ = f.Close()
	if err != nil {
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].IsDir(), entries[j].IsDir()
		if di != dj {
			return di
		}
		return entries[i].Name() < entries[j].Name()
	})
	for _, ent := range entries {
		if len(*out) >= maxDrawerFiles {
			return
		}
		name := ent.Name()
		if name == ".git" {
			continue
		}
		rel := name
		if relDir != "." {
			rel = path.Join(relDir, name)
		}
		isDir := ent.IsDir()
		*out = append(*out, drawerFileEntry{relPath: rel, name: name, depth: depth, isDir: isDir})
		if isDir && expanded[rel] {
			appendDirEntries(root, rel, depth+1, expanded, out)
		}
	}
}

type drawerGitSnapshot struct {
	branch   string
	repoRoot string
	prefix   string
	changes  []drawerChangeEntry
	errMsg   string
}

func readDrawerGitStatus(ctx context.Context, cwd string) drawerGitSnapshot {
	return readDrawerGitStatusWithCache(ctx, cwd, "", "")
}

func readDrawerGitStatusWithCache(ctx context.Context, cwd, cachedRoot, cachedPrefix string) drawerGitSnapshot {
	gitCtx, cancel := context.WithTimeout(ctx, gitStatusTimeout)
	defer cancel()
	// Never let a repository's own config start programs, never take index.lock, and use
	// NUL-separated names with -uall so untracked files inside new folders are discovered.
	cmd := exec.CommandContext(gitCtx, "git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", cwd, "status", "--porcelain=v1", "-b", "-z", "-uall") //nolint:gosec // G204: fixed git binary with local workspace cwd
	cmd.WaitDelay = 200 * time.Millisecond                                                                                                                     // a grandchild holding the pipe must not block quit
	out := &cappedBuffer{limit: maxGitStatusBytes}
	cmd.Stdout = out
	err := cmd.Run()
	switch {
	case gitCtx.Err() != nil:
		return drawerGitSnapshot{errMsg: "(git status timed out)"}
	case errors.Is(err, exec.ErrNotFound):
		return drawerGitSnapshot{errMsg: "(git unavailable)"}
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return drawerGitSnapshot{errMsg: "(not a git repository)"}
	}
	branch, changes, errMsg := parseGitPorcelain(out.whole())
	repoRoot, prefix := cachedRoot, cachedPrefix
	if !canReuseGitRoot(cwd, repoRoot) {
		repoRoot, prefix = readDrawerGitRootAndPrefix(gitCtx, cwd)
	}
	return drawerGitSnapshot{
		branch:   branch,
		repoRoot: repoRoot,
		prefix:   prefix,
		changes:  changes,
		errMsg:   errMsg,
	}
}

func canReuseGitRoot(cwd, cachedRoot string) bool {
	if cachedRoot == "" || !gitRootValid(cachedRoot) {
		return false
	}
	resolvedCwd := cwd
	if eval, err := filepath.EvalSymlinks(cwd); err == nil {
		resolvedCwd = eval
	}
	resolvedRoot := cachedRoot
	if eval, err := filepath.EvalSymlinks(cachedRoot); err == nil {
		resolvedRoot = eval
	}
	cleanCwd := filepath.Clean(resolvedCwd)
	cleanRoot := filepath.Clean(resolvedRoot)
	if cleanCwd == cleanRoot {
		return true
	}
	rel, err := filepath.Rel(cleanRoot, cleanCwd)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	for dir := cleanCwd; dir != cleanRoot; {
		if gitRootValid(dir) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	return true
}

func gitRootValid(repoRoot string) bool {
	if repoRoot == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(repoRoot, ".git"))
	return err == nil
}

func readDrawerGitRootAndPrefix(ctx context.Context, cwd string) (repoRoot, prefix string) {
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", cwd, "rev-parse", "--show-toplevel", "--show-prefix") //nolint:gosec // G204: fixed git binary with local workspace cwd
	cmd.WaitDelay = 200 * time.Millisecond
	out := &cappedBuffer{limit: 4096}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return "", ""
	}
	raw := strings.TrimRight(out.b.String(), "\r\n")
	if raw == "" {
		return "", ""
	}
	parts := strings.SplitN(raw, "\n", 2)
	repoRoot = strings.TrimRight(parts[0], "\r")
	if len(parts) == 2 {
		prefix = strings.TrimRight(parts[1], "\r")
	}
	return repoRoot, prefix
}

// cappedBuffer keeps the first limit bytes and discards the rest, so git never blocks on a full pipe.
type cappedBuffer struct {
	b     bytes.Buffer
	limit int
	cut   bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	n := min(len(p), c.limit-c.b.Len())
	c.b.Write(p[:n])
	c.cut = c.cut || n < len(p)
	return len(p), nil
}

// whole returns the kept bytes without a half-written last record.
func (c *cappedBuffer) whole() []byte {
	b := c.b.Bytes()
	if c.cut {
		b = b[:bytes.LastIndexByte(b, 0)+1]
	}
	return b
}

func parseGitPorcelain(raw []byte) (branch string, changes []drawerChangeEntry, errMsg string) {
	recs := strings.Split(string(raw), "\x00")
	for i := 0; i < len(recs); i++ {
		line := recs[i]
		if b, ok := strings.CutPrefix(line, "## "); ok {
			b, _, _ = strings.Cut(b, "...")
			branch = strings.TrimSpace(b)
			continue
		}
		if len(line) < 4 {
			continue
		}
		xy := line[:2]
		code := strings.TrimSpace(xy)
		oldPath := ""
		if strings.ContainsAny(code, "RC") {
			if i+1 < len(recs) {
				oldPath = recs[i+1]
			}
			i++ // the next record is the old name
		}
		if len(changes) < maxDrawerChanges {
			changes = append(changes, drawerChangeEntry{
				xy:          xy,
				code:        code,
				path:        line[3:],
				oldPath:     oldPath,
				hasStaged:   xy[0] != ' ' && xy[0] != '?',
				hasUnstaged: xy[1] != ' ',
			})
		}
	}
	return branch, changes, ""
}
