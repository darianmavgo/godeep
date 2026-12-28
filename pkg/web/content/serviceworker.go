package content

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// Service workers (W3C Service Workers). A registration belongs to an origin and
// is shared by all pages of the profile. Its workers are workers like others
// (worker.go) which nobody owns: one runs with the page that first needs it, ends
// with that page, and is started again when it has something to do. The script
// side is prelude/44_serviceworker.js.

// swHub has the registrations of a profile and the pages they are for.
type swHub struct {
	// telling is held while pages are told of a change, so that they hear of
	// all in one order. No page's goroutine takes it.
	telling sync.Mutex

	targets *targets   // the workers that run, for developer tools
	home    *swHome    // where the workers run, or nil: with their pages
	mu      sync.Mutex // for all below, and in swReg and swVersion
	last    int
	regs    []*swReg
	jobs    map[string]*sync.Mutex // by origin and scope: one at a time
	clients map[*Page]*swClient
	locks   lockHub
	files   fileHub
	caches  map[int]*swCache
	cached  int // bytes in all of them, and in those only the database has
	unsaved int // bytes in those that are in memory alone

	// See swkeep.go.
	store   *settings.Store
	ctx     context.Context // for the store
	known   map[string]bool // the origins that have been read
	changes []func(*settings.WebWorkerTx)
	bodies  []*cacheEntry // that are among the changes
	asked   bool          // a goroutine is to write them
	saving  sync.Mutex

	// See inspectsw.go.
	watch      []*func(WorkerChange)
	numbers    swNumbers
	background backgroundLog
	reports    reportLog
	renews     atomic.Bool // each document has its worker's script looked at first
}

type swReg struct {
	id                          int
	num                         int    // what the developer tools show, and 1
	origin, scope, cache        string // origin: the storage key
	installing, waiting, active *swVersion
	comes                       *swVersion // its script runs for the first time
	gone                        bool       // unregistered, but pages may still have its worker
	preload                     bool
	preloadHeader               string
	cookies                     swCookies
	saved                       string // what the database has
}

// swVersion is one script of a registration: a ServiceWorker.
type swVersion struct {
	id      int
	num     int // as in swReg
	reg     *swReg
	url     string
	module  bool
	source  string
	header  http.Header       // it came with
	imports map[string]string // what importScripts got
	state   string
	skip    bool // skipWaiting
	fetches bool // it listens for fetches
	w       *worker
	runs    string              // how w does: see inspectsw.go
	target  string              // names w
	seen    *Inspected          // w for the developer tools
	got     time.Time           // when its script came
	script  *fetch.WorkerScript // how, for the developer tools
}

type swClient struct {
	id, url, kind, frame string
	seq                  int
	origin               string
	control              *swVersion
	there                bool // it had its page when it came under control: not from its load on
}

// swError is an error that scripts get.
type swError struct{ kind, msg string }

func (e *swError) Error() string { return e.kind + ": " + e.msg }

func (b *BroadcastBus) serviceWorkers() *swHub {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sw == nil {
		b.sw = &swHub{targets: new(targets), home: b.home, jobs: map[string]*sync.Mutex{}, clients: map[*Page]*swClient{}}
	}
	return b.sw
}

// swHub is the hub of p's profile. Only p's goroutine may call it.
func (p *Page) swHub() *swHub {
	if h := p.sw.Load(); h != nil {
		return h
	}
	if p.broadcast == nil {
		p.broadcast = NewBroadcastBus()
		p.broadcast.Register(p)
	}
	kind := "window"
	if p.self != nil {
		kind = p.self.kind()
	}
	p.enterSW(kind, nil)
	return p.sw.Load()
}

// enterSW makes p a client, which the service worker for its address controls, or
// that of the page it inherits from.
func (p *Page) enterSW(kind string, from *swVersion) {
	if p.broadcast == nil || p.sw.Load() != nil {
		return
	}
	p.hub() // which others may want
	h := p.broadcast.serviceWorkers()
	c := &swClient{id: p.came.name(), url: p.URL, kind: kind, frame: "top-level", origin: p.storageKey(), control: from}
	if c.id == "" {
		c.id = newClientID()
	}
	switch {
	case kind != "window":
		c.frame = "none"
	case p.iframeDepth > 0:
		c.frame = "nested"
	}
	h.mu.Lock()
	var due, look *swReg
	var come []*swReg
	if p.storageKey() != "" && !p.opaque {
		come = h.open(p.ctxOrBG(), p.store, p.storageKey())
	}
	if from == nil && kind != "service" && p.origin != "" && !p.opaque && !fetch.BypassesWorkers(p.ctxOrBG()) {
		if reg := h.match(p.storageKey(), p.URL); reg != nil {
			c.control = reg.active
			if reg.waiting != nil && !h.used(reg.active) {
				due = reg
			}
			if kind == "window" && p.fetcher != nil {
				look = reg
			}
		}
	}
	h.last++
	c.seq = h.last
	h.clients[p] = c
	h.informOf(c.control)
	h.mu.Unlock()
	p.sw.Store(h)
	for _, reg := range come {
		if len(reg.cookies.subs) > 0 {
			h.subscribe(p, reg, nil, true)
		}
	}
	if due != nil {
		host := h.host(p)
		host.spawn(func(context.Context) { h.activate(host, due) })
	}
	if look != nil {
		h.lookAgain(p, look)
	}
}

func newClientID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// leaveSW ends the workers that run with p, and what waits for p to be gone.
func (p *Page) leaveSW() {
	h := p.sw.Load()
	if h == nil {
		return
	}
	h.locks.leave(p)
	h.files.leave(p)
	h.reports.leaves(p.reports)
	h.mu.Lock()
	c := h.clients[p]
	delete(h.clients, p)
	if c != nil {
		h.informOf(c.control)
	}
	h.closeCaches(p)
	var end []*worker
	var due []*swReg
	for _, reg := range h.regs {
		for _, v := range []*swVersion{reg.installing, reg.waiting, reg.active} {
			if v != nil && v.w != nil && v.w.boss == p {
				end = append(end, v.w)
			}
		}
		if c != nil && c.control != nil && c.control == reg.active && !h.used(reg.active) && (reg.gone || reg.waiting != nil) {
			due = append(due, reg)
		}
	}
	var other *Page
	for q, c := range h.clients {
		if c.kind == "window" && len(due) > 0 && c.origin == due[0].origin && !q.inbox.closed() {
			other = q
		}
	}
	if h.home != nil && h.home.ctx.Err() == nil {
		other = h.host(p)
	}
	h.mu.Unlock()
	for _, w := range end {
		w.end()
	}
	for _, reg := range due {
		if other != nil {
			other.spawn(func(context.Context) {
				if h.isGone(reg) {
					h.clear(reg)
				} else {
					h.activate(other, reg)
				}
			})
		} else if h.isGone(reg) {
			h.mu.Lock()
			h.drop(reg)
			h.mu.Unlock()
			h.forgetBackground(reg)
		}
	}
	h.save()
}

