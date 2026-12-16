package h264

import (
	"errors"
	"fmt"

	"godeep/pkg/h26x"
)

// SPS is a sequence parameter set (7.3.2.1.1).
type SPS struct {
	Profile, Constraints, Level uint8
	ID                          uint32
	ChromaFormat                uint32 // 1: 4:2:0, 2: 4:2:2
	DepthLuma, DepthChroma      int    // bits per sample
	MaxFrameNumBits             int
	POCType                     uint32
	MaxPOCLSBBits               int
	DeltaPOCAlwaysZero          bool
	OffsetNonRef, OffsetTopBot  int32
	OffsetRef                   []int32
	MaxRefs                     int
	GapsAllowed                 bool
	MBWidth, MBHeight           int
	Direct8x8                   bool
	Crop                        [4]int // left, right, top, bottom, in luma samples
	Reorder                     int    // frames held back for reordering at most
	Lists                       *Lists // nil: flat
}

// Width and Height are the coded size; Size is what is to be shown.
func (s *SPS) Width() int  { return s.MBWidth * 16 }
func (s *SPS) Height() int { return s.MBHeight * 16 }
func (s *SPS) Size() (w, h int) {
	return s.Width() - s.Crop[0] - s.Crop[1], s.Height() - s.Crop[2] - s.Crop[3]
}

// PPS is a picture parameter set (7.3.2.2).
type PPS struct {
	ID, SPS            uint32
	CABAC, BottomPOC   bool
	Refs               [2]int // default active references per list
	WeightedPred       bool
	WeightedBipred     uint32
	InitQP             int32 // 26 and the offset
	CbOffset, CrOffset int32
	DeblockControl     bool
	ConstrainedIntra   bool
	RedundantPicCnt    bool
	Transform8x8       bool
	Lists              *Lists // nil: the SPS's
}

// Lists are scaling lists in raster order: 4x4 intra Y, Cb, Cr, inter Y,
// Cb, Cr, then 8x8 intra Y and inter Y.
type Lists struct {
	L4 [6][16]uint8
	L8 [2][64]uint8
}

var zigzag4 = [16]uint8{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}
var zigzag8 = func() (z [64]uint8) {
	x, y, up := 0, 0, true
	for i := range z {
		z[i] = uint8(y*8 + x)
		switch {
		case up && x == 7:
			y, up = y+1, false
		case up && y == 0:
			x, up = x+1, false
		case up:
			x, y = x+1, y-1
		case y == 7:
			x, up = x+1, true
		case x == 0:
			y, up = y+1, true
		default:
			x, y = x-1, y+1
		}
	}
	return z
}()

// The default lists (tables 7-3 and 7-4), in zigzag order.
var (
	default4 = [2][16]uint8{
		{6, 13, 13, 20, 20, 20, 28, 28, 28, 28, 32, 32, 32, 37, 37, 42},
		{10, 14, 14, 20, 20, 20, 24, 24, 24, 24, 27, 27, 27, 30, 30, 34}}
	default8 = [2][64]uint8{
		{6, 10, 10, 13, 11, 13, 16, 16, 16, 16, 18, 18, 18, 18, 18, 23, 23, 23, 23, 23, 23, 25, 25, 25, 25, 25, 25, 25, 27, 27, 27, 27,
			27, 27, 27, 27, 29, 29, 29, 29, 29, 29, 29, 31, 31, 31, 31, 31, 31, 33, 33, 33, 33, 33, 36, 36, 36, 36, 38, 38, 38, 40, 40, 42},
		{9, 13, 13, 15, 13, 15, 17, 17, 17, 17, 19, 19, 19, 19, 19, 21, 21, 21, 21, 21, 21, 22, 22, 22, 22, 22, 22, 22, 24, 24, 24, 24,
			24, 24, 24, 24, 25, 25, 25, 25, 25, 25, 25, 27, 27, 27, 27, 27, 27, 28, 28, 28, 28, 28, 30, 30, 30, 30, 32, 32, 32, 33, 33, 35}}
)

func raster(dst, list []uint8) {
	for i, v := range list {
		if len(list) == 16 {
			dst[zigzag4[i]] = v
		} else {
			dst[zigzag8[i]] = v
		}
	}
}

