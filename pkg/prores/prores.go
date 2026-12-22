// Package prores decodes Apple ProRes 422 and 4444 video frames in software
// (SMPTE RDD 36). It runs on every target; drivers/apple/prores checks the
// M1 Pro's hardware codec against it. Progressive frames only; an alpha
// plane is skipped.
package prores

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
)

// Header is what a frame says about itself.
type Header struct {
	Size          int // bytes, the whole frame
	Width, Height int
	Is444         bool // else 4:2:2
	Interlaced    bool
	Alpha         bool
	Primaries     uint8 // ISO/IEC 23091-2 colour codes
	Transfer      uint8
	Matrix        uint8
	Luma, Chroma  [64]uint8 // quantisation weights, raster order
	end           int       // where the first picture starts
}

// Image is a decoded frame: 10-bit samples, no padding. The chroma planes
// are ChromaWidth wide and as tall as the luma plane.
type Image struct {
	Header
	ChromaWidth int
	Y, Cb, Cr   []uint16
}

// maxPixels bounds what a header can make Decode allocate (16K x 16K).
const maxPixels = 1 << 28

// ParseHeader reads a frame's header.
func ParseHeader(b []byte) (Header, error) {
	var h Header
	if len(b) < 28 || string(b[4:8]) != "icpf" {
		return h, errors.New("prores: not a ProRes frame")
	}
	h.Size = int(binary.BigEndian.Uint32(b))
	if h.Size < 28 || h.Size > len(b) {
		return h, fmt.Errorf("prores: the frame says %d bytes, there are %d", h.Size, len(b))
	}
	f := b[8:h.Size]
	n := int(binary.BigEndian.Uint16(f))
	if n < 20 || n > len(f) {
		return h, fmt.Errorf("prores: frame header of %d bytes", n)
	}
	if v := binary.BigEndian.Uint16(f[2:]); v > 1 {
		return h, fmt.Errorf("prores: bitstream version %d", v)
	}
	h.Width, h.Height = int(binary.BigEndian.Uint16(f[8:])), int(binary.BigEndian.Uint16(f[10:]))
	switch f[12] >> 6 {
	case 2:
	case 3:
		h.Is444 = true
	default:
		return h, fmt.Errorf("prores: chroma format %d", f[12]>>6)
	}
	h.Interlaced = f[12]>>2&3 != 0
	h.Primaries, h.Transfer, h.Matrix = f[14], f[15], f[16]
	h.Alpha = f[17]&0xf != 0
	if h.Width == 0 || h.Height == 0 || h.Width*h.Height > maxPixels {
		return h, fmt.Errorf("prores: %dx%d frame", h.Width, h.Height)
	}
	for i := range h.Luma {
		h.Luma[i] = 4
	}
	m := f[20:n]
	if f[19]&2 != 0 {
		if len(m) < 64 {
			return h, errors.New("prores: the luma matrix is cut short")
		}
		m = m[copy(h.Luma[:], m):]
	}
	h.Chroma = h.Luma
	if f[19]&1 != 0 {
		if len(m) < 64 {
			return h, errors.New("prores: the chroma matrix is cut short")
		}
		copy(h.Chroma[:], m)
	}
	h.end = 8 + n
	return h, nil
}

// Decode decodes one progressive frame.
func Decode(b []byte) (*Image, error) {
	h, err := ParseHeader(b)
	if err != nil {
		return nil, err
	}
	if h.Interlaced {
		return nil, errors.New("prores: interlaced frames aren't supported")
	}
	p := b[h.end:h.Size]
	if len(p) < 8 {
		return nil, errors.New("prores: no picture")
	}
	hdr, size, log2 := int(p[0]>>3), int(binary.BigEndian.Uint32(p[1:])), int(p[7]>>4)
	if hdr < 8 || size > len(p) || hdr > size || log2 > 3 {
		return nil, fmt.Errorf("prores: picture header %x", p[:8])
	}
	p = p[:size]
	mbw, mbh := (h.Width+15)/16, (h.Height+15)/16
	slices := SliceCount(h.Width, h.Height, log2)
	pos := hdr + 2*slices
	if pos > size {
		return nil, errors.New("prores: the slice table is cut short")
	}
	im := &Image{Header: h, ChromaWidth: (h.Width + 1) / 2}
	if h.Is444 {
		im.ChromaWidth = h.Width
	}
	im.Y = make([]uint16, h.Width*h.Height)
	im.Cb = make([]uint16, im.ChromaWidth*h.Height)
	im.Cr = make([]uint16, im.ChromaWidth*h.Height)
	i := 0
	for y := 0; y < mbh; y++ {
		for x := 0; x < mbw; {
			n := 1 << log2
			for x+n > mbw {
				n >>= 1
			}
			l := int(binary.BigEndian.Uint16(p[hdr+2*i:]))
			if l > size-pos {
				return nil, fmt.Errorf("prores: slice %d is cut short", i)
			}
			if err := im.slice(p[pos:pos+l], x, y, n); err != nil {
				return nil, fmt.Errorf("prores: slice %d: %w", i, err)
			}
			pos += l
			x += n
			i++
		}
	}
	return im, nil
}

