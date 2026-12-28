package content

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// What developer tools attach to besides a page itself, each as a target of its
// own: its workers and worklets, the frames of other sites in it, and the service
// workers of its sites. As in Chromium, frames of the page's own site belong to the
// page, with their workers, and a frame of another site has its own.

// Watcher is told of what comes and goes in a page. Its functions are called from
// any goroutine, must not wait for any page, and must not call Page.WatchTargets.
type Watcher struct {
	Wait bool // what comes is held, before its first script, until Inspected.Resume
	// Came reports whether the watcher takes t. If t is held it owes a Resume then.
	Came    func(t *Inspected, held bool) bool
	Changed func(t *Inspected) // another page is in the frame t
	Went    func(t *Inspected)
	// Named, if set, is told that the address of the frame t is known, once after Came.
	// Until then it has none: a client first hears of the frame, and then of its page.
	Named func(t *Inspected)
	// Comes, if set, is told of a worker whose script isn't there yet. Came follows when it is,
	// also if the script is no good, or else Went.
	Comes func(t *Inspected)
}

// Inspected is a worker, or a frame of another site.
type Inspected struct {
	id, kind string
	origin   string       // of a service worker's registration
	scope    string       // of that
	version  atomic.Int64 // of it, 0 while nobody knows
	frame    string       // that a worker is of: Page.FrameID
	in       *targets
	watch    fetch.Watch

	mu        sync.Mutex
	url, name string
	page      *Page
	queue     []func(*Page)
	wake      func() // has drain run on the goroutine that has page; nil: it will by itself
	signal    chan struct{}
	holds     int  // the watchers it waits for
	users     int  // the watchers that took it
	draining  bool // on some goroutine
	shown     bool // page is on the goroutine of the page around it
	gone      bool
	unnamed   bool // see Watcher.Named
	coming    bool // see Watcher.Comes
	asleep    bool // see rests
	early     bool // see comesEarly
	stays     int  // of holds: by those with a page, which the script of a service worker waits for too
	clients   []*func(stopped bool)
	ran       bool // its script has, since it last began
	afterRun  []*func()
	ends      []func()
	stop      func()    // of a worker
	since     time.Time // when the first page of a frame was asked for
}

// Ran has fn called on any goroutine once the script of t, a worker, has run, and each time
// that it does again, until stop is called. If it has already, fn is called at once.
func (t *Inspected) Ran(fn func()) (stop func()) {
	t.mu.Lock()
	t.afterRun = append(slices.Clone(t.afterRun), &fn)
	ran := t.ran
	t.mu.Unlock()
	if ran {
		fn()
	}
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.afterRun = slices.DeleteFunc(slices.Clone(t.afterRun), func(o *func()) bool { return o == &fn })
	}
}

func (t *Inspected) hasRun() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.ran = true
	l := t.afterRun
	t.mu.Unlock()
	for _, fn := range l {
		(*fn)()
	}
}

// Attach is for a client of t, which goes on with it while it does. changed is called on any
// goroutine when t, a service worker, has been stopped, and when it runs again: t.Do gives
// its new page then. A service worker without clients is another target when it runs again.
func (t *Inspected) Attach(changed func(stopped bool)) (detach func()) {
	c := &changed
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clients = append(slices.Clone(t.clients), c)
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.clients = slices.DeleteFunc(slices.Clone(t.clients), func(o *func(bool)) bool { return o == c })
	}
}

func (t *Inspected) attached() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.clients) > 0
}

// Early reports whether t is a worker whose script hasn't come yet. It has no page then.
func (t *Inspected) Early() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.early && !t.gone
}

func (t *Inspected) sleeps() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.asleep && !t.gone
}

// rests is leaves for a service worker that may run again, if it has clients: else it does
// nothing and reports false.
func (t *Inspected) rests() bool {
	t.mu.Lock()
	l := t.clients
	if len(l) == 0 || t.gone {
		t.mu.Unlock()
		return false
	}
	t.page, t.wake, t.asleep, t.holds, t.ran = nil, nil, true, 0, false
	t.mu.Unlock()
	for _, fn := range l {
		(*fn)(true)
	}
	t.drain()
	return true
}