func defaultLists() *Lists {
	l := new(Lists)
	for i := range l.L4 {
		raster(l.L4[i][:], default4[i/3][:])
	}
	for i := range l.L8 {
		raster(l.L8[i][:], default8[i][:])
	}
	return l
}

func flatLists() *Lists {
	l := new(Lists)
	for i := range l.L4 {
		for j := range l.L4[i] {
			l.L4[i][j] = 16
		}
	}
	for i := range l.L8 {
		for j := range l.L8[i] {
			l.L8[i][j] = 16
		}
	}
	return l
}

// lists reads n scaling lists (7.3.2.1.1.1). fall is what a first list that
// isn't there falls back to; later ones fall back to the one before.
func lists(r *h26x.Bits, n int, fall *Lists) *Lists {
	l := *fall
	one := func(dst, prev []uint8, def []uint8) {
		if !r.Flag() {
			if prev != nil {
				copy(dst, prev)
			}
			return
		}
		last, next := int32(8), int32(8)
		list := make([]uint8, len(dst))
		for j := range list {
			if next != 0 {
				next = (last + r.SE() + 256) % 256
				if j == 0 && next == 0 {
					raster(dst, def)
					return
				}
			}
			if next != 0 {
				last = next
			}
			list[j] = uint8(last)
		}
		raster(dst, list)
	}
	for i := 0; i < n; i++ {
		if i < 6 {
			var prev []uint8
			if i%3 != 0 {
				prev = l.L4[i-1][:]
			}
			one(l.L4[i][:], prev, default4[i/3][:])
		} else if i < 8 {
			one(l.L8[i-6][:], nil, default8[i-6][:])
		} else {
			var chroma [64]uint8 // 4:4:4 only
			one(chroma[:], nil, default8[i%2][:])
		}
	}
	return &l
}

func parseSPS(b []byte) (*SPS, error) {
	r := &h26x.Bits{B: b}
	s := &SPS{ChromaFormat: 1, DepthLuma: 8, DepthChroma: 8}
	s.Profile, s.Constraints, s.Level = uint8(r.U(8)), uint8(r.U(8)), uint8(r.U(8))
	s.ID = r.UE()
	switch s.Profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		s.ChromaFormat = r.UE()
		if s.ChromaFormat == 3 {
			r.Bit()
		}
		s.DepthLuma, s.DepthChroma = 8+int(r.UE()), 8+int(r.UE())
		r.Bit() // lossless transform bypass
		if r.Flag() {
			n := 8
			if s.ChromaFormat == 3 {
				n = 12
			}
			s.Lists = lists(r, n, defaultLists())
		}
	}
	s.MaxFrameNumBits = int(r.UE()) + 4
	s.POCType = r.UE()
	switch s.POCType {
	case 0:
		s.MaxPOCLSBBits = int(r.UE()) + 4
	case 1:
		s.DeltaPOCAlwaysZero = r.Flag()
		s.OffsetNonRef, s.OffsetTopBot = r.SE(), r.SE()
		n := r.UE()
		if n > 255 {
			return nil, errors.New("h264: SPS: too many picture order offsets")
		}
		for ; n > 0; n-- {
			s.OffsetRef = append(s.OffsetRef, r.SE())
		}
	}
	s.MaxRefs = int(r.UE())
	s.GapsAllowed = r.Flag()
	s.MBWidth, s.MBHeight = int(r.UE())+1, int(r.UE())+1
	if !r.Flag() {
		return nil, errors.New("h264: interlaced video isn't supported")
	}
	s.Direct8x8 = r.Flag()
	if r.Flag() {
		for i := range s.Crop {
			s.Crop[i] = int(r.UE())
			if i < 2 && (s.ChromaFormat == 1 || s.ChromaFormat == 2) || i >= 2 && s.ChromaFormat == 1 {
				s.Crop[i] *= 2
			}
		}
	}
	if r.Over {
		return nil, fmt.Errorf("SPS: %w", h26x.ErrShort)
	}
	if s.ID > 31 || s.MaxFrameNumBits > 16 || s.MaxPOCLSBBits > 16 || s.POCType > 2 || s.MaxRefs > 16 ||
		s.MBWidth > 1024 || s.MBHeight > 1024 || s.DepthLuma > 14 || s.DepthChroma > 14 || s.ChromaFormat > 3 {
		return nil, errors.New("h264: SPS: a value is out of range")
	}
	if w, h := s.Size(); w <= 0 || h <= 0 || s.Crop[0] < 0 || s.Crop[1] < 0 || s.Crop[2] < 0 || s.Crop[3] < 0 {
		return nil, errors.New("h264: SPS: nothing is left after cropping")
	}
	s.Reorder = s.dpbFrames()
	if s.POCType == 2 {
		s.Reorder = 0
	}
	if r.Flag() {
		if n, ok := vui(r); ok {
			s.Reorder = min(n, 16)
		}
	}
	return s, nil
}

