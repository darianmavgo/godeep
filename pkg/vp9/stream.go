// Package vp9 takes apart VP9 streams for a hardware decoder: superframes,
// headers, the eight reference pictures, and the probabilities, which the
// software has to adapt after each picture. It decodes no pixels.
package vp9

import (
	"encoding/binary"
	"errors"
	"fmt"
)

var errMissing = errors.New("vp9: a reference picture is missing")

// Picture is one decoded picture.
type Picture struct {
	Width, Height, Depth int
	SubX, SubY           int // Header's
	Data                 any // the decoder's own

	slots int // reference slots it is in
	busy  bool
}

// Busy reports whether the picture's pixels are still needed.
func (p *Picture) Busy() bool { return p.slots > 0 || p.busy }

// Tile is a part of a picture, in 64x64 blocks; X1 and Y1 are outside.
type Tile struct {
	Offset, Size   int // in Frame.Data
	X0, Y0, X1, Y1 int
	Col            int
}

// Frame is one picture to decode.
type Frame struct {
	*Header
	Picture *Picture
	Probs   Probs
	Refs    [3]*Picture // last, golden and altref; nil in intra pictures
	Data    []byte
	Tiles   []Tile

	// PrevMotion allows the last picture's motion vectors as predictions.
	PrevMotion bool
	// ResetSegments forgets the last picture's segment map.
	ResetSegments bool

	// Adapt asks the decoder to fill Counts.
	Adapt  bool
	Counts Counts
}

// Stream follows one stream.
type Stream struct {
	// AllChroma allows profiles 1 and 3 too, whose chroma isn't 4:2:0.
	AllChroma bool
	// Decode decodes a picture. Its pixels, and those of its references,
	// stay wanted while Busy.
	Decode func(*Frame) error
	// Show takes pictures in display order.
	Show func(*Picture) error

	slots    [8]*Picture
	contexts [4]Probs
	last     *Header // of the picture decoded last
}

// Feed takes one packet of a container: a picture, or a superframe of
// several.
func (s *Stream) Feed(b []byte) error {
	frames, err := Split(b)
	if err != nil {
		return err
	}
	for _, f := range frames {
		if err := s.frame(f); err != nil {
			return err
		}
	}
	return nil
}

// Reset forgets everything; the stream goes on with a key picture.
func (s *Stream) Reset() {
	for i := range s.slots {
		s.put(i, nil)
	}
	s.last = nil
}

func (s *Stream) put(i int, p *Picture) {
	if s.slots[i] != nil {
		s.slots[i].slots--
	}
	if s.slots[i] = p; p != nil {
		p.slots++
	}
}

// Split takes a superframe apart (annex B).
func Split(b []byte) ([][]byte, error) {
	if len(b) == 0 {
		return nil, nil
	}
	marker := b[len(b)-1]
	n, size := int(marker&7)+1, int(marker>>3&3)+1
	index := 2 + n*size
	if marker&0xe0 != 0xc0 || len(b) < index || b[len(b)-index] != marker {
		return [][]byte{b}, nil
	}
	var out [][]byte
	at := b[len(b)-index+1:]
	b = b[:len(b)-index]
	for i := 0; i < n; i++ {
		l := 0
		for j := 0; j < size; j++ {
			l |= int(at[i*size+j]) << (8 * j)
		}
		if l > len(b) {
			return nil, errShort
		}
		if l > 0 {
			out = append(out, b[:l])
		}
		b = b[l:]
	}
	return out, nil
}

