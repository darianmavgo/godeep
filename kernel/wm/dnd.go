package wm

import (
	"context"
	"image"
	"strconv"

	"godeep/kernel/input"
)

// Drag and drop between windows. A window that sees the person start to
// drag something of its calls StartDrag; from then until the button goes up
// the compositor follows the pointer, and the window it ends over gets the
// Drop. Values stay in godeep's one address space: nothing is copied.

// Drag is what is being dragged.
type Drag struct {
	Label string   // shown beside the pointer
	Text  string   // as text ("": the paths)
	Paths []string // files, as absolute shell paths
}

// Drop is a Drag let go over a window.
type Drop struct {
	Drag
	At   image.Point // in the window's contents
	From *Window
	Copy bool // Option was held: copy, don't move
}

type dndState struct {
	on   bool
	d    Drag
	from *Window
	over *Window
	alt  bool
}

// StartDrag starts dragging d out of w. It does nothing if the left button
// is no longer down.
func (w *Window) StartDrag(ctx context.Context, d Drag) error {
	m := w.m
	return m.do(ctx, func() {
		if w.closed || !m.button || m.dnd.on || m.modal.Load() {
			return
		}
		m.dnd = dndState{on: true, d: d, from: w}
		m.dndAt = m.ptr
		m.dragTo(m.ptr)
	})
}

// Drops receives what is dropped on the window.
func (w *Window) Drops() <-chan Drop { return w.drops }

func (m *Manager) dragBox(p image.Point) image.Rectangle {
	s := m.th.Scale
	w := min(m.textWidth(m.dnd.d.Label), 260*s) + 20*s
	return image.Rectangle{Max: image.Pt(w, m.lineH()+10*s)}.Add(p.Add(image.Pt(12*s, 12*s)))
}

func (m *Manager) dragTo(p image.Point) {
	m.damage = m.damage.Union(m.dragBox(m.ptr)).Union(m.dragBox(p))
	if w := m.under(p); w != m.dnd.over {
		for _, x := range []*Window{m.dnd.over, w} {
			if x != nil {
				m.damage = m.damage.Union(x.frame())
			}
		}
		m.dnd.over = w
	}
}

// dragEnd drops what is dragged on the window under the pointer, or
// nowhere.
func (m *Manager) dragEnd(drop bool) {
	d := m.dnd
	m.damage = m.damage.Union(m.dragBox(m.ptr))
	if d.over != nil {
		m.damage = m.damage.Union(d.over.frame())
	}
	m.dnd = dndState{}
	if !d.from.closed { // it saw the button go down
		send(d.from, input.Event{Kind: input.Button, Code: 0})
	}
	if drop && m.dockTrashDrop(d.d.Paths) {
		return
	}
	w := m.under(m.ptr)
	if !drop || w == nil || !m.ptr.In(w.content()) {
		return
	}
	if w != d.from {
		m.raise(w)
		m.setFocus(w)
	}
	select {
	case w.drops <- Drop{Drag: d.d, At: m.ptr.Sub(w.content().Min), From: d.from, Copy: d.alt}:
	default:
	}
}

func (m *Manager) drawDrag(clip image.Rectangle) {
	if !m.dnd.on {
		return
	}
	s := m.th.Scale
	if w := m.dnd.over; w != nil && !w.closed && w != m.dnd.from {
		outline(m.screen, w.frame(), clip, 3*s, m.th.BarAccent)
	}
	b := m.dragBox(m.ptr)
	m.fillRounded(b, b, clip, 8*s, m.th.BarAccent)
	m.drawBarText(b.Min.X+10*s, b.Min.Y+5*s, fitText(m.dnd.d.Label, b.Dx()-20*s, m.textWidth), m.th.BarBG, b.Intersect(clip))
}

func itoa(n int) string { return strconv.Itoa(n) }

// --- what takes events before windows do -------------------------------

// modalMove takes a pointer move that choosing, the overview or a drag
// follows.
func (m *Manager) modalMove(p image.Point) bool {
	switch {
	case m.pick.on:
		m.pickMove(p)
	case m.switcher.on:
		m.switcherHover(p)
	case m.over.on:
		m.overviewMove(p)
	case m.dnd.on:
		m.dragFollow(p)
	default:
		return false
	}
	return true
}

func (m *Manager) dragFollow(p image.Point) {
	m.damage = m.damage.Union(m.dragBox(m.dndAt))
	m.dndAt = p
	m.dragTo(p)
}

func (m *Manager) modalButton(e input.Event) bool {
	switch {
	case m.pick.on:
		m.pickButton(e)
	case m.dnd.on:
		if e.Code == 0 && !e.Down {
			m.dragEnd(true)
		}
	case m.toastClick(e):
	case m.switcher.on:
		if e.Down && e.Code == 0 {
			idx := -1
			for i, t := range m.switcher.tiles {
				if m.ptr.In(t) {
					idx = i
					break
				}
			}
			if m.opt.SwitcherClick != nil {
				m.opt.SwitcherClick(idx)
			}
		}
	case m.over.on:
		m.overviewButton(e)
	default:
		return false
	}
	return true
}

func (m *Manager) modalKey(e input.Event) bool {
	if m.dnd.on {
		m.dnd.alt = e.Mods&(input.ModLAlt|input.ModRAlt) != 0
		if e.Kind == input.KeyDown && e.Code == 0x29 {
			m.dragEnd(false)
			return true
		}
		return false
	}
	if m.pick.on {
		m.pickKey(e)
		return true
	}
	if m.over.on && e.Mods == 0 && !input.IsModifier(e.Code) {
		return m.overviewKey(e)
	}
	return false
}

// AskClose asks the window's owner to close it, as its close button does.
func (w *Window) AskClose() {
	select {
	case w.closeReq <- struct{}{}:
	default: // asked already
	}
}
