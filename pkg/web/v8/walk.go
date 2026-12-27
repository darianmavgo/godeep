package v8

import "godeep/pkg/web/v8/ignition"

// walk goes through the functions that run, from the innermost out: those of iso, and
// where scripts of another page have come in, those that ran there; see entry.
type walk struct {
	iso *Isolate // whose function c is
	c   *ignition.CallInfo
	e   *entry
}

func (iso *Isolate) walk() walk {
	w := walk{iso, iso.top, iso.came}
	w.cross()
	return w
}

// cross goes on in the page that the scripts have come from, if c ran before they came.
func (w *walk) cross() {
	for w.e != nil && w.c == w.e.base {
		w.iso, w.c, w.e = w.e.from, w.e.at, w.e.up
	}
}

// up goes to the function that called c.
func (w *walk) up() {
	w.c = w.c.Up
	w.cross()
}

// site is the place that w is at, for iso to tell of.
func (w *walk) site(iso *Isolate) callSite {
	s := w.iso.site(w.c)
	if w.iso != iso {
		s.of = w.iso
	}
	return s
}

// ours is the Isolate that the function of s belongs to.
func (iso *Isolate) ours(s *callSite) *Isolate {
	if s.of != nil {
		return s.of
	}
	return iso
}
