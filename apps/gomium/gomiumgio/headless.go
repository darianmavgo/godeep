package gomiumgio

import (
	"context"
	"image"
	"sync"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// Unshown is where a window that isn't on the screen would be, in dp, as in Chromium: on a
// screen of that size, with room for the borders that a window has.
type Unshown struct {
	Scale float32

	mu     sync.Mutex
	screen image.Point
	at     image.Rectangle // while its mode is ""
	mode   string          // or "maximized", "minimized" and "fullscreen"
	before string          // the full screen
	top    int             // where the page begins
}

// NewUnshown is for a window of that size, or of Chromium's own if it is empty.
func NewUnshown(size image.Point, scale float32) *Unshown {
	u := &Unshown{Scale: scale, screen: image.Pt(800, 600), top: 87}
	corner := image.Pt(10, 10)
	if size == (image.Point{}) {
		size = image.Pt(780, 580)
	}
	u.at = image.Rectangle{Min: corner, Max: corner.Add(size)}
	return u
}

// The room that Chromium's own window takes around a page (measured in 162 on Windows), and
// the least it keeps.
const (
	unshownSides = 18
	unshownTop   = 96
	fullTop      = 105 // maximized
	leastWide    = 522
	leastHigh    = 98
)

func (u *Unshown) area() image.Rectangle {
	if u.mode == "maximized" || u.mode == "fullscreen" {
		return image.Rectangle{Max: u.screen}
	}
	return u.at
}

func (u *Unshown) px(p image.Point) image.Point {
	return image.Pt(int(float32(p.X)*u.Scale), int(float32(p.Y)*u.Scale))
}

// Place is Options.Place.
func (u *Unshown) Place() (Place, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	at, screen := u.area(), image.Rectangle{Max: u.px(u.screen)}
	in := at.Min
	if u.mode != "fullscreen" {
		in = in.Add(image.Pt(unshownSides/2, 0))
	}
	return Place{Screen: screen, Free: screen, Window: image.Rectangle{Min: u.px(at.Min), Max: u.px(at.Max)}, Contents: u.px(in)}, true
}

// drawn is how large the part of the window is that Gomium draws, and whether anyone sees it.
func (u *Unshown) drawn() (image.Point, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	size := u.area().Size()
	switch u.mode {
	case "maximized":
		size = size.Sub(image.Pt(unshownSides, fullTop-u.top))
	case "fullscreen":
	default:
		size = size.Sub(image.Pt(unshownSides, unshownTop-u.top))
	}
	return u.px(size), u.mode != "minimized"
}

// Shape is Options.Shape.
func (u *Unshown) Shape() *Shape {
	return &Shape{
		Mode: func() string {
			u.mu.Lock()
			defer u.mu.Unlock()
			return u.mode
		},
		SetMode: func(mode string) {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.mode = mode
		},
		Put: func(at image.Rectangle) error {
			u.mu.Lock()
			defer u.mu.Unlock()
			at.Max.X, at.Max.Y = max(at.Max.X, at.Min.X+leastWide), max(at.Max.Y, at.Min.Y+leastHigh)
			u.at = at
			return nil
		},
		Restored: func() image.Rectangle {
			u.mu.Lock()
			defer u.mu.Unlock()
			return u.at
		},
	}
}

// Fullscreen is Options.Fullscreen.
func (u *Unshown) Fullscreen() *Fullscreen {
	return &Fullscreen{
		Set: func(on bool) {
			u.mu.Lock()
			defer u.mu.Unlock()
			switch {
			case on == (u.mode == "fullscreen"):
			case on:
				u.before, u.mode = u.mode, "fullscreen"
			default:
				u.mode = u.before
			}
		},
		On: func() bool {
			u.mu.Lock()
			defer u.mu.Unlock()
			return u.mode == "fullscreen"
		},
	}
}

// Headless runs the window without one on the screen, as Chromium does with --headless: its
// pages take themselves for shown, and only the developer tools see them. It ends with ctx, or
// once closed is; the caller has Options.Close close that.
func (w *Window) Headless(ctx context.Context, u *Unshown, closed <-chan struct{}) {
	var ops op.Ops
	var router input.Router
	const least = 16 * time.Millisecond // between two frames
	timer := time.NewTimer(0)
	defer timer.Stop()
	next := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-closed:
			return
		case <-w.wake:
		case <-timer.C:
		}
		if d := time.Until(next); d > 0 {
			time.Sleep(d)
		}
		now := time.Now()
		next = now.Add(least)
		ops.Reset()
		size, seen := u.drawn()
		gtx := layout.Context{Ops: &ops, Now: now, Source: router.Source(), Metric: unit.Metric{PxPerDp: u.Scale, PxPerSp: u.Scale}, Constraints: layout.Exact(size)}
		if !seen {
			w.Unseen(gtx)
		} else if w.Frame(gtx); w.settle(u) {
			timer.Reset(0)
		}
		router.Frame(&ops)
		if at, ok := router.WakeupTime(); ok {
			timer.Reset(max(0, time.Until(at)))
		}
	}
}

// settle has u know where the page begins, and reports whether that is news.
func (w *Window) settle(u *Unshown) bool {
	v := w.view.Load()
	u.mu.Lock()
	defer u.mu.Unlock()
	if v == nil || u.mode == "fullscreen" {
		return false
	}
	top := int(float64(v.top)/v.dp + 0.5)
	was := u.top
	u.top = top
	return top != was
}
