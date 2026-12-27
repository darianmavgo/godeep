package content

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// What the developer tools are told of service workers, and what they may do with them.

// WorkerRegistration is a service worker's registration.
type WorkerRegistration struct {
	ID      int
	Scope   string
	Deleted bool
}

// WorkerVersion is one script of a registration, as it is now.
type WorkerVersion struct {
	ID, Registration   int
	URL                string
	Running            string    // stopped, starting, running or stopping
	Status             string    // new, installing, installed, activating, activated or redundant
	Modified, Received time.Time // its script; zero if that isn't known
	Clients            []WorkerClient
	Target             string    // names the worker while there is one
}

// WorkerError is what went wrong in a service worker. Line and Column are -1 if there are none.
type WorkerError struct {
	Message               string
	Registration, Version int
	URL                   string
	Line, Column          int
}

// WorkerChange is what is new.
type WorkerChange struct {
	Registrations []WorkerRegistration
	Versions      []WorkerVersion
	Error         *WorkerError
}

// The states of a version's worker.
const (
	swStopped  = ""
	swStarting = "starting"
	swRunning  = "running"
	swStopping = "stopping"
)

// swNumbers are the numbers that the next registration and version get. As in Chromium
// they are small, start at 0 and are never used again.
type swNumbers struct {
	Registration int `json:"registration"`
	Version      int `json:"version"`
}

func swNumbersIn(st *settings.Store) settings.Table[swNumbers] {
	return settings.ForPackage[swNumbers](st, "godeep/pkg/web/content")
}

const swNumbersKey = "service workers"

// numbered gives r and v numbers if they have none. It is called with mu held.
func (h *swHub) numbered(r *swReg, v *swVersion) {
	if r != nil && r.num == 0 {
		h.numbers.Registration++
		r.num = h.numbers.Registration
	}
	if v != nil && v.num == 0 {
		h.numbers.Version++
		v.num = h.numbers.Version
	}
}

// keepNumbers writes which numbers have been given.
func (h *swHub) keepNumbers() {
	h.saving.Lock()
	defer h.saving.Unlock()
	h.mu.Lock()
	st, ctx, n := h.store, h.ctx, h.numbers
	h.mu.Unlock()
	if st != nil {
		_ = swNumbersIn(st).Put(ctx, swNumbersKey, n)
	}
}

func (r *swReg) shown() WorkerRegistration { return WorkerRegistration{r.num - 1, r.scope, r.gone} }

// shown is called with h.mu held.
func (h *swHub) shown(v *swVersion) WorkerVersion {
	out := WorkerVersion{ID: v.num - 1, Registration: v.reg.num - 1, URL: v.url, Running: v.runs, Status: v.state, Received: v.got, Target: v.target}
	if out.Running == swStopped {
		out.Running = "stopped"
	}
	if out.Status == "parsed" {
		out.Status = "new"
	}
	if t, err := http.ParseTime(v.header.Get("Last-Modified")); err == nil && !v.got.IsZero() {
		out.Modified = t
	}
	for p, c := range h.clients {
		if c.control != v || c.kind != "window" || p.kept.Load() != nil {
			continue
		}
		out.Clients = append(out.Clients, WorkerClient{c.id, p.tabPage(), c.there})
	}
	return out
}

// WorkerClient is what a service worker controls: a page, or one in a frame.
type WorkerClient struct {
	ID    string
	Tab   *Page // the page of its tab
	There bool  // the page was there when the worker got it; else it does from its load on
}

// controls tells the developer tools that a service worker controls p now, which comes back,
// or no longer.
func (p *Page) controls() {
	h := p.sw.Load()
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.clients[p]; c != nil {
		c.there = true
		h.informOf(c.control)
	}
}

// ClientTab is the tab with an ID, if a service worker of the profile controls something in
// it, or nil.
func (p *Page) ClientTab(id string) *Window {
	h := p.sw.Load()
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for q := range h.clients {
		if q = q.tabPage(); q.win != nil && q.win.ID() == id {
			return q.win.top()
		}
	}
	return nil
}

// TabID names the tab that p is in, "" if it is in none.
func (p *Page) TabID() string {
	if p = p.tabPage(); p.win == nil {
		return ""
	}
	return p.win.ID()
}

// tabPage is the page around p, if p is in a frame, and else p.
func (p *Page) tabPage() *Page {
	for p.frameIn != nil {
		p = p.frameIn
	}
	return p
}