func newInspected(id, kind string, in *targets) *Inspected {
	t := &Inspected{id: id, kind: kind, in: in, signal: make(chan struct{}, 1)}
	t.watch.Of = id
	return t
}

func newTargetID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%X", b)
}

// FrameID names the frame that p is in, whatever page is there, and that a worker is
// of. It is empty for the page of a tab. A frame that is a target has it as its ID.
func (p *Page) FrameID() string {
	for p.self != nil && p.boss != nil {
		p = p.boss
	}
	if p.frameName == nil {
		return ""
	}
	return p.frameName.frameID()
}

func (n *frameName) frameID() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.id == "" {
		n.id = newTargetID()
	}
	return n.id
}

// ID names t for as long as it lives.
func (t *Inspected) ID() string { return t.id }

// FrameID is the frame that a worker is of, empty if that is the tab's page.
func (t *Inspected) FrameID() string { return t.frame }

// Kind is the type of the target in the protocol: worker, shared_worker,
// service_worker, worklet or iframe.
func (t *Inspected) Kind() string { return t.kind }

// Describe gives the address and the title.
func (t *Inspected) Describe() (address, title string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.unnamed || t.coming:
		return "", ""
	case t.kind == "service_worker":
		return t.url, "Service Worker " + t.url
	case t.kind == "shared_worker" || t.name != "":
		return t.url, t.name
	}
	return t.url, t.url
}

// Address gives the address, and the name that a script gave it.
func (t *Inspected) Address() (address, name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.url, t.name
}

// Do has fn run on the goroutine that has the page of t, in order; once t is gone
// it is run at once, without a page. Any goroutine may call it.
func (t *Inspected) Do(fn func(*Page)) {
	t.mu.Lock()
	t.queue = append(t.queue, fn)
	gone, wake := t.gone || t.asleep || t.early, t.wake
	t.mu.Unlock()
	if gone {
		t.drain()
	} else if wake != nil {
		wake()
	}
}

// Watch is what the requests of t are told to, instead of the page's around it. The
// one for the script of a worker is the page's: the worker isn't there yet.
func (t *Inspected) Watch() *fetch.Watch { return &t.watch }

// Resume lets t go on that was held for a watcher.
func (t *Inspected) Resume() {
	t.mu.Lock()
	t.holds = max(0, t.holds-1)
	t.stays = min(t.stays, t.holds)
	t.mu.Unlock()
	t.nudge()
}

// awaited reports whether a watcher wants to hold t before its first script: then its page
// starts as one with scripts does.
func (t *Inspected) awaited() bool {
	if t == nil {
		return false
	}
	t.in.mu.Lock()
	defer t.in.mu.Unlock()
	return slices.ContainsFunc(t.in.by, func(w *watch) bool { return w.Wait })
}

// Go is Resume for all watchers: a client told t to run. One is enough for a worker.
func (t *Inspected) Go() {
	t.mu.Lock()
	t.holds, t.stays = 0, 0
	t.mu.Unlock()
	t.nudge()
}

func (t *Inspected) nudge() {
	select {
	case t.signal <- struct{}{}:
	default:
	}
}

func (t *Inspected) used() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.users > 0
}

func (t *Inspected) drain() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.draining {
		return
	}
	t.draining = true
	defer func() { t.draining = false }()
	for len(t.queue) > 0 {
		fn, p := t.queue[0], t.page
		t.queue[0] = nil // else its session stays in memory
		t.queue = t.queue[1:]
		func() {
			t.mu.Unlock()
			defer t.mu.Lock()
			fn(p)
		}()
	}
}

