package dcp

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/drivers/apple/dcp/iomfb"
	"godeep/kernel/dma"
	"godeep/kernel/gpu"
)

// screen is dcp0's gpu.Display once IOMFB is up: the whole panel, notch
// rows included, scanned out from godeep's own buffers by swaps.
//
// Programs draw on surfaces in ordinary (cached) memory. Present copies
// the damaged rows into the back one of two scanout buffers in the DMA
// window (which the display DART maps at the same bus address as the DCP's)
// and swaps it in as surface 0; the firmware's swap_complete says it is on
// the panel, and the buffers trade places. Each buffer remembers what
// changed since it was last written, so a partial Present keeps both up to
// date. When the last surface ends, iBoot's framebuffer is swapped back in
// and the text console (which draws there) is the screen again.
type screen struct {
	x     *display
	size  image.Point
	notch image.Rectangle

	mu      sync.Mutex
	bufs    [2]*dma.Buffer
	stale   [2]image.Rectangle // per buffer: rows it lacks
	front   int                // the buffer on the panel; -1: iBoot's
	shown   *surface
	history []*surface // shown, oldest first, still alive
	frames  int
	last    time.Duration // the last swap's submit-to-complete
	copyT   time.Duration // the last present's copy into the scanout buffer
	copyB   int           // its bytes
}

// notchMargin widens the measured notch on both sides: its edges were
// read off a photo of the ruler (screens/IMG_2433.JPG, 12-08) to about 8 px.
const notchMargin = 8

// measuredNotch is the 16" MacBook Pro's notch on the 3456-pixel-wide
// panel: the ruler's 128-pixel bands 12 to 14 (x 1536-1920) disappear
// behind it. The device tree gives only its height.
var measuredNotch = image.Rect(1536, 0, 1920, 0)

func newScreen(x *display) *screen {
	b := x.cfg.Boot
	s := &screen{x: x, size: image.Pt(b.Width, b.Height), front: -1}
	if rows := x.cfg.NotchHeight; rows > 0 && b.Width == 3456 {
		s.notch = image.Rect(measuredNotch.Min.X-notchMargin, 0, measuredNotch.Max.X+notchMargin, rows)
	}
	return s
}

func (s *screen) Size() image.Point          { return s.size }
func (s *screen) Scale() int                 { return 2 }
func (s *screen) NotchRect() image.Rectangle { return s.notch }

func (s *screen) Vsync(ctx context.Context) <-chan time.Time { return s.x.vsync(ctx) }

// alloc makes the two scanout buffers (once).
func (s *screen) alloc() error {
	if s.bufs[0] != nil {
		return nil
	}
	n := 4 * s.size.X * s.size.Y
	for i := range s.bufs {
		b, err := s.x.alloc.Alloc(n, dart.PageSize)
		if err != nil {
			if i == 1 {
				s.bufs[0].Free()
				s.bufs[0] = nil
			}
			return fmt.Errorf("dcp: scanout buffer %d (%d MB): %w", i, n>>20, err)
		}
		s.bufs[i] = b
		s.stale[i] = image.Rectangle{Max: s.size}
	}
	return nil
}

func (s *screen) NewSurface(ctx context.Context, w, h int) (gpu.Surface, error) {
	if w < 1 || h < 1 || w > 16384 || h > 16384 {
		return nil, errors.New("dcp: bad surface size")
	}
	sf := &surface{s: s, w: w, h: h, pix: make([]byte, 4*w*h)}
	context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.forget(sf)
		if s.shown != sf {
			return
		}
		s.shown = nil
		if n := len(s.history); n > 0 {
			s.shown = s.history[n-1]
			s.present(context.Background(), s.shown, s.shown.Bounds())
			return
		}
		s.bootBack()
	})
	return sf, nil
}

func (s *screen) forget(sf *surface) {
	for i, x := range s.history {
		if x == sf {
			s.history = append(s.history[:i], s.history[i+1:]...)
			return
		}
	}
}

func (s *screen) Show(ctx context.Context, g gpu.Surface) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g == nil {
		s.shown, s.history = nil, nil
		s.bootBack()
		return nil
	}
	sf, ok := g.(*surface)
	if !ok || sf.s != s {
		return errors.New("dcp: not this display's surface")
	}
	if err := s.alloc(); err != nil {
		return err
	}
	s.shown = sf
	s.forget(sf)
	s.history = append(s.history, sf)
	return s.present(ctx, sf, sf.Bounds())
}

