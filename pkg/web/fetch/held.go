package fetch

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
)

// Requests can be held on their way, for the developer tools to change, answer or
// fail them (the protocol's Fetch domain), as in
// content/browser/devtools/devtools_url_loader_interceptor.cc: once before a request
// goes to the cache and the network, once when there is an answer or an error, and so
// for each redirect. While nobody holds a tab's requests nothing of this runs, and
// one that goes on unchanged is sent just as if it hadn't been held.

// Hold gives the requests of w that begin from now on to h; nil: to nobody.
func (w *Watch) Hold(h Holder) {
	if h == nil {
		w.holder.Store(nil)
		return
	}
	w.holder.Store(&h)
}

// wide is one that holds the requests of a whole Fetcher.
type wide struct {
	Holder
	n *atomic.Int64
}

// Hold gives all requests that begin from now on to h too, until stop is called: those
// that a Watch gives to somebody when that one has let them go, and their answers before.
// n counts them, for more than one Fetcher if they have the same.
func (f *Fetcher) Hold(h Holder, n *atomic.Int64) (stop func()) {
	one := &wide{h, n}
	set := func(change func([]*wide) []*wide) {
		for {
			old := f.wides.Load()
			var l []*wide
			if old != nil {
				l = slices.Clone(*old)
			}
			if l = change(l); f.wides.CompareAndSwap(old, &l) {
				return
			}
		}
	}
	set(func(l []*wide) []*wide { return append(l, one) })
	return func() {
		set(func(l []*wide) []*wide { return slices.DeleteFunc(l, func(o *wide) bool { return o == one }) })
	}
}

// Holder decides about requests. Its methods are called on the goroutines of the
// requests, many at a time.
type Holder interface {
	// Wants reports whether h is to be held; h.Answered says at which of the two times.
	// Only its address and what it is for are set.
	Wants(h *Held) bool
	// Hold returns when it is known how h goes on. It must return if ctx ends.
	Hold(ctx context.Context, h *Held) Change
	// SignIn is asked for a user and password before the person is, if a server wants
	// them. ask: ask the person, as if there were no holder.
	SignIn(ctx context.Context, h *Held, s SignIn) (user, password string, ok, ask bool)
}

// Field is a header.
type Field struct{ Name, Value string }

// Held is a request that waits.
type Held struct {
	ID, Before string // Before: of the request that led here, or ""
	Name       string // of the request in what a Watch is told; "" if nobody listens
	URL        *url.URL
	Dest, Mode string // as in Request
	Document   bool   // of a tab or a frame
	Frame      bool   // of a frame
	In         string // the frame that asks, or that it is the document of; see WithFrame
	Of         string // Watch.Of
	Ping       bool   // of sendBeacon, or a report
	Urgency    int    // of its Priority: 0 is the first
	Method     string
	Header     http.Header // as the page gives it to the network
	Body       []byte

	Answered   bool
	Err        error // instead of an answer
	Status     int
	StatusText string
	Answer     http.Header
	// Read gives the whole body of the answer, which the page still gets. Call it
	// once at most, and wait for it unless Drop is called.
	Read func() ([]byte, error)
	Drop func() // ends Read
	// Take gives the body away: the page gets none of it unless the answer is changed.
	Take func() io.Reader
}

// Change is how a request goes on. The zero one: as it is.
type Change struct {
	Err    error // it fails with this
	Answer *Answer

	// Of a request that isn't answered yet; the page isn't told of them.
	URL     *url.URL
	Method  string
	Body    []byte // nil: its own
	Header  []Field
	Headers bool // Header is all of them

	// WantAnswer, if set, says whether the answer is held too, whatever Wants says.
	WantAnswer *bool
}

// Answer is one that no server gave.
type Answer struct {
	Status int
	Text   string
	Header []Field
	Body   []byte
	Own    bool // the body of the server's answer stays
}

