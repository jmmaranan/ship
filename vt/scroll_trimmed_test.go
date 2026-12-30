package vt_test

import (
	"fmt"
	"testing"

	"github.com/jmmaranan/ship/vt"
)

func TestScrollbackTrimmedMonotonic(t *testing.T) {
	t.Parallel()
	p := vt.New(vt.Options{Cols: 40, Rows: 10, ScrollbackLines: 20})
	if p.ScrollbackTrimmed() != 0 {
		t.Fatalf("initial ScrollbackTrimmed = %d, want 0", p.ScrollbackTrimmed())
	}
	for i := range 35 {
		if _, err := fmt.Fprintf(p, "line-%02d\r\n", i); err != nil {
			t.Fatal(err)
		}
	}
	first := p.ScrollbackTrimmed()
	if first == 0 {
		t.Fatalf("expected ScrollbackTrimmed > 0 after overflowing 20-line scrollback (sb=%d)", p.ScrollbackLen())
	}
	for i := 35; i < 45; i++ {
		if _, err := fmt.Fprintf(p, "line-%02d\r\n", i); err != nil {
			t.Fatal(err)
		}
	}
	second := p.ScrollbackTrimmed()
	if second-first != 10 {
		t.Fatalf("ScrollbackTrimmed delta = %d, want 10 (first=%d second=%d)", second-first, first, second)
	}
	p.Clear()
	if p.ScrollbackTrimmed() < second+uint64(20) {
		t.Fatalf("Clear did not advance ScrollbackTrimmed: got %d, prev %d", p.ScrollbackTrimmed(), second)
	}
}