// bootBack swaps iBoot's framebuffer back in: the text console's. Called
// with s.mu held.
func (s *screen) bootBack() {
	if s.front < 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := s.x.SwapBoot(ctx); err != nil {
		s.x.event("back to the console: %v", err)
		return
	}
	s.front = -1
	// Both buffers lack whatever the next surface draws.
	s.stale = [2]image.Rectangle{{Max: s.size}, {Max: s.size}}
}

// present copies r of sf (and whatever the back buffer lacks) into the
// back buffer and swaps it in. Called with s.mu held.
func (s *screen) present(ctx context.Context, sf *surface, r image.Rectangle) error {
	back := 0
	if s.front == 0 {
		back = 1
	}
	r = r.Intersect(sf.Bounds())
	dirty := s.stale[back].Union(r).Intersect(image.Rectangle{Max: s.size})
	if dirty.Empty() && s.front >= 0 {
		return nil
	}
	b := s.bufs[back].Bytes
	stride := 4 * s.size.X
	t0 := time.Now()
	for y := dirty.Min.Y; y < dirty.Max.Y; y++ {
		row := b[y*stride+4*dirty.Min.X : y*stride+4*dirty.Max.X]
		if y >= sf.h || dirty.Min.X >= sf.w {
			clear(row)
			continue
		}
		n := copy(row, sf.pix[y*4*sf.w+4*dirty.Min.X:y*4*sf.w+4*min(dirty.Max.X, sf.w)])
		clear(row[n:])
	}
	s.copyT, s.copyB = time.Since(t0), 4*dirty.Dx()*dirty.Dy()
	full := image.Rectangle{Max: s.size}
	d, err := s.x.Swap(ctx, iomfb.Swap{Surfaces: [iomfb.SwapSurfaces]*iomfb.Surface{0: {
		ID: 1, IOVA: s.bufs[back].Bus, Format: iomfb.FormatBGRA,
		Width: s.size.X, Height: s.size.Y, Stride: stride,
		Src: full, Dst: full, Opaque: true,
	}}})
	if err != nil {
		return err
	}
	s.stale[back] = image.Rectangle{}
	s.stale[1-back] = s.stale[1-back].Union(r)
	s.front = back
	s.frames++
	s.last = d
	return nil
}

// reswap swaps what is on screen in again (iBoot's buffer or the front
// one), unchanged: a brightness change takes effect with it.
func (s *screen) reswap(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.front < 0 {
		_, err := s.x.SwapBoot(ctx)
		return err
	}
	full := image.Rectangle{Max: s.size}
	_, err := s.x.Swap(ctx, iomfb.Swap{Surfaces: [iomfb.SwapSurfaces]*iomfb.Surface{0: {
		ID: 1, IOVA: s.bufs[s.front].Bus, Format: iomfb.FormatBGRA,
		Width: s.size.X, Height: s.size.Y, Stride: 4 * s.size.X,
		Src: full, Dst: full, Opaque: true,
	}}})
	return err
}

func (s *screen) status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	on := "iBoot's framebuffer (console)"
	if s.front >= 0 {
		on = fmt.Sprintf("godeep buffer %d", s.front)
	}
	return fmt.Sprintf("display %dx%d, notch %v, on screen: %s, %d frames, last swap %v, last copy %v for %d KB",
		s.size.X, s.size.Y, s.notch, on, s.frames, s.last.Round(10*time.Microsecond), s.copyT.Round(10*time.Microsecond), s.copyB>>10)
}

// SnapshotPixels copies the shown surface as B, G, R, X bytes (debugd).
func (s *screen) SnapshotPixels() ([]byte, int, image.Point) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shown == nil {
		return nil, 0, image.Point{}
	}
	return append([]byte(nil), s.shown.pix...), 4 * s.shown.w, image.Pt(s.shown.w, s.shown.h)
}

type surface struct {
	s    *screen
	w, h int
	pix  []byte
}

func (f *surface) Bounds() image.Rectangle { return image.Rect(0, 0, f.w, f.h) }
func (f *surface) Pix() []byte             { return f.pix }
func (f *surface) Stride() int             { return 4 * f.w }

func (f *surface) Present(ctx context.Context, r image.Rectangle) error {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if f.s.shown != f {
		return nil
	}
	return f.s.present(ctx, f, r)
}