// chain is a request with all it is redirected to. A nil one isn't held.
type chain struct {
	count   *atomic.Int64
	name    string // for the developer tools, if they watch
	h       Holder
	next    *chain // who holds it after h, and its answer before
	n       int64
	hop     int
	led     bool        // by a server
	asks    http.Header // what the cache asks with
	cache   string      // Request.Cache, where that adds headers
	noName  bool        // the page gave the request without a User-Agent
	old     *cacheEntry // the answer kept
	enough  bool        // old is good without asking
	want    *bool
	used    bool // old is the answer
	altered bool // the answer isn't a server's
	now     Held // of this hop
}

// holders are those of the requests of ctx, the one closest to the page first.
func (f *Fetcher) holders(ctx context.Context) []*wide {
	var l []*wide
	if w, _ := ctx.Value(watchKey{}).(*Watch); w != nil {
		if h := w.holder.Load(); h != nil {
			l = append(l, &wide{*h, &w.holds})
		}
	}
	if all := f.wides.Load(); all != nil {
		l = append(l, *all...)
	}
	return l
}

// newChain is for r, or nil if nobody holds the requests of ctx.
func (f *Fetcher) newChain(ctx context.Context, r Request) *chain {
	if r.Own {
		return nil
	}
	var c *chain
	for _, h := range slices.Backward(f.holders(ctx)) {
		o := chainOf(ctx, r)
		o.count, o.h, o.next = h.n, h.Holder, c
		c = o
	}
	return c
}

func chainOf(ctx context.Context, r Request) *chain {
	c := &chain{asks: r.asks, old: r.old, enough: r.enough}
	if t := watchedOf(ctx); t.on() {
		c.name = t.id
	}
	if strings.EqualFold(r.Dest, "eventsource") {
		c.cache = "no-store" // it says so itself
	} else if r.Header.Get("Cache-Control")+r.Header.Get("Pragma") == "" {
		c.cache = strings.ToLower(r.Cache)
	}
	return c
}

// useKept is the answer of old, which nobody needs to be asked for. If the requests
// are held, that is held too, but for what the page has in its own memory.
func (f *Fetcher) useKept(ctx context.Context, old *cacheEntry, r Request, method string, u *url.URL) (*Response, error) {
	page := pageOf(ctx)
	own := page != nil && page == old.page && r.Dest != "" && !strings.EqualFold(r.Dest, "empty")
	if own || f.holders(ctx) == nil {
		return old.answer()
	}
	r.old, r.enough = old, true
	res, err := f.doHTTP(ctx, r, method, u)
	if res != nil && res.kept {
		res.FromCache, res.local, res.Protocol = true, old.res.local, old.res.Protocol
	}
	return res, err
}

func (c *chain) id(hop int) string { return fmt.Sprintf("interception-job-%d.%d", c.n, hop) }

// begin starts the next hop, r.
func (c *chain) begin(r *http.Request, meta reqMeta, urgency int) {
	if c.next != nil {
		c.next.begin(r, meta, urgency)
	}
	if c.n == 0 {
		c.n = c.count.Add(1)
	} else {
		c.hop++
	}
	c.want, c.noName = nil, isWorker(meta.dest)
	c.now = Held{
		ID: c.id(c.hop), Name: c.name, URL: r.URL, Method: r.Method, Dest: meta.dest, Mode: meta.mode, Urgency: urgency,
		Frame:    inFrame(meta.dest),
		In:       frameOf(r.Context()).id,
		Ping:     meta.priority == "beacon",
		Document: meta.isTopLevelNav || inFrame(meta.dest) && meta.mode == "navigate",
	}
	if w, _ := r.Context().Value(watchKey{}).(*Watch); w != nil {
		c.now.Of = w.Of
	}
	if c.hop > 0 {
		c.now.Before = c.id(c.hop - 1)
	}
	c.tell(r)
}

