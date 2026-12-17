package scaler

import (
	"errors"
	"fmt"
	"math"
)

// Registers.
const (
	HW_VERSION   = 0x0000
	RESET        = 0x0004
	IS_RUNNING   = 0x000c
	IRQ_ENABLE   = 0x0018
	IRQ_STATUS   = 0x001c // write 1 to clear
	START        = 0x0080
	ALPHA        = 0x008c
	PRE_START    = 0x0098
	DEBUG_STATUS = 0x009c
	TRANSFORM_ID = 0x0110

	IRQ_DONE   = 1 << 0
	IRQ_ERRORS = 1<<1 | 1<<3 | 1<<4 | 1<<9 | 1<<12 // debug, read, write, decompress, AXI

	CSC_CTRL  = 0x3800
	CSC_MODE  = 0x3804
	CSC_PRE   = 0x3808 // + 4 per channel
	CSC_COEF  = 0x3814 // + 4 per coefficient, rows first
	CSC_POST  = 0x3838
	cscOff    = 0x000e0000
	cscOn     = 0x000e0003
	offsetMax = 1<<26 - 1

	strideAlign = 128
	minSide     = 16
	maxSide     = 16384
)

// Format is how a picture's samples lie in memory.
type Format int

const (
	BGRA Format = iota // bytes B, G, R, A
	NV12               // 8 bits: luma, then Cb and Cr interleaved, halved both ways
	P010               // the same in 16-bit words, 10 bits at the top
)

type format struct {
	layout, code, sampling, swizzle uint32
	planes                          int
	bpp                             [2]int // bytes per sample position of each plane
	yuv, wide                       bool
}

var formats = [...]format{
	BGRA: {layout: 0x1, code: 0x1e, swizzle: 0x03020100, planes: 1, bpp: [2]int{4}},
	NV12: {layout: 0xc, code: 0x1, sampling: 0x6, swizzle: 0x03000102, planes: 2, bpp: [2]int{1, 2}, yuv: true},
	P010: {layout: 0xc, code: 0x2, sampling: 0x12, swizzle: 0x03000102, planes: 2, bpp: [2]int{2, 4}, yuv: true, wide: true},
}

// Color is how a YCbCr picture means its numbers.
type Color struct {
	Matrix uint8 // ITU-T H.273: 1 BT.709, 5 or 6 BT.601, 9 BT.2020
	Full   bool  // black is 0, not 16
}

// Picture is a picture in ordinary memory.
type Picture struct {
	Format        Format
	Width, Height int
	Color         Color // of NV12 and P010
	Planes        [2][]byte
	Stride        [2]int // bytes
}

// surface is a picture in the engine's memory.
type surface struct {
	f      format
	w, h   int
	stride int
	rows   [2]int
	width  [2]int // bytes of each row that are the picture's
	at     [2]int // each plane's place in the buffer
	size   int
	bus    uint64
}

func newSurface(f Format, w, h int) (surface, error) {
	if f < 0 || int(f) >= len(formats) {
		return surface{}, fmt.Errorf("scaler: format %d", f)
	}
	if w < minSide || h < minSide || w > maxSide || h > maxSide || w%2 != 0 || h%2 != 0 {
		return surface{}, fmt.Errorf("scaler: %dx%d: the engine takes even sizes, %d to %d a side", w, h, minSide, maxSide)
	}
	s := surface{f: formats[f], w: w, h: h}
	s.stride = (w*s.f.bpp[0] + strideAlign - 1) &^ (strideAlign - 1)
	s.rows[0], s.width[0] = h, w*s.f.bpp[0]
	s.size = s.stride * h
	if s.f.planes == 2 {
		s.at[1], s.rows[1], s.width[1] = s.size, h/2, w/2*s.f.bpp[1]
		s.size += s.stride * h / 2
	}
	return s, nil
}

// copyPicture copies between p and the surface's memory.
func (s *surface) copyPicture(mem []byte, p *Picture, load bool) error {
	for i := 0; i < s.f.planes; i++ {
		if p.Stride[i] < s.width[i] || len(p.Planes[i]) < p.Stride[i]*(s.rows[i]-1)+s.width[i] {
			return fmt.Errorf("scaler: plane %d is too short", i)
		}
	}
	for i := 0; i < s.f.planes; i++ {
		for y := 0; y < s.rows[i]; y++ {
			a, b := mem[s.at[i]+y*s.stride:][:s.width[i]], p.Planes[i][y*p.Stride[i]:][:s.width[i]]
			if load {
				a, b = b, a
			}
			copy(a, b)
		}
	}
	return nil
}