func (h *swHub) isGone(reg *swReg) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return reg.gone
}

func (h *swHub) drop(reg *swReg) {
	h.regs = slices.DeleteFunc(h.regs, func(r *swReg) bool { return r == reg })
}

// controlOf is the service worker that controls p.
func (h *swHub) controlOf(p *Page) *swVersion {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.clients[p]; c != nil {
		return c.control
	}
	return nil
}

// match finds the registration for an address, find that of a scope. Both are
// called with mu held.
func (h *swHub) match(origin, address string) (best *swReg) {
	address, _, _ = strings.Cut(address, "#")
	for _, r := range h.regs {
		if !r.gone && r.origin == origin && strings.HasPrefix(address, r.scope) && (best == nil || len(r.scope) > len(best.scope)) {
			best = r
		}
	}
	return best
}

func (h *swHub) find(origin, scope string) *swReg {
	for _, r := range h.regs {
		if !r.gone && r.origin == origin && r.scope == scope {
			return r
		}
	}
	return nil
}

func (h *swHub) byID(id int) *swReg {
	for _, r := range h.regs {
		if r.id == id {
			return r
		}
	}
	return nil
}

func (h *swHub) version(id int) *swVersion {
	for _, r := range h.regs {
		for _, v := range []*swVersion{r.installing, r.waiting, r.active} {
			if v != nil && v.id == id {
				return v
			}
		}
	}
	return nil
}

// used reports whether v controls a page.
func (h *swHub) used(v *swVersion) bool {
	for _, c := range h.clients {
		if v != nil && c.control == v {
			return true
		}
	}
	return false
}

func (r *swReg) newest() *swVersion {
	for _, v := range []*swVersion{r.installing, r.waiting, r.active} {
		if v != nil {
			return v
		}
	}
	return nil
}

type swView struct {
	ID    int    `json:"id"`
	URL   string `json:"url"`
	State string `json:"state"`
}

type swRegView struct {
	ID         int     `json:"id"`
	Scope      string  `json:"scope"`
	Cache      string  `json:"cache"`
	Installing *swView `json:"installing"`
	Waiting    *swView `json:"waiting"`
	Active     *swView `json:"active"`
}

func (v *swVersion) view() *swView {
	if v == nil {
		return nil
	}
	return &swView{v.id, v.url, v.state}
}

func (r *swReg) view() *swRegView {
	return &swRegView{r.id, r.scope, r.cache, r.installing.view(), r.waiting.view(), r.active.view()}
}

