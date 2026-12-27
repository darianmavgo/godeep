package fetch

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// ByWorker is how a service worker came to an answer.
type ByWorker struct {
	Source string // "network", "cache-storage" or "fallback-code": a script made it
	Cache  string // the name of the cache it is from
}

type handedKey struct{}

// handed is a request that a service worker gets first. If that has no answer, the
// one to the network is the same request to the developer tools.
type handed struct {
	t     *watched
	taken atomic.Bool
}

// ToWorker says that r is about to go to a service worker. The context is for what
// follows of it, and the request what the worker gets: with what the developer tools
// add to it. The error is that they block it.
func (f *Fetcher) ToWorker(ctx context.Context, r Request) (context.Context, Request, error) {
	t := f.watch(ctx, r)
	if t == nil {
		return ctx, r, nil
	}
	t.r = r
	r.Header = WithAddedHeaders(ctx, r.Dest, r.Header)
	if t.w.past.Load() > 0 && !strings.EqualFold(r.Cache, "only-if-cached") {
		r.Cache = "reload"
	}
	if t.on() {
		s := t.step(r.Method, r.URL, f.shownHeaders(ctx, r))
		s.Redirect, t.last = t.last, nil
		t.sent, t.told, t.at = true, true, s.At
		t.w.tell(s)
	}
	t.worker.Start = time.Now()
	t.begun = t.worker.Start
	if t.refuses() {
		t.blocked()
		return ctx, r, ErrInspector
	}
	return context.WithValue(ctx, handedKey{}, &handed{t: t}), r, nil
}

func handedOf(ctx context.Context) *watched {
	if h, _ := ctx.Value(handedKey{}).(*handed); h != nil {
		return h.t
	}
	return nil
}

// shownHeaders are those of r with what the browser adds before it asks a worker.
func (f *Fetcher) shownHeaders(ctx context.Context, r Request) http.Header {
	u, err := url.Parse(r.URL)
	if err != nil {
		return r.Header.Clone()
	}
	if strings.EqualFold(r.Dest, "document") || inFrame(r.Dest) {
		return f.NavigationHeaders(ctx, r, u)
	}
	h, m := r.Header.Clone(), f.Mode()
	if h == nil {
		h = http.Header{}
	}
	f.identify(ctx, h, m)
	wants, screen := f.hintsWith(ctx, u, reqMeta{mode: r.Mode, dest: r.Dest})
	applyClientHints(ctx, h, Trustworthy(u), m, wants, screen)
	return h
}

// PastCache reports whether the developer tools have the requests of ctx go past what is kept.
func PastCache(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.past.Load() > 0
}

// WorkerAsked says that the worker runs and gets the request of ctx now.
func WorkerAsked(ctx context.Context) {
	if t := handedOf(ctx); t != nil {
		t.mu.Lock()
		t.worker.Ready = time.Now()
		t.worker.Asked = t.worker.Ready
		t.mu.Unlock()
	}
}

// FromWorker is r with what tells the developer tools of the answer as the page gets it.
func FromWorker(ctx context.Context, r Request) Request { return handedOf(ctx).follow(r) }

// WorkerAnswers says that there is an answer to the request of ctx, before the page has it.
func WorkerAnswers(ctx context.Context, by ByWorker) {
	if t := handedOf(ctx); t != nil {
		t.mu.Lock()
		t.by, t.worker.Settled = &by, time.Now()
		t.mu.Unlock()
	}
}

// WorkerLeads says that the worker's answer to the request of ctx leads elsewhere. The
// request that follows, with ToWorker or to the network, is the same one to the tools.
func WorkerLeads(ctx context.Context, res *Response) {
	t := handedOf(ctx)
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last, t.by, t.worker, t.led = t.workerAnswer(res), nil, WorkerTimes{}, true
}

// WorkerEnds says how the request of ctx ended with the worker's answer.
func WorkerEnds(ctx context.Context, res *Response, err error) { handedOf(ctx).ends(res, err) }

// WorkerTimes is when a service worker had to do with a request.
type WorkerTimes struct{ Start, Ready, Asked, Settled time.Time }

// workerAnswer is res, which t.by gave.
func (t *watched) workerAnswer(res *Response) *Answered {
	now := time.Now()
	a := &Answered{ID: t.id, URL: t.r.URL, Status: res.StatusCode, StatusText: res.StatusText, Header: res.Header.Clone(), Protocol: "http/1.1", By: t.by, Led: t.led, At: now,
		Timing: &Timing{Start: t.begun, Send: t.worker.Ready, Sent: t.worker.Ready, Head: now, HeadEnd: now, Worker: t.worker}}
	if t.by.Source == "network" {
		a.Encoded, _ = strconv.Atoi(res.Header.Get("Content-Length"))
	}
	if t.kind() == "document" { // the browser itself asks then, and tells less
		a.Timing.Worker.Start, a.Timing.Worker.Ready, a.Timing.Remote = time.Time{}, time.Time{}, ":0"
	}
	return a
}
