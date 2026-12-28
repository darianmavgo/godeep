package fetch

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
//   - An answer that varies by headers is used for a request that has them the
//     same, and else asked for again with its ETag.
//   - The page itself is kept like all else. When it is loaded again (reload,
//     Request.Cache "no-cache") it is always asked for, and Back takes what is
//     kept, however old ("force-cache").
//
//   - Within its stale-while-revalidate an old one is used, and a newer one
//     asked for meanwhile (refresh.go).
//   - Redirects are kept hop by hop (keptmove.go), and errors if they say for
//     how long.
//
// Not as in Chromium: what comes after a redirect isn't kept.

// Keeper keeps answers from one run to the next. Its methods may be called on
// any goroutine; those that write return at once.
type Keeper interface {
	Get(ctx context.Context, key string) (meta, body []byte, ok bool)
	Put(key string, meta, body []byte)
	SetMeta(key string, meta []byte)
	// Drop forgets the entries whose key which picks. It may be called later.
	Drop(which func(key string) bool)
}

// keptMeta is what a Keeper has with a body.
type keptMeta struct {
	Status     int         `json:"status,omitempty"` // 0: 200
	Header     http.Header `json:"header"`
	FreshUntil time.Time   `json:"fresh_until"`
	StaleUntil time.Time   `json:"stale_until,omitzero"`
	Shape      string      `json:"shape,omitempty"` // of the request, if the answer varies by it (varies)
	Local      string      `json:"local,omitempty"` // the address space it came from, if not the public one
}

