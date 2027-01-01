//go:build linux || darwin

package vt

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// readAndUnlinkTempImage opens a validated UID-owned regular temp file inside
// dir using O_NOFOLLOW, reads up to maxBytes starting at offset (bounded by
// size if > 0), and unlinks the file before returning.
func readAndUnlinkTempImage(dir, base string, offset, size int, maxBytes int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, info, err := openVerifiedTempFile(root, base)
	if err != nil {
		return nil, err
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

func openVerifiedTempFile(root *os.Root, base string) (*os.File, os.FileInfo, error) {
	lstatInfo, err := root.Lstat(base)
	if err != nil {
		return nil, nil, err
	}
	if !lstatInfo.Mode().IsRegular() {
		return nil, nil, errors.New("temp file is not regular")
	}
	f, err := root.OpenFile(base, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(lstatInfo, info) {
		_ = f.Close()
		return nil, nil, errors.New("temp file replaced or not regular")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() {
		_ = f.Close()
		return nil, nil, errors.New("temp file owned by different uid")
	}
	return f, info, nil
}
