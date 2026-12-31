//go:build linux

package tui

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func processTTY(pid int) string {
	if pid <= 0 {
		return ""
	}
	if target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/0", pid)); err == nil {
		if strings.HasPrefix(target, "/dev/pts/") || strings.HasPrefix(target, "/dev/tty") {
			return target
		}
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	s := string(data)
	closeParen := strings.LastIndexByte(s, ')')
	if closeParen < 0 || closeParen+2 >= len(s) {
		return ""
	}
	fields := strings.Fields(s[closeParen+2:])
	if len(fields) < 5 {
		return ""
	}
	ttyNr, err := strconv.Atoi(fields[4])
	if err != nil || ttyNr <= 0 {
		return ""
	}
	major := (ttyNr >> 8) & 0xfff
	minor := (ttyNr & 0xff) | ((ttyNr >> 12) & 0xfff00)
	if major >= 136 && major <= 143 {
		return fmt.Sprintf("/dev/pts/%d", minor)
	}
	return ""
}
