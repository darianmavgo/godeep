package wm

import (
	"image"
	"image/color"
	"time"

	"godeep/kernel/style"
)

// Windows of a floating layout (macOS mode): the three buttons at the left
// of the title bar, resizing by an edge or a corner, and going from tiles
// to floating windows and back when the mode changes.

// leftButton is the box of button i at the left of the title bar: close,
// minimize, zoom.
func (w *Window) leftButton(i int) image.Rectangle {
	t, s := w.titleBar(), w.m.th.Scale
	d := min(12*s, t.Dy()*5/9)
	x := t.Min.X + w.m.th.BorderW + 10*s + i*(d+8*s)
	y := t.Min.Y + (t.Dy()-d)/2
	return image.Rect(x, y, x+d, y+d)
}

// leftButtonAt is which of the three p is on, or -1.
func (w *Window) leftButtonAt(p image.Point) int {
	if !w.m.th.ButtonsLeft || !w.m.th.CloseButton || w.m.th.TitleH == 0 || w.fullscreen == 2 || w.over.on {
		return -1
	}
	for i := range 3 {
		if p.In(w.leftButton(i).Inset(-3 * w.m.th.Scale)) {
			return i
		}
	}
	return -1
}

func (m *Manager) drawLeftButtons(w *Window, focused bool, clip image.Rectangle) {
	c := [3]color.RGBA{m.th.Close, color.RGBA(style.Warn), color.RGBA(style.Good)}
	for i := range 3 {
		if !focused {
			c[i] = m.th.BorderIdle
		}
		b := w.leftButton(i)
		m.fillRounded(b, b, clip, b.Dx()/2, c[i])
	}
}

// sizing is a window whose edge or corner is being dragged.
type sizing struct {
	win                   *Window
	left, right, top, bot bool
	from                  image.Rectangle // its frame when the drag began
	at                    image.Point     // and the pointer
}

const (
	minWinW = 240 // dp
	minWinH = 120
)

// startSizing begins resizing w if p is on one of its edges or corners.
// The top border strip (topEdge) resizes the top edge; the rest of the title
// bar moves the window.
func (m *Manager) startSizing(w *Window, p image.Point) bool {
	if !w.floating || w.fullscreen != 0 || m.th.TitleH == 0 && !w.over.on {
		return false
	}
	f := w.frame()
	e := m.th.BorderW + 5*m.th.Scale
	topEdge := m.th.BorderW + 4*m.th.Scale
	z := sizing{
		win:   w,
		left:  p.X < f.Min.X+e,
		right: p.X >= f.Max.X-e,
		top:   p.Y < f.Min.Y+topEdge,
		bot:   p.Y >= f.Max.Y-e,
		from:  f,
		at:    p,
	}
	if !z.left && !z.right && !z.top && !z.bot {
		return false
	}
	// Inside the title bar below the top resize strip, only left/right edges
	// resize if not on the traffic-light buttons; otherwise the title bar moves.
	if !z.top && p.Y < f.Min.Y+m.th.BorderW+w.titleH() {
		return false
	}
	corner := 12 * m.th.Scale // near a corner both edges move
	if z.top {
		z.left = p.X < f.Min.X+corner
		z.right = p.X >= f.Max.X-corner
	} else if z.bot {
		z.left = p.X < f.Min.X+corner
		z.right = p.X >= f.Max.X-corner
	} else if p.Y >= f.Max.Y-corner {
		z.bot = true
	}
	m.sizing = z
	return true
}

func (m *Manager) sizeTo(p image.Point) {
	z, s := m.sizing, m.th.Scale
	d, r := p.Sub(z.at), z.from
	work := m.workRect(z.win.ws)
	if z.left {
		r.Min.X = min(r.Min.X+d.X, r.Max.X-minWinW*s)
	}
	if z.right {
		r.Max.X = max(r.Max.X+d.X, r.Min.X+minWinW*s)
	}
	if z.top {
		r.Min.Y = max(work.Min.Y, min(r.Min.Y+d.Y, r.Max.Y-minWinH*s))
	}
	if z.bot {
		r.Max.Y = max(r.Max.Y+d.Y, r.Min.Y+minWinH*s)
	}
	if o := z.win.over; o.on {
		r = o.shaped(r, z, m.th.BorderW)
	}
	if r == z.win.frame() {
		return
	}
	m.damage = m.damage.Union(z.win.outer())
	z.win.slot = r
	z.win.at = z.win.content().Min
	z.win.notifyResize()
	m.damage = m.damage.Union(z.win.outer())
}

func (m *Manager) endSizing() {
	w := m.sizing.win
	m.sizing = sizing{}
	w.settle()
}

// settle lets go of a floating window's slot once its client draws at the
// slot's size: from then on it is where it is, at the size it has.
func (w *Window) settle() {
	if !w.floating || w.fullscreen != 0 || w.slot.Empty() || w.m.sizing.win == w {
		return
	}
	if c := w.content(); c.Size() == image.Pt(w.w, w.h) {
		w.slot, w.at = image.Rectangle{}, c.Min
	}
}

