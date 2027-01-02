package vt_test

import (
	"testing"

	"github.com/jmmaranan/ship/vt"
)

// TestLinksReviewPathsInAgentOutput covers the ways agents and tools wrap a
// path: tool-call lines, Markdown links, and @file references.
func TestLinksReviewPathsInAgentOutput(t *testing.T) {
	cases := []struct{ line, want string }{
		{"● Update(README.md)", "README.md"},
		{"  Read(tui/app.go)", "tui/app.go"},
		{"● Update(tui/app.go:12)", "tui/app.go:12"},
		{"Read(app/(group)/page.tsx)", "app/(group)/page.tsx"},
		{"see [the docs](docs/a.md) now", "docs/a.md"},
		{"app/(group)/page.tsx:12", "app/(group)/page.tsx:12"},
		{"node_modules/@types/x.d.ts", "node_modules/@types/x.d.ts"},
		{"foo.go(12,3): bad", "foo.go"},
	}
	for _, tc := range cases {
		found := false
		links := vt.ScanLineLinks(tc.line)
		for _, l := range links {
			found = found || l.Target == tc.want
		}
		if !found {
			t.Errorf("%q: no link to %q, got %+v", tc.line, tc.want, links)
		}
	}
}

// TestLinksReviewNoAbsolutePathFromMiddleOfRelativePath stops "backup/etc/hosts"
// from being read as the unrelated file /etc/hosts.
func TestLinksReviewNoAbsolutePathFromMiddleOfRelativePath(t *testing.T) {
	for _, line := range []string{"cmd/ship/Makefile", "backup/etc/hosts", "x~/a/b"} {
		for _, l := range vt.ScanLineLinks(line) {
			if l.StartCol != 0 {
				t.Errorf("%q: link %q starts in the middle of the path", line, l.Target)
			}
		}
	}
}

// TestLinksReviewWrappedWideCharURLIsWhole wraps a URL where a wide character
// does not fit in the last column and leaves a blank cell there.
func TestLinksReviewWrappedWideCharURLIsWhole(t *testing.T) {
	const url = "https://e.c/日本語/日本語/x"
	for cols := 8; cols <= 24; cols++ {
		p := vt.New(vt.Options{Cols: cols, Rows: 8})
		_, _ = p.Write([]byte(url))
		for row := range 2 {
			if l, ok := p.LinkAt(row, 1); ok && l.Target != url {
				t.Errorf("%d columns, row %d: cut to %q", cols, row, l.Target)
			} else if !ok && row*cols < 20 {
				t.Errorf("%d columns, row %d: no link", cols, row)
			}
		}
		_ = p.Close()
	}
}
