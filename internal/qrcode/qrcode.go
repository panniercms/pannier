// Package qrcode draws QR codes (ISO/IEC 18004) for short text, such as the
// otpauth:// URI an authenticator app scans when someone sets up TOTP (ADR
// 0038, phase 2b).
//
// It is deliberately small: byte mode only, error correction level M,
// versions 1 to 20 (up to 666 bytes, far more than an otpauth URI needs).
// It only encodes; nothing here reads input from outside the server.
package qrcode

import (
	"errors"
	"strconv"
	"strings"
)

// ErrTooLong is returned for text that does not fit in version 20.
var ErrTooLong = errors.New("qrcode: the text is too long for a version 20 QR code")

// Code is a QR code: Size modules a side, without the quiet zone.
type Code struct {
	Size    int
	modules []bool
}

// Dark reports whether the module in column x, row y is dark.
func (c *Code) Dark(x, y int) bool { return c.modules[y*c.Size+x] }

// QuietZone is the light margin a scanner needs around a code, in modules.
const QuietZone = 4

// SVGPath is the code's dark modules as SVG path data, in a square of
// Size+2*QuietZone units with the quiet zone included, one rectangle per run
// of dark modules in a row.
func (c *Code) SVGPath() string {
	var b strings.Builder
	for y := range c.Size {
		for x := 0; x < c.Size; {
			if !c.Dark(x, y) {
				x++
				continue
			}
			run := 1
			for x+run < c.Size && c.Dark(x+run, y) {
				run++
			}
			n := strconv.Itoa(run)
			b.WriteString("M" + strconv.Itoa(x+QuietZone) + " " + strconv.Itoa(y+QuietZone) + "h" + n + "v1h-" + n + "z")
			x += run
		}
	}
	return b.String()
}

// Encode makes the QR code of text, choosing the smallest version that
// holds it and the mask with the lowest penalty, as the standard says.
func Encode(text string) (*Code, error) {
	return encode([]byte(text), -1)
}

// blocks is a version's error correction at level M: the error correction
// codewords per block, and two groups of blocks with their data codewords.
type blocks struct{ ec, n1, d1, n2, d2 int }

// levelM is ISO/IEC 18004's table 9 for level M, versions 1 to 20.
var levelM = [...]blocks{
	{},
	{10, 1, 16, 0, 0}, {16, 1, 28, 0, 0}, {26, 1, 44, 0, 0}, {18, 2, 32, 0, 0}, {24, 2, 43, 0, 0},
	{16, 4, 27, 0, 0}, {18, 4, 31, 0, 0}, {22, 2, 38, 2, 39}, {22, 3, 36, 2, 37}, {26, 4, 43, 1, 44},
	{30, 1, 50, 4, 51}, {22, 6, 36, 2, 37}, {22, 8, 37, 1, 38}, {24, 4, 40, 5, 41}, {24, 5, 41, 5, 42},
	{28, 7, 45, 3, 46}, {28, 10, 46, 1, 47}, {26, 9, 43, 4, 44}, {26, 3, 44, 11, 45}, {26, 3, 41, 13, 42},
}

// alignment are the centres of the alignment patterns, versions 2 to 20.
var alignment = [...][]int{
	nil, nil,
	{6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34},
	{6, 22, 38}, {6, 24, 42}, {6, 26, 46}, {6, 28, 50}, {6, 30, 54}, {6, 32, 58}, {6, 34, 62},
	{6, 26, 46, 66}, {6, 26, 48, 70}, {6, 26, 50, 74}, {6, 30, 54, 78}, {6, 30, 56, 82}, {6, 30, 58, 86}, {6, 34, 62, 90},
}

func (b blocks) data() int { return b.n1*b.d1 + b.n2*b.d2 }

// encode encodes data at the smallest version; mask is 0 to 7, or -1 to
// choose the best.
func encode(data []byte, mask int) (*Code, error) {
	for v := 1; v < len(levelM); v++ {
		count := 8
		if v >= 10 {
			count = 16
		}
		if 4+count+8*len(data) <= levelM[v].data()*8 {
			return build(v, data, count, mask), nil
		}
	}
	return nil, ErrTooLong
}

// bits is a growing bit string.
type bits struct {
	b []byte
	n int
}

