package devtools

import (
	"maps"
	"math"
	"slices"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// Input.dispatchTouchEvent: fingers on the page, as Chromium's input_handler.cc makes
// events of what a client says.

const (
	mostFingers = 16
	lastFinger  = 31 // the highest ID
)

type touchPoint struct {
	X, Y             *float64
	RadiusX, RadiusY *float64
	RotationAngle    *float64
	ID               *float64
	pointerProps
	Force *float64 `json:"force"`
}

func or(v *float64, other float64) float64 {
	if v == nil {
		return other
	}
	return *v
}

func (in *input) touch(c *Call) (any, error) {
	var a struct {
		Type        string
		TouchPoints []touchPoint
		Modifiers   int
		Timestamp   float64 // seconds since 1970
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if err := need(c, "type", "touchPoints"); err != nil {
		return nil, err
	}
	for _, at := range a.TouchPoints {
		if at.X == nil || at.Y == nil {
			return nil, &Error{Code: invalidParams, Message: "Invalid parameters", Data: "Failed to deserialize params.touchPoints - BINDINGS: mandatory field missing"}
		}
	}
	switch {
	case !slices.Contains([]string{"touchStart", "touchMove", "touchEnd", "touchCancel"}, a.Type):
		return nil, invalid("Unexpected event type '%s'", a.Type)
	case (a.Type == "touchStart" || a.Type == "touchMove") && len(a.TouchPoints) == 0:
		return nil, invalid("TouchStart and TouchMove must have at least one touch point.")
	case a.Type == "touchCancel" && len(a.TouchPoints) > 0:
		return nil, invalid("TouchCancel must not have any touch points.")
	case a.Type != "touchStart" && len(in.fingers) == 0:
		return nil, invalid("Must send a TouchStart first to start a new touch.")
	}
	var when time.Time
	if a.Timestamp > 0 {
		when = time.UnixMicro(int64(a.Timestamp * 1e6))
	}
	points, named := map[int]content.Finger{}, 0
	for i, at := range a.TouchPoints {
		id := i
		if at.ID != nil {
			named++
			if math.Abs(*at.ID) > math.MaxInt32 {
				return nil, invalid("TouchPoint id is out of valid range.")
			}
			if id = int(*at.ID); *at.ID < 0 || *at.ID > lastFinger {
				return nil, invalid("TouchPoint id '%d' is out of valid range.", id)
			}
		}
		f := content.Finger{ID: id, X: *at.X, Y: *at.Y, RadiusX: or(at.RadiusX, 1), RadiusY: or(at.RadiusY, 1), Angle: or(at.RotationAngle, 0), Force: or(at.Force, 1), When: when}
		if !float32s(f.X, f.Y) {
			return nil, invalid("Invalid coordinates")
		}
		if !float32s(f.RadiusX, f.RadiusY, f.Angle) {
			return nil, invalid("Invalid touch point dimensions")
		}
		at.pointerProps.Force = f.Force
		if err := at.check(); err != nil {
			return nil, err
		}
		points[id] = f
	}
	if named > 0 && named < len(a.TouchPoints) {
		return nil, invalid("All or none of the provided TouchPoints must supply ids.")
	}
	all := maps.Clone(in.fingers)
	if all == nil {
		all = map[int]content.Finger{}
	}
	// do is what the page hears, one after the other.
	var do []func(p *content.Page, focused *dom.Node) content.ClickResult
	var moved []content.Finger
	move := func() {
		if l := moved; len(l) > 0 {
			moved = nil
			do = append(do, func(p *content.Page, _ *dom.Node) content.ClickResult { return p.FingersMove(onPage(p, l)) })
		}
	}
	for _, id := range slices.Sorted(maps.Keys(points)) {
		at := points[id]
		was, there := all[id]
		if a.Type == "touchEnd" {
			delete(all, id)
			if there {
				do = append(do, func(p *content.Page, focused *dom.Node) content.ClickResult { return p.FingerUp(id, when, focused) })
			}
			continue
		}
		if all[id] = at; len(all) > mostFingers {
			return nil, &Error{Code: serverError, Message: "Exceeded maximum touch points limit of 16"}
		}
		if there {
			if was.X != at.X || was.Y != at.Y {
				moved = append(moved, at)
			}
			continue
		}
		move()
		do = append(do, func(p *content.Page, focused *dom.Node) content.ClickResult {
			return p.FingerDown(onPage(p, []content.Finger{at})[0], focused)
		})
	}
	move()
	if len(a.TouchPoints) == 0 && a.Type == "touchCancel" {
		clear(all)
		do = append(do, func(p *content.Page, _ *dom.Node) content.ClickResult {
			p.FingersCancel()
			return content.ClickResult{Changed: true}
		})
	} else if len(a.TouchPoints) == 0 {
		for _, id := range slices.Sorted(maps.Keys(all)) {
			do = append(do, func(p *content.Page, focused *dom.Node) content.ClickResult { return p.FingerUp(id, when, focused) })
		}
		clear(all)
	}
	in.fingers = all
	if len(do) == 0 {
		return nil, nil
	}
	held := heldOf(a.Modifiers)
	return in.touchAtFrame(c, held, func(p *content.Page, focused *dom.Node) (res content.ClickResult) {
		for _, fn := range do {
			p.Held = held
			one := fn(p, focused)
			if one.Blur {
				focused = nil
			} else if one.Focus != nil {
				focused = one.Focus
			}
			if one.Focus == nil && !one.Blur {
				one.Focus, one.Blur = res.Focus, res.Blur
			}
			one.Changed, one.Handled = one.Changed || res.Changed, one.Handled || res.Handled
			if res = one; res.Navigate != "" || res.Post != nil {
				break
			}
		}
		return res
	})
}

// waitingTouch is a touch that the page hears of after its next frame.
type waitingTouch struct {
	send   func()
	answer func(any, error)
}

// touchWait is how long a touch waits for a frame at most: a page that nobody sees has none.
const touchWait = 100 * time.Millisecond

// touchAtFrame is act for a touch. Chromium's compositor gives a page those with its
// frames, so callbacks that wait for one, and what they post, come first.
func (in *input) touchAtFrame(c *Call, held content.Held, fn func(p *content.Page, focused *dom.Node) content.ClickResult) (any, error) {
	p := c.Page
	if p == nil || p.Runtime == nil {
		return in.act(c, held, fn)
	}
	if len(in.touches) == 0 { // else it goes with those before it
		if !p.Runtime.AfterFrame(func() { in.sendTouches(p) }) {
			return in.act(c, held, fn)
		}
		p.Runtime.After(touchWait, func() { in.sendTouches(p) })
	}
	answer := c.Later()
	in.touches = append(in.touches, waitingTouch{func() { in.send(p, held, fn, func() { answer(nil, nil) }) }, answer})
	return nil, nil
}

func (in *input) sendTouches(p *content.Page) {
	if p != in.s.page {
		return
	}
	l := in.touches
	in.touches = nil
	for _, t := range l {
		t.send()
	}
}

// leaveTouches answers those that no page will hear of.
func (in *input) leaveTouches() {
	l := in.touches
	in.touches = nil
	for _, t := range l {
		t.answer(nil, nil)
	}
}

// onPage are fingers with the places of the document that they are at in the window.
func onPage(p *content.Page, l []content.Finger) []content.Finger {
	l = slices.Clone(l)
	for i := range l {
		l[i].X, l[i].Y = pointOnPage(p, l[i].X, l[i].Y)
	}
	return l
}

// pointOnPage is the point of the document at x, y of the window, which a device that is
// shown smaller has more of the page in, and an enlarged page less.
func pointOnPage(p *content.Page, x, y float64) (docX, docY float64) {
	_, _, left, top := p.Viewport()
	s := p.DeviceScale()
	atX, atY, _, _, _ := p.Visual()
	return x/s + left + atX, y/s + top + atY
}
