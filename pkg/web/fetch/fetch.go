// Package fetch implements pure-Go HTTP(S) and VFS fetching with imroc/req/v3
// browser TLS/HTTP2 impersonation, cap.Net dialing, RFC 6265 CookieJar, and
// tracker blocking.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/imroc/req/v3"

	"godeep/pkg/web/cookies"
)

// MaxBody is the largest response body that will be kept.
const MaxBody = 32 << 20

// DefaultUserAgent identifies this engine when no impersonation preset is set.
const DefaultUserAgent = "GoFar/0.2 (pure Go)"

// Request describes an HTTP(S) request (GET, POST, PUT, PATCH, DELETE, etc.).
type Request struct {
	Method          string
	URL             string
	Header          http.Header
	Body            []byte
	OmitCredentials bool
	InitiatorOrigin string // page origin ("scheme://host") for JS fetch/subresources; empty for direct top-level nav
	Mode            string // "navigate", "cors", "same-origin", "no-cors" (empty defaults to "navigate")
	Dest            string // "document", "empty", "script", "style", "image", "iframe"
	// Referrer is the URL of the document (or style sheet) that asked for
	// this resource. Do sends it as Referer under Chromium's default policy,
	// strict-origin-when-cross-origin (ReferrerHeader), unless Header already
	// has a Referer.
	Referrer string
}

type reqMetaKey struct{}

type reqMeta struct {
	omitCredentials   bool
	initiatorOrigin   string
	isTopLevelNav     bool
	mode              string
	dest              string
	hasExplicitAccept bool
}

// Response is a fetched resource.
type Response struct {
	URL        string
	StatusCode int
	Header     http.Header
	Body       []byte
	FromCache  bool
}

// StatusError is returned for HTTP status codes >= 400. Body is still set.
type StatusError struct {
	URL    string
	Status int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("fetch %s: status %d", e.URL, e.Status)
}

// Fetcher performs HTTP(S) requests with uTLS browser impersonation, optional
// cap.Net dialing, and a persistent RFC 6265 cookie jar.
type Fetcher struct {
	Client        *req.Client
	wrappedClient *req.Client
	noCredClient  *req.Client
	clientMu      sync.Mutex
	Cookies       *cookies.CookieJar
	UserAgent     string
	Impersonate   string // "", "chrome", "firefox", "safari", "none"
	uaMu          sync.RWMutex
	Now           func() time.Time
	Dial          func(ctx context.Context, network, addr string) (net.Conn, error)
	ReadLocal     func(ctx context.Context, path string) ([]byte, error)
	BlockTrackers bool
	BlockedCount  atomic.Int64
	// DisableCache turns off the in-memory subresource cache and the
	// de-duplication of concurrent identical subresource GETs.
	DisableCache bool

	cacheOnce sync.Once
	respCache *lruCache
	flight    flightGroup
}

// New returns a Fetcher configured with Chrome uTLS impersonation, a 30s timeout,
// and an in-memory RFC 6265 cookie jar.
func New() *Fetcher {
	jar := cookies.NewCookieJar()
	f := &Fetcher{
		Cookies:     jar,
		Impersonate: "chrome",
		UserAgent:   ResolveUserAgent("chrome"),
	}
	f.Client = f.buildClient()
	f.wrappedClient = f.Client
	f.cache()
	return f
}

func (f *Fetcher) buildClient() *req.Client {
	c := req.C().
		SetTimeout(30 * time.Second).
		DisableAutoReadResponse()

	switch strings.ToLower(strings.TrimSpace(f.Impersonate)) {
	case "", "chrome":
		c.ImpersonateChrome()
	case "firefox":
		c.ImpersonateFirefox()
	case "safari":
		c.ImpersonateSafari()
	case "none", "off":
	default:
		c.ImpersonateChrome()
	}
	// imroc/req's ImpersonateChrome/Firefox/Safari presets default to
	// Accept-Language: zh-CN,zh;q=0.9, causing internationalized sites like
	// accounts.google.com to serve Chinese (which renders as missing-glyph
	// boxes without CJK fonts). Override to English by default.
	c.SetCommonHeader("Accept-Language", "en-US,en;q=0.9")

	// Pool tuning for parallel subresource loading: a page pulls dozens of
	// CSS/JS/image/font files from a handful of hosts at once.
	t := c.GetTransport()
	t.MaxIdleConns = 128
	t.MaxIdleConnsPerHost = 16
	t.MaxConnsPerHost = 16
	t.IdleConnTimeout = 90 * time.Second

	c.SetCookieJar(nil)
	t.WrapRoundTripFunc(f.wrapRoundTrip)
	if f.Dial != nil {
		c.SetDial(f.Dial)
	}
	if f.Now != nil {
		c.GetTLSClientConfig().Time = f.Now
	}
	return c
}