func (h *swHub) viewOf(reg *swReg) *swRegView {
	h.mu.Lock()
	defer h.mu.Unlock()
	return reg.view()
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// change does something to reg and tells the pages of its origin: how it is now,
// and which of its workers have another state. fn is called with mu held.
func (h *swHub) change(reg *swReg, found bool, fn func() []*swVersion) {
	h.telling.Lock()
	defer h.telling.Unlock()
	h.mu.Lock()
	var moved []*swView
	fresh := fn()
	for _, v := range fresh {
		moved = append(moved, v.view())
		h.informOf(v)
	}
	h.keep(reg)
	view, states := jsonOf(reg.view()), jsonOf(moved)
	to := h.audience(reg.origin)
	var over []*Inspected // those stopped that won't run again
	for _, v := range fresh {
		if v.state == "redundant" && v.seen != nil && v.seen.sleeps() {
			over = append(over, v.seen)
		}
	}
	h.mu.Unlock()
	for _, t := range over {
		t.leaves(false)
	}
	for _, p := range to {
		p.post(func() { _, _ = p.Runtime.Call("__swSet", view, states, found) })
	}
}

// audience is the pages and workers of an origin. It is called with mu held.
func (h *swHub) audience(origin string) (to []*Page) {
	for p, c := range h.clients {
		if c.origin == origin {
			to = append(to, p)
		}
	}
	return to
}

// control gives the pages that fit a new service worker.
func (h *swHub) control(v *swVersion, fits func(*swClient) bool) {
	h.telling.Lock()
	defer h.telling.Unlock()
	h.mu.Lock()
	var to []*Page
	var was []*swVersion
	for p, c := range h.clients {
		if c.kind != "service" && c.control != v && fits(c) {
			if c.control != nil && !slices.Contains(was, c.control) {
				was = append(was, c.control)
			}
			c.control, c.there = v, true
			to = append(to, p)
		}
	}
	if len(to) > 0 {
		h.informOf(append(was, v)...)
	}
	view := jsonOf(v.view())
	h.mu.Unlock()
	for _, p := range to {
		p.post(func() { _, _ = p.Runtime.Call("__swControl", view) })
	}
}

// swAnswer is what came of an event in a service worker.
type swAnswer struct {
	ok, gone   bool // gone: the worker ended before
	json, body string
	part       int // 1: the head of an answer that comes in parts, 2: one of them
}

// running gives the worker of v, which it starts with p if need be.
func (h *swHub) running(p *Page, v *swVersion) *worker {
	h.mu.Lock()
	defer h.mu.Unlock()
	if v.w != nil && !v.w.isEnded() {
		return v.w
	}
	if v.state == "redundant" || p.inbox.closed() && h.home == nil || h.home != nil && h.home.ctx.Err() != nil {
		return nil
	}
	of := siteOf(v.reg.origin) // not that of the page around a frame
	if q := h.host(p); q != p {
		p, q.origin, q.crossSiteFrame = q, of.Origin, of.Top != ""
	}
	w := &worker{module: v.module, url: v.url, header: v.header, hub: p.ports, users: map[*Page]int{}, sw: v, swHub: h, boss: p, ran: make(chan struct{}), isolation: p.isolation, script: v.script}
	_ = w.isolate(p.secure) // a service worker has its own
	w.ctx, w.cancel = context.WithCancel(fetch.WithWorker(p.ctxOrBG()))
	h.starts(v, w)
	sub := p.workerPage(w)
	sub.origin, sub.crossSiteFrame = of.Origin, of.Top != ""
	p.spawn(func(ctx context.Context) {
		defer context.AfterFunc(ctx, w.end)()
		defer w.end()
		loaded := func() {
			h.mu.Lock()
			if v.state != "parsed" { // else it is being installed, which comes first
				h.goes(v, w, swRunning)
			}
			h.mu.Unlock()
			close(w.ran)
		}
		if err := w.run(sub, v.source, loaded); err != nil && w.ctx.Err() == nil {
			p.AddConsole("error", "service worker: "+err.Error())
		}
	})
	return w
}

// event sends an event to v and waits for what comes of it.
func (h *swHub) event(ctx context.Context, p *Page, v *swVersion, kind string, data any) swAnswer {
	return h.eventInParts(ctx, p, v, kind, data, nil, nil)
}

// eventInParts is event for an answer that can come in parts, which it gives to
// part. pre, if not nil, is the preloaded answer that goes with the event.
func (h *swHub) eventInParts(ctx context.Context, p *Page, v *swVersion, kind string, data any, part func(swAnswer) error, pre *preload) swAnswer {
	text := jsonOf(data)
	for range 2 {
		w := h.running(p, v)
		if w == nil {
			break
		}
		var mu sync.Mutex
		var come []swAnswer
		ch := make(chan struct{}, 1)
		id := w.expect(func(a swAnswer) {
			mu.Lock()
			come = append(come, a)
			mu.Unlock()
			select {
			case ch <- struct{}{}:
			default:
			}
		})
		w.preloads(id, pre)
		fetch.WorkerAsked(ctx)
		w.tell(func(sub *Page) {
			if _, err := sub.Runtime.Call("__swEvent", id, kind, text); err != nil {
				w.answer(id, swAnswer{})
				w.rest(id)
			}
		})
		again, parted := false, false
		for !again {
			select {
			case <-ch:
			case <-ctx.Done():
				w.forget(id)
				return swAnswer{gone: true}
			}
			mu.Lock()
			l := come
			come = nil
			mu.Unlock()
			for _, a := range l {
				switch {
				case a.part != 0:
					parted = true
					if part == nil || part(a) != nil {
						w.forget(id)
						return swAnswer{json: a.json}
					}
				case a.gone && parted:
					return swAnswer{json: "{}"}
				case a.gone && (p != w.boss || h.home != nil):
					again = true // it ended with another page
				default:
					return a
				}
			}
		}
	}
	pre.cancel()
	return swAnswer{gone: true}
}

// tell sends an event to v that nobody waits for.
func (h *swHub) tell(p *Page, v *swVersion, kind, text string) {
	for range 2 {
		w := h.running(p, v)
		if w == nil {
			return
		}
		if id := w.expect(func(swAnswer) {}); id != 0 {
			w.tell(func(sub *Page) { _, _ = sub.Runtime.Call("__swEvent", id, kind, text) })
			return
		}
	}
}

func (w *worker) isEnded() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ended || w.resting
}

func (w *worker) kind() string {
	switch {
	case w.sw != nil:
		return "service"
	case w.shared:
		return "sharedworker"
	}
	return "worker"
}

// expect keeps fn for the answer to an event, and gives the event's number.
func (w *worker) expect(fn func(swAnswer)) int {
	w.mu.Lock()
	if w.ended || w.resting {
		w.mu.Unlock()
		fn(swAnswer{gone: true})
		return 0
	}
	defer w.mu.Unlock()
	w.lastEvent++
	if w.events == nil {
		w.events = map[int]func(swAnswer){}
	}
	w.events[w.lastEvent] = fn
	if w.busy == nil {
		w.busy = map[int]time.Time{}
	}
	w.busy[w.lastEvent] = time.Now()
	return w.lastEvent
}

// answer gives a to who waits for it; false: nobody does.
func (w *worker) answer(id int, a swAnswer) bool {
	w.mu.Lock()
	fn := w.events[id]
	if a.part == 0 {
		delete(w.events, id)
	}
	last := w.retired && len(w.events) == 0
	w.mu.Unlock()
	if fn != nil {
		fn(a)
	}
	if last {
		w.end()
	}
	return fn != nil
}

// forget is that nobody waits for the answer to an event any more.
func (w *worker) forget(id int) {
	w.mu.Lock()
	delete(w.events, id)
	last := w.retired && len(w.events) == 0
	w.mu.Unlock()
	if last {
		w.end()
	}
}

// retire ends w once it has answered all it has been told.
func (w *worker) retire() {
	w.mu.Lock()
	w.retired = true
	last := len(w.events) == 0
	w.mu.Unlock()
	if last {
		w.end()
	}
}

// job begins a job for a scope and returns what ends it.
func (h *swHub) job(origin, scope string) func() {
	h.mu.Lock()
	j := h.jobs[origin+"\n"+scope]
	if j == nil {
		j = &sync.Mutex{}
		h.jobs[origin+"\n"+scope] = j
	}
	h.mu.Unlock()
	j.Lock()
	return sync.OnceFunc(j.Unlock)
}

