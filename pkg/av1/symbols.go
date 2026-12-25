package av1

import (
	"math/bits"

	"godeep/pkg/vp9"
)

// writer is the arithmetic encoder, which adapts the probabilities as a
// decoder does.
type writer struct {
	p     [atEnd]uint16
	low   uint64
	rng   uint32
	count int
	out   []uint16 // bytes that may still get a carry
}

func (w *writer) start() { w.low, w.rng, w.count, w.out = 0, 0x8000, -9, w.out[:0] }

func (w *writer) add(low, rng uint32) {
	l := w.low + uint64(low)
	c := w.count
	d := bits.LeadingZeros16(uint16(rng))
	s := c + d
	if s >= 0 {
		c += 16
		m := uint64(1)<<c - 1
		if s >= 8 {
			w.out = append(w.out, uint16(l>>c))
			l &= m
			c -= 8
			m >>= 8
		}
		w.out = append(w.out, uint16(l>>c))
		s = c + d - 24
		l &= m
	}
	w.low, w.rng, w.count = l<<d, rng<<d, s
}

// chance writes a bit that is 1 with a probability of p in 32768.
func (w *writer) chance(p uint32, bit int) {
	v := w.rng>>8*(p>>6)>>1 + 4
	if bit != 0 {
		w.add(w.rng-v, v)
	} else {
		w.add(0, w.rng-v)
	}
}

// literal writes the lowest n bits of v.
func (w *writer) literal(v, n int) {
	for i := n - 1; i >= 0; i-- {
		w.chance(1<<14, v>>i&1)
	}
}

// symbol writes v, one of the n of the set at.
func (w *writer) symbol(at, n, v int) {
	set := w.p[at:][:n]
	r := w.rng >> 8
	u := w.rng
	if v > 0 {
		u = r*uint32(set[v-1]>>6)>>1 + 4*uint32(n-v)
	}
	low := uint32(0)
	if v < n-1 {
		low = r*uint32(set[v]>>6)>>1 + 4*uint32(n-1-v)
	}
	w.add(w.rng-u, u-low)

	seen := set[n-1]
	rate := 4 + seen>>4
	if n > 3 {
		rate++
	}
	for i := range set[:n-1] {
		if i < v {
			set[i] += (32768 - set[i]) >> rate
		} else {
			set[i] -= set[i] >> rate
		}
	}
	set[n-1] = min(seen+1, 32)
}

// flag is symbol for two.
func (w *writer) flag(at int, v bool) { w.symbol(at, 2, b2i(v)) }

// cost is what symbol takes of a set of two, in 256ths of a bit.
func (w *writer) cost(at, v int) int32 {
	p := min(max(int(w.p[at]>>7), 1), 255)
	if v == 0 {
		p = 256 - p
	}
	return int32(vp9.Cost[p])
}

func (w *writer) end(to []byte) []byte {
	l, c := w.low, w.count
	s := 10 + c
	const m = uint64(0x3fff)
	l = (l+m)&^m | (m + 1)
	for n := uint64(1)<<(c+16) - 1; s > 0; n >>= 8 {
		w.out = append(w.out, uint16(l>>(c+16)))
		l &= n
		s -= 8
		c -= 8
	}
	at := len(to)
	to = append(to, make([]byte, len(w.out))...)
	carry := uint32(0)
	for i := len(w.out) - 1; i >= 0; i-- {
		carry += uint32(w.out[i])
		to[at+i] = byte(carry)
		carry >>= 8
	}
	return to
}

