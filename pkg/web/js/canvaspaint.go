package js

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
)

// What shapes of a canvas are filled with, their shadows, and how both are put
// together with what is there.

// paintSep begins and separates the parts of a paint that isn't a color.
const paintSep = "\x1e"

// paint gives the color of each pixel: red, green and blue from 0 to 255, not
// multiplied by alpha, from 0 to 1.
type paint struct {
	r, g, b, a float64                             // if at is nil
	at         func(x, y int) (r, g, b, a float64) // of the pixel x, y of the bitmap
}

func solidPaint(c color.NRGBA) paint {
	return paint{r: float64(c.R), g: float64(c.G), b: float64(c.B), a: float64(c.A) / 255}
}

// noPaint draws nothing.
var noPaint = paint{}

// paint reads what fillStyle or strokeStyle is, for the current transform:
//
//	a color
//	l x0 y0 x1 y1 (offset color)...         a linear gradient
//	r x0 y0 r0 x1 y1 r1 (offset color)...   a radial one
//	c angle x y (offset color)...           a conic one
//	p bitmap repetition smooth a b c d e f  a pattern
func (h *canvasHost) paint(c *canvas2d, s string) paint {
	if !strings.HasPrefix(s, paintSep) {
		return solidPaint(c.color(s))
	}
	f := strings.Split(s[len(paintSep):], paintSep)
	n := map[string]int{"l": 4, "r": 6, "c": 3, "p": 9}[f[0]]
	if n == 0 || len(f) <= n {
		return noPaint
	}
	v := make([]float64, n)
	for i := range v {
		v[i], _ = strconv.ParseFloat(f[1+i], 64)
	}
	if f[0] == "p" {
		pic := h.m[int(v[0])]
		if pic == nil || pic.img.Rect.Empty() {
			return noPaint
		}
		inv, ok := invert(mul(c.st.m, [6]float64(v[3:])))
		if !ok {
			return noPaint
		}
		c.taint = c.taint || pic.taint
		return patternPaint(inSpace(pic.img, pic.wide, c.wide), f[2], v[2] != 0, inv)
	}
	inv, ok := invert(c.st.m)
	if !ok {
		return noPaint
	}
	var stops []colorStop
	for i := n + 1; i+1 < len(f); i += 2 {
		at, _ := strconv.ParseFloat(f[i], 64)
		stops = append(stops, colorStop{at, solidPaint(c.color(f[i+1]))})
	}
	slices.SortStableFunc(stops, func(a, b colorStop) int { return cmp.Compare(a.at, b.at) })
	var where func(x, y float64) (float64, bool)
	switch f[0] {
	case "l":
		where = linear(v)
	case "r":
		where = radial(v)
	case "c":
		where = func(x, y float64) (float64, bool) {
			t := (math.Atan2(y-v[2], x-v[1]) - v[0]) / (2 * math.Pi)
			return t - math.Floor(t), true
		}
	}
	if where == nil || len(stops) == 0 {
		return noPaint
	}
	return paint{at: func(x, y int) (r, g, b, a float64) {
		fx, fy := float64(x)+0.5, float64(y)+0.5
		t, ok := where(inv[0]*fx+inv[2]*fy+inv[4], inv[1]*fx+inv[3]*fy+inv[5])
		if !ok {
			return 0, 0, 0, 0
		}
		return colorAt(stops, t)
	}}
}

type colorStop struct {
	at  float64
	col paint
}

// colorAt is the color at t of a gradient. On a canvas colors are mixed as they
// are, not multiplied by their alpha as in CSS.
func colorAt(stops []colorStop, t float64) (r, g, b, a float64) {
	i := 0
	for i < len(stops) && stops[i].at <= t {
		i++
	}
	switch i {
	case 0:
		p := &stops[0].col
		return p.r, p.g, p.b, p.a
	case len(stops):
		p := &stops[i-1].col
		return p.r, p.g, p.b, p.a
	}
	p, q := &stops[i-1], &stops[i]
	k := (t - p.at) / (q.at - p.at)
	mix := func(a, b float64) float64 { return a + (b-a)*k }
	return mix(p.col.r, q.col.r), mix(p.col.g, q.col.g), mix(p.col.b, q.col.b), mix(p.col.a, q.col.a)
}

