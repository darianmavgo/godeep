package content

import (
	"math"

	"github.com/darianmavgo/gomium/web/dom"
)

// Display is the screen that a page's window is on, and where the window is on it, in
// CSS pixels at 100% zoom, which the page's own zoom doesn't change.
type Display struct {
	Screen, Free Area    // the whole screen, and what the system's bars leave of it
	Window       Area    // with its borders
	X, Y         float64 // where the page begins
	Ratio        float64 // pixels of the screen for one of these
	More         bool    // there are other screens
}

// Area is a rectangle.
type Area struct{ X, Y, W, H float64 }

// shownBy is the page that a frame's page is in.
type shownBy struct {
	page *Page
	at   *dom.Node
}

// lookAround brings what the page's window is up to date: if the page is in a frame, the
// page around it may have changed the frame's size since its last layout.
func (p *Page) lookAround() {
	if out := p.shownBy.page; out != nil && !out.fitting && (out.stylesDirty || out.boxDirty || out.lastBox == nil) && out.frames[p.shownBy.at] != nil {
		out.ensureBox()
	}
}

// findDisplay asks the window where it is, and reports whether the size of the screen is
// another than before.
func (p *Page) findDisplay() (changed bool) {
	if p.where == nil && !p.emu.metrics() {
		return false
	}
	was, now := p.display.Screen, Display{}
	if p.where != nil {
		now = p.where()
	}
	if p.emu.metrics() {
		now = p.onDeviceDisplay(now)
	}
	if now.Screen.W <= 0 { // the window is about to close, or not there yet
		return false
	}
	p.display = now
	return was.W != p.display.Screen.W || was.H != p.display.Screen.H
}

// displayForScripts is what window.screen and the window's place are made from; nil: not known.
func (p *Page) displayForScripts() any {
	if p.findDisplay() {
		p.stylesDirty = true
	}
	d := p.display
	if d.Screen.W <= 0 {
		return nil
	}
	return []any{d.Screen.W, d.Screen.H, d.Free.X, d.Free.Y, d.Free.W, d.Free.H, d.Window.X, d.Window.Y, d.Window.W, d.Window.H, d.More}
}

// Place is where the window of p is on the screen, and how large.
func (p *Page) Place() Area {
	p.findDisplay()
	if d := p.display; d.Screen.W > 0 {
		return d.Window
	}
	return Area{W: p.viewportW, H: p.viewportH}
}

// onScreen is where the mouse at the point (x, y) of the page's window is on the screen.
func (p *Page) onScreen(x, y float64) (sx, sy float64) {
	sx, sy = p.fingerOnScreen(x, y)
	return math.Floor(sx), math.Floor(sy)
}

// fingerOnScreen is that for a finger, which can be between pixels.
func (p *Page) fingerOnScreen(x, y float64) (sx, sy float64) {
	if out := p.shownBy.page; out != nil {
		if fx, fy, _, _ := out.frameRect(p.shownBy.at); true {
			return out.fingerOnScreen(fx-out.scrollX+x, fy-out.scrollY+y)
		}
	}
	if p.onDevice() && p.emu.fit.scale > 0 { // Chromium counts from what the device shows
		x, y = (x-p.spot.x)*p.emu.fit.scale, (y-p.spot.y)*p.emu.fit.scale
	}
	zoom := 1.0
	if p.display.Ratio > 0 {
		zoom = p.PixelRatio() / p.display.Ratio
	}
	return p.display.X + x*zoom, p.display.Y + y*zoom
}

// whereFrame is Options.Where for a frame in p. Without a window, p is the whole screen.
func (p *Page) whereFrame() func() Display {
	if p.where != nil {
		return p.where
	}
	all := Area{W: p.viewportW, H: p.viewportH}
	return func() Display { return Display{Screen: all, Free: all, Window: all, Ratio: 1} }
}