func (f *Fetcher) wrapRoundTrip(rt http.RoundTripper) req.HttpRoundTripFunc {
	return func(r *http.Request) (*http.Response, error) {
		meta, _ := r.Context().Value(reqMetaKey{}).(reqMeta)
		r2 := r.Clone(r.Context())

		var initU *url.URL
		if meta.initiatorOrigin != "" {
			initU, _ = url.Parse(meta.initiatorOrigin)
		}

		// Apply strict-origin-when-cross-origin Referer stripping on every hop
		// so OAuth ?code=...&state=... query strings never leak cross-origin.
		if rawRef := r2.Header.Get("Referer"); rawRef != "" {
			if refU, err := url.Parse(rawRef); err == nil {
				if stripped := StrictOriginWhenCrossOrigin(refU, r2.URL); stripped != "" {
					r2.Header.Set("Referer", stripped)
				} else {
					r2.Header.Del("Referer")
				}
			}
		}

		// Fix Sec-Fetch-* and Accept headers so JS fetch()/subresource calls
		// do not carry top-level navigation headers stamped by ImpersonateChrome().
		mode := strings.ToLower(strings.TrimSpace(meta.mode))
		if mode != "" && mode != "navigate" {
			r2.Header.Del("Sec-Fetch-User")
			r2.Header.Del("Upgrade-Insecure-Requests")
			r2.Header.Set("Sec-Fetch-Mode", mode)
			dest := strings.TrimSpace(meta.dest)
			if dest == "" {
				dest = "empty"
			}
			r2.Header.Set("Sec-Fetch-Dest", dest)
			if initU != nil {
				r2.Header.Set("Sec-Fetch-Site", fetchSiteValue(initU, r2.URL))
			} else {
				r2.Header.Set("Sec-Fetch-Site", "none")
			}
			if !meta.hasExplicitAccept {
				r2.Header.Set("Accept", "*/*")
			}
		} else {
			if mode == "navigate" {
				r2.Header.Set("Sec-Fetch-Mode", "navigate")
				dest := strings.TrimSpace(meta.dest)
				if dest == "" {
					dest = "document"
				}
				r2.Header.Set("Sec-Fetch-Dest", dest)
			}
			if initU != nil {
				r2.Header.Set("Sec-Fetch-Site", fetchSiteValue(initU, r2.URL))
			}
			// On 302/303 POST->GET navigation redirects, strip POST-only Origin and Content-Type.
			if r2.Method == http.MethodGet || r2.Method == http.MethodHead {
				r2.Header.Del("Origin")
				if r2.Body == nil {
					r2.Header.Del("Content-Type")
				}
			}
		}

		// Enforce RFC 6265bis SameSite on outbound cookies for every hop.
		f.clientMu.Lock()
		jar := f.Cookies
		f.clientMu.Unlock()
		if jar != nil && !meta.omitCredentials {
			sameSite := true
			if initU != nil {
				sameSite = SameSite(initU, r2.URL)
			}
			isTopNav := meta.isTopLevelNav || mode == "" || mode == "navigate"
			if cs := jar.CookiesForRequestMethod(r2.URL, sameSite, isTopNav, r2.Method); len(cs) > 0 {
				parts := make([]string, len(cs))
				for i, c := range cs {
					parts[i] = c.Name + "=" + c.Value
				}
				if existing := r2.Header.Get("Cookie"); existing != "" {
					r2.Header.Set("Cookie", existing+"; "+strings.Join(parts, "; "))
				} else {
					r2.Header.Set("Cookie", strings.Join(parts, "; "))
				}
			}
		}

		resp, err := rt.RoundTrip(r2)
		if err == nil && resp != nil && jar != nil && !meta.omitCredentials {
			if cs := resp.Cookies(); len(cs) > 0 {
				jar.SetCookies(r2.URL, cs)
			}
		}
		return resp, err
	}
}

