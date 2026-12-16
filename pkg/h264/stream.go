// Package h264 takes apart H.264 (Annex B) streams for a hardware decoder:
// parameter sets, slice headers, picture order, reference lists and which
// pictures must be kept. It decodes no pixels. Progressive video only.
package h264

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"godeep/pkg/h26x"
)

const (
	unitSlice = 1
	unitIDR   = 5
	unitSPS   = 7
	unitPPS   = 8
)

var errRedundant = errors.New("a redundant slice")

// Picture is one picture of the stream, from its first slice until nothing
// refers to it and it was shown.
type Picture struct {
	Top, Bottom int32 // picture order counts
	Long        bool  // a long-term reference
	Data        any   // the decoder's own

	ref       bool
	waiting   bool // for output
	frameNum  uint32
	picNum    int32 // FrameNumWrap, or LongTermPicNum
	longIdx   uint32
	crop      [4]int
	depth     int
	w, h      int
	nonExist  bool
	afterMMC5 bool
}

// POC is the picture's place in display order.
func (p *Picture) POC() int32 { return min(p.Top, p.Bottom) }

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
}

// Stream follows one stream.
type Stream struct {
	// Decode decodes a picture. Its pixels, and those of its DPB, stay
	// wanted while Busy.
	Decode func(*Frame) error
	// Show takes pictures in display order.
	Show func(*Picture) error

	sps [32]*SPS
	pps [256]*PPS

	active  *SPS
	dpb     []*Picture // references, and pictures waiting to be shown
	cur     *Frame
	started bool // an IDR came

	prevRefFrameNum, prevFrameNum uint32
	prevFrameNumOffset            uint32
	prevPOCMSB, prevPOCLSB        int32
}

// Feed decodes whole access units (a picture's slices must not be spread
// over two calls). Pictures before the first IDR are skipped.
func (d *Stream) Feed(b []byte) error {
	for _, nal := range h26x.Split(b) {
		switch nal[0] & 31 {
		case unitSPS:
			if err := d.finish(); err != nil {
				return err
			}
			s, err := parseSPS(h26x.Unescape(nal[1:]))
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(s, d.sps[s.ID]) { // most are repeats
				d.sps[s.ID] = s
			}
		case unitPPS:
			if err := d.finish(); err != nil {
				return err
			}
			p, err := parsePPS(h26x.Unescape(nal[1:]), &d.sps)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(p, d.pps[p.ID]) {
				d.pps[p.ID] = p
			}
		case 2, 3, 4:
			return errors.New("h264: data partitioning isn't supported")
		case unitSlice, unitIDR:
			s, sps, pps, err := d.parseSlice(nal)
			if errors.Is(err, errRedundant) {
				continue
			}
			if err != nil {
				return err
			}
			if s.FirstMB == 0 {
				if err := d.finish(); err != nil {
					return err
				}
				if s.unitType == unitIDR {
					d.started = true
				}
				if !d.started {
					continue
				}
				if err := d.begin(s, sps, pps); err != nil {
					return err
				}
			} else if !d.started {
				continue
			} else if d.cur == nil {
				return errors.New("h264: a picture's first slice is missing")
			} else if pps != d.cur.PPS {
				return errors.New("h264: a picture whose slices use different parameter sets isn't supported")
			}
			if err := d.lists(s); err != nil {
				return err
			}
			d.cur.Slices = append(d.cur.Slices, s)
		}
	}
	return d.finish()
}

// Flush shows the pictures still held back.
func (d *Stream) Flush() error { return d.show(0) }

// Reset forgets every picture, for a jump in the stream; decoding goes on
// at the next IDR.
func (d *Stream) Reset() {
	for _, p := range d.dpb {
		p.ref, p.waiting = false, false
	}
	d.dpb, d.cur, d.started = nil, nil, false
}

// begin starts a picture: its order count and the references it has.
func (d *Stream) begin(s *Slice, sps *SPS, pps *PPS) error {
	idr := s.unitType == unitIDR
	if sps != d.active {
		if !idr {
			return errors.New("h264: the sequence parameters change within a sequence")
		}
		d.active = sps
	}
	if idr {
		for _, p := range d.dpb {
			p.ref = false
		}
		if err := d.show(0); err != nil {
			return err
		}
		d.prevRefFrameNum, d.prevFrameNum, d.prevFrameNumOffset = 0, 0, 0
	} else if s.frameNum != d.prevRefFrameNum {
		if err := d.fillGap(s, sps); err != nil {
			return err
		}
	}
	p := &Picture{frameNum: s.frameNum, crop: sps.Crop, w: sps.Width(), h: sps.Height(), depth: sps.DepthLuma}
	d.order(s, sps, p)
	f := &Frame{Picture: p, SPS: sps, PPS: pps, IDR: idr}
	for _, q := range d.dpb {
		if q.ref {
			f.DPB = append(f.DPB, q)
		}
	}
	if len(f.DPB) > 16 {
		return errors.New("h264: more than 16 reference pictures")
	}
	d.cur = f
	return nil
}

