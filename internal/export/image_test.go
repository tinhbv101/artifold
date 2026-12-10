package export

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// rows draws content rows of dark pixels over blank white rows below them.
func rows(w, content, blank int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, content+blank))
	for y := range content + blank {
		for x := range w {
			c := color.RGBA{255, 255, 255, 255}
			if y < content {
				c = color.RGBA{uint8(x), 40, uint8(y), 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func decodePNG(t *testing.T, b []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestPreviewDownscales(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3840, 2160))
	for i := range src.Pix {
		src.Pix[i] = 200
		if i%4 == 3 {
			src.Pix[i] = 255
		}
	}
	out, err := Preview(encodePNG(t, src), 1568)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("not a JPEG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 1568 || b.Dy() != 882 {
		t.Errorf("size %v, want 1568x882", b)
	}
	if r, _, _, _ := img.At(700, 400).RGBA(); r>>8 < 190 || r>>8 > 210 {
		t.Errorf("colour drifted: %d", r>>8)
	}
}

func TestPreviewNoUpscale(t *testing.T) {
	out, err := Preview(encodePNG(t, rows(300, 100, 100)), 1568)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 300 || b.Dy() != 200 {
		t.Errorf("size %v, want 300x200", b)
	}
}

func TestPreviewBadInput(t *testing.T) {
	if _, err := Preview([]byte("not a png"), 1568); err == nil {
		t.Error("no error for garbage")
	}
}

func TestTrimBottom(t *testing.T) {
	if b := trimBottom(rows(50, 100, 500)).Bounds(); b.Dx() != 50 || b.Dy() != 100 {
		t.Errorf("trimmed to %v, want 50x100", b)
	}
	// A uniform image keeps one row.
	if b := trimBottom(rows(50, 0, 30)).Bounds(); b.Dy() != 1 {
		t.Errorf("blank image trimmed to %v, want 1 row", b)
	}
	// Nothing to trim when the last row differs from the one above.
	if b := trimBottom(rows(50, 20, 0)).Bounds(); b.Dy() != 20 {
		t.Errorf("full image trimmed to %v", b)
	}
}

// trimBottom gives the same result through the Pix fast paths and the generic path.
func TestTrimBottomImageTypes(t *testing.T) {
	src := rows(30, 7, 40)
	nrgba := image.NewNRGBA(src.Bounds())
	gray := image.NewGray(src.Bounds())
	for y := range src.Bounds().Dy() {
		for x := range 30 {
			nrgba.Set(x, y, src.At(x, y))
			gray.Set(x, y, src.At(x, y))
		}
	}
	for name, img := range map[string]image.Image{"rgba": src, "nrgba": nrgba, "gray": gray} {
		if b := trimBottom(img).Bounds(); b.Dy() != 7 {
			t.Errorf("%s: trimmed to %v, want 7 rows", name, b)
		}
	}
}
