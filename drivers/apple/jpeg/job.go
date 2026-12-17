package jpeg

import (
	"errors"
	"fmt"
)

// Registers.
const (
	MAIN_RUN       = 0x000
	MODE           = 0x008
	DEBUG_STATUS   = 0x00c
	IRQ_MASK       = 0x020
	STATUS         = 0x024
	CODEC          = 0x028
	CODEC_MODE     = 0x02c // 1: encode
	DECODE_ENABLE  = 0x034
	ENCODE_ENABLE  = 0x038
	USE_PLANE1     = 0x058
	MCUS_W         = 0x05c
	MCUS_H         = 0x060
	PLANE0         = 0x064 // width-1, height-1, tile width, tile height, stride
	PLANE1         = 0x078 // the same
	INPUT_PLANE0   = 0x08c
	INPUT_PLANE1   = 0x090
	PIPE_LIMIT0    = 0x094
	PIPE_LIMIT1    = 0x098
	INPUT_END      = 0x09c
	OUTPUT_START0  = 0x0a0
	OUTPUT_START1  = 0x0a4
	OUTPUT_END     = 0x0a8
	ENCODE_FORMAT  = 0x100
	COMPONENT_POS  = 0x104 // + 4 per component
	CONVERT_CS     = 0x114
	PREFETCH_READ  = 0x118
	PREFETCH_WRITE = 0x11c
	TILING         = 0x160
	TIMEOUT        = 0x184
	HWREV          = 0x188
	IMAGE_WIDTH    = 0x20c
	IMAGE_HEIGHT   = 0x210
	IO_FLAGS       = 0x1000
	COMMAND        = 0x1004
	QTBL_SEL       = 0x100c
	HUFFMAN_TABLE  = 0x1010
	RST_INTERVAL   = 0x1014
	JPEG_HEIGHT    = 0x1018
	JPEG_WIDTH     = 0x101c
	COMPRESSED     = 0x1020 // bytes
	OUTPUT_FLAGS   = 0x1024
	INT_STATUS     = 0x102c
	CORRUPTION     = 0x1030
	QTBL           = 0x1100 // + 0x40 per table, four entries a word, the first on top

	MODE_RESET    = 0x100
	MODE_SETUP    = 0x13e
	MODE_IDENTIFY = 0x147
	MODE_OPEN     = 0x17f
	MODE_IDLE     = 0x743
	MODE_ENCODE   = 0x74f

	STATUS_DONE   = 1 << 0
	STATUS_ERRORS = 0xfe
	INT_DONE      = 1 << 31

	yuvPlanes      = 4
	ioOrder        = 1<<4 | 1<<5
	lumaChroma     = 0x14 // Y: table 0, Cb and Cr: table 1
	huffBaseline   = 0x3c
	minTimeout     = 0x03000000 // engine cycles
	maxTimeout     = 0x7ed6b400
	minSide        = 16
	maxSide        = 16384
	headerRoom     = 16 << 10
	outAlign       = 32
	DefaultQuality = 75
)

// Picture is a full-range 8-bit picture: the luma rows, then the rows of
// interleaved Cb and Cr, half as many columns and (4:2:0) half as many rows.
type Picture struct {
	Width, Height int
	Is422         bool
	Y, CbCr       []byte // rows of YStride and CStride bytes
	YStride       int
	CStride       int
}

// layout is a picture in the engine's one input buffer. It fetches whole
// rows of blocks, so the chroma is followed by rows up to that boundary.
type layout struct {
	w, h, stride, chromaRows, chromaAt, size int
	is422                                    bool
}

func (p *Picture) layout() (layout, error) {
	l := layout{w: p.Width, h: p.Height, is422: p.Is422, stride: (p.Width + 15) &^ 15}
	if p.Width < minSide || p.Height < minSide || p.Width > maxSide || p.Height > maxSide || p.Width%2 != 0 {
		return l, fmt.Errorf("jpeg: %dx%d: the engine takes even widths, %d to %d a side", p.Width, p.Height, minSide, maxSide)
	}
	l.chromaRows, l.chromaAt = (p.Height+1)/2, l.stride*p.Height
	rows := (p.Height + 15) &^ 15 / 2
	if p.Is422 {
		l.chromaRows, rows = p.Height, (p.Height+7)&^7
	}
	l.size = l.chromaAt + l.stride*rows
	need := func(b []byte, stride, rows int) bool { return stride >= l.w && len(b) >= stride*(rows-1)+l.w }
	if !need(p.Y, p.YStride, l.h) || !need(p.CbCr, p.CStride, l.chromaRows) {
		return l, errors.New("jpeg: the picture's planes are too short")
	}
	return l, nil
}

// store copies p into mem as l says, and repeats the last chroma row over
// the rows that only fill up the last blocks.
func (l *layout) store(mem []byte, p *Picture) {
	for y := 0; y < l.h; y++ {
		copy(mem[y*l.stride:], p.Y[y*p.YStride:][:l.w])
	}
	for y := 0; l.chromaAt+y*l.stride < l.size; y++ {
		copy(mem[l.chromaAt+y*l.stride:], p.CbCr[min(y, l.chromaRows-1)*p.CStride:][:l.w])
	}
}

