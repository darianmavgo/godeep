// Package gioapp runs a Gio UI (gioui.org: layout, widgets, Material) in a
// godeep window. Apps are Gio; the desktop's chrome (bar, tray, menus) is
// GDL (docs/os/GUI.md §9, decided 2026-12-09).
//
// Gio's own app package needs a host OS and a GPU API. Here the window's
// goroutine owns the whole loop instead: it lays out a frame, draws what the
// frame changes on the CPU (paint.go, third_party/gioui cpurender) into the
// wm.Window's pixels and presents that, then waits for input, a resize or
// Gio's next animation tick. A frame that changes nothing draws nothing.
package gioapp

import (
	"bytes"
	"context"
	"image"
	"io"
	"strings"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	kinput "godeep/kernel/input"
	"godeep/kernel/wm"
)

// Options for Run.
type Options struct {
	// Scale is pixels per dp and per sp: the display's scale (2 on the
	// Mac's Retina panel). Zero means 1.
	Scale float32
	// Text, when it is set, is how much larger than Scale text is (1: not).
	// It is asked for every frame.
	Text func() float32
	// ReadClipboard returns UTF-8 clipboard bytes for Gio's Ctrl/Cmd+V paste.
	ReadClipboard func() []byte
	// WriteClipboard stores UTF-8 clipboard bytes from Gio's Ctrl/Cmd+C/X.
	WriteClipboard func([]byte)
	// Wake, when it is set, asks for a new frame: the app's own
	// goroutines send on it when they have news (a page loaded).
	Wake <-chan struct{}
	// Drop, when it is set, gets what is dropped on the window, on Run's
	// goroutine; returning false types it where the caret is, which is
	// also what happens without one.
	Drop func(wm.Drop) bool
	// RightClick, when it is set, takes the right button instead of the
	// app, with where it went down in the window (pixels), on Run's
	// goroutine; the app sees neither the press nor its release. Without
	// it the app gets them as Gio's secondary button.
	RightClick func(at image.Point)
	// MayClose, when it is set, is asked when the window's close button is
	// clicked, on Run's goroutine: false keeps the window open, and the app
	// closes it later if it wants to.
	MayClose func() bool
	// Drawn, when it is set, is told of every frame what took how long, on
	// Run's goroutine.
	Drawn func(Times)
}

// Times is what a frame took.
type Times struct {
	Begun time.Time
	Frame time.Duration // the app's own work
	Draw  time.Duration // drawing what that made
	Give  time.Duration // giving it to the window manager, which may have to finish the last one first
}

// Run shows frame in w until ctx ends (it returns ctx's error) or the
// window's close button is clicked (it returns nil; closing the window is
// then the caller's: end w's ctx). frame lays out one frame; it runs on
// Run's goroutine, so it may keep state without locks.
//
// Every frame starts white: paint a background (paint.Fill) to change it.
func Run(ctx context.Context, w *wm.Window, opt Options, frame func(gtx layout.Context)) error {
	scale := opt.Scale
	if scale <= 0 {
		scale = 1
	}
	var (
		router input.Router
		ops    op.Ops
		tr     = translator{scale: scale, start: time.Now()}
		pt     painter
		timer  = time.NewTimer(time.Hour)
		cursor pointer.Cursor
	)
	defer timer.Stop()
	draw := func() error {
		t := Times{Begun: time.Now()}
		b := w.Bounds()
		ops.Reset()
		text := scale
		if opt.Text != nil {
			text *= opt.Text()
		}
		gtx := layout.Context{
			Ops: &ops, Now: time.Now(), Source: router.Source(),
			Metric:      unit.Metric{PxPerDp: scale, PxPerSp: text},
			Constraints: layout.Exact(b.Size()),
		}
		frame(gtx)
		router.Frame(&ops)
		if c := router.Cursor(); c != cursor {
			cursor = c
			if err := w.SetPointer(ctx, pointers[c]); err != nil {
				return err
			}
		}
		tr.imeSel, tr.unseen, tr.caret = router.EditorState().Selection.Range, false, false
		pasted := handleClipboard(&router, opt)
		t.Frame = time.Since(t.Begun)
		damage := pt.draw(w.Pix(), w.Stride(), b, &ops)
		t.Draw = time.Since(t.Begun) - t.Frame
		// Gio asks for the next frame (an animation, a blinking caret).
		if pasted {
			timer.Reset(0)
		} else if at, ok := router.WakeupTime(); ok {
			timer.Reset(max(0, time.Until(at)))
		}
		err := w.PresentAreas(ctx, damage.All()) // nothing, if it is empty
		if opt.Drawn != nil {
			t.Give = time.Since(t.Begun) - t.Frame - t.Draw
			opt.Drawn(t)
		}
		return err
	}
	take := func(e kinput.Event) error {
		if tr.early(e) {
			if err := draw(); err != nil {
				return err
			}
		}
		if opt.RightClick != nil && e.Kind == kinput.Button && e.Code == 1 {
			if e.Down {
				opt.RightClick(tr.pos.Round())
			}
			return nil
		}
		router.Queue(tr.events(e)...)
		return nil
	}
	if err := draw(); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-w.CloseRequests():
			if opt.MayClose == nil || opt.MayClose() {
				return nil
			}
		case sz := <-w.Resizes():
			if err := w.Resize(ctx, sz.X, sz.Y); err != nil {
				return err
			}
		case e := <-w.Events():
			if err := take(e); err != nil {
				return err
			}
			// Take what else is waiting before drawing: one frame per batch.
			for more := true; more; {
				select {
				case e := <-w.Events():
					if err := take(e); err != nil {
						return err
					}
				default:
					more = false
				}
			}
		case d := <-w.Drops():
			if opt.Drop == nil || !opt.Drop(d) {
				router.Queue(tr.typed(dropText(d))...)
			}
		case <-timer.C:
		case <-opt.Wake:
		}
		if err := draw(); err != nil {
			return err
		}
	}
}

// dropText is d as text: what was dragged, or its paths.
func dropText(d wm.Drop) string {
	if d.Text != "" {
		return d.Text
	}
	return strings.Join(d.Paths, " ")
}

func handleClipboard(router *input.Router, opt Options) bool {
	if _, content, ok := router.WriteClipboard(); ok && opt.WriteClipboard != nil {
		opt.WriteClipboard(content)
	}
	if router.ClipboardRequested() && opt.ReadClipboard != nil {
		data := opt.ReadClipboard()
		router.Queue(transfer.DataEvent{
			Type: "application/text",
			Open: func() io.ReadCloser {
				return io.NopCloser(bytes.NewReader(data))
			},
		})
		return true
	}
	return false
}
