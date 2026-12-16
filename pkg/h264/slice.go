package h264

import (
	"errors"
	"fmt"
)

// SliceType is slice_type modulo 5.
type SliceType uint8

const (
	P SliceType = iota
	B
	I
)

// Weight is one reference's explicit prediction weight: luma, Cb, Cr.
type Weight struct{ Weight, Offset [3]int32 }

// Slice is one slice header (7.3.3), with its reference lists built.
type Slice struct {
	NAL       []byte // the whole unit as it was in the stream
	HeaderEnd int    // bits of the unescaped unit up to the slice data

	Type          SliceType
	FirstMB       int
	DirectSpatial bool
	Refs          [2][]*Picture
	LumaDenom     uint32
	ChromaDenom   uint32
	Weights       [2][]Weight // explicit ones, nil without
	CABACInit     uint32
	QP            int32
	Deblock       uint32 // disable_deblocking_filter_idc
	Alpha, Beta   int32  // offsets divided by two

	refIDC, unitType uint8
	frameNum         uint32
	idrPicID         uint32
	pocLSB           uint32
	deltaPOCBottom   int32
	deltaPOC         [2]int32
	reorder          [2][]mod
	noOutputOfPrior  bool
	longTerm         bool
	mmco             []mod // with adaptive marking
	adaptive         bool
	active           [2]int
}

// mod is one list modification or memory management operation.
type mod struct{ op, a, b uint32 }

// Data says where the slice data begins in NAL: the byte, and for CAVLC the
// bit in it. CABAC data starts at a whole byte.
func (s *Slice) Data(cabac bool) (off, bit int) {
	if cabac {
		return rawOffset(s.NAL, (s.HeaderEnd+7)/8), 0
	}
	return rawOffset(s.NAL, s.HeaderEnd/8), s.HeaderEnd % 8
}

func (d *Stream) parseSlice(nal []byte) (*Slice, *SPS, *PPS, error) {
	// A header is short; unescaping all of a big slice would be wasted.
	r := &bits{b: unescape(nal[:min(len(nal), 4096)])}
	s := &Slice{NAL: nal}
	r.bit()
	s.refIDC, s.unitType = uint8(r.u(2)), uint8(r.u(5))
	idr := s.unitType == unitIDR
	s.FirstMB = int(r.ue())
	t := r.ue()
	if t%5 > 2 {
		return nil, nil, nil, errors.New("h264: SP and SI slices aren't supported")
	}
	s.Type = SliceType(t % 5)
	id := r.ue()
	if id > 255 || d.pps[id] == nil {
		return nil, nil, nil, fmt.Errorf("h264: a slice names PPS %d, which never came", id)
	}
	pps := d.pps[id]
	sps := d.sps[pps.SPS]
	if sps == nil {
		return nil, nil, nil, fmt.Errorf("h264: PPS %d names SPS %d, which never came", id, pps.SPS)
	}
	if s.FirstMB >= sps.MBWidth*sps.MBHeight {
		return nil, nil, nil, fmt.Errorf("h264: a slice starts at macroblock %d of %d", s.FirstMB, sps.MBWidth*sps.MBHeight)
	}
	s.frameNum = r.u(sps.MaxFrameNumBits)
	if idr {
		s.idrPicID = r.ue()
	}
	switch sps.POCType {
	case 0:
		s.pocLSB = r.u(sps.MaxPOCLSBBits)
		if pps.BottomPOC {
			s.deltaPOCBottom = r.se()
		}
	case 1:
		if !sps.DeltaPOCAlwaysZero {
			s.deltaPOC[0] = r.se()
			if pps.BottomPOC {
				s.deltaPOC[1] = r.se()
			}
		}
	}
	if pps.RedundantPicCnt && r.ue() != 0 {
		return nil, nil, nil, errRedundant
	}
	lists := 0
	switch s.Type {
	case P:
		lists = 1
	case B:
		lists = 2
		s.DirectSpatial = r.flag()
	}
	if lists > 0 {
		s.active = pps.Refs
		if r.flag() {
			for i := 0; i < lists; i++ {
				s.active[i] = int(r.ue()) + 1
			}
		}
		for i := lists; i < 2; i++ {
			s.active[i] = 0
		}
		if s.active[0] > 16 || s.active[1] > 16 {
			return nil, nil, nil, errors.New("h264: more than 16 references in a list")
		}
	}
	for i := 0; i < lists; i++ {
		if !r.flag() {
			continue
		}
		for !r.over {
			op := r.ue()
			if op == 3 {
				break
			}
			if op > 2 || len(s.reorder[i]) > 32 {
				return nil, nil, nil, errors.New("h264: a bad reference list modification")
			}
			s.reorder[i] = append(s.reorder[i], mod{op: op, a: r.ue()})
		}
	}
	if pps.WeightedPred && s.Type == P || pps.WeightedBipred == 1 && s.Type == B {
		s.LumaDenom, s.ChromaDenom = r.ue(), 0
		if sps.ChromaFormat != 0 {
			s.ChromaDenom = r.ue()
		}
		if s.LumaDenom > 7 || s.ChromaDenom > 7 {
			return nil, nil, nil, errors.New("h264: a bad weight denominator")
		}
		for i := 0; i < lists; i++ {
			s.Weights[i] = make([]Weight, s.active[i])
			for j := range s.Weights[i] {
				w := &s.Weights[i][j]
				w.Weight = [3]int32{1 << s.LumaDenom, 1 << s.ChromaDenom, 1 << s.ChromaDenom}
				if r.flag() {
					w.Weight[0], w.Offset[0] = r.se(), r.se()
				}
				if sps.ChromaFormat != 0 && r.flag() {
					w.Weight[1], w.Offset[1] = r.se(), r.se()
					w.Weight[2], w.Offset[2] = r.se(), r.se()
				}
			}
		}
	}
	if s.refIDC != 0 {
		if idr {
			s.noOutputOfPrior, s.longTerm = r.flag(), r.flag()
		} else if s.adaptive = r.flag(); s.adaptive {
			for !r.over {
				m := mod{op: r.ue()}
				if m.op == 0 {
					break
				}
				if m.op > 6 || len(s.mmco) > 64 {
					return nil, nil, nil, errors.New("h264: a bad memory management operation")
				}
				if m.op != 5 {
					m.a = r.ue()
				}
				if m.op == 3 {
					m.b = r.ue()
				}
				s.mmco = append(s.mmco, m)
			}
		}
	}
	if pps.CABAC && s.Type != I {
		if s.CABACInit = r.ue(); s.CABACInit > 2 {
			return nil, nil, nil, errors.New("h264: a bad cabac_init_idc")
		}
	}
	s.QP = pps.InitQP + r.se()
	if pps.DeblockControl {
		if s.Deblock = r.ue(); s.Deblock > 2 {
			return nil, nil, nil, errors.New("h264: a bad deblocking mode")
		}
		if s.Deblock != 1 {
			s.Alpha, s.Beta = r.se(), r.se()
		}
	}
	if r.over {
		return nil, nil, nil, fmt.Errorf("slice header: %w", errShort)
	}
	if s.QP < -6*int32(sps.DepthLuma-8) || s.QP > 51 || s.Alpha < -6 || s.Alpha > 6 || s.Beta < -6 || s.Beta > 6 {
		return nil, nil, nil, errors.New("h264: slice header: a value is out of range")
	}
	s.HeaderEnd = r.pos
	return s, sps, pps, nil
}
