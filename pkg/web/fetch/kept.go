package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/cookies"
)

// How long an answer may be used, after Chromium's net/http and Blink's
// memory cache, written again here:
//
//   - A fresh one is used as it is: Cache-Control's max-age, else Expires
//     less Date, else a tenth of the time since Last-Modified; less Age.
//   - One that isn't fresh is asked for again with its ETag and
//     Last-Modified, and a 304 changes only its headers.
//   - One page has its scripts, styles, pictures and fonts once, however old
//     they are, but not what its scripts fetch.
//   - What came for the pages of one site isn't used for those of another.
//
// Not as in Chromium: pages themselves (unless immutable), and what sets or
// varies by cookies, are not kept.

// Keeper keeps answers from one run to the next. Its methods may be called on
// any goroutine; those that write return at once.
type Keeper interface {
	Get(ctx context.Context, key string) (meta, body []byte, ok bool)
	Put(key string, meta, body []byte)
	SetMeta(key string, meta []byte)
}

// keptMeta is what a Keeper has with a body.
type keptMeta struct {
	Header     http.Header `json:"header"`
	FreshUntil time.Time   `json:"fresh_until"`
	Shape      string      `json:"shape,omitempty"` // of the request, if the answer varies by it
	Local      string      `json:"local,omitempty"` // the address space it came from, if not the public one
}

// freshUntil is until when an answer with these headers, received at now, is
// used without asking. The zero time: never.
func freshUntil(h http.Header, now time.Time) time.Time {
	cc := parseCacheControl(h.Values("Cache-Control"))
	if _, ok := cc["no-cache"]; ok {
		return time.Time{}
	}
	if len(cc) == 0 && hasToken(h.Values("Pragma"), "no-cache") {
		return time.Time{}
	}
	date := now
	if d, err := http.ParseTime(h.Get("Date")); err == nil {
		date = d
	}
	var age time.Duration
	if a, err := strconv.Atoi(h.Get("Age")); err == nil && a > 0 {
		age = time.Duration(a) * time.Second
	}
	if v, ok := cc["max-age"]; ok {
		if n, err := strconv.ParseInt(strings.Trim(v, `"`), 10, 64); err == nil && n > 0 {
			return now.Add(time.Duration(min(n, 1<<31))*time.Second - age)
		}
		return time.Time{}
	}
	if e := h.Get("Expires"); e != "" {
		if t, err := http.ParseTime(e); err == nil {
			return now.Add(t.Sub(date) - age)
		}
		return time.Time{} // it has expired already
	}
	if lm, err := http.ParseTime(h.Get("Last-Modified")); err == nil && lm.Before(date) {
		return now.Add(date.Sub(lm)/10 - age)
	}
	return time.Time{}
}

// validators are the headers that ask whether an answer with the headers h is
// still the newest; nil if it can't be asked.
func validators(h http.Header) http.Header {
	v := http.Header{}
	if e := h.Get("ETag"); e != "" {
		v.Set("If-None-Match", e)
	}
	if m := h.Get("Last-Modified"); m != "" {
		v.Set("If-Modified-Since", m)
	}
	if len(v) == 0 {
		return nil
	}
	return v
}

// keepable reports whether res, fetched for the address key, is of a kind that
// is kept at all.
func keepable(key string, res *Response) bool {
	if res.StatusCode != http.StatusOK || res.URL != key || len(res.Body) > CacheMaxEntry {
		return false
	}
	h := res.Header
	if len(h.Values("Set-Cookie")) > 0 || hasToken(h.Values("Vary"), "*") || hasToken(h.Values("Vary"), "cookie") {
		return false
	}
	cc := parseCacheControl(h.Values("Cache-Control"))
	if _, ok := cc["no-store"]; ok {
		return false
	}
	ct := mediaType(ContentType(h))
	if ct == "text/html" || ct == "application/xhtml+xml" {
		_, ok := cc["immutable"]
		return ok
	}
	if staticType(ct) {
		return true
	}
	if n, err := strconv.Atoi(strings.Trim(cc["max-age"], `"`)); err == nil && n > 0 {
		return true
	}
	u, err := url.Parse(key)
	return err == nil && staticPath(u.Path)
}

// partitionOf names the site whose pages a request is for, by which answers
// are kept apart; "" for a request of no page.
func partitionOf(ctx context.Context) string {
	page, cross, ok := TopLevel(ctx)
	if !ok || page == nil {
		return ""
	}
	site := page.Scheme + "://" + cookies.RegistrableDomain(page.Hostname())
	if cross {
		site += "/x"
	}
	return site + " "
}

// shape is what decides the headers of a request, but for its cookies.
func (f *Fetcher) shape(ctx context.Context, r Request, u *url.URL) string {
	site := "none"
	if in, err := url.Parse(r.InitiatorOrigin); err == nil && r.InitiatorOrigin != "" {
		site = fetchSiteValue(in, u)
	}
	return strings.Join([]string{strings.ToLower(r.Mode), strings.ToLower(r.Dest), site, r.Header.Get("Accept"), f.UserAgentFor(ctx, u)}, "\n")
}