// begins is called on the goroutine that has p before the first script of p runs.
// It returns once no watcher holds t any more.
func (t *Inspected) begins(ctx context.Context, p *Page) {
	t.mu.Lock()
	if t.shown { // it was shown without scripts, and now one wants to have it
		t.mu.Unlock()
		return
	}
	t.page, t.url, t.wake, t.coming = p, p.Address(), t.nudge, false
	was, l := t.asleep || t.early, t.clients
	t.asleep, t.early = false, false
	t.mu.Unlock()
	if was {
		for _, fn := range l {
			(*fn)(false)
		}
	}
	defer t.in.name(t)
	t.in.add(t, !p.srcdoc) // Chromium attaches to that one when it is there
	for {
		t.drain()
		t.mu.Lock()
		held := t.holds > 0 && !t.gone
		if !held {
			t.wake = nil
		}
		t.mu.Unlock()
		if !held {
			return
		}
		select {
		case <-ctx.Done():
			t.runs(nil)
			return
		case <-t.signal:
		case fn := <-p.Runtime.Posted():
			p.Runtime.RunPosted(fn)
		}
	}
}

// runs sets how drain comes to the goroutine that has the page from now on.
func (t *Inspected) runs(wake func()) {
	t.mu.Lock()
	t.wake = wake
	waits := len(t.queue) > 0
	t.mu.Unlock()
	if waits && wake != nil {
		wake()
	}
}

// shows says that p, in a frame of the page around, belongs to that one's goroutine now.
func (t *Inspected) shows(around, p *Page) {
	t.mu.Lock()
	t.page, t.url, t.shown = p, p.Address(), true
	t.mu.Unlock()
	t.in.add(t, false)
	t.in.name(t)
	t.runs(func() { around.post(t.drain) })
}

// empties says that the page of the frame is about to close. Another may come.
func (t *Inspected) empties() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.page, t.wake, t.shown = nil, nil, false
}

// leaves ends t. here: the caller is the goroutine that has its page.
func (t *Inspected) leaves(here bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if !here && !t.shown {
		t.page = nil
	}
	t.gone = true
	ends := t.ends
	t.ends = nil
	t.mu.Unlock()
	for _, fn := range ends {
		fn()
	}
	t.nudge()
	t.in.remove(t)
	t.drain()
	t.mu.Lock()
	t.page, t.wake = nil, nil
	t.mu.Unlock()
}

// targets are those of a page and the frames of its site, or of a worker.
type targets struct {
	mu   sync.Mutex // held while watchers are told: they hear of all in one order
	list []*Inspected
	by   []*watch

	top   *targets      // of the tab's page; nil: this is it
	all   *targets      // of the profile, which has these too; nil: there is none, or this is it
	of    func() string // the id of the target that these belong to; nil: it has none
	tab   func() string // of the tab that they are in; nil: there is none
	sites struct {      // of the top one: whose service workers belong to the tab
		mu      sync.Mutex
		origins map[string]bool
		look    map[*watch]func() // called when there is another
	}
}

type watch struct {
	*Watcher
	fits  func(*Inspected) bool
	has   map[*Inspected]bool
	hears map[*Inspected]bool // that it knows by Comes
	since time.Time
}

func (r *targets) offer(w *watch, t *Inspected, hold bool) {
	if w.has[t] || w.fits != nil && !w.fits(t) || t.sleeps() {
		return
	}
	t.mu.Lock()
	coming := t.coming
	late := t.unnamed && t.in == r && t.users == 0 && !t.since.IsZero() && w.since.After(t.since)
	t.mu.Unlock()
	if late { // nothing in its load is there for w, who has it once the page is there: see name
		return
	}
	if coming {
		if w.Comes != nil && !w.hears[t] {
			w.hears[t] = true
			w.Comes(t)
		}
		return
	}
	hold = hold && w.Wait
	count := func(by int) {
		t.mu.Lock()
		if t.in == r {
			t.users += by
		}
		if hold {
			if t.holds += by; w.fits != nil {
				t.stays += by
			}
		}
		t.mu.Unlock()
	}
	count(1) // before Came: who takes it may let it go at once
	if !w.Came(t, hold) {
		count(-1)
		return
	}
	w.has[t] = true
}

