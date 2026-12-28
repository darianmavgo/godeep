package gomium

import (
	"errors"
	"image"
	"math"
	"runtime"

	"gioui.org/app"
	"gioui.org/layout"
	"gioui.org/unit"

	"godeep/apps/gomium/gomiumgio"
)

// hostFrame is what a host's window has around the pages. The window's own
// goroutine owns it.
type hostFrame struct {
	win     *app.Window
	mode    app.WindowMode
	before  app.WindowMode // the full screen
	focused bool
	size    image.Point // without the system's borders
	dp      float64     // pixels for each
	strip   *gomiumgio.Frame
}

// ownFrame takes the system's title bar away where the tab strip can be the
// top of the window, as in Chromium.
func ownFrame(win *app.Window) *hostFrame {
	f := &hostFrame{win: win, focused: true}
	switch runtime.GOOS {
	case "windows":
		win.Option(app.Decorated(false))
		f.strip = &gomiumgio.Frame{
			Buttons:   true,
			Maximized: func() bool { return f.mode == app.Maximized },
			Active:    func() bool { return f.focused },
			Minimize:  func() { win.Option(app.Minimized.Option()) },
			Maximize: func() {
				if f.mode == app.Maximized {
					win.Option(app.Windowed.Option())
				} else {
					win.Option(app.Maximized.Option())
				}
			},
		}
	case "darwin":
		// The system's three buttons stay, over the strip.
		win.Option(app.Decorated(false), app.SystemButtons(gomiumgio.StripHeight))
		f.strip = &gomiumgio.Frame{
			Room: func(gtx layout.Context) (left, right int) {
				if f.mode == app.Fullscreen {
					return 0, 0
				}
				return gtx.Dp(macButtons), 0
			},
			Active: func() bool { return f.focused },
		}
	}
	return f
}

// macButtons is how far the three buttons of a Mac window reach into the
// strip, with the room right of them (browser_frame_view_mac.mm).
const macButtons = unit.Dp(80)

func (f *hostFrame) configured(c app.Config) {
	if f.mode != c.Mode || f.focused != c.Focused {
		f.win.Invalidate()
	}
	f.mode, f.focused, f.size = c.Mode, c.Focused, c.Size
}

// shape has clients from outside see and change how large the window is.
func (f *hostFrame) shape() *gomiumgio.Shape {
	names := map[app.WindowMode]string{app.Maximized: "maximized", app.Minimized: "minimized", app.Fullscreen: "fullscreen"}
	return &gomiumgio.Shape{
		Mode: func() string { return names[f.mode] },
		SetMode: func(mode string) {
			for m, name := range names {
				if name == mode {
					f.win.Option(m.Option())
					return
				}
			}
			f.win.Option(app.Windowed.Option())
		},
		Put: func(at image.Rectangle) error {
			p, ok := f.win.Place()
			if !ok || f.dp <= 0 || f.size == (image.Point{}) {
				return errors.New("The window has no place yet")
			}
			px := func(v int) int { return int(math.Round(float64(v) * f.dp)) }
			if x, y := px(at.Min.X)-p.Window.Min.X, px(at.Min.Y)-p.Window.Min.Y; max(x, -x, y, -y) > int(f.dp)+1 {
				return errors.New("Gomium can't move a window on the screen yet")
			}
			w, h := float64(px(at.Dx())-p.Window.Dx()+f.size.X), float64(px(at.Dy())-p.Window.Dy()+f.size.Y)
			f.win.Option(app.Size(unit.Dp(max(w/f.dp, 1)), unit.Dp(max(h/f.dp, 1))))
			return nil
		},
	}
}

func (f *hostFrame) isFull() bool { return f.mode == app.Fullscreen }

func (f *hostFrame) setFull(on bool) {
	if on == f.isFull() {
		return
	}
	if on {
		f.before = f.mode
		f.win.Option(app.Fullscreen.Option())
		return
	}
	f.win.Option(f.before.Option())
}
