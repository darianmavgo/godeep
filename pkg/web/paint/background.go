package paint

import (
	"image"
	"image/color"
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// background paints the color of b's background and the pictures over it.
func (p painter) background(b *layout.Box, rad skia.Radii) {
	st := b.Style
	if st == nil || b == p.backed {
		return
	}
	n := len(st.BG)
	if st.HasBG {
		if clip := st.ColorClip(); clip == "text" {
			p.throughText(b, func(q painter) { q.roundedRect(b.X, b.Y, b.W, b.H, skia.Radii{}, st.Background) })
		} else {
			edge := edges(b, clip)
			p.roundedRect(b.X+edge[3], b.Y+edge[0], b.W-edge[1]-edge[3], b.H-edge[0]-edge[2], inset(rad, edge), p.applyOpacity(st.Background))
		}
	}
	if b.W <= 0 || b.H <= 0 {
		return
	}
	for i := n - 1; i >= 0; i-- {
		l := &st.BG[i]
		if !l.Shows() {
			continue
		}
		if l.Clip == "text" {
			p.throughText(b, func(q painter) { q.picture(b, l, "border-box", l.Origin, skia.Radii{}) })
			continue
		}
		p.picture(b, l, l.Clip, l.Origin, rad)
	}
}

// edges is how far the box called name is in b on each side.
func edges(b *layout.Box, name string) (e [4]float64) {
	switch name {
	case "padding-box":
		return b.Line()
	case "content-box":
		for i := range e {
			e[i] = b.BorderW[i] + b.Pad[i]
		}
	}
	return e
}

func inset(rad skia.Radii, edge [4]float64) skia.Radii {
	return rad.Inner(edge)
}

// throughText paints what draw does only where the letters of b are.
func (p painter) throughText(b *layout.Box, draw func(q painter)) {
	in := image.Rect(int(math.Floor(b.X*p.s)), int(math.Floor((b.Y+p.offY)*p.s)), int(math.Ceil((b.X+b.W)*p.s)), int(math.Ceil((b.Y+p.offY+b.H)*p.s)))
	in = in.Intersect(p.dst.Bounds())
	if in.Empty() {
		return
	}
	s := p.lifted(in, draw)
	page := image.NewNRGBA(in)
	for i := range page.Pix {
		page.Pix[i] = 255
	}
	q := p
	q.dst, q.opacity = page, 1
	q.minX, q.maxX = float64(in.Min.X)/p.s, float64(in.Max.X)/p.s
	q.minY, q.maxY = float64(in.Min.Y)/p.s, float64(in.Max.Y)/p.s
	q.letters(b)
	for i := 0; i+3 < len(page.Pix); i += 4 {
		page.Pix[i+3] = uint8(255 - (int(page.Pix[i])+int(page.Pix[i+1])+int(page.Pix[i+2])+1)/3)
	}
	s.Mask(page)
	s.Draw(p.dst, 1, p.opacity)
}

// letters paints the text in b black.
func (p painter) letters(b *layout.Box) {
	line := func(ln *layout.Line, x0, x1 float64) {
		if ln.Y+p.offY > p.maxY || ln.Y+p.offY+ln.H < p.minY {
			return
		}
		for i := range ln.Runs {
			r := &ln.Runs[i]
			switch {
			case r.Box != nil:
				p.letters(r.Box)
			case r.Text != "" && !r.Hidden() && r.X+r.W/2 >= x0 && r.X+r.W/2 <= x1:
				skia.DrawText(p.dst, r.Face.Scaled(p.s), r.Text, r.X*p.s, math.Round((ln.Baseline-r.Rise+p.offY)*p.s), color.NRGBA{A: 255})
			}
		}
	}
	if b.On != nil {
		line(b.On, b.X, b.X+b.W)
	}
	for i := range b.Lines {
		line(&b.Lines[i], math.Inf(-1), math.Inf(1))
	}
	for _, c := range b.Children {
		p.letters(c)
	}
}

// picture paints the layer l of a background or mask of b in the box called
// clip, placed in the one called origin.
func (p painter) picture(b *layout.Box, l *css.BGLayer, clip, origin string, rad skia.Radii) {
	in := edges(b, clip)
	if clip == "" && (origin == "" || origin == "padding-box") && l.Grad != nil && !l.Sized() && covered(b) {
		// What is under the border isn't seen.
		if once := *l; rad.Max() > 0 {
			origin = "border-box"
		} else {
			once.Once, once.OnceX = true, true
			l = &once
		}
	}
	p.pictureIn(b, l, in, origin, rad)
}

// pictureIn is picture for what is inside of in, the edges of b.
func (p painter) pictureIn(b *layout.Box, l *css.BGLayer, in [4]float64, origin string, rad skia.Radii) {
	if origin == "" {
		origin = "padding-box"
	}
	place := l.BGPlace
	if l.Grad != nil {
		p.tiled(b, place, p.room(b, l, origin), in, rad, 0, 0, false, func(dst *image.NRGBA, r image.Rectangle, opacity float64) {
			p.gradient(dst, l.Grad, b.Style, r, opacity)
		})
		return
	}
	if l.Img == nil {
		return
	}
	size := l.Img.Bounds().Size()
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	density := l.Density
	if density <= 0 {
		density = 1
	}
	shape := false // the picture has a shape and no size
	if s, ok := l.Img.(interface{ Sized() bool }); ok {
		shape = !s.Sized()
	}
	img := l.Img
	if b.Style.Darkened {
		in := p.room(b, l, origin)
		w, h := in.w, in.h
		if tw, th := bgSize(place, b.Style.FontSize, float64(size.X)/density, float64(size.Y)/density, w, h, shape); place.Once && place.OnceX {
			w, h = min(w, tw), min(h, th)
		}
		if dim := darkens(b.Style, nil, img, w, h); dim != nil {
			if s, ok := img.(*skia.SVG); ok {
				img = s.NRGBA
			}
			img = dim(img)
		}
	}
	p.tiled(b, place, p.room(b, l, origin), in, rad, float64(size.X)/density, float64(size.Y)/density, shape, func(dst *image.NRGBA, r image.Rectangle, _ float64) {
		skia.DrawImageStyled(dst, r, img, skia.Radii{}, false)
	})
}

// covered reports whether the border hides what is under it.
func covered(b *layout.Box) bool {
	for i, w := range b.Line() {
		if w > 0 && (b.Style.BorderColors[i].A < 255 || b.Style.BorderStyles[i] != css.LineNone && b.Style.BorderStyles[i] != css.LineSolid) {
			return false
		}
	}
	return true
}

// gradient paints g in r.
func (p painter) gradient(dst *image.NRGBA, g *css.Gradient, st *css.Style, r image.Rectangle, opacity float64) {
	x, y, w, h := float64(r.Min.X), float64(r.Min.Y), float64(r.Dx()), float64(r.Dy())
	font := st.FontSize * p.s
	scaled := func(long float64) []skia.Stop { // lengths are in the page's pixels
		cs := g.Colors(long/p.s, st.FontSize, st.Color)
		out := make([]skia.Stop, len(cs))
		for i, c := range cs {
			out[i] = skia.Stop{At: c.At, Color: c.Color}
			if st.Darkened {
				out[i].Color = css.Darken(c.Color, css.RoleBack, color.NRGBA{})
			}
		}
		return out
	}
	var to skia.Gradient
	switch g.Kind {
	case css.LinearGradient:
		to = skia.LinearGradient(x, y, w, h, g.Direction(w, h), nil)
		to.Stops = scaled(math.Hypot(to.X1-to.X0, to.Y1-to.Y0))
	default:
		cx := bgOffset(g.Center.X, g.Center.Right, font/p.s, w/p.s) * p.s
		cy := bgOffset(g.Center.Y, g.Center.Bottom, font/p.s, h/p.s) * p.s
		to = skia.Gradient{X0: x + cx, Y0: y + cy}
		if g.Kind == css.ConicGradient {
			to.Round, to.Angle, to.Stops = true, g.AngleDeg, scaled(0)
			break
		}
		to.Radial = true
		to.RX, to.RY = g.Radii(cx/p.s, cy/p.s, w/p.s, h/p.s, font/p.s)
		to.RX, to.RY = to.RX*p.s, to.RY*p.s
		to.Stops = scaled(to.RX)
	}
	to.Repeat = g.Repeat
	skia.FillGradient(dst, x, y, w, h, skia.Radii{}, to, opacity)
}

// mask draws how much of b its masks let through, for the pixels of area.
func (p painter) mask(b *layout.Box, area image.Rectangle) *image.NRGBA {
	p.opacity = 1
	st := b.Style
	var all *image.NRGBA
	for i := len(st.Masks) - 1; i >= 0; i-- {
		l := &st.Masks[i]
		if l.Grad == nil && l.URL == "" && st.MaskOp == "" {
			continue
		}
		q := p
		q.dst = image.NewNRGBA(area)
		if b.W > 0 && b.H > 0 { // a picture shows nothing until it is there
			origin := l.Origin
			if origin == "" {
				origin = "border-box"
			}
			q.picture(b, l, or(l.Clip, "border-box"), origin, skia.Radii{})
		}
		if all == nil {
			all = q.dst
			continue
		}
		for k := 3; k < len(all.Pix); k += 4 {
			s, d := uint32(q.dst.Pix[k]), uint32(all.Pix[k])
			switch st.MaskOp {
			case "subtract", "source-out":
				s = s * (255 - d) / 255
			case "intersect", "source-in":
				s = s * d / 255
			case "exclude", "xor":
				s = (s*(255-d) + d*(255-s)) / 255
			default:
				s += d * (255 - s) / 255
			}
			all.Pix[k] = uint8(s)
		}
	}
	return all
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

// bgSize is the size of a background picture that is w by h by itself (0 for
// a gradient), for a box that is bw by bh in its borders.
func bgSize(bg css.BGPlace, font, w, h, bw, bh float64, shape bool) (float64, float64) {
	if w <= 0 || h <= 0 {
		w, h, shape = bw, bh, false
		if bg.Fit == "" {
			if v, ok := bgLength(bg.W, font, bw); ok {
				w = v
			}
			if v, ok := bgLength(bg.H, font, bh); ok {
				h = v
			}
		}
		return w, h
	}
	fit := bg.Fit
	if !bg.Sized() && shape {
		fit = "contain"
	}
	switch fit {
	case "cover":
		k := max(bw/w, bh/h)
		return w * k, h * k
	case "contain":
		k := min(bw/w, bh/h)
		return w * k, h * k
	}
	vw, okW := bgLength(bg.W, font, bw)
	vh, okH := bgLength(bg.H, font, bh)
	switch {
	case okW && okH:
		return vw, vh
	case okW:
		return vw, h * vw / w
	case okH:
		return w * vh / h, vh
	}
	return w, h
}

func bgLength(l css.Length, font, of float64) (float64, bool) {
	if l.Unit == css.UnitAuto {
		return 0, false
	}
	v, ok := css.Resolve(l, font, of)
	return max(0, v), ok
}

// bgOffset is where a picture begins along one side of a box that has room
// more than it.
func bgOffset(l css.Length, end bool, font, room float64) float64 {
	v := 0.0
	switch l.Unit {
	case css.UnitAuto:
	case css.UnitPercent: // there may be less than no room
		v = room * l.Value / 100
	default:
		v, _ = css.Resolve(l, font, room)
	}
	if end {
		return room - v
	}
	return v
}

// area is a part of the page.
type area struct{ x, y, w, h float64 }

// room is where the layer l of b is placed: in the box called origin, or in the
// window if it is fixed to that. In a turned box nothing is.
func (p painter) room(b *layout.Box, l *css.BGLayer, origin string) area {
	if l.Fixed && p.base == nil && !p.view.Still {
		return area{p.view.Left, p.view.Top, p.wide, p.view.H}
	}
	e := edges(b, origin)
	return area{b.X + e[3], b.Y + p.offY + e[0], b.W - e[1] - e[3], b.H - e[0] - e[2]}
}

// tiled puts a picture in b, w by h by itself, as bg sizes, places and repeats
// it in room, and shows what is inside clip. draw draws it
// into r, and is told how solid.
func (p painter) tiled(b *layout.Box, bg css.BGPlace, room area, clip [4]float64, rad skia.Radii, w, h float64, shape bool, draw func(dst *image.NRGBA, r image.Rectangle, opacity float64)) {
	grad := w <= 0
	font := b.Style.FontSize
	x, y, inW, inH := room.x, room.y, room.w, room.h
	w, h = bgSize(bg, font, w, h, inW, inH, shape)
	x += bgOffset(bg.X, bg.Right, font, inW-w)
	y += bgOffset(bg.Y, bg.Bottom, font, inH-h)

	px := func(v float64) int { return int(math.Round(v * p.s)) }
	box := image.Rect(px(b.X+clip[3]), px(b.Y+p.offY+clip[0]), px(b.X+b.W-clip[1]), px(b.Y+p.offY+b.H-clip[2]))
	vis := box.Intersect(p.dst.Bounds())
	tile := image.Rect(px(x), px(y), px(x+w), px(y+h))
	if w > 0 && h > 0 { // the thinnest line shows
		tile.Max.X, tile.Max.Y = max(tile.Max.X, tile.Min.X+1), max(tile.Max.Y, tile.Min.Y+1)
	}
	if vis.Empty() || tile.Empty() {
		return
	}
	dst := p.dst.SubImage(vis).(*image.NRGBA)
	if restore := skia.ClipCorners(dst, box, inset(rad, clip).Scale(p.s)); restore != nil {
		defer restore()
	}
	alongX, alongY := !bg.OnceX && (tile.Min.X > vis.Min.X || tile.Max.X < vis.Max.X), !bg.Once && (tile.Min.Y > vis.Min.Y || tile.Max.Y < vis.Max.Y)
	if (grad || p.opacity >= 1) && !alongX && !alongY {
		draw(dst, tile, p.opacity)
		return
	}
	// The part of each tile that can be seen is no bigger than the box, but
	// for one that isn't repeated along a side.
	if tile.Dx()*tile.Dy() > 4*max(vis.Dx()*vis.Dy(), 1<<20) {
		draw(dst, tile, p.opacity)
		return
	}
	one := image.NewNRGBA(image.Rect(0, 0, tile.Dx(), tile.Dy()))
	draw(one, one.Rect, 1)
	area := tile
	if alongX {
		area.Min.X, area.Max.X = vis.Min.X, vis.Max.X
	}
	if alongY {
		area.Min.Y, area.Max.Y = vis.Min.Y, vis.Max.Y
	}
	skia.Tile(dst, area, one, tile.Min, p.opacity)
}
