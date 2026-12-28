package gomiumgio

import (
	"image"
	"math"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/devtools"
)

// Shape is how others than the person change the window's place and size: clients from outside.
type Shape struct {
	Mode     func() string // "", "maximized", "minimized" or "fullscreen"
	SetMode  func(mode string)
	Put      func(at image.Rectangle) error // the window with its borders, in dp
	Restored func() image.Rectangle         // where a minimized window goes back to
}

// placed is where the window is, in its frame.
func (w *Window) placed(id int) (p devtools.WindowPlace) {
	p.ID, p.State = id, "normal"
	v := w.view.Load()
	if v == nil {
		return p
	}
	d := w.tab().display()
	at := d.Window
	if s := w.opt.Shape; s != nil && s.Mode() != "" {
		if p.State = s.Mode(); p.State == "minimized" && s.Restored != nil {
			r := s.Restored()
			at = content.Area{X: float64(r.Min.X), Y: float64(r.Min.Y), W: float64(r.Dx()), H: float64(r.Dy())}
		}
	}
	p.Left, p.Top, p.Width, p.Height = int(at.X), int(at.Y), int(at.W), int(at.H)
	k := v.scale / v.dp
	p.ContentsW, p.ContentsH = int(math.Round(v.w*k)), int(math.Round(v.h*k))
	return p
}

// numbered is the window with that number, and with a tab if seat isn't nil the one that has it.
func (h *outside) numbered(id int, seat *content.Window) *Window {
	var found *Window
	h.mu.Lock()
	profiles := make([]*Profile, 0, len(h.known))
	for p := range h.known {
		profiles = append(profiles, p)
	}
	h.mu.Unlock()
	open := map[*Window]int{}
	for _, p := range profiles {
		p.winMu.Lock()
		for w := range p.windows {
			nr := h.numbers[w]
			if nr == 0 {
				h.windows++
				nr = h.windows
			}
			open[w] = nr
			if seat == nil && nr == id || seat != nil && w.windows.Tab(seat.ID()) == seat {
				found = w
			}
		}
		p.winMu.Unlock()
	}
	h.numbers = open
	if found == nil || seat == nil {
		return found
	}
	has := false
	if found.nextFrame(func() { found.serveScripts(); has = found.tabOf(seat) >= 0 }); has {
		return found
	}
	for w := range open {
		if w.nextFrame(func() { has = w.tabOf(seat) >= 0 }); has {
			return w
		}
	}
	return nil
}

// WindowOf is devtools.Placer's.
func (h *outside) WindowOf(id int, seat *content.Window) (p devtools.WindowPlace, ok bool) {
	w := h.numbered(id, seat)
	if w == nil {
		return p, false
	}
	ok = w.nextFrame(func() { p = w.placed(h.numbers[w]) })
	return p, ok
}

// PutWindow is devtools.Placer's.
func (h *outside) PutWindow(id int, p devtools.WindowPlace, moves bool) error {
	w := h.numbered(id, nil)
	if w == nil || w.opt.Shape == nil {
		return devtools.ErrNoWindow
	}
	var err error
	w.nextFrame(func() {
		s, was := w.opt.Shape, w.opt.Shape.Mode()
		switch {
		case p.State == "fullscreen":
			if was != "fullscreen" {
				w.toggleFull()
			}
		case p.State != "normal":
			s.SetMode(p.State)
		case was == "fullscreen":
			w.toggleFull()
		case was != "":
			s.SetMode("")
		case moves:
			err = s.Put(image.Rect(p.Left, p.Top, p.Left+p.Width, p.Top+p.Height))
		}
	})
	w.nextFrame(func() {}) // with the new size
	return err
}
