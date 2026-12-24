package gomiumgio

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// Frame is how the tab strip is the top of the window, as in Chromium: where
// it has nothing, it moves the window (system.ActionMove), and the window's
// buttons are in it. Without one, something else has a title bar above it.
type Frame struct {
	// Buttons draws minimize, maximize and close at the strip's right end, as
	// Chromium does on Windows.
	Buttons bool
	// Room is what buttons take, in pixels, that the system or the desktop
	// draws at the strip's left and right ends; nil is nothing.
	Room func(gtx layout.Context) (left, right int)
	// Maximized and Active report whether the window is maximized, and whether
	// it is the one that is typed in.
	Maximized, Active func() bool
	// Minimize and Maximize do what those buttons say; Maximize takes a
	// maximized window back to the size it had.
	Minimize, Maximize func()
	// Free, when set, is told after each layout which part of the strip has
	// nothing in it, in pixels of the window.
	Free func(image.Rectangle)
}

// The buttons' sizes are of Chromium's window_frame_util.h and
// windows_caption_button.cc.
const (
	captionW    = unit.Dp(45)
	captionGap  = unit.Dp(1) // left of the second and the third
	captionAll  = unit.Dp(137)
	captionIcon = 10          // dp
	grabW       = unit.Dp(42) // free however many tabs there are
	barCorner   = unit.Dp(8)  // of the toolbar's upper corners
)

// StripHeight is the tab strip's.
const StripHeight = stripH

const (
	frameMinimize = iota
	frameMaximize
	frameClose
)

func (f *Frame) maximized() bool { return f != nil && f.Maximized != nil && f.Maximized() }
func (f *Frame) active() bool    { return f == nil || f.Active == nil || f.Active() }

func (f *Frame) room(gtx layout.Context) (left, right int) {
	if f.Buttons {
		right = gtx.Dp(captionAll)
	}
	if f.Room != nil {
		l, r := f.Room(gtx)
		left, right = left+l, right+r
	}
	return left, right
}

// stripColor is the strip's: a window in the back has another.
func (w *Window) stripColor() color.NRGBA {
	if w.opt.Frame.active() {
		return w.pal.strip
	}
	return w.pal.stripIdle
}

// onStrip is c over the strip, as much as alpha says. Chromium mixes the values
// of colours, and a graphics card their light, which comes out brighter.
func (w *Window) onStrip(c color.NRGBA, alpha uint8) color.NRGBA {
	under := w.stripColor()
	mix := func(c, u uint8) uint8 { return uint8((int(c)*int(alpha) + int(u)*(255-int(alpha)) + 127) / 255) }
	return color.NRGBA{R: mix(c.R, under.R), G: mix(c.G, under.G), B: mix(c.B, under.B), A: 255}
}

// caption lays out the window's buttons at the right end of the strip.
func (w *Window) caption(gtx layout.Context) {
	f := w.opt.Frame
	for i, do := range []func(){f.Minimize, f.Maximize, w.opt.Close} {
		if w.frameBtns[i].Clicked(gtx) && do != nil {
			do()
		}
	}
	actions := [3]system.Action{system.ActionMinimize, system.ActionMaximize, system.ActionClose}
	top := gtx.Dp(1)
	if f.maximized() {
		actions[frameMaximize] = system.ActionUnmaximize
		top = 0 // the corner of the screen closes the window
	}
	ink := rgb(0xffffff)
	if s := w.stripColor(); 2*int(s.R)+5*int(s.G)+int(s.B) > 8*128 {
		ink = rgb(0)
	}
	right := gtx.Constraints.Max.X
	x := right - gtx.Dp(captionAll)
	for i := range w.frameBtns {
		width := captionW
		if i > 0 {
			width += captionGap
		}
		end := x + gtx.Dp(width)
		if i == frameClose {
			end = right
		}
		w.captionButton(gtx, i, image.Rect(x, top, end, gtx.Dp(stripH)), actions[i], ink)
		x = end
	}
}

func (w *Window) captionButton(gtx layout.Context, i int, r image.Rectangle, act system.Action, ink color.NRGBA) {
	c := &w.frameBtns[i]
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		defer clip.Rect{Max: r.Size()}.Push(gtx.Ops).Pop()
		system.ActionInputOp(act).Add(gtx.Ops)
		return layout.Dimensions{Size: r.Size()}
	})
	hovered, pressed := c.Hovered(), c.Hovered() && c.Pressed()
	back := image.Rectangle{Max: r.Size()}
	if i > 0 {
		back.Min.X = gtx.Dp(captionGap)
	}
	switch {
	case i == frameClose && pressed:
		fillAt(gtx, w.onStrip(rgb(0xe81123), 0x98), back)
	case i == frameClose && hovered:
		fillAt(gtx, rgb(0xe81123), back)
	case pressed:
		fillAt(gtx, w.onStrip(ink, 0x33), back)
	case hovered:
		fillAt(gtx, w.onStrip(ink, 0x1a), back)
	}
	switch {
	case i == frameClose && hovered:
		ink = rgb(0xffffff)
	case !hovered && !w.opt.Frame.active():
		ink = w.onStrip(ink, 0x66)
	}
	w.captionSymbol(gtx, i, r.Size(), ink)
}

