package gioapp

import (
	"encoding/binary"
	"image"
	"sync/atomic"

	"gioui.org/cpurender"
	"gioui.org/op"

	"godeep/kernel/gpu"
)

// painter draws a window's frames, of each only what it changes.
type painter struct {
	diff  cpurender.Renderer
	cores [gpu.MaxPoolWorkers]struct {
		cpurender.Renderer
		buf []uint8 // the strip it draws
	}
	size image.Rectangle
	pix  *byte // the window's pixels, which a resize replaces
}

// stripPixels is how much is drawn at a time: what stays in a core's cache
// until it is copied into the window.
const stripPixels = 1 << 16

// severalCores is how many pixels are worth waking other cores for.
const severalCores = 1 << 17

// draw brings pix, the pixels of a window with bounds b, from the last frame
// to o, and returns the parts that are different now.
func (p *painter) draw(pix []byte, stride int, b image.Rectangle, o *op.Ops) (changed gpu.Areas) {
	if b.Empty() {
		return changed
	}
	fresh := p.size != b || p.pix != &pix[0]
	if fresh {
		p.size, p.pix = b, &pix[0]
		p.diff.Forget()
	}
	var todo gpu.Areas
	p.diff.Damage(b, o, todo.Add)
	for _, r := range todo.All() {
		changed.Add(p.drawIn(r, pix, stride, o))
	}
	if fresh {
		return gpu.AreasOf(b)
	}
	return changed
}

// drawIn draws r of o, and returns the box around the pixels that differ now.
func (p *painter) drawIn(r image.Rectangle, pix []byte, stride int, o *op.Ops) (changed image.Rectangle) {
	if r.Empty() {
		return changed
	}
	n := min((r.Dx()*r.Dy()+stripPixels-1)/stripPixels, r.Dy())
	parts := make([]image.Rectangle, n)
	var failed atomic.Pointer[any]
	strip := func(wid, i int) {
		// A panic on one of the pool's goroutines would stop the kernel:
		// it is the app's.
		defer func() {
			if e := recover(); e != nil {
				failed.Store(&e)
			}
		}()
		s := r
		s.Min.Y, s.Max.Y = r.Min.Y+r.Dy()*i/n, r.Min.Y+r.Dy()*(i+1)/n
		c := &p.cores[wid]
		size := 4 * s.Dx() * s.Dy()
		if cap(c.buf) < size {
			c.buf = make([]uint8, size)
		}
		part := &image.RGBA{Pix: c.buf[:size], Stride: 4 * s.Dx(), Rect: s}
		part.Pix[0] = 0xff
		for done := 1; done < size; done *= 2 { // as fast as copy, which bytes one by one are not
			copy(part.Pix[done:], part.Pix[:done])
		}
		c.Render(part, o)
		parts[i] = toBGRX(pix, stride, part, s)
	}
	if r.Dx()*r.Dy() < severalCores {
		for i := range n {
			strip(0, i)
		}
	} else {
		gpu.ParallelStrips(n, strip)
	}
	if e := failed.Load(); e != nil {
		panic(*e)
	}
	for _, c := range parts {
		changed = changed.Union(c)
	}
	return changed
}

// toBGRX copies r of src (RGBA) into a window's pixels (B, G, R, X), and
// returns the box around the pixels that were different.
func toBGRX(dst []byte, stride int, src *image.RGBA, r image.Rectangle) (changed image.Rectangle) {
	r = r.Intersect(src.Rect)
	if r.Empty() {
		return changed
	}
	n := 4 * r.Dx()
	lo, hi := n, 0 // bytes from r.Min.X
	for y := r.Min.Y; y < r.Max.Y; y++ {
		s := src.Pix[src.PixOffset(r.Min.X, y):][:n]
		d := dst[y*stride+4*r.Min.X:][:n]
		first, last := 0, n
		for first+16 <= n && same(d[first:first+16], s[first:first+16]) {
			first += 16
		}
		for ; first < n; first += 4 {
			if binary.LittleEndian.Uint32(d[first:]) != bgrx(binary.LittleEndian.Uint32(s[first:])) {
				break
			}
		}
		if first == n {
			continue
		}
		for last-16 >= first && same(d[last-16:last], s[last-16:last]) {
			last -= 16
		}
		for ; ; last -= 4 {
			if binary.LittleEndian.Uint32(d[last-4:]) != bgrx(binary.LittleEndian.Uint32(s[last-4:])) {
				break
			}
		}
		convert(d[first:last], s[first:last])
		if changed.Empty() {
			changed.Min.Y = y
		}
		changed.Max.Y = y + 1
		lo, hi = min(lo, first), max(hi, last)
		changed.Min.X, changed.Max.X = r.Min.X+lo/4, r.Min.X+hi/4
	}
	return changed
}

// bgrx is a pixel of an image.RGBA as a window has it.
func bgrx(v uint32) uint32 { return v&0xff00 | v>>16&0xff | v&0xff<<16 | 0xff000000 }

// same reports whether the four pixels d are those of s.
func same(d, s []byte) bool {
	a, b := binary.LittleEndian.Uint64(s), binary.LittleEndian.Uint64(s[8:16])
	return binary.LittleEndian.Uint64(d) == a&green|a>>16&blue|a&blue<<16|opaque && binary.LittleEndian.Uint64(d[8:16]) == b&green|b>>16&blue|b&blue<<16|opaque
}

// The parts of two pixels.
const (
	green  = 0x0000ff000000ff00
	blue   = 0x000000ff000000ff
	opaque = 0xff000000ff000000
)

// convert is bgrx for the pixels of s, into the same of d.
func convert(d, s []byte) {
	for len(s) >= 32 && len(d) >= 32 {
		a, b := binary.LittleEndian.Uint64(s), binary.LittleEndian.Uint64(s[8:])
		e, f := binary.LittleEndian.Uint64(s[16:]), binary.LittleEndian.Uint64(s[24:])
		binary.LittleEndian.PutUint64(d, a&green|a>>16&blue|a&blue<<16|opaque)
		binary.LittleEndian.PutUint64(d[8:], b&green|b>>16&blue|b&blue<<16|opaque)
		binary.LittleEndian.PutUint64(d[16:], e&green|e>>16&blue|e&blue<<16|opaque)
		binary.LittleEndian.PutUint64(d[24:], f&green|f>>16&blue|f&blue<<16|opaque)
		s, d = s[32:], d[32:]
	}
	for len(s) >= 4 && len(d) >= 4 {
		binary.LittleEndian.PutUint32(d, bgrx(binary.LittleEndian.Uint32(s)))
		s, d = s[4:], d[4:]
	}
}
