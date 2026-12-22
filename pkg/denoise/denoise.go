// Package denoise takes a camera's noise out of a film, picture by picture:
// where nothing moves a pixel becomes the average of its last pictures,
// where something moves the new picture is kept. What counts as moving is
// measured against the noise the film itself has at that brightness, so a
// well lit, clean picture is hardly touched.
//
// An encoder pays for noise as if it were detail, and noise is new in every
// picture.
package denoise

// Filter is one film's filter. Its methods may not be called concurrently.
//
// It works in cells of 2x2 pixels and their one CbCr pair. A cell moves if
// the mean difference of the 3x3 cells around it, in brightness or in
// either colour, is more than noise explains.
type Filter struct {
	// Run calls f(0) to f(n-1), in any order or at once, and returns when all
	// have. nil: one after the other.
	Run func(n int, f func(i int))

	w, h, cw, ch int      // pixels and cells
	avg          []uint16 // the average as NV12, frac bits behind the point
	age          []uint8  // of each cell: how many pictures are in the average, less one
	diff         [planes][]int16
	noise        [planes][levels]float64 // typical size of a mean difference where nothing moves
	scale        [planes][levels]int32   // turns the sum of 9 differences into movement
	strip        []strip
	out          []byte
	seen         bool
}

const (
	planes  = 3 // Y, Cb, Cr
	frac    = 7
	levels  = 16 // of brightness, each with its own noise
	bins    = 256
	binLog  = 4  // a bin is 1/16 wide
	longest = 15 // pictures in the average at most, less one
	strips  = 16

	tolerance = 3.0 // deviations of noise that aren't movement yet
	still     = 256 // movement, in 256ths of the tolerance: up to this the average is kept
	moving    = 512 // and from this on it is worth nothing
)

// strip is what one part of the picture needs for itself.
type strip struct {
	cols [planes][]int32
	hist [planes][levels][bins]uint32
}

// New is a filter for pictures of w by h pixels, both even and at least 4.
func New(w, h int) *Filter {
	f := &Filter{w: w, h: h, cw: w / 2, ch: h / 2, avg: make([]uint16, w*h*3/2), age: make([]uint8, w*h/4),
		out: make([]byte, w*h*3/2), strip: make([]strip, strips)}
	for p := range f.diff {
		f.diff[p] = make([]int16, w*h/4)
		for i := range f.strip {
			f.strip[i].cols[p] = make([]int32, f.cw)
		}
	}
	return f
}

// Noise is the film's noise as the filter sees it, in levels of 0 to 255 at
// medium brightness: the deviation of 6x6 pixels' mean from one picture to
// the next. For a log line.
func (f *Filter) Noise() float64 { return f.noise[0][levels/2] }

// Picture filters the film's next picture, 8-bit 4:2:0 with CbCr pairs, and
// returns it packed (rows of w bytes). The result is valid until the next
// call.
func (f *Filter) Picture(y []byte, yStride int, cbcr []byte, cStride int) (luma, chroma []byte) {
	luma, chroma = f.out[:f.w*f.h], f.out[f.w*f.h:]
	if !f.seen {
		f.seen = true
		for r := range f.h {
			f.first(r, y[r*yStride:][:f.w])
		}
		for r := range f.ch {
			f.first(f.h+r, cbcr[r*cStride:][:f.w])
		}
		return luma, chroma
	}
	f.run(func(i int) { f.compare(y, yStride, cbcr, cStride, i*f.ch/strips, (i+1)*f.ch/strips) })
	f.run(func(i int) { f.measure(&f.strip[i], i*f.ch/strips, (i+1)*f.ch/strips) })
	f.learn()
	f.run(func(i int) { f.blend(&f.strip[i], y, yStride, cbcr, cStride, i*f.ch/strips, (i+1)*f.ch/strips) })
	return luma, chroma
}

func (f *Filter) first(r int, row []byte) {
	copy(f.out[r*f.w:], row)
	avg := f.avg[r*f.w:][:f.w]
	for x, v := range row {
		avg[x] = uint16(v) << frac
	}
}

func (f *Filter) run(g func(i int)) {
	if f.Run != nil {
		f.Run(strips, g)
		return
	}
	for i := range strips {
		g(i)
	}
}

// compare fills in diff: the new picture less the average, by cells.
func (f *Filter) compare(y []byte, yStride int, cbcr []byte, cStride, r0, r1 int) {
	w, cw := f.w, f.cw
	for r := r0; r < r1; r++ {
		a, b, c := y[2*r*yStride:][:w], y[(2*r+1)*yStride:][:w], cbcr[r*cStride:][:w]
		aa, ab, ac := f.avg[2*r*w:][:w], f.avg[(2*r+1)*w:][:w], f.avg[(f.h+r)*w:][:w]
		dy, du, dv := f.diff[0][r*cw:][:cw], f.diff[1][r*cw:][:cw], f.diff[2][r*cw:][:cw]
		for i := range cw {
			x := 2 * i
			if x+1 >= w {
				break
			}
			sum := (int32(a[x])+int32(a[x+1])+int32(b[x])+int32(b[x+1]))<<frac -
				int32(aa[x]) - int32(aa[x+1]) - int32(ab[x]) - int32(ab[x+1])
			dy[i] = int16(sum >> 2)
			du[i] = int16(int32(c[x])<<frac - int32(ac[x]))
			dv[i] = int16(int32(c[x+1])<<frac - int32(ac[x+1]))
		}
	}
}

func (f *Filter) level(r, i int) int { return int(f.avg[2*r*f.w+2*i]>>(frac+4)) & (levels - 1) }