func (s *bits) add(value uint, n int) {
	for i := n - 1; i >= 0; i-- {
		if s.n%8 == 0 {
			s.b = append(s.b, 0)
		}
		if value>>uint(i)&1 == 1 {
			s.b[s.n/8] |= 0x80 >> uint(s.n%8)
		}
		s.n++
	}
}

func build(v int, data []byte, count, mask int) *Code {
	bl := levelM[v]
	capacity := bl.data() * 8
	var s bits
	s.add(0b0100, 4) // byte mode
	s.add(uint(len(data)), count)
	for _, c := range data {
		s.add(uint(c), 8)
	}
	s.add(0, min(4, capacity-s.n)) // terminator
	s.add(0, (8-s.n%8)%8)
	for pad := uint(0xEC); s.n < capacity; pad ^= 0xEC ^ 0x11 {
		s.add(pad, 8)
	}
	q := newGrid(v)
	q.drawFunctionPatterns()
	q.drawCodewords(interleave(bl, s.b))
	if mask < 0 {
		best := -1
		for m := range 8 {
			q.applyMask(m)
			q.drawFormat(m)
			if p := q.penalty(); best < 0 || p < best {
				best, mask = p, m
			}
			q.applyMask(m) // undo
		}
	}
	q.applyMask(mask)
	q.drawFormat(mask)
	return &Code{Size: q.size, modules: q.dark}
}

// interleave splits data into blocks, adds each block's error correction
// and interleaves them, as the standard orders codewords.
func interleave(bl blocks, data []byte) []byte {
	divisor := rsDivisor(bl.ec)
	var dataBlocks, ecBlocks [][]byte
	for i := 0; i < bl.n1+bl.n2; i++ {
		n := bl.d1
		if i >= bl.n1 {
			n = bl.d2
		}
		dataBlocks = append(dataBlocks, data[:n])
		ecBlocks = append(ecBlocks, rsRemainder(data[:n], divisor))
		data = data[n:]
	}
	var out []byte
	for i := 0; i < max(bl.d1, bl.d2); i++ {
		for _, b := range dataBlocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := range bl.ec {
		for _, b := range ecBlocks {
			out = append(out, b[i])
		}
	}
	return out
}

// --- Reed-Solomon over GF(256), polynomial 0x11D ------------------------------

func gfMul(x, y byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = (z << 1) ^ ((z >> 7) * 0x11D)
		z ^= int((y>>uint(i))&1) * int(x)
	}
	return byte(z)
}

// rsDivisor is the generator polynomial of the given degree, without its
// leading 1, highest power first.
func rsDivisor(degree int) []byte {
	result := make([]byte, degree)
	result[degree-1] = 1
	root := byte(1)
	for range degree {
		for j := range result {
			result[j] = gfMul(result[j], root)
			if j+1 < len(result) {
				result[j] ^= result[j+1]
			}
		}
		root = gfMul(root, 0x02)
	}
	return result
}

func rsRemainder(data, divisor []byte) []byte {
	result := make([]byte, len(divisor))
	for _, b := range data {
		factor := b ^ result[0]
		copy(result, result[1:])
		result[len(result)-1] = 0
		for i := range result {
			result[i] ^= gfMul(divisor[i], factor)
		}
	}
	return result
}

// --- The grid ----------------------------------------------------------------

type grid struct {
	v, size  int
	dark     []bool
	function []bool
}

func newGrid(v int) *grid {
	size := 4*v + 17
	return &grid{v: v, size: size, dark: make([]bool, size*size), function: make([]bool, size*size)}
}

func (q *grid) set(x, y int, dark bool) {
	q.dark[y*q.size+x] = dark
	q.function[y*q.size+x] = true
}

