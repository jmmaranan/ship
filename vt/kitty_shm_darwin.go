//go:build darwin && (arm64 || amd64)

package vt

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

const darwinMaxShmBaseLen = 30 // PSHMNAMLEN(31) - 1 for leading '/'

//go:cgo_import_dynamic libc_shm_open shm_open "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_shm_unlink shm_unlink "/usr/lib/libSystem.B.dylib"

var libc_shm_open_trampoline_addr uintptr   //nolint:revive // matches libSystem trampoline symbol
var libc_shm_unlink_trampoline_addr uintptr //nolint:revive // matches libSystem trampoline symbol

//go:linkname darwinSyscall syscall.syscall
func darwinSyscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err unix.Errno)

func darwinShmPath(name string) (string, error) {
	if !isValidShmName(name) || len(name) > darwinMaxShmBaseLen {
		return "", errors.New("invalid darwin shm object name")
	}
	return "/" + name, nil
}

func shmOpen(path string, flags int, mode uint32) (int, error) {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return -1, err
	}
	fd, _, errno := darwinSyscall( //nolint:gosec // G103: darwin libSystem shm_open requires NUL-terminated path pointer
		libc_shm_open_trampoline_addr,
		uintptr(unsafe.Pointer(p)),
		uintptr(flags),
		uintptr(mode),
	)
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

func shmUnlink(path string) error {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return err
	}
	_, _, errno := darwinSyscall( //nolint:gosec // G103: darwin libSystem shm_unlink requires NUL-terminated path pointer
		libc_shm_unlink_trampoline_addr,
		uintptr(unsafe.Pointer(p)),
		0,
		0,
	)
	if errno != 0 {
		return errno
	}
	return nil
}

func inspectShmObject(name string) (shmInfo, error) {
	shmPath, err := darwinShmPath(name)
	if err != nil {
		return shmInfo{}, err
	}
	fd, err := shmOpen(shmPath, unix.O_RDONLY, 0)
	if err != nil {
		return shmInfo{}, err
	}
	defer func() { _ = unix.Close(fd) }()

	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return shmInfo{}, err
	}
	if int(st.Uid) != os.Getuid() {
		return shmInfo{}, errors.New("shm object owned by different uid")
	}
	out := shmInfo{Name: name, Size: st.Size}
	if st.Size >= 24 {
		pageSize := max(os.Getpagesize(), 4096)
		mapLen := min(int64(pageSize), st.Size)
		data, merr := unix.Mmap(fd, 0, int(mapLen), unix.PROT_READ, unix.MAP_SHARED)
		if merr == nil {
			if w, h, isPNG := parsePNGDimensions(data); isPNG {
				out.Width, out.Height, out.IsPNG = w, h, true
			}
			_ = unix.Munmap(data)
		}
	}
	return out, nil
}

func readShmObject(name string, maxBytes int64) ([]byte, error) {
	shmPath, err := darwinShmPath(name)
	if err != nil {
		return nil, err
	}
	fd, err := shmOpen(shmPath, unix.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(fd) }()
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if int(st.Uid) != os.Getuid() {
		return nil, errors.New("shm object owned by different uid")
	}
	if st.Size <= 0 || st.Size > maxBytes {
		return nil, errors.New("shm object size out of bounds")
	}
	data, merr := unix.Mmap(fd, 0, int(st.Size), unix.PROT_READ, unix.MAP_SHARED)
	if merr != nil {
		return nil, merr
	}
	defer func() { _ = unix.Munmap(data) }()
	out := make([]byte, len(data))
	copy(out, data)
	return out, nil
}

// CleanupDroppedShm unlinks a UID-verified POSIX shared-memory object on macOS.
func CleanupDroppedShm(name string) error {
	if _, err := inspectShmObject(name); err != nil {
		return err
	}
	shmPath, err := darwinShmPath(name)
	if err != nil {
		return err
	}
	return shmUnlink(shmPath)
}

// CreateLocalShmProbe creates a small temporary shared-memory object on macOS
// for startup capability probing. Callers remove it with CleanupDroppedShm.
func CreateLocalShmProbe(name string, payload []byte) error {
	shmPath, err := darwinShmPath(name)
	if err != nil {
		return err
	}
	fd, err := shmOpen(shmPath, unix.O_CREAT|unix.O_EXCL|unix.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err = unix.Ftruncate(fd, int64(len(payload))); err != nil {
		_ = unix.Close(fd)
		_ = shmUnlink(shmPath)
		return err
	}
	if len(payload) > 0 {
		data, merr := unix.Mmap(fd, 0, len(payload), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
		if merr != nil {
			_ = unix.Close(fd)
			_ = shmUnlink(shmPath)
			return merr
		}
		copy(data, payload)
		_ = unix.Munmap(data)
	}
	return unix.Close(fd)
}
