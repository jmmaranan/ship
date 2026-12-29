//go:build !linux && !(darwin && (arm64 || amd64))

package vt

import "errors"

var errShmUnsupported = errors.New("posix shm passthrough unsupported on this platform")

func inspectShmObject(_ string) (shmInfo, error) {
	return shmInfo{}, errShmUnsupported
}

// CloneLocalShmForHost is a stub returning errShmUnsupported on unsupported platforms.
func CloneLocalShmForHost(srcName string) (string, error) {
	return srcName, errShmUnsupported
}

// SweepDeadShmFiles is a no-op stub on unsupported platforms.
func SweepDeadShmFiles() int {
	return 0
}

// CleanupOwnHostShm is a no-op stub on unsupported platforms.
func CleanupOwnHostShm() int {
	return 0
}

func readAndUnlinkTempImage(_, _ string, _, _ int, _ int64) ([]byte, error) {
	return nil, errShmUnsupported
}

// CleanupDroppedShm is a no-op stub returning errShmUnsupported on unsupported platforms.
func CleanupDroppedShm(_ string) error {
	return errShmUnsupported
}

// CreateLocalShmProbe returns errShmUnsupported on unsupported platforms.
func CreateLocalShmProbe(_ string, _ []byte) error {
	return errShmUnsupported
}