// Annex K of ITU-T T.81, row by row.
var annexK = [2][64]uint32{{
	16, 11, 10, 16, 24, 40, 51, 61,
	12, 12, 14, 19, 26, 58, 60, 55,
	14, 13, 16, 24, 40, 57, 69, 56,
	14, 17, 22, 29, 51, 87, 80, 62,
	18, 22, 37, 56, 68, 109, 103, 77,
	24, 35, 55, 64, 81, 104, 113, 92,
	49, 64, 78, 87, 103, 121, 120, 101,
	72, 92, 95, 98, 112, 100, 103, 99,
}, {
	17, 18, 24, 47, 99, 99, 99, 99,
	18, 21, 26, 66, 99, 99, 99, 99,
	24, 26, 56, 99, 99, 99, 99, 99,
	47, 66, 99, 99, 99, 99, 99, 99,
	99, 99, 99, 99, 99, 99, 99, 99,
	99, 99, 99, 99, 99, 99, 99, 99,
	99, 99, 99, 99, 99, 99, 99, 99,
	99, 99, 99, 99, 99, 99, 99, 99,
}}

// quantTable is table t scaled to quality 1 to 100, as libjpeg does.
func quantTable(t, quality int) (out [64]uint32) {
	q := uint32(min(max(quality, 1), 100))
	scale := 200 - 2*q
	if q < 50 {
		scale = 5000 / q
	}
	for i, v := range annexK[t] {
		out[i] = min(max((v*scale+50)/100, 1), 255)
	}
	return out
}

type write struct {
	off uint64
	v   uint32
}

// reset is the image of a reset engine; tiling is on for a job.
func reset(tiling uint32) []write {
	out := make([]write, 0, len(resetImage)+1)
	for _, w := range resetImage {
		out = append(out, write{uint64(w[0]), w[1]})
	}
	return append(out, write{TILING, tiling})
}

// encodeJob is every register write of one encode, in order; the last
// starts it. in and out are the buffers' bus addresses.
func encodeJob(l *layout, in, out uint64, room, quality int) ([]write, error) {
	inEnd, outEnd := in+uint64(l.size)-1|7, out+uint64(room)-1
	if in%4 != 0 || out%outAlign != 0 || room <= 0 || inEnd>>32 != 0 || outEnd>>32 != 0 {
		return nil, fmt.Errorf("jpeg: buffers at %#x and %#x: the engine has 32-bit addresses", in, out)
	}
	mcuH, codec, io, limit0, limit1 := 16, uint32(3), uint32(2), uint32(3), uint32(1)
	if l.is422 {
		mcuH, codec, io, limit0, limit1 = 8, 1, 1, 8, 2
	}
	up := func(a, b int) uint32 { return uint32((a + b - 1) / b) }
	w, h, stride := uint32(l.w), uint32(l.h), uint32(l.stride)
	j := append([]write{{MODE, MODE_SETUP}, {MAIN_RUN, 0}}, reset(1)...)
	j = append(j, []write{
		{MODE, MODE_OPEN},
		{ENCODE_ENABLE, 1}, {CODEC_MODE, 1}, {DECODE_ENABLE, 0}, {CODEC, codec},
		{USE_PLANE1, 1}, {MCUS_W, up(l.w, 16)}, {MCUS_H, up(l.h, mcuH)},
		{PLANE0, w - 1}, {PLANE0 + 4, h - 1}, {PLANE0 + 8, 2}, {PLANE0 + 12, uint32(mcuH)}, {PLANE0 + 16, stride},
		{PLANE1, w - 1}, {PLANE1 + 4, uint32(l.chromaRows) - 1}, {PLANE1 + 8, 2}, {PLANE1 + 12, 8}, {PLANE1 + 16, stride},
		{IMAGE_WIDTH, w}, {IMAGE_HEIGHT, h},
		{INPUT_PLANE0, uint32(in)}, {INPUT_PLANE1, uint32(in) + uint32(l.chromaAt)}, {INPUT_END, uint32(inEnd)},
		{OUTPUT_START0, uint32(out)}, {OUTPUT_START1, uint32(out)}, {OUTPUT_END, uint32(outEnd)},
		{PIPE_LIMIT0, limit0}, {PIPE_LIMIT1, limit1},
		{ENCODE_FORMAT, yuvPlanes},
		{COMPONENT_POS, 0}, {COMPONENT_POS + 4, 0}, {COMPONENT_POS + 8, 1}, {COMPONENT_POS + 12, 0}, {CONVERT_CS, 0},
		{TIMEOUT, uint32(min(max(3*uint64(l.w)*uint64(l.h), minTimeout), maxTimeout))},
		{PREFETCH_READ, 1}, {PREFETCH_WRITE, 0},
		{MODE, MODE_ENCODE},
		{IO_FLAGS, ioOrder | io}, {JPEG_WIDTH, w}, {JPEG_HEIGHT, h}, {RST_INTERVAL, 0}, {OUTPUT_FLAGS, 0},
	}...)
	luma, chroma := quantTable(0, quality), quantTable(1, quality)
	for i := 0; i < 64; i += 4 {
		for t, q := range [][64]uint32{luma, chroma} {
			j = append(j, write{QTBL + 0x40*uint64(t) + uint64(i), q[i]<<24 | q[i+1]<<16 | q[i+2]<<8 | q[i+3]})
		}
	}
	return append(j, write{QTBL_SEL, lumaChroma}, write{HUFFMAN_TABLE, huffBaseline}, write{MAIN_RUN, 1}, write{COMMAND, 1}), nil
}
