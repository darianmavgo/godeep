package fetch

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What a page may ask of other sites and read of their answers: the Fetch
// Standard's CORS protocol, for each hop of a request.

// ErrCORS is that another site did not let the page read its answer.
var ErrCORS = errors.New("blocked by CORS policy")

// Origin is the origin of u as pages and headers write it, "null" if it has
// none of its own. A blob: address has that of the page that made it.
func Origin(u *url.URL) string {
	if u != nil && strings.EqualFold(u.Scheme, "blob") {
		if in, err := url.Parse(u.Opaque); err == nil && !strings.EqualFold(in.Scheme, "blob") {
			return Origin(in)
		}
		return "null"
	}
	if u != nil && u.Scheme == "devtools" { // the page of the developer tools
		return "devtools://" + strings.ToLower(u.Host)
	}
	if u == nil || u.Host == "" || !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return "null"
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if p := u.Port(); p == "" || p == "80" && scheme == "http" || p == "443" && scheme == "https" {
		host = strings.TrimSuffix(strings.TrimSuffix(host, p), ":")
	}
	return scheme + "://" + host
}

// crossing follows one request of a page from hop to hop. It belongs to the
// goroutine of the request.
type crossing struct {
	origin      string
	mode        string
	credentials string
	redirect    string
	allow       func(*url.URL) error
	unsafe      []string // the page's headers that need permission
	last        *url.URL // of the hop before
	crossed     bool     // it is or was at another origin
	tainted     bool     // the origin is no longer told
	opaque      bool     // it ended at a redirect that wasn't followed
	leads       string   // to this address
	embedder    string   // the policy of the page
	before      func()   // is called before the other site is asked for permission
}

func newCrossing(ctx context.Context, r Request, mode string) *crossing {
	if r.InitiatorOrigin == "" || mode != "cors" && mode != "no-cors" && mode != "same-origin" {
		return nil
	}
	c := &crossing{origin: strings.TrimSpace(r.InitiatorOrigin), mode: mode, credentials: r.credentials(),
		redirect: r.Redirect, allow: r.Allow, unsafe: unsafeHeaders(r.Header), embedder: embedderOf(ctx).policy}
	if r.Dest == "eventsource" {
		c.unsafe = nil // all of them are the browser's own
	}
	return c
}

// credentials is the request's credentials mode.
func (r Request) credentials() string {
	switch {
	case r.OmitCredentials:
		return "omit"
	case r.Credentials != "":
		return r.Credentials
	}
	return "include"
}

// sends reports whether cookies go with the hop, and are taken from its
// answer.
func (c *crossing) sends() bool {
	if c.mode == "no-cors" && c.embedder == Credentialless && c.last != nil && Origin(c.last) != c.origin {
		return false
	}
	return c.credentials == "include" || c.credentials == "same-origin" && !c.crossed
}

// asks is called before each hop with the request that is about to be sent.
func (c *crossing) asks(r *http.Request) error {
	if own := Origin(r.URL); own != c.origin || own == "null" {
		if c.mode == "same-origin" {
			return refusedAt(corsf("Cross origin requests are not allowed by request mode."), r.URL, false)
		}
		c.crossed = true
	}
	if c.last != nil {
		if c.allow != nil {
			if err := c.allow(r.URL); err != nil {
				return err
			}
		}
		was := Origin(c.last)
		if was != Origin(r.URL) && was != c.origin {
			c.tainted = true
		}
		if c.mode == "cors" && c.crossed && r.URL.User != nil {
			return refusedAt(corsf("Redirect location '%s' contains a username and password, which is disallowed for cross-origin requests.", asShown(r.URL.String())), r.URL, false)
		}
	}
	c.last = r.URL
	if c.mode == "cors" && c.crossed || r.Method != http.MethodGet && r.Method != http.MethodHead {
		r.Header.Set("Origin", c.sent())
	}
	return nil
}

func (c *crossing) sent() string {
	if c.tainted {
		return "null"
	}
	return c.origin
}

// answered checks what the hop brought.
func (c *crossing) answered(res *http.Response) error {
	if c.mode == "cors" && c.crossed {
		if err := CheckCORSResponse(c.sent(), c.sends(), res.Header); err != nil {
			return refusedAt(err, c.last, false)
		}
	}
	if c.mode == "no-cors" {
		if err := CheckResource(res.Header, c.last, c.origin, c.embedder, false, c.sends()); err != nil {
			return err
		}
	}
	switch res.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if res.Header.Get("Location") == "" {
			break
		}
		switch c.redirect {
		case "error":
			return errors.New("a redirect, which the request doesn't allow")
		case "manual":
			if to, err := res.Location(); err == nil {
				c.leads = to.String()
			}
			res.Header.Del("Location") // the client stops here
			c.opaque = true
		}
	}
	return nil
}

