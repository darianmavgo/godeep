package devtools

import (
	"image"
	"image/color"
	"sync"

	"godeep/pkg/web/content"
)

// The rectangles that show where a page paints again and where things moved, as those of
// Chromium's compositor (cc/trees/debug_rect_history.cc): each fades away.

// FlashSteps is in how many frames that is.
const FlashSteps = 50

// FlashRect is one of them, in CSS pixels of the window.
type FlashRect struct {
	image.Rectangle
	Fill, Line color.NRGBA // Line, if it isn't clear, is of a line on the edge, 2 pixels wide
	left       int
}

type flashes struct {
	paints, shifts bool

	mu    sync.Mutex
	rects []FlashRect
}

// flash is a command that turns one of them on or off.
func (o *Overlay) flash(of func(*flashes) *bool) Command {
	return func(c *Call) (any, error) {
		if err := need(c, "result"); err != nil {
			return nil, err
		}
		var in struct{ Result bool }
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		*of(&o.flashes) = in.Result
		o.watchFlashes(o.s.Page())
		return nil, nil
	}
}

// watchFlashes has p tell of what is asked for.
func (o *Overlay) watchFlashes(p *content.Page) {
	if p == nil {
		return
	}
	add := func(c color.NRGBA, line uint8) func([]image.Rectangle) {
		return func(l []image.Rectangle) {
			fill, edge := c, c
			fill.A, edge.A = 60, line
			o.flashes.mu.Lock()
			for _, r := range l {
				o.flashes.rects = append(o.flashes.rects, FlashRect{r, fill, edge, FlashSteps})
			}
			o.flashes.mu.Unlock()
			if t, ok := o.s.target.(Drawn); ok {
				t.OverlayChanged()
			}
		}
	}
	var f content.Flash
	if o.flashes.paints {
		f.Paints = add(color.NRGBA{G: 195}, 255)
	}
	if o.flashes.shifts {
		f.Shifts = add(color.NRGBA{B: 255}, 0)
	}
	p.SetFlash(f)
}

// Flashes are those to draw over the next frame, each fainter than in the one before.
func (o *Overlay) Flashes() []FlashRect {
	f := &o.flashes
	f.mu.Lock()
	defer f.mu.Unlock()
	var out, stay []FlashRect
	for _, r := range f.rects {
		now := r
		now.Fill.A, now.Line.A = uint8(int(r.Fill.A)*r.left/FlashSteps), uint8(int(r.Line.A)*r.left/FlashSteps)
		out = append(out, now)
		if r.left--; r.left > 0 {
			stay = append(stay, r)
		}
	}
	f.rects = stay
	return out
}
