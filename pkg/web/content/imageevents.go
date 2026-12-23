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
	for _, j := range done {
		for _, n := range j.nodes {
			if n.Tag == "img" && p.imageSrc(n) == j.ref { // else that download reports
				p.fireImageEvent(n, j.img != nil)
			}
		}
	}
}

// fireImageEvent tells scripts that the picture of n has loaded or failed.
func (p *Page) fireImageEvent(n *dom.Node, ok bool) {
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
