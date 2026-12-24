package aac

import (
	"errors"
	"math"

	"godeep/pkg/h26x"
)

// Spectral band replication (ISO/IEC 14496-3 4.6.18), the HE in HE-AAC: the
// stream has the lower half of the spectrum at half the sampling rate, and a
// rough description of how to make the upper half of it.

const (
	bookEnvTime15 = iota // in steps of 1.5 dB, against the envelope before
	bookEnvBand15        // against the band below
	bookPanTime15
	bookPanBand15
	bookEnvTime30
	bookEnvBand30
	bookPanTime30
	bookPanBand30
	bookNoiseTime
	bookNoisePanTime
)

var errSBR = errors.New("aac: the description of the high half is damaged")

// booksOf makes trees of code books, as trees has them.
func booksOf(data [10]bookData) (t [10][][2]int16) {
	for b, d := range data {
		t[b] = [][2]int16{{}}
		code, last := uint32(0), 0
		for i := 0; i < len(d.codes); i += 2 {
			bits := int(d.codes[i+1])
			if last > 0 {
				if code++; bits > last {
					code <<= bits - last
				} else {
					code >>= last - bits
				}
			}
			last = bits
			n := 0
			for j := bits - 1; j >= 0; j-- {
				bit := code >> j & 1
				if j == 0 {
					t[b][n][bit] = ^int16(d.codes[i])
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
}

var sbrBooks = booksOf(sbrBookData)

// walk reads a symbol by a tree.
func walk(r *h26x.Bits, tree [][2]int16) int {
	n := int16(0)
	for !r.Over {
		if n = tree[n][r.Bit()]; n < 0 {
			return int(^n)
		}
	}
	return 0
}

func sbrSymbol(r *h26x.Bits, book int) int { return walk(r, sbrBooks[book]) + sbrBookData[book].offset }

// grid is how a frame's time is divided: borders in slots of two QMF slots.
type grid struct {
	class     int
	env       []int // borders of the envelopes
	noise     []int // and of the noise
	fine      []int // the bands of each envelope: 0 coarse, 1 fine
	transient int   // the envelope that begins with one, or -1
}

func (g *grid) envelopes() int { return len(g.env) - 1 }

// sbrChannel is one channel's state.
type sbrChannel struct {
	grid             grid
	coarse           bool // steps of 3 dB, this frame
	envTime          []bool
	noiseTime        [2]bool
	invert           [5]int
	env              [][]int // of this frame
	noise            [][]int
	harmonic         []bool
	envEnergy, floor [][]float64

	// From the frame before:
	lastEnv    []int
	lastFine   int
	lastNoise  []int
	lastInvert [5]int
	chirp      [5]float64
	lastEnd    int      // where its last envelope ended, past the frame
	lastShort  bool     // a transient begins with this frame
	sines      [64]bool // that sounded at its end
	gains      [4][]float64
	noises     [4][]float64
	noiseAt    int
	sineAt     int

	in    analysis
	low   [slots + 8][coreBands]complex128 // the first 8 slots are of the frame before
	above [2*slots - slots/2 + 8][allBands]complex128
	out   synthesis
}

// sbr is what an element has of its own, for its one or two channels.
type sbr struct {
	rate      int // of the output
	ready     bool
	header    sbrHeader
	bands     *sbrBands
	lastBands *sbrBands
	limits    []int
	fresh     bool // the bands changed with this frame
	coupled   bool
	ch        [2]sbrChannel
	stereo    *parametric
	had       bool // this frame has a description
}

// read takes an extension_payload of n bits at r (4.4.2.8). pair is whether
// it is for two channels.
func (s *sbr) read(r *h26x.Bits, pair, check bool, n int) error {
	end := r.Pos + n
	s.had = false
	if check {
		r.U(10)
	}
	if r.Flag() {
		h := sbrHeader{scale: 2, alter: 1, noise: 2, limiter: 2, gain: 2, interpolate: true}
		h.fine = !r.Flag()
		h.start, h.stop, h.cross = int(r.U(4)), int(r.U(4)), int(r.U(3))
		r.U(2)
		more, most := r.Flag(), r.Flag()
		if more {
			h.scale, h.alter, h.noise = int(r.U(2)), int(r.Bit()), int(r.U(2))
		}
		if most {
			h.limiter, h.gain, h.interpolate, h.smooth = int(r.U(2)), int(r.U(2)), r.Flag(), !r.Flag()
		}
		if r.Over {
			return errShort
		}
		if !s.ready || !h.sameBands(s.header) {
			b, err := h.bands(s.rate)
			if err != nil {
				s.ready = false
				return err
			}
			s.bands, s.fresh, s.ready = b, true, true
		}
		s.header, s.limits = h, s.bands.limits(h.limiter)
	}
	if !s.ready {
		return nil // until there is a header
	}
	if err := s.data(r, pair, end); err != nil {
		return err
	}
	if r.Over || r.Pos > end {
		return errShort
	}
	s.had = true
	return nil
}

func (s *sbr) data(r *h26x.Bits, pair bool, end int) error {
	a, b := &s.ch[0], &s.ch[1]
	if r.Flag() { // reserved
		r.U(4)
		if pair {
			r.U(4)
		}
	}
	s.coupled = pair && r.Flag()
	chans := []*sbrChannel{a}
	if pair {
		chans = append(chans, b)
	}
	for i, c := range chans {
		if i == 1 && s.coupled {
			b.grid, b.coarse = a.grid, a.coarse
			continue
		}
		if err := s.readGrid(r, c); err != nil {
			return err
		}
	}
	for _, c := range chans {
		c.envTime = make([]bool, c.grid.envelopes())
		for i := range c.envTime {
			c.envTime[i] = r.Flag()
		}
		for i := range c.grid.noise[1:] {
			c.noiseTime[i] = r.Flag()
		}
	}
	for i, c := range chans {
		c.lastInvert = c.invert
		if i == 1 && s.coupled {
			c.invert = a.invert
			continue
		}
		for i := range s.bands.noise[1:] {
			c.invert[i] = int(r.U(2))
		}
	}
	if s.coupled {
		for i, c := range chans {
			if err := errors.Join(s.readEnvelopes(r, c, i == 1), s.readNoise(r, c, i == 1)); err != nil {
				return err
			}
		}
	} else {
		for _, c := range chans {
			if err := s.readEnvelopes(r, c, false); err != nil {
				return err
			}
		}
		for _, c := range chans {
			if err := s.readNoise(r, c, false); err != nil {
				return err
			}
		}
	}
	for _, c := range chans {
		c.harmonic = make([]bool, len(s.bands.res[1])-1)
		if r.Flag() {
			for i := range c.harmonic {
				c.harmonic[i] = r.Flag()
			}
		}
	}
	if r.Flag() {
		n := int(r.U(4))
		if n == 15 {
			n += int(r.U(8))
		}
		to := r.Pos + 8*n
		if to > end {
			return errShort
		}
		for to-r.Pos > 7 {
			if r.U(2) != 2 || pair { // no parametric stereo
				break
			}
			if s.stereo == nil {
				s.stereo = &parametric{}
			}
			if s.stereo.read(r) != nil {
				break // it goes on as it was, or in both channels alike
			}
		}
		r.Pos = to
	}
	s.levels(chans)
	return nil
}

// readGrid reads sbr_grid, and works out what follows from it (4.6.18.3.3).
func (s *sbr) readGrid(r *h26x.Bits, c *sbrChannel) error {
	const end = frame / allBands // 16
	c.coarse = !s.header.fine
	g := grid{class: int(r.U(2)), transient: -1}
	pointer := 0
	point := func(n int) {
		bits := 0
		for 1<<bits < n+1 {
			bits++
		}
		pointer = int(r.U(bits))
	}
	relative := func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = 2*int(r.U(2)) + 2
		}
		return out
	}
	// build makes the borders of what is said from each side.
	build := func(from, to int, lead, trail []int) {
		g.env = []int{from}
		for _, d := range lead {
			from += d
			g.env = append(g.env, from)
		}
		back := []int{to}
		for _, d := range trail {
			to -= d
			back = append(back, to)
		}
		for i := len(back) - 1; i >= 0; i-- {
			g.env = append(g.env, back[i])
		}
	}
	n := 0
	switch g.class {
	case 0:
		n = 1 << r.U(2)
		fine := int(r.Bit())
		for i := 0; i < n; i++ {
			g.env = append(g.env, i*end/n)
			g.fine = append(g.fine, fine)
		}
		g.env = append(g.env, end)
		if n == 1 {
			c.coarse = false
		}
	case 1:
		to := int(r.U(2)) + end
		trail := relative(int(r.U(2)))
		build(0, to, nil, trail)
		n = len(trail) + 1
		point(n)
		g.fine = make([]int, n)
		for i := range g.fine {
			g.fine[n-1-i] = int(r.Bit())
		}
	case 2:
		from := int(r.U(2))
		lead := relative(int(r.U(2)))
		build(from, end, lead, nil)
		n = len(lead) + 1
		point(n)
		g.fine = make([]int, n)
		for i := range g.fine {
			g.fine[i] = int(r.Bit())
		}
	case 3:
		from, to := int(r.U(2)), int(r.U(2))+end
		a, b := int(r.U(2)), int(r.U(2))
		lead := relative(a)
		trail := relative(b)
		build(from, to, lead, trail)
		n = a + b + 1
		point(n)
		g.fine = make([]int, n)
		for i := range g.fine {
			g.fine[i] = int(r.Bit())
		}
	}
	if n > 5 || pointer > n+1 {
		return errSBR
	}
	for i := 1; i <= n; i++ {
		if g.env[i] <= g.env[i-1] {
			return errSBR
		}
	}
	middle := n / 2
	switch {
	case g.class == 2:
		if middle = 1; pointer == 1 {
			middle = n - 1
		} else if pointer > 1 {
			middle = pointer - 1
			g.transient = pointer - 1
		}
	case g.class == 1 || g.class == 3:
		if middle = n - 1; pointer > 1 {
			middle = n + 1 - pointer
		}
		if pointer > 0 {
			g.transient = n + 1 - pointer
		}
	}
	if g.noise = []int{g.env[0], g.env[n]}; n > 1 {
		g.noise = []int{g.env[0], g.env[middle], g.env[n]}
	}
	c.grid = g
	return nil
}

// readEnvelopes reads how loud the bands are, pan or not (4.6.18.3.5).
func (s *sbr) readEnvelopes(r *h26x.Bits, c *sbrChannel, pan bool) error {
	book, bits, step := bookEnvTime15, 7, 1
	if pan {
		book, bits, step = bookPanTime15, 6, 2
	}
	if c.coarse {
		book, bits = book+bookEnvTime30, bits-1
	}
	c.env = nil
	last, lastFine := c.lastEnv, c.lastFine
	if s.fresh {
		last = nil
	}
	for i, fine := range c.grid.fine {
		borders := s.bands.res[fine]
		e := make([]int, len(borders)-1)
		if !c.envTime[i] {
			e[0] = int(r.U(bits)) * step
			for k := 1; k < len(e); k++ {
				e[k] = e[k-1] + sbrSymbol(r, book+1)*step
			}
		} else {
			before := s.bands.res[lastFine]
			j := 0
			for k := range e {
				for j+1 < len(before)-1 && before[j+1] <= borders[k] {
					j++
				}
				if j < len(last) {
					e[k] = last[j]
				}
				e[k] += sbrSymbol(r, book) * step
			}
		}
		for _, v := range e {
			if v < 0 || v > 127 {
				return errSBR
			}
		}
		c.env = append(c.env, e)
		last, lastFine = e, fine
	}
	c.lastEnv, c.lastFine = last, lastFine
	return nil
}

func (s *sbr) readNoise(r *h26x.Bits, c *sbrChannel, pan bool) error {
	time, band, step := bookNoiseTime, bookEnvBand30, 1
	if pan {
		time, band, step = bookNoisePanTime, bookPanBand30, 2
	}
	last := c.lastNoise
	if s.fresh {
		last = nil
	}
	c.noise = nil
	for i := range c.grid.noise[1:] {
		q := make([]int, len(s.bands.noise)-1)
		if !c.noiseTime[i] {
			q[0] = int(r.U(5)) * step
			for k := 1; k < len(q); k++ {
				q[k] = q[k-1] + sbrSymbol(r, band)*step
			}
		} else {
			for k := range q {
				if k < len(last) {
					q[k] = last[k]
				}
				q[k] += sbrSymbol(r, time) * step
			}
		}
		for _, v := range q {
			if v < 0 || v > 30 {
				return errSBR
			}
		}
		c.noise = append(c.noise, q)
		last = q
	}
	c.lastNoise = last
	return nil
}

// levels turns the numbers into energies, and the sum and balance of coupled
// channels into two (4.6.18.3.5).
func (s *sbr) levels(chans []*sbrChannel) {
	div := func(c *sbrChannel) float64 {
		if c.coarse {
			return 1
		}
		return 2
	}
	each := func(in [][]int, f func(i, k int) float64) [][]float64 {
		out := make([][]float64, len(in))
		for i := range in {
			out[i] = make([]float64, len(in[i]))
			for k := range out[i] {
				out[i][k] = f(i, k)
			}
		}
		return out
	}
	if s.coupled {
		a, b := chans[0], chans[1]
		d := div(a)
		side := func(sign float64) func(i, k int) float64 {
			return func(i, k int) float64 {
				return 64 * math.Exp2(float64(a.env[i][k])/d+1) / (1 + math.Exp2(sign*(12-float64(b.env[i][k])/d)))
			}
		}
		a.envEnergy, b.envEnergy = each(a.env, side(1)), each(a.env, side(-1))
		quiet := func(sign float64) func(i, k int) float64 {
			return func(i, k int) float64 {
				return math.Exp2(7-float64(a.noise[i][k])) / (1 + math.Exp2(sign*float64(12-b.noise[i][k])))
			}
		}
		a.floor, b.floor = each(a.noise, quiet(1)), each(a.noise, quiet(-1))
		return
	}
	for _, c := range chans {
		d := div(c)
		c.envEnergy = each(c.env, func(i, k int) float64 { return 64 * math.Exp2(float64(c.env[i][k])/d) })
		c.floor = each(c.noise, func(i, k int) float64 { return math.Exp2(6 - float64(c.noise[i][k])) })
	}
}

// apply turns a frame of an element's channels into twice as many samples.
func (s *sbr) apply(in [][]float32) [][]float32 {
	var x [2][slots + 6][allBands]complex128
	for i := range in {
		c := &s.ch[i]
		copy(c.low[:8], c.low[slots:])
		for t := 0; t < slots; t++ {
			c.in.slot(in[i][t*coreBands:], c.low[8+t][:])
			for k := range c.low[8+t] {
				c.low[8+t][k] *= 32768
			}
		}
		s.combine(c, x[i][:])
	}
	n := len(in)
	if s.stereo != nil && n == 1 {
		top := coreBands
		if s.bands != nil {
			top = s.bands.first + s.bands.count
		}
		if s.stereo.apply(&x[0], &x[1], top) {
			n = 2
		}
	}
	out := make([][]float32, n)
	for i := range out {
		out[i] = make([]float32, 2*frame)
		for t := 0; t < slots; t++ {
			for k := range x[i][t] {
				x[i][t][k] /= 32768
			}
			s.ch[i].out.slot(x[i][t][:], out[i][t*allBands:])
		}
	}
	if s.had {
		s.lastBands, s.fresh = s.bands, false
	}
	s.had = false
	return out
}

// combine puts the low half and the one made from it together
// (4.6.18.5). x[t] is of slot t.
func (s *sbr) combine(c *sbrChannel, x [][allBands]complex128) {
	if !s.had { // the low half alone
		for t := range x {
			copy(x[t][:coreBands], c.low[t+2][:])
		}
		c.lastEnd = 0
		c.above = [len(c.above)][allBands]complex128{}
		return
	}
	// What the frame before made past its end comes first.
	copy(c.above[:], c.above[slots:])
	clear(c.above[len(c.above)-slots:])
	before := s.lastBands
	if before == nil {
		before = s.bands
	} else if s.fresh {
		for t := range c.low[:8] {
			clear(c.low[t][before.first:]) // it was not the low half's
		}
	}
	s.adjust(c)
	for t := range x {
		b := s.bands
		if t < c.lastEnd {
			b = before
		}
		copy(x[t][:b.first], c.low[t+2][:b.first])
		copy(x[t][b.first:], c.above[t][b.first:b.first+b.count])
	}
	c.lastEnd = max(0, 2*c.grid.env[c.grid.envelopes()]-slots)
}
