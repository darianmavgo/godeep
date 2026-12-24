// Package aac decodes AAC-LC and HE-AAC sound (ISO/IEC 14496-3), as MP4, MOV
// and M4A files and streams have it. The high half of HE-AAC's spectrum is made
// in sbr.go, and the two channels of its version 2 in ps.go.
package aac

import (
	"errors"
	"fmt"
	"math"

	"godeep/pkg/h26x"
)

const frame = 1024

var (
	errShort  = fmt.Errorf("aac: %w", h26x.ErrShort)
	errBroken = errors.New("aac: the frame is damaged")
)

// Decoder decodes one stream.
type Decoder struct {
	Rate     int // samples a second; a frame can show that it is twice that
	Channels int // as configured; 0 until a frame says

	rate  int // index into rates
	state map[int]*channel
	long  *transform
	short *transform
	noise uint32
	out   [][]float32

	high     bool // there is SBR: twice as many samples come out
	noHigh   bool // the configuration says there is none
	elements []element
	sbr      map[int]*sbr
}

// element is one or two channels of a frame, from out[at] on.
type element struct{ id, at, n int }

// channel is what a channel carries to the next frame.
type channel struct {
	overlap [frame]float64
	shape   uint32
}

// NewDecoder reads an AudioSpecificConfig (1.6.2.1).
func NewDecoder(config []byte) (*Decoder, error) {
	r := &h26x.Bits{B: config}
	kind := func() uint32 {
		k := r.U(5)
		if k == 31 {
			k = 32 + r.U(6)
		}
		return k
	}
	d := &Decoder{state: map[int]*channel{}, long: newTransform(1024), short: newTransform(128), noise: 1}
	frequency := func() (index, hz int) {
		index = int(r.U(4))
		if index == 15 {
			hz = int(r.U(24))
			for index = 0; index < len(rates)-1 && hz < (rates[index].hz+rates[index+1].hz)/2; index++ {
			}
			return index, hz
		}
		if index >= len(rates) {
			return -1, 0
		}
		return index, rates[index].hz
	}
	object := kind()
	d.rate, d.Rate = frequency()
	channels := r.U(4)
	d.sbr = map[int]*sbr{}
	if object == 5 || object == 29 { // SBR, parametric stereo
		d.high = true
		frequency()
		object = kind()
	}
	if object != 2 {
		return nil, fmt.Errorf("aac: object type %d isn't LC", object)
	}
	if d.rate < 0 || d.Rate == 0 {
		return nil, errors.New("aac: no sampling frequency")
	}
	if r.Flag() {
		return nil, errors.New("aac: frames of 960 samples aren't supported")
	}
	if r.Over {
		return nil, errShort
	}
	d.Channels = [16]int{0, 1, 2, 3, 4, 5, 6, 8}[channels]
	r.Pos += 2 // no core coder, no extension
	if !d.high && 8*len(config)-r.Pos >= 17 && r.U(11) == 0x2b7 && kind() == 5 {
		d.high = r.Flag()
		d.noHigh = !d.high
	}
	r.Over = false
	if d.high {
		d.Rate *= 2
	}
	return d, nil
}

// info is ics_info (4.4.2.1) and what follows from it.
type info struct {
	sequence, shape uint32
	maxSFB          int
	groups          []int // windows in each
	windows         int
	offsets         []int
	tnsBands        int
}

const (
	longStart  = 1
	eightShort = 2
	longStop   = 3
)

func (d *Decoder) info(r *h26x.Bits) (*info, error) {
	r.Bit()
	i := &info{sequence: r.U(2), shape: r.Bit()}
	if i.sequence == eightShort {
		i.maxSFB, i.windows = int(r.U(4)), 8
		i.offsets, i.tnsBands = rates[d.rate].short, rates[d.rate].tnsS
		i.groups = []int{1}
		for n := 0; n < 7; n++ {
			if r.Flag() {
				i.groups[len(i.groups)-1]++
			} else {
				i.groups = append(i.groups, 1)
			}
		}
	} else {
		i.maxSFB, i.windows = int(r.U(6)), 1
		i.offsets, i.tnsBands = rates[d.rate].long, rates[d.rate].tns
		i.groups = []int{1}
		if r.Flag() {
			return nil, errors.New("aac: prediction isn't LC")
		}
	}
	if i.maxSFB > len(i.offsets)-1 {
		return nil, errBroken
	}
	return i, nil
}

const (
	bookZero       = 0
	bookNoise      = 13
	bookIntensity2 = 14 // out of phase
	bookIntensity  = 15
	books          = 12
)

