package skia

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/math/fixed"
)

// glyphKey is a character at one of the quarters of a pixel.
type glyphKey struct {
	r rune
	q uint8
}

// glyph is the shape of a character. at is where it goes from the pixel that
// it's drawn at.
type glyph struct {
	at   image.Rectangle
	mask *image.Alpha // nil if there is nothing to see
}

// maxGlyphBytes limits what a face keeps.
const maxGlyphBytes = 1 << 20

// glyph returns the shape of r a number of quarters of a pixel to the right.
// If it has colours of its own, other is its mask from the font.
func (f *Face) glyph(r rune, quarter uint8) (g glyph, other image.Image, from image.Point) {
	f.glyphMu.Lock()
	defer f.glyphMu.Unlock()
	key := glyphKey{r, quarter}
	if g, ok := f.glyphs[key]; ok {
		return g, nil, image.Point{}
	}
	at, mask, mp, _, _ := f.Face.Glyph(fixed.Point26_6{X: fixed.Int26_6(quarter) * 16}, r)
	g = glyph{at: at}
	if !at.Empty() && mask != image.Transparent {
		a, isAlpha := mask.(*image.Alpha)
		if !isAlpha {
			return g, mask, mp
		}
		// The font may draw the next one over it.
		g.mask = image.NewAlpha(image.Rect(0, 0, at.Dx(), at.Dy()))
		draw.Draw(g.mask, g.mask.Rect, a, mp, draw.Src)
	}
	size := 64
	if g.mask != nil {
		size += len(g.mask.Pix) + 64
	}
	if f.glyphs == nil || f.glyphBytes+size > maxGlyphBytes {
		f.glyphs, f.glyphBytes = map[glyphKey]glyph{}, 0
	}
	f.glyphs[key] = g
	f.glyphBytes += size
	return g, nil, image.Point{}
}

// DrawText draws s from x on, on the baseline. Characters stand at quarters of
// a pixel, as in Chrome.
func DrawText(dst *image.NRGBA, face *Face, s string, x, baseline float64, col color.NRGBA) {
	if dst == nil || face == nil || face.Face == nil || s == "" || col.A == 0 {
		return
	}
	if face.shaped(s) {
		face.drawShaped(dst, face.shape(s), x, baseline, col)
		return
	}
	var room [64]float64
	kerns := room[:0]
	prev := rune(-1)
	for _, r := range s {
		var k pair
		if prev >= 0 {
			if k = face.pair(prev, r); k.joins {
				face.drawShaped(dst, face.shape(s), x, baseline, col)
				return
			}
		}
		prev = r
		kerns = append(kerns, k.kern)
	}
	dot, i := x, 0
	y := int(math.Round(baseline))
	for _, r := range s {
		dot += kerns[i]
		i++
		at := to26(dot) + 8
		g, other, from := face.glyph(r, uint8(at&63)>>4)
		to := g.at.Add(image.Pt(at.Floor(), y))
		switch {
		case other != nil:
			draw.DrawMask(dst, to, image.NewUniform(col), image.Point{}, other, from, draw.Over)
		case g.mask != nil:
			fillMask(dst, to.Min, g.mask, col)
		}
		dot += face.advance(r)
	}
}

// fillMask paints col through mask with its top left corner at to. It does
// what draw.DrawMask does, but faster.
func fillMask(dst *image.NRGBA, to image.Point, mask *image.Alpha, col color.NRGBA) {
	r := mask.Rect.Add(to).Intersect(dst.Rect)
	if r.Empty() {
		return
	}
	const m = 0xffff
	ink := inkCurve(col)
	sr, sg, sb, sa := col.RGBA()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		cover := mask.Pix[(y-to.Y)*mask.Stride+r.Min.X-to.X:][:r.Dx()]
		pix := dst.Pix[dst.PixOffset(r.Min.X, y):][:4*r.Dx()]
		for i, c := range cover {
			if c == 0 {
				continue
			}
			c = ink[c]
			p := pix[4*i : 4*i+4 : 4*i+4]
			switch {
			case c == 255 && sa == m:
				p[0], p[1], p[2], p[3] = col.R, col.G, col.B, 255
			case p[3] == 255:
				ma := uint32(c) * 0x101
				a := m - sa*ma/m
				p[0] = uint8((uint32(p[0])*0x101*a + sr*ma) / m >> 8)
				p[1] = uint8((uint32(p[1])*0x101*a + sg*ma) / m >> 8)
				p[2] = uint8((uint32(p[2])*0x101*a + sb*ma) / m >> 8)
			default:
				at := image.Pt(r.Min.X+i, y)
				draw.DrawMask(dst, image.Rectangle{Min: at, Max: at.Add(image.Pt(1, 1))}, image.NewUniform(col), image.Point{}, image.NewUniform(color.Alpha{A: c}), image.Point{}, draw.Over)
			}
		}
	}
}
