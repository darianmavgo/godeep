package gofargio

import (
	"image"
	"math"
	"sync/atomic"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
	weblayout "godeep/pkg/web/layout"
)

// A page's scripts can run for longer than a frame. So its tasks run on a
// goroutine of their own, which has the page to itself meanwhile: webState.page
// is nil, and webState.away is what the window knows of it. The window waits a
// moment for it. If it takes longer, the window goes on with the last picture:
// it scrolls that, and keeps clicks and keys for when the page is back.

// tickWait is how long a frame waits for the page's tasks. Most end sooner,
// and then the frame shows what they did.
const tickWait = 10 * time.Millisecond

// maxHeld is how many clicks and keys are kept for a page that is away.
const maxHeld = 256

// awayPage is a page whose tasks are running.
type awayPage struct {
	page  *content.Page // only for what is safe to call from any goroutine
	done  chan struct{}
	state atomic.Int32 // awayRunning, then one of the others
	tick  tickResult   // set before done is closed

	url, title string
	focused    *dom.Node
	typing     bool // focused is a text field
	scripted   *dom.Node
	box        *weblayout.Box
}

const (
	awayRunning = iota
	awayDone    // the window has the page again
	awayLeft    // the window doesn't want it back
)

type tickResult struct {
	dirty, wantsFrame bool
	wait              time.Duration
}

// heldEvent is an event for a page that was away, and where it was scrolled.
type heldEvent struct {
	ev      event.Event
	scrollY float64
}

// sendAway runs the page's tasks, and lays it out if they changed it.
func (w *Tab) sendAway(viewCSSW float64) {
	ws := &w.web
	p := ws.page
	a := &awayPage{
		page: p, done: make(chan struct{}), url: p.URL, title: p.Title,
		focused: ws.focused, typing: isTextInput(ws.focused), scripted: ws.scriptFocus, box: ws.box,
	}
	scrollY := ws.scrollY
	ws.away, ws.page, ws.focused, ws.scriptFocus, ws.box = a, nil, nil, nil, nil
	w.opt.Go("gofar-page", func() {
		defer func() {
			if !a.state.CompareAndSwap(awayRunning, awayDone) {
				_ = p.Close()
			}
			close(a.done)
			w.poke()
		}()
		t := &a.tick
		t.dirty, t.wait, t.wantsFrame = p.Tick()
		if t.dirty && a.state.Load() == awayRunning {
			p.ScrollTo(0, scrollY)
			p.LayoutBox(viewCSSW, a.focused)
		}
	})
}

// takeBack takes the page back if its tasks have ended, waiting for that for
// at most wait. A negative wait has no end but the tab's.
func (w *Tab) takeBack(wait time.Duration) bool {
	ws := &w.web
	a := ws.away
	if a == nil {
		return true
	}
	select {
	case <-a.done:
	default:
		if wait == 0 {
			return false
		}
		var late <-chan time.Time
		if wait > 0 {
			t := time.NewTimer(wait)
			defer t.Stop()
			late = t.C
		}
		select {
		case <-a.done:
		case <-late:
			return false
		case <-w.ctx.Done():
			return false
		}
	}
	ws.away = nil
	ws.page, ws.focused, ws.scriptFocus, ws.box = a.page, a.focused, a.scripted, a.box
	ws.page.ScrollTo(0, ws.scrollY)
	ws.ticked, ws.tick = true, a.tick
	if a.tick.dirty {
		ws.dirtyLayout, ws.dirtyPaint = true, true
		w.syncWebFocus()
	}
	return true
}

// leave gives up a page that is away: it's closed when its tasks end.
func (a *awayPage) leave() {
	if !a.state.CompareAndSwap(awayRunning, awayLeft) {
		_ = a.page.Close()
	}
}

// shown is the page, also while it's away. Then only what is safe to call from
// any goroutine may be used.
func (ws *webState) shown() *content.Page {
	if ws.away != nil {
		return ws.away.page
	}
	return ws.page
}

func (ws *webState) has() bool { return ws.page != nil || ws.away != nil }

func (ws *webState) url() string {
	switch {
	case ws.away != nil:
		return ws.away.url
	case ws.page != nil:
		return ws.page.URL
	}
	return ""
}

func (ws *webState) title() string {
	switch {
	case ws.away != nil:
		return ws.away.title
	case ws.page != nil:
		return ws.page.Title
	}
	return ""
}

// typing reports whether the keyboard is with a text field of the page.
func (ws *webState) typing() bool {
	if ws.away != nil {
		return ws.away.typing
	}
	return isTextInput(ws.focused)
}

func (ws *webState) hasFocus() bool {
	return ws.focused != nil || ws.away != nil && ws.away.focused != nil
}

// pageScrolled tells the page where it is scrolled to, if it's here.
func (ws *webState) pageScrolled() {
	if ws.page != nil {
		ws.page.ScrollTo(0, ws.scrollY)
	}
}

// awayView shows the last picture of a page that is away.
func (w *Tab) awayView(gtx layout.Context, size image.Point, scale, viewCSSH float64) {
	ws := &w.web
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &ws.viewTag)
	for {
		ev, ok := w.nextWebEvent(gtx)
		if !ok {
			break
		}
		w.awayEvent(gtx, ev, size, scale, viewCSSH)
	}
	if ws.cacheValid {
		img := ws.cacheImg
		n := img.PixOffset(img.Rect.Max.X-1, img.Rect.Max.Y-1)
		back := focusCyan
		back.R, back.G, back.B, back.A = img.Pix[n], img.Pix[n+1], img.Pix[n+2], 0xff
		paint.Fill(gtx.Ops, back) // where the picture ends
		by := ws.cacheScrollY - int(math.Round(ws.scrollY*scale))
		st := op.Offset(image.Pt(0, by)).Push(gtx.Ops)
		cl := clip.Rect{Max: ws.cacheSize}.Push(gtx.Ops)
		ws.cacheOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		cl.Pop()
		st.Pop()
		w.paintFindHighlights(gtx, size, scale)
		w.paintWebClickFeedback(gtx, size, scale)
		w.paintRing(gtx, size, scale)
	}
	w.paintScrollbar(gtx, size, viewCSSH)
	w.paintActionToast(gtx, size)
}

// awayEvent scrolls at once and keeps the rest for the page.
func (w *Tab) awayEvent(gtx layout.Context, ev event.Event, size image.Point, scale, viewCSSH float64) {
	ws := &w.web
	switch e := ev.(type) {
	case pointer.Event:
		if w.scrollbarEvent(gtx, e, size, viewCSSH) {
			return
		}
		switch e.Kind {
		case pointer.Scroll:
			w.scrollWheel(float64(e.Scroll.Y) / scale)
			gtx.Execute(op.InvalidateCmd{})
			return
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: &ws.viewTag})
		default:
			return
		}
	case key.Event:
		if e.State != key.Press {
			return
		}
	case key.EditEvent:
	default:
		return
	}
	if len(ws.held) < maxHeld {
		ws.held = append(ws.held, heldEvent{ev, ws.scrollY})
	}
}
