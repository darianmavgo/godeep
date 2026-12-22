package wm

import (
	"context"
	"errors"
	"image"
	"image/color"

	"godeep/kernel/gpu"
	"godeep/kernel/input"
)

// Choosing a part of the screen for a screenshot, with macOS's manners: drag
// a rectangle, or press Space to choose a window with a click; Space during
// the drag moves the rectangle; Esc leaves.

// ErrCancelled: the person left without choosing.
var ErrCancelled = errors.New("wm: cancelled")

type pickState struct {
	on         bool
	window     bool // Space: the window under the pointer
	drag, move bool
	from, to   image.Point
	last       image.Point // the pointer, while moving the rectangle
	done       chan image.Rectangle
}

func (p *pickState) rect() image.Rectangle {
	if !p.drag {
		return image.Rectangle{}
	}
	return image.Rectangle{Min: p.from, Max: p.to}.Canon()
}

// Pick lets the person choose a part of the screen. window starts with
// choosing a window.
func (m *Manager) Pick(ctx context.Context, window bool) (image.Rectangle, error) {
	done := make(chan image.Rectangle, 1)
	busy := false
	if err := m.do(ctx, func() {
		if busy = m.pick.on; busy {
			return
		}
		m.pick = pickState{on: true, window: window, done: done, last: m.ptr}
		m.modal.Store(true)
		m.ptrOn = true
		m.damage = m.all()
	}); err != nil {
		return image.Rectangle{}, err
	}
	if busy {
		return image.Rectangle{}, errors.New("wm: a part of the screen is being chosen already")
	}
	select {
	case r := <-done:
		if r.Empty() {
			return r, ErrCancelled
		}
		return r, nil
	case <-ctx.Done():
		select {
		case m.req <- func() { m.pickEnd(image.Rectangle{}) }:
		case <-m.done:
		}
		return image.Rectangle{}, ctx.Err()
	case <-m.done:
		return image.Rectangle{}, ErrClosed
	}
}

// Modal says whether choosing or the overview has the keyboard now (safe
// from any goroutine).
func (m *Manager) Modal() bool { return m.modal.Load() }

func (m *Manager) pickEnd(r image.Rectangle) {
	if !m.pick.on {
		return
	}
	done := m.pick.done
	m.pick = pickState{}
	m.modal.Store(m.over.on)
	m.damage = m.all()
	m.flush() // gone from the picture before the caller takes it
	done <- r
}

// pickTarget is what is chosen now.
func (m *Manager) pickTarget() image.Rectangle {
	if m.pick.window {
		if w := m.under(m.ptr); w != nil {
			return w.frame().Intersect(m.all())
		}
		return image.Rectangle{}
	}
	return m.pick.rect().Intersect(m.all())
}

func (m *Manager) pickMove(p image.Point) {
	k := &m.pick
	m.damage = m.damage.Union(m.pickDamage(k.last))
	switch {
	case k.drag && k.move:
		d := p.Sub(k.last)
		k.from, k.to = k.from.Add(d), k.to.Add(d)
	case k.drag:
		k.to = p
	}
	k.last = p
	m.damage = m.damage.Union(m.pickDamage(p))
	if k.window { // another window may be under the pointer
		m.damage = m.all()
	}
}

// pickDamage is what drawPick paints with the pointer at p.
func (m *Manager) pickDamage(p image.Point) image.Rectangle {
	return m.pickTarget().Union(m.pickLabel(p).Inset(-240 * m.th.Scale))
}

func (m *Manager) pickButton(e input.Event) {
	k := &m.pick
	switch {
	case e.Code != 0:
		if e.Down {
			m.pickEnd(image.Rectangle{})
		}
	case k.window:
		if e.Down {
			m.pickEnd(m.pickTarget())
		}
	case e.Down:
		k.drag, k.from, k.to, k.last = true, m.ptr, m.ptr, m.ptr
	case k.drag:
		r := m.pickTarget()
		if r.Dx() < 4 || r.Dy() < 4 { // a click chooses nothing: try again
			k.drag = false
			m.damage = m.all()
			return
		}
		m.pickEnd(r)
	}
}

