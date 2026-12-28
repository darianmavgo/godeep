package prores

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/darianmavgo/puremedia/prores"
)

// Profile is a ProRes flavour the encoder can make.
type Profile int

const (
	Proxy Profile = iota
	LT
	Standard
	HQ
	P4444
	P4444XQ
)

func (p Profile) is444() bool { return p >= P4444 }

// policy is macOS's per-profile choice: the frame size relative to 422 HQ,
// the quantiser to start from, and the matrix bank (matrices' order).
var policy = [...]struct {
	num, den uint64
	quant    uint8
	bank     uint32
}{
	Proxy:    {13, 63, 8, 4},
	LT:       {13, 28, 3, 3},
	Standard: {2, 3, 2, 2},
	HQ:       {1, 1, 1, 1},
	P4444:    {3, 2, 1, 1},
	P4444XQ:  {9, 4, 1, 0},
}

// The engine's weight matrices by bank (XQ, HQ, Standard, LT, Proxy), in
// raster order. 0 is a coefficient that is always dropped.
var (
	qmXQ = [64]uint8{
		2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
		2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 3,
		2, 2, 2, 2, 2, 2, 3, 3, 2, 2, 2, 2, 2, 3, 3, 3,
		2, 2, 2, 2, 3, 3, 3, 4, 2, 2, 2, 2, 3, 3, 4, 4,
	}
	qmHQ = [64]uint8{
		4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
		4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 5,
		4, 4, 4, 4, 4, 4, 5, 5, 4, 4, 4, 4, 4, 5, 5, 6,
		4, 4, 4, 4, 5, 5, 6, 7, 4, 4, 4, 4, 5, 6, 7, 7,
	}
	qmStandard = [64]uint8{
		4, 4, 5, 5, 6, 7, 7, 9, 4, 4, 5, 6, 7, 7, 9, 9,
		5, 5, 6, 7, 7, 9, 9, 10, 5, 5, 6, 7, 7, 9, 9, 10,
		5, 6, 7, 7, 8, 9, 10, 12, 6, 7, 7, 8, 9, 10, 12, 15,
		6, 7, 7, 9, 10, 11, 14, 17, 7, 7, 9, 10, 11, 14, 17, 21,
	}
	qmLT = [64]uint8{
		4, 5, 6, 7, 9, 11, 13, 15, 5, 5, 7, 8, 11, 13, 15, 17,
		6, 7, 9, 11, 13, 15, 15, 17, 7, 7, 9, 11, 13, 15, 17, 19,
		7, 9, 11, 13, 14, 16, 19, 23, 9, 11, 13, 14, 16, 19, 23, 29,
		9, 11, 13, 15, 17, 21, 28, 35, 11, 13, 16, 17, 21, 28, 35, 41,
	}
	qmProxy = [64]uint8{
		4, 7, 9, 11, 13, 14, 63, 0, 7, 7, 11, 12, 14, 63, 0, 0,
		9, 11, 13, 14, 63, 0, 0, 0, 11, 11, 13, 14, 0, 0, 0, 0,
		11, 13, 14, 0, 0, 0, 0, 0, 13, 14, 0, 0, 0, 0, 0, 0,
		13, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	}
	lumaMatrices   = [5]*[64]uint8{&qmXQ, &qmHQ, &qmStandard, &qmLT, &qmProxy}
	chromaMatrices = [5]*[64]uint8{&qmHQ, &qmHQ, &qmStandard, &qmLT, &qmProxy}
)

// matrixWord is matrix register i: two neighbouring weights, 12 bits each,
// with bit 11 set; a dropped coefficient is all ones.
func matrixWord(m *[64]uint8, i int) uint32 {
	f := func(w uint8) uint32 {
		if w == 0 {
			return 0xfff
		}
		return 1<<11 | uint32(w)
	}
	return f(m[2*i+1])<<12 | f(m[2*i])
}