func (r *targets) add(t *Inspected, hold bool) {
	if r.all != nil {
		defer r.all.add(t, false)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.mu.Lock()
	gone, known := t.gone, slices.Contains(r.list, t)
	if !known && t.in == r {
		t.unnamed = t.kind == "iframe"
	}
	t.mu.Unlock()
	if gone {
		return
	}
	if known {
		for _, w := range r.by {
			if t.kind == "service_worker" || t.kind == "worker" { // it runs, or runs again
				r.offer(w, t, hold)
			} else if w.has[t] {
				w.Changed(t)
			}
		}
		return
	}
	r.list = append(r.list, t)
	for _, w := range r.by {
		r.offer(w, t, hold)
	}
}

// name says that the address of t is known, if that is new.
func (r *targets) name(t *Inspected) {
	if r.all != nil {
		defer r.all.add(t, false) // which has it already: it has changed
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.mu.Lock()
	was := t.unnamed
	t.unnamed = false
	gone := t.gone
	t.mu.Unlock()
	if !was || gone {
		return
	}
	for _, w := range r.by {
		if !w.has[t] {
			r.offer(w, t, false)
		} else if w.Named != nil {
			w.Named(t)
		}
	}
}

func (r *targets) remove(t *Inspected) {
	if r.all != nil {
		defer r.all.remove(t)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = slices.DeleteFunc(r.list, func(o *Inspected) bool { return o == t })
	for _, w := range r.by {
		if w.has[t] || w.hears[t] {
			delete(w.has, t)
			delete(w.hears, t)
			w.Went(t)
		}
	}
}

// watched reports whether somebody wants to know of those that come.
func (r *targets) watched() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.by) > 0
}

// watch tells w of all there are, and of those to come until stop.
func (r *targets) watch(to *Watcher, fits func(*Inspected) bool) (w *watch, stop func()) {
	w = &watch{Watcher: to, fits: fits, has: map[*Inspected]bool{}, hears: map[*Inspected]bool{}, since: time.Now()}
	r.mu.Lock()
	r.by = append(r.by, w)
	r.mu.Unlock()
	r.look(w)
	return w, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.by = slices.DeleteFunc(r.by, func(o *watch) bool { return o == w })
		for t := range w.has {
			t.mu.Lock()
			if t.in == r {
				t.users--
			}
			t.mu.Unlock()
		}
		clear(w.has)
		clear(w.hears)
	}
}

func (r *targets) look(w *watch) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.list {
		r.offer(w, t, false)
	}
}

// waits reports whether a watcher wants to have what comes before its first script. A
// document without one gets its engine for that.
func (r *targets) waits() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.by, func(w *watch) bool { return w.Wait })
}

// visits notes that a page of origin is in the tab.
func (r *targets) visits(origin string) {
	if r.top != nil {
		r = r.top
	}
	s := &r.sites
	s.mu.Lock()
	if origin == "" || s.origins[origin] {
		s.mu.Unlock()
		return
	}
	if s.origins == nil {
		s.origins = map[string]bool{}
	}
	s.origins[origin] = true
	var tell []func()
	for _, f := range s.look {
		tell = append(tell, f)
	}
	s.mu.Unlock()
	for _, f := range tell {
		f()
	}
}

func (r *targets) has(origin string) bool {
	r.sites.mu.Lock()
	defer r.sites.mu.Unlock()
	return r.sites.origins[origin]
}