func (s *Stream) frame(b []byte) error {
	prev := s.last
	if prev == nil {
		prev = &Header{Depth: 8, SubX: 1, SubY: 1}
	}
	h, existing, err := parseHeader(b, prev, &s.slots, s.AllChroma)
	if s.last == nil && (err == errMissing || existing >= 0) {
		return nil // nothing to begin with
	}
	if err != nil {
		return err
	}
	if existing >= 0 {
		p := s.slots[existing]
		if p == nil {
			return errMissing
		}
		return s.Show(p)
	}
	if s.last == nil && !h.Key {
		return nil // nothing to begin with
	}
	f := &Frame{Header: h, Data: b, Picture: &Picture{Width: h.Width, Height: h.Height, Depth: h.Depth, SubX: h.SubX, SubY: h.SubY}}
	if !h.Intra() {
		for i, n := range h.refs {
			r := s.slots[n]
			if r == nil {
				return errMissing
			}
			if r.Depth != h.Depth || 2*h.Width < r.Width || 2*h.Height < r.Height || h.Width > 16*r.Width || h.Height > 16*r.Height {
				return fmt.Errorf("vp9: a picture of %dx%d, %d bits, can't refer to one of %dx%d, %d bits",
					h.Width, h.Height, h.Depth, r.Width, r.Height, r.Depth)
			}
			if r.SubX != h.SubX || r.SubY != h.SubY {
				return errors.New("vp9: a reference picture has other chroma")
			}
			f.Refs[i] = r
		}
	}

	// The probabilities to start from.
	context := h.Context
	if h.Intra() || h.Resilient {
		switch {
		case h.Key || h.Resilient || h.reset == 3:
			for i := range s.contexts {
				s.contexts[i] = defaultProbs
			}
		case h.reset == 2:
			s.contexts[context] = defaultProbs
		}
		context = 0
	}
	f.Probs = s.contexts[context]
	before := f.Probs
	if err := compressedHeader(b[h.size:h.size+h.second], h, &f.Probs); err != nil {
		return err
	}
	if err := f.tiles(); err != nil {
		return err
	}
	sameSize := s.last != nil && s.last.Width == h.Width && s.last.Height == h.Height
	f.PrevMotion = sameSize && !h.Resilient && !h.Intra() && s.last.Show && !s.last.Intra()
	f.ResetSegments = h.Seg.Enabled && (h.Intra() || h.Resilient || !sameSize)
	f.Adapt = h.RefreshCtx && !h.Parallel

	f.Picture.busy = true
	defer func() { f.Picture.busy = false }()
	if err := s.Decode(f); err != nil {
		return err
	}
	if h.RefreshCtx {
		p := f.Probs
		if f.Adapt {
			if p = before; h.Intra() { // adapted from the saved ones but for these
				p.TX8, p.TX16, p.TX32, p.Skip = f.Probs.TX8, f.Probs.TX16, f.Probs.TX32, f.Probs.Skip
			}
			p.adapt(&f.Counts, h, s.last != nil && s.last.Key)
		}
		s.contexts[context] = p
	}
	s.last = h
	for i := range s.slots {
		if h.refresh>>i&1 != 0 {
			s.put(i, f.Picture)
		}
	}
	if h.Show {
		return s.Show(f.Picture)
	}
	return nil
}

// tiles finds the tiles' data (6.4).
func (f *Frame) tiles() error {
	w, h := f.Superblocks()
	at := f.size + f.second
	rows, cols := 1<<f.TileRows, 1<<f.TileCols
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			n := len(f.Data) - at
			if y < rows-1 || x < cols-1 {
				if n < 4 {
					return errShort
				}
				size := binary.BigEndian.Uint32(f.Data[at:])
				at += 4
				if uint64(size) > uint64(n-4) {
					return errShort
				}
				n = int(size)
			}
			f.Tiles = append(f.Tiles, Tile{Offset: at, Size: n, Col: x,
				X0: x * w >> f.TileCols, X1: (x + 1) * w >> f.TileCols, Y0: y * h >> f.TileRows, Y1: (y + 1) * h >> f.TileRows})
			at += n
		}
	}
	return nil
}

// Packets takes an IVF file apart.
func Packets(b []byte) ([][]byte, error) {
	if len(b) < 32 || string(b[:4]) != "DKIF" || string(b[8:12]) != "VP90" {
		return nil, errors.New("vp9: not an IVF file of VP9")
	}
	var out [][]byte
	for b = b[32:]; len(b) > 0; {
		if len(b) < 12 {
			return nil, errShort
		}
		n := uint64(binary.LittleEndian.Uint32(b))
		if b = b[12:]; n > uint64(len(b)) {
			return nil, errShort
		}
		out = append(out, b[:n])
		b = b[n:]
	}
	return out, nil
}
