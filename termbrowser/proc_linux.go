//go:build linux

package termbrowser

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const maxAncestorDepth = 32

// AncestorPIDs walks /proc/<pid>/stat returning [pid, ppid, ...] up to maxAncestorDepth.
func AncestorPIDs(pid int) []int {
	if pid <= 0 {
		return nil
	}
	seen := make(map[int]bool, maxAncestorDepth)
	out := make([]int, 0, 8)
	cur := pid
	for range maxAncestorDepth {
		if cur <= 1 || seen[cur] {
			break
		}
		seen[cur] = true
		out = append(out, cur)
		ppid, ok := readLinuxPPID(cur)
		if !ok || ppid <= 0 {
			break
		}
		cur = ppid
	}
	return out
}

// ProcessTTY returns the controlling TTY device path (e.g. "/dev/pts/12") for pid
// on Linux, or "" when unavailable.
func ProcessTTY(pid int) string {
	if pid <= 0 {
		return ""
	}
	if target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/0", pid)); err == nil {
		if strings.HasPrefix(target, "/dev/pts/") || strings.HasPrefix(target, "/dev/tty") {
			return target
		}
	}
	return readLinuxStatTTY(pid)
}

func readLinuxStatTTY(pid int) string {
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
	// fields[0]=state, [1]=ppid, [2]=pgrp, [3]=session, [4]=tty_nr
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

func readLinuxPPID(pid int) (int, bool) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, false
	}
	s := string(data)
	closeParen := strings.LastIndexByte(s, ')')
	if closeParen < 0 || closeParen+2 >= len(s) {
		return 0, false
	}
	fields := strings.Fields(s[closeParen+2:])
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, false
	}
	return ppid, true
}
