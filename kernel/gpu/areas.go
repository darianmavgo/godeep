package gpu

import (
	"context"
	"image"
)

// MaxAreas is how many separate areas a frame can change. More are joined.
const MaxAreas = 4

// joinSlack is how many pixels are drawn in vain sooner than go through a
// frame once more for another area.
const joinSlack = 1 << 14

// Areas are the parts of a picture that a frame changes. They don't overlap.
// Its zero value has none, and a copy is one of its own.
type Areas struct {
	r [MaxAreas]image.Rectangle
	n int
}

// AreasOf are the areas that take in all of rs.
func AreasOf(rs ...image.Rectangle) (a Areas) {
	for _, r := range rs {
		a.Add(r)
	}
	return a
}

// Add takes in r. What overlaps, or is about as quickly drawn as one, is
// joined, and so are those that waste the least by it if there are too many.
func (a *Areas) Add(r image.Rectangle) {
	if r.Empty() {
		return
	}
	size := func(r image.Rectangle) int { return r.Dx() * r.Dy() }
	waste := func(a, b image.Rectangle) int { return size(a.Union(b)) - size(a) - size(b) }
	drop := func(i int) image.Rectangle {
		was := a.r[i]
		a.n--
		a.r[i] = a.r[a.n]
		return was
	}
	for {
		for i := 0; i < a.n; i++ {
			if a.r[i].Overlaps(r) || waste(a.r[i], r) <= joinSlack {
				r = r.Union(drop(i))
				i = -1
			}
		}
		if a.n < MaxAreas {
			a.r[a.n] = r
			a.n++
			return
		}
		// The two of a's and r that go together best. If r isn't one of them
		// it is the next to be added.
		x, y, least := 0, -1, waste(a.r[0], r)
		for i := range a.n {
			if w := waste(a.r[i], r); w < least {
				x, y, least = i, -1, w
			}
			for j := range i {
				if w := waste(a.r[i], a.r[j]); w < least {
					x, y, least = i, j, w
				}
			}
		}
		if y < 0 {
			r = r.Union(drop(x))
			continue
		}
		both := drop(x).Union(a.r[y]) // y < x, so it is still there
		drop(y)
		a.Add(both)
	}
}

// AddAll takes in all of b.
func (a *Areas) AddAll(b Areas) {
	for _, r := range b.r[:b.n] {
		a.Add(r)
	}
}

// All are the areas.
func (a *Areas) All() []image.Rectangle { return a.r[:a.n] }

func (a *Areas) Empty() bool { return a.n == 0 }

// Box is the box around them.
func (a *Areas) Box() (r image.Rectangle) {
	for _, b := range a.All() {
		r = r.Union(b)
	}
	return r
}

// Overlaps reports whether r is partly in one of them.
func (a *Areas) Overlaps(r image.Rectangle) bool {
	for _, b := range a.All() {
		if b.Overlaps(r) {
			return true
		}
	}
	return false
}

// AreasPresenter is a Surface that shows several areas in one frame.
type AreasPresenter interface {
	PresentAreas(ctx context.Context, damage []image.Rectangle) error
}

// PresentAreas shows these areas of s in one frame: the box around them, if s
// takes no more than one. A frame for each would be shown one after another.
func PresentAreas(ctx context.Context, s Surface, damage []image.Rectangle) error {
	if p, ok := s.(AreasPresenter); ok && len(damage) > 1 {
		return p.PresentAreas(ctx, damage)
	}
	var box image.Rectangle
	for _, r := range damage {
		box = box.Union(r)
	}
	return s.Present(ctx, box)
}
