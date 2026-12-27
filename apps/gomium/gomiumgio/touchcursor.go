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
)

// The cursor of a mouse that is a finger, on a device that the developer tools emulate:
// Chromium 162's pictures (content/browser/resources/devtools).
var (
	//go:embed pics/devtools_touch_cursor.png
	touchCursorPNG []byte
	//go:embed pics/devtools_touch_cursor_2x.png
	touchCursor2PNG []byte

	touchCursors = sync.OnceValue(func() (ops [2]paint.ImageOp) {
		for i, data := range [2][]byte{touchCursorPNG, touchCursor2PNG} {
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				panic("gomium: the touch cursor: " + err.Error()) // it is a part of the program
			}
			ops[i] = paint.NewImageOp(img)
		}
		return ops
	})
)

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
	dp, own, pic := gtx.Metric.PxPerDp, float32(1), touchCursors()[0]
	if dp != 1 {
		own, pic = 2, touchCursors()[1]
	}
	half := func(v int) float32 { return float32(math.Floor(float64(v)/2)) * dp / own }
	at := f32.Pt(m.at.X-half(pic.Size().X), m.at.Y-half(pic.Size().Y))
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(dp/own, dp/own)).Offset(at)).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: pic.Size()}).Push(gtx.Ops).Pop()
	pic.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
