package devtools

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"math"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"godeep/board/clock"
	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/wire"
)

func init() { Register("Network", newNetwork) }

// network tells of the requests of the tab (InspectorNetworkAgent and NetworkHandler),
// from when the client asks for it, as in Chromium: what came before isn't known.
type network struct {
	icons playerIcons
	s     *Session
	stop  func() // nil: it isn't enabled

	mu            sync.Mutex // requests end on goroutines of their own
	open          map[string]*request
	away          map[string]*request // of workers, see ofWorker
	kept          []*request          // with a body, the oldest first
	past          func()              // ends "Disable cache"; nil: it's off
	size          int                 // of these
	direct, shown bool                // past service workers, and what pages see of the network
	all, each     int                 // bytes that are kept of all bodies, and of one
	most          atomic.Int64        // the longest body of a request that is told with it; 0: any
	page          string              // the loader of the page shown
	next          string              // that of the one on its way
	held          []heldStep          // of its files, until the client knows of the page
	from          time.Time           // when held began
	ends          []heldEnd           // of files of frames, the oldest first
	certs         map[string][]string // the certificates of the sites of the page, by origin
	seen          map[string]string   // the loader of what a frame shows, by the frame

	given   map[string]*handed // by the frame
	listens atomic.Bool        // it is enabled

	limits           bool // see limitCookies
	lasts, lastsOnly bool // bodies go to root.lasting, and the page's own process keeps none: configureDurableMessages said so, not enable
}

// networkKeeps and networkKeepsOne are how much of all bodies is kept and of one, if the
// client doesn't say (kDefaultTotalBufferSize, kDefaultResourceBufferSize).
const (
	networkKeeps    = 200 * 1000 * 1000
	networkKeepsOne = 20 * 1000 * 1000
)

// held is how much of r counts.
func (r *request) held() int {
	if r.unposted {
		return len(r.body)
	}
	return len(r.body) + len(r.sent.Body)
}

// keep makes room for size more, that of r. It reports false if that is too much. The first
// to come are the first to go, with all they have.
func (n *network) keep(r *request, size int) bool {
	if size > n.each || size > n.all {
		return false
	}
	for n.size+size > n.all && len(n.kept) > 0 {
		old := n.kept[0]
		n.kept = n.kept[1:]
		n.size -= old.held()
		old.body, old.whole, old.unposted, old.evicted = nil, false, true, true
	}
	n.size += size
	n.kept = append(n.kept, r)
	return true
}

// heldEnd is the end of a request of a document that the client doesn't know yet. We load
// style sheets and scripts before that; Chromium shows the document first, and the client
// forgets what has ended when it hears of one.
type heldEnd struct {
	of   *request
	tell func()
}

type heldStep struct {
	step any
	id   string // of the request
	nr   int64  // see Session.arrivals
}

// heldFor is the longest that requests wait for the page they are of.
const heldFor = 2 * time.Second

type request struct {
	id     string
	sent   *fetch.Sent
	ahead  bool // the answer's extra information is told of, before it was held
	told   bool // its headers as sent
	head   *fetch.Answered
	toFile bool // its end is told already: it is for no page
	ended  bool
	body   []byte
	whole  bool
	denied bool // as a style sheet, by its type
	gone   bool // with its page: the client can ask for nothing of it
	left   bool // the body is with root.lasting, or nowhere

	unposted bool // what was sent isn't kept
	evicted  bool // nothing of it is kept any more
	failed   bool

	// See networkhanded.go, for the document of a frame.
	steps  []any
	handed *handed

	passed []any           // steps of the answer, which a worker may get
	back   bool            // none did: their extra information is told already
	script *fetch.ScriptOf // of the worker of this session

	came   []byte // the body until now, of one that has no end or a bad one
	here   bool   // came is all of it, though its page has not taken it yet
	stream bool   // the client is told what comes
}

func newNetwork(s *Session) Part {
	n := &network{s: s, open: map[string]*request{}, page: s.LoaderID(), seen: map[string]string{}}
	s.framed = n.framed
	s.lends.Store(n)
	s.resumed = n.takes
	s.release = n.letGo
	n.icons.n = n
	s.bodyOf = n.body
	return Part{
		Commands: Commands{
			"enable":                   n.enable,
			"configureDurableMessages": n.keepLonger,

			"disable":               func(*Call) (any, error) { n.close(); return nil, nil },
			"getResponseBody":       n.body,
			"getRequestPostData":    n.posted,
			"searchInResponseBody":  n.search,
			"streamResourceContent": n.streams,

			"emulateNetworkConditions":       n.emulate,
			"emulateNetworkConditionsByRule": n.emulateByRule,
			"overrideNetworkState":           n.state,
			"setBlockedURLs":                 n.blockURLs,
			"setExtraHTTPHeaders":            n.addHeaders,
			"setCookieControls":              n.limitCookies,
			"setBypassServiceWorker":         n.bypassWorkers,
			"setCacheDisabled":               n.noCache,
			"setAttachDebugStack":            n.debugStack,
			"replayXHR":                      n.replay,
			"loadNetworkResource":            n.load,
			"getCertificate":                 n.certificate,
			"canClearBrowserCache":           can,
			"canClearBrowserCookies":         can,
			"canEmulateNetworkConditions":    can,
		},
		Page: func(p *content.Page) {
			n.shows(p)
			if n.icons.on {
				n.icons.follow(true)
			}
		},
		Close: n.close,
	}
}

