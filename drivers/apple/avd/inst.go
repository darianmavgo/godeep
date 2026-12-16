package avd

// The instructions for the decoder's video processor, after Linux's
// avd-inst.h (the Asahi Linux Contributors, Eileen Yoon).
const (
	opExec       = 0x2b << 24
	execStart    = 1 << 9
	execEnd      = 1 << 10
	opHeader     = 0x2db<<20 | 0x2e0
	hdrDecomp    = 1 << 12 // also write the compressed copy references need
	hdrIntra     = 1 << 13
	opCoded      = 0x2d8 << 20
	opQP         = 0x2d9 << 20
	opDeblock    = 0x2da << 20
	opRef        = 0x2dc << 20
	opWeightsHdr = 0x2dd << 20
	opWeight     = 0x2de << 20
	opOffset     = 0x2df << 20
	opSliceLoc   = 0x2c << 24
	opSliceDim   = 0x2a << 24
	opSliceRef   = 0x2d << 24

	refConst = 1 << 24
)

func bit(on bool, n uint) uint32 {
	if on {
		return 1 << n
	}
	return 0
}

func field(v int32, shift, bits uint) uint32 { return uint32(v) & (1<<bits - 1) << shift }

// target says where a picture lives.
type target struct {
	y, uv, comp, mv uint64
	stride          int
	comps           [4]uint32
}

type program struct{ w []uint32 }

func (p *program) push(v ...uint32) { p.w = append(p.w, v...) }

// addr pushes a 256-byte aligned address, which this decoder wants shifted.
func (p *program) addr(a uint64) { p.push(uint32(a >> 8)) }

func (p *program) compressed(t *target) {
	for _, o := range t.comps {
		p.push(uint32((t.comp + uint64(o)) >> 7))
	}
}

// weight pushes one reference's explicit weights, luma, Cb and Cr.
func weight(p *program, list, i int, w, off [3]int32, lumaDenom, chromaDenom uint32, depthLuma, depthChroma int) {
	set := func(ident int32, c, depth int) {
		p.push(opWeight | uint32(ident)<<14 | uint32(list)<<13 | uint32(i)<<9 | field(w[c], 0, 9))
		// The standards scale offsets by the bit depth (H.264 8-299, H.265
		// 8-263). Linux doesn't and gets 10-bit video wrong.
		p.push(opOffset | field(off[c]<<(depth-8), 0, 16))
	}
	// Only weights that do something, or the picture gets artifacts (Linux).
	if w[0] != 1<<lumaDenom || off[0] != 0 {
		set(1, 0, depthLuma)
	}
	if w[1] != 1<<chromaDenom || off[1] != 0 || w[2] != 1<<chromaDenom || off[2] != 0 {
		set(2, 1, depthChroma)
		set(3, 2, depthChroma)
	}
}
