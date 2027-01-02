//go:build e2e

package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// virtualPointer drives sway's zwlr_virtual_pointer_v1 over a raw Wayland
// connection, because the headless seat has no mouse of its own.
type virtualPointer struct {
	t    *testing.T
	conn net.Conn
}

const (
	wlRegistryID  = 2
	wlCallbackID  = 3
	wlManagerID   = 4
	wlPointerID   = 5
	wlButtonLeft  = 0x110
	e2eScreenW    = 1440
	e2eScreenH    = 900
	pointerSettle = 60 * time.Millisecond
)

func wlUint(v uint32) []byte { return binary.NativeEndian.AppendUint32(nil, v) }

func wlString(s string) []byte {
	b := wlUint(uint32(len(s) + 1)) //nolint:gosec // G115: short fixed protocol names
	b = append(b, s...)
	b = append(b, 0)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func (p *virtualPointer) send(id, opcode uint32, args ...[]byte) {
	p.t.Helper()
	size := 8
	for _, a := range args {
		size += len(a)
	}
	msg := append(wlUint(id), wlUint(uint32(size)<<16|opcode)...)
	for _, a := range args {
		msg = append(msg, a...)
	}
	if _, err := p.conn.Write(msg); err != nil {
		p.t.Fatalf("virtual pointer write: %v", err)
	}
}

func newVirtualPointer(t *testing.T, h *e2eHarness) *virtualPointer {
	t.Helper()
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(t.Context(), "unix", filepath.Join(h.rtDir, h.waylandDisplay))
	if err != nil {
		t.Fatalf("connect to headless sway: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	p := &virtualPointer{t: t, conn: conn}
	p.send(1, 1, wlUint(wlRegistryID))
	p.send(1, 0, wlUint(wlCallbackID))
	name, ok := p.findGlobal("zwlr_virtual_pointer_manager_v1")
	if !ok {
		t.Fatal("headless sway does not offer a virtual pointer")
	}
	p.send(wlRegistryID, 0, wlUint(name), wlString("zwlr_virtual_pointer_manager_v1"), wlUint(1), wlUint(wlManagerID))
	p.send(wlManagerID, 0, wlUint(0), wlUint(wlPointerID))
	time.Sleep(300 * time.Millisecond)
	return p
}

func (p *virtualPointer) findGlobal(want string) (name uint32, ok bool) {
	p.t.Helper()
	_ = p.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		hdr := p.readN(8)
		id := binary.NativeEndian.Uint32(hdr)
		body := p.readN(int(binary.NativeEndian.Uint32(hdr[4:])>>16) - 8)
		switch {
		case id == wlCallbackID:
			return name, ok
		case id == wlRegistryID && len(body) > 8:
			n := int(binary.NativeEndian.Uint32(body[4:]))
			if n > 0 && 8+n <= len(body) && string(body[8:8+n-1]) == want {
				name, ok = binary.NativeEndian.Uint32(body), true
			}
		}
	}
}

func (p *virtualPointer) readN(n int) []byte {
	p.t.Helper()
	buf := make([]byte, n)
	for off := 0; off < n; {
		m, err := p.conn.Read(buf[off:])
		if err != nil {
			p.t.Fatalf("virtual pointer read: %v", err)
		}
		off += m
	}
	return buf
}

func (p *virtualPointer) stamp() []byte {
	return wlUint(uint32(time.Now().UnixMilli())) //nolint:gosec // G115: Wayland timestamps wrap by design
}

func (p *virtualPointer) moveTo(x, y uint32) {
	p.send(wlPointerID, 1, p.stamp(), wlUint(x), wlUint(y), wlUint(e2eScreenW), wlUint(e2eScreenH))
	p.send(wlPointerID, 4)
	time.Sleep(pointerSettle)
}

func (p *virtualPointer) button(state uint32) {
	p.send(wlPointerID, 2, p.stamp(), wlUint(wlButtonLeft), wlUint(state))
	p.send(wlPointerID, 4)
	time.Sleep(pointerSettle)
}

// dragClick presses, moves a few cells while held, and releases.
func (p *virtualPointer) dragClick(x, y uint32) {
	p.moveTo(x, y)
	p.button(1)
	p.moveTo(x+40, y)
	p.button(0)
}

// TestE2ECtrlClickOpensPaneLinkOnce Ctrl+clicks links in real Ghostty. A fake
// xdg-open ahead on PATH records what ship and Ghostty open, so a link that
// both of them handle shows up twice. The pane tracks the mouse, which also
// shows whether any part of a handled click reaches it.
func TestE2ECtrlClickOpensPaneLinkOnce(t *testing.T) {
	binDir := t.TempDir()
	openLog := filepath.Join(binDir, "opened.log")
	stub := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\n", openLog)
	for _, name := range []string{"xdg-open", "gio"} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(stub), 0o700); err != nil { //nolint:gosec // G306: executable test stub
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	h := newE2EHarness(t)
	pinDesktopLayout(t, h)
	mouseLog := filepath.Join(h.tmpDir, "mouse.log")
	script := filepath.Join(h.tmpDir, "links.sh")
	body := fmt.Sprintf(`#!/bin/bash
read -r rows cols < <(stty size)
printf '\033[2J\033[H\033[?1002h\033[?1006h'
for ((r = 1; r <= rows; r++)); do
  printf -v pad '%%*s' $((cols - 27)) ''
  printf '\033[%%d;1H' "$r"
  if ((r < rows / 2)); then
    printf 'https://plain.test/r%%03d/%%s' "$r" "${pad// /a}"
  else
    printf '\033]8;;https://osc8.test/r%%03d\033\\README.md %%s\033]8;;\033\\' "$r" "${pad// /b}"
  fi
done
stty raw -echo
exec cat > %q
`, mouseLog)
	if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	h.launchGhosttyShip("ghostty-link-click")
	h.waitForWindows(1)
	_ = h.waitForFirstLiveTerminal(12 * time.Second)
	h.waitForNonBlankFrame("link-click-initial", 10*time.Second)
	h.typeLine("bash " + script)
	h.waitCond(8*time.Second, "link script ready", func() bool {
		_, err := os.Stat(mouseLog)
		return err == nil
	})
	time.Sleep(500 * time.Millisecond)
	ptr := newVirtualPointer(t, h)

	read := func(path string) string {
		raw, _ := os.ReadFile(path) //nolint:gosec // G304: test temp dir file
		return string(raw)
	}
	pressRe := regexp.MustCompile(`\x1b\[<0;\d+;(\d+)M`)
	for _, tc := range []struct {
		name, host string
		y          uint32
	}{{"inline URL", "plain.test", 250}, {"OSC 8 link", "osc8.test", 650}} {
		before := len(read(mouseLog))
		ptr.dragClick(900, tc.y)
		time.Sleep(200 * time.Millisecond)
		m := pressRe.FindStringSubmatch(read(mouseLog)[before:])
		if m == nil {
			h.screenshot("link-click-no-press")
			t.Fatalf("%s: a plain click did not reach the pane: %q", tc.name, read(mouseLog)[before:])
		}
		if got := read(openLog); strings.Contains(got, tc.host) {
			t.Fatalf("%s: a plain click opened a link: %q", tc.name, got)
		}

		before = len(read(mouseLog))
		held := make(chan struct{})
		go func() {
			defer close(held)
			h.sendKeys("-M", "ctrl", "-s", "1300", "-m", "ctrl")
		}()
		time.Sleep(400 * time.Millisecond)
		ptr.dragClick(900, tc.y)
		<-held
		time.Sleep(500 * time.Millisecond)

		if got := read(mouseLog)[before:]; got != "" {
			t.Errorf("%s: a handled Ctrl+click leaked to the pane: %q", tc.name, got)
		}
		var opened []string
		for _, line := range strings.Split(read(openLog), "\n") {
			if strings.Contains(line, tc.host) {
				opened = append(opened, line)
			}
		}
		row, _ := strconv.Atoi(m[1])
		if len(opened) != 1 || !strings.HasPrefix(opened[0], fmt.Sprintf("https://%s/r%03d", tc.host, row)) {
			h.screenshot("link-click-wrong-open")
			t.Errorf("%s on row %d: opened %q, want exactly that row's link once", tc.name, row, opened)
		}
	}
}
