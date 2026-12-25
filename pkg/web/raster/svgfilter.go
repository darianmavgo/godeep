package skia

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// SVGFilter is a <filter>: steps that make a picture of what an element paints.
type SVGFilter struct {
	attrs map[string]string
	steps []filterStep
}

type filterStep struct {
	tag   string
	attrs map[string]string
	kids  []filterStep
}

// NewSVGFilter reads the <filter> n.
func NewSVGFilter(n *dom.Node) *SVGFilter {
	s := readStep(n, 0)
	return &SVGFilter{s.attrs, s.kids}
}

func readStep(n *dom.Node, depth int) filterStep {
	s := filterStep{tag: strings.ToLower(n.Tag), attrs: make(map[string]string, len(n.Attr))}
	for k, v := range n.Attr {
		s.attrs[strings.ToLower(k)] = strings.TrimSpace(v)
	}
	for decl := range strings.SplitSeq(s.attrs["style"], ";") {
		if k, v, ok := strings.Cut(decl, ":"); ok {
			s.attrs[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "!important"))
		}
	}
	for _, c := range n.Children {
		if c.Type == dom.TypeElement && depth < 3 {
			s.kids = append(s.kids, readStep(c, depth+1))
		}
	}
	return s
}

// num is the number that an attribute is, or otherwise.
func (s *filterStep) num(name string, otherwise float64) float64 {
	if v := parseSVGNums(s.attrs[name]); len(v) > 0 {
		return v[0]
	}
	return otherwise
}

// pair is an attribute of one number or two.
func (s *filterStep) pair(name string, otherwise float64) (x, y float64) {
	switch v := parseSVGNums(s.attrs[name]); len(v) {
	case 0:
		return otherwise, otherwise
	case 1:
		return v[0], v[0]
	default:
		return v[0], v[1]
	}
}

// Reach is how many units the filter can carry paint.
func (f *SVGFilter) Reach(w, h float64) (d float64) {
	kx, ky := f.units(w, h)
	for i := range f.steps {
		s := &f.steps[i]
		switch s.tag {
		case "fegaussianblur", "fedropshadow":
			x, y := s.pair("stddeviation", 0)
			d += 3 * max(x*kx, y*ky, 0)
			if s.tag == "fegaussianblur" {
				break
			}
			d += max(math.Abs(s.num("dx", 2)*kx), math.Abs(s.num("dy", 2)*ky))
		case "feoffset":
			d += max(math.Abs(s.num("dx", 0)*kx), math.Abs(s.num("dy", 0)*ky))
		case "femorphology":
			x, y := s.pair("radius", 0)
			d += max(x*kx, y*ky, 0)
		case "fedisplacementmap":
			d += math.Abs(s.num("scale", 0)) * max(kx, ky) / 2
		}
	}
	return min(d, 2000)
}

// units is what a number in a step is multiplied by for an element of w by h.
func (f *SVGFilter) units(w, h float64) (x, y float64) {
	if strings.EqualFold(f.attrs["primitiveunits"], "objectBoundingBox") {
		return w, h
	}
	return 1, 1
}

// length reads a coordinate: a part of the box, or units of a view as wide as of.
func filterLength(v, otherwise string, inBox bool, from, size, of float64, place bool) float64 {
	v = cmp.Or(v, otherwise)
	n, percent := strings.CutSuffix(v, "%")
	f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
	switch {
	case percent && err == nil && !inBox:
		return f / 100 * of
	case percent:
		f /= 100
	case !inBox:
		return parseSVGLen(v)
	}
	if f *= size; place {
		f += from
	}
	return f
}

// filterImage is what a step gave. Its colors are linear, or as on the screen.
type filterImage struct {
	s      *Sheet
	linear bool
}

var toLinear, fromLinear = func() (a, b [256]uint8) {
	for i := range 256 {
		v := float64(i) / 255
		if v <= 0.04045 {
			a[i] = uint8(v/12.92*255 + 0.5)
		} else {
			a[i] = uint8(math.Pow((v+0.055)/1.055, 2.4)*255 + 0.5)
		}
		if v <= 0.0031308 {
			b[i] = uint8(v*12.92*255 + 0.5)
		} else {
			b[i] = uint8((1.055*math.Pow(v, 1/2.4)-0.055)*255 + 0.5)
		}
	}
	return a, b
}()

