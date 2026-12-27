package wm

import (
	"context"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"testing"
)

// scene is a manager with two overlapping windows, one of them smaller than
// its frame, drawing in its own offscreen buffer.
func scene(rad, titleH int, size image.Point) (*Manager, *Window) {
	m := New(nil)
	m.size = size
	m.screen = newSceneSurface(size)
	m.th.CornerRadius, m.th.TitleH, m.th.BorderW, m.th.ShadowOff = rad, titleH, 3, 6
	m.th.Background, m.th.Background2 = color.RGBA{10, 20, 30, 255}, color.RGBA{200, 90, 60, 255}
	m.th.BorderFocus, m.th.BorderFocus2 = color.RGBA{250, 200, 0, 255}, color.RGBA{0, 100, 250, 255}
	m.th.ContentBG = color.RGBA{7, 8, 9, 255}
	add := func(at image.Point, w, h int) *Window {
		win := &Window{m: m, title: "w", w: w, h: h, at: at, floating: true, pix: make([]byte, 4*w*h), shown: make([]byte, 4*w*h)}
		for i := range win.shown {
			win.shown[i] = byte(i*7+w) | 1
		}
		m.wins = append(m.wins, win)
		return win
	}
	add(image.Pt(size.X/20, size.Y/8), size.X/2, size.Y/2)
	top := add(image.Pt(size.X/4, size.Y/5), size.X*5/9, size.Y/2)
	m.focus = top
	return m, top
}

// Whatever was on the scene before, everything damaged is painted again.
func TestNothingIsLeftUnpainted(t *testing.T) {
	for _, rad := range []int{0, 12} {
		for _, title := range []int{0, 24} {
			m, top := scene(rad, title, image.Pt(640, 400))
			m.damage = m.screen.Bounds()
			m.flush()
			want := append([]byte(nil), m.screen.Pix()...)
			t.Log(fmt.Sprintf("radius %d, title %d: %#x", rad, title, crc32.ChecksumIEEE(want)))
			for _, r := range []image.Rectangle{m.screen.Bounds(), top.content(), top.outer(), image.Rect(200, 100, 420, 390), image.Rect(100, 60, 101, 350)} {
				pix := m.screen.Pix()
				for y := r.Min.Y; y < r.Max.Y; y++ {
					for x := 4 * r.Min.X; x < 4*r.Max.X; x++ {
						pix[y*m.screen.Stride()+x] = 0xa5
					}
				}
				m.damage = r
				m.flush()
				if string(pix) != string(want) {
					t.Errorf("radius %d, title %d: painting %v again gives another picture", rad, title, r)
					copy(pix, want)
				}
			}
		}
	}
}

// Windows that draw in several places have those drawn, and nothing between.
func TestFarAreasAreDrawnApart(t *testing.T) {
	m, top := scene(12, 24, image.Pt(1600, 1000))
	m.damage = m.screen.Bounds()
	m.flush()
	pix, stride := m.screen.Pix(), m.screen.Stride()
	at := top.content().Min
	caret, spinner := image.Rect(5, 5, 7, 45), image.Rect(700, 400, 760, 460)
	for _, r := range []image.Rectangle{caret, spinner} {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := 4 * r.Min.X; x < 4*r.Max.X; x++ {
				top.shown[4*top.w*y+x] ^= 0x55
			}
		}
		m.drawn.Add(r.Add(at))
	}
	between := image.Pt(300, 200).Add(at)
	i := between.Y*stride + 4*between.X
	was := pix[i]
	pix[i] ^= 0xff
	m.flush()
	if pix[i] == was {
		t.Error("what is between them was drawn")
	}
	pix[i] = was
	got := append([]byte(nil), pix...)
	m.damage = m.screen.Bounds()
	m.flush()
	if string(got) != string(pix) {
		t.Error("the areas alone give another picture than all of it")
	}
}