// script gets the script of a service worker.
// The worker is seen if the developer tools have it already.
func (h *swHub) script(p *Page, address, scope string, past bool, seen *Inspected) (*swVersion, error) {
	if p.fetcher == nil {
		return nil, &swError{"TypeError", "there is nothing at this address"}
	}
	fail := func(kind, why string) (*swVersion, error) {
		return nil, &swError{kind, fmt.Sprintf("Failed to register a ServiceWorker for scope ('%s') with script ('%s'): %s", scope, address, why)}
	}
	fresh := "max-age=0"
	if past {
		fresh = "no-cache"
	}
	// Chromium shows this request in the tools of the worker, not in those of the page.
	var script *fetch.WorkerScript
	var watch *fetch.Watch
	id := ""
	if seen != nil {
		watch, id = &seen.watch, seen.id
	} else if h.targets.watched() {
		script = &fetch.WorkerScript{Apart: true}
	}
	ctx := fetch.WithDocument(fetch.WithFrame(fetch.WithWatch(p.withTop(p.ctxOrBG()), watch), "", p.Address()), "")
	res, err := p.fetcher.Do(fetch.WithWorkerScript(ctx, script), fetch.Request{ID: id, Method: http.MethodGet, URL: address, Dest: "serviceworker", Mode: "same-origin", Redirect: "error", InitiatorOrigin: p.initiator(),
		Header: http.Header{"Service-Worker": {"script"}, "Cache-Control": {fresh}, "Referer": {p.docSeen().referrerTo(address)}},
		By:     &fetch.Initiator{Type: "other", URL: p.Address()}})
	var bad *fetch.StatusError
	switch {
	case errors.As(err, &bad):
		return fail("TypeError", fmt.Sprintf("A bad HTTP response code (%d) was received when fetching the script.", bad.Status))
	case err != nil:
		return fail("TypeError", "An unknown error occurred when fetching the script.")
	case !isScriptType(res.Header):
		return fail("SecurityError", fmt.Sprintf("The script has an unsupported MIME type ('%s').", fetch.ContentType(res.Header)))
	}
	u, _ := url.Parse(address)
	s, _ := url.Parse(scope)
	if u == nil || s == nil {
		return fail("TypeError", "The URL is invalid.")
	}
	most := u.ResolveReference(&url.URL{Path: "./"}).EscapedPath()
	if allowed := res.Header.Get("Service-Worker-Allowed"); allowed != "" {
		if a, err := u.Parse(allowed); err == nil && a.Host == u.Host && a.Scheme == u.Scheme {
			most = a.EscapedPath()
		}
	}
	if !strings.HasPrefix(s.EscapedPath(), most) {
		return nil, &swError{"SecurityError", fmt.Sprintf("Failed to register a ServiceWorker for scope ('%s') with script ('%s'): The path of the provided scope ('%s') is not under the max scope allowed ('%s'). Adjust the scope, move the Service Worker script, or use the Service-Worker-Allowed HTTP header to allow the scope.", scope, address, s.EscapedPath(), most)}
	}
	return &swVersion{url: address, got: time.Now(), script: script, seen: seen, header: res.Header, source: strings.TrimPrefix(string(res.Body), "\uFEFF")}, nil
}

// named is a step of a request that goes by that name instead of its own.
func named(step any, id string) any {
	switch s := step.(type) {
	case *fetch.Sent:
		c := *s
		c.ID = id
		return &c
	case *fetch.Answered:
		c := *s
		c.ID = id
		return &c
	case *fetch.Came:
		c := *s
		c.ID = id
		return &c
	case *fetch.Ended:
		c := *s
		c.ID = id
		return &c
	}
	return step
}

func (d docInfo) referrerTo(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return d.referrerFor(u)
}

// register registers a script. reply is called as soon as the page can know.
func (h *swHub) register(p *Page, address, scope, cache string, module bool, reply func(any, error)) {
	done := h.job(p.storageKey(), scope)
	defer done()
	h.mu.Lock()
	reg := h.find(p.storageKey(), scope)
	same := false
	if reg != nil {
		v := reg.newest()
		same = v != nil && v.url == address && v.module == module && reg.cache == cache
	}
	h.mu.Unlock()
	if same {
		reply(h.viewOf(reg), nil)
		return
	}
	seen := h.comesEarly(p.ctxOrBG(), p, address, scope)
	next, err := h.script(p, address, scope, false, seen)
	if err != nil {
		seen.leaves(false)
		reply(nil, err)
		return
	}
	h.mu.Lock()
	if reg == nil {
		h.last++
		reg = &swReg{id: h.last, origin: p.storageKey(), scope: scope, cache: cache}
		h.regs = append(h.regs, reg)
	} else {
		reg.cache = cache
		v := reg.newest()
		same = v != nil && v.url == address && v.module == module && v.source == next.source
	}
	h.mu.Unlock()
	if same {
		seen.leaves(false)
		reply(h.viewOf(reg), nil)
		return
	}
	next.module = module
	h.install(p, reg, next, reply, done)
}

// update looks for a new version of the script of a registration.
func (h *swHub) update(p *Page, reg *swReg, reply func(any, error)) {
	h.renew(p, reg, false, false, reply)
}

// renew is update, which can ask past what is kept of the script, and can take it for new
// also if it is the same.
func (h *swHub) renew(p *Page, reg *swReg, past, always bool, reply func(any, error)) {
	done := h.job(reg.origin, reg.scope)
	defer done()
	h.mu.Lock()
	v, gone := reg.newest(), reg.gone
	h.mu.Unlock()
	if v == nil || gone {
		reply(nil, &swError{"TypeError", fmt.Sprintf("Failed to update a ServiceWorker for scope ('%s') with script ('Unknown'): No installed service worker", reg.scope)})
		return
	}
	next, err := h.script(p, v.url, reg.scope, past, nil)
	if err != nil {
		reply(nil, err)
		return
	}
	h.mu.Lock()
	was := make(map[string]string, len(v.imports))
	for k, s := range v.imports {
		was[k] = s
	}
	h.mu.Unlock()
	same := next.source == v.source && !always
	for at, s := range was {
		if !same {
			break
		}
		if u, err := url.Parse(at); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
			res, err := p.fetcher.Do(fetch.WithWatch(p.withTop(p.ctxOrBG()), nil), fetch.Request{Method: http.MethodGet, URL: at, Mode: "no-cors", Dest: "script", Credentials: "include", InitiatorOrigin: p.initiator(), Header: http.Header{"Cache-Control": {"max-age=0"}}})
			same = err == nil && strings.TrimPrefix(string(res.Body), "\uFEFF") == s
		}
	}
	if same {
		reply(h.viewOf(reg), nil)
		return
	}
	next.module = v.module
	h.install(p, reg, next, reply, done)
}

