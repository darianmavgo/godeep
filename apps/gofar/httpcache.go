package gofar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
)

// HTTP caching: gofar keeps every file it fetches (pages, images,
// scripts) in godeep.db's hash table (settings.HashCache), the way
// Chromium's HTTP cache keeps them in its disk cache. The logic is
// Chromium's (net/http/http_cache*, http_response_headers), written
// again here, not its code:
//
//   - The key is the URL without its #fragment and user:password.
//   - Fresh entries are used as they are; stale ones are asked for again
//     with If-None-Match / If-Modified-Since, and a 304 updates only the
//     stored headers. Without a validator a stale entry is fetched anew.
//   - Freshness: Cache-Control max-age, else Expires - Date, else 10% of
//     the time since Last-Modified (no cap, as Chromium), less Age.
//     no-cache and Pragma: no-cache keep the entry but always revalidate;
//     no-store and Vary: * keep nothing. s-maxage is a shared cache's,
//     not ours.
//   - Vary: the request headers it names are kept with the entry; an
//     entry asked for with other values is a miss.
//   - Least recently used goes first past MaxBytes (4 GiB), down to 95%
//     of it; an entry over an eighth of MaxBytes isn't kept.
//
// One thing Chromium doesn't do: with the network down, a stale entry is
// better than nothing, unless it says must-revalidate.

// CacheConfig is gofar's cache setting, kept in godeep.db as
// settings.ForPackage[CacheConfig](st, ConfigPackage), key "cache".
type CacheConfig struct {
	MaxBytes int64 `json:"max_bytes"` // evict least recently used past this; 0: DefaultCacheBytes
}

// ConfigPackage is the import path gofar's settings are kept under.
const ConfigPackage = "godeep/apps/gofar"

// DefaultCacheBytes is the cache's size without a CacheConfig (less on a
// FAT volume: settings.Store.MaxCacheFile).
const DefaultCacheBytes = 4 << 30

// oldCacheNS is the cache table namespace gofar used before the hash
// table; it is emptied once a process.
const oldCacheNS = "http"

// cacheMeta is what is kept with a cached body: Chromium's stored
// response info, what of it gofar uses.
type cacheMeta struct {
	ETag           string            `json:"etag,omitempty"`
	LastModified   string            `json:"last_modified,omitempty"`
	FreshUntil     time.Time         `json:"fresh_until"`
	ContentType    string            `json:"content_type,omitempty"`
	MustRevalidate bool              `json:"must_revalidate,omitempty"`
	Vary           map[string]string `json:"vary,omitempty"` // request header: its value
}

// policy is what a response's headers allow a private cache to do.
type policy struct {
	store          bool      // may be kept at all
	freshUntil     time.Time // used without asking until then (zero: always revalidate)
	mustRevalidate bool
}

// cachePolicy reads Cache-Control, Pragma, Expires, Date, Age, Vary and
// the validators of a response received at now.
func cachePolicy(status int, h http.Header, now time.Time) policy {
	if status != http.StatusOK && status != http.StatusNonAuthoritativeInfo {
		return policy{}
	}
	cc := parseCacheControl(h.Values("Cache-Control"))
	if _, ok := cc["no-store"]; ok {
		return policy{}
	}
	if strings.TrimSpace(h.Get("Vary")) == "*" {
		return policy{}
	}
	p := policy{store: true}
	_, p.mustRevalidate = cc["must-revalidate"]
	if _, ok := cc["no-cache"]; ok {
		return p // keep it, but always revalidate
	}
	if len(cc) == 0 && strings.Contains(strings.ToLower(h.Get("Pragma")), "no-cache") {
		return p
	}
	date := now
	if d, err := http.ParseTime(h.Get("Date")); err == nil {
		date = d
	}
	age := time.Duration(0)
	if a, err := strconv.Atoi(h.Get("Age")); err == nil && a > 0 {
		age = time.Duration(a) * time.Second
	}
	if v, ok := cc["max-age"]; ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			p.freshUntil = now.Add(time.Duration(n)*time.Second - age)
		}
		return p
	}
	if e := h.Get("Expires"); e != "" {
		if t, err := http.ParseTime(e); err == nil {
			p.freshUntil = now.Add(t.Sub(date) - age)
		}
		return p // an invalid Expires means already expired
	}
	if lm, err := http.ParseTime(h.Get("Last-Modified")); err == nil && lm.Before(date) {
		p.freshUntil = now.Add(date.Sub(lm)/10 - age)
	}
	return p
}

// parseCacheControl splits Cache-Control directives: lower-case names,
// unquoted values ("" for a bare directive).
func parseCacheControl(vals []string) map[string]string {
	cc := map[string]string{}
	for _, v := range vals {
		for _, d := range strings.Split(v, ",") {
			name, val, _ := strings.Cut(strings.TrimSpace(d), "=")
			if name == "" {
				continue
			}
			cc[strings.ToLower(name)] = strings.Trim(strings.TrimSpace(val), `"`)
		}
	}
	return cc
}

