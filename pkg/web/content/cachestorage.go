package content

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// The caches that scripts keep (caches, W3C CacheStorage). A profile's pages and
// workers of one origin share them, and godeep.db keeps them (swkeep.go). What a
// request matches is for prelude/44_serviceworker.js to say; here are the entries.

// maxCaches is how much of what all origins keep may be in memory, until it is in
// the database, and how much they may keep where the size of the disk isn't known.
const maxCaches = 256 << 20

type cacheEntry struct {
	id    int
	url   string // without its fragment
	meta  string // JSON: the request and the response, without its body
	body  string // base64, until it is in the database
	size  int
	saved bool
	gone  bool
}

type swCache struct {
	origin, name string
	entries      []*cacheEntry
	gone         bool           // deleted, but some page may still use it
	users        map[*Page]bool // that have opened it
}

// closeCaches forgets p. It is called with mu held.
func (h *swHub) closeCaches(p *Page) {
	for id, c := range h.caches {
		delete(c.users, p)
		if c.gone && len(c.users) == 0 {
			h.dropCache(id)
		}
	}
}

func (h *swHub) dropCache(id int) {
	h.forgetCache(id)
	h.later(func(t *settings.WebWorkerTx) { t.DeleteCache(int64(id)) })
}

func (h *swHub) forgetCache(id int) {
	for _, e := range h.caches[id].entries {
		h.less(e)
	}
	delete(h.caches, id)
}

// less counts e no more.
func (h *swHub) less(e *cacheEntry) {
	h.cached -= e.size
	if !e.saved {
		h.unsaved -= e.size
	}
	e.gone = true
	h.files.disk.take(h.ctx, h.store, -int64(e.size))
}

func (h *swHub) cacheNamed(origin, name string) (int, *swCache) {
	for id, c := range h.caches {
		if !c.gone && c.origin == origin && c.name == name {
			return id, c
		}
	}
	return 0, nil
}

func (h *swHub) nameOfCache(id int) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.caches[id]; c != nil {
		return c.name
	}
	return ""
}

func (c *swCache) remove(h *swHub, ids []int) {
	c.entries = slices.DeleteFunc(c.entries, func(e *cacheEntry) bool {
		if !slices.Contains(ids, e.id) {
			return false
		}
		h.less(e)
		h.later(func(t *settings.WebWorkerTx) { t.DeleteEntry(int64(e.id)) })
		return true
	})
}

// cacheHost is what scripts ask about caches.
func (p *Page) cacheHost(h *swHub, op string, str func(int) string, num func(int) int, on func(int) bool) any {
	if p.storageKey() == "" || p.opaque {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if op == "may" {
		return true
	}
	p.broadcast.sites.use(p.placeKey())
	if op == "names" {
		ids := []int{}
		for id, c := range h.caches {
			if !c.gone && c.origin == p.placeKey() {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		names := []string{}
		for _, id := range ids {
			names = append(names, h.caches[id].name)
		}
		return jsonOf(names)
	}
	if op == "open" || op == "find" || op == "drop" {
		id, c := h.cacheNamed(p.placeKey(), str(2))
		switch {
		case op == "open":
			if c == nil {
				h.last++
				id, c = h.last, &swCache{origin: p.placeKey(), name: str(2), users: map[*Page]bool{}}
				if h.caches == nil {
					h.caches = map[int]*swCache{}
				}
				h.caches[id] = c
				defer p.broadcast.sites.changed(SiteChange{What: SiteCacheList, Key: c.origin})
				of, name := siteOf(c.origin), c.name
				h.later(func(t *settings.WebWorkerTx) {
					t.PutCache(of, int64(id), name)
					t.Used(of, time.Now().UnixMilli())
				})
			}
			c.users[p] = true
		case op == "drop" && c != nil:
			c.gone = true
			defer p.broadcast.sites.changed(SiteChange{What: SiteCacheList, Key: c.origin})
			if len(c.users) == 0 {
				h.dropCache(id)
			} else {
				h.later(func(t *settings.WebWorkerTx) { t.HideCache(int64(id)) })
			}
		}
		return id
	}
	c := h.caches[num(2)]
	if c == nil || siteOnly(c.origin) != p.storageKey() {
		return nil
	}
	switch op {
	case "list": // the entries for an address, or all
		want, any, search := str(3), str(3) == "", on(4)
		var b strings.Builder
		b.WriteByte('[')
		for _, e := range c.entries {
			at := e.url
			if search {
				at, _, _ = strings.Cut(at, "?")
			}
			if any || at == want {
				if b.Len() > 1 {
					b.WriteByte(',')
				}
				b.WriteString(`{"id":` + jsonOf(e.id) + `,"of":` + e.meta + `}`)
			}
		}
		b.WriteByte(']')
		return b.String()
	case "allowed": // see ResponseBlockedByCrossOriginResourcePolicy
		for _, e := range c.entries {
			if e.id == num(3) {
				return p.mayHave(e)
			}
		}
	case "body":
		for _, e := range c.entries {
			if e.id == num(3) {
				return h.bodyOf(e)
			}
		}
	case "remove":
		var ids []int
		_ = json.Unmarshal([]byte(str(3)), &ids)
		c.remove(h, ids)
		p.broadcast.sites.changed(SiteChange{What: SiteCacheEntries, Key: c.origin, Cache: c.name})
	case "put":
		h.last++
		e := &cacheEntry{id: h.last, url: str(3), meta: str(4), body: str(5)}
		if rest, ok := strings.CutPrefix(e.meta, "{"); ok {
			e.meta = `{"t":` + strconv.FormatInt(time.Now().UnixMilli(), 10) + "," + rest
		}
		e.size = len(e.url) + len(e.meta) + base64.StdEncoding.DecodedLen(len(e.body))
		if !json.Valid([]byte(e.meta)) || !h.room(p, e.size) {
			return false
		}
		h.cached += e.size
		h.unsaved += e.size
		c.entries = append(c.entries, e)
		p.broadcast.sites.changed(SiteChange{What: SiteCacheEntries, Key: c.origin, Cache: c.name})
		if h.store != nil {
			id, row, body := int64(num(2)), settings.WebCacheEntry{ID: int64(e.id), URL: e.url, Meta: e.meta, Size: int64(e.size)}, e.body
			h.bodies = append(h.bodies, e)
			h.later(func(t *settings.WebWorkerTx) {
				b, _ := base64.StdEncoding.DecodeString(body)
				t.PutEntry(id, row, b)
			})
		}
		return true
	}
	return nil
}

// mayHave reports whether p's embedder policy lets it have the cached answer e of
// another site, which was kept with where it is from.
func (p *Page) mayHave(e *cacheEntry) bool {
	if p.isolation.embedder == "" {
		return true
	}
	var m struct {
		O struct {
			From  string `json:"from"`
			Corp  string `json:"corp"`
			Creds bool   `json:"creds"`
		} `json:"o"`
	}
	_ = json.Unmarshal([]byte(e.meta), &m)
	u, err := url.Parse(m.O.From)
	if err != nil {
		return false
	}
	h := http.Header{}
	if m.O.Corp != "" {
		h.Set("Cross-Origin-Resource-Policy", m.O.Corp)
	}
	return fetch.CheckResource(h, u, p.origin, p.isolation.embedder, false, m.O.Creds) == nil
}
