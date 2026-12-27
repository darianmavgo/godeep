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
	at := w.Place()
	win.Option(app.Title("DevTools"), app.Size(at.Width, at.Height), app.At(at.At))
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
			case app.ConfigEvent: // it has moved, too
				if e.Config.Focused {
					w.Active()
				}
				if p, ok := win.Place(); ok && (e.Config.Mode == app.Windowed || e.Config.Mode == app.Maximized) {
					w.Moved(p.Window.Min, e.Config.Mode == app.Maximized)
				}
			case app.FrameEvent:
				if at.Maximized { // now that it has the size that it goes back to
					at.Maximized = false
					win.Perform(system.ActionMaximize)
				}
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
