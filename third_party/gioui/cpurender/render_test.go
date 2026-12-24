// SPDX-License-Identifier: Unlicense OR MIT

package cpurender

import (
	"image"
	"image/color"
	"math/rand/v2"
	"sync"
	"testing"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

var (
	red   = color.NRGBA{R: 0xff, A: 0xff}
	blue  = color.NRGBA{B: 0xff, A: 0xff}
	white = color.RGBA{0xff, 0xff, 0xff, 0xff}
)

func canvas(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		copy(img.Pix[i:], []byte{0xff, 0xff, 0xff, 0xff})
	}
	return img
}

func render(t *testing.T, w, h int, draw func(o *op.Ops)) *image.RGBA {
	t.Helper()
	var o op.Ops
	draw(&o)
	img := canvas(w, h)
	var r Renderer
	r.Render(img, &o)
	return img
}

func at(img *image.RGBA, x, y int) color.RGBA { return img.RGBAAt(x, y) }

func TestRect(t *testing.T) {
	img := render(t, 20, 20, func(o *op.Ops) {
		paint.FillShape(o, red, clip.Rect(image.Rect(5, 5, 15, 15)).Op())
	})
	if at(img, 5, 5) != (color.RGBA{0xff, 0, 0, 0xff}) || at(img, 14, 14) != (color.RGBA{0xff, 0, 0, 0xff}) {
		t.Errorf("inside: %v %v", at(img, 5, 5), at(img, 14, 14))
	}
	if at(img, 4, 5) != white || at(img, 15, 15) != white {
		t.Errorf("outside: %v %v", at(img, 4, 5), at(img, 15, 15))
	}
}

func TestOffsetAndNestedClip(t *testing.T) {
	img := render(t, 30, 30, func(o *op.Ops) {
		defer op.Offset(image.Pt(10, 10)).Push(o).Pop()
		defer clip.Rect(image.Rect(0, 0, 10, 10)).Push(o).Pop()
		paint.FillShape(o, blue, clip.Rect(image.Rect(5, 5, 20, 20)).Op()) // only 15..20 overlaps
	})
	if at(img, 15, 15) != (color.RGBA{0, 0, 0xff, 0xff}) || at(img, 19, 19) != (color.RGBA{0, 0, 0xff, 0xff}) {
		t.Errorf("overlap not painted: %v %v", at(img, 15, 15), at(img, 19, 19))
	}
	if at(img, 20, 20) != white || at(img, 14, 14) != white {
		t.Errorf("outside the intersection: %v %v", at(img, 20, 20), at(img, 14, 14))
	}
}

func TestRoundedRect(t *testing.T) {
	img := render(t, 40, 40, func(o *op.Ops) {
		paint.FillShape(o, red, clip.UniformRRect(image.Rect(0, 0, 40, 40), 15).Op(o))
	})
	if at(img, 20, 20) != (color.RGBA{0xff, 0, 0, 0xff}) {
		t.Errorf("center %v", at(img, 20, 20))
	}
	if at(img, 0, 0) != white {
		t.Errorf("corner should be outside the rounding: %v", at(img, 0, 0))
	}
	// somewhere on the arc is a blend: anti-aliased
	partial := false
	for x := 0; x < 15; x++ {
		if c := at(img, x, x); c.G > 0 && c.G < 0xff {
			partial = true
		}
	}
	if !partial {
		t.Error("no anti-aliased pixel on the corner's diagonal")
	}
}

func TestStroke(t *testing.T) {
	img := render(t, 40, 20, func(o *op.Ops) {
		var p clip.Path
		p.Begin(o)
		p.MoveTo(f32.Pt(5, 10))
		p.LineTo(f32.Pt(35, 10))
		paint.FillShape(o, blue, clip.Stroke{Path: p.End(), Width: 4}.Op())
	})
	if c := at(img, 20, 10); c.B != 0xff || c.R > 0x10 {
		t.Errorf("on the line %v", c)
	}
	if at(img, 20, 15) != white || at(img, 20, 4) != white {
		t.Error("stroke too wide")
	}
}

func TestOpacity(t *testing.T) {
	img := render(t, 10, 10, func(o *op.Ops) {
		defer paint.PushOpacity(o, 0.5).Pop()
		paint.FillShape(o, color.NRGBA{A: 0xff}, clip.Rect(image.Rect(0, 0, 10, 10)).Op())
	})
	if c := at(img, 5, 5); c.R < 0x70 || c.R > 0x90 {
		t.Errorf("50%% black over white = %v, want ~0x80", c)
	}
}

func TestLinearGradient(t *testing.T) {
	img := render(t, 100, 4, func(o *op.Ops) {
		paint.LinearGradientOp{Stop1: f32.Pt(0, 0), Color1: red, Stop2: f32.Pt(100, 0), Color2: blue}.Add(o)
		defer clip.Rect(image.Rect(0, 0, 100, 4)).Push(o).Pop()
		paint.PaintOp{}.Add(o)
	})
	l, m, r := at(img, 0, 2), at(img, 50, 2), at(img, 99, 2)
	if l.R < 0xf0 || r.B < 0xf0 || m.R < 0x60 || m.R > 0xa0 || m.B < 0x60 || m.B > 0xa0 {
		t.Errorf("gradient %v %v %v", l, m, r)
	}
}

