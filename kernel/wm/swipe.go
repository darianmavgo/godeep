package wm

import (
	"image"
	"math"

	"godeep/kernel/input"
)

// swipeMin is how far three contacts move, in device units, before the
// workspace changes. One gesture fires once; the fingers have to lift
// before another one counts.
const swipeMin = 80

// spreadMin is the mean radial expansion (in device units) for a 4-finger
// pinch-out / spread gesture to trigger Show Desktop.
const spreadMin = 90.0

// Gesture is a multi-touch trackpad gesture recognized by gestureTracker.
type Gesture int

const (
	GestureNone Gesture = iota
	GestureSpaceLeft
	GestureSpaceRight
	GestureMissionControl
	GestureAppExpose
	GestureShowDesktop
)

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

// gestureTracker recognizes 3- and 4-finger trackpad gestures:
//   - horizontal swipe left/right: Space switch
//   - vertical swipe up: Mission Control (note Apple SPI-HID raw Y grows upward)
//   - vertical swipe down: App Exposé
//   - 4-finger radial spread: Show Desktop
type gestureTracker struct {
	pos          map[int]image.Point
	origin       image.Point
	originSpread float64
	fingers      int
	tracking     bool
	fired        bool
}

func (g *gestureTracker) touch(e input.Event) Gesture {
	if e.Kind != input.Touch {
		return GestureNone
	}
	if g.pos == nil {
		g.pos = map[int]image.Point{}
	}
	id := int(e.Code)
	if e.Down {
		g.pos[id] = image.Pt(int(e.X), int(e.Y))
	} else {
		delete(g.pos, id)
	}
	n := len(g.pos)
	if n != 3 && n != 4 {
		g.tracking = false
		g.fired = false
		g.fingers = 0
		return GestureNone
	}
	c := swipeCentroid(g.pos)
	if !g.tracking || g.fingers != n {
		g.tracking = true
		g.fired = false
		g.fingers = n
		g.origin = c
		g.originSpread = meanRadius(g.pos, c)
		return GestureNone
	}
	if g.fired {
		return GestureNone
	}
	if n == 4 && meanRadius(g.pos, c)-g.originSpread >= spreadMin {
		g.fired = true
		return GestureShowDesktop
	}
	dx := c.X - g.origin.X
	dy := c.Y - g.origin.Y
	adx, ady := dx, dy
	if adx < 0 {
		adx = -adx
	}
	if ady < 0 {
		ady = -ady
	}
	if adx >= swipeMin && ady*2 <= adx {
		g.fired = true
		if dx > 0 {
			return GestureSpaceRight
		}
		return GestureSpaceLeft
	}
	if ady >= swipeMin && adx*2 <= ady {
		g.fired = true
		if dy > 0 {
			return GestureMissionControl
		}
		return GestureAppExpose
	}
	return GestureNone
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

func meanRadius(pos map[int]image.Point, c image.Point) float64 {
	if len(pos) == 0 {
		return 0
	}
	var sum float64
	for _, p := range pos {
		dx := float64(p.X - c.X)
		dy := float64(p.Y - c.Y)
		sum += math.Hypot(dx, dy)
	}
	return sum / float64(len(pos))
}
