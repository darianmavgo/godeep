package soft

import (
	"encoding/binary"
	"math/bits"
)

// reader is the arithmetic decoder (9.2) of a tile. Past the end of its
// data come zeros, and over tells.
type reader struct {
	b     []byte
	pos   int    // of the next byte; may be past the end
	value uint64 // the next bits, from the top
	have  int    // how many of them count
	rng   uint32 // 128 to 255
}

// norm is how far a range is from 128.
var norm = func() (t [256]uint8) {
	for i := range t {
		t[i] = uint8(bits.LeadingZeros8(uint8(i | 1)))
	}
	return t
}()

// start reports whether the data begins as it should.
func (r *reader) start(b []byte) bool {
	*r = reader{b: b, rng: 255}
	return len(b) > 0 && r.bit(128) == 0
}

// over reports whether more was read than there is.
func (r *reader) over() bool { return 8*r.pos-r.have > 8*len(r.b) }

// fill makes have at least 57: enough for seven bits, with the eight that
// each looks at.
func (r *reader) fill() {
	if r.pos+8 <= len(r.b) {
		r.value |= binary.BigEndian.Uint64(r.b[r.pos:]) >> r.have
		n := (64 - r.have) >> 3
		r.pos += n
		r.have += 8 * n
		return
	}
	for r.have <= 56 {
		if r.pos < len(r.b) {
			r.value |= uint64(r.b[r.pos]) << (56 - r.have)
		}
		r.pos++
		r.have += 8
	}
}

// bit reads a bit that is 0 with probability p/256.
func (r *reader) bit(p uint8) int {
	if r.have < 16 {
		r.fill()
	}
	split := 1 + (r.rng-1)*uint32(p)>>8
	top := uint64(split) << 56
	bit := 0
	if r.value >= top {
		split = r.rng - split
		r.value -= top
		bit = 1
	}
	n := norm[uint8(split)]
	r.rng = split << (n & 7)
	r.value <<= n & 7
	r.have -= int(n)
	return bit
}

func (r *reader) bits(p []uint8) int {
	v := 0
	for _, p := range p {
		v = v<<1 | r.bit(p)
	}
	return v
}

// A tree's node is two children: another node, or ^symbol.
type tree [][2]int8

var (
	treeThree   = tree{{^0, 1}, {^1, ^2}}
	treeFour    = tree{{^0, 1}, {^1, 2}, {^2, ^3}}
	treeInter   = tree{{^2, 1}, {^0, 2}, {^1, ^3}}
	treeIntra   = tree{{^0, 1}, {^9, 2}, {^1, 3}, {4, 6}, {^2, 5}, {^4, ^5}, {^3, 7}, {^8, 8}, {^6, ^7}}
	treeClass   = tree{{^0, 1}, {^1, 2}, {3, 4}, {^2, ^3}, {5, 6}, {^4, ^5}, {^6, 7}, {8, 9}, {^7, ^8}, {^9, ^10}}
	treeSegment = tree{{1, 2}, {3, 4}, {5, 6}, {^0, ^1}, {^2, ^3}, {^4, ^5}, {^6, ^7}}
)

func (r *reader) symbol(t tree, p []uint8) int {
	n := 0
	for {
		c := t[n][r.bit(p[n])]
		if c < 0 {
			return int(^c)
		}
		n = int(c)
	}
}

// scan is an order of coefficients: where each is, and its two neighbours
// that were read before.
type scan struct {
	at   [1024]uint16
	near [1024][2]uint16
}

// scans by transform size and type: DCT both ways, ADST down, ADST across,
// ADST both ways.
var scans = func() (t [4][4]*scan) {
	const both, up, left = 0, 1, 2
	build := func(order []uint16, n int, use int) *scan {
		s := &scan{}
		copy(s.at[:], order)
		for i, at := range order {
			if i == 0 {
				continue
			}
			x, y := int(at)%n, int(at)/n
			above, before := at-uint16(n), at-1
			switch {
			case y == 0 || use == left && x > 0:
				above = before
			case x == 0 || use == up:
				before = above
			}
			s.near[i] = [2]uint16{above, before}
		}
		return s
	}
	for i, o := range [3][3][]uint16{{default4[:], row4[:], col4[:]}, {default8[:], row8[:], col8[:]}, {default16[:], row16[:], col16[:]}} {
		n := 4 << i
		d := build(o[0], n, both)
		t[i] = [4]*scan{d, build(o[1], n, left), build(o[2], n, up), d}
	}
	d := build(default32[:], 32, both)
	t[3] = [4]*scan{d, d, d, d}
	return t
}()

// bands are the coefficients' probability bands, by place in the scan: of
// a 4x4 transform, and of the others.
var bands = func() (t [2][1024]uint8) {
	for i := range t[0] {
		t[0][i], t[1][i] = 5, 5
	}
	copy(t[0][:], []uint8{0, 1, 1, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4})
	copy(t[1][:], []uint8{0, 1, 1, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4})
	return t
}()

