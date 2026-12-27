//go:build e2e

package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func pixelRGB(img image.Image, x, y int) (r, g, b uint8) {
	c, ok := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	if !ok {
		return 0, 0, 0
	}
	return c.R, c.G, c.B
}

func countNonBackgroundPixels(img image.Image) int {
	b := img.Bounds()
	if b.Empty() {
		return 0
	}
	br, bg, bb := pixelRGB(img, b.Min.X, b.Min.Y)
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			r, g, bl := pixelRGB(img, x, y)
			if absDiffU8(r, br) > 12 || absDiffU8(g, bg) > 12 || absDiffU8(bl, bb) > 12 {
				n++
			}
		}
	}
	return n
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func countMatchingPixels(img image.Image, pred func(r, g, b uint8) bool) int {
	bounds := img.Bounds()
	n := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if pred(pixelRGB(img, x, y)) {
				n++
			}
		}
	}
	return n
}

func isBrightGreenPixel(r, g, b uint8) bool {
	return g >= 210 && r <= 50 && b <= 110
}

func countRegionPixelDiff(a, b image.Image, minX int) int {
	ba, bb := a.Bounds(), b.Bounds()
	x0 := max(minX, max(ba.Min.X, bb.Min.X))
	x1 := min(ba.Max.X, bb.Max.X)
	y0 := max(ba.Min.Y, bb.Min.Y)
	y1 := min(ba.Max.Y, bb.Max.Y)
	diff := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r1, g1, b1 := pixelRGB(a, x, y)
			r2, g2, b2 := pixelRGB(b, x, y)
			if absDiffU8(r1, r2) > 10 || absDiffU8(g1, g2) > 10 || absDiffU8(b1, b2) > 10 {
				diff++
			}
		}
	}
	return diff
}

func writeRedrawLoopScript(t *testing.T, dir string) string {
	t.Helper()
	scriptPath := filepath.Join(dir, "redraw_loop.sh")
	script := "#!/bin/sh\nfor i in 1 2 3 4 5; do printf '\\033[HFRAME-%d\\r\\nLINE2\\033[2A' \"$i\"; sleep 0.05; done\nprintf '\\r\\nDONE\\r\\n'\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil { //nolint:gosec // G306: executable temp test helper script
		t.Fatalf("write redraw_loop.sh: %v", err)
	}
	return scriptPath
}

func writeKittyGreenEmitterScript(t *testing.T, dir string) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 180, 120))
	fill := color.RGBA{R: 0x00, G: 0xff, B: 0x44, A: 0xff}
	for y := 0; y < 120; y++ {
		for x := 0; x < 180; x++ {
			img.SetRGBA(x, y, fill)
		}
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatalf("encode green png: %v", err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw.Bytes())
	var seq bytes.Buffer
	const chunkSize = 4096
	for off := 0; off < len(encoded); off += chunkSize {
		end := min(len(encoded), off+chunkSize)
		more := 0
		if end < len(encoded) {
			more = 1
		}
		if off == 0 {
			fmt.Fprintf(&seq, "\x1b_Ga=T,f=100,q=2,m=%d;%s\x1b\\", more, encoded[off:end])
		} else {
			fmt.Fprintf(&seq, "\x1b_Gm=%d;%s\x1b\\", more, encoded[off:end])
		}
	}
	seq.WriteString("\n")
	payloadPath := filepath.Join(dir, "green.kitty")
	if err := os.WriteFile(payloadPath, seq.Bytes(), 0o600); err != nil {
		t.Fatalf("write green.kitty: %v", err)
	}
	scriptPath := filepath.Join(dir, "emit_green.sh")
	script := "#!/bin/sh\ncat " + strconv.Quote(payloadPath) + "\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil { //nolint:gosec // G306: executable temp test helper script
		t.Fatalf("write emit_green.sh: %v", err)
	}
	return scriptPath
}

func snapshotShipShmFiles() map[string]bool {
	out := make(map[string]bool)
	entries, err := os.ReadDir("/dev/shm")
	if err != nil {
		return out
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), "ship-") {
			out[ent.Name()] = true
		}
	}
	return out
}