// in is i with linear colors or those of the screen.
func (i filterImage) in(linear bool) *Sheet {
	if i.linear == linear {
		return i.s
	}
	table := &fromLinear
	if linear {
		table = &toLinear
	}
	out := &Sheet{i.s.Rect, append([]uint8(nil), i.s.Pix...)}
	out.each(func(c *[4]float32) {
		for k := range 3 {
			c[k] = float32(table[uint8(c[k]*255+0.5)]) / 255
		}
	})
	return out
}

// each changes the colors of s that aren't clear. They come as if they covered all.
func (s *Sheet) each(change func(c *[4]float32)) {
	var last, now [4]uint8
	for i := 0; i+3 < len(s.Pix); i += 4 {
		p := (*[4]uint8)(s.Pix[i:])
		if p[3] == 0 {
			continue
		}
		if *p == last {
			*p = now
			continue
		}
		last = *p
		*p = changed(*p, change)
		now = *p
	}
}

func changed(p [4]uint8, change func(c *[4]float32)) [4]uint8 {
	c := [4]float32{0, 0, 0, float32(p[3]) / 255}
	if p[3] != 0 {
		for k := range 3 {
			c[k] = min(1, float32(p[k])/float32(p[3]))
		}
	}
	change(&c)
	a := min(1, max(0, c[3]))
	for k := range 3 {
		p[k] = uint8(min(1, max(0, c[k]))*a*255 + 0.5)
	}
	p[3] = uint8(a*255 + 0.5)
	return p
}

// eachToo is each for a change that can give clear pixels a color.
func (s *Sheet) eachToo(change func(c *[4]float32)) {
	if empty := changed([4]uint8{}, change); empty[3] != 0 {
		for i := 0; i+3 < len(s.Pix); i += 4 {
			if p := (*[4]uint8)(s.Pix[i:]); p[3] == 0 {
				*p = empty
			} else {
				*p = changed(*p, change)
			}
		}
		return
	}
	s.each(change)
}

func (s *Sheet) clone() *Sheet { return &Sheet{s.Rect, append([]uint8(nil), s.Pix...)} }

// crop clears what is outside of x0, y0, x1, y1, whose edges can go through pixels.
func (s *Sheet) crop(r [4]float64) {
	w := s.Rect.Dx()
	along := func(at int, from, to float64) float64 {
		return min(1, max(0, min(float64(at+1), to)-max(float64(at), from)))
	}
	cols := make([]float64, w)
	for x := range cols {
		cols[x] = along(x+s.Rect.Min.X, r[0], r[2])
	}
	for y := range s.Rect.Dy() {
		row := s.Pix[4*y*w:][:4*w]
		part := along(y+s.Rect.Min.Y, r[1], r[3])
		if part == 0 {
			clear(row)
			continue
		}
		for x, c := range cols {
			if c *= part; c < 1 {
				for k := range 4 {
					row[4*x+k] = uint8(float64(row[4*x+k])*c + 0.5)
				}
			}
		}
	}
}

// Apply is what the filter makes of s, in place. m takes the units to pixels,
// box is that of the element: left, top, right and bottom. view is how large the
// drawing around is.
func (f *SVGFilter) Apply(s *Sheet, m css.Matrix, box [4]float64, viewW, viewH float64, current color.NRGBA) {
	f.apply(s, svgMatrix{m.A, m.B, m.C, m.D, m.E, m.F}, box, viewW, viewH, current)
}

