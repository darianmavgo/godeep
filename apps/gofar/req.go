package gofar

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// DefaultMaxBytes is the default response body cap when RequestOptions.MaxBytes is 0.
const DefaultMaxBytes int64 = 16 << 20

// RequestOptions configures GoFar's stdlib net/http client and requests.
type RequestOptions struct {
	Method      string
	Headers     [][2]string
	Body        string
	Impersonate string // "", "chrome", "firefox", "safari", "none"
	UserAgent   string
	HTTP3       bool
	Insecure    bool
	NoCache     bool
	Timeout     time.Duration
	MaxBytes    int64
	DumpTo      io.Writer
	Dial        func(ctx context.Context, network, addr string) (net.Conn, error)
	Now         func() time.Time
}

func (o RequestOptions) method() string {
	if o.Method != "" {
		return strings.ToUpper(o.Method)
	}
	if o.Body != "" {
		return http.MethodPost
	}
	return http.MethodGet
}

func (o RequestOptions) limit() int64 {
	if o.MaxBytes > 0 {
		return o.MaxBytes
	}
	return DefaultMaxBytes
}

func (o RequestOptions) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return 20 * time.Second
}

func (o RequestOptions) effectiveUA() string {
	if o.UserAgent != "" {
		return o.UserAgent
	}
	switch strings.ToLower(strings.TrimSpace(o.Impersonate)) {
	case "", "chrome":
		return fetch.ResolveUserAgent("chrome")
	case "firefox":
		return fetch.ResolveUserAgent("firefox")
	case "safari":
		return fetch.ResolveUserAgent("safari")
	case "none", "off":
		return fetch.DefaultUserAgent
	default:
		return fetch.ResolveUserAgent("chrome")
	}
}

type gofarTransport struct {
	base   http.RoundTripper
	ua     string
	dumpTo io.Writer
}

func (t *gofarTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	if r2.Header.Get("User-Agent") == "" && t.ua != "" {
		r2.Header.Set("User-Agent", t.ua)
	}
	if r2.Header.Get("Accept-Language") == "" {
		r2.Header.Set("Accept-Language", "en-US,en;q=0.9")
	}
	if t.dumpTo != nil {
		if b, err := httputil.DumpRequestOut(r2, false); err == nil {
			_, _ = t.dumpTo.Write(b)
		}
	}
	resp, err := t.base.RoundTrip(r2)
	if err == nil && resp != nil && t.dumpTo != nil {
		if b, derr := httputil.DumpResponse(resp, false); derr == nil {
			_, _ = t.dumpTo.Write(b)
		}
	}
	return resp, err
}

// NewReqClient constructs a stdlib net/http Client configured for GoFar,
// supporting high-concurrency HTTP/2 pooling, custom cap.Net dialing,
// godeep's TLS wall clock, and English Accept-Language defaults.
func NewReqClient(opts RequestOptions) *http.Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   16,
		MaxConnsPerHost:       16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ReadBufferSize:        64 << 10,
		WriteBufferSize:       64 << 10,
		ForceAttemptHTTP2:     true,
	}
	if opts.Dial != nil {
		tr.DialContext = opts.Dial
	}
	if opts.Now != nil || opts.Insecure {
		tr.TLSClientConfig = &tls.Config{
			Time:               opts.Now,
			InsecureSkipVerify: opts.Insecure,
		}
	}
	return &http.Client{
		Timeout: opts.timeout(),
		Transport: &gofarTransport{
			base:   tr,
			ua:     opts.effectiveUA(),
			dumpTo: opts.DumpTo,
		},
	}
}

