package paint

import (
	"image"
	"image/color"
	"math"
	"slices"

	"godeep/pkg/web/css"
	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// background paints b's background picture.
func (p painter) background(b *layout.Box, rad skia.Radii) {
	size := b.BGImage.Bounds().Size()
	w, h := float64(size.X), float64(size.Y)
	if w <= 0 || h <= 0 {
		return
	}
	shape := false // the picture has a shape and no size
	if s, ok := b.BGImage.(interface{ Sized() bool }); ok {
		shape = !s.Sized()
	}
	p.tiled(b, b.Style.BG, b.BorderW, rad, w, h, shape, func(dst *image.NRGBA, r image.Rectangle) {
		skia.DrawImageStyled(dst, r, b.BGImage, skia.Radii{}, false)
	})
}

// mask draws how much of b its mask lets through, for the pixels of area.
func (p painter) mask(b *layout.Box, area image.Rectangle) *image.NRGBA {
	p.dst, p.opacity = image.NewNRGBA(area), 1
	st := b.Style
	draw := func(w, h float64, shape bool, f func(dst *image.NRGBA, r image.Rectangle)) {
		p.tiled(b, st.Mask, [4]float64{}, skia.Radii{}, w, h, shape, f)
	}
	switch img := b.MaskImage; {
	case b.W <= 0 || b.H <= 0:
	case st.MaskImage != "":
		if img == nil || img.Bounds().Empty() {
			break // nothing shows until it is there
		}
		shape := false
		if s, ok := img.(interface{ Sized() bool }); ok {
			shape = !s.Sized()
		}
		size := img.Bounds().Size()
		draw(float64(size.X), float64(size.Y), shape, func(dst *image.NRGBA, r image.Rectangle) {
			skia.DrawImageStyled(dst, r, img, skia.Radii{}, false)
		})
	default:
		// A gradient is painted as light as it is solid.
		light := func(c color.NRGBA) color.NRGBA { return color.NRGBA{c.A, c.A, c.A, 255} }
		draw(0, 0, false, func(dst *image.NRGBA, r image.Rectangle) {
			x, y, w, h := float64(r.Min.X), float64(r.Min.Y), float64(r.Dx()), float64(r.Dy())
			if g := st.MaskLinear; g != nil {
				of := *g
				of.Stops = slices.Clone(g.Stops)
				for i := range of.Stops {
					of.Stops[i].Color = light(of.Stops[i].Color)
				}
				linear(dst, &of, x, y, w, h, skia.Radii{}, 1)
			} else if g := st.MaskRadial; g != nil {
				skia.FillRadialGradientRounded(dst, x, y, w, h, skia.Radii{}, g.CX, g.CY, g.RX, g.RY, light(g.StartColor), light(g.EndColor), g.EndStop)
			}
		})
		for i := 0; i+3 < len(p.dst.Pix); i += 4 {
			if p.dst.Pix[i+3] != 0 {
				p.dst.Pix[i+3] = p.dst.Pix[i]
			}
		}
	}
	return p.dst
}

func linear(dst *image.NRGBA, g *css.LinearGradient, x, y, w, h float64, rad skia.Radii, opacity float64) {
	cols := make([]color.NRGBA, len(g.Stops))
	stops := make([]float64, len(g.Stops))
	for i, st := range g.Stops {
		cols[i], stops[i] = painter{opacity: opacity}.applyOpacity(st.Color), st.Pos
	}
	skia.FillLinearGradient(dst, x, y, w, h, rad, g.AngleDeg, cols, stops)
}

// gradient paints a gradient of b's background with fill.
func (p painter) gradient(b *layout.Box, rad skia.Radii, fill func(dst *image.NRGBA, x, y, w, h float64, rad skia.Radii)) {
	if !b.Style.BG.Sized() {
		x, y := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
		fill(p.dst, x, y, math.Round((b.X+b.W)*p.s)-x, math.Round((b.Y+p.offY+b.H)*p.s)-y, rad.Scale(p.s))
		return
	}
	p.tiled(b, b.Style.BG, b.BorderW, rad, 0, 0, false, func(dst *image.NRGBA, r image.Rectangle) {
		fill(dst, float64(r.Min.X), float64(r.Min.Y), float64(r.Dx()), float64(r.Dy()), skia.Radii{})
	})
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

// tiled puts a picture in b, w by h by itself, as bg sizes, places and repeats
// it in what is inside the edges. draw draws it into r.
func (p painter) tiled(b *layout.Box, bg css.BGPlace, edge [4]float64, rad skia.Radii, w, h float64, shape bool, draw func(dst *image.NRGBA, r image.Rectangle)) {
	font := b.Style.FontSize
	x, y := b.X+edge[3], b.Y+p.offY+edge[0]
	inW, inH := b.W-edge[1]-edge[3], b.H-edge[0]-edge[2]
	w, h = bgSize(bg, font, w, h, inW, inH, shape)
	x += bgOffset(bg.X, bg.Right, font, inW-w)
	y += bgOffset(bg.Y, bg.Bottom, font, inH-h)

	px := func(v float64) int { return int(math.Round(v * p.s)) }
	box := image.Rect(px(b.X), px(b.Y+p.offY), px(b.X+b.W), px(b.Y+p.offY+b.H))
	vis := box.Intersect(p.dst.Bounds())
	tile := image.Rect(px(x), px(y), px(x+w), px(y+h))
	if w > 0 && h > 0 { // the thinnest line shows
		tile.Max.X, tile.Max.Y = max(tile.Max.X, tile.Min.X+1), max(tile.Max.Y, tile.Min.Y+1)
	}
	if vis.Empty() || tile.Empty() {
		return
	}
	dst := p.dst.SubImage(vis).(*image.NRGBA)
	if restore := skia.ClipCorners(dst, box, rad.Scale(p.s)); restore != nil {
		defer restore()
	}
	alongX, alongY := !bg.OnceX && (tile.Min.X > vis.Min.X || tile.Max.X < vis.Max.X), !bg.Once && (tile.Min.Y > vis.Min.Y || tile.Max.Y < vis.Max.Y)
	if p.opacity >= 1 && !alongX && !alongY {
		draw(dst, tile)
		return
	}
	// The part of each tile that can be seen is no bigger than the box, but
	// for one that isn't repeated along a side.
	if tile.Dx()*tile.Dy() > 4*max(vis.Dx()*vis.Dy(), 1<<20) {
		draw(dst, tile)
		return
	}
	one := image.NewNRGBA(image.Rect(0, 0, tile.Dx(), tile.Dy()))
	draw(one, one.Rect)
	area := tile
	if alongX {
		area.Min.X, area.Max.X = vis.Min.X, vis.Max.X
	}
	if alongY {
		area.Min.Y, area.Max.Y = vis.Min.Y, vis.Max.Y
	}
	skia.Tile(dst, area, one, tile.Min, p.opacity)
}
