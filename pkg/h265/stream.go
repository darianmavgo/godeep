// Package h265 takes apart H.265 (Annex B) streams for a hardware decoder:
// parameter sets, slice headers, picture order, reference picture sets and
// lists, and which pictures must be kept. It decodes no pixels. Main and
// Main 10 streams; the first layer only.
package h265

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"godeep/pkg/h26x"
)

const (
	unitRADLN    = 6
	unitRASLN    = 8
	unitRASLR    = 9
	unitBLA      = 16
	unitIDR      = 19 // and 20
	unitCRA      = 21
	unitLastIRAP = 23
	unitSPS      = 33
	unitPPS      = 34
	unitEOS      = 36
	unitEOB      = 37
)

// Picture is one picture of the stream, from its first slice until nothing
// refers to it and it was shown.
type Picture struct {
	POC   int32
	Long  bool // a long-term reference
	Intra bool // no slice was predicted from other pictures
	Data  any  // the decoder's own

	ref     bool
	waiting bool // for output
	late    int  // pictures decoded since
}

// Busy reports whether the picture's pixels are still needed.
func (p *Picture) Busy() bool { return p.ref || p.waiting }

// Frame is one picture to decode.
type Frame struct {
	*Picture
	SPS    *SPS
	PPS    *PPS
	IDR    bool
	DPB    []*Picture // the references, at most 16
	Slices []*Slice

	cur [3][]*Picture // usable now: before, after, long-term
}

// Stream follows one stream.
type Stream struct {
	// Decode decodes a picture. Its pixels, and those of its DPB, stay
	// wanted while Busy.
	Decode func(*Frame) error
	// Show takes pictures in display order.
	Show func(*Picture) error

	sps [16]*SPS
	pps [64]*PPS

	active  *SPS
	dpb     []*Picture
	cur     *Frame
	last    *Slice // of cur
	started bool   // an IRAP picture came
	restart bool   // the next IRAP picture begins anew
	noRASL  bool   // leading pictures of the last IRAP refer to ones that never came
	skip    bool   // the picture being read is not decoded
	prevPOC int32  // of the last picture that counts for the order
}

// Feed decodes whole access units (a picture's slices must not be spread
// over two calls). Pictures before the first random access point are
// skipped.
func (d *Stream) Feed(b []byte) error {
	for _, nal := range h26x.Split(b) {
		if len(nal) < 3 || nal[0]&1 != 0 || nal[1]>>3 != 0 { // another layer
			continue
		}
		unit := nal[0] >> 1 & 63
		switch {
		case unit == unitSPS:
			if err := d.finish(); err != nil {
				return err
			}
			s, err := parseSPS(h26x.Unescape(nal[2:]))
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(s, d.sps[s.ID]) { // most are repeats
				d.sps[s.ID] = s
			}
		case unit == unitPPS:
			if err := d.finish(); err != nil {
				return err
			}
			p, err := parsePPS(h26x.Unescape(nal[2:]))
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(p, d.pps[p.ID]) {
				d.pps[p.ID] = p
			}
		case unit == unitEOS || unit == unitEOB:
			if err := d.finish(); err != nil {
				return err
			}
			d.restart = true
		case unit <= unitRASLR || unit >= unitBLA && unit <= unitCRA:
			if err := d.slice(nal); err != nil {
				return err
			}
		}
	}
	return d.finish()
}

func (d *Stream) slice(nal []byte) error {
	unit := nal[0] >> 1 & 63
	if nal[2]&0x80 != 0 { // a new picture
		if err := d.finish(); err != nil {
			return err
		}
		if unit >= unitBLA {
			d.started = true
		}
		d.skip = !d.started || d.noRASL && (unit == unitRASLN || unit == unitRASLR)
	}
	if d.skip || !d.started {
		return nil
	}
	s, sps, pps, err := d.parseSlice(nal, d.last)
	if err != nil {
		return err
	}
	if s.first {
		if err := d.begin(s, sps, pps); err != nil {
			return err
		}
	} else if d.cur == nil {
		return errors.New("h265: a picture's first slice is missing")
	} else if pps != d.cur.PPS {
		return errors.New("h265: a picture whose slices use different parameter sets isn't supported")
	}
	if !s.Dependent {
		if err := d.lists(s); err != nil {
			return err
		}
	}
	d.last = s
	d.cur.Slices = append(d.cur.Slices, s)
	d.cur.Intra = d.cur.Intra && s.Type == I
	return nil
}

// Flush shows the pictures still held back.
func (d *Stream) Flush() error { return d.show(nil) }

// Reset forgets every picture, for a jump in the stream; decoding goes on
// at the next random access point.
func (d *Stream) Reset() {
	for _, p := range d.dpb {
		p.ref, p.waiting = false, false
	}
	d.dpb, d.cur, d.last, d.started, d.restart = nil, nil, nil, false, false
}