// WatchTargets tells w of what p has, before it returns, and of what comes and goes until
// stop is called, which w isn't told of. Only p's goroutine may call it.
func (p *Page) WatchTargets(w *Watcher) (stop func()) {
	r := p.targets
	if r == nil {
		return func() {}
	}
	_, stop = r.watch(w, nil)
	if r.top != nil || p.self != nil || p.broadcast == nil {
		return stop
	}
	workers := p.broadcast.serviceWorkers().targets
	fits := func(t *Inspected) bool { return r.has(t.origin) }
	of, end := workers.watch(w, fits)
	s := &r.sites
	s.mu.Lock()
	if s.look == nil {
		s.look = map[*watch]func(){}
	}
	s.look[of] = func() { workers.look(of) }
	s.mu.Unlock()
	workers.look(of) // for an origin that came in between
	first := stop
	return func() {
		first()
		end()
		s.mu.Lock()
		delete(s.look, of)
		s.mu.Unlock()
	}
}

// comes makes the target of w, a worker of a page, whose script is on its way.
func (w *worker) comes(sub *Page) *Inspected {
	in := sub.boss.targets
	if w.shared || in == nil {
		return nil
	}
	t := newInspected(newTargetID(), "worker", in)
	t.name, t.frame, t.coming = w.name, sub.FrameID(), true
	sub.targets.of = t.ID
	in.add(t, false)
	return t
}

// inspected makes the target of w, which runs in sub.
func (w *worker) inspected(sub *Page) *Inspected {
	if w.target != nil {
		return w.target
	}
	kind, in := "worker", sub.boss.targets
	switch {
	case w.audio != nil:
		kind = "worklet"
	case w.sw != nil:
		kind, in = "service_worker", w.swHub.targets
	case w.shared: // Chromium doesn't attach it to the tools of a page
		kind, in = "shared_worker", &sub.broadcast.workers
	}
	if in == nil {
		return nil
	}
	if w.sw != nil {
		t := w.swHub.seen(w)
		if t != nil {
			sub.targets.of = t.ID
		}
		return t
	}
	t := newInspected(newTargetID(), kind, in)
	t.name, t.frame = w.name, sub.FrameID()
	sub.targets.of = t.ID
	return t
}

// seen is what the developer tools have for w, the worker of a service worker.
func (h *swHub) seen(w *worker) *Inspected {
	h.mu.Lock()
	defer h.mu.Unlock()
	if w.sw.w != w {
		return nil
	}
	return w.sw.seen
}

// target makes what the developer tools have for the next worker of v: the same as before if
// they are still with it. It is called with mu held.
func (h *swHub) target(v *swVersion) {
	if t := v.seen; t != nil {
		t.version.Store(int64(v.id))
		if t.Early() || t.sleeps() && t.attached() {
			return
		}
		go t.leaves(false)
	}
	v.seen = newInspected(newTargetID(), "service_worker", h.targets)
	v.seen.origin, v.seen.scope, v.seen.url = siteOf(v.reg.origin).Origin, v.reg.scope, v.url
	v.seen.version.Store(int64(v.id))
}

// Updates reports whether t is a newer version of the service worker o: of its registration
// and with the script of the same address.
func (t *Inspected) Updates(o *Inspected) bool {
	if t == o || t.kind != "service_worker" || o.kind != t.kind || t.origin != o.origin || t.scope != o.scope {
		return false
	}
	a, _ := t.Address()
	b, _ := o.Address()
	v, was := t.version.Load(), o.version.Load()
	return a == b && (v == 0 || was != 0 && v > was)
}

// comesEarly has the developer tools know of the worker for a new service worker before its
// script is asked for, as Chromium has it, and waits for those that hold it, but not for a
// client of the browser (ThrottleServiceWorkerMainScriptFetch). nil: nobody looks. begins
// goes on with it once the script runs.
func (h *swHub) comesEarly(ctx context.Context, p *Page, address, scope string) *Inspected {
	if !h.targets.watched() {
		return nil
	}
	t := newInspected(newTargetID(), "service_worker", h.targets)
	t.origin, t.scope, t.url, t.early = siteOf(p.storageKey()).Origin, scope, address, true
	t.in.add(t, true)
	for {
		t.mu.Lock()
		held := t.stays > 0
		t.mu.Unlock()
		if !held {
			return t
		}
		select {
		case <-ctx.Done():
			return t
		case <-t.signal:
		}
	}
}

