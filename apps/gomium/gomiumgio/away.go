package gomiumgio

import (
	"image"
	"image/color"
	"math"
	"slices"
	"sync/atomic"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
	weblayout "godeep/pkg/web/layout"
	webpaint "godeep/pkg/web/paint"
)

// A page's scripts can run for longer than a frame. So its tasks run on a
// goroutine of their own, which has the page to itself meanwhile: webState.page
// is nil, and webState.away is what the window knows of it. The window waits a
// moment for it. If it takes longer, the window goes on with the last picture:
// it scrolls that, and keeps clicks and keys for when the page is back.

// tickWait is how long a frame waits for the page's tasks. Most end sooner,
// and then the frame shows what they did.
var tickWait = 10 * time.Millisecond

// maxHeld is how many clicks and keys are kept for a page that is away.
const maxHeld = 256

// awayPage is a page whose tasks are running.
type awayPage struct {
	scrollFree bool               // content.Page.ScrollFree
	wheel      content.WheelHeard // content.Page.HearsWheelHere
	page       *content.Page      // only for what is safe to call from any goroutine
	done       chan struct{}
	since      time.Time
	state      atomic.Int32 // awayRunning, then one of the others
	tick       tickResult   // set before done is closed
	then       func()       // what the window does with an event's result
	late       bool         // a frame has gone by without the page
	// The window has gone on without the page: it wants to know of the end.
	missed atomic.Bool

	url, title string
	icon       image.Image
	focused    *dom.Node
	typing     bool // focused is a text field
	scripted   *dom.Node
	box        *weblayout.Box
	videos     []*content.LateVideo // that go on in the window
	videoOps   []paint.ImageOp

	backPix        webpaint.Sliding
	backImg        *image.NRGBA
	painted        bool
	paintedLeft    int
	paintedScroll  int
	paintedSize    image.Point
	paintedScale   float64
	paintedFocused *dom.Node
	paintedBox     *weblayout.Box
	paintedDocW    float64
	paintedDocH    float64
	dirtyWhy       string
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
	ev               event.Event
	scrollX, scrollY float64
}

// heldFirst reports whether clicks or keys were kept while the page was away. They came
// before its next tasks: a button let go at once isn't held down for as long as the page
// was busy with the press.
func (ws *webState) heldFirst() bool {
	return slices.ContainsFunc(ws.held, func(h heldEvent) bool {
		e, ok := h.ev.(pointer.Event)
		return !ok || e.Kind != pointer.Drag && e.Kind != pointer.Scroll
	})
}

// sendAway runs the page's tasks, and lays it out if they changed it.
func (w *Tab) sendAway(viewCSSW float64) {
	w.runAway(viewCSSW, func(p *content.Page, focused *dom.Node) (tickResult, *dom.Node) {
		var t tickResult
		p.SetHidden(false)
		p.ShowMotion()
		t.dirty, t.wait, t.wantsFrame = p.Tick()
		return t, focused
	}, nil)
}

// script gives the page an event, whose scripts can take long too, and gives
// the window the result.
func (w *Tab) script(run func(p *content.Page, focused *dom.Node) content.ClickResult, then func(content.ClickResult)) {
	ws := &w.web
	var res content.ClickResult
	w.runAway(ws.viewW, func(p *content.Page, focused *dom.Node) (tickResult, *dom.Node) {
		res = run(p, focused)
		if res.Blur {
			focused = nil
		} else if res.Focus != nil {
			focused = res.Focus
		}
		return tickResult{dirty: p.TakeDirty() || res.Changed}, focused
	}, func() { then(res) })
	w.takeBack(max(time.Millisecond, time.Until(ws.waitUntil)))
}

