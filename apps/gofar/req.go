package gofar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/imroc/req/v3"

	"godeep/pkg/settings"
)

// DefaultMaxBytes is the default response body cap when RequestOptions.MaxBytes is 0.
const DefaultMaxBytes int64 = 16 << 20

// RequestOptions configures GoFar's imroc/req HTTP client and requests.
type RequestOptions struct {
	Method      string
	Headers     [][2]string
	Body        string
	UserAgent   string
	Impersonate string // "", "chrome" (default), "firefox", "safari", "none"
	Timeout     time.Duration
	Insecure    bool
	HTTP3       bool
	NoCache     bool
	MaxBytes    int64
	Dial        func(ctx context.Context, network, addr string) (net.Conn, error)
	Now         func() time.Time
	DumpTo      io.Writer
}

func (o RequestOptions) method() string {
	if m := strings.TrimSpace(o.Method); m != "" {
		return strings.ToUpper(m)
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

// NewReqClient constructs an imroc/req/v3 Client configured for GoFar,
// supporting browser TLS/HTTP2 impersonation, custom cap.Net dialing, and
// godeep's TLS wall clock.
func NewReqClient(opts RequestOptions) *req.Client {
	c := req.C().
		SetTimeout(opts.timeout()).
		DisableAutoReadResponse()

	switch strings.ToLower(strings.TrimSpace(opts.Impersonate)) {
	case "", "chrome":
		c.ImpersonateChrome()
	case "firefox":
		c.ImpersonateFirefox()
	case "safari":
		c.ImpersonateSafari()
	case "none", "off":
		// Plain Go TLS / HTTP headers.
	default:
		c.ImpersonateChrome()
	}
	// imroc/req's ImpersonateChrome/Firefox/Safari presets stamp
	// Accept-Language: zh-CN,zh;q=0.9 by default. Override to English so
	// sites like accounts.google.com don't serve Simplified Chinese.
	c.SetCommonHeader("Accept-Language", "en-US,en;q=0.9")

	if opts.UserAgent != "" {
		c.SetUserAgent(opts.UserAgent)
	}
	if opts.Dial != nil {
		c.SetDial(opts.Dial)
	}
	if opts.Now != nil {
		c.GetTLSClientConfig().Time = opts.Now
	}
	if opts.Insecure {
		c.EnableInsecureSkipVerify()
	}
	if opts.HTTP3 {
		c.EnableHTTP3()
	}
	if opts.DumpTo != nil {
		c.EnableDumpAllTo(opts.DumpTo)
	}
	return c
}

// ReqDo executes a single HTTP request with imroc/req and returns the HTTP
// response metadata alongside the bounded response body.
func ReqDo(ctx context.Context, c *req.Client, opts RequestOptions, u string) (*http.Response, []byte, error) {
	if c == nil {
		c = NewReqClient(opts)
	}
	r := c.R().SetContext(ctx)
	for _, h := range opts.Headers {
		r.SetHeader(h[0], h[1])
	}
	if opts.Body != "" {
		r.SetBodyString(opts.Body)
	}
	resp, err := r.Send(opts.method(), u)
	if err != nil {
		return nil, nil, err
	}
	if resp.Response == nil {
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
			return resp.Response, nil, err
		}
		if int64(len(body)) > limit {
			body = body[:limit]
		}
	}
	return resp.Response, body, nil
}

// ReqFetch returns a fetch function backed by imroc/req without caching.
func ReqFetch(c *req.Client, opts RequestOptions) func(ctx context.Context, u string) ([]byte, error) {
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

// CachedReqFetch is the imroc/req counterpart of CachedFetch: GET requests
// without a body or NoCache use st's Chromium-style HTTP cache in godeep.db
// (freshness, ETag/Last-Modified 304 revalidation, Vary, offline stale
// fallback), while all network calls go through imroc/req.
func CachedReqFetch(st *settings.Store, c *req.Client, opts RequestOptions) func(ctx context.Context, u string) ([]byte, error) {
	if c == nil {
		c = NewReqClient(opts)
	}
	if st == nil || opts.NoCache || opts.method() != http.MethodGet || opts.Body != "" {
		return ReqFetch(c, opts)
	}
	cache := st.Hash()
	_ = st.Cache(oldCacheNS).Clear(context.Background())
	limit := opts.limit()
	baseHeaders := effectiveReqHeaders(c, opts)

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

		r := c.R().SetContext(ctx)
		for _, h := range opts.Headers {
			r.SetHeader(h[0], h[1])
		}
		if have {
			if m.ETag != "" {
				r.SetHeader("If-None-Match", m.ETag)
			}
			if m.LastModified != "" {
				r.SetHeader("If-Modified-Since", m.LastModified)
			}
		}

		resp, err := r.Get(u)
		if err != nil {
			if have && !m.MustRevalidate && ctx.Err() == nil {
				return e.Value, nil // offline: serve stale copy
			}
			return nil, err
		}
		if resp.Response == nil {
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

func effectiveReqHeaders(c *req.Client, opts RequestOptions) http.Header {
	h := make(http.Header)
	if c != nil && c.Headers != nil {
		for k, vals := range c.Headers {
			cp := make([]string, len(vals))
			copy(cp, vals)
			h[http.CanonicalHeaderKey(k)] = cp
		}
	}
	if opts.UserAgent != "" {
		h.Set("User-Agent", opts.UserAgent)
	}
	for _, kv := range opts.Headers {
		h.Set(kv[0], kv[1])
	}
	return h
}
