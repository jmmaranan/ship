//go:build !unix

package control

import (
	"os"

	"github.com/jmmaranan/ship"
)

func verifyPrivateDir(_ string, _ bool) error { return nil }

func acquireLock(_ string) (*os.File, error) {
	return nil, &ship.Error{
		Kind:    ship.ErrUnavailable,
		Op:      "control.acquireLock",
		Message: "Unix control socket locking is unsupported on this platform",
	}
}
