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

// Hold gives the requests of w that begin from now on to h too, which has the number nr
// among the holders; nil: no longer to that one. The one with the highest number is
// the nearest to the page: it sees a request first and an answer last.
func (w *Watch) Hold(nr int64, h Holder) {
	for {
		was, l := w.holder.Load(), []heldBy(nil)
		if was != nil {
			l = slices.DeleteFunc(slices.Clone(*was), func(b heldBy) bool { return b.nr == nr })
		}
		if h != nil {
			l = append(l, heldBy{nr: nr, h: h})
			slices.SortFunc(l, func(a, b heldBy) int { return cmp.Compare(b.nr, a.nr) })
		}
		to := &l
		if len(l) == 0 {
			to = nil
		}
		if w.holder.CompareAndSwap(was, to) {
			return
		}
	}
}

// heldBy is a holder, with what a chain knows of it.
type heldBy struct {
	nr   int64
	h    Holder
	want *bool // Change.WantAnswer
	now  Held  // the request as it left it

	count *atomic.Int64 // of a holder for a whole Fetcher, which has numbers of its own
	n     int64
}

// Hold gives all requests that begin from now on to h too, until stop is called. It is
// nearer to the network than those that a Watch gives them to. count is for the numbers of
// what it holds: more than one Fetcher may have the same.
func (f *Fetcher) Hold(h Holder, count *atomic.Int64) (stop func()) {
	set := func(more ...heldBy) {
		for {
			was, l := f.holder.Load(), []heldBy(nil)
			if was != nil {
				l = slices.DeleteFunc(slices.Clone(*was), func(b heldBy) bool { return b.count == count })
			}
			l = append(l, more...)
			if f.holder.CompareAndSwap(was, &l) {
				return
			}
		}
	}
	set(heldBy{h: h, count: count})
	return func() { set() }
}

// named gives h, the request of c as b gets it, the name that it has for b.
func (b *heldBy) named(c *chain, h Held) Held {
	if b.count == nil {
		return h
	}
	if b.n == 0 {
		b.n = b.count.Add(1)
	}
	if h.ID = jobID(b.n, c.hop); c.hop > 0 {
		h.Before = jobID(b.n, c.hop-1)
	}
	return h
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
	Policy     string // Request.Policy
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
	by      []heldBy
	n       int64
	hop     int
	led     bool        // by a server
	asks    http.Header // what the cache asks with
	cache   string      // Request.Cache, where that adds headers
	noName  bool        // the page gave the request without a User-Agent
	old     *cacheEntry // the answer kept
	enough  bool        // old is good without asking
	used    bool        // old is the answer
	altered bool        // the answer isn't a server's
	now     Held        // of this hop
}

// HeldBy has those hold the requests of the dedicated worker that w is of who hold those
// of the page around it, ctx, as there: the worker uses the page's loader. Only what a
// worker begins others from is held by its own (WillCreateURLLoaderFactoryParams).
func (w *Watch) HeldBy(ctx context.Context) {
	if out, _ := ctx.Value(watchKey{}).(*Watch); out != nil && out != w {
		w.lends.Store(cmp.Or(out.lends.Load(), out))
	}
}

// holding is the Watch whose holders hold a request with ctx for dest, or nil.
func holding(ctx context.Context, dest string) *Watch {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	if w == nil {
		return nil
	}
	if out := w.lends.Load(); out != nil && !strings.EqualFold(dest, "worker") {
		return out
	}
	return w
}

func (f *Fetcher) holdersOf(ctx context.Context, dest string) []heldBy {
	var l []heldBy
	if w := holding(ctx, dest); w != nil {
		if h := w.holder.Load(); h != nil {
			l = *h
		}
	}
	if all := f.holder.Load(); all != nil && len(*all) > 0 {
		l = append(slices.Clone(l), *all...)
	}
	return l
}

// newChain is for r, or nil if nobody holds the requests of ctx.
func (f *Fetcher) newChain(ctx context.Context, r Request) *chain {
	by := slices.Clone(f.holdersOf(ctx, r.Dest))
	if by == nil || r.Own {
		return nil
	}
	c := &chain{by: by, asks: r.asks, old: r.old, enough: r.enough}
	if c.count = &f.holds; holding(ctx, r.Dest) != nil {
		c.count = &holding(ctx, r.Dest).holds
	}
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
	own := page != nil && page == old.page && r.Dest != "" && !strings.EqualFold(r.Dest, "empty") && !isWorker(r.Dest) && !inFrame(r.Dest)
	if own || f.holdersOf(ctx, r.Dest) == nil {
		return old.answer()
	}
	r.old, r.enough = old, true
	res, err := f.doHTTP(ctx, r, method, u)
	if res != nil && res.kept {
		res.FromCache, res.local, res.Protocol = true, old.res.local, old.res.Protocol
	}
	return res, err
}

