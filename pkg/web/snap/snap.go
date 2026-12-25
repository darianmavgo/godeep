// Package snap finds where a box that scrolls comes to rest (CSS Scroll Snap),
// as Chromium 162's cc::SnapContainerData and cc::SnapSelectionStrategy do.
package snap

import (
	"math"

	"godeep/pkg/web/dom"
)

// Align is the part of an area that goes to the same part of the container.
type Align byte

const (
	None Align = iota
	Start
	Center
	End
)

// Rect is left, top, right and bottom.
type Rect [4]float64

func (r Rect) size(axis int) float64 { return r[axis+2] - r[axis] }

// Area is a box that can be snapped to. Its numbers are for x and for y.
type Area struct {
	Node  *dom.Node
	Rect  Rect // with its scroll-margin, where it is with nothing scrolled
	Align [2]Align
	Stop  bool // scroll-snap-stop: always
	In    int  // the area that this one is in, -1 for none; it is before this one
	Focus bool // the focus is in it
}

func (a *Area) both() bool { return a.Align[0] != None && a.Align[1] != None }

// Box is what scrolls. The zero Near is for scroll-snap-type: mandatory.
type Box struct {
	Axes   [2]bool // that it snaps on
	Pair   bool    // on both, and to the same area
	Near   [2]float64
	Loose  bool       // proximity: nothing further than Near counts
	Rect   Rect       // what it shows less its scroll-padding
	Least  [2]float64 // where it can be scrolled to: 0, or less if it begins at the right
	Most   [2]float64
	Areas  []Area    // in the order of the document
	Aimed  *dom.Node // what matches :target
	Target [2]*dom.Node
}

type how int

const (
	toEnd how = iota
	toward
	byDistance
)

// Way is a scroll that asks where to rest.
type Way struct {
	how   how
	at    [2]float64
	step  [2]float64
	on    [2]bool
	least [2]float64
	most  [2]float64
	stops bool // only areas with scroll-snap-stop: always
	keep  bool // what was snapped to comes first
	Fine  bool // positions have fractions
}

// To is a scroll that ends at, having gone the ways of on.
func To(at [2]float64, on [2]bool) Way { return Way{how: toEnd, at: at, on: on} }

// Stay is what follows a layout.
func Stay(at [2]float64) Way {
	return Way{how: toEnd, at: at, on: [2]bool{true, true}, keep: true}
}

// Toward is a scroll by an arrow key or a wheel: to the next in that direction.
func Toward(at, step [2]float64) Way {
	return Way{how: toward, at: at, step: step, on: [2]bool{step[0] != 0, step[1] != 0}}
}

// By is a scroll by a distance, as scrollBy has it.
func By(at, step [2]float64) Way {
	inf := math.Inf(1)
	return Way{how: byDistance, at: at, step: step, on: [2]bool{step[0] != 0, step[1] != 0}, most: [2]float64{inf, inf}}
}

// Page is a scroll by a page of that size, in the direction dir.
func Page(at, dir, size [2]float64) Way {
	w := By(at, [2]float64{})
	for i := range dir {
		w.on[i] = dir[i] != 0
		if dir[i] != 0 {
			long := math.Trunc(size[i])
			w.step[i] = dir[i] * max(1, math.Trunc(long*0.875))
			w.least[i] = max(1, math.Trunc(long*0.4))
			w.most[i] = max(1, long)
		}
	}
	return w
}

func (w *Way) wants() [2]float64 { return [2]float64{w.at[0] + w.step[0], w.at[1] + w.step[1]} }

func (w *Way) base() [2]float64 {
	if w.how == toward {
		return w.at
	}
	return w.wants()
}

func (w *Way) takes(axis int, a *Area) bool { return a.Align[axis] != None && (!w.stops || a.Stop) }

func (w *Way) prefers(axis int, to float64) bool {
	if w.how == toEnd {
		return true
	}
	d := math.Abs(to - w.at[axis])
	return d >= w.least[axis] && d <= w.most[axis]
}

