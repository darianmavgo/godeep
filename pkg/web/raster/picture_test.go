package skia

import (
	"bytes"
	"image"
	"image/color"
	"runtime"
	"sync"
	"testing"
	"weak"
)

func gradient(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), uint8(x + y), 255})
		}
	}
	return m
}

// A picture looks the same painted from its copy as painted the first time.
func TestPictureCopyLooksTheSame(t *testing.T) {
	for _, src := range []image.Point{{200, 120}, {90, 50}, {90, 160}} {
		for _, cover := range []bool{false, true} {
			for _, radius := range []float64{0, 9} {
				raw := gradient(src.X, src.Y)
				pic := NewPicture(raw)
				r := image.Rect(-10, 5, 80, 55)
				paint := func(img image.Image) []byte {
					dst := image.NewNRGBA(image.Rect(0, 0, 70, 40))
					DrawImageStyled(dst, r, img, Corners(radius, radius, radius, radius), cover)
					return dst.Pix
				}
				want := paint(raw)
				for i := range 4 {
					got := paint(pic)
					for j := range got {
						if d := int(got[j]) - int(want[j]); d < -1 || d > 1 {
							t.Fatalf("%v cover %v radius %v, paint %d: byte %d is %d, want %d", src, cover, radius, i, j, got[j], want[j])
						}
					}
				}
				if pic.(*Picture).copy == nil {
					t.Errorf("%v: no copy was kept", src)
				}
			}
		}
	}
}

// The copies together stay within their limit, and go with their pictures.
func TestPictureCopiesAreBounded(t *testing.T) {
	size := image.Pt(1000, 1000)
	var pics []*Picture
	held := func() (n int) {
		for _, p := range pics {
			p.mu.Lock()
			if p.copy != nil {
				n += len(p.copy.Pix)
			}
			p.mu.Unlock()
		}
		return n
	}
	for range 40 {
		p := NewPicture(gradient(20, 20)).(*Picture)
		pics = append(pics, p)
		p.scaled(size, false)
		a := p.scaled(size, false)
		if b := p.scaled(size, false); a == nil || !bytes.Equal(a.Pix[:64], b.Pix[:64]) {
			t.Fatal("no copy")
		}
		if n := held(); n > maxCopies {
			t.Fatalf("%d pictures hold %d bytes", len(pics), n)
		}
	}
	if pics[0].copy != nil || pics[39].copy == nil {
		t.Error("the oldest copy was kept, or the newest was not")
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 8 {
				p := pics[(i*5+j)%len(pics)]
				p.scaled(size, false)
				p.scaled(size, false)
			}
		})
	}
	wg.Wait()
	last := weak.Make(pics[39])
	pics = nil
	runtime.GC()
	if last.Value() != nil {
		t.Error("a picture nobody shows is kept")
	}
}
