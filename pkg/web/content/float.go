package content

import (
	"context"
	_ "embed"
	"image"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// Picture in picture (float.js): the video of an element in a small window over
// all others. The page has a Float, whoever has the windows of the system draws
// it, and both use it from goroutines of their own. Its pictures come from the
// player directly, so that they go on when the page isn't shown, or its scripts
// are busy.

//go:embed float.js
var floatJS string

// Float is the small window with a video of a page.
type Float struct {
	Origin string      // the site, as the window tells it
	Size   image.Point // that the window is to begin with, in px
	Video  image.Point // the video's own
	Most   image.Point // the window's largest size, in px

	page *Page
	node *dom.Node    // only the page's goroutine, like live
	live *image.NRGBA // the last picture of a camera or a canvas

	mu     sync.Mutex
	pl     *mediaPlayer
	pic    *image.NRGBA
	view   image.Point // in pixels, 0 until the window has said
	state  FloatState
	wake   func()
	closed bool
	stop   context.CancelFunc
}

// FloatState is how the video plays.
type FloatState struct {
	Playing, Ended bool
	At, Length     float64 // seconds; Length is 0 for one without an end
}

// The least size of the window, as in Chromium (video_overlay_window_views.cc).
const (
	FloatMinW = 284
	FloatMinH = 160
)

// floatSize is the size of the window for a video, on a screen with that room.
func floatSize(video, room image.Point) image.Point {
	most := floatMost(room)
	w := min(max(room.X/5, FloatMinW), most.X)
	ratio := float64(video.X) / float64(video.Y)
	h := int(math.Round(float64(w) / ratio))
	if h < FloatMinH || h > most.Y {
		h = min(max(h, FloatMinH), most.Y)
		w = int(math.Round(float64(h) * ratio))
	}
	return image.Pt(min(max(w, FloatMinW), most.X), h)
}

func floatMost(room image.Point) image.Point {
	return image.Pt(max(FloatMinW, room.X*8/10), max(FloatMinH, room.Y*8/10))
}

// SamePage reports whether g is of the same page.
func (f *Float) SamePage(g *Float) bool { return f.page == g.page }

// Watch has wake called when there is something new to draw, or f is closed.
func (f *Float) Watch(wake func()) {
	f.mu.Lock()
	f.wake = wake
	f.mu.Unlock()
	wake()
}

// Closed reports whether the page doesn't want the window any more.
func (f *Float) Closed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// Picture is what to show now, nil before there is anything. It doesn't change.
func (f *Float) Picture() *image.NRGBA {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pic
}

// State is how the video plays now.
func (f *Float) State() FloatState {
	f.mu.Lock()
	pl, s := f.pl, f.state
	f.mu.Unlock()
	if pl != nil {
		pl.mu.Lock()
		s.At = pl.now().Seconds()
		pl.mu.Unlock()
	}
	return s
}

// Resized says how large the window is: size in px, and how many pixels one has.
func (f *Float) Resized(size image.Point, ratio float64) {
	view := image.Pt(int(math.Round(float64(size.X)*ratio)), int(math.Round(float64(size.Y)*ratio)))
	f.mu.Lock()
	same := f.view == view
	f.view = view
	f.mu.Unlock()
	if !same {
		f.do("size", float64(size.X), float64(size.Y))
	}
}

// Play plays the video or pauses it.
func (f *Float) Play(on bool) {
	if on {
		f.do("play")
	} else {
		f.do("pause")
	}
}

// Seek goes to a time in seconds.
func (f *Float) Seek(at float64) { f.do("seek", at) }

// Close is that the user has closed the window: the video pauses.
func (f *Float) Close() { f.end("closed") }

// Back is that the user wants the video back in its page.
func (f *Float) Back() { f.end("back") }

func (f *Float) end(how string) {
	f.shut()
	f.do(how)
}

// shut has the window go away.
func (f *Float) shut() {
	f.mu.Lock()
	wake := f.wake
	if f.closed {
		wake = nil
	}
	f.closed, f.pl = true, nil
	f.mu.Unlock()
	f.stop()
	if wake != nil {
		wake()
	}
}

func (f *Float) do(what string, args ...float64) {
	p := f.page
	p.post(func() {
		if p.float != f {
			return // it is another's by now
		}
		l := make([]value.Value, len(args))
		for i, a := range args {
			l[i] = value.NumberValue(a)
		}
		p.tellFloat(what, l...)
	})
}

// tellFloat calls float.js.
func (p *Page) tellFloat(what string, args ...value.Value) value.Value {
	if p.floatJS.Kind() != value.KindFunction {
		return value.Undefined()
	}
	v, err := p.Runtime.V8().Call(p.ctxOrBG(), p.floatJS, value.Undefined(), append([]value.Value{value.FromString(what)}, args...))
	if err != nil {
		p.AddConsole("error", err.Error())
	}
	return v
}

// startFloat adds it to the page's scripts.
func (p *Page) startFloat(ctx context.Context, sound, page value.Value) error {
	iso := p.Runtime.V8()
	setup, err := iso.EvalInternal(ctx, floatJS, "float.js")
	if err != nil {
		return err
	}
	host := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		return p.floatCall(args), nil
	})
	p.floatJS, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, sound, page})
	return err
}

