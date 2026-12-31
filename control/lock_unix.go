//go:build unix

package control

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/jmmaranan/ship"
)

func verifyPrivateDir(clean string, enforceMode bool) error {
	fi, err := os.Lstat(clean)
	if err != nil {
		return &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      opEnsurePrivateDir,
			Message: fmt.Sprintf("stat socket directory %q: %v", clean, err),
			Err:     err,
		}
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opEnsurePrivateDir,
			Message: fmt.Sprintf("socket directory %q must be a real directory", clean),
		}
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if int(st.Uid) != os.Getuid() {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opEnsurePrivateDir,
			Message: fmt.Sprintf("socket directory %q is owned by uid %d, not current uid %d", clean, st.Uid, os.Getuid()),
		}
	}
	if enforceMode && fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(clean, 0o700); err != nil { //nolint:gosec // G302: private UID-owned socket directory must be 0700
			return &ship.Error{
				Kind:    ship.ErrUnavailable,
				Op:      opEnsurePrivateDir,
				Message: fmt.Sprintf("chmod socket directory %q: %v", clean, err),
				Err:     err,
			}
		}
	}
	return nil
}

func acquireLock(lockPath string) (*os.File, error) {
	fd, err := syscall.Open(lockPath, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      opAcquireLock,
			Message: fmt.Sprintf("open lock file %q: %v", lockPath, err),
			Err:     err,
		}
	}
	f := os.NewFile(uintptr(fd), lockPath)
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opAcquireLock,
			Message: fmt.Sprintf("lock path %q is not a regular file", lockPath),
			Err:     err,
		}
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		_ = f.Close()
		return nil, &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opAcquireLock,
			Message: fmt.Sprintf("lock file %q is owned by uid %d, not current uid %d", lockPath, st.Uid, os.Getuid()),
		}
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, &ship.Error{
				Kind:    ship.ErrConflict,
				Op:      opListen,
				Message: ErrAlreadyServing.Error(),
				Hint:    "another ship TUI is already attached to this session; run ship ls or specify --session <other>",
				Err:     ErrAlreadyServing,
			}
		}
		return nil, &ship.Error{
			Kind:    ship.ErrUnavailable,
			Op:      opAcquireLock,
			Message: fmt.Sprintf("flock %q: %v", lockPath, err),
			Err:     err,
		}
	}
	return f, nil
}