// install runs a new version and installs it. done ends the job.
func (h *swHub) install(p *Page, reg *swReg, v *swVersion, reply func(any, error), done func()) {
	h.mu.Lock()
	h.last++
	v.id, v.reg, v.state, v.imports = h.last, reg, "parsed", map[string]string{}
	made := reg.newest() == nil
	reg.comes = v
	h.numbered(reg, v)
	if made {
		h.informOfReg(reg)
	}
	got := v.got
	v.got = time.Time{}
	h.informOf(v)
	v.got = got
	h.informOf(v)
	h.mu.Unlock()
	h.keepNumbers()
	p.broadcast.sites.use(reg.origin)
	fail := func(why string) {
		what := "register"
		if !made {
			what = "update"
		}
		h.informOfError(v, fmt.Sprintf("Failed to %s a ServiceWorker for scope ('%s') with script ('%s'): ", what, reg.scope, v.url), "", -1, -1)
		h.change(reg, false, func() []*swVersion {
			v.state, reg.comes = "redundant", nil
			if reg.installing == v {
				reg.installing = nil
			}
			if reg.newest() == nil {
				reg.gone = true
				h.drop(reg)
			}
			return []*swVersion{v}
		})
		if v.w != nil {
			v.w.end()
		}
		if why != "" {
			reply(nil, &swError{"TypeError", fmt.Sprintf("Failed to register a ServiceWorker for scope ('%s') with script ('%s'): %s", reg.scope, v.url, why)})
		}
	}
	w := h.running(p, v)
	if w == nil {
		v.seen.leaves(false)
		fail("The page is gone.")
		return
	}
	select {
	case <-w.ran:
	case <-w.ctx.Done():
		fail("ServiceWorker script evaluation failed")
		return
	}
	if w.evalErr != nil {
		fail("ServiceWorker script evaluation failed")
		return
	}
	h.change(reg, false, func() []*swVersion {
		reg.installing, reg.comes, v.state = v, nil, "installing"
		return []*swVersion{v}
	})
	h.mu.Lock()
	if made {
		h.informOfReg(reg)
	}
	h.goes(v, v.w, swRunning)
	h.mu.Unlock()
	reply(h.viewOf(reg), nil)
	h.change(reg, true, func() []*swVersion { return nil })
	if !h.event(p.ctxOrBG(), p, v, "install", nil).ok {
		fail("")
		return
	}
	var end []*worker
	h.change(reg, false, func() (moved []*swVersion) {
		if old := reg.waiting; old != nil {
			old.state = "redundant"
			moved = append(moved, old)
			if old.w != nil {
				end = append(end, old.w)
			}
		}
		reg.waiting, reg.installing, v.state = v, nil, "installed"
		return append(moved, v)
	})
	for _, w := range end {
		w.end()
	}
	done()
	h.activate(p, reg)
}

// activate makes the waiting worker of reg the active one, if it may be.
func (h *swHub) activate(p *Page, reg *swReg) {
	h.mu.Lock()
	v, old := reg.waiting, reg.active
	may := v != nil && (old == nil || v.skip || !h.used(old)) && !reg.gone
	h.mu.Unlock()
	if !may {
		return
	}
	first := false
	h.change(reg, false, func() (moved []*swVersion) {
		if reg.waiting != v {
			return nil
		}
		first = true
		if old != nil {
			old.state = "redundant"
			moved = append(moved, old)
		}
		reg.active, reg.waiting, v.state = v, nil, "activating"
		return append(moved, v)
	})
	if !first {
		return
	}
	if old != nil {
		h.control(v, func(c *swClient) bool { return c.control == old })
	}
	h.event(p.ctxOrBG(), p, v, "activate", nil)
	h.change(reg, false, func() []*swVersion {
		if v.state != "activating" {
			return nil
		}
		v.state = "activated"
		return []*swVersion{v}
	})
	if old != nil && old.w != nil {
		old.w.retire()
	}
}

// unregister takes a registration away. Pages keep the worker they have.
func (h *swHub) unregister(reg *swReg) bool {
	defer h.job(reg.origin, reg.scope)()
	h.mu.Lock()
	was := reg.gone
	reg.gone = true
	h.keep(reg)
	if !was {
		h.informOfReg(reg)
	}
	used := h.used(reg.active)
	h.mu.Unlock()
	reg.cookies.end()
	if !was && !used {
		h.clear(reg)
	}
	return !was
}

// clear ends the workers of a registration that is gone.
func (h *swHub) clear(reg *swReg) {
	var all []*swVersion
	h.change(reg, false, func() []*swVersion {
		for _, v := range []*swVersion{reg.installing, reg.waiting, reg.active} {
			if v != nil {
				v.state = "redundant"
				all = append(all, v)
			}
		}
		reg.installing, reg.waiting, reg.active = nil, nil, nil
		h.drop(reg)
		return all
	})
	for _, v := range all {
		if v.w != nil {
			v.w.retire()
		}
	}
	h.forgetBackground(reg)
}

// swRequest is a request as a FetchEvent gets it.
type swRequest struct {
	Method    string      `json:"method"`
	URL       string      `json:"url"`
	Headers   [][2]string `json:"headers"`
	Body      string      `json:"body"`
	Mode      string      `json:"mode"`
	Creds     string      `json:"credentials"`
	Redirect  string      `json:"redirect"`
	Dest      string      `json:"destination"`
	Client    string      `json:"clientId"`
	Resulting string      `json:"resultingClientId"`
	Referrer  string      `json:"referrer,omitempty"`
	Cache     string      `json:"cache,omitempty"`
	Reload    bool        `json:"reload,omitempty"`
	Preload   bool        `json:"preload,omitempty"`
	History   bool        `json:"history,omitempty"`
}

var errWorkerSaid = errors.New("the service worker answered with an error")

