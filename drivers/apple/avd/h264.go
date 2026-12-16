package avd

import (
	"fmt"

	"godeep/pkg/h264"
)

// The instructions for the decoder's video processor, after Linux's
// avd-inst.h and avd-h264.c (the Asahi Linux Contributors, Eileen Yoon).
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

	modeH264 = 1 << 24
	featH264 = 1<<20 | 1<<21 | 10
	refConst = 1 << 24

	scalingDims = 0x1000000 | 64/4<<5 | (16/4<<5 - 1)
)

func bit(on bool, n uint) uint32 {
	if on {
		return 1 << n
	}
	return 0
}

func field(v int32, shift, bits uint) uint32 { return uint32(v) & (1<<bits - 1) << shift }

// scratch are the buffers the decoder keeps rows above in.
type scratch struct{ aboveInfo, ipAbove, lfAbove, lfAboveInfo, mvAbove uint64 }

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

// header is the picture's first segment. at finds a picture's buffers.
func header(f *h264.Frame, s scratch, at func(*h264.Picture) *target) []uint32 {
	p := new(program)
	sps, pps := f.SPS, f.PPS
	w, h := int32(sps.Width()), int32(sps.Height())
	t := at(f.Picture)
	p.push(opHeader | hdrDecomp | bit(f.IDR, 13))
	p.push(modeH264)
	p.push(uint32(h-1)<<16 | uint32(w-1))
	p.push(0)
	p.push(uint32(h-1)>>3<<16 | uint32(w-1)>>3)
	p.push(sps.ChromaFormat<<24 | uint32(sps.DepthLuma-8)<<15 | uint32(sps.DepthChroma-8)<<19 |
		1<<13 | 1<<11 | bit(pps.Transform8x8, 7) | bit(sps.Direct8x8, 0))
	p.push(bit(pps.CABAC, 20) | bit(!f.IDR, 21) | bit(pps.ConstrainedIntra, 19))
	p.push(field(pps.CbOffset, 5, 5) | field(pps.CrOffset, 0, 5))
	p.push(featH264)
	p.push(0, 0)
	p.addr(s.aboveInfo)
	p.push(0, 0)
	p.addr(s.ipAbove)
	p.addr(s.lfAbove)
	p.addr(s.lfAboveInfo)
	p.push(0)
	p.compressed(t)
	p.addr(t.y)
	p.push(uint32(t.stride) >> 4)
	p.addr(t.uv)
	p.push(uint32(t.stride) >> 4)
	p.push(0)
	p.push(uint32(h-1)<<16 | uint32(w-1))
	if !f.IDR {
		p.push(0)
		p.addr(s.mvAbove)
		p.addr(t.mv)
		p.push(0, 0, 0, 0)
		for _, r := range f.DPB {
			p.push(field(int32(len(f.DPB)-1), 28, 4) | refConst | bit(r.Long, 17) | field(f.POC()-r.Top, 0, 17))
			p.compressed(at(r))
		}
	}
	l := pps.Lists
	if l == nil {
		l = sps.Lists
	}
	if l == nil {
		p.push(0)
		return p.w
	}
	p.push(scalingDims)
	four := func(b []uint8) { p.push(uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])) }
	for i := range l.L4 {
		for j := 0; j < 16; j += 4 {
			four(l.L4[i][j:])
		}
	}
	for i := range l.L8 {
		for _, j := range [16]int{0, 8, 16, 24, 4, 12, 20, 28, 32, 40, 48, 56, 36, 44, 52, 60} {
			four(l.L8[i][j:])
		}
	}
	return p.w
}

// slice is one slice's segment; data is where its NAL unit was put.
func slice(f *h264.Frame, s *h264.Slice, data uint64, at func(*h264.Picture) *target) ([]uint32, error) {
	p := new(program)
	sps, pps := f.SPS, f.PPS
	off, start := s.Data(pps.CABAC)
	if off >= len(s.NAL) {
		return nil, fmt.Errorf("avd: a slice without data (%d bytes)", len(s.NAL))
	}
	a := data + uint64(off)
	p.push(opCoded|uint32(start)<<15|uint32(a>>32), uint32(a), uint32(len(s.NAL)-off))
	p.push(opSliceLoc | uint32(s.FirstMB/sps.MBWidth)<<12 | uint32(s.FirstMB%sps.MBWidth))
	p.push(opQP | field(s.QP, 10, 8))
	p.push(opDeblock | bit(s.Deblock == 0, 17) | bit(s.Deblock != 1, 16) | field(s.Beta, 12, 5) | field(s.Alpha, 8, 4))
	for list, refs := range s.Refs {
		for i, r := range refs {
			n := -1
			for j, q := range f.DPB {
				if q == r {
					n = j
				}
			}
			if n < 0 {
				return nil, fmt.Errorf("avd: a slice refers to a picture that isn't kept")
			}
			p.push(opRef | uint32(list)<<8 | uint32(i)<<4 | uint32(n))
		}
	}
	if s.Type != h264.I {
		weights(p, f, s)
	}
	if s.FirstMB == 0 {
		p.push(opSliceDim, uint32(sps.MBHeight-1)<<12|uint32(sps.MBWidth-1))
	}
	p.push(opSliceRef | bit(s.CABACInit == 1, 5) | bit(s.CABACInit == 2, 6) | bit(!s.DirectSpatial, 15) |
		uint32(max(len(s.Refs[0])-1, 0))<<11 | uint32(max(len(s.Refs[1])-1, 0))<<7 |
		bit(s.Type == h264.P, 16) | bit(s.Type == h264.I, 17) | bit(s.Type == h264.B, 18))
	if s.Type == h264.B {
		p.addr(at(s.Refs[1][0]).mv)
	}
	return p.w, nil
}

func weights(p *program, f *h264.Frame, s *h264.Slice) {
	explicit := s.Weights[0] != nil
	switch {
	case explicit:
		p.push(opWeightsHdr | 1<<6 | s.LumaDenom<<3 | s.ChromaDenom)
	case f.PPS.WeightedBipred == 2:
		p.push(opWeightsHdr | 1<<7 | 5<<3 | 5)
		return
	default:
		p.push(opWeightsHdr)
		return
	}
	for list, ws := range s.Weights {
		for i, w := range ws {
			set := func(ident int32, c int) {
				depth := f.SPS.DepthLuma
				if c > 0 {
					depth = f.SPS.DepthChroma
				}
				p.push(opWeight | uint32(ident)<<14 | uint32(list)<<13 | uint32(i)<<9 | field(w.Weight[c], 0, 9))
				// The standard scales offsets by the bit depth (8-299);
				// Linux doesn't and gets 10-bit video wrong.
				p.push(opOffset | field(w.Offset[c]<<(depth-8), 0, 16))
			}
			// Only weights that do something, or the picture gets
			// artifacts (Linux).
			if w.Weight[0] != 1<<s.LumaDenom || w.Offset[0] != 0 {
				set(1, 0)
			}
			if w.Weight[1] != 1<<s.ChromaDenom || w.Offset[1] != 0 || w.Weight[2] != 1<<s.ChromaDenom || w.Offset[2] != 0 {
				set(2, 1)
				set(3, 2)
			}
		}
	}
}
