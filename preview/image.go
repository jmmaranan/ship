package preview

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"  // register GIF decoder
	_ "image/jpeg" // register JPEG decoder
	"image/png"
	"io"

	_ "golang.org/x/image/webp" // register WebP decoder
)

// ImageData holds decoded metadata, PNG bytes scaled for Kitty graphics, and
// the downscaled image for 24-bit half-block fallback rendering.
type ImageData struct {
	Format  string
	OrigW   int
	OrigH   int
	ScaledW int
	ScaledH int
	PNG     []byte
	img     image.Image
}

// HalfBlockCell represents two vertically stacked truecolor pixels packed into
// a single terminal cell rendered with the upper half-block glyph '▀'.
type HalfBlockCell struct {
	Fg color.RGBA
	Bg color.RGBA
}

// LoadImage safely validates fileSize and decoded dimensions before reading
// pixels (rejecting >10 MiB or >8192x8192 decompression bombs), then scales
// proportionally to fit maxPxW x maxPxH and encodes PNG bytes for Kitty output.
func LoadImage(r io.Reader, fileSize int64, maxPxW, maxPxH int) (*ImageData, error) {
	if fileSize > MaxImageBytes {
		return nil, fmt.Errorf("image exceeds %d MiB limit", MaxImageBytes>>20)
	}
	raw, err := io.ReadAll(io.LimitReader(r, MaxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxImageBytes {
		return nil, fmt.Errorf("image exceeds %d MiB limit", MaxImageBytes>>20)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode image header: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("image has zero dimensions")
	}
	if cfg.Width > MaxImageDim || cfg.Height > MaxImageDim {
		return nil, fmt.Errorf("image dimensions %dx%d exceed %d limit", cfg.Width, cfg.Height, MaxImageDim)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return nil, fmt.Errorf("image pixel count %dx%d exceeds %d limit", cfg.Width, cfg.Height, MaxImagePixels)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	scaled := scaleImageProportional(src, maxPxW, maxPxH)
	b := scaled.Bounds()
	var buf bytes.Buffer
	if err := png.Encode(&buf, scaled); err != nil {
		return nil, fmt.Errorf("encode scaled PNG: %w", err)
	}
	return &ImageData{
		Format:  format,
		OrigW:   cfg.Width,
		OrigH:   cfg.Height,
		ScaledW: b.Dx(),
		ScaledH: b.Dy(),
		PNG:     buf.Bytes(),
		img:     scaled,
	}, nil
}

// RenderHalfBlock samples img into a cols x rows cell grid where each cell packs
// 2 vertical pixels (Fg = upper pixel, Bg = lower pixel) for '▀' rendering.
func (d *ImageData) RenderHalfBlock(cols, rows int) [][]HalfBlockCell {
	if d == nil || d.img == nil || cols <= 0 || rows <= 0 {
		return nil
	}
	srcW, srcH := d.img.Bounds().Dx(), d.img.Bounds().Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil
	}
	targetW, targetH := fitAspect(srcW, srcH, cols, rows*2)
	resized := scaleToSize(d.img, targetW, targetH)
	gridH := (targetH + 1) / 2
	grid := make([][]HalfBlockCell, gridH)
	for r := range gridH {
		row := make([]HalfBlockCell, targetW)
		for c := range targetW {
			top := color.RGBAModel.Convert(resized.At(c, r*2)).(color.RGBA)
			bot := top
			if y2 := r*2 + 1; y2 < targetH {
				bot = color.RGBAModel.Convert(resized.At(c, y2)).(color.RGBA)
			}
			row[c] = HalfBlockCell{Fg: top, Bg: bot}
		}
		grid[r] = row
	}
	return grid
}

func scaleImageProportional(src image.Image, maxW, maxH int) image.Image {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if maxW <= 0 || maxH <= 0 {
		return src
	}
	if srcW <= maxW && srcH <= maxH {
		return src
	}
	tw, th := fitAspect(srcW, srcH, maxW, maxH)
	return scaleToSize(src, tw, th)
}

func fitAspect(srcW, srcH, maxW, maxH int) (w, h int) {
	w, h = srcW, srcH
	if w > maxW {
		h = max(1, (h*maxW)/w)
		w = maxW
	}
	if h > maxH {
		w = max(1, (w*maxH)/h)
		h = maxH
	}
	return max(1, w), max(1, h)
}

func scaleToSize(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW, srcH := max(1, sb.Dx()), max(1, sb.Dy())
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	for y := range dstH {
		sy0 := (y * srcH) / dstH
		sy1 := max(sy0+1, ((y+1)*srcH)/dstH)
		for x := range dstW {
			sx0 := (x * srcW) / dstW
			sx1 := max(sx0+1, ((x+1)*srcW)/dstW)
			dst.SetNRGBA(x, y, sampleBox(src, sb.Min.X+sx0, sb.Min.Y+sy0, sb.Min.X+sx1, sb.Min.Y+sy1))
		}
	}
	return dst
}

func sampleBox(src image.Image, x0, y0, x1, y1 int) color.NRGBA {
	var sr, sg, sb, sa uint64
	var n uint64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			sr += uint64(c.R)
			sg += uint64(c.G)
			sb += uint64(c.B)
			sa += uint64(c.A)
			n++
		}
	}
	if n == 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{
		R: uint8(min(sr/n, 255)),
		G: uint8(min(sg/n, 255)),
		B: uint8(min(sb/n, 255)),
		A: uint8(min(sa/n, 255)),
	}
}