// runAway has the page to itself until run is done, which says what came of
// it and which element has the focus then.
func (w *Tab) runAway(viewCSSW float64, run func(*content.Page, *dom.Node) (tickResult, *dom.Node), then func()) {
	ws := &w.web
	p := ws.page
	a := &awayPage{
		page: p, since: time.Now(), done: make(chan struct{}), then: then, url: p.URL, title: p.Title, icon: p.Icon(), scrollFree: p.ScrollFree, wheel: p.HearsWheelHere(),
		focused: ws.focused, typing: ws.takesText(ws.focused), scripted: ws.scriptFocus, box: ws.box, videos: p.LateVideos(),
	}
	if len(a.videos) > 0 && w == w.win.tab() {
		w.win.pace.video = time.Now()
	}
	scrollX, scrollY := ws.scrollX, ws.scrollY
	var viewPx image.Point
	var scale float64
	var scrollPx, left int
	if ws.cacheValid && ws.cacheSize.X > 0 && ws.cacheSize.Y > 0 && ws.cacheScale > 0 {
		if ws.backImg == nil || ws.backImg.Bounds().Size() != ws.cacheSize {
			ws.backImg = ws.backPix.New(ws.cacheSize)
		}
		a.backPix, a.backImg = ws.backPix, ws.backImg
		ws.backPix, ws.backImg = webpaint.Sliding{}, nil
		viewPx, scale = ws.cacheSize, ws.cacheScale
		scrollPx, left = int(math.Round(scrollY*scale)), int(math.Round(scrollX*scale))
	}
	tools := []*toolsView{w.tools, w.guests}
	parting := slices.Clone(w.parting)
	gone := func() bool { return a.state.Load() != awayRunning }
	w.parting = stillParting(w.parting)
	ws.away, ws.page, ws.focused, ws.scriptFocus, ws.box = a, nil, nil, nil, nil
	w.opt.Go("gomium-page", func() {
		defer func() {
			if !a.state.CompareAndSwap(awayRunning, awayDone) {
				_ = p.Close()
			}
			close(a.done)
			if a.missed.Load() {
				w.poke()
			}
		}()
		w.apart.Store(p)
		defer w.apart.CompareAndSwap(p, nil)
		var focused *dom.Node
		asked := answerTools(parting, p, nil)
		asked = answerTools(tools, p, gone) || asked
		p.SetFocused(!w.toolsKeys.Load())
		a.tick, focused = run(p, a.focused)
		if answerTools(tools, p, gone) || asked {
			a.tick.dirty = p.ConsumeDOMChanged() || a.tick.dirty
		}
		a.dirtyWhy = p.TakeDirtyWhy()
		promoteMoved := !a.tick.dirty && a.backImg != nil && scale > 0 && viewCSSW > 0 && p.MovedArea() > int(viewCSSW*(float64(viewPx.Y)/scale))/3
		if (a.tick.dirty || promoteMoved) && viewCSSW > 0 && a.state.Load() == awayRunning {
			var begun time.Time
			if promoteMoved {
				a.dirtyWhy = "moved:large"
				begun = time.Now()
			}
			p.ShowFrom(scrollX, scrollY)
			if a.backImg != nil && scale > 0 {
				a.backImg.Rect = image.Rect(left, scrollPx, left+viewPx.X, scrollPx+viewPx.Y)
				p.RenderViewport(a.backImg, scale, focused)
				a.backImg.Rect = image.Rect(0, 0, viewPx.X, viewPx.Y)
				a.paintedBox = p.LayoutBox(viewCSSW, focused)
				a.paintedDocW, a.paintedDocH = scrollExtent(a.paintedBox)
				a.painted, a.paintedLeft, a.paintedScroll, a.paintedSize, a.paintedScale, a.paintedFocused = true, left, scrollPx, viewPx, scale, focused
			} else {
				p.LayoutBox(viewCSSW, focused)
			}
			if promoteMoved {
				p.MovedIn(time.Since(begun))
			}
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
			if a.miss() {
				return false
			}
			break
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
			if a.miss() {
				return false
			}
		case <-w.ctx.Done():
			return false
		}
	}
	ws.away = nil
	for _, v := range a.videos {
		v.Done()
	}
	ws.page, ws.focused, ws.scriptFocus, ws.box = a.page, a.focused, a.scripted, a.box
	if a.painted {
		at := ws.box.Anchor(weblayout.View{Top: ws.scrollY, H: ws.viewH})
		if by := at.Moved(a.paintedBox) + ws.page.TakeShift(); by != 0 { // as in EnsureWebLayout; it is painted again there
			ws.scrollY = max(0, min(ws.scrollY+by, a.paintedDocH-ws.viewH))
			ws.scrollTarget += by
			ws.box = a.paintedBox
		}
	}
	ws.page.ShowFrom(ws.scrollX, ws.scrollY)
	if a.painted && a.paintedLeft == int(math.Round(ws.scrollX*a.paintedScale)) && a.paintedScroll == int(math.Round(ws.scrollY*a.paintedScale)) && a.paintedSize == ws.cacheSize &&
		math.Abs(a.paintedScale-ws.cacheScale) < 0.001 && a.paintedFocused == ws.focused {
		_ = ws.page.TakeMoved() // already painted into backImg
		ws.cachePix, ws.cacheImg, ws.backPix, ws.backImg = a.backPix, a.backImg, ws.cachePix, ws.cacheImg
		ws.cacheOp = paint.NewImageOp(&image.RGBA{Pix: ws.cacheImg.Pix, Stride: ws.cacheImg.Stride, Rect: ws.cacheImg.Rect})
		ws.cacheValid = true
		ws.cacheScrollX, ws.cacheScrollY = a.paintedLeft, a.paintedScroll
		ws.cacheFocused = ws.focused
		ws.box = a.paintedBox
		ws.docW, ws.docH = a.paintedDocW, a.paintedDocH
		ws.layoutW = float64(ws.cacheSize.X) / ws.cacheScale
		ws.limits(ws.viewH)
		if ws.scrollY > ws.scrollMx {
			ws.scrollY = ws.scrollMx
		}
		ws.dirtyLayout, ws.dirtyPaint, ws.dirtyWhy = false, false, ""
		ws.videoBlits.Clear()
		ws.paints++
		w.win.pace.countWhole(a.dirtyWhy)
		if a.late {
			ws.page.ShowLate()
		}
		ws.moved = append(ws.moved, ws.page.TakeMoved()...)
	} else {
		if a.backImg != nil {
			ws.backPix, ws.backImg = a.backPix, a.backImg
		}
		if a.late {
			ws.page.ShowLate()
		}
		if a.tick.dirty {
			ws.dirtyLayout, ws.dirtyPaint = true, true
			if ws.dirtyWhy == "" {
				ws.dirtyWhy = a.dirtyWhy
			}
		}
		ws.moved = append(ws.moved, ws.page.TakeMoved()...)
	}
	if ws.page.TakeRestyled() {
		ws.paints++ // the margin is out of date
	}
	if ws.page.TakeUnder() && ws.mouse.in && ws.cacheScale > 0 { // the cursor is that of what is under the mouse now
		w.showHover(float64(ws.mouse.at.X)/ws.cacheScale+ws.scrollX, float64(ws.mouse.at.Y)/ws.cacheScale+ws.scrollY)
	}
	switch {
	case a.then == nil:
		ws.ticked, ws.tick = true, a.tick
		w.syncWebFocus() // focus() changes nothing else in the page
	default:
		if a.late { // show what came of it before the page's tasks run
			ws.ticked, ws.tick = true, tickResult{wantsFrame: true}
		}
		a.then()
	}
	return true
}

// miss notes that the window goes on without the page, which then wakes it at
// the end. It reports false if the page's tasks have just ended.
func (a *awayPage) miss() bool {
	a.missed.Store(true)
	select {
	case <-a.done:
		return false
	default:
		return true
	}
}

// leave gives up a page that is away: it's closed when its tasks end.
func (a *awayPage) leave() {
	for _, v := range a.videos {
		v.Done()
	}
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
	return ws.takesText(ws.focused)
}

func (ws *webState) hasFocus() bool {
	return ws.focused != nil || ws.away != nil && ws.away.focused != nil
}

// pageScrolled tells the page where it is scrolled to, if it's here.
func (ws *webState) pageScrolled() {
	ws.goal = scrollGoal{}
	if ws.page != nil {
		ws.page.ShowFrom(ws.scrollX, ws.scrollY)
	}
}

// margin is the page around what the window shows, as it was a moment ago: what
// comes into view while the page is away. It holds the rows from lo to hi of
// the document, row y in row y modulo its height, so that scrolling paints only
// what is new.
type margin struct {
	img    *image.NRGBA
	op     paint.ImageOp
	scale  float64
	lo, hi int
	left   int       // of its first column
	at     time.Time // when it was begun
	of     uint64    // webState.paints then
}

// marginEvery is how often the margin of a page that changes is painted.
const marginEvery = 250 * time.Millisecond

// keepMargin paints a piece of what the margin lacks: half a window above and
// below. painted: this frame has painted all of the page, which is enough.
func (w *Tab) keepMargin(gtx layout.Context, painted bool) {
	ws := &w.web
	m := &ws.margin
	h := ws.cacheSize.Y
	if ws.page == nil || !ws.cacheValid || ws.scrollMx <= 0 || h < 4 {
		return
	}
	soon := func(d time.Duration) { gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(d)}) }
	top, scale := ws.cacheScrollY, ws.cacheScale
	size, left := image.Pt(ws.cacheSize.X, 2*h), ws.cacheScrollX
	from := max(0, top-h/2)
	to := max(from, min(top+h+h/2, int(ws.docH*scale)))
	switch {
	case m.img == nil || m.img.Rect.Size() != size || m.scale != scale || m.left != left:
		*m = margin{left: left, img: image.NewNRGBA(image.Rectangle{Max: size}), scale: scale, lo: top + h, hi: top + h, at: gtx.Now, of: ws.paints}
	case m.of != ws.paints:
		if ws.page.PlayingVideo() {
			return
		}
		if left := marginEvery - gtx.Now.Sub(m.at); left > 0 {
			soon(left)
			return
		}
		m.lo, m.hi, m.at, m.of = top+h, top+h, gtx.Now, ws.paints
	case m.hi < from || m.lo > to:
		m.lo, m.hi = top+h, top+h
	}
	if m.hi >= to && m.lo <= from {
		return
	}
	if painted {
		soon(16 * time.Millisecond)
		return
	}
	a, b := m.hi, min(to, m.hi+h/4)
	if m.hi >= to {
		a, b = max(from, m.lo-h/4), m.lo
	}
	for y := a; y < b; {
		row := y % size.Y
		end := min(b, y+size.Y-row)
		part := &image.NRGBA{Pix: m.img.Pix[row*m.img.Stride:], Stride: m.img.Stride, Rect: image.Rect(left, y, left+size.X, end)}
		if !ws.page.PaintStill(part, scale) {
			return
		}
		y = end
	}
	if m.hi >= to {
		m.lo = a
		m.hi = min(m.hi, m.lo+size.Y)
	} else {
		m.hi = b
		m.lo = max(m.lo, m.hi-size.Y)
	}
	m.op = paint.NewImageOp(&image.RGBA{Pix: m.img.Pix, Stride: m.img.Stride, Rect: m.img.Rect})
	if m.hi < to || m.lo > from {
		soon(16 * time.Millisecond)
	}
}

