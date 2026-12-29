package vt

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const kittyTempFileMarker = "tty-graphics-protocol"

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// isValidShmName validates a POSIX shared-memory basename (no leading slash,
// no path separators, only [A-Za-z0-9._-]).
func isValidShmName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func decodeShmName(payload []byte) (string, error) {
	if len(payload) == 0 {
		return "", errors.New("empty shm name payload")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(payload)))
	if err != nil {
		return "", err
	}
	name := strings.TrimPrefix(string(raw), "/")
	if !isValidShmName(name) {
		return "", errors.New("invalid shm object name")
	}
	return name, nil
}

// decodeTmpImagePath decodes a base64 t=t temporary file path and verifies it
// is an absolute clean path strictly inside os.TempDir() containing the Kitty
// protocol safety marker "tty-graphics-protocol". Returns (dir, base, nil).
func decodeTmpImagePath(payload []byte) (dir, base string, err error) {
	if len(payload) == 0 {
		return "", "", errors.New("empty temp file path payload")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(payload)))
	if err != nil {
		return "", "", err
	}
	p := string(raw)
	if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
		return "", "", errors.New("invalid temp file path")
	}
	clean := filepath.Clean(p)
	if !strings.Contains(clean, kittyTempFileMarker) {
		return "", "", errors.New("temp file missing tty-graphics-protocol marker")
	}
	tmpRoot := filepath.Clean(os.TempDir())
	if resolved, rerr := filepath.EvalSymlinks(tmpRoot); rerr == nil {
		tmpRoot = resolved
	}
	dir = filepath.Dir(clean)
	base = filepath.Base(clean)
	if base == "" || base == "." || base == ".." {
		return "", "", errors.New("invalid temp file basename")
	}
	resolvedDir, rerr := filepath.EvalSymlinks(dir)
	if rerr != nil {
		return "", "", rerr
	}
	if resolvedDir != tmpRoot && !strings.HasPrefix(resolvedDir, tmpRoot+string(filepath.Separator)) {
		return "", "", errors.New("temp file outside temp directory")
	}
	return resolvedDir, base, nil
}

// parsePNGDimensions reads width and height from the first 24 bytes of a PNG IHDR chunk.
func parsePNGDimensions(hdr []byte) (w, h int, ok bool) {
	if len(hdr) < 24 {
		return 0, 0, false
	}
	if !bytes.Equal(hdr[0:8], pngSignature) || string(hdr[12:16]) != "IHDR" {
		return 0, 0, false
	}
	pw := binary.BigEndian.Uint32(hdr[16:20])
	ph := binary.BigEndian.Uint32(hdr[20:24])
	if pw == 0 || ph == 0 || pw > 65535 || ph > 65535 {
		return 0, 0, false
	}
	return int(pw), int(ph), true
}

// shmInfo describes a validated local POSIX shared-memory object.
type shmInfo struct {
	Name   string
	Size   int64
	Width  int
	Height int
	IsPNG  bool
}