// leaves is for a worker that has ended, whose page is on this goroutine.
func (w *worker) leaves(t *Inspected) {
	if w.sw != nil {
		h := w.swHub
		again := func() bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return w.sw.seen == t && w.sw.state != "redundant" && (h.home == nil || h.home.ctx.Err() == nil)
		}
		if again() && t.rests() && again() {
			return
		}
	}
	t.leaves(true)
}

// isApart reports whether src, in the iframe n of p, is of another site, or of an
// origin of its own by its sandbox, or tells that nothing came. Chromium has another
// process for it then.
func (p *Page) isApart(n *dom.Node, src frameSource) bool {
	if src.failed != nil || sandboxed(n) && !p.opaque {
		return true
	}
	if src.inherits {
		return false
	}
	u, err := url.Parse(src.url)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return !fetch.SameSite(p.documentURL(), u)
}

// Within is the frame that the frame t is in, empty if that is the page of the tab.
func (t *Inspected) Within() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.page == nil {
		return ""
	}
	return t.page.seat.parent
}

// Parent is the target that t is a part of, empty if there is none.
func (t *Inspected) Parent() string {
	if t.in.of == nil {
		return ""
	}
	return t.in.of()
}

// Tab is the id of the tab that t is in, empty if it is in none.
func (t *Inspected) Tab() string {
	if t.in.tab == nil {
		return ""
	}
	return t.in.tab()
}

// WatchParts tells w of the frames that are targets and the dedicated workers of all pages and
// workers of b, before it returns, and of what comes and goes until stop is called. It can't
// hold them.
func (b *BroadcastBus) WatchParts(w *Watcher) (stop func()) {
	_, stop = b.parts.watch(w, nil)
	return stop
}

// WatchWorkers tells w of the service workers and shared workers of all pages of b, before
// it returns, and of what comes and goes until stop is called.
func (b *BroadcastBus) WatchWorkers(w *Watcher) (stop func()) {
	_, first := b.serviceWorkers().targets.watch(w, nil)
	_, second := b.workers.watch(w, nil)
	return func() {
		first()
		second()
	}
}

// WatchAllWorkers is WatchWorkers for the pages that p shares its profile with.
func (p *Page) WatchAllWorkers(w *Watcher) (stop func()) {
	if p.broadcast == nil {
		return func() {}
	}
	return p.broadcast.WatchWorkers(w)
}

// ID names what the pages of b have together, as Chromium's developer tools name browser
// contexts.
func (b *BroadcastBus) ID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.name == "" {
		b.name = newTargetID()
	}
	return b.name
}

// Shared is what p has together with the other pages of its profile, or nil.
func (p *Page) Shared() *BroadcastBus { return p.broadcast }

// Ends has fn called on any goroutine when t is gone, at once if it is.
func (t *Inspected) Ends(fn func()) {
	t.mu.Lock()
	gone := t.gone
	if !gone {
		t.ends = append(t.ends, fn)
	}
	t.mu.Unlock()
	if gone {
		fn()
	}
}

func (t *Inspected) stopsBy(end func()) {
	if t != nil {
		t.mu.Lock()
		t.stop = end
		t.mu.Unlock()
	}
}

// Stop ends a worker, whatever its script is doing. A service worker may run again.
func (t *Inspected) Stop() {
	t.mu.Lock()
	end := t.stop
	t.mu.Unlock()
	if end != nil {
		end()
	}
}

// Below are the workers and the frames of other sites that are in t itself.
func (t *Inspected) Below() []*Inspected {
	t.mu.Lock()
	p := t.page
	t.mu.Unlock()
	if p == nil || p.targets == t.in {
		return nil
	}
	return p.targets.shows()
}

func (r *targets) shows() (l []*Inspected) {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.list {
		t.mu.Lock()
		if !t.gone && !t.coming && !t.asleep && t.kind != "worklet" {
			l = append(l, t)
		}
		t.mu.Unlock()
	}
	return l
}
