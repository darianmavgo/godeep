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
	"godeep/pkg/web/wire"
)

func init() { Register("Network", newNetwork) }

// network tells of the requests of the tab (InspectorNetworkAgent and NetworkHandler),
// from when the client asks for it, as in Chromium: what came before isn't known.
type network struct {
	icons playerIcons
	s     *Session
	stop  func() // nil: it isn't enabled

	mu   sync.Mutex // requests end on goroutines of their own
	open map[string]*request
	away map[string]*request // of workers, see ofWorker
	kept []*request          // with a body, the oldest first
	past func()              // ends "Disable cache"; nil: it's off
	size int                 // of these
	page string              // the loader of the page shown
	next string              // that of the one on its way
	held []heldStep          // of its files, until the client knows of the page
	from time.Time           // when held began
	ends []heldEnd           // of files of frames, the oldest first
	seen map[string]string   // the loader of what a frame shows, by the frame

	given   map[string]*handed // by the frame
	listens atomic.Bool        // it is enabled

	lasting lastingBodies
}

// heldEnd is the end of a request of a document that the client doesn't know yet. We load
// style sheets and scripts before that; Chromium shows the document first, and the client
// forgets what has ended when it hears of one.
type heldEnd struct {
	of   *request
	tell func()
}

// networkKeeps is how much of all bodies is kept, as in Chromium.
const networkKeeps = 200 << 20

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
	ended  bool
	body   []byte
	whole  bool
	denied bool // as a style sheet, by its type
	gone   bool // with its page: the client can ask for nothing of it
	left   bool // the body is with network.lasting, or nowhere

	// See networkhanded.go, for the document of a frame.
	steps  []any
	handed *handed

	failed bool

	came   []byte // the body until now, of one that has no end or a bad one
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
			"setBypassServiceWorker":         n.bypassWorkers,
			"setCacheDisabled":               n.noCache,
			"setAttachDebugStack":            n.debugStack,
			"replayXHR":                      n.replay,
			"loadNetworkResource":            n.load,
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
		Most *int  `json:"maxTotalBufferSize"`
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
	if n.stop == nil {
		w := n.s.target.Watch()
		listens, workers, looks := w.Listen(n.step), w.ListenWorkers(n.ofWorker), w.Networks()
		n.stop = func() { listens(); workers(); looks() }
		n.icons.start()
	}
	n.listens.Store(true)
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
	n.mu.Lock()
	defer n.mu.Unlock()
	n.open, n.away, n.kept, n.size, n.held, n.ends = map[string]*request{}, nil, nil, 0, nil, nil
	n.lasting.on = false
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
	switch {
	case err != nil || u.Scheme == "":
		return nil, invalid("The url must be valid")
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, invalid("Unsupported URL scheme")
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
	if err := p.LoadForTools(u, cache, credentials, func(res *fetch.Response, err error) {
		out := map[string]any{"success": err == nil}
		if err != nil {
			name := errorText(err)
			if bad := (*fetch.StatusError)(nil); errors.As(err, &bad) {
				name = "net::ERR_HTTP_RESPONSE_CODE_FAILURE"
			}
			out["netErrorName"], out["netError"] = name, cmp.Or(netErrors[strings.TrimPrefix(name, "net::ERR_")], -2)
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

// netErrors are the numbers of the errors that Gomium has (net/base/net_error_list.h).
var netErrors = map[string]int{
	"ABORTED": -3, "ACCESS_DENIED": -10, "ADDRESS_UNREACHABLE": -109, "BAD_SSL_CLIENT_AUTH_CERT": -117, "BLOCKED_BY_CLIENT": -20,
	"BLOCKED_BY_LOCAL_NETWORK_ACCESS_CHECKS": -385, "BLOCKED_BY_RESPONSE": -27, "CERT_AUTHORITY_INVALID": -202, "CERT_COMMON_NAME_INVALID": -200,
	"CERT_DATE_INVALID": -201, "CERT_INVALID": -207, "CONNECTION_ABORTED": -103, "CONNECTION_CLOSED": -100, "CONNECTION_FAILED": -104,
	"CONNECTION_REFUSED": -102, "CONNECTION_RESET": -101, "CONNECTION_TIMED_OUT": -118, "CONTENT_LENGTH_MISMATCH": -354, "EMPTY_RESPONSE": -324,
	"FAILED": -2, "FILE_NOT_FOUND": -6, "HTTP_RESPONSE_CODE_FAILURE": -379, "INTERNET_DISCONNECTED": -106, "INVALID_HTTP_RESPONSE": -370,
	"NAME_NOT_RESOLVED": -105, "NETWORK_ACCESS_DENIED": -138, "SSL_PROTOCOL_ERROR": -107, "SSL_VERSION_OR_CIPHER_MISMATCH": -113, "TIMED_OUT": -7,
	"TOO_MANY_REDIRECTS": -310, "UNSAFE_PORT": -312,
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
	case "image_early", "script_late", "style_low":
		return "Medium"
	case "image_seen":
		return "High"
	case "script_deferred":
		return "Low"
	case "style_unused":
		return "VeryLow"
	}
	switch resourceType(s.Kind) {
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
	if strings.HasPrefix(protocol, "http/1") || protocol == "data" {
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
	if a.Server != nil { // the network found that out before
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
	if u, err := url.Parse(a.URL); err == nil && fetch.Trustworthy(u) {
		safe = "secure"
		if u.Scheme == "https" && a.Kept == "" && a.TLS != nil && len(a.TLS.VerifiedChains) == 0 {
			safe = "insecure" // taken in spite of its certificate
		}
	}
	if a.Given && strings.HasPrefix(a.URL, "https:") { // there is no certificate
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
	if d := securityDetails(a.TLS, a.Protocol); d != nil && !a.Given {
		m["securityDetails"] = d
	}
	timing(a.Timing, m)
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
	case *fetch.Event:
		id = t.ID
	case *fetch.Ended:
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
	case *fetch.Answered:
		if r := n.open[t.ID]; r != nil {
			n.answered(r, t)
		}
	case *fetch.Came:
		n.loads(t.ID, t)
	case *fetch.Event:
		if n.open[t.ID] != nil {
			n.s.Event("Network.eventSourceMessageReceived", map[string]any{"requestId": t.ID, "timestamp": Timestamp(t.At), "eventName": t.Name, "eventId": t.Last, "data": t.Data})
		}
	case *fetch.Ended:
		n.loads(t.ID, t)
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
			if t.Bytes > 0 && !r.gone && !n.lasting.on {
				r.came = t.Body
			}
			n.s.Event("Network.dataReceived", e)
		}
	case *fetch.Ended:
		n.ended(r, t)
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

func (n *network) goes(t *fetch.Sent) {
	r := n.open[t.ID]
	led := r != nil && t.Redirect != nil
	if led {
		n.extra(r, t.Redirect)
	}
	was := r != nil
	r = &request{id: t.ID, sent: t}
	n.open[t.ID] = r
	if t.Told && was {
		return
	}
	shown := joined(pageHeaders(t), wire.Spelled)
	address, fragment, _ := strings.Cut(t.URL, "#")
	asked := map[string]any{
		"url": address, "method": t.Method, "headers": shown, "initialPriority": priority(t),
		"referrerPolicy": "strict-origin-when-cross-origin", "mixedContentType": "none", "isSameSite": sameSite(t),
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
		asked["postDataEntries"] = []any{map[string]any{"bytes": base64.StdEncoding.EncodeToString(t.Body)}}
		if len(t.Body) <= 64<<10 && utf8.Valid(t.Body) { // more is asked for with getRequestPostData
			asked["postData"] = string(t.Body)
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
			by["stack"] = stackTrace(t.By.Stack)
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
	if browsers(t) {
		delete(e, "frameId")
		delete(e, "renderBlockingBehavior")
	}
	if led {
		e["redirectResponse"] = n.response(t.Redirect)
	}
	n.s.Event("Network.requestWillBeSent", e)
}

func sameSite(t *fetch.Sent) bool {
	a, err := url.Parse(t.Page)
	b, err2 := url.Parse(t.URL)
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
	if a.Sent == nil {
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
	if a.Kept == "memory" {
		n.s.Event("Network.requestServedFromCache", map[string]any{"requestId": r.id})
	}
	n.extra(r, a)
	head := n.response(a)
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
	if r.sent.Kind == "preflight" { // the network's process tells of it, which knows of no frames
		e["loaderId"], e["type"] = "", "Preflight"
		delete(e, "frameId")
	}
	if browsers(r.sent) {
		delete(e, "frameId")
	}
	n.s.Event("Network.responseReceived", e)
}

// refused says whether the page takes nothing of an answer because of its status: pictures,
// media, subtitles, scripts' requests and prefetches are taken whatever it is.
func (r *request) refused() bool {
	if r.denied {
		return true
	}
	if r.head == nil || r.head.Status < 400 || ahead(r.sent) {
		return false
	}
	switch typeOfSent(r.sent) {
	case "Script", "Stylesheet", "Font":
		return true
	}
	return false
}

func (n *network) ended(r *request, t *fetch.Ended) {
	r.ended, r.stream = true, false
	if r.gone {
		defer delete(n.open, r.id)
	}
	if t.Err != nil {
		r.failed = true
		if !r.told && r.sent.Wire && !t.Unsent { // it went out, and nothing came
			r.told = true
			n.sentExtra(r, joined(r.sent.Header, wire.Spelled))
		}
		e := map[string]any{"requestId": r.id, "timestamp": Timestamp(t.At), "type": typeOfSent(r.sent), "errorText": errorText(t.Err), "canceled": errors.Is(t.Err, context.Canceled)}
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
	if n.lasting.on {
		n.lasting.add(r)
		switch typeOfSent(r.sent) {
		case "Stylesheet", "Script", "Image", "Font": // the page has them itself
		default:
			r.body, r.left = nil, true
		}
	}
	if r.gone {
		r.body = nil
	}
	if n.size += len(r.body); len(r.body) > 0 {
		n.kept = append(n.kept, r)
	}
	for n.size > networkKeeps {
		old := n.kept[0]
		n.size -= len(old.body)
		old.body, old.whole = nil, false
		n.kept = n.kept[1:]
	}
	body := t.WireBytes
	if r.head != nil {
		body = max(0, body-r.head.Encoded)
	}
	if body > 0 && typeOfSent(r.sent) != "Document" && !ahead(r.sent) { // known only now, for all parts together
		n.s.Event("Network.dataReceived", map[string]any{"requestId": r.id, "timestamp": Timestamp(t.At), "dataLength": 0, "encodedDataLength": body})
	}
	done := func() {
		n.s.Event("Network.loadingFinished", map[string]any{"requestId": r.id, "timestamp": Timestamp(t.At), "encodedDataLength": t.WireBytes, "encodedBodyLength": body})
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
	case !r.ended || r.head == nil || r.left || r.failed:
		return "", false, errors.New("No data found for resource with given identifier")
	case !r.whole:
		return "", false, errors.New("Request content was evicted from inspector cache")
	}
	kind := r.head.Header.Get("Content-Type")
	if len(r.body) == 0 {
		return "", true, nil
	}
	if t := typeOfSent(r.sent); p != nil && (t == "Script" || t == "Stylesheet") { // they may have the encoding of the page
		return p.Decoded(kind, r.body), true, nil
	}
	if typeOfSent(r.sent) == "Document" {
		return content.Decoded(kind, r.body), true, nil
	}
	if text, plain = rawText(kind, r.body); !plain {
		text = base64.StdEncoding.EncodeToString(r.body)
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

func (n *network) body(c *Call) (any, error) {
	if b, ok, err := n.lastingOf(c); err != nil {
		return nil, err
	} else if ok {
		if utf8.Valid(b) {
			return map[string]any{"body": string(b), "base64Encoded": false}, nil
		}
		return map[string]any{"body": base64.StdEncoding.EncodeToString(b), "base64Encoded": true}, nil
	}
	r, err := n.find(c)
	if err != nil {
		return nil, err
	}
	text, plain, err := n.text(c.Page, r)
	if err != nil {
		return nil, err
	}
	return map[string]any{"body": text, "base64Encoded": !plain}, nil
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

func (n *network) posted(c *Call) (any, error) {
	r, err := n.find(c)
	if err != nil {
		return nil, err
	}
	if len(r.sent.Body) == 0 {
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
