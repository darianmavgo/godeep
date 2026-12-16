package h265

import (
	"errors"
	"fmt"

	"godeep/pkg/h26x"
)

// SPS is a sequence parameter set (7.3.2.2).
type SPS struct {
	ID                     uint32
	Profile                uint8
	ChromaFormat           uint32
	Width, Height          int    // coded
	Crop                   [4]int // left, right, top, bottom, in luma samples
	DepthLuma, DepthChroma int
	POCBits                int
	Reorder, Latency       int // of the highest layer; Latency 0: no limit
	MaxDPB                 int
	MinCB, DiffCB          int // log2 of the smallest coding block, and how much more the largest is
	MinTB, DiffTB          int
	DepthInter, DepthIntra int // transform hierarchy
	Scaling                bool
	Lists                  *Lists // what applies unless the PPS has some
	AMP, SAO               bool
	PCM                    bool
	PCMLuma, PCMChroma     int // bits
	MinPCM, DiffPCM        int
	PCMLoopFilterOff       bool
	LongTerm, TMVP         bool
	StrongIntra            bool
	Color                  h26x.Color
	shortSets              []refSet
	longPOC                []uint32
	longUsed               []bool
}

// Size is what is to be shown.
func (s *SPS) Size() (w, h int) {
	return s.Width - s.Crop[0] - s.Crop[1], s.Height - s.Crop[2] - s.Crop[3]
}

// CTB is the coding tree block size, CTBs the picture's size in them.
func (s *SPS) CTB() int { return 1 << (s.MinCB + s.DiffCB) }
func (s *SPS) CTBs() (w, h int) {
	c := s.CTB()
	return (s.Width + c - 1) / c, (s.Height + c - 1) / c
}

// PPS is a picture parameter set (7.3.2.3).
type PPS struct {
	ID, SPS               uint32
	DependentSlices       bool
	OutputFlag            bool
	ExtraBits             int
	SignHiding, CABACInit bool
	Refs                  [2]int
	InitQP                int32
	ConstrainedIntra      bool
	TransformSkip         bool
	CuQPDelta             bool
	CuQPDeltaDepth        int
	CbOffset, CrOffset    int32
	SliceChromaOffsets    bool
	WeightedPred, Bipred  bool
	TransquantBypass      bool
	Tiles, WPP            bool
	Cols, Rows            []int // tile sizes in CTBs; nil when uniform or without tiles
	NumCols, NumRows      int
	AcrossTiles           bool
	AcrossSlices          bool
	DeblockOverride       bool
	DeblockOff            bool
	Beta, Tc              int32
	Lists                 *Lists
	ListsModification     bool
	MergeLevel            int
	HeaderExtension       bool
}

// Tiles returns the tile boundaries in CTBs, beginning with 0.
func (p *PPS) Bounds(s *SPS) (cols, rows []int) {
	w, h := s.CTBs()
	cut := func(n, size int, given []int) []int {
		b := []int{0}
		for i := 0; i < n; i++ {
			if given == nil {
				b = append(b, (i+1)*size/n)
			} else if i < n-1 {
				b = append(b, b[i]+given[i])
			} else {
				b = append(b, size)
			}
		}
		return b
	}
	return cut(p.NumCols, w, p.Cols), cut(p.NumRows, h, p.Rows)
}

// Lists are the scaling lists in raster order.
type Lists struct {
	L4      [6][16]uint8
	L8, L16 [6][64]uint8
	L32     [2][64]uint8
	DC16    [6]uint8
	DC32    [2]uint8
}

// The default 8x8 lists (table 7-6), in diagonal scan order.
var default8 = [2][64]uint8{
	{16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 17, 16, 17, 16, 17, 18, 17, 18, 18, 17, 18, 21, 19, 20, 21, 20, 19, 21, 24, 22, 22, 24,
		24, 22, 22, 24, 25, 25, 27, 30, 27, 25, 25, 29, 31, 35, 35, 31, 29, 36, 41, 44, 41, 36, 47, 54, 54, 47, 65, 70, 65, 88, 88, 115},
	{16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 17, 17, 17, 17, 17, 18, 18, 18, 18, 18, 18, 20, 20, 20, 20, 20, 20, 20, 24, 24, 24, 24,
		24, 24, 24, 24, 25, 25, 25, 25, 25, 25, 25, 28, 28, 28, 28, 28, 28, 33, 33, 33, 33, 33, 41, 41, 41, 41, 54, 54, 54, 71, 71, 91},
}

