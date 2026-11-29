package wm

import (
	"context"
	"image"
	"sync"
	"testing"
	"time"

	"godeep/kernel/gpu"
)

// resizableDisplay is a fakeDisplay whose size changes on demand
// (gpu.Resizer), like Parallels' virtio-gpu following its window.
type resizableDisplay struct {
	fakeDisplay
	smu      sync.Mutex
	size     image.Point
	watchers []chan image.Point
}

func (d *resizableDisplay) Size() image.Point {
	d.smu.Lock()
	defer d.smu.Unlock()
	return d.size
}

func (d *resizableDisplay) Watch(ctx context.Context) <-chan image.Point {
	c := make(chan image.Point, 1)
	d.smu.Lock()
	d.watchers = append(d.watchers, c)
	d.smu.Unlock()
	return c
}

func (d *resizableDisplay) resize(p image.Point) {
	d.smu.Lock()
	d.size = p
	for _, c := range d.watchers {
		c <- p
	}
	d.smu.Unlock()
}

func (d *resizableDisplay) shownSize() image.Point {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.shown == nil {
		return image.Point{}
	}
	return image.Pt(d.shown.w, d.shown.h)
}

var _ gpu.Resizer = (*resizableDisplay)(nil)

func TestDisplayResize(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &resizableDisplay{size: image.Pt(1024, 768)}
	th, err := Omarchy(1)
	if err != nil {
		t.Fatal(err)
	}
	m := NewWith(d, Options{Theme: th})
	done := make(chan error)
	go func() { done <- m.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "first frame", func() bool { return d.shownSize() == image.Pt(1024, 768) })

	a, err := m.NewWindow(ctx, "a", 1000, 700)
	if err != nil {
		t.Fatal(err)
	}
	f, err := m.NewWindow(ctx, "float", 300, 200)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ToggleFloating(ctx, f); err != nil {
		t.Fatal(err)
	}
	<-a.Resizes() // the first tiling

	big := image.Pt(1728, 1117)
	d.resize(big)
	eventually(t, "a surface of the new size on screen", func() bool { return d.shownSize() == big })
	select {
	case sz := <-a.Resizes():
		if sz.X < 1600 || sz.Y < 1000 {
			t.Fatalf("tiled window told %v on a %v screen", sz, big)
		}
	case <-time.After(3 * time.Second): // retiling follows the new surface
		t.Fatal("the tiled window wasn't told to resize")
	}
	s, err := m.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Size != big || s.Bar.Dx() != big.X {
		t.Fatalf("state after resize: size %v bar %v", s.Size, s.Bar)
	}
	img, err := m.Snapshot(ctx)
	if err != nil || img.Bounds().Size() != big {
		t.Fatalf("snapshot %v %v", img.Bounds(), err)
	}

	// shrinking keeps the floating window on screen
	small := image.Pt(640, 400)
	d.resize(small)
	eventually(t, "small screen", func() bool { return d.shownSize() == small })
	s, _ = m.Inspect(ctx)
	for _, w := range s.Windows {
		if w.Floating && !w.Frame.In(image.Rectangle{Max: small}) {
			t.Fatalf("floating window %v off the %v screen", w.Frame, small)
		}
	}
}
