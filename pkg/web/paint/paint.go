// Package paint turns a layout tree into an NRGBA image. It is the
// Blink paint stage; pixel writes go through the skia package.
package paint

import (
	"image"
	"image/color"
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/raster"
)

// Paint rasterizes root. The image is at least minWidth CSS pixels wide
// and tall enough for the border box, including overflow.
func Paint(root *layout.Box, minWidth float64) *image.NRGBA {
	w, h := root.Extent()
	w, h = math.Max(w, math.Max(minWidth, 1)), math.Max(h, 1)
	dst := image.NewNRGBA(image.Rect(0, 0, int(math.Ceil(w)), int(math.Ceil(h))))
	PaintInto(dst, root)
	return dst
}

// PaintInto paints the part of the page that dst's bounds cover, in document
// coordinates: a viewport scrolled to y has bounds starting at (0, y).
// Pixels outside the page get the page background.
func PaintInto(dst *image.NRGBA, root *layout.Box) { PaintScaled(dst, root, 1) }

// PaintScaled paints at scale device pixels per CSS pixel. dst's bounds are
// in device pixels: a viewport scrolled to CSS y starts at (0, y*scale).
func PaintScaled(dst *image.NRGBA, root *layout.Box, scale float64) {
	if scale <= 0 {
		scale = 1
	}
	paintIn(dst, root, scale, dst.Bounds())
}

// PaintStill is PaintScaled without what stays in place when the window
// scrolls: the boxes fixed to it, and the shift of the sticky ones.
func PaintStill(dst *image.NRGBA, root *layout.Box, scale float64) {
	const away = -1 << 28
	r := dst.Bounds()
	paintIn(dst, root, scale, image.Rect(r.Min.X, away, r.Max.X, away+r.Dy()))
}

// paintIn paints the part of the window that dst is. The window shows view.
func paintIn(dst *image.NRGBA, root *layout.Box, scale float64, view image.Rectangle) {
	b := dst.Bounds()
	if b.Empty() {
		return
	}
	skia.Fill(dst, b, pageBackground(root))
	p := painter{
		dst:     dst,
		s:       scale,
		minY:    float64(b.Min.Y) / scale,
		maxY:    float64(b.Max.Y) / scale,
		minX:    float64(b.Min.X) / scale,
		maxX:    float64(b.Max.X) / scale,
		view:    layout.View{Top: float64(view.Min.Y) / scale, H: float64(view.Dy()) / scale},
		opacity: 1,
	}
	if root == nil {
		return
	}
	p.page = &p
	p.offY = root.Shift(0, math.Inf(1), p.view)
	p.box(root)
}

type painter struct {
	dst        *image.NRGBA
	s          float64
	minY, maxY float64
	minX, maxX float64
	view       layout.View
	offY       float64
	opacity    float64
	page       *painter // the one that paints all of dst, or of the turned box at base
	base       *layout.Place
}

// into is p for what is in b: clipped, if b clips it. The painter is false if
// nothing of that can be seen. undo, if there is one, puts back what was
// painted outside round corners.
func (p painter) into(b *layout.Box) (in painter, undo func(), ok bool) {
	if b.W <= 1.5 || b.H <= 1.5 { // what is only for screen readers
		return p, nil, false
	}
	box := snapped((b.X+b.BorderW[3])*p.s, (b.Y+p.offY+b.BorderW[0])*p.s, (b.X+b.W-b.BorderW[1])*p.s, (b.Y+p.offY+b.H-b.BorderW[2])*p.s)
	clip := box.Intersect(p.dst.Bounds())
	if clip.Empty() {
		return p, nil, false
	}
	p.dst = p.dst.SubImage(clip).(*image.NRGBA)
	p.minY, p.maxY = float64(clip.Min.Y)/p.s, float64(clip.Max.Y)/p.s
	p.minX, p.maxX = float64(clip.Min.X)/p.s, float64(clip.Max.X)/p.s
	if rad := boxRadius(b); rad.Max() > 0.5 {
		undo = skia.ClipCorners(p.dst, box, rad.Grow(-b.BorderW[0]).Scale(p.s))
	}
	return p, undo, true
}