func (f *Fetcher) client() *req.Client {
	f.clientMu.Lock()
	defer f.clientMu.Unlock()
	if f.Client == nil {
		f.Client = f.buildClient()
		f.wrappedClient = f.Client
	} else if f.wrappedClient != f.Client {
		f.Client.SetCookieJar(nil)
		f.Client.GetTransport().WrapRoundTripFunc(f.wrapRoundTrip)
		f.wrappedClient = f.Client
	}
	return f.Client
}

func (f *Fetcher) clientNoCred() *req.Client {
	f.clientMu.Lock()
	defer f.clientMu.Unlock()
	if f.noCredClient == nil {
		c := f.buildClient()
		c.SetCookieJar(nil)
		f.noCredClient = c
	}
	return f.noCredClient
}

// SetCookieJar attaches jar to Fetcher.Cookies.
func (f *Fetcher) SetCookieJar(jar *cookies.CookieJar) {
	if f == nil {
		return
	}
	f.clientMu.Lock()
	f.Cookies = jar
	f.clientMu.Unlock()
	// A new jar may be a different user: start the cache over.
	f.PurgeCache()
}

// GetUserAgent returns the effective User-Agent string reported to servers.
func (f *Fetcher) GetUserAgent() string {
	if f == nil {
		return DefaultUserAgent
	}
	f.uaMu.RLock()
	ua := f.UserAgent
	f.uaMu.RUnlock()
	if ua != "" {
		return ua
	}
	return DefaultUserAgent
}

// SetUserAgent updates the User-Agent string reported to servers.
func (f *Fetcher) SetUserAgent(ua string) string {
	if f == nil {
		return DefaultUserAgent
	}
	resolved := ResolveUserAgent(ua)
	if resolved == "" {
		resolved = DefaultUserAgent
	}
	f.uaMu.Lock()
	f.UserAgent = resolved
	f.uaMu.Unlock()
	f.client().SetUserAgent(resolved)
	return resolved
}

// Get fetches rawURL using HTTP GET.
func (f *Fetcher) Get(ctx context.Context, rawURL string) (*Response, error) {
	return f.Do(ctx, Request{Method: http.MethodGet, URL: rawURL})
}

// GetFrom fetches a subresource of the page or style sheet at referrer
// (CSS, scripts, images, frames) with the Referer a browser would send.
func (f *Fetcher) GetFrom(ctx context.Context, rawURL, referrer string) (*Response, error) {
	return f.Do(ctx, Request{Method: http.MethodGet, URL: rawURL, Referrer: referrer})
}

// Do executes an HTTP(S) request with custom headers and body.
func (f *Fetcher) Do(ctx context.Context, r Request) (*Response, error) {
	method := strings.ToUpper(strings.TrimSpace(r.Method))
	if method == "" {
		method = http.MethodGet
	}
	u, err := url.Parse(r.URL)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	if u.Scheme == "file" {
		if method != http.MethodGet {
			return nil, fmt.Errorf("fetch: method %s not supported for file://", method)
		}
		var b []byte
		var err error
		if f.ReadLocal != nil {
			b, err = f.ReadLocal(ctx, u.Path)
		} else {
			b, err = os.ReadFile(u.Path)
		}
		if err != nil {
			return nil, fmt.Errorf("fetch: %w", err)
		}
		return &Response{
			URL:        u.String(),
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{http.DetectContentType(b)}},
			Body:       b,
		}, nil
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("fetch: unsupported scheme %q", u.Scheme)
	}
	if f.BlockTrackers && IsTrackerURL(u.String()) {
		f.BlockedCount.Add(1)
		return &Response{URL: u.String(), StatusCode: 204, Header: http.Header{}}, nil
	}
	return f.doCached(ctx, r, method, u)
}

