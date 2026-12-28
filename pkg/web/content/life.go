package content

import (
	"slices"
	"sync"
	"time"

	"godeep/board/clock"
	"github.com/darianmavgo/gomium/web/dom"
)

// LifeStep is something that a page comes to once as it loads: "commit",
// "DOMContentLoaded", "load", "firstPaint" or "firstContentfulPaint".
type LifeStep struct {
	Name string
	At   time.Time
}

// FrameLife is the FrameStep.Event of a LifeStep that the document of a frame has come to: Why is its name.
const FrameLife = "life"

type life struct {
	mu    sync.Mutex
	steps []LifeStep
	next  int
	tell  map[int]func(LifeStep)
}

// reached is told of a step.
func (p *Page) reached(name string, at time.Time) {
	l := &p.life
	l.mu.Lock()
	if slices.ContainsFunc(l.steps, func(s LifeStep) bool { return s.Name == name }) {
		l.mu.Unlock()
		return
	}
	s := LifeStep{name, at}
	l.steps = append(l.steps, s)
	var tell []func(LifeStep)
	for _, fn := range l.tell {
		tell = append(tell, fn)
	}
	l.mu.Unlock()
	for _, fn := range tell {
		fn(s)
	}
	if in := p.shownBy; in.page != nil {
		in.page.tellLife(in.at, name)
	}
}

// restarts is told that a script has opened the document anew: it comes to all steps again,
// after "init".
func (p *Page) restarts() {
	p.life.mu.Lock()
	p.life.steps = nil
	p.life.mu.Unlock()
	p.reached("init", clock.Now())
}

// tellLife tells that the document that the iframe n shows has come to steps.
func (p *Page) tellLife(n *dom.Node, steps ...string) {
	r := p.framed[n]
	if r == nil || r.far {
		return
	}
	for _, name := range steps {
		if name != "commit" { // that is frameNavigated
			p.tellFrame(FrameStep{Event: FrameLife, Frame: r.id, Why: name, Loader: r.info.Loader})
		}
	}
}

// WatchLife returns the steps that the page has come to, and has fn told of the others
// until stop is called, on the goroutine that has the page then.
func (p *Page) WatchLife(fn func(LifeStep)) (steps []LifeStep, stop func()) {
	l := &p.life
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tell == nil {
		l.tell = map[int]func(LifeStep){}
	}
	l.next++
	id := l.next
	l.tell[id] = fn
	return slices.Clone(l.steps), func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.tell, id)
	}
}

// Life returns the steps that the page has come to.
func (p *Page) Life() []LifeStep {
	p.life.mu.Lock()
	defer p.life.mu.Unlock()
	return slices.Clone(p.life.steps)
}
