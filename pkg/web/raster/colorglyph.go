package skia

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sort"

	gotext "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
)

// Glyphs in colour: pictures (CBDT, sbix), and layers of shapes (COLR).

// affine maps x, y to m[0]x + m[2]y + m[4], m[1]x + m[3]y + m[5].
type affine [6]float32

func (m affine) at(x, y float32) (float32, float32) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// after is n first, and then m.
func (m affine) after(n affine) affine {
	return affine{
		m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4], m[1]*n[4] + m[3]*n[5] + m[5],
	}
}

func (m affine) inverse() (affine, bool) {
	d := m[0]*m[3] - m[1]*m[2]
	if d == 0 {
		return m, false
	}
	return affine{m[3] / d, -m[1] / d, -m[2] / d, m[0] / d, (m[2]*m[5] - m[3]*m[4]) / d, (m[1]*m[4] - m[0]*m[5]) / d}, true
}

const maxGlyphSide = 4096

// part is a number that the font has in 16384ths.
func part(v tables.Fixed214) float32 { return float32(v) / (1 << 14) }

// fillGlyph is the shape of a glyph and where it goes. With a box that isn't
// empty the mask is as large as that.
func fillGlyph(z *vector.Rasterizer, face *gotext.Face, gid gotext.GID, m affine, bold float32, box image.Rectangle) (image.Rectangle, *image.Alpha) {
	o, ok := face.GlyphDataOutline(gid)
	if !ok || len(o.Segments) == 0 {
		return box, nil
	}
	x0, y0, x1, y1 := float32(math.MaxFloat32), float32(math.MaxFloat32), float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	segs := make([]opentype.Segment, len(o.Segments))
	for i, s := range o.Segments {
		for j := range s.ArgsSlice() {
			x, y := m.at(s.Args[j].X, s.Args[j].Y)
			s.Args[j].X, s.Args[j].Y = x, y
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x+bold), max(y1, y)
		}
		segs[i] = s
	}
	if box.Empty() {
		floor := func(v float32) int { return int(math.Floor(float64(v))) }
		box = image.Rect(floor(x0), floor(y0), floor(x1)+1, floor(y1)+1)
	}
	if box.Dx() > maxGlyphSide || box.Dy() > maxGlyphSide {
		return image.Rectangle{}, nil
	}
	z.Reset(box.Dx(), box.Dy())
	z.DrawOp = draw.Src
	trace := func(dx float32) {
		dx, dy := dx-float32(box.Min.X), -float32(box.Min.Y)
		open := false
		for _, s := range segs {
			a := s.Args
			switch s.Op {
			case opentype.SegmentOpMoveTo:
				if open {
					z.ClosePath()
				}
				open = true
				z.MoveTo(dx+a[0].X, dy+a[0].Y)
			case opentype.SegmentOpLineTo:
				z.LineTo(dx+a[0].X, dy+a[0].Y)
			case opentype.SegmentOpQuadTo:
				z.QuadTo(dx+a[0].X, dy+a[0].Y, dx+a[1].X, dy+a[1].Y)
			case opentype.SegmentOpCubeTo:
				z.CubeTo(dx+a[0].X, dy+a[0].Y, dx+a[1].X, dy+a[1].Y, dx+a[2].X, dy+a[2].Y)
			}
		}
		z.ClosePath()
	}
	trace(0)
	if bold > 0 {
		trace(bold / 2)
		trace(bold)
	}
	mask := image.NewAlpha(image.Rect(0, 0, box.Dx(), box.Dy()))
	z.Draw(mask, mask.Rect, image.Opaque, image.Point{})
	return box, mask
}

