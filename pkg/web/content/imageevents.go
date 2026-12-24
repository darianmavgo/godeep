package content

import (
	"sync"
	"weak"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/js"
)

// imageEvents are the load and error events of the pictures that came with
// the page. Pictures arrive on other goroutines, also before scripts run.
type imageEvents struct {
	mu     sync.Mutex
	done   []*imageJob
	failed []*imageJob // to be shown as broken; the page's goroutine does that
	rt     *js.Runtime // nil until the page's scripts have run
	posted bool        // fireImageEvents is on its way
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

// showBroken has the pictures that failed since the last call shown so.
func (p *Page) showBroken() (changed bool) {
	e := &p.imageEvents
	e.mu.Lock()
	failed := e.failed
	e.failed = nil
	e.mu.Unlock()
	for _, j := range failed {
		for _, n := range j.nodes {
			if n.Tag == "img" && p.imageSrc(n) == j.ref && p.setBroken(n, true) {
				changed = true
			}
		}
	}
	return changed
}

func (p *Page) setBroken(n *dom.Node, to bool) (changed bool) {
	if n.Tag != "img" || (n.State&dom.Broken != 0) == to {
		return false
	}
	n.State ^= dom.Broken
	p.boxDirty, p.frameDirty = true, true
	return true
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
			} else if n.Tag == "img" && p.imageSrc(n) == j.ref { // else that download reports
				p.fireImageEvent(n, j.img != nil)
			}
		}
	}
	if len(later) > 0 {
		e.mu.Lock()
		e.done = append(later, e.done...)
		e.mu.Unlock()
	}
}

// fireImageEvent tells scripts that the picture of n has loaded or failed.
func (p *Page) fireImageEvent(n *dom.Node, ok bool) {
	p.setBroken(n, !ok)
	event := "load"
	if ok {
		delete(p.broken, weak.Make(n))
	} else {
		event = "error"
		if p.broken == nil {
			p.broken = map[weak.Pointer[dom.Node]]string{}
		}
		p.broken[weak.Make(n)] = p.imageSrc(n)
	}
	_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(n), event, false)
}