// draw draws the margin in a window scrolled to left and top.
func (m *margin) draw(gtx layout.Context, left, top int) {
	for y := m.lo; y < m.hi; {
		n := m.img.Rect.Dy()
		row := y % n
		end := min(m.hi, y+n-row)
		cl := clip.Rect(image.Rect(m.left-left, y-top, m.left-left+m.img.Rect.Dx(), end-top)).Push(gtx.Ops)
		drawAt(gtx, m.op, m.img.Rect.Size(), m.left-left, y-row-top)
		cl.Pop()
		y = end
	}
}

// drawAt draws a picture of the page whose top left is at x, y in the window.
func drawAt(gtx layout.Context, img paint.ImageOp, size image.Point, x, y int) {
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	img.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// awayView shows the last picture of a page that is away.
func (w *Tab) awayView(gtx layout.Context, size image.Point, scale, viewCSSH float64) {
	ws := &w.web
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &ws.viewTag)
	w.awayEvents(gtx, size, scale, viewCSSH)
	w.awayPicture(gtx, size, scale, viewCSSH)
}

func (w *Tab) awayEvents(gtx layout.Context, size image.Point, scale, viewCSSH float64) {
	for {
		ev, ok := w.nextWebEvent(gtx)
		if !ok {
			return
		}
		w.awayEvent(gtx, ev, size, scale, viewCSSH)
	}
}