// spectrum is one channel of a frame.
type spectrum struct {
	*info
	book  []uint8 // by group and band
	scale []int
	tns   [8][]filter
	coef  [frame]float64
}

type filter struct {
	length, order int
	down          bool
	a             [21]float64
}

func (s *spectrum) at(group, band int) int { return group*s.maxSFB + band }

// channel reads individual_channel_stream (4.4.2.7).
func (d *Decoder) channel(r *h26x.Bits, common *info) (*spectrum, error) {
	gain := int(r.U(8))
	i := common
	if i == nil {
		var err error
		if i, err = d.info(r); err != nil {
			return nil, err
		}
	}
	s := &spectrum{info: i, book: make([]uint8, len(i.groups)*i.maxSFB), scale: make([]int, len(i.groups)*i.maxSFB)}
	// Sections: which code book each band uses.
	bits, escape := 5, 31
	if i.sequence == eightShort {
		bits, escape = 3, 7
	}
	for g := range i.groups {
		for b := 0; b < i.maxSFB; {
			book := uint8(r.U(4))
			n := 0
			for {
				v := int(r.U(bits))
				n += v
				if v != escape || r.Over {
					break
				}
			}
			if book == books || b+n > i.maxSFB || n == 0 {
				return nil, errBroken
			}
			for ; n > 0; n-- {
				s.book[s.at(g, b)] = book
				b++
			}
		}
	}
	// Scale factors, each coded against the last of its kind.
	factor, position, noise, first := gain, 0, gain-90, true
	for n, book := range s.book {
		switch book {
		case bookZero:
		case bookIntensity, bookIntensity2:
			position += huffman(r, books-1) - 60
			s.scale[n] = position
		case bookNoise:
			if first {
				noise += int(r.U(9)) - 256
				first = false
			} else {
				noise += huffman(r, books-1) - 60
			}
			s.scale[n] = noise
		default:
			factor += huffman(r, books-1) - 60
			if factor < 0 || factor > 255 {
				return nil, errBroken
			}
			s.scale[n] = factor
		}
		if r.Over {
			return nil, errShort
		}
		if v := s.scale[n]; v < -300 || v > 600 {
			return nil, errBroken
		}
	}
	var pulses [][2]int // where, how much
	if r.Flag() {
		n, band := int(r.U(2))+1, int(r.U(6))
		if i.sequence == eightShort || band >= len(i.offsets)-1 {
			return nil, errBroken
		}
		for at := i.offsets[band]; n > 0; n-- {
			at += int(r.U(5))
			pulses = append(pulses, [2]int{at, int(r.U(4))})
			if at >= frame {
				return nil, errBroken
			}
		}
	}
	if r.Flag() {
		s.readTNS(r)
	}
	if r.Flag() {
		return nil, errors.New("aac: gain control isn't LC")
	}
	return s, s.coefficients(r, pulses)
}

func (s *spectrum) readTNS(r *h26x.Bits) {
	countBits, lengthBits, orderBits := 2, 6, 5
	if s.sequence == eightShort {
		countBits, lengthBits, orderBits = 1, 4, 3
	}
	for w := 0; w < s.windows; w++ {
		n := int(r.U(countBits))
		if n == 0 {
			continue
		}
		resolution := int(r.Bit()) + 3
		for ; n > 0; n-- {
			f := filter{length: int(r.U(lengthBits)), order: int(r.U(orderBits))}
			if f.order == 0 {
				s.tns[w] = append(s.tns[w], f)
				continue
			}
			f.down = r.Flag()
			bits := resolution - int(r.Bit())
			if f.order > 20 { // 12 in LC
				r.Over = true
				return
			}
			f.a[0] = 1
			for m := 1; m <= f.order; m++ {
				v := float64(int32(r.U(bits)) << (32 - bits) >> (32 - bits))
				half := 0.5
				if v >= 0 {
					half = -0.5
				}
				k := math.Sin(v * math.Pi / 2 / (float64(int(1)<<(resolution-1)) + half))
				b := f.a
				for j := 1; j < m; j++ {
					b[j] += k * f.a[m-j]
				}
				b[m] = k
				f.a = b
			}
			s.tns[w] = append(s.tns[w], f)
		}
	}
}