// linear is where a point is on the way from v[0], v[1] to v[2], v[3]; nil if
// there is no way.
func linear(v []float64) func(x, y float64) (float64, bool) {
	dx, dy := v[2]-v[0], v[3]-v[1]
	l := dx*dx + dy*dy
	if l == 0 {
		return nil
	}
	return func(x, y float64) (float64, bool) { return ((x-v[0])*dx + (y-v[1])*dy) / l, true }
}

// radial is on which of the circles between v[0:3] and v[3:6] a point is, the
// last one drawn if there are more. nil: they are the same.
func radial(v []float64) func(x, y float64) (float64, bool) {
	dx, dy, dr := v[3]-v[0], v[4]-v[1], v[5]-v[2]
	if dx == 0 && dy == 0 && dr == 0 {
		return nil
	}
	a := dx*dx + dy*dy - dr*dr
	return func(x, y float64) (float64, bool) {
		px, py := x-v[0], y-v[1]
		b := px*dx + py*dy + v[2]*dr
		c := px*px + py*py - v[2]*v[2]
		if math.Abs(a) < 1e-9 {
			if b == 0 {
				return 0, false
			}
			t := c / (2 * b)
			return t, v[2]+t*dr >= 0
		}
		d := b*b - a*c
		if d < 0 {
			return 0, false
		}
		d = math.Sqrt(d)
		t, u := (b+d)/a, (b-d)/a
		if t < u {
			t, u = u, t
		}
		if v[2]+t*dr >= 0 {
			return t, true
		}
		return u, v[2]+u*dr >= 0
	}
}

func patternPaint(pic *image.RGBA, repeat string, smooth bool, inv [6]float64) paint {
	w, h := pic.Rect.Dx(), pic.Rect.Dy()
	overX, overY := repeat == "repeat" || repeat == "repeat-x", repeat == "repeat" || repeat == "repeat-y"
	wrap := func(v, n int, over bool) (int, bool) {
		if v >= 0 && v < n {
			return v, true
		}
		if !over {
			return 0, false
		}
		if v %= n; v < 0 {
			v += n
		}
		return v, true
	}
	pixel := func(x, y int) []uint8 {
		x, ok := wrap(x, w, overX)
		y, ok2 := wrap(y, h, overY)
		if !ok || !ok2 {
			return nil
		}
		o := y*pic.Stride + x*4
		return pic.Pix[o : o+4 : o+4]
	}
	return paint{at: func(x, y int) (r, g, b, a float64) {
		fx, fy := float64(x)+0.5, float64(y)+0.5
		u, v := inv[0]*fx+inv[2]*fy+inv[4], inv[1]*fx+inv[3]*fy+inv[5]
		if math.Abs(u) > 1<<30 || math.Abs(v) > 1<<30 {
			return 0, 0, 0, 0
		}
		if !smooth {
			if p := pixel(int(math.Floor(u+1e-9)), int(math.Floor(v+1e-9))); p != nil {
				r, g, b, a = float64(p[0]), float64(p[1]), float64(p[2]), float64(p[3])
			}
		} else {
			u, v = u-0.5, v-0.5
			x0, y0 := math.Floor(u+1e-9), math.Floor(v+1e-9)
			u, v = max(0, u-x0), max(0, v-y0)
			for i, k := range [4]float64{(1 - u) * (1 - v), u * (1 - v), (1 - u) * v, u * v} {
				if k < 1e-9 {
					continue
				}
				if p := pixel(int(x0)+i&1, int(y0)+i>>1); p != nil {
					r, g, b, a = r+k*float64(p[0]), g+k*float64(p[1]), b+k*float64(p[2]), a+k*float64(p[3])
				}
			}
		}
		if a <= 0 {
			return 0, 0, 0, 0
		}
		return r * 255 / a, g * 255 / a, b * 255 / a, a / 255
	}}
}

// mul is the transform n and then m.
func mul(m, n [6]float64) [6]float64 {
	return [6]float64{
		m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4], m[1]*n[4] + m[3]*n[5] + m[5],
	}
}

func invert(m [6]float64) ([6]float64, bool) {
	det := m[0]*m[3] - m[1]*m[2]
	if !finite(m[:]...) || !(math.Abs(det) > 1e-12) {
		return [6]float64{}, false
	}
	return [6]float64{m[3] / det, -m[1] / det, -m[2] / det, m[0] / det, (m[2]*m[5] - m[3]*m[4]) / det, (m[1]*m[4] - m[0]*m[5]) / det}, true
}

