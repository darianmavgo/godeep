package app

import "image"

// Place is where a window is, in pixels.
type Place struct {
	Screen   image.Rectangle // the monitor it is on, or most of it
	Free     image.Rectangle // that without the taskbar
	Window   image.Rectangle // with its borders
	Contents image.Point     // the upper left corner of what the program draws
	More     bool            // there are other monitors
}

// placer is a driver that knows it. Its answer must not need the window's thread.
type placer interface{ place() (Place, bool) }

// Place tells where the window is now. It reports false where that isn't known.
func (w *Window) Place() (Place, bool) {
	if p, ok := w.driver.(placer); ok {
		return p.place()
	}
	return Place{}, false
}