// dpbFrames is MaxDpbFrames (A.3.1).
func (s *SPS) dpbFrames() int {
	mbs := map[uint8]int{9: 396, 10: 396, 11: 900, 12: 2376, 13: 2376, 20: 2376, 21: 4752, 22: 8100, 30: 8100, 31: 18000, 32: 20480,
		40: 32768, 41: 32768, 42: 34816, 50: 110400, 51: 184320, 52: 184320, 60: 696320, 61: 696320, 62: 696320}[s.Level]
	if mbs == 0 {
		return 16
	}
	return max(min(mbs/(s.MBWidth*s.MBHeight), 16), s.MaxRefs, 1)
}

// vui reads the usability information for max_num_reorder_frames (E.1.1).
func vui(r *h26x.Bits) (reorder int, ok bool) {
	if r.Flag() && r.U(8) == 255 { // aspect ratio
		r.U(32)
	}
	if r.Flag() { // overscan
		r.Bit()
	}
	if r.Flag() { // video signal type
		r.U(4)
		if r.Flag() {
			r.U(24)
		}
	}
	if r.Flag() { // chroma location
		r.UE()
		r.UE()
	}
	if r.Flag() { // timing
		r.U(32)
		r.U(32)
		r.Bit()
	}
	hrd := func() bool {
		if !r.Flag() {
			return false
		}
		n := r.UE()
		r.U(8)
		for i := uint32(0); i <= n && i < 32; i++ {
			r.UE()
			r.UE()
			r.Bit()
		}
		r.U(20)
		return true
	}
	nal, vcl := hrd(), hrd()
	if nal || vcl {
		r.Bit()
	}
	r.Bit() // pic_struct_present
	if !r.Flag() {
		return 0, false
	}
	r.Bit()
	for i := 0; i < 4; i++ {
		r.UE()
	}
	n := int(r.UE())
	return n, !r.Over
}

// parsePPS reads a PPS; its scaling lists need the SPS it names.
func parsePPS(b []byte, sps *[32]*SPS) (*PPS, error) {
	r := &h26x.Bits{B: b}
	p := &PPS{ID: r.UE(), SPS: r.UE()}
	p.CABAC, p.BottomPOC = r.Flag(), r.Flag()
	if r.UE() != 0 {
		return nil, errors.New("h264: slice groups aren't supported")
	}
	p.Refs = [2]int{int(r.UE()) + 1, int(r.UE()) + 1}
	p.WeightedPred, p.WeightedBipred = r.Flag(), r.U(2)
	p.InitQP = 26 + r.SE()
	r.SE() // SP slices' QP
	p.CbOffset = r.SE()
	p.CrOffset = p.CbOffset
	p.DeblockControl, p.ConstrainedIntra, p.RedundantPicCnt = r.Flag(), r.Flag(), r.Flag()
	if r.Over {
		return nil, fmt.Errorf("PPS: %w", h26x.ErrShort)
	}
	if p.ID > 255 || p.SPS > 31 || p.Refs[0] > 32 || p.Refs[1] > 32 {
		return nil, errors.New("h264: PPS: a value is out of range")
	}
	if r.More() {
		p.Transform8x8 = r.Flag()
		if r.Flag() {
			s := sps[p.SPS]
			if s == nil {
				return nil, fmt.Errorf("h264: PPS %d: there is no SPS %d", p.ID, p.SPS)
			}
			n := 6
			if p.Transform8x8 {
				n += 2
				if s.ChromaFormat == 3 {
					n += 4
				}
			}
			fall := defaultLists()
			if s.Lists != nil {
				fall = s.Lists
			}
			p.Lists = lists(r, n, fall)
		}
		p.CrOffset = r.SE()
		if r.Over {
			return nil, fmt.Errorf("PPS: %w", h26x.ErrShort)
		}
	}
	return p, nil
}
