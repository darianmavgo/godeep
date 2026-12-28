package gomiumgio

import (
	"image"
	"math"

	"github.com/darianmavgo/gomium/web/content"
)

// Place is where the window is, in pixels.
type Place struct {
	Screen, Free image.Rectangle // the screen it is on, and what the system's bars leave of that
	Window       image.Rectangle // with its borders
	Contents     image.Point     // the upper left corner of what Gomium draws
	More         bool            // there are other screens
}

// display is what the pages of w are told of it: as Chromium, in whole px at 100% zoom.
func (w *Tab) display() content.Display {
	v := w.win.view.Load()
	if w.opt.Place == nil || v == nil {
		return content.Display{}
	}
	at, ok := w.opt.Place()
	if !ok {
		return content.Display{}
	}
	area := func(r image.Rectangle) content.Area { // gfx::ScaleToEnclosingRect
		x, y := math.Floor(float64(r.Min.X)/v.dp), math.Floor(float64(r.Min.Y)/v.dp)
		return content.Area{X: x, Y: y, W: math.Ceil(float64(r.Max.X)/v.dp) - x, H: math.Ceil(float64(r.Max.Y)/v.dp) - y}
	}
	return content.Display{Screen: area(at.Screen), Free: area(at.Free), Window: area(at.Window), Ratio: v.dp, More: at.More,
		X: math.Floor(float64(at.Contents.X) / v.dp), Y: math.Floor(float64(at.Contents.Y+v.top) / v.dp)}
}
