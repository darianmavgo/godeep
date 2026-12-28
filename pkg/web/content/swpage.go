package content

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/fetch"
)

// A document comes from the service worker for its address, if there is one and
// it wants to answer. Each address of a redirect has its own.
// As service_worker_main_resource_loader.cc of Chromium.

// arrived is how a document has come.
type arrived struct {
	client    string // what service workers call it
	worker    bool   // one has been asked for it
	redirects int
	crossed   bool // one of those led to another origin
	status    int
	begun     time.Time // when it was asked for
	in        *Incoming // the answer
	steps     *steps    // of the request
}

func newArrived(in *Incoming, begun time.Time) *arrived {
	return &arrived{client: newClientID(), begun: begun, in: in, steps: &steps{}}
}

func (a *arrived) name() string {
	if a == nil {
		return ""
	}
	return a.client
}

// FetchPage gives a function that gets the answer to a request for the document
// that o is for, as Incoming.Fetch does, but also by way of service workers.
// The page is made with o. in is the answer.
func (o *Options) FetchPage(in *Incoming) func(context.Context, fetch.Request) {
	came := newArrived(in, in.made)
	o.came = came
	by := *o
	f := by.Fetcher
	if by.NoWorkerPages || by.Broadcast == nil || !by.Broadcast.outlives() || by.Opaque {
		return func(ctx context.Context, r fetch.Request) {
			if f != nil && f.Mode().Bool("preference.https_only_mode_enabled") {
				ctx = fetch.WithUpgrades(ctx)
			}
			in.Fetch(came.steps.watch(ctx), f, asAgain(r, by.Visit))
		}
	}
	h, nav, client, ports := by.Broadcast.serviceWorkers(), &swRequest{Reload: by.Visit == "reload"}, "", (*portHub)(nil)
	if by.Visit == "back_forward" {
		nav.Cache, nav.History = "force-cache", true
	}
	if by.Window != nil {
		ports = by.Window.ws.portHub()
		client = h.clientIn(by.Window)
	}
	return func(ctx context.Context, r fetch.Request) {
		if f != nil && f.Mode().Bool("preference.https_only_mode_enabled") {
			ctx = fetch.WithUpgrades(ctx)
		}
		in.fetch(came.steps.watch(ctx), asAgain(r, by.Visit), func(ctx context.Context, r fetch.Request) (*fetch.Response, error) {
			return h.document(ctx, r, client, nav, by.came, f.Do, func(u *url.URL) *Page {
				// Who the worker for u starts with: there is no page yet.
				q := &Page{
					opened: time.Now(), URL: u.String(), fetcher: f, store: by.Store, broadcast: by.Broadcast, origin: fetch.Origin(u), secure: fetch.SecureContext(u.String()), space: fetch.HostSpace(u.Hostname()),
					viewportW: by.ViewportWidth, viewportH: by.ViewportHeight, ratio: by.PixelRatio, wallClock: true, darkMode: by.DarkMode, darkModeSet: by.DarkMode,
					spawn: spawner(by.Spawn), ctx: ctx, top: u, ports: ports, videoDecoder: by.VideoDecoder, noVP9: by.NoVP9, mediaLog: by.MediaLog,
				}
				q.docInfo.Store(&docInfo{url: u, base: u})
				return q
			})
		})
	}
}

// asAgain has a reload and a sent form not take what is kept (CalculateCacheLoadFlags).
func asAgain(r fetch.Request, visit string) fetch.Request {
	if r.Cache == "" && (visit == "reload" || r.Method == http.MethodPost) {
		r.Cache = "no-cache"
	}
	r.Visit = visit
	return r
}

// outlives reports whether the workers of b have a home of their own.
func (b *BroadcastBus) outlives() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.home != nil
}

// clientIn is what service workers call the page that w shows, or "".
func (h *swHub) clientIn(w *Window) string {
	w.ws.mu.Lock()
	p := w.page
	w.ws.mu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.clients[p]; c != nil {
		return c.id
	}
	return ""
}

// open makes the request for the document of a frame of p, by way of the service
// worker for its address.
func (p *Page) open(ctx context.Context, req fetch.Request, came *arrived) (*fetch.Response, error) {
	send := func(ctx context.Context, r fetch.Request) (*fetch.Response, error) {
		return p.fetcher.Do(p.withTop(ctx), r)
	}
	h := p.sw.Load()
	if h == nil {
		return send(ctx, req)
	}
	return h.document(ctx, req, "", &swRequest{}, came, send, func(*url.URL) *Page { return p })
}