func TestRoundedShadowAndSideEdges(t *testing.T) {
	m := New(nil)
	m.size = image.Pt(400, 300)
	m.screen = newSceneSurface(m.size)
	bg := color.RGBA{0x10, 0x20, 0x30, 0xff}
	shadow := color.RGBA{0x04, 0x05, 0x06, 0xff}
	border := color.RGBA{0x00, 0xbc, 0xd7, 0xff}
	m.th = &Theme{
		Background:   bg,
		Background2:  bg,
		BorderFocus:  border,
		BorderIdle:   border,
		TitleFocus:   color.RGBA{0x23, 0x24, 0x27, 0xff},
		TitleIdle:    color.RGBA{0x23, 0x24, 0x27, 0xff},
		ContentBG:    color.RGBA{0x2b, 0x2d, 0x31, 0xff},
		Shadow:       shadow,
		ShadowOff:    8,
		CornerRadius: 20,
		BorderW:      4,
		TitleH:       32,
		Scale:        2,
	}
	w := &Window{m: m, title: "test", w: 200, h: 140, at: image.Pt(60, 70), floating: true,
		pix: make([]byte, 4*200*140), shown: make([]byte, 4*200*140)}
	for i := 0; i < len(w.shown); i += 4 {
		w.shown[i], w.shown[i+1], w.shown[i+2], w.shown[i+3] = 0x31, 0x2d, 0x2b, 0xff
	}
	m.wins = []*Window{w}
	m.focus = w
	m.damage = m.screen.Bounds()
	m.flush()

	pxAt := func(x, y int) color.RGBA {
		p := m.screen.Pix()[y*m.screen.Stride()+4*x:]
		return color.RGBA{R: p[2], G: p[1], B: p[0], A: 0xff}
	}
	f := w.frame()
	s := f.Add(image.Pt(m.th.ShadowOff, m.th.ShadowOff))

	// Top-right corner of shadow rectangle must remain desktop background (rounded, not square).
	if got := pxAt(s.Max.X-1, s.Min.Y); got != bg {
		t.Fatalf("shadow top-right (%d,%d) = %v, want background %v (square shadow protrusion)", s.Max.X-1, s.Min.Y, got, bg)
	}
	// Bottom-left corner of shadow rectangle must remain desktop background (rounded, not square).
	if got := pxAt(s.Min.X, s.Max.Y-1); got != bg {
		t.Fatalf("shadow bottom-left (%d,%d) = %v, want background %v (square shadow protrusion)", s.Min.X, s.Max.Y-1, got, bg)
	}
	// Pixel just outside the rounded bottom-right window corner (still inside f's bbox and inside s)
	// must be shadow, NOT unpainted background gap.
	if got := pxAt(f.Max.X-2, f.Max.Y-2); got != shadow {
		t.Fatalf("bottom-right corner shadow gap at (%d,%d) = %v, want shadow %v", f.Max.X-2, f.Max.Y-2, got, shadow)
	}

	// Borderless rounded window must not leak border color at corners.
	m.th.BorderW = 0
	m.th.ShadowOff = 0
	m.damage = m.screen.Bounds()
	m.flush()
	f = w.frame()
	for y := f.Min.Y; y < f.Min.Y+m.th.CornerRadius; y++ {
		for x := f.Min.X; x < f.Min.X+m.th.CornerRadius; x++ {
			if got := pxAt(x, y); got == border {
				t.Fatalf("borderless window leaked border color %v at (%d,%d)", got, x, y)
			}
		}
	}
}

// A film in a window: 1080p on the Mac's panel.
func BenchmarkWindowPresent(b *testing.B) {
	for _, rad := range []int{0, 12} {
		b.Run(fmt.Sprintf("radius%d", rad), func(b *testing.B) {
			m, top := scene(rad, 24, image.Pt(3456, 2234))
			m.ctx = context.Background()
			for b.Loop() {
				m.damage = top.content()
				m.flush()
			}
		})
	}
}
