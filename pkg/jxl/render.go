package jxl

import "math"

// mostSamples is how many pixels a picture can have.
const mostSamples = 1 << 26

// render makes the picture of what was read: filters, enlarging, colours and
// what earlier frames give. It returns nil for a frame that isn't to be shown.
func (f *frame) render() []*plane {
	f.gather()
	f.filter()
	d := f.d
	late := f.upsampling > 1
	for _, up := range f.extraUp {
		late = late && up == f.upsampling
	}
	up := func(c, by, w, h int) {
		if by > 1 {
			f.planes[c] = enlarge(f.planes[c], by, d.up[map[int]int{2: 0, 4: 1, 8: 2}[by]]).cut(w, h)
		}
	}
	if !late {
		// Smaller channels take the size of the picture as it is shown.
		for i, by := range f.extraUp {
			up(3+i, by, f.uw, f.uh)
		}
	}
	if f.patches != nil {
		f.drawPatches()
	}
	if f.splines != nil {
		f.splines.draw(f.planes)
	}
	for c := range f.planes {
		if c < 3 || late {
			up(c, f.upsampling, f.uw, f.uh)
		}
	}
	if f.noise != nil {
		f.addNoise()
	}
	if f.lfLevel > 0 {
		d.lf[f.lfLevel-1] = f.planes[:3]
	}
	if f.kept() && f.before {
		s := &stored{before: true}
		for _, p := range f.planes {
			s.planes = append(s.planes, &plane{p.w, p.h, append([]float32(nil), p.pix...)})
		}
		d.refs[f.save] = s
	}
	if !f.regular() && f.before {
		return nil
	}
	if f.ycbcr {
		fromYCbCr(f.planes)
	} else if d.xyb {
		d.fromXYB(f.planes)
	}
	if f.regular() {
		f.compose()
	}
	if f.kept() && !f.before {
		d.refs[f.save] = &stored{planes: f.planes}
	}
	if !f.visible() {
		return nil
	}
	return f.planes
}

// gather turns the samples that were read into planes of numbers from 0 to 1.
func (f *frame) gather() {
	list := f.list
	if f.full != nil {
		list = undoTransforms(f.full, list, f.d.depth.bits)
	}
	if f.modular {
		switch {
		case f.d.xyb:
			y, x, b := list[0].pix, list[1].pix, list[2].pix
			px, py, pb := newPlane(f.w, f.h), newPlane(f.w, f.h), newPlane(f.w, f.h)
			check(len(x) == len(y) && len(b) == len(y) && len(y) == len(py.pix), "the colours have different sizes")
			for i, v := range y {
				px.pix[i] = float32(x[i]) * f.quant[0]
				py.pix[i] = float32(v) * f.quant[1]
				pb.pix[i] = float32(int64(b[i])+int64(v)) * f.quant[2]
			}
			f.planes = []*plane{px, py, pb}
		case f.colours == 1:
			p := f.d.depth.plane(list[0])
			f.planes = []*plane{p, {p.w, p.h, append([]float32(nil), p.pix...)}, {p.w, p.h, append([]float32(nil), p.pix...)}}
		default:
			for _, c := range list[:3] {
				f.planes = append(f.planes, f.d.depth.plane(c))
			}
		}
	} else {
		f.planes = f.vardct.planes[:]
	}
	for i, c := range list[f.colours:] {
		f.planes = append(f.planes, f.d.extra[i].depth.plane(c))
	}
	f.list, f.full = nil, nil
	for c := range 3 {
		if f.hs[c] > 0 {
			f.planes[c] = widenChroma(f.planes[c].cut(ceilDiv(f.w, 1<<f.hs[c]), f.planes[c].h))
		}
		if f.vs[c] > 0 {
			f.planes[c] = heightenChroma(f.planes[c].cut(f.planes[c].w, ceilDiv(f.h, 1<<f.vs[c])))
		}
		f.planes[c] = f.planes[c].cut(f.w, f.h)
	}
}