func (q *grid) drawFunctionPatterns() {
	for i := range q.size {
		q.set(6, i, i%2 == 0)
		q.set(i, 6, i%2 == 0)
	}
	for _, c := range [][2]int{{3, 3}, {q.size - 4, 3}, {3, q.size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				x, y := c[0]+dx, c[1]+dy
				if x >= 0 && x < q.size && y >= 0 && y < q.size {
					d := max(abs(dx), abs(dy))
					q.set(x, y, d != 2 && d != 4)
				}
			}
		}
	}
	pos := alignment[q.v]
	for i := range pos {
		for j := range pos {
			last := len(pos) - 1
			if (i == 0 && j == 0) || (i == 0 && j == last) || (i == last && j == 0) {
				continue // under a finder pattern
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					q.set(pos[i]+dx, pos[j]+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	q.drawFormat(0) // reserves the format areas; drawn again with the mask
	if q.v >= 7 {
		rem := q.v
		for range 12 {
			rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
		}
		info := q.v<<12 | rem
		for i := range 18 {
			bit := info>>uint(i)&1 == 1
			a, b := q.size-11+i%3, i/3
			q.set(a, b, bit)
			q.set(b, a, bit)
		}
	}
}

// drawFormat draws the format information: level M (00) and the mask,
// with its BCH code, twice.
func (q *grid) drawFormat(mask int) {
	data := 0b00<<3 | mask
	rem := data
	for range 10 {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	f := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return f>>uint(i)&1 == 1 }
	for i := 0; i <= 5; i++ {
		q.set(8, i, bit(i))
	}
	q.set(8, 7, bit(6))
	q.set(8, 8, bit(7))
	q.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		q.set(14-i, 8, bit(i))
	}
	for i := range 8 {
		q.set(q.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		q.set(8, q.size-15+i, bit(i))
	}
	q.set(8, q.size-8, true) // the dark module
}

// drawCodewords places the codewords in the standard zigzag, two columns
// at a time from the right, skipping the vertical timing pattern.
func (q *grid) drawCodewords(data []byte) {
	i := 0
	for right := q.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := range q.size {
			for j := range 2 {
				x := right - j
				y := vert
				if (right+1)&2 == 0 {
					y = q.size - 1 - vert
				}
				if !q.function[y*q.size+x] && i < len(data)*8 {
					q.dark[y*q.size+x] = data[i>>3]>>uint(7-i&7)&1 == 1
					i++
				}
			}
		}
	}
}

// applyMask flips the data modules the mask selects; applying it twice
// undoes it.
func (q *grid) applyMask(mask int) {
	for y := range q.size {
		for x := range q.size {
			var flip bool
			switch mask {
			case 0:
				flip = (x+y)%2 == 0
			case 1:
				flip = y%2 == 0
			case 2:
				flip = x%3 == 0
			case 3:
				flip = (x+y)%3 == 0
			case 4:
				flip = (x/3+y/2)%2 == 0
			case 5:
				flip = x*y%2+x*y%3 == 0
			case 6:
				flip = (x*y%2+x*y%3)%2 == 0
			case 7:
				flip = ((x+y)%2+x*y%3)%2 == 0
			}
			if flip && !q.function[y*q.size+x] {
				q.dark[y*q.size+x] = !q.dark[y*q.size+x]
			}
		}
	}
}

// penalty scores the grid by the standard's four rules: runs of one
// colour, 2×2 blocks, patterns that look like finders, and the balance of
// dark and light.
func (q *grid) penalty() int {
	at := func(x, y int, transpose bool) bool {
		if transpose {
			x, y = y, x
		}
		return q.dark[y*q.size+x]
	}
	score := 0
	for _, t := range []bool{false, true} {
		for y := range q.size {
			run := 1
			for x := 1; x <= q.size; x++ {
				if x < q.size && at(x, y, t) == at(x-1, y, t) {
					run++
					continue
				}
				if run >= 5 {
					score += 3 + run - 5
				}
				run = 1
			}
			// 1:1:3:1:1 dark-light pattern with four light modules on a side.
			for x := 0; x+10 < q.size; x++ {
				var w [11]bool
				for k := range 11 {
					w[k] = at(x+k, y, t)
				}
				core := w[0] && !w[1] && w[2] && w[3] && w[4] && !w[5] && w[6]
				coreB := w[4] && !w[5] && w[6] && w[7] && w[8] && !w[9] && w[10]
				if core && !w[7] && !w[8] && !w[9] && !w[10] {
					score += 40
				}
				if coreB && !w[0] && !w[1] && !w[2] && !w[3] {
					score += 40
				}
			}
		}
	}
	dark := 0
	for y := range q.size {
		for x := range q.size {
			if q.dark[y*q.size+x] {
				dark++
			}
			if x+1 < q.size && y+1 < q.size {
				c := q.dark[y*q.size+x]
				if c == q.dark[y*q.size+x+1] && c == q.dark[(y+1)*q.size+x] && c == q.dark[(y+1)*q.size+x+1] {
					score += 3
				}
			}
		}
	}
	total := q.size * q.size
	k := (abs(dark*20-total*10)+total-1)/total - 1
	score += max(k, 0) * 10
	return score
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