// cacheKey is u without its fragment and user:password (Chromium's
// cache key, less the network isolation part: godeep has one profile).
func cacheKey(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	p.Fragment, p.RawFragment, p.User = "", "", nil
	return p.String()
}

// varyOf is the request's values of the headers resp varies on.
func varyOf(resp http.Header, req http.Header) map[string]string {
	var names []string
	for _, v := range resp.Values("Vary") {
		for _, n := range strings.Split(v, ",") {
			if n = http.CanonicalHeaderKey(strings.TrimSpace(n)); n != "" {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	m := map[string]string{}
	for _, n := range names {
		m[n] = req.Get(n)
	}
	return m
}

// varyMatches: the stored entry was asked for with req's values.
func varyMatches(m cacheMeta, req http.Header) bool {
	for n, v := range m.Vary {
		if req.Get(n) != v {
			return false
		}
	}
	return true
}

// CachedFetch is a fetch function for Open that keeps responses in st's
// hash table. client does the fetching (its Transport decides how to
// reach the network); ua is the User-Agent; limit caps a body.
func CachedFetch(st *settings.Store, client *http.Client, ua string, limit int64) func(ctx context.Context, u string) ([]byte, error) {
	cache := st.Hash()
	_ = st.Cache(oldCacheNS).Clear(context.Background()) // what the cache table held before
	return func(ctx context.Context, u string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", ua)
		key := cacheKey(u)

		e, have, err := cache.Get(ctx, key)
		if err != nil {
			have = false // a broken cache must not break browsing
		}
		var m cacheMeta
		if have && (json.Unmarshal(e.Meta, &m) != nil || !varyMatches(m, req.Header)) {
			have = false
		}
		now := time.Now()
		if have && now.Before(m.FreshUntil) {
			return e.Value, nil
		}
		if have {
			if m.ETag != "" {
				req.Header.Set("If-None-Match", m.ETag)
			}
			if m.LastModified != "" {
				req.Header.Set("If-Modified-Since", m.LastModified)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			if have && !m.MustRevalidate && ctx.Err() == nil {
				return e.Value, nil // offline: the stale copy
			}
			return nil, err
		}
		defer resp.Body.Close()
		if have && resp.StatusCode == http.StatusNotModified {
			// The 304's headers update the stored ones; the body stays.
			if p := cachePolicy(http.StatusOK, mergeHeaders(m, resp.Header), now); p.store {
				m.FreshUntil, m.MustRevalidate = p.freshUntil, p.mustRevalidate
				if et := resp.Header.Get("ETag"); et != "" {
					m.ETag = et
				}
				if lm := resp.Header.Get("Last-Modified"); lm != "" {
					m.LastModified = lm
				}
				_, _ = cache.SetMeta(ctx, key, m)
			}
			return e.Value, nil
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > limit {
			return body[:limit], nil // truncated: shown, never cached
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNonAuthoritativeInfo {
			if resp.StatusCode >= 400 {
				return body, fmt.Errorf("gofar: %s: %s", u, resp.Status)
			}
			return body, nil
		}
		p := cachePolicy(resp.StatusCode, resp.Header, now)
		meta := cacheMeta{
			ETag:           resp.Header.Get("ETag"),
			LastModified:   resp.Header.Get("Last-Modified"),
			FreshUntil:     p.freshUntil,
			ContentType:    resp.Header.Get("Content-Type"),
			MustRevalidate: p.mustRevalidate,
			Vary:           varyOf(resp.Header, req.Header),
		}
		// Not worth keeping: never fresh and nothing to revalidate with.
		useless := !p.freshUntil.After(now) && meta.ETag == "" && meta.LastModified == ""
		high := cacheBytes(ctx, st)
		if p.store && !useless && int64(len(body)) <= high/8 {
			if tot, err := cache.Put(ctx, key, body, meta); err == nil && tot.Bytes > high {
				_, _ = cache.Evict(ctx, high, high-high/20)
			}
		} else if have {
			_ = cache.Delete(ctx, key) // the old entry is no good either
		}
		return body, nil
	}
}

// mergeHeaders is a 304's headers over what was stored, for its freshness.
func mergeHeaders(m cacheMeta, h http.Header) http.Header {
	out := h.Clone()
	if out.Get("Last-Modified") == "" && m.LastModified != "" {
		out.Set("Last-Modified", m.LastModified)
	}
	return out
}

// cacheBytes is the configured cache size, within what the volume allows.
func cacheBytes(ctx context.Context, st *settings.Store) int64 {
	want := int64(DefaultCacheBytes)
	if cfg, ok, err := settings.ForPackage[CacheConfig](st, ConfigPackage).Get(ctx, "cache"); err == nil && ok && cfg.MaxBytes > 0 {
		want = cfg.MaxBytes
	}
	return st.MaxCacheFile(want)
}