// tell puts what r is into c.now.
func (c *chain) tell(r *http.Request) {
	h := r.Header.Clone()
	for k := range h {
		low := strings.ToLower(k)
		switch {
		case low == "accept-encoding", low == "accept-language", low == "priority",
			strings.HasPrefix(low, "sec-fetch-") && r.Method != http.MethodOptions,
			strings.HasPrefix(low, "sec-ch-ua") && c.led,
			low == "user-agent" && c.noName,
			(low == "cache-control" || low == "pragma") && c.cache != "" && c.cache != "default",
			c.asks[k] != nil: // the network's own
			delete(h, k)
		}
	}
	c.now.URL, c.now.Method, c.now.Header, c.now.Body = r.URL, r.Method, h, nil
	if r.GetBody != nil {
		if b, err := r.GetBody(); err == nil {
			c.now.Body, _ = io.ReadAll(b)
			_ = b.Close()
		}
	}
}

// ask holds r before it is sent, and gives what is sent instead: r if nothing is
// changed. With an answer nothing is sent.
func (c *chain) ask(r *http.Request, cookie func(*url.URL) string, from *url.URL, most int64) (*http.Request, *http.Response, error) {
	sent, resp, err := c.askOne(r, cookie, from)
	if c.next == nil || resp != nil || err != nil {
		return sent, resp, err
	}
	if sent != r {
		c.next.tell(sent)
	}
	last, resp, err := c.next.ask(sent, cookie, from, most)
	if last != sent {
		c.enough = false
	}
	if resp != nil || err != nil {
		c.altered = true
		resp, err = c.answeredOne(r, sent, resp, headerOf(resp), err, most)
	}
	return last, resp, err
}

func (c *chain) askOne(r *http.Request, cookie func(*url.URL) string, from *url.URL) (*http.Request, *http.Response, error) {
	if !c.h.Wants(&c.now) {
		return r, nil, nil
	}
	h := c.now
	ch := c.h.Hold(r.Context(), &h)
	c.want = ch.WantAnswer
	if err := r.Context().Err(); err != nil {
		return r, nil, err
	}
	if ch.Err != nil {
		return r, nil, ch.Err
	}
	if ch.Answer != nil {
		c.altered = true
		out := ch.Answer.response(r)
		watchedOf(r.Context()).changed(r, out, false)
		return r, out, nil
	}
	if ch.URL == nil && ch.Method == "" && ch.Body == nil && !ch.Headers {
		return r, nil, nil
	}
	c.enough = false // that is for another request
	was, own := r, r.Header.Get("Cookie")
	r = r.Clone(r.Context())
	if ch.Headers {
		for k := range c.now.Header {
			switch k {
			case "User-Agent", "Cookie", "Referer": // the network has its own, or keeps it
			default:
				r.Header.Del(k)
			}
		}
	}
	if ch.URL != nil && ch.URL.String() != r.URL.String() {
		if ch.URL.Scheme != "http" && ch.URL.Scheme != "https" {
			return was, nil, errors.New("net::ERR_UNKNOWN_URL_SCHEME")
		}
		if Origin(ch.URL) != Origin(r.URL) {
			if ref := r.Header.Get("Referer"); ref != "" && ReferrerHeader(ref, ch.URL) != ref {
				r.Header.Del("Referer")
			}
		}
		r.URL, r.Host = ch.URL, ""
		if r.Header.Get("Sec-Fetch-Site") != "" && from != nil {
			r.Header.Set("Sec-Fetch-Site", fetchSiteValue(from, ch.URL))
		}
		if own = cookie(ch.URL); own == "" {
			r.Header.Del("Cookie")
		} else {
			r.Header.Set("Cookie", own)
		}
	}
	if ch.Method != "" {
		r.Method = ch.Method
	}
	if ch.Body != nil {
		b := ch.Body
		r.ContentLength = int64(len(b))
		r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }
		r.Body, _ = r.GetBody()
	}
	for _, f := range ch.Header {
		r.Header.Set(f.Name, f.Value)
	}
	if ch.Headers {
		c.noName = !slices.ContainsFunc(ch.Header, func(f Field) bool { return strings.EqualFold(f.Name, "User-Agent") })
	}
	c.tell(r)
	return r, nil, nil
}