// picture is a glyph with its own colours, nil if it has none. byInk says
// that it has also that of the text.
func (s *shapeFont) picture(gid gotext.GID, ink color.NRGBA) (at image.Rectangle, img *image.RGBA, byInk bool) {
	if c, ok := s.face.GlyphDataColor(gid); ok {
		return s.layers(gid, c.Paint, ink)
	}
	b, ok := s.face.GlyphDataBitmap(gid)
	if !ok || b.Format != gotext.PNG {
		return at, nil, false
	}
	e, ok := s.face.GlyphExtents(gid)
	if !ok || e.Width == 0 || e.Height == 0 {
		return at, nil, false
	}
	src, err := png.Decode(bytes.NewReader(b.Data))
	if err != nil {
		return at, nil, false
	}
	round := func(v float32) int { return int(math.Round(float64(v * s.scale))) }
	at = image.Rect(round(e.XBearing), -round(e.YBearing), round(e.XBearing+e.Width), -round(e.YBearing+e.Height)).Canon()
	if at.Empty() || at.Dx() > maxGlyphSide || at.Dy() > maxGlyphSide {
		return at, nil, false
	}
	img = image.NewRGBA(image.Rect(0, 0, at.Dx(), at.Dy()))
	xdraw.CatmullRom.Scale(img, img.Rect, src, src.Bounds(), xdraw.Src, nil)
	return at, img, false
}

// layers draws a glyph of the COLR table.
func (s *shapeFont) layers(gid gotext.GID, paint tables.PaintTable, ink color.NRGBA) (image.Rectangle, *image.RGBA, bool) {
	p := &painter{face: s.face, ink: ink}
	p.ink.A = 255
	m := affine{s.scale, 0, 0, -s.scale, 0, 0}
	// Room for all of it: a square around the em, and what the font says.
	em := float32(s.face.Upem())
	x0, y0, x1, y1 := -em/2, -em/2, em*2, em*1.5
	if e, ok := s.face.GlyphExtents(gid); ok && e.Width != 0 {
		x0, x1 = min(e.XBearing, 0), max(e.XBearing+e.Width, em)*1.1
		y0, y1 = min(e.YBearing+e.Height, -em/4), max(e.YBearing, em)*1.1
	}
	ax, ay := m.at(x0, y1)
	bx, by := m.at(x1, y0)
	p.box = image.Rect(int(ax)-2, int(ay)-2, int(bx)+2, int(by)+2)
	if p.box.Dx() > maxGlyphSide || p.box.Dy() > maxGlyphSide {
		return p.box, nil, false
	}
	img := image.NewRGBA(image.Rect(0, 0, p.box.Dx(), p.box.Dy()))
	p.paint(img, paint, m, nil, 0)
	return p.box, img, p.byInk
}

// painter draws the paints of a COLR table.
type painter struct {
	face  *gotext.Face
	box   image.Rectangle
	ink   color.NRGBA
	byInk bool
	buf   vector.Rasterizer
	done  int // paints, of which a bad font could have no end
}