func (w *Tab) awayPicture(gtx layout.Context, size image.Point, scale, viewCSSH float64) {
	ws := &w.web
	ws.away.late = true
	if ws.cursor != pointer.CursorDefault {
		ws.cursor.Add(gtx.Ops)
	}
	if ws.cacheValid {
		img := ws.cacheImg
		n := img.PixOffset(img.Rect.Max.X-1, img.Rect.Max.Y-1)
		back := color.NRGBA{R: img.Pix[n], G: img.Pix[n+1], B: img.Pix[n+2], A: 0xff}
		paint.Fill(gtx.Ops, back) // where the picture ends
		left, top := int(math.Round(ws.scrollX*scale)), int(math.Round(ws.scrollY*scale))
		if m := &ws.margin; m.hi > m.lo && m.scale == scale {
			m.draw(gtx, left, top)
		}
		drawAt(gtx, w.lastOp(), ws.cacheSize, ws.cacheScrollX-left, ws.cacheScrollY-top)
		w.paintMeter(gtx)
		w.awayVideos(gtx, left, top)
		w.paintFindHighlights(gtx, size, scale)
		w.paintRing(gtx, size, scale)
	}
	w.paintPaused(gtx, size, scale)
	w.paintInnerBar(gtx, size, scale)
	w.paintScrollbar(gtx, size, viewCSSH)
	w.paintAcross(gtx, size, scale)
	w.paintActionToast(gtx, size)
}

