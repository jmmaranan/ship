//go:build linux

package vt

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	linuxShmRoot = "/dev/shm"
	shmProbePref = "ship-shm-probe-"
	shmClonePref = "ship-k-"
)

var shmCloneSeq atomic.Uint64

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

// CloneLocalShmForHost creates a zero-copy hard-link inside /dev/shm from a
// verified UID-owned regular source object to a private ship-k-<pid>-<seq>
// name so multiple local ship viewers never race when the outer terminal
// unlinks the name it was handed.
func CloneLocalShmForHost(srcName string) (string, error) {
	if !isValidShmName(srcName) {
		return "", errors.New("invalid shm name")
	}
	dirfd, err := unix.Open(linuxShmRoot, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = unix.Close(dirfd) }()

	srcfd, err := unix.Openat(dirfd, srcName, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	var st unix.Stat_t
	ferr := unix.Fstat(srcfd, &st)
	_ = unix.Close(srcfd)
	if ferr != nil {
		return "", ferr
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", errors.New("shm object is not a regular file")
	}
	if int(st.Uid) != os.Getuid() {
		return "", errors.New("shm object owned by different uid")
	}

	linkName := fmt.Sprintf("%s%d-%d", shmClonePref, os.Getpid(), shmCloneSeq.Add(1))
	if err := unix.Linkat(dirfd, srcName, dirfd, linkName, 0); err != nil {
		return "", err
	}
	return linkName, nil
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

// SweepDeadShmFiles unlinks UID-owned /dev/shm/ship-shm-probe-<deadpid>-* and
// /dev/shm/ship-k-<deadpid>-* files whose owning PID no longer exists (ESRCH).
func SweepDeadShmFiles() int {
	entries, err := os.ReadDir(linuxShmRoot)
	if err != nil {
		return 0
	}
	selfPID := os.Getpid()
	removed := 0
	for _, ent := range entries {
		name := ent.Name()
		pid, ok := parseShipShmPID(name)
		if !ok || pid <= 0 || pid == selfPID {
			continue
		}
		if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			continue
		}
		if err := CleanupDroppedShm(name); err == nil {
			removed++
		}
	}
	return removed
}

// CleanupOwnHostShm removes UID-owned /dev/shm/ship-k-<pid>-* and
// /dev/shm/ship-shm-probe-<pid>-* files belonging to the current process via
// os.OpenRoot so teardown leaves zero leaked links even if the outer terminal
// closed mid-frame.
func CleanupOwnHostShm() int {
	entries, err := os.ReadDir(linuxShmRoot)
	if err != nil {
		return 0
	}
	selfPID := os.Getpid()
	removed := 0
	for _, ent := range entries {
		name := ent.Name()
		pid, ok := parseShipShmPID(name)
		if !ok || pid != selfPID {
			continue
		}
		if err := CleanupDroppedShm(name); err == nil {
			removed++
		}
	}
	return removed
}

func parseShipShmPID(name string) (int, bool) {
	var rest string
	switch {
	case strings.HasPrefix(name, shmProbePref):
		rest = strings.TrimPrefix(name, shmProbePref)
	case strings.HasPrefix(name, shmClonePref):
		rest = strings.TrimPrefix(name, shmClonePref)
	default:
		return 0, false
	}
	pidStr, _, ok := strings.Cut(rest, "-")
	if !ok || pidStr == "" {
		return 0, false
	}
	pid, err := strconv.Atoi(pidStr)
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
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

// readAndUnlinkTempImage opens a validated UID-owned regular temp file inside
// dir using O_NOFOLLOW, reads up to maxBytes starting at offset (bounded by
// size if > 0), and unlinks the file before returning.
func readAndUnlinkTempImage(dir, base string, offset, size int, maxBytes int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(base, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("temp file is not regular")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() {
		_ = f.Close()
		return nil, errors.New("temp file owned by different uid")
	}
	defer func() { _ = root.Remove(base) }()
	defer func() { _ = f.Close() }()

	if offset > 0 {
		if int64(offset) > info.Size() {
			return nil, errors.New("temp file offset past end")
		}
		if _, err = f.Seek(int64(offset), io.SeekStart); err != nil {
			return nil, err
		}
	}
	limit := maxBytes
	if size > 0 {
		if int64(offset)+int64(size) > info.Size() {
			return nil, errors.New("temp file size past end")
		}
		limit = min(limit, int64(size))
	} else if info.Size()-int64(offset) > maxBytes {
		return nil, errors.New("temp file exceeds max size")
	}
	return io.ReadAll(io.LimitReader(f, limit))
}