// coefficients reads spectral_data (4.4.2.7), scaled.
func (s *spectrum) coefficients(r *h26x.Bits, pulses [][2]int) error {
	var q [frame]int32
	window := 0
	for g, n := range s.groups {
		for b := 0; b < s.maxSFB; b++ {
			book := s.book[s.at(g, b)]
			if book == bookZero || book >= books {
				continue
			}
			for w := window; w < window+n; w++ {
				for k := s.offsets[b]; k < s.offsets[b+1]; {
					k += symbols(r, int(book), q[w*128+k:])
				}
			}
			if r.Over {
				return errShort
			}
		}
		window += n
	}
	for _, p := range pulses {
		if q[p[0]] > 0 {
			q[p[0]] += int32(p[1])
		} else {
			q[p[0]] -= int32(p[1])
		}
	}
	window = 0
	for g, n := range s.groups {
		for b := 0; b < s.maxSFB; b++ {
			i := s.at(g, b)
			if s.book[i] == bookZero || s.book[i] >= books {
				continue
			}
			scale := math.Exp2(float64(s.scale[i]-100)/4) / 32768
			for w := window; w < window+n; w++ {
				for k := w*128 + s.offsets[b]; k < w*128+s.offsets[b+1]; k++ {
					if v := q[k]; v != 0 {
						s.coef[k] = power(v) * scale
					}
				}
			}
		}
		window += n
	}
	return nil
}

var powers = func() (p [1024]float64) {
	for i := range p {
		p[i] = math.Pow(float64(i), 4.0/3)
	}
	return p
}()

func power(v int32) float64 {
	a := v
	if v < 0 {
		a = -v
	}
	var p float64
	if int(a) < len(powers) {
		p = powers[a]
	} else {
		p = math.Pow(float64(a), 4.0/3)
	}
	if v < 0 {
		return -p
	}
	return p
}

// trees are the code books as binary trees: a node's children, or ^symbol.
var trees = func() (t [books][][2]int16) {
	for b, c := range codes {
		t[b] = [][2]int16{{}}
		for sym, bits := range c.bits {
			n := 0
			for i := int(bits) - 1; i >= 0; i-- {
				bit := c.code[sym] >> i & 1
				if i == 0 {
					t[b][n][bit] = ^int16(sym)
					break
				}
				if t[b][n][bit] == 0 {
					t[b] = append(t[b], [2]int16{})
					t[b][n][bit] = int16(len(t[b]) - 1)
				}
				n = int(t[b][n][bit])
			}
		}
	}
	return t
}()

// huffman reads a symbol of tree b: book b+1, or the scale factors.
func huffman(r *h26x.Bits, b int) int {
	n := int16(0)
	for {
		if n = trees[b][n][r.Bit()]; n < 0 {
			return int(^n)
		}
		if r.Over {
			return 0
		}
	}
}

// symbols reads the two or four coefficients one code stands for.
func symbols(r *h26x.Bits, book int, q []int32) int {
	v := int32(huffman(r, book-1))
	n, base, signed := 2, int32(0), false
	switch book {
	case 1, 2:
		n, base, signed = 4, 3, true
	case 3, 4:
		n, base = 4, 3
	case 5, 6:
		base, signed = 9, true
	case 7, 8:
		base = 8
	case 9, 10:
		base = 13
	case 11:
		base = 17
	}
	for i := n - 1; i >= 0; i-- {
		q[i] = v % base
		v /= base
		if signed {
			q[i] -= base / 2
		}
	}
	if signed {
		return n
	}
	var negative [4]bool
	for i := range q[:n] {
		negative[i] = q[i] != 0 && r.Flag()
	}
	for i := range q[:n] {
		if book == 11 && q[i] == 16 {
			bits := 4
			for r.Flag() && bits < 13 {
				bits++
			}
			q[i] = 1<<bits + int32(r.U(bits))
		}
		if negative[i] {
			q[i] = -q[i]
		}
	}
	return n
}

// each calls f with every band's coefficients, for each window it covers.
func (s *spectrum) each(f func(i, from, to int)) {
	window := 0
	for g, n := range s.groups {
		for b := 0; b < s.maxSFB; b++ {
			for w := window; w < window+n; w++ {
				f(s.at(g, b), w*128+s.offsets[b], w*128+s.offsets[b+1])
			}
		}
		window += n
	}
}

// fillNoise makes the bands that are coded only as "noise this loud"
// (4.6.13). with is the left channel, whose noise the right repeats where
// same says so.
func (d *Decoder) fillNoise(s, with *spectrum, same []bool) {
	s.each(func(i, from, to int) {
		if s.book[i] != bookNoise {
			return
		}
		c := s.coef[from:to]
		energy := 0.0
		shared := with != nil && same != nil && same[i] && with.book[i] == bookNoise
		for k := range c {
			if shared {
				c[k] = with.coef[from+k]
			} else {
				d.noise = d.noise*1664525 + 1013904223
				c[k] = float64(int32(d.noise))
			}
			energy += c[k] * c[k]
		}
		if energy == 0 {
			return
		}
		scale := math.Exp2(float64(s.scale[i])/4) / math.Sqrt(energy) / 32768
		for k := range c {
			c[k] *= scale
		}
	})
}

