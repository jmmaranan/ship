//go:build e2e

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jmmaranan/ship"
	"github.com/jmmaranan/ship/hc"
)

var e2eSessionSeq atomic.Uint64

type e2eHarness struct {
	t              *testing.T
	tmpDir         string
	homeDir        string
	workDir        string
	rtDir          string
	stateDir       string
	artifactDir    string
	waylandDisplay string
	swaySock       string
	sessionName    string
	shipBin        string
	ghosttyConf    string
	shipCfgPath    string
	hcBin          string

	swayProc     *exec.Cmd
	kbdHoldProc  *exec.Cmd
	client       *hc.Client
	mu           sync.Mutex
	ghosttyProcs []*exec.Cmd
}

func resolveBinaryPath(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err == nil {
		return p, nil
	}
	if name == "hc" {
		if resolved, ok := hc.ResolveBinary("hc"); ok {
			return resolved, nil
		}
	}
	return "", err
}

func requireE2EBinaries(t *testing.T, names ...string) map[string]string {
	t.Helper()
	required := os.Getenv("SHIP_E2E_REQUIRED") == "1"
	out := make(map[string]string, len(names))
	for _, name := range names {
		p, err := resolveBinaryPath(name)
		if err != nil {
			if required {
				t.Fatalf("required E2E binary %q not found in PATH: %v", name, err)
			}
			t.Skipf("E2E binary %q not found in PATH; skipping", name)
		}
		out[name] = p
	}
	return out
}

func newE2EHarness(t *testing.T) *e2eHarness {
	t.Helper()
	bins := requireE2EBinaries(t, "sway", "swaymsg", "ghostty", "grim", "wtype", "hc")
	sweepDeadE2ERuns(bins["hc"])

	seq := e2eSessionSeq.Add(1)
	sessionName := fmt.Sprintf("ship2-e2e-%d-%d", os.Getpid(), seq)
	if !strings.HasPrefix(sessionName, "ship2-e2e-") || sessionName == "default" || sessionName == os.Getenv("HC_SESSION") {
		t.Fatalf("unsafe isolated session name %q", sessionName)
	}

	tmpDir := fmt.Sprintf("/tmp/s2e-%d-%d", os.Getpid(), seq)
	homeDir := filepath.Join(tmpDir, "home")
	rtDir := filepath.Join(tmpDir, "rt")
	stateDir := filepath.Join(homeDir, ".local", "state")
	for _, d := range []string{
		tmpDir,
		rtDir,
		homeDir,
		filepath.Join(homeDir, ".config"),
		filepath.Join(homeDir, ".local", "share"),
		stateDir,
		filepath.Join(homeDir, ".cache"),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("MkdirAll %s: %v", d, err)
		}
	}

	artifactDir := filepath.Clean(os.Getenv("SHIP_E2E_ARTIFACT_DIR"))
	if artifactDir == "." || artifactDir == "" {
		artifactDir = "/tmp/ship2-e2e-artifacts"
	}
	if err := os.MkdirAll(artifactDir, 0o750); err != nil { //nolint:gosec // G703: operator-controlled test artifact output dir
		t.Fatalf("MkdirAll artifactDir %s: %v", artifactDir, err)
	}

	h := &e2eHarness{
		t:           t,
		tmpDir:      tmpDir,
		homeDir:     homeDir,
		workDir:     tmpDir,
		rtDir:       rtDir,
		stateDir:    stateDir,
		artifactDir: artifactDir,
		sessionName: sessionName,
		shipBin:     resolveShipBinary(t, tmpDir),
		ghosttyConf: filepath.Join(tmpDir, "ghostty.conf"),
		shipCfgPath: filepath.Join(tmpDir, "ship.toml"),
		hcBin:       bins["hc"],
	}
	t.Cleanup(h.cleanup)

	h.writeConfigs()
	h.startHeadlessSway()
	h.startVirtualKeyboardHolder()
	h.connectIsolatedHC()
	return h
}

