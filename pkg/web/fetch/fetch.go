// Package fetch implements pure-Go HTTP(S) and VFS fetching using the Go
// standard library net/http with cap.Net dialing, RFC 6265 CookieJar,
// in-memory subresource caching, and tracker blocking.
package fetch

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"

	"godeep/pkg/web/cookies"
	"godeep/pkg/web/debuglog"
	"godeep/pkg/web/mode"
	webtls "godeep/pkg/web/tls"
	"godeep/pkg/web/wire"
)

// MaxBody is the longest answer that is kept whole on any computer.
const MaxBody = 32 << 20

// MaxBody is the longest answer that is kept whole: Chromium has no limit, here
// it is a 16th of the memory.
func (f *Fetcher) MaxBody() int {
	return f.Mode().Most("limits.answer_megabytes", 1<<20, 16, MaxBody>>20) << 20
}

// DefaultUserAgent identifies this engine when no impersonation preset is set.
const DefaultUserAgent = "Gomium/0.2 (pure Go)"

// Request describes an HTTP(S) request (GET, POST, PUT, PATCH, DELETE, etc.).
type Request struct {
	By              *Initiator // who asks, for the developer tools; see Watching
	Name            string     // of a frame's document: its ID for the tools (NewID)
	ID              string     // the same for another request, if it is known before
	Method          string
	URL             string
	Header          http.Header
	Body            []byte
	Mixed           []byte    // Body as the developer tools can read it, if files, blobs or a stream are in it; nil if not
	Begun           time.Time // when the page asked for it: a blob: address may have been revoked since
	OmitCredentials bool
	Credentials     string // "omit", "same-origin" (cookies only until another origin comes in) or "include", which "" is
	Redirect        string // "follow", which "" is, "error" or "manual"
	InitiatorOrigin string // page origin ("scheme://host", or "null") for JS fetch/subresources; empty for direct top-level nav
	Mode            string // "navigate", "cors", "same-origin", "no-cors" (empty defaults to "navigate")
	Shown           string // the Dest that the developer tools say, if it's another
	Dest            string // "document", "empty", "script", "style", "image", "iframe"
	Unasked         bool   // a navigation that a page began without a click or key of the user
	// Own is a question of the browser itself, such as for suggestions. It says
	// nothing of what it accepts, has no hints, and its cookies aren't kept.
	Own bool
	// Priority is which of the mode's values request.priority.* goes, where Dest
	// doesn't tell: "script_late", say.
	Priority   string
	Visit      string // how the tab came to its document, for its Watch: content.Options.Visit
	FrameAllow string // the allow attribute of the frame that this loads
	// Allow, if set, is asked before a redirect of a page's request is followed.
	Allow func(to *url.URL) error
	// Turn, if set, is asked before a redirect of a navigation is followed. If it
	// says so, the redirect itself is the answer.
	Turn func(to *url.URL, method string) bool
	// Passed is for a navigation that a service worker sends on: Mode is
	// "same-origin", as its script has it, and the request says what it is for.
	Passed bool
	// Referrer is the URL of the document (or style sheet) that asked for
	// this resource. Do sends it as Referer under Chromium's default policy,
	// strict-origin-when-cross-origin (ReferrerHeader), unless Header already
	// has a Referer.
	Referrer string
	// Policy is the referrer policy that the page has given it, "" for the default one: only
	// for who watches. Header has what comes of it.
	Policy string
	// MaxLength, if not 0, refuses a whole body that is longer, with
	// ErrTooLong, before it is read. It needs a request that isn't cached.
	MaxLength int64
	// OnHead and OnBody, if set, get the answer as it comes in: its head, once
	// the page may have it, and then the parts of its body, which are valid
	// during the call. An error of OnBody ends the request. Do's result is as
	// without them but for a Body over keep bytes, which is missing. For an
	// answer that is kept already, or a failure before it, they are not called.
	// Ahead, if set, gives the answer if it was asked for before. A nil one, or an
	// error, has the request made.
	Ahead  func(context.Context) (*Response, error)
	OnHead func(*Response)
	OnBody func([]byte) error
	// Named, if set, is told the ID that a Watch knows the request by, before it is made.
	Named  func(id string)
	keep   int64       // for the cache
	hops   *hops       // for the cache too
	asks   http.Header // whether what is kept is still the newest
	old    *cacheEntry // what is kept, for a request that is held (held.go)
	enough bool        // and is good without asking
	// Cache is a script's choice, as in fetch(): "no-store", "reload", "no-cache",
	// "force-cache" or "only-if-cached"; "" or "default" for others.
	Cache string
	// XHR is for the developer tools: an XMLHttpRequest asks, and not fetch().
	XHR bool
	// Reading, if set, is how the page gets on with the body: the developer tools take a
	// request for running until all of a body with no-store is read.
	Reading *Reading
	// Order, if set, is for the developer tools too: they are told of it in its turn.
	Order *Order
}

// ErrTooLong is that a body is longer than Request.MaxLength or Fetcher.MaxBody.
var ErrTooLong = errors.New("fetch: the body is too long")

// ErrRedirects is for an address that leads to another, and that on and on.
var ErrRedirects = errors.New("fetch: too many redirects")

type topLevelKey struct{}