// snapOnDrop snaps a dragged floating window to the left half, right half, or
// full work area when released against the corresponding screen edge in macOS
// (non-tiling) mode.
func (m *Manager) snapOnDrop(w *Window, p image.Point) {
	if m.th.Tiling || !w.floating || w.over.on || w.fullscreen != 0 {
		return
	}
	work := m.workRect(w.ws)
	margin := max(8, 8*m.th.Scale)
	switch {
	case p.X <= work.Min.X+margin:
		m.tileFloating(w, TileLeft)
	case p.X >= work.Max.X-margin:
		m.tileFloating(w, TileRight)
	case p.Y <= work.Min.Y+margin:
		m.tileFloating(w, TileTop)
	}
}

// tileFloating puts w in a half of the screen, over all of it or in its
// middle, as macOS tiles windows; the frame it had comes back with
// TileRestore.
func (m *Manager) tileFloating(w *Window, mode TileMode) {
	m.damage = m.damage.Union(w.outer())
	w.fullscreen = 0
	was, work := w.frame(), m.workRect(w.ws)
	r := work.Inset(m.th.GapsOut)
	mid := (work.Min.X + work.Max.X) / 2
	switch mode {
	case TileLeft:
		r.Max.X = mid - m.th.GapsIn
	case TileRight:
		r.Min.X = mid + m.th.GapsIn
	case TileCenter:
		at := work.Min.Add(work.Size().Sub(was.Size()).Div(2))
		r = image.Rectangle{Min: at, Max: at.Add(was.Size())}
	case TileRestore:
		if r = w.untiled; r.Empty() {
			r = was
		}
	}
	switch {
	case mode == TileRestore:
		w.untiled = image.Rectangle{}
	case w.untiled.Empty():
		w.untiled = was
	}
	w.slot = r
	w.at = w.content().Min
	w.notifyResize()
	w.settle()
	m.raise(w)
	m.setFocus(w)
	m.damage = m.damage.Union(w.outer())
}

// rearrange follows a change of the layout: tiles become windows of their
// own (restoring their remembered floating frame when available, else
// cascaded), and windows that weren't opened to float become tiles.
func (m *Manager) rearrange() {
	n := 0
	for _, w := range m.wins {
		if w.panel {
			continue
		}
		w.unfull = image.Rectangle{}
		if m.th.Tiling {
			if w.floating && w.fullscreen == 0 {
				w.savedFloat = w.frame()
			}
			w.floating = false
			if w.fullscreen == 0 {
				w.slot = image.Rectangle{}
			}
			continue
		}
		w.floating = true
		work := m.workRect(w.ws)
		r := w.savedFloat
		if r.Empty() || r.Dx() < minWinW*m.th.Scale || r.Dy() < minWinH*m.th.Scale {
			size := image.Pt(work.Dx()*3/5, work.Dy()*3/5)
			at := work.Min.Add(image.Pt(m.th.Gap, m.th.Gap).Mul(1 + n%6))
			n++
			r = image.Rectangle{Min: at, Max: at.Add(size)}
		} else if r.Min.Y < work.Min.Y {
			r = r.Add(image.Pt(0, work.Min.Y-r.Min.Y))
		}
		if w.fullscreen != 0 {
			w.unfull = r
			continue
		}
		w.slot = r
		w.at = w.content().Min
		w.notifyResize()
		w.settle()
	}
}

// titlePress is a press of the left button on a window's title bar.
type titlePress struct {
	win *Window
	at  image.Point
	t   time.Time
}

const doublePress = 400 * time.Millisecond

// again notes a press and reports whether it is the second of a double
// click: on the same title bar, soon after the first and within slack
// pixels of it. A third press starts over.
func (l *titlePress) again(w *Window, p image.Point, t time.Time, slack int) bool {
	if t.IsZero() {
		t = time.Now()
	}
	d := p.Sub(l.at)
	if l.win == w && t.Sub(l.t) < doublePress && max(d.X, -d.X, d.Y, -d.Y) <= slack {
		*l = titlePress{}
		return true
	}
	*l = titlePress{win: w, at: p, t: t}
	return false
}

// dragOut takes the window being dragged out of the maximized state once
// the pointer has moved enough: it gets its old size back, under the
// pointer. It reports whether the drag may go on.
func (m *Manager) dragOut(p image.Point) bool {
	w, from := m.drag, m.press.at
	d := p.Sub(from)
	if max(d.X, -d.X, d.Y, -d.Y) <= 4*m.th.Scale {
		return false
	}
	full, r := w.frame(), w.unfull
	if r.Empty() {
		r = full
	}
	off := from.Sub(full.Min)
	if full.Dx() > 0 {
		off.X = off.X * r.Dx() / full.Dx()
	}
	m.damage = m.damage.Union(w.outer())
	w.fullscreen, w.unfull = 0, image.Rectangle{}
	w.slot = image.Rectangle{Max: r.Size()}.Add(p.Sub(off))
	w.at = w.content().Min
	m.dragOff = p.Sub(w.at)
	w.notifyResize()
	return true
}
