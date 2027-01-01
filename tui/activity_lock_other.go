//go:build !unix

package tui

func withActivityFileLock(_ string, fn func() error) error {
	return fn()
}
