package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/jmmaranan/ship"
)

type notifyBackend uint8

const (
	notifyBackendNone notifyBackend = iota
	notifyBackendOSC9
	notifyBackendOSC99
	notifyBackendOSC777

	desktopNotifyTimeout = 2 * time.Second
)

// hostNotifier holds environment/backend hooks for OS/terminal notification
// fan-out so tests remain completely deterministic and never spawn popups.
type hostNotifier struct {
	customBackend bool
	backend       notifyBackend
	inTmux        bool
	desktopAvail  bool
	envProbed     bool
	desktopHook   func(title, body string)
}

func (n *hostNotifier) ensureProbed() {
	if n.envProbed {
		return
	}
	n.envProbed = true
	n.backend = detectNotifyBackendEnv(
		os.Getenv("TERM_PROGRAM"),
		os.Getenv("TERM"),
		os.Getenv("KITTY_WINDOW_ID"),
	)
	n.inTmux = strings.TrimSpace(os.Getenv("TMUX")) != ""
	n.desktopAvail = detectDesktopNotifierEnv(
		runtime.GOOS,
		os.Getenv("SSH_CONNECTION"),
		os.Getenv("WAYLAND_DISPLAY"),
		os.Getenv("DISPLAY"),
		exec.LookPath,
	)
}

func (n *hostNotifier) canUseDesktop() bool {
	return n.desktopHook != nil || (!n.customBackend && n.desktopAvail)
}

func detectDesktopNotifierEnv(goos, sshConn, wayland, display string, lookPath func(string) (string, error)) bool {
	if strings.TrimSpace(sshConn) != "" || lookPath == nil {
		return false
	}
	switch goos {
	case "linux":
		if strings.TrimSpace(wayland) == "" && strings.TrimSpace(display) == "" {
			return false
		}
		_, err := lookPath("notify-send")
		return err == nil
	case osDarwin:
		_, err := lookPath("osascript")
		return err == nil
	default:
		return false
	}
}

func detectNotifyBackendEnv(termProgram, term, kittyWindowID string) notifyBackend {
	tp := strings.ToLower(strings.TrimSpace(termProgram))
	tm := strings.ToLower(strings.TrimSpace(term))
	switch {
	case tp == "ghostty" || tm == "xterm-ghostty":
		return notifyBackendOSC9
	case tp == "iterm.app" || tp == "wezterm" || strings.Contains(tm, "wezterm"):
		return notifyBackendOSC9
	case strings.TrimSpace(kittyWindowID) != "" || tm == "xterm-kitty":
		return notifyBackendOSC99
	case tp == "foot" || strings.HasPrefix(tm, "foot"):
		return notifyBackendOSC777
	default:
		return notifyBackendNone
	}
}