// dcScaleWord is entry i of the DC scale table: the quantiser scale the
// index stands for (1..64, then steps of 4), doubled, and its rounding bias.
func dcScaleWord(i int) uint32 {
	qs := uint32(i + 1)
	if i >= 64 {
		qs = 64 + 4*uint32(i-63)
	}
	bias := 2*qs - 1
	if qs > 64 {
		bias = 2*qs - 4
	}
	return 2*qs&0x1ff<<9 | bias&0x1ff
}

// budget is the target and the largest size of a frame in bytes, as macOS
// sets them.
func budget(p Profile, w, h int) (target, most uint32) {
	n := uint64(w) * uint64(h)
	hq := n / 2
	for _, s := range []struct{ pixels, bytes uint64 }{
		{349920, 294912}, {414720, 344064}, {691200, 442368}, {921600, 516096},
		{1555200, 884736}, {2073600, 1032192}, {2359297, 1179648},
	} {
		if n <= s.pixels {
			hq = s.bytes
			break
		}
	}
	m := max(hq*policy[p].num/policy[p].den, 4096) &^ 4095
	t := m * 8 / 9
	return uint32(t), uint32(float32(9*t) / 8)
}

// perMacroblock is a frame budget in eighths of a byte per macroblock,
// without the headers and slice table.
func perMacroblock(bytes uint32, slices, mbs int) uint16 {
	over := uint32(164 + 8*slices)
	left := uint32(1)
	if bytes > over {
		left = bytes - over
	}
	return uint16(min(16383, 8*(left/uint32(mbs))))
}

// picture is raw video in memory for the engine: 16-bit samples with the
// data in the top bits, a luma plane and one of interleaved Cb and Cr.
type picture struct {
	w, h         int
	is444        bool
	stride       int // of luma; chroma's is twice that for 4:4:4
	rows         int // allocated
	luma, chroma uint64
}

func newPicture(w, h int, is444 bool) (picture, error) {
	if w < 16 || h < 16 || w > 8192 || h > 8192 || !is444 && w&1 != 0 {
		return picture{}, fmt.Errorf("prores: a %dx%d picture", w, h)
	}
	return picture{w: w, h: h, is444: is444, rows: (h + 15) &^ 15, stride: (2*((w+15)&^15) + 63) &^ 63}, nil
}

func (p *picture) chromaStride() int {
	if p.is444 {
		return 2 * p.stride
	}
	return p.stride
}
func (p *picture) bytes() int      { return p.rows * (p.stride + p.chromaStride()) }
func (p *picture) place(at uint64) { p.luma, p.chroma = at, at+uint64(p.rows*p.stride) }

const (
	encodeDesc = 0x180
	decodeDesc = 0x100
	sliceLog2  = 3
)

var le, be = binary.LittleEndian, binary.BigEndian

// geometry fills the fields encode and decode jobs share.
func geometry(d []byte, p *picture) {
	for _, o := range []int{0x18, 0x1c} {
		le.PutUint16(d[o:], uint16(p.w))
		le.PutUint16(d[o+2:], uint16(p.h))
	}
	le.PutUint16(d[0x20:], uint16(p.stride/64))
	le.PutUint16(d[0x22:], uint16(p.chromaStride()/64))
	le.PutUint64(d[0x28:], p.luma)
	le.PutUint64(d[0x38:], p.chroma)
}