func (w *Way) valid(axis int, to float64) bool {
	if w.how == toEnd {
		return w.on[axis]
	}
	d := to - w.at[axis]
	if !w.Fine {
		d = math.Trunc(d)
	}
	return w.step[axis] > 0 && d > 0 || w.step[axis] < 0 && d < 0
}

// best picks between the nearest and the one that covers what is shown.
func (w *Way) best(near, covers *found) *found {
	if near == nil {
		return covers
	}
	if covers == nil {
		return near
	}
	if w.how == toward && covers.area != near.area {
		if (w.step[0] > 0 || w.step[1] > 0) && near.to < covers.to || (w.step[0] < 0 || w.step[1] < 0) && near.to > covers.to {
			return near
		}
	}
	return covers
}

// nearer reports, for the places a and b, whether w is for a (< 0) or b (> 0).
func (w *Way) nearer(a, b [2]float64) float64 {
	base := w.base()
	va, vb := [2]float64{a[0] - base[0], a[1] - base[1]}, [2]float64{b[0] - base[0], b[1] - base[1]}
	la, lb := va[0]*va[0]+va[1]*va[1], vb[0]*vb[0]+vb[1]*vb[1]
	if w.how != toEnd && la > 0 && lb > 0 {
		ca := (w.step[0]*va[0] + w.step[1]*va[1]) / math.Sqrt(la)
		cb := (w.step[0]*vb[0] + w.step[1]*vb[1]) / math.Sqrt(lb)
		if ca != cb {
			return cb - ca
		}
	}
	return la - lb
}

// found is a place on one axis.
type found struct {
	to      float64
	seen    [2]float64 // where the other axis may be for the area to be seen
	area    int        // -1: none
	covered bool       // the area covers what is shown, and in between lo and hi it still does
	lo, hi  float64

	alt      int // an area as good as this one that has the other axis at altCross, -1: none
	altCross float64
}

func mutual(a, b *found) bool {
	return b.to >= a.seen[0] && b.to <= a.seen[1] && a.to >= b.seen[0] && a.to <= b.seen[1]
}

func clamp(v, lo, hi float64) float64 { return min(max(v, lo), hi) }

// Find is where w comes to rest and what is snapped to then on each axis. It
// reports false if nothing holds it.
func (b *Box) Find(w Way) (at [2]float64, target [2]*dom.Node, ok bool) {
	if len(b.Areas) == 0 {
		return w.at, target, false
	}
	var on [2]bool
	for i := range on {
		on[i] = w.on[i] && b.Axes[i]
	}
	if !on[0] && !on[1] {
		for i := range target {
			if b.Axes[i] { // it stays snapped on the axis that the scroll isn't on
				target[i] = b.Target[i]
			}
		}
		return w.at, target, false
	}
	base := w.base()
	var is [2]*found
	for i := range is {
		if !on[i] {
			continue
		}
		o := 1 - i
		cross := &found{to: clamp(base[o], b.Least[o], b.Most[o]), seen: [2]float64{b.Least[i], b.Most[i]}, area: -1, alt: -1}
		if w.keep {
			is[i] = b.again(i, &w, cross)
		}
		if is[i] == nil {
			is[i] = b.closest(i, &w, cross)
		}
	}
	if is[0] == nil && is[1] == nil {
		if on[0] && on[1] && w.how == toEnd {
			if at, n, ok := b.corner(&w); ok {
				return at, [2]*dom.Node{n, n}, true
			}
		}
		return w.at, target, false
	}
	if !b.Pair && on[0] && on[1] && (is[0] == nil || is[1] == nil || !mutual(is[0], is[1])) {
		follow := 0
		if is[0] != nil && is[1] != nil {
			follow = b.follow(&w, is)
		} else if is[1] != nil {
			follow = 1
		}
		is[1-follow] = b.closest(1-follow, &w, is[follow])
	}
	for _, i := range [2]int{1, 0} {
		if is[i] != nil && is[i].alt >= 0 {
			at := clamp(w.at[1-i], b.Least[1-i], b.Most[1-i])
			if is[1-i] != nil {
				at = is[1-i].to
			}
			if math.Abs(at-is[i].altCross) <= snapped {
				is[i].area = is[i].alt
			}
		}
	}
	if b.Pair {
		wants := w.wants()
		for i := range is {
			if is[i] == nil {
				is[i] = b.place(i, is[1-i].area, wants[i], true)
			}
		}
		if is[0].area != is[1].area {
			y := b.place(1, is[0].area, wants[1], true)
			x := b.place(0, is[1].area, wants[0], true)
			if w.nearer([2]float64{is[0].to, y.to}, [2]float64{x.to, is[1].to}) >= 0 { // the block direction comes first
				is[0] = x
			} else {
				is[1] = y
			}
		}
	}
	at = w.at
	for i, f := range is {
		target[i] = nil
		if f != nil {
			at[i], target[i] = f.to, b.Areas[f.area].Node
			continue
		}
		for j := range b.Areas {
			if b.Areas[j].Node == b.Target[i] {
				target[i] = b.Target[i]
			}
		}
	}
	return at, target, true
}

