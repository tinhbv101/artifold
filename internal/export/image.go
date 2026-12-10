package export

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
)

const previewQuality = 85

// Preview turns a PNG into a JPEG whose longest side is at most maxSide, never upscaled.
func Preview(pngData []byte, maxSide int) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil, fmt.Errorf("export: preview: %w", err)
	}
	b := src.Bounds()
	// JPEG has no alpha, so flatten onto white first.
	flat := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), src, b.Min, draw.Over)
	w, h := b.Dx(), b.Dy()
	if long := max(w, h); long > maxSide {
		w, h = max(1, w*maxSide/long), max(1, h*maxSide/long)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, boxResize(flat, w, h), &jpeg.Options{Quality: previewQuality}); err != nil {
		return nil, fmt.Errorf("export: preview: %w", err)
	}
	return out.Bytes(), nil
}

// boxResize averages each destination pixel's source box; src must start at 0,0.
func boxResize(src *image.RGBA, w, h int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	if sw == w && sh == h {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*sh/h, max((y+1)*sh/h, y*sh/h+1)
		for x := range w {
			x0, x1 := x*sw/w, max((x+1)*sw/w, x*sw/w+1)
			var sum [4]int
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride+x0*4 : sy*src.Stride+x1*4]
				for i := 0; i < len(row); i += 4 {
					sum[0] += int(row[i])
					sum[1] += int(row[i+1])
					sum[2] += int(row[i+2])
					sum[3] += int(row[i+3])
				}
			}
			n := (y1 - y0) * (x1 - x0)
			o := y*dst.Stride + x*4
			for i := range 4 {
				dst.Pix[o+i] = uint8(sum[i] / n)
			}
		}
	}
	return dst
}

// trimBottom drops trailing rows that are entirely the bottom-left pixel's colour, keeping at least one row.
func trimBottom(img image.Image) image.Image {
	b := img.Bounds()
	c := img.At(b.Min.X, b.Max.Y-1)
	end := b.Max.Y
	for end-1 > b.Min.Y && uniform(img, end-1, c) {
		end--
	}
	if end == b.Max.Y {
		return img
	}
	r := image.Rect(b.Min.X, b.Min.Y, b.Max.X, end)
	if s, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok {
		return s.SubImage(r)
	}
	out := image.NewRGBA(r)
	draw.Draw(out, r, img, r.Min, draw.Src)
	return out
}

func uniform(img image.Image, y int, c color.Color) bool {
	b := img.Bounds()
	// Compare raw Pix rows when possible; img.At boxes a colour per pixel.
	var pix []byte
	switch m := img.(type) {
	case *image.RGBA:
		pix = m.Pix[m.PixOffset(b.Min.X, y):m.PixOffset(b.Max.X, y)]
	case *image.NRGBA:
		pix = m.Pix[m.PixOffset(b.Min.X, y):m.PixOffset(b.Max.X, y)]
	}
	if pix != nil {
		for i := 4; i < len(pix); i += 4 {
			if !bytes.Equal(pix[i:i+4], pix[:4]) {
				return false
			}
		}
		return img.At(b.Min.X, y) == c
	}
	r0, g0, b0, a0 := c.RGBA()
	for x := b.Min.X; x < b.Max.X; x++ {
		r, g, bl, a := img.At(x, y).RGBA()
		if r != r0 || g != g0 || bl != b0 || a != a0 {
			return false
		}
	}
	return true
}

// trimPNG re-encodes a PNG without its blank bottom rows; an untrimmed one is returned as is.
func trimPNG(data []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("export: trim: %w", err)
	}
	t := trimBottom(img)
	if t.Bounds() == img.Bounds() {
		return data, nil
	}
	var out bytes.Buffer
	if err := png.Encode(&out, t); err != nil {
		return nil, fmt.Errorf("export: trim: %w", err)
	}
	return out.Bytes(), nil
}
