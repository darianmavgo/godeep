package gomiumgio

import "strings"

// places is how far down the pages of the history were scrolled, so that
// going back to one, or loading it again, shows the same part of it.
type places struct {
	y     map[int]float64 // by index in Tab.history
	shown int             // that of the page in the window, and one more
}

// drop forgets the places from the i-th page on.
func (p *places) drop(i int) {
	for k := range p.y {
		if k >= i {
			delete(p.y, k)
		}
	}
	if p.shown > i {
		p.shown = 0
	}
}

// forget forgets the place of the i-th page.
func (p *places) forget(i int) {
	delete(p.y, i)
	if p.shown == i+1 {
		p.shown = 0
	}
}

// placeOf is the place of the i-th page of the history. The one in the window
// is still being scrolled.
func (w *Tab) placeOf(i int) float64 {
	if i+1 == w.places.shown && w.web.has() {
		w.keepPlace()
	}
	return w.places.y[i]
}

// keepPlace notes the place of the page in the window.
func (w *Tab) keepPlace() {
	ws := &w.web
	if w.places.shown == 0 || !ws.has() {
		return
	}
	i := w.places.shown - 1
	if ws.away != nil && ws.away.scrollFree || ws.page != nil && ws.page.ScrollFree {
		delete(w.places.y, i)
		return
	}
	if w.places.y == nil {
		w.places.y = map[int]float64{}
	}
	y := ws.scrollY
	if ws.goal.y > y { // it had not got there yet
		y = ws.goal.y
	}
	w.places.y[i] = y
}

// scrollGoal is where a page that is loading is to be scrolled to: y, or
// what the fragment of its address means. Until all of the page is
// there, that may be too far down or move. Any other scrolling ends it.
type scrollGoal struct {
	y    float64
	frag string
}

func (ws *webState) followGoal() {
	g := ws.goal
	if g == (scrollGoal{}) {
		return
	}
	y, ok := g.y, true
	if y > 0 && ws.page.ScrollFree || ws.page.ScrollsItself() {
		ok = false
	} else if y == 0 {
		y, ok = ws.page.ScrollForFragment(g.frag)
	}
	if ok {
		ws.scrollY, ws.scrollAnimating = min(y, ws.scrollMx), false
		ws.page.ScrollTo(ws.scrollX, ws.scrollY)
	}
	if _, _, finished := ws.page.AsyncImageProgress(); finished {
		ws.goal = scrollGoal{}
	}
}

// withFragment is u, which a load of asked came to, with the fragment of asked
// unless u has its own.
func withFragment(u, asked string) string {
	if _, frag, ok := strings.Cut(asked, "#"); ok && !strings.Contains(u, "#") {
		return u + "#" + frag
	}
	return u
}