// paint draws q into img, where mask lets it (nil: everywhere).
func (p *painter) paint(img *image.RGBA, q tables.PaintTable, m affine, mask *image.Alpha, depth int) {
	if p.done++; depth > 32 || p.done > 4000 {
		return
	}
	depth++
	around := func(t affine, x, y int16) affine {
		cx, cy := float32(x), float32(y)
		return affine{1, 0, 0, 1, cx, cy}.after(t).after(affine{1, 0, 0, 1, -cx, -cy})
	}
	turn := func(a tables.Fixed214) affine {
		sin, cos := math.Sincos(float64(part(a)) * math.Pi)
		return affine{float32(cos), float32(sin), -float32(sin), float32(cos)}
	}
	skew := func(x, y tables.Fixed214) affine {
		return affine{1, float32(math.Tan(float64(part(y)) * math.Pi)), -float32(math.Tan(float64(part(x)) * math.Pi)), 1}
	}
	scale := func(x, y tables.Fixed214) affine { return affine{part(x), 0, 0, part(y)} }
	then := func(next tables.PaintTable, t affine) { p.paint(img, next, m.after(t), mask, depth) }
	switch q := q.(type) {
	case tables.PaintColrLayersResolved:
		for _, l := range q {
			if _, g := fillGlyph(&p.buf, p.face, gotext.GID(l.GlyphID), m, 0, p.box); g != nil {
				p.fill(img, both(g, mask), m, func(float32, float32) color.RGBA { return p.color(l.PaletteIndex, 1) }, true)
			}
		}
	case tables.PaintColrLayers:
		list, err := p.face.COLR.LayerList.Resolve(q)
		if err != nil {
			return
		}
		for _, l := range list {
			p.paint(img, l, m, mask, depth)
		}
	case tables.PaintColrGlyph:
		if c, ok := p.face.GlyphDataColor(gotext.GID(q.GlyphID)); ok {
			p.paint(img, c.Paint, m, mask, depth)
		}
	case tables.PaintGlyph:
		if _, g := fillGlyph(&p.buf, p.face, gotext.GID(q.GlyphID), m, 0, p.box); g != nil {
			p.paint(img, q.Paint, m, both(g, mask), depth)
		}
	case tables.PaintSolid:
		p.fill(img, mask, m, func(float32, float32) color.RGBA { return p.color(q.PaletteIndex, part(q.Alpha)) }, true)
	case tables.PaintVarSolid:
		p.fill(img, mask, m, func(float32, float32) color.RGBA { return p.color(q.PaletteIndex, part(q.Alpha)) }, true)
	case tables.PaintLinearGradient:
		p.fill(img, mask, m, p.linear(p.stops(q.ColorLine), q.X0, q.Y0, q.X1, q.Y1, q.X2, q.Y2), false)
	case tables.PaintVarLinearGradient:
		p.fill(img, mask, m, p.linear(p.stops(still(q.ColorLine)), q.X0, q.Y0, q.X1, q.Y1, q.X2, q.Y2), false)
	case tables.PaintRadialGradient:
		p.fill(img, mask, m, p.radial(p.stops(q.ColorLine), q.X0, q.Y0, q.Radius0, q.X1, q.Y1, q.Radius1), false)
	case tables.PaintVarRadialGradient:
		p.fill(img, mask, m, p.radial(p.stops(still(q.ColorLine)), q.X0, q.Y0, q.Radius0, q.X1, q.Y1, q.Radius1), false)
	case tables.PaintSweepGradient:
		p.fill(img, mask, m, p.sweep(p.stops(q.ColorLine), q.CenterX, q.CenterY, q.StartAngle, q.EndAngle), false)
	case tables.PaintTransform:
		t := q.Transform
		then(q.Paint, affine{float32(t.Xx), float32(t.Yx), float32(t.Xy), float32(t.Yy), float32(t.Dx), float32(t.Dy)})
	case tables.PaintVarTransform:
		t := q.Transform
		then(q.Paint, affine{float32(t.Xx), float32(t.Yx), float32(t.Xy), float32(t.Yy), float32(t.Dx), float32(t.Dy)})
	case tables.PaintTranslate:
		then(q.Paint, affine{1, 0, 0, 1, float32(q.Dx), float32(q.Dy)})
	case tables.PaintVarTranslate:
		then(q.Paint, affine{1, 0, 0, 1, float32(q.Dx), float32(q.Dy)})
	case tables.PaintScale:
		then(q.Paint, scale(q.ScaleX, q.ScaleY))
	case tables.PaintScaleAroundCenter:
		then(q.Paint, around(scale(q.ScaleX, q.ScaleY), q.CenterX, q.CenterY))
	case tables.PaintScaleUniform:
		then(q.Paint, scale(q.Scale, q.Scale))
	case tables.PaintScaleUniformAroundCenter:
		then(q.Paint, around(scale(q.Scale, q.Scale), q.CenterX, q.CenterY))
	case tables.PaintRotate:
		then(q.Paint, turn(q.Angle))
	case tables.PaintRotateAroundCenter:
		then(q.Paint, around(turn(q.Angle), q.CenterX, q.CenterY))
	case tables.PaintSkew:
		then(q.Paint, skew(q.XSkewAngle, q.YSkewAngle))
	case tables.PaintSkewAroundCenter:
		then(q.Paint, around(skew(q.XSkewAngle, q.YSkewAngle), q.CenterX, q.CenterY))
	case tables.PaintComposite:
		below, above := image.NewRGBA(img.Rect), image.NewRGBA(img.Rect)
		p.paint(below, q.BackdropPaint, m, mask, depth)
		p.paint(above, q.SourcePaint, m, mask, depth)
		p.composite(below, above, q.CompositeMode)
		draw.Draw(img, img.Rect, below, image.Point{}, draw.Over)
	}
}