func apply(m [6]float64, p pt) pt {
	return pt{m[0]*p.x + m[2]*p.y + m[4], m[1]*p.x + m[3]*p.y + m[5]}
}

// ---- shapes and shadows ---------------------------------------------------

// shadow is the shadow of what is drawn. blur is twice the standard deviation.
type shadow struct {
	col        color.NRGBA
	blur, x, y float64
}

func (s *shadow) shown() bool { return s.col.A > 0 && (s.blur > 0 || s.x != 0 || s.y != 0) }

// shape is the coverage of a shape that is moved by dx and dy, in area; nil if
// it has nothing there.
type shape func(dx, dy float64, area image.Rectangle) *mask

// draw puts a shape and its shadow on the bitmap.
func (c *canvas2d) draw(s shape, p paint, alpha float64) {
	all := c.img.Rect
	if all.Empty() {
		return
	}
	if sh := &c.shadow; sh.shown() && c.st.comp != "copy" {
		reach := int(math.Ceil(min(sh.blur, 1000)*1.5)) + 1
		if m := s(sh.x, sh.y, all.Inset(-reach)); m != nil {
			if p.at != nil || p.a < 1 {
				dx, dy := int(math.Round(sh.x)), int(math.Round(sh.y))
				for i := range m.cov {
					if m.cov[i] > 0 {
						a := p.a
						if p.at != nil {
							_, _, _, a = p.at(m.x0+i%m.w-dx, m.y0+i/m.w-dy)
						}
						m.cov[i] = min(m.cov[i], 1) * float32(a)
					}
				}
			}
			if sh.blur > 0 {
				m = m.blurred(min(sh.blur, 1000)/2, reach)
			}
			c.compositeWith(m, solidPaint(sh.col), alpha)
		}
	}
	c.compositeWith(s(0, 0, all), p, alpha)
}

// blurred is m, larger by reach on each side, blurred like by a gaussian: three
// times by the average of a box.
func (m *mask) blurred(sigma float64, reach int) *mask {
	out := &mask{x0: m.x0 - reach, y0: m.y0 - reach, w: m.w + 2*reach, h: m.h + 2*reach}
	out.cov = make([]float32, out.w*out.h)
	for y := range m.h {
		row := out.cov[(y+reach)*out.w+reach:]
		for x, v := range m.cov[y*m.w : (y+1)*m.w] {
			row[x] = min(v, 1)
		}
	}
	// The sizes of three boxes that together have the deviation.
	ideal := math.Sqrt(12*sigma*sigma/3 + 1)
	lo := int(ideal)
	if lo%2 == 0 {
		lo--
	}
	small := int(math.Round((12*sigma*sigma - float64(3*lo*lo+12*lo+9)) / float64(-4*lo-4)))
	line := make([]float32, max(out.w, out.h))
	box := func(at, step, n, r int) {
		if r < 1 {
			return
		}
		var sum float64
		for i := range n {
			line[i] = out.cov[at+i*step]
		}
		k := 1 / float64(2*r+1)
		for i := range min(r, n) {
			sum += float64(line[i])
		}
		for i := range n {
			if i+r < n {
				sum += float64(line[i+r])
			}
			if i-r-1 >= 0 {
				sum -= float64(line[i-r-1])
			}
			out.cov[at+i*step] = float32(max(sum, 0) * k)
		}
	}
	for i := range 3 {
		size := lo
		if i >= small {
			size += 2
		}
		for y := range out.h {
			box(y*out.w, 1, out.w, size/2)
		}
		for x := range out.w {
			box(x, out.w, out.h, size/2)
		}
	}
	return out
}

// ---- compositing ----------------------------------------------------------

// fades are the parts of the source and of what is there that the operators of
// Porter and Duff keep, by the alpha of the two.
var fades = map[string]func(sa, da float64) (fs, fd float64){
	"source-over":      func(sa, da float64) (float64, float64) { return 1, 1 - sa },
	"source-in":        func(sa, da float64) (float64, float64) { return da, 0 },
	"source-out":       func(sa, da float64) (float64, float64) { return 1 - da, 0 },
	"source-atop":      func(sa, da float64) (float64, float64) { return da, 1 - sa },
	"destination-over": func(sa, da float64) (float64, float64) { return 1 - da, 1 },
	"destination-in":   func(sa, da float64) (float64, float64) { return 0, sa },
	"destination-out":  func(sa, da float64) (float64, float64) { return 0, 1 - sa },
	"destination-atop": func(sa, da float64) (float64, float64) { return 1 - da, sa },
	"xor":              func(sa, da float64) (float64, float64) { return 1 - da, 1 - sa },
	"lighter":          func(sa, da float64) (float64, float64) { return 1, 1 },
	"copy":             func(sa, da float64) (float64, float64) { return 1, 0 },
	"clear":            func(sa, da float64) (float64, float64) { return 0, 0 },
}