// inform tells those who watch. It is called with mu held, so that they hear of all in order.
func (h *swHub) inform(c WorkerChange) {
	for _, t := range h.watch {
		(*t)(c)
	}
}

func (h *swHub) informOf(l ...*swVersion) {
	if len(h.watch) == 0 {
		return
	}
	for _, v := range l {
		if v != nil {
			h.inform(WorkerChange{Versions: []WorkerVersion{h.shown(v)}})
		}
	}
}

func (h *swHub) informOfReg(r *swReg) {
	if len(h.watch) > 0 {
		h.inform(WorkerChange{Registrations: []WorkerRegistration{r.shown()}})
	}
}

// informOfError is called without mu.
func (h *swHub) informOfError(v *swVersion, text, at string, line, col int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.watch) > 0 {
		h.inform(WorkerChange{Error: &WorkerError{text, v.reg.num - 1, v.num - 1, at, line, col}})
	}
}

// goes notes how the worker w of v does. It is called with mu held.
func (h *swHub) goes(v *swVersion, w *worker, runs string) {
	if v.w != w || v.runs == runs || runs == swStopping && v.runs == swStopped {
		return
	}
	if v.runs = runs; runs == swStopped {
		v.target = ""
	}
	h.informOf(v)
}

// starts notes that v has a new worker. It is called with mu held.
func (h *swHub) starts(v *swVersion, w *worker) {
	h.goes(v, v.w, swStopping) // that before was at rest
	h.goes(v, v.w, swStopped)
	v.w = w
	h.goes(v, w, swStarting)
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	v.target = fmt.Sprintf("%X", b)
	h.informOf(v)
}

// stops is for a worker that has ended.
func (h *swHub) stops(w *worker) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.goes(w.sw, w, swStopping)
	h.goes(w.sw, w, swStopped)
}

// WatchWorkers has tell called for each change of a service worker in p's profile until
// stop is called, and first with all that there are. tell may be called on any goroutine,
// must return at once and may not ask p anything.
func (p *Page) WatchWorkers(tell func(WorkerChange)) (stop func()) {
	h, t := p.swHub(), &tell
	h.mu.Lock()
	defer h.mu.Unlock()
	h.watch = append(slices.Clone(h.watch), t)
	tell(h.all())
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.watch = slices.DeleteFunc(slices.Clone(h.watch), func(o *func(WorkerChange)) bool { return o == t })
	}
}

func (h *swHub) all() (c WorkerChange) {
	for _, r := range h.regs {
		if r.newest() == nil {
			continue // it comes, or has gone
		}
		c.Registrations = append(c.Registrations, r.shown())
		for _, v := range []*swVersion{r.active, r.waiting, r.installing} {
			if v != nil {
				c.Versions = append(c.Versions, h.shown(v))
			}
		}
	}
	return c
}

// ServiceWorkers are all of p's profile that have been needed so far.
func (p *Page) ServiceWorkers() WorkerChange {
	h := p.swHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.all()
}

// scoped is the registration for a scope in pages of its own site, or nil.
func (p *Page) scoped(scope string) *swReg {
	u, err := url.Parse(scope)
	if err != nil || u.Host == "" {
		return nil
	}
	u.Fragment = ""
	key, h := fetch.Origin(u), p.swHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open(p.ctxOrBG(), p.store, key)
	return h.find(key, u.String())
}

// withScope runs fn, with who the workers run with, for the registration of scope if
// there is one.
func (p *Page) withScope(scope string, fn func(h *swHub, host *Page, reg *swReg)) {
	if reg := p.scoped(scope); reg != nil {
		h := p.swHub()
		host := h.host(p)
		host.spawn(func(context.Context) { fn(h, host, reg) })
	}
}

// UnregisterWorker, StartWorker, UpdateWorker and SkipWaiting are for the registration of a
// scope. They do nothing if there is none.
func (p *Page) UnregisterWorker(scope string) {
	p.withScope(scope, func(h *swHub, _ *Page, reg *swReg) { h.unregister(reg) })
}

func (p *Page) StartWorker(scope string) {
	p.withScope(scope, func(h *swHub, host *Page, reg *swReg) {
		h.mu.Lock()
		v := reg.active
		h.mu.Unlock()
		if v != nil {
			h.running(host, v)
		}
	})
}

func (p *Page) UpdateWorker(scope string) {
	p.withScope(scope, func(h *swHub, host *Page, reg *swReg) {
		h.renew(host, reg, true, false, func(any, error) {})
	})
}

