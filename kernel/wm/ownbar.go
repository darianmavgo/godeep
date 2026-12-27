package wm

import (
	"context"
	"image"
)

// ownBar is of a window whose contents have a title bar themselves, as a
// browser's tab strip: the desktop adds none above it, and puts its buttons
// into the window's.
type ownBar struct {
	on   bool
	free image.Rectangle // where it can be dragged by, in the contents
}

// SetOwnBar says that the upper part of the window's contents is its title
// bar, as high as free.Max.Y, and that free of it has nothing in it: there the
// window is moved by it. Styles without title bars show no difference.
func (w *Window) SetOwnBar(ctx context.Context, free image.Rectangle) error {
	return w.m.do(ctx, func() {
		if w.closed {
			return
		}
		was := w.outer()
		wasContent := w.content().Size()
		if !w.own.on && w.slot.Empty() {
			if w.floating && w.fullscreen == 0 && w.titleH() > 0 {
				w.slot = w.frame()
			}
			w.at.Y -= w.titleH() // its upper edge stays where it is
		}
		w.own = ownBar{on: true, free: free}
		if now := w.outer(); now != was || w.content().Size() != wasContent {
			w.m.damage = w.m.damage.Union(was).Union(now)
			w.notifyResize()
		}
	})
}

// OwnBarRoom is how much of the left and the right end of the window's own
// title bar the desktop's buttons take.
func (w *Window) OwnBarRoom(ctx context.Context) (left, right int, err error) {
	err = w.m.do(ctx, func() {
		c := w.content()
		switch b := w.closeBox(); {
		case !w.own.on || b.Empty():
		case w.m.th.ButtonsLeft:
			left = w.leftButton(2).Max.X + 8*w.m.th.Scale - c.Min.X
		default:
			right = c.Max.X - b.Min.X + 8*w.m.th.Scale
		}
	})
	return left, right, err
}

// titleH is how high the bar is that the desktop draws above the contents.
func (w *Window) titleH() int {
	if w.own.on {
		return 0
	}
	return w.m.th.TitleH
}

// moves reports whether the window is moved by p: p is on its title bar.
func (w *Window) moves(p image.Point) bool {
	if w.over.on {
		return w.movesOver(p)
	}
	if w.fullscreen == 2 || w.m.th.TitleH == 0 {
		return false
	}
	if w.own.on {
		return p.Sub(w.content().Min).In(w.own.free)
	}
	return p.In(w.titleBar())
}

// drawOwnButtons draws the desktop's buttons over a title bar of the window's.
func (m *Manager) drawOwnButtons(w *Window, clip image.Rectangle) {
	if !w.own.on || w.over.on || m.th.TitleH == 0 || w.fullscreen == 2 {
		return
	}
	if clip = clip.Intersect(w.titleBar()); !clip.Empty() {
		m.drawButtons(w, w == m.focus, clip)
	}
}

// drawButtons draws the buttons of a title bar.
func (m *Manager) drawButtons(w *Window, focused bool, clip image.Rectangle) {
	th := m.th
	if th.ButtonsLeft && th.CloseButton {
		m.drawLeftButtons(w, focused, clip)
	} else if cb := w.closeBox(); !cb.Empty() && cb.Overlaps(clip) {
		c := th.Close
		if w == m.hover {
			c = th.CloseHover
		}
		if !focused && w != m.hover {
			c = th.TextIdle
		}
		drawCloseButton(m.screen, cb, c, th.CloseX, clip)
	}
}
