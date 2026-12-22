package aac

import (
	"errors"
	"fmt"
	"math"
)

// Encoder makes AAC-LC of one channel: long blocks only, every band's noise
// held the same distance under its sound as far as the bit rate allows.
// Long blocks smear a clap's noise over 20 ms, which at the rates meant for
// it (128 kbit/s and up) stays well under the sound.
type Encoder struct {
	rate, index int
	bits        int // a frame may take
	spare       int // bits earlier frames left over
	mdct        *transform
	last        [frame]float64
	bands       []int // edges
	top         int   // bands in use
}

const (
	maxFrameBits = 6144 // a channel's most, and the decoder's buffer (4.5.3)
	topFrequency = 20000
	quantMax     = 8191
)

// NewEncoder starts a stream of rate samples a second at bitrate bits a
// second.
func NewEncoder(rate, bitrate int) (*Encoder, error) {
	e := &Encoder{rate: rate, index: -1, mdct: newTransform(frame)}
	for i, r := range rates {
		if r.hz == rate {
			e.index, e.bands = i, r.long
		}
	}
	if e.index < 0 {
		return nil, fmt.Errorf("aac: %d Hz isn't one of AAC's rates", rate)
	}
	if e.bits = bitrate * frame / rate; e.bits < 256 || e.bits > maxFrameBits {
		return nil, fmt.Errorf("aac: %d bit/s is out of range at %d Hz", bitrate, rate)
	}
	for e.top = len(e.bands) - 1; e.top > 1 && e.bands[e.top-1]*rate/(2*frame) >= topFrequency; e.top-- {
	}
	return e, nil
}

// Config is the stream's AudioSpecificConfig (1.6.2.1): LC, one channel.
func (e *Encoder) Config() []byte {
	var w bitWriter
	w.put(2, 5)
	w.put(uint32(e.index), 4)
	w.put(1, 4)
	w.put(0, 3)
	return w.b
}

// FrameSamples is how many samples a frame holds.
const FrameSamples = frame

// Encode takes the next FrameSamples samples, at most 1 loud, and returns a
// frame. A decoder gives them back one frame later: what comes out with the
// first frame is the silence before the stream.
func (e *Encoder) Encode(in []float32) ([]byte, error) {
	if len(in) != frame {
		return nil, errors.New("aac: a frame is 1024 samples")
	}
	var x [2 * frame]float64
	w := windowLong[0]
	for i := range frame {
		v := float64(in[i])
		if math.IsNaN(v) {
			v = 0
		}
		v = min(max(v, -1), 1) * 32768
		x[i] = e.last[i] * w[i]
		x[frame+i] = v * w[frame-1-i]
		e.last[i] = v
	}
	var c [frame]float64
	e.mdct.forward(x[:], c[:])

	// What each band holds: its noise grows with its sound, but slower, as
	// ears want it (a loud band hides more, a quiet one's noise stays near
	// the threshold of hearing).
	type band struct {
		lo, hi              int
		energy, root, floor float64
	}
	bands := make([]band, e.top)
	for b := range bands {
		s := band{lo: e.bands[b], hi: e.bands[b+1]}
		for _, v := range c[s.lo:s.hi] {
			s.energy += v * v
			s.root += math.Sqrt(math.Abs(v))
		}
		n := float64(s.hi - s.lo)
		s.energy, s.root = s.energy/n, s.root/n
		s.floor = e.hearing(float64(s.lo+s.hi) / 2 * float64(e.rate) / (2 * frame))
		bands[b] = s
	}
	f := &coded{q: make([]int32, frame), scale: make([]int, e.top), book: make([]int, e.top)}
	quantize := func(offset float64) int {
		last := -1
		for b, s := range bands {
			f.scale[b], f.book[b] = 0, 0
			clear(f.q[s.lo:s.hi])
			noise := max(math.Exp2(0.6*math.Log2(s.energy+1e-9)+offset), s.floor)
			if s.energy <= noise || s.root == 0 {
				continue
			}
			// A step of 2^(scale/4) at power 3/4 leaves 0.148 step^1.5 |x|^0.5.
			step := math.Pow(noise/(0.148*s.root), 2.0/3)
			sf := int(math.Round(4*math.Log2(step))) + 100
			peak := 0.0
			for _, v := range c[s.lo:s.hi] {
				peak = max(peak, math.Abs(v))
			}
			if least := 100 + int(math.Ceil(4*math.Log2(peak/math.Pow(quantMax, 4.0/3)))); peak > 0 && sf < least {
				sf = least
			}
			sf = min(max(sf, 0), 255)
			if last >= 0 { // neighbours may differ by 60
				sf = min(max(sf, last-60), last+60)
			}
			gain, any := math.Exp2(-3.0/16*float64(sf-100)), int32(0)
			for k := s.lo; k < s.hi; k++ {
				a := math.Abs(c[k])
				q := min(int32(math.Sqrt(a*math.Sqrt(a))*gain+0.4054), quantMax)
				any |= q
				if c[k] < 0 {
					q = -q
				}
				f.q[k] = q
			}
			if any != 0 {
				f.scale[b], last = sf, sf
				f.book[b] = 1
			}
		}
		return f.plan(e.bands)
	}
	// The least noise that fits. Quiet frames stay under the floor's noise
	// and leave their bits to loud ones.
	limit := min(e.bits+e.spare/4, maxFrameBits)
	lo, hi := -20.0, 40.0
	if n := quantize(lo); n > limit {
		for range 12 {
			if mid := (lo + hi) / 2; quantize(mid) > limit {
				lo = mid
			} else {
				hi = mid
			}
		}
		if quantize(hi) > limit {
			return nil, errors.New("aac: a frame doesn't fit its bits")
		}
	}
	out := f.write(e.bands)
	e.spare = min(max(e.spare+e.bits-8*len(out), 0), 2*maxFrameBits)
	return out, nil
}

