package dcp

import (
	"image"
	"testing"
)

func TestFit(t *testing.T) {
	for _, c := range []struct {
		src, monitor image.Point
		want         image.Rectangle
	}{
		{image.Pt(3456, 2234), image.Pt(2560, 1440), image.Rect(167, 0, 2393, 1440)}, // this Mac on this monitor
		{image.Pt(3456, 2234), image.Pt(1200, 1920), image.Rect(0, 573, 1200, 1347)},
		{image.Pt(1920, 1080), image.Pt(1920, 1080), image.Rect(0, 0, 1920, 1080)},
		{image.Pt(0, 5), image.Pt(1920, 1080), image.Rectangle{}},
	} {
		got := fit(c.src, c.monitor)
		if got != c.want {
			t.Errorf("fit(%v, %v) = %v, want %v", c.src, c.monitor, got, c.want)
		}
		if !got.In(image.Rectangle{Max: c.monitor}) {
			t.Errorf("%v is off the monitor", got)
		}
	}
}

func TestBootSurface(t *testing.T) {
	if _, ok := bootSurface(BootFB{Width: 3456, Height: 2234}); ok {
		t.Error("a framebuffer without an address")
	}
	if len(BootFB{Phys: 1 << 40}.region()) != 0 {
		t.Error("a region without a bus address")
	}
}