// plane makes numbers from 0 to 1 of samples.
func (d depth) plane(c *channel) *plane {
	p := newPlane(c.w, c.h)
	if !d.float {
		by := float32(1 / float64(uint64(1)<<d.bits-1))
		for i, v := range c.pix {
			p.pix[i] = float32(v) * by
		}
		return p
	}
	m := d.bits - d.exp - 1
	bias := 1<<(d.exp-1) - 1
	for i, v := range c.pix {
		if d.bits == 32 {
			p.pix[i] = math.Float32frombits(uint32(v))
			continue
		}
		e, man := int(v>>m)&(1<<d.exp-1), float64(v&(1<<m-1))
		var x float64
		switch e {
		case 1<<d.exp - 1:
			x = math.MaxFloat32
			if man != 0 {
				x = 0
			}
		case 0:
			x = math.Ldexp(man, 1-bias-int(m))
		default:
			x = math.Ldexp(man+float64(int(1)<<m), e-bias-int(m))
		}
		if v>>(d.bits-1)&1 != 0 {
			x = -x
		}
		p.pix[i] = float32(x)
	}
	return p
}

func widenChroma(p *plane) *plane {
	o := newPlane(2*p.w, p.h)
	for y := range p.h {
		in, out := p.row(y), o.row(y)
		for x, v := range in {
			out[2*x] = 0.25*in[max(x-1, 0)] + 0.75*v
			out[2*x+1] = 0.25*in[min(x+1, p.w-1)] + 0.75*v
		}
	}
	return o
}

func heightenChroma(p *plane) *plane {
	o := newPlane(p.w, 2*p.h)
	for y := range p.h {
		up, in, down := p.row(max(y-1, 0)), p.row(y), p.row(min(y+1, p.h-1))
		one, two := o.row(2*y), o.row(2*y+1)
		for x, v := range in {
			one[x] = 0.25*up[x] + 0.75*v
			two[x] = 0.25*down[x] + 0.75*v
		}
	}
	return o
}

// mirror is the place inside n that stands for one outside.
func mirror(i, n int) int {
	for i < 0 || i >= n {
		if i < 0 {
			i = -i - 1
		} else {
			i = 2*n - 1 - i
		}
	}
	return i
}

// framed returns p with a border of n pixels, which mirrors what is inside.
func framed(p *plane, n int) *plane {
	o := newPlane(p.w+2*n, p.h+2*n)
	for y := range o.h {
		in, out := p.row(mirror(y-n, p.h)), o.row(y)
		copy(out[n:], in)
		for x := range n {
			out[n-1-x] = in[mirror(-1-x, p.w)]
			out[n+p.w+x] = in[mirror(p.w+x, p.w)]
		}
	}
	return o
}

// enlarge makes a plane by times larger, with the given weights.
func enlarge(p *plane, by int, weights []float32) *plane {
	n := by / 2
	k := make([][25]float32, by*by)
	for i := range 5 * n {
		for j := range 5 * n {
			y, x := min(i, j), max(i, j)
			w := weights[5*n*y-y*(y-1)/2+x-y]
			oy, ox, ty, tx := j/5, i/5, j%5, i%5
			my, mx := by-1-oy, by-1-ox
			k[oy*by+ox][ty*5+tx] = w
			k[my*by+ox][(4-ty)*5+tx] = w
			k[oy*by+mx][ty*5+4-tx] = w
			k[my*by+mx][(4-ty)*5+4-tx] = w
		}
	}
	in, o := framed(p, 2), newPlane(p.w*by, p.h*by)
	var v [25]float32
	for y := range p.h {
		for x := range p.w {
			low, high := float32(math.Inf(1)), float32(math.Inf(-1))
			for ty := range 5 {
				for tx, s := range in.pix[(y+ty)*in.w+x:][:5] {
					v[ty*5+tx] = s
					low, high = min(low, s), max(high, s)
				}
			}
			for oy := range by {
				out := o.pix[(y*by+oy)*o.w+x*by:][:by]
				for ox := range out {
					s := float32(0)
					for i, w := range &k[oy*by+ox] {
						s += v[i] * w
					}
					out[ox] = max(low, min(high, s))
				}
			}
		}
	}
	return o
}

// fromYCbCr takes the colours of JPEG files to red, green and blue.
func fromYCbCr(p []*plane) {
	b, g, r := p[0].pix, p[1].pix, p[2].pix
	for i, y := range g {
		cb, cr := b[i], r[i]
		y += 128.0 / 255
		b[i] = y + 1.402*cr
		g[i] = y - 0.299*1.402/0.587*cr - 0.114*1.772/0.587*cb
		r[i] = y + 1.772*cb
	}
}