// csc is a colour conversion: offsets before, a matrix with 12 bits of
// fraction, offsets after. Offsets have 24 bits of fraction.
type csc struct {
	coef      [3][3]int32
	pre, post [3]int32
}

// The engine counts in 16 bits inside: black at 16 of 255, and the middle of
// the chroma (512 of 1023).
const (
	lumaBlack = 0x1010 << 8
	chromaMid = 0x8020 << 8
)

// newCSC converts c to full-range RGB, or back.
func newCSC(c Color, toRGB bool) (m csc, err error) {
	var kr, kb float64
	switch c.Matrix {
	case 1:
		kr, kb = 0.2126, 0.0722
	case 5, 6:
		kr, kb = 0.299, 0.114
	case 9:
		kr, kb = 0.2627, 0.0593
	default:
		return m, fmt.Errorf("scaler: colour matrix %d", c.Matrix)
	}
	kg := 1 - kr - kb
	ys, cs, black := 219.0/255, 224.0/255, int32(lumaBlack)
	if c.Full {
		ys, cs, black = 1, 1, 0
	}
	q := func(v float64) int32 { return int32(math.Round(v * 4096)) } // halves away from zero
	if toRGB {
		for i := range m.coef {
			m.coef[i][0] = q(1 / ys)
		}
		m.coef[0][2] = q(2 * (1 - kr) / cs)
		m.coef[1][1] = q(-2 * kb * (1 - kb) / kg / cs)
		m.coef[1][2] = q(-2 * kr * (1 - kr) / kg / cs)
		m.coef[2][1] = q(2 * (1 - kb) / cs)
		m.pre = [3]int32{-black, -chromaMid, -chromaMid}
		return m, nil
	}
	m.coef = [3][3]int32{
		{q(kr * ys), q(kg * ys), q(kb * ys)},
		{q(-kr / (2 * (1 - kb)) * cs), q(-kg / (2 * (1 - kb)) * cs), q(cs / 2)},
		{q(cs / 2), q(-kg / (2 * (1 - kr)) * cs), q(-kb / (2 * (1 - kr)) * cs)},
	}
	m.post = [3]int32{black, chromaMid, chromaMid}
	return m, nil
}

type write struct {
	off uint64
	v   uint32
}

// bank is where the registers of the reading or the writing half are.
type bank struct {
	layout, compress, plane, stride, offset, swizzle, size, width, height uint64
	compressWords                                                         int
	flag                                                                  uint32
}

var (
	reading = bank{layout: 0x180, compress: 0x18c, compressWords: 2, plane: 0x198, stride: 0x1d8, offset: 0x1e8,
		swizzle: 0x1f8, size: 0x1fc, width: 0x234, height: 0x244}
	writing = bank{layout: 0x280, compress: 0x28c, compressWords: 1, plane: 0x290, stride: 0x2c0, offset: 0x2cc,
		swizzle: 0x2d8, size: 0x2dc, width: 0x308, height: 0x314, flag: 1 << 15}
)

// fixed are words macOS writes for every job; nobody knows what they mean.
var fixed = []write{
	{0x000e4, 0x00000000}, {0x000e8, 0x00000038}, {0x00124, 0x00000000},
	{0x00380, 0x00000000}, {0x03000, 0x00000000}, {0x07418, 0xffffffff},
	{0x16000, 0x00000000}, {0x16004, 0x244024c0}, {0x16080, 0x00000000},
	{0x16084, 0x0b710367}, {0x16088, 0x00000128}, {0x16504, 0x02000500},
	{0x16508, 0x00003200}, {0x1651c, 0x00851400}, {0x16534, 0x00000008},
	{0x16568, 0x00250500}, {0x16588, 0x00496513}, {0x16600, 0x00000015},
	{0x16800, 0x00000000}, {0x25080, 0x00000000},
}

