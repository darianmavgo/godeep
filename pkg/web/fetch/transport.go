package fetch

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

const (
	transportBufSize   = 64 << 10 // 64 KiB read/write buffers (vs Go's 4 KiB default)
	dnsCacheTTL        = 5 * time.Minute
	preconnectCooldown = 60 * time.Second
	defaultAcceptEnc   = "gzip, deflate, br, zstd" // Chromium's exact value
)

type dnsEntry struct {
	addrs   []string
	expires time.Time
}

type dnsCache struct {
	mu      sync.RWMutex
	entries map[string]dnsEntry
}

func newDNSCache() *dnsCache {
	return &dnsCache{entries: make(map[string]dnsEntry, 64)}
}

func (c *dnsCache) lookup(ctx context.Context, host string) ([]string, error) {
	now := time.Now()
	c.mu.RLock()
	e, ok := c.entries[host]
	c.mu.RUnlock()
	if ok && now.Before(e.expires) && len(e.addrs) > 0 {
		return e.addrs, nil
	}
	addrs, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) > 0 {
		c.mu.Lock()
		if len(c.entries) > 256 {
			for k, v := range c.entries {
				if now.After(v.expires) {
					delete(c.entries, k)
				}
			}
		}
		c.entries[host] = dnsEntry{addrs: addrs, expires: now.Add(dnsCacheTTL)}
		c.mu.Unlock()
	}
	return addrs, nil
}

// cachedDialContext wraps net.Dialer with an in-memory 5-minute DNS cache so
// parallel subresource connections to CDN hosts skip repeat DNS lookups.
func cachedDialContext(cache *dnsCache) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout:   4 * time.Minute, // as Chromium
		KeepAlive: 30 * time.Second,
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || net.ParseIP(host) != nil {
			return dialer.DialContext(ctx, network, addr)
		}
		addrs, err := cache.lookup(ctx, host)
		if err != nil || len(addrs) == 0 {
			return dialer.DialContext(ctx, network, addr)
		}
		var lastErr error
		for _, ip := range addrs {
			conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip, port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		return nil, lastErr
	}
}

type readCloserWrap struct {
	io.Reader
	closers []io.Closer
}

func (r *readCloserWrap) Close() error {
	var first error
	for _, c := range r.closers {
		if c != nil {
			if err := c.Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

// decompressResponse transparently decodes gzip, br (Brotli), and zstd
// response bodies when we requested Accept-Encoding ourselves, matching
// net/http's behavior of removing Content-Encoding and Content-Length.
func decompressResponse(resp *http.Response) error {
	if resp == nil || resp.Body == nil {
		return nil
	}
	enc := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	if enc == "" || enc == "identity" {
		return nil
	}
	orig := resp.Body
	switch enc {
	case "gzip":
		gr, err := gzip.NewReader(orig)
		if err != nil {
			return err
		}
		resp.Body = &readCloserWrap{Reader: gr, closers: []io.Closer{gr, orig}}
	case "deflate":
		// HTTP "deflate" is zlib (RFC 1950); some servers send raw RFC 1951.
		br := bufio.NewReader(orig)
		var dr io.ReadCloser
		if hdr, _ := br.Peek(2); isZlibHeader(hdr) {
			zr, err := zlib.NewReader(br)
			if err != nil {
				return err
			}
			dr = zr
		} else {
			dr = flate.NewReader(br)
		}
		resp.Body = &readCloserWrap{Reader: dr, closers: []io.Closer{dr, orig}}
	case "br":
		resp.Body = &readCloserWrap{Reader: brotli.NewReader(orig), closers: []io.Closer{orig}}
	case "zstd":
		zr, err := zstd.NewReader(orig)
		if err != nil {
			return err
		}
		resp.Body = &readCloserWrap{Reader: zr, closers: []io.Closer{closerFunc(func() error { zr.Close(); return nil }), orig}}
	default:
		return nil
	}
	resp.Header.Del("Content-Encoding")
	resp.Header.Del("Content-Length")
	resp.ContentLength = -1
	resp.Uncompressed = true
	return nil
}

type closerFunc func() error

func (fn closerFunc) Close() error { return fn() }

// again is a copy of r to send, with its whole body.
func again(r *http.Request) (*http.Request, error) {
	c := r.Clone(r.Context())
	if r.Body == nil || r.Body == http.NoBody {
		return c, nil
	}
	if r.GetBody == nil {
		return nil, errors.New("the body can be sent only once")
	}
	var err error
	c.Body, err = r.GetBody()
	return c, err
}

// sendAgain sends r, and once more if the connection breaks before anything is
// answered: like Chromium, whatever the method is if the connection was in use
// before, as the other side may have closed it just then.
func sendAgain(rt http.RoundTripper, r *http.Request) (*http.Response, error) {
	var reused, answered atomic.Bool
	ctx := httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{
		GotConn:              func(c httptrace.GotConnInfo) { reused.Store(c.Reused) },
		GotFirstResponseByte: func() { answered.Store(true) },
	})
	resp, err := rt.RoundTrip(r.WithContext(ctx))
	if err == nil || r.Context().Err() != nil || !isRetryableIdleErr(err) {
		return resp, err
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && (!reused.Load() || answered.Load()) {
		return resp, err
	}
	c, berr := again(r)
	if berr != nil {
		return resp, err
	}
	return rt.RoundTrip(c)
}

// isRetryableIdleErr reports whether err is a transient stale keep-alive
// socket drop safe to retry once on idempotent GET/HEAD requests.
func isRetryableIdleErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection reset by peer") ||
		strings.Contains(msg, "forcibly closed") || // Windows says it so
		strings.Contains(msg, "connection was aborted") ||
		strings.Contains(msg, "client connection lost") || // HTTP/2's ping
		strings.Contains(msg, "server closed idle connection") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "use of closed network connection")
}

// Preconnect warms up DNS + TCP + TLS/HTTP2 connections for the given origins
// (e.g. from HTML <link rel="preconnect">). Safe to call concurrently; each
// origin is warmed at most once per preconnectCooldown.
func (f *Fetcher) Preconnect(ctx context.Context, rawURLs []string, spawn func(func(context.Context))) {
	if f == nil || len(rawURLs) == 0 {
		return
	}
	cli := f.client()
	now := time.Now()
	var todo []string
	f.preconnMu.Lock()
	if f.preconnSeen == nil {
		f.preconnSeen = make(map[string]time.Time, 16)
	}
	for _, raw := range rawURLs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		origin := u.Scheme + "://" + u.Host
		if exp, ok := f.preconnSeen[origin]; ok && now.Before(exp) {
			continue
		}
		f.preconnSeen[origin] = now.Add(preconnectCooldown)
		todo = append(todo, origin+"/")
		if len(todo) >= 6 {
			break
		}
	}
	f.preconnMu.Unlock()

	if len(todo) == 0 {
		return
	}
	run := func(target string) {
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(pctx, http.MethodHead, target, nil)
		if err != nil {
			return
		}
		resp, err := cli.Do(req)
		if err == nil && resp != nil && resp.Body != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
	}
	for _, target := range todo {
		t := target
		if spawn != nil {
			spawn(func(context.Context) { run(t) })
		} else {
			go run(t)
		}
	}
}

// isZlibHeader reports whether hdr starts an RFC 1950 zlib stream (CM 8 and
// a valid FCHECK), as opposed to a raw RFC 1951 deflate stream.
func isZlibHeader(hdr []byte) bool {
	return len(hdr) == 2 && hdr[0]&0x0f == 8 && hdr[0]>>4 <= 7 && (uint16(hdr[0])<<8|uint16(hdr[1]))%31 == 0
}
