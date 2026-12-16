package h265

import (
	"errors"
	"fmt"
	"math/bits"

	"godeep/pkg/h26x"
)

// SliceType is slice_type.
type SliceType uint8

const (
	B SliceType = iota
	P
	I
)

// Weight is one reference's prediction weight: luma, Cb, Cr.
type Weight struct{ Weight, Offset [3]int32 }

// Slice is one slice segment's header (7.3.6). A dependent segment has the
// values of the slice it continues.
type Slice struct {
	NAL       []byte // the whole unit as it was in the stream
	Offset    int    // where its data begins there
	Entries   []int  // sizes of the data's parts but the last (tiles, WPP)
	Address   int    // the first CTB
	Dependent bool

	Type               SliceType
	Refs               [2][]*Picture
	SAOLuma, SAOChroma bool
	TMVP               bool
	MVDL1Zero          bool
	CABACInit          bool
	CollocatedL1       bool
	Collocated         int
	LumaDenom          uint32
	ChromaDenom        uint32
	Weights            [2][]Weight // nil without
	MaxMerge           int
	QP                 int32
	CbOffset, CrOffset int32
	DeblockOff         bool
	Beta, Tc           int32
	AcrossSlices       bool

	unit     uint8
	first    bool
	output   bool
	pocLSB   uint32
	short    refSet
	long     []longRef
	active   [2]int
	modified [2][]int // list_entry, nil without
}

type longRef struct {
	poc  int32 // the low bits, or all of it with msb
	msb  bool
	used bool
}

func log2up(n int) int { return bits.Len(uint(n - 1)) }

// parseSlice parses a slice segment; prev is the one before it in the
// picture.
func (d *Stream) parseSlice(nal []byte, prev *Slice) (*Slice, *SPS, *PPS, error) {
	r := &h26x.Bits{B: h26x.Unescape(nal[:min(len(nal), 64<<10)])}
	unit := uint8(r.U(16) >> 9 & 63)
	irap := unit >= unitBLA && unit <= unitLastIRAP
	idr := unit == unitIDR || unit == unitIDR+1
	first := r.Flag()
	if irap {
		r.Bit() // no_output_of_prior_pics: they are shown anyway
	}
	id := r.UE()
	if id > 63 || d.pps[id] == nil {
		return nil, nil, nil, fmt.Errorf("h265: a slice names PPS %d, which never came", id)
	}
	pps := d.pps[id]
	sps := d.sps[pps.SPS]
	if sps == nil {
		return nil, nil, nil, fmt.Errorf("h265: PPS %d names SPS %d, which never came", id, pps.SPS)
	}
	cw, ch := sps.CTBs()
	s := &Slice{}
	dependent, address := false, 0
	if !first {
		if pps.DependentSlices {
			dependent = r.Flag()
		}
		address = int(r.U(log2up(cw * ch)))
		if address >= cw*ch {
			return nil, nil, nil, errors.New("h265: a slice starts outside the picture")
		}
	}
	if dependent {
		if prev == nil {
			return nil, nil, nil, errors.New("h265: a dependent slice without the one it continues")
		}
		*s = *prev
	}
	s.NAL, s.unit, s.first, s.Dependent, s.Address, s.Entries = nal, unit, first, dependent, address, nil
	if !dependent {
		if err := s.independent(r, sps, pps, idr); err != nil {
			return nil, nil, nil, err
		}
	}
	var sizes []int
	if pps.Tiles || pps.WPP {
		n := r.UE()
		if n > 440 {
			return nil, nil, nil, errors.New("h265: too many entry points")
		}
		if n > 0 {
			w := int(r.UE()) + 1
			if w > 32 {
				return nil, nil, nil, errors.New("h265: bad entry points")
			}
			for ; n > 0; n-- {
				sizes = append(sizes, int(r.U(w))+1)
			}
		}
	}
	if pps.HeaderExtension {
		n := r.UE()
		if n > 256 {
			return nil, nil, nil, errors.New("h265: a bad slice header extension")
		}
		for ; n > 0; n-- {
			r.U(8)
		}
	}
	if r.Over {
		return nil, nil, nil, fmt.Errorf("h265: slice header: %w", h26x.ErrShort)
	}
	// byte_alignment: a one, then zeros
	s.Offset = h26x.RawOffset(nal, r.Pos/8+1)
	left := len(nal) - s.Offset
	for _, n := range sizes {
		if left -= n; left <= 0 {
			return nil, nil, nil, errors.New("h265: entry points past the slice's end")
		}
	}
	if left <= 0 {
		return nil, nil, nil, errors.New("h265: a slice without data")
	}
	s.Entries = sizes
	return s, sps, pps, nil
}