var (
	cat2 = []uint8{165, 145}
	cat3 = []uint8{173, 148, 140}
	cat4 = []uint8{176, 155, 140, 135}
	cat5 = []uint8{180, 157, 141, 134, 130}
	cat6 = []uint8{255, 255, 254, 254, 254, 252, 249, 243, 230, 196, 177, 153, 140, 133, 130, 129}
)

// large reads a coefficient above 1, and its class for the contexts.
func (r *reader) large(p *[8]uint8, depth int) (v int, class uint8) {
	if r.bit(p[0]) == 0 {
		if r.bit(p[1]) == 0 {
			return 2, 2
		}
		return 3 + r.bit(p[2]), 3
	}
	if r.bit(p[3]) == 0 {
		if r.bit(p[4]) == 0 {
			return 5 + r.bit(159), 4
		}
		return 7 + r.bits(cat2), 4
	}
	if r.bit(p[5]) == 0 {
		if r.bit(p[6]) == 0 {
			return 11 + r.bits(cat3), 5
		}
		return 19 + r.bits(cat4), 5
	}
	if r.bit(p[7]) == 0 {
		return 35 + r.bits(cat5), 5
	}
	if depth == 12 {
		v = r.bits([]uint8{255, 255})
		return 67 + v<<16 + r.bits(cat6), 5
	}
	return 67 + r.bits(cat6[10-depth:]), 5
}

// coefficients reads a transform block's into t.coef, dequantised, and
// returns how many places of the scan they take.
func (t *tile[T]) coefficients(chroma, size, inter int, s *scan, ctx int, quant *[2]int32) int {
	probs := &t.f.Probs.Coef[size][chroma][inter]
	counts, more := &t.counts.Coef[size][chroma][inter], &t.counts.More[size][chroma][inter]
	band := &bands[min(size, 1)]
	end := 16 << (2 * size)
	shift := size / 3
	q := int(quant[0])

	// The decoder's state in registers.
	r := &t.r
	value, rng, have := r.value, r.rng, r.have

	c := 0
	for c < end {
		b := band[c&1023]
		p := &probs[b][ctx]
		if have < 40 { // four bits are read before the next look
			r.value, r.have = value, have
			r.fill()
			value, have = r.value, r.have
		}
		more[b][ctx][0]++
		split := 1 + (rng-1)*uint32(p[0])>>8
		if top := uint64(split) << 56; value < top {
			n := norm[uint8(split)] & 7
			rng, value, have = split<<n, value<<n, have-int(n)
			more[b][ctx][1]++
			break
		} else {
			value -= top
			split = rng - split
			n := norm[uint8(split)] & 7
			rng, value, have = split<<n, value<<n, have-int(n)
		}
		for {
			split := 1 + (rng-1)*uint32(p[1])>>8
			if top := uint64(split) << 56; value >= top {
				value -= top
				split = rng - split
				n := norm[uint8(split)] & 7
				rng, value, have = split<<n, value<<n, have-int(n)
				break
			}
			n := norm[uint8(split)] & 7
			rng, value, have = split<<n, value<<n, have-int(n)
			counts[b][ctx][0]++
			t.classes[s.at[c&1023]&1023] = 0
			q = int(quant[1])
			c++
			if c >= end {
				r.value, r.rng, r.have = value, rng, have
				return c
			}
			near := &s.near[c&1023]
			ctx = int(1+t.classes[near[0]&1023]+t.classes[near[1]&1023]) >> 1
			b = band[c&1023]
			p = &probs[b][ctx]
			if have < 40 {
				r.value, r.have = value, have
				r.fill()
				value, have = r.value, r.have
			}
		}
		at := s.at[c&1023] & 1023
		v := 1
		split = 1 + (rng-1)*uint32(p[2])>>8
		if top := uint64(split) << 56; value < top {
			n := norm[uint8(split)] & 7
			rng, value, have = split<<n, value<<n, have-int(n)
			counts[b][ctx][1]++
			t.classes[at] = 1
		} else {
			value -= top
			split = rng - split
			n := norm[uint8(split)] & 7
			rng, value, have = split<<n, value<<n, have-int(n)
			counts[b][ctx][2]++
			r.value, r.rng, r.have = value, rng, have
			v, t.classes[at] = r.large(&pareto[max(p[2], 1)-1], t.depth)
			if r.have < 16 {
				r.fill()
			}
			value, rng, have = r.value, r.rng, r.have
		}
		v = v * q >> shift
		// The sign, an even chance.
		split = 1 + (rng-1)>>1
		if top := uint64(split) << 56; value >= top {
			value -= top
			split = rng - split
			v = -v
		}
		n := norm[uint8(split)] & 7
		rng, value, have = split<<n, value<<n, have-int(n)
		t.coef[at] = int32(v)
		q = int(quant[1])
		c++
		near := &s.near[c&1023]
		ctx = int(1+t.classes[near[0]&1023]+t.classes[near[1]&1023]) >> 1
	}
	r.value, r.rng, r.have = value, rng, have
	return c
}
