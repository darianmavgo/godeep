package skia

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/math/f64"
)

// Chrome shows a picture at another size like this: it is halved while it is
// still as big as it is to be shown (SkMipmap), and the rest is done between
// the four nearest pixels.

// halves is how often a picture of w by h is halved to be shown kx and ky
// times its size.
func halves(w, h int, kx, ky float64) int {
	tw, th := max(1, int(math.Round(float64(w)*kx))), max(1, int(math.Round(float64(h)*ky)))
	n := 0
	for ; n < 30; n++ {
		up := 1<<(n+1) - 1
		if (w+up)>>(n+1) < tw || (h+up)>>(n+1) < th || w>>(n+1) == 0 || h>>(n+1) == 0 {
			break
		}
	}
	return n
}

// span is the pixels from lo to hi of one line of a picture.
type span struct{ lo, hi int }

// from is the pixels that those of s are made of in the picture twice as big,
// n pixels long.
func (s span) from(n int) span { return span{2 * s.lo, min(2*s.hi+n&1, n)} }

// stretch draws the picture src, moved and scaled by m, into dst: over what
// is there, or in its place.
func stretch(dst *image.NRGBA, m f64.Aff3, src image.Image, opaque, over bool) {
	b := src.Bounds()
	kx, ky := m[0], m[4]
	r := image.Rect(int(math.Round(m[2]+float64(b.Min.X)*kx)), int(math.Round(m[5]+float64(b.Min.Y)*ky)),
		int(math.Round(m[2]+float64(b.Max.X)*kx)), int(math.Round(m[5]+float64(b.Max.Y)*ky))).Intersect(dst.Rect)
	if r.Empty() || b.Empty() || !(kx > 0 && ky > 0) {
		return
	}
	n := halves(b.Dx(), b.Dy(), kx, ky)
	w, h := b.Dx()>>n, b.Dy()>>n // of the halved picture
	// Where the middle of a pixel of dst is in it, less half a pixel.
	sx, sy := float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy())
	at := func(d int, off, k, s float64, lo int) float64 {
		return ((float64(d)+0.5-off)/k-float64(lo))*s - 0.5
	}
	need := func(d0, d1 int, off, k, s float64, lo, size int) span {
		return span{min(max(int(math.Floor(at(d0, off, k, s, lo))), 0), size-1), min(max(int(math.Floor(at(d1-1, off, k, s, lo)))+2, 1), size)}
	}
	xs, ys := need(r.Min.X, r.Max.X, m[2], kx, sx, b.Min.X, w), need(r.Min.Y, r.Max.Y, m[5], ky, sy, b.Min.Y, h)
	pic := shrunk(src, xs, ys, n)

	type column struct {
		l, r int32
		f    uint32
	}
	cols := make([]column, r.Dx())
	for i := range cols {
		x := at(r.Min.X+i, m[2], kx, sx, b.Min.X)
		fl := math.Floor(x)
		cols[i] = column{
			l: int32(4 * (min(max(int(fl), xs.lo), xs.hi-1) - xs.lo)),
			r: int32(4 * (min(max(int(fl)+1, xs.lo), xs.hi-1) - xs.lo)),
			f: uint32((x - fl) * 65536),
		}
	}
	inStrips(r.Min.Y, r.Max.Y, 4*r.Dx(), func(from, to int) {
		for y := from; y < to; y++ {
			v := at(y, m[5], ky, sy, b.Min.Y)
			fl := math.Floor(v)
			top := pic.Pix[(min(max(int(fl), ys.lo), ys.hi-1)-ys.lo)*pic.Stride:]
			bot := pic.Pix[(min(max(int(fl)+1, ys.lo), ys.hi-1)-ys.lo)*pic.Stride:]
			f := uint32((v - fl) * 4096)
			row := dst.Pix[dst.PixOffset(r.Min.X, y):]
			for i := range cols {
				c := &cols[i]
				tl, tr, bl, br := top[c.l:][:4:4], top[c.r:][:4:4], bot[c.l:][:4:4], bot[c.r:][:4:4]
				mix := func(k int) uint32 {
					a := (uint32(tl[k])<<16 + c.f*uint32(tr[k]) - c.f*uint32(tl[k])) >> 4
					b := (uint32(bl[k])<<16 + c.f*uint32(br[k]) - c.f*uint32(bl[k])) >> 4
					return (a*(4096-f) + b*f + 1<<23) >> 24
				}
				to := row[4*i:][:4:4]
				if opaque {
					to[0], to[1], to[2], to[3] = uint8(mix(0)), uint8(mix(1)), uint8(mix(2)), 255
					continue
				}
				a := mix(3)
				switch {
				case a == 0:
					if !over {
						to[0], to[1], to[2], to[3] = 0, 0, 0, 0
					}
				case !over || to[3] == 0:
					for k := range 3 {
						to[k] = uint8(min((mix(k)*255+a/2)/a, 255))
					}
					to[3] = uint8(a)
				case to[3] == 255:
					for k := range 3 {
						to[k] = uint8(min(mix(k)+uint32(to[k])*(256-a)>>8, 255))
					}
				default:
					under := uint32(to[3])
					all := a + (under*(255-a)+127)/255
					for k := range 3 {
						to[k] = uint8(min((mix(k)*255+uint32(to[k])*under*(255-a)/255+all/2)/all, 255))
					}
					to[3] = uint8(all)
				}
			}
		}
	})
}