// hearing is the noise nobody hears at a frequency, as a coefficient's
// energy: Terhardt's curve, with full scale taken as 96 dB.
func (e *Encoder) hearing(hz float64) float64 {
	k := max(hz, 50) / 1000
	db := 3.64*math.Pow(k, -0.8) - 6.5*math.Exp(-0.6*(k-3.3)*(k-3.3)) + 1e-3*k*k*k*k
	// A full scale sine's coefficient is about 32768*1024/2 in the units of
	// forward, spread over a few.
	full := 20 * math.Log10(32768*frame/2)
	return math.Pow(10, (min(db, 70)-96+full-10)/10)
}

// coded is a frame's quantized spectrum.
type coded struct {
	q     []int32
	scale []int
	book  []int // 0: nothing in the band
	top   int
}

// limits are the largest values books 1 to 11 hold, and how many at once.
var limits = [books]struct {
	most, n int
	signed  bool
}{{}, {1, 4, true}, {1, 4, true}, {2, 4, false}, {2, 4, false}, {4, 2, true}, {4, 2, true}, {7, 2, false}, {7, 2, false}, {12, 2, false}, {12, 2, false}, {quantMax, 2, false}}

// symbol is the code of the values at the start of q in a book.
func symbol(book int, q []int32) int {
	l := limits[book]
	base := int32(l.most + 1)
	if l.signed {
		base = int32(2*l.most + 1)
	}
	if book == 11 {
		base = 17
	}
	v := int32(0)
	for _, x := range q[:l.n] {
		switch {
		case l.signed:
			x += int32(l.most)
		case x < 0:
			x = -x
		}
		if book == 11 {
			x = min(x, 16)
		}
		v = v*base + x
	}
	return int(v)
}

// escape is how many bits beyond the leading one v's escape has.
func escape(v int32) int {
	n := 4
	for v>>(n+1) != 0 {
		n++
	}
	return n
}

// cost is what the values take in a book, signs and escapes included.
func cost(book int, q []int32) int {
	l := limits[book]
	n := 0
	for i := 0; i < len(q); i += l.n {
		n += int(codes[book-1].bits[symbol(book, q[i:])])
		if l.signed {
			continue
		}
		for _, x := range q[i : i+l.n] {
			if x != 0 {
				n++
			}
			if x = max(x, -x); book == 11 && x >= 16 {
				n += 2*escape(x) - 3
			}
		}
	}
	return n
}

const sectionHead = 4 + 5

