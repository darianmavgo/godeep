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

	if f.Cookies != nil {
		c.SetCookieJar(f.Cookies)
	}
	if f.Dial != nil {
		c.SetDial(f.Dial)
	}
	if f.Now != nil {
		c.GetTLSClientConfig().Time = f.Now
	}
	return c
}

func (f *Fetcher) client() *req.Client {
	f.clientMu.Lock()
	defer f.clientMu.Unlock()
	if f.Client == nil {
		f.Client = f.buildClient()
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

// SetCookieJar attaches jar to both Fetcher.Cookies and Fetcher.Client.
func (f *Fetcher) SetCookieJar(jar *cookies.CookieJar) {
	if f == nil {
		return
	}
	f.Cookies = jar
	f.client().SetCookieJar(jar)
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

	cli := f.client()
	if r.OmitCredentials {
		cli = f.clientNoCred()
	}
	req := cli.R().SetContext(ctx)
	for k, vs := range r.Header {
		for _, v := range vs {
			req.SetHeader(k, v)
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
