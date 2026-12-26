//go:build linux

package vt

import (
	"errors"
	"io"
	"os"
	"syscall"
)

const linuxShmRoot = "/dev/shm"

// inspectShmObject opens name inside /dev/shm using os.OpenRoot with
// O_RDONLY|O_NONBLOCK|O_NOFOLLOW and verifies it is a regular file owned by
// the current UID.
func inspectShmObject(name string) (shmInfo, error) {
	if !isValidShmName(name) {
		return shmInfo{}, errors.New("invalid shm name")
	}
	root, err := os.OpenRoot(linuxShmRoot)
	if err != nil {
		return shmInfo{}, err
	}
	defer func() { _ = root.Close() }()

	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return shmInfo{}, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return shmInfo{}, err
	}
	if !info.Mode().IsRegular() {
		return shmInfo{}, errors.New("shm object is not a regular file")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return shmInfo{}, errors.New("missing stat_t for shm object")
	}
	if int(st.Uid) != os.Getuid() {
		return shmInfo{}, errors.New("shm object owned by different uid")
	}
	out := shmInfo{Name: name, Size: info.Size()}
	if info.Size() >= 24 {
		var hdr [24]byte
		if _, rerr := io.ReadFull(f, hdr[:]); rerr == nil {
			if w, h, isPNG := parsePNGDimensions(hdr[:]); isPNG {
				out.Width, out.Height, out.IsPNG = w, h, true
			}
		}
	}
	return out, nil
}

// readShmObject reads up to maxBytes from a UID-verified /dev/shm regular file.
func readShmObject(name string, maxBytes int64) ([]byte, error) {
	if !isValidShmName(name) {
		return nil, errors.New("invalid shm name")
	}
	root, err := os.OpenRoot(linuxShmRoot)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("shm object is not a regular file")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() {
		return nil, errors.New("shm object owned by different uid")
	}
	if info.Size() > maxBytes {
		return nil, errors.New("shm object exceeds max backup size")
	}
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

// CleanupDroppedShm removes a previously validated POSIX shared-memory object
// owned by the current UID inside /dev/shm.
func CleanupDroppedShm(name string) error {
	if !isValidShmName(name) {
		return errors.New("invalid shm name")
	}
	if _, err := inspectShmObject(name); err != nil {
		return err
	}
	root, err := os.OpenRoot(linuxShmRoot)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return root.Remove(name)
}

// CreateLocalShmProbe creates a small temporary PNG shared-memory object in
// /dev/shm for startup capability probing. Callers remove it with CleanupDroppedShm.
func CreateLocalShmProbe(name string, payload []byte) error {
	if !isValidShmName(name) {
		return errors.New("invalid shm probe name")
	}
	root, err := os.OpenRoot(linuxShmRoot)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(payload)
	cerr := f.Close()
	if werr != nil {
		_ = root.Remove(name)
		return werr
	}
	return cerr
}
