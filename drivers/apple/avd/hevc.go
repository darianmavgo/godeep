package avd

import (
	"fmt"

	"github.com/darianmavgo/puremedia/h265"
)

const (
	featHEVC        = 1<<20 | 1<<21
	hevcScalingDims = 0x127ffff
	windowStart     = 1 << 24
)

// hevcScratch are the buffers the decoder keeps neighbouring blocks in.
type hevcScratch struct {
	ipAbove, lfAbove, lfAboveInfo, lfLeft, lfLeftInfo, azAbove, swLeft, mvAbove uint64
}

// hevcHeader (after Linux's avd-hevc.c) is the picture's first segment.
func hevcHeader(f *h265.Frame, s hevcScratch, at func(*h265.Picture) *target) []uint32 {
	p := new(program)
	sps, pps := f.SPS, f.PPS
	w, h := int32(sps.Width), int32(sps.Height)
	t := at(f.Picture)
	ctb := sps.MinCB + sps.DiffCB - 3
	p.push(opHeader | hdrDecomp | bit(f.Intra, 13))
	p.push(0) // H.265
	p.push(uint32(h-1)<<16 | uint32(w-1))
	p.push(0)
	p.push(uint32(h-1)>>3<<16 | uint32(w-1)>>3)
	p.push(sps.ChromaFormat<<24 | uint32(sps.DepthChroma-8)<<19 | uint32(sps.DepthLuma-8)<<15 |
		uint32(sps.MinCB-3)<<13 | uint32(ctb)<<11 |
		uint32(sps.MinTB-2)<<9 | uint32(sps.MinTB+sps.DiffTB-2)<<7 |
		uint32(sps.DepthInter)<<4 | uint32(sps.DepthIntra)<<1 | bit(sps.AMP, 0))
	pcm := uint32(0)
	if sps.PCM {
		pcm = 1<<12 | uint32(sps.PCMLuma-1)<<8 | uint32(sps.PCMChroma-1)<<4 |
			uint32(sps.MinPCM-3)<<2 | uint32(sps.MinPCM+sps.DiffPCM-3)
	}
	p.push(pcm)
	p.push(1<<3 | bit(sps.StrongIntra, 9))
	p.push(uint32(ctb)<<3 | uint32(pps.MergeLevel-2)<<9 | bit(pps.WPP, 12) | bit(pps.Tiles, 13) | bit(pps.TransquantBypass, 14) |
		field(int32(ctb-pps.CuQPDeltaDepth), 15, 2) | bit(pps.CuQPDelta, 17) | bit(pps.TransformSkip, 18) |
		bit(pps.ConstrainedIntra, 19) | bit(pps.SignHiding, 20) | bit(!f.IDR && sps.TMVP, 21))
	p.push(field(pps.CbOffset, 5, 5) | field(pps.CrOffset, 0, 5))
	p.push(0, 0, 0, 0, 0, 0)
	p.push(featHEVC)
	p.push(0, 0, 0, 0)
	for _, a := range []uint64{s.ipAbove, s.lfAbove, s.lfAboveInfo, s.lfLeft, s.lfLeftInfo, s.azAbove, s.swLeft} {
		p.addr(a)
	}
	p.push(0)
	p.compressed(t)
	p.push(0)
	p.addr(t.y)
	p.push(uint32(t.stride) >> 4)
	p.addr(t.uv)
	p.push(uint32(t.stride) >> 4)
	p.push(0)
	p.push(uint32(h-1)<<16 | uint32(w-1))
	if !f.Intra {
		p.push(0)
		p.addr(s.mvAbove)
		p.addr(t.mv)
		p.push(0, 0, 0, 0)
		for _, r := range f.DPB {
			p.push(field(int32(len(f.DPB)-1), 28, 4) | refConst | bit(r.Long, 17) | field(f.POC-r.POC, 0, 17))
			p.compressed(at(r))
		}
	}
	if !sps.Scaling {
		p.push(0)
		return p.w
	}
	l := pps.Lists
	if l == nil {
		l = sps.Lists
	}
	p.push(hevcScalingDims)
	for i := 0; i < 6; i += 3 {
		p.push(uint32(l.DC16[i])<<16 | uint32(l.DC16[i+1])<<8 | uint32(l.DC16[i+2]))
	}
	p.push(uint32(l.DC32[0])<<16, uint32(l.DC32[1])<<16)
	// four rows of one column to a word
	columns := func(m []uint8, n int) {
		for y := 0; y < n; y += 4 {
			for x := 0; x < n; x++ {
				c := m[y*n+x:]
				p.push(uint32(c[0])<<24 | uint32(c[n])<<16 | uint32(c[2*n])<<8 | uint32(c[3*n]))
			}
		}
	}
	for i := range l.L4 {
		columns(l.L4[i][:], 4)
	}
	for i := range l.L8 {
		columns(l.L8[i][:], 8)
	}
	for i := range l.L16 {
		columns(l.L16[i][:], 8)
	}
	for i := range l.L32 {
		columns(l.L32[i][:], 8)
	}
	return p.w
}