func (m *Manager) pickKey(e input.Event) {
	k := &m.pick
	switch e.Code {
	case 0x29: // Esc
		if e.Kind == input.KeyDown {
			m.pickEnd(image.Rectangle{})
		}
	case 0x2c: // Space
		if k.drag {
			k.move = e.Kind == input.KeyDown
		} else if e.Kind == input.KeyDown {
			k.window = !k.window
			m.damage = m.all()
		}
	}
}

// pickLabel is where the size of the rectangle is written.
func (m *Manager) pickLabel(p image.Point) image.Rectangle {
	s := m.th.Scale
	return image.Rectangle{Max: image.Pt(110*s, m.lineH()+8*s)}.Add(p.Add(image.Pt(14*s, 14*s)))
}

func (m *Manager) drawPick(clip image.Rectangle) {
	if !m.pick.on {
		return
	}
	s := m.th.Scale
	r := m.pickTarget()
	if !r.Empty() {
		shade(m.screen, r.Intersect(clip), m.pick.window, m.th.BarAccent)
		outline(m.screen, r, clip, max(1, s), color.RGBA{0xff, 0xff, 0xff, 0xff})
	}
	hint := ""
	switch {
	case m.pick.window:
		hint = "Click a window"
	case m.pick.drag:
		hint = itoa(r.Dx()) + " × " + itoa(r.Dy())
	default:
		hint = "Drag · Space: window · Esc"
	}
	b := m.pickLabel(m.ptr)
	b.Max.X = b.Min.X + m.textWidth(hint) + 12*s
	if over := b.Max.X - m.outAt(m.ptr).Max.X; over > 0 {
		b = b.Sub(image.Pt(over, 0))
	}
	if over := b.Max.Y - m.outAt(m.ptr).Max.Y; over > 0 {
		b = b.Sub(image.Pt(0, over+20*s))
	}
	m.fillRounded(b, b, clip, 5*s, m.th.BarBG)
	m.drawBarText(b.Min.X+6*s, b.Min.Y+4*s, hint, m.th.BarFG, b.Intersect(clip))
}

// outAt is the screen p is on.
func (m *Manager) outAt(p image.Point) image.Rectangle {
	if m.mon != nil && p.In(m.mon.rect) {
		return m.mon.rect
	}
	return image.Rectangle{Max: m.size}
}

// shade mixes c into r: a quarter of it for a window, an eighth for a
// dragged rectangle.
func shade(s gpu.Surface, r image.Rectangle, strong bool, c color.RGBA) {
	r = r.Intersect(s.Bounds())
	n := 1
	if strong {
		n = 2
	}
	pix, stride := s.Pix(), s.Stride()
	add := [3]int{int(c.B) * n, int(c.G) * n, int(c.R) * n}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := pix[y*stride+4*r.Min.X : y*stride+4*r.Max.X]
		for i := 0; i+3 < len(row); i += 4 {
			for k := range add {
				row[i+k] = byte((int(row[i+k])*(8-n) + add[k]) / 8)
			}
		}
	}
}

// outline draws r's border, w pixels wide, inside r.
func outline(s gpu.Surface, r, clip image.Rectangle, w int, c color.RGBA) {
	for _, e := range []image.Rectangle{
		{Min: r.Min, Max: image.Pt(r.Max.X, r.Min.Y+w)},
		{Min: image.Pt(r.Min.X, r.Max.Y-w), Max: r.Max},
		{Min: r.Min, Max: image.Pt(r.Min.X+w, r.Max.Y)},
		{Min: image.Pt(r.Max.X-w, r.Min.Y), Max: r.Max},
	} {
		gpu.Fill(s, e.Intersect(r).Intersect(clip), c)
	}
}