func (f *SVGFilter) apply(s *Sheet, m svgMatrix, box [4]float64, viewW, viewH float64, current color.NRGBA) {
	bw, bh := box[2]-box[0], box[3]-box[1]
	kx, ky := math.Hypot(m[0], m[1]), math.Hypot(m[2], m[3]) // pixels to a unit
	ux, uy := f.units(bw, bh)
	inPixels := func(x, y, w, h float64) [4]float64 {
		r := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for _, c := range [4][2]float64{{x, y}, {x + w, y}, {x, y + h}, {x + w, y + h}} {
			px, py := m.at(c[0], c[1])
			r = [4]float64{min(r[0], px), min(r[1], py), max(r[2], px), max(r[3], py)}
		}
		return r
	}
	inBox := !strings.EqualFold(f.attrs["filterunits"], "userSpaceOnUse")
	region := [4]float64{
		filterLength(f.attrs["x"], "-10%", inBox, box[0], bw, viewW, true), filterLength(f.attrs["y"], "-10%", inBox, box[1], bh, viewH, true),
		filterLength(f.attrs["width"], "120%", inBox, 0, bw, viewW, false), filterLength(f.attrs["height"], "120%", inBox, 0, bh, viewH, false),
	}
	if region[2] <= 0 || region[3] <= 0 || len(f.steps) == 0 {
		clear(s.Pix)
		return
	}
	all := inPixels(region[0], region[1], region[2], region[3])
	source := filterImage{s: s.clone()}
	source.s.crop(all)
	last := source
	named := map[string]filterImage{}
	stepBox := strings.EqualFold(f.attrs["primitiveunits"], "objectBoundingBox")
	for i := range f.steps {
		st := &f.steps[i]
		input := func(name string) filterImage {
			switch v := st.attrs[name]; v {
			case "SourceGraphic":
				return source
			case "SourceAlpha":
				a := source.s.clone()
				for p := 0; p+3 < len(a.Pix); p += 4 {
					a.Pix[p], a.Pix[p+1], a.Pix[p+2] = 0, 0, 0
				}
				return filterImage{s: a}
			case "BackgroundImage", "BackgroundAlpha", "FillPaint", "StrokePaint":
				return filterImage{s: newSheet(s.Rect)}
			default:
				if r, ok := named[v]; ok && v != "" {
					return r
				}
				return last
			}
		}
		linear := !strings.EqualFold(cmp.Or(st.attrs["color-interpolation-filters"], f.attrs["color-interpolation-filters"]), "sRGB")
		out := st.do(input, linear, kx*ux, ky*uy, m, current)
		if out == nil {
			continue
		}
		part, own := region, false
		for k, name := range [4]string{"x", "y", "width", "height"} {
			if v := st.attrs[name]; v != "" {
				from, size, of := box[k%2], bw, viewW
				if k%2 == 1 {
					size, of = bh, viewH
				}
				part[k], own = filterLength(v, "", stepBox, from, size, of, k < 2), true
			}
		}
		r := all
		if own {
			r = inPixels(part[0], part[1], part[2], part[3])
			r = [4]float64{max(r[0], all[0]), max(r[1], all[1]), min(r[2], all[2]), min(r[3], all[3])}
		}
		out.crop(r)
		last = filterImage{out, linear}
		if name := st.attrs["result"]; name != "" {
			named[name] = last
		}
	}
	s.Pix = last.in(false).Pix
	if len(s.Pix) == len(source.s.Pix) && &s.Pix[0] == &source.s.Pix[0] {
		s.Pix = source.s.clone().Pix
	}
}

// ink is a color of a step, as solid as its opacity says.
func (s *filterStep) ink(linear bool, current color.NRGBA) color.NRGBA {
	c := color.NRGBA{A: 255}
	switch v := s.attrs["flood-color"]; {
	case strings.EqualFold(v, "currentcolor"):
		c = current
	case v != "":
		if p, cur, ok := css.ParseColor(v); ok && !cur {
			c = p
		}
	}
	part := s.num("flood-opacity", 1)
	if strings.HasSuffix(s.attrs["flood-opacity"], "%") {
		part /= 100
	}
	c.A = uint8(float64(c.A)*clamp01(part) + 0.5)
	if linear {
		c.R, c.G, c.B = toLinear[c.R], toLinear[c.G], toLinear[c.B]
	}
	return c
}

