package gomiumgio

import (
	"context"
	"image"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// Headless runs the window without one on the screen, as Chromium does with --headless: its
// pages take themselves for shown, and only the developer tools see them. It ends with ctx, or
// once closed is; the caller has Options.Close close that.
func (w *Window) Headless(ctx context.Context, size image.Point, scale float32, closed <-chan struct{}) {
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
		w.Frame(layout.Context{Ops: &ops, Now: now, Source: router.Source(), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(size)})
		router.Frame(&ops)
		if at, ok := router.WakeupTime(); ok {
			timer.Reset(max(0, time.Until(at)))
		}
	}
}
