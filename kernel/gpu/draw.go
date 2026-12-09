package gpu

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"

	"golang.org/x/image/vector"
)

// 2D drawing on a Surface with the CPU: alpha blending, anti-aliased
// shapes and lines (any path, through golang.org/x/image/vector), copies
// within and between surfaces (scrolling, sprites) and gradients. Text is
// kernel/font's Face.String on the same Pix and Stride. Colors are
// color.NRGBA: straight (not premultiplied) alpha, A = 0xff opaque.
//
// Everything clips to the surface; nothing presents: draw, then Present
// the rectangle you changed (the union of what these return).

// Blend paints r with c, mixing by c's alpha.
func Blend(s Surface, r image.Rectangle, c color.NRGBA) image.Rectangle {
	r = r.Intersect(s.Bounds())
	if r.Empty() || c.A == 0 {
		return image.Rectangle{}
	}
	if c.A == 0xff {
		Fill(s, r, color.RGBA{c.R, c.G, c.B, 0xff})
		return r
	}
	pix, stride := s.Pix(), s.Stride()
	a := uint32(c.A)
	inv := 255 - a
	// Each pixel is one little-endian word B, G, R, X; blue and red are
	// mixed together in its two 16-bit halves, green alone.
	crb := (uint32(c.B) | uint32(c.R)<<16) * a
	cg := uint32(c.G) * a
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := pix[y*stride+4*r.Min.X : y*stride+4*r.Max.X]
		for i := 0; i+4 <= len(row); i += 4 {
			p := binary.LittleEndian.Uint32(row[i:])
			rb := div255x2(crb + (p&0x00ff00ff)*inv)
			g := div255x2(cg + (p>>8&0xff)*inv)
			binary.LittleEndian.PutUint32(row[i:], rb|g<<8|0xff000000)
		}
	}
	return r
}

// div255x2 is (v+127)/255 in each 16-bit half of x, each half at most
// 255*255: the identity (v+127)/255 = (t + t>>8) >> 8 with t = v+128 is
// exact there, and t + t>>8 still fits in 16 bits.
func div255x2(x uint32) uint32 {
	t := x + 0x00800080
	return (t + (t>>8)&0x00ff00ff) >> 8 & 0x00ff00ff
}

// Mask paints c through mask (coverage 0..255, e.g. a rasterized shape or
// a glyph) with the mask's origin at at: the primitive every anti-aliased
// operation ends in.
func Mask(s Surface, at image.Point, mask *image.Alpha, c color.NRGBA) image.Rectangle {
	mb := mask.Bounds()
	r := mb.Sub(mb.Min).Add(at).Intersect(s.Bounds())
	if r.Empty() || c.A == 0 {
		return image.Rectangle{}
	}
	pix, stride := s.Pix(), s.Stride()
	ca := uint32(c.A)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		mrow := mask.Pix[mask.PixOffset(mb.Min.X+r.Min.X-at.X, mb.Min.Y+y-at.Y):]
		row := pix[y*stride+4*r.Min.X:]
		for x := 0; x < r.Dx(); x++ {
			a := uint32(mrow[x]) * ca / 255
			if a == 0 {
				continue
			}
			d := row[4*x : 4*x+4]
			if a == 255 {
				d[0], d[1], d[2], d[3] = c.B, c.G, c.R, 0xff
				continue
			}
			inv := 255 - a
			d[0] = byte((uint32(c.B)*a + uint32(d[0])*inv + 127) / 255)
			d[1] = byte((uint32(c.G)*a + uint32(d[1])*inv + 127) / 255)
			d[2] = byte((uint32(c.R)*a + uint32(d[2])*inv + 127) / 255)
			d[3] = 0xff
		}
	}
	return r
}

// Path is a shape in surface coordinates (float32 pixels, y down): one or
// more closed outlines, filled with the non-zero rule, anti-aliased.
type Path struct {
	ops                    []pathOp
	has                    bool // the bounds hold a point
	minX, minY, maxX, maxY float32
}