func sweepDeadE2ERuns(hcBin string) {
	matches, err := filepath.Glob("/tmp/s2e-*-*")
	if err != nil {
		return
	}
	selfPID := os.Getpid()
	for _, dir := range matches {
		parts := strings.Split(filepath.Base(dir), "-")
		if len(parts) != 3 || parts[0] != "s2e" {
			continue
		}
		pid, err := strconv.Atoi(parts[1])
		if err != nil || pid <= 0 || pid == selfPID {
			continue
		}
		if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			continue
		}
		sess := "ship2-e2e-" + parts[1] + "-" + parts[2]
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cmd := exec.CommandContext(ctx, hcBin, "server", "stop")
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + filepath.Join(dir, "home"),
			"XDG_RUNTIME_DIR=" + filepath.Join(dir, "rt"),
			"XDG_STATE_HOME=" + filepath.Join(dir, "home", ".local", "state"),
			"HC_SESSION=" + sess,
			"HC_SOCKET=",
		}
		_ = cmd.Run()
		cancel()
		_ = os.RemoveAll(dir)
	}
}

func resolveShipBinary(t *testing.T, tmpDir string) string {
	t.Helper()
	cand, err := filepath.Abs(filepath.Join("..", "..", "bin", "ship2"))
	if err == nil {
		if st, statErr := os.Stat(cand); statErr == nil && !st.IsDir() {
			return cand
		}
	}
	built := filepath.Join(tmpDir, "ship2")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", built, ".") //nolint:gosec // G204: fixed go build of cmd/ship
	if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
		t.Fatalf("go build ship2: %v\n%s", buildErr, out)
	}
	return built
}

func (h *e2eHarness) writeConfigs() {
	h.t.Helper()
	ghosttyCfg := strings.Join([]string{
		"window-decoration = false",
		"confirm-close-surface = false",
		"quit-after-last-window-closed = true",
		"font-size = 11",
		"background = 1e1e2e",
		"foreground = cdd6f4",
		"",
	}, "\n")
	if err := os.WriteFile(h.ghosttyConf, []byte(ghosttyCfg), 0o600); err != nil {
		h.t.Fatalf("write ghostty.conf: %v", err)
	}

	shipCfg := strings.Join([]string{
		`theme = "catppuccin"`,
		"kitty_graphics = true",
		"sidebar_visible = true",
		"status_bar = true",
		"",
	}, "\n")
	if err := os.WriteFile(h.shipCfgPath, []byte(shipCfg), 0o600); err != nil {
		h.t.Fatalf("write ship.toml: %v", err)
	}
}

func (h *e2eHarness) isolatedEnv(extra ...string) []string {
	drop := map[string]bool{
		"HOME":                        true,
		"HISTFILE":                    true,
		"WAYLAND_DISPLAY":             true,
		"DISPLAY":                     true,
		"SWAYSOCK":                    true,
		"HYPRLAND_INSTANCE_SIGNATURE": true,
		"DBUS_SESSION_BUS_ADDRESS":    true,
		"HC_SOCKET":                   true,
		"HC_TERMINAL_SOCKET":          true,
		"HC_TERMINAL_ID":              true,
		"HC_SCOPE":                    true,
		"HC_SESSION":                  true,
		"XDG_RUNTIME_DIR":             true,
		"XDG_CONFIG_HOME":             true,
		"XDG_DATA_HOME":               true,
		"XDG_STATE_HOME":              true,
		"XDG_CACHE_HOME":              true,
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"HOME="+h.homeDir,
		"HISTFILE=/dev/null",
		"XDG_RUNTIME_DIR="+h.rtDir,
		"XDG_CONFIG_HOME="+filepath.Join(h.homeDir, ".config"),
		"XDG_DATA_HOME="+filepath.Join(h.homeDir, ".local", "share"),
		"XDG_STATE_HOME="+h.stateDir,
		"XDG_CACHE_HOME="+filepath.Join(h.homeDir, ".cache"),
		"HC_SESSION="+h.sessionName,
		"HC_SOCKET=",
		"HC_TERMINAL_SOCKET=",
		"HC_TERMINAL_ID=",
		"HC_SCOPE=",
		"HYPRLAND_INSTANCE_SIGNATURE=",
		"DBUS_SESSION_BUS_ADDRESS=",
	)
	if h.waylandDisplay != "" {
		env = append(env, "WAYLAND_DISPLAY="+h.waylandDisplay)
	}
	if h.swaySock != "" {
		env = append(env, "SWAYSOCK="+h.swaySock)
	}
	return append(env, extra...)
}