// shape undoes the temporal noise shaping (4.6.9).
func (s *spectrum) unshape() {
	for w, filters := range s.tns {
		top := len(s.offsets) - 1
		for _, f := range filters {
			bottom := max(top-f.length, 0)
			limit := min(s.tnsBands, s.maxSFB)
			from, to := s.offsets[min(bottom, limit)], s.offsets[min(top, limit)]
			top = bottom
			c := s.coef[w*128+from : w*128+to]
			for n := range c {
				at, back := n, -1
				if f.down {
					at, back = len(c)-1-n, 1
				}
				for k := 1; k <= min(f.order, n); k++ {
					c[at] -= f.a[k] * c[at+back*k]
				}
			}
		}
	}
}

// samples turns a channel's spectrum into sound (4.6.11).
func (d *Decoder) samples(s *spectrum, st *channel) []float32 {
	out := make([]float32, frame)
	var x [2 * frame]float64
	rise := func(x []float64, w []float64) {
		for i, v := range w {
			x[i] *= v
		}
	}
	fall := func(x []float64, w []float64) {
		for i, v := range w {
			x[len(w)-1-i] *= v
		}
	}
	if s.sequence == eightShort {
		var y [256]float64
		for w := 0; w < 8; w++ {
			d.short.inverse(s.coef[w*128:w*128+128], y[:])
			shape := s.shape
			if w == 0 {
				shape = st.shape
			}
			rise(y[:128], windowShort[shape])
			fall(y[128:], windowShort[s.shape])
			for i, v := range y {
				x[448+w*128+i] += v
			}
		}
	} else {
		d.long.inverse(s.coef[:], x[:])
		if s.sequence == longStop {
			clear(x[:448])
			rise(x[448:576], windowShort[st.shape])
		} else {
			rise(x[:frame], windowLong[st.shape])
		}
		if s.sequence == longStart {
			fall(x[frame+448:frame+576], windowShort[s.shape])
			clear(x[frame+576:])
		} else {
			fall(x[frame:], windowLong[s.shape])
		}
	}
	for i := range out {
		out[i] = float32(x[i] + st.overlap[i])
	}
	copy(st.overlap[:], x[frame:])
	st.shape = s.shape
	return out
}

// Samples is how many samples of each channel a frame has.
func (d *Decoder) Samples() int {
	if d.high {
		return 2 * frame
	}
	return frame
}

// Decode decodes one frame (raw_data_block): 1024 samples for each channel, or
// 2048 of HE-AAC, between -1 and 1, in the stream's order (centre first, then pairs).
func (d *Decoder) Decode(b []byte) ([][]float32, error) {
	r := &h26x.Bits{B: b}
	d.out, d.elements = nil, d.elements[:0]
	emit := func(id int, s *spectrum) {
		s.unshape()
		st := d.state[id]
		if st == nil {
			st = new(channel)
			d.state[id] = st
		}
		d.out = append(d.out, d.samples(s, st))
	}
	last := func(id, n int) { d.elements = append(d.elements, element{id, len(d.out) - n, n}) }
	for n := 0; n < 64; n++ {
		switch element := r.U(3); element {
		case 0, 3: // one channel, or the low frequency effects
			id := int(element)<<8 | int(r.U(4))<<1
			s, err := d.channel(r, nil)
			if err != nil {
				return nil, err
			}
			d.fillNoise(s, nil, nil)
			emit(id, s)
			last(id, 1)
		case 1:
			id := 1<<8 | int(r.U(4))<<1
			if err := d.pair(r, id, emit); err != nil {
				return nil, err
			}
			last(id, 2)
		case 4: // data
			r.U(4)
			align := r.Flag()
			n := int(r.U(8))
			if n == 255 {
				n += int(r.U(8))
			}
			if align {
				r.Pos = (r.Pos + 7) &^ 7
			}
			r.Pos += 8 * n
		case 5:
			skipProgram(r)
		case 6: // fill, and extensions
			n := int(r.U(4))
			if n == 15 {
				n += int(r.U(8)) - 1
			}
			end := r.Pos + 8*n
			if n > 0 && len(d.elements) > 0 && end <= 8*len(b) {
				d.extension(r, n)
			}
			r.Pos = end
		case 7:
			if r.Over {
				return nil, errShort
			}
			d.finish()
			return d.out, nil
		default:
			return nil, errors.New("aac: coupling channels aren't supported")
		}
		if r.Over || r.Pos > 8*len(b) {
			return nil, errShort
		}
	}
	return nil, errBroken
}

