package skia

import (
	"image"
	"image/color"
	"math"
	"slices"
	"sort"
	"strings"
)

// subpath is one line of a path, with its curves already in pieces.
type subpath struct {
	pts    [][2]float64
	closed bool
}

func polygons(subs []subpath) [][][2]float64 {
	var out [][][2]float64
	for _, s := range subs {
		if len(s.pts) > 2 {
			out = append(out, s.pts)
		}
	}
	return out
}

// svgPen is how a line is drawn along a path.
type svgPen struct {
	width, miter float64
	cap, join    string
	dash         []float64
	offset       float64
}

// outline is what the pen covers along subs: polygons that all turn the same
// way, whose union it is. k is how many pixels a unit is.
func (s svgPen) outline(subs []subpath, k float64) [][][2]float64 {
	hw := s.width / 2
	var out [][][2]float64
	add := func(p ...[2]float64) {
		var area float64
		for i, a := range p {
			b := p[(i+1)%len(p)]
			area += a[0]*b[1] - b[0]*a[1]
		}
		if area < 0 {
			slices.Reverse(p)
		}
		out = append(out, p)
	}
	circle := func(p [2]float64) {
		n := min(max(int(math.Ceil(4*math.Sqrt(hw*k)))*2, 8), 128)
		c := make([][2]float64, n)
		for i := range c {
			sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
			c[i] = [2]float64{p[0] + hw*cos, p[1] + hw*sin}
		}
		add(c...)
	}
	for _, sub := range s.dashed(subs) {
		pts := make([][2]float64, 0, len(sub.pts))
		for _, p := range sub.pts {
			if len(pts) == 0 || math.Hypot(p[0]-pts[len(pts)-1][0], p[1]-pts[len(pts)-1][1]) > 1e-9 {
				pts = append(pts, p)
			}
		}
		if n := len(pts); sub.closed && n > 1 && math.Hypot(pts[0][0]-pts[n-1][0], pts[0][1]-pts[n-1][1]) <= 1e-9 {
			pts = pts[:n-1]
		}
		n := len(pts)
		if n == 0 {
			continue
		}
		if n == 1 { // a dot, if its ends reach out
			p := pts[0]
			if len(sub.pts) < 2 && !sub.closed {
				continue
			}
			switch s.cap {
			case "round":
				circle(p)
			case "square":
				add([2]float64{p[0] - hw, p[1] - hw}, [2]float64{p[0] + hw, p[1] - hw}, [2]float64{p[0] + hw, p[1] + hw}, [2]float64{p[0] - hw, p[1] + hw})
			}
			continue
		}
		segs := n - 1
		if sub.closed && n > 2 {
			segs = n
		}
		dir := func(i int) (dx, dy float64) {
			a, b := pts[i], pts[(i+1)%n]
			l := math.Hypot(b[0]-a[0], b[1]-a[1])
			return (b[0] - a[0]) / l, (b[1] - a[1]) / l
		}
		for i := range segs {
			a, b := pts[i], pts[(i+1)%n]
			dx, dy := dir(i)
			nx, ny := -dy*hw, dx*hw
			if segs == n-1 && s.cap == "square" {
				if i == 0 {
					a = [2]float64{a[0] - dx*hw, a[1] - dy*hw}
				}
				if i == segs-1 {
					b = [2]float64{b[0] + dx*hw, b[1] + dy*hw}
				}
			}
			add([2]float64{a[0] + nx, a[1] + ny}, [2]float64{b[0] + nx, b[1] + ny}, [2]float64{b[0] - nx, b[1] - ny}, [2]float64{a[0] - nx, a[1] - ny})
		}
		if segs == n-1 && s.cap == "round" {
			circle(pts[0])
			circle(pts[n-1])
		}
		for i := range n {
			if segs == n-1 && (i == 0 || i == n-1) {
				continue
			}
			ax, ay := dir((i - 1 + n) % n)
			bx, by := dir(i)
			cross, dot := ax*by-ay*bx, ax*bx+ay*by
			if math.Abs(cross) < 1e-9 && dot > 0 {
				continue
			}
			p, side := pts[i], hw
			if cross > 0 {
				side = -hw
			}
			from := [2]float64{p[0] - side*ay, p[1] + side*ax}
			to := [2]float64{p[0] - side*by, p[1] + side*bx}
			// Where the pieces of a curve meet, all joins look alike.
			mx, my := -ay-by, ax+bx
			l2 := mx*mx + my*my
			switch {
			case s.join == "round" && dot < 0.97:
				circle(p)
			case s.join == "bevel" || l2 < 1e-12 || 2/math.Sqrt(l2) > s.miter:
				add(p, from, to)
			default:
				add(p, from, [2]float64{p[0] + 2*side*mx/l2, p[1] + 2*side*my/l2}, to)
			}
		}
	}
	return out
}

