package vp8

import "math"

// writer is the other side of partition: it writes bits that have
// probabilities (section 7.3).
type writer struct {
	out    []byte
	size   uint32 // of the range
	bottom uint32
	count  int // of bits until a byte is complete
}

func (w *writer) init() { w.out, w.size, w.bottom, w.count = w.out[:0], 255, 0, 24 }

func (w *writer) carry() {
	i := len(w.out) - 1
	for ; i > 0 && w.out[i] == 255; i-- {
		w.out[i] = 0
	}
	w.out[i]++
}

// bit writes v, which is false with probability prob/256.
func (w *writer) bit(prob uint8, v bool) {
	split := 1 + (w.size-1)*uint32(prob)>>8
	if v {
		w.bottom += split
		w.size -= split
	} else {
		w.size = split
	}
	for w.size < 128 {
		w.size <<= 1
		if w.bottom&(1<<31) != 0 {
			w.carry()
		}
		w.bottom <<= 1
		if w.count--; w.count == 0 {
			w.out = append(w.out, byte(w.bottom>>24))
			w.bottom &= 1<<24 - 1
			w.count = 8
		}
	}
}

func (w *writer) uint(v uint32, n int) {
	for n--; n >= 0; n-- {
		w.bit(uniformProb, v>>n&1 != 0)
	}
}

// end writes what is left.
func (w *writer) end() []byte {
	if w.bottom&(1<<(32-w.count)) != 0 {
		w.carry()
	}
	v := w.bottom << (w.count & 7)
	for range w.count >> 3 {
		v <<= 8
	}
	w.out = append(w.out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
	return w.out
}

// bitCost is what a bit of a probability costs, in 256ths of a bit.
var bitCost = func() (c [257]int) {
	c[0] = 16 * 256
	for p := 1; p < 257; p++ {
		c[p] = int(math.Round(-math.Log2(float64(p)/256) * 256))
	}
	return c
}()

type tokenCount [nPlane][nBand][nContext][nProb][2]uint32

// tokens writes the levels of blocks, or only counts what would be written.
type tokens struct {
	w     *writer
	probs *[nPlane][nBand][nContext][nProb]uint8
	count *tokenCount // if not nil
}

// block writes a block whose levels, in their order in the file, end before n.
// It is what parseResiduals4 reads.
func (t *tokens) block(plane int, context uint8, levels *[16]int16, first, n int) uint8 {
	band := bands[first]
	bit := func(i int, v bool) {
		if t.count != nil {
			t.count[plane][band][context][i][btou(v)]++
		} else {
			t.w.bit(t.probs[plane][band][context][i], v)
		}
	}
	plain := func(prob uint8, v bool) {
		if t.count == nil {
			t.w.bit(prob, v)
		}
	}
	if n <= first {
		bit(0, false)
		return 0
	}
	bit(0, true)
	for i := first; ; {
		v := int(levels[i])
		i++
		if v == 0 {
			bit(1, false)
			band, context = bands[i], 0
			continue
		}
		bit(1, true)
		a := abs(v)
		next := uint8(1)
		if bit(2, a > 1); a > 1 {
			next = 2
			switch bit(3, a > 4); {
			case a <= 4:
				if bit(4, a > 2); a > 2 {
					bit(5, a == 4)
				}
			case a <= 10:
				bit(6, false)
				if bit(7, a > 6); a <= 6 {
					plain(159, a == 6)
				} else {
					plain(165, a >= 9)
					plain(145, (a-7)&1 != 0)
				}
			default:
				bit(6, true)
				c := 0
				for c < 3 && a >= 3+8<<(c+1) {
					c++
				}
				bit(8, c > 1)
				bit(9+c>>1, c&1 != 0)
				size, rest := 3+c, a-3-8<<c
				if c == 3 {
					size = 11
				}
				for k := range size {
					plain(cat3456[c][k], rest>>(size-1-k)&1 != 0)
				}
			}
		}
		plain(uniformProb, v < 0)
		if i == 16 {
			return 1
		}
		band, context = bands[i], next
		if bit(0, i < n); i >= n {
			return 1
		}
	}
}

// subMode writes what readSubMode reads.
func (w *writer) subMode(p *[9]uint8, mode uint8) {
	path := &subModePath[mode]
	for i := 0; i < len(path) && path[i] != 0; i++ {
		w.bit(p[path[i]>>1-1], path[i]&1 != 0)
	}
}

// subModePath has the way to each mode: twice the number of a probability, from
// 1, and the bit.
var subModePath = [nPred][7]uint8{
	predDC: {2},
	predTM: {3, 4},
	predVE: {3, 5, 6},
	predHE: {3, 5, 7, 8, 10},
	predRD: {3, 5, 7, 8, 11, 12},
	predVR: {3, 5, 7, 8, 11, 13},
	predLD: {3, 5, 7, 9, 14},
	predVL: {3, 5, 7, 9, 15, 16},
	predHD: {3, 5, 7, 9, 15, 17, 18},
	predHU: {3, 5, 7, 9, 15, 17, 19},
}

func subModeCost(p *[9]uint8, mode uint8) (cost int) {
	for _, s := range subModePath[mode] {
		if s == 0 {
			break
		}
		if q := int(p[s>>1-1]); s&1 != 0 {
			cost += bitCost[256-q]
		} else {
			cost += bitCost[q]
		}
	}
	return cost
}

func (w *writer) chromaMode(p *[3]uint8, mode uint8) {
	if w.bit(p[0], mode != predDC); mode != predDC {
		if w.bit(p[1], mode != predVE); mode != predVE {
			w.bit(p[2], mode != predHE)
		}
	}
}

// vector writes what readMV reads.
func (w *writer) vector(p *[2][nMVProb]uint8, v mv) {
	w.vectorPart(&p[0], int(v.y))
	w.vectorPart(&p[1], int(v.x))
}

func (w *writer) vectorPart(p *[nMVProb]uint8, v int) {
	x := abs(v)
	if x < 8 {
		w.bit(p[0], false)
		w.bit(p[mvShort], x >= 4)
		i := mvShort + 1 + x>>2*3
		w.bit(p[i], x&2 != 0)
		w.bit(p[i+1+x>>1&1], x&1 != 0)
	} else {
		w.bit(p[0], true)
		for i := range 3 {
			w.bit(p[mvLong+i], x>>i&1 != 0)
		}
		for i := 9; i > 3; i-- {
			w.bit(p[mvLong+i], x>>i&1 != 0)
		}
		if x > 15 {
			w.bit(p[mvLong+3], x>>3&1 != 0)
		}
	}
	if x != 0 {
		w.bit(p[1], v < 0)
	}
}

// vectorCost is about what writing v costs, in 256ths of a bit.
func vectorCost(v mv) (cost int) {
	for _, x := range [2]int{abs(int(v.x)), abs(int(v.y))} {
		if x < 8 {
			cost += 4 * 256
		} else {
			cost += 11 * 256
		}
	}
	return cost
}
