package gioapp

import (
	"image"
	"image/color"
	"math/rand/v2"
	"testing"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	giouitext "gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// shape is something a frame can hold; frames change a few of them.
type shape struct {
	kind int
	at   image.Point
	size image.Point
	c    color.NRGBA
	text string
	img  paint.ImageOp
	pix  *image.RGBA // of img
}

// repaint changes some of the picture's pixels, and says which.
func (s *shape) repaint(r *rand.Rand) {
	var parts []image.Rectangle
	for range 1 + r.IntN(3) {
		a, b := image.Pt(r.IntN(s.size.X), r.IntN(s.size.Y)), image.Pt(r.IntN(s.size.X), r.IntN(s.size.Y))
		part := image.Rectangle{Min: a, Max: b}.Canon()
		for y := part.Min.Y; y < part.Max.Y; y++ {
			for x := part.Min.X; x < part.Max.X; x++ {
				s.pix.SetRGBA(x, y, color.RGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), 9, 0xff})
			}
		}
		parts = append(parts, part)
	}
	s.img = s.img.Changed(parts...)
}

func randomShape(r *rand.Rand, b image.Point) shape {
	s := shape{kind: r.IntN(8), at: image.Pt(r.IntN(b.X)-40, r.IntN(b.Y)-20), size: image.Pt(8+r.IntN(b.X/2), 8+r.IntN(b.Y/3)),
		c: color.NRGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(55 + r.IntN(201))}}
	for range 3 + r.IntN(20) {
		s.text += string(rune('a' + r.IntN(26)))
	}
	img := image.NewRGBA(image.Rect(0, 0, s.size.X, s.size.Y))
	for i := range img.Pix {
		img.Pix[i] = 0xff
		if i%4 != 3 || r.IntN(40) == 0 {
			img.Pix[i] = uint8(r.IntN(256))
		}
	}
	for i := 0; i < len(img.Pix); i += 4 {
		for j := range 3 {
			img.Pix[i+j] = min(img.Pix[i+j], img.Pix[i+3])
		}
	}
	s.img, s.pix = paint.NewImageOp(img), img
	return s
}

func (s shape) add(gtx layout.Context, th *material.Theme) {
	defer op.Offset(s.at).Push(gtx.Ops).Pop()
	o := gtx.Ops
	box := image.Rectangle{Max: s.size}
	switch s.kind {
	case 0:
		paint.FillShape(o, s.c, clip.Rect(box).Op())
	case 1:
		paint.FillShape(o, s.c, clip.UniformRRect(box, 7).Op(o))
	case 2:
		paint.FillShape(o, s.c, clip.Stroke{Path: clip.UniformRRect(box, 9).Path(o), Width: 3}.Op())
	case 3:
		defer clip.Rect(box).Push(o).Pop()
		s.img.Add(o)
		paint.PaintOp{}.Add(o)
	case 4:
		defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(1.3, .7))).Push(o).Pop()
		s.img.Add(o)
		paint.PaintOp{}.Add(o)
	case 5:
		defer clip.Ellipse(box).Push(o).Pop()
		paint.LinearGradientOp{Stop2: f32.Pt(float32(s.size.X), 9), Color1: s.c, Color2: color.NRGBA{A: 0xff}}.Add(o)
		paint.PaintOp{}.Add(o)
	default:
		gtx.Constraints = layout.Constraints{Max: image.Pt(1000, 100)}
		l := material.Label(th, 17, s.text)
		l.Color = s.c
		if s.kind == 7 {
			defer paint.PushOpacity(o, .6).Pop()
		}
		l.Layout(gtx)
	}
}

