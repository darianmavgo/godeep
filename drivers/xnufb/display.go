package xnufb

import (
	"context"
	"errors"
	"image"
	"sync"

	"godeep/kernel/gpu"
)

// The boot framebuffer as a gpu.Display: programs (the desktop, silicon)
// draw on surfaces and Present stores them in the buffer with the XNU
// encoding (Enc), then flushes the rows. The kernel still does not program
// scanout; the firmware's buffer is the screen.
//
// The text console (drivers/simplefb) writes the same memory. While a
// surface is shown the console is paused (Suspend: it draws off screen);
// when the last surface goes it gets the screen back (Resume).

// Console is the text console sharing the buffer.
type Console interface {
	Suspend()
	Resume()
}

// Screen is the device Config that makes xnufb a display: the buffer and
// the console to pause. A bare *FB only publishes the geometry.
type Screen struct {
	FB      *FB
	Console Console // may be nil
}

// Display returns s as a gpu.Display.
func (s *Screen) Display() gpu.Display { return &display{s: s} }

type display struct {
	s     *Screen
	mu    sync.Mutex
	shown *surface
	// surfaces shown, oldest first, still alive: when the shown one ends,
	// the one before it gets the screen back, not the console
	history []*surface
}

func (d *display) Size() image.Point { return image.Pt(d.s.FB.Width, d.s.FB.Height) }

func (d *display) forget(s *surface) {
	for i, x := range d.history {
		if x == s {
			d.history = append(d.history[:i], d.history[i+1:]...)
			return
		}
	}
}

func (d *display) NewSurface(ctx context.Context, w, h int) (gpu.Surface, error) {
	if w < 1 || h < 1 || w > 16384 || h > 16384 {
		return nil, errors.New("xnufb: bad surface size")
	}
	s := &surface{d: d, w: w, h: h, pix: make([]byte, 4*w*h)}
	context.AfterFunc(ctx, func() {
		d.mu.Lock()
		d.forget(s)
		gone := d.shown == s
		var prev *surface
		if gone {
			d.shown = nil
			if n := len(d.history); n > 0 {
				prev = d.history[n-1]
				d.shown = prev
				d.blit(prev, prev.Bounds())
			}
		}
		if gone && prev == nil && d.s.Console != nil {
			// under d.mu: a Show that comes next can't be drawn over
			d.s.Console.Resume()
		}
		d.mu.Unlock()
	})
	return s, nil
}

func (d *display) Show(ctx context.Context, s gpu.Surface) error {
	// Lock order: d.mu, then the console's own lock (it never calls back).
	d.mu.Lock()
	defer d.mu.Unlock()
	if s == nil {
		d.shown, d.history = nil, nil
		if d.s.Console != nil {
			d.s.Console.Resume()
		}
		return nil
	}
	sf, ok := s.(*surface)
	if !ok || sf.d != d {
		return errors.New("xnufb: not this display's surface")
	}
	if d.s.Console != nil {
		d.s.Console.Suspend()
	}
	d.shown = sf
	d.forget(sf)
	d.history = append(d.history, sf)
	d.blit(sf, sf.Bounds())
	return nil
}

// blit stores r of s (B, G, R, X bytes) in the buffer and flushes the
// rows. Called with d.mu held.
func (d *display) blit(s *surface, r image.Rectangle) {
	f := d.s.FB
	r = r.Intersect(s.Bounds()).Intersect(image.Rect(0, 0, f.Width, f.Height))
	if r.Empty() {
		return
	}
	bpp := f.Enc.BPP()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := s.pix[y*4*s.w+4*r.Min.X : y*4*s.w+4*r.Max.X]
		dst := f.Pix[y*f.Stride+bpp*r.Min.X : y*f.Stride+bpp*r.Max.X]
		if f.Enc.Depth == 32 { // xRGB little-endian: the surface's layout
			copy(dst, src)
			continue
		}
		for i, o := 0, 0; i < len(src); i, o = i+4, o+bpp {
			store(dst[o:], f.Enc.RGB(src[i+2], src[i+1], src[i]), bpp)
		}
	}
	if f.Flush != nil {
		f.Flush(r.Min.Y*f.Stride, (r.Max.Y-r.Min.Y)*f.Stride)
	}
}

// SnapshotPixels copies the screen as B, G, R, X bytes (debugd's capture).
func (d *display) SnapshotPixels() ([]byte, int, image.Point) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f := d.s.FB
	out := make([]byte, 4*f.Width*f.Height)
	for y := 0; y < f.Height; y++ {
		for x := 0; x < f.Width; x++ {
			r, g, b := f.Enc.Unpack(f.At(x, y))
			o := 4 * (y*f.Width + x)
			out[o], out[o+1], out[o+2], out[o+3] = b, g, r, 0xff
		}
	}
	return out, 4 * f.Width, image.Pt(f.Width, f.Height)
}

type surface struct {
	d    *display
	w, h int
	pix  []byte
}

func (s *surface) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s *surface) Pix() []byte             { return s.pix }
func (s *surface) Stride() int             { return 4 * s.w }

func (s *surface) Present(_ context.Context, r image.Rectangle) error {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	if s.d.shown == s {
		s.d.blit(s, r)
	}
	return nil
}