// diagonal is the up-right diagonal scan (6.5.3) as raster positions.
func diagonal(n int) []uint8 {
	var out []uint8
	for d := 0; d < 2*n-1; d++ {
		for x := 0; x <= d; x++ {
			if y := d - x; x < n && y < n {
				out = append(out, uint8(y*n+x))
			}
		}
	}
	return out
}

var diag4, diag8 = diagonal(4), diagonal(8)

// list returns where list id of a size lies, and its DC value (nil for the
// small ones).
func (l *Lists) list(size, id int) ([]uint8, *uint8) {
	switch size {
	case 0:
		return l.L4[id][:], nil
	case 1:
		return l.L8[id][:], nil
	case 2:
		return l.L16[id][:], &l.DC16[id]
	}
	return l.L32[id/3][:], &l.DC32[id/3]
}

func (l *Lists) setDefault(size, id int) {
	dst, dc := l.list(size, id)
	if size == 0 {
		for i := range dst {
			dst[i] = 16
		}
		return
	}
	for i, v := range default8[id/3] {
		dst[diag8[i]] = v
	}
	if dc != nil {
		*dc = 16
	}
}

func defaultLists() *Lists {
	l := new(Lists)
	for size := 0; size < 4; size++ {
		for id := 0; id < 6; id++ {
			l.setDefault(size, id)
		}
	}
	return l
}

// parseLists is scaling_list_data (7.3.4).
func parseLists(r *h26x.Bits) (*Lists, error) {
	l := new(Lists)
	for size := 0; size < 4; size++ {
		step := 1
		if size == 3 {
			step = 3
		}
		for id := 0; id < 6; id += step {
			dst, dc := l.list(size, id)
			if !r.Flag() {
				delta := int(r.UE()) * step
				if delta == 0 {
					l.setDefault(size, id)
					continue
				}
				if delta < 0 || delta > id {
					return nil, errors.New("h265: a scaling list refers to none")
				}
				from, fromDC := l.list(size, id-delta)
				copy(dst, from)
				if dc != nil {
					*dc = *fromDC
				}
				continue
			}
			next := int32(8)
			if dc != nil {
				next = 8 + r.SE()
				*dc = uint8(next)
			}
			scan := diag8
			if size == 0 {
				scan = diag4
			}
			for _, at := range scan {
				next = (next + r.SE() + 256) % 256
				dst[at] = uint8(next)
			}
		}
	}
	return l, nil
}

// refSet is a short-term reference picture set (7.4.8): differences in
// picture order count, earlier pictures first by distance, then later ones.
type refSet struct {
	before, after         []int32
	usedBefore, usedAfter []bool
}

// parseRefSet is st_ref_pic_set (7.3.7); idx is len(sets) in a slice header.
func parseRefSet(r *h26x.Bits, idx int, sets []refSet, inSlice bool) (refSet, error) {
	var s refSet
	bad := errors.New("h265: a bad reference picture set")
	if idx != 0 && r.Flag() {
		back := 1
		if inSlice {
			back = int(r.UE()) + 1
		}
		if back > idx || back < 1 {
			return s, bad
		}
		ref := sets[idx-back]
		sign := r.Bit()
		delta := int32(r.UE()) + 1
		if sign != 0 {
			delta = -delta
		}
		n := len(ref.before) + len(ref.after)
		used, use := make([]bool, n+1), make([]bool, n+1)
		for j := range used {
			use[j] = true
			if used[j] = r.Flag(); !used[j] {
				use[j] = r.Flag()
			}
		}
		// equations 7-61 and 7-62
		nb := len(ref.before)
		addB := func(d int32, j int) {
			if d < 0 && use[j] {
				s.before, s.usedBefore = append(s.before, d), append(s.usedBefore, used[j])
			}
		}
		addA := func(d int32, j int) {
			if d > 0 && use[j] {
				s.after, s.usedAfter = append(s.after, d), append(s.usedAfter, used[j])
			}
		}
		for i := len(ref.after) - 1; i >= 0; i-- {
			addB(ref.after[i]+delta, nb+i)
		}
		addB(delta, n)
		for i := range ref.before {
			addB(ref.before[i]+delta, i)
		}
		for i := nb - 1; i >= 0; i-- {
			addA(ref.before[i]+delta, i)
		}
		addA(delta, n)
		for i := range ref.after {
			addA(ref.after[i]+delta, nb+i)
		}
	} else {
		nb, na := r.UE(), r.UE()
		if nb > 16 || na > 16 || nb+na > 16 {
			return s, bad
		}
		at := int32(0)
		for ; nb > 0; nb-- {
			at -= int32(r.UE()) + 1
			s.before, s.usedBefore = append(s.before, at), append(s.usedBefore, r.Flag())
		}
		at = 0
		for ; na > 0; na-- {
			at += int32(r.UE()) + 1
			s.after, s.usedAfter = append(s.after, at), append(s.usedAfter, r.Flag())
		}
	}
	if len(s.before)+len(s.after) > 16 {
		return s, bad
	}
	return s, nil
}