func (c *chain) id(hop int) string { return jobID(c.n, hop) }

func jobID(n int64, hop int) string { return fmt.Sprintf("interception-job-%d.%d", n, hop) }

// begin starts the next hop, r.
func (c *chain) begin(r *http.Request, meta reqMeta, urgency int) {
	if c.n == 0 {
		c.n = c.count.Add(1)
	} else {
		c.hop++
	}
	c.noName = isWorker(meta.dest)
	watchedOf(r.Context()).instead("")
	c.now = Held{
		ID: c.id(c.hop), Name: c.name, URL: r.URL, Method: r.Method, Dest: meta.dest, Mode: meta.mode, Urgency: urgency,
		Frame:    inFrame(meta.dest),
		In:       frameOf(r.Context()).id,
		Ping:     meta.priority == "beacon",
		Policy:   meta.policy,
		Document: meta.isTopLevelNav || inFrame(meta.dest) && meta.mode == "navigate",
	}
	if w, _ := r.Context().Value(watchKey{}).(*Watch); w != nil {
		c.now.Of = w.Of
	}
	if id, set := r.Context().Value(heldAsKey{}).(string); set {
		c.now.In = id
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
// changed. With an answer nothing is sent. most is as for answered.
func (c *chain) ask(r *http.Request, cookie func(*url.URL) string, from *url.URL, most int64) (*http.Request, *http.Response, error) {
	for i := range c.by {
		b := &c.by[i]
		b.want = nil
		asked := r
		sent, resp, err := c.askOf(b, r, cookie, from)
		b.now, r = b.named(c, c.now), sent
		if resp == nil && err == nil {
			continue
		}
		if i > 0 && r.Context().Err() == nil { // those nearer to the page see that as an answer
			resp, err = c.answeredTo(c.by[:i], asked, r, resp, headerOf(resp), err, most)
		}
		return r, resp, err
	}
	return r, nil, nil
}

func (c *chain) askOf(by *heldBy, r *http.Request, cookie func(*url.URL) string, from *url.URL) (*http.Request, *http.Response, error) {
	if !by.h.Wants(&c.now) {
		return r, nil, nil
	}
	h := by.named(c, c.now)
	if t := watchedOf(r.Context()); t.on() && !t.asksFirst(r) {
		shown := r.Header.Clone()
		if r.URL.Scheme == "file" && c.now.Dest != "" && !navigates(c.now.Dest) && shown["Referer"] == nil {
			shown["Referer"] = []string{""} // see fileRequest
		}
		t.before(r, shown) // the page tells of it before the browser holds it
	}
	ch := by.h.Hold(r.Context(), &h)
	by.want = ch.WantAnswer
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
		watchedOf(r.Context()).instead(r.URL.String())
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
	if resp != nil && redirects(resp.StatusCode) {
		c.led = true
		c.tell(r)
		for i := range c.by {
			c.by[i].now.Header = c.now.Header
		}
	}
	return c.answeredTo(c.by, asked, r, resp, raw, err, most)
}

// answeredTo asks each of by, the one that is the nearest to the network first.
func (c *chain) answeredTo(by []heldBy, asked, r *http.Request, resp *http.Response, raw http.Header, err error, most int64) (*http.Response, error) {
	for i := len(by) - 1; i >= 0; i-- {
		was := resp
		if resp, err = c.answeredOf(&by[i], asked, r, resp, raw, err, most); r.Context().Err() != nil {
			return resp, err
		}
		if resp != was {
			raw = headerOf(resp)
		}
	}
	return resp, err
}

func (c *chain) answeredOf(by *heldBy, asked, r *http.Request, resp *http.Response, raw http.Header, err error, most int64) (*http.Response, error) {
	h := by.now
	h.Answered = true
	if by.want != nil && !*by.want || by.want == nil && !by.h.Wants(&h) {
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
	ch := by.h.Hold(r.Context(), &h)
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
	c := &chain{count: p.c.count, by: slices.Clone(p.c.by)}
	for i := range c.by {
		c.by[i].n = 0
	}
	if c.name = p.c.name; c.name != "" {
		c.name += ".preflight"
	}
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
