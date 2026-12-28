// Package paint turns a layout tree into an NRGBA image. It is the
// Blink paint stage; pixel writes go through the skia package.
package paint

import (
	"image"
	"image/color"
	"image/draw"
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

// away is the top of a window that shows nothing of the page.
const away = -1 << 28

// PaintStill is PaintScaled without what stays in place when the window
// scrolls: the boxes fixed to it, and the shift of the sticky ones.
func PaintStill(dst *image.NRGBA, root *layout.Box, scale float64) {
	r := dst.Bounds()
	paintIn(dst, root, scale, image.Rect(r.Min.X, away, r.Max.X, away+r.Dy()))
}

// PaintOnto is PaintScaled over what is in dst, which is opaque: the page has no
// background if it gives itself none.
func PaintOnto(dst *image.NRGBA, root *layout.Box, scale float64) {
	paintOver(dst, root, scale, dst.Bounds(), false)
}

// paintIn paints the part of the window that dst is. The window shows view.
func paintIn(dst *image.NRGBA, root *layout.Box, scale float64, view image.Rectangle) {
	paintOver(dst, root, scale, view, true)
}

// paintOver is paintIn over what is in dst, if fill isn't set.
func paintOver(dst *image.NRGBA, root *layout.Box, scale float64, view image.Rectangle, fill bool) {
	b := dst.Bounds()
	if b.Empty() {
		return
	}
	if fill {
		skia.Fill(dst, b, pageBackground(root))
	} else if of := backed(root); of != nil {
		skia.Fill(dst, b, of.Style.Background)
	}
	p := painter{
		dst:     dst,
		s:       scale,
		minY:    float64(b.Min.Y) / scale,
		maxY:    float64(b.Max.Y) / scale,
		minX:    float64(b.Min.X) / scale,
		maxX:    float64(b.Max.X) / scale,
		view:    layout.View{Top: float64(view.Min.Y) / scale, Left: float64(view.Min.X) / scale, H: float64(view.Dy()) / scale, Still: view.Min.Y == away, Scale: scale},
		wide:    float64(view.Dx()) / scale,
		opacity: 1,
	}
	if root == nil {
		return
	}
	p.page = &p
	p.offY = root.Shift(0, layout.Endless, p.view)
	if p.backed = backed(root); p.backed != nil {
		p.behindPage(root)
	}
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
	wide       float64  // the window
	page       *painter // the one that paints all of dst, or of the turned box at base
	base       *layout.Place
	backed     *layout.Box  // its background is that of the page
	mark       *layout.Mark // of the selected part of a line that it is for
	lits       []lit        // the highlights there, of litRun
	litRun     *layout.Run
	group      *passes                       // if it paints apart
	apart      bool                          // for a box whose mix-blend-mode is seen to
	dim        func(image.Image) image.Image // changes the colors of the picture that it paints, if not nil
}

// into is p for what is in b: clipped, if b clips it. The painter is false if
// nothing of that can be seen. undo, if there is one, puts back what was
// painted outside round corners.
func (p painter) into(b *layout.Box) (in painter, undo func(), ok bool) {
	if b.W <= 1.5 || b.H <= 1.5 || b.Style != nil && b.Style.Contains(css.SeenNever) { // what is only for screen readers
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
		undo = skia.ClipCorners(p.dst, box, rad.Inner(b.BorderW).Scale(p.s))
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
		q.page, q.opacity, q.group = p.page, p.opacity, p.group
		return q, nil, true
	}
	in, undo, ok = p.place(to.Up, here)
	if !ok {
		return in, undo, false
	}
	in.offY = to.Box.Shift(in.offY, to.Span.Off(in.offY), p.view)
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
			in.offY = l.Box.Shift(in.offY, l.Span.Off(in.offY), p.view)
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

// framed is a picture that paints itself: the page in an iframe.
type framed interface {
	PaintFrame(dst *image.NRGBA, r image.Rectangle, scale float64)
}

// object paints a picture in its box as object-fit and object-position say.
func (p painter) object(st *css.Style, n *dom.Node, x0, y0, x1, y1 float64, img image.Image, rad skia.Radii) {
	p.dim = darkens(st, n, img, x1-x0, y1-y0)
	if st == nil || st.ObjectFit == "" || st.ObjectFit == "fill" || st.ObjectFit == "cover" && st.ObjectPosition == "" {
		p.imageStyled(x0, y0, x1, y1, img, rad, st != nil && st.ObjectFit == "cover")
		return
	}
	size := img.Bounds().Size()
	iw, ih := float64(size.X), float64(size.Y)
	if n != nil && layout.Pictured(n) {
		iw, ih = skia.NaturalOf(img, float64(n.Density)).Size()
	}
	x, y, w, h := st.FitObject(x1-x0, y1-y0, iw, ih)
	r := snapped(x0*p.s, (y0+p.offY)*p.s, x1*p.s, (y1+p.offY)*p.s)
	part := r.Intersect(p.dst.Bounds())
	if part.Empty() {
		return
	}
	p.dst = p.dst.SubImage(part).(*image.NRGBA)
	if rad.Max() > 0.5 {
		defer skia.ClipCorners(p.dst, r, rad.Scale(p.s))()
	}
	p.imageStyled(x0+x, y0+y, x0+x+w, y0+y+h, img, skia.Radii{}, false)
}

func (p painter) imageStyled(x0, y0, x1, y1 float64, img image.Image, rad skia.Radii, cover bool) {
	y0 += p.offY
	y1 += p.offY
	r := snapped(x0*p.s, y0*p.s, x1*p.s, y1*p.s)
	if f, ok := img.(framed); ok {
		if part := r.Intersect(p.dst.Bounds()); !part.Empty() {
			dst := p.dst.SubImage(part).(*image.NRGBA)
			if rad.Max() > 0.5 {
				defer skia.ClipCorners(dst, r, rad.Scale(p.s))()
			}
			f.PaintFrame(dst, r, p.s)
		}
		return
	}
	if s, ok := img.(*skia.SVG); ok {
		if s.Spills {
			if all := s.Spilt(r.Size(), p.s); all != nil {
				from := image.Image(all)
				if p.dim != nil {
					from = p.dim(from)
				}
				draw.Draw(p.dst, all.Rect.Add(r.Min), from, all.Rect.Min, draw.Over)
				return
			}
		}
		img = s.Unboxed(r.Size(), p.s)
	}
	if p.dim != nil {
		img = p.dim(img)
	}
	skia.DrawImageStyled(p.dst, r, img, rad.Scale(p.s), cover)
}

func boxRadius(b *layout.Box) skia.Radii {
	if b == nil {
		return skia.Radii{}
	}
	if plainField(b) && isButton(b) {
		return skia.Round(3) // a button as the browser draws it
	}
	if ownField(b) && layout.FieldType(b.Node) == "color" {
		return skia.Round(3)
	}
	return styleRadii(b.Style, b.W, b.H)
}

// styleRadii are the corner radii of a w by h box.
func styleRadii(st *css.Style, w, h float64) (r skia.Radii) {
	side := math.Min(w, h)
	if st == nil || side <= 0 {
		return r
	}
	r.R = st.Corners(w, h)
	if st.CornerShape != [4]float64{} {
		r.Shape = &skia.Shape{K: st.CornerShape}
	}
	return r.Fit(w, h)
}

func pageBackground(root *layout.Box) color.NRGBA {
	canvas := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	if root != nil {
		canvas = root.Style.Canvas()
	}
	if b := backed(root); b != nil {
		return over(b.Style.Background, canvas)
	}
	return canvas
}

// backed is the box whose background is that of the page: root, or the body if
// root has none. It is nil if neither has one.
func backed(root *layout.Box) *layout.Box {
	has := func(b *layout.Box) bool {
		return b.Style != nil && (b.Style.HasBG && b.Style.Background.A > 0 || b.Style.Pictured())
	}
	if root == nil {
		return nil
	}
	if has(root) {
		return root
	}
	if root.Node == nil || root.Node.Tag != "html" {
		return nil
	}
	for _, c := range root.Children {
		if c != nil && c.Node != nil && c.Node.Tag == "body" && has(c) {
			return c
		}
	}
	return nil
}

// behindPage paints the pictures of the background of the page. They are placed
// in root and go on all over the page.
func (p painter) behindPage(root *layout.Box) {
	from := p.backed
	if from == nil {
		return
	}
	all := *root
	all.Style = from.Style
	const far = 1 << 20
	for i := len(from.Style.BG) - 1; i >= 0; i-- {
		if l := &from.Style.BG[i]; l.Shows() {
			p.pictureIn(&all, l, [4]float64{-far, -far, -far, -far}, l.Origin, skia.Radii{})
		}
	}
}

// pageBacked reports whether root says what its background is.
func pageBacked(root *layout.Box) bool {
	if root == nil || root.Style == nil {
		return false
	}
	b := backed(root)
	return root.Style.UsedDarkScheme || root.Style.Forced() || b != nil && b.Style.Background.A > 0
}

// over makes c opaque, on what is behind a page.
func over(c, under color.NRGBA) color.NRGBA {
	mix := func(v, u uint8) uint8 { return uint8((int(v)*int(c.A) + int(u)*(255-int(c.A)) + 127) / 255) }
	return color.NRGBA{R: mix(c.R, under.R), G: mix(c.G, under.G), B: mix(c.B, under.B), A: 255}
}

// box paints b and what is in it, apart from the layers of boxes further out.
// p is where b is shown.
func (p painter) box(b *layout.Box) {
	if b == nil {
		return
	}
	apart := p.apart
	if p.apart = false; !apart {
		if b.Style != nil && b.Style.Blend != "" && !b.Anon && !unseen(b) && p.opacity > 0 {
			p.blended(b)
			return
		}
		if area := p.mixes(b); !area.Empty() {
			p.isolated(b, area)
			return
		}
	}
	if b.Style != nil && b.Style.Opacity < 1 && !b.Anon {
		p.opacity *= b.Style.Opacity
	}
	if p.opacity <= 0 {
		return
	}
	if b.Turn != nil {
		if !b.Turn.Away {
			p.turned(b)
		}
		return
	}
	p.plain(b)
}

// straight paints b as it is before it is turned.
func (p painter) straight(b *layout.Box) {
	cuts := b.Style != nil && b.Style.Overflow == "hidden" && b.Clips()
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
	if p.s != 1 && ownRad.Max() == 0 && ownField(b) {
		ownRad = skia.Round(2 + 0.5*max(1, math.Floor(p.s))/p.s)
	}
	by := b.Y + p.offY
	out := outside(b)
	inView := (b.H <= 0 || by+b.H+out >= p.minY && by-out <= p.maxY) && (b.W <= 0 || b.X+b.W+out >= p.minX && b.X-out <= p.maxX)
	// Letters may be taller than their line, and lines may lie outside of b.
	tall := 0.0
	if b.Style != nil {
		tall = b.Style.FontSize
	}

	// If what it clips can't be seen, only layers that are placed further out can.
	if !inView && len(b.Layers) == 0 && cuts {
		return
	}

	visible := !b.Bare && (b.Style == nil || b.Style.Visibility != "hidden" && b.Style.Visibility != "collapse")
	// An anonymous box has its parent's style for its text,
	// and the parent has already painted the background, border and shadows.
	if inView && visible && !b.Anon {
		if ownField(b) {
			if ownRad.Max() == 0 {
				defer p.corners(b)()
			}
			b = nativeField(b)
		}
		if b.Style != nil && b.Style.Appearance != "none" && b.Node != nil && b.Node.Tag == "input" && layout.FieldType(b.Node) == "range" {
			st, cp := *b.Style, *b // the browser draws it, without the background and the border it has
			st.Background, st.HasBG, st.BG, st.BorderColors, st.BorderColor, st.Frame = color.NRGBA{}, false, nil, [4]color.NRGBA{}, color.NRGBA{}, nil
			cp.Style, b = &st, &cp
		}
		if b.Style != nil && b.Style.Backdrop != nil {
			p.backdrop(b, ownRad)
		}
		// Outer box-shadows paint behind background/borders in reverse CSS declaration order.
		if b.Style != nil && len(b.Style.BoxShadows) > 0 && b.W > 0 && b.H > 0 {
			x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
			w0 := math.Round((b.X+b.W)*p.s) - x0
			h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
			clip := b.Style.ColorClip()
			under := b.Style.HasBG && (clip == "" || clip == "border-box") && p.applyOpacity(b.Style.Background).A == 255
			for i := len(b.Style.BoxShadows) - 1; i >= 0; i-- {
				sh := b.Style.BoxShadows[i]
				if sh.Inset {
					continue
				}
				skia.FillBoxShadow(p.dst, x0, y0, w0, h0, ownRad.Scale(p.s), sh.OffsetX*p.s, sh.OffsetY*p.s, sh.Blur*p.s, sh.Spread*p.s, p.applyOpacity(sh.Color), false, under)
			}
		}
		p.background(b, ownRad)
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
				skia.FillBoxShadow(p.dst, x0, y0, w0, h0, ownRad.Scale(p.s), sh.OffsetX*p.s, sh.OffsetY*p.s, sh.Blur*p.s, sh.Spread*p.s, p.applyOpacity(sh.Color), true, false)
			}
		}
		p.withLegend(b, func(b *layout.Box) { p.border(b, ownRad) })
		p.between(b)
		p.fileButton(b)
		if b.Image != nil && b.ContentW > 0 && b.ContentH > 0 && !p.floated(b) {
			x0, y0, x1, y1 := p.onPixels(b.X+b.BorderW[3]+b.Pad[3], b.Y+b.BorderW[0]+b.Pad[0], b.ContentW, b.ContentH)
			imgRad := ownRad.Inner(b.BorderW)
			p.object(b.Style, b.Node, x0, y0, x1, y1, b.Image, imgRad)
		}
		p.cues(b)
		p.media(b)
	}

	childPainter := p
	clippedOut := false
	var unclip func() // puts back what the content painted outside round corners
	if cuts {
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

	if !clippedOut {
		for _, ln := range b.Lines {
			ly := ln.Y + childPainter.offY
			if ly+ln.H+max(tall, ln.H) < childPainter.minY || ly-max(tall, ln.H) > childPainter.maxY {
				continue
			}
			for i := range ln.Inlines {
				if in := &ln.Inlines[i]; in.Painted() {
					q := childPainter
					q.opacity *= 1 - in.Faint
					ib := in.Box()
					ib.On = &ln
					q.box(ib)
				}
			}
			q := childPainter
			if b.Node != nil && !b.Anon && layout.IsMenu(b.Node) {
				x0, x1 := layout.MenuText(b)
				if ln.Runs[0].W > x1-x0 { // it is cut off
					q.dst = q.dst.SubImage(image.Rect(int(math.Round(x0*q.s)), q.dst.Rect.Min.Y, int(math.Round(max(x0, x1)*q.s)), q.dst.Rect.Max.Y)).(*image.NRGBA)
				}
			}
			q.text(&ln)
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
	if inView && visible && b.Lit != nil {
		x0, y0, x1, y1 := p.onPixels(b.X, b.Y, b.W, b.H)
		p.lightOver(b.Lit, snapped(x0, y0, x1, y1))
	}
	if inView && visible && b.Marked != nil {
		x0, y0, x1, y1 := p.onPixels(b.X, b.Y, b.W, b.H)
		skia.FillRect(p.dst, x0, y0, x1-x0, y1-y0, p.applyOpacity(b.Marked.Back))
	}
	if inView && visible && b.Style != nil && !b.Anon {
		p.outline(b, ownRad)
	}
	if inView && b.Focused {
		if b.CaretH > 0 {
			caretCol := color.NRGBA{R: 242, G: 241, B: 237, A: 255}
			if b.Style != nil && b.Style.Color.A > 0 {
				caretCol = b.Style.Color
			}
			if b.Style != nil && b.Style.HasCaret {
				caretCol = b.Style.Caret
			}
			p.rect(b.CaretX, b.CaretY+1, 1.5, math.Max(4, b.CaretH-2), caretCol)
		}
	}
}

// rule paints a border that the cells of a table share, on whole pixels.
func (p painter) rule(b *layout.Box, r layout.Rule) {
	x0, y0 := math.Ceil((b.X+r.X)*p.s-0.5), math.Ceil((b.Y+p.offY+r.Y)*p.s-0.5)
	thick := max(1, math.Floor(r.Thick*p.s))
	w, h, side := math.Ceil((b.X+r.X+r.W)*p.s-0.5)-x0, thick, 0
	if r.Down {
		w, h, side = thick, math.Ceil((b.Y+p.offY+r.Y+r.H)*p.s-0.5)-y0, 3
	}
	if w <= 0 || h <= 0 {
		return
	}
	line := skia.Border{}
	line.Width[side], line.Color[side], line.Style[side] = thick, p.applyOpacity(r.Color), r.Style.String()
	line.Draw(p.dst, x0, y0, w, h, skia.Radii{})
}

// between paints the lines between columns of text.
func (p painter) between(b *layout.Box) {
	for _, r := range b.Between {
		h := r.H
		if h == 0 {
			h = b.H - b.BorderW[2] - b.Pad[2] - r.Y
		}
		x0, y0 := math.Round((b.X+r.X)*p.s), math.Round((b.Y+p.offY+r.Y)*p.s)
		line := skia.Border{Width: [4]float64{3: max(1, math.Floor(r.W*p.s+0.01))}, Style: [4]string{3: b.Style.ColumnRule.Style}, Color: [4]color.NRGBA{3: p.applyOpacity(r.Color)}}
		line.Draw(p.dst, x0, y0, line.Width[3], math.Round((b.Y+p.offY+r.Y+h)*p.s)-y0, skia.Radii{})
	}
}

func hasBorder(b *layout.Box) bool {
	return b.Line() != [4]float64{}
}

func (p painter) border(b *layout.Box, rad skia.Radii) {
	if b.Style == nil || b.Merged || len(b.Rules) > 0 || !hasBorder(b) {
		return
	}
	if f := b.Style.Frame; f != nil && f.Of[0].Shows() {
		p.borderImage(b, f)
		return
	}
	bw := b.Line()
	bt, br, bb, bl := bw[0], bw[1], bw[2], bw[3]
	cols := b.Style.BorderColors
	// Fallback to legacy BorderColor if BorderColors was not populated (e.g. synthetic test Style).
	if cols[0].A == 0 && cols[1].A == 0 && cols[2].A == 0 && cols[3].A == 0 && b.Style.BorderColor.A > 0 {
		c := b.Style.BorderColor
		cols = [4]color.NRGBA{c, c, c, c}
	}
	plain := plainField(b)
	if plain {
		bt, br, bb, bl = 1, 1, 1, 1
	}
	if p.opacity < 1 {
		for i := range cols {
			cols[i] = p.applyOpacity(cols[i])
		}
	}
	x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
	w0 := math.Round((b.X+b.W)*p.s) - x0
	h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
	line := skia.Border{Color: cols}
	for i, w := range [4]float64{bt, br, bb, bl} {
		if w > 0 {
			line.Width[i] = max(1, math.Floor(w*p.s+0.01))
			if style := b.Style.BorderStyles[i]; style != css.LineNone && !plain {
				line.Style[i] = style.String()
			}
		}
	}
	line.Draw(p.dst, x0, y0, w0, h0, rad.Scale(p.s))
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