// do is what one step gives. Pixels of kx by ky are a unit of it.
func (s *filterStep) do(input func(name string) filterImage, linear bool, kx, ky float64, m svgMatrix, current color.NRGBA) *Sheet {
	in := func() *Sheet { return input("in").in(linear).clone() }
	switch s.tag {
	case "fegaussianblur":
		out := in()
		x, y := s.pair("stddeviation", 0)
		out.blurBoth(max(x, 0)*kx, max(y, 0)*ky)
		return out
	case "feoffset":
		return in().moved(s.num("dx", 0)*kx, s.num("dy", 0)*ky)
	case "feflood":
		out := input("in").s
		out = newSheet(out.Rect)
		c := s.ink(linear, current)
		p := changed([4]uint8{}, func(o *[4]float32) {
			*o = [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, float32(c.A) / 255}
		})
		for i := 0; i+3 < len(out.Pix); i += 4 {
			copy(out.Pix[i:], p[:])
		}
		return out
	case "fecolormatrix":
		out := in()
		if v, ok := s.matrix(); ok {
			out.eachToo(func(c *[4]float32) {
				o := *c
				for k := range 4 {
					c[k] = v[5*k]*o[0] + v[5*k+1]*o[1] + v[5*k+2]*o[2] + v[5*k+3]*o[3] + v[5*k+4]
				}
			})
		}
		return out
	case "fecomponenttransfer":
		out := in()
		var by [4]func(float32) float32
		for i := range s.kids {
			if k := strings.Index("rgba", strings.TrimPrefix(s.kids[i].tag, "fefunc")); k >= 0 && len(s.kids[i].tag) == 7 {
				by[k] = s.kids[i].transfer()
			}
		}
		out.eachToo(func(c *[4]float32) {
			for k, f := range by {
				if f != nil {
					c[k] = min(1, max(0, f(c[k])))
				}
			}
		})
		return out
	case "fecomposite":
		return in().composed(input("in2").in(linear), s)
	case "feblend":
		top, under := in(), input("in2").in(linear)
		top.Blend(under, strings.ToLower(s.attrs["mode"]))
		return top.onto(under.clone())
	case "femerge":
		out := newSheet(input("in").s.Rect)
		for i := range s.kids {
			if k := &s.kids[i]; k.tag == "femergenode" {
				from := input("in")
				if k.attrs["in"] != "" {
					was := s.attrs["in"]
					s.attrs["in"] = k.attrs["in"]
					from = input("in")
					s.attrs["in"] = was
				}
				from.in(linear).onto(out)
			}
		}
		return out
	case "fedropshadow":
		out := in()
		shadow := out.clone()
		c := s.ink(linear, current)
		for i := 0; i+3 < len(shadow.Pix); i += 4 {
			a := int(shadow.Pix[i+3]) * int(c.A) / 255
			shadow.Pix[i], shadow.Pix[i+1], shadow.Pix[i+2], shadow.Pix[i+3] = uint8(int(c.R)*a/255), uint8(int(c.G)*a/255), uint8(int(c.B)*a/255), uint8(a)
		}
		x, y := s.pair("stddeviation", 2)
		shadow.blurBoth(max(x, 0)*kx, max(y, 0)*ky)
		return out.onto(shadow.moved(s.num("dx", 2)*kx, s.num("dy", 2)*ky))
	case "femorphology":
		x, y := s.pair("radius", 0)
		out := in()
		if x < 0 || y < 0 || x == 0 && y == 0 {
			return out
		}
		return out.grown(int(math.Round(x*kx)), int(math.Round(y*ky)), strings.EqualFold(s.attrs["operator"], "dilate"))
	case "fedisplacementmap":
		return in().displaced(input("in2").in(linear), s, kx, ky)
	case "feturbulence":
		return s.noise(input("in").s.Rect, m)
	}
	if strings.HasPrefix(s.tag, "fe") { // not drawn yet: lights, pictures, tiles and convolutions
		return in()
	}
	return nil
}