type pathOp struct {
	kind byte // 'M' move, 'L' line, 'Q' quadratic, 'C' cubic, 'Z' close
	pts  [3][2]float32
}

func (p *Path) grow(x, y float32) {
	if !p.has {
		p.has = true
		p.minX, p.maxX, p.minY, p.maxY = x, x, y, y
		return
	}
	p.minX, p.maxX = min(p.minX, x), max(p.maxX, x)
	p.minY, p.maxY = min(p.minY, y), max(p.maxY, y)
}

func (p *Path) add(kind byte, pts ...float32) {
	op := pathOp{kind: kind}
	for i := 0; i < len(pts)/2; i++ {
		op.pts[i] = [2]float32{pts[2*i], pts[2*i+1]}
		p.grow(pts[2*i], pts[2*i+1])
	}
	p.ops = append(p.ops, op)
}

// MoveTo starts an outline at (x, y).
func (p *Path) MoveTo(x, y float32) { p.add('M', x, y) }

// LineTo adds a straight edge.
func (p *Path) LineTo(x, y float32) { p.add('L', x, y) }

// QuadTo adds a quadratic Bézier curve through control point (cx, cy).
func (p *Path) QuadTo(cx, cy, x, y float32) { p.add('Q', cx, cy, x, y) }

// CubeTo adds a cubic Bézier curve.
func (p *Path) CubeTo(c1x, c1y, c2x, c2y, x, y float32) { p.add('C', c1x, c1y, c2x, c2y, x, y) }

// Close ends the outline with an edge back to its start.
func (p *Path) Close() { p.ops = append(p.ops, pathOp{kind: 'Z'}) }

// Bounds is the pixel rectangle the path can touch.
func (p *Path) Bounds() image.Rectangle {
	if !p.has {
		return image.Rectangle{}
	}
	return image.Rect(int(math.Floor(float64(p.minX))), int(math.Floor(float64(p.minY))),
		int(math.Ceil(float64(p.maxX)))+1, int(math.Ceil(float64(p.maxY)))+1)
}

// Rasterize is the path's coverage: an alpha mask of Bounds, clipped to
// clip (nil mask if nothing is left).
func (p *Path) Rasterize(clip image.Rectangle) (*image.Alpha, image.Point) {
	b := p.Bounds().Intersect(clip)
	if b.Empty() {
		return nil, image.Point{}
	}
	var z vector.Rasterizer
	z.Reset(b.Dx(), b.Dy())
	ox, oy := float32(b.Min.X), float32(b.Min.Y)
	for _, op := range p.ops {
		q := op.pts
		switch op.kind {
		case 'M':
			z.MoveTo(q[0][0]-ox, q[0][1]-oy)
		case 'L':
			z.LineTo(q[0][0]-ox, q[0][1]-oy)
		case 'Q':
			z.QuadTo(q[0][0]-ox, q[0][1]-oy, q[1][0]-ox, q[1][1]-oy)
		case 'C':
			z.CubeTo(q[0][0]-ox, q[0][1]-oy, q[1][0]-ox, q[1][1]-oy, q[2][0]-ox, q[2][1]-oy)
		case 'Z':
			z.ClosePath()
		}
	}
	mask := image.NewAlpha(image.Rect(0, 0, b.Dx(), b.Dy()))
	z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	return mask, b.Min
}

// FillPath paints the path's inside with c.
func FillPath(s Surface, p *Path, c color.NRGBA) image.Rectangle {
	mask, at := p.Rasterize(s.Bounds())
	if mask == nil {
		return image.Rectangle{}
	}
	return Mask(s, at, mask, c)
}

// kappa places cubic control points for a quarter circle.
const kappa = 0.5522847498

// Ellipse adds an ellipse centred on (cx, cy) as a closed outline.
func (p *Path) Ellipse(cx, cy, rx, ry float32) {
	kx, ky := rx*kappa, ry*kappa
	p.MoveTo(cx+rx, cy)
	p.CubeTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	p.CubeTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	p.CubeTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	p.CubeTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	p.Close()
}