func (h *e2eHarness) startHeadlessSway() {
	h.t.Helper()
	wlFile := filepath.Join(h.tmpDir, "wl_display")
	sockFile := filepath.Join(h.tmpDir, "sway_sock")
	swayConf := filepath.Join(h.tmpDir, "sway.conf")
	conf := fmt.Sprintf(
		"output HEADLESS-1 resolution 1440x900\n"+
			"default_border none\n"+
			"gaps inner 0\n"+
			"gaps outer 0\n"+
			"exec sh -c 'printf \"%%s\\n\" \"$WAYLAND_DISPLAY\" > %q && printf \"%%s\\n\" \"$SWAYSOCK\" > %q'\n",
		wlFile, sockFile,
	)
	if err := os.WriteFile(swayConf, []byte(conf), 0o600); err != nil {
		h.t.Fatalf("write sway.conf: %v", err)
	}

	logPath := filepath.Join(h.tmpDir, "sway.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // G304: test temp dir log file
	if err != nil {
		h.t.Fatalf("open sway.log: %v", err)
	}
	defer func() { _ = logFile.Close() }()

	cmd := exec.CommandContext(context.Background(), "sway", "-c", swayConf) //nolint:gosec // G204: fixed sway binary with temp config
	cmd.Env = h.isolatedEnv("WLR_BACKENDS=headless", "WLR_LIBINPUT_NO_DEVICES=1")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		h.t.Fatalf("start headless sway: %v", err)
	}
	h.swayProc = cmd

	h.waitCond(8*time.Second, "headless sway ready", func() bool {
		wlRaw, err1 := os.ReadFile(wlFile)     //nolint:gosec // G304: test ready file
		sockRaw, err2 := os.ReadFile(sockFile) //nolint:gosec // G304: test ready file
		if err1 != nil || err2 != nil {
			return false
		}
		wl := strings.TrimSpace(string(wlRaw))
		sk := strings.TrimSpace(string(sockRaw))
		if wl == "" || sk == "" {
			return false
		}
		h.waylandDisplay = wl
		h.swaySock = sk
		return true
	})
	if !strings.HasPrefix(h.swaySock, h.rtDir) {
		h.t.Fatalf("sway socket %q escaped private runtime dir %q", h.swaySock, h.rtDir)
	}
}

func (h *e2eHarness) startVirtualKeyboardHolder() {
	h.t.Helper()
	// Hold a virtual keyboard open on sway's headless seat0 so WL_SEAT_CAPABILITY_KEYBOARD
	// stays advertised and sway emits real Wayland enter/leave (ESC[I / ESC[O) focus events.
	cmd := exec.CommandContext(context.Background(), "wtype", "-s", "600000", "")
	cmd.Env = h.isolatedEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		h.t.Fatalf("start virtual keyboard holder: %v", err)
	}
	h.kbdHoldProc = cmd
	time.Sleep(100 * time.Millisecond)
}

func (h *e2eHarness) connectIsolatedHC() {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, err := hc.Connect(ctx, hc.ConnectOptions{
		HCBinary: h.hcBin,
		Session:  h.sessionName,
		ExtraEnv: []string{
			"HOME=" + h.homeDir,
			"HISTFILE=/dev/null",
			"HC_SOCKET=",
			"HC_TERMINAL_SOCKET=",
			"HC_TERMINAL_ID=",
			"HC_SCOPE=",
			"XDG_RUNTIME_DIR=" + h.rtDir,
			"XDG_CONFIG_HOME=" + filepath.Join(h.homeDir, ".config"),
			"XDG_DATA_HOME=" + filepath.Join(h.homeDir, ".local", "share"),
			"XDG_STATE_HOME=" + h.stateDir,
			"XDG_CACHE_HOME=" + filepath.Join(h.homeDir, ".cache"),
		},
	})
	if err != nil {
		h.t.Fatalf("hc.Connect(%q): %v", h.sessionName, err)
	}
	h.client = client
}