// ReqDo executes a single HTTP request with stdlib net/http and returns the
// HTTP response metadata alongside the bounded response body.
func ReqDo(ctx context.Context, c *http.Client, opts RequestOptions, u string) (*http.Response, []byte, error) {
	if c == nil {
		c = NewReqClient(opts)
	}
	var bodyReader io.Reader
	if opts.Body != "" {
		bodyReader = strings.NewReader(opts.Body)
	}
	req, err := http.NewRequestWithContext(ctx, opts.method(), u, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	for _, h := range opts.Headers {
		req.Header.Set(h[0], h[1])
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	if resp == nil {
		return nil, nil, errors.New("gofar: empty HTTP response")
	}
	if resp.Body != nil {
		defer resp.Body.Close()
	}
	limit := opts.limit()
	var body []byte
	if resp.Body != nil {
		body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return resp, nil, err
		}
		if int64(len(body)) > limit {
			body = body[:limit]
		}
	}
	return resp, body, nil
}

// ReqFetch returns a fetch function backed by stdlib net/http without caching.
func ReqFetch(c *http.Client, opts RequestOptions) func(ctx context.Context, u string) ([]byte, error) {
	if c == nil {
		c = NewReqClient(opts)
	}
	return func(ctx context.Context, u string) ([]byte, error) {
		resp, body, err := ReqDo(ctx, c, opts, u)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode >= 400 {
			return body, fmt.Errorf("gofar: %s: %s", u, resp.Status)
		}
		return body, nil
	}
}

// CachedReqFetch is the HTTP-cached fetch backed by stdlib net/http and st's
// Chromium-style HTTP cache in godeep.db (freshness, ETag/Last-Modified 304
// revalidation, Vary, offline stale fallback).
func CachedReqFetch(st *settings.Store, c *http.Client, opts RequestOptions) func(ctx context.Context, u string) ([]byte, error) {
	if c == nil {
		c = NewReqClient(opts)
	}
	if st == nil || opts.NoCache || opts.method() != http.MethodGet || opts.Body != "" {
		return ReqFetch(c, opts)
	}
	cache := st.Hash()
	_ = st.Cache(oldCacheNS).Clear(context.Background())
	limit := opts.limit()
	baseHeaders := effectiveReqHeaders(opts)

	return func(ctx context.Context, u string) ([]byte, error) {
		key := cacheKey(u)
		e, have, err := cache.Get(ctx, key)
		if err != nil {
			have = false
		}
		var m cacheMeta
		if have && (json.Unmarshal(e.Meta, &m) != nil || !varyMatches(m, baseHeaders)) {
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
		for _, h := range opts.Headers {
			req.Header.Set(h[0], h[1])
		}
		if have {
			if m.ETag != "" {
				req.Header.Set("If-None-Match", m.ETag)
			}
			if m.LastModified != "" {
				req.Header.Set("If-Modified-Since", m.LastModified)
			}
		}

		resp, err := c.Do(req)
		if err != nil {
			if have && !m.MustRevalidate && ctx.Err() == nil {
				return e.Value, nil // offline: serve stale copy
			}
			return nil, err
		}
		if resp == nil {
			return nil, errors.New("gofar: empty HTTP response")
		}
		if resp.Body != nil {
			defer resp.Body.Close()
		}
		if have && resp.StatusCode == http.StatusNotModified {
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
		var body []byte
		if resp.Body != nil {
			body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
			if err != nil {
				return nil, err
			}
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
			Vary:           varyOf(resp.Header, baseHeaders),
		}
		useless := !p.freshUntil.After(now) && meta.ETag == "" && meta.LastModified == ""
		high := cacheBytes(ctx, st)
		if p.store && !useless && int64(len(body)) <= high/8 {
			if tot, err := cache.Put(ctx, key, body, meta); err == nil && tot.Bytes > high {
				_, _ = cache.Evict(ctx, high, high-high/20)
			}
		} else if have {
			_ = cache.Delete(ctx, key)
		}
		return body, nil
	}
}

func effectiveReqHeaders(opts RequestOptions) http.Header {
	h := make(http.Header)
	if ua := opts.effectiveUA(); ua != "" {
		h.Set("User-Agent", ua)
	}
	h.Set("Accept-Language", "en-US,en;q=0.9")
	for _, kv := range opts.Headers {
		h.Set(kv[0], kv[1])
	}
	return h
}