type topLevel struct {
	page           *url.URL
	crossSiteFrame bool
}

// WithTopLevel says which page is in the address bar for the requests made
// with ctx, and whether they are made in a frame that is, or is inside, a page
// of another site. Partitioned cookies are kept by it. Without it a request is
// taken to be made by the page in the address bar, or to load it.
func WithTopLevel(ctx context.Context, page *url.URL, crossSiteFrame bool) context.Context {
	return context.WithValue(ctx, topLevelKey{}, topLevel{page, crossSiteFrame})
}

// TopLevel is what WithTopLevel has put in ctx.
func TopLevel(ctx context.Context) (page *url.URL, crossSiteFrame, ok bool) {
	t, ok := ctx.Value(topLevelKey{}).(topLevel)
	return t.page, t.crossSiteFrame, ok
}

type reqMetaKey struct{}

type reqMeta struct {
	omitCredentials   bool
	initiatorOrigin   string
	isTopLevelNav     bool
	mode              string
	dest              string
	hasExplicitAccept bool
	// navigation is a document load the user started: a typed URL or link
	// (Get with no referrer) or a form submission (Mode "navigate").
	navigation bool
	unasked    bool
	own        bool
	frameAllow string
	priority   string
	policy     string
	referrer   string
	asks       bool      // a 304 is for the cache
	crossing   *crossing // nil for navigations and what no page asked for
	turn       func(*url.URL, string) bool
	allow      func(*url.URL) error
	passed     bool
	hops       *hops
	held       *chain // nil: nobody holds it
}

// Response is a fetched resource.
type Response struct {
	URL        string
	StatusCode int
	Header     http.Header
	StatusText string // over HTTP/1; later versions have none
	Body       []byte
	FromCache  bool
	partial    bool                 // Body isn't all
	altered    bool                 // not a server's (held.go)
	kept       bool                 // what the cache had, though it was held
	local      string               // the address space it came from, if not the public one
	Protocol   string               // "h3", "h2", "http/1.1"
	WireBytes  int                  // compressed wire size when known, else len(Body)
	Redirects  int                  // that led here
	Crossed    bool                 // one of them to another origin
	Type       string               // what the page that asked may read: "basic", "cors", "opaque" or "opaqueredirect"; "" for others
	Leads      string               // where an "opaqueredirect" goes, which the page may not read
	TLS        *tls.ConnectionState // of the connection it came over; nil for none, and for what was kept from an earlier run
	Request    string               // the name of the request for the developer tools; "" if it isn't watched
}

// StatusError is returned for HTTP status codes >= 400. Body is still set.
type StatusError struct {
	URL     string
	Status  int
	Request string // see Response.Request
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("fetch %s: status %d", e.URL, e.Status)
}

// Fetcher performs HTTP(S) requests with Go's standard library net/http,
// optional cap.Net dialing, a subresource cache (kept.go), and a persistent
// RFC 6265 cookie jar.
type Fetcher struct {
	forgets       atomic.Pointer[func(ctx context.Context, origin, partition string)] // see OnClearStorage
	Client        *http.Client
	wrappedClient *http.Client
	built         *http.Client // the one of buildClient
	clientMu      sync.Mutex
	Cookies       *cookies.CookieJar
	UserAgent     string
	// Automated reports whether a program has driven the browser since a page
	// was opened at that time, which navigator.webdriver tells. Nil: never.
	Automated func(since time.Time) bool
	mode      *mode.Mode // SetMode
	numbers   numbers    // of connections, for the developer tools
	uaMu      sync.RWMutex
	Now       func() time.Time
	Dial      func(ctx context.Context, network, addr string) (net.Conn, error)
	// TLS, if set, is what secure connections start from: tests give it a key
	// log and other roots.
	TLS       *tls.Config
	ReadLocal func(ctx context.Context, path string) ([]byte, error)
	// Bundle, if set, answers requests for pages of the browser itself; nil: not one of them.
	Bundle func(u *url.URL) *Response
	// OpenLocal opens a file: URL's file; nil: the host's os.Open.
	OpenLocal func(ctx context.Context, path string) (fs.File, error)
	// Keeper, if set, keeps what the cache in memory does for the next run.
	Keeper Keeper
	// Start runs fn on a goroutine of the process, with its context; nil: a plain one.
	Start     func(name string, fn func(context.Context))
	refreshes refreshes
	// DisableCache turns off the in-memory subresource cache and the
	// de-duplication of concurrent identical subresource GETs.
	DisableCache bool
	// Observe, when set, is called for every HTTP hop (redirects included)
	// with the request exactly as sent on the wire (all headers, cookies
	// included) and its response or error. It must not modify req or resp or
	// read resp.Body; req.GetBody returns a fresh copy of the request body.
	Observe func(req *http.Request, resp *http.Response, err error)
	debug   *debuglog.Log // SetDebug

	holder      atomic.Pointer[[]heldBy] // held.go
	holds       atomic.Int64
	cacheOnce   sync.Once
	respCache   *lruCache
	flight      flightGroup
	dns         *dnsCache
	preconnMu   sync.Mutex
	preconnSeen map[string]time.Time
	chMu        sync.RWMutex
	acceptCH    map[string]map[string]struct{}
	altSvc      *altSvcCache
	h3RT        http.RoundTripper
	h3TLS       func(where string) func(*tls.QUICConfig) quic.TLSConn // nil for that of Go
	quic        quicPool
	hstsOnce    sync.Once
	hstsStore   *HSTSStore
	conns       openConns
	early       earlyConns
	permits     permits
	blobs       blobs
	hosts       hosts
	sessions    webtls.Sessions
	// PrivacyControl is what Global Privacy Control is instead of the mode's, for clients
	// of the developer tools; nil: nothing.
	PrivacyControl atomic.Pointer[bool]
	signIns        signIns
}