// matrix is that of a <feColorMatrix>: four rows of five numbers.
func (s *filterStep) matrix() (out [20]float32, ok bool) {
	v := parseSVGNums(s.attrs["values"])
	rows := func(m [12]float64) {
		for r := range 3 {
			for c := range 3 {
				out[5*r+c] = float32(m[4*r+c])
			}
		}
		out[18] = 1
	}
	switch strings.ToLower(cmp.Or(s.attrs["type"], "matrix")) {
	case "matrix":
		if len(v) != 20 {
			return out, false
		}
		for i, n := range v {
			out[i] = float32(n)
		}
	case "saturate":
		k := 1.0
		if len(v) > 0 {
			k = v[0]
		}
		rows([12]float64{0.213 + 0.787*k, 0.715 - 0.715*k, 0.072 - 0.072*k, 0, 0.213 - 0.213*k, 0.715 + 0.285*k, 0.072 - 0.072*k, 0,
			0.213 - 0.213*k, 0.715 - 0.715*k, 0.072 + 0.928*k, 0})
	case "huerotate":
		if len(v) == 0 {
			return out, false
		}
		sin, cos := math.Sincos(v[0] * math.Pi / 180)
		rows([12]float64{0.213 + cos*0.787 - sin*0.213, 0.715 - cos*0.715 - sin*0.715, 0.072 - cos*0.072 + sin*0.928, 0,
			0.213 - cos*0.213 + sin*0.143, 0.715 + cos*0.285 + sin*0.140, 0.072 - cos*0.072 - sin*0.283, 0,
			0.213 - cos*0.213 - sin*0.787, 0.715 - cos*0.715 + sin*0.715, 0.072 + cos*0.928 + sin*0.072, 0})
	case "luminancetoalpha":
		out[15], out[16], out[17] = 0.2125, 0.7154, 0.0721
	default:
		return out, false
	}
	return out, true
}

// transfer is the curve of a <feFuncR> and its like, nil if it changes nothing.
func (s *filterStep) transfer() func(float32) float32 {
	var table []float32
	for _, v := range parseSVGNums(s.attrs["tablevalues"]) {
		table = append(table, float32(v))
	}
	n := len(table)
	switch strings.ToLower(s.attrs["type"]) {
	case "table":
		if n == 0 {
			return nil
		}
		return func(c float32) float32 {
			at := c * float32(n-1)
			k := min(int(at), n-1)
			return table[k] + (at-float32(k))*(table[min(k+1, n-1)]-table[k])
		}
	case "discrete":
		if n == 0 {
			return nil
		}
		return func(c float32) float32 { return table[min(int(c*float32(n)), n-1)] }
	case "linear":
		slope, from := float32(s.num("slope", 1)), float32(s.num("intercept", 0))
		return func(c float32) float32 { return slope*c + from }
	case "gamma":
		by, exp, from := s.num("amplitude", 1), s.num("exponent", 1), s.num("offset", 0)
		return func(c float32) float32 { return float32(by*math.Pow(float64(c), exp) + from) }
	}
	return nil
}

// onto draws s on under, which it gives back.
func (s *Sheet) onto(under *Sheet) *Sheet {
	for i := 0; i+3 < len(s.Pix); i += 4 {
		rest := 255 - uint32(s.Pix[i+3])
		if rest == 255 {
			continue
		}
		for k := range 4 {
			under.Pix[i+k] = uint8(min(255, uint32(s.Pix[i+k])+(uint32(under.Pix[i+k])*rest+127)/255))
		}
	}
	return under
}

