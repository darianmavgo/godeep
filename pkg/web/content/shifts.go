package content

import (
	"image"
	"math"
	"slices"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// What Layout Instability counts: how much of the window moved in one go
// without the person having done anything, as Chromium's LayoutShiftTracker.

type placeKey struct {
	n    *dom.Node
	text bool
}

type shifts struct {
	box    *layout.Box // the last one looked at
	places map[placeKey]layout.Placed
	sum    float64 // of a recording
	far    float64 // the longest move of a recording
	input  float64 // when the person last did something, in ms; 0 if never
}

// shift is one element that moved, with what the window shows of it before and after.
type shift struct {
	n        *dom.Node
	old, now [4]float64 // left, top, right, bottom
}

const (
	leastMove   = 3   // CSS pixels
	recentInput = 500 // ms
)

// excused notes that what moves now is no surprise: the person did something.
func (p *Page) excused() {
	if p.Runtime != nil {
		p.shifts.input = max(p.pageTime(), 0.1)
	}
}

// tellShifts compares the layout that is shown now with the one before.
func (p *Page) tellShifts() {
	s := &p.shifts
	if p.Runtime == nil || p.hidden || !p.seen.painted || p.lastBox == nil || p.lastBox == s.box || p.boxDirty || p.stylesDirty {
		return
	}
	old := s.places
	s.box, s.places = p.lastBox, make(map[placeKey]layout.Placed, len(old))
	w, h, sx, sy := p.Viewport()
	var moved []shift
	far := 0.0
	p.lastBox.Placed(func(b layout.Placed) {
		k := placeKey{b.Node, b.Text}
		if _, twice := s.places[k]; twice {
			return
		}
		s.places[k] = b
		if a, ok := old[k]; ok {
			if m, d := shiftOf(a, b, w, h, sx, sy); d > 0 {
				moved = append(moved, m)
				far = max(far, d)
			}
		}
	})
	if len(moved) == 0 || w <= 0 || h <= 0 {
		return
	}
	var rects [][4]float64
	for _, m := range moved {
		rects = append(rects, rounded(m.old), rounded(m.now))
	}
	value := covered(rects) / (w * h) * min(1, far/max(w, h))
	if value <= 0 {
		return
	}
	now := p.pageTime()
	recent := s.input > 0 && now-s.input <= recentInput
	if p.flash.Shifts != nil && !recent {
		var l []image.Rectangle
		for _, r := range rects {
			l = append(l, image.Rect(int(r[0]), int(r[1]), int(r[2]), int(r[3])))
		}
		defer p.flash.Shifts(region(l))
	}
	args := []any{now, value, recent, s.input}
	most := largest(moved)
	for _, m := range most {
		args = append(args, p.JSDOM.ID(m.n))
		for _, r := range [][4]float64{m.old, m.now} {
			args = append(args, r[0], r[1], r[2]-r[0], r[3]-r[1])
		}
	}
	p.traceShift(most, rects, far, value, recent)
	_, _ = p.Runtime.Call("__timeShift", args...)
}

// shiftOf is how far what stood at a is at b, 0 if that doesn't count.
func shiftOf(a, b layout.Placed, w, h, sx, sy float64) (m shift, far float64) {
	start := func(p layout.Placed) (x, y float64) {
		if p.RTL {
			return p.X + p.W, p.Y
		}
		return p.X, p.Y
	}
	ax, ay := start(a)
	bx, by := start(b)
	near := func(dx, dy float64) bool { return math.Abs(dx) < leastMove && math.Abs(dy) < leastMove }
	dx, dy := bx-ax, by-ay
	if a.Pinned != b.Pinned || near(dx, dy) || near(dx-(b.Slid[0]-a.Slid[0]), dy-(b.Slid[1]-a.Slid[1])) {
		return m, 0
	}
	show := func(p layout.Placed) [4]float64 {
		c := b.Clip
		x0, y0, x1, y1 := max(p.X, c[0]), max(p.Y, c[1]), min(p.X+p.W, c[2]), min(p.Y+p.H, c[3])
		if !b.Pinned {
			x0, y0, x1, y1 = x0-sx, y0-sy, x1-sx, y1-sy
		}
		r := [4]float64{max(x0, 0), max(y0, 0), min(x1, w), min(y1, h)}
		if e := rounded(r); e[2] <= e[0] || e[3] <= e[1] {
			return [4]float64{}
		}
		return r
	}
	m = shift{n: b.Node, old: show(a), now: show(b)}
	from, to := m.old != [4]float64{}, m.now != [4]float64{}
	if !from && !to || from != to && math.Abs(dy) < leastMove { // it came or went sideways
		return m, 0
	}
	return m, max(math.Abs(dx), math.Abs(dy))
}

func rounded(r [4]float64) [4]float64 {
	for i := range r {
		r[i] = math.Round(r[i])
	}
	return r
}

func areaOf(r [4]float64) float64 { return max(0, r[2]-r[0]) * max(0, r[3]-r[1]) }

func (m shift) area() float64 {
	both := [4]float64{max(m.old[0], m.now[0]), max(m.old[1], m.now[1]), min(m.old[2], m.now[2]), min(m.old[3], m.now[3])}
	return math.Floor(areaOf(m.old) + areaOf(m.now) - areaOf(both))
}

func holds(a, b [4]float64) bool {
	return a[0] <= b[0] && a[1] <= b[1] && a[2] >= b[2] && a[3] >= b[3]
}

// largest are up to five of them that none of the others encloses, those that
// matter most first.
func largest(all []shift) []shift {
	var out []shift
next:
	for _, m := range all {
		least := 0
		for i, o := range out {
			if holds(m.old, o.old) && holds(m.now, o.now) {
				out[i] = m
				continue next
			}
			if holds(o.old, m.old) && holds(o.now, m.now) {
				continue next
			}
			if o.area() < out[least].area() {
				least = i
			}
		}
		if len(out) < 5 {
			out = append(out, m)
		} else if m.area() > out[least].area() {
			out[least] = m
		}
	}
	slices.SortStableFunc(out, func(a, b shift) int { return int(b.area() - a.area()) })
	return out
}

// covered is the area that the rectangles cover together.
func covered(rects [][4]float64) float64 {
	rects = slices.DeleteFunc(rects, func(r [4]float64) bool { return areaOf(r) == 0 })
	slices.SortFunc(rects, func(a, b [4]float64) int { return int(a[0] - b[0]) })
	var xs []float64
	for _, r := range rects {
		xs = append(xs, r[0], r[2])
	}
	slices.Sort(xs)
	xs = slices.Compact(xs)
	sum := 0.0
	for i := 1; i < len(xs); i++ {
		var on [][2]float64
		for _, r := range rects {
			if r[0] >= xs[i] {
				break
			}
			if r[2] >= xs[i] {
				on = append(on, [2]float64{r[1], r[3]})
			}
		}
		slices.SortFunc(on, func(a, b [2]float64) int { return int(a[0] - b[0]) })
		high, end := 0.0, math.Inf(-1)
		for _, s := range on {
			high += max(0, s[1]-max(s[0], end))
			end = max(end, s[1])
		}
		sum += high * (xs[i] - xs[i-1])
	}
	return sum
}
