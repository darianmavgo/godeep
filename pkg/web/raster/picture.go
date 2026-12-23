package skia

import (
	"image"
	"image/draw"
	"sync"
	"weak"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
)

// maxCopies is how many bytes the scaled copies of all pictures may take.
const maxCopies = 64 << 20

// Picture is a decoded picture whose pixels never change. It keeps a copy of
// itself at the size it is shown at, since scaling takes far longer than
// copying and a page is painted many times.
type Picture struct {
	image.Image
	opaque bool

	mu     sync.Mutex
	asked  scaling // the last one that found no copy
	copyOf scaling
	copy   *image.NRGBA
}

type scaling struct {
	size  image.Point
	cover bool
}

// NewPicture returns img as a Picture. An SVG has its own copies and stays as
// it is.
func NewPicture(img image.Image) image.Image {
	switch img.(type) {
	case nil, *Picture, *SVG:
		return img
	}
	p := &Picture{Image: img}
	if o, ok := img.(interface{ Opaque() bool }); ok {
		p.opaque = o.Opaque()
	}
	return p
}

// Raw returns the pixels as they were decoded.
func Raw(img image.Image) image.Image {
	if p, ok := img.(*Picture); ok {
		return p.Image
	}
	return img
}

// Opaque reports whether every pixel is.
func (p *Picture) Opaque() bool { return p.opaque }

// scaled returns the copy of the given size. The first time a size is asked
// for there is none: many are shown once, as while a page is zoomed.
func (p *Picture) scaled(size image.Point, cover bool) *image.NRGBA {
	want := scaling{size, cover}
	if n := size.X * size.Y * 4; n <= 0 || n > maxCopies/4 {
		return nil
	}
	if n, ok := p.Image.(*image.NRGBA); ok && n.Rect.Size() == size {
		return n
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.copy != nil && p.copyOf == want {
		copies.used(p)
		return p.copy
	}
	if p.asked != want {
		p.asked = want
		return nil
	}
	b := p.Bounds()
	c := image.NewNRGBA(image.Rectangle{Max: size})
	if b.Size() == size {
		draw.Draw(c, c.Rect, p.Image, b.Min, draw.Src)
	} else {
		scale(c, scaleTo(c.Rect, b, cover), p.Image, b, p.opaque)
	}
	p.copy, p.copyOf = c, want
	copies.add(p, len(c.Pix))
	return c
}

// scale draws src into dst, whatever was there. For opaque pixels RGBA and
// NRGBA are the same, and x/image is several times as fast with RGBA.
func scale(dst *image.NRGBA, m f64.Aff3, src image.Image, sr image.Rectangle, opaque bool) {
	if !opaque {
		xdraw.BiLinear.Transform(dst, m, src, sr, draw.Src, nil)
		return
	}
	if n, ok := src.(*image.NRGBA); ok {
		src = &image.RGBA{Pix: n.Pix, Stride: n.Stride, Rect: n.Rect}
	}
	xdraw.BiLinear.Transform(&image.RGBA{Pix: dst.Pix, Stride: dst.Stride, Rect: dst.Rect}, m, src, sr, draw.Src, nil)
}

// scaleTo is the transform that shows a picture with bounds sb in r. cover
// crops it to the shape of r.
func scaleTo(r, sb image.Rectangle, cover bool) f64.Aff3 {
	x, y := float64(sb.Min.X), float64(sb.Min.Y)
	w, h := float64(sb.Dx()), float64(sb.Dy())
	if cover {
		shape := float64(r.Dx()) / float64(r.Dy())
		if w/h > shape {
			x += (w - h*shape) / 2
			w = h * shape
		} else if w/h < shape {
			y += (h - w/shape) / 2
			h = w / shape
		}
	}
	kx, ky := float64(r.Dx())/w, float64(r.Dy())/h
	return f64.Aff3{kx, 0, float64(r.Min.X) - x*kx, 0, ky, float64(r.Min.Y) - y*ky}
}

// copyList is the pictures that hold a copy. It doesn't keep them alive.
type copyList struct {
	mu    sync.Mutex
	now   uint64
	bytes int
	of    map[weak.Pointer[Picture]]copyUse
}

type copyUse struct {
	bytes int
	last  uint64
}

var copies = copyList{of: map[weak.Pointer[Picture]]copyUse{}}

func (l *copyList) used(p *Picture) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := weak.Make(p)
	if u, ok := l.of[k]; ok {
		l.now++
		u.last = l.now
		l.of[k] = u
	}
}

// add notes p's new copy, and drops those that were not shown for longest
// until the rest fit.
func (l *copyList) add(p *Picture, n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := weak.Make(p)
	l.now++
	l.bytes += n - l.of[k].bytes
	l.of[k] = copyUse{n, l.now}
	if l.bytes <= maxCopies {
		return
	}
	for k, u := range l.of {
		if k.Value() == nil {
			l.bytes -= u.bytes
			delete(l.of, k)
		}
	}
	for l.bytes > maxCopies {
		var oldest weak.Pointer[Picture]
		last := l.now
		for k, u := range l.of {
			if u.last < last {
				oldest, last = k, u.last
			}
		}
		if last == l.now {
			return
		}
		l.bytes -= l.of[oldest].bytes
		delete(l.of, oldest)
		if o := oldest.Value(); o != nil && o != p {
			if !o.mu.TryLock() {
				continue // being painted: its next copy is counted again
			}
			o.copy, o.copyOf = nil, scaling{}
			o.mu.Unlock()
		}
	}
}