// kept is the answer that the cache has, if that will do.
func (c *chain) kept(r *http.Request) *http.Response {
	if c == nil || !c.enough || c.hop > 0 {
		return nil
	}
	c.used = true
	res := c.old.res
	major := 1
	if res.Protocol == "h2" {
		major = 2
	} else if res.Protocol == "h3" {
		major = 3
	}
	status := cmp.Or(res.StatusCode, http.StatusOK)
	return &http.Response{
		Status: fmt.Sprintf("%d %s", status, cmp.Or(res.StatusText, http.StatusText(status))), StatusCode: status,
		Proto: fmt.Sprintf("HTTP/%d", major), ProtoMajor: major, TLS: res.TLS,
		Header: res.Header.Clone(), Body: io.NopCloser(bytes.NewReader(res.Body)), ContentLength: int64(len(res.Body)), Request: r,
	}
}

// answered holds what came for r, resp or err, and gives what the page gets of it.
// raw is resp's header as it came. asked is what the page asked for.
func (c *chain) answered(asked, r *http.Request, resp *http.Response, raw http.Header, err error, most int64) (*http.Response, error) {
	if c == nil {
		return resp, err
	}
	if c.next != nil {
		was := resp
		if resp, err = c.next.answered(asked, r, resp, raw, err, most); resp != was {
			raw = headerOf(resp)
		}
		c.altered = c.altered || c.next.altered
	}
	return c.answeredOne(asked, r, resp, raw, err, most)
}

