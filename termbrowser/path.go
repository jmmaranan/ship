// Package termbrowser implements the dedicated TERMINAL_BROWSER_TERMINAL_SOCKET
// v1 JSON-line host protocol over a private per-session Unix domain socket.
package termbrowser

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
)

// SocketPath returns the deterministic terminal-browser host socket path for a session.
// When override is non-empty, filepath.Clean(override) is returned directly.
func SocketPath(session, hcSocket, override string) string {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override)
	}
	return hashedSocketPath("tb", normalizeKey(session, hcSocket, os.Getenv))
}

// SocketPathForControl derives the terminal-browser socket path alongside a
// custom --control-socket override so a second TUI with a custom control socket
// never clobbers the session's default tb socket.
func SocketPathForControl(controlOverride, session, hcSocket string) string {
	ov := strings.TrimSpace(controlOverride)
	if ov == "" {
		return SocketPath(session, hcSocket, "")
	}
	clean := filepath.Clean(ov)
	base := strings.TrimSuffix(clean, ".sock")
	cand := base + ".tb.sock"
	if len(cand) <= MaxUnixSocketBytes {
		return cand
	}
	sum := sha256.Sum256([]byte(clean))
	name := "tb-" + hex.EncodeToString(sum[:8]) + ".sock"
	inDir := filepath.Join(filepath.Dir(clean), name)
	if len(inDir) <= MaxUnixSocketBytes {
		return inDir
	}
	return filepath.Join(fmt.Sprintf("/tmp/ship-%d", os.Getuid()), name)
}

func normalizeKey(session, hcSocket string, getenv func(string) string) string {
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

func ensurePrivateDir(dir string) error {
	clean := filepath.Clean(dir)
	if isForbiddenDir(clean) {
		return &ship.Error{
			Kind:    ship.ErrInvalid,
			Op:      "termbrowser.ensurePrivateDir",
			Message: fmt.Sprintf("refusing to use shared directory %q for private socket", clean),
		}
	}
	_, statErr := os.Lstat(clean)
	created := os.IsNotExist(statErr)
	if created {
		if err := os.MkdirAll(clean, 0o700); err != nil {
			return &ship.Error{
				Kind:    ship.ErrUnavailable,
				Op:      "termbrowser.ensurePrivateDir",
				Message: fmt.Sprintf("create socket directory %q: %v", clean, err),
				Err:     err,
			}
		}
	}
	return verifyPrivateDir(clean, created || isDefaultRuntimeDir(clean))
}

func isForbiddenDir(clean string) bool {
	if clean == "/" || clean == "/tmp" || clean == "/var/tmp" || clean == "." {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == clean {
		return true
	}
	return false
}