func (h *e2eHarness) cleanup() {
	if h.client != nil {
		_ = h.client.Close()
	}
	h.mu.Lock()
	procs := append([]*exec.Cmd(nil), h.ghosttyProcs...)
	h.mu.Unlock()
	for _, p := range procs {
		killProcessGroup(p)
	}
	if strings.HasPrefix(h.sessionName, "ship2-e2e-") {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		stopCmd := exec.CommandContext(stopCtx, h.hcBin, "server", "stop") //nolint:gosec // G204: stopping isolated ship2-e2e-* session
		stopCmd.Env = h.isolatedEnv()
		_ = stopCmd.Run()
		cancel()
	}
	killProcessGroup(h.kbdHoldProc)
	killProcessGroup(h.swayProc)
	_ = os.RemoveAll(h.tmpDir)
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		_, _ = cmd.Process.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-done
	}
}

func (h *e2eHarness) launchGhostty(logName string, cmdArgs ...string) *exec.Cmd {
	h.t.Helper()
	args := make([]string, 0, 4+len(cmdArgs))
	args = append(args,
		"--config-file="+h.ghosttyConf,
		"--config-default-files=false",
		"--gtk-single-instance=false",
		"-e",
	)
	args = append(args, cmdArgs...)
	logPath := filepath.Join(h.tmpDir, logName+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // G304: test temp dir log
	if err != nil {
		h.t.Fatalf("open %s: %v", logPath, err)
	}
	defer func() { _ = logFile.Close() }()

	cmd := exec.CommandContext(context.Background(), "ghostty", args...) //nolint:gosec // G204: fixed ghostty binary with isolated args
	cmd.Dir = h.workDir
	cmd.Env = h.isolatedEnv("GDK_BACKEND=wayland")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		h.t.Fatalf("start ghostty (%s): %v", logName, err)
	}
	h.mu.Lock()
	h.ghosttyProcs = append(h.ghosttyProcs, cmd)
	h.mu.Unlock()
	return cmd
}

func (h *e2eHarness) launchGhosttyShip(logName string) *exec.Cmd {
	h.t.Helper()
	return h.launchGhostty(logName, h.shipBin, "--session", h.sessionName, "--config", h.shipCfgPath)
}

func (h *e2eHarness) swayMsg(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	full := append([]string{"-s", h.swaySock}, args...)
	cmd := exec.CommandContext(ctx, "swaymsg", full...) //nolint:gosec // G204: fixed swaymsg binary against headless socket
	cmd.Env = h.isolatedEnv()
	return cmd.CombinedOutput()
}

type swayNode struct {
	ID            int        `json:"id"`
	PID           int        `json:"pid"`
	AppID         string     `json:"app_id"`
	Focused       bool       `json:"focused"`
	Nodes         []swayNode `json:"nodes"`
	FloatingNodes []swayNode `json:"floating_nodes"`
}

func countSwayWindows(n *swayNode) int {
	total := 0
	if n.PID > 0 {
		total++
	}
	for i := range n.Nodes {
		total += countSwayWindows(&n.Nodes[i])
	}
	for i := range n.FloatingNodes {
		total += countSwayWindows(&n.FloatingNodes[i])
	}
	return total
}

func findFocusedPID(n *swayNode) int {
	if n.Focused && n.PID > 0 {
		return n.PID
	}
	for i := range n.Nodes {
		if pid := findFocusedPID(&n.Nodes[i]); pid > 0 {
			return pid
		}
	}
	for i := range n.FloatingNodes {
		if pid := findFocusedPID(&n.FloatingNodes[i]); pid > 0 {
			return pid
		}
	}
	return 0
}