// lasting reports whether an answer to r may outlive this run, and the shape
// that a later request must have.
func (f *Fetcher) lasting(ctx context.Context, r Request, u *url.URL, h http.Header) (shape string, ok bool) {
	if !plain(r) || u.User != nil {
		return "", false
	}
	for _, v := range h.Values("Vary") {
		for n := range strings.SplitSeq(v, ",") {
			switch n = strings.ToLower(strings.TrimSpace(n)); {
			case n == "referer", n == "dpr", n == "width", n == "viewport-width", strings.HasPrefix(n, "sec-ch-"):
				return "", false
			case n == "accept", n == "user-agent", strings.HasPrefix(n, "sec-fetch-"):
				shape = f.shape(ctx, r, u)
			}
		}
	}
	return shape, true
}

// plain reports whether r has no headers of a script's.
func plain(r Request) bool {
	for k := range r.Header {
		switch http.CanonicalHeaderKey(k) {
		case "Accept", "Referer":
		default:
			return false
		}
	}
	return true
}

var errNotKept = errors.New("fetch: only-if-cached, and it is not kept")

// ask gets the answer to r that isn't in memory, or is there as old but not
// fresh: from f.Keeper if it has a fresh one, else over the network, where it
// asks only whether the old one is still the newest if it can.
func (f *Fetcher) ask(ctx context.Context, c *lruCache, key string, old *cacheEntry, r Request, method string, u *url.URL) (*Response, error) {
	page := pageOf(ctx)
	mode := strings.ToLower(r.Cache)
	if old == nil && f.Keeper != nil && plain(r) && mode != "reload" {
		if old = f.fromKeeper(ctx, key, r, u); old != nil {
			old.page = page
			c.put(old)
			if mode != "no-cache" && f.now().Before(old.fresh) || mode == "force-cache" || mode == "only-if-cached" {
				c.hits.Add(1)
				f.logKept(u, "on disk")
				return cloneResponse(old.res, true), nil
			}
		}
	}
	if mode == "only-if-cached" {
		return nil, errNotKept
	}
	c.misses.Add(1)
	if old != nil && mode != "reload" {
		r.asks = validators(old.res.Header)
	}
	res, err := f.doHTTP(ctx, r, method, u)
	if r.asks != nil && err == nil && res.StatusCode == http.StatusNotModified {
		if res.URL != old.res.URL { // it leads elsewhere now, and that has said it
			r.asks = nil
			res, err = f.doHTTP(ctx, r, method, u)
		} else {
			return f.stillNewest(ctx, c, old, res.Header, r, u), nil
		}
	}
	f.store(ctx, c, key, res, err, r, u)
	return res, err
}

// stillNewest is old's answer with the headers of the 304 that it got.
func (f *Fetcher) stillNewest(ctx context.Context, c *lruCache, old *cacheEntry, h http.Header, r Request, u *url.URL) *Response {
	res := *old.res // its body is shared: neither copy changes it
	res.Header = old.res.Header.Clone()
	for k, v := range h {
		switch k {
		case "Content-Length", "Content-Encoding", "Content-Type", "Content-Range", "Transfer-Encoding", "Connection", "Set-Cookie":
		default:
			res.Header[k] = slices.Clone(v)
		}
	}
	now := f.now()
	e := newEntry(old.key, &res, now, pageOf(ctx))
	c.put(e)
	if shape, ok := f.lasting(ctx, r, u, res.Header); ok && f.Keeper != nil {
		if b, err := json.Marshal(keptMeta{Header: res.Header, FreshUntil: e.fresh, Shape: shape, Local: res.local}); err == nil {
			f.Keeper.SetMeta(old.key, b)
		}
	}
	return cloneResponse(&res, true)
}

func (f *Fetcher) fromKeeper(ctx context.Context, key string, r Request, u *url.URL) *cacheEntry {
	b, body, ok := f.Keeper.Get(ctx, key)
	var m keptMeta
	if !ok || json.Unmarshal(b, &m) != nil || m.Header == nil || m.Shape != "" && m.Shape != f.shape(ctx, r, u) {
		return nil
	}
	res := &Response{URL: addressIn(key), StatusCode: http.StatusOK, Header: m.Header, Body: body, local: m.Local}
	return &cacheEntry{key: key, res: res, size: entrySize(key, res), fresh: m.FreshUntil}
}

func (f *Fetcher) store(ctx context.Context, c *lruCache, key string, res *Response, err error, r Request, u *url.URL) {
	if err != nil || res == nil || res.partial || !keepable(addressIn(key), res) {
		return
	}
	now := f.now()
	own := *res
	own.Header, own.Body = maps.Clone(res.Header), slices.Clone(res.Body)
	e := newEntry(key, &own, now, pageOf(ctx))
	c.put(e)
	if f.Keeper == nil || !e.fresh.After(now) && validators(res.Header) == nil {
		return
	}
	if shape, ok := f.lasting(ctx, r, u, res.Header); ok {
		if b, err := json.Marshal(keptMeta{Header: own.Header, FreshUntil: e.fresh, Shape: shape, Local: own.local}); err == nil {
			f.Keeper.Put(key, b, own.Body)
		}
	}
}

// addressIn is the address in a key, which ends with it.
func addressIn(key string) string { return key[strings.LastIndexByte(key, ' ')+1:] }

// pageOf is the page that a request is made by or in; nil for one of no page.
func pageOf(ctx context.Context) *url.URL {
	page, _, _ := TopLevel(ctx)
	return page
}