// composite puts above on below, in below.
func (p *painter) composite(below, above *image.RGBA, mode tables.CompositeMode) {
	for i := 0; i < len(below.Pix); i += 4 {
		b, a := below.Pix[i:i+4], above.Pix[i:i+4]
		ba, aa := int(b[3]), int(a[3])
		fa, fb := 255, 255-aa // over
		switch mode {
		case tables.CompositeClear:
			fa, fb = 0, 0
		case tables.CompositeSrc:
			fb = 0
		case tables.CompositeDest:
			fa, fb = 0, 255
		case tables.CompositeDestOver:
			fa, fb = 255-ba, 255
		case tables.CompositeSrcIn:
			fa, fb = ba, 0
		case tables.CompositeDestIn:
			fa, fb = 0, aa
		case tables.CompositeSrcOut:
			fa, fb = 255-ba, 0
		case tables.CompositeDestOut:
			fa, fb = 0, 255-aa
		case tables.CompositeSrcAtop:
			fa, fb = ba, 255-aa
		case tables.CompositeDestAtop:
			fa, fb = 255-ba, aa
		case tables.CompositeXor:
			fa, fb = 255-ba, 255-aa
		}
		for j := range b {
			b[j] = uint8(min((int(a[j])*fa+int(b[j])*fb+127)/255, 255))
		}
	}
}

// both is where a and b let paint through. b may be nil.
func both(a, b *image.Alpha) *image.Alpha {
	if b == nil {
		return a
	}
	for i := range a.Pix {
		a.Pix[i] = uint8(int(a.Pix[i]) * int(b.Pix[i]) / 255)
	}
	return a
}

// fill paints with the colour that at gives for a place in the units of the
// font. flat says that it is one for all.
func (p *painter) fill(img *image.RGBA, mask *image.Alpha, m affine, at func(x, y float32) color.RGBA, flat bool) {
	inv, ok := m.inverse()
	if !ok || at == nil {
		return
	}
	c := at(0, 0)
	for y := range img.Rect.Dy() {
		row := img.Pix[y*img.Stride:]
		for x := range img.Rect.Dx() {
			cover := uint32(255)
			if mask != nil {
				if cover = uint32(mask.Pix[y*mask.Stride+x]); cover == 0 {
					continue
				}
			}
			if !flat {
				c = at(inv.at(float32(x+p.box.Min.X)+0.5, float32(y+p.box.Min.Y)+0.5))
			}
			d := row[4*x : 4*x+4 : 4*x+4]
			left := 255 - uint32(c.A)*cover/255
			for i, v := range [4]uint8{c.R, c.G, c.B, c.A} {
				d[i] = uint8(min((uint32(v)*cover+uint32(d[i])*left+127)/255, 255))
			}
		}
	}
}

// color is one of the font's, which are not multiplied with their alpha.
func (p *painter) color(i uint16, alpha float32) color.RGBA {
	c := p.ink
	if i == 0xffff {
		p.byInk = true
	} else {
		if len(p.face.CPAL) == 0 || int(i) >= len(p.face.CPAL[0]) {
			return color.RGBA{}
		}
		e := p.face.CPAL[0][i]
		c = color.NRGBA{e.Red, e.Green, e.Blue, e.Alpha}
	}
	c.A = uint8(float32(c.A)*min(max(alpha, 0), 1) + 0.5)
	return color.RGBAModel.Convert(c).(color.RGBA)
}

// still is a line of colours without what may vary in it.
func still(l tables.VarColorLine) tables.ColorLine {
	out := tables.ColorLine{Extend: l.Extend}
	for _, s := range l.ColorStops {
		out.ColorStops = append(out.ColorStops, tables.ColorStop{StopOffset: s.StopOffset, PaletteIndex: s.PaletteIndex, Alpha: s.Alpha})
	}
	return out
}