// extension reads extension_payload of n bytes, which belongs to the element
// before it. What is wrong in it costs only the high half.
func (d *Decoder) extension(r *h26x.Bits, n int) {
	kind := r.U(4)
	e := d.elements[len(d.elements)-1]
	if kind != 13 && kind != 14 || d.noHigh || e.id>>8 == 3 {
		return
	}
	if !d.high {
		if rates[d.rate].hz > 48000 {
			return
		}
		d.high = true
		d.Rate *= 2
	}
	s := d.sbr[e.id]
	if s == nil {
		s = &sbr{rate: 2 * rates[d.rate].hz}
		d.sbr[e.id] = s
	}
	if err := s.read(r, e.n == 2, kind == 14, 8*n-4); err != nil {
		s.had = false
	}
}

// finish makes the high half of each element.
func (d *Decoder) finish() {
	if !d.high {
		return
	}
	var out [][]float32
	for _, e := range d.elements {
		s := d.sbr[e.id]
		if s == nil {
			s = &sbr{rate: 2 * rates[d.rate].hz}
			d.sbr[e.id] = s
		}
		out = append(out, s.apply(d.out[e.at:e.at+e.n])...)
	}
	d.out = out
}

// pair reads channel_pair_element (4.4.2.1).
func (d *Decoder) pair(r *h26x.Bits, id int, emit func(int, *spectrum)) error {
	var common *info
	var mid []bool // by group and band
	if r.Flag() {
		var err error
		if common, err = d.info(r); err != nil {
			return err
		}
		mid = make([]bool, len(common.groups)*common.maxSFB)
		switch mask := r.U(2); mask {
		case 1, 2:
			for i := range mid {
				mid[i] = mask == 2 || r.Flag()
			}
		case 3:
			return errBroken
		}
	}
	left, err := d.channel(r, common)
	if err != nil {
		return err
	}
	right, err := d.channel(r, common)
	if err != nil {
		return err
	}
	d.fillNoise(left, nil, nil)
	d.fillNoise(right, left, mid)
	if common != nil {
		left.each(func(i, from, to int) {
			l, r := left.coef[from:to], right.coef[from:to]
			switch book := right.book[i]; {
			case book == bookIntensity || book == bookIntensity2:
				scale := math.Exp2(-float64(right.scale[i]) / 4)
				if (book == bookIntensity2) != mid[i] {
					scale = -scale
				}
				for k, v := range l {
					r[k] = v * scale
				}
			case mid[i] && book < books && left.book[i] < books:
				for k := range l {
					l[k], r[k] = l[k]+r[k], l[k]-r[k]
				}
			}
		})
	}
	emit(id, left)
	emit(id|1, right)
	return nil
}

// skipProgram passes a program_config_element (4.4.1.1).
func skipProgram(r *h26x.Bits) {
	r.U(4 + 2 + 4)
	front, side, back, lfe, data, coupling := int(r.U(4)), int(r.U(4)), int(r.U(4)), int(r.U(2)), int(r.U(3)), int(r.U(4))
	for _, n := range []int{4, 4, 3} { // mixdowns
		if r.Flag() {
			r.U(n)
		}
	}
	r.Pos += 5*(front+side+back+coupling) + 4*(lfe+data)
	r.Pos = (r.Pos + 7) &^ 7
	r.Pos += 8 * int(r.U(8))
}

// Stereo mixes a frame's channels to left and right.
func Stereo(c [][]float32) (left, right []float32) {
	switch len(c) {
	case 0:
		return nil, nil
	case 1:
		return c[0], c[0]
	case 2:
		return c[0], c[1]
	}
	// centre, front pair, then the rest: surround pairs and the subwoofer,
	// which small speakers do without
	left, right = make([]float32, len(c[0])), make([]float32, len(c[0]))
	const part = math.Sqrt2 / 2
	rest := c[3:]
	if len(c) >= 6 {
		rest = c[3 : len(c)-1]
	}
	for i := range left {
		l, r := c[1][i]+part*c[0][i], c[2][i]+part*c[0][i]
		for n, s := range rest {
			switch {
			case len(rest)%2 == 1 && n == len(rest)-1:
				l, r = l+part/2*s[i], r+part/2*s[i]
			case n%2 == 0:
				l += part * s[i]
			default:
				r += part * s[i]
			}
		}
		left[i], right[i] = l/2, r/2
	}
	return left, right
}
