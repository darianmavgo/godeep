package devtools

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"

	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
)

// CacheStorage is the caches of a site
// (blink/renderer/modules/cache_storage/inspector_cache_storage_agent.cc).

func init() { Register("CacheStorage", newCacheStorage) }

type cacheStorage struct{ s *Session }

func newCacheStorage(s *Session) Part {
	t := &cacheStorage{s}
	return Part{Commands: Commands{
		"requestCacheNames":     t.names,
		"requestEntries":        t.entries,
		"requestCachedResponse": t.body,
		"deleteCache":           t.deleteCache,
		"deleteEntry":           t.deleteEntry,
	}}
}

type cacheHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func cacheHeaders(l [][2]string) []cacheHeader {
	out := []cacheHeader{}
	for _, h := range l {
		out = append(out, cacheHeader{h[0], h[1]})
	}
	return out
}

var cachedTypes = map[string]string{"opaque": "opaqueResponse", "opaqueredirect": "opaqueRedirect"}

func trusted(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && cookies.Trusted(u)
}

// pageOfKey is the page, of the tab or in one of its frames, with a storage key.
func (t *cacheStorage) pageOfKey(key string) (*content.Page, error) {
	if t.s.page != nil {
		for _, p := range t.s.page.Tree() {
			if p.StorageKey() == key {
				return p, nil
			}
		}
	}
	return nil, invalid("No frame found for given storage key")
}

func (t *cacheStorage) names(c *Call) (any, error) {
	var in struct {
		SecurityOrigin *string `json:"securityOrigin"`
		StorageKey     *string `json:"storageKey"`
		StorageBucket  *struct {
			StorageKey string  `json:"storageKey"`
			Name       *string `json:"name,omitempty"`
		} `json:"storageBucket"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n := 0
	for _, has := range []bool{in.SecurityOrigin != nil, in.StorageKey != nil, in.StorageBucket != nil} {
		if has {
			n++
		}
	}
	if n != 1 {
		return nil, invalid("At least and at most one of security_origin, storage_key, storage_bucket must be specified")
	}
	caches := []any{}
	var key, origin string
	if in.SecurityOrigin != nil {
		if origin = *in.SecurityOrigin; !trusted(origin) {
			return map[string]any{"caches": caches}, nil
		}
		key = content.SerializedKey(origin)
	} else {
		if in.StorageKey != nil {
			key = *in.StorageKey
		} else {
			key = in.StorageBucket.StorageKey
		}
		if !isKey(key) {
			return nil, invalid("Not able to deserialize storage key")
		}
		origin = content.OriginOf(key)
	}
	p, err := t.pageOfKey(key)
	if err != nil {
		return nil, err
	}
	if in.StorageBucket != nil && in.StorageBucket.Name != nil {
		return nil, errors.New("Couldn't retrieve bucket") // there are none with a name
	}
	for _, name := range p.CacheNames() {
		m := map[string]any{"cacheId": key + "|" + name, "securityOrigin": origin, "storageKey": key, "cacheName": name}
		if in.StorageBucket != nil {
			m["storageBucket"] = in.StorageBucket
		}
		caches = append(caches, m)
	}
	return map[string]any{"caches": caches}, nil
}

// cache finds the cache with an id: its page and its name.
func (t *cacheStorage) cache(id string) (*content.Page, string, error) {
	l := strings.Split(id, "|")
	if len(l) != 2 && len(l) != 3 {
		return nil, "", errors.New("Invalid cache id")
	}
	if !isKey(l[0]) {
		return nil, "", errors.New("Not able to deserialize storage key")
	}
	if !trusted(content.OriginOf(l[0])) {
		return nil, "", errors.New("Only secure origins are allowed (see: https://goo.gl/Y0ZkNV).")
	}
	p, err := t.pageOfKey(l[0])
	if err == nil && len(l) == 3 {
		err = errors.New("Couldn't retrieve bucket")
	}
	return p, l[len(l)-1], err
}

func (t *cacheStorage) entries(c *Call) (any, error) {
	var in struct {
		CacheID    string `json:"cacheId"`
		SkipCount  int    `json:"skipCount"`
		PageSize   *int   `json:"pageSize"`
		PathFilter string `json:"pathFilter"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.SkipCount < 0 {
		return nil, invalid("skipCount must be non-negative")
	}
	p, name, err := t.cache(in.CacheID)
	if err != nil {
		return nil, err
	}
	l, _ := p.CacheEntries(name)
	if in.PathFilter != "" {
		l = slices.DeleteFunc(l, func(e content.CachedEntry) bool {
			u, err := url.Parse(e.URL)
			return err != nil || !strings.Contains(strings.ToLower(u.EscapedPath()), strings.ToLower(in.PathFilter))
		})
	}
	slices.SortStableFunc(l, func(a, b content.CachedEntry) int {
		return slices.CompareFunc(utf16.Encode([]rune(a.URL)), utf16.Encode([]rune(b.URL)), cmp.Compare[uint16])
	})
	n := len(l)
	l = l[min(in.SkipCount, n):]
	if in.PageSize != nil && *in.PageSize >= 0 {
		l = l[:min(*in.PageSize, len(l))]
	}
	shown := []any{}
	for _, e := range l {
		kind := e.Type
		if as := cachedTypes[kind]; as != "" {
			kind = as
		}
		shown = append(shown, map[string]any{
			"requestURL": e.URL, "requestMethod": "GET", "requestHeaders": cacheHeaders(e.Asked), "responseTime": float64(e.Time) / 1000,
			"responseStatus": e.Status, "responseStatusText": e.Text, "responseType": kind, "responseHeaders": cacheHeaders(e.Headers),
		})
	}
	return map[string]any{"cacheDataEntries": shown, "returnCount": n}, nil
}

func (t *cacheStorage) body(c *Call) (any, error) {
	var in struct {
		CacheID        string        `json:"cacheId"`
		RequestURL     string        `json:"requestURL"`
		RequestHeaders []cacheHeader `json:"requestHeaders"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, name, err := t.cache(in.CacheID)
	if err != nil {
		return nil, err
	}
	var headers [][2]string
	for _, h := range in.RequestHeaders {
		headers = append(headers, [2]string{h.Name, h.Value})
	}
	b, ok := p.CachedBody(name, in.RequestURL, headers)
	if !ok {
		why := "not found."
		if !slices.Contains(p.CacheNames(), name) {
			why = "cache not found."
		}
		return nil, errors.New("Unable to read cached response: " + why)
	}
	return map[string]any{"response": map[string]any{"body": b}}, nil
}

func (t *cacheStorage) deleteCache(c *Call) (any, error) {
	var in struct {
		CacheID string `json:"cacheId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, name, err := t.cache(in.CacheID)
	if err != nil {
		return nil, err
	}
	if !p.DropCache(name) {
		return nil, errors.New("Error requesting cache names: not found.")
	}
	return nil, nil
}

func (t *cacheStorage) deleteEntry(c *Call) (any, error) {
	var in struct {
		CacheID string `json:"cacheId"`
		Request string `json:"request"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p, name, err := t.cache(in.CacheID)
	if err != nil {
		return nil, err
	}
	if !p.DropCached(name, in.Request) {
		return nil, errors.New("Error deleting cache entry: not found.")
	}
	return nil, nil
}