// stops is the colour at each place of a line of colours, nil if it has none.
func (p *painter) stops(l tables.ColorLine) func(t float32) color.RGBA {
	type stop struct {
		at float32
		c  color.RGBA
	}
	var list []stop
	for _, s := range l.ColorStops {
		list = append(list, stop{part(s.StopOffset), p.color(s.PaletteIndex, part(s.Alpha))})
	}
	if len(list) == 0 {
		return nil
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].at < list[j].at })
	first, last := list[0].at, list[len(list)-1].at
	return func(t float32) color.RGBA {
		if span := last - first; span > 0 && l.Extend != tables.ExtendPad {
			u := float64((t - first) / span)
			k := math.Floor(u)
			u -= k
			if l.Extend == tables.ExtendReflect && int(k)%2 != 0 {
				u = 1 - u
			}
			t = first + float32(u)*span
		}
		i := sort.Search(len(list), func(i int) bool { return list[i].at > t })
		if i == 0 {
			return list[0].c
		}
		if i == len(list) {
			return list[i-1].c
		}
		a, b := list[i-1], list[i]
		k := (t - a.at) / (b.at - a.at)
		mix := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*k + 0.5) }
		return color.RGBA{mix(a.c.R, b.c.R), mix(a.c.G, b.c.G), mix(a.c.B, b.c.B), mix(a.c.A, b.c.A)}
	}
}

func (p *painter) linear(at func(float32) color.RGBA, ax, ay, bx, by, cx, cy int16) func(x, y float32) color.RGBA {
	x0, y0 := float32(ax), float32(ay)
	dx, dy := float32(bx)-x0, float32(by)-y0
	// The colours run square to the line to the third point.
	if ex, ey := float32(cx)-x0, float32(cy)-y0; ex != 0 || ey != 0 {
		k := (dx*ey - dy*ex) / (ex*ex + ey*ey)
		dx, dy = k*ey, -k*ex
	}
	l := dx*dx + dy*dy
	if l == 0 || at == nil {
		return nil
	}
	return func(x, y float32) color.RGBA { return at(((x-x0)*dx + (y-y0)*dy) / l) }
}

func (p *painter) radial(at func(float32) color.RGBA, ax, ay int16, ar uint16, bx, by int16, br uint16) func(x, y float32) color.RGBA {
	if at == nil {
		return nil
	}
	x0, y0, r0 := float64(ax), float64(ay), float64(ar)
	dx, dy, dr := float64(bx)-x0, float64(by)-y0, float64(br)-r0
	a := dx*dx + dy*dy - dr*dr
	return func(px, py float32) color.RGBA {
		// The largest t whose circle, with a radius, goes through the point.
		x, y := float64(px)-x0, float64(py)-y0
		b, c := x*dx+y*dy+r0*dr, x*x+y*y-r0*r0
		var ts [2]float64
		if math.Abs(a) < 1e-9 {
			if b == 0 {
				return color.RGBA{}
			}
			ts[0] = c / (2 * b)
			ts[1] = ts[0]
		} else {
			d := b*b - a*c
			if d < 0 {
				return color.RGBA{}
			}
			d = math.Sqrt(d)
			ts = [2]float64{max((b+d)/a, (b-d)/a), min((b+d)/a, (b-d)/a)}
		}
		for _, t := range ts {
			if r0+t*dr >= 0 {
				return at(float32(t))
			}
		}
		return color.RGBA{}
	}
}

func (p *painter) sweep(at func(float32) color.RGBA, cx, cy int16, from, to tables.Fixed214) func(x, y float32) color.RGBA {
	a, b := (float64(part(from))+1)*math.Pi, (float64(part(to))+1)*math.Pi
	if at == nil || a == b {
		return nil
	}
	return func(x, y float32) color.RGBA {
		v := math.Atan2(float64(y)-float64(cy), float64(x)-float64(cx))
		if v < 0 {
			v += 2 * math.Pi
		}
		return at(float32((v - a) / (b - a)))
	}
}
