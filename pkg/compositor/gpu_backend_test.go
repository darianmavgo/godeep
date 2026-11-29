package compositor

import (
	"context"
	"image"
	"testing"
	"time"

	"godeep/kernel/gpu"
	"godeep/pkg/ca"
)

type recDisplay struct{ s *recSurface }

type recSurface struct {
	w, h     int
	pix      []byte
	presents []image.Rectangle
}

func (d *recDisplay) Size() image.Point { return image.Pt(64, 32) }
func (d *recDisplay) NewSurface(_ context.Context, w, h int) (gpu.Surface, error) {
	d.s = &recSurface{w: w, h: h, pix: make([]byte, 4*w*h)}
	return d.s, nil
}
func (d *recDisplay) Show(context.Context, gpu.Surface) error { return nil }

func (s *recSurface) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s *recSurface) Pix() []byte             { return s.pix }
func (s *recSurface) Stride() int             { return 4 * s.w }
func (s *recSurface) Present(_ context.Context, r image.Rectangle) error {
	s.presents = append(s.presents, r)
	return nil
}

// Only the damaged rectangle is copied and presented: a full Retina frame
// through Parallels' virtio-gpu takes ~100 ms, a damaged cell almost none.
func TestComposeDamageCopiesOnlyDamage(t *testing.T) {
	ctx := context.Background()
	d := &recDisplay{}
	b, err := NewGPUDisplayBackend(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	c := New(b, nil)
	scene := make([]byte, 64*32*4)
	for i := range scene {
		scene[i] = 0xaa
	}
	l := ca.NewLayer("scene", image.Rect(0, 0, 64, 32))
	l.Pixels, l.Stride = scene, 64*4
	tree := ca.NewTree(l)
	snap, _ := tree.Snapshot(time.Time{})
	damage := image.Rect(8, 4, 16, 6)
	if _, err := c.ComposeDamage(ctx, snap, damage); err != nil {
		t.Fatal(err)
	}
	s := d.s
	if len(s.presents) != 1 || s.presents[0] != damage {
		t.Fatalf("presented %v, want just %v", s.presents, damage)
	}
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			got := s.pix[4*(y*64+x)]
			want := byte(0)
			if image.Pt(x, y).In(damage) {
				want = 0xaa
			}
			if got != want {
				t.Fatalf("pixel %d,%d = %#x, want %#x", x, y, got, want)
			}
		}
	}
	// Compose is the whole screen
	if _, err := c.Compose(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if last := s.presents[len(s.presents)-1]; last != image.Rect(0, 0, 64, 32) {
		t.Fatalf("Compose presented %v", last)
	}
}