// hevcSlices gives a segment for each slice segment, or for each of its
// tiles; data says where slice i's NAL unit was put. draws is how many
// tiles there are.
func hevcSlices(f *h265.Frame, data func(i int) uint64, at func(*h265.Picture) *target) (segments [][]uint32, draws int, err error) {
	sps, pps := f.SPS, f.PPS
	cw, ch := sps.CTBs()
	cols, rows := pps.Bounds(sps)
	last := func(bounds []int, x int) int { // the tile column or row x is in
		n := 0
		for n+2 < len(bounds) && x >= bounds[n+1] {
			n++
		}
		return n
	}
	tileOf := func(ctb int) int { return last(rows, ctb/cw)*pps.NumCols + last(cols, ctb%cw) }
	// Where the last slice and the last row of tiles began: what decides
	// the two flip bits, whose meaning Linux doesn't know either.
	ctxCol, ctxRow, q1Col, q1Row := 0, 0, -1, -1
	sliceStart := uint32(0)
	for n, s := range f.Slices {
		sizes := append([]int(nil), s.Entries...)
		if !pps.Tiles {
			sizes = nil // WPP's parts stay together
		}
		left := len(s.NAL) - s.Offset
		for _, x := range sizes {
			left -= x
		}
		sizes = append(sizes, left)
		a := data(n) + uint64(s.Offset)
		for i, size := range sizes {
			p := new(program)
			newSlice := i == 0
			newTile := n == 0 || !newSlice || tileOf(s.Address) != tileOf(f.Slices[n-1].Address)
			if newTile && draws >= pps.NumCols*pps.NumRows {
				return nil, 0, fmt.Errorf("avd: more tiles than the picture has")
			}
			row, col := draws/pps.NumCols, draws%pps.NumCols
			hflip, vflip := false, false
			if newTile {
				vflip = col >= ctxCol && row > ctxRow || col <= q1Col && row > q1Row
				if !newSlice {
					if row != 0 && row == ctxRow+1 {
						hflip = true
						if !vflip {
							q1Row, q1Col = row, col
						}
					}
				} else {
					ctxRow, ctxCol, q1Row, q1Col = row, col, -1, -1
				}
			}
			p.push(opCoded|bit(newTile, 13)|bit(newSlice && !s.Dependent, 14)|uint32(a>>32), uint32(a), uint32(size))
			a += uint64(size)

			var where uint32
			if newSlice {
				where = uint32(s.Address/cw)<<12 | uint32(s.Address%cw)
				if !s.Dependent {
					sliceStart = where
				}
				p.push(opSliceLoc | sliceStart)
				if err := hevcSlice(p, f, s); err != nil {
					return nil, 0, err
				}
			} else {
				where = uint32(rows[row])<<12 | uint32(cols[col])
			}
			if newTile {
				p.push(opSliceDim | where)
				if pps.Tiles {
					p.push(bit(hflip, 30) | bit(vflip, 31) | uint32(col)<<24 | uint32(rows[row+1]-1)<<12 | uint32(cols[col+1]-1))
				} else {
					p.push(uint32(ch-1)<<12 | uint32(cw-1))
				}
			}
			if newSlice {
				hevcMerge(p, s, n == 0, at)
			}
			p.push(windowStart | where)
			if newTile {
				draws++
			}
			segments = append(segments, p.w)
		}
	}
	return segments, draws, nil
}

// hevcSlice pushes a slice's quantizer, filters and references.
func hevcSlice(p *program, f *h265.Frame, s *h265.Slice) error {
	sps, pps := f.SPS, f.PPS
	p.push(opQP | field(s.QP, 10, 8) | field(pps.CbOffset+s.CbOffset, 5, 5) | field(pps.CrOffset+s.CrOffset, 0, 5))
	// Linux leaves bit 16 out for some streams with no deblocking
	// parameters and doesn't deblock them.
	p.push(opDeblock | bit(s.SAOChroma, 6) | bit(s.SAOLuma, 7) | field(s.Tc, 8, 4) | field(s.Beta, 12, 5) |
		bit(!s.DeblockOff, 16) | bit(s.AcrossSlices, 17) | bit(!pps.Tiles || pps.AcrossTiles, 18) |
		bit(sps.PCM && !sps.PCMLoopFilterOff, 19))
	if s.Type == h265.I {
		return nil
	}
	for list, refs := range s.Refs {
		for i, r := range refs {
			n := -1
			for j, q := range f.DPB {
				if q == r {
					n = j
				}
			}
			if n < 0 {
				return fmt.Errorf("avd: a slice refers to a picture that isn't kept")
			}
			p.push(opRef | uint32(list)<<8 | uint32(i)<<4 | uint32(n))
		}
	}
	if s.Weights[0] == nil {
		p.push(opWeightsHdr)
		return nil
	}
	p.push(opWeightsHdr | 1<<6 | s.LumaDenom<<3 | s.ChromaDenom)
	for list, ws := range s.Weights {
		for i, w := range ws {
			weight(p, list, i, w.Weight, w.Offset, s.LumaDenom, s.ChromaDenom, sps.DepthLuma, sps.DepthChroma)
		}
	}
	return nil
}

// hevcMerge pushes how motion vectors are predicted.
func hevcMerge(p *program, s *h265.Slice, first bool, at func(*h265.Picture) *target) {
	if s.Type == h265.I {
		p.push(opSliceRef | 1<<17)
		return
	}
	list := s.Refs[0]
	if s.CollocatedL1 {
		list = s.Refs[1]
	}
	from := list[s.Collocated]
	valid := first && !s.Dependent && s.TMVP && !from.Intra
	p.push(opSliceRef | uint32(s.MaxMerge)<<1 | bit(s.CABACInit, 5) | bit(s.TMVP && s.CollocatedL1, 4) |
		bit(!s.MVDL1Zero, 6) | bit(s.TMVP || s.Dependent, 15) |
		uint32(len(s.Refs[0])-1)<<11 | uint32(max(len(s.Refs[1])-1, 0))<<7 | bit(s.Type == h265.P, 16) | bit(valid, 18))
	if valid {
		p.addr(at(from).mv)
	}
}
