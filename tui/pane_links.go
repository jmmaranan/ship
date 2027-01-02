package tui

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/preview"
	"github.com/jmmaranan/ship/vt"
)

const (
	osDarwin          = "darwin"
	paneLinkIOTimeout = 150 * time.Millisecond
)

type linkTargetKind uint8

const (
	linkTargetNone linkTargetKind = iota
	linkTargetURL
	linkTargetFile
	linkTargetUnsupported
)

type parsedLinkTarget struct {
	kind         linkTargetKind
	raw          string
	line         int
	explicitFile bool
}

func isPaneLinkClick(m uv.Mouse) bool {
	if m.Button != uv.MouseLeft {
		return false
	}
	return m.Mod&^(uv.ModCapsLock|uv.ModNumLock) == uv.ModCtrl
}

func parseLinkTarget(link vt.DetectedLink) parsedLinkTarget {
	switch link.Kind {
	case vt.LinkURL:
		return parsedLinkTarget{kind: linkTargetURL, raw: link.Target}
	case vt.LinkOSC8:
		return parseOSC8LinkTarget(link.Target)
	case vt.LinkFileLine, vt.LinkFilePath:
		p, line := splitFilePathLine(link.Target)
		if p == "" {
			return parsedLinkTarget{kind: linkTargetNone}
		}
		return parsedLinkTarget{kind: linkTargetFile, raw: p, line: line}
	default:
		return parsedLinkTarget{kind: linkTargetNone}
	}
}

func parseOSC8LinkTarget(raw string) parsedLinkTarget {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return parsedLinkTarget{kind: linkTargetUnsupported, raw: raw}
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Hostname() == "" {
			return parsedLinkTarget{kind: linkTargetUnsupported, raw: raw}
		}
		return parsedLinkTarget{kind: linkTargetURL, raw: raw}
	case "file":
		if !isLocalURLHost(u.Hostname()) || u.Path == "" {
			return parsedLinkTarget{kind: linkTargetUnsupported, raw: raw}
		}
		return parsedLinkTarget{kind: linkTargetFile, raw: u.Path, line: parseFragmentLine(u.Fragment), explicitFile: true}
	default:
		return parsedLinkTarget{kind: linkTargetUnsupported, raw: raw}
	}
}