// workerOf gives the registration for documents at u and its active worker, or
// nil if that doesn't listen for fetches.
func (h *swHub) workerOf(p *Page, u *url.URL) (*swReg, *swVersion) {
	if u.Scheme != "http" && u.Scheme != "https" || fetch.BypassesWorkers(p.ctxOrBG()) {
		return nil, nil
	}
	key := p.storageKeyFor(u, fetch.Origin(u))
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open(p.ctxOrBG(), p.store, key)
	if reg := h.match(key, u.String()); reg != nil && reg.active != nil && reg.active.fetches {
		return reg, reg.active
	}
	return nil, nil
}

// document gets a document for client, the page before it. send is the way to the
// network, and at who a worker for an address starts with.
func (h *swHub) document(ctx context.Context, req fetch.Request, client string, nav *swRequest, came *arrived, send func(context.Context, fetch.Request) (*fetch.Response, error), at func(*url.URL) *Page) (*fetch.Response, error) {
	u, err := url.Parse(req.URL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return send(ctx, req)
	}
	u = at(u).fetcher.Secured(u)
	renewed := false
	for came.redirects <= at(u).fetcher.Mode().Int("request.max_redirects") {
		p := at(u)
		req.URL = u.String()
		var to *url.URL
		method := req.Method
		if h.renews.Load() && !renewed {
			renewed = true
			h.renewed(ctx, p, u)
		}
		if reg, v := h.workerOf(p, u); v != nil {
			came.worker = true
			asks := req
			asks.Dest = cmp.Or(req.Dest, "document")
			if ctx, asks, err = p.fetcher.ToWorker(p.withTop(ctx), asks); err != nil {
				return nil, err
			}
			res, ok, err := h.answered(ctx, p, reg, v, asks, client, nav, came)
			if ok && (err != nil || res == nil) {
				var status *fetch.StatusError
				if res != nil && errors.As(err, &status) {
					status.URL, res.URL = req.URL, req.URL
				}
				return res, err
			}
			if ok {
				if to = leadsTo(res, u); to == nil {
					res.URL = req.URL // whatever the worker took it from
					came.status = res.StatusCode
					return res, nil
				}
				if c := res.StatusCode; method != http.MethodGet && method != http.MethodHead && (c == 303 || method == http.MethodPost && c < 303) {
					method = http.MethodGet
				}
				came.redirects++
			}
		}
		if to == nil {
			r := req
			r.Turn = func(next *url.URL, m string) bool {
				came.redirects++
				came.crossed = came.crossed || fetch.Origin(next) != fetch.Origin(u)
				if _, v := h.workerOf(p, next); v == nil {
					return false
				}
				to, method = next, m
				return true
			}
			if req.OnHead != nil && req.OnBody != nil {
				r.OnHead = func(res *fetch.Response) {
					if to == nil {
						came.status = res.StatusCode
						req.OnHead(res)
					}
				}
				r.OnBody = func(b []byte) error {
					if to == nil {
						return req.OnBody(b)
					}
					return nil
				}
			}
			res, err := send(ctx, r)
			if to == nil || err != nil {
				return res, err
			}
		}
		if fetch.Origin(to) != fetch.Origin(u) {
			came.crossed = true
			came.client = newClientID() // the other site doesn't learn this one
		}
		if method != req.Method {
			req.Method, req.Body = method, nil
			req.Header = req.Header.Clone()
			for _, k := range []string{"Content-Type", "Content-Length", "Content-Encoding", "Content-Language", "Origin"} {
				req.Header.Del(k)
			}
		}
		u = to
	}
	return nil, fmt.Errorf("%s redirected too often", u.Redacted())
}

// leadsTo is where the answer to a request for u sends the browser, or nil.
func leadsTo(res *fetch.Response, u *url.URL) *url.URL {
	switch res.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return nil
	}
	l := res.Header.Get("Location")
	if l == "" {
		return nil
	}
	to, err := u.Parse(l)
	if err != nil {
		return nil
	}
	if to.Fragment == "" {
		to.Fragment, to.RawFragment = u.Fragment, u.RawFragment
	}
	return to
}

// answered asks v for the document of req.
func (h *swHub) answered(ctx context.Context, p *Page, reg *swReg, v *swVersion, req fetch.Request, client string, nav *swRequest, came *arrived) (*fetch.Response, bool, error) {
	u, _ := url.Parse(req.URL)
	plain, _, _ := strings.Cut(req.URL, "#")
	h.mu.Lock()
	on, header := reg.preload, cmp.Or(reg.preloadHeader, "true")
	h.mu.Unlock()
	var pre *preload
	if on && cmp.Or(req.Method, http.MethodGet) == http.MethodGet {
		pre = p.preload(ctx, h, req, header)
	}
	q := *nav
	q.Cache = cmp.Or(req.Cache, q.Cache)
	q.Resulting, q.Preload = came.client, pre != nil
	q.Referrer = fetch.ReferrerHeader(cmp.Or(req.Referrer, req.Header.Get("Referer")), u)
	asks := req
	asks.Method, asks.URL, asks.Mode, asks.Redirect = cmp.Or(req.Method, http.MethodGet), plain, "navigate", "manual"
	asks.Dest = cmp.Or(req.Dest, "document")
	asks.Header = p.fetcher.NavigationHeaders(p.withTop(ctx), asks, u)
	return h.intercept(ctx, p, v, asks, client, &q, pre)
}

