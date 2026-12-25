package paint

import (
	"image"
	"math"

	"godeep/pkg/web/layout"
	skia "godeep/pkg/web/raster"
)

// flatPicture is a picture in a stretched box, and where it is in the layout.
type flatPicture struct {
	img        *image.NRGBA
	x, y, w, h float64
	opacity    float64
}

// stretched paints b, which a transform makes wider or higher, if there is
// nothing but a few pictures in it that are enlarged: each goes right where it
// is shown. YouTube's light around a video is that, two small canvases as
// large as the window, and turned would paint all of it four times over. It
// reports false if b needs more care.
func (p painter) stretched(b *layout.Box) bool {
	t := b.Turn
	if t.B != 0 || t.C != 0 || t.Leans() || !(t.A > 0 && t.D > 0) {
		return false
	}
	pics, ok := p.flatPictures(nil, b, p.opacity, true)
	if !ok {
		return false
	}
	to := make([]image.Rectangle, len(pics))
	for i, f := range pics {
		x, y, w, h := t.Around(b, f.x, f.y, f.w, f.h)
		x0, y0, x1, y1 := x*p.s, (y+p.offY)*p.s, (x+w)*p.s, (y+h+p.offY)*p.s
		to[i] = snapped(x0, y0, x1, y1)
		// Where a pixel of it is a small part of one of the picture's, an
		// edge may be moved to the next whole one.
		size := f.img.Rect.Size()
		if x1-x0 >= 4*float64(size.X) && y1-y0 >= 4*float64(size.Y) {
			continue
		}
		if x1-x0 < float64(size.X) || y1-y0 < float64(size.Y) {
			return false
		}
		for _, v := range [4]float64{x0, y0, x1, y1} {
			if math.Abs(v-math.Round(v)) > 1.0/64 {
				return false
			}
		}
	}
	for i, f := range pics {
		if !to[i].Intersect(p.dst.Rect).Empty() {
			skia.DrawImage(p.dst, to[i], faded(f.img, f.opacity))
		}
	}
	return true
}

// flatPictures adds the pictures in b to pics, in the order they are painted
// in. It reports false if there is anything else.
func (p painter) flatPictures(pics []flatPicture, b *layout.Box, opacity float64, first bool) ([]flatPicture, bool) {
	if b == nil || unseen(b) {
		return pics, true
	}
	st := b.Style
	if st == nil || b.Anon || !first && (b.Turn != nil || st.Opacity < 1 && len(b.Children)+len(b.Layers) > 0 || b.Shift(p.offY, layout.Endless, p.view) != p.offY) ||
		first && opacity < 1 && len(b.Children)+len(b.Layers) > 0 || len(b.Lines) > 0 || b.Clips() ||
		st.Filters != nil || st.Clip != nil || st.Masked() || !first && st.Blend != "" || st.Backdrop != nil {
		return pics, false
	}
	if !first {
		opacity *= st.Opacity
	}
	if b.Image != nil {
		img, ok := skia.Raw(b.Image).(*image.NRGBA)
		if !ok || b.Node == nil || b.Node.Tag != "canvas" && b.Node.Tag != "img" || img.Rect.Empty() ||
			b.Focused || b.Marked != nil || b.Lit != nil || hasBorder(b) || st.HasBG && st.Background.A > 0 || st.Pictured() || len(st.BoxShadows) > 0 || st.Outline.Width > 0 ||
			boxRadius(b).Max() > 0 || st.ObjectFit != "" && st.ObjectFit != "fill" || b.ContentW <= 0 || b.ContentH <= 0 || len(b.Children)+len(b.Layers) > 0 {
			return pics, false
		}
		if st.Visibility == "hidden" || st.Visibility == "collapse" {
			return pics, true
		}
		return append(pics, flatPicture{img, b.X + b.Pad[3], b.Y + b.Pad[0], b.ContentW, b.ContentH, opacity}), len(pics) < 8
	}
	if shows(b) {
		return pics, false
	}
	ok := true
	layers := func(before bool) {
		for i := range b.Layers {
			l := &b.Layers[i]
			if l.Z < 0 != before {
				continue
			}
			if ok = ok && l.In == b.Inside; ok {
				pics, ok = p.flatPictures(pics, l.Box, opacity, false)
			}
		}
	}
	layers(true)
	for _, c := range b.Children {
		if ok && c != nil && !c.Layer {
			pics, ok = p.flatPictures(pics, c, opacity, false)
		}
	}
	layers(false)
	return pics, ok
}

// faded is img, as solid as opacity says.
func faded(img *image.NRGBA, opacity float64) *image.NRGBA {
	if opacity >= 1 {
		return img
	}
	o := uint32(math.Round(max(0, opacity) * 65536))
	out := image.NewNRGBA(img.Rect)
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		from := img.Pix[img.PixOffset(img.Rect.Min.X, y):][:4*img.Rect.Dx()]
		to := out.Pix[out.PixOffset(img.Rect.Min.X, y):][:len(from)]
		copy(to, from)
		for i := 3; i < len(to); i += 4 {
			to[i] = uint8((uint32(from[i])*o + 1<<15) >> 16)
		}
	}
	return out
}