// kind is Response.Type.
func (c *crossing) kind() string {
	switch {
	case c.opaque:
		return "opaqueredirect"
	case !c.crossed:
		return "basic"
	case c.mode == "cors":
		return "cors"
	}
	return "opaque"
}

// unsafeHeaders is the names, in lower case and sorted, of the headers that a
// page may send to another site only with its permission.
func unsafeHeaders(h http.Header) []string {
	var out []string
	total := 0
	for k, vs := range h {
		low, v := strings.ToLower(k), strings.Join(vs, ", ")
		switch low {
		case "referer", "origin", "user-agent": // the browser's own
			continue
		}
		ok := len(v) <= 128 && !strings.ContainsFunc(v, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f })
		switch low {
		case "accept":
			ok = ok && !strings.ContainsAny(v, "\"():<>?@[\\]{}")
		case "accept-language", "content-language":
			ok = ok && !strings.ContainsFunc(v, func(r rune) bool {
				return !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || strings.ContainsRune(" *,-.;=", r))
			})
		case "content-type":
			kind, _, _ := strings.Cut(strings.ToLower(v), ";")
			switch strings.TrimSpace(kind) {
			case "application/x-www-form-urlencoded", "multipart/form-data", "text/plain":
				ok = ok && !strings.ContainsAny(v, "():<>?@[\\]{}")
			default:
				ok = false
			}
		case "range":
			from, _, found := strings.Cut(strings.TrimPrefix(v, "bytes="), "-")
			_, err := strconv.ParseUint(from, 10, 64)
			ok = ok && found && err == nil && strings.HasPrefix(v, "bytes=")
		default:
			ok = false
		}
		if ok {
			total += len(v)
			continue
		}
		out = append(out, low)
	}
	if total > 1024 {
		for k := range h {
			if low := strings.ToLower(k); (low == "accept" || low == "accept-language" || low == "content-language" || low == "content-type") && !slices.Contains(out, low) {
				out = append(out, low)
			}
		}
	}
	slices.Sort(out)
	return out
}

func simpleMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodPost
}

// permits remembers what other sites have permitted, as long as they said.
type permits struct {
	mu sync.Mutex
	m  map[string]permit
}

type permit struct {
	until   time.Time
	methods []string
	headers []string
}

// allows reports whether the permission covers a request.
func (p permit) allows(method string, headers []string, credentials bool) error {
	if !simpleMethod(method) && !slices.Contains(p.methods, method) && (credentials || !slices.Contains(p.methods, "*")) {
		return corsf("Method %s is not allowed by Access-Control-Allow-Methods in preflight response.", asShown(method))
	}
	for _, h := range headers {
		if !slices.Contains(p.headers, h) && (credentials || h == "authorization" || !slices.Contains(p.headers, "*")) {
			return corsf("Request header field %s is not allowed by Access-Control-Allow-Headers in preflight response.", asShown(h))
		}
	}
	return nil
}

