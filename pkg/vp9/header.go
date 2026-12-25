package vp9

import (
	"errors"
	"fmt"

	"godeep/pkg/h26x"
)

var errShort = fmt.Errorf("vp9: %w", h26x.ErrShort)

const (
	TXSelect = 4 // Header.TXMode; below, the largest transform, 4x4 to 32x32

	SingleReference   = 0 // Header.ReferenceMode
	CompoundReference = 1
	ReferenceSelect   = 2

	FilterSwitchable = 4 // Header.Filter; 0 regular, 1 smooth, 2 sharp, 3 bilinear
)

// Segmentation is kept from picture to picture.
type Segmentation struct {
	Enabled, UpdateMap, Temporal, UpdateData bool
	Absolute                                 bool
	TreeProbs                                [7]uint8
	PredProbs                                [3]uint8
	On                                       [8][4]bool // quantizer, loop filter, reference, skip
	Value                                    [8][4]int32
}

// Header is a picture's uncompressed header (6.2), with what the
// compressed one adds.
type Header struct {
	Profile       uint32
	Key           bool
	Show          bool
	Resilient     bool // error_resilient_mode
	IntraOnly     bool
	Depth         int
	Color         h26x.Color
	SubX, SubY    int  // 1 if the chroma has half as many columns, rows
	RGB           bool // the planes are green, blue and red
	Width, Height int
	SignBias      [3]bool // last, golden, altref
	HighPrecision bool
	Filter        uint32
	RefreshCtx    bool
	Parallel      bool // frame_parallel_decoding_mode: no adaptation
	Context       int

	Level, Sharpness uint32 // the loop filter's
	Deltas           bool
	RefDeltas        [4]int32
	ModeDeltas       [2]int32

	QIndex                       uint32
	DeltaYDC, DeltaUV, DeltaUVAC int32

	Seg Segmentation

	TileCols, TileRows int // log2

	TXMode, ReferenceMode uint32

	refresh uint32
	refs    [3]int
	reset   uint32
	size    int // of the header
	second  int // of the compressed one
	left    int // bits of it that weren't needed
}

// Intra reports whether no other picture is needed.
func (h *Header) Intra() bool { return h.Key || h.IntraOnly }

// Lossless reports whether the picture is coded without loss.
func (h *Header) Lossless() bool {
	return h.QIndex == 0 && h.DeltaYDC == 0 && h.DeltaUV == 0 && h.DeltaUVAC == 0
}

// Superblocks is the picture's size in blocks of 64x64.
func (h *Header) Superblocks() (w, h64 int) { return (h.Width + 63) / 64, (h.Height + 63) / 64 }

func signed(r *h26x.Bits, n int) int32 {
	v := int32(r.U(n))
	if r.Flag() {
		return -v
	}
	return v
}

