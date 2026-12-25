package gomium

import (
	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"

	"godeep/apps/gomium/gomiumgio"
)

// tools opens a window with developer tools. As with float, it is the page's own
// window that keeps the program going.
func (b *browser) tools(w *gomiumgio.ToolsWindow) {
	win := new(app.Window)
	width, height := w.Size()
	win.Option(app.Title("DevTools"), app.Size(width, height))
	w.Raise = func() { win.Perform(system.ActionRaise) }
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
		title := ""
		for {
			switch e := win.Event().(type) {
			case app.DestroyEvent:
				return
			case app.FrameEvent:
				if w.Gone() {
					win.Perform(system.ActionClose)
				} else if t := w.Title(); t != title {
					title = t
					win.Option(app.Title(t))
				}
				w.Frame(app.NewContext(&ops, e))
				e.Frame(&ops)
			}
		}
	}()
}