func listOf(h http.Header, name string) (out []string) {
	for _, v := range strings.Split(strings.Join(h.Values(name), ","), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// preflight asks the other site whether the page may send r, if it must.
func (f *Fetcher) preflight(ctx context.Context, c *crossing, r *http.Request, rt http.RoundTripper) error {
	if c.mode != "cors" || !c.crossed {
		return nil
	}
	var unsafe []string
	for _, h := range c.unsafe { // a redirect may have taken some away
		if len(r.Header.Values(h)) > 0 {
			unsafe = append(unsafe, h)
		}
	}
	if simpleMethod(r.Method) && len(unsafe) == 0 {
		return nil
	}
	key := c.sent() + "\x00" + strconv.FormatBool(c.sends()) + "\x00" + r.URL.String()
	f.permits.mu.Lock()
	had, ok := f.permits.m[key]
	f.permits.mu.Unlock()
	if ok && f.now().Before(had.until) && had.allows(r.Method, unsafe, c.sends()) == nil {
		return nil
	}
	c.before()
	ask, err := http.NewRequestWithContext(ctx, http.MethodOptions, r.URL.String(), nil)
	if err != nil {
		return err
	}
	ask.URL.User = nil
	h := ask.Header
	h.Set("Accept", "*/*")
	h.Set("Access-Control-Request-Method", r.Method)
	if len(unsafe) > 0 {
		h.Set("Access-Control-Request-Headers", strings.Join(unsafe, ","))
	}
	h.Set("Origin", c.sent())
	h.Set("User-Agent", r.Header.Get("User-Agent"))
	f.identify(ctx, h, f.Mode()) // not the Accept-Language that the page gave r
	for _, k := range []string{"Accept-Encoding", "Referer", "Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-Dest"} {
		if v := r.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	applyPriority(h, "preflight", ask.URL, f.Mode())
	f.logRequest(ask)
	res, err := rt.RoundTrip(ask)
	f.logResponse(ask, res, err)
	if f.Observe != nil {
		f.Observe(ask, res, err)
	}
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	_ = res.Body.Close()
	if err := CheckCORSResponse(c.sent(), c.sends(), res.Header); err != nil {
		return refusedAt(err, r.URL, true)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		e := corsf("It does not have HTTP ok status.")
		if res.StatusCode >= 300 && res.StatusCode < 400 && res.StatusCode != http.StatusNotModified {
			e = corsf("Redirect is not allowed for a preflight request.")
		}
		return refusedAt(e, r.URL, true)
	}
	got := permit{methods: listOf(res.Header, "Access-Control-Allow-Methods"), headers: listOf(res.Header, "Access-Control-Allow-Headers")}
	for i := range got.headers {
		got.headers[i] = strings.ToLower(got.headers[i])
	}
	if err := got.allows(r.Method, unsafe, c.sends()); err != nil {
		return refusedAt(err, r.URL, false)
	}
	keep := 5 * time.Second
	if n, err := strconv.Atoi(strings.TrimSpace(res.Header.Get("Access-Control-Max-Age"))); err == nil {
		keep = time.Duration(max(0, min(n, 7200))) * time.Second // Chromium's most
	}
	now := f.now()
	got.until = now.Add(keep)
	f.permits.mu.Lock()
	defer f.permits.mu.Unlock()
	if f.permits.m == nil {
		f.permits.m = map[string]permit{}
	}
	if len(f.permits.m) >= 500 {
		maps.DeleteFunc(f.permits.m, func(_ string, p permit) bool { return !now.Before(p.until) })
		if len(f.permits.m) >= 500 {
			clear(f.permits.m)
		}
	}
	f.permits.m[key] = got
	return nil
}

// Exposed is what an answer of another site lets a script read of its headers beyond
// those that every one may, in lower case.
func Exposed(h http.Header) []string {
	l := listOf(h, "Access-Control-Expose-Headers")
	for i := range l {
		l[i] = strings.ToLower(l[i])
	}
	return l
}

// Readable is the headers that a script may read of an answer of type kind.
func Readable(kind string, h http.Header, credentials bool) http.Header {
	out := http.Header{}
	switch kind {
	case "opaque", "opaqueredirect":
		return out
	case "cors":
		names := listOf(h, "Access-Control-Expose-Headers")
		if !credentials && slices.Contains(names, "*") {
			out = h.Clone()
			break
		}
		for _, k := range append(names, "Cache-Control", "Content-Language", "Content-Length", "Content-Type", "Expires", "Last-Modified", "Pragma") {
			if vs := h.Values(k); len(vs) > 0 {
				out[http.CanonicalHeaderKey(k)] = vs
			}
		}
	default:
		out = h.Clone()
	}
	out.Del("Set-Cookie")
	out.Del("Set-Cookie2")
	return out
}

// ForbiddenHeader reports whether only the browser sets the header.
func ForbiddenHeader(name, value string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	switch low {
	case "accept-charset", "accept-encoding", "access-control-request-headers", "access-control-request-method",
		"access-control-request-private-network", "connection", "content-length", "cookie", "cookie2", "date", "dnt", "expect",
		"host", "keep-alive", "origin", "referer", "set-cookie", "te", "trailer", "transfer-encoding", "upgrade", "via":
		return true
	case "x-http-method", "x-http-method-override", "x-method-override":
		for _, m := range strings.Split(value, ",") {
			if ForbiddenMethod(m) {
				return true
			}
		}
	}
	return strings.HasPrefix(low, "proxy-") || strings.HasPrefix(low, "sec-")
}

// ForbiddenMethod reports whether no page may use the method.
func ForbiddenMethod(m string) bool {
	switch strings.ToUpper(strings.TrimSpace(m)) {
	case "CONNECT", "TRACE", "TRACK":
		return true
	}
	return false
}

// SafeHeader reports whether a request of mode no-cors may have the header.
func SafeHeader(name, value string) bool {
	return !strings.EqualFold(name, "range") && len(unsafeHeaders(http.Header{name: {value}})) == 0
}