// floatCall is what float.js calls: [what, 0, element, ...].
func (p *Page) floatCall(args []value.Value) value.Value {
	none := value.Undefined()
	if len(args) < 3 {
		return none
	}
	switch args[0].Str() {
	case "can": // 0: not allowed, 1: no window for it, 2: yes
		switch {
		case p.noFloat:
			return value.Smi(0)
		case p.openFloat == nil:
			return value.Smi(1)
		}
		return value.Smi(2)
	case "use": // 0: denied, 1: ask, 2: allowed (user activation spent, or auto-pip granted)
		if !p.active() {
			if p.autoPictureInPictureAllowed() {
				return value.Smi(2)
			}
			if p.asks != nil && p.asks.Ask != nil && p.sitePermissionState(AutoPictureInPicture, "site_permission.auto-picture-in-picture") == "prompt" {
				return value.Smi(1)
			}
			return value.Smi(0)
		}
		p.usedAt.Store(0)
		if p.onSpend != nil {
			p.onSpend()
		}
		return value.Smi(2)
	case "ask":
		if len(args) < 4 || p.asks == nil || p.asks.Ask == nil {
			return none
		}
		id := int32(args[3].ToNumber())
		p.spawn(func(context.Context) {
			allowed := p.asks.ask(p.ctxOrBG(), AutoPictureInPicture)
			p.post(func() { p.tellFloat("asked", value.Smi(id), value.FromBool(allowed)) })
		})
		return none
	case "open": // [the video's width, height, the screen's] -> the window's
		n := p.nodeOf(args)
		if n == nil || len(args) < 7 || p.openFloat == nil {
			return none
		}
		num := func(i int) int { return int(min(max(args[i].ToNumber(), 1), 1<<15)) }
		f := &Float{page: p, node: n, Origin: p.floatOrigin(), Video: image.Pt(num(3), num(4))}
		room := image.Pt(num(5), num(6))
		f.Size, f.Most = floatSize(f.Video, room), floatMost(room)
		ctx, stop := context.WithCancel(p.ctxOrBG())
		f.stop = stop
		if !p.openFloat(f) {
			stop()
			return none
		}
		if p.nextFloat != nil {
			p.nextFloat.shut()
		}
		p.nextFloat = f
		p.spawn(func(context.Context) { f.run(ctx) })
		return value.FromArray(value.NewArray([]value.Value{value.Smi(int32(f.Size.X)), value.Smi(int32(f.Size.Y))}, p.Runtime.V8().ArrayProto()))
	case "entered":
		if p.nextFloat != nil {
			p.float, p.nextFloat = p.nextFloat, nil
			p.floats(p.float.node, true)
			p.stepFloat()
		}
	case "left":
		if p.float != nil {
			p.floats(p.float.node, false)
			p.float.shut()
			p.float = nil
		}
	case "close":
		for _, f := range []*Float{p.nextFloat, p.float} {
			if f != nil {
				f.shut()
			}
		}
		p.nextFloat = nil
	}
	return none
}

// floatOrigin is the page's site as the window tells it.
func (p *Page) floatOrigin() string {
	if p.opaque || p.origin == "null" {
		return ""
	}
	return strings.TrimPrefix(strings.TrimPrefix(p.origin, "https://"), "http://")
}

// floats says whether n's video is in the small window, and not in the page.
func (p *Page) floats(n *dom.Node, on bool) {
	n.State &^= dom.Floats
	if on {
		n.State |= dom.Floats
	}
	n.MarkStyle(dom.StyleAttr)
	p.stylesDirty, p.frameDirty = true, true
}

