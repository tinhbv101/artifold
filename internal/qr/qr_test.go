package qr

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image/png"
	"strings"
	"testing"
)

var sample = "https://pages.example.test/p/" + strings.Repeat("aZ3-_x9Qk", 40)

func drawn(t *testing.T, text string) (Code, string) {
	t.Helper()
	c, err := Encode(text)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, row := range c {
		for _, on := range row {
			b.WriteByte(".#"[btoi(on)])
		}
		b.WriteByte('\n')
	}
	return c, b.String()
}

func TestEncodeMatchesCodesReadByOtherDecoders(t *testing.T) {
	const first = `
#######.#..#..#######
#.....#..#.#..#.....#
#.###.#..####.#.###.#
#.###.#.##.##.#.###.#
#.###.#.#.#.#.#.###.#
#.....#.#.#.#.#.....#
#######.#.#.#.#######
........##.##........
#...#.###..#.#####..#
#..###..##......###..
..######...#.#####.#.
##.##..##.#.##.......
.##########.#..###.#.
........#.##.##.####.
#######.#.#....###.#.
#.....#......#.#....#
#.###.#.##.###..##...
#.###.#..#...####.###
#.###.#...#..#.###...
#.....#..#..##.......
#######.#.####...#..#
`
	if _, got := drawn(t, sample[:14]); got != first[1:] {
		t.Errorf("%q =\n%s", sample[:14], got)
	}
	for n, want := range map[int]string{
		1:   "1a3b589e154b388d",
		14:  "2b92e4d94acc6d9a",
		26:  "fd8ecff909d042ec",
		42:  "4802a7394954495b",
		62:  "f816911dcb2ce44e",
		84:  "aa472f8a3aef4d4c",
		106: "6cb05d5b8464d029",
		107: "bff00ed8dabeb570",
		122: "552c429590eb9cdf",
		152: "dc97f030713e3cd3",
		180: "58d0c31b14c80c6c",
		181: "f4e59e539107ae39",
		213: "889fbc8e67b5319b",
		251: "86d9ccd843b0f694",
		287: "95b4a227c6fc77cc",
		313: "a5422dd301f03e5c",
		331: "0b17d0e8dbbef943",
	} {
		c, text := drawn(t, sample[:n])
		if sum := sha256.Sum256([]byte(text)); fmt.Sprintf("%x", sum[:8]) != want {
			t.Errorf("%d bytes: a different code of %d modules", n, len(c))
		}
	}
}

func TestEncodeLimit(t *testing.T) {
	if _, err := Encode(sample[:MaxBytes]); err != nil {
		t.Errorf("%d bytes = %v", MaxBytes, err)
	}
	if _, err := Encode(sample[:MaxBytes+1]); !errors.Is(err, ErrTooLong) {
		t.Errorf("%d bytes = %v", MaxBytes+1, err)
	}
}

func TestPicturesKeepTheQuietZone(t *testing.T) {
	c, _ := drawn(t, sample[:72])
	b, err := c.PNG()
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	side := (len(c) + 2*quiet) * pngModule
	if img.Bounds().Dx() != side || img.Bounds().Dy() != side {
		t.Fatalf("PNG is %v, want %d", img.Bounds(), side)
	}
	dark := func(x, y int) bool { r, _, _, _ := img.At(x, y).RGBA(); return r == 0 }
	edge := quiet * pngModule
	for i := range side {
		if dark(i, edge-1) || dark(edge-1, i) || dark(i, side-edge) || dark(side-edge, i) {
			t.Fatalf("dark in the quiet zone at %d", i)
		}
	}
	if !dark(edge, edge) {
		t.Error("the corner of the first finder is light")
	}
	svg := string(c.SVG())
	if !strings.Contains(svg, fmt.Sprintf(`viewBox="0 0 %d %[1]d"`, len(c)+2*quiet)) || !strings.Contains(svg, `fill="#fff"`) || !strings.Contains(svg, "M4 4h1v1h-1z") || strings.Contains(svg, "M3 ") {
		t.Errorf("SVG = %.200s", svg)
	}
}