// preload is the answer to a request for a document that is made while its
// service worker starts.
type preload struct {
	stop  context.CancelFunc
	ready chan struct{} // closed with to
	to    *answer
	once  sync.Once

	watch fetch.Watch // of the request, if the document's own is listened to
	mu    sync.Mutex
	steps []any
	tell  func(step any) // tells the tools with the worker, once that runs
}

// heard passes a step of the request on to the tools that are with the worker.
func (l *preload) heard(step any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tell == nil {
		l.steps = append(l.steps, step)
		return
	}
	l.tell(step)
}

// isOf says which event of w the preload is for.
func (l *preload) isOf(w *worker, id int) {
	w.mu.Lock()
	t := w.target
	w.mu.Unlock()
	if t == nil {
		return
	}
	ctx, name := fetch.WithWatch(context.Background(), &t.watch), fmt.Sprintf("preload-%d", id)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tell = func(step any) {
		if _, ok := step.(*fetch.Came); ok {
			return // Chromium doesn't tell of these
		}
		if s, ok := step.(*fetch.Sent); ok {
			c := *s
			c.Kind, c.By, c.Document, c.Frame, c.Page = "navigationpreload", &fetch.Initiator{Type: "preload"}, "", "", c.URL
			step = &c
		}
		fetch.Tell(ctx, named(step, name))
	}
	for _, s := range l.steps {
		l.tell(s)
	}
	l.steps = nil
}

func (l *preload) cancel() {
	if l != nil {
		l.stop()
	}
}

// preload makes the request req, with header. It goes on until it is cancelled.
func (p *Page) preload(ctx context.Context, h *swHub, req fetch.Request, header string) *preload {
	l := &preload{ready: make(chan struct{})}
	var watch *fetch.Watch // the page's request is the one that the worker gets
	if fetch.Heard(ctx) {
		watch = &l.watch
		watch.Listen(l.heard)
	}
	ctx, l.stop = context.WithCancel(fetch.WithWatch(context.WithoutCancel(p.withTop(ctx)), watch))
	waits := func() *answer {
		select {
		case <-l.ready:
			return l.to
		case <-ctx.Done():
			return nil
		}
	}
	var to *url.URL
	req.Header = req.Header.Clone()
	if req.Header == nil {
		req.Header = http.Header{}
	}
	req.Header.Set("Service-Worker-Navigation-Preload", header)
	req.Turn = func(next *url.URL, _ string) bool { to = next; return true }
	begun := false
	head := func(res *fetch.Response) {
		seen := *res
		if seen.Type = "basic"; to != nil {
			seen.Type, seen.Leads = "opaqueredirect", to.String()
		}
		begun = true
		if a := waits(); a != nil {
			a.head(&seen)
		}
	}
	body := func(b []byte) error {
		if a := waits(); a != nil {
			return a.body(ctx, b)
		}
		return ctx.Err()
	}
	req.OnHead, req.OnBody = head, body
	spawn := p.spawn
	if h.home != nil {
		spawn = h.home.spawn
	}
	spawn(func(context.Context) {
		res, err := p.fetcher.Do(ctx, req)
		var status *fetch.StatusError
		failed := err != nil && (res == nil || !errors.As(err, &status))
		if !begun && !failed {
			head(res)
			failed = body(res.Body) != nil
		}
		if a := waits(); a != nil {
			a.end(failed)
		}
	})
	return l
}

// preloads keeps l for the event id.
func (w *worker) preloads(id int, l *preload) {
	if l == nil || id == 0 {
		return
	}
	l.isOf(w, id)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended {
		return
	}
	if w.pre == nil {
		w.pre = map[int]*preload{}
	}
	w.pre[id] = l
}

// preloaded gives the answer that was preloaded for the event id to the script of
// w, whose page is p, as the answer to its request number to.
func (w *worker) preloaded(p *Page, id, to int) {
	w.mu.Lock()
	l := w.pre[id]
	w.mu.Unlock()
	if l == nil {
		_, _ = p.Runtime.Call("__fetchDone", to, false, 0, "", "", "Failed to fetch")
		return
	}
	l.once.Do(func() {
		l.to = &answer{rt: p.Runtime, page: p, id: to, creds: true, room: make(chan struct{}, 1), done: func() { delete(p.answers, to) }}
		if p.answers == nil {
			p.answers = map[int]*answer{}
		}
		p.answers[to] = l.to
		close(l.ready)
	})
}
