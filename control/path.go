// Package control provides the per-session Unix domain control socket,
// single-instance session lock, and typed IPC client/server for ship.
package control

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jmmaranan/ship"
)

const (
	// MaxUnixSocketBytes leaves safe margin below macOS's 104-byte sun_path limit.
	MaxUnixSocketBytes = 96
	opEnsurePrivateDir = "control.EnsurePrivateDir"
	opAcquireLock      = "control.acquireLock"
	opListen           = "control.Listen"
	opServer           = "control.Server"
	opClient           = "control.Client"
)

// ResolveTarget resolves the canonical effective (session, socket) pair using
// strict precedence: --socket -> --session -> $HC_SOCKET -> $HC_SESSION ->
// $HC_TERMINAL_SOCKET -> "default".
func ResolveTarget(flagSession, flagSocket string, getenv func(string) string) (session, hcSocket string) {
	if s := strings.TrimSpace(flagSocket); s != "" {
		return "", filepath.Clean(s)
	}
	if s := strings.TrimSpace(flagSession); s != "" {
		return s, ""
	}
	if getenv != nil {
		if s := strings.TrimSpace(getenv("HC_SOCKET")); s != "" {
			return "", filepath.Clean(s)
		}
		if s := strings.TrimSpace(getenv("HC_SESSION")); s != "" {
			return s, ""
		}
		if s := strings.TrimSpace(getenv("HC_TERMINAL_SOCKET")); s != "" {
			return "", filepath.Clean(s)
		}
	}
	return "default", ""
}

// NormalizeKey maps a (session, hcSocket) pair to a canonical session key so
// --session A, HC_SESSION=A, and --socket <default-hc-dir>/A.sock share the
// same hash key.
func NormalizeKey(session, hcSocket string, getenv func(string) string) string {
	sock := strings.TrimSpace(hcSocket)
	if sock != "" {
		clean := filepath.Clean(sock)
		base := filepath.Base(clean)
		if strings.HasSuffix(base, ".sock") && isStandardHCSockDir(filepath.Dir(clean), getenv) {
			name := strings.TrimSuffix(base, ".sock")
			if name != "" {
				return "session:" + name
			}
		}
		return "socket:" + clean
	}
	sess := strings.TrimSpace(session)
	if sess == "" {
		sess = "default"
	}
	return "session:" + sess
}

func isStandardHCSockDir(dir string, getenv func(string) string) bool {
	clean := filepath.Clean(dir)
	var xdg string
	if getenv != nil {
		xdg = strings.TrimSpace(getenv("XDG_RUNTIME_DIR"))
	}
	if xdg != "" && filepath.Clean(filepath.Join(xdg, "herdr-core")) == clean {
		return true
	}
	runDir := filepath.Clean(fmt.Sprintf("/run/user/%d/herdr-core", os.Getuid()))
	if clean == runDir {
		return true
	}
	tmpDir := filepath.Clean(fmt.Sprintf("/tmp/herdr-core-%d", os.Getuid()))
	return clean == tmpDir
}

// SocketPath returns the deterministic control Unix socket path for a session.
// When override is non-empty, filepath.Clean(override) is returned directly.
func SocketPath(session, hcSocket, override string) string {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override)
	}
	return hashedSocketPath("ctl", NormalizeKey(session, hcSocket, os.Getenv))
}

func hashedSocketPath(prefix, key string) string {
	sum := sha256.Sum256([]byte(key))
	name := prefix + "-" + hex.EncodeToString(sum[:8]) + ".sock"

	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
		cand := filepath.Join(xdg, "ship", name)
		if len(cand) <= MaxUnixSocketBytes {
			return cand
		}
	}
	return filepath.Join(fmt.Sprintf("/tmp/ship-%d", os.Getuid()), name)
}

func isDefaultRuntimeDir(clean string) bool {
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
		if filepath.Clean(filepath.Join(xdg, "ship")) == clean {
			return true
		}
	}
	return filepath.Clean(fmt.Sprintf("/tmp/ship-%d", os.Getuid())) == clean
}

// EnsurePrivateDir ensures dir exists as a real, UID-owned 0700 directory.
// It refuses symlinks and never chmods shared roots such as /tmp, /, or $HOME.
func EnsurePrivateDir(dir string) error {
	return ensureSocketDir(dir, true)
}

func ensureSocketDir(dir string, enforceMode bool) error {
	clean := filepath.Clean(dir)
	if isForbiddenChmodDir(clean) {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      opEnsurePrivateDir,
			Message: fmt.Sprintf("refusing to use shared directory %q for private socket", clean),
		}
	}
	_, statErr := os.Lstat(clean)
	created := os.IsNotExist(statErr)
	if created {
		if err := os.MkdirAll(clean, 0o700); err != nil {
			return &ship.Error{
				Kind:    ship.ErrUnavailable,
				Op:      opEnsurePrivateDir,
				Message: fmt.Sprintf("create socket directory %q: %v", clean, err),
				Err:     err,
			}
		}
	}
	return verifyPrivateDir(clean, enforceMode || created || isDefaultRuntimeDir(clean))
}

func isForbiddenChmodDir(clean string) bool {
	if clean == "/" || clean == "/tmp" || clean == "/var/tmp" || clean == "." {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == clean {
		return true
	}
	return false
}