// measure counts how large the mean differences are, by brightness, at one
// cell in nine.
func (f *Filter) measure(s *strip, r0, r1 int) {
	s.hist = [planes][levels][bins]uint32{}
	for r := max(r0, 1); r < min(r1, f.ch-1); r += 3 {
		for p := range planes {
			a, b, c := f.diff[p][(r-1)*f.cw:][:f.cw], f.diff[p][r*f.cw:][:f.cw], f.diff[p][(r+1)*f.cw:][:f.cw]
			for i := 1; i < f.cw-1; i += 3 {
				sum := int32(a[i-1]) + int32(a[i]) + int32(a[i+1]) + int32(b[i-1]) + int32(b[i]) + int32(b[i+1]) +
					int32(c[i-1]) + int32(c[i]) + int32(c[i+1])
				s.hist[p][f.level(r, i)][min(max(sum, -sum)/9>>(frac-binLog), bins-1)]++
			}
		}
	}
}

// learn turns the counts into scales. The smaller differences are where
// nothing moves: of Gaussian noise 40% are below 0.524 of its deviation.
func (f *Filter) learn() {
	for p := range planes {
		noise := &f.noise[p]
		for l := range levels {
			var all [bins]uint32
			n := uint32(0)
			for near := max(l-1, 0); near <= min(l+1, levels-1); near++ { // noise changes slowly with brightness
				for s := range f.strip {
					for b, c := range f.strip[s].hist[p][near] {
						all[b] += c
						n += c
					}
				}
			}
			if n < 100 {
				continue
			}
			sum, at, want := uint32(0), 0, n*2/5
			for sum+all[at] < want {
				sum += all[at]
				at++
			}
			dev := (float64(at) + float64(want-sum)/float64(all[at])) / (1 << binLog) / 0.524
			if noise[l] == 0 || dev < noise[l] {
				noise[l] = dev
			} else { // movement looks like more noise: believe it slowly
				noise[l] += (dev - noise[l]) / 16
			}
		}
		for l := range levels {
			dev := noise[l]
			for d := 1; dev == 0 && d < levels; d++ { // not seen yet: as the nearest
				dev = max(noise[max(l-d, 0)], noise[min(l+d, levels-1)])
			}
			// At least a third of a level counts as still.
			f.scale[p][l] = int32(still * (1 << 14) / (max(tolerance*dev, 0.33) * 9 * (1 << frac)))
		}
	}
}

// weight[a] is the new picture's share, of 256, when a+1 pictures are in the
// average.
var weight = func() (w [longest + 1]int32) {
	for a := range w {
		w[a] = int32(256 / (a + 2))
	}
	return w
}()

// blend moves the average towards the new picture and writes it out.
func (f *Filter) blend(s *strip, y []byte, yStride int, cbcr []byte, cStride, r0, r1 int) {
	w, cw := f.w, f.cw
	row := func(p, r int) []int16 { return f.diff[p][min(max(r, 0), f.ch-1)*cw:][:cw] } // the edges repeat
	for p := range s.cols {
		cols, a, b := s.cols[p], row(p, r0-1), row(p, r0)
		for i := range cols {
			cols[i] = int32(a[i]) + int32(b[i])
		}
	}
	for r := r0; r < r1; r++ {
		var in, out [planes][]int16
		for p := range planes {
			in[p], out[p] = row(p, r+1), row(p, r-1)
			cols := s.cols[p][:cw]
			for i, d := range in[p][:cw] {
				cols[i] += int32(d)
			}
		}
		cy, cu, cv := s.cols[0][:cw], s.cols[1][:cw], s.cols[2][:cw]
		a, b, c := y[2*r*yStride:][:w], y[(2*r+1)*yStride:][:w], cbcr[r*cStride:][:w]
		aa, ab, ac := f.avg[2*r*w:][:w], f.avg[(2*r+1)*w:][:w], f.avg[(f.h+r)*w:][:w]
		oa, ob, oc := f.out[2*r*w:][:w], f.out[(2*r+1)*w:][:w], f.out[(f.h+r)*w:][:w]
		age := f.age[r*cw:][:cw]
		for i := range cw {
			x, l, h := 2*i, max(i-1, 0), min(i+1, cw-1)
			if x+1 >= w {
				break
			}
			level := aa[x] >> (frac + 4) & (levels - 1)
			move := movement(cy[l]+cy[i]+cy[h], f.scale[0][level])
			move = max(move, movement(cu[l]+cu[i]+cu[h], f.scale[1][level]), movement(cv[l]+cv[i]+cv[h], f.scale[2][level]))
			n := age[i]
			k := weight[n&longest]
			if move <= still {
				age[i] = min(n+1, longest)
			} else {
				m := min(move, moving) - still
				k += (256 - k) * m / (moving - still)
				age[i] = uint8(int32(n) * (moving - still - m) / (moving - still))
			}
			aa[x], oa[x] = mix(aa[x], a[x], k)
			aa[x+1], oa[x+1] = mix(aa[x+1], a[x+1], k)
			ab[x], ob[x] = mix(ab[x], b[x], k)
			ab[x+1], ob[x+1] = mix(ab[x+1], b[x+1], k)
			ac[x], oc[x] = mix(ac[x], c[x], k)
			ac[x+1], oc[x+1] = mix(ac[x+1], c[x+1], k)
		}
		for p := range planes {
			cols := s.cols[p][:cw]
			for i, d := range out[p][:cw] {
				cols[i] -= int32(d)
			}
		}
	}
}

func movement(sum, scale int32) int32 {
	return int32(min(int64(max(sum, -sum))*int64(scale)>>14, moving))
}

func mix(avg uint16, v byte, k int32) (uint16, byte) {
	n := int32(avg) + ((int32(v)<<frac-int32(avg))*k+128)>>8
	return uint16(n), byte(min((n+1<<(frac-1))>>frac, 255))
}
