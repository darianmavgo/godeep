package fetch

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Redirects are kept as other answers are, each hop for itself: one that is
// for good (301, 308) until it is dropped, others for as long as they say.

// hops is what the hops of a request need to know of it: nil if nothing of it
// may be kept.
type hops struct {
	c      *lruCache
	prefix string // of the keys: for whose pages it is, and how it asks
	r      Request
}

// movedPrefix begins the key of a redirect, which can be kept beside the
// answer that its address had before.
const movedPrefix = "moved "

// lasting reports whether an answer with this status is fresh for good unless
// it says something else.
func lasting(status int) bool {
	switch status {
	case http.StatusMultipleChoices, http.StatusMovedPermanently, http.StatusPermanentRedirect, http.StatusGone:
		return true
	}
	return false
}

func redirects(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// keptMove is the kept answer to r if that leads elsewhere, else nil.
func (f *Fetcher) keptMove(h *hops, r *http.Request) *http.Response {
	if h == nil || r.Method != http.MethodGet {
		return nil
	}
	ctx, key := r.Context(), movedPrefix+h.prefix+r.URL.String()
	e, mode, where := h.c.find(key), strings.ToLower(h.r.Cache), "in memory"
	if mode == "reload" || mode == "no-cache" {
		return nil
	}
	if e == nil && f.Keeper != nil {
		if e = f.fromKeeper(ctx, key); e == nil || !redirects(e.res.StatusCode) {
			return nil
		}
		where = "on disk"
		h.c.put(e)
	}
	if e == nil || mode != "force-cache" && !f.now().Before(e.fresh) || !f.fits(ctx, e, h.r, r.URL) {
		return nil
	}
	resp := &http.Response{
		Status: http.StatusText(e.res.StatusCode), StatusCode: e.res.StatusCode, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: e.res.Header.Clone(), Body: http.NoBody, Request: r,
	}
	f.logMoved(r, resp, where)
	return resp
}

// keepMove keeps resp, the answer to r, if it leads elsewhere, and else forgets
// that r's address did. cookie is what fits compares with.
func (f *Fetcher) keepMove(h *hops, r *http.Request, resp *http.Response, cookie string) {
	if h == nil || r.Method != http.MethodGet || resp.StatusCode == http.StatusNotModified {
		return
	}
	key := movedPrefix + h.prefix + r.URL.String()
	_, no := parseCacheControl(resp.Header.Values("Cache-Control"))["no-store"]
	if !redirects(resp.StatusCode) || no || resp.Header.Get("Location") == "" {
		if h.c.drop(key) || f.Keeper != nil && f.fromKeeper(r.Context(), key) != nil {
			f.dropKept(func(k string) bool { return k == key })
		}
		return
	}
	res := &Response{URL: r.URL.String(), StatusCode: resp.StatusCode, Header: resp.Header.Clone()}
	res.Header.Del("Set-Cookie")
	now := f.now()
	e := newEntry(key, res, now, nil)
	if !e.fresh.After(now) {
		return // it can't be asked whether it is still so
	}
	e.varies = f.varies(r.Context(), h.r, r.URL, res.Header, cookie)
	h.c.put(e)
	f.write(e, r.URL, true)
}

// write has f.Keeper keep e, its headers and if whole also its body.
func (f *Fetcher) write(e *cacheEntry, u *url.URL, whole bool) {
	if f.Keeper == nil || u.User != nil {
		return
	}
	b, err := json.Marshal(keptMeta{Status: e.res.StatusCode, Header: e.res.Header, FreshUntil: e.fresh, StaleUntil: e.stale, Shape: e.varies, Local: e.res.local})
	switch {
	case err != nil:
	case whole:
		f.Keeper.Put(e.key, b, e.res.Body)
	default:
		f.Keeper.SetMeta(e.key, b)
	}
}

func (f *Fetcher) dropKept(which func(key string) bool) {
	if f.Keeper != nil {
		f.Keeper.Drop(which)
	}
}

// ForgetKept drops what is kept of the files of origin, or of all if that is
// "", in memory and for the next run.
func (f *Fetcher) ForgetKept(origin string) {
	from := func(key string) bool {
		if origin == "" {
			return true
		}
		u, err := url.Parse(addressIn(key))
		return err == nil && Origin(u) == origin
	}
	if c := f.cache(); c != nil {
		c.forget(from)
	}
	f.dropKept(from)
}

// forever is how long an answer is fresh that is so for good.
const forever = 100 * 365 * 24 * time.Hour
