package wm

import (
	"context"
	"image"
	"strings"

	"godeep/kernel/input"
)

// Toast is a notice at the top right of the panel, as macOS shows its
// banners: above every window, never taking the focus.
type Toast struct {
	ID               int64
	App, Title, Body string
}

type toastState struct {
	list  []Toast // newest first
	boxes []image.Rectangle
}

// SetToasts shows these notices, newest first, and no others.
func (m *Manager) SetToasts(ctx context.Context, list []Toast) error {
	return m.do(ctx, func() {
		m.damageToasts()
		m.toasts.list = append([]Toast(nil), list...)
		m.layoutToasts()
		m.damageToasts()
	})
}

func (m *Manager) damageToasts() {
	for _, b := range m.toasts.boxes {
		m.damage = m.damage.Union(b)
	}
}

func (m *Manager) lineH() int {
	if m.th.Font != nil {
		return m.th.Font.Height
	}
	return 16 * m.th.Scale
}

func (m *Manager) layoutToasts() {
	s := m.th.Scale
	w := min(340*s, m.size.X-24*s)
	y := m.barHeight() + 12*s
	m.toasts.boxes = m.toasts.boxes[:0]
	for _, t := range m.toasts.list {
		lines := 2 + len(m.toastBody(t, w))
		h := lines*(m.lineH()+2*s) + 20*s
		if y+h > m.size.Y {
			break
		}
		m.toasts.boxes = append(m.toasts.boxes, image.Rect(m.size.X-w-12*s, y, m.size.X-12*s, y+h))
		y += h + 10*s
	}
}

func (m *Manager) toastBody(t Toast, w int) []string {
	return wrapText(t.Body, w-28*m.th.Scale, 3, m.textWidth)
}

// wrapText breaks s into at most limit lines of w pixels at spaces; the
// last line ends in … if there was more.
func wrapText(s string, w, limit int, width func(string) int) []string {
	var out []string
	line := ""
	words := strings.Fields(s)
	for i, word := range words {
		next := strings.TrimSpace(line + " " + word)
		if width(next) <= w {
			line = next
			continue
		}
		if len(out) == limit-1 { // no room for another line
			return append(out, fitText(strings.Join(append([]string{line}, words[i:]...), " "), w, width))
		}
		if line != "" {
			out = append(out, line)
		}
		line = fitText(word, w, width)
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func (m *Manager) drawToasts(clip image.Rectangle) {
	th, s := m.th, m.th.Scale
	for i, b := range m.toasts.boxes {
		if !b.Overlaps(clip) {
			continue
		}
		t := m.toasts.list[i]
		m.panel(b, clip)
		in := b.Inset(th.BorderW).Intersect(clip)
		x, y, step := b.Min.X+14*s, b.Min.Y+10*s, m.lineH()+2*s
		w := b.Dx() - 28*s
		m.drawBarText(x, y, fitText(t.App, w, m.textWidth), th.BarMuted, in)
		y += step
		m.drawBarText(x, y, fitText(t.Title, w, m.textWidth), th.BarAccent, in)
		for _, l := range m.toastBody(t, b.Dx()) {
			y += step
			m.drawBarText(x, y, l, th.BarFG, in)
		}
	}
}

// panel paints a rounded box in the menus' colors.
func (m *Manager) panel(b, clip image.Rectangle) {
	th := m.th
	rad := 10 * th.Scale
	bw := max(1, th.BorderW/2)
	m.fillRounded(b, b, clip, rad, th.BorderIdle)
	in := b.Inset(bw)
	m.fillRounded(in, in, clip, rad-bw, th.BarBG)
}

// toastClick: a click on a notice opens it, a right click puts it away.
func (m *Manager) toastClick(e input.Event) bool {
	if !e.Down || len(m.toasts.boxes) == 0 {
		return false
	}
	for i, b := range m.toasts.boxes {
		if m.ptr.In(b) {
			if m.opt.ToastClick != nil {
				m.opt.ToastClick(m.toasts.list[i].ID, e.Code == 0)
			}
			return true
		}
	}
	return false
}