// everywhere reports whether op changes what is outside a shape too.
func everywhere(op string) bool {
	switch op {
	case "source-in", "source-out", "destination-in", "destination-atop", "copy", "clear":
		return true
	}
	return false
}

// blends are the modes that mix the colors of what is there and of the source,
// from 0 to 1, each channel by itself.
var blends = map[string]func(b, s float64) float64{
	"multiply":   func(b, s float64) float64 { return b * s },
	"screen":     func(b, s float64) float64 { return b + s - b*s },
	"overlay":    func(b, s float64) float64 { return hardLight(s, b) },
	"darken":     func(b, s float64) float64 { return min(b, s) },
	"lighten":    func(b, s float64) float64 { return max(b, s) },
	"hard-light": hardLight,
	"difference": func(b, s float64) float64 { return math.Abs(b - s) },
	"exclusion":  func(b, s float64) float64 { return b + s - 2*b*s },
	"color-dodge": func(b, s float64) float64 {
		if b == 0 {
			return 0
		}
		if s >= 1 {
			return 1
		}
		return min(1, b/(1-s))
	},
	"color-burn": func(b, s float64) float64 {
		if b >= 1 {
			return 1
		}
		if s <= 0 {
			return 0
		}
		return 1 - min(1, (1-b)/s)
	},
	"soft-light": func(b, s float64) float64 {
		if s <= 0.5 {
			return b - (1-2*s)*b*(1-b)
		}
		d := math.Sqrt(b)
		if b <= 0.25 {
			d = ((16*b-12)*b + 4) * b
		}
		return b + (2*s-1)*(d-b)
	},
}

func hardLight(b, s float64) float64 {
	if s <= 0.5 {
		return b * 2 * s
	}
	s = 2*s - 1
	return b + s - b*s
}

type rgb [3]float64

func (c rgb) lum() float64 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }
func (c rgb) sat() float64 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }

func (c rgb) withLum(l float64) rgb {
	d := l - c.lum()
	for i := range c {
		c[i] += d
	}
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	for i := range c {
		if lo < 0 {
			c[i] = l + (c[i]-l)*l/(l-lo)
		}
		if hi > 1 {
			c[i] = l + (c[i]-l)*(1-l)/(hi-l)
		}
	}
	return c
}

func (c rgb) withSat(s float64) rgb {
	lo, d := min(c[0], c[1], c[2]), c.sat()
	for i := range c {
		if d > 0 {
			c[i] = (c[i] - lo) * s / d
		} else {
			c[i] = 0
		}
	}
	return c
}

// wholeBlends are those that need all of a color.
var wholeBlends = map[string]func(b, s rgb) rgb{
	"hue":        func(b, s rgb) rgb { return s.withSat(b.sat()).withLum(b.lum()) },
	"saturation": func(b, s rgb) rgb { return b.withSat(s.sat()).withLum(b.lum()) },
	"color":      func(b, s rgb) rgb { return s.withLum(b.lum()) },
	"luminosity": func(b, s rgb) rgb { return b.withLum(s.lum()) },
}

// knownComposite reports whether op is a value of globalCompositeOperation.
func knownComposite(op string) bool {
	return fades[op] != nil || blends[op] != nil || wholeBlends[op] != nil
}

