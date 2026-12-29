//go:build unix

package preview

import (
	"os/exec"
	"syscall"
)

// SetDetached configures cmd to run in a new session so it survives parent exit.
func SetDetached(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