func sanitizeNotifyText(raw string, stripSemicolon bool) string {
	if raw == "" {
		return ""
	}
	valid := strings.ToValidUTF8(raw, "")
	var b strings.Builder
	b.Grow(len(valid))
	prevSpace := false
	for _, r := range valid {
		if r == '\n' || r == '\r' || r == '\t' || (stripSemicolon && r == ';') {
			if !prevSpace && b.Len() > 0 {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		b.WriteRune(r)
		prevSpace = r == ' '
	}
	return truncateRunes(strings.TrimSpace(b.String()), maxActivityMsgRunes)
}

func buildOSC9Notification(title, body string) string {
	t := sanitizeNotifyText(title, false)
	b := sanitizeNotifyText(body, false)
	msg := t
	if b != "" {
		if msg != "" {
			msg += ": " + b
		} else {
			msg = b
		}
	}
	return "\x1b]9;" + msg + "\x1b\\"
}

func buildOSC99Notification(title, body string) string {
	t := sanitizeNotifyText(title, false)
	b := sanitizeNotifyText(body, false)
	if b == "" {
		return "\x1b]99;i=1:d=1;" + t + "\x1b\\"
	}
	return "\x1b]99;i=1:d=0;" + t + "\x1b\\\x1b]99;i=1:p=body;" + b + "\x1b\\"
}

func buildOSC777Notification(title, body string) string {
	t := sanitizeNotifyText(title, true)
	b := sanitizeNotifyText(body, false)
	return "\x1b]777;notify;" + t + ";" + b + "\x1b\\"
}

func wrapTmuxPassthrough(seq string) string {
	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}

func formatOSCNotification(backend notifyBackend, title, body string, inTmux bool) string {
	var seq string
	switch backend {
	case notifyBackendOSC9:
		seq = buildOSC9Notification(title, body)
	case notifyBackendOSC99:
		seq = buildOSC99Notification(title, body)
	case notifyBackendOSC777:
		seq = buildOSC777Notification(title, body)
	default:
		return ""
	}
	if inTmux {
		return wrapTmuxPassthrough(seq)
	}
	return seq
}

func formatAlertToast(title, body string) string {
	t := sanitizeNotifyText(title, false)
	b := sanitizeNotifyText(body, false)
	switch {
	case t != "" && b != "":
		return t + ": " + b
	case t != "":
		return t
	default:
		return b
	}
}

func normalizeNotifyMode(raw string) string {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return layoutModeAuto
	}
	return mode
}

func resolveNotifyTransport(mode string, bgWhileFocused, canDesktop bool, backend notifyBackend) (useOSC, useDesktop bool) {
	if mode == "osc" {
		return true, false
	}
	if mode == layoutModeDesktop {
		return false, true
	}
	if bgWhileFocused && canDesktop {
		return false, true
	}
	if backend != notifyBackendNone {
		return true, false
	}
	return false, true
}

func classifyFocusedAlert(outerFocused, activeHidden bool, terminalAddr, activeAddr string) (suppress, bgWhileFocused bool) {
	if !outerFocused || terminalAddr == "" {
		return false, false
	}
	if !activeHidden && terminalAddr == activeAddr {
		return true, false
	}
	return false, true
}

// emitHostNotification delivers a recorded notification to the host terminal
// (OSC 9 / 99 / 777) or OS desktop notifier according to cfg.Notifications and
// cfg.BellOnAlert. Active-pane alerts while the outer window is focused are
// suppressed here (recording in activityLog is always unconditional).
// Background-pane alerts while focused show an in-app toast and prefer the
// local OS desktop notifier under "auto" because modern host terminals suppress
// OSC popups while their own OS window has focus.
func (c *outerCompositor) emitHostNotification(title, body, terminalAddr string, isError bool) {
	a := c.app
	mode := normalizeNotifyMode(a.cfg.Notifications)
	if mode == iconStyleOff {
		return
	}
	suppress, bgWhileFocused := classifyFocusedAlert(c.outerFocused, a.panels.drawerZoomed && !a.isMobile(), terminalAddr, a.activeTerminalAddr())
	if suppress {
		return
	}
	if bgWhileFocused {
		if toastMsg := formatAlertToast(title, body); toastMsg != "" {
			prev := a.activity.suppressToastErr
			a.activity.suppressToastErr = true
			a.showToastNow(toastMsg, isError)
			a.activity.suppressToastErr = prev
		}
	}
	c.notifier.ensureProbed()
	if a.cfg.BellOnAlert && c.scr != nil {
		_, _ = c.scr.WriteString("\x07")
		_ = c.scr.Flush()
	}

	useOSC, useDesktop := resolveNotifyTransport(mode, bgWhileFocused, c.notifier.canUseDesktop(), c.notifier.backend)
	if useOSC {
		if seq := formatOSCNotification(c.notifier.backend, title, body, c.notifier.inTmux); seq != "" && c.scr != nil {
			_, _ = c.scr.WriteString(seq)
			_ = c.scr.Flush()
		}
		return
	}
	if useDesktop {
		c.dispatchDesktopNotification(title, body)
	}
}

func (c *outerCompositor) dispatchDesktopNotification(title, body string) {
	t := sanitizeNotifyText(title, false)
	b := sanitizeNotifyText(body, false)
	if c.notifier.desktopHook != nil {
		c.app.loop.spawnBG(func(_ context.Context) {
			c.notifier.desktopHook(t, b)
		})
		return
	}
	if c.notifier.customBackend {
		return
	}
	c.app.loop.spawnBG(func(parentCtx context.Context) {
		ctx, cancel := context.WithTimeout(parentCtx, desktopNotifyTimeout)
		defer cancel()
		sendDesktopNotificationOS(ctx, t, b)
	})
}

func sendDesktopNotificationOS(ctx context.Context, title, body string) {
	switch runtime.GOOS {
	case "linux":
		bin, err := exec.LookPath("notify-send")
		if err != nil {
			return
		}
		args := []string{"-a", "ship", "--", title}
		if body != "" {
			args = append(args, body)
		}
		_ = exec.CommandContext(ctx, bin, args...).Run() //nolint:gosec // G204: resolved notify-send with fixed argv
	case osDarwin:
		bin, err := exec.LookPath("osascript")
		if err != nil {
			return
		}
		script := "on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run"
		_ = exec.CommandContext(ctx, bin, "-e", script, title, body).Run() //nolint:gosec // G204: fixed osascript script with argv data
	}
}

func (s *coreSync) seedAgentNotifState() {
	terms := s.app.session.Terminals()
	clear(s.prevAgentState)
	for i := range terms {
		t := &terms[i]
		if !t.IsLive() || !isAgentTerminal(t) {
			continue
		}
		s.prevAgentState[t.Address] = agentNotifState{
			state: t.TriageState(),
			turn:  t.Turn,
			msg:   terminalStatusMsg(t),
		}
	}
}

func (s *coreSync) checkAllAgentTransitions() {
	terms := s.app.session.Terminals()
	for i := range terms {
		t := &terms[i]
		if t.IsLive() && isAgentTerminal(t) {
			s.checkAgentTransition(t.Address)
		}
	}
}

func (s *coreSync) checkAgentTransition(addr string) {
	a := s.app
	term, ok := a.session.Terminal(addr)
	if !ok || !term.IsLive() || !isAgentTerminal(&term) {
		delete(s.prevAgentState, addr)
		return
	}
	curState := term.TriageState()
	curMsg := terminalStatusMsg(&term)
	prev, hadPrev := s.prevAgentState[addr]

	level, fallback := agentAlertLevel(curState, curMsg, term.Turn, &prev, hadPrev)
	next := agentNotifState{
		state:   curState,
		turn:    term.Turn,
		msg:     curMsg,
		lastKey: prev.lastKey,
	}
	if level == "" {
		s.prevAgentState[addr] = next
		return
	}
	msg := curMsg
	if msg == "" {
		msg = fallback
	}
	dedupKey := fmt.Sprintf("%s|%s|%d|%s", addr, level, term.Turn, msg)
	if dedupKey == prev.lastKey {
		s.prevAgentState[addr] = next
		return
	}
	next.lastKey = dedupKey
	s.prevAgentState[addr] = next

	_, prog := detectProgramSpec(&term)
	spName, tbName := s.findTerminalBreadcrumb(addr)
	a.activity.recordNotification(activityEntry{
		Level:    level,
		Message:  msg,
		Terminal: addr,
		Program:  prog,
		Space:    spName,
		Tab:      tbName,
		DedupKey: fmt.Sprintf("agent:%s:%d:%s:%d:%s", addr, term.CreatedMs, level, term.Turn, msg),
	})
	title := "ship · " + strings.ToUpper(level)
	if prog != "" {
		title = fmt.Sprintf("%s (%s)", title, prog)
	}
	a.comp.emitHostNotification(title, msg, addr, level == activityLevelError)
	a.panels.drawer.scheduleAutoRefresh()
}

func agentAlertLevel(curState, curMsg string, curTurn uint64, prev *agentNotifState, hadPrev bool) (level, fallback string) {
	switch curState {
	case triageBlocked:
		if !hadPrev || prev.state != triageBlocked || (curMsg != "" && curMsg != prev.msg) {
			return activityLevelBlocked, "Agent blocked"
		}
	case triageError:
		if !hadPrev || prev.state != triageError || (curMsg != "" && curMsg != prev.msg) {
			return activityLevelError, "Agent error"
		}
	case triageDone:
		if hadPrev && curTurn > prev.turn {
			return activityLevelDone, "Agent finished turn"
		}
	}
	return "", ""
}

func terminalStatusMsg(t *ship.Terminal) string {
	if t == nil || t.Status == nil {
		return ""
	}
	if s := strings.TrimSpace(t.Status.Message); s != "" {
		return s
	}
	return strings.TrimSpace(t.Status.Title)
}

func (s *coreSync) findTerminalBreadcrumb(addr string) (spaceName, tabName string) {
	mach, local := ship.SplitAddr(addr)
	md, ok := s.app.session.Doc(mach)
	if !ok {
		return labelUnmounted, ""
	}
	sp, tb, nd := md.Doc.FindTerminal(local)
	if nd == nil || sp == nil || tb == nil {
		return labelUnmounted, ""
	}
	spaceName = sp.Name
	if spaceName == "" {
		spaceName = sp.ID
	}
	tabName = tb.Name
	if tabName == "" {
		tabName = tb.ID
	}
	return spaceName, tabName
}