// compositeWith paints p onto the bitmap through m, which is nil if nothing is
// covered, respecting globalCompositeOperation, globalAlpha and the clip.
func (c *canvas2d) compositeWith(m *mask, p paint, alpha float64) {
	op := cmp.Or(c.st.comp, "source-over")
	alpha = min(max(alpha, 0), 1)
	all := everywhere(op)
	if m == nil {
		m = &mask{}
	}
	area := image.Rect(m.x0, m.y0, m.x0+m.w, m.y0+m.h).Intersect(c.img.Rect)
	if all {
		area = c.img.Rect
	} else if alpha == 0 || p.at == nil && p.a == 0 {
		return
	}
	if op == "source-over" && p.at == nil {
		c.over(m, area, p, p.a*alpha)
		return
	}
	fade, blend, wholeBlend := fades[op], blends[op], wholeBlends[op]
	w := c.img.Rect.Dx()
	for y := area.Min.Y; y < area.Max.Y; y++ {
		var cov []float32
		if y >= m.y0 && y < m.y0+m.h {
			cov = m.cov[(y-m.y0)*m.w : (y-m.y0+1)*m.w]
		}
		row := c.img.Pix[y*c.img.Stride:]
		for x := area.Min.X; x < area.Max.X; x++ {
			keep := 0.0 // of what is there, whatever is drawn
			if c.st.clip != nil {
				if keep = 1 - float64(c.st.clip[y*w+x]); keep >= 1 {
					continue
				}
			}
			var r, g, b, sa float64
			if i := x - m.x0; cov != nil && i >= 0 && i < m.w && cov[i] > 0 {
				if r, g, b, sa = p.r, p.g, p.b, p.a; p.at != nil {
					r, g, b, sa = p.at(x, y)
				}
				sa *= alpha * float64(min(cov[i], 1))
			}
			if sa <= 0 && !all {
				continue
			}
			d := row[x*4 : x*4+4 : x*4+4]
			da := float64(d[3]) / 255
			src := [3]float64{r, g, b}
			var out [4]float64
			switch {
			case fade != nil:
				fs, fd := fade(sa, da)
				for i := range src {
					out[i] = src[i]*sa*fs + float64(d[i])*fd
				}
				out[3] = 255 * (sa*fs + da*fd)
			default:
				var back, mixed rgb
				for i := range src {
					if src[i] /= 255; da > 0 {
						back[i] = min(1, float64(d[i])/255/da)
					}
					if blend != nil {
						mixed[i] = blend(back[i], src[i])
					}
				}
				if wholeBlend != nil {
					mixed = wholeBlend(back, src)
				}
				for i := range src {
					out[i] = 255*(sa*(1-da)*src[i]+sa*da*mixed[i]) + float64(d[i])*(1-sa)
				}
				out[3] = 255 * (sa + da - sa*da)
			}
			for i, v := range out {
				d[i] = uint8(min(255, max(0, v)*(1-keep)+float64(d[i])*keep+0.5))
			}
		}
	}
	if c.opaque && op != "source-over" {
		c.fillAlpha()
	}
}

// over is compositeWith for a color of the opacity a on top of what is there.
func (c *canvas2d) over(m *mask, area image.Rectangle, p paint, a float64) {
	w := c.img.Rect.Dx()
	full := [4]uint8{uint8(p.r), uint8(p.g), uint8(p.b), 255}
	src := [4]float64{p.r, p.g, p.b, 255}
	for y := area.Min.Y; y < area.Max.Y; y++ {
		cov := m.cov[(y-m.y0)*m.w+area.Min.X-m.x0:][:area.Dx()]
		row := c.img.Pix[y*c.img.Stride+area.Min.X*4:][:4*area.Dx()]
		var clip []float32
		if c.st.clip != nil {
			clip = c.st.clip[y*w+area.Min.X:][:area.Dx()]
		}
		for i, v := range cov {
			if v <= 0 {
				continue
			}
			k := a * float64(min(v, 1))
			if clip != nil {
				k *= float64(clip[i])
			}
			d := row[i*4 : i*4+4 : i*4+4]
			if k >= 1 {
				copy(d, full[:])
				continue
			}
			for j := range d {
				d[j] = uint8(src[j]*k + float64(d[j])*(1-k) + 0.5)
			}
		}
	}
}

// fillAlpha makes the bitmap of a context without alpha opaque again.
func (c *canvas2d) fillAlpha() {
	for i := 3; i < len(c.img.Pix); i += 4 {
		c.img.Pix[i] = 255
	}
}

// ---- lines ----------------------------------------------------------------

// strokeShape is what a line of the style s along the path covers. It is
// widened before the transform, so that it can be thicker one way.
func (c *canvas2d) strokeShape(subs [][]pt, closed []bool, s strokeStyle) [][]pt {
	inv, ok := invert(c.st.m)
	if !ok || !(s.lw > 0) {
		return nil
	}
	user := make([][]pt, len(subs))
	for i, sub := range subs {
		user[i] = make([]pt, len(sub))
		for j, p := range sub {
			user[i][j] = apply(inv, p)
		}
	}
	if c.dash != nil {
		user, closed = dashed(user, closed, c.dash, c.dashAt)
	}
	out := strokePolys(user, closed, s, c.scale())
	flip := c.st.m[0]*c.st.m[3]-c.st.m[1]*c.st.m[2] < 0
	for _, poly := range out {
		for i, p := range poly {
			poly[i] = apply(c.st.m, p)
		}
		if flip {
			slices.Reverse(poly)
		}
	}
	return out
}

