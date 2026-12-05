package wm

import (
	"image"

	"godeep/kernel/input"
)

// swipeMin is how far three contacts move, in device units, before the
// workspace changes. One gesture fires once; the fingers have to lift
// before another one counts.
const swipeMin = 80

// swipe watches trackpad contacts. One finger stays a pointer and two
// fingers stay a scroll; those are other event kinds. This only looks at
// input.Touch.
type swipe struct {
	pos      map[int]image.Point
	origin   image.Point
	tracking bool
	fired    bool
}

// touch returns -1 or +1 when three contacts have moved sideways, and 0
// the rest of the time.
func (s *swipe) touch(e input.Event) int {
	if e.Kind != input.Touch {
		return 0
	}
	if s.pos == nil {
		s.pos = map[int]image.Point{}
	}
	id := int(e.Code)
	if e.Down {
		s.pos[id] = image.Pt(int(e.X), int(e.Y))
	} else {
		delete(s.pos, id)
	}
	if len(s.pos) != 3 {
		s.tracking = false
		s.fired = false
		return 0
	}
	c := swipeCentroid(s.pos)
	if !s.tracking {
		s.tracking = true
		s.origin = c
		s.fired = false
		return 0
	}
	if s.fired {
		return 0
	}
	dx := c.X - s.origin.X
	dy := c.Y - s.origin.Y
	adx, ady := dx, dy
	if adx < 0 {
		adx = -adx
	}
	if ady < 0 {
		ady = -ady
	}
	if adx < swipeMin || ady*2 > adx {
		return 0
	}
	s.fired = true
	if dx > 0 {
		return 1
	}
	return -1
}

func swipeCentroid(pos map[int]image.Point) image.Point {
	var x, y int
	for _, p := range pos {
		x += p.X
		y += p.Y
	}
	n := len(pos)
	return image.Pt(x/n, y/n)
}
