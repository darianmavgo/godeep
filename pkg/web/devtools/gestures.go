package devtools

import (
	"math"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// Gestures that the browser makes itself: Input.synthesizeTapGesture,
// synthesizeScrollGesture and synthesizePinchGesture (Chromium's synthetic_*_gesture.cc),
// and emulateTouchFromMouseEvent.

const (
	gestureStep  = 16 * time.Millisecond
	gestureSpeed = 800 // CSS pixels a second
	gestureSlop  = 15  // what content takes from a drag before it scrolls
	gestureStop  = 100 * time.Millisecond
	fingerOne    = 1 << 20 // the ID of a finger here, which no client can give
)

type gesture struct {
	in   *input
	page *content.Page
	done func(any, error)
}

// gesture is what c asks for, to be answered when it is over.
func (in *input) gesture(c *Call) (*gesture, error) {
	if c.Page == nil || c.Page.Runtime == nil {
		return nil, &Error{Code: internalError, Message: "Internal error"}
	}
	return &gesture{in: in, page: c.Page, done: c.Later()}, nil
}

// send gives the page an event, and goes on with next once that is done, d later.
func (g *gesture) send(d time.Duration, fn func(p *content.Page, focused *dom.Node) content.ClickResult, next func()) {
	g.in.send(g.page, content.Held{}, fn, func() { g.after(d, next) })
}

func (g *gesture) after(d time.Duration, next func()) {
	g.in.s.target.Do(func(p *content.Page) {
		if p != g.page || p == nil || p.Runtime == nil { // it led to another page
			g.done(nil, nil)
			return
		}
		p.Runtime.After(d, next)
	})
}

func insidePage(p *content.Page, x, y float64) bool {
	_, _, w, h, _ := p.Visual()
	return x >= 0 && y >= 0 && x < w && y < h
}

var sources = map[string]bool{"": true, "default": true, "touch": true, "mouse": true}

func (in *input) tap(c *Call) (any, error) {
	var a struct {
		X, Y     float64
		Duration *int
		TapCount *int
		Source   string `json:"gestureSourceType"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "x", "y"); err != nil {
		return nil, err
	}
	d, n := 50, 1
	if a.Duration != nil {
		d = *a.Duration
	}
	if a.TapCount != nil {
		n = *a.TapCount
	}
	switch {
	case d < 0:
		return nil, invalid("Duration must be non-negative")
	case n < 0:
		return nil, invalid("Tap count must be non-negative")
	case c.Page != nil && !insidePage(c.Page, a.X, a.Y):
		return nil, invalid("Position out of bounds")
	case !sources[a.Source]:
		return nil, invalid("Unknown gestureSourceType")
	case n == 0:
		return nil, nil
	}
	g, err := in.gesture(c)
	if err != nil {
		return nil, err
	}
	stay := time.Duration(d) * time.Millisecond
	var one func()
	one = func() {
		if n--; n < 0 {
			g.done(nil, nil)
			return
		}
		if a.Source == "mouse" {
			g.send(stay, func(p *content.Page, focused *dom.Node) content.ClickResult {
				x, y := pointOnPage(p, a.X, a.Y)
				p.Held, p.Extend, p.NewTab = content.Held{Still: true}, false, false
				defer func() { p.Held.Still = false }()
				return p.Press(x, y, focused)
			}, func() {
				g.send(gestureStep, func(p *content.Page, focused *dom.Node) content.ClickResult {
					x, y := pointOnPage(p, a.X, a.Y)
					return p.Release(x, y, focused)
				}, one)
			})
			return
		}
		start := time.Now()
		g.press(start, stay, a.X, a.Y, func() { g.lift(start.Add(stay), one) })
	}
	one()
	return nil, nil
}

// toldAt is a finger of a tap or a scroll. In Chromium for desktops only the page hears
// of it: no click and no scroll come of it, since such touches go past what makes them
// (SyntheticGestureTargetAura::DispatchWebTouchEventToPlatform).
func toldAt(when time.Time, x, y float64) content.Finger {
	f := fingerAt(fingerOne, when, x, y)
	f.Told = true
	return f
}

func fingerAt(id int, when time.Time, x, y float64) content.Finger {
	return content.Finger{ID: id, X: x, Y: y, RadiusX: 1, RadiusY: 1, Force: 1, When: when}
}

func (g *gesture) press(when time.Time, d time.Duration, x, y float64, next func()) {
	g.send(d, func(p *content.Page, focused *dom.Node) content.ClickResult {
		p.Held = content.Held{}
		return p.FingerDown(onPage(p, []content.Finger{toldAt(when, x, y)})[0], focused)
	}, next)
}

func (g *gesture) lift(when time.Time, next func()) {
	g.send(gestureStep, func(p *content.Page, focused *dom.Node) content.ClickResult {
		return p.FingerUp(fingerOne, when, focused)
	}, next)
}

// eased is how much of a way is behind after part of its time: slower at both ends.
func eased(part, speed float64) float64 {
	width := math.Sqrt(speed) / 100
	return (math.Atan(width*part-width/2) + math.Atan(width/2)) / (2 * math.Atan(width/2))
}

func (in *input) scroll(c *Call) (any, error) {
	var a struct {
		X, Y                                           float64
		XDistance, YDistance, XOverscroll, YOverscroll *float64
		PreventFling                                   *bool
		Speed, RepeatCount, RepeatDelayMs              *int
		Source                                         string `json:"gestureSourceType"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "x", "y"); err != nil {
		return nil, err
	}
	speed, again, delay := gestureSpeed, 0, 250
	for _, v := range []struct{ to, from *int }{{&speed, a.Speed}, {&again, a.RepeatCount}, {&delay, a.RepeatDelayMs}} {
		if v.from != nil {
			*v.to = *v.from
		}
	}
	switch {
	case !float32s(or(a.XDistance, 0), or(a.YDistance, 0), or(a.XOverscroll, 0), or(a.YOverscroll, 0)):
		return nil, invalid("Invalid scroll distance")
	case speed <= 0:
		return nil, invalid("Speed must be positive")
	case again < 0:
		return nil, invalid("Repeat count must be non-negative")
	case delay < 0:
		return nil, invalid("Repeat delay must be non-negative")
	case c.Page != nil && !insidePage(c.Page, a.X, a.Y):
		return nil, invalid("Position out of bounds")
	case !sources[a.Source]:
		return nil, invalid("Unknown gestureSourceType")
	}
	g, err := in.gesture(c)
	if err != nil {
		return nil, err
	}
	var ways [][2]float64
	if a.XDistance != nil || a.YDistance != nil {
		ways = append(ways, [2]float64{or(a.XDistance, 0), or(a.YDistance, 0)})
	}
	if a.XOverscroll != nil || a.YOverscroll != nil {
		ways = append(ways, [2]float64{-or(a.XOverscroll, 0), -or(a.YOverscroll, 0)})
	}
	var far float64
	for _, w := range ways {
		far += math.Hypot(w[0], w[1])
	}
	var one func()
	over := func() {
		if again--; again < 0 {
			g.done(nil, nil)
			return
		}
		g.after(time.Duration(delay)*time.Millisecond, one)
	}
	finger := a.Source == "touch"
	if finger && len(ways) > 0 {
		if l := math.Hypot(ways[0][0], ways[0][1]); l > 0 {
			ways[0][0], ways[0][1] = ways[0][0]*(l+gestureSlop)/l, ways[0][1]*(l+gestureSlop)/l
		}
	}
	one = func() {
		if far == 0 {
			over()
			return
		}
		if finger {
			g.press(time.Now(), gestureStep, a.X, a.Y, func() {
				g.along(ways, float64(speed), a.X, a.Y, true, func() {
					stop := gestureStop
					if a.PreventFling != nil && !*a.PreventFling {
						stop = 0
					}
					g.after(stop, func() { g.lift(time.Now(), over) })
				})
			})
			return
		}
		g.along(ways, float64(speed), a.X, a.Y, false, over)
	}
	one()
	return nil, nil
}

// along goes the ways one after the other from a point of the window, with the finger
// or by turning the wheel there.
func (g *gesture) along(ways [][2]float64, speed, x, y float64, finger bool, next func()) {
	if len(ways) == 0 {
		next()
		return
	}
	way, start := ways[0], time.Now()
	takes := time.Duration(math.Hypot(way[0], way[1]) / speed * float64(time.Second))
	var wasX, wasY float64
	var step func()
	step = func() {
		part := 1.0
		if gone := time.Since(start); gone < takes {
			part = eased(float64(gone)/float64(takes), speed)
		}
		toX, toY := way[0]*part, way[1]*part
		byX, byY := toX-wasX, toY-wasY
		wasX, wasY = toX, toY
		g.send(gestureStep, func(p *content.Page, _ *dom.Node) (res content.ClickResult) {
			p.Held = content.Held{}
			if finger {
				return p.FingersMove(onPage(p, []content.Finger{toldAt(time.Time{}, x+toX, y+toY)}))
			} else if byX != 0 || byY != 0 {
				docX, docY := pointOnPage(p, x, y)
				return wheel(p, docX, docY, -byX, -byY)
			}
			return res
		}, func() {
			if part < 1 {
				step()
			} else if finger {
				g.along(ways[1:], speed, x+way[0], y+way[1], finger, next)
			} else {
				g.along(ways[1:], speed, x, y, finger, next)
			}
		})
	}
	step()
}

// fromMouse is an event of the mouse that scripts take for a finger's.
func (in *input) fromMouse(c *Call) (any, error) {
	return in.mouseAs(c, "touch")
}

// touchpadPinch is what synthesizePinchGesture does unless it is asked for touch: a pinch
// of a touchpad around x, y. Scripts hear of it as a wheel with Ctrl, and one that prevents
// the first of these keeps the page as it is.
func (g *gesture) touchpadPinch(x, y, factor, speed float64) {
	_, _, _, _, first := g.page.Visual()
	first /= g.page.DeviceScale()
	takes := time.Duration((max(factor, 1/factor) - 1) * 200 / speed * float64(time.Second)) // Chromium's guess at the way for that
	start, was, told, stopped := time.Now(), 1.0, false, false
	var step func()
	step = func() {
		part := 1.0
		if gone := time.Since(start); gone < takes {
			part = float64(gone) / float64(takes)
		}
		to := 1 + (factor-1)*part
		g.send(gestureStep, func(p *content.Page, _ *dom.Node) (res content.ClickResult) {
			by := to / was
			was = to
			if by == 1 {
				return res
			}
			_, _, _, _, s := p.Visual()
			at := content.Glass{X: x * first, Y: y * first}
			docX, docY := p.UnderGlass(at)
			p.Held = content.Held{Ctrl: true}
			res = p.WheelEvent(docX, docY, 0, -100*math.Log(by)/s, told)
			p.Held = content.Held{}
			if stopped = stopped || !told && !res.Default; !stopped {
				told = true
				p.ZoomBy(by, at)
				res.Changed = true
			}
			return res
		}, func() {
			if part < 1 {
				step()
				return
			}
			g.done(nil, nil)
		})
	}
	g.after(gestureStep, step)
}

// pinch has the page of an emulated device zoom, or two fingers go apart or together.
func (in *input) pinch(c *Call) (any, error) {
	var a struct {
		X, Y          float64
		ScaleFactor   float64
		RelativeSpeed *int
		Source        string `json:"gestureSourceType"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "x", "y", "scaleFactor"); err != nil {
		return nil, err
	}
	speed := gestureSpeed
	if a.RelativeSpeed != nil {
		speed = *a.RelativeSpeed
	}
	switch {
	case a.ScaleFactor < 0.001 || a.ScaleFactor > 1000:
		return nil, invalid("scaleFactor must be between 0.001 and 1000")
	case speed <= 0 || speed > 1000000:
		return nil, invalid("relativeSpeed must be between 1 and 1000000")
	case c.Page != nil && !insidePage(c.Page, a.X, a.Y):
		return nil, invalid("Position out of bounds")
	case !sources[a.Source]:
		return nil, invalid("Unknown gestureSourceType")
	case a.ScaleFactor == 1:
		return nil, nil
	}
	g, err := in.gesture(c)
	if err != nil {
		return nil, err
	}
	if a.Source != "touch" {
		g.touchpadPinch(a.X, a.Y, a.ScaleFactor, float64(speed))
		return nil, nil
	}
	const least, slop = 125.0 / 2, 30.0 / 2 // for one finger
	from, to := least, (least+slop)*a.ScaleFactor
	if a.ScaleFactor < 1 {
		from, to = least/a.ScaleFactor+slop, least
	}
	takes := time.Duration(2 * math.Abs(to-from) / float64(speed) * float64(time.Second))
	two := func(p *content.Page, far float64) []content.Finger {
		one, other := toldAt(time.Time{}, a.X, a.Y-far), toldAt(time.Time{}, a.X, a.Y+far)
		other.ID++
		return onPage(p, []content.Finger{one, other})
	}
	start := time.Now()
	var step func()
	step = func() {
		part := 1.0
		if gone := time.Since(start); gone < takes {
			part = float64(gone) / float64(takes)
		}
		g.send(gestureStep, func(p *content.Page, _ *dom.Node) content.ClickResult {
			return p.FingersMove(two(p, from+(to-from)*part))
		}, func() {
			if part < 1 {
				step()
				return
			}
			g.send(0, func(p *content.Page, focused *dom.Node) content.ClickResult {
				p.FingerUp(fingerOne+1, time.Time{}, focused)
				return p.FingerUp(fingerOne, time.Time{}, focused)
			}, func() { g.done(nil, nil) })
		})
	}
	g.send(gestureStep, func(p *content.Page, focused *dom.Node) (res content.ClickResult) {
		p.Held = content.Held{}
		for _, f := range two(p, from) {
			res = p.FingerDown(f, focused)
		}
		return res
	}, step)
	return nil, nil
}
