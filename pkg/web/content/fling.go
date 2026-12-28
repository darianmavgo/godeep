package content

import (
	"fmt"
	"math"
	"time"

	"github.com/darianmavgo/gomium/web/css"
)

// A finger that lets go of a page while it drags it flings it: the page goes on by itself
// and comes to rest, by the curve that Chromium has for it (PhysicsBasedFlingCurve).

const (
	flingLeast = 30.0 // pixels a second; what is slower stays where it is
	flingMost  = 17000.0
	flingStops = 40 * time.Millisecond  // a finger that has been still so long has stopped
	flingLooks = 100 * time.Millisecond // how far back the speed is taken from
	flingBrake = 96 * 2.7559e-5         // pixels a ms²
	flingAhead = 8                      // ms that Chromium 162 is further than its curve, as measured
	flingScale = 3                      // times the size of the view is as far as one goes
)

// fingerAt is where a finger was in the window.
type fingerAt struct {
	x, y float64
	when time.Time
}

func (f *finger) note(when time.Time) {
	if n := len(f.path); n == 20 {
		f.path = append(f.path[:0], f.path[1:]...)
	}
	f.path = append(f.path, fingerAt{f.atX, f.atY, when})
}

// speed is that of f in pixels a second as it lets go: the slope at the end of the
// parabola that is nearest to where it has been.
func (f *finger) speed(when time.Time) (x, y float64) {
	if len(f.path) == 0 {
		return 0, 0
	}
	last := f.path[len(f.path)-1]
	if when.Sub(last.when) >= flingStops {
		return 0, 0
	}
	var at, xs, ys []float64
	for i := len(f.path) - 1; i >= 0; i-- {
		one := f.path[i]
		if last.when.Sub(one.when) > flingLooks || len(at) > 0 && f.path[i+1].when.Sub(one.when) >= flingStops {
			break
		}
		at, xs, ys = append(at, one.when.Sub(last.when).Seconds()), append(xs, one.x), append(ys, one.y)
	}
	most := func(v float64) float64 { return max(-flingMost, min(flingMost, v)) }
	return most(slopeAtEnd(at, xs)), most(slopeAtEnd(at, ys))
}

// slopeAtEnd fits a parabola through v at the times t, which are at most 0, by least
// squares, or a line through two, and returns its slope at 0.
func slopeAtEnd(t, v []float64) float64 {
	n := float64(len(t))
	var t1, t2, t3, t4, v0, v1, v2 float64
	for i, a := range t {
		d := v[i] - v[0]
		t1, t2, t3, t4 = t1+a, t2+a*a, t3+a*a*a, t4+a*a*a*a
		v0, v1, v2 = v0+d, v1+a*d, v2+a*a*d
	}
	if len(t) > 2 {
		if det := n*(t2*t4-t3*t3) - t1*(t1*t4-t2*t3) + t2*(t1*t3-t2*t2); math.Abs(det) > 1e-18 {
			return (n*(v1*t4-t3*v2) - v0*(t1*t4-t2*t3) + t2*(t1*v2-t2*v1)) / det
		}
	}
	if det := n*t2 - t1*t1; det > 1e-12 {
		return (n*v1 - t1*v0) / det
	}
	return 0
}

// fling is a scroll that goes on after its finger.
type fling struct {
	f              *finger
	start          time.Time
	x, y           float64 // how far it goes
	ease           css.Ease
	doneX          float64
	doneY          float64
	aheadX, aheadY float64
	d              time.Duration
}

// startFling has what f has scrolled go on, if it was fast enough.
func (p *Page) startFling(f *finger, when time.Time) {
	vx, vy := f.speed(when)
	across, down := p.mayPan(f.target)
	if !across {
		vx = 0
	}
	if !down {
		vy = 0
	}
	v := max(math.Abs(vx), math.Abs(vy))
	if v <= flingLeast {
		return
	}
	w, h, _, _ := p.Viewport()
	far := func(v, most float64) float64 {
		v /= 1000
		return -math.Copysign(min(v*v/(2*flingBrake), flingScale*most), v)
	}
	g := &fling{f: f, x: far(vx, w), y: far(vy, h)}
	seconds := min(2, v/2300)
	g.d = time.Duration(seconds * float64(time.Second))
	slope := v * seconds / math.Abs(g.y)
	if math.Abs(vx) > math.Abs(vy) {
		slope = v * seconds / math.Abs(g.x)
	}
	x1, y1 := 0.2, 1.0
	if slope*x1 < 1 {
		y1 = x1 * slope
	} else {
		x1 = y1 / slope
	}
	g.ease, _ = css.ParseEase(fmt.Sprintf("cubic-bezier(%f, %f, 0.55, 1)", x1, y1))
	g.aheadX, g.aheadY = -vx*flingAhead/1000, -vy*flingAhead/1000
	p.fling = g
	p.frameDirty = true
}

// stepFling scrolls on, and returns how long until the next step, 0 for none.
func (p *Page) stepFling(now time.Time) time.Duration {
	g := p.fling
	if g == nil {
		return 0
	}
	if g.start.IsZero() {
		g.start = now
		return 16 * time.Millisecond
	}
	part, wait := 1.0, time.Duration(0)
	if d := now.Sub(g.start); d < g.d {
		part, wait = g.ease.At(d.Seconds()/g.d.Seconds()), 16*time.Millisecond
	}
	x, y := math.Round(g.aheadX+g.x*part), math.Round(g.aheadY+g.y*part) // it stops at whole pixels
	dx, dy := x-g.doneX, y-g.doneY
	g.doneX, g.doneY = x, y
	if wait == 0 {
		p.fling = nil
	}
	if dx != 0 || dy != 0 {
		p.pan(g.f, dx, dy)
	}
	return wait
}