// captionSymbol draws what windows_icon_painter.cc draws on Windows 11.
func (w *Window) captionSymbol(gtx layout.Context, i int, sz image.Point, ink color.NRGBA) {
	scale := gtx.Metric.PxPerDp
	n := int(math.Round(float64(captionIcon * scale)))
	line := max(1, int(math.Round(float64(scale))))
	at := sz.Sub(image.Pt(n, n)).Div(2)
	defer op.Offset(at).Push(gtx.Ops).Pop()
	stroke := func(width float32, draw func(p *clip.Path)) {
		var p clip.Path
		p.Begin(gtx.Ops)
		draw(&p)
		paint.FillShape(gtx.Ops, ink, clip.Stroke{Path: p.End(), Width: width}.Op())
	}
	side, half := float32(n), float32(line)/2
	radius := float32(math.Floor(float64(1.5 * scale)))
	switch {
	case i == frameMinimize:
		y := int(math.Floor(float64(n/2) - float64(half) + 0.5))
		fillAt(gtx, ink, image.Rect(0, y, n, y+line))
	case i == frameClose:
		// Diagonals look thinner than the lines of the others.
		halo := float32(1.05)
		if ink == rgb(0xffffff) {
			halo = 1.1
		}
		// Two crossing lines in one shape, cut off at the symbol's edges: d is
		// how far each reaches to its sides along an edge.
		d, mid := float32(line)*halo/math.Sqrt2, side/2
		var p clip.Path
		p.Begin(gtx.Ops)
		for i, at := range [...]f32.Point{
			{X: 0, Y: 0}, {X: d, Y: 0}, {X: mid, Y: mid - d}, {X: side - d, Y: 0},
			{X: side, Y: 0}, {X: side, Y: d}, {X: mid + d, Y: mid}, {X: side, Y: side - d},
			{X: side, Y: side}, {X: side - d, Y: side}, {X: mid, Y: mid + d}, {X: d, Y: side},
			{X: 0, Y: side}, {X: 0, Y: side - d}, {X: mid - d, Y: mid}, {X: 0, Y: d},
		} {
			if i == 0 {
				p.MoveTo(at)
			} else {
				p.LineTo(at)
			}
		}
		p.Close()
		paint.FillShape(gtx.Ops, ink, clip.Outline{Path: p.End()}.Op())
	case !w.opt.Frame.maximized():
		stroke(float32(line), func(p *clip.Path) { roundBox(p, half, half, side-half, side-half, radius) })
	default:
		sep := 2 * scale
		x0, y0, x1, y1 := half, half+sep, side-half-sep, side-half
		stroke(float32(line), func(p *clip.Path) { roundBox(p, x0, y0, x1, y1, radius) })
		// Of the box behind it, what is above and right of the first.
		x0, y0, x1, y1 = x0+sep, y0-sep, x1+sep, y1-sep
		stroke(float32(line), func(p *clip.Path) {
			p.MoveTo(f32.Pt(x0+radius, y0))
			p.LineTo(f32.Pt(x1-2*radius, y0))
			corner(p, f32.Pt(x1, y0), f32.Pt(x1, y0+2*radius))
			p.LineTo(f32.Pt(x1, y1-radius))
		})
	}
}

// corner draws a quarter of a circle to p1, around the inside of the corner c.
func corner(p *clip.Path, c, p1 f32.Point) {
	const k = 0.5523
	p0 := p.Pos()
	p.CubeTo(p0.Add(c.Sub(p0).Mul(k)), p1.Add(c.Sub(p1).Mul(k)), p1)
}

func roundBox(p *clip.Path, x0, y0, x1, y1, r float32) {
	p.MoveTo(f32.Pt(x0+r, y0))
	p.LineTo(f32.Pt(x1-r, y0))
	corner(p, f32.Pt(x1, y0), f32.Pt(x1, y0+r))
	p.LineTo(f32.Pt(x1, y1-r))
	corner(p, f32.Pt(x1, y1), f32.Pt(x1-r, y1))
	p.LineTo(f32.Pt(x0+r, y1))
	corner(p, f32.Pt(x0, y1), f32.Pt(x0, y1-r))
	p.LineTo(f32.Pt(x0, y0+r))
	corner(p, f32.Pt(x0, y0), f32.Pt(x0+r, y0))
	p.Close()
}

// topLine is the window's upper edge, which Windows leaves to the program when
// there is no title bar.
func (w *Window) topLine(gtx layout.Context) {
	line := w.onStrip(rgb(0x262626), 0xa8)
	if !w.opt.Frame.active() {
		line = w.onStrip(rgb(0x555555), 0x80)
	}
	fillAt(gtx, line, image.Rect(0, 0, gtx.Constraints.Max.X, max(1, int(gtx.Metric.PxPerDp))))
}

// frameButtons are the clicks of the window's own buttons.
type frameButtons [3]widget.Clickable