func (f *Fetcher) hsts() *HSTSStore {
	f.hstsOnce.Do(func() { f.hstsStore = NewHSTSStore() })
	return f.hstsStore
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

type wrappedTransport struct {
	base http.RoundTripper
	fn   roundTripFunc
}

func (w *wrappedTransport) RoundTrip(r *http.Request) (*http.Response, error) { return w.fn(r) }

// SaysPrivacyControl reports whether sites are told of Global Privacy Control.
func (f *Fetcher) SaysPrivacyControl() bool {
	if p := f.PrivacyControl.Load(); p != nil {
		return *p
	}
	return f.Mode().Bool("preference.universal_optout.enabled")
}

// New returns a Fetcher configured with Go's standard library net/http,
// high-concurrency connection pooling, and an in-memory
// RFC 6265 cookie jar.
func New() *Fetcher {
	jar := cookies.NewCookieJar()
	f := &Fetcher{
		Cookies:   jar,
		UserAgent: ResolveUserAgent("chrome"),
	}
	f.Client = f.buildClient()
	f.wrappedClient = f.Client
	f.cache()
	return f
}

func (f *Fetcher) buildClient() *http.Client {
	m := f.Mode()
	if keep := time.Duration(m.Int("dns.cache_seconds")) * time.Second; f.dns == nil || f.dns.keep != keep {
		f.dns = newDNSCache(keep)
	}
	tr := &http.Transport{
		Proxy: func(r *http.Request) (*url.URL, error) {
			u, err := http.ProxyFromEnvironment(r)
			if u != nil {
				f.hosts.addProxy(u)
			}
			return u, err
		},
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   m.Int("connection.per_host"),
		MaxConnsPerHost:       m.Int("connection.per_host"),
		IdleConnTimeout:       time.Duration(m.Int("connection.idle_seconds")) * time.Second,
		TLSHandshakeTimeout:   30 * time.Second, // as Chromium
		ExpectContinueTimeout: 1 * time.Second,
		ReadBufferSize:        transportBufSize,
		WriteBufferSize:       transportBufSize,
		ForceAttemptHTTP2:     true,
		DisableCompression:    true, // we handle gzip + br + zstd in wrapRoundTrip
	}
	if f.TLS != nil { // before Clone, which has tr set up HTTP/2 in it
		tr.TLSClientConfig = f.TLS.Clone()
	} else if f.Now != nil {
		tr.TLSClientConfig = &tls.Config{}
	}
	if f.Now != nil {
		tr.TLSClientConfig.Time = f.Now
	}
	if f.Dial != nil {
		tr.DialContext = f.Dial
	} else {
		tr.DialContext = cachedDialContext(f.dns)
	}
	dial := f.early.use(f.logDials(f.conns.dial(tr.DialContext)))
	tr.DialContext = f.publicOnly(dial)
	// Local addresses have connections of their own, so that no request of a
	// public page gets one that was opened for another.
	local := tr.Clone()
	local.DialContext = f.noting(dial)
	ask := map[string]*http.Transport{"local": tr.Clone(), "loopback": tr.Clone()}
	for space, t := range ask {
		t.DialContext = f.only(space, dial)
	}
	wired := false
	if m.Get("connection.sender") == "chromium" {
		if s, err := wire.Of(m); err == nil {
			f.keepSessions(&s)
			wired = true
			wire.Use(tr, s)
			wire.Use(local, s)
			for _, t := range ask {
				wire.Use(t, s)
			}
		} // a table that was changed to nonsense leaves Go's own way
	}
	f.built = &http.Client{
		Transport: &wrappedTransport{base: tr, fn: f.wrapRoundTrip(spaced{f, apart{tr, wired}, apart{local, wired}, map[string]http.RoundTripper{"local": apart{ask["local"], wired}, "loopback": apart{ask["loopback"], wired}}})},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if most := f.Mode().Int("request.max_redirects"); len(via) > most {
				return fmt.Errorf("%w: more than %d", ErrRedirects, most)
			}
			req.URL = Canonical(req.URL)
			if strings.ContainsFunc(req.URL.RawQuery, func(r rune) bool { return r > 0x7e || r <= 0x20 }) {
				u := *req.URL
				u.RawQuery = escapeQuery(u.RawQuery)
				req.URL = &u
			}
			if Upgrades(req.Context()) {
				req.URL = Upgraded(req.URL)
			} else if req.Context().Value(noMixedKey{}) != nil {
				if err := CheckMixedContent(&url.URL{Scheme: "https"}, req.URL, "fetch"); err != nil {
					return err
				}
			}
			// Per Fetch Standard §4.4, redirects preserve the original
			// request's Referer rather than synthesizing one from the
			// intermediate redirect URL (which Go's net/http does by default).
			if origRef := via[0].Header.Get("Referer"); origRef != "" {
				req.Header.Set("Referer", origRef)
			} else {
				req.Header.Del("Referer")
			}
			// net/http keeps it for other ports and for hosts below the first one,
			// where Chromium drops it for good (services/network/cors/cors_url_loader.cc).
			for _, r := range append(via[1:len(via):len(via)], req) {
				if Origin(r.URL) != Origin(via[0].URL) {
					req.Header.Del("Authorization")
				}
			}
			meta, _ := req.Context().Value(reqMetaKey{}).(reqMeta)
			if meta.allow != nil && meta.crossing == nil { // else the crossing asks
				if err := meta.allow(req.URL); err != nil {
					return err
				}
			}
			if meta.turn != nil && meta.turn(req.URL, req.Method) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	return f.built
}

func (f *Fetcher) wrapRoundTrip(rt http.RoundTripper) roundTripFunc {
	return func(r *http.Request) (*http.Response, error) {
		meta, _ := r.Context().Value(reqMetaKey{}).(reqMeta)
		if err := SafePort(r.URL); err != nil && meta.held == nil { // else it is seen to when it is sent
			return nil, err
		}
		r2 := r.Clone(r.Context())
		m := f.Mode()

		f.identify(r.Context(), r2.Header, m)
		autoDecompress := false
		if r2.Header.Get("Accept-Encoding") == "" && r2.Header.Get("Range") == "" {
			r2.Header.Set("Accept-Encoding", m.Get("request.accept_encoding"))
			autoDecompress = r2.Method != http.MethodHead // whose answer has no body
		}

		var initU *url.URL
		if meta.initiatorOrigin != "" {
			initU, _ = url.Parse(meta.initiatorOrigin)
		}

		// Apply strict-origin-when-cross-origin Referer stripping on every hop
		// so OAuth ?code=...&state=... query strings never leak cross-origin.
		if rawRef := r2.Header.Get("Referer"); rawRef == "" {
		} else if goes, ok := addedReferer(r2.Context(), rawRef); ok {
			if r2.Header.Set("Referer", goes); goes == "" {
				r2.Header.Del("Referer")
			}
		} else {
			if refU, err := url.Parse(rawRef); err == nil {
				if stripped := StrictOriginWhenCrossOrigin(refU, r2.URL); stripped != "" {
					r2.Header.Set("Referer", stripped)
				} else {
					r2.Header.Del("Referer")
				}
			}
		}

		// Fix Sec-Fetch-* and Accept headers: JS fetch()/subresource calls get
		// CORS-mode headers, user navigations get Chromium's navigation set.
		mode := strings.ToLower(strings.TrimSpace(meta.mode))
		if meta.navigation {
			site := ""
			if initU != nil {
				site = fetchSiteValue(initU, r2.URL)
			}
			if meta.forRule() {
				setDefault(r2.Header, "Accept", m.Get("request.accept.speculation"))
			}
			applyNavigationHeaders(r2.Header, meta.dest, site, !meta.unasked, r2.URL, m)
			if meta.priority != "" {
				r2.Header.Del("Priority")
				applyPriority(r2.Header, meta.priority, r2.URL, m)
			}
			if r2.Method == http.MethodGet || r2.Method == http.MethodHead {
				r2.Header.Del("Origin")
				if r2.Body == nil {
					r2.Header.Del("Content-Type")
				}
			}
		} else if mode != "" && mode != "navigate" {
			r2.Header.Del("Sec-Fetch-User")
			r2.Header.Set("Sec-Fetch-Mode", mode)
			if meta.passed {
				r2.Header.Set("Sec-Fetch-Mode", "navigate")
			} else {
				r2.Header.Del("Upgrade-Insecure-Requests")
			}
			dest := strings.TrimSpace(meta.dest)
			if dest == "" || dest == "eventsource" || dest == "prefetch" {
				dest = "empty"
			}
			r2.Header.Set("Sec-Fetch-Dest", dest)
			if initU != nil {
				r2.Header.Set("Sec-Fetch-Site", fetchSiteValue(initU, r2.URL))
			} else {
				r2.Header.Set("Sec-Fetch-Site", "none")
			}
			if meta.dest == "prefetch" {
				r2.Header.Set("Sec-Purpose", "prefetch")
				r2.Header.Set("Accept", m.Get("request.accept.prefetch"))
				if mode == "cors" {
					r2.Header.Set("Accept", m.Get("request.accept.prefetch_cors"))
				}
				dest = "prefetch"
			} else if !meta.hasExplicitAccept && !meta.own {
				r2.Header.Set("Accept", "*/*")
			}
			applyPriority(r2.Header, cmp.Or(meta.priority, dest), r2.URL, m)
		} else {
			if mode == "navigate" {
				site := ""
				if initU != nil {
					site = fetchSiteValue(initU, r2.URL)
				}
				applyNavigationHeaders(r2.Header, meta.dest, site, false, r2.URL, m)
			} else if initU != nil {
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

		if !isWorker(meta.dest) && meta.thirdParty(r2.Context(), r2.URL, initU) { // a worker's script is asked for with credentials: same-origin
			r2.Header.Set("Sec-Fetch-Storage-Access", "active") // cookies of other sites aren't blocked
		} else {
			r2.Header.Del("Sec-Fetch-Storage-Access")
		}

		// Browsers tell only secure sites, and this computer, how they ask.
		if r2.URL.Scheme == "http" && !isLoopbackHost(r2.URL.Hostname()) {
			for k := range r2.Header {
				if strings.HasPrefix(k, "Sec-Fetch-") {
					delete(r2.Header, k)
				}
			}
		}

		f.tellSearchVersion(r2.Context(), r2.Header, r2.URL, mode == "" || mode == "navigate")
		if m.Bool("preference.enable_do_not_track") {
			setDefault(r2.Header, "DNT", "1")
		}
		if f.SaysPrivacyControl() {
			setDefault(r2.Header, "Sec-GPC", "1")
		}

		if meta.crossing != nil {
			if err := meta.crossing.asks(r2); err != nil {
				return nil, err
			}
			meta.crossing.before = func() {
				if t := watchedOf(r2.Context()); t.on() {
					h := r2.Header.Clone()
					wants, screen := f.hintsWith(r2.Context(), r2.URL, meta)
					applyClientHints(r2.Context(), h, Trustworthy(r2.URL) && !isWorker(meta.dest) && !meta.own, m, wants, screen)
					t.before(r2, h)
				}
			}
			if err := f.preflight(r2.Context(), meta.crossing, r2, meta.held.preflights(watchedOf(r2.Context()).slowed(rt), int64(f.MaxBody()))); err != nil {
				return nil, err
			}
			meta.omitCredentials = !meta.crossing.sends()
		}

		// Enforce RFC 6265bis SameSite on outbound cookies for every hop.
		f.clientMu.Lock()
		jar := f.Cookies
		f.clientMu.Unlock()
		partition := ""
		cookiesOf := func(u *url.URL) string {
			if jar == nil || meta.omitCredentials {
				watchedOf(r2.Context()).asks(nil, cookies.Asked{URL: u, Partition: meta.partition(r2.Context(), u, initU)})
				return ""
			}
			partition = meta.partition(r2.Context(), u, initU)
			isTopNav, sameSite := (meta.isTopLevelNav || mode == "" || mode == "navigate") && meta.dest != "iframe", initU == nil || SameSite(initU, u)
			if _, cross, ok := TopLevel(r2.Context()); ok && cross {
				sameSite = false // another site is around the frame
			}
			watchedOf(r2.Context()).asks(jar, cookies.Asked{URL: u, Partition: partition, SameSite: sameSite, TopLevel: isTopNav, Method: r2.Method})
			cs := jar.CookiesInPartition(u, partition, sameSite, isTopNav, r2.Method)
			parts := make([]string, len(cs))
			for i, c := range cs {
				parts[i] = cookies.Pair(c)
			}
			return strings.Join(parts, "; ")
		}
		if line := cookiesOf(r2.URL); line != "" {
			if existing := r2.Header.Get("Cookie"); existing != "" {
				line = existing + "; " + line
			}
			r2.Header.Set("Cookie", line)
		}

		// Client hints follow the User-Agent actually sent on this hop, plus any
		// high-entropy hints previously requested by this origin via Accept-CH.
		secure := strings.EqualFold(r2.URL.Scheme, "https")
		toldHow := Trustworthy(r2.URL) && !isWorker(meta.dest)
		wants, screen := f.hintsWith(r2.Context(), r2.URL, meta)
		applyClientHints(r2.Context(), r2.Header, toldHow && !meta.own, m, wants, screen)
		if meta.forRule() {
			for _, n := range tastes {
				r2.Header.Del(n)
			}
		}

		var unsafe error
		if meta.held != nil {
			meta.held.begin(r2, meta, urgency(cmp.Or(meta.priority, meta.dest), m))
			sent, resp, err := meta.held.ask(r2, cookiesOf, initU, int64(f.MaxBody()))
			if err != nil {
				return nil, err
			}
			if resp != nil {
				if jar != nil && !meta.omitCredentials && !meta.own {
					if cs := cookies.FromHeader(resp.Header); len(cs) > 0 {
						jar.SetCookiesInPartition(r2.URL, partition, cs)
					}
				}
				resp.Request = r
				if err := meta.answered(r2.Context(), resp); err != nil {
					return nil, err
				}
				return resp, nil
			}
			if up, upgraded := f.hsts().Upgrade(sent.URL, f.now()); upgraded {
				sent.URL = up
			}
			r2, unsafe = sent, SafePort(sent.URL)
			secure = strings.EqualFold(r2.URL.Scheme, "https")
		}

		resp := f.keptMove(meta.hops, r2)
		if resp == nil {
			resp = meta.held.kept(r2)
		}
		if resp != nil {
			var err error
			if meta.held != nil {
				resp, err = meta.held.answered(r, r2, resp, headerOf(resp), nil, int64(f.MaxBody()))
			}
			if err == nil {
				err = meta.answered(r2.Context(), resp)
			}
			if err != nil {
				return nil, err
			}
			return resp, nil
		}
		cookie := ""
		if meta.hops != nil {
			cookie = f.cookieFor(r2.URL)
		}
		f.logRequest(r2)

		var err error
		usedH3 := false
		r2, resp, err = f.signingIn(r2, meta, initU, func(r *http.Request) (resp *http.Response, err error) {
			if unsafe != nil {
				return nil, unsafe
			}
			return watchedOf(r2.Context()).slowly(r, func(r *http.Request) (resp *http.Response, err error) {
				if usedH3 = false; secure && f.shouldTryH3(r) {
					resp, usedH3, err = f.sendRacing(rt, r)
					return resp, err
				}
				return sendAgain(rt, r)
			})
		}, func(r *http.Request, resp *http.Response) {
			f.logResponse(r, resp, nil)
			if f.Observe != nil {
				f.Observe(r, resp, nil)
			}
			if jar != nil {
				if cs := cookies.FromHeader(resp.Header); len(cs) > 0 {
					jar.SetCookiesInPartition(r.URL, partition, cs)
				}
			}
		})
		if secure && !usedH3 && err == nil {
			f.answeredByTCP(r2.URL, resp.ProtoMajor)
		}
		if err == nil && resp != nil && toldHow {
			if secure {
				f.recordAltSvc(r2.URL, resp.Header)
			}
			if meta.isTopLevelNav && f.recordAcceptCH(r2.URL, resp.Header) &&
				(r2.Method == http.MethodGet || r2.Method == http.MethodHead) &&
				r2.Context().Err() == nil {
				// Critical-CH requested a high-entropy hint that was absent on
				// this hop; retry once with the newly recorded hints.
				if _, ok := hintsOf(r2.Context(), r2.Header.Get("User-Agent"), m); ok {
					if resp.Body != nil {
						_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
						_ = resp.Body.Close()
					}
					if jar != nil && !meta.omitCredentials {
						if cs := cookies.FromHeader(resp.Header); len(cs) > 0 {
							jar.SetCookiesInPartition(r2.URL, partition, cs)
						}
					}
					r3 := r2.Clone(r2.Context())
					wants, screen = f.hintsWith(r3.Context(), r3.URL, meta)
					applyClientHints(r3.Context(), r3.Header, true, m, wants, screen)
					r2 = r3
					f.logRequest(r2)
					resp, err = watchedOf(r2.Context()).slowly(r2, rt.RoundTrip)
					if err == nil && resp != nil {
						f.recordAcceptCH(r2.URL, resp.Header)
					}
				}
			}
		}
		f.logResponse(r2, resp, err)
		if f.Observe != nil {
			f.Observe(r2, resp, err)
		}
		var raw http.Header
		if meta.held != nil {
			raw = headerOf(resp)
		}
		if err == nil && resp != nil {
			f.keepMove(meta.hops, r2, resp, cookie)
			if autoDecompress {
				if derr := decompressResponse(resp); derr != nil {
					_ = resp.Body.Close()
					return nil, derr
				}
			}
			if jar != nil && !meta.omitCredentials && !meta.own {
				if cs := cookies.FromHeader(resp.Header); len(cs) > 0 {
					jar.SetCookiesInPartition(r2.URL, partition, cs)
				}
				f.clearSite(r2.Context(), jar, r2.URL, partition, resp.Header)
			}
		}
		if meta.held != nil {
			resp, err = meta.held.answered(r, r2, resp, raw, err, int64(f.MaxBody()))
		}
		if err == nil && resp != nil {
			if !(meta.asks && resp.StatusCode == http.StatusNotModified) {
				if err := meta.answered(r2.Context(), resp); err != nil {
					_ = resp.Body.Close()
					return nil, err
				}
			}
		}
		return resp, err
	}
}

// thirdParty reports whether a request for u that takes cookies along in any case
// is one of another site than the page in the address bar, or in a frame of one
// (CookieSettingsBase::GetStorageAccessStatus).
func (m reqMeta) thirdParty(ctx context.Context, u, initiator *url.URL) bool {
	if m.isTopLevelNav || m.omitCredentials || m.crossing != nil && m.crossing.credentials != "include" {
		return false
	}
	if page, cross, ok := TopLevel(ctx); ok {
		return cross || page != nil && !SameSite(page, u)
	}
	return initiator != nil && !SameSite(initiator, u)
}

// partition is the partition of the Partitioned cookies that go with a request
// to u, one hop of it.
func (m reqMeta) partition(ctx context.Context, u, initiator *url.URL) string {
	if page, crossSiteFrame, ok := TopLevel(ctx); ok {
		return cookies.PartitionKey(page, u, crossSiteFrame)
	}
	top := u
	if !m.isTopLevelNav && initiator != nil {
		top = initiator
	} else if m.mode == "" && m.referrer != "" { // GetFrom
		top, _ = url.Parse(m.referrer)
	}
	return cookies.PartitionKey(top, u, false)
}

func (f *Fetcher) client() *http.Client {
	f.clientMu.Lock()
	defer f.clientMu.Unlock()
	if f.Client == nil {
		f.Client = f.buildClient()
		f.wrappedClient = f.Client
	} else if f.wrappedClient != f.Client {
		f.Client.Jar = nil
		base := f.Client.Transport
		if base == nil {
			base = http.DefaultTransport
		}
		f.Client.Transport = &wrappedTransport{base: base, fn: f.wrapRoundTrip(apart{RoundTripper: base})}
		f.wrappedClient = f.Client
	}
	return f.Client
}

// SetCookieJar attaches jar to Fetcher.Cookies.
func (f *Fetcher) SetCookieJar(jar *cookies.CookieJar) {
	if f == nil {
		return
	}
	f.clientMu.Lock()
	f.Cookies = jar
	f.clientMu.Unlock()
	if jar != nil {
		jar.SetMode(f.Mode())
		jar.SetDebug(f.debug)
	}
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

// escapeQuery escapes what a query may not have in a request, as browsers do.
func escapeQuery(q string) string {
	bad := func(c byte) bool { return c <= ' ' || c >= 0x7f || c == '"' || c == '<' || c == '>' }
	i := 0
	for i < len(q) && !bad(q[i]) {
		i++
	}
	if i == len(q) {
		return q
	}
	var b strings.Builder
	for i := range len(q) {
		if bad(q[i]) {
			fmt.Fprintf(&b, "%%%02X", q[i])
		} else {
			b.WriteByte(q[i])
		}
	}
	return b.String()
}

// do is Do, which a Watch isn't told of.
func (f *Fetcher) do(ctx context.Context, r Request) (*Response, error) {
	method := strings.ToUpper(strings.TrimSpace(r.Method))
	if method == "" {
		method = http.MethodGet
	}
	if SchemeOf(r.URL) == "data" {
		return data(method, r.URL)
	}
	u, err := url.Parse(r.URL)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	u = Canonical(u)
	u.RawQuery = escapeQuery(u.RawQuery)
	now := time.Now()
	if f.Now != nil {
		now = f.Now()
	}
	if Upgrades(ctx) {
		u = Upgraded(u)
	}
	if up, upgraded := f.hsts().Upgrade(u, now); upgraded {
		u = up
	}
	if u.Scheme == "file" {
		if method != http.MethodGet {
			return nil, fmt.Errorf("fetch: method %s not supported for file://", method)
		}
		if f.ReadLocal == nil {
			return f.local(ctx, u, r.Header.Get("Range"))
		}
		b, err := f.ReadLocal(ctx, u.Path)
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
	if f.Bundle != nil {
		if res := f.Bundle(u); res != nil {
			return res, nil
		}
	}
	if u.Scheme == "blob" {
		return f.blob(ctx, r, method, u)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("fetch: unsupported scheme %q", u.Scheme)
	}
	if r.Ahead != nil {
		if had, err := r.Ahead(ctx); had != nil && err == nil {
			res := *had
			res.URL = u.String()
			if r.OnHead != nil && r.OnBody != nil {
				told := res
				told.Body = nil
				r.OnHead(&told)
				if err := r.OnBody(res.Body); err != nil {
					return nil, err
				}
			}
			return &res, nil
		}
	}
	res, err := f.doCached(ctx, r, method, u)
	if res != nil && res.FromCache {
		if res.local == "" {
			f.hosts.add(u.Hostname(), "")
		} else if f.heldBack(withMeta(ctx, r), u) && !allowed(withMeta(ctx, r), res.local) {
			return nil, refusedLocal(res.local)
		}
	}
	if c := newCrossing(ctx, r, strings.ToLower(strings.TrimSpace(r.Mode))); c != nil && res != nil && res.FromCache {
		// What is kept came without a redirect.
		c.crossed = Origin(u) != c.origin || c.origin == "null"
		if c.crossed && c.mode == "same-origin" {
			return nil, corsf("Cross origin requests are not allowed by request mode.")
		}
		if c.crossed && c.mode == "cors" {
			if err := CheckCORSResponse(c.origin, c.sends(), res.Header); err != nil {
				return nil, err
			}
		}
		if c.last = u; c.mode == "no-cors" {
			if err := CheckResource(res.Header, u, c.origin, c.embedder, false, c.sends()); err != nil {
				return nil, err
			}
		}
		res.Type = c.kind()
	} else if e := embedderOf(ctx); e.policy != "" && res != nil && res.FromCache && strings.EqualFold(r.Mode, "navigate") && inFrame(strings.ToLower(r.Dest)) {
		if err := CheckResource(res.Header, u, e.origin, e.policy, true, true); err != nil {
			return nil, err
		}
	}
	return res, err
}

// withMeta is ctx with what heldBack wants to know of r.
func withMeta(ctx context.Context, r Request) context.Context {
	return context.WithValue(ctx, reqMetaKey{}, reqMeta{
		initiatorOrigin: strings.TrimSpace(r.InitiatorOrigin),
		navigation:      isUserNavigation(r, strings.ToLower(strings.TrimSpace(r.Mode))),
		referrer:        r.Referrer,
	})
}

// doHTTP sends r over the network, with no cache in front of it.
func (f *Fetcher) doHTTP(ctx context.Context, r Request, method string, u *url.URL) (*Response, error) {
	cli := f.client()
	mode := strings.ToLower(strings.TrimSpace(r.Mode))
	dest := strings.ToLower(strings.TrimSpace(r.Dest))
	meta := reqMeta{
		omitCredentials:   r.OmitCredentials,
		initiatorOrigin:   strings.TrimSpace(r.InitiatorOrigin),
		isTopLevelNav:     (mode == "" || mode == "navigate") && dest != "iframe",
		mode:              mode,
		dest:              dest,
		hasExplicitAccept: r.Header != nil && r.Header.Get("Accept") != "",
		navigation:        isUserNavigation(r, mode),
		unasked:           r.Unasked,
		own:               r.Own,
		frameAllow:        r.FrameAllow,
		priority:          r.Priority,
		policy:            r.Policy,
		referrer:          r.Referrer,
		crossing:          newCrossing(ctx, r, mode),
		asks:              r.asks != nil,
		turn:              r.Turn,
		allow:             r.Allow,
		passed:            r.Passed,
		hops:              r.hops,
		held:              f.newChain(ctx, r),
	}
	if meta.crossing != nil {
		meta.omitCredentials = false // it says so for each hop
	}
	reqCtx := context.WithValue(ctx, reqMetaKey{}, meta)
	var bodyReader io.Reader
	if len(r.Body) > 0 {
		bodyReader = bytes.NewReader(r.Body)
	}
	hreq, err := http.NewRequestWithContext(reqCtx, method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	for k, vs := range r.Header {
		for _, v := range vs {
			hreq.Header.Add(k, v)
		}
	}
	for k, v := range r.asks {
		hreq.Header[k] = v
	}
	switch strings.ToLower(r.Cache) {
	case "no-store", "reload":
		setDefault(hreq.Header, "Pragma", "no-cache")
		setDefault(hreq.Header, "Cache-Control", "no-cache")
	case "no-cache":
		setDefault(hreq.Header, "Cache-Control", "max-age=0")
	}
	if r.Referrer != "" && hreq.Header.Get("Referer") == "" {
		if ref := ReferrerHeader(r.Referrer, u); ref != "" {
			hreq.Header.Set("Referer", ref)
		}
	}

	resp, err := cli.Do(hreq)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("fetch: empty HTTP response")
	}
	if resp.Body != nil {
		defer resp.Body.Close()
	}

	if r.asks != nil && resp.StatusCode == http.StatusNotModified {
		return f.head(meta, resp), nil
	}
	if r.OnHead != nil && r.OnBody != nil {
		return f.stream(r, meta, resp)
	}

	var body []byte
	most := int64(f.MaxBody())
	limit := most
	if r.MaxLength > 0 && resp.StatusCode == http.StatusOK {
		if resp.ContentLength > r.MaxLength {
			return nil, ErrTooLong
		}
		limit = min(r.MaxLength, most)
	}
	if resp.Body != nil {
		from := io.Reader(resp.Body)
		if t := watchedOf(ctx); t.on() && t.early() {
			from = t.reads(f.head(meta, resp), from)
		}
		body, err = io.ReadAll(io.LimitReader(from, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > limit { // a part of it isn't what was asked for
			return nil, ErrTooLong
		}
	}
	res := f.head(meta, resp)
	res.Body = body
	if resp.ContentLength <= 0 {
		res.WireBytes = len(body)
	}
	finalURL := res.URL
	if resp.StatusCode >= 400 {
		return res, &StatusError{URL: finalURL, Status: resp.StatusCode}
	}
	return res, nil
}

func setDefault(h http.Header, k, v string) {
	if h.Get(k) == "" {
		h.Set(k, v)
	}
}

func normalizeHTTPProto(proto string) string {
	p := strings.ToLower(strings.TrimSpace(proto))
	switch {
	case strings.HasPrefix(p, "http/3") || p == "h3":
		return "h3"
	case strings.HasPrefix(p, "http/2") || p == "h2":
		return "h2"
	case p != "":
		return p
	default:
		return "http/1.1"
	}
}

// isUserNavigation reports whether r is a top-level document load: a Get
// with no referrer or initiator (typed URL, bookmark, link the UI resolved)
// or an explicit Mode "navigate" for the main document (form submission).
// Iframe loads and subresources fetched with GetFrom are not.
func isUserNavigation(r Request, mode string) bool {
	dest := strings.ToLower(strings.TrimSpace(r.Dest))
	if mode == "navigate" {
		return dest == "" || dest == "document"
	}
	return mode == "" && dest == "" && r.Referrer == "" && strings.TrimSpace(r.InitiatorOrigin) == ""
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
	return cookies.RegistrableDomain(a.Hostname()) == cookies.RegistrableDomain(b.Hostname())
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

// keepSessions has all connections share what servers gave for the next one.
func (f *Fetcher) keepSessions(s *wire.Settings) {
	if s.Sessions != nil {
		s.Sessions = &f.sessions
	}
}

// Secure makes a TLS connection for a WebSocket, with the mode's hello.
func (f *Fetcher) Secure(ctx context.Context, c net.Conn, conf *tls.Config) (net.Conn, error) {
	var s wire.Settings
	if m := f.Mode(); m.Get("connection.sender") == "chromium" {
		s, _ = wire.Of(m) // a table that was changed to nonsense leaves Go's own way
		f.keepSessions(&s)
	}
	conf = conf.Clone()
	conf.NextProtos = []string{"http/1.1"}
	t, _, _, err := s.Secure(ctx, c, conf)
	return t, err
}
