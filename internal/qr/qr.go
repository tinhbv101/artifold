// Package qr draws a text as a QR code: byte mode, error correction M, versions 1 to 13.
package qr

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
)

// MaxBytes is the longest text that fits; a link of this app has at most 313 bytes.
const MaxBytes = 331

const (
	quiet      = 4
	pngModule  = 12
	maxVersion = 13
)

// ErrTooLong refuses a text of more than MaxBytes bytes.
var ErrTooLong = errors.New("text too long for a QR code")

var (
	checkBytes = [maxVersion + 1]int{0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22}
	blocks     = [maxVersion + 1]int{0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9}
)

// Code is a QR code; true is a dark module.
type Code [][]bool

type builder struct {
	dark, fixed Code
	size        int
}

// Encode returns the smallest code that holds text.
func Encode(text string) (Code, error) {
	version := 1
	for ; version <= maxVersion; version++ {
		if headerBits(version)+8*len(text) <= 8*dataBytes(version) {
			break
		}
	}
	if version > maxVersion {
		return nil, ErrTooLong
	}
	b := newBuilder(version)
	b.place(codewords(version, payload(version, text)))
	var best Code
	least := -1
	for mask := range 8 {
		c := b.masked(mask)
		if p := penalty(c); least < 0 || p < least {
			best, least = c, p
		}
	}
	return best, nil
}

func headerBits(version int) int {
	if version < 10 {
		return 4 + 8
	}
	return 4 + 16
}

func totalBytes(version int) int {
	bits := (16*version+128)*version + 64
	if version >= 2 {
		n := version/7 + 2
		bits -= (25*n-10)*n - 55
	}
	if version >= 7 {
		bits -= 36
	}
	return bits / 8
}

func dataBytes(version int) int { return totalBytes(version) - checkBytes[version]*blocks[version] }

func payload(version int, text string) []byte {
	var bits []bool
	add := func(v, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, v>>i&1 == 1)
		}
	}
	add(4, 4)
	add(len(text), headerBits(version)-4)
	for i := range len(text) {
		add(int(text[i]), 8)
	}
	room := 8 * dataBytes(version)
	add(0, min(4, room-len(bits)))
	add(0, (8-len(bits)%8)%8)
	for pad := 0xec; len(bits) < room; pad ^= 0xec ^ 0x11 {
		add(pad, 8)
	}
	out := make([]byte, len(bits)/8)
	for i, on := range bits {
		if on {
			out[i/8] |= 1 << (7 - i%8)
		}
	}
	return out
}

func codewords(version int, data []byte) []byte {
	n, check := blocks[version], checkBytes[version]
	short := len(data) / n
	longer := n - len(data)%n
	div := divisor(check)
	var parts, checks [][]byte
	for i := range n {
		size := short
		if i >= longer {
			size++
		}
		parts = append(parts, data[:size])
		checks = append(checks, remainder(data[:size], div))
		data = data[size:]
	}
	return append(interleave(parts, short+1), interleave(checks, check)...)
}

func interleave(parts [][]byte, longest int) []byte {
	var out []byte
	for i := range longest {
		for _, p := range parts {
			if i < len(p) {
				out = append(out, p[i])
			}
		}
	}
	return out
}

func times(x, y byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ z>>7*0x11d
		z ^= int(y>>i&1) * int(x)
	}
	return byte(z)
}

func divisor(degree int) []byte {
	out := make([]byte, degree)
	out[degree-1] = 1
	root := byte(1)
	for range degree {
		for j := range out {
			out[j] = times(out[j], root)
			if j+1 < degree {
				out[j] ^= out[j+1]
			}
		}
		root = times(root, 2)
	}
	return out
}

func remainder(data, div []byte) []byte {
	out := make([]byte, len(div))
	for _, d := range data {
		factor := d ^ out[0]
		out = append(out[1:], 0)
		for i, c := range div {
			out[i] ^= times(c, factor)
		}
	}
	return out
}

func grid(size int) Code {
	c := make(Code, size)
	for y := range c {
		c[y] = make([]bool, size)
	}
	return c
}

func (b *builder) set(x, y int, dark bool) { b.dark[y][x], b.fixed[y][x] = dark, true }

func newBuilder(version int) *builder {
	size := 17 + 4*version
	b := &builder{grid(size), grid(size), size}
	for i := range size {
		b.set(6, i, i%2 == 0)
		b.set(i, 6, i%2 == 0)
	}
	b.square(3, 3, 4)
	b.square(size-4, 3, 4)
	b.square(3, size-4, 4)
	at := centres(version, size)
	for i, x := range at {
		for j, y := range at {
			last := len(at) - 1
			if !(i == 0 && j == 0 || i == 0 && j == last || i == last && j == 0) {
				b.square(x, y, 2)
			}
		}
	}
	b.format(0)
	if version >= 7 {
		rem := version
		for range 12 {
			rem = rem<<1 ^ rem>>11*0x1f25
		}
		bits := version<<12 | rem
		for i := range 18 {
			on := bits>>i&1 == 1
			b.set(size-11+i%3, i/3, on)
			b.set(i/3, size-11+i%3, on)
		}
	}
	return b
}