// corner is for when there is nothing beside or below what is shown: the area
// that is the nearest on both axes.
func (b *Box) corner(w *Way) (at [2]float64, n *dom.Node, ok bool) {
	wants := w.wants()
	least := [2]float64{math.Inf(1), math.Inf(1)}
	for j := range b.Areas {
		a := &b.Areas[j]
		if !a.both() {
			continue
		}
		var to, far [2]float64
		near := true
		for i := range to {
			to[i] = b.place(i, j, wants[i], true).to
			d := to[i] - w.at[i]
			near = near && (!b.Loose || math.Abs(d) <= b.Near[i])
			far[i] = max(0, -d, d-b.Rect.size(i))
		}
		if near && (far[1] < least[1] || far[1] == least[1] && far[0] < least[0]) {
			least, at, n, ok = far, to, a.Node, true
		}
	}
	return at, n, ok
}

// again is where what was snapped to on that axis is now.
func (b *Box) again(axis int, w *Way, cross *found) *found {
	if b.Target[axis] == nil {
		return nil
	}
	for j := range b.Areas {
		a := &b.Areas[j]
		if a.Node != b.Target[axis] || !b.takes(axis, w, a) {
			continue
		}
		f := b.place(axis, j, w.wants()[axis], true)
		if a.Rect.size(axis) >= b.Rect.size(axis) {
			if in := b.search(axis, w, cross, true, &[2]float64{a.Rect[axis], a.Rect[axis+2]}); in != nil {
				return in
			}
		}
		return f
	}
	return nil
}

func (b *Box) takes(axis int, w *Way, a *Area) bool {
	return w.takes(axis, a) && (!b.Pair || a.both())
}

func (b *Box) closest(axis int, w *Way, cross *found) *found {
	f := b.search(axis, w, cross, true, nil)
	if f != nil && w.how != toEnd {
		must := *w
		must.how, must.stops, must.least, must.most = toward, true, [2]float64{}, [2]float64{}
		stop := b.search(axis, &must, cross, false, nil)
		if stop != nil && b.Pair && b.holds(1-axis, f.area, cross.to) && !b.holds(1-axis, stop.area, cross.to) {
			stop = nil
		}
		if stop != nil && math.Abs(stop.to-w.at[axis]) < math.Abs(f.to-w.at[axis]) {
			f = stop
		}
	}
	if f != nil || b.Loose || w.how == toEnd {
		return f
	}
	end := To(w.at, w.on)
	return b.search(axis, &end, cross, true, nil)
}

