package tui

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// localReportedCwd turns an OSC 7 report into a path on this computer. Shells send either a
// plain path or a file://host/percent-encoded-path URL. Reports about another host (a shell
// reached over ssh) return "" so callers fall back to what the core knows.
func localReportedCwd(raw string) string {
	if filepath.IsAbs(raw) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "file" && u.Scheme != "kitty-shell-cwd") || !filepath.IsAbs(u.Path) {
		return ""
	}
	if !isLocalURLHost(u.Hostname()) {
		return ""
	}
	return u.Path
}

func isLocalURLHost(host string) bool {
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	self, _ := os.Hostname()
	if self == "" {
		return false
	}
	short, _, _ := strings.Cut(self, ".")
	return strings.EqualFold(host, self) || strings.EqualFold(host, short)
}