// RoundRect adds a rectangle with corners of radius rad.
func (p *Path) RoundRect(r image.Rectangle, rad float32) {
	x0, y0, x1, y1 := float32(r.Min.X), float32(r.Min.Y), float32(r.Max.X), float32(r.Max.Y)
	rad = min(rad, (x1-x0)/2, (y1-y0)/2)
	k := rad * (1 - kappa)
	p.MoveTo(x0+rad, y0)
	p.LineTo(x1-rad, y0)
	p.CubeTo(x1-k, y0, x1, y0+k, x1, y0+rad)
	p.LineTo(x1, y1-rad)
	p.CubeTo(x1, y1-k, x1-k, y1, x1-rad, y1)
	p.LineTo(x0+rad, y1)
	p.CubeTo(x0+k, y1, x0, y1-k, x0, y1-rad)
	p.LineTo(x0, y0+rad)
	p.CubeTo(x0, y0+k, x0+k, y0, x0+rad, y0)
	p.Close()
}

// Polygon adds a closed outline through pts.
func (p *Path) Polygon(pts ...image.Point) {
	for i, q := range pts {
		if i == 0 {
			p.MoveTo(float32(q.X), float32(q.Y))
		} else {
			p.LineTo(float32(q.X), float32(q.Y))
		}
	}
	if len(pts) > 0 {
		p.Close()
	}
}

// Line paints an anti-aliased line of the given width from (x0, y0) to
// (x1, y1), with square-cut ends.
func Line(s Surface, x0, y0, x1, y1, width float32, c color.NRGBA) image.Rectangle {
	dx, dy := x1-x0, y1-y0
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l == 0 || width <= 0 {
		return image.Rectangle{}
	}
	nx, ny := -dy/l*width/2, dx/l*width/2
	var p Path
	p.MoveTo(x0+nx, y0+ny)
	p.LineTo(x1+nx, y1+ny)
	p.LineTo(x1-nx, y1-ny)
	p.LineTo(x0-nx, y0-ny)
	p.Close()
	return FillPath(s, &p, c)
}

// Circle paints a filled anti-aliased circle.
func Circle(s Surface, cx, cy, r float32, c color.NRGBA) image.Rectangle {
	var p Path
	p.Ellipse(cx, cy, r, r)
	return FillPath(s, &p, c)
}

// Ring paints a circle's outline of the given width.
func Ring(s Surface, cx, cy, r, width float32, c color.NRGBA) image.Rectangle {
	var p Path
	p.Ellipse(cx, cy, r+width/2, r+width/2)
	inner := r - width/2
	if inner > 0 { // the inner outline backwards: non-zero leaves it empty
		k := inner * kappa
		p.MoveTo(cx+inner, cy)
		p.CubeTo(cx+inner, cy-k, cx+k, cy-inner, cx, cy-inner)
		p.CubeTo(cx-k, cy-inner, cx-inner, cy-k, cx-inner, cy)
		p.CubeTo(cx-inner, cy+k, cx-k, cy+inner, cx, cy+inner)
		p.CubeTo(cx+k, cy+inner, cx+inner, cy+k, cx+inner, cy)
		p.Close()
	}
	return FillPath(s, &p, c)
}