// intercept asks v for the answer to a request of client. ok is false if it is to
// go to the network. nav is what else the event tells of a navigation, or nil.
func (h *swHub) intercept(ctx context.Context, p *Page, v *swVersion, req fetch.Request, client string, nav *swRequest, pre *preload) (res *fetch.Response, ok bool, err error) {
	q := swRequest{}
	if nav != nil {
		q = *nav
	}
	q.Method, q.URL, q.Body, q.Mode, q.Creds, q.Redirect, q.Dest, q.Client = req.Method, req.URL, base64.StdEncoding.EncodeToString(req.Body), req.Mode, req.Credentials, req.Redirect, req.Dest, client
	if nav == nil && fetch.PastKept(ctx) {
		q.Cache = req.Cache
	}
	if q.Creds == "" {
		q.Creds = "include"
	}
	if q.Dest == "empty" {
		q.Dest = ""
	}
	for k, vs := range req.Header {
		if k != "Referer" && k != "Cookie" {
			q.Headers = append(q.Headers, [2]string{strings.ToLower(k), strings.Join(vs, ", ")})
		}
	}
	req = fetch.FromWorker(ctx, req)
	goesOn := func() bool { // to where the answer leads
		if nav == nil {
			return p.followed(req, res, nil) != nil
		}
		u, err := url.Parse(req.URL)
		return err == nil && leadsTo(res, u) != nil
	}
	defer func() {
		switch {
		case !ok:
		case err == nil && res != nil && goesOn():
			fetch.WorkerLeads(ctx, res)
		default:
			fetch.WorkerEnds(ctx, res, err)
		}
	}()
	streams := req.OnHead != nil && req.OnBody != nil
	size := 0
	a := h.eventInParts(ctx, p, v, "fetch", q, func(a swAnswer) error {
		if a.part == 1 {
			var err error
			var by fetch.ByWorker
			if res, by, err = h.response(a.json, req.URL); err == nil {
				fetch.WorkerAnswers(ctx, by)
			}
			if err == nil && streams && (nav != nil || !goesOn()) {
				told := *res
				req.OnHead(&told)
			}
			return err
		}
		b, err := base64.StdEncoding.DecodeString(a.body)
		if err != nil {
			return err
		}
		size += len(b)
		if streams {
			if nav == nil && goesOn() {
				return nil // nobody gets it
			}
			return req.OnBody(b)
		}
		if size > fetch.MaxBody {
			return errors.New("the answer is too long")
		}
		res.Body = append(res.Body, b...)
		return nil
	}, pre)
	if ctx.Err() != nil {
		return nil, true, ctx.Err()
	}
	if a.gone || a.json == "" {
		return nil, false, nil
	}
	if !a.ok {
		return nil, true, errWorkerSaid
	}
	if res == nil {
		body, err := base64.StdEncoding.DecodeString(a.body)
		if err != nil {
			return nil, true, err
		}
		var by fetch.ByWorker
		if res, by, err = h.response(a.json, req.URL); err != nil {
			return nil, true, err
		}
		fetch.WorkerAnswers(ctx, by)
		res.Body, size = body, len(body)
	}
	res.WireBytes = size
	if res.StatusCode >= 400 {
		err = &fetch.StatusError{URL: res.URL, Status: res.StatusCode}
	}
	return res, true, err
}

// response is the answer that a service worker describes, without its body.
func (h *swHub) response(text, address string) (*fetch.Response, fetch.ByWorker, error) {
	by := fetch.ByWorker{Source: "fallback-code"}
	var r struct {
		Status     int         `json:"status"`
		StatusText string      `json:"statusText"`
		Headers    [][2]string `json:"headers"`
		Type       string      `json:"type"`
		URL        string      `json:"url"`
		Source     string      `json:"source"`
		Cache      int         `json:"cache"`
	}
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return nil, by, err
	}
	by.Source = cmp.Or(r.Source, by.Source)
	if r.Cache != 0 {
		by.Cache = h.nameOfCache(r.Cache)
	}
	res := &fetch.Response{URL: r.URL, StatusCode: r.Status, StatusText: r.StatusText, Type: r.Type, Header: http.Header{}}
	if res.URL == "" {
		res.URL = address
	}
	for _, kv := range r.Headers {
		res.Header.Add(kv[0], kv[1])
	}
	return res, by, nil
}

// pastWorker is in the context of a request that no service worker is to see.
type pastWorker struct{}

// do makes a request of p, by way of the service worker that controls p. It may be
// called on any goroutine.
func (p *Page) do(ctx context.Context, req fetch.Request) (*fetch.Response, error) {
	if strings.HasPrefix(req.URL, "http:") && req.ID == "" { // else it was looked at when it got that
		if u, err := url.Parse(req.URL); err == nil {
			dest := req.Dest
			if req.XHR && dest == "empty" {
				dest = "xmlhttprequest"
			}
			if u, err = p.securedAs(u, dest, func(err error) string {
				if req.ID = cmp.Or(req.ID, fetch.NewID()); err != nil {
					p.fetcher.TellRefused(p.withTop(ctx), req, "mixed-content")
				}
				return req.ID
			}); err != nil {
				return nil, err
			}
			req.URL = u.String()
		}
	}
	if strings.HasPrefix(req.URL, "https:") && p.securePage() != nil { // where it leads is held to the same
		switch req.Dest {
		case "image", "audio", "video":
			ctx = fetch.WithUpgrades(ctx)
		case "", "empty", "script", "style", "font", "track", "worker":
			if !p.mixedAllowed() {
				ctx = fetch.WithoutMixed(ctx)
			}
		}
	}
	if h := p.sw.Load(); h != nil && ctx.Value(pastWorker{}) == nil && !fetch.BypassesWorkers(ctx) && (strings.HasPrefix(req.URL, "https:") || strings.HasPrefix(req.URL, "http:")) {
		h.mu.Lock()
		var v *swVersion
		id := ""
		if c := h.clients[p]; c != nil && c.kind != "service" && c.control != nil && c.control.fetches {
			v, id = c.control, c.id
		}
		h.mu.Unlock()
		if v != nil {
			for left := p.fetcher.Mode().Int("request.max_redirects"); ; left-- {
				var asks fetch.Request
				var err error
				if ctx, asks, err = p.fetcher.ToWorker(p.withTop(ctx), req); err != nil {
					return nil, err
				}
				res, ok, err := h.intercept(ctx, p, v, asks, id, nil, nil)
				if !ok {
					break
				}
				to := p.followed(req, res, err)
				if to == nil {
					return res, err
				}
				if left <= 0 {
					err = fetch.ErrRedirects
				} else if req.Allow != nil {
					err = req.Allow(to)
				}
				if err != nil {
					fetch.WorkerEnds(ctx, nil, err)
					return nil, err
				}
				req = asLed(req, res.StatusCode, to)
			}
		}
	}
	res, err := p.send(p.withTop(ctx), req)
	p.blockedIssue(err, req.URL, nil)
	p.takeHints(res)
	return res, err
}

