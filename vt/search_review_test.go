package vt

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// The ASCII pre-check may only skip work: every query must return exactly the
// matches the engine finds on its own.
func TestSearchPrecheckMatchesEngine(t *testing.T) {
	rng := rand.New(rand.NewSource(7)) //nolint:gosec // G404: seeded fuzz input
	toks := []string{
		"a", "B", "k", "K", "s", "x", " ", "  ", "ab", "foo", "Bar", "\u6f22", "\u212a", "\u017f", "e\u0301", "\u0130",
		"\r\n", "\t", "\x1b[3C", "\x1b[2;5H", "\x1b[K", "\x1b[2X", "\x1b[L",
	}
	queries := []string{"a", "k", "ks", "foo", "foobar", "ab ", " a", "x  b", "bar", "sk", "i", "aaaa", "fooba"}
	hits := 0
	for it := range 500 {
		p := New(Options{Cols: 6 + rng.Intn(14), Rows: 2 + rng.Intn(5), ScrollbackLines: 50})
		var sb strings.Builder
		for range 20 + rng.Intn(80) {
			sb.WriteString(toks[rng.Intn(len(toks))])
		}
		if _, err := p.Write([]byte(sb.String())); err != nil {
			t.Fatal(err)
		}
		if it%3 == 0 {
			p.Resize(6+rng.Intn(14), 2+rng.Intn(5))
		}
		for _, q := range queries {
			want := len(p.emu.Search(regexp.MustCompile("(?i)" + regexp.QuoteMeta(q))))
			if got := len(p.Search(q)); got != want {
				t.Fatalf("Search(%q) = %d matches, engine finds %d in %q", q, got, want, sb.String())
			}
			hits += want
		}
		_ = p.Close()
	}
	if hits == 0 {
		t.Fatal("generator produced no matches; the comparison proved nothing")
	}
}
