package gomiumgio

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"math"
	"sync"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/darianmavgo/gomium/web/content"
)

// The cursor of a mouse that is a finger, or two with Shift held, on a device that the developer tools emulate:
// Chromium 162's pictures (content/browser/resources/devtools).
var (
	//go:embed pics/devtools_touch_cursor.png
	touchCursorPNG []byte
	//go:embed pics/devtools_touch_cursor_2x.png
	touchCursor2PNG []byte
	//go:embed pics/devtools_pinch_cursor.png
	pinchCursorPNG []byte
	//go:embed pics/devtools_pinch_cursor_2x.png
	pinchCursor2PNG []byte

	touchCursors = sync.OnceValue(func() (ops [4]paint.ImageOp) {
		for i, data := range [4][]byte{touchCursorPNG, touchCursor2PNG, pinchCursorPNG, pinchCursor2PNG} {
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				panic("gomium: the touch cursor: " + err.Error()) // it is a part of the program
			}
			ops[i] = paint.NewImageOp(img)
		}
		return ops
	})
)

// glass is where at, in the window, is on such a device, for the page: nil without one.
func (w *Tab) glass(at f32.Point) *content.Glass {
	if d := w.device.Load(); d == nil || !d.Mouse || w.web.ownScale <= 0 {
		return nil
	}
	return &content.Glass{X: float64(at.X), Y: float64(at.Y), Zoom: w.web.ownScale}
}

// touchCursor draws that cursor over the page, whose place is all of gtx, instead of the
// system's: a window has only those that the system knows.
func (w *Tab) touchCursor(gtx layout.Context) {
	d, m := w.device.Load(), &w.web.mouse
	if d == nil || !d.Mouse || !m.in || w.deaf() {
		return
	}
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	pointer.CursorNone.Add(gtx.Ops)
	fingers := 0
	if m.held.Shift {
		fingers = 2
	}
	dp, own, pic := gtx.Metric.PxPerDp, float32(1), touchCursors()[fingers]
	if dp != 1 {
		own, pic = 2, touchCursors()[fingers+1]
	}
	half := func(v int) float32 { return float32(math.Floor(float64(v)/2)) * dp / own }
	at := f32.Pt(m.at.X-half(pic.Size().X), m.at.Y-half(pic.Size().Y))
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(dp/own, dp/own)).Offset(at)).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: pic.Size()}).Push(gtx.Ops).Pop()
	pic.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
