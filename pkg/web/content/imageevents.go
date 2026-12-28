package content

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
)

// imageEvents are the load and error events of the pictures that came with
// the page. Pictures arrive on other goroutines, also before scripts run.
type imageEvents struct {
	mu     sync.Mutex
	done   []*imageJob
	failed []*imageJob // to be shown as broken; the page's goroutine does that
	rt     *js.Runtime // nil until the page's scripts have run
	posted bool        // fireImageEvents is on its way
	open   int         // pictures whose events the load event of the window waits for
	giveUp bool        // it has waited long enough
	end    func()      // ends the wait without a word, nil if there is none

	changing map[weak.Pointer[dom.Node]]string // the src that scripts gave, while it loads; for the page's goroutine only
	// turn is the number of the last time that scripts had a picture loaded, whose
	// events count, and last the last such number.
	turn map[weak.Pointer[dom.Node]]int
	last int
}

// loading notes that src is what n is going to show.
func (e *imageEvents) loading(n *dom.Node, src string) {
	if e.changing == nil {
		e.changing = map[weak.Pointer[dom.Node]]string{}
	}
	e.changing[weak.Make(n)] = src
}

// begin is for a picture that loads. over tells once whether that still counts.
func (e *imageEvents) begin(n *dom.Node) (over func() bool) {
	if e.turn == nil {
		e.turn = map[weak.Pointer[dom.Node]]int{}
	}
	e.last++
	key, now := weak.Make(n), e.last
	e.turn[key] = now
	return func() bool {
		if e.turn[key] != now {
			return false
		}
		delete(e.turn, key)
		return true
	}
}

// imageDone notes that j has loaded or failed. Any goroutine may call it.
func (p *Page) imageDone(j *imageJob) {
	if j.bg || j.preload {
		return
	}
	e := &p.imageEvents
	e.mu.Lock()
	e.done = append(e.done, j)
	if j.img == nil {
		e.failed = append(e.failed, j)
	}
	rt := e.rt
	if e.posted {
		rt = nil
	}
	e.posted = e.posted || rt != nil
	e.mu.Unlock()
	if rt != nil {
		rt.Post(p.fireImageEvents)
	}
}

// holdLoadFor has the load event of the window wait for the pictures of jobs,
// which are about to load. It does not wait for those with loading=lazy.
func (p *Page) holdLoadFor(jobs []*imageJob) {
	p.imageEvents.mu.Lock()
	defer p.imageEvents.mu.Unlock()
	for _, j := range jobs {
		j.holds = !j.bg && !j.preload && slices.ContainsFunc(j.nodes, func(n *dom.Node) bool { return !isLazy(n) })
		if j.holds {
			p.imageEvents.open++
		}
	}
}

// pictureWait is how long the load event of the window waits for pictures when
// it waits for nothing else: a server may never answer. Chromium has no limit.
var pictureWait = time.Minute

// picturesCame reports whether the load event has no picture to wait for. It
// is asked when everything else is there.
func (p *Page) picturesCame() bool {
	e := &p.imageEvents
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.open == 0 || e.giveUp {
		return true
	}
	if e.end == nil {
		rt, stopped := p.Runtime, p.loading().Done()
		waits, end := context.WithCancel(p.ctxOrBG())
		e.end = end
		p.spawn(func(ctx context.Context) {
			t := time.NewTimer(pictureWait)
			defer t.Stop()
			defer end()
			select {
			case <-waits.Done():
				return
			case <-ctx.Done():
				return
			case <-t.C:
			case <-stopped: // those still on their way have no events then
			}
			if waits.Err() != nil {
				return
			}
			rt.Post(func() {
				e.mu.Lock()
				e.giveUp = true
				e.mu.Unlock()
				p.holdLoad(0)
			})
		})
	}
	return false
}

// endPictureWait lets go of the page.
func (p *Page) endPictureWait() {
	p.imageEvents.mu.Lock()
	defer p.imageEvents.mu.Unlock()
	if p.imageEvents.end != nil {
		p.imageEvents.end()
	}
}

// isChanging reports whether the picture that n shows is not the one of its
// src, which is on its way.
func (p *Page) isChanging(n *dom.Node) bool {
	_, yes := p.imageEvents.changing[weak.Make(n)]
	return yes
}

// holdPicture is holdLoadFor for a picture that a script loads.
func (p *Page) holdPicture(n int) {
	p.imageEvents.mu.Lock()
	p.imageEvents.open += n
	p.imageEvents.mu.Unlock()
	p.holdLoad(0)
}

func isLazy(n *dom.Node) bool {
	return n.Tag != "image" && strings.EqualFold(strings.TrimSpace(n.Get("loading")), "lazy")
}

// showBroken has the pictures that failed since the last call shown so.
func (p *Page) showBroken() (changed bool) {
	e := &p.imageEvents
	e.mu.Lock()
	failed := e.failed
	e.failed = nil
	e.mu.Unlock()
	for _, j := range failed {
		for _, n := range j.nodes {
			if !n.IsPicture() || p.imageSrc(n) != j.ref {
				continue
			}
			p.noteBroken(n) // also for scripts of the Console, on a page without any
			if p.setBroken(n, true) {
				changed = true
			}
		}
	}
	return changed
}

func (p *Page) setBroken(n *dom.Node, to bool) (changed bool) {
	if !n.IsPicture() || (n.State&dom.Broken != 0) == to {
		return false
	}
	n.State ^= dom.Broken
	p.boxDirty, p.frameDirty = true, true
	return true
}

// noteBroken has scripts told that what n shows has failed.
func (p *Page) noteBroken(n *dom.Node) {
	if p.broken == nil {
		p.broken = map[weak.Pointer[dom.Node]]string{}
	}
	p.broken[weak.Make(n)] = p.imageSrc(n)
}

// startImageEvents fires the events so far, and the others as they come.
func (p *Page) startImageEvents() {
	p.imageEvents.mu.Lock()
	p.imageEvents.rt = p.Runtime
	p.imageEvents.mu.Unlock()
	p.fireImageEvents()
}

func (p *Page) fireImageEvents() {
	p.ApplyAsyncImages()
	e := &p.imageEvents
	e.mu.Lock()
	done := e.done
	e.done, e.posted = nil, false
	e.mu.Unlock()
	if p.Runtime == nil || p.JSDOM == nil {
		return
	}
	var later []*imageJob
	for _, j := range done {
		for _, n := range j.nodes {
			if p.arriving != nil && !isConnected(n) && p.toCome(n) {
				one := *j
				one.nodes = []*dom.Node{n}
				later = append(later, &one)
			} else if showsPicture(n) && p.imageSrc(n) == j.ref { // else that download reports
				p.fireImageEvent(n, j.img != nil)
			}
		}
	}
	e.mu.Lock()
	e.done = append(later, e.done...)
	for _, j := range done {
		if j.holds {
			e.open--
		}
	}
	for _, j := range later {
		if j.holds {
			e.open++
		}
	}
	e.mu.Unlock()
	p.holdLoad(0)
}

// fireImageEvent tells scripts that the picture of n has loaded or failed.
func (p *Page) fireImageEvent(n *dom.Node, ok bool) {
	if p.setBroken(n, !ok); isSVGPicture(n) {
		p.svgsDirty, p.boxDirty, p.frameDirty = true, true, true
	}
	event := "load"
	if ok {
		delete(p.broken, weak.Make(n))
	} else {
		event = "error"
		p.noteBroken(n)
	}
	_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(n), event, false)
}