func TestImage(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < len(src.Pix); i += 4 {
		copy(src.Pix[i:], []byte{0, 0xff, 0, 0xff})
	}
	img := render(t, 20, 20, func(o *op.Ops) {
		defer op.Offset(image.Pt(8, 8)).Push(o).Pop()
		paint.NewImageOp(src).Add(o)
		paint.PaintOp{}.Add(o)
	})
	if at(img, 9, 9) != (color.RGBA{0, 0xff, 0, 0xff}) {
		t.Errorf("image pixel %v", at(img, 9, 9))
	}
	if at(img, 12, 12) != white || at(img, 7, 7) != white {
		t.Errorf("image painted outside itself: %v %v", at(img, 12, 12), at(img, 7, 7))
	}
}

// frame lays out real Material widgets: a label and a button.
// The router makes the widgets enabled (with no input source Material
// draws them disabled, grey).
func frame(o *op.Ops, th *material.Theme, btn *widget.Clickable) {
	var router input.Router
	gtx := layout.Context{Ops: o, Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2},
		Constraints: layout.Exact(image.Pt(400, 160)), Source: router.Source()}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(material.H5(th, "godeep").Layout),
		layout.Rigid(material.Button(th, btn, "OK").Layout),
	)
}

func TestMaterialWidgets(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	var btn widget.Clickable
	img := render(t, 400, 160, func(o *op.Ops) { frame(o, th, &btn) })
	ink, accent := 0, 0
	for y := 0; y < 160; y++ {
		for x := 0; x < 400; x++ {
			c := at(img, x, y)
			if c.R < 0x80 && c.G < 0x80 && c.B < 0x80 {
				ink++ // the title's dark text
			}
			if c.B > 0xa0 && c.R < 0x80 {
				accent++ // the button's fill (Material's blue)
			}
		}
	}
	if ink < 100 || accent < 1000 {
		t.Errorf("text pixels %d, button pixels %d", ink, accent)
	}
}

// TestConcurrent: one Renderer per goroutine (a window each) draw at once.
func TestConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			th := material.NewTheme()
			th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
			var btn widget.Clickable
			var o op.Ops
			var r Renderer
			img := canvas(400, 160)
			for range 3 {
				o.Reset()
				frame(&o, th, &btn)
				r.Render(img, &o)
			}
		}()
	}
	wg.Wait()
}

// Strips of a picture drawn one by one, each without the paths that are
// outside it, come to the same as the picture drawn at once.
func TestStrips(t *testing.T) {
	const w, h = 300, 240
	r := rand.New(rand.NewPCG(5, 6))
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	for round := range 30 {
		var o op.Ops
		for range 12 {
			turn := f32.AffineId().Rotate(f32.Point{}, r.Float32()*6).Offset(f32.Pt(r.Float32()*w, r.Float32()*h))
			st := op.Affine(turn).Push(&o)
			box := image.Rect(r.IntN(40)-20, r.IntN(40)-20, 30+r.IntN(90), 30+r.IntN(50))
			c := color.NRGBA{R: uint8(r.IntN(256)), G: uint8(r.IntN(256)), A: 0xff}
			switch r.IntN(4) {
			case 0:
				paint.FillShape(&o, c, clip.Ellipse(box).Op(&o))
			case 1:
				paint.FillShape(&o, c, clip.Stroke{Path: clip.UniformRRect(box, 9).Path(&o), Width: 1 + 12*r.Float32()}.Op())
			case 2:
				var p clip.Path
				p.Begin(&o)
				p.MoveTo(f32.Pt(0, 0))
				p.LineTo(f32.Pt(r.Float32()*80, r.Float32()*80)) // a sharp corner, which a stroke makes longer
				p.LineTo(f32.Pt(r.Float32()*9, r.Float32()*9))
				paint.FillShape(&o, c, clip.Stroke{Path: p.End(), Width: 8}.Op())
			default:
				material.Body1(th, "Some text gy").Layout(layout.Context{Ops: &o, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(200, 100)}})
			}
			st.Pop()
		}
		whole := canvas(w, h)
		var re Renderer
		re.Render(whole, &o)
		parts := canvas(w, h)
		for y := 0; y < h; {
			n := min(h-y, 1+r.IntN(30))
			re.Render(parts.SubImage(image.Rect(0, y, w, y+n)).(*image.RGBA), &o)
			y += n
		}
		for i := range whole.Pix {
			if d := int(whole.Pix[i]) - int(parts.Pix[i]); d > 2 || d < -2 {
				t.Fatalf("round %d: at %d, %d there is %d in strips, %d at once", round, i/4%w, i/4/w, parts.Pix[i], whole.Pix[i])
			}
		}
	}
}
