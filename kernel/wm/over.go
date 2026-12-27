package wm

import (
	"context"
	"image"
	"math"
)

// onTop is of a window that stays above all others on every workspace, as the
// small one with a video of a page (picture in picture). It has no title bar:
// all of it moves it, but for what it uses itself.
type onTop struct {
	on    bool
	shape image.Point       // the size whose shape it keeps while it is resized
	uses  []image.Rectangle // in the contents
	least image.Point       // the smallest contents
}

// NewOver opens a window above all others, in the lower right corner and without
// the focus. It keeps the shape of size shape, and gets no smaller than least.
func (m *Manager) NewOver(ctx context.Context, title string, w, h int, shape, least image.Point) (*Window, error) {
	return m.openAs(ctx, title, w, h, 0, true, onTop{on: true, shape: shape, least: least}, openDefault)
}

// SetUses says where in its contents a window of NewOver takes the pointer.
func (w *Window) SetUses(ctx context.Context, uses []image.Rectangle) error {
	return w.m.do(ctx, func() { w.over.uses = uses })
}

// Raise brings the window to the front and gives it the focus.
func (w *Window) Raise(ctx context.Context) error {
	m := w.m
	return m.do(ctx, func() {
		if w.closed {
			return
		}
		w.hidden = false
		if !w.visible() {
			m.switchWorkspace(w.ws)
		}
		m.raise(w)
		m.setFocus(w)
		m.damage = m.damage.Union(w.outer())
	})
}

// corner is where the contents of a new window begin, as far from the edges as
// Chromium has it.
func (w *Window) corner(work image.Rectangle) image.Point {
	b := w.m.th.BorderW
	room := work.Size().Sub(image.Pt(w.w+2*b, w.h+2*b))
	away := (room.X + room.Y) / 100
	return work.Max.Sub(image.Pt(w.w+b+away, w.h+b+away))
}

func (w *Window) movesOver(p image.Point) bool {
	p = p.Sub(w.content().Min)
	for _, r := range w.over.uses {
		if p.In(r) {
			return false
		}
	}
	return true
}

// overLast keeps the windows of NewOver behind all others in m.wins, which has
// the front one last.
func (m *Manager) overLast() {
	var front []*Window
	rest := m.wins[:0]
	for _, w := range m.wins {
		if w.over.on {
			front = append(front, w)
		} else {
			rest = append(rest, w)
		}
	}
	m.wins = append(rest, front...)
}

// shaped is the frame r with the shape of the window's contents, z being the
// edges that are dragged.
func (o onTop) shaped(r image.Rectangle, z sizing, border int) image.Rectangle {
	ratio := float64(o.shape.X) / float64(o.shape.Y)
	in := r.Size().Sub(image.Pt(2*border, 2*border))
	if z.left || z.right {
		in.Y = int(math.Round(float64(in.X) / ratio))
	} else {
		in.X = int(math.Round(float64(in.Y) * ratio))
	}
	if in.X < o.least.X {
		in = image.Pt(o.least.X, int(math.Round(float64(o.least.X)/ratio)))
	}
	if in.Y < o.least.Y {
		in = image.Pt(int(math.Round(float64(o.least.Y)*ratio)), o.least.Y)
	}
	in = in.Add(image.Pt(2*border, 2*border))
	if z.left {
		r.Min.X = r.Max.X - in.X
	} else {
		r.Max.X = r.Min.X + in.X
	}
	r.Max.Y = r.Min.Y + in.Y
	return r
}

// TogglePiP toggles always-on-top Picture-in-Picture mode for w, shrinking it
// to the bottom-right corner on enable and restoring its prior frame on disable.
func (m *Manager) TogglePiP(ctx context.Context, w *Window) error {
	if w == nil {
		return nil
	}
	return m.do(ctx, func() {
		if w.closed {
			return
		}
		m.damage = m.damage.Union(w.outer())
		if w.over.on {
			w.over = onTop{}
			w.sticky = false
			if !w.unfull.Empty() {
				w.slot = w.unfull
				w.at = w.content().Min
				w.unfull = image.Rectangle{}
				w.notifyResize()
				w.settle()
			}
			m.overLast()
			m.damage = m.all()
			return
		}
		s := m.th.Scale
		w.unfull = w.frame()
		w.floating = true
		w.fullscreen = 0
		w.sticky = true
		origW, origH := max(1, w.w), max(1, w.h)
		pipW := max(220*s, min(420*s, origW/2))
		pipH := max(130*s, origH*pipW/origW)
		if pipH > 280*s {
			pipH = 280 * s
			pipW = max(180*s, origW*pipH/origH)
		}
		w.over = onTop{
			on:    true,
			shape: image.Pt(origW, origH),
			least: image.Pt(180*s, 120*s),
		}
		work := m.workRect(m.ws)
		b := m.th.BorderW
		pad := 16 * s
		pos := image.Pt(work.Max.X-pipW-b-pad, work.Max.Y-pipH-b-pad)
		w.slot = image.Rect(pos.X-b, pos.Y-b, pos.X+pipW+b, pos.Y+pipH+b)
		w.at = w.content().Min
		w.notifyResize()
		m.overLast()
		m.damage = m.all()
	})
}