// Drawing only what a frame changes comes to the same pixels as drawing all
// of it, and the box it returns holds all that is different.
func TestPainterLikeAFullDraw(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = giouitext.NewShaper(giouitext.NoSystemFonts(), giouitext.WithCollection(gofont.Collection()))
	r := rand.New(rand.NewPCG(rand.Uint64(), 1))
	b := image.Rect(0, 0, 700+r.IntN(2), 500)
	stride := 4 * b.Dx()
	pix, was := make([]byte, stride*b.Dy()), make([]byte, stride*b.Dy())
	var shapes []shape
	for range 12 {
		shapes = append(shapes, randomShape(r, b.Max))
	}
	var p painter
	var ops op.Ops
	small := 0
	for frame := range 40 {
		for range r.IntN(3) {
			i := r.IntN(len(shapes))
			switch r.IntN(6) {
			case 0:
				shapes[i] = randomShape(r, b.Max)
			case 1:
				if len(shapes) > 1 { // r.IntN(0) panics
					shapes = append(shapes[:i], shapes[i+1:]...)
				}
			case 2:
				shapes = append(shapes[:i], append([]shape{randomShape(r, b.Max)}, shapes[i:]...)...)
			case 3:
				shapes[i].at.X += 3
			default:
				for i := range shapes {
					if shapes[i].kind == 3 || shapes[i].kind == 4 {
						shapes[i].repaint(r)
						break
					}
				}
			}
		}
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(b.Size())}
		for _, s := range shapes {
			s.add(gtx, th)
		}
		copy(was, pix)
		d := p.draw(pix, stride, b, &ops)
		var whole painter
		want := make([]byte, len(pix))
		whole.draw(want, stride, b, &ops)
		if frame > 0 && d.Box().Dx()*d.Box().Dy() < b.Dx()*b.Dy()/2 {
			small++
		}
		for i := range pix {
			at := image.Pt(i%stride/4, i/stride)
			if diff := int(pix[i]) - int(want[i]); diff > 2 || diff < -2 {
				t.Fatalf("frame %d: %v is %d, drawn whole %d (changed %v)", frame, at, pix[i], want[i], d)
			}
			if pix[i] != was[i] && !d.Overlaps(image.Rectangle{Min: at, Max: at.Add(image.Pt(1, 1))}) {
				t.Fatalf("frame %d: %v changed outside %v", frame, at, d)
			}
		}
		if again := p.draw(pix, stride, b, &ops); !again.Empty() {
			t.Fatalf("frame %d: the same frame again changed %v", frame, again)
		}
	}
	if small == 0 {
		t.Error("every frame changed most of the window")
	}
}

// A frame of a browser at the size of the Mac's panel: a page's picture and
// bars with text. blink changes a caret, page all of the picture.
func BenchmarkFrame(b *testing.B) {
	th := material.NewTheme()
	th.Shaper = giouitext.NewShaper(giouitext.NoSystemFonts(), giouitext.WithCollection(gofont.Collection()))
	box := image.Rect(0, 0, 3456, 2160)
	pix := make([]byte, 4*box.Dx()*box.Dy())
	page := image.NewRGBA(box)
	for i := range page.Pix {
		page.Pix[i] = 0xff
	}
	img := paint.NewImageOp(page)
	for _, name := range []string{"same", "blink", "page"} {
		b.Run(name, func(b *testing.B) {
			var p painter
			var ops op.Ops
			for i := range b.N + 1 {
				if i == 1 {
					b.ResetTimer()
				}
				ops.Reset()
				gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Exact(box.Size())}
				if name == "page" {
					page.Pix[4*(1000*3456+1000)] = byte(i)
					img = paint.NewImageOp(page)
				}
				img.Add(&ops)
				paint.PaintOp{}.Add(&ops)
				paint.FillShape(&ops, color.NRGBA{R: 40, G: 40, B: 40, A: 255}, clip.Rect{Max: image.Pt(3456, 160)}.Op())
				material.Body1(th, "https://example.com/a/page of text").Layout(gtx)
				if name == "blink" && i%2 == 0 {
					paint.FillShape(&ops, color.NRGBA{A: 255}, clip.Rect(image.Rect(500, 500, 504, 540)).Op())
				}
				p.draw(pix, 4*box.Dx(), box, &ops)
			}
		})
	}
}
