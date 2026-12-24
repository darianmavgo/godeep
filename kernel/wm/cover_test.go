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
