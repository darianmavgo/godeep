package content

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"godeep/pkg/web/cookies"
)

// cookiesBlocked reports whether site_permission.cookies or a per-site rule
// blocks cookie access for p.
func (p *Page) cookiesBlocked() bool {
	switch p.asks.told(Cookies) {
	case "denied":
		return true
	case "granted":
		return false
	}
	return p.fetcher != nil && p.fetcher.Mode().Get("site_permission.cookies") == "block"
}

// readableCookies are those that the page's scripts can read, or that a
// service worker can at the address at, as JSON.
func (p *Page) readableCookies(at string) string {
	u := p.cookieURL()
	if at != "" {
		var err error
		if u, err = url.Parse(at); err != nil {
			return "[]"
		}
	}
	if p.opaque || p.cookiesBlocked() || p.fetcher == nil || p.fetcher.Cookies == nil {
		return "[]"
	}
	all := p.fetcher.Cookies.Readable(u, p.partition(u))
	if len(all) == 0 {
		return "[]"
	}
	return jsonOf(all)
}

// storeCookie keeps the cookie that a script describes (prelude/28_cookiestore.js).
// It returns whether it did, or "insecure" if the page may not have any.
func (p *Page) storeCookie(description string) any {
	var v struct {
		Name, Value, Domain, Path, SameSite string
		Expires, MaxAge                     *float64
		Partitioned                         bool
	}
	u := p.cookieURL()
	if err := json.Unmarshal([]byte(description), &v); err != nil || u == nil || p.opaque || p.cookiesBlocked() || p.fetcher == nil || p.fetcher.Cookies == nil {
		return false
	}
	c := &http.Cookie{Name: v.Name, Value: v.Value, Domain: v.Domain, Path: v.Path, Secure: true, Partitioned: v.Partitioned,
		SameSite: map[string]http.SameSite{"strict": http.SameSiteStrictMode, "lax": http.SameSiteLaxMode, "none": http.SameSiteNoneMode}[v.SameSite]}
	const latest = 253402300799000 // the year 9999
	if v.Expires != nil {
		c.Expires = time.UnixMilli(int64(min(max(*v.Expires, 0), latest)))
	}
	if v.MaxAge != nil {
		if c.MaxAge = -1; *v.MaxAge > 0 {
			c.MaxAge = int(min(*v.MaxAge, float64(latest/1000)))
		}
	}
	if !cookies.Trusted(u) {
		return "insecure"
	}
	return p.fetcher.Cookies.Store(u, p.partition(u), c)
}

// watchCookies has the page's scripts told when a cookie of theirs changes.
func (p *Page) watchCookies() {
	u := p.cookieURL()
	if p.unwatchCookies != nil || u == nil || p.opaque || p.cookiesBlocked() || p.fetcher == nil || p.fetcher.Cookies == nil {
		return
	}
	p.unwatchCookies = p.fetcher.Cookies.Watch(p.partition(u), func(_ string, readable func(*url.URL) bool) bool { return readable(u) }, func(c cookies.Change) {
		p.post(func() { _, _ = p.Runtime.Call("__cookieChanged", jsonOf(c.Item), c.Deleted) })
	})
}

// cookieURL is the address whose cookies the document has: the one it came
// from, also after history.pushState.
func (p *Page) cookieURL() *url.URL {
	if p.cameFrom != nil {
		return p.siteURL(p.cameFrom)
	}
	return p.siteURL(p.documentURL())
}

// swCookies are the cookies that a service worker wants to hear of.
type swCookies struct {
	changing sync.Mutex // held while subs change, and never by who is told of a cookie
	subs     []cookieSub
	stop     func()
}

type cookieSub struct {
	Name string `json:"name,omitempty"`
	URL  string `json:"url"`
}

// subscribe adds subs to those of reg, or takes them away.
func (h *swHub) subscribe(p *Page, reg *swReg, subs []cookieSub, add bool) {
	c := &reg.cookies
	c.changing.Lock()
	defer c.changing.Unlock()
	h.mu.Lock()
	for _, s := range subs {
		if !add {
			c.subs = slices.DeleteFunc(c.subs, func(o cookieSub) bool { return o == s })
		} else if !slices.Contains(c.subs, s) && !reg.gone {
			c.subs = append(c.subs, s)
		}
	}
	all := slices.Clone(c.subs)
	h.keep(reg)
	h.mu.Unlock()
	if c.stop != nil {
		c.stop()
		c.stop = nil
	}
	scope, err := url.Parse(reg.scope)
	if len(all) == 0 || err != nil || p.fetcher == nil || p.fetcher.Cookies == nil {
		return
	}
	// The jar is locked in these two, so that nothing may use it that holds h.mu.
	c.stop = p.fetcher.Cookies.Watch(p.partition(scope), func(name string, readable func(*url.URL) bool) bool {
		return slices.ContainsFunc(all, func(s cookieSub) bool {
			u, err := url.Parse(s.URL)
			return err == nil && (s.Name == "" || s.Name == name) && readable(u)
		})
	}, func(ch cookies.Change) { h.cookieChanged(reg, ch) })
}

// cookieChanged tells the active worker of reg, which the oldest page of its
// origin starts if it doesn't run. Without a page it isn't told.
func (h *swHub) cookieChanged(reg *swReg, ch cookies.Change) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v := reg.active
	var with *Page
	for _, p := range h.audience(reg.origin) {
		if with == nil || h.clients[p].seq < h.clients[with].seq {
			with = p
		}
	}
	if v == nil || with == nil || reg.gone {
		return
	}
	text := jsonOf(ch)
	with.post(func() {
		h.tell(with, v, "cookiechange", text)
	})
}

// end is for a registration that is gone.
func (c *swCookies) end() {
	c.changing.Lock()
	defer c.changing.Unlock()
	if c.stop != nil {
		c.stop()
		c.stop = nil
	}
}