func centres(version, size int) []int {
	if version == 1 {
		return nil
	}
	n := version/7 + 2
	step := (version*8 + n*3 + 5) / (n*4 - 4) * 2
	out := make([]int, n)
	for i := range out {
		out[n-1-i] = size - 7 - i*step
	}
	out[0] = 6
	return out
}

func (b *builder) square(cx, cy, reach int) {
	for dy := -reach; dy <= reach; dy++ {
		for dx := -reach; dx <= reach; dx++ {
			x, y := cx+dx, cy+dy
			if x < 0 || y < 0 || x >= b.size || y >= b.size {
				continue
			}
			ring := max(dx, -dx, dy, -dy)
			b.set(x, y, ring != reach && ring != 2 || reach == 2 && ring == 2)
		}
	}
}

func (b *builder) format(mask int) {
	rem := mask
	for range 10 {
		rem = rem<<1 ^ rem>>9*0x537
	}
	bits := (mask<<10 | rem) ^ 0x5412
	for i := range 15 {
		on, end := bits>>i&1 == 1, b.size-1-i
		switch {
		case i < 6:
			b.set(8, i, on)
		case i < 8:
			b.set(8, i+1, on)
		case i == 8:
			b.set(7, 8, on)
		default:
			b.set(14-i, 8, on)
		}
		if i < 8 {
			b.set(end, 8, on)
		} else {
			b.set(8, b.size-15+i, on)
		}
	}
	b.set(8, b.size-8, true)
}

func (b *builder) place(data []byte) {
	i := 0
	for right := b.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for step := range b.size {
			y := step
			if (right+1)&2 == 0 {
				y = b.size - 1 - step
			}
			for x := right; x > right-2; x-- {
				if !b.fixed[y][x] && i < 8*len(data) {
					b.dark[y][x] = data[i/8]>>(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

func (b *builder) masked(mask int) Code {
	b.format(mask)
	out := grid(b.size)
	for y := range out {
		for x := range out[y] {
			out[y][x] = b.dark[y][x] != (!b.fixed[y][x] && flips(mask, x, y))
		}
	}
	return out
}

func flips(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	}
	return ((x+y)%2+x*y%3)%2 == 0
}

func penalty(c Code) int {
	size, total, dark := len(c), 0, 0
	for y := range size {
		row, col := make([]bool, size), make([]bool, size)
		for x := range size {
			row[x], col[x] = c[y][x], c[x][y]
			if c[y][x] {
				dark++
			}
			if x > 0 && y > 0 && c[y][x] == c[y][x-1] && c[y][x] == c[y-1][x] && c[y][x] == c[y-1][x-1] {
				total += 3
			}
		}
		total += linePenalty(row) + linePenalty(col)
	}
	off := dark*20 - size*size*10
	return total + (max(off, -off)+size*size-1)/(size*size)*10 - 10
}

func linePenalty(line []bool) int {
	total, run := 0, 0
	var text strings.Builder
	for i, on := range line {
		if i > 0 && on == line[i-1] {
			run++
		} else {
			run = 1
		}
		if run == 5 {
			total += 3
		} else if run > 5 {
			total++
		}
		text.WriteByte("01"[btoi(on)])
	}
	s := text.String()
	for i := range s {
		if strings.HasPrefix(s[i:], "10111010000") || strings.HasPrefix(s[i:], "00001011101") {
			total += 40
		}
	}
	return total
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SVG draws the code black on white with its quiet zone, one unit a module.
func (c Code) SVG() []byte {
	var b bytes.Buffer
	side := len(c) + 2*quiet
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" shape-rendering="crispEdges"><path fill="#fff" d="M0 0h%dv%dH0z"/><path fill="#000" d="`,
		side, side, side*8, side*8, side, side)
	for y, row := range c {
		for x, on := range row {
			if on {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.Bytes()
}

// PNG draws the code black on white with its quiet zone, large enough to print.
func (c Code) PNG() ([]byte, error) {
	side := (len(c) + 2*quiet) * pngModule
	img := image.NewPaletted(image.Rect(0, 0, side, side), color.Palette{color.White, color.Black})
	for y := range side {
		for x := range side {
			row, col := y/pngModule-quiet, x/pngModule-quiet
			if row >= 0 && col >= 0 && row < len(c) && col < len(c) && c[row][col] {
				img.Pix[y*img.Stride+x] = 1
			}
		}
	}
	var b bytes.Buffer
	err := png.Encode(&b, img)
	return b.Bytes(), err
}
