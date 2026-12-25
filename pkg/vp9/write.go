package vp9

import (
	"encoding/binary"
	"math"
	"math/bits"
	"sync"
)

// Writer is the arithmetic encoder that belongs to 9.2.
type Writer struct {
	B     []byte
	low   uint32
	rng   uint32
	count int
}

// Start begins anew, behind what is in b.
func (w *Writer) Start(b []byte) {
	*w = Writer{B: b, rng: 255, count: -24}
	w.Bit(128, 0)
}

// Bit writes one that is 0 with probability p/256.
func (w *Writer) Bit(p uint8, v int) {
	split := 1 + (w.rng-1)*uint32(p)>>8
	if v != 0 {
		w.low += split
		w.rng -= split
	} else {
		w.rng = split
	}
	shift := bits.LeadingZeros8(uint8(w.rng))
	w.rng <<= shift
	w.count += shift
	if w.count >= 0 {
		offset := shift - w.count
		if w.low<<(offset-1)&0x80000000 != 0 {
			i := len(w.B) - 1
			for ; w.B[i] == 0xff; i-- {
				w.B[i] = 0
			}
			w.B[i]++
		}
		w.B = append(w.B, byte(w.low>>(24-offset)))
		w.low = w.low << offset & 0xffffff
		shift = w.count
		w.count -= 8
	}
	w.low <<= shift
}

func (w *Writer) Literal(v, n int) {
	for n--; n >= 0; n-- {
		w.Bit(128, v>>n&1)
	}
}

// End returns all that was written.
func (w *Writer) End() []byte {
	for range 32 {
		w.Bit(128, 0)
	}
	if w.B[len(w.B)-1]&0xe0 == 0xc0 { // it would look like a superframe's index
		w.B = append(w.B, 0)
	}
	return w.B
}

// DefaultProbs are those that a stream begins with.
func DefaultProbs() Probs { return defaultProbs }

// Cost is what a bit of probability p/256 takes, in 256ths of a bit.
var Cost = func() (t [257]int32) {
	for i := range t {
		t[i] = int32(math.Round(-256 * math.Log2(float64(max(i, 1))/256)))
	}
	return t
}()

// steps are how update writes that a probability changes: by the old and the
// new one, or 255 for none.
var steps = sync.OnceValue(func() *[256][256]uint8 {
	t := &[256][256]uint8{}
	for old := range t {
		for i := range t[old] {
			t[old][i] = 255
		}
		if old == 0 {
			continue
		}
		for v := len(remap) - 2; v >= 0; v-- { // the shortest wins
			t[old][moved(uint8(old), remap[v])] = uint8(v)
		}
	}
	return t
})

func stepCost(v uint8) int32 {
	switch {
	case v < 16:
		return 5 << 8
	case v < 32:
		return 6 << 8
	case v < 64:
		return 8 << 8
	case v < 129:
		return 10 << 8
	}
	return 11 << 8
}

// Better is the probability to change old to, for n[0] zeros and n[1] ones: old
// if a change costs more than it saves.
func Better(old uint8, zeros, ones uint32) uint8 {
	if zeros+ones == 0 {
		return old
	}
	p := uint8(min(max((uint64(zeros)*256+uint64(zeros+ones)/2)/uint64(zeros+ones), 1), 255))
	v := steps()[old][p]
	if p == old || v == 255 {
		return old
	}
	cost := func(p uint8) int64 { return int64(zeros)*int64(Cost[p]) + int64(ones)*int64(Cost[256-int(p)]) }
	if cost(old)-cost(p) <= int64(stepCost(v)+Cost[4]-Cost[252]) {
		return old
	}
	return p
}

func (w *Writer) update(old, new uint8) {
	if old == new {
		w.Bit(252, 0)
		return
	}
	w.Bit(252, 1)
	switch v := int(steps()[old][new]); {
	case v < 16:
		w.Literal(v, 5)
	case v < 32:
		w.Literal(2, 2)
		w.Literal(v-16, 4)
	case v < 64:
		w.Literal(6, 3)
		w.Literal(v-32, 5)
	case v < 129:
		w.Literal(7, 3)
		w.Literal(v-64, 7)
	default:
		w.Literal(7, 3)
		w.Literal(v-64+65, 8)
	}
}

func (w *Writer) updates(old, new []uint8) {
	for i := range old {
		w.update(old[i], new[i])
	}
}

