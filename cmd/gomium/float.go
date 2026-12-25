package gomium

import (
	"runtime"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"

	"godeep/apps/gomium/gomiumgio"
)

// float opens the small window of a video. The page's own window keeps the
// program going: without that there is no page.
func (b *browser) float(w *gomiumgio.Floating) {
	win := new(app.Window)
	width, height := w.Size()
	minW, minH := w.MinSize()
	maxW, maxH := w.MaxSize()
	win.Option(app.Title(w.Title()), app.Decorated(false), app.TopMost(true), app.Aside(w.Shape()),
		app.Size(width, height), app.MinSize(minW, minH), app.MaxSize(maxW, maxH))
	w.Light = true // Gio on a graphics card
	if runtime.GOOS == "windows" {
		w.Minimize = func() { win.Option(app.Minimized.Option()) }
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-w.Wake():
				if w.Gone() {
					win.Perform(system.ActionClose)
				} else {
					win.Invalidate()
				}
			case <-done:
				return
			}
		}
	}()
	go func() {
		defer w.Closed()
		defer close(done)
		var ops op.Ops
		for {
			switch e := win.Event().(type) {
			case app.DestroyEvent:
				return
			case app.FrameEvent:
				if w.Gone() {
					win.Perform(system.ActionClose)
				}
				w.Frame(app.NewContext(&ops, e))
				e.Frame(&ops)
			}
		}
	}()
}