func (h *e2eHarness) focusedSwayPID() int {
	out, err := h.swayMsg("-t", "get_tree")
	if err != nil {
		return 0
	}
	var root swayNode
	if json.Unmarshal(out, &root) != nil {
		return 0
	}
	return findFocusedPID(&root)
}

func (h *e2eHarness) swayWindowCount() int {
	out, err := h.swayMsg("-t", "get_tree")
	if err != nil {
		return 0
	}
	var root swayNode
	if json.Unmarshal(out, &root) != nil {
		return 0
	}
	return countSwayWindows(&root)
}

func (h *e2eHarness) waitForWindows(want int) {
	h.t.Helper()
	h.waitCond(10*time.Second, fmt.Sprintf("%d sway window(s)", want), func() bool {
		return h.swayWindowCount() >= want
	})
}

func nodeHasPID(n *swayNode, pid int) bool {
	if n.PID == pid {
		return true
	}
	for i := range n.Nodes {
		if nodeHasPID(&n.Nodes[i], pid) {
			return true
		}
	}
	for i := range n.FloatingNodes {
		if nodeHasPID(&n.FloatingNodes[i], pid) {
			return true
		}
	}
	return false
}

func hasLiveChildProc(parentPID int) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, ent := range entries {
		name := ent.Name()
		if name == "" || name[0] < '0' || name[0] > '9' {
			continue
		}
		raw, rErr := os.ReadFile("/proc/" + name + "/stat") //nolint:gosec // G304: reading Linux /proc/<pid>/stat
		if rErr != nil {
			continue
		}
		s := string(raw)
		closeParen := strings.LastIndexByte(s, ')')
		if closeParen < 0 || closeParen+2 >= len(s) {
			continue
		}
		fields := strings.Fields(s[closeParen+2:])
		if len(fields) < 2 || fields[0] == "Z" {
			continue
		}
		if fields[1] == fmt.Sprintf("%d", parentPID) {
			return true
		}
	}
	return false
}

func (h *e2eHarness) assertViewersAlive(t *testing.T, procs ...*exec.Cmd) {
	t.Helper()
	out, err := h.swayMsg("-t", "get_tree")
	if err != nil {
		t.Fatalf("swaymsg get_tree: %v", err)
	}
	var root swayNode
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatalf("unmarshal sway tree: %v", err)
	}
	for _, p := range procs {
		if p == nil || p.Process == nil {
			t.Fatal("nil ghostty viewer process")
		}
		if err := p.Process.Signal(syscall.Signal(0)); err != nil {
			t.Fatalf("ghostty viewer pid %d exited unexpectedly: %v", p.Process.Pid, err)
		}
		if !nodeHasPID(&root, p.Process.Pid) {
			t.Fatalf("ghostty viewer pid %d has no live sway window", p.Process.Pid)
		}
		if !hasLiveChildProc(p.Process.Pid) {
			t.Fatalf("ghostty viewer pid %d has no live ship2 child process (Command Failed?)", p.Process.Pid)
		}
	}
}

func (h *e2eHarness) screenshot(name string) image.Image {
	h.t.Helper()
	path := filepath.Join(h.artifactDir, name+".png")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "grim", path) //nolint:gosec // G204: fixed grim binary against headless wayland
	cmd.Env = h.isolatedEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("grim %s: %v\n%s", path, err, out)
	}
	f, err := os.Open(path) //nolint:gosec // G304: reading screenshot just captured by grim
	if err != nil {
		h.t.Fatalf("open screenshot %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		h.t.Fatalf("decode screenshot %s: %v", path, err)
	}
	h.t.Logf("screenshot: %s (%dx%d)", path, img.Bounds().Dx(), img.Bounds().Dy())
	return img
}