// fillGap handles missing frame numbers (8.2.5.2): pictures that were never
// sent still push old references out. Nothing may refer to them.
func (d *Stream) fillGap(s *Slice, sps *SPS) error {
	size := uint32(1) << sps.MaxFrameNumBits
	next := (d.prevRefFrameNum + 1) % size
	if s.frameNum == next {
		return nil
	}
	if !sps.GapsAllowed {
		return fmt.Errorf("h264: pictures are missing (frame number %d after %d)", s.frameNum, d.prevRefFrameNum)
	}
	if (s.frameNum-next)%size > 16 {
		next = (s.frameNum - 16) % size
	}
	for ; next != s.frameNum; next = (next + 1) % size {
		d.slide(next, sps)
		d.dpb = append(d.dpb, &Picture{ref: true, nonExist: true, frameNum: next})
		d.prevRefFrameNum = next
		if next < d.prevFrameNum {
			d.prevFrameNumOffset += size
		}
		d.prevFrameNum = next
	}
	return nil
}

// order computes the picture order counts (8.2.1).
func (d *Stream) order(s *Slice, sps *SPS, p *Picture) {
	idr := s.unitType == unitIDR
	if sps.POCType == 0 {
		if idr {
			d.prevPOCMSB, d.prevPOCLSB = 0, 0
		}
		size, lsb := int32(1)<<sps.MaxPOCLSBBits, int32(s.pocLSB)
		msb := d.prevPOCMSB
		if lsb < d.prevPOCLSB && d.prevPOCLSB-lsb >= size/2 {
			msb += size
		} else if lsb > d.prevPOCLSB && lsb-d.prevPOCLSB > size/2 {
			msb -= size
		}
		p.Top = msb + lsb
		p.Bottom = p.Top + s.deltaPOCBottom
		if s.refIDC != 0 {
			d.prevPOCMSB, d.prevPOCLSB = msb, lsb
		}
		return
	}
	offset := d.prevFrameNumOffset
	if idr {
		offset = 0
	} else if d.prevFrameNum > s.frameNum {
		offset += 1 << sps.MaxFrameNumBits
	}
	d.prevFrameNumOffset, d.prevFrameNum = offset, s.frameNum
	if sps.POCType == 2 {
		n := int32(2 * (offset + s.frameNum))
		if s.refIDC == 0 {
			n--
		}
		if idr {
			n = 0
		}
		p.Top, p.Bottom = n, n
		return
	}
	abs := int32(0)
	n := int32(len(sps.OffsetRef))
	if n != 0 {
		abs = int32(offset + s.frameNum)
	}
	if s.refIDC == 0 && abs > 0 {
		abs--
	}
	expected, cycle := int32(0), int32(0)
	for _, o := range sps.OffsetRef {
		cycle += o
	}
	if abs > 0 {
		expected = (abs - 1) / n * cycle
		for _, o := range sps.OffsetRef[:(abs-1)%n+1] {
			expected += o
		}
	}
	if s.refIDC == 0 {
		expected += sps.OffsetNonRef
	}
	p.Top = expected + s.deltaPOC[0]
	p.Bottom = p.Top + sps.OffsetTopBot + s.deltaPOC[1]
}

// lists builds the slice's reference lists (8.2.4).
func (d *Stream) lists(s *Slice) error {
	if s.Type == I {
		return nil
	}
	size := int32(1) << d.active.MaxFrameNumBits
	var short, long []*Picture
	for _, p := range d.cur.DPB {
		if p.Long {
			p.picNum = int32(p.longIdx)
			long = append(long, p)
			continue
		}
		p.picNum = int32(p.frameNum)
		if p.frameNum > s.frameNum {
			p.picNum -= size
		}
		short = append(short, p)
	}
	slices.SortFunc(long, func(a, b *Picture) int { return cmp.Compare(a.picNum, b.picNum) })
	var init [2][]*Picture
	if s.Type == P {
		slices.SortFunc(short, func(a, b *Picture) int { return cmp.Compare(b.picNum, a.picNum) })
		init[0] = append(short, long...)
	} else {
		var before, after []*Picture
		cur := d.cur.POC()
		for _, p := range short {
			if p.nonExist {
				continue
			}
			if p.POC() <= cur {
				before = append(before, p)
			} else {
				after = append(after, p)
			}
		}
		slices.SortFunc(before, func(a, b *Picture) int { return cmp.Compare(b.POC(), a.POC()) })
		slices.SortFunc(after, func(a, b *Picture) int { return cmp.Compare(a.POC(), b.POC()) })
		init[0] = slices.Concat(before, after, long)
		init[1] = slices.Concat(after, before, long)
		if len(init[1]) > 1 && slices.Equal(init[0], init[1]) {
			init[1][0], init[1][1] = init[1][1], init[1][0]
		}
	}
	for i := range s.Refs {
		n := s.active[i]
		if n == 0 {
			continue
		}
		l := make([]*Picture, n+1)
		copy(l[:n], init[i])
		pred := int32(s.frameNum)
		for at, m := range s.reorder[i] {
			if at >= n {
				return errors.New("h264: too many reference list modifications")
			}
			var pick *Picture
			if m.op == 2 {
				for _, p := range long {
					if p.longIdx == m.a {
						pick = p
					}
				}
			} else {
				if m.op == 0 {
					pred -= int32(m.a) + 1
				} else {
					pred += int32(m.a) + 1
				}
				pred = (pred%size + size) % size
				num := pred
				if num > int32(s.frameNum) {
					num -= size
				}
				for _, p := range short {
					if p.picNum == num {
						pick = p
					}
				}
			}
			if pick == nil {
				return errors.New("h264: a reference list names a picture that isn't there")
			}
			copy(l[at+1:], l[at:n])
			l[at] = pick
			to := at + 1
			for _, p := range l[at+1:] {
				if p != pick {
					l[to] = p
					if to++; to > n {
						break
					}
				}
			}
		}
		l = l[:n]
		for j, p := range l {
			if p == nil && j > 0 {
				l[j] = l[0] // an entry no block may use
			}
			if l[j] == nil || l[j].nonExist {
				return errors.New("h264: a reference picture is missing")
			}
		}
		s.Refs[i] = l
	}
	return nil
}

