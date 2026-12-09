package sh

import (
	"image"
	"image/png"
	"os"
	"testing"

	"gioui.org/cpurender"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/kernel/wm"
)

// TestGioDemoFrame lays out and draws the Gio demo on the CPU in the
// Omarchy style's colors (no window: pure layout and rasterizing). With
// GIODEMO_PNG=file it also writes the frame out to look at.
func TestGioDemoFrame(t *testing.T) {
	th, err := wm.Omarchy(2)
	if err != nil {
		t.Fatal(err)
	}
	var mono, bold []byte
	if f := os.Getenv("GIODEMO_FONT"); f != "" {
		mono, _ = os.ReadFile(f)
	}
	d := &gioDemo{th: gioTheme(th, mono, bold)}
	var router input.Router
	var ops op.Ops
	img := image.NewRGBA(image.Rect(0, 0, 1200, 700))
	gtx := layout.Context{Ops: &ops, Source: router.Source(), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2},
		Constraints: layout.Exact(img.Rect.Size())}
	d.frame(gtx)
	var r cpurender.Renderer
	r.Render(img, &ops)
	bg := img.RGBAAt(5, 5)
	if bg.R != th.Background.R || bg.G != th.Background.G || bg.B != th.Background.B {
		t.Errorf("background %v, want the theme's %v", bg, th.Background)
	}
	accent := 0
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] == th.BarAccent.R && img.Pix[i+1] == th.BarAccent.G && img.Pix[i+2] == th.BarAccent.B {
			accent++
		}
	}
	if accent < 5000 {
		t.Errorf("button in the accent color: %d pixels", accent)
	}
	if out := os.Getenv("GIODEMO_PNG"); out != "" {
		f, _ := os.Create(out)
		png.Encode(f, img)
		f.Close()
	}
}

// TestGioDemoEsc: Esc closes the demo, also while its text field has the
// keyboard focus, and only once; other keys don't.
func TestGioDemoEsc(t *testing.T) {
	th, err := wm.Omarchy(2)
	if err != nil {
		t.Fatal(err)
	}
	closes := 0
	d := &gioDemo{th: gioTheme(th, nil, nil), close: func() { closes++ }}
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		d.frame(layout.Context{Ops: &ops, Source: router.Source(), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2},
			Constraints: layout.Exact(image.Pt(1200, 700))})
		router.Frame(&ops)
	}
	frame()
	gtx := layout.Context{Source: router.Source()}
	gtx.Execute(key.FocusCmd{Tag: &d.field}) // the text field has the keyboard
	frame()
	if !router.Source().Focused(&d.field) {
		t.Fatal("the text field didn't take the focus")
	}
	router.Queue(key.Event{Name: "A", State: key.Press})
	frame()
	if closes != 0 {
		t.Fatal("a letter closed the demo")
	}
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
	frame()
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame()
	if closes != 1 || !d.closed {
		t.Fatalf("Esc: closed %d times, closed=%v", closes, d.closed)
	}
}