// followed is where res, a service worker's answer to req, leads the page, or nil. That to
// another origin isn't followed yet: the page gets the answer that leads there.
func (p *Page) followed(req fetch.Request, res *fetch.Response, err error) *url.URL {
	if err != nil || res == nil || req.Redirect != "" && req.Redirect != "follow" || res.Type == "opaqueredirect" {
		return nil
	}
	u, err := url.Parse(req.URL)
	if err != nil {
		return nil
	}
	to := leadsTo(res, u)
	if to == nil || fetch.Origin(to) != fetch.Origin(u) {
		return nil
	}
	return to
}

// asLed is the request that follows when the answer to req, with that status, leads to u.
func asLed(req fetch.Request, status int, u *url.URL) fetch.Request {
	req.URL = u.String()
	if m := cmp.Or(req.Method, http.MethodGet); m != http.MethodGet && m != http.MethodHead && (status == 303 || m == http.MethodPost && status < 303) {
		req.Method, req.Body, req.Header = http.MethodGet, nil, req.Header.Clone()
		for _, k := range []string{"Content-Type", "Content-Length", "Content-Encoding", "Content-Language", "Origin"} {
			req.Header.Del(k)
		}
	}
	return req
}

// swImport is importScripts in a service worker: a script that it has got before,
// or a new one while it is being installed.
func (p *Page) swImport(ref string) (any, error) {
	v, h := p.self.sw, p.self.swHub
	h.mu.Lock()
	src, ok := v.imports[ref]
	early := v.state == "parsed" || v.state == "installing"
	h.mu.Unlock()
	if ok {
		return src, nil
	}
	if !early {
		return nil, nil
	}
	got, err := p.importScript(ref)
	if s, ok := got.(string); ok {
		h.mu.Lock()
		v.imports[ref] = s
		h.mu.Unlock()
	}
	return got, err
}

// clientView is a client as scripts see it.
func (h *swHub) clientView(p *Page, c *swClient) map[string]any {
	m := map[string]any{"id": c.id, "url": c.url, "type": c.kind, "frameType": c.frame}
	if u := p.docSeen().url; u != nil && c.kind == "window" {
		m["url"] = u.String()
	}
	if c.kind == "window" {
		m["visibilityState"], m["focused"] = "visible", c.frame == "top-level"
		if p.unseen.Load() {
			m["visibilityState"], m["focused"] = "hidden", false
		}
	}
	return m
}

func (h *swHub) clientByID(id string) (*Page, *swClient) {
	for p, c := range h.clients {
		if c.id == id {
			return p, c
		}
	}
	return nil, nil
}