// place is p, which paints in the place here, for what is in to.
func (p painter) place(to, here *layout.Place) (in painter, undo []func(), ok bool) {
	if to == here {
		return p, nil, true
	}
	if to == p.base {
		q := *p.page
		q.page, q.opacity = p.page, p.opacity
		return q, nil, true
	}
	in, undo, ok = p.place(to.Up, here)
	if !ok {
		return in, undo, false
	}
	in.offY = to.Box.Shift(in.offY, to.Bottom+in.offY, p.view)
	if to.Box.Clips() {
		var u func()
		if in, u, ok = in.into(to.Box); u != nil {
			undo = append(undo, u)
		}
	}
	return in, undo, ok
}

// layers paints layers of b. p is for what is in b, all of which may be hidden.
func (p painter) layers(b *layout.Box, ls []layout.Layer, hidden bool) {
	for i := range ls {
		l := &ls[i]
		if hidden && l.In == b.Inside {
			continue
		}
		in, undo, ok := p.place(l.In, b.Inside)
		if ok {
			in.offY = l.Box.Shift(in.offY, l.Bottom+in.offY, p.view)
			in.box(l.Box)
		}
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
}

func (p painter) applyOpacity(c color.NRGBA) color.NRGBA {
	if p.opacity >= 1 {
		return c
	}
	if p.opacity <= 0 {
		c.A = 0
		return c
	}
	c.A = uint8(math.Round(float64(c.A) * p.opacity))
	return c
}

func (p painter) rect(x, y, w, h float64, c color.NRGBA) {
	y += p.offY
	x0, y0 := math.Round(x*p.s), math.Round(y*p.s)
	skia.FillRect(p.dst, x0, y0, math.Round((x+w)*p.s)-x0, math.Round((y+h)*p.s)-y0, c)
}

func (p painter) roundedRect(x, y, w, h float64, rad skia.Radii, c color.NRGBA) {
	if rad.Max() <= 0.5 {
		p.rect(x, y, w, h, c)
		return
	}
	y += p.offY
	x0, y0 := math.Round(x*p.s), math.Round(y*p.s)
	skia.FillRoundedRect(p.dst, x0, y0, math.Round((x+w)*p.s)-x0, math.Round((y+h)*p.s)-y0, rad.Scale(p.s), c)
}

// snapped is the pixels nearest to a rectangle, one wide and high at least.
func snapped(x0, y0, x1, y1 float64) image.Rectangle {
	r := image.Rectangle{Min: image.Pt(int(math.Round(x0)), int(math.Round(y0))), Max: image.Pt(int(math.Round(x1)), int(math.Round(y1)))}
	if x1 > x0 {
		r.Max.X = max(r.Max.X, r.Min.X+1)
	}
	if y1 > y0 {
		r.Max.Y = max(r.Max.Y, r.Min.Y+1)
	}
	return r
}

func (p painter) imageStyled(x0, y0, x1, y1 float64, img image.Image, rad skia.Radii, cover bool) {
	y0 += p.offY
	y1 += p.offY
	r := snapped(x0*p.s, y0*p.s, x1*p.s, y1*p.s)
	skia.DrawImageStyled(p.dst, r, img, rad.Scale(p.s), cover)
}

func (p painter) maskedColor(x0, y0, x1, y1 float64, mask image.Image, col color.NRGBA) {
	y0 += p.offY
	y1 += p.offY
	r := snapped(x0*p.s, y0*p.s, x1*p.s, y1*p.s)
	skia.DrawMaskedColor(p.dst, r, mask, col)
}

func boxRadius(b *layout.Box) skia.Radii {
	if b == nil {
		return skia.Radii{}
	}
	return styleRadii(b.Style, b.W, b.H)
}

// styleRadii are the corner radii of a w by h box.
func styleRadii(st *css.Style, w, h float64) (r skia.Radii) {
	side := math.Min(w, h)
	if st == nil || side <= 0 {
		return r
	}
	corners := st.CornerRadius
	if !st.CornersDiffer {
		if st.BorderRadius.Value <= 0 {
			return r
		}
		corners = [4]css.Length{st.BorderRadius, st.BorderRadius, st.BorderRadius, st.BorderRadius}
	}
	for i, l := range corners {
		if l.Unit == css.UnitAuto || l.Value <= 0 {
			continue
		}
		if l.Unit == css.UnitPercent {
			r[i] = side * l.Value / 100
		} else if v, ok := css.Resolve(l, st.FontSize, side); ok {
			r[i] = v
		}
	}
	return r.Fit(w, h)
}

func pageBackground(root *layout.Box) color.NRGBA {
	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	if root != nil && root.Style != nil && root.Style.HasBG {
		return overWhite(root.Style.Background)
	}
	var body *layout.Box
	var walk func(*layout.Box)
	walk = func(b *layout.Box) {
		if b == nil {
			return
		}
		if b.Node != nil && b.Node.Tag == "body" {
			body = b
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	if body != nil && body.Style != nil && body.Style.HasBG {
		return overWhite(body.Style.Background)
	}
	if root != nil && root.Style != nil && root.Style.UsedDarkScheme {
		return color.NRGBA{R: 18, G: 18, B: 18, A: 255}
	}
	return white
}

// overWhite makes c opaque, as nothing but white is behind a page.
func overWhite(c color.NRGBA) color.NRGBA {
	mix := func(v uint8) uint8 { return uint8((int(v)*int(c.A) + 255*(255-int(c.A)) + 127) / 255) }
	return color.NRGBA{R: mix(c.R), G: mix(c.G), B: mix(c.B), A: 255}
}

// box paints b and what is in it, apart from the layers of boxes further out.
// p is where b is shown.
func (p painter) box(b *layout.Box) {
	if b == nil {
		return
	}
	if b.Style != nil && b.Style.Opacity < 1 && !b.Anon {
		p.opacity *= b.Style.Opacity
	}
	if p.opacity <= 0 {
		return
	}
	if b.Turn != nil {
		p.turned(b)
		return
	}
	p.plain(b)
}

// straight paints b as it is before it is turned.
func (p painter) straight(b *layout.Box) {
	if b.Caption != [2]float64{} { // the background and the border are those of the table without its captions
		grid := *b
		grid.Y += b.Caption[0]
		grid.H -= b.Caption[0] + b.Caption[1]
		grid.Caption, grid.Children, grid.Lines, grid.Rules, grid.Focused, grid.Layers, grid.Turn = [2]float64{}, nil, nil, nil, false, nil, nil
		p.straight(&grid)
		rest := *b
		rest.Caption, rest.Anon = [2]float64{}, true
		b = &rest
	}
	ownRad := boxRadius(b)
	isRoot := b.Node != nil && (b.Node.Tag == "html" || b.Node.Tag == "body")
	by := b.Y + p.offY
	out := outside(b)
	inView := (b.H <= 0 || by+b.H+out >= p.minY && by-out <= p.maxY) && (b.W <= 0 || b.X+b.W+out >= p.minX && b.X-out <= p.maxX)
	// Its lines may be wider, and letters taller than their line.
	tall := 0.0
	if b.Style != nil {
		tall = b.Style.FontSize
	}
	near := b.H <= 0 || by+b.H+tall >= p.minY && by-tall <= p.maxY

	// If what it clips can't be seen, only layers that are placed further out can.
	if !inView && len(b.Layers) == 0 && b.Style != nil && b.Style.Overflow == "hidden" && !isRoot {
		return
	}

	visible := b.Style == nil || (b.Style.Visibility != "hidden" && b.Style.Visibility != "collapse")
	// An anonymous box has its parent's style for its text,
	// and the parent has already painted the background, border and shadows.
	if inView && visible && !b.Anon {
		if b.Style != nil && b.Style.Backdrop != nil {
			p.backdrop(b, ownRad)
		}
		// Outer box-shadows paint behind background/borders in reverse CSS declaration order.
		if b.Style != nil && len(b.Style.BoxShadows) > 0 && b.W > 0 && b.H > 0 {
			x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
			w0 := math.Round((b.X+b.W)*p.s) - x0
			h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
			for i := len(b.Style.BoxShadows) - 1; i >= 0; i-- {
				sh := b.Style.BoxShadows[i]
				if sh.Inset {
					continue
				}
				skia.FillBoxShadow(p.dst, x0, y0, w0, h0, ownRad.Scale(p.s), sh.OffsetX*p.s, sh.OffsetY*p.s, sh.Blur*p.s, sh.Spread*p.s, p.applyOpacity(sh.Color), false)
			}
		}
		if b.Style != nil && b.Style.MaskImage != "" {
			if b.MaskImage != nil && b.Style.HasBG && b.W > 0 && b.H > 0 {
				p.maskedColor(b.X, b.Y, b.X+b.W, b.Y+b.H, b.MaskImage, p.applyOpacity(b.Style.Background))
			}
		} else if b.Style != nil && b.Style.HasBG {
			bg := p.applyOpacity(b.Style.Background)
			p.roundedRect(b.X, b.Y, b.W, b.H, ownRad, bg)
		}
		if b.Style != nil && b.Style.LinearGrad != nil && len(b.Style.LinearGrad.Stops) >= 2 && b.W > 0 && b.H > 0 {
			g := b.Style.LinearGrad
			cols := make([]color.NRGBA, len(g.Stops))
			stops := make([]float64, len(g.Stops))
			for i, st := range g.Stops {
				cols[i] = p.applyOpacity(st.Color)
				stops[i] = st.Pos
			}
			p.gradient(b, ownRad, func(dst *image.NRGBA, x, y, w, h float64, rad skia.Radii) {
				skia.FillLinearGradient(dst, x, y, w, h, rad, g.AngleDeg, cols, stops)
			})
		}
		if b.Style != nil && b.Style.RadialGrad != nil {
			g := b.Style.RadialGrad
			p.gradient(b, ownRad, func(dst *image.NRGBA, x, y, w, h float64, rad skia.Radii) {
				skia.FillRadialGradientRounded(dst, x, y, w, h, rad, g.CX, g.CY, g.RX, g.RY, p.applyOpacity(g.StartColor), p.applyOpacity(g.EndColor), g.EndStop)
			})
		}
		if b.BGImage != nil && b.W > 0 && b.H > 0 {
			p.background(b, ownRad)
		}
		// Inset box-shadows paint over background/images and under borders/content.
		if b.Style != nil && len(b.Style.BoxShadows) > 0 && b.W > 0 && b.H > 0 {
			x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
			w0 := math.Round((b.X+b.W)*p.s) - x0
			h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
			for i := len(b.Style.BoxShadows) - 1; i >= 0; i-- {
				sh := b.Style.BoxShadows[i]
				if !sh.Inset {
					continue
				}
				skia.FillBoxShadow(p.dst, x0, y0, w0, h0, ownRad.Scale(p.s), sh.OffsetX*p.s, sh.OffsetY*p.s, sh.Blur*p.s, sh.Spread*p.s, p.applyOpacity(sh.Color), true)
			}
		}
		p.border(b, ownRad)
		if b.Image != nil && b.ContentW > 0 && b.ContentH > 0 {
			x0 := math.Floor(b.X + b.BorderW[3] + b.Pad[3])
			y0 := math.Floor(b.Y + b.BorderW[0] + b.Pad[0])
			imgRad := ownRad.Grow(-b.BorderW[0])
			cover := b.Style != nil && b.Style.ObjectFit == "cover"
			p.imageStyled(x0, y0, x0+math.Round(b.ContentW), y0+math.Round(b.ContentH), b.Image, imgRad, cover)
		} else if b.Node != nil && b.Node.Tag == "video" && b.Node.HasAttr("controls") && b.ContentW > 0 && b.ContentH > 0 {
			x0 := math.Floor(b.X + b.BorderW[3] + b.Pad[3])
			y0 := math.Floor(b.Y + b.BorderW[0] + b.Pad[0])
			imgRad := ownRad.Grow(-b.BorderW[0])
			p.videoPoster(x0, y0, math.Round(b.ContentW), math.Round(b.ContentH), imgRad)
		}
	}

	childPainter := p
	clippedOut := false
	var unclip func() // puts back what the content painted outside round corners
	if !isRoot && b.Style != nil && b.Style.Overflow == "hidden" {
		var ok bool
		childPainter, unclip, ok = p.into(b)
		clippedOut = !ok
	}
	if b.Turn != nil {
		in := childPainter
		childPainter.page, childPainter.base = &in, b.Inside
		in.page, in.base = &in, b.Inside
	}

	over := 0
	for over < len(b.Layers) && b.Layers[over].Z < 0 {
		over++
	}
	childPainter.layers(b, b.Layers[:over], clippedOut)

	if near && visible && !clippedOut {
		for _, ln := range b.Lines {
			ly := ln.Y + childPainter.offY
			if ly+ln.H+max(tall, ln.H) < childPainter.minY || ly-max(tall, ln.H) > childPainter.maxY {
				continue
			}
			for i := range ln.Inlines {
				if in := &ln.Inlines[i]; in.Painted() {
					childPainter.box(in.Box())
				}
			}
			for _, r := range ln.Runs {
				if r.Box != nil {
					if !r.Box.Layer {
						childPainter.box(r.Box)
					}
					continue
				}
				if r.Img != nil {
					var imgRad skia.Radii
					cover := false
					if r.Style != nil {
						cover = r.Style.ObjectFit == "cover"
						imgRad = styleRadii(r.Style, r.ImgW, r.ImgH)
					}
					childPainter.imageStyled(math.Floor(r.X), math.Floor(r.Y), math.Ceil(r.X+r.ImgW), math.Ceil(r.Y+r.ImgH), r.Img, imgRad, cover)
					continue
				}
				if r.Img == nil && r.Node != nil && r.Node.Tag == "video" && r.Node.HasAttr("controls") && r.ImgW > 0 && r.ImgH > 0 {
					imgRad := styleRadii(r.Style, r.ImgW, r.ImgH)
					childPainter.videoPoster(math.Floor(r.X), math.Floor(r.Y), math.Ceil(r.ImgW), math.Ceil(r.ImgH), imgRad)
					continue
				}
				if len(r.Shadows) > 0 && r.Text != "" {
					for i := len(r.Shadows) - 1; i >= 0; i-- {
						sh, s := r.Shadows[i], childPainter.s
						skia.DrawTextShadow(childPainter.dst, r.Face.Scaled(s), r.Text, (r.X+sh.OffsetX)*s, math.Round((ln.Baseline-r.Rise+childPainter.offY+sh.OffsetY)*s), sh.Blur*s/2, childPainter.applyOpacity(sh.Color))
					}
				}
				if r.Text != "" && r.X <= childPainter.maxX+ln.H && r.X+r.W+ln.H >= childPainter.minX {
					skia.DrawText(childPainter.dst, r.Face.Scaled(childPainter.s), r.Text, r.X*childPainter.s, math.Round((ln.Baseline-r.Rise+childPainter.offY)*childPainter.s), childPainter.applyOpacity(r.Color))
				}
			}
		}
	}

	if !clippedOut {
		for _, c := range b.Children {
			if c != nil && !c.Layer {
				childPainter.box(c)
			}
		}
	}
	childPainter.layers(b, b.Layers[over:], clippedOut)
	if inView && visible {
		for _, r := range b.Rules {
			p.rule(b, r)
		}
	}
	if unclip != nil {
		unclip()
	}
	if inView && visible {
		p.control(b)
	}
	if inView && visible && b.Style != nil && !b.Anon {
		p.outline(b, ownRad)
	}
	if inView && b.Focused && (b.Style == nil || b.Style.Outline.Style == "") && (b.Node == nil || b.Node.State&dom.Focus == 0 || b.Node.State&dom.FocusVisible != 0) {
		ringCol := color.NRGBA{R: 76, G: 139, B: 245, A: 220}
		if ownRad.Max() > 0.5 {
			x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
			w0 := math.Round((b.X+b.W)*p.s) - x0
			h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
			skia.StrokeRoundedRect(p.dst, x0, y0, w0, h0, ownRad.Scale(p.s), 2*p.s, ringCol)
		} else {
			p.rect(b.X, b.Y, b.W, 2, ringCol)
			p.rect(b.X, b.Y+b.H-2, b.W, 2, ringCol)
			p.rect(b.X, b.Y, 2, b.H, ringCol)
			p.rect(b.X+b.W-2, b.Y, 2, b.H, ringCol)
		}
		if b.CaretH > 0 {
			caretCol := color.NRGBA{R: 242, G: 241, B: 237, A: 255}
			if b.Style != nil && b.Style.Color.A > 0 {
				caretCol = b.Style.Color
			}
			p.rect(b.CaretX, b.CaretY+1, 1.5, math.Max(4, b.CaretH-2), caretCol)
		}
	}
}

// rule paints a border that the cells of a table share, on whole pixels.
func (p painter) rule(b *layout.Box, r layout.Rule) {
	x0, y0 := math.Ceil((b.X+r.X)*p.s-0.5), math.Ceil((b.Y+p.offY+r.Y)*p.s-0.5)
	thick := max(1, math.Floor(r.Thick*p.s))
	w, h := thick, thick
	if r.W > r.Thick {
		w = math.Ceil((b.X+r.X+r.W)*p.s-0.5) - x0
	}
	if r.H > r.Thick {
		h = math.Ceil((b.Y+p.offY+r.Y+r.H)*p.s-0.5) - y0
	}
	skia.FillRect(p.dst, x0, y0, w, h, p.applyOpacity(r.Color))
}

func hasBorder(b *layout.Box) bool {
	return b.BorderW[0] > 0 || b.BorderW[1] > 0 || b.BorderW[2] > 0 || b.BorderW[3] > 0
}

func (p painter) border(b *layout.Box, rad skia.Radii) {
	if b.Style == nil || b.Merged || len(b.Rules) > 0 || !hasBorder(b) {
		return
	}
	bt, br, bb, bl := b.BorderW[0], b.BorderW[1], b.BorderW[2], b.BorderW[3]
	cols := b.Style.BorderColors
	// Fallback to legacy BorderColor if BorderColors was not populated (e.g. synthetic test Style).
	if cols[0].A == 0 && cols[1].A == 0 && cols[2].A == 0 && cols[3].A == 0 && b.Style.BorderColor.A > 0 {
		c := b.Style.BorderColor
		cols = [4]color.NRGBA{c, c, c, c}
	}
	if plainField(b, cols) {
		bt, br, bb, bl = 1, 1, 1, 1
	}
	if p.opacity < 1 {
		for i := range cols {
			cols[i] = p.applyOpacity(cols[i])
		}
	}
	if rad.Max() > 0.5 {
		x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
		w0 := math.Round((b.X+b.W)*p.s) - x0
		h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
		skia.StrokeBorder(p.dst, x0, y0, w0, h0, rad.Scale(p.s), [4]float64{bt * p.s, br * p.s, bb * p.s, bl * p.s}, cols)
		return
	}
	if bt > 0 && cols[0].A > 0 {
		p.rect(b.X, b.Y, b.W, bt, cols[0])
	}
	if bb > 0 && cols[2].A > 0 {
		p.rect(b.X, b.Y+b.H-bb, b.W, bb, cols[2])
	}
	if bl > 0 && cols[3].A > 0 {
		p.rect(b.X, b.Y+bt, bl, b.H-bt-bb, cols[3])
	}
	if br > 0 && cols[1].A > 0 {
		p.rect(b.X+b.W-br, b.Y+bt, br, b.H-bt-bb, cols[1])
	}
}

// videoPoster stands for a video with controls: without them the page draws
// its own, and an empty video is seen through. It paints a crisp dark poster box with a centered circular badge and
// white play triangle for <video> elements that have no live frame attached yet.
func (p painter) videoPoster(x, y, w, h float64, rad skia.Radii) {
	if w <= 0 || h <= 0 {
		return
	}
	minSide := math.Min(w, h)
	if rad.Max() <= 0 {
		rad = skia.Round(math.Min(8, minSide*0.12))
	}
	posterBG := p.applyOpacity(color.NRGBA{R: 18, G: 22, B: 30, A: 255})
	posterBorder := p.applyOpacity(color.NRGBA{R: 52, G: 60, B: 78, A: 255})
	p.roundedRect(x, y, w, h, rad, posterBG)
	if w >= 4 && h >= 4 {
		x0, y0 := math.Round(x*p.s), math.Round((y+p.offY)*p.s)
		w0 := math.Round((x+w)*p.s) - x0
		h0 := math.Round((y+p.offY+h)*p.s) - y0
		skia.StrokeRoundedRect(p.dst, x0, y0, w0, h0, rad.Scale(p.s), math.Max(1, p.s), posterBorder)
	}

	// Centered play badge circle + crisp white play triangle.
	badgeR := math.Min(32, math.Max(10, minSide*0.20))
	if badgeR*2 > minSide-4 {
		badgeR = math.Max(4, (minSide-4)*0.5)
	}
	cx := x + w*0.5
	cy := y + h*0.5
	badgeFill := p.applyOpacity(color.NRGBA{R: 32, G: 38, B: 54, A: 230})
	badgeRing := p.applyOpacity(color.NRGBA{R: 226, G: 232, B: 245, A: 210})
	p.roundedRect(cx-badgeR, cy-badgeR, badgeR*2, badgeR*2, skia.Round(badgeR), badgeFill)
	bx0, by0 := math.Round((cx-badgeR)*p.s), math.Round((cy-badgeR+p.offY)*p.s)
	bw0 := math.Round((cx+badgeR)*p.s) - bx0
	bh0 := math.Round((cy+badgeR+p.offY)*p.s) - by0
	skia.StrokeRoundedRect(p.dst, bx0, by0, bw0, bh0, skia.Round(badgeR*p.s), math.Max(1.2, 1.5*p.s), badgeRing)

	// Optical right-pointing play triangle inside the badge.
	triHalfH := badgeR * 0.44
	triW := badgeR * 0.68
	leftX := (cx - triW*0.40) * p.s
	rightX := (cx + triW*0.60) * p.s
	topY := (cy - triHalfH + p.offY) * p.s
	midY := (cy + p.offY) * p.s
	botY := (cy + triHalfH + p.offY) * p.s
	triCol := p.applyOpacity(color.NRGBA{R: 248, G: 250, B: 255, A: 255})
	fillTriangle(p.dst, leftX, topY, leftX, botY, rightX, midY, triCol)
}

func fillTriangle(dst *image.NRGBA, x0, y0, x1, y1, x2, y2 float64, c color.NRGBA) {
	if dst == nil || c.A == 0 {
		return
	}
	b := dst.Bounds()
	minX := max(b.Min.X, int(math.Floor(math.Min(x0, math.Min(x1, x2)))))
	maxX := min(b.Max.X-1, int(math.Ceil(math.Max(x0, math.Max(x1, x2)))))
	minY := max(b.Min.Y, int(math.Floor(math.Min(y0, math.Min(y1, y2)))))
	maxY := min(b.Max.Y-1, int(math.Ceil(math.Max(y0, math.Max(y1, y2)))))
	if minX > maxX || minY > maxY {
		return
	}
	edge := func(ax, ay, bx, by, px, py float64) float64 {
		return (px-ax)*(by-ay) - (py-ay)*(bx-ax)
	}
	area := edge(x0, y0, x1, y1, x2, y2)
	if math.Abs(area) < 1e-6 {
		return
	}
	sign := 1.0
	if area < 0 {
		sign = -1.0
	}
	for py := minY; py <= maxY; py++ {
		sy := float64(py) + 0.5
		for px := minX; px <= maxX; px++ {
			sx := float64(px) + 0.5
			w0 := edge(x1, y1, x2, y2, sx, sy) * sign
			w1 := edge(x2, y2, x0, y0, sx, sy) * sign
			w2 := edge(x0, y0, x1, y1, sx, sy) * sign
			if w0 >= 0 && w1 >= 0 && w2 >= 0 {
				blendPixel(dst, px, py, c)
			}
		}
	}
}

func blendPixel(dst *image.NRGBA, x, y int, c color.NRGBA) {
	off := dst.PixOffset(x, y)
	if c.A == 255 {
		dst.Pix[off] = c.R
		dst.Pix[off+1] = c.G
		dst.Pix[off+2] = c.B
		dst.Pix[off+3] = 255
		return
	}
	sa := uint32(c.A)
	inv := 255 - sa
	dst.Pix[off] = uint8((uint32(c.R)*sa + uint32(dst.Pix[off])*inv + 127) / 255)
	dst.Pix[off+1] = uint8((uint32(c.G)*sa + uint32(dst.Pix[off+1])*inv + 127) / 255)
	dst.Pix[off+2] = uint8((uint32(c.B)*sa + uint32(dst.Pix[off+2])*inv + 127) / 255)
	dst.Pix[off+3] = uint8(sa + (uint32(dst.Pix[off+3])*inv+127)/255)
}