// Floating reports whether a video of the page is in a window of its own.
func (p *Page) Floating() bool {
	if p == nil {
		return false
	}
	for _, f := range p.frames {
		if f.page.Floating() {
			return true
		}
	}
	return p.float != nil || p.nextFloat != nil
}

// stepFloat tells the window what plays in it now.
func (p *Page) stepFloat() {
	f := p.float
	if f == nil {
		return
	}
	if f.node.HasAttr("disablepictureinpicture") {
		p.tellFloat("leave")
		return
	}
	var pl *mediaPlayer
	if p.mediaEls != nil && p.JSDOM != nil {
		pl = p.mediaEls.players[p.JSDOM.ID(f.node)]
	}
	s := FloatState{}
	if pl != nil {
		pl.mu.Lock()
		s.Playing, s.Ended = !pl.paused, pl.ended
		if pl.duration > 0 {
			s.Length = length(pl.duration)
		}
		pl.mu.Unlock()
		if math.IsInf(s.Length, 0) || math.IsNaN(s.Length) {
			s.Length = 0
		}
	}
	var pic *image.NRGBA
	if pl == nil { // a camera, a canvas, or nothing any more
		if m, ok := p.picture(f.node).(*image.NRGBA); ok && m != f.live {
			f.live = m
			pic = copyPicture(m)
		}
		s.Playing = f.node.State&dom.Plays != 0
	}
	f.mu.Lock()
	changed := f.pl != pl || f.state != s || pic != nil
	f.pl, f.state = pl, s
	if pic != nil {
		f.pic = pic
	}
	wake := f.wake
	f.mu.Unlock()
	if changed && wake != nil {
		wake()
	}
}

// run takes the pictures from the player until ctx ends.
func (f *Float) run(ctx context.Context) {
	t := time.NewTimer(0)
	defer t.Stop()
	var last *image.NRGBA
	var told time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		f.mu.Lock()
		pl, view := f.pl, f.view
		f.mu.Unlock()
		if view == (image.Point{}) {
			view = f.Size
		}
		wait := 50 * time.Millisecond
		if pl != nil {
			var from, pic *image.NRGBA
			from, pic, wait = pl.floated(last, fit(f.Video, view))
			if pic != nil {
				last = from
			}
			if pic != nil || time.Since(told) > 250*time.Millisecond { // that is for the time line
				told = time.Now()
				f.mu.Lock()
				if pic != nil && f.pl == pl {
					f.pic = pic
				}
				wake := f.wake
				f.mu.Unlock()
				if wake != nil {
					wake()
				}
			}
		}
		t.Reset(wait)
	}
}

// fit is the size of a video in the middle of a window.
func fit(video, view image.Point) image.Point {
	if video.X*view.Y > view.X*video.Y {
		return image.Pt(view.X, max(1, video.Y*view.X/video.X))
	}
	return image.Pt(max(1, video.X*view.Y/video.Y), view.Y)
}

// floated is a copy of the picture for now, if that isn't last any more, and
// how long it lasts. The next are to have that size.
func (pl *mediaPlayer) floated(last *image.NRGBA, size image.Point) (from, pic *image.NRGBA, wait time.Duration) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if pl.want != size {
		pl.want, pl.spare = size, nil
		pl.wake.Broadcast()
	}
	wait = 50 * time.Millisecond
	now := pl.now()
	// Those that are over don't wait for the page, which may come by once a
	// second only. It takes the last one.
	for len(pl.frames) > 1 && pl.frames[1].at <= now {
		if pl.frames[0].img != last {
			pl.dropped++
		} else {
			pl.shown++
		}
		pl.recycle(pl.frames[0].img)
		pl.frames = append(pl.frames[:0], pl.frames[1:]...)
		pl.wake.Broadcast()
	}
	if pl.pic != nil && !pl.stale {
		from = pl.pic.frame
	}
	if len(pl.frames) > 0 && pl.frames[0].at <= now {
		from = pl.frames[0].img
	}
	if pl.running {
		for _, n := range pl.frames {
			if n.at > now {
				wait = time.Duration(float64(n.at-now) / max(pl.rate, 0.1))
				break
			}
		}
	}
	wait = min(max(wait, 2*time.Millisecond), 50*time.Millisecond)
	if from == nil || from == last {
		return nil, nil, wait
	}
	return from, copyPicture(from), wait
}

// closeFloat ends it with the page.
func (p *Page) closeFloat() {
	for _, f := range []*Float{p.nextFloat, p.float} {
		if f != nil {
			f.shut()
		}
	}
	p.nextFloat, p.float = nil, nil
}