// shrunk is the part xs, ys of src halved n times, multiplied by its alpha.
func shrunk(src image.Image, xs, ys span, n int) *image.RGBA {
	b := src.Bounds()
	parts := make([][2]span, n+1)
	parts[n] = [2]span{xs, ys}
	for i := n - 1; i >= 0; i-- {
		parts[i] = [2]span{parts[i+1][0].from(b.Dx() >> i), parts[i+1][1].from(b.Dy() >> i)}
	}
	p := parts[0]
	pic := premultiplied(src, image.Rect(p[0].lo, p[1].lo, p[0].hi, p[1].hi).Add(b.Min))
	for i := range n {
		pic = halved(pic, b.Dx()>>i&1 == 1 && b.Dx()>>i > 1, b.Dy()>>i&1 == 1 && b.Dy()>>i > 1,
			parts[i+1][0].hi-parts[i+1][0].lo, parts[i+1][1].hi-parts[i+1][1].lo)
	}
	return pic
}

// halved is pic at half its size: w by h. Where the whole picture has an odd
// number of pixels each is made of three, the middle one counting twice.
func halved(pic *image.RGBA, oddX, oddY bool, w, h int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	bits := 2
	if oddX {
		bits++
	}
	if oddY {
		bits++
	}
	last := len(pic.Pix)
	for y := range h {
		r0 := pic.Pix[min(2*y*pic.Stride, last):]
		r1 := pic.Pix[min((2*y+1)*pic.Stride, last):]
		r2 := r0
		if oddY {
			r2 = pic.Pix[min((2*y+2)*pic.Stride, last):]
		}
		to := out.Pix[y*out.Stride:][:4*w]
		sum := func(at int) uint32 {
			if oddY {
				return uint32(r0[at]) + 2*uint32(r1[at]) + uint32(r2[at])
			}
			return uint32(r0[at]) + uint32(r1[at])
		}
		for i := range to {
			at := i&3 + i>>2*8
			v := sum(at)
			if oddX {
				v += 2*sum(at+4) + sum(at+8)
			} else {
				v += sum(at + 4)
			}
			to[i] = uint8(v >> bits)
		}
	}
	return out
}

// premultiplied is the part r of src, from 0, 0.
func premultiplied(src image.Image, r image.Rectangle) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: r.Size()})
	switch src := src.(type) {
	case *image.YCbCr:
		for y := r.Min.Y; y < r.Max.Y; y++ {
			to := out.Pix[(y-r.Min.Y)*out.Stride:]
			for x := r.Min.X; x < r.Max.X; x++ {
				yi, ci := src.YOffset(x, y), src.COffset(x, y)
				p := to[4*(x-r.Min.X):][:4:4]
				p[0], p[1], p[2] = color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
				p[3] = 255
			}
		}
	default:
		draw.Draw(out, out.Rect, src, r.Min, draw.Src)
	}
	return out
}