func (h *e2eHarness) sendKeys(wtypeArgs ...string) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wtype", wtypeArgs...) //nolint:gosec // G204: fixed wtype binary against headless wayland
	cmd.Env = h.isolatedEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("wtype %v: %v\n%s", wtypeArgs, err, out)
	}
}

func (h *e2eHarness) typeText(text string) {
	h.t.Helper()
	// Split into <= 8-rune chunks so wtype's sequential keymap table never reaches
	// keycode 37 (Left-Ctrl) on long strings with many distinct characters (E5).
	runes := []rune(text)
	for off := 0; off < len(runes); off += 8 {
		end := min(len(runes), off+8)
		h.sendKeys("-s", "40", "-d", "15", "--", string(runes[off:end]))
		time.Sleep(30 * time.Millisecond)
	}
}

func (h *e2eHarness) typeLine(text string) {
	h.t.Helper()
	h.typeText(text)
	h.sendKeys("-s", "30", "-k", "Return", "-s", "60")
}

func (h *e2eHarness) sendPrefixChord(key string) {
	h.t.Helper()
	h.sendKeys("-s", "60", "-d", "20", "-M", "ctrl", "-k", "b", "-m", "ctrl", "-s", "140", "--", key)
	time.Sleep(80 * time.Millisecond)
}

func (h *e2eHarness) focusSwayPID(pid int) {
	h.t.Helper()
	h.waitCond(5*time.Second, fmt.Sprintf("sway focus pid %d", pid), func() bool {
		_, _ = h.swayMsg(fmt.Sprintf("[pid=%d] focus", pid))
		return h.focusedSwayPID() == pid
	})
	time.Sleep(150 * time.Millisecond)
}

func (h *e2eHarness) hcRead(addr string, historyLines int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := []string{"read", "--lines", strconv.Itoa(historyLines), addr}
	cmd := exec.CommandContext(ctx, h.hcBin, args...) //nolint:gosec // G204: fixed hc read against isolated session
	cmd.Env = h.isolatedEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	return string(out)
}

func (h *e2eHarness) waitCond(timeout time.Duration, desc string, fn func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.dumpLogs()
	h.t.Fatalf("timed out after %v waiting for %s", timeout, desc)
}

func (h *e2eHarness) dumpLogs() {
	root, err := os.OpenRoot(h.tmpDir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	entries, err := os.ReadDir(h.tmpDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !strings.HasSuffix(ent.Name(), ".log") {
			continue
		}
		raw, readErr := root.ReadFile(ent.Name())
		if readErr == nil && len(raw) > 0 {
			h.t.Logf("--- %s ---\n%s", ent.Name(), string(raw))
		}
	}
	if h.client != nil {
		terms := h.listTerminals()
		for i := range terms {
			if terms[i].IsLive() {
				h.t.Logf("--- hc read %s ---\n%s", terms[i].Address, h.hcRead(terms[i].Address, 0))
			}
		}
	}
}

func (h *e2eHarness) listTerminals() []ship.Terminal {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	terms, _, err := h.client.ListTerminals(ctx, false, nil)
	if err != nil {
		return nil
	}
	return terms
}

func (h *e2eHarness) getTerminal(addr string) (ship.Terminal, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	term, err := h.client.GetTerminal(ctx, addr)
	if err != nil {
		return ship.Terminal{}, false
	}
	return term, true
}

func (h *e2eHarness) waitForFirstLiveTerminal(timeout time.Duration) ship.Terminal {
	h.t.Helper()
	var found ship.Terminal
	h.waitCond(timeout, "first live terminal in isolated herdr-core", func() bool {
		terms := h.listTerminals()
		for i := range terms {
			if terms[i].IsLive() && terms[i].Cols > 0 && terms[i].Rows > 0 {
				found = terms[i]
				return true
			}
		}
		return false
	})
	return found
}

func (h *e2eHarness) waitForNonBlankFrame(name string, timeout time.Duration) {
	h.t.Helper()
	h.waitCond(timeout, "non-blank Ghostty render", func() bool {
		img := h.screenshot(name)
		return countNonBackgroundPixels(img) >= 1500
	})
}
