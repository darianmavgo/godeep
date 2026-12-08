package xnufb_test

import (
	"bytes"
	"context"
	"image"
	"testing"
	"time"

	"godeep/drivers/simplefb"
	"godeep/drivers/xnufb"
)

// screen is a 30-bit buffer shared by the console and the display, the
// way the Mac's board sets them up.
func screen(t *testing.T, w, h int) (*xnufb.FB, *simplefb.Console) {
	t.Helper()
	stride := w*4 + 16
	pix := make([]byte, stride*h)
	x, err := xnufb.Open(pix, xnufb.Video{RowBytes: stride, Width: w, Height: h, Depth: xnufb.Pack(30, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	fb := &simplefb.Framebuffer{Pix: pix, Width: w, Height: h, Stride: stride, Format: simplefb.X2R10G10B10}
	fb.UseXNU(x.Enc)
	c, err := simplefb.NewConsole(fb, 0)
	if err != nil {
		t.Fatal(err)
	}
	return x, c
}

type snapper interface {
	SnapshotPixels() ([]byte, int, image.Point)
}

// rgb is the screen's colour at (x, y), read under the display's lock.
func rgb(d any, x, y int) [3]byte {
	pix, stride, _ := d.(snapper).SnapshotPixels()
	o := y*stride + 4*x
	return [3]byte{pix[o+2], pix[o+1], pix[o]}
}

// eventually waits for ok: a surface's end is handled by context.AfterFunc,
// in its own goroutine.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(end) {
			t.Fatal(what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDisplayTakesScreenFromConsole(t *testing.T) {
	x, con := screen(t, 320, 200)
	var flushed [][2]int
	x.Flush = func(off, n int) { flushed = append(flushed, [2]int{off, n}) }
	d := (&xnufb.Screen{FB: x, Console: con}).Display()
	if d.Size() != image.Pt(320, 200) {
		t.Fatalf("size %v", d.Size())
	}

	ctx, cancel := context.WithCancel(context.Background())
	s, err := d.NewSurface(ctx, 320, 200)
	if err != nil {
		t.Fatal(err)
	}
	p := s.Pix()
	for i := 0; i < len(p); i += 4 { // B, G, R, X: orange
		p[i], p[i+1], p[i+2] = 0x10, 0x80, 0xff
	}
	if err := d.Show(ctx, s); err != nil {
		t.Fatal(err)
	}
	want := x.Enc.RGB(0xff, 0x80, 0x10)
	for _, pt := range []image.Point{{0, 0}, {319, 199}, {160, 100}} {
		if got := x.At(pt.X, pt.Y); got != want {
			t.Fatalf("%v: %#x, want %#x", pt, got, want)
		}
	}
	if len(flushed) == 0 || flushed[0] != [2]int{0, 200 * x.Stride} {
		t.Fatalf("flushes %v", flushed)
	}

	// the console is paused: its text goes off screen
	before := bytes.Clone(x.Pix)
	con.Write([]byte("hello from the console\n"))
	if !bytes.Equal(before, x.Pix) {
		t.Fatal("console drew over the shown surface")
	}

	// Present stores only the rows asked for
	p[0], p[1], p[2] = 0, 0, 0
	p[4*320*50], p[4*320*50+1], p[4*320*50+2] = 0, 0, 0
	flushed = nil
	s.Present(ctx, image.Rect(0, 50, 320, 51))
	if x.At(0, 0) != want || x.At(0, 50) != x.Enc.RGB(0, 0, 0) {
		t.Fatalf("present: row 0 %#x, row 50 %#x", x.At(0, 0), x.At(0, 50))
	}
	if len(flushed) != 1 || flushed[0] != [2]int{50 * x.Stride, x.Stride} {
		t.Fatalf("present flushes %v", flushed)
	}

	// the surface ends: the console takes the screen back
	cancel()
	eventually(t, "console did not redraw after the surface ended", func() bool { return rgb(d, 0, 0) != [3]byte{0xff, 0x80, 0x10} })
}

func TestDisplayHistory(t *testing.T) {
	x, con := screen(t, 64, 32)
	d := (&xnufb.Screen{FB: x, Console: con}).Display()
	fill := func(ctx context.Context, r, g, b uint8) {
		s, err := d.NewSurface(ctx, 64, 32)
		if err != nil {
			t.Fatal(err)
		}
		p := s.Pix()
		for i := 0; i < len(p); i += 4 {
			p[i], p[i+1], p[i+2] = b, g, r
		}
		if err := d.Show(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	desk, endDesk := context.WithCancel(context.Background())
	defer endDesk()
	fill(desk, 0, 0, 0xff)
	app, endApp := context.WithCancel(context.Background())
	fill(app, 0xff, 0, 0)
	if x.At(5, 5) != x.Enc.RGB(0xff, 0, 0) {
		t.Fatal("app not shown")
	}
	endApp() // the desktop comes back, not the console
	eventually(t, "the desktop did not come back after the app", func() bool { return rgb(d, 5, 5) == [3]byte{0, 0, 0xff} })
	other := (&xnufb.Screen{FB: x}).Display()
	s, _ := other.NewSurface(desk, 1, 1)
	if d.Show(desk, s) == nil {
		t.Fatal("showed another display's surface")
	}
}
