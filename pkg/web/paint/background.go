package paint

import (
	"image"
	"math"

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
	p.tiled(b, rad, w, h, shape, func(dst *image.NRGBA, r image.Rectangle) {
		skia.DrawImageStyled(dst, r, b.BGImage, skia.Radii{}, false)
	})
}

// gradient paints a gradient of b's background with fill.
func (p painter) gradient(b *layout.Box, rad skia.Radii, fill func(dst *image.NRGBA, x, y, w, h float64, rad skia.Radii)) {
	if !b.Style.BG.Sized() {
		x, y := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
		fill(p.dst, x, y, math.Round((b.X+b.W)*p.s)-x, math.Round((b.Y+p.offY+b.H)*p.s)-y, rad.Scale(p.s))
		return
	}
	p.tiled(b, rad, 0, 0, false, func(dst *image.NRGBA, r image.Rectangle) {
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

// tiled puts a picture in b's background, w by h by itself, as b's style
// sizes, places and repeats it. draw draws it into r.
func (p painter) tiled(b *layout.Box, rad skia.Radii, w, h float64, shape bool, draw func(dst *image.NRGBA, r image.Rectangle)) {
	bg, font := b.Style.BG, b.Style.FontSize
	x, y := b.X+b.BorderW[3], b.Y+p.offY+b.BorderW[0]
	inW, inH := b.W-b.BorderW[1]-b.BorderW[3], b.H-b.BorderW[0]-b.BorderW[2]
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