// FillRoundRect paints r with rounded corners.
//
// Only the four corners go through the rasterizer; the rest is three plain
// rectangles, whose edges lie on pixel boundaries and so are fully covered.
// Rasterizing the whole panel and blending it through a mask cost most of a
// full-screen frame (silicon on the Mac's 3456x2234 panel, 12-08).
func FillRoundRect(s Surface, r image.Rectangle, rad float32, c color.NRGBA) image.Rectangle {
	r = r.Canon()
	if r.Empty() || c.A == 0 {
		return image.Rectangle{}
	}
	rad = min(rad, float32(r.Dx())/2, float32(r.Dy())/2)
	k := int(math.Ceil(float64(rad)))
	if k <= 0 {
		return Blend(s, r, c)
	}
	// Corner boxes: k square, but never overlapping (a rect narrower than
	// 2k splits at its middle).
	lx, rx := r.Min.X+min(k, r.Dx()/2), r.Max.X-min(k, r.Dx()-r.Dx()/2)
	ty, by := r.Min.Y+min(k, r.Dy()/2), r.Max.Y-min(k, r.Dy()-r.Dy()/2)
	var p Path
	p.RoundRect(r, rad)
	for _, q := range [4]image.Rectangle{
		image.Rect(r.Min.X, r.Min.Y, lx, ty),
		image.Rect(rx, r.Min.Y, r.Max.X, ty),
		image.Rect(r.Min.X, by, lx, r.Max.Y),
		image.Rect(rx, by, r.Max.X, r.Max.Y),
	} {
		if mask, at := p.Rasterize(q.Intersect(s.Bounds())); mask != nil {
			Mask(s, at, mask, c)
		}
	}
	Blend(s, image.Rect(lx, r.Min.Y, rx, ty), c)
	Blend(s, image.Rect(r.Min.X, ty, r.Max.X, by), c)
	Blend(s, image.Rect(lx, by, rx, r.Max.Y), c)
	return r.Intersect(s.Bounds())
}

// Gradient fills r with a linear gradient from c0 to c1, top to bottom
// (vertical) or left to right.
func Gradient(s Surface, r image.Rectangle, c0, c1 color.NRGBA, vertical bool) image.Rectangle {
	r = r.Intersect(s.Bounds())
	if r.Empty() {
		return r
	}
	n := r.Dx()
	if vertical {
		n = r.Dy()
	}
	lerp := func(a, b uint8, i int) uint8 {
		return uint8((int(a)*(n-1-i) + int(b)*i) / max(1, n-1))
	}
	for i := range n {
		c := color.NRGBA{lerp(c0.R, c1.R, i), lerp(c0.G, c1.G, i), lerp(c0.B, c1.B, i), lerp(c0.A, c1.A, i)}
		if vertical {
			Blend(s, image.Rect(r.Min.X, r.Min.Y+i, r.Max.X, r.Min.Y+i+1), c)
		} else {
			Blend(s, image.Rect(r.Min.X+i, r.Min.Y, r.Min.X+i+1, r.Max.Y), c)
		}
	}
	return r
}

// CopyRect copies the pixels of src (a rectangle of s) so its top-left
// lands at dst, within the same surface: scrolling. Overlap is fine.
func CopyRect(s Surface, src image.Rectangle, dst image.Point) image.Rectangle {
	return Blit(s, dst, s, src)
}

// Blit copies the src rectangle of from to dst on s (from may be s;
// overlapping rectangles copy as if through a temporary). Opaque: no
// blending.
func Blit(s Surface, dst image.Point, from Surface, src image.Rectangle) image.Rectangle {
	src = src.Intersect(from.Bounds())
	d := src.Sub(src.Min).Add(dst)
	clipped := d.Intersect(s.Bounds())
	if clipped.Empty() {
		return image.Rectangle{}
	}
	src = clipped.Sub(dst).Add(src.Min)
	sp, ss := from.Pix(), from.Stride()
	dp, ds := s.Pix(), s.Stride()
	w := 4 * clipped.Dx()
	rows := clipped.Dy()
	copyRow := func(i int) {
		so := (src.Min.Y+i)*ss + 4*src.Min.X
		do := (clipped.Min.Y+i)*ds + 4*clipped.Min.X
		copy(dp[do:do+w], sp[so:so+w]) // copy is memmove: same-row overlap is fine
	}
	if from == s && clipped.Min.Y > src.Min.Y { // moving down: last row first
		for i := rows - 1; i >= 0; i-- {
			copyRow(i)
		}
	} else {
		for i := range rows {
			copyRow(i)
		}
	}
	return clipped
}