func (n *network) enable(c *Call) (any, error) {
	var in struct {
		Post int   `json:"maxPostDataSize"`
		Most *int  `json:"maxTotalBufferSize"`
		Each *int  `json:"maxResourceBufferSize"`
		Keep *bool `json:"enableDurableMessages"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n.s.networkOn.Store(true)
	if in.Keep != nil {
		most := 0
		if *in.Keep {
			if in.Most == nil || *in.Most == 0 {
				return nil, invalid("maxTotalBufferSize is required with enableDurableMessages")
			}
			most = *in.Most
		}
		n.last(most)
	}
	n.mu.Lock()
	n.all, n.each = networkKeeps, networkKeepsOne
	if in.Most != nil {
		n.all = *in.Most
	}
	if in.Each != nil {
		n.each = *in.Each
	}
	n.mu.Unlock()
	n.most.Store(int64(in.Post))
	if n.stop == nil {
		w := n.s.target.Watch()
		listens, workers, looks := w.Listen(n.step), w.ListenWorkers(n.ofWorker), w.Networks()
		n.stop = func() { listens(); workers(); looks() }
		n.icons.start()
	}
	n.listens.Store(true)
	if n.limits {
		n.s.target.Watch().LimitCookies(n, &n.limits)
	}
	n.takes()
	return nil, nil
}

// debugStack has requests from a stopped script say where it stopped, in Chromium. Here
// each request that a script makes says its line anyway.
func (n *network) debugStack(c *Call) (any, error) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.Enabled && n.stop == nil {
		return nil, invalid("Domain must be enabled")
	}
	return nil, nil
}

func (n *network) close() {
	n.icons.stop()
	if n.stop != nil {
		n.stop()
		n.stop = nil
		n.listens.Store(false)
	}
	n.free()
	n.fresh(false)
	n.limits = false
	n.s.target.Watch().LimitCookies(n, nil)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.open, n.away, n.kept, n.size, n.held, n.ends = map[string]*request{}, nil, nil, 0, nil, nil
	n.lasts, n.lastsOnly = false, false
	n.given = nil
	n.s.networkOn.Store(false)
}

func (n *network) fresh(yes bool) {
	switch {
	case yes && n.past == nil:
		n.past = n.s.target.Watch().PastCache()
	case !yes && n.past != nil:
		n.past()
		n.past = nil
	}
}

func (n *network) noCache(c *Call) (any, error) {
	var in struct {
		CacheDisabled bool `json:"cacheDisabled"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n.fresh(in.CacheDisabled)
	return nil, nil
}

// replay sends an XMLHttpRequest again.
func (n *network) replay(c *Call) (any, error) {
	r, err := n.find(c)
	if err != nil || r.sent.Kind != "xhr" {
		return nil, &Error{Code: serverError, Message: "Given id does not correspond to XHR"}
	}
	if c.Page == nil || r.sent.Document != n.s.LoaderID() {
		return nil, &Error{Code: serverError, Message: "Document is already detached"}
	}
	c.Page.SendAgain(r.sent.Again())
	return nil, nil
}

// load is for what the frontend itself needs, such as source maps.
func (n *network) load(c *Call) (any, error) {
	var in struct {
		FrameID *string `json:"frameId"`
		URL     string  `json:"url"`
		Options struct {
			DisableCache       bool    `json:"disableCache"`
			IncludeCredentials bool    `json:"includeCredentials"`
			LoaderID           *string `json:"loaderId"`
		} `json:"options"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	u, err := url.Parse(in.URL)
	alone := strings.HasSuffix(n.s.kind(), "worker")
	switch {
	case err != nil || u.Scheme == "":
		return nil, invalid("The url must be valid")
	case u.Scheme != "http" && u.Scheme != "https" && !alone:
		return nil, invalid("Unsupported URL scheme")
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, &Error{Code: serverError, Message: "Target not supported"}
	}
	p := n.s.page
	if w := n.s.worker(); w != nil {
		if p == nil || w.Kind() != "service_worker" && w.Kind() != "shared_worker" {
			return nil, &Error{Code: serverError, Message: "Target not supported"}
		}
	} else {
		if in.FrameID == nil {
			return nil, invalid("Parameter frameId must be provided for frame targets")
		}
		if p = n.s.siteOf(*in.FrameID); p == nil {
			return nil, invalid("Frame not found")
		}
		if id := in.Options.LoaderID; id != nil && *id != n.s.loaderOf(*in.FrameID) {
			return nil, invalid("Document identified by loaderId is not current in the frame")
		}
	}
	cache, credentials := "", "same-origin"
	if in.Options.DisableCache {
		cache = "reload"
	}
	if in.Options.IncludeCredentials {
		credentials = "include"
	}
	answer := c.Later()
	if err := p.LoadForTools(u, cache, credentials, !alone, func(res *fetch.Response, err error) {
		out := map[string]any{"success": err == nil}
		if err != nil {
			name := errorText(err)
			if bad := (*fetch.StatusError)(nil); errors.As(err, &bad) || res != nil && res.StatusCode >= 400 {
				name = "net::ERR_HTTP_RESPONSE_CODE_FAILURE"
			}
			out["netErrorName"], out["netError"] = name, errorNumber(name)
		}
		if res != nil {
			out["httpStatusCode"], out["headers"] = res.StatusCode, joined(res.Header, spelling(res.Protocol))
		}
		if err == nil {
			out["stream"] = n.s.stream(res.Body)
		}
		answer(map[string]any{"resource": out}, nil)
	}); err != nil {
		answer(nil, &Error{Code: serverError, Message: "CSP violation"})
	}
	return nil, nil
}

// resourceType is the protocol's Network.ResourceType.
func resourceType(kind string) string {
	switch kind {
	case "document", "iframe", "frame", "object", "embed":
		return "Document"
	case "style":
		return "Stylesheet"
	case "script", "worker", "sharedworker", "serviceworker", "audioworklet", "paintworklet":
		return "Script"
	case "image":
		return "Image"
	case "font":
		return "Font"
	case "audio", "video":
		return "Media"
	case "track":
		return "TextTrack"
	case "xhr":
		return "XHR"
	case "":
		return "Fetch"
	case "prefetch":
		return "Prefetch"
	case "eventsource":
		return "EventSource"
	case "manifest":
		return "Manifest"
	case "preflight":
		return "Preflight"
	}
	return "Other"
}

// ahead reports whether speculation rules ask for t. The browser itself loads that, so
// Chromium says less of it (PrefetchContainer, NetworkHandler::PrefetchRequestWillBeSent).
func ahead(t *fetch.Sent) bool { return t.Kind == "prefetch" && t.Document == t.ID }

func typeOfSent(t *fetch.Sent) string {
	if t.Kind == "prefetch" && !ahead(t) {
		return "Other" // of a link
	}
	if t.Kind == "" && t.Priority == "beacon" {
		return "Ping"
	}
	return resourceType(t.Kind)
}

// browsers reports whether the browser asks for t, for a service worker, and no frame does.
func browsers(t *fetch.Sent) bool { return t.Kind == "serviceworker" || t.Kind == "navigationpreload" }

// stackTrace is the protocol's Runtime.StackTrace.
func stackTrace(l []fetch.StackFrame) map[string]any {
	m := map[string]any{"callFrames": []any{}}
	in, led := m, 0
	for _, s := range l {
		if strings.HasPrefix(s.URL, "data:") { // as V8's StackFrame::buildInspectorObject
			s.URL = ""
		}
		f := map[string]any{"functionName": s.Function, "scriptId": strconv.Itoa(s.Script), "url": s.URL, "lineNumber": s.Line - 1, "columnNumber": s.Column - 1}
		if s.Led > led || s.Async && in["description"] == nil {
			led = s.Led
			up := map[string]any{"description": cmp.Or(s.Why, "await"), "callFrames": []any{}}
			in["parent"], in = up, up
		}
		in["callFrames"] = append(in["callFrames"].([]any), f)
	}
	return m
}

// priority is the protocol's Network.ResourcePriority: what the request says of
// itself (RFC 9218), else what such a one has in Chromium.
func priority(s *fetch.Sent) string {
	if m := urgency.FindStringSubmatch(s.Header.Get("Priority")); m != nil {
		return []string{"VeryHigh", "High", "Medium", "Low", "VeryLow", "VeryLow", "VeryLow", "VeryLow"}[m[1][0]-'0']
	}
	switch s.Priority { // of the mode's values
	case "at_once": // the script waits
		return "VeryHigh"
	case "by_script":
		return "High"
	case "image_early", "script_late", "style_low":
		return "Medium"
	case "image_seen":
		return "High"
	case "script_deferred":
		return "Low"
	case "style_unused":
		return "VeryLow"
	}
	switch typeOfSent(s) {
	case "Ping":
		return "VeryLow"
	case "Document", "Stylesheet":
		return "VeryHigh"
	case "Font":
		if s.Priority == "font_preload" {
			return "High"
		}
		return "VeryHigh"
	case "Script", "XHR", "Fetch", "EventSource", "Preflight":
		return "High"
	}
	return "Low"
}

var urgency = regexp.MustCompile(`\bu=([0-7])`)

// pageHeaders is what the page's side of t says: in Chromium the network's process adds the
// rest later, which only the event with the extra information has.
func pageHeaders(t *fetch.Sent) http.Header {
	h := t.Header.Clone()
	if t.Refused != "" {
		return h
	}
	asked := t.Again().Header
	kind := typeOfSent(t)
	script := kind == "XHR" || kind == "Fetch"
	for _, name := range []string{"Accept", "Accept-Encoding", "Accept-Language", "Cookie", "Priority", "Sec-Fetch-Dest", "Sec-Fetch-Mode", "Sec-Fetch-Site", "Sec-Fetch-User", "Sec-Fetch-Storage-Access"} {
		if asked.Get(name) == "" || !script {
			delete(h, name)
		}
	}
	if script {
		delete(h, "Origin")
	}
	for _, name := range []string{"Cache-Control", "Pragma"} { // the network adds what goes past the caches
		if asked.Get(name) == "" || kind == "EventSource" {
			delete(h, name)
		}
	}
	if t.Redirect != nil {
		for _, name := range []string{"Sec-Ch-Ua", "Sec-Ch-Ua-Mobile", "Sec-Ch-Ua-Platform"} {
			delete(h, name)
		}
	}
	return h
}

// joined is h with one text for each name, as the protocol has it.
func joined(h http.Header, spell func(string) string) map[string]string {
	m := make(map[string]string, len(h))
	for name, l := range h {
		with := ", "
		switch name {
		case "Set-Cookie":
			with = "\n"
		case "Cookie":
			with = "; "
		}
		m[spell(name)] = strings.Join(l, with)
	}
	return m
}

// associated has the cookies that went with a request, and those of the site that
// stayed behind.
func associated(l []cookies.Considered) []any {
	out := make([]any, len(l))
	for i, c := range l {
		out[i] = map[string]any{"cookie": shownCookie(c.Kept), "blockedReasons": append([]string{}, c.Why...), "exemptionReason": "None"}
	}
	return out
}

func refusedCookies(l []cookies.Refused) []any {
	out := make([]any, len(l))
	for i, c := range l {
		m := map[string]any{"blockedReasons": c.Why, "cookieLine": c.Line}
		if c.Cookie != nil {
			m["cookie"] = shownCookie(*c.Cookie)
		}
		out[i] = m
	}
	return out
}

// spelling is how names of headers are written over a protocol.
func spelling(protocol string) func(string) string {
	if protocol == "file" {
		return func(name string) string { return name }
	}
	if strings.HasPrefix(protocol, "http/1") || protocol == "data" || protocol == "blob" {
		return wire.Spelled
	}
	return strings.ToLower
}

// sentHeaders is all that went out with a, what the connection adds too.
func sentHeaders(a *fetch.Answered, method string, body int) map[string]string {
	m := joined(a.Sent, spelling(a.Protocol))
	u, err := url.Parse(a.URL)
	if err != nil {
		return m
	}
	if !strings.HasPrefix(a.Protocol, "http/1") {
		m[":method"], m[":authority"], m[":scheme"], m[":path"] = method, u.Host, u.Scheme, u.RequestURI()
		if body > 0 {
			m["content-length"] = strconv.Itoa(body)
		}
		return m
	}
	m["Host"] = u.Host
	if m["Connection"] == "" {
		m["Connection"] = "keep-alive"
	}
	if body > 0 {
		m["Content-Length"] = strconv.Itoa(body)
	}
	return m
}

func (n *network) response(a *fetch.Answered) map[string]any {
	said := a.Header.Get("Content-Type")
	if a.Server != nil && a.Server.Status != http.StatusNotModified { // the network found that out before
		said = a.Server.Header.Get("Content-Type")
	}
	kind, params, err := mime.ParseMediaType(said)
	if err != nil {
		kind, _, _ = strings.Cut(said, ";")
		kind = strings.ToLower(strings.TrimSpace(kind))
	}
	if feeds[kind] {
		kind = "text/plain"
	}
	safe := "insecure"
	if u, err := url.Parse(a.URL); err == nil && (u.Scheme == "file" || fetch.Trustworthy(u)) {
		safe = "secure"
		if u.Scheme == "https" && a.Kept == "" && a.TLS != nil && len(a.TLS.VerifiedChains) == 0 {
			safe = "insecure" // taken in spite of its certificate
		}
	}
	if strings.HasPrefix(a.URL, "https:") && (a.Given || a.TLS == nil && a.Kept == "") { // there is no certificate, as when Fetch.continueRequest has it from http
		safe = "unknown"
	}
	shown := joined(a.Header, spelling(a.Protocol))
	if a.Sent != nil || a.Given { // it's in the event with the extra information
		delete(shown, "Set-Cookie")
		delete(shown, "set-cookie")
	}
	address, _, _ := strings.Cut(a.URL, "#")
	m := map[string]any{
		"url": address, "status": a.Status, "statusText": a.StatusText, "headers": shown,
		"mimeType": kind, "charset": params["charset"], "connectionReused": false, "connectionId": 0, "alternateProtocolUsage": "unspecifiedReason",
		"fromDiskCache": a.Kept == "disk", "fromServiceWorker": false, "fromPrefetchCache": false, "encodedDataLength": a.Encoded,
		"responseTime": float64(a.At.UnixMilli()), "protocol": a.Protocol, "securityState": safe,
	}
	if a.Protocol == "data" {
		m["securityState"] = "unknown"
		delete(m, "responseTime")
		delete(m, "alternateProtocolUsage")
	}
	if a.Protocol == "blob" {
		m["securityState"], m["alternateProtocolUsage"] = "secure", "alternativeJobWonWithoutRace"
		delete(m, "responseTime")
		if kind == "" {
			m["mimeType"] = "text/plain"
		}
	}
	if d := securityDetails(a.TLS, a.Protocol); d != nil && !a.Given {
		m["securityDetails"] = d
	}
	if !strings.HasPrefix(a.URL, "file:") {
		timing(a.Timing, m)
	}
	if a.Given {
		delete(m, "remoteIPAddress")
		delete(m, "remotePort")
		m["alternateProtocolUsage"] = "alternativeJobWonWithoutRace"
	}
	if a.By != nil {
		m["fromServiceWorker"], m["serviceWorkerResponseSource"], m["alternateProtocolUsage"] = true, a.By.Source, "alternativeJobWonWithoutRace"
		if a.Led { // Blink no longer knows then
			m["securityState"] = "unknown"
		}
		if a.By.Cache != "" {
			m["cacheStorageCacheName"], m["fromDiskCache"] = a.By.Cache, true
		}
	}
	return m
}

// memoryCached is for what Blink has a cache of its own for (MemoryCache); the rest
// comes from that of the network, which the protocol calls the disk.
func memoryCached(resource string) bool {
	switch resource {
	case "Stylesheet", "Script", "Image", "Font":
		return true
	}
	return false
}

// step is told by the fetcher (fetch.Watch).
func (n *network) step(step any) {
	if t, ok := step.(*content.FrameStep); ok && (n.s.follow == nil || !n.s.follow.hears()) {
		n.framed(t) // else Page calls it once the client knows
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.early(step) {
		n.tell(step)
	}
}

// early keeps step if it is of a page that the client doesn't know yet: at
// Page.frameNavigated, which comes first in Chromium, it starts a new list.
func (n *network) early(step any) bool {
	id := ""
	switch t := step.(type) {
	case *fetch.Sent:
		id = t.ID
		switch {
		case t.Kind == "document" && t.Frame == "":
			n.tellHeld(math.MaxInt64)
			n.next = t.ID
			return false
		case t.Document == n.page, n.open[id] != nil, len(n.held) == 0 && (t.Document != n.next || n.next == n.page):
			return false
		}
	case *fetch.Answered:
		id = t.ID
	case *fetch.Came:
		id = t.ID
	case *fetch.Here:
		id = t.ID
	case *fetch.Event:
		id = t.ID
	case *fetch.Ended:
		id = t.ID
	case *fetch.ScriptBack:
		id = t.ID
	}
	if id == "" || len(n.held) == 0 && n.next == "" || n.open[id] != nil {
		return false
	}
	now := clock.Now()
	if _, asks := step.(*fetch.Sent); !asks && !slices.ContainsFunc(n.held, func(h heldStep) bool { return h.id == id }) {
		return false
	}
	if len(n.held) == 0 { // the page may never be there, or not be told
		n.from = now
		time.AfterFunc(heldFor, func() { n.letGoOf(now) })
	}
	n.held = append(n.held, heldStep{step, id, n.s.arrivals.Add(1)})
	return true
}

// letGoOf tells what is held if that began at at.
func (n *network) letGoOf(at time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.held) > 0 && n.from.Equal(at) {
		n.tellHeld(math.MaxInt64)
		n.next = ""
	}
}

func (n *network) letGo(till int64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.tellHeld(till)
	if len(n.held) == 0 && till == math.MaxInt64 {
		n.next = ""
	}
}

func (n *network) tellHeld(till int64) {
	for len(n.held) > 0 && n.held[0].nr < till {
		step := n.held[0].step
		n.held = n.held[1:]
		n.tell(step)
	}
}

func (n *network) tell(step any) {
	switch t := step.(type) {
	case *fetch.Sent:
		n.goes(t)
	case *fetch.ScriptOf:
		n.open[t.ID] = &request{id: t.ID, sent: t.Sent, unposted: true, script: t}
	case *fetch.ScriptBack:
		if r := n.open[t.ID]; r != nil {
			n.scriptBack(r)
		}
	case *fetch.Answered:
		if r := n.open[t.ID]; r != nil && t.Handed {
			n.extra(r, t)
			r.passed = append(r.passed, t)
		} else if r != nil {
			n.answered(r, t)
		}
	case *fetch.Came:
		if r := n.open[t.ID]; r != nil && t.Handed {
			r.passed = append(r.passed, t)
		} else {
			n.loads(t.ID, t)
		}
	case *fetch.Here:
		n.loads(t.ID, t)
	case *fetch.Event:
		if n.open[t.ID] != nil {
			n.s.Event("Network.eventSourceMessageReceived", map[string]any{"requestId": t.ID, "timestamp": Timestamp(t.At), "eventName": t.Name, "eventId": t.Last, "data": t.Data})
		}
	case *fetch.Ended:
		if r := n.open[t.ID]; r != nil && t.Handed {
			r.passed = append(r.passed, t)
		} else {
			if r != nil {
				n.scriptBack(r)
			}
			n.loads(t.ID, t)
		}
	case *content.FrameStep:
		if t.Event == "frameAttached" || t.Event == "frameNavigated" { // a frame begins with an empty document
			n.s.Event("Network.policyUpdated", map[string]any{})
		}
	}
}

func (n *network) loaded(r *request, step any) {
	switch t := step.(type) {
	case *fetch.Came:
		if r.head != nil && r.sent.Kind != "prefetch" && !r.refused() { // no renderer gets that body
			e := map[string]any{"requestId": t.ID, "timestamp": Timestamp(t.At), "dataLength": t.Bytes, "encodedDataLength": t.Wire}
			if r.stream && 0 < t.Bytes && t.Bytes <= len(t.Body) {
				e["data"] = base64.StdEncoding.EncodeToString(t.Body[len(t.Body)-t.Bytes:])
			}
			if t.Bytes > 0 && !r.gone && !n.lastsOnly {
				r.came = t.Body
			}
			n.s.Event("Network.dataReceived", e)
			if size := r.head.Header.Get("Content-Length"); t.Bytes > 0 && r.head.Header.Get("Content-Encoding") == "" && size == strconv.Itoa(len(t.Body)) {
				n.isHere(r, t.Body)
			}
		}
	case *fetch.Here:
		n.isHere(r, t.Body)
	case *fetch.Ended:
		n.ended(r, t)
	}
}

// isHere notes that b is all of r's body, though r has not ended yet. A client may ask for it.
func (n *network) isHere(r *request, b []byte) {
	if r.here || r.head == nil || r.refused() {
		return
	}
	if n.lasts {
		n.s.root.lasting.add(&request{id: r.id, body: b, whole: true})
	}
	if !r.gone && !n.lastsOnly && len(b) <= min(n.all, n.each) {
		r.came, r.here = b, true
	}
}

// ofWorker is step for what a worker of the page requests that is a target of its own. Its
// session hears all but the headers as they went over the wire, which the page's does.
func (n *network) ofWorker(step any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch t := step.(type) {
	case *fetch.Sent:
		if r := n.away[t.ID]; r != nil && t.Redirect != nil {
			n.extra(r, t.Redirect)
		}
		if n.away == nil {
			n.away = map[string]*request{}
		}
		n.away[t.ID] = &request{id: t.ID, sent: t}
	case *fetch.Answered:
		if r := n.away[t.ID]; r != nil {
			n.extra(r, t)
		}
	case *fetch.Ended:
		if r := n.away[t.ID]; r != nil && t.Err != nil && !r.told && r.sent.Wire && !t.Unsent {
			n.sentExtra(r, joined(r.sent.Header, wire.Spelled))
		}
		delete(n.away, t.ID)
	}
}

// extraEvent sends an event with extra information, unless the page's session does.
func (n *network) extraEvent(name string, e map[string]any) {
	if w := n.s.worker(); w == nil || w.Kind() != "worker" {
		n.s.Event(name, e)
	}
}

// scriptBack tells of the answer to r, which no worker takes.
func (n *network) scriptBack(r *request) {
	steps := r.passed
	r.passed = nil
	r.back = len(steps) > 0
	for _, step := range steps {
		switch t := step.(type) {
		case *fetch.Answered:
			b := *t
			b.Handed = false
			n.tell(&b)
		case *fetch.Came:
			b := *t
			b.Handed = false
			n.tell(&b)
		case *fetch.Ended:
			b := *t
			b.Handed = false
			n.tell(&b)
		}
	}
}

func (n *network) goes(t *fetch.Sent) {
	r := n.open[t.ID]
	led := r != nil && t.Redirect != nil
	if led {
		n.extra(r, t.Redirect)
	}
	was, old := r != nil, r
	r = &request{id: t.ID, sent: t}
	n.open[t.ID] = r
	if old != nil { // an answer led on
		n.size -= old.held()
		old.body, old.unposted = nil, true
	}
	r.unposted = len(t.Body) == 0 || !n.keep(r, len(t.Body))
	if t.Told && was {
		return
	}
	shown := joined(pageHeaders(t), wire.Spelled)
	address, fragment, _ := strings.Cut(t.URL, "#")
	asked := map[string]any{
		"url": address, "method": t.Method, "headers": shown, "initialPriority": priority(t),
		"referrerPolicy": cmp.Or(t.Policy, "strict-origin-when-cross-origin"), "mixedContentType": "none", "isSameSite": sameSite(t),
	}
	if t.Refused == "mixed-content" {
		asked["mixedContentType"] = "blockable"
	}
	if t.Kind == "prefetch" {
		asked["initialPriority"] = "VeryLow"
	}
	if ahead(t) {
		shown["Accept"] = t.Header.Get("Accept")
		delete(shown, "User-Agent")
		delete(asked, "mixedContentType")
		delete(asked, "isSameSite")
	}
	if fragment != "" {
		asked["urlFragment"] = "#" + fragment
	}
	if len(t.Body) > 0 {
		asked["hasPostData"] = true
		if !t.Mixed && (n.most.Load() == 0 || int64(len(t.Body)) <= n.most.Load()) { // else it is asked for with getRequestPostData
			asked["postDataEntries"] = []any{map[string]any{"bytes": base64.StdEncoding.EncodeToString(t.Body)}}
			asked["postData"] = posts(t.Body)
		}
	}
	by := map[string]any{"type": "other"}
	switch {
	case t.Kind == "preflight":
		by = map[string]any{"type": "preflight", "requestId": strings.TrimSuffix(t.ID, ".preflight"), "url": address}
	case t.By != nil && !(led && len(t.By.Stack) > 0): // no script runs when an answer leads elsewhere
		by["type"] = t.By.Type
		if t.By.URL != "" {
			by["url"] = t.By.URL
		}
		if t.By.Line > 0 {
			by["lineNumber"], by["columnNumber"] = t.By.Line-1, t.By.Col-1
		}
		if len(t.By.Stack) > 0 {
			stack := t.By.Stack
			if typeOfSent(t) == "Document" { // of a page only what led there directly is told (FrameScheduledNavigation)
				stack = slices.DeleteFunc(slices.Clone(stack), func(s fetch.StackFrame) bool { return s.Led > 1 })
			}
			if !n.s.target.Watch().WholeStacks() {
				inner := 0
				for inner < len(stack) && !stack[inner].Async {
					inner++
				}
				if inner > 1 {
					stack = append(slices.Clone(stack[:1]), stack[inner:]...)
				}
			}
			by["stack"] = stackTrace(stack)
		}
	}
	e := map[string]any{
		"requestId": t.ID, "loaderId": t.Document, "documentURL": t.Page, "request": asked, "timestamp": Timestamp(t.At),
		"wallTime": float64(t.At.UnixMicro()) / 1e6, "initiator": by, "redirectHasExtraInfo": led && t.Redirect.Sent != nil,
		"type": typeOfSent(t), "frameId": n.s.frameID(t.Frame), "hasUserGesture": t.Gesture && t.Header.Get("Sec-Fetch-Site") != "none", // that is an address of the user's
	}
	if t.By != nil && t.By.Blocks != "" && (e["type"] == "Script" || e["type"] == "Stylesheet") {
		e["renderBlockingBehavior"] = t.By.Blocks
	}
	if t.Kind == "preflight" {
		for _, name := range []string{"Accept", "Sec-Fetch-Mode"} {
			shown[name] = t.Header.Get(name)
		}
		delete(shown, "Referer")
		delete(asked, "mixedContentType")
		delete(asked, "isSameSite")
		e["documentURL"], e["loaderId"], e["type"] = address, "", "Other"
		delete(e, "frameId")
	}
	if workerScript(t) { // told by the browser's process (NetworkHandler::RequestSent)
		e["loaderId"], e["documentURL"] = "", address
		asked["initialPriority"], asked["headers"] = "VeryLow", asksForScript(t)
		delete(asked, "mixedContentType")
		delete(asked, "isSameSite")
		e["initiator"] = map[string]any{"type": "other", "url": t.Page}
	}
	if browsers(t) {
		delete(e, "frameId")
		delete(e, "renderBlockingBehavior")
	}
	if led {
		e["redirectResponse"] = n.response(t.Redirect)
	}
	n.s.Event("Network.requestWillBeSent", e)
}

func workerScript(t *fetch.Sent) bool {
	return t.Kind == "worker" || t.Kind == "sharedworker" || t.Kind == "serviceworker"
}

func asksForScript(t *fetch.Sent) map[string]string {
	h := map[string]string{"Accept": "*/*"}
	if t.Kind == "serviceworker" {
		h["Service-Worker"] = "script"
	}
	return h
}

func sameSite(t *fetch.Sent) bool {
	a, err := url.Parse(t.Page)
	b, err2 := url.Parse(strings.TrimPrefix(t.URL, "blob:"))
	return !t.Apart && err == nil && err2 == nil && fetch.SameSite(a, b)
}

func (n *network) sentExtra(r *request, headers any) {
	e := map[string]any{
		"requestId": r.id, "associatedCookies": associated(r.sent.Cookies), "siteHasCookieInOtherPartition": r.sent.Elsewhere, "headers": headers,
		"connectTiming": map[string]any{"requestTime": Timestamp(cmp.Or(r.sent.Out, r.sent.At))},
	}
	if r.sent.Rule != "" {
		e["appliedNetworkConditionsId"] = r.sent.Rule
	}
	if c := r.sent.Client; c != nil {
		policy := "PermissionBlock"
		switch {
		case c.Free:
			policy = "Allow"
		case !c.Secure:
			policy = "BlockFromInsecureToMorePrivate"
		}
		e["clientSecurityState"] = map[string]any{"initiatorIsSecureContext": c.Secure, "initiatorIPAddressSpace": spaceName(c.Space), "localNetworkAccessRequestPolicy": policy}
	}
	n.extraEvent("Network.requestWillBeSentExtraInfo", e)
}

func spaceName(space string) string {
	switch space {
	case "local":
		return "Local"
	case "loopback":
		return "Loopback"
	}
	return "Public"
}

// extra tells of the headers as they went over the wire.
func (n *network) extra(r *request, a *fetch.Answered) {
	if a.Sent == nil || r.back || r.script != nil {
		return
	}
	if !r.told {
		r.told = true
		n.sentExtra(r, sentHeaders(a, r.sent.Method, len(r.sent.Body)))
	}
	if r.ahead {
		r.ahead = false // already told
		return
	}
	if r.ahead = a.Ahead; a.Server != nil {
		a = a.Server
	}
	e := map[string]any{
		"requestId": r.id, "blockedCookies": refusedCookies(a.Refused), "exemptedCookies": []any{}, "headers": joined(a.Header, spelling(a.Protocol)),
		"resourceIPAddressSpace": spaceName(a.Space), "statusCode": a.Status,
	}
	if a.Text != "" {
		e["headersText"] = a.Text
	}
	if site, cross := cookies.TopSite(a.Partition); site != "" {
		e["cookiePartitionKey"], e["cookiePartitionKeyOpaque"] = partitionKey{site, cross}, false
	}
	n.extraEvent("Network.responseReceivedExtraInfo", e)
}

func (n *network) answered(r *request, a *fetch.Answered) {
	if a.Ahead {
		n.extra(r, a)
		return
	}
	if a.Kept == "memory" && !memoryCached(typeOfSent(r.sent)) {
		b := *a
		b.Kept = "disk"
		a = &b
	}
	if h := a.Header; typeOfSent(r.sent) == "Stylesheet" && strings.EqualFold(strings.TrimSpace(h.Get("X-Content-Type-Options")), "nosniff") {
		kind, _, _ := strings.Cut(h.Get("Content-Type"), ";")
		r.denied = !strings.EqualFold(strings.TrimSpace(kind), "text/css") // ResourceLoader::CheckResponseNosniff
	}
	if a.Barred || r.denied {
		n.extra(r, a)
		return
	}
	r.head = a
	n.keepCertificate(r, a)
	if a.Kept == "memory" {
		n.s.Event("Network.requestServedFromCache", map[string]any{"requestId": r.id})
	}
	n.extra(r, a)
	head := n.response(a)
	if a.Given && head["mimeType"] == "" && typeOfSent(r.sent) == "Document" { // which is sniffed
		head["mimeType"] = "text/plain"
	}
	if ahead(r.sent) {
		head["fromPrefetchCache"] = true
	}
	if r.sent.Redirect != nil && !strings.HasPrefix(a.URL, "https:") {
		head["securityState"] = "unknown" // Chromium asks for it only at the first address
	}
	e := map[string]any{
		"requestId": r.id, "loaderId": r.sent.Document, "timestamp": Timestamp(a.At), "type": typeOfSent(r.sent),
		"response": head, "hasExtraInfo": a.Sent != nil, "frameId": n.s.frameID(r.sent.Frame),
	}
	if workerScript(r.sent) {
		e["loaderId"] = ""
	}
	if s := r.script; s != nil { // told by the loader of the worker
		e["hasExtraInfo"] = s.Asked && a.Sent != nil && r.sent.Kind != "serviceworker"
		delete(e, "frameId")
		head["connectionReused"], head["connectionId"] = false, 0
		if https := strings.HasPrefix(a.URL, "https:"); !https || !s.Asked && r.sent.Kind != "serviceworker" { // nobody asked about it then
			head["securityState"] = "unknown"
			delete(head, "securityDetails")
		}
	}
	if r.sent.Kind == "preflight" { // the network's process tells of it, which knows of no frames
		e["loaderId"], e["type"] = "", "Preflight"
		delete(e, "frameId")
	}
	if browsers(r.sent) {
		delete(e, "frameId")
	}
	n.s.Event("Network.responseReceived", e)
	if typeOfSent(r.sent) == "Document" && r.refused() { // no page comes of it, however long the file goes on
		r.toFile = true
		n.s.Event("Network.loadingFailed", map[string]any{"requestId": r.id, "timestamp": Timestamp(a.At), "type": "Document", "errorText": "net::ERR_ABORTED", "canceled": true})
	}
}

// refused says whether the page takes nothing of an answer because of its status: pictures,
// media, subtitles, scripts' requests and prefetches are taken whatever it is.
func (r *request) refused() bool {
	if r.denied {
		return true
	}
	if r.head == nil || ahead(r.sent) {
		return false
	}
	if typeOfSent(r.sent) == "Document" {
		return r.head.Status == 204 || r.head.Status == 205 || r.head.Status < 400 && saves(r.head)
	}
	if r.head.Status < 400 {
		return false
	}
	switch typeOfSent(r.sent) {
	case "Script", "Stylesheet", "Font":
		return true
	}
	return false
}

func (n *network) ended(r *request, t *fetch.Ended) {
	r.ended, r.stream, r.here = true, false, false
	if r.gone {
		defer delete(n.open, r.id)
	}
	if r.toFile {
		r.failed = true
		return
	}
	if t.Err != nil {
		r.failed = true
		if !r.told && r.sent.Wire && !t.Unsent { // it went out, and nothing came
			r.told = true
			n.sentExtra(r, joined(r.sent.Header, wire.Spelled))
		}
		e := map[string]any{"requestId": r.id, "timestamp": Timestamp(t.At), "type": typeOfSent(r.sent), "errorText": errorText(t.Err), "canceled": errorText(t.Err) == "net::ERR_ABORTED"}
		if e["errorText"] == "net::ERR_BLOCKED_BY_CLIENT" { // a client had it fail
			if e["blockedReason"] = "inspector"; e["type"] != "Document" {
				e["errorText"] = "net::ERR_BLOCKED_BY_CLIENT.Inspector"
			}
		}
		if errors.Is(t.Err, fetch.ErrInspector) {
			e["errorText"], e["blockedReason"] = "", "inspector"
		}
		if refused := (*fetch.CORSError)(nil); errors.As(t.Err, &refused) {
			code, parameter := refused.Status()
			e["corsErrorStatus"] = map[string]any{"corsError": code, "failedParameter": parameter}
		}
		if refused := (*fetch.RefusedError)(nil); errors.As(t.Err, &refused) {
			e["errorText"], e["blockedReason"] = "", refused.Rule
		}
		if blocked := (*fetch.BlockedError)(nil); errors.As(t.Err, &blocked) && blockedReasons[blocked.Reason] != "" {
			e["blockedReason"], e["errorText"] = blockedReasons[blocked.Reason], blocked.Error()
		}
		n.s.Event("Network.loadingFailed", e)
		return
	}
	if r.refused() { // the page's own end of it (ResourceError::HttpError)
		n.s.Event("Network.loadingFailed", map[string]any{"requestId": r.id, "timestamp": Timestamp(t.At), "type": typeOfSent(r.sent), "errorText": "net::ERR_ABORTED", "canceled": true})
		return
	}
	r.body, r.whole, r.came = t.Body, t.Whole, nil
	if n.lasts {
		n.s.root.lasting.add(r)
	}
	itself := false // the page has it
	switch typeOfSent(r.sent) {
	case "Stylesheet", "Script", "Image", "Font":
		itself = true
	}
	if n.lastsOnly && !itself {
		r.body, r.left = nil, true
	}
	if r.gone {
		r.body = nil
	}
	if b := r.body; len(b) > 0 {
		if r.body = nil; !itself && !r.evicted && len(b) > n.all && len(b) <= n.each {
			// Blink has no room for the parts then, but for the end, which is empty: that is the body
		} else if r.evicted || !n.keep(r, len(b)) {
			r.whole = false
		} else if r.evicted { // to make room for itself
			r.whole = false
			n.size -= len(b)
		} else {
			r.body = b
		}
	}
	body := t.WireBytes
	if r.head != nil {
		body = max(0, body-max(0, r.head.Encoded))
	}
	if body > 0 && (r.head == nil || r.head.Protocol != "file") && typeOfSent(r.sent) != "Document" && !ahead(r.sent) { // known only now, for all parts together
		n.s.Event("Network.dataReceived", map[string]any{"requestId": r.id, "timestamp": Timestamp(t.At), "dataLength": 0, "encodedDataLength": body})
	}
	all := t.WireBytes
	if t.Own != nil {
		all, body = t.Own.All, t.Own.Body
	}
	done := func() {
		n.s.Event("Network.loadingFinished", map[string]any{"requestId": r.id, "timestamp": Timestamp(t.At), "encodedDataLength": all, "encodedBodyLength": body})
	}
	if n.soon(r) {
		n.ends = append(n.ends, heldEnd{r, done})
		return
	}
	done()
}

// soon reports whether the client doesn't know the document of r yet, in a frame. early is
// for the page of the tab.
func (n *network) soon(r *request) bool {
	of, frame := r.sent.Document, r.sent.Frame
	if frame == "" {
		return false
	}
	doc := n.open[of]
	if of == r.id || doc == nil || doc.gone || doc.sent.Frame != frame {
		return false
	}
	if frame == n.s.FrameID() {
		return of != n.page
	}
	return of != n.seen[frame]
}

// framed comes after the client has been told of a step of a frame.
func (n *network) framed(t *content.FrameStep) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch t.Event {
	case "frameNavigated":
		n.seen[t.Frame] = t.Info.Loader
		n.settles(t.Frame, false)
	case "frameDetached":
		n.settles(t.Frame, t.Why == "swap")
		delete(n.seen, t.Frame)
	case "frameStoppedLoading": // it may show nothing of that
		n.settles(t.Frame, false)
	default:
		return
	}
	n.release(func(r *request) bool { return r.sent.Frame == t.Frame })
}

// release tells of the held ends that are ready.
func (n *network) release(ready func(*request) bool) {
	n.ends = slices.DeleteFunc(n.ends, func(h heldEnd) bool {
		if !ready(h.of) {
			return false
		}
		h.tell()
		return true
	})
}

// errorText is Chromium's name of err.
// blockedReasons are the protocol's names for a fetch.BlockedError.Reason.
var blockedReasons = map[string]string{
	fetch.NotSameOrigin: "corp-not-same-origin", fetch.NotSameSite: "corp-not-same-site", fetch.FrameNeedsCOEP: "coep-frame-resource-needs-coep-header",
	fetch.NotSameOriginByCOEP: "corp-not-same-origin-after-defaulted-to-same-origin-by-coep", fetch.SandboxedOpener: "coop-sandboxed-iframe-cannot-navigate-to-coop-page",
}

func errorText(err error) string {
	if errors.Is(err, context.Canceled) {
		return "net::ERR_ABORTED"
	}
	return "net::" + strings.TrimPrefix(fetch.ErrorCode(err), "NET::")
}

var errNoRequest = errors.New("No resource with given identifier found")

// find is the request that a command names.
func (n *network) find(c *Call) (*request, error) {
	var in struct {
		RequestID string `json:"requestId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	r := n.open[in.RequestID]
	if r == nil || r.gone {
		return nil, errNoRequest
	}
	return r, nil
}

// text is r's body, if it is one that is shown as text.
func (n *network) text(p *content.Page, r *request) (text string, plain bool, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case !r.ended && !r.here || r.head == nil || r.left || r.failed:
		return "", false, errors.New("No data found for resource with given identifier")
	case !r.whole && !r.here:
		return "", false, errors.New("Request content was evicted from inspector cache")
	}
	body := r.body
	if r.here {
		body = r.came
	}
	kind := r.head.Header.Get("Content-Type")
	if r.head.Protocol == "blob" {
		kind = cmp.Or(kind, "text/plain")
	}
	if len(body) == 0 {
		return "", true, nil
	}
	if t := typeOfSent(r.sent); p != nil && (t == "Script" || t == "Stylesheet") { // they may have the encoding of the page
		return p.Decoded(kind, body), true, nil
	}
	if typeOfSent(r.sent) == "Document" {
		return content.Decoded(kind, body), true, nil
	}
	if text, plain = rawText(kind, body); !plain {
		text = base64.StdEncoding.EncodeToString(body)
	}
	return text, plain, nil
}

// feeds are plain text for Chromium (URLLoader::StartReading in url_loader.cc).
var feeds = map[string]bool{"application/rss+xml": true, "application/atom+xml": true}

// rawText is the body that a script has got, if its Content-Type is one of text and
// nothing is lost by decoding it (CreateResourceTextDecoder in inspector_page_agent.cc).
func rawText(contentType string, body []byte) (text string, ok bool) {
	kind, params, _ := strings.Cut(strings.ToLower(contentType), ";")
	kind = strings.TrimSpace(kind)
	if feeds[kind] {
		kind = "text/plain"
	}
	or := ""
	switch {
	case strings.Contains(params, "charset="):
		or = "ISO-8859-1" // if it is no encoding
	case kind == "text/html", strings.HasSuffix(kind, "/xml"), strings.HasSuffix(kind, "+xml"),
		strings.HasSuffix(kind, "/json"), strings.HasSuffix(kind, "+json"), strings.HasSuffix(kind, "javascript"), strings.HasSuffix(kind, "ecmascript"):
	case strings.HasPrefix(kind, "text/"):
		or = "ISO-8859-1"
	default:
		return "", false
	}
	text = content.DecodedOr(contentType, body, or)
	return text, utf8.ValidString(text) && (!strings.ContainsRune(text, utf8.RuneError) || strings.HasSuffix(string(body), text))
}

func textual(resource, contentType string) bool {
	switch resource {
	case "Document", "Stylesheet", "Script":
		return true
	}
	kind, _, _ := strings.Cut(strings.ToLower(contentType), ";")
	kind = strings.TrimSpace(kind)
	return strings.HasPrefix(kind, "text/") || strings.HasSuffix(kind, "json") || strings.HasSuffix(kind, "xml") ||
		strings.HasSuffix(kind, "javascript") || kind == "application/x-www-form-urlencoded" || kind == "application/json+protobuf"
}

type bodyAnswer struct {
	Body  string `json:"body"`
	Coded bool   `json:"base64Encoded"`
}

func (n *network) body(c *Call) (any, error) {
	if b, ok, err := n.lastingOf(c); err != nil {
		return nil, err
	} else if ok {
		if utf8.Valid(b) {
			return bodyAnswer{string(b), false}, nil
		}
		return bodyAnswer{base64.StdEncoding.EncodeToString(b), true}, nil
	}
	r, err := n.find(c)
	if err != nil {
		return nil, err
	}
	text, plain, err := n.text(c.Page, r)
	if err != nil {
		return nil, err
	}
	return bodyAnswer{text, !plain}, nil
}

// streams has the client told of the body of a request as it comes, and gives what is there.
func (n *network) streams(c *Call) (any, error) {
	r, err := n.find(c)
	if errors.Is(err, errNoRequest) {
		return nil, invalid("Request with the provided ID does not exists")
	}
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if r.ended && !r.failed {
		return nil, invalid("Request with the provided ID has already finished loading")
	}
	r.stream = !r.ended
	return map[string]any{"bufferedData": base64.StdEncoding.EncodeToString(r.came)}, nil
}

// posts is b as Chromium reads it: what is no UTF-8 is Latin-1.
func posts(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	l := make([]rune, len(b))
	for i, c := range b {
		l[i] = rune(c)
	}
	return string(l)
}

func (n *network) posted(c *Call) (any, error) {
	r, err := n.find(c)
	if errors.Is(err, errNoRequest) {
		return nil, errors.New("No resource with given id was found")
	}
	if err != nil {
		return nil, err
	}
	if len(r.sent.Body) == 0 || r.unposted {
		return nil, errors.New("No post data available for the request")
	}
	if !utf8.Valid(r.sent.Body) {
		return map[string]any{"postData": base64.StdEncoding.EncodeToString(r.sent.Body), "base64Encoded": true}, nil
	}
	return map[string]any{"postData": string(r.sent.Body), "base64Encoded": false}, nil
}

func (n *network) search(c *Call) (any, error) {
	var in searchFor
	if b, ok, err := n.lastingOf(c); err != nil {
		return nil, err
	} else if ok {
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		if !utf8.Valid(b) {
			return map[string]any{"result": []any{}}, nil
		}
		return in.in(string(b))
	}
	r, err := n.find(c)
	if err == nil {
		err = c.Bind(&in)
	}
	if err != nil {
		return nil, err
	}
	text, plain, err := n.text(c.Page, r)
	if err != nil {
		return nil, err
	}
	if !plain {
		return map[string]any{"result": []any{}}, nil
	}
	return in.in(narrow(text))
}

// narrow is text as V8 looks through it: where every character fits in a byte, those past
// ASCII are taken for negative numbers (toString16 in its string-util.cc), and not found.
func narrow(text string) string {
	if strings.ContainsFunc(text, func(r rune) bool { return r > 0xFF }) {
		return text
	}
	return strings.Map(func(r rune) rune {
		if r >= 0x80 {
			return 0xFF00 | r
		}
		return r
	}, text)
}

type searchFor struct {
	Query         string `json:"query"`
	CaseSensitive bool   `json:"caseSensitive"`
	IsRegex       bool   `json:"isRegex"`
}

// in finds the lines of text.
func (in searchFor) in(text string) (any, error) {
	found := []any{}
	if !in.IsRegex {
		in.Query = regexp.QuoteMeta(in.Query)
	}
	if !in.CaseSensitive {
		in.Query = "(?i)" + in.Query
	}
	re, err := regexp.Compile(in.Query)
	if err != nil {
		return nil, err
	}
	for i, line := range strings.Split(text, "\n") {
		if re.MatchString(line) {
			found = append(found, map[string]any{"lineNumber": i, "lineContent": strings.TrimSuffix(line, "\r")})
		}
	}
	return map[string]any{"result": found}, nil
}

// has is the last answer from address of which there is all, or nil.
func (n *network) has(address string) *fetch.Response {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, r := range slices.Backward(n.kept) {
		if at, _, _ := strings.Cut(r.sent.URL, "#"); at == address && r.whole && !r.gone && r.head != nil && r.head.Status < 300 {
			return &fetch.Response{Header: r.head.Header, Body: r.body}
		}
	}
	return nil
}
