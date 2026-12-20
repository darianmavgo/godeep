package compositor

import (
	"encoding/binary"
	"image"

	"godeep/kernel/gpu"
)

// Filter changes the picture on its way to the display, after everything is
// drawn: night color and the magnifier. The scene itself stays as it is, so
// screenshots keep their true colors and size.
type Filter struct {
	// Warmth takes blue (and some green) out: 0 none, 100 the most.
	Warmth int
	// Zoom magnifies Zoom/100 times around Center (a point of the scene,
	// which stays where it is); 100 or less: not at all.
	Zoom   int
	Center image.Point
	// Dim darkens the picture by percent: 100 is black.
	Dim int
}

// Gains are the filter's color channels as 256ths, after Tanner Helland's
// fit of black-body colors from 6600 K (warmth 0) down to 2700 K (100).
func (f Filter) Gains() (r, g, b uint32) {
	w := uint32(min(max(f.Warmth, 0), 100))
	// 2700 K is about (255, 167, 87) of 255.
	return 256, 256 - w*88/100, 256 - w*169/100
}

func (f Filter) zoomed() bool { return f.Zoom > 100 }
func (f Filter) plain() bool  { return f.Warmth <= 0 && !f.zoomed() && f.Dim <= 0 }

// View is the part of a size screen the magnifier shows, and Out where a
// rectangle of the scene lands on the display.
func (f Filter) View(size image.Point) image.Rectangle {
	if !f.zoomed() {
		return image.Rectangle{Max: size}
	}
	at := func(c, n int) (lo, span int) {
		span = max(1, n*100/f.Zoom)
		c = min(max(c, 0), n-1)
		return min(max(c-c*100/f.Zoom, 0), n-span), span
	}
	x, w := at(f.Center.X, size.X)
	y, h := at(f.Center.Y, size.Y)
	return image.Rect(x, y, x+w, y+h)
}

// Out is the part of the display that shows r, rounded outwards.
func (f Filter) Out(r image.Rectangle, size image.Point) image.Rectangle {
	if !f.zoomed() {
		return r
	}
	v := f.View(size)
	r = r.Intersect(v)
	if r.Empty() {
		return image.Rectangle{}
	}
	lo := func(p, o, n, span int) int { return (p - o) * n / span }
	hi := func(p, o, n, span int) int { return min(((p-o)*n+span-1)/span+1, n) }
	return image.Rect(max(lo(r.Min.X, v.Min.X, size.X, v.Dx())-1, 0), max(lo(r.Min.Y, v.Min.Y, size.Y, v.Dy())-1, 0),
		hi(r.Max.X, v.Min.X, size.X, v.Dx()), hi(r.Max.Y, v.Min.Y, size.Y, v.Dy()))
}

// tint scales a BGRX pixel's channels by 256ths.
func tint(p, r, g, b uint32) uint32 {
	return (p&0xff*b)>>8 | (p>>8&0xff*g)>>8<<8 | (p>>16&0xff*r)>>8<<16 | 0xff000000
}

// Apply fills out (a rectangle of dst, the display) from src, the scene.
// It delegates to the registered HWBlitter when available and supported,
// falling back transparently to CPU strips otherwise.
func (f Filter) Apply(dst []byte, dstride int, src []byte, sstride int, out image.Rectangle, size image.Point) {
	f.apply(dst, dstride, src, sstride, out, size)
}

// apply fills out (a rectangle of dst, the display) from src, the scene.
func (f Filter) apply(dst []byte, dstride int, src []byte, sstride int, out image.Rectangle, size image.Point) {
	out = out.Intersect(image.Rectangle{Max: size})
	if out.Empty() {
		return
	}
	if b := CurrentHWBlitter(); b != nil && b.ApplyFilter(f, dst, dstride, src, sstride, out, size) {
		return
	}
	r, g, b := f.Gains()
	light := uint32(100 - min(max(f.Dim, 0), 100))
	r, g, b = r*light/100, g*light/100, b*light/100
	v := f.View(size)
	xs := make([]int, out.Dx()) // source byte offset of each column
	for i := range xs {
		xs[i] = 4 * (v.Min.X + (out.Min.X+i)*v.Dx()/size.X)
	}
	strips := min(32, out.Dy())
	gpu.ParallelStrips(strips, func(_, s int) {
		y0, y1 := out.Min.Y+s*out.Dy()/strips, out.Min.Y+(s+1)*out.Dy()/strips
		row := make([]byte, 4*out.Dx()) // the display's memory is slow to read and best written in order
		last := -1
		for y := y0; y < y1; y++ {
			sy := v.Min.Y + y*v.Dy()/size.Y
			if sy != last {
				last = sy
				line := src[sy*sstride:]
				for i, o := range xs {
					p := binary.LittleEndian.Uint32(line[o:])
					if f.Warmth > 0 || f.Dim > 0 {
						p = tint(p, r, g, b)
					}
					binary.LittleEndian.PutUint32(row[4*i:], p)
				}
			}
			copy(dst[y*dstride+4*out.Min.X:], row)
		}
	})
}
