package jxl

const (
	leastSigma  = -3.90524291751269967465540850526868
	inverseBase = -1.1715728752538099024
)

// filter smooths what the lossy kind leaves at the edges of blocks.
func (f *frame) filter() {
	r := &f.frameHeader.filter
	if r.gab {
		for c := range 3 {
			f.planes[c] = gaborish(f.planes[c], r.gabWeights[c])
		}
	}
	if r.iters == 0 {
		return
	}
	sigma := &plane{w: ceilDiv(f.w, 8), h: ceilDiv(f.h, 8)}
	if f.modular {
		sigma.pix = make([]float32, sigma.w*sigma.h)
		for i := range sigma.pix {
			sigma.pix[i] = inverseBase / r.sigma
		}
	} else {
		sigma = f.vardct.sigma(f)
	}
	if r.iters >= 3 {
		f.edges(sigma, r.sigma0, [][2]int{{1, 0}, {2, 0}, {0, 1}, {0, 2}, {1, 1}, {-1, 1}}, true)
	}
	f.edges(sigma, 1, [][2]int{{1, 0}, {0, 1}}, true)
	if r.iters >= 2 {
		f.edges(sigma, r.sigma2, [][2]int{{1, 0}, {0, 1}}, false)
	}
}

func gaborish(p *plane, w [2]float32) *plane {
	all := 1 / (1 + 4*w[0] + 4*w[1])
	w1, w2 := w[0]*all, w[1]*all
	in, o := framed(p, 1), newPlane(p.w, p.h)
	for y := range p.h {
		a, b, c := in.row(y)[:p.w+2], in.row(y + 1)[:p.w+2], in.row(y + 2)[:p.w+2]
		out := o.row(y)
		for x := range out {
			out[x] = b[x+1]*all + (a[x+1]+b[x]+b[x+2]+c[x+1])*w1 + (a[x]+a[x+2]+c[x]+c[x+2])*w2
		}
	}
	return o
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// edges is one pass of the filter that keeps edges: each pixel becomes a mean
// of those around it, and those that look unlike it count less. Each step is
// also gone the other way. With plus, not only the two pixels are compared but
// also the four next to each.
func (f *frame) edges(sigma *plane, scale float32, steps [][2]int, plus bool) {
	r := &f.frameHeader.filter
	const pad = 6
	w, h := f.w, f.h
	var in [3]*plane
	for c := range in {
		in[c] = framed(f.planes[c], pad)
	}
	stride := in[0].w
	inside := 1.65 * scale
	border := inside * r.border
	// How unlike two pixels a step apart are is needed for both.
	apart := make([][]float32, len(steps))
	offs := make([]int, len(steps))
	diff := make([]float32, len(in[0].pix))
	for i, s := range steps {
		offs[i] = s[1]*stride + s[0]
		off := offs[i]
		// one more than the steps on each side
		for y := pad - 3; y < h+pad+3; y++ {
			from, to := y*stride+pad-3, y*stride+w+pad+3
			d := diff[from:to]
			a0, b0 := in[0].pix[from:to], in[0].pix[from+off:to+off]
			a1, b1 := in[1].pix[from:to], in[1].pix[from+off:to+off]
			a2, b2 := in[2].pix[from:to], in[2].pix[from+off:to+off]
			for x := range d {
				d[x] = absf(a0[x]-b0[x])*r.scale[0] + absf(a1[x]-b1[x])*r.scale[1] + absf(a2[x]-b2[x])*r.scale[2]
			}
		}
		apart[i] = make([]float32, len(diff))
		if !plus {
			copy(apart[i], diff)
			continue
		}
		for y := pad - 2; y < h+pad+2; y++ {
			from, to := y*stride+pad-2, y*stride+w+pad+2
			o := apart[i][from:to]
			up, down := diff[from-stride:to-stride], diff[from+stride:to+stride]
			mid := diff[from-1 : to+1]
			for x := range o {
				o[x] = mid[x+1] + up[x] + down[x] + mid[x] + mid[x+2]
			}
		}
	}
	var out [3]*plane
	for c := range out {
		out[c] = newPlane(w, h)
	}
	p0, p1, p2 := in[0].pix, in[1].pix, in[2].pix
	for y := range h {
		sig := sigma.row(y >> 3)
		o0, o1, o2 := out[0].row(y), out[1].row(y), out[2].row(y)
		edge := y&7 == 0 || y&7 == 7
		for x := range o0 {
			at := (y+pad)*stride + x + pad
			s := sig[x>>3]
			v0, v1, v2 := p0[at], p1[at], p2[at]
			if s < leastSigma {
				o0[x], o1[x], o2[x] = v0, v1, v2
				continue
			}
			if edge || x&7 == 0 || x&7 == 7 {
				s *= border
			} else {
				s *= inside
			}
			all := float32(1)
			for i, off := range offs {
				a := apart[i]
				if k := 1 + a[at]*s; k > 0 {
					all += k
					v0 += p0[at+off] * k
					v1 += p1[at+off] * k
					v2 += p2[at+off] * k
				}
				if k := 1 + a[at-off]*s; k > 0 {
					all += k
					v0 += p0[at-off] * k
					v1 += p1[at-off] * k
					v2 += p2[at-off] * k
				}
			}
			all = 1 / all
			o0[x], o1[x], o2[x] = v0*all, v1*all, v2*all
		}
	}
	for c := range out {
		f.planes[c] = out[c]
	}
}