// seconds reads a number of seconds in Cache-Control.
func seconds(v string) (time.Duration, bool) {
	n, err := strconv.ParseInt(strings.Trim(v, "\""), 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return time.Duration(min(n, 1<<31)) * time.Second, true
}

// freshUntil is until when an answer with this status and these headers,
// received at now, is used without asking. The zero time: never.
func freshUntil(status int, h http.Header, now time.Time) time.Time {
	t := freshBy(status, h, now)
	if t.IsZero() && staleTime(status, h) > 0 {
		return now // it is old at once, and stale from now on
	}
	return t
}

func freshBy(status int, h http.Header, now time.Time) time.Time {
	cc := parseCacheControl(h.Values("Cache-Control"))
	if v, ok := cc["no-cache"]; ok && v == "" {
		return time.Time{}
	}
	if _, ok := cc["no-store"]; ok {
		return time.Time{}
	}
	if _, ok := cc["immutable"]; !ok && hasToken(h.Values("Pragma"), "no-cache") {
		return time.Time{}
	}
	date := now
	if d, err := http.ParseTime(h.Get("Date")); err == nil {
		date = d
	}
	age := max(0, now.Sub(date))
	if a, err := strconv.ParseInt(h.Get("Age"), 10, 64); err == nil && a > 0 {
		age = max(age, time.Duration(min(a, 1<<31))*time.Second)
	}
	if v, ok := cc["max-age"]; ok {
		if n, ok := seconds(v); ok {
			if n == 0 {
				return time.Time{}
			}
			return now.Add(n - age)
		}
	}
	if e := h.Get("Expires"); e != "" {
		if t, err := http.ParseTime(e); err == nil && t.After(date) {
			return now.Add(t.Sub(date) - age)
		}
		return time.Time{} // it has expired already
	}
	if lasting(status) {
		return now.Add(forever)
	}
	if _, ok := cc["must-revalidate"]; ok || status != http.StatusOK && status != http.StatusNonAuthoritativeInfo {
		return time.Time{}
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

// keepable reports whether res, fetched for the address key, is kept at all.
func keepable(key string, res *Response) bool {
	if res.StatusCode == http.StatusPartialContent || res.StatusCode == http.StatusNotModified || redirects(res.StatusCode) || res.URL != key || len(res.Body) > CacheMaxEntry {
		return false
	}
	_, no := parseCacheControl(res.Header.Values("Cache-Control"))["no-store"]
	return !no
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
	return strings.Join([]string{strings.ToLower(r.Mode), strings.ToLower(r.Dest), site, r.Header.Get("Accept"), f.userAgent(ctx)}, "\n")
}

// never is what varies says of an answer that no other request may have without
// asking: net/http/http_vary_data.cc.
const never = "*"

// varies is what r has of the headers that an answer with the headers h varies
// by, as a checksum: cookie is the Cookie header. "" if there are none.
func (f *Fetcher) varies(ctx context.Context, r Request, u *url.URL, h http.Header, cookie string) string {
	var has []string
	for _, v := range h.Values("Vary") {
		for n := range strings.SplitSeq(v, ",") {
			n = strings.ToLower(strings.TrimSpace(n))
			value := strings.Join(r.Header.Values(n), ", ")
			switch {
			case n == "", n == "accept-encoding" && value == "", n == "accept-language" && value == "": // always the same
				continue
			case n == "*", n == "authorization":
				return never
			case value != "" && n != "accept":
			case n == "cookie":
				value = cookie
			case n == "referer":
				value = r.Referrer
			case n == "origin":
				value = r.InitiatorOrigin
			case n == "accept", n == "user-agent", n == "sec-ch-ua", n == "sec-ch-ua-mobile", n == "sec-ch-ua-platform", strings.HasPrefix(n, "sec-fetch-"):
				value = f.shape(ctx, r, u)
			case strings.HasPrefix(n, "sec-ch-"), n == "dpr", n == "width", n == "viewport-width", n == "device-memory", n == "save-data", n == "downlink", n == "ect", n == "rtt":
				return never // hints, which change with the window
			}
			has = append(has, n+"\x00"+value)
		}
	}
	if has == nil {
		return ""
	}
	slices.Sort(has)
	sum := sha256.Sum256([]byte(strings.Join(slices.Compact(has), "\x01")))
	return hex.EncodeToString(sum[:16])
}

// cookieFor is the Cookie header that a request for u would have now, roughly:
// with one more than it would, the answer is only asked for again.
func (f *Fetcher) cookieFor(u *url.URL) string {
	f.clientMu.Lock()
	jar := f.Cookies
	f.clientMu.Unlock()
	if jar == nil {
		return ""
	}
	var b strings.Builder
	for _, c := range jar.Cookies(u) {
		b.WriteString(c.Name + "=" + c.Value + ";")
	}
	return b.String()
}

// fits reports whether e is an answer to r as far as its headers go.
func (f *Fetcher) fits(ctx context.Context, e *cacheEntry, r Request, u *url.URL) bool {
	if e.varies == never {
		return false
	}
	cookie := ""
	if hasToken(e.res.Header.Values("Vary"), "cookie") {
		cookie = f.cookieFor(u)
	}
	return f.varies(ctx, r, u, e.res.Header, cookie) == e.varies
}

var errNotKept = errors.New("fetch: only-if-cached, and it is not kept")

// ask gets the answer to r that isn't in memory, or is there as old but not
// fresh: from f.Keeper if it has a fresh one, else over the network, where it
// asks only whether the old one is still the newest if it can.
func (f *Fetcher) ask(ctx context.Context, c *lruCache, key string, old *cacheEntry, r Request, method string, u *url.URL) (*Response, error) {
	page := pageOf(ctx)
	mode := strings.ToLower(r.Cache)
	if old == nil && f.Keeper != nil && mode != "reload" {
		if old = f.fromKeeper(ctx, key); old != nil {
			old.page = page
			c.put(old)
			if (mode != "no-cache" && f.now().Before(old.fresh) || mode == "force-cache" || mode == "only-if-cached") && f.fits(ctx, old, r, u) {
				c.hits.Add(1)
				f.logKept(ctx, u, "on disk")
				return f.useKept(ctx, old, r, method, u)
			}
			if mode != "no-cache" && old.staleFor(f.now(), r.Dest) && f.fits(ctx, old, r, u) {
				c.hits.Add(1)
				f.logKept(ctx, u, "on disk, old")
				f.refresh(WithWatch(ctx, nil), c, old, r, method, u)
				return f.useKept(ctx, old, r, method, u)
			}
		}
	}
	if mode == "only-if-cached" {
		return nil, errNotKept
	}
	c.misses.Add(1)
	return f.network(ctx, c, key, old, r, method, u)
}

// network asks the server, with what old says of its version if it can.
func (f *Fetcher) network(ctx context.Context, c *lruCache, key string, old *cacheEntry, r Request, method string, u *url.URL) (*Response, error) {
	if old != nil && old.res.StatusCode == http.StatusOK && !strings.EqualFold(r.Cache, "reload") {
		r.asks, r.old = validators(old.res.Header), old
		if r.asks != nil && !f.fits(ctx, old, r, u) { // its date says nothing of the one for these headers
			if r.asks.Del("If-Modified-Since"); len(r.asks) == 0 {
				r.asks = nil
			}
		}
	}
	cookie := f.cookieFor(u)
	res, err := f.doHTTP(ctx, r, method, u)
	if r.asks != nil && err == nil && res.StatusCode == http.StatusNotModified {
		if res.URL != old.res.URL { // it leads elsewhere now, and that has said it
			r.asks = nil
			res, err = f.doHTTP(ctx, r, method, u)
		} else {
			return f.stillNewest(ctx, c, old, res.Header, r, u, cookie), nil
		}
	}
	f.store(ctx, c, key, res, err, r, u, cookie)
	return res, err
}

// stillNewest is old's answer with the headers of the 304 that it got.
func (f *Fetcher) stillNewest(ctx context.Context, c *lruCache, old *cacheEntry, h http.Header, r Request, u *url.URL, cookie string) *Response {
	res := *old.res // its body is shared: neither copy changes it
	res.Header = newerHeader(old.res.Header, h)
	now := f.now()
	e := newEntry(old.key, &res, now, pageOf(ctx))
	e.varies = f.varies(ctx, r, u, res.Header, cookie)
	c.put(e)
	f.write(e, u, false)
	watchedOf(ctx).renewed(&res)
	return cloneResponse(&res, true)
}

// newerHeader is the header old after a 304 with the header h.
func newerHeader(old, h http.Header) http.Header {
	out := old.Clone()
	for k, v := range h {
		switch k {
		case "Content-Length", "Content-Encoding", "Content-Type", "Content-Range", "Transfer-Encoding", "Connection", "Set-Cookie":
		default:
			out[k] = slices.Clone(v)
		}
	}
	return out
}

func (f *Fetcher) fromKeeper(ctx context.Context, key string) *cacheEntry {
	b, body, ok := f.Keeper.Get(ctx, key)
	var m keptMeta
	if !ok || json.Unmarshal(b, &m) != nil || m.Header == nil {
		return nil
	}
	res := &Response{URL: addressIn(key), StatusCode: cmp.Or(m.Status, http.StatusOK), Header: m.Header, Body: body, local: m.Local}
	return &cacheEntry{key: key, res: res, size: entrySize(key, res), fresh: m.FreshUntil, stale: m.StaleUntil, varies: m.Shape}
}

func (f *Fetcher) store(ctx context.Context, c *lruCache, key string, res *Response, err error, r Request, u *url.URL, cookie string) {
	var status *StatusError
	if err != nil && !errors.As(err, &status) || res == nil || res.partial || res.altered || !keepable(addressIn(key), res) {
		return
	}
	now := f.now()
	own := *res
	own.Header, own.Body = maps.Clone(res.Header), slices.Clone(res.Body)
	own.Header.Del("Set-Cookie") // the jar has them
	e := newEntry(key, &own, now, pageOf(ctx))
	e.varies = f.varies(ctx, r, u, own.Header, cookie)
	lasts := e.fresh.After(now) || e.stale.After(now)
	if own.StatusCode != http.StatusOK && !lasts {
		return // it can't be asked whether it is still the newest
	}
	c.put(e)
	if lasts || validators(res.Header) != nil {
		f.write(e, u, true)
	}
}

// addressIn is the address in a key, which ends with it.
func addressIn(key string) string { return key[strings.LastIndexByte(key, ' ')+1:] }

// pageOf is the page that a request is made by or in; nil for one of no page.
func pageOf(ctx context.Context) *url.URL {
	page, _, _ := TopLevel(ctx)
	return page
}
