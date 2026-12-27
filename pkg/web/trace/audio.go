package trace

import (
	"slices"
	"sync"
	"sync/atomic"
)

// Audio is where the Web Audio of a tab's pages tells what it does, for the WebAudio
// panel (blink's AudioGraphTracer).
type Audio struct {
	watched atomic.Bool

	mu    sync.Mutex
	next  int
	tell  map[int]func(page any, context, event string, params map[string]any)
	known []func() AudioContext
}

// AudioContext is one of them. The page's goroutine may ask it.
type AudioContext interface {
	AudioID() string
	AudioPage() any             // the *content.Page that the tab shows, with this in it
	AudioState() map[string]any // as the protocol has it
	AudioNow() map[string]any   // how it goes; nil for one that isn't heard
}

// Watched reports whether anyone wants to know.
func (a *Audio) Watched() bool { return a != nil && a.watched.Load() }

// Watch has fn told of all that happens from now on until stop is called, on any
// goroutine. It must not wait for a page.
func (a *Audio) Watch(fn func(page any, context, event string, params map[string]any)) (stop func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tell == nil {
		a.tell = map[int]func(any, string, string, map[string]any){}
	}
	a.next++
	id := a.next
	a.tell[id] = fn
	a.watched.Store(true)
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.tell, id)
		a.watched.Store(len(a.tell) > 0)
	}
}

// Tell tells of an event of a context, whose AudioPage is page, or nil if it may be gone.
func (a *Audio) Tell(page any, context, event string, params map[string]any) {
	if !a.Watched() {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, fn := range a.tell {
		fn(page, context, event, params)
	}
}

// Add makes a context known. get returns nil once it is gone.
func (a *Audio) Add(get func() AudioContext) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.known = append(slices.DeleteFunc(a.known, func(get func() AudioContext) bool { return get() == nil }), get)
}

// Contexts are those there are, the oldest first.
func (a *Audio) Contexts() (l []AudioContext) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, get := range a.known {
		if c := get(); c != nil {
			l = append(l, c)
		}
	}
	return l
}

// Audio is that of the tab, or nil.
func (p *Page) Audio() *Audio {
	if p == nil {
		return nil
	}
	return &p.slot.Audio
}