// plan chooses each band's book and counts the frame's bits: the cheapest
// way through the bands, where changing books costs a section's head.
func (f *coded) plan(edges []int) int {
	f.top = len(f.book)
	for f.top > 0 && f.book[f.top-1] == 0 {
		f.top--
	}
	type step struct {
		bits int
		from int
	}
	const never = 1 << 29
	way := make([][books]step, f.top)
	var before [books]int
	least, at := 0, 0
	for b := range f.top {
		q := f.q[edges[b]:edges[b+1]]
		peak := int32(0)
		for _, v := range q {
			peak = max(peak, v, -v)
		}
		var now [books]int
		for k := range books {
			bits := never
			switch {
			case k == 0:
				if f.book[b] == 0 {
					bits = 0
				}
			case f.book[b] != 0 && int(peak) <= limits[k].most:
				bits = cost(k, q)
			}
			from, n := at, least+sectionHead
			if b > 0 && before[k] <= n {
				from, n = k, before[k]
			}
			way[b][k], now[k] = step{bits, from}, min(n+bits, never)
		}
		before = now
		least, at = now[0], 0
		for k, n := range now {
			if n < least {
				least, at = n, k
			}
		}
	}
	for b := f.top - 1; b >= 0; b-- {
		f.book[b], at = at, way[b][at].from
	}
	// Longer sections count on, and the rest of the frame.
	bits := 3 + 4 + 8 + 11 + 3 + 3 + 7 + least
	run, last := 0, -1
	for b := range f.top {
		if b > 0 && f.book[b] != f.book[b-1] {
			run = 0
		}
		if run++; run%31 == 0 {
			bits += 5
		}
		if f.book[b] != 0 {
			if last < 0 {
				last = f.scale[b]
			}
			bits += int(codes[books-1].bits[f.scale[b]-last+60])
			last = f.scale[b]
		}
	}
	return bits
}

// write is the raw data block (4.4.2.1) with the one channel.
func (f *coded) write(edges []int) []byte {
	var w bitWriter
	w.put(0, 3) // a single channel,
	w.put(0, 4) // the first
	gain := 100
	for b := range f.top {
		if f.book[b] != 0 {
			gain = f.scale[b]
			break
		}
	}
	w.put(uint32(gain), 8)
	w.put(0, 1+2+1) // one long block after another, the sine window
	w.put(uint32(f.top), 6)
	w.put(0, 1) // no prediction
	for b := 0; b < f.top; {
		n := b + 1
		for n < f.top && f.book[n] == f.book[b] {
			n++
		}
		w.put(uint32(f.book[b]), 4)
		left := n - b
		for ; left >= 31; left -= 31 {
			w.put(31, 5)
		}
		w.put(uint32(left), 5)
		b = n
	}
	for b := range f.top {
		if f.book[b] != 0 {
			w.code(books-1, f.scale[b]-gain+60)
			gain = f.scale[b]
		}
	}
	w.put(0, 3) // no pulses, noise shaping or gain control
	for b := range f.top {
		book := f.book[b]
		if book == 0 {
			continue
		}
		l := limits[book]
		for k := edges[b]; k < edges[b+1]; k += l.n {
			q := f.q[k : k+l.n]
			w.code(book-1, symbol(book, q))
			if l.signed {
				continue
			}
			for _, v := range q {
				if v < 0 {
					w.put(1, 1)
				} else if v > 0 {
					w.put(0, 1)
				}
			}
			for _, v := range q {
				if v = max(v, -v); book == 11 && v >= 16 {
					n := escape(v)
					w.put(1<<(n-3)-2, n-3) // ones, then a zero
					w.put(uint32(v)-1<<n, n)
				}
			}
		}
	}
	w.put(7, 3) // the end
	return w.b
}

// bitWriter writes most significant bits first.
type bitWriter struct {
	b    []byte
	free int // bits in the last byte
}

func (w *bitWriter) put(v uint32, n int) {
	for n > 0 {
		if w.free == 0 {
			w.b, w.free = append(w.b, 0), 8
		}
		k := min(n, w.free)
		n, w.free = n-k, w.free-k
		w.b[len(w.b)-1] |= byte(v >> n & (1<<k - 1) << w.free)
	}
}

func (w *bitWriter) code(book, symbol int) {
	w.put(codes[book].code[symbol], int(codes[book].bits[symbol]))
}