// Append writes the headers of a picture whose probabilities go from before
// to after: of h what an encoder uses here. refresh are the slots that the
// picture goes to; it refers to slot 0. Vectors keep their probabilities.
func (h *Header) Append(out []byte, before, after *Probs, refresh uint32) []byte {
	var acc uint64
	var have int
	put := func(v uint32, n int) {
		for n--; n >= 0; n-- {
			acc = acc<<1 | uint64(v>>n&1)
			if have++; have == 8 {
				out, acc, have = append(out, byte(acc)), 0, 0
			}
		}
	}
	flag := func(v bool) {
		if v {
			put(1, 1)
		} else {
			put(0, 1)
		}
	}
	put(2, 2)
	put(h.Profile&1, 1)
	put(h.Profile>>1, 1)
	if h.Profile == 3 {
		put(0, 1)
	}
	put(0, 1)
	flag(!h.Key)
	flag(h.Show)
	flag(h.Resilient)
	if h.Key {
		put(0x498342, 24)
		if h.Profile >= 2 {
			flag(h.Depth == 12)
		}
		space := uint32(0)
		for i, m := range [8]uint8{0, 6, 1, 0xff, 7, 9, 0xff, 0xff} {
			if i > 0 && m == h.Color.Matrix {
				space = uint32(i)
			}
		}
		if h.RGB {
			put(7, 3)
			put(0, 1)
		} else {
			put(space, 3)
			flag(h.Color.Full)
			if h.Profile&1 != 0 {
				put(uint32(h.SubX), 1)
				put(uint32(h.SubY), 1)
				put(0, 1)
			}
		}
		put(uint32(h.Width-1), 16)
		put(uint32(h.Height-1), 16)
		put(0, 1)
	} else {
		if !h.Resilient {
			put(0, 2)
		}
		put(refresh, 8)
		for range 3 {
			put(0, 4)
		}
		put(1, 1) // as large as the first reference
		put(0, 1)
		flag(h.HighPrecision)
		put(0, 1)
		put([4]uint32{1, 0, 2, 3}[h.Filter&3], 2)
	}
	if !h.Resilient {
		flag(h.RefreshCtx)
		flag(h.Parallel)
	}
	put(uint32(h.Context), 2)
	put(h.Level, 6)
	put(h.Sharpness, 3)
	put(0, 1) // no deltas
	put(h.QIndex, 8)
	put(0, 3)
	put(0, 1) // no segments
	w, _ := h.Superblocks()
	least := 0
	for 64<<least < w {
		least++
	}
	for i := least; w>>(i+1) >= 4; i++ {
		flag(i < h.TileCols)
		if i >= h.TileCols {
			break
		}
	}
	put(0, 1)

	var b Writer
	b.Start(nil)
	b.Literal(int(min(h.TXMode, 3)), 2)
	if h.TXMode >= 3 {
		b.Literal(int(h.TXMode-3), 1)
	}
	for t := 0; t <= int(min(h.TXMode, 3)); t++ {
		if before.Coef[t] == after.Coef[t] {
			b.Literal(0, 1)
			continue
		}
		b.Literal(1, 1)
		for i := range before.Coef[t] {
			for j := range before.Coef[t][i] {
				for k := range before.Coef[t][i][j] {
					for l := 0; l < Contexts(k); l++ {
						b.updates(before.Coef[t][i][j][k][l][:], after.Coef[t][i][j][k][l][:])
					}
				}
			}
		}
	}
	b.updates(before.Skip[:], after.Skip[:])
	if !h.Intra() {
		for i := range before.InterMode {
			b.updates(before.InterMode[i][:], after.InterMode[i][:])
		}
		b.updates(before.IsInter[:], after.IsInter[:])
		for i := range before.SingleRef {
			b.updates(before.SingleRef[i][:], after.SingleRef[i][:])
		}
		for i := range before.YMode {
			b.updates(before.YMode[i][:], after.YMode[i][:])
		}
		for i := range before.Partition {
			b.updates(before.Partition[i][:], after.Partition[i][:])
		}
		// The vectors': 3 joints, and 2 times a sign, 10 classes, one of class 0,
		// 10 bits and 3 times 3 for quarters.
		n := 3 + 2*(1+10+1+10+9)
		if h.HighPrecision {
			n += 4
		}
		for range n {
			b.Bit(252, 0)
		}
	}
	second := b.End()
	put(uint32(len(second)), 16)
	for have != 0 {
		put(0, 1)
	}
	return append(out, second...)
}

// AppendSize writes a tile's size, which goes before all but the last.
func AppendSize(out []byte, n int) []byte { return binary.BigEndian.AppendUint32(out, uint32(n)) }