func (s *Slice) independent(r *h26x.Bits, sps *SPS, pps *PPS, idr bool) error {
	r.U(pps.ExtraBits)
	t := r.UE()
	if t > 2 {
		return errors.New("h265: a bad slice type")
	}
	s.Type = SliceType(t)
	s.output = true
	if pps.OutputFlag {
		s.output = r.Flag()
	}
	total := 0 // NumPicTotalCurr
	if !idr {
		s.pocLSB = r.U(sps.POCBits)
		if !r.Flag() {
			set, err := parseRefSet(r, len(sps.shortSets), sps.shortSets, true)
			if err != nil {
				return err
			}
			s.short = set
		} else {
			i := 0
			if len(sps.shortSets) > 1 {
				i = int(r.U(log2up(len(sps.shortSets))))
			}
			if i >= len(sps.shortSets) {
				return errors.New("h265: a slice names a reference picture set that isn't there")
			}
			s.short = sps.shortSets[i]
		}
		for _, u := range append(append([]bool(nil), s.short.usedBefore...), s.short.usedAfter...) {
			if u {
				total++
			}
		}
		if sps.LongTerm {
			nsps := 0
			if len(sps.longPOC) > 0 {
				nsps = int(r.UE())
			}
			n := nsps + int(r.UE())
			if nsps < 0 || n < nsps || n > 32 {
				return errors.New("h265: too many long-term references")
			}
			msb := int32(0)
			for i := 0; i < n; i++ {
				var l longRef
				if i < nsps {
					j := 0
					if len(sps.longPOC) > 1 {
						j = int(r.U(log2up(len(sps.longPOC))))
					}
					if j >= len(sps.longPOC) {
						return errors.New("h265: a bad long-term reference")
					}
					l.poc, l.used = int32(sps.longPOC[j]), sps.longUsed[j]
				} else {
					l.poc, l.used = int32(r.U(sps.POCBits)), r.Flag()
				}
				delta := int32(0)
				if l.msb = r.Flag(); l.msb {
					delta = int32(r.UE())
				}
				if i != 0 && i != nsps {
					delta += msb
				}
				msb = delta
				if l.msb {
					// made whole in references: relative to this picture
					l.poc -= delta<<sps.POCBits + int32(s.pocLSB)
				}
				if l.used {
					total++
				}
				s.long = append(s.long, l)
			}
		}
		if sps.TMVP {
			s.TMVP = r.Flag()
		}
	}
	if sps.SAO {
		s.SAOLuma = r.Flag()
		if sps.ChromaFormat != 0 {
			s.SAOChroma = r.Flag()
		}
	}
	if s.Type != I {
		lists := 1
		if s.Type == B {
			lists = 2
		}
		copy(s.active[:lists], pps.Refs[:])
		if r.Flag() {
			for i := 0; i < lists; i++ {
				s.active[i] = int(r.UE()) + 1
			}
		}
		if s.active[0] > 15 || s.active[1] > 15 || s.active[0] < 1 {
			return errors.New("h265: too many references in a list")
		}
		if total == 0 {
			return errors.New("h265: a predicted slice without references")
		}
		if pps.ListsModification && total > 1 {
			for i := 0; i < lists; i++ {
				if r.Flag() {
					s.modified[i] = make([]int, s.active[i])
					for j := range s.modified[i] {
						s.modified[i][j] = int(r.U(log2up(total)))
					}
				}
			}
		}
		if s.Type == B {
			s.MVDL1Zero = r.Flag()
		}
		if pps.CABACInit {
			s.CABACInit = r.Flag()
		}
		if s.TMVP {
			if s.Type == B {
				s.CollocatedL1 = !r.Flag()
			}
			n := s.active[0]
			if s.CollocatedL1 {
				n = s.active[1]
			}
			if n > 1 {
				if s.Collocated = int(r.UE()); s.Collocated >= n || s.Collocated < 0 {
					return errors.New("h265: a bad collocated picture")
				}
			}
		}
		if pps.WeightedPred && s.Type == P || pps.Bipred && s.Type == B {
			if err := s.weights(r, sps, lists); err != nil {
				return err
			}
		}
		if s.MaxMerge = 5 - int(r.UE()); s.MaxMerge < 1 || s.MaxMerge > 5 {
			return errors.New("h265: a bad number of merge candidates")
		}
	}
	s.QP = pps.InitQP + r.SE()
	if pps.SliceChromaOffsets {
		s.CbOffset, s.CrOffset = r.SE(), r.SE()
	}
	override := pps.DeblockOverride && r.Flag()
	s.DeblockOff, s.Beta, s.Tc = pps.DeblockOff, pps.Beta, pps.Tc
	if override {
		if s.DeblockOff = r.Flag(); !s.DeblockOff {
			s.Beta, s.Tc = r.SE(), r.SE()
		}
	}
	s.AcrossSlices = pps.AcrossSlices
	if pps.AcrossSlices && (s.SAOLuma || s.SAOChroma || !s.DeblockOff) {
		s.AcrossSlices = r.Flag()
	}
	if s.QP < -6*int32(sps.DepthLuma-8) || s.QP > 51 || s.Beta < -6 || s.Beta > 6 || s.Tc < -6 || s.Tc > 6 {
		return errors.New("h265: slice header: a value is out of range")
	}
	return nil
}

// weights is pred_weight_table (7.3.6.3).
func (s *Slice) weights(r *h26x.Bits, sps *SPS, lists int) error {
	s.LumaDenom = r.UE()
	denom := int32(s.LumaDenom)
	if sps.ChromaFormat != 0 {
		denom += r.SE()
	}
	if s.LumaDenom > 7 || denom < 0 || denom > 7 {
		return errors.New("h265: a bad weight denominator")
	}
	s.ChromaDenom = uint32(denom)
	for i := 0; i < lists; i++ {
		ws := make([]Weight, s.active[i])
		luma, chroma := make([]bool, len(ws)), make([]bool, len(ws))
		for j := range ws {
			luma[j] = r.Flag()
		}
		if sps.ChromaFormat != 0 {
			for j := range ws {
				chroma[j] = r.Flag()
			}
		}
		for j := range ws {
			ws[j].Weight = [3]int32{1 << s.LumaDenom, 1 << s.ChromaDenom, 1 << s.ChromaDenom}
			if luma[j] {
				ws[j].Weight[0] += r.SE()
				ws[j].Offset[0] = r.SE()
			}
			if chroma[j] {
				for c := 1; c < 3; c++ {
					ws[j].Weight[c] += r.SE()
					delta := r.SE()
					ws[j].Offset[c] = max(-128, min(127, 128+delta-128*ws[j].Weight[c]>>s.ChromaDenom)) // 7-56
				}
			}
		}
		s.Weights[i] = ws
	}
	return nil
}
