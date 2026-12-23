// Package paint turns a layout tree into an NRGBA image. It is the
// Blink paint stage; pixel writes go through the skia package.
package paint

import (
	"image"
	"image/color"
	"math"
	"sort"
	"strings"

	"godeep/pkg/web/css"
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
	skia.Fill(dst, dst.Bounds(), pageBackground(root))
	b := dst.Bounds()
	p := painter{
		dst:     dst,
		s:       scale,
		minY:    float64(b.Min.Y) / scale,
		maxY:    float64(b.Max.Y) / scale,
		viewTop: float64(b.Min.Y) / scale,
		opacity: 1,
	}
	p.box(root, 0, math.Inf(1))
}

type painter struct {
	dst        *image.NRGBA
	s          float64
	minY, maxY float64
	viewTop    float64
	offY       float64
	opacity    float64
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

func (p painter) roundedRect(x, y, w, h, rad float64, c color.NRGBA) {
	if rad <= 0.5 {
		p.rect(x, y, w, h, c)
		return
	}
	y += p.offY
	x0, y0 := math.Round(x*p.s), math.Round(y*p.s)
	skia.FillRoundedRect(p.dst, x0, y0, math.Round((x+w)*p.s)-x0, math.Round((y+h)*p.s)-y0, rad*p.s, c)
}

func (p painter) imageStyled(x0, y0, x1, y1 float64, img image.Image, rad float64, cover bool) {
	y0 += p.offY
	y1 += p.offY
	r := image.Rect(int(math.Floor(x0*p.s)), int(math.Floor(y0*p.s)), int(math.Ceil(x1*p.s)), int(math.Ceil(y1*p.s)))
	skia.DrawImageStyled(p.dst, r, img, rad*p.s, cover)
}

func (p painter) maskedColor(x0, y0, x1, y1 float64, mask image.Image, col color.NRGBA) {
	y0 += p.offY
	y1 += p.offY
	r := image.Rect(int(math.Floor(x0*p.s)), int(math.Floor(y0*p.s)), int(math.Ceil(x1*p.s)), int(math.Ceil(y1*p.s)))
	skia.DrawMaskedColor(p.dst, r, mask, col)
}

func boxRadius(b *layout.Box) float64 {
	if b == nil || b.Style == nil {
		return 0
	}
	r := b.Style.BorderRadius
	if r.Unit == css.UnitAuto || r.Value <= 0 {
		return 0
	}
	minSide := math.Min(b.W, b.H)
	if minSide <= 0 {
		return 0
	}
	var px float64
	if r.Unit == css.UnitPercent {
		px = minSide * r.Value / 100.0
	} else if v, ok := css.Resolve(r, b.Style.FontSize, minSide); ok {
		px = v
	}
	if px > minSide*0.5 {
		px = minSide * 0.5
	}
	return px
}

func pageBackground(root *layout.Box) color.NRGBA {
	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	if root != nil && root.Style != nil && root.Style.HasBG {
		return root.Style.Background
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
		return body.Style.Background
	}
	if root != nil && root.Style != nil && root.Style.UsedDarkScheme {
		return color.NRGBA{R: 18, G: 18, B: 18, A: 255}
	}
	return white
}

func (p painter) box(b *layout.Box, clipRad float64, parentBottom float64) {
	if b == nil {
		return
	}
	if b.Style != nil && b.Style.Opacity < 1 && !b.Anon {
		p.opacity *= b.Style.Opacity
	}
	if p.opacity <= 0 {
		return
	}
	if b.Style != nil && b.Style.Transform != "" {
		tr := strings.ToLower(b.Style.Transform)
		if strings.Contains(tr, "scale(0)") || strings.Contains(tr, "translatey(-100%") || strings.Contains(tr, "translatey(-200%") || strings.Contains(tr, "translatex(-100%") {
			return
		}
	}
	// CSS position: fixed — pin relative to the current viewport scroll origin.
	if b.Style != nil && b.Style.Position == "fixed" {
		p.offY = p.viewTop
	}
	// CSS position: sticky — pin vertically at top offset while scrolling within parent bounds.
	if b.Style != nil && b.Style.Position == "sticky" && b.Style.Top.Unit != css.UnitAuto {
		if topPx, ok := css.Resolve(b.Style.Top, b.Style.FontSize, p.maxY-p.minY); ok {
			desiredY := p.viewTop + topPx
			curY := b.Y + p.offY
			if desiredY > curY {
				delta := desiredY - curY
				if !math.IsInf(parentBottom, 1) {
					maxDelta := (parentBottom - b.H) - curY
					if maxDelta < 0 {
						maxDelta = 0
					}
					if delta > maxDelta {
						delta = maxDelta
					}
				}
				p.offY += delta
			}
		}
	}
	ownRad := boxRadius(b)
	by := b.Y + p.offY
	inView := b.H <= 0 || (by+b.H >= p.minY && by <= p.maxY)

	// If overflow is hidden and the box is completely outside the viewport, skip subtree.
	if !inView && b.Style != nil && b.Style.Overflow == "hidden" {
		return
	}

	deferBorder := false
	visible := b.Style == nil || (b.Style.Visibility != "hidden" && b.Style.Visibility != "collapse")
	// An anonymous box has its parent's style for its text,
	// and the parent has already painted the background, border and shadows.
	if inView && visible && !b.Anon {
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
				skia.FillBoxShadow(p.dst, x0, y0, w0, h0, ownRad*p.s, sh.OffsetX*p.s, sh.OffsetY*p.s, sh.Blur*p.s, sh.Spread*p.s, p.applyOpacity(sh.Color), false)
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
			x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
			w0 := math.Round((b.X+b.W)*p.s) - x0
			h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
			cols := make([]color.NRGBA, len(g.Stops))
			stops := make([]float64, len(g.Stops))
			for i, st := range g.Stops {
				cols[i] = p.applyOpacity(st.Color)
				stops[i] = st.Pos
			}
			skia.FillLinearGradient(p.dst, x0, y0, w0, h0, ownRad*p.s, g.AngleDeg, cols, stops)
		}
		if b.Style != nil && b.Style.RadialGrad != nil {
			g := b.Style.RadialGrad
			x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
			w0 := math.Round((b.X+b.W)*p.s) - x0
			h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
			skia.FillRadialGradientRounded(p.dst, x0, y0, w0, h0, ownRad*p.s, g.CX, g.CY, g.RX, g.RY, p.applyOpacity(g.StartColor), p.applyOpacity(g.EndColor), g.EndStop)
		}
		if b.BGImage != nil && b.W > 0 && b.H > 0 {
			p.imageStyled(b.X, b.Y, b.X+b.W, b.Y+b.H, b.BGImage, ownRad, false)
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
				skia.FillBoxShadow(p.dst, x0, y0, w0, h0, ownRad*p.s, sh.OffsetX*p.s, sh.OffsetY*p.s, sh.Blur*p.s, sh.Spread*p.s, p.applyOpacity(sh.Color), true)
			}
		}
		if b.Style != nil && b.Style.Overflow == "hidden" && ownRad > 0.5 && hasBorder(b) {
			deferBorder = true
		} else {
			p.border(b, ownRad)
		}
		if b.Image != nil && b.ContentW > 0 && b.ContentH > 0 {
			x0 := math.Floor(b.X + b.BorderW[3] + b.Pad[3])
			y0 := math.Floor(b.Y + b.BorderW[0] + b.Pad[0])
			imgRad := math.Max(ownRad-b.BorderW[0], clipRad)
			if imgRad < 0 {
				imgRad = 0
			}
			cover := b.Style != nil && b.Style.ObjectFit == "cover"
			p.imageStyled(x0, y0, x0+math.Round(b.ContentW), y0+math.Round(b.ContentH), b.Image, imgRad, cover)
		} else if b.Node != nil && b.Node.Tag == "video" && b.ContentW > 0 && b.ContentH > 0 {
			x0 := math.Floor(b.X + b.BorderW[3] + b.Pad[3])
			y0 := math.Floor(b.Y + b.BorderW[0] + b.Pad[0])
			imgRad := math.Max(ownRad-b.BorderW[0], clipRad)
			if imgRad < 0 {
				imgRad = 0
			}
			p.videoPoster(x0, y0, math.Round(b.ContentW), math.Round(b.ContentH), imgRad)
		}
	}

	childPainter := p
	clippedOut := false
	isRoot := b.Node != nil && (b.Node.Tag == "html" || b.Node.Tag == "body")
	if !isRoot && b.Style != nil && b.Style.Overflow == "hidden" {
		if b.W <= 1.5 || b.H <= 1.5 {
			// 0px/1px sr-only visually-hidden clip boxes hide their interior.
			clippedOut = true
		} else {
			cx0 := int(math.Floor((b.X + b.BorderW[3]) * p.s))
			cy0 := int(math.Floor((b.Y + p.offY + b.BorderW[0]) * p.s))
			cx1 := int(math.Ceil((b.X + b.W - b.BorderW[1]) * p.s))
			cy1 := int(math.Ceil((b.Y + p.offY + b.H - b.BorderW[2]) * p.s))
			clip := image.Rect(cx0, cy0, cx1, cy1).Intersect(p.dst.Bounds())
			if clip.Empty() {
				clippedOut = true
			} else {
				childPainter.dst = p.dst.SubImage(clip).(*image.NRGBA)
				childPainter.minY = float64(clip.Min.Y) / p.s
				childPainter.maxY = float64(clip.Max.Y) / p.s
			}
		}
	}

	if inView && visible && !clippedOut {
		for _, ln := range b.Lines {
			ly := ln.Y + childPainter.offY
			if ly+ln.H < childPainter.minY || ly > childPainter.maxY {
				continue
			}
			for _, r := range ln.Runs {
				if r.Box != nil {
					childPainter.box(r.Box, clipRad, parentBottom)
					continue
				}
				if r.Img != nil {
					imgRad := clipRad
					cover := false
					if r.Style != nil {
						cover = r.Style.ObjectFit == "cover"
						if r.Style.BorderRadius.Value > 0 {
							minSide := math.Min(r.ImgW, r.ImgH)
							if r.Style.BorderRadius.Unit == css.UnitPercent {
								imgRad = math.Max(imgRad, minSide*r.Style.BorderRadius.Value/100.0)
							} else if v, ok := css.Resolve(r.Style.BorderRadius, r.Style.FontSize, minSide); ok {
								imgRad = math.Max(imgRad, v)
							}
						}
					}
					childPainter.imageStyled(math.Floor(r.X), math.Floor(ln.Y), math.Ceil(r.X+r.ImgW), math.Ceil(ln.Y+r.ImgH), r.Img, imgRad, cover)
					continue
				}
				if r.Img == nil && r.Node != nil && r.Node.Tag == "video" && r.ImgW > 0 && r.ImgH > 0 {
					imgRad := clipRad
					if r.Style != nil && r.Style.BorderRadius.Value > 0 {
						minSide := math.Min(r.ImgW, r.ImgH)
						if r.Style.BorderRadius.Unit == css.UnitPercent {
							imgRad = math.Max(imgRad, minSide*r.Style.BorderRadius.Value/100.0)
						} else if v, ok := css.Resolve(r.Style.BorderRadius, r.Style.FontSize, minSide); ok {
							imgRad = math.Max(imgRad, v)
						}
					}
					childPainter.videoPoster(math.Floor(r.X), math.Floor(ln.Y), math.Ceil(r.ImgW), math.Ceil(r.ImgH), imgRad)
					continue
				}
				if r.Text != "" {
					skia.DrawText(childPainter.dst, r.Face.Scaled(childPainter.s), r.Text, r.X*childPainter.s, math.Round((ln.Baseline+childPainter.offY)*childPainter.s), childPainter.applyOpacity(r.Color))
				}
			}
		}
	}

	childClip := 0.0
	if b.Style != nil && b.Style.Overflow == "hidden" && ownRad > 0.5 {
		childClip = math.Max(0, ownRad-b.BorderW[0])
	}
	if !clippedOut {
		nextParentBottom := parentBottom
		if !isRoot && b.H > 0 {
			nextParentBottom = by + b.H
		}
		children := orderedChildren(b.Children)
		for _, c := range children {
			cClip := 0.0
			// Only propagate parent rounded clip onto non-positioned children filling the container.
			if childClip > 0 && (c.Style == nil || (c.Style.Position != "absolute" && c.Style.Position != "fixed")) {
				cClip = childClip
			}
			childPainter.box(c, cClip, nextParentBottom)
		}
	}
	if deferBorder {
		p.border(b, ownRad)
	}
	if inView && b.Node != nil && b.Node.Tag == "input" {
		if t := strings.ToLower(b.Node.Get("type")); t == "checkbox" || t == "radio" {
			if b.Node.HasAttr("checked") {
				rad := ownRad
				if t == "radio" {
					rad = math.Min(b.W, b.H) / 2
				}
				p.roundedRect(b.X+1, b.Y+1, math.Max(0, b.W-2), math.Max(0, b.H-2), rad, color.NRGBA{R: 37, G: 99, B: 235, A: 255})
				// Crisp white inner indicator.
				inset := math.Max(3, math.Min(b.W, b.H)*0.28)
				p.roundedRect(b.X+inset, b.Y+inset, math.Max(2, b.W-2*inset), math.Max(2, b.H-2*inset), rad*0.5, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}
	if inView && b.Focused {
		ringCol := color.NRGBA{R: 76, G: 139, B: 245, A: 220}
		if ownRad > 0.5 {
			x0, y0 := math.Round(b.X*p.s), math.Round(b.Y*p.s)
			w0 := math.Round((b.X+b.W)*p.s) - x0
			h0 := math.Round((b.Y+b.H)*p.s) - y0
			skia.StrokeRoundedRect(p.dst, x0, y0, w0, h0, ownRad*p.s, 2*p.s, ringCol)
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

func hasBorder(b *layout.Box) bool {
	return b.BorderW[0] > 0 || b.BorderW[1] > 0 || b.BorderW[2] > 0 || b.BorderW[3] > 0
}

// orderedChildren returns children in CSS stacking order (negative z-index,
// normal flow / z-index: 0, positive z-index) while preserving document order
// for equal z-index. When no child has a non-zero z-index, it returns children
// directly with zero allocations.
func orderedChildren(children []*layout.Box) []*layout.Box {
	if len(children) <= 1 {
		return children
	}
	needsSort := false
	for _, c := range children {
		if c != nil && c.Style != nil && c.Style.HasZIndex && c.Style.ZIndex != 0 {
			needsSort = true
			break
		}
	}
	if !needsSort {
		return children
	}
	ordered := make([]*layout.Box, len(children))
	copy(ordered, children)
	sort.SliceStable(ordered, func(i, j int) bool {
		zi, zj := 0, 0
		if ordered[i] != nil && ordered[i].Style != nil && ordered[i].Style.HasZIndex {
			zi = ordered[i].Style.ZIndex
		}
		if ordered[j] != nil && ordered[j].Style != nil && ordered[j].Style.HasZIndex {
			zj = ordered[j].Style.ZIndex
		}
		return zi < zj
	})
	return ordered
}

func (p painter) border(b *layout.Box, rad float64) {
	if b.Style == nil || !hasBorder(b) {
		return
	}
	bt, br, bb, bl := b.BorderW[0], b.BorderW[1], b.BorderW[2], b.BorderW[3]
	cols := b.Style.BorderColors
	// Fallback to legacy BorderColor if BorderColors was not populated (e.g. synthetic test Style).
	if cols[0].A == 0 && cols[1].A == 0 && cols[2].A == 0 && cols[3].A == 0 && b.Style.BorderColor.A > 0 {
		c := b.Style.BorderColor
		cols = [4]color.NRGBA{c, c, c, c}
	}
	if p.opacity < 1 {
		for i := range cols {
			cols[i] = p.applyOpacity(cols[i])
		}
	}
	if rad > 0.5 && bt > 0 && br > 0 && bb > 0 && bl > 0 && cols[0].A > 0 {
		x0, y0 := math.Round(b.X*p.s), math.Round((b.Y+p.offY)*p.s)
		w0 := math.Round((b.X+b.W)*p.s) - x0
		h0 := math.Round((b.Y+p.offY+b.H)*p.s) - y0
		skia.StrokeRoundedRect(p.dst, x0, y0, w0, h0, rad*p.s, bt*p.s, cols[0])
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

// videoPoster paints a crisp dark poster box with a centered circular badge and
// white play triangle for <video> elements that have no live frame attached yet.
func (p painter) videoPoster(x, y, w, h, rad float64) {
	if w <= 0 || h <= 0 {
		return
	}
	minSide := math.Min(w, h)
	if rad <= 0 {
		rad = math.Min(8, minSide*0.12)
	}
	if rad > minSide*0.5 {
		rad = minSide * 0.5
	}
	posterBG := p.applyOpacity(color.NRGBA{R: 18, G: 22, B: 30, A: 255})
	posterBorder := p.applyOpacity(color.NRGBA{R: 52, G: 60, B: 78, A: 255})
	p.roundedRect(x, y, w, h, rad, posterBG)
	if w >= 4 && h >= 4 {
		x0, y0 := math.Round(x*p.s), math.Round((y+p.offY)*p.s)
		w0 := math.Round((x+w)*p.s) - x0
		h0 := math.Round((y+p.offY+h)*p.s) - y0
		skia.StrokeRoundedRect(p.dst, x0, y0, w0, h0, rad*p.s, math.Max(1, p.s), posterBorder)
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
	p.roundedRect(cx-badgeR, cy-badgeR, badgeR*2, badgeR*2, badgeR, badgeFill)
	bx0, by0 := math.Round((cx-badgeR)*p.s), math.Round((cy-badgeR+p.offY)*p.s)
	bw0 := math.Round((cx+badgeR)*p.s) - bx0
	bh0 := math.Round((cy+badgeR+p.offY)*p.s) - by0
	skia.StrokeRoundedRect(p.dst, bx0, by0, bw0, bh0, badgeR*p.s, math.Max(1.2, 1.5*p.s), badgeRing)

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
