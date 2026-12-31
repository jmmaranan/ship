//go:build unix

package termbrowser

import (
	"os"
	"syscall"

	"github.com/jmmaranan/ship"
)

const opVerifyPrivateDir = "termbrowser.verifyPrivateDir"

func verifyPrivateDir(clean string, enforceMode bool) error {
	fi, err := os.Lstat(clean)
	if err != nil {
		return &ship.Error{Kind: ship.ErrUnavailable, Op: opVerifyPrivateDir, Message: err.Error(), Err: err}
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return &ship.Error{Kind: ship.ErrInvalid, Op: opVerifyPrivateDir, Message: "socket directory must be a real directory"}
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return &ship.Error{Kind: ship.ErrInvalid, Op: opVerifyPrivateDir, Message: "socket directory must be owned by current user"}
	}
	if enforceMode && fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(clean, 0o700); err != nil { //nolint:gosec // G302: private UID-owned socket directory must be 0700
			return &ship.Error{Kind: ship.ErrUnavailable, Op: opVerifyPrivateDir, Message: err.Error(), Err: err}
		}
	}
	return nil
}