// maxDashes is into how many a path is cut at most.
const maxDashes = 100000

// dashed cuts paths into dashes: list has the lengths of dashes and gaps in
// turn, and begins at.
func dashed(subs [][]pt, closed []bool, list []float64, at float64) (out [][]pt, open []bool) {
	total := 0.0
	for _, v := range list {
		total += v
	}
	if !(total > 0) || !finite(total, at) {
		return subs, closed
	}
	at = math.Mod(at, total)
	if at < 0 {
		at += total
	}
	first := 0
	for at >= list[first] {
		at -= list[first]
		first = (first + 1) % len(list)
	}
	for i, sub := range subs {
		if i < len(closed) && closed[i] && len(sub) > 0 {
			sub = append(slices.Clone(sub), sub[0])
		}
		if len(sub) < 2 {
			continue
		}
		k, left := first, list[first]-at
		var run []pt
		if k%2 == 0 {
			run = []pt{sub[0]}
		}
		for j := 0; j+1 < len(sub); j++ {
			a, b := sub[j], sub[j+1]
			l := math.Hypot(b.x-a.x, b.y-a.y)
			if l == 0 {
				continue
			}
			pos := 0.0
			for l-pos > left {
				pos += left
				p := pt{a.x + (b.x-a.x)*pos/l, a.y + (b.y-a.y)*pos/l}
				if k%2 == 0 {
					if run = append(run, p); len(run) == 2 && run[0] == run[1] { // only its caps
						run[1].x += (b.x - a.x) / l * 1e-4
						run[1].y += (b.y - a.y) / l * 1e-4
					}
					out = append(out, run)
					run = nil
				} else {
					run = []pt{p}
				}
				k = (k + 1) % len(list)
				if left = list[k]; len(out) > maxDashes {
					return out, make([]bool, len(out))
				}
			}
			left -= l - pos
			if k%2 == 0 {
				run = append(run, b)
			}
		}
		if len(run) > 1 {
			out = append(out, run)
		}
	}
	return out, make([]bool, len(out))
}

// inside reports whether p is in polys, or on an edge of one.
func inside(polys [][]pt, evenOdd bool, p pt) bool {
	wind := 0
	for _, poly := range polys {
		for i, a := range poly {
			b := poly[(i+1)%len(poly)]
			dx, dy := b.x-a.x, b.y-a.y
			k := 0.0
			if l := dx*dx + dy*dy; l > 0 {
				k = min(1, max(0, ((p.x-a.x)*dx+(p.y-a.y)*dy)/l))
			}
			if len(poly) > 1 && math.Hypot(a.x+k*dx-p.x, a.y+k*dy-p.y) < 1e-6 {
				return true
			}
			if (a.y <= p.y) != (b.y <= p.y) && a.x+(p.y-a.y)*dx/dy > p.x {
				if wind++; dy < 0 {
					wind -= 2
				}
			}
		}
	}
	if evenOdd {
		return wind%2 != 0
	}
	return wind != 0
}

// roundRect adds a rectangle whose corners have the radii r: across and down for
// the top left, top right, bottom right and bottom left one.
func (c *canvas2d) roundRect(x, y, w, h float64, r [8]float64) {
	if !finite(x, y, w, h) || !finite(r[:]...) {
		return
	}
	// With a negative width or height x, y is another corner, still the first one,
	// and the path may go the other way round.
	sx, sy := math.Copysign(1, w), math.Copysign(1, h)
	aw, ah := math.Abs(w), math.Abs(h)
	k := 1.0
	for _, side := range [4][3]float64{{aw, r[0], r[2]}, {ah, r[3], r[5]}, {aw, r[4], r[6]}, {ah, r[7], r[1]}} {
		if sum := side[1] + side[2]; sum > side[0] {
			k = min(k, side[0]/sum)
		}
	}
	// at is a place counted from the corner x, y into the rectangle.
	at := func(dx, dy float64) pt { return pt{x + sx*dx, y + sy*dy} }
	line := func(p pt) { c.lineTo(p.x, p.y) }
	// corner goes from a to b, round the corner q.
	corner := func(a, q, b pt) {
		line(a)
		if a != q && b != q {
			const near = 0.5522847498307936 // how far to q a quarter circle bends
			c.cubicTo(a.x+(q.x-a.x)*near, a.y+(q.y-a.y)*near, b.x+(q.x-b.x)*near, b.y+(q.y-b.y)*near, b.x, b.y)
		} else {
			line(q)
			line(b)
		}
	}
	for i := range r {
		r[i] *= k
	}
	from := at(r[0], 0)
	c.moveTo(from.x, from.y)
	corner(at(aw-r[2], 0), at(aw, 0), at(aw, r[3]))
	corner(at(aw, ah-r[5]), at(aw, ah), at(aw-r[4], ah))
	corner(at(r[6], ah), at(0, ah), at(0, ah-r[7]))
	corner(at(0, r[1]), at(0, 0), from)
	c.closePath()
	c.moveTo(x, y)
}

