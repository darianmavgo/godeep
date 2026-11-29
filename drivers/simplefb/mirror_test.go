package simplefb

import (
	"context"
	"errors"
	"image"
	"sync"
	"testing"
	"time"

	"godeep/kernel/gpu"
)

// bgDisplay is a gpu.Display with a background (virtio-gpu's role): it
// keeps what was presented of the background surface.
type bgDisplay struct {
	mu      sync.Mutex
	size    image.Point
	bg      *memSurface
	shown   []byte // the background's pixels as last presented
	resized chan image.Point
}

type memSurface struct {
	d    *bgDisplay
	w, h int
	pix  []byte
}

func (s *memSurface) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s *memSurface) Pix() []byte             { return s.pix }
func (s *memSurface) Stride() int             { return 4 * s.w }
func (s *memSurface) Present(_ context.Context, r image.Rectangle) error {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	if s.d.bg == s {
		s.d.shown = append(s.d.shown[:0], s.pix...)
	}
	return nil
}

func (d *bgDisplay) Size() image.Point {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.size
}
func (d *bgDisplay) NewSurface(_ context.Context, w, h int) (gpu.Surface, error) {
	return &memSurface{d: d, w: w, h: h, pix: make([]byte, 4*w*h)}, nil
}
func (d *bgDisplay) Show(context.Context, gpu.Surface) error { return errors.New("unused") }
func (d *bgDisplay) ShowBackground(_ context.Context, s gpu.Surface) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.bg, _ = s.(*memSurface)
	if d.bg != nil {
		d.shown = append(d.shown[:0], d.bg.pix...)
	}
	return nil
}
func (d *bgDisplay) Watch(context.Context) <-chan image.Point { return d.resized }

// at is the shown pixel (BGRX) at x, y.
func (d *bgDisplay) at(x, y int) [3]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bg == nil {
		return [3]byte{}
	}
	o := (y*d.bg.w + x) * 4
	return [3]byte{d.shown[o+2], d.shown[o+1], d.shown[o]}
}

// The console, scaled 2x and centered on the display, follows its text,
// and comes back to its own framebuffer when the mirror stops.
func TestMirror(t *testing.T) {
	for _, format := range []Format{X8R8G8B8, R5G6B5} {
		fb := newFB(160, 120, format)
		c, err := NewConsole(fb, 1)
		if err != nil {
			t.Fatal(err)
		}
		d := &bgDisplay{size: image.Pt(400, 260), resized: make(chan image.Point, 1)}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- c.Mirror(ctx, d) }()

		// k = min(400/160, 260/120) = 2; offset (40, 10)
		same := func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			for y := 0; y < 120; y++ {
				for x := 0; x < 160; x++ {
					p := c.fb.rgbaAt(x, y)
					want := [3]byte{p.R, p.G, p.B}
					for _, o := range []image.Point{{0, 0}, {1, 1}} {
						if d.at(40+2*x+o.X, 10+2*y+o.Y) != want {
							return false
						}
					}
				}
			}
			return true
		}
		wait := func(what string) {
			t.Helper()
			deadline := time.Now().Add(3 * time.Second)
			for !same() {
				if time.Now().After(deadline) {
					t.Fatalf("%s: %s: the display doesn't show the console", format, what)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		wait("start")
		if d.at(5, 5) != ([3]byte{}) {
			t.Fatalf("%s: margin not black", format)
		}
		c.Write([]byte("mirrored text\nline two"))
		lit := 0
		c.mu.Lock()
		for x := 0; x < 160; x++ {
			for y := 0; y < 120; y++ {
				if c.fb.rgbaAt(x, y).R > 0x80 {
					lit++
				}
			}
		}
		c.mu.Unlock()
		if lit == 0 {
			t.Fatalf("%s: no text drawn", format)
		}
		wait("after a write")

		// The display resizes: a new surface, the console scaled again.
		d.mu.Lock()
		d.size = image.Pt(480, 360) // k = 3, no offset
		d.mu.Unlock()
		d.resized <- image.Pt(480, 360)
		deadline := time.Now().Add(3 * time.Second)
		for {
			d.mu.Lock()
			w := 0
			if d.bg != nil {
				w = d.bg.w
			}
			d.mu.Unlock()
			if w == 480 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: no new surface after resize", format)
			}
			time.Sleep(5 * time.Millisecond)
		}

		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: Mirror: %v", format, err)
		}
		if contains(c.Status(), "lent") {
			t.Fatalf("%s: still suspended after the mirror", format)
		}
		if c.fb != fb {
			t.Fatalf("%s: the console doesn't draw on its framebuffer again", format)
		}
	}
}
