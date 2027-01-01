//go:build linux || darwin

package vt

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadAndUnlinkTempImageRejectsIntraRootSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "secret.bin")
	if err := os.WriteFile(target, []byte("secret-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "img-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readAndUnlinkTempImage(dir, "img-link", 0, 0, 1024); err == nil {
		t.Fatal("expected intra-root symlink to be rejected")
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("target file must remain untouched: %v", err)
	}
	// Regular file inside dir still reads and unlinks cleanly.
	reg := filepath.Join(dir, "img-reg")
	if err := os.WriteFile(reg, []byte("ok-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readAndUnlinkTempImage(dir, "img-reg", 0, 0, 1024)
	if err != nil || string(got) != "ok-bytes" {
		t.Fatalf("regular temp file read = %q, err=%v", got, err)
	}
	if _, err := os.Stat(reg); !os.IsNotExist(err) {
		t.Fatalf("expected regular temp file unlinked, stat err=%v", err)
	}
}

func TestPaneVTSearchUnicodeKelvinAndLongS(t *testing.T) {
	p := New(Options{Cols: 40, Rows: 10})
	t.Cleanup(func() { _ = p.Close() })
	if _, err := p.Write([]byte("Kelvin: \u212a  LongS: \u017f\r\n")); err != nil {
		t.Fatal(err)
	}
	if got := p.Search("k"); len(got) < 2 {
		t.Fatalf("expected ASCII 'k' to match both 'K' and Kelvin sign U+212A, got %+v", got)
	}
	if got := p.Search("s"); len(got) < 2 {
		t.Fatalf("expected ASCII 's' to match both 'S' and long s U+017F, got %+v", got)
	}
}