// slide drops the oldest short-term reference when the buffer is full
// (8.2.5.3).
func (d *Stream) slide(frameNum uint32, sps *SPS) {
	n := 0
	var oldest *Picture
	wrap := func(p *Picture) int32 {
		if p.frameNum > frameNum {
			return int32(p.frameNum) - 1<<sps.MaxFrameNumBits
		}
		return int32(p.frameNum)
	}
	for _, p := range d.dpb {
		if !p.ref {
			continue
		}
		n++
		if !p.Long && (oldest == nil || wrap(p) < wrap(oldest)) {
			oldest = p
		}
	}
	if n >= max(sps.MaxRefs, 1) && oldest != nil {
		oldest.ref = false
	}
}

// finish decodes the collected picture, then marks references (8.2.5) and
// shows what is due.
func (d *Stream) finish() error {
	f := d.cur
	if f == nil {
		return nil
	}
	d.cur = nil
	s, p := f.Slices[0], f.Picture
	p.waiting = true // Busy while it is decoded
	if err := d.Decode(f); err != nil {
		p.waiting = false
		return err
	}
	if s.refIDC != 0 {
		d.prevRefFrameNum = p.frameNum
		switch {
		case f.IDR:
			p.Long = s.longTerm
		case s.adaptive:
			d.manage(s, p)
		default:
			d.slide(p.frameNum, f.SPS)
		}
		p.ref = true
	}
	if p.afterMMC5 {
		waiting := d.show(0)
		if waiting != nil {
			return waiting
		}
	}
	d.dpb = append(d.dpb, p)
	return d.show(f.SPS.Reorder)
}

// manage does the memory management operations (8.2.5.4).
func (d *Stream) manage(s *Slice, cur *Picture) {
	size := int32(1) << d.active.MaxFrameNumBits
	dropLong := func(idx uint32) {
		for _, p := range d.dpb {
			if p.ref && p.Long && p.longIdx == idx {
				p.ref = false
			}
		}
	}
	short := func(diff uint32) *Picture {
		want := int32(s.frameNum) - int32(diff) - 1
		for _, p := range d.dpb {
			n := int32(p.frameNum)
			if p.frameNum > s.frameNum {
				n -= size
			}
			if p.ref && !p.Long && n == want {
				return p
			}
		}
		return nil
	}
	for _, m := range s.mmco {
		switch m.op {
		case 1:
			if p := short(m.a); p != nil {
				p.ref = false
			}
		case 2:
			dropLong(m.a)
		case 3:
			if p := short(m.a); p != nil {
				dropLong(m.b)
				p.Long, p.longIdx = true, m.b
			}
		case 4:
			for _, p := range d.dpb {
				if p.ref && p.Long && p.longIdx >= m.a {
					p.ref = false
				}
			}
		case 5:
			for _, p := range d.dpb {
				p.ref = false
			}
			low := cur.POC()
			cur.Top, cur.Bottom = cur.Top-low, cur.Bottom-low
			cur.frameNum, cur.afterMMC5 = 0, true
			d.prevRefFrameNum, d.prevFrameNum, d.prevFrameNumOffset = 0, 0, 0
			d.prevPOCMSB, d.prevPOCLSB = 0, cur.Top
		case 6:
			dropLong(m.a)
			cur.Long, cur.longIdx = true, m.a
		}
	}
}

// show shows pictures until at most keep wait, and forgets those nobody
// needs.
func (d *Stream) show(keep int) error {
	for {
		var first *Picture
		n := 0
		for _, p := range d.dpb {
			if p.waiting {
				if n++; first == nil || p.POC() < first.POC() {
					first = p
				}
			}
		}
		if n <= keep {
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