// compose lays the frame on what an earlier one left.
func (f *frame) compose() {
	d := f.d
	plain := f.blend.mode == blendReplace
	for _, l := range f.extraBlend {
		plain = plain && l.mode == blendReplace
	}
	if plain && !f.crop {
		return
	}
	old := make([]*plane, len(f.planes))
	for c := range old {
		l := f.blend
		if c >= 3 {
			l = f.extraBlend[c-3]
		}
		if s := d.refs[l.source]; s != nil {
			check(!s.before, "a frame is laid on one whose colours differ")
			check(s.planes[c].w == d.width && s.planes[c].h == d.height, "a frame is laid on one of another size")
			old[c] = s.planes[c]
		} else {
			old[c] = newPlane(d.width, d.height)
		}
	}
	modes := make([]layer, 1+len(f.extraBlend))
	kind := [5]uint8{blendReplace: layNone, blendAdd: layAdd, blendBlend: layBelow, blendMulAdd: layAddBelow, blendMul: layMul}
	modes[0] = layer{kind[f.blend.mode], f.blend.alpha, f.blend.clamp}
	for i, l := range f.extraBlend {
		modes[1+i] = layer{kind[l.mode], l.alpha, l.clamp}
	}
	x0, x1 := max(f.x0, 0), min(f.x0+f.uw, d.width)
	top, under := make([][]float32, len(f.planes)), make([][]float32, len(f.planes))
	out := make([]*plane, len(f.planes))
	for c := range out {
		out[c] = &plane{d.width, d.height, append([]float32(nil), old[c].pix...)}
	}
	if x0 < x1 {
		for y := max(f.y0, 0); y < min(f.y0+f.uh, d.height); y++ {
			for c, p := range f.planes {
				top[c] = p.row(y - f.y0)[x0-f.x0 : x1-f.x0]
				under[c] = old[c].row(y)[x0:x1]
			}
			lay(top, under, modes, d.extra)
			for c := range out {
				copy(out[c].row(y)[x0:], top[c])
			}
		}
	}
	f.planes = out
}

// ways to lay one picture on another.
const (
	layNone = iota
	layReplace
	layAdd
	layMul
	layAbove
	layBelow
	layAddAbove
	layAddBelow
)

type layer struct {
	mode  uint8
	alpha int
	clamp bool
}

// lay changes a row of a picture, bg, by one of another, fg. With the modes
// "below", fg goes below bg.
func lay(bg, fg [][]float32, modes []layer, extra []extraChannel) {
	idle, alphas := true, false
	for _, m := range modes {
		idle = idle && m.mode == layNone
	}
	if idle {
		return
	}
	for _, e := range extra {
		alphas = alphas || e.kind == kindAlpha
	}
	n := len(bg[0])
	was := make([][]float32, len(extra))
	for i := range extra {
		was[i] = append([]float32(nil), bg[3+i]...)
	}
	one := func(m layer, c int) {
		b, s := bg[c][:n], fg[c][:n]
		limit := func(v float32) float32 {
			if m.clamp {
				return max(0, min(1, v))
			}
			return v
		}
		own := c == 3+m.alpha
		switch m.mode {
		case layReplace:
			copy(b, s)
		case layAdd:
			for x, v := range s {
				b[x] += v
			}
		case layMul:
			for x, v := range s {
				b[x] *= limit(v)
			}
		case layAddAbove, layAddBelow:
			switch {
			case c < 3 && !alphas:
				for x, v := range s {
					b[x] += v
				}
			case m.mode == layAddAbove && !own:
				for x, a := range fg[3+m.alpha][:n] {
					b[x] += s[x] * limit(a)
				}
			case m.mode == layAddBelow && own:
				copy(b, s)
			case m.mode == layAddBelow:
				for x, a := range was[m.alpha] {
					b[x] = s[x] + b[x]*limit(a)
				}
			}
		case layAbove, layBelow:
			if c < 3 && !alphas {
				if m.mode == layAbove {
					copy(b, s)
				}
				return
			}
			ta, ba := fg[3+m.alpha][:n], was[m.alpha]
			if m.mode == layBelow {
				ta, ba = ba, ta
			}
			for x := range b {
				t, u := s[x], b[x]
				if m.mode == layBelow {
					t, u = u, t
				}
				a := limit(ta[x])
				all := 1 - (1-a)*(1-ba[x])
				switch {
				case own:
					b[x] = all
				case extra[m.alpha].associated:
					b[x] = t + u*(1-a)
				case all > 0:
					b[x] = (t*a + u*ba[x]*(1-a)) / all
				default:
					b[x] = 0
				}
			}
		}
	}
	for i := range extra {
		one(modes[1+i], 3+i)
	}
	for c := range 3 {
		one(modes[0], c)
	}
	if m := modes[0]; alphas && (m.mode == layAbove || m.mode == layBelow) {
		one(m, 3+m.alpha)
	}
}
