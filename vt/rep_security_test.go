package vt

import (
	"bytes"
	"strconv"
	"testing"
)

func TestRepOversizedClusterIsDropped(t *testing.T) {
	t.Parallel()
	p := New(Options{Cols: 80, Rows: 24})
	t.Cleanup(func() { _ = p.Close() })

	// 1 base byte + 2000 combining acute marks (4001 bytes, > maxClusterBytes).
	oversized := append([]byte("e"), bytes.Repeat([]byte("\u0301"), 2000)...)
	if _, err := p.Write(oversized); err != nil {
		t.Fatalf("Write oversized cluster: %v", err)
	}
	if len(p.rep.lastCluster) != 0 || p.rep.hasUTF8 || !p.rep.suppress {
		t.Fatalf("oversized cluster should suppress REP: lastCluster=%d hasUTF8=%v suppress=%v",
			len(p.rep.lastCluster), p.rep.hasUTF8, p.rep.suppress)
	}
	if p.lastPrint.valid {
		t.Fatal("oversized cluster must not remain valid in lastPrint")
	}
	if out := p.rep.filter([]byte("\x1b[65535b")); len(out) != 0 {
		t.Fatalf("REP after oversized cluster must be dropped, got %d bytes", len(out))
	}
}

func TestRepPerChunkBudgetAndNormalBoxDrawing(t *testing.T) {
	t.Parallel()
	p := New(Options{Cols: 200, Rows: 60})
	t.Cleanup(func() { _ = p.Close() })

	// 63-byte valid cluster (< maxClusterBytes).
	cluster := append([]byte("e"), bytes.Repeat([]byte("\u0301"), 31)...)
	if _, err := p.Write(cluster); err != nil {
		t.Fatalf("Write valid 63-byte cluster: %v", err)
	}
	in := bytes.Repeat([]byte("\x1b[65535b"), 512)
	out := p.rep.filter(in)
	maxBudget := max(p.rep.maxRepeat*maxClusterBytes, minRepBudgetBytes)
	if len(out) > maxBudget {
		t.Fatalf("512x REP output %d exceeds per-call budget %d", len(out), maxBudget)
	}

	// Normal single full-screen box-drawing REP (U+2500) still expands completely.
	p2 := New(Options{Cols: 200, Rows: 60})
	t.Cleanup(func() { _ = p2.Close() })
	if _, err := p2.Write([]byte("\u2500")); err != nil {
		t.Fatalf("Write U+2500: %v", err)
	}
	const wantCount = 11999
	out2 := p2.rep.filter([]byte("\x1b[11999b"))
	if want := wantCount * 3; len(out2) != want {
		t.Fatalf("U+2500 REP 11999 expanded to %d bytes, want %d", len(out2), want)
	}
}

func TestRetroactiveGraphemeJoinCapsClusterBytes(t *testing.T) {
	t.Parallel()
	p := New(Options{Cols: 80, Rows: 24})
	t.Cleanup(func() { _ = p.Close() })

	if _, err := p.Write([]byte("e\u0301")); err != nil {
		t.Fatalf("Write base grapheme: %v", err)
	}
	marks := bytes.Repeat([]byte("\u0301"), 32) // 64 bytes of combining marks
	for range 200 {
		if _, err := p.Write(marks); err != nil {
			t.Fatalf("Write combining marks: %v", err)
		}
		if len(p.lastPrint.cluster) > maxClusterBytes {
			t.Fatalf("lastPrint.cluster grew to %d bytes (> %d)", len(p.lastPrint.cluster), maxClusterBytes)
		}
		if len(p.rep.lastCluster) > maxClusterBytes {
			t.Fatalf("rep.lastCluster grew to %d bytes (> %d)", len(p.rep.lastCluster), maxClusterBytes)
		}
	}
	if p.lastPrint.valid {
		t.Fatal("lastPrint should invalidate once joined cluster exceeds maxClusterBytes")
	}
}

func TestRepSmallPaneMultiLineRulesNotDropped(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cols, rows int
		lines      int
	}{
		{20, 5, 200},
		{40, 10, 200},
		{80, 10, 200},
	} {
		p := New(Options{Cols: tc.cols, Rows: tc.rows})
		t.Cleanup(func() { _ = p.Close() })
		var buf bytes.Buffer
		for range tc.lines {
			buf.WriteString("\u2500\x1b[")
			buf.WriteString(strconv.Itoa(tc.cols - 1))
			buf.WriteString("b\r\n")
		}
		out := p.rep.filter(buf.Bytes())
		wantLineLen := tc.cols*3 + 2 // cols * 3-byte U+2500 + "\r\n"
		if want := tc.lines * wantLineLen; len(out) != want {
			t.Fatalf("%dx%d: %d rule lines expanded to %d bytes, want %d (dropped rules)",
				tc.cols, tc.rows, tc.lines, len(out), want)
		}
	}
}