// convertJob is every register write of one conversion, in order; the last
// starts it. Nothing carries over from the job before.
func convertJob(src, dst *surface, m *csc, id uint32) ([]write, error) {
	if src.w != dst.w || src.h != dst.h {
		return nil, errors.New("scaler: how the engine scales isn't known: the sizes must match")
	}
	if (src.f.yuv != dst.f.yuv) != (m != nil) {
		return nil, errors.New("scaler: a colour matrix is for going between YCbCr and RGB")
	}
	j := make([]write, 0, 224)
	put := func(off uint64, v uint32) { j = append(j, write{off, v}) }
	each := func(off uint64, v ...uint32) {
		for i, x := range v {
			put(off+4*uint64(i), x)
		}
	}
	put(CSC_CTRL, cscOff)
	image := func(b *bank, s *surface) {
		put(b.layout, s.f.layout)
		put(b.layout+4, b.flag|s.f.code)
		put(b.layout+8, b.flag|s.f.sampling)
		for i := 0; i < b.compressWords; i++ {
			put(b.compress+4*uint64(i), b.flag)
		}
		n := 3 // the engine takes the addresses of planes that aren't there, too
		if s.f.planes == 2 {
			n = 2
		}
		for i := 0; i < n; i++ {
			at, stride := uint64(0), uint32(0)
			if i < s.f.planes {
				at, stride = s.bus+uint64(s.at[i]), uint32(s.stride)
			}
			each(b.plane+8*uint64(i), uint32(at), uint32(at>>32))
			put(b.stride+4*uint64(i), stride)
		}
		each(b.offset, 0, 0, 0)
		put(b.swizzle, s.f.swizzle)
		w, h := uint32(s.w), uint32(s.h)
		each(b.size, w, h)
		half := w
		if s.f.planes == 2 {
			half = w / 2
		}
		each(b.width, w, half, w)
		if s.f.planes == 2 {
			half = h / 2
		} else {
			half = h
		}
		each(b.height, h, half, h)
	}
	image(&reading, src)
	image(&writing, dst)

	// How memory is asked for, as macOS does.
	for i := uint64(0); i < 4; i++ {
		put(0x204+4*i, 0x0007d311)
		put(0x214+4*i, 0x00000707)
		put(0x224+4*i, 0x00000020)
	}
	for i := uint64(0); i < 3; i++ {
		put(0x2e4+4*i, 0x000ac211)
		put(0x2f0+4*i, 0x0c0ac207)
		put(0x2fc+4*i, 0x04000620)
	}
	put(0x254, 1)
	pick := func(c bool, a, b uint32) uint32 {
		if c {
			return a
		}
		return b
	}
	wide := pick(src.f.wide, 2, 0)
	each(0x13800, 0, 0, 0, 0, 8|wide, pick(src.f.yuv, 0x28, 8)|wide, pick(src.f.yuv, 0x28, 8)|wide, pick(src.f.yuv, 0x20, 8))
	put(0x13c04, 0)
	each(0x13c10, 8, pick(dst.f.yuv, 0x28, 8), pick(dst.f.yuv, 0x28, 8), pick(dst.f.yuv, 0x20, 8))
	put(0x13c00, 1)

	put(ALPHA, pick(!dst.f.yuv && src.f.yuv, 1<<31, 0)|0xffff) // opaque, when the source has no alpha

	// Chroma: widened by interpolation, halved, or passed through.
	same := src.f.yuv && dst.f.yuv
	put(0x800, pick(src.f.yuv && !same, 0xd, 0xc))
	if src.f.yuv {
		each(0x804, 0, 0x800, 0x800, 0, 0, 0x800, 0x800, 0)
	}
	put(0x824, 0xc)
	put(0x900, pick(dst.f.yuv && !same, 0x00010103, 0))
	if src.f.wide && !dst.f.wide { // an ordered dither
		put(0xa00, 0x02020200)
		each(0xa80, 0, 2, 0, 2, 3, 1, 3, 1, 0, 2, 0, 2, 3, 1, 3, 1)
	} else {
		put(0xa00, 0)
	}

	// The scaler at 1:1, filters off.
	const one = 1 << 22
	for _, b := range []uint64{0x1000, 0x2000} {
		each(b, pick(src.f.yuv, 2, 0), 0, 0, one, one, one, one, 0, one, one)
	}
	put(0x480, 0)

	if m != nil {
		put(CSC_MODE, 0xc)
		for i := range m.pre {
			put(CSC_PRE+4*uint64(i), uint32(m.pre[i])&offsetMax)
		}
		for r := range m.coef {
			for c, v := range m.coef[r] {
				put(CSC_COEF+4*uint64(3*r+c), uint32(uint16(v)))
			}
		}
		for i := range m.post {
			put(CSC_POST+4*uint64(i), uint32(m.post[i])&offsetMax)
		}
		for i := uint64(0); i < 3; i++ { // no clamping
			put(0xa98c+4*i, 0x80000001)
			put(0xa998+4*i, 0x7fffffff)
			put(0xa9a4+4*i, 0x80000001)
			put(0xa9b0+4*i, 0x7fffffff)
		}
		put(CSC_CTRL, cscOn)
	}
	j = append(j, fixed...)
	return append(j, write{TRANSFORM_ID, id<<3 | 4}, write{PRE_START, 0xfffffffe}, write{START, 1}), nil
}