func (p *Page) SkipWaiting(scope string) {
	p.withScope(scope, func(h *swHub, host *Page, reg *swReg) { h.skipWaiting(host, reg) })
}

func (h *swHub) skipWaiting(host *Page, reg *swReg) {
	h.mu.Lock()
	if reg.waiting != nil {
		reg.waiting.skip = true
	}
	h.mu.Unlock()
	h.activate(host, reg)
}

// StopWorker ends the worker of the version id, until it is needed again, and StopWorkers
// ends all.
func (p *Page) StopWorker(id int) { p.stopWorkers(func(v *swVersion) bool { return v.num-1 == id }) }
func (p *Page) StopWorkers()      { p.stopWorkers(func(*swVersion) bool { return true }) }

func (p *Page) stopWorkers(which func(*swVersion) bool) {
	h := p.swHub()
	var end []*worker
	h.mu.Lock()
	for _, r := range h.regs {
		for _, v := range []*swVersion{r.active, r.waiting, r.installing} {
			if v != nil && v.w != nil && which(v) {
				end = append(end, v.w)
			}
		}
	}
	h.mu.Unlock()
	for _, w := range end {
		w.end()
	}
}

// RenewWorkers has pages wait, while on, for a new version of their service worker, which is
// installed and active before they are asked for. It is so for all pages of p's profile.
func (p *Page) RenewWorkers(on bool) { p.swHub().renews.Store(on) }

// renewed is that for a document at u.
func (h *swHub) renewed(ctx context.Context, p *Page, u *url.URL) {
	key := p.storageKeyFor(u, fetch.Origin(u))
	h.mu.Lock()
	h.open(p.ctxOrBG(), p.store, key)
	reg := h.match(key, u.String())
	h.mu.Unlock()
	if reg == nil {
		return
	}
	host, done := h.host(p), make(chan struct{})
	host.spawn(func(context.Context) {
		defer close(done)
		h.renew(host, reg, true, true, func(any, error) {})
		h.skipWaiting(host, reg)
	})
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// PushToWorker gives the active worker of the registration id a push message; without data
// the event has none.
func (p *Page) PushToWorker(origin string, id int, data string) {
	var m struct {
		Data *string `json:"data"`
	}
	if data != "" {
		m.Data = &data
	}
	of := BackgroundEvent{Service: "pushMessaging", Name: "Push event dispatched"}
	if data != "" {
		of.Metadata = [][2]string{{"Payload", data}}
	}
	p.toWorker(origin, id, "push", m, of)
}

// SyncWorker and PeriodicSyncWorker have it do what it wanted to do once there is a network.
func (p *Page) SyncWorker(origin string, id int, tag string, last bool) {
	lastly := "No"
	if last {
		lastly = "Yes"
	}
	p.toWorker(origin, id, "sync", map[string]any{"tag": tag, "lastChance": last}, BackgroundEvent{Service: "backgroundSync", Name: "Dispatched sync event", Instance: tag, Metadata: [][2]string{{"Last Chance", lastly}}})
}

func (p *Page) PeriodicSyncWorker(origin string, id int, tag string) {
	p.toWorker(origin, id, "periodicsync", map[string]any{"tag": tag}, BackgroundEvent{Service: "periodicBackgroundSync", Name: "Dispatched periodicsync event", Instance: tag})
}

// toWorker sends an event to a worker and has it recorded as of.
func (p *Page) toWorker(origin string, id int, kind string, data any, of BackgroundEvent) {
	u, err := url.Parse(origin)
	if err != nil {
		return
	}
	h, key := p.swHub(), fetch.Origin(u)
	h.mu.Lock()
	h.open(p.ctxOrBG(), p.store, key)
	var v *swVersion
	for _, r := range h.regs {
		if r.origin == key && r.num-1 == id && !r.gone {
			v = r.active
		}
	}
	h.mu.Unlock()
	if v != nil {
		host := h.host(p)
		of.Key, of.Registration = SerializedKey(key), id
		host.spawn(func(ctx context.Context) {
			if h.running(host, v) == nil {
				return
			}
			p.logBackground(of)
			a := h.event(ctx, host, v, kind, data)
			if kind != "push" || a.gone {
				return
			}
			of.Name, of.Metadata = "Push event completed", [][2]string{{"Status", "Success"}}
			if !a.ok {
				of.Metadata[0][1] = "waitUntil Rejected"
			}
			p.logBackground(of)
		})
	}
}