// SliceCount is how many slices a picture has: whole slices of 1<<log2
// macroblocks along each row, then the rest of the row in powers of two.
func SliceCount(w, h, log2 int) int {
	mbw := (w + 15) / 16
	return (mbw>>log2 + bits.OnesCount(uint(mbw&(1<<log2-1)))) * ((h + 15) / 16)
}

// slice decodes one slice of n macroblocks at macroblock (mx, my).
func (im *Image) slice(b []byte, mx, my, n int) error {
	if len(b) < 6 {
		return errors.New("no header")
	}
	hdr, q := int(b[0]>>3), int(b[1])
	ys, cbs := int(binary.BigEndian.Uint16(b[2:])), int(binary.BigEndian.Uint16(b[4:]))
	if hdr < 6 || hdr > len(b) || ys+cbs > len(b)-hdr {
		return fmt.Errorf("sizes %d+%d+%d in %d bytes", hdr, ys, cbs, len(b))
	}
	crs := len(b) - hdr - ys - cbs
	if hdr >= 8 { // with alpha, whose data follows Cr
		if v := int(binary.BigEndian.Uint16(b[6:])); v <= crs {
			crs = v
		} else {
			return fmt.Errorf("a Cr size of %d, %d bytes left", v, crs)
		}
	}
	q = min(max(q, 1), 224)
	if q > 128 {
		q = (q - 96) << 2
	}
	b = b[hdr:]
	if err := plane(im.Y, im.Width, b[:ys], &im.Luma, q, mx*16, my*16, n, 4, false); err != nil {
		return fmt.Errorf("luma: %w", err)
	}
	x, per := mx*8, 2
	if im.Is444 {
		x, per = mx*16, 4
	}
	if err := plane(im.Cb, im.ChromaWidth, b[ys:ys+cbs], &im.Chroma, q, x, my*16, n, per, true); err != nil {
		return fmt.Errorf("cb: %w", err)
	}
	if err := plane(im.Cr, im.ChromaWidth, b[ys+cbs:ys+cbs+crs], &im.Chroma, q, x, my*16, n, per, true); err != nil {
		return fmt.Errorf("cr: %w", err)
	}
	return nil
}

