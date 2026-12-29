//go:build !unix

package preview

import "os/exec"

// SetDetached is a no-op on non-Unix platforms.
func SetDetached(_ *exec.Cmd) {}