// encodeJob describes an encode of p into out (the version 0 descriptor).
func encodeJob(p *picture, prof Profile, out uint64, size int) ([]byte, error) {
	if prof < Proxy || prof > P4444XQ || prof.is444() != p.is444 {
		return nil, errors.New("prores: the profile doesn't fit the picture's chroma")
	}
	d := make([]byte, encodeDesc)
	cmd, format := uint32(0x3630|2<<2|3), byte(2<<6)
	if p.is444 {
		cmd, format = 0x3630|3<<2|3, 3<<6
		d[0x5b] = 1
	}
	le.PutUint32(d, cmd)
	le.PutUint64(d[8:], out)
	le.PutUint32(d[0x10:], uint32(size))
	geometry(d, p)
	// the frame header the engine writes into the stream
	be.PutUint16(d[0x58:], 0x94)
	copy(d[0x5c:], "gdep")
	be.PutUint16(d[0x60:], uint16(p.w))
	be.PutUint16(d[0x62:], uint16(p.h))
	d[0x64] = format
	d[0x66], d[0x67], d[0x68] = 1, 1, 1 // BT.709
	d[0x6b] = 3                         // both matrices follow
	// rate control
	slices := prores.SliceCount(p.w, p.h, sliceLog2)
	mbs := (p.w + 15) / 16 * ((p.h + 15) / 16)
	target, most := budget(prof, p.w, p.h)
	d[0xee], d[0xef] = sliceLog2<<4, policy[prof].quant
	le.PutUint16(d[0xf0:], perMacroblock(target, slices, mbs))
	le.PutUint16(d[0xf2:], perMacroblock(most, slices, mbs))
	le.PutUint64(d[0xf4:], 0x8000402015100c0c)
	le.PutUint32(d[0xfc:], 0x2c8080)
	for i, v := range []uint32{0x880080, 0x4e00c5, 0x9000d0, 0x200122} {
		le.PutUint32(d[0x100+4*i:], v)
	}
	for i := 0; i < 16; i++ {
		le.PutUint32(d[0x110+4*i:], 0x400200)
	}
	le.PutUint32(d[0x150:], policy[prof].bank<<4|3)
	return d, nil
}

// decodeJob describes a decode of the frame at in into p; the engine
// reports id when it is done.
func decodeJob(p *picture, in uint64, id uint16) []byte {
	d := make([]byte, decodeDesc)
	cmd := uint32(id)<<16 | 1<<12 | 2<<8 | 2<<2 | 3
	if p.is444 {
		cmd |= 3 << 2
	}
	le.PutUint32(d, cmd)
	le.PutUint64(d[8:], in)
	le.PutUint16(d[0x14:], uint16(p.w))
	le.PutUint16(d[0x16:], uint16(p.h))
	geometry(d, p)
	le.PutUint16(d[0x18:], 0) // here the output's offset
	le.PutUint16(d[0x1a:], 0)
	le.PutUint32(d[0x90:], 3)
	return d
}

// Ring pointers are an offset and, above it, a bit that flips every time
// round.
const (
	ringBytes = 128 << 10
	ringLap   = 1 << 24
)

func advance(ptr uint32, n int) uint32 {
	off, lap := ptr&(ringLap-1)+uint32(n), ptr&ringLap
	if off >= ringBytes {
		off, lap = off-ringBytes, lap^ringLap
	}
	return lap | off
}

// checkFrame walks the sizes a decode will follow: the engine is told no
// length, so a frame whose slices don't add up must never reach it.
func checkFrame(b []byte) (prores.Header, error) {
	h, err := prores.ParseHeader(b)
	if err != nil {
		return h, err
	}
	if h.Interlaced || h.Alpha {
		return h, errors.New("prores: interlaced frames and alpha aren't supported by the hardware driver yet")
	}
	p := b[8+int(be.Uint16(b[8:])) : h.Size]
	if len(p) < 8 {
		return h, errors.New("prores: no picture")
	}
	hdr, size, log2 := int(p[0]>>3), int(be.Uint32(p[1:])), int(p[7]>>4)
	if hdr < 8 || size != len(p) || log2 > 3 || p[7]&0xf != 0 {
		return h, errors.New("prores: bad picture header")
	}
	n := prores.SliceCount(h.Width, h.Height, log2)
	pos := hdr + 2*n
	if c := int(be.Uint16(p[5:])); n < 9 || pos > size || c != 0 && c != n {
		return h, fmt.Errorf("prores: %d slices", n)
	}
	for i := 0; i < n; i++ {
		l := int(be.Uint16(p[hdr+2*i:]))
		if l < 6 || l > size-pos {
			return h, fmt.Errorf("prores: slice %d is cut short", i)
		}
		s := p[pos : pos+l]
		if sh := int(s[0] >> 3); sh < 6 || sh > l || int(be.Uint16(s[2:]))+int(be.Uint16(s[4:])) > l-sh {
			return h, fmt.Errorf("prores: slice %d: bad sizes", i)
		}
		pos += l
	}
	return h, nil
}