// scan is the progressive coefficient order.
var scan = [64]uint8{
	0, 1, 8, 9, 2, 3, 10, 11, 16, 17, 24, 25, 18, 19, 26, 27,
	4, 5, 12, 20, 13, 6, 7, 14, 21, 28, 29, 22, 15, 23, 30, 31,
	32, 33, 40, 48, 41, 34, 35, 42, 49, 56, 57, 50, 43, 36, 37, 44,
	51, 58, 59, 52, 45, 38, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// plane decodes one component of a slice into dst (w wide), with per
// blocks in each of n macroblocks, the first at (x, y). A luma macroblock's
// blocks go along the rows, a chroma one's down the columns.
func plane(dst []uint16, w int, b []byte, weights *[64]uint8, q, x, y, n, per int, columns bool) error {
	var store [32][64]int32
	blocks := store[:n*per]
	if err := coefficients(b, blocks); err != nil {
		return err
	}
	for i := range blocks {
		mb, k := i/per, i%per
		bx, by := k&1, k>>1
		if columns {
			bx, by = k>>1, k&1
		}
		var f [64]float64
		for j, c := range blocks[i] {
			if c != 0 {
				f[j] = float64(c * int32(weights[j]) * int32(q))
			}
		}
		idct(&f)
		x0, y0 := x+mb*per/2*8+bx*8, y+by*8
		for r := 0; r < 8 && (y0+r)*w < len(dst); r++ {
			row := dst[(y0+r)*w : (y0+r+1)*w]
			for c := 0; c < 8 && x0+c < w; c++ {
				row[x0+c] = uint16(min(max(math.RoundToEven(f[8*r+c]/4+512), 0), 1023))
			}
		}
	}
	return nil
}

// cosines is the orthonormal DCT basis: [frequency][sample].
var cosines = func() (t [8][8]float64) {
	for u := range t {
		a := 0.5
		if u == 0 {
			a = math.Sqrt(0.125)
		}
		for x := range t[u] {
			t[u][x] = a * math.Cos(float64(2*x+1)*float64(u)*math.Pi/16)
		}
	}
	return t
}()

func idct(f *[64]float64) {
	var t [64]float64
	for v := 0; v < 8; v++ {
		for u := 0; u < 8; u++ {
			if c := f[8*v+u]; c != 0 {
				for x := 0; x < 8; x++ {
					t[8*v+x] += c * cosines[u][x]
				}
			}
		}
	}
	*f = [64]float64{}
	for v := 0; v < 8; v++ {
		for y := 0; y < 8; y++ {
			k := cosines[v][y]
			for x := 0; x < 8; x++ {
				f[8*y+x] += t[8*v+x] * k
			}
		}
	}
}

// reader reads bits, most significant first; past the end they are zero.
type reader struct {
	b   []byte
	pos int
}

func (r *reader) left() int { return 8*len(r.b) - r.pos }

func (r *reader) peek32() uint32 {
	var v uint64
	for i := 0; i < 5; i++ {
		v <<= 8
		if k := r.pos>>3 + i; k < len(r.b) {
			v |= uint64(r.b[k])
		}
	}
	return uint32(v >> (8 - r.pos&7))
}

func (r *reader) take(n int) uint32 {
	v := r.peek32()
	r.pos += n
	return uint32(uint64(v) >> (32 - n))
}

var errCode = errors.New("a code word is too long")

// code reads one value in codebook cb: a Golomb-Rice code (order cb>>5) for
// short prefixes, an exponential-Golomb one (order cb>>2&7) past cb&3 zeros.
func (r *reader) code(cb uint8) (int32, error) {
	rice, exp, sw := int(cb>>5), int(cb>>2&7), int(cb&3)
	z := bits.LeadingZeros32(r.peek32())
	if z <= sw {
		r.take(z + 1)
		return int32(z<<rice) + int32(r.take(rice)), nil
	}
	n := exp - sw + 2*z
	if z == 32 || n > 31 {
		return 0, errCode
	}
	return int32(r.take(n)) - 1<<exp + int32((sw+1)<<rice), nil
}

var (
	dcBook    = [7]uint8{0x04, 0x28, 0x28, 0x4d, 0x4d, 0x70, 0x70}
	runBook   = [16]uint8{0x06, 0x06, 0x05, 0x05, 0x04, 0x29, 0x29, 0x29, 0x29, 0x28, 0x28, 0x28, 0x28, 0x28, 0x28, 0x4c}
	levelBook = [10]uint8{0x04, 0x0a, 0x05, 0x06, 0x04, 0x28, 0x28, 0x28, 0x28, 0x4c}
)

const firstDCBook = 0xb8

// coefficients reads a component's quantised coefficients: every block's DC
// as a difference, then runs and levels that go through all blocks at one
// frequency before the next.
func coefficients(b []byte, blocks [][64]int32) error {
	r := &reader{b: b}
	c, err := r.code(firstDCBook)
	if err != nil {
		return err
	}
	dc := c>>1 ^ -(c & 1)
	blocks[0][0] = dc
	c = 5
	var sign int32
	for i := 1; i < len(blocks); i++ {
		if c, err = r.code(dcBook[min(c, 6)]); err != nil {
			return err
		}
		if c != 0 {
			sign ^= -(c & 1)
		} else {
			sign = 0
		}
		dc += ((c+1)>>1 ^ sign) - sign
		blocks[i][0] = dc
	}
	n := len(blocks)
	pos, run, level := n-1, int32(4), int32(2)
	for {
		if l := r.left(); l <= 0 || l < 32 && r.peek32() == 0 {
			return nil // only padding is left
		}
		if run, err = r.code(runBook[min(run, 15)]); err != nil {
			return err
		}
		if pos += int(run) + 1; pos >= 64*n || pos < 0 {
			return errors.New("a run goes past the last coefficient")
		}
		if level, err = r.code(levelBook[min(level, 9)]); err != nil {
			return err
		}
		level++
		v := level
		if r.take(1) != 0 {
			v = -v
		}
		blocks[pos%n][scan[pos/n]] = v
	}
}