// composed is a <feComposite> of s, which it changes, and of in2.
func (s *Sheet) composed(in2 *Sheet, st *filterStep) *Sheet {
	op := strings.ToLower(cmp.Or(st.attrs["operator"], "over"))
	k1, k2, k3, k4 := st.num("k1", 0), st.num("k2", 0), st.num("k3", 0), st.num("k4", 0)
	for i := 0; i+3 < len(s.Pix); i += 4 {
		a, b := float64(s.Pix[i+3])/255, float64(in2.Pix[i+3])/255
		fa, fb := 1.0, 1-a
		switch op {
		case "in":
			fa, fb = b, 0
		case "out":
			fa, fb = 1-b, 0
		case "atop":
			fa = b
		case "xor":
			fa = 1 - b
		case "lighter":
			fb = 1
		}
		for k := 3; k >= 0; k-- {
			x, y := float64(s.Pix[i+k]), float64(in2.Pix[i+k])
			v := x*fa + y*fb
			if op == "arithmetic" {
				if v = k1*x*y/255 + k2*x + k3*y + k4*255; k < 3 {
					v = min(v, float64(s.Pix[i+3]))
				}
			}
			s.Pix[i+k] = uint8(min(255, max(0, v)) + 0.5)
		}
	}
	return s
}

// moved is s moved by dx, dy to whole pixels.
func (s *Sheet) moved(dx, dy float64) *Sheet {
	x, y := int(math.Round(dx)), int(math.Round(dy))
	if x == 0 && y == 0 {
		return s
	}
	out := newSheet(s.Rect)
	w, h := s.Rect.Dx(), s.Rect.Dy()
	if x <= -w || x >= w {
		return out
	}
	for row := max(0, y); row < min(h, h+y); row++ {
		copy(out.Pix[4*(row*w+max(0, x)):4*(row+1)*w], s.Pix[4*((row-y)*w+max(0, -x)):4*(row-y+1)*w])
	}
	return out
}

// blurBoth is Blur with a deviation for each direction.
func (s *Sheet) blurBoth(x, y float64) {
	x, y = min(x, 500), min(y, 500)
	if math.Abs(x-y) < 0.05 {
		s.Blur(x, false)
		return
	}
	s.blurLines(x, false, false)
	s.blurLines(y, true, false)
}

// grown is each pixel's lightest or darkest neighbor as far as x, y.
func (s *Sheet) grown(x, y int, lighter bool) *Sheet {
	w, h := s.Rect.Dx(), s.Rect.Dy()
	x, y = min(x, w), min(y, h)
	run := func(from *Sheet, count, lines, step, line, r int) *Sheet {
		if r <= 0 {
			return from
		}
		out := newSheet(s.Rect)
		for l := range lines {
			for i := range count {
				for k := range 4 {
					v := uint8(0)
					if !lighter {
						v = 255
					}
					for j := i - r; j <= i+r; j++ {
						c := uint8(0)
						if j >= 0 && j < count {
							c = from.Pix[4*(l*line+j*step)+k]
						}
						if lighter {
							v = max(v, c)
						} else if v = min(v, c); v == 0 {
							break
						}
					}
					out.Pix[4*(l*line+i*step)+k] = v
				}
			}
		}
		return out
	}
	return run(run(s, w, h, 1, w, x), h, w, w, 1, y)
}

// displaced takes each pixel of s from where the colors of by say.
func (s *Sheet) displaced(by *Sheet, st *filterStep, kx, ky float64) *Sheet {
	scale := st.num("scale", 0)
	channel := func(name string) int {
		if k := strings.Index("RGBA", strings.ToUpper(st.attrs[name])); k >= 0 && len(st.attrs[name]) == 1 {
			return k
		}
		return 3
	}
	cx, cy := channel("xchannelselector"), channel("ychannelselector")
	out := newSheet(s.Rect)
	w, h := s.Rect.Dx(), s.Rect.Dy()
	for y := range h {
		for x := range w {
			i := 4 * (y*w + x)
			value := func(k int) float64 {
				a := float64(by.Pix[i+3])
				if k == 3 || a == 0 {
					return a/255 - 0.5
				}
				return min(1, float64(by.Pix[i+k])/a) - 0.5
			}
			sx, sy := int(math.Floor(float64(x)+0.5+scale*kx*value(cx))), int(math.Floor(float64(y)+0.5+scale*ky*value(cy)))
			if sx >= 0 && sy >= 0 && sx < w && sy < h {
				copy(out.Pix[i:i+4], s.Pix[4*(sy*w+sx):])
			}
		}
	}
	return out
}