// ---- text -----------------------------------------------------------------

// turned is what m, a shape in a space of its own, covers in area. inv leads
// from the bitmap to that space.
func (m *mask) turned(inv [6]float64, area image.Rectangle) *mask {
	fwd, ok := invert(inv)
	if m == nil || !ok {
		return nil
	}
	lo, hi := pt{math.Inf(1), math.Inf(1)}, pt{math.Inf(-1), math.Inf(-1)}
	for _, p := range [4]pt{{float64(m.x0), float64(m.y0)}, {float64(m.x0 + m.w), float64(m.y0)}, {float64(m.x0), float64(m.y0 + m.h)}, {float64(m.x0 + m.w), float64(m.y0 + m.h)}} {
		p = apply(fwd, p)
		lo, hi = pt{min(lo.x, p.x), min(lo.y, p.y)}, pt{max(hi.x, p.x), max(hi.y, p.y)}
	}
	bound := func(v float64) int { return int(min(1<<30, max(-1<<30, v))) }
	r := image.Rect(bound(lo.x)-2, bound(lo.y)-2, bound(hi.x)+2, bound(hi.y)+2).Intersect(area)
	if r.Empty() {
		return nil
	}
	out := &mask{x0: r.Min.X, y0: r.Min.Y, w: r.Dx(), h: r.Dy(), cov: make([]float32, r.Dx()*r.Dy())}
	at := func(x, y int) float64 {
		if x -= m.x0; x < 0 || x >= m.w {
			return 0
		}
		if y -= m.y0; y < 0 || y >= m.h {
			return 0
		}
		return float64(min(m.cov[y*m.w+x], 1))
	}
	for i := range out.cov {
		p := apply(inv, pt{float64(out.x0+i%out.w) + 0.5, float64(out.y0+i/out.w) + 0.5})
		u, v := p.x-0.5, p.y-0.5
		x, y := math.Floor(u), math.Floor(v)
		u, v = u-x, v-y
		px, py := int(x), int(y)
		out.cov[i] = float32((at(px, py)*(1-u)+at(px+1, py)*u)*(1-v) + (at(px, py+1)*(1-u)+at(px+1, py+1)*u)*v)
	}
	return out
}

// outlined is a line of the half width r along the edge of m.
func (m *mask) outlined(r float64) *mask {
	r = min(r, 40)
	n := int(math.Ceil(r)) + 1
	type near struct {
		dx, dy int
		k      float32
	}
	var disc []near
	for dy := -n; dy <= n; dy++ {
		for dx := -n; dx <= n; dx++ {
			if k := min(1, r+1-math.Hypot(float64(dx), float64(dy))); k > 0 {
				disc = append(disc, near{dx, dy, float32(k)})
			}
		}
	}
	out := &mask{x0: m.x0 - n, y0: m.y0 - n, w: m.w + 2*n, h: m.h + 2*n}
	out.cov = make([]float32, out.w*out.h)
	for y := range out.h {
		for x := range out.w {
			var in, not float32 // the most of the shape, and of what is around it, that is near
			for _, d := range disc {
				px, py := x-n+d.dx, y-n+d.dy
				var v float32
				if px >= 0 && px < m.w && py >= 0 && py < m.h {
					v = min(1, m.cov[py*m.w+px])
				}
				in, not = max(in, v*d.k), max(not, (1-v)*d.k)
				if in == 1 && not == 1 {
					break
				}
			}
			out.cov[y*out.w+x] = min(in, not)
		}
	}
	return out
}