// awayVideos draws the videos of a page that is away, in a window scrolled to
// left and top: they go on while its scripts run.
func (w *Tab) awayVideos(gtx layout.Context, left, top int) {
	ws := &w.web
	a := ws.away
	if a.videoOps == nil {
		a.videoOps = make([]paint.ImageOp, len(a.videos))
	}
	under := *ws.cacheImg
	under.Rect = under.Rect.Add(image.Pt(ws.cacheScrollX, ws.cacheScrollY))
	for i, v := range a.videos {
		img, at, changed, on := v.Next(&under)
		if changed {
			a.videoOps[i] = paint.NewImageOp(&image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: img.Rect})
		}
		if img != nil {
			drawAt(gtx, a.videoOps[i], at.Size(), at.Min.X-left, at.Min.Y-top)
		}
		if on {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
		}
	}
}

// awayEvent scrolls at once and keeps the rest for the page.
func (w *Tab) awayEvent(gtx layout.Context, ev event.Event, size image.Point, scale, viewCSSH float64) {
	ws := &w.web
	if w.pausedEvent(gtx, ev, scale) {
		return
	}
	switch e := ev.(type) {
	case pointer.Event:
		if w.scrollbarEvent(gtx, e, size, viewCSSH) || w.acrossEvent(gtx, e, size, scale) {
			return
		}
		if e.Kind == pointer.Drag && ws.inner.drag == nil {
			ws.mouse.at, ws.mouse.in, ws.mouse.moved = e.Position, true, true // for when it is back
			return
		}
		// The page knows what is to scroll in a box of its own.
		if e.Kind == pointer.Scroll && ws.away.wheel != content.WheelAsked && !ws.overInner(float64(e.Position.X)/scale, float64(e.Position.Y)/scale) {
			if ws.away.wheel == content.WheelTold {
				t := turnOf(gtx, e, scale, ws.scrollX, ws.scrollY)
				t.told, t.row = true, w.rowOf(gtx.Now, e)
				w.tellWheel(t)
			}
			if !w.wheelZoom(turnOf(gtx, e, scale, ws.scrollX, ws.scrollY)) {
				w.scrollWheel(float64(e.Scroll.Y) / scale)
				w.acrossWheel(float64(e.Scroll.X) / scale)
			}
			gtx.Execute(op.InvalidateCmd{})
			return
		}
	}
	w.holdEvent(gtx, ev)
}

// holdEvent keeps a click or a key for the page.
func (w *Tab) holdEvent(gtx layout.Context, ev event.Event) {
	ws := &w.web
	switch e := ev.(type) {
	case pointer.Event:
		switch e.Kind {
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: &ws.viewTag})
		case pointer.Scroll, pointer.Drag, pointer.Release, pointer.Cancel: // of a box in the page
		default:
			return
		}
	case key.Event:
	case key.FocusEvent:
		if e.Focus {
			return
		}
	case key.EditEvent, transfer.DataEvent:
	default:
		return
	}
	w.waits(gtx)
	if len(ws.held) < maxHeld {
		ws.held = append(ws.held, heldEvent{ev, ws.scrollX, ws.scrollY})
	}
}