// parseHeader reads the uncompressed header. prev is the last picture's,
// for what is kept; refs are the pictures that may be referred to.
// existing is the slot to show instead of decoding, or -1.
func parseHeader(b []byte, prev *Header, refs *[8]*Picture, allChroma bool) (h *Header, existing int, err error) {
	r := &h26x.Bits{B: b}
	h = &Header{Depth: 8, SubX: 1, SubY: 1}
	if r.U(2) != 2 {
		return nil, -1, errors.New("vp9: not a picture")
	}
	h.Profile = r.Bit()
	h.Profile |= r.Bit() << 1
	if h.Profile == 3 {
		r.Bit()
	}
	if r.Flag() {
		existing = int(r.U(3))
		if r.Over {
			return nil, -1, errShort
		}
		return nil, existing, nil
	}
	if h.Profile&1 != 0 && !allChroma {
		return nil, -1, fmt.Errorf("vp9: profile %d isn't 4:2:0", h.Profile)
	}
	h.Key = !r.Flag()
	h.Show = r.Flag()
	h.Resilient = r.Flag()
	sync := func() error {
		if r.U(24) != 0x498342 {
			return errors.New("vp9: no sync code")
		}
		return nil
	}
	color := func() error {
		if h.Profile >= 2 {
			h.Depth = 10 + 2*int(r.Bit())
		}
		space := r.U(3)
		if space == 7 {
			if h.Profile&1 == 0 {
				return errors.New("vp9: RGB isn't 4:2:0")
			}
			h.RGB, h.Color.Full, h.SubX, h.SubY = true, true, 0, 0
		} else {
			h.Color.Matrix = [8]uint8{0, 6, 1, 6, 7, 9}[space]
			h.Color.Full = r.Flag()
			if h.Profile&1 == 0 {
				return nil
			}
			if h.SubX, h.SubY = int(r.Bit()), int(r.Bit()); h.SubX&h.SubY == 1 {
				return errors.New("vp9: 4:2:0 in a profile for the others")
			}
		}
		if r.Flag() {
			return errors.New("vp9: a reserved bit is set")
		}
		return nil
	}
	size := func() {
		h.Width = int(r.U(16)) + 1
		h.Height = int(r.U(16)) + 1
	}
	render := func() {
		if r.Flag() {
			r.U(32)
		}
	}
	if h.Key {
		if err := errors.Join(sync(), color()); err != nil {
			return nil, -1, err
		}
		size()
		render()
		h.refresh = 0xff
	} else {
		if !h.Show {
			h.IntraOnly = r.Flag()
		}
		if !h.Resilient {
			h.reset = r.U(2)
		}
		if h.IntraOnly {
			if err := sync(); err != nil {
				return nil, -1, err
			}
			if h.Profile > 0 {
				if err := color(); err != nil {
					return nil, -1, err
				}
			}
			h.refresh = r.U(8)
			size()
			render()
		} else {
			h.refresh = r.U(8)
			for i := range h.refs {
				h.refs[i] = int(r.U(3))
				h.SignBias[i] = r.Flag()
			}
			for _, n := range h.refs {
				if r.Flag() {
					if refs[n] == nil {
						return nil, -1, errMissing
					}
					h.Width, h.Height = refs[n].Width, refs[n].Height
					break
				}
			}
			if h.Width == 0 {
				size()
			}
			render()
			h.HighPrecision = r.Flag()
			if r.Flag() {
				h.Filter = FilterSwitchable
			} else {
				h.Filter = [4]uint32{1, 0, 2, 3}[r.U(2)]
			}
			h.Depth, h.Color, h.SubX, h.SubY, h.RGB = prev.Depth, prev.Color, prev.SubX, prev.SubY, prev.RGB
		}
	}
	h.Parallel = true
	if !h.Resilient {
		h.RefreshCtx = r.Flag()
		h.Parallel = r.Flag()
	}
	h.Context = int(r.U(2))
	if h.Intra() || h.Resilient { // setup_past_independence
		h.RefDeltas = [4]int32{1, 0, -1, -1}
	} else {
		h.RefDeltas, h.ModeDeltas = prev.RefDeltas, prev.ModeDeltas
		h.Seg = prev.Seg
	}

	h.Level = r.U(6)
	h.Sharpness = r.U(3)
	if h.Deltas = r.Flag(); h.Deltas && r.Flag() {
		for i := range h.RefDeltas {
			if r.Flag() {
				h.RefDeltas[i] = signed(r, 6)
			}
		}
		for i := range h.ModeDeltas {
			if r.Flag() {
				h.ModeDeltas[i] = signed(r, 6)
			}
		}
	}

	h.QIndex = r.U(8)
	for _, d := range []*int32{&h.DeltaYDC, &h.DeltaUV, &h.DeltaUVAC} {
		if r.Flag() {
			*d = signed(r, 4)
		}
	}

	s := &h.Seg
	prob := func(coded bool) uint8 {
		if coded && r.Flag() {
			return uint8(r.U(8))
		}
		return 255
	}
	s.UpdateMap, s.Temporal, s.UpdateData = false, false, false
	if s.Enabled = r.Flag(); s.Enabled {
		if s.UpdateMap = r.Flag(); s.UpdateMap {
			for i := range s.TreeProbs {
				s.TreeProbs[i] = prob(true)
			}
			s.Temporal = r.Flag()
			for i := range s.PredProbs {
				s.PredProbs[i] = prob(s.Temporal)
			}
		}
		if s.UpdateData = r.Flag(); s.UpdateData {
			s.Absolute = r.Flag()
			for i := range s.On {
				for j, bits := range [4]int{8, 6, 2, 0} {
					s.Value[i][j] = 0
					if s.On[i][j] = r.Flag(); !s.On[i][j] {
						continue
					}
					s.Value[i][j] = int32(r.U(bits))
					if j < 2 && r.Flag() {
						s.Value[i][j] = -s.Value[i][j]
					}
				}
			}
		}
	}

	w, _ := h.Superblocks()
	for 64<<h.TileCols < w {
		h.TileCols++
	}
	for w>>(h.TileCols+1) >= 4 && r.Flag() {
		h.TileCols++
	}
	if h.TileRows = int(r.Bit()); h.TileRows != 0 {
		h.TileRows += int(r.Bit())
	}
	h.second = int(r.U(16))
	h.size = (r.Pos + 7) / 8
	switch {
	case r.Over || h.size+h.second > len(b):
		return nil, -1, errShort
	case h.second == 0:
		return nil, -1, errors.New("vp9: no compressed header")
	}
	return h, -1, nil
}