func parseSPS(b []byte) (*SPS, error) {
	r := &h26x.Bits{B: b}
	s := &SPS{}
	r.U(4)
	layers := int(r.U(3)) // beyond the first
	r.Bit()
	// profile_tier_level (7.3.3)
	s.Profile = uint8(r.U(8) & 31)
	compat := r.U(32)
	r.U(32)
	r.U(16)
	r.U(8) // level
	var sub [8][2]bool
	for i := 0; i < layers; i++ {
		sub[i] = [2]bool{r.Flag(), r.Flag()}
	}
	if layers > 0 {
		r.U(2 * (8 - layers))
	}
	for i := 0; i < layers; i++ {
		if sub[i][0] {
			r.U(32)
			r.U(32)
			r.U(24)
		}
		if sub[i][1] {
			r.U(8)
		}
	}
	if s.Profile > 3 && compat>>28&7 == 0 { // bits 1, 2 and 3 from the top
		return nil, fmt.Errorf("h265: profile %d isn't supported", s.Profile)
	}
	s.ID = r.UE()
	s.ChromaFormat = r.UE()
	if s.ChromaFormat == 3 {
		r.Bit()
	}
	s.Width, s.Height = int(r.UE()), int(r.UE())
	if r.Flag() {
		for i := range s.Crop {
			s.Crop[i] = int(r.UE())
			if i < 2 && (s.ChromaFormat == 1 || s.ChromaFormat == 2) || i >= 2 && s.ChromaFormat == 1 {
				s.Crop[i] *= 2
			}
		}
	}
	s.DepthLuma, s.DepthChroma = 8+int(r.UE()), 8+int(r.UE())
	s.POCBits = int(r.UE()) + 4
	from := layers
	if r.Flag() {
		from = 0
	}
	for i := from; i <= layers; i++ { // the last is the highest layer
		s.MaxDPB, s.Reorder, s.Latency = int(r.UE())+1, int(r.UE()), int(r.UE())
	}
	if s.Latency > 0 {
		s.Latency += s.Reorder - 1
	}
	s.MinCB, s.DiffCB = int(r.UE())+3, int(r.UE())
	s.MinTB, s.DiffTB = int(r.UE())+2, int(r.UE())
	s.DepthInter, s.DepthIntra = int(r.UE()), int(r.UE())
	if r.Over || s.ID > 15 || s.ChromaFormat > 3 || s.Width < 8 || s.Height < 8 || s.Width > 16384 || s.Height > 16384 ||
		s.DepthLuma > 16 || s.DepthChroma > 16 || s.POCBits > 16 || s.MinCB > 6 || s.MinCB+s.DiffCB > 6 || s.MinCB+s.DiffCB < 4 ||
		s.MinTB > 5 || s.MinTB+s.DiffTB > 5 || s.DepthInter > 4 || s.DepthIntra > 4 || s.Reorder > 16 || s.MaxDPB > 16 || s.Latency < 0 {
		return nil, errors.New("h265: SPS: a value is out of range")
	}
	if w, h := s.Size(); w <= 0 || h <= 0 || s.Crop[0] < 0 || s.Crop[1] < 0 || s.Crop[2] < 0 || s.Crop[3] < 0 {
		return nil, errors.New("h265: SPS: nothing is left after cropping")
	}
	var err error
	if s.Scaling = r.Flag(); s.Scaling {
		s.Lists = defaultLists()
		if r.Flag() {
			if s.Lists, err = parseLists(r); err != nil {
				return nil, err
			}
		}
	}
	s.AMP, s.SAO, s.PCM = r.Flag(), r.Flag(), r.Flag()
	if s.PCM {
		s.PCMLuma, s.PCMChroma = int(r.U(4))+1, int(r.U(4))+1
		s.MinPCM, s.DiffPCM = int(r.UE())+3, int(r.UE())
		s.PCMLoopFilterOff = r.Flag()
		if s.MinPCM > 5 || s.MinPCM+s.DiffPCM > 5 {
			return nil, errors.New("h265: SPS: a bad PCM block size")
		}
	}
	n := r.UE()
	if n > 64 {
		return nil, errors.New("h265: SPS: too many reference picture sets")
	}
	for i := 0; i < int(n); i++ {
		set, err := parseRefSet(r, i, s.shortSets, false)
		if err != nil {
			return nil, err
		}
		s.shortSets = append(s.shortSets, set)
	}
	if s.LongTerm = r.Flag(); s.LongTerm {
		n := r.UE()
		if n > 32 {
			return nil, errors.New("h265: SPS: too many long-term references")
		}
		for ; n > 0; n-- {
			s.longPOC, s.longUsed = append(s.longPOC, r.U(s.POCBits)), append(s.longUsed, r.Flag())
		}
	}
	s.TMVP, s.StrongIntra = r.Flag(), r.Flag()
	if r.Over {
		return nil, fmt.Errorf("h265: SPS: %w", h26x.ErrShort)
	}
	// Of what follows only the colours matter in the profiles taken here.
	if r.Flag() {
		s.Color = h26x.VideoSignal(r)
	}
	return s, nil
}

