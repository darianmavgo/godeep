package gioapp

import (
	"encoding/binary"
	"image"
	"runtime"
	"sync/atomic"

	"gioui.org/cpurender"
	"gioui.org/op"

	"godeep/kernel/gpu"
)

// painter draws a window's frames. It keeps the last one, and draws only
// what the next one changes.
type painter struct {
	diff  cpurender.Renderer
	draw1 [gpu.MaxPoolWorkers]cpurender.Renderer // one for each core
	buf   *image.RGBA
	pix   *byte // the window's pixels, which a resize replaces
}

// severalCores is how many pixels are worth waking other cores for.
const severalCores = 1 << 17

// draw brings pix, the pixels of a window with bounds b, from the last frame
// to o, and returns the parts that are different now.
func (p *painter) draw(pix []byte, stride int, b image.Rectangle, o *op.Ops) (changed gpu.Areas) {
	if b.Empty() {
		return changed
	}
	fresh := p.buf == nil || p.buf.Rect != b || p.pix != &pix[0]
	if fresh {
		p.buf, p.pix = image.NewRGBA(b), &pix[0]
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
	n := 1
	if r.Dx()*r.Dy() >= severalCores {
		n = min(2*runtime.GOMAXPROCS(0), max(1, r.Dy()/16))
	}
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
		part := p.buf.SubImage(s).(*image.RGBA)
		for y := range s.Dy() {
			row := part.Pix[y*part.Stride:][:4*s.Dx()]
			for x := range row {
				row[x] = 0xff
			}
		}
		p.draw1[wid].Render(part, o)
		parts[i] = toBGRX(pix, stride, p.buf, s)
	}
	if n == 1 {
		strip(0, 0)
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
	const (
		green = 0x0000ff000000ff00
		blue  = 0x000000ff000000ff
		x     = 0xff000000ff000000
	)
	n := 4 * r.Dx()
	lo, hi := n, 0 // bytes from r.Min.X
	for y := r.Min.Y; y < r.Max.Y; y++ {
		s := src.Pix[src.PixOffset(r.Min.X, y):][:n]
		d := dst[y*stride+4*r.Min.X:][:n]
		first, last := n, 0
		i := 0
		for ; i+8 <= len(s) && i+8 <= len(d); i += 8 {
			v := binary.LittleEndian.Uint64(s[i:])
			v = v&green | v>>16&blue | v&blue<<16 | x
			if v != binary.LittleEndian.Uint64(d[i:]) {
				binary.LittleEndian.PutUint64(d[i:], v)
				first, last = min(first, i), i+8
			}
		}
		for ; i < n; i += 4 {
			c := [4]byte{s[i+2], s[i+1], s[i], 0xff}
			if c != [4]byte(d[i:i+4]) {
				copy(d[i:], c[:])
				first, last = min(first, i), i+4
			}
		}
		if last > 0 {
			if changed.Empty() {
				changed.Min.Y = y
			}
			changed.Max.Y = y + 1
			lo, hi = min(lo, first), max(hi, last)
			changed.Min.X, changed.Max.X = r.Min.X+lo/4, r.Min.X+hi/4
		}
	}
	return changed
}