// search finds the best area on axis that can be seen when the other axis is
// at cross. within: only areas that are in part there.
func (b *Box) search(axis int, w *Way, cross *found, covering bool, within *[2]float64) *found {
	wants, base := w.wants()[axis], w.base()[axis]
	far := math.Inf(1)
	if b.Loose {
		far = b.Near[axis]
	}
	var near, covers *found
	least, prefer := far, false
	otherToo := w.on[1-axis]
	weigh := func(f *found) {
		if !mutual(f, cross) || !w.valid(axis, f.to) {
			return
		}
		d := math.Abs(f.to - base)
		if d > far {
			return
		}
		a := &b.Areas[f.area]
		good := w.prefers(axis, f.to) && !(b.Pair && !otherToo && !b.holds(1-axis, f.area, cross.to))
		if prefer && !good || d > least && (prefer || !good) {
			return
		}
		if d < least || good && (!prefer || a.Focus) {
			least, near, prefer = d, f, good
			return
		}
		if near == nil || b.Areas[near.area].Focus {
			return
		}
		if now := b.Areas[near.area].Node; b.Aimed != nil && (now == b.Aimed || a.Node == b.Aimed) {
			if now != b.Aimed {
				near, prefer = f, good
			}
		} else if f.to == near.to && b.under(f.area, near.area) {
			least, near, prefer = d, f, good
		} else if b.Axes[0] && b.Axes[1] && a.both() && good == prefer {
			b.alternative(axis, near, f.area, w)
		}
	}
	cover := func(f *found) {
		if !mutual(f, cross) {
			return
		}
		if covers == nil {
			covers = f
			return
		}
		r, q := &covers.seen, f.seen // both are seen there
		r[0], r[1] = min(r[0], q[0]), max(r[1], q[1])
		if b.Areas[f.area].Focus {
			covers.area = f.area
		}
	}
	for j := range b.Areas {
		a := &b.Areas[j]
		if !b.takes(axis, w, a) || within != nil && (a.Rect[axis] >= within[1] || a.Rect[axis+2] <= within[0]) {
			continue
		}
		f := b.place(axis, j, wants, false)
		if f.covered {
			if f.to != wants {
				weigh(f)
			} else if covering {
				cover(f)
			}
			continue
		}
		weigh(f)
		if covering && a.Rect.size(axis) >= b.Rect.size(axis) {
			if c := b.covering(axis, j, f, wants); c != nil {
				if c.to == wants {
					cover(c)
				} else {
					weigh(c)
				}
			}
		}
	}
	if b.Pair && !otherToo && covers != nil && near != nil && b.holds(1-axis, covers.area, cross.to) && !b.holds(1-axis, near.area, cross.to) {
		near = nil
	}
	return w.best(near, covers)
}

// under reports whether the area i is in the area of.
func (b *Box) under(i, of int) bool {
	for i = b.Areas[i].In; i >= 0; i = b.Areas[i].In {
		if i == of {
			return true
		}
	}
	return false
}

// alternative notes in f that the area j is as good on this axis, if it is
// better on the other than what is noted.
func (b *Box) alternative(axis int, f *found, j int, w *Way) {
	base := w.base()[1-axis]
	if f.alt < 0 && b.Areas[f.area].both() {
		f.alt, f.altCross = f.area, b.place(1-axis, f.area, base, true).to
	}
	to := b.place(1-axis, j, base, true).to
	if f.alt >= 0 {
		d, old := math.Abs(base-to), math.Abs(base-f.altCross)
		if d > old || d == old && !b.under(j, f.alt) {
			return
		}
	}
	f.alt, f.altCross = j, to
}

// follow is the axis that stays when what was found can't both be seen.
func (b *Box) follow(w *Way, is [2]*found) int {
	if w.keep {
		x, y := &b.Areas[is[0].area], &b.Areas[is[1].area]
		switch {
		case b.Target[0] == nil:
			return 1
		case b.Target[1] == nil, x.Focus:
			return 0
		case y.Focus:
			return 1
		case b.Aimed != nil && x.Node == b.Aimed:
			return 0
		}
		return 1
	}
	base := w.base()
	if math.Abs(is[0].to-base[0]) <= math.Abs(is[1].to-base[1]) {
		return 0
	}
	return 1
}

// snapped is how far from its place an area still counts as snapped to.
const snapped = 1.0