func parsePPS(b []byte) (*PPS, error) {
	r := &h26x.Bits{B: b}
	p := &PPS{ID: r.UE(), SPS: r.UE(), NumCols: 1, NumRows: 1, AcrossTiles: true}
	p.DependentSlices, p.OutputFlag = r.Flag(), r.Flag()
	p.ExtraBits = int(r.U(3))
	p.SignHiding, p.CABACInit = r.Flag(), r.Flag()
	p.Refs = [2]int{int(r.UE()) + 1, int(r.UE()) + 1}
	p.InitQP = 26 + r.SE()
	p.ConstrainedIntra, p.TransformSkip = r.Flag(), r.Flag()
	if p.CuQPDelta = r.Flag(); p.CuQPDelta {
		p.CuQPDeltaDepth = int(r.UE())
	}
	p.CbOffset, p.CrOffset = r.SE(), r.SE()
	p.SliceChromaOffsets = r.Flag()
	p.WeightedPred, p.Bipred = r.Flag(), r.Flag()
	p.TransquantBypass = r.Flag()
	p.Tiles, p.WPP = r.Flag(), r.Flag()
	if r.Over || p.ID > 63 || p.SPS > 15 || p.Refs[0] > 15 || p.Refs[1] > 15 || p.CuQPDeltaDepth > 3 {
		return nil, errors.New("h265: PPS: a value is out of range")
	}
	if p.Tiles {
		p.NumCols, p.NumRows = int(r.UE())+1, int(r.UE())+1
		if p.NumCols > 20 || p.NumRows > 22 || p.NumCols < 1 || p.NumRows < 1 {
			return nil, errors.New("h265: PPS: too many tiles")
		}
		if !r.Flag() {
			p.Cols, p.Rows = make([]int, p.NumCols-1), make([]int, p.NumRows-1)
			for i := range p.Cols {
				p.Cols[i] = int(r.UE()) + 1
			}
			for i := range p.Rows {
				p.Rows[i] = int(r.UE()) + 1
			}
		}
		p.AcrossTiles = r.Flag()
	}
	p.AcrossSlices = r.Flag()
	if r.Flag() {
		p.DeblockOverride, p.DeblockOff = r.Flag(), r.Flag()
		if !p.DeblockOff {
			p.Beta, p.Tc = r.SE(), r.SE()
		}
	}
	if r.Flag() {
		var err error
		if p.Lists, err = parseLists(r); err != nil {
			return nil, err
		}
	}
	p.ListsModification = r.Flag()
	p.MergeLevel = int(r.UE()) + 2
	p.HeaderExtension = r.Flag()
	if r.Flag() {
		ext := r.U(8)
		if ext&0x80 != 0 {
			return nil, errors.New("h265: range extensions aren't supported")
		}
	}
	if r.Over || p.MergeLevel > 6 || p.Beta < -6 || p.Beta > 6 || p.Tc < -6 || p.Tc > 6 {
		return nil, errors.New("h265: PPS: a value is out of range")
	}
	return p, nil
}