// dashed cuts subs into the dashes of the pen.
func (s svgPen) dashed(subs []subpath) []subpath {
	var total float64
	for _, d := range s.dash {
		if d < 0 {
			return subs
		}
		total += d
	}
	if total <= 0 {
		return subs
	}
	dash := s.dash
	if len(dash)%2 == 1 {
		dash = append(slices.Clone(dash), dash...)
		total *= 2
	}
	var out []subpath
	for _, sub := range subs {
		pts := sub.pts
		if sub.closed && len(pts) > 1 {
			pts = append(slices.Clone(pts), pts[0])
		}
		at := math.Mod(s.offset, total)
		if at < 0 {
			at += total
		}
		i := 0
		for at >= dash[i] {
			at -= dash[i]
			i = (i + 1) % len(dash)
		}
		left := dash[i] - at
		var cur [][2]float64
		if i%2 == 0 && len(pts) > 0 {
			cur = [][2]float64{pts[0]}
		}
		for j := 0; j+1 < len(pts); j++ {
			a, b := pts[j], pts[j+1]
			l := math.Hypot(b[0]-a[0], b[1]-a[1])
			if l/total > 1e4 {
				return subs // too many to be seen
			}
			pos := 0.0
			for l-pos > left {
				pos += left
				p := [2]float64{a[0] + (b[0]-a[0])*pos/l, a[1] + (b[1]-a[1])*pos/l}
				if i%2 == 0 {
					out = append(out, subpath{pts: append(cur, p)})
					cur = nil
				} else {
					cur = [][2]float64{p}
				}
				i = (i + 1) % len(dash)
				left = dash[i]
			}
			left -= l - pos
			if i%2 == 0 {
				cur = append(cur, b)
			}
		}
		if len(cur) > 1 {
			out = append(out, subpath{pts: cur})
		}
	}
	return out
}

// svgSubRows is how many lines across a pixel row fillShape samples; along
// each it takes the exact part of a pixel that is covered.
const svgSubRows = 15

// fillPolygons fills polys (even-odd) with smooth edges.
func fillPolygons(dst *image.NRGBA, polys [][][2]float64, c color.NRGBA) {
	fillShape(dst, polys, true, func(_, _ int) color.NRGBA { return c })
}

type svgEdge struct {
	x0, y0, y1, slope float64
	up                int
}

// fillShape fills polys with smooth edges, with the color that shade gives a
// pixel. A point is inside by the even-odd or else the nonzero rule.
func fillShape(dst *image.NRGBA, polys [][][2]float64, evenOdd bool, shade func(x, y int) color.NRGBA) {
	b := dst.Bounds()
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := minX, maxX
	var edges []svgEdge
	for _, p := range polys {
		for i, a := range p {
			z := p[(i+1)%len(p)]
			if a[0]-a[0] != 0 || a[1]-a[1] != 0 {
				return // not finite
			}
			minX, maxX = min(minX, a[0]), max(maxX, a[0])
			minY, maxY = min(minY, a[1]), max(maxY, a[1])
			up := 1
			if a[1] > z[1] {
				a, z, up = z, a, -1
			}
			if a[1] < z[1] {
				edges = append(edges, svgEdge{a[0], a[1], z[1], (z[0] - a[0]) / (z[1] - a[1]), up})
			}
		}
	}
	bx0, bx1 := float64(b.Min.X), float64(b.Max.X)
	left, right := int(math.Floor(max(minX, bx0))), int(math.Ceil(min(maxX, bx1)))
	y0, y1 := int(math.Floor(max(minY, float64(b.Min.Y)))), int(math.Ceil(min(maxY, float64(b.Max.Y))))
	if left >= right || y0 >= y1 {
		return
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].y0 < edges[j].y0 })
	type crossing struct {
		x  float64
		up int
	}
	cover := make([]float64, right-left)
	var xs []crossing
	var on []svgEdge
	next := 0
	for y := y0; y < y1; y++ {
		clear(cover)
		for sub := range svgSubRows {
			sy := float64(y) + (float64(sub)+0.5)/svgSubRows
			for ; next < len(edges) && edges[next].y0 <= sy; next++ {
				on = append(on, edges[next])
			}
			xs = xs[:0]
			keep := on[:0]
			for _, e := range on {
				if e.y1 > sy {
					keep = append(keep, e)
					xs = append(xs, crossing{e.x0 + (sy-e.y0)*e.slope, e.up})
				}
			}
			on = keep
			slices.SortFunc(xs, func(p, q crossing) int {
				switch {
				case p.x < q.x:
					return -1
				case p.x > q.x:
					return 1
				}
				return 0
			})
			wind := 0
			for i := 0; i+1 < len(xs); i++ {
				if evenOdd {
					wind ^= 1
				} else {
					wind += xs[i].up
				}
				if wind == 0 {
					continue
				}
				a := max(xs[i].x, float64(left)) - float64(left)
				z := min(xs[i+1].x, float64(right)) - float64(left)
				if z <= a {
					continue
				}
				first, last := int(a), min(int(z), len(cover)-1)
				if first == last {
					cover[first] += z - a
					continue
				}
				cover[first] += float64(first+1) - a
				for x := first + 1; x < last; x++ {
					cover[x]++
				}
				cover[last] += z - float64(last)
			}
		}
		for i, v := range cover {
			if v <= 0 {
				continue
			}
			px := shade(left+i, y)
			if px.A = uint8(math.Round(float64(px.A) * min(1, v/svgSubRows))); px.A > 0 {
				blendPixel(dst, left+i, y, px)
			}
		}
	}
}

