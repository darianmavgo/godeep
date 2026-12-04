package gofar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
)

// HTTP caching: gofar keeps what it fetched in godeep.db's cache table
// (namespace CacheNS, key: the URL), like every godeep app keeps its
// files, and revalidates it the way RFC 9111 describes for a private
// cache: fresh entries are used as they are, stale ones are asked for
// again with If-None-Match / If-Modified-Since, and when the network is
// down a stale copy is better than nothing.

// CacheNS is gofar's namespace in the cache table.
const CacheNS = "http"

// CacheConfig is gofar's cache setting, kept in godeep.db as
// settings.ForPackage[CacheConfig](st, ConfigPackage), key "cache".
type CacheConfig struct {
	MaxBytes int64 `json:"max_bytes"` // evict least recently used past this; 0: DefaultCacheBytes
}

// ConfigPackage is the import path gofar's settings are kept under.
const ConfigPackage = "godeep/apps/gofar"

// DefaultCacheBytes is the cache's size without a CacheConfig.
const DefaultCacheBytes = 256 << 20

// cacheMeta is what is kept with a cached body.
type cacheMeta struct {
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"last_modified,omitempty"`
	FreshUntil   time.Time `json:"fresh_until"`
	ContentType  string    `json:"content_type,omitempty"`
}

// policy is what a response's headers allow a private cache to do.
type policy struct {
	store      bool      // may be kept at all
	freshUntil time.Time // used without asking until then (zero: always revalidate)
}

// cachePolicy reads Cache-Control, Expires, Date and the validators of a
// response received at now. Heuristic freshness (RFC 9111 4.2.2): 10% of
// the time since Last-Modified, at most a day.
func cachePolicy(status int, h http.Header, now time.Time) policy {
	if status != http.StatusOK {
		return policy{}
	}
	cc := parseCacheControl(h.Values("Cache-Control"))
	if _, ok := cc["no-store"]; ok {
		return policy{}
	}
	p := policy{store: true}
	if _, ok := cc["no-cache"]; ok {
		return p // keep it, but always revalidate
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
		f := date.Sub(lm) / 10
		f = min(f, 24*time.Hour)
		p.freshUntil = now.Add(f - age)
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

// CachedFetch is a fetch function for Open that keeps responses in
// st's cache table. client does the fetching (its Transport decides how
// to reach the network); ua is the User-Agent; limit caps a body.
func CachedFetch(st *settings.Store, client *http.Client, ua string, limit int64) func(ctx context.Context, u string) ([]byte, error) {
	cache := st.Cache(CacheNS)
	return func(ctx context.Context, u string) ([]byte, error) {
		e, have, err := cache.Get(ctx, u)
		if err != nil {
			have = false // a broken cache must not break browsing
		}
		var m cacheMeta
		if have && json.Unmarshal(e.Meta, &m) != nil {
			have = false
		}
		now := time.Now()
		if have && now.Before(m.FreshUntil) {
			return e.Value, nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", ua)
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
			if have && ctx.Err() == nil {
				return e.Value, nil // offline: the stale copy
			}
			return nil, err
		}
		defer resp.Body.Close()
		if have && resp.StatusCode == http.StatusNotModified {
			// RFC 9111 4.3.4: the 304's headers update the stored ones
			if p := cachePolicy(http.StatusOK, mergeHeaders(m, resp.Header), now); p.store {
				m.FreshUntil = p.freshUntil
				cache.Put(ctx, u, e.Value, m)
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
		if resp.StatusCode != http.StatusOK {
			if resp.StatusCode >= 400 {
				return body, fmt.Errorf("gofar: %s: %s", u, resp.Status)
			}
			return body, nil
		}
		if p := cachePolicy(resp.StatusCode, resp.Header, now); p.store {
			meta := cacheMeta{
				ETag:         resp.Header.Get("ETag"),
				LastModified: resp.Header.Get("Last-Modified"),
				FreshUntil:   p.freshUntil,
				ContentType:  resp.Header.Get("Content-Type"),
			}
			if cache.Put(ctx, u, body, meta) == nil {
				cache.Prune(ctx, cacheBytes(ctx, st))
			}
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

// cacheBytes is the configured cache size.
func cacheBytes(ctx context.Context, st *settings.Store) int64 {
	cfg, ok, err := settings.ForPackage[CacheConfig](st, ConfigPackage).Get(ctx, "cache")
	if err != nil || !ok || cfg.MaxBytes <= 0 {
		return DefaultCacheBytes
	}
	return cfg.MaxBytes
}