// swHost is what scripts ask about service workers.
func (p *Page) swHost(a []any) (any, error) {
	str := func(i int) string {
		if i < len(a) && a[i] != nil {
			return fmt.Sprint(a[i])
		}
		return ""
	}
	num := func(i int) int {
		if i < len(a) {
			return toIntAny(a[i])
		}
		return 0
	}
	on := func(i int) bool { return i < len(a) && a[i] == true }
	h := p.swHub()
	switch str(0) {
	case "controller":
		h.mu.Lock()
		defer h.mu.Unlock()
		if c := h.clients[p]; c != nil && c.control != nil {
			return jsonOf(c.control.view()), nil
		}
	case "self": // in a service worker
		if p.self == nil || p.self.sw == nil {
			return nil, nil
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		return jsonOf(map[string]any{"worker": p.self.sw.view(), "registration": p.self.sw.reg.view()}), nil
	case "done":
		if p.self != nil {
			p.self.answer(num(1), swAnswer{ok: on(2), json: str(3), body: str(4)})
		}
	case "part":
		if p.self != nil {
			return p.self.answer(num(1), swAnswer{part: num(2), json: str(3), body: str(4)}), nil
		}
	case "preload":
		if p.self != nil {
			p.self.preloaded(p, num(1), num(2))
		}
	case "rest":
		if p.self != nil {
			p.self.rest(num(1))
		}
	case "post":
		id, m := num(1), str(2)
		h.mu.Lock()
		v := h.version(id)
		if p.self != nil && p.self.sw != nil && p.self.sw.id == id {
			v = p.self.sw
		}
		data := map[string]any{"message": m, "origin": p.origin}
		if p.self != nil && p.self.sw != nil {
			data["worker"] = p.self.sw.view()
		} else if c := h.clients[p]; c != nil {
			data["client"] = h.clientView(p, c)
		}
		h.mu.Unlock()
		if v != nil {
			// The worker is asked here, so that messages keep their order.
			h.tell(p, v, "message", jsonOf(data))
		}
	case "toClient":
		h.mu.Lock()
		to, c := h.clientByID(str(1))
		h.mu.Unlock()
		if c != nil && p.self != nil && p.self.sw != nil && c.origin == p.storageKey() {
			m, view := str(2), ""
			h.mu.Lock()
			view = jsonOf(p.self.sw.view())
			h.mu.Unlock()
			to.post(func() { _, _ = to.Runtime.Call("__swMsg", view, m) })
		}
	case "late": // a listener after the first run of the script
		e := ConsoleEntry{Source: FromJavaScript, Level: "warn", Text: "Event handler of '" + str(1) + "' event must be added on the initial evaluation of worker script."}
		e.Here, e.Led = p.Runtime.Here()
		p.showEntry(e)
	case "cache":
		return p.cacheHost(h, str(1), str, num, on), nil
	case "ask":
		return nil, p.swAsk(h, num(1), a[2:])
	}
	return nil, nil
}

// swAsk answers a question that takes time.
func (p *Page) swAsk(h *swHub, id int, a []any) error {
	str := func(i int) string {
		if i < len(a) && a[i] != nil {
			return fmt.Sprint(a[i])
		}
		return ""
	}
	on := func(i int) bool { return i < len(a) && a[i] == true }
	reply := func(v any, err error) {
		out, kind, msg := "", "", ""
		var e *swError
		switch {
		case errors.As(err, &e):
			kind, msg = e.kind, e.msg
		case err != nil:
			kind, msg = "TypeError", err.Error()
		case v != nil:
			out = jsonOf(v)
		}
		p.post(func() { _, _ = p.Runtime.Call("__swReply", id, out, kind, msg) })
	}
	if p.origin == "" || p.opaque {
		reply(nil, &swError{"SecurityError", "The document is sandboxed or has no origin, and can't use service workers."})
		return nil
	}
	reg := func(i int) *swReg {
		h.mu.Lock()
		defer h.mu.Unlock()
		if r := h.byID(toIntAny(a[i])); r != nil && r.origin == p.storageKey() {
			return r
		}
		return nil
	}
	mine := func() *swVersion {
		if p.self == nil {
			return nil
		}
		return p.self.sw
	}
	switch str(0) {
	case "register":
		rt := p.Runtime
		rt.Begin()
		once := sync.OnceFunc(func() { p.post(rt.Done) })
		address, scope, module, cache := str(1), str(2), str(3) == "module", str(4)
		if u, err := url.Parse(address); err == nil && p.allowed(p.csp, fetch.CSPUse{Directive: "worker-src", URL: u, Dynamic: true}, p.askedAt(nil)) != nil {
			reply(nil, &swError{"SecurityError", "Failed to register a ServiceWorker: the script ('" + address + "') violates the page's Content-Security-Policy."})
			once()
			return nil
		}
		host := h.host(p) // the page may be gone before it is done
		host.spawn(func(context.Context) {
			defer once()
			h.register(host, address, scope, cache, module, func(v any, err error) { reply(v, err); once() })
		})
	case "update":
		host := h.host(p) // p may end before
		r, v := reg(1), mine()
		h.mu.Lock()
		early := v != nil && (v.state == "parsed" || v.state == "installing")
		h.mu.Unlock()
		if early {
			reply(nil, &swError{"InvalidStateError", "Failed to update a ServiceWorker: the installing worker can't."})
			return nil
		}
		if r == nil {
			reply(nil, &swError{"TypeError", "Failed to update a ServiceWorker: No installed service worker"})
			return nil
		}
		host.spawn(func(context.Context) { h.update(host, r, reply) })
	case "unregister":
		r := reg(1)
		if r == nil {
			reply(false, nil)
			return nil
		}
		p.spawn(func(context.Context) { reply(h.unregister(r), nil) })
	case "get":
		h.mu.Lock()
		var view any
		if r := h.match(p.storageKey(), str(1)); r != nil && r.newest() != nil {
			view = r.view()
		}
		h.mu.Unlock()
		reply(view, nil)
	case "all":
		out := []*swRegView{}
		h.mu.Lock()
		for _, r := range h.regs {
			if r.origin == p.storageKey() && !r.gone && r.newest() != nil {
				out = append(out, r.view())
			}
		}
		h.mu.Unlock()
		reply(out, nil)
	case "cookies":
		r := reg(1)
		if r == nil {
			var err error
			if str(2) == "add" {
				err = &swError{"UnknownError", "An unknown error occurred while subscribing to cookie changes."}
			}
			reply([]cookieSub{}, err)
			return nil
		}
		if what := str(2); what != "get" {
			var subs []cookieSub
			if err := json.Unmarshal([]byte(str(3)), &subs); err != nil {
				return err
			}
			h.subscribe(p, r, subs, what == "add")
			reply(nil, nil)
			return nil
		}
		h.mu.Lock()
		subs := append([]cookieSub{}, r.cookies.subs...)
		h.mu.Unlock()
		reply(subs, nil)
	case "preload":
		r := reg(1)
		if r == nil {
			reply(nil, &swError{"InvalidStateError", "The registration is gone."})
			return nil
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if str(2) != "get" && r.active == nil {
			reply(nil, &swError{"InvalidStateError", "The registration does not have an active worker."})
			return nil
		}
		switch str(2) {
		case "on":
			r.preload = on(3)
			h.keep(r)
		case "header":
			r.preloadHeader = str(3)
			h.keep(r)
		case "get":
			value := r.preloadHeader
			if value == "" {
				value = "true"
			}
			reply(map[string]any{"enabled": r.preload, "headerValue": value}, nil)
			return nil
		}
		reply(nil, nil)
	case "skip":
		v := mine()
		if v == nil {
			return nil
		}
		h.mu.Lock()
		v.skip = true
		h.mu.Unlock()
		boss := p.boss
		p.spawn(func(context.Context) {
			h.activate(boss, v.reg)
			reply(nil, nil)
		})
	case "claim":
		v := mine()
		if v == nil {
			return nil
		}
		h.mu.Lock()
		active := v.reg.active == v
		h.mu.Unlock()
		if !active {
			reply(nil, &swError{"InvalidStateError", "Only the active worker can claim clients."})
			return nil
		}
		p.spawn(func(context.Context) {
			h.control(v, func(c *swClient) bool {
				at, _, _ := strings.Cut(c.url, "#")
				r := h.match(v.reg.origin, at)
				return c.origin == v.reg.origin && r == v.reg
			})
			reply(nil, nil)
		})
	case "clients":
		v := mine()
		kind, all, only := str(1), on(2), str(3)
		type one struct {
			seq  int
			view map[string]any
		}
		var found []one
		h.mu.Lock()
		for q, c := range h.clients {
			switch {
			case v == nil, c.origin != p.storageKey(), c.kind == "service", q.kept.Load() != nil:
			case only != "" && c.id != only, only == "" && kind != "all" && kind != c.kind, only == "" && !all && c.control != v:
			default:
				found = append(found, one{c.seq, h.clientView(q, c)})
			}
		}
		h.mu.Unlock()
		slices.SortFunc(found, func(a, b one) int {
			if af, bf := a.view["focused"] == true, b.view["focused"] == true; af != bf {
				if af {
					return -1
				}
				return 1
			}
			return a.seq - b.seq
		})
		views := []map[string]any{}
		for _, o := range found {
			views = append(views, o.view)
		}
		reply(views, nil)
	}
	return nil
}