func parseFragmentLine(frag string) int {
	frag = strings.TrimPrefix(frag, "#")
	if !strings.HasPrefix(frag, "L") {
		return 0
	}
	rest := frag[1:]
	if dash := strings.IndexByte(rest, '-'); dash >= 0 {
		rest = rest[:dash]
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func splitFilePathLine(s string) (filePath string, line int) {
	if s == "" {
		return "", 0
	}
	if hash := strings.IndexByte(s, '#'); hash >= 0 {
		if ln := parseFragmentLine(s[hash+1:]); ln > 0 {
			return s[:hash], ln
		}
	}
	if p, ln, ok := splitColonLineCol(s); ok {
		return p, ln
	}
	return s, 0
}

func splitColonLineCol(s string) (filePath string, line int, ok bool) {
	last := strings.LastIndexByte(s, ':')
	if last <= 0 || last >= len(s)-1 {
		return s, 0, false
	}
	tail := s[last+1:]
	if !isAllASCIIDigits(tail) {
		return s, 0, false
	}
	base := s[:last]
	if prev := strings.LastIndexByte(base, ':'); prev > 0 && prev < len(base)-1 && isAllASCIIDigits(base[prev+1:]) {
		ln, err := strconv.Atoi(base[prev+1:])
		if err == nil && ln > 0 {
			return base[:prev], ln, true
		}
	}
	ln, err := strconv.Atoi(tail)
	if err != nil || ln <= 0 {
		return s, 0, false
	}
	return base, ln, true
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func tryOpenPaneLink(rt *paneRuntime, absRow, col int) bool {
	if rt == nil || rt.vt == nil || rt.app == nil {
		return false
	}
	link, ok := rt.vt.LinkAt(absRow, col)
	if !ok {
		return false
	}
	target := parseLinkTarget(link)
	switch target.kind {
	case linkTargetUnsupported:
		focusLinkPane(rt)
		rt.app.showToastNow("Unsupported link scheme", true)
		return true
	case linkTargetURL:
		return openPaneURL(rt, target.raw)
	case linkTargetFile:
		return openPaneFile(rt, target)
	default:
		return false
	}
}

func focusLinkPane(rt *paneRuntime) {
	rt.app.panels.stopInlineEditing()
	rt.app.panels.focus = panelNone
	rt.app.focusOrMountTerminal(rt.addr)
}

func openPaneURL(rt *paneRuntime, rawURL string) bool {
	a := rt.app
	focusLinkPane(rt)
	name, args, err := preview.BuildOpenURLCommand(rawURL)
	if err != nil {
		a.showToastNow("Open failed: "+err.Error(), true)
		return true
	}
	msg := "Opened URL"
	if u, perr := url.Parse(rawURL); perr == nil && u.Hostname() != "" {
		msg = "Opened " + u.Hostname()
	}
	launchLinkExternal(&a.panels.drawer.viewer, a.showToastNow, name, args, msg)
	return true
}

func openPaneFile(rt *paneRuntime, target parsedLinkTarget) bool {
	a := rt.app
	machine, _ := ship.SplitAddr(rt.addr)
	if machine != "" {
		if !target.explicitFile {
			return false
		}
		focusLinkPane(rt)
		a.showToastNow("Cannot open remote file path locally", true)
		return true
	}
	cwd := paneLocalCwd(rt)
	absPath, ok := resolveLocalLinkPath(cwd, target.raw)
	if !ok {
		return false
	}
	info, err := statWithTimeout(absPath, paneLinkIOTimeout)
	if err != nil {
		return false
	}
	focusLinkPane(rt)
	if cwd != "" && !info.IsDir() {
		if rel, inside := relWithinDir(cwd, absPath); inside {
			openWorkspaceFileLink(&a.panels, cwd, filepath.ToSlash(rel), target.line, a.isMobile())
			return true
		}
	}
	openPath, isDir, msg := externalSafeTarget(absPath, info)
	name, args, err := preview.BuildOpenExternalCommand(openPath, isDir)
	if err != nil {
		a.showToastNow("Open failed: "+err.Error(), true)
		return true
	}
	launchLinkExternal(&a.panels.drawer.viewer, a.showToastNow, name, args, msg)
	return true
}

func externalSafeTarget(absPath string, info os.FileInfo) (target string, isDir bool, toast string) {
	realPath := evalSymlinksWithTimeout(absPath, paneLinkIOTimeout)
	launcher := isLauncherBundleExt(absPath) || isLauncherBundleExt(realPath)
	if !launcher && (info.IsDir() || info.Mode()&0o111 == 0) {
		return realPath, info.IsDir(), "Opened " + realPath
	}
	dir := filepath.Dir(realPath)
	for isLauncherBundleExt(dir) {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return dir, true, "Opened folder for " + realPath
}

func isLauncherBundleExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".app", ".command", ".tool", ".terminal", ".desktop", ".jar", ".sh", ".bat", ".cmd", ".exe", ".pkg", ".dmg", ".appimage", ".workflow", ".inetloc", ".webloc", ".scpt", ".msi":
		return true
	default:
		return false
	}
}

func statWithTimeout(p string, timeout time.Duration) (os.FileInfo, error) {
	type res struct {
		info os.FileInfo
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		info, err := os.Stat(p)
		ch <- res{info: info, err: err}
	}()
	tmr := time.NewTimer(timeout)
	defer tmr.Stop()
	select {
	case r := <-ch:
		return r.info, r.err
	case <-tmr.C:
		return nil, os.ErrDeadlineExceeded
	}
}

func evalSymlinksWithTimeout(p string, timeout time.Duration) string {
	ch := make(chan string, 1)
	go func() {
		if realPath, err := filepath.EvalSymlinks(p); err == nil {
			ch <- realPath
			return
		}
		ch <- filepath.Clean(p)
	}()
	tmr := time.NewTimer(timeout)
	defer tmr.Stop()
	select {
	case s := <-ch:
		return s
	case <-tmr.C:
		return filepath.Clean(p)
	}
}

func paneLocalCwd(rt *paneRuntime) string {
	if c := localReportedCwd(rt.vt.ReportedCwd()); c != "" {
		return c
	}
	if term, ok := rt.app.session.Terminal(rt.addr); ok {
		return term.EffectiveCwd()
	}
	return ""
}

func resolveLocalLinkPath(cwd, rawPath string) (string, bool) {
	if rawPath == "" || strings.ContainsRune(rawPath, 0) {
		return "", false
	}
	p := rawPath
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		p = filepath.Join(home, p[2:])
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), true
	}
	if cwd == "" {
		return "", false
	}
	return filepath.Clean(filepath.Join(cwd, p)), true
}