// holds reports whether the area j is snapped to on axis at that place.
func (b *Box) holds(axis, j int, at float64) bool {
	a := &b.Areas[j]
	if a.Align[axis] == None {
		return false
	}
	if a.Rect.size(axis) >= b.Rect.size(axis) && at >= a.Rect[axis]-b.Rect[axis]-0.5 && at <= a.Rect[axis+2]-b.Rect[axis+2]+0.5 {
		return true
	}
	return math.Abs(b.place(axis, j, at, true).to-at) <= snapped
}

// place is where the area j is aligned on axis, or if it covers what is shown,
// where it does that nearest to wants. here: also at wants itself.
func (b *Box) place(axis, j int, wants float64, here bool) *found {
	a, r, o := &b.Areas[j], &b.Rect, 1-axis
	f := &found{area: j, alt: -1}
	switch a.Align[axis] {
	case Center:
		f.to = (a.Rect[axis] + a.Rect[axis+2] - r[axis] - r[axis+2]) / 2
	case End:
		f.to = a.Rect[axis+2] - r[axis+2]
	default:
		f.to = a.Rect[axis] - r[axis]
	}
	f.to = clamp(f.to, b.Least[axis], b.Most[axis])
	f.seen = [2]float64{max(b.Least[o], a.Rect[o]-r[o+2]), min(b.Most[o], a.Rect[o+2]-r[o])}
	if a.Rect.size(axis) >= r.size(axis) {
		if c := b.covering(axis, j, f, wants); c != nil && c.covered && (here && c.to == wants || c.lo < f.to && f.to < c.hi) {
			return c
		}
	}
	return f
}

// covering is where the area j covers what is shown nearest to wants, without
// any other area in sight.
func (b *Box) covering(axis, j int, aligned *found, wants float64) *found {
	a, o := &b.Areas[j], 1-axis
	pad, size := b.Rect[axis], b.Rect.size(axis)
	whole := [2]float64{a.Rect[axis], a.Rect[axis+2]}
	view := [2]float64{wants + pad, wants + pad + size}
	before, between, after := whole, whole, whole
	for k := range b.Areas {
		c := &b.Areas[k]
		if c.Align[axis] == None || b.Pair && !c.both() {
			continue
		}
		in := [2]float64{c.Rect[axis], c.Rect[axis+2]}
		gap := max(c.Rect[o]-a.Rect[o+2], a.Rect[o]-c.Rect[o+2])
		apart := gap >= b.Rect.size(o)
		if b.Axes[0] && b.Axes[1] {
			apart = gap >= 0
		}
		if in[0] >= whole[1] || in[1] <= whole[0] || apart || in[0] <= whole[0] && in[1] >= whole[1] {
			continue
		}
		if in[1] < view[0] {
			before[0] = max(before[0], in[1])
		} else {
			before[1] = min(before[1], in[0])
		}
		if in[0] > view[1] {
			after[1] = min(after[1], in[0])
		} else {
			after[0] = max(after[0], in[1])
		}
		if in[0] <= view[0] && in[1] >= view[1] || view[0] <= in[0] && view[1] >= in[1] {
			between = [2]float64{}
		} else if in[0] <= view[0] {
			between[0] = max(between[0], in[1])
		} else {
			between[1] = min(between[1], in[0])
		}
	}
	free := func(r [2]float64) *found {
		if r[1] <= r[0] {
			return nil
		}
		f := *aligned
		lo, hi := r[0]-pad, r[1]-pad-size
		if hi > lo {
			f.to, f.covered, f.lo, f.hi = clamp(wants, lo, hi), true, lo, hi
			return &f
		}
		to := lo
		switch a.Align[axis] {
		case Center:
			to = (lo + hi) / 2
		case End:
			to = hi
		}
		if lo, hi = whole[0]-pad, whole[1]-pad-size; hi < lo {
			return nil
		}
		f.to = clamp(to, lo, hi)
		return &f
	}
	if f := free(between); f != nil {
		return f
	}
	x, y := free(before), free(after)
	if x == nil || y != nil && math.Abs(x.to-wants) >= math.Abs(y.to-wants) {
		return y
	}
	return x
}