// begin starts a picture: its order count (8.3.1) and its references.
func (d *Stream) begin(s *Slice, sps *SPS, pps *PPS) error {
	irap := s.unit >= unitBLA && s.unit <= unitLastIRAP
	idr := s.unit == unitIDR || s.unit == unitIDR+1
	anew := irap && (idr || s.unit < unitIDR || d.active == nil || d.restart)
	if sps != d.active {
		if !irap {
			return errors.New("h265: the sequence parameters change within a sequence")
		}
		anew = true
		d.active = sps
	}
	if irap {
		d.noRASL = anew
	}
	p := &Picture{Intra: true}
	if !idr {
		size, lsb := int32(1)<<sps.POCBits, int32(s.pocLSB)
		msb := int32(0)
		if !anew {
			prev := d.prevPOC & (size - 1)
			msb = d.prevPOC - prev
			if lsb < prev && prev-lsb >= size/2 {
				msb += size
			} else if lsb > prev && lsb-prev > size/2 {
				msb -= size
			}
		}
		p.POC = msb + lsb
	}
	if nal := s.NAL; nal[1]&7 == 1 && (s.unit >= unitBLA || s.unit&1 != 0 && s.unit < unitRADLN) {
		d.prevPOC = p.POC // of the lowest layer, a reference, and not a leading picture
	}
	if anew {
		d.restart = false
		for _, q := range d.dpb {
			q.ref = false
		}
		if err := d.show(nil); err != nil {
			return err
		}
	}
	f := &Frame{Picture: p, SPS: sps, PPS: pps, IDR: idr}
	if err := d.references(f, s); err != nil {
		return err
	}
	if err := d.show(sps); err != nil { // makes room as references went
		return err
	}
	p.waiting = s.output && !(d.noRASL && (s.unit == unitRASLN || s.unit == unitRASLR))
	d.cur, d.last = f, nil
	return nil
}

// references applies the picture's reference picture set (8.3.2): what
// isn't in it is no reference any more.
func (d *Stream) references(f *Frame, s *Slice) error {
	keep := map[*Picture]bool{}
	find := func(poc, mask int32) *Picture {
		for _, p := range d.dpb {
			if p.ref && p.POC&mask == poc&mask {
				return p
			}
		}
		return nil
	}
	add := func(p *Picture, set int, used bool) error {
		if p == nil {
			if used {
				return fmt.Errorf("h265: picture %d refers to one that is missing", f.POC)
			}
			return nil
		}
		if used {
			f.cur[set] = append(f.cur[set], p)
		}
		if !keep[p] {
			keep[p] = true
			f.DPB = append(f.DPB, p)
		}
		return nil
	}
	for _, l := range s.long {
		poc, mask := l.poc, int32(1)<<f.SPS.POCBits-1
		if l.msb {
			poc, mask = poc+f.POC, -1
		}
		p := find(poc, mask)
		if err := add(p, 2, l.used); err != nil {
			return err
		}
		if p != nil {
			p.Long = true
		}
	}
	for i, set := range [2][]int32{s.short.before, s.short.after} {
		for j, delta := range set {
			used := s.short.usedBefore
			if i == 1 {
				used = s.short.usedAfter
			}
			p := find(f.POC+delta, -1)
			if p != nil && p.Long {
				p = nil
			}
			if err := add(p, i, used[j]); err != nil {
				return err
			}
		}
	}
	if len(f.DPB) > 16 {
		return errors.New("h265: more than 16 reference pictures")
	}
	for _, p := range d.dpb {
		p.ref = keep[p]
	}
	return nil
}

// lists builds the slice's reference lists (8.3.4).
func (d *Stream) lists(s *Slice) error {
	if s.Type == I {
		return nil
	}
	c := d.cur.cur
	for i, order := range [2][]*Picture{slices.Concat(c[0], c[1], c[2]), slices.Concat(c[1], c[0], c[2])} {
		if s.active[i] == 0 {
			continue
		}
		if len(order) == 0 {
			return errors.New("h265: a predicted slice without references")
		}
		l := make([]*Picture, s.active[i])
		for j := range l {
			at := j % len(order)
			if m := s.modified[i]; m != nil {
				at = m[j]
			}
			if at >= len(order) {
				return errors.New("h265: a reference list names a picture that isn't there")
			}
			l[j] = order[at]
		}
		s.Refs[i] = l
	}
	return nil
}

// finish decodes the collected picture and shows what is due.
func (d *Stream) finish() error {
	f := d.cur
	if f == nil {
		return nil
	}
	d.cur, d.last = nil, nil
	if len(f.Slices) == 0 {
		return errors.New("h265: a picture without slices")
	}
	f.ref = true
	if err := d.Decode(f); err != nil {
		f.ref, f.waiting = false, false
		return err
	}
	for _, p := range d.dpb {
		if p.waiting && f.waiting {
			p.late++
		}
	}
	d.dpb = append(d.dpb, f.Picture)
	return d.show(f.SPS)
}

// show shows pictures until no more wait than s allows (C.5.2), all of
// them without s, and forgets those nobody needs.
func (d *Stream) show(s *SPS) error {
	for {
		var first *Picture
		n, late := 0, false
		for _, p := range d.dpb {
			if p.waiting {
				if n++; first == nil || p.POC < first.POC {
					first = p
				}
				late = late || s != nil && s.Latency > 0 && p.late >= s.Latency
			}
		}
		if n == 0 || s != nil && n <= s.Reorder && !late {
			break
		}
		err := d.Show(first)
		first.waiting = false
		if err != nil {
			return err
		}
	}
	d.dpb = slices.DeleteFunc(d.dpb, func(p *Picture) bool { return !p.Busy() })
	return nil
}