func relWithinDir(cwd, absPath string) (string, bool) {
	realCwd := evalSymlinksWithTimeout(cwd, paneLinkIOTimeout)
	realAbs := evalSymlinksWithTimeout(absPath, paneLinkIOTimeout)
	rel, err := filepath.Rel(realCwd, realAbs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

func openWorkspaceFileLink(p *panelState, cwd, slashRel string, line int, mobile bool) {
	d := &p.drawer
	if !mobile {
		p.drawerOpen = true
		p.filesFolded = false
	}
	if d.cwd != cwd {
		d.maybeRefresh()
	}
	if !mobile {
		if d.expanded == nil {
			d.expanded = make(map[string]bool)
		}
		clean := path.Clean(slashRel)
		parts := strings.Split(clean, "/")
		for i := 1; i < len(parts); i++ {
			d.expanded[strings.Join(parts[:i], "/")] = true
		}
		d.refreshFilesAsync(clean, clean+" (not in list)", true, true)
	}
	d.viewer.openPath(cwd, slashRel, true)
	if line > 0 {
		d.viewer.ensureCache().pendingLine = line
	}
}

func launchLinkExternal(v *fileViewerState, toastFn func(string, bool), name string, args []string, okMsg string) {
	if v.openExternalFn != nil {
		if err := v.openExternalFn(name, args); err != nil {
			toastFn("Open failed: "+err.Error(), true)
			return
		}
		toastFn(okMsg, false)
		return
	}
	cmd := exec.CommandContext(context.Background(), name, args...) //nolint:gosec // G204: validated URL/path, no shell
	preview.SetDetached(cmd)
	if err := cmd.Start(); err != nil {
		toastFn("Open failed: "+err.Error(), true)
		return
	}
	go func() { _ = cmd.Wait() }()
	toastFn(okMsg, false)
}

func applyViewerPendingLine(v *fileViewerState) {
	if v.cache == nil || v.cache.pendingLine <= 0 || v.content == nil {
		return
	}
	line := v.cache.pendingLine
	v.cache.pendingLine = 0
	if v.content.HasRendered && !v.sourceMode {
		v.sourceMode = true
	}
	lines := v.activeLines(v.contentWrapWidth())
	if len(lines) == 0 {
		return
	}
	idx := len(lines) - 1
	for i := range lines {
		if lines[i].OrigLine >= line {
			idx = i
			break
		}
	}
	if lines[0].OrigLine == 0 && line <= len(lines) && idx == len(lines)-1 && lines[idx].OrigLine == 0 {
		idx = max(0, min(line-1, len(lines)-1))
	}
	v.cursor = idx
	vis := max(1, v.lastVisible)
	v.scroll = clampScroll(max(0, idx-vis/3), len(lines), vis)
}

func applyRevealFocus(p *panelState, mobile, keepFocus bool) {
	if !mobile {
		p.filesFolded = false
	}
	if !keepFocus {
		p.focus = panelFiles
	}
}
