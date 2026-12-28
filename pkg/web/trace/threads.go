package trace

import (
	"strconv"
	"sync"
	"time"
)

// FirstWorker is the number of the first thread of a worker.
const FirstWorker = 100

// Worker is what a worker of p records with, on a thread of its own in the same process.
func (p *Page) Worker() *Page {
	if p == nil {
		return nil
	}
	n := FirstWorker - 1 + int(p.slot.threads.Add(1))
	return &Page{Process: p.Process, Thread: n, slot: p.slot, frame: p.frame + ".w" + strconv.Itoa(n), in: p, tasks: new(tasks), working: new(working)}
}

// Around is the page that the worker p is of, or p.
func (p *Page) Around() *Page {
	for p.in != nil {
		p = p.in
	}
	return p
}

// Thread is a worker that runs.
type Thread struct {
	Page    *Page
	Runtime any             // a *js.Runtime
	URL, ID string          // its address, and the target that the tools know it by
	Post    func(fn func()) // has fn run on its goroutine

	over  chan struct{}
	of    *threads
	ended func()
}

// Follower is told of each thread there is, on the goroutine of that. What it returns is
// called there too, once it is to end or the thread ends.
type Follower func(*Thread) (ended func())

type threads struct {
	mu   sync.Mutex
	all  map[*Thread]bool
	by   Follower
	next int // the number of the follower
}

// Enter is told of a thread by its own goroutine, and leave of its end.
func (p *Page) Enter(t *Thread) (leave func()) {
	if p == nil {
		return nothing
	}
	l := &p.slot.running
	t.over, t.of = make(chan struct{}), l
	l.mu.Lock()
	if l.all == nil {
		l.all = map[*Thread]bool{}
	}
	l.all[t] = true
	by := l.by
	l.mu.Unlock()
	t.follow(by)
	return func() {
		t.follow(nil)
		l.mu.Lock()
		delete(l.all, t)
		l.mu.Unlock()
		close(t.over)
	}
}

func (t *Thread) follow(by Follower) {
	if t.ended != nil {
		t.ended()
		t.ended = nil
	}
	if by != nil {
		t.ended = by(t)
	}
}

// Follow has by told of the threads that run and of those to come, until stop is called.
// That returns a function that waits until each thread has ended with it, but no longer
// than a limit: one may be in a script that takes long.
func (s *Slot) Follow(by Follower) (stop func() (wait func(limit time.Duration))) {
	l := &s.running
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	me := l.next
	l.by = by
	for t := range l.all {
		t.Post(func() {
			if l.now(me) {
				t.follow(by)
			}
		})
	}
	return func() func(time.Duration) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.next != me {
			return func(time.Duration) {}
		}
		l.next++
		l.by = nil
		type one struct{ t, done chan struct{} }
		var all []one
		for t := range l.all {
			o := one{t.over, make(chan struct{})}
			all = append(all, o)
			t.Post(func() {
				t.follow(nil)
				close(o.done)
			})
		}
		return func(limit time.Duration) {
			end := time.NewTimer(limit)
			defer end.Stop()
			for _, o := range all {
				select {
				case <-o.done:
				case <-o.t:
				case <-end.C:
					return
				}
			}
		}
	}
}

// now reports whether the follower with the number n is still the one.
func (l *threads) now(n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.next == n
}
