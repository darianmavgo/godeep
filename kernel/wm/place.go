package wm

import (
	"context"
	"image"
)

// Place is where a window is, in pixels of the scene.
type Place struct {
	Screen   image.Rectangle // the screen it is on
	Free     image.Rectangle // that without the bar
	Window   image.Rectangle // with border and title bar
	Contents image.Point     // the upper left corner of its contents
	More     bool            // there is another screen
}

// Place tells where the window is now.
func (w *Window) Place(ctx context.Context) (p Place, err error) {
	err = w.m.do(ctx, func() { p = w.placeNow() })
	return p, err
}

func (w *Window) placeNow() Place {
	return Place{Screen: w.m.outRect(w.ws), Free: w.m.workRect(w.ws), Window: w.frame(), Contents: w.content().Min, More: w.m.mon != nil}
}