// settle makes p what later pictures begin with.
func settle(p *[atEnd]uint16) {
	at := 0
	for _, s := range sets {
		for ; at < s.until; at += s.n {
			p[at+s.n-1] = 0
		}
	}
	for ctx := range 4 { // blocks of 8x8 are split in four ways, not ten
		p[atPartition+10*ctx+3] = 0
	}
	for mode := range 13 {
		p[atUV+14*mode+12] = 0
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// scans are the orders of the coefficients of n x n, which lie in columns.
var scans = func() (t [4][]uint16) {
	for size := range t {
		n := 4 << size
		for d := range 2*n - 1 {
			for k := range d + 1 {
				x := k
				if d&1 != 0 {
					x = d - k
				}
				if y := d - x; x < n && y < n {
					t[size] = append(t[size], uint16(x*n+y))
				}
			}
		}
	}
	return t
}()

// neutral says of a transform block that it is empty.
const neutral = 0x40

// tokens writes the levels of a transform block of 4<<tx samples, of which end
// can be other than 0, and returns what its neighbours know of it. above and
// left are what is known around it.
func (c *coder) tokens(tx int, chroma, inter bool, mode int, levels []int16, end int, above, left []uint8) uint8 {
	w := &c.w
	plane := b2i(chroma)
	ctx := 0
	if chroma {
		ctx = 7
		for _, side := range [2][]uint8{above, left} {
			for _, v := range side {
				if v != neutral {
					ctx++
					break
				}
			}
		}
	}
	w.flag(atZero+(tx*13+ctx)*2, end == 0)
	if end == 0 {
		return neutral
	}
	if !chroma {
		switch {
		case inter && tx < 4:
			w.symbol(atKindInter+2*tx, 2, 1)
		case !inter && tx < 3:
			w.symbol(atKindIntra+(tx*13+mode)*5, 5, 1)
		}
	}

	size := min(tx, 3)
	log := size + 2
	n := 1 << log
	scan := scans[size]
	last := end - 1
	class := bits.Len(uint(last))
	switch size {
	case 0:
		w.symbol(atEnd16+5*plane, 5, class)
	case 1:
		w.symbol(atEnd64+7*plane, 7, class)
	case 2:
		w.symbol(atEnd256+9*plane, 9, class)
	default:
		w.symbol(atEnd1024+11*plane, 11, class)
	}
	if class > 1 {
		k := class - 2
		w.flag(atEndHigh+((tx*2+plane)*9+k)*2, last>>k&1 != 0)
		w.literal(last, k)
	}

	base, more := atBase+(tx*2+plane)*41*4, atMore+(min(tx, 3)*2+plane)*21*4
	seen := c.seen[:n*(n+2)]
	clear(seen)
	for i := last; i >= 0; i-- {
		at := int(scan[i])
		x, y := at>>log, at&(n-1)
		v := int(levels[at])
		v = min(max(v, -v), 15)
		near := seen[at+1:][:n+1]
		// The lowest six bits are levels up to 15, those above up to 3.
		high := uint(near[0]) + uint(near[n-1]) + uint(near[n])
		if i == last {
			ctx := 0
			if i > 0 {
				ctx = 1 + b2i(i > n*n/8) + b2i(i > n*n/4)
			}
			w.symbol(atLast+((tx*2+plane)*4+ctx)*3, 3, min(v, 3)-1)
		} else {
			ctx := 0
			if i > 0 {
				sum := high + uint(near[1]) + uint(seen[at+2*n])
				ctx = int(min((sum+64)>>7, 4))
				switch {
				case x+y < 2:
					ctx++
				case x+y < 4:
					ctx += 6
				default:
					ctx += 21
				}
			}
			w.symbol(base+ctx*4, 4, min(v, 3))
		}
		if v > 2 {
			ctx := int(min((high&63+1)>>1, 6))
			if i > 0 {
				ctx += 7
				if x > 1 || y > 1 {
					ctx += 7
				}
			}
			left := v - 3
			for range 4 {
				w.symbol(more+ctx*4, 4, min(left, 3))
				if left < 3 {
					break
				}
				left -= 3
			}
		}
		seen[at] = uint8(v | min(v, 3)<<6)
	}

	sum, sign := 0, uint8(neutral)
	for i := range end {
		at := scan[i]
		v := int(levels[at])
		if v == 0 {
			continue
		}
		if i == 0 {
			around := 0
			for _, side := range [2][]uint8{above, left} {
				for _, s := range side {
					around += int(s>>6) - 1
				}
			}
			ctx := b2i(around != 0) + b2i(around > 0)
			w.flag(atSign+(plane*3+ctx)*2, v < 0)
			sign = 0x80
			if v < 0 {
				sign = 0
			}
		} else {
			w.literal(b2i(v < 0), 1)
		}
		v = max(v, -v)
		if v > 14 {
			k := bits.Len(uint(v-14)) - 1
			w.literal(0, k)
			w.literal(v-14, k+1)
		}
		sum += v
	}
	return uint8(min(sum, 63)) | sign
}