// noise is a <feTurbulence>, by the reference code of SVG.
func (s *filterStep) noise(r image.Rectangle, m svgMatrix) *Sheet {
	out := newSheet(r)
	back, ok := m.inverse()
	fx, fy := s.pair("basefrequency", 0)
	octaves := int(s.num("numoctaves", 1))
	if !ok || fx < 0 || fy < 0 || octaves <= 0 {
		return out
	}
	octaves = min(octaves, 9)
	fractal := strings.EqualFold(s.attrs["type"], "fractalNoise")
	t := newTurbulence(int64(math.Trunc(s.num("seed", 0))))
	for y := range r.Dy() {
		for x := range r.Dx() {
			ux, uy := back.at(float64(x+r.Min.X)+0.5, float64(y+r.Min.Y)+0.5)
			p := changed([4]uint8{}, func(c *[4]float32) {
				for k := range 4 {
					sum, px, py, part := 0.0, ux*fx, uy*fy, 1.0
					for range octaves {
						v := t.at(k, px, py)
						if !fractal {
							v = math.Abs(v)
						}
						sum += v / part
						px, py, part = px*2, py*2, part*2
					}
					if fractal {
						sum = (sum + 1) / 2
					}
					c[k] = float32(clamp01(sum))
				}
			})
			copy(out.Pix[4*(y*r.Dx()+x):], p[:])
		}
	}
	return out
}

type turbulence struct {
	order [514]int
	slope [4][514][2]float64
}

func newTurbulence(seed int64) *turbulence {
	const m, a, q, r, size = 2147483647, 16807, 127773, 2836, 256
	if seed <= 0 {
		seed = -(seed % (m - 1)) + 1
	}
	seed = min(seed, m-1)
	next := func() int64 {
		if seed = a*(seed%q) - r*(seed/q); seed <= 0 {
			seed += m
		}
		return seed
	}
	t := &turbulence{}
	for k := range 4 {
		for i := range size {
			t.order[i] = i
			for j := range 2 {
				t.slope[k][i][j] = float64(next()%(2*size)-size) / size
			}
			if l := math.Hypot(t.slope[k][i][0], t.slope[k][i][1]); l > 0 {
				t.slope[k][i][0] /= l
				t.slope[k][i][1] /= l
			}
		}
	}
	for i := size - 1; i > 0; i-- {
		j := next() % size
		t.order[i], t.order[j] = t.order[j], t.order[i]
	}
	for i := range size + 2 {
		t.order[size+i] = t.order[i]
		for k := range 4 {
			t.slope[k][size+i] = t.slope[k][i]
		}
	}
	return t
}

func (t *turbulence) at(k int, x, y float64) float64 {
	fx, fy := math.Floor(x), math.Floor(y)
	x0, y0 := int(fx)&255, int(fy)&255
	x1, y1 := (x0+1)&255, (y0+1)&255
	rx, ry := x-fx, y-fy
	i, j := t.order[x0], t.order[x1]
	sx, sy := rx*rx*(3-2*rx), ry*ry*(3-2*ry)
	dot := func(at int, x, y float64) float64 { g := t.slope[k][at]; return x*g[0] + y*g[1] }
	mix := func(p, a, b float64) float64 { return a + p*(b-a) }
	return mix(sy, mix(sx, dot(t.order[i+y0], rx, ry), dot(t.order[j+y0], rx-1, ry)),
		mix(sx, dot(t.order[i+y1], rx, ry-1), dot(t.order[j+y1], rx-1, ry-1)))
}

// sheetOf is img with its colors multiplied by how solid they are.
func sheetOf(img *image.NRGBA) *Sheet {
	s := &Sheet{img.Rect, append([]uint8(nil), img.Pix...)}
	for i := 0; i+3 < len(s.Pix); i += 4 {
		if a := uint32(s.Pix[i+3]); a != 255 {
			for k := range 3 {
				s.Pix[i+k] = uint8((uint32(s.Pix[i+k])*a + 127) / 255)
			}
		}
	}
	return s
}