// doHTTP sends r over the network, with no cache in front of it.
func (f *Fetcher) doHTTP(ctx context.Context, r Request, method string, u *url.URL) (*Response, error) {
	cli := f.client()
	mode := strings.ToLower(strings.TrimSpace(r.Mode))
	meta := reqMeta{
		omitCredentials:   r.OmitCredentials,
		initiatorOrigin:   strings.TrimSpace(r.InitiatorOrigin),
		isTopLevelNav:     mode == "" || mode == "navigate",
		mode:              mode,
		dest:              strings.ToLower(strings.TrimSpace(r.Dest)),
		hasExplicitAccept: r.Header != nil && r.Header.Get("Accept") != "",
	}
	reqCtx := context.WithValue(ctx, reqMetaKey{}, meta)
	req := cli.R().SetContext(reqCtx)
	for k, vs := range r.Header {
		for _, v := range vs {
			req.SetHeader(k, v)
		}
	}
	if r.Referrer != "" && r.Header.Get("Referer") == "" {
		if ref := ReferrerHeader(r.Referrer, u); ref != "" {
			req.SetHeader("Referer", ref)
		}
	}
	if len(r.Body) > 0 {
		req.SetBodyBytes(r.Body)
	}

	resp, err := req.Send(method, u.String())
	if err != nil {
		return nil, err
	}
	if resp.Response == nil {
		return nil, errors.New("fetch: empty HTTP response")
	}
	if resp.Body != nil {
		defer resp.Body.Close()
	}

	var body []byte
	if resp.Body != nil {
		body, err = io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > MaxBody {
			body = body[:MaxBody]
		}
	}
	finalURL := u.String()
	if resp.Response.Request != nil && resp.Response.Request.URL != nil {
		finalURL = resp.Response.Request.URL.String()
	}
	res := &Response{
		URL:        finalURL,
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Body:       body,
	}
	if resp.StatusCode >= 400 {
		return res, &StatusError{URL: finalURL, Status: resp.StatusCode}
	}
	return res, nil
}

// SameOrigin reports whether a and b have the same scheme, host, and effective port.
func SameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	if !strings.EqualFold(a.Scheme, b.Scheme) {
		return false
	}
	if !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return effectivePort(a) == effectivePort(b)
}

// SameSite reports whether a and b are schemefully same-site per RFC 6265bis.
func SameSite(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	if !strings.EqualFold(a.Scheme, b.Scheme) {
		return false
	}
	return siteKey(a.Hostname()) == siteKey(b.Hostname())
}

// StrictOriginWhenCrossOrigin implements the W3C Referrer Policy
// "strict-origin-when-cross-origin":
//   - Same-origin: full URL minus fragment and userinfo.
//   - Cross-origin (same security level or upgrade): origin + "/" only (strips path & query).
//   - Downgrade (https -> http): empty string (omits Referer).
func StrictOriginWhenCrossOrigin(ref, target *url.URL) string {
	if ref == nil || target == nil {
		return ""
	}
	refScheme := strings.ToLower(ref.Scheme)
	tgtScheme := strings.ToLower(target.Scheme)
	if refScheme != "http" && refScheme != "https" {
		return ""
	}
	if refScheme == "https" && tgtScheme == "http" {
		return ""
	}
	if SameOrigin(ref, target) {
		clean := *ref
		clean.User = nil
		clean.Fragment = ""
		clean.RawFragment = ""
		if clean.Path == "" && clean.Opaque == "" {
			clean.Path = "/"
		}
		return clean.String()
	}
	if ref.Host == "" {
		return ""
	}
	return refScheme + "://" + ref.Host + "/"
}

// ReferrerHeader is the Referer value for a request to target made by the
// document or style sheet at referrer, under strict-origin-when-cross-origin
// (Chromium's default). It is "" when no Referer is sent.
func ReferrerHeader(referrer string, target *url.URL) string {
	ref, err := url.Parse(referrer)
	if err != nil {
		return ""
	}
	return StrictOriginWhenCrossOrigin(ref, target)
}

func fetchSiteValue(initU, target *url.URL) string {
	if SameOrigin(initU, target) {
		return "same-origin"
	}
	if SameSite(initU, target) {
		return "same-site"
	}
	return "cross-site"
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "ws":
		return "80"
	case "https", "wss":
		return "443"
	}
	return ""
}

func siteKey(host string) string {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return ""
	}
	if net.ParseIP(h) != nil {
		return h
	}
	parts := strings.Split(h, ".")
	if len(parts) <= 2 {
		return h
	}
	last2 := parts[len(parts)-2] + "." + parts[len(parts)-1]
	switch last2 {
	case "co.uk", "org.uk", "ac.uk", "gov.uk", "com.au", "net.au", "org.au", "co.jp", "ne.jp", "or.jp", "co.nz", "com.br", "com.cn":
		if len(parts) >= 3 {
			return parts[len(parts)-3] + "." + last2
		}
	}
	return last2
}