// svgGradient is a linearGradient or radialGradient.
type svgGradient struct {
	attrs  map[string]string
	href   string
	radial bool
	stops  []svgStop
}

type svgStop struct {
	at    float64
	color color.NRGBA
}

// resolve fills in what g takes from the gradient it refers to.
func (g *svgGradient) resolve(all map[string]*svgGradient) *svgGradient {
	out := *g
	from := g
	for range 8 {
		from = all[strings.TrimPrefix(from.href, "#")]
		if from == nil {
			break
		}
		if len(out.stops) == 0 {
			out.stops = from.stops
		}
		attrs := map[string]string{}
		for k, v := range from.attrs {
			attrs[k] = v
		}
		for k, v := range out.attrs {
			attrs[k] = v
		}
		out.attrs = attrs
	}
	return &out
}

// shade returns the color of each pixel for a shape with bounds box in its own
// units, which m takes to pixels, or nil if nothing is painted.
func (g *svgGradient) shade(m svgMatrix, box [4]float64, op float64) func(x, y int) color.NRGBA {
	if len(g.stops) == 0 {
		return nil
	}
	flat := func(c color.NRGBA) func(x, y int) color.NRGBA {
		c.A = uint8(math.Round(float64(c.A) * op))
		return func(_, _ int) color.NRGBA { return c }
	}
	last := g.stops[len(g.stops)-1].color
	if len(g.stops) == 1 {
		return flat(last)
	}
	units := !strings.EqualFold(g.attrs["gradientunits"], "userSpaceOnUse")
	if units {
		if box[2] <= 0 || box[3] <= 0 {
			return nil
		}
		m = m.mul(svgMatrix{box[2], 0, 0, box[3], box[0], box[1]})
	}
	if tr := g.attrs["gradienttransform"]; tr != "" {
		m = m.mul(parseSVGTransform(tr))
	}
	back, ok := m.inverse()
	if !ok {
		return flat(last)
	}
	num := func(name, otherwise string) float64 {
		s := g.attrs[name]
		if s == "" {
			s = otherwise
		}
		if v, ok := strings.CutSuffix(s, "%"); ok {
			return parseSVGLen(v) / 100
		}
		return parseSVGLen(s)
	}
	var where func(x, y float64) float64
	if g.radial {
		cx, cy, r := num("cx", "50%"), num("cy", "50%"), num("r", "50%")
		fx, fy := cx, cy
		if g.attrs["fx"] != "" {
			fx = num("fx", "")
		}
		if g.attrs["fy"] != "" {
			fy = num("fy", "")
		}
		if r <= 0 {
			return flat(last)
		}
		if d := math.Hypot(fx-cx, fy-cy); d > r*0.999 { // the focus stays inside
			fx, fy = cx+(fx-cx)*r*0.999/d, cy+(fy-cy)*r*0.999/d
		}
		ex, ey := fx-cx, fy-cy
		c := r*r - ex*ex - ey*ey
		where = func(x, y float64) float64 {
			dx, dy := x-fx, y-fy
			b := ex*dx + ey*dy
			a := dx*dx + dy*dy
			if a == 0 {
				return 0
			}
			return a / (math.Sqrt(b*b+a*c) - b)
		}
	} else {
		x1, y1, x2, y2 := num("x1", "0%"), num("y1", "0%"), num("x2", "100%"), num("y2", "0%")
		dx, dy := x2-x1, y2-y1
		l2 := dx*dx + dy*dy
		if l2 == 0 {
			return flat(last)
		}
		where = func(x, y float64) float64 { return ((x-x1)*dx + (y-y1)*dy) / l2 }
	}
	spread := strings.ToLower(g.attrs["spreadmethod"])
	return func(x, y int) color.NRGBA {
		t := where(back.at(float64(x)+0.5, float64(y)+0.5))
		switch spread {
		case "repeat":
			t -= math.Floor(t)
		case "reflect":
			if t = math.Mod(math.Abs(t), 2); t > 1 {
				t = 2 - t
			}
		}
		c := g.at(t)
		c.A = uint8(math.Round(float64(c.A) * op))
		return c
	}
}

func (g *svgGradient) at(t float64) color.NRGBA {
	s := g.stops
	if t <= s[0].at {
		return s[0].color
	}
	for i := 1; i < len(s); i++ {
		if t >= s[i].at {
			continue
		}
		a, b := s[i-1].color, s[i].color
		f := (t - s[i-1].at) / (s[i].at - s[i-1].at)
		mix := func(p, q uint8) uint8 { return uint8(math.Round(float64(p) + (float64(q)-float64(p))*f)) }
		return color.NRGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), mix(a.A, b.A)}
	}
	return s[len(s)-1].color
}