func (c *chain) answeredOne(asked, r *http.Request, resp *http.Response, raw http.Header, err error, most int64) (*http.Response, error) {
	if resp != nil {
		resp.Request = asked
		if r.URL != asked.URL && redirects(resp.StatusCode) {
			if to, err := r.URL.Parse(resp.Header.Get("Location")); err == nil && resp.Header.Get("Location") != "" {
				resp.Header.Set("Location", to.String())
			}
		}
	}
	if r.Context().Err() != nil {
		return resp, err
	}
	h := c.now
	h.Answered = true
	if resp != nil && redirects(resp.StatusCode) {
		c.led = true
		c.tell(r)
		h.Header = c.now.Header
	}
	if c.want != nil && !*c.want || c.want == nil && !c.h.Wants(&h) {
		return resp, err
	}
	var body *heldBody
	if h.Err = err; resp != nil {
		h.Status, h.Answer = resp.StatusCode, raw
		_, h.StatusText, _ = strings.Cut(resp.Status, " ")
		h.StatusText = cmp.Or(h.StatusText, http.StatusText(resp.StatusCode))
		body = &heldBody{from: resp.Body, most: most}
		if resp.StatusCode == http.StatusNotModified && len(c.asks) > 0 && c.old != nil { // what the page gets
			h.Status, h.StatusText = http.StatusOK, http.StatusText(http.StatusOK)
			h.Answer = newerHeader(c.old.res.Header, raw)
			body.from = io.NopCloser(bytes.NewReader(c.old.res.Body))
		} else {
			resp.Body = body
		}
		h.Take = func() io.Reader {
			from := body.from
			body.had = bytes.NewReader(nil)
			return from
		}
		h.Read, h.Drop = body.whole, func() { _ = body.from.Close() }
	}
	watchedOf(r.Context()).ahead(r)
	ch := c.h.Hold(r.Context(), &h)
	end := func() {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	if err := r.Context().Err(); err != nil {
		end()
		return nil, err
	}
	switch {
	case ch.Err != nil:
		end()
		return nil, ch.Err
	case ch.Answer == nil:
		if ch.URL != nil && resp != nil && redirects(resp.StatusCode) {
			resp.Header.Set("Location", ch.URL.String())
		}
		return resp, err
	}
	c.altered = true
	out := ch.Answer.response(asked)
	watchedOf(r.Context()).changed(asked, out, ch.Answer.Own && body != nil)
	if ch.Answer.Own && body != nil {
		out.Body, out.ContentLength = body, -1
		if out.TLS = resp.TLS; resp.StatusCode == http.StatusNotModified {
			_ = resp.Body.Close()
		}
	} else {
		end()
	}
	return out, nil
}

// response is a as the answer to r.
func (a *Answer) response(r *http.Request) *http.Response {
	h := http.Header{}
	for _, f := range a.Header {
		h.Add(f.Name, f.Value)
	}
	h.Del("Content-Encoding") // the body is as it is
	return &http.Response{
		Status: fmt.Sprintf("%d %s", a.Status, a.Text), StatusCode: a.Status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: h, Body: io.NopCloser(bytes.NewReader(a.Body)), ContentLength: int64(len(a.Body)), Request: r,
	}
}

// heldBody is the body of an answer that can be read before the page has it.
type heldBody struct {
	from io.ReadCloser
	most int64
	had  io.Reader
}

func (b *heldBody) whole() ([]byte, error) {
	all, err := io.ReadAll(io.LimitReader(b.from, b.most+1))
	if err == nil && int64(len(all)) > b.most {
		err = ErrTooLong
	}
	b.had = bytes.NewReader(all)
	if err != nil {
		b.had = io.MultiReader(b.had, failing{err})
	}
	return all, err
}

func (b *heldBody) Read(p []byte) (int, error) {
	if b.had != nil {
		return b.had.Read(p)
	}
	return b.from.Read(p)
}

func (b *heldBody) Close() error { return b.from.Close() }

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

// heldPreflight holds the question whether a page may ask, which has a number of its own.
type heldPreflight struct {
	http.RoundTripper
	c    *chain
	most int64
}

// preflights is rt for the preflights of c's requests.
func (c *chain) preflights(rt http.RoundTripper, most int64) http.RoundTripper {
	if c == nil {
		return rt
	}
	return heldPreflight{rt, c, most}
}

func (p heldPreflight) RoundTrip(asked *http.Request) (*http.Response, error) {
	c := p.c.forPreflight()
	c.begin(asked, reqMeta{mode: "cors"}, 1)
	for k := range c.now.Header {
		if k == "Sec-Fetch-Site" || k == "Sec-Fetch-Dest" {
			c.now.Header.Del(k)
		}
	}
	r, resp, err := c.ask(asked, func(*url.URL) string { return "" }, nil, p.most)
	if err != nil || resp != nil {
		return resp, err
	}
	if err = SafePort(r.URL); err == nil {
		resp, err = p.RoundTripper.RoundTrip(r)
	}
	return c.answered(asked, r, resp, headerOf(resp), err, p.most)
}

func (c *chain) forPreflight() *chain {
	if c == nil {
		return nil
	}
	o := &chain{count: c.count, h: c.h, next: c.next.forPreflight()}
	if o.name = c.name; o.name != "" {
		o.name += ".preflight"
	}
	return o
}

// signIn asks those that hold a request for a name and a password.
func (c *chain) signIn(ctx context.Context, s SignIn) (user, password string, ok, ask bool) {
	for ask = true; c != nil && ask; c = c.next {
		user, password, ok, ask = c.h.SignIn(ctx, &c.now, s)
	}
	return
}

func headerOf(resp *http.Response) http.Header {
	if resp == nil {
		return nil
	}
	return resp.Header.Clone()
}

// Fields are the headers of h, by name.
func Fields(h http.Header) []Field {
	out := []Field{}
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		for _, v := range h[k] {
			out = append(out, Field{k, v})
		}
	}
	return out
}
