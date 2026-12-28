package devtools

import (
	"cmp"
	"context"
	"encoding/base64"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"golang.org/x/net/http/httpguts"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// Fetch: requests that wait for the client, which can change, answer or fail them. The
// local overrides of the Sources panel are made with it. After
// content/browser/devtools/protocol/fetch_handler.cc; package fetch has the holding.
//
// The page may be the one that waits, as for a script that holds up its parser, so all
// commands are direct.
//
// Not there: takeResponseBodyAsStream, which needs the domain IO.

func init() { Register("Fetch", newHolds) }

type paused struct {
	s  *Session
	nr int64 // among the holders

	mu       sync.Mutex
	on       bool
	auth     bool
	patterns []pattern
	waiting  map[string]*waiting

	changed bool // a request, or an answer

	// With the browser:
	lets  []func() // what ends it, while it holds
	count atomic.Int64
}

// pattern is a RequestPattern. No types: all.
type pattern struct {
	url      string
	types    []string
	answered bool
}

// waiting is a request that is held.
type waiting struct {
	held    *fetch.Held
	signIn  bool
	on      chan heldAnswer // one place
	read    chan func([]byte, error)
	parts   chan func() // of the body, once it is taken
	reading bool        // the whole body
	taken   bool
	stuck   bool // it was to go on without the body that was taken
	drop    func()
	settled bool
}

type heldAnswer struct {
	change         fetch.Change
	user, password string
	ok, ask        bool
}

// clients counts those that may hold requests: the last to come is the nearest to the page.
var clients atomic.Int64

func newHolds(s *Session) Part {
	h := &paused{s: s, nr: clients.Add(1), waiting: map[string]*waiting{}}
	part := Part{
		Direct: Commands{
			"enable":           h.enable,
			"disable":          func(*Call) (any, error) { h.stop(); return nil, nil },
			"continueRequest":  h.goOn,
			"continueResponse": h.goOnWith,
			"continueWithAuth": h.signedIn,
			"fulfillRequest":   h.fulfill,
			"failRequest":      h.fail,
			"getResponseBody":  h.body,

			"takeResponseBodyAsStream": h.take,
		},
		Close: h.close,
	}
	if s.whole() != nil { // the profiles are the host's
		part.Commands = Commands{"enable": h.enable}
		delete(part.Direct, "enable")
	}
	return part
}

// hold has h get the requests, those of all tabs and workers if it is with the browser.
func (h *paused) hold() {
	b := h.s.whole()
	if w := h.s.worker(); w != nil && w.Kind() == "shared_worker" {
		return // as there (crbug.com/40154954): it has what its requests go through from the start
	}
	if b == nil {
		h.s.target.Watch().Hold(h.nr, h)
		return
	}
	if h.lets != nil {
		return
	}
	h.lets = []func(){}
	for _, p := range b.profiles {
		h.holdAll(p)
	}
	b.holdMu.Lock()
	b.holding = append(b.holding, h)
	b.holdMu.Unlock()
}

func (h *paused) holdAll(p *Profile) { h.lets = append(h.lets, p.Fetcher.Hold(h, &h.count)) }

func (h *paused) let() {
	b := h.s.whole()
	if b == nil {
		h.s.target.Watch().Hold(h.nr, nil)
		return
	}
	b.holdMu.Lock()
	b.holding = slices.DeleteFunc(b.holding, func(o *paused) bool { return o == h })
	b.holdMu.Unlock()
	for _, end := range h.lets {
		end()
	}
	h.lets = nil
}

func (h *paused) enable(c *Call) (any, error) {
	var in struct {
		Patterns *[]struct {
			URL   *string `json:"urlPattern"`
			Type  string  `json:"resourceType"`
			Stage *string `json:"requestStage"`
		} `json:"patterns"`
		Auth bool `json:"handleAuthRequests"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	list := []pattern{{url: "*"}}
	if in.Patterns != nil {
		list = nil
		for _, p := range *in.Patterns {
			one := pattern{url: "*"}
			if p.URL != nil {
				one.url = *p.URL
			}
			switch p.Type {
			case "":
			case "Document", "Stylesheet", "Image", "Media", "Font", "Script", "CSPViolationReport", "Ping", "Other":
				one.types = []string{p.Type}
			case "XHR", "EventSource":
				one.types = []string{"XHR"}
			case "Fetch":
				one.types = []string{"XHR", "Fetch"}
			default:
				return nil, &Error{Code: invalidParams, Message: "Unknown resource type in fetch filter: '" + p.Type + "'"}
			}
			if p.Stage != nil {
				if one.answered = *p.Stage == "Response"; !one.answered && *p.Stage != "Request" {
					return nil, &Error{Code: invalidParams, Message: "Unsupported request stage '" + *p.Stage + "'"}
				}
			}
			list = append(list, one)
		}
	}
	if len(list) == 0 && in.Auth {
		return nil, &Error{Code: invalidParams, Message: "Can't specify empty patterns with handleAuth set"}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.on, h.auth, h.patterns = true, in.Auth, list
	if len(list) == 0 {
		h.let()
	} else {
		h.hold()
	}
	return nil, nil
}

// close is at the end of the session. The script of a service worker may be the client's:
// pages get another one then, as there.
func (h *paused) close() {
	h.stop()
	h.mu.Lock()
	defer h.mu.Unlock()
	if w := h.s.worker(); w != nil && w.Kind() == "service_worker" && h.changed {
		w.Do(func(p *content.Page) {
			if p != nil {
				p.RenewWorkers(true)
			}
		})
	}
}

// stop lets go of all requests.
func (h *paused) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.on {
		h.let()
	}
	h.on, h.patterns = false, nil
	for id, w := range h.waiting {
		w.on <- heldAnswer{ask: true}
		w.settled = true
		delete(h.waiting, id)
	}
}

// Wants, Hold and SignIn are fetch.Holder's.
func (h *paused) Wants(r *fetch.Held) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.wants(r, r.Answered)
}

func (h *paused) wants(r *fetch.Held, answered bool) bool {
	at, kind := addressOf(r.URL), typeOf(r)
	return h.on && slices.ContainsFunc(h.patterns, func(p pattern) bool {
		return p.answered == answered && (p.types == nil || slices.Contains(p.types, kind)) && matches(at, p.url)
	})
}

func (h *paused) Hold(ctx context.Context, r *fetch.Held) fetch.Change {
	params := h.told(r)
	if r.Err != nil {
		params["responseErrorReason"] = reasonOf(r.Err)
	} else if r.Answered {
		params["responseStatusCode"], params["responseStatusText"] = r.Status, r.StatusText
		list := []map[string]string{}
		for _, f := range fetch.Fields(r.Answer) {
			list = append(list, map[string]string{"name": f.Name, "value": f.Value})
		}
		params["responseHeaders"] = list
	}
	if r.Before != "" {
		params["redirectedRequestId"] = r.Before
	}
	return h.wait(ctx, "Fetch.requestPaused", params, &waiting{held: r, drop: r.Drop}).change
}

func (h *paused) SignIn(ctx context.Context, r *fetch.Held, s fetch.SignIn) (user, password string, ok, ask bool) {
	h.mu.Lock()
	mine := h.on && h.auth
	h.mu.Unlock()
	if !mine {
		return "", "", false, true
	}
	params := h.told(r)
	params["authChallenge"] = map[string]any{"source": "Server", "origin": s.Origin, "scheme": strings.ToLower(s.Scheme), "realm": s.Realm}
	a := h.wait(ctx, "Fetch.authRequired", params, &waiting{held: r, signIn: true})
	return a.user, a.password, a.ok, a.ask
}

// wait tells the client of w and gives what it says.
func (h *paused) wait(ctx context.Context, event string, params map[string]any, w *waiting) heldAnswer {
	w.on, w.read, w.parts = make(chan heldAnswer, 1), make(chan func([]byte, error), 16), make(chan func(), 16)
	h.mu.Lock()
	if !h.on {
		h.mu.Unlock()
		return heldAnswer{ask: true}
	}
	h.waiting[w.held.ID] = w
	h.mu.Unlock()
	var body []byte
	var err error
	had := false
	read := func(then func([]byte, error)) {
		if !had {
			body, err = w.held.Read()
			had = true
		}
		h.mu.Lock()
		over := w.settled && err != nil
		h.mu.Unlock()
		if over {
			then(nil, errCancelled)
		} else {
			then(body, err)
		}
	}
	defer func() {
		h.mu.Lock()
		if h.waiting[w.held.ID] == w {
			delete(h.waiting, w.held.ID)
		}
		w.settled = true
		h.mu.Unlock()
		for { // those that came just before the end
			select {
			case then := <-w.read:
				read(then)
			case part := <-w.parts:
				part()
			default:
				return
			}
		}
	}()
	h.s.letGo(math.MaxInt64) // the client may wait for both of a request
	h.s.Event(event, params)
	for {
		select {
		case a := <-w.on:
			return a
		case <-ctx.Done():
			return heldAnswer{}
		case then := <-w.read:
			read(then)
		case part := <-w.parts:
			part()
		}
	}
}

var (
	errCancelled  = &Error{Code: serverError, Message: "Another command has cancelled the fetch request"}
	errNotEnabled = &Error{Code: serverError, Message: "Fetch domain is not enabled"}
	errNoSuchID   = &Error{Code: invalidParams, Message: "Invalid InterceptionId."}
)

// settle has the request id go on as a says. end: nothing more is wanted of its answer.
func (h *paused) settle(id string, a heldAnswer, signIn, end bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.waiting[id]
	switch {
	case !h.on:
		return errNotEnabled
	case w == nil:
		return errNoSuchID
	case w.signIn && !signIn:
		return &Error{Code: invalidParams, Message: "authChallengeResponse required."}
	case !w.signIn && signIn:
		return &Error{Code: invalidParams, Message: "authChallengeResponse not expected."}
	case w.stuck:
		return &Error{Code: serverError, Message: "Invalid state for continueInterceptedRequest"}
	case w.taken && a.change.Err == nil && (a.change.Answer == nil || a.change.Answer.Own):
		w.stuck = true // as there: only the end of the domain or of the page frees it
		return &Error{Code: invalidParams, Message: "Unable to continue request as is after body is taken"}
	}
	if c := a.change; c.Err != nil || c.Answer != nil || c.URL != nil || c.Method != "" || c.Body != nil || c.Headers {
		h.changed = true
	}
	delete(h.waiting, id)
	w.settled = true
	if end && w.drop != nil {
		w.drop()
	}
	w.on <- a
	return nil
}

// enabled comes before all else that may be wrong with a command.
func (h *paused) enabled() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.on {
		return errNotEnabled
	}
	return nil
}

type headerEntry struct{ Name, Value string }

func fieldsOf(l []headerEntry, unsafe bool) ([]fetch.Field, error) {
	out := []fetch.Field{}
	for _, e := range l {
		if !httpguts.ValidHeaderFieldName(e.Name) || strings.ContainsAny(e.Value, "\x00\r\n") {
			return nil, &Error{Code: invalidParams, Message: "Invalid header: " + e.Name}
		}
		if unsafe && unsafeHeader(e.Name, e.Value) {
			return nil, &Error{Code: invalidParams, Message: "Unsafe header: " + e.Name}
		}
		out = append(out, fetch.Field{Name: e.Name, Value: e.Value})
	}
	return out, nil
}

// unsafeHeader is about those that the network makes itself
// (services/network/public/cpp/header_util.cc).
func unsafeHeader(name, value string) bool {
	low := strings.ToLower(name)
	list := func(bad func(string) bool) bool {
		return slices.ContainsFunc(strings.Split(strings.ToLower(value), ","), func(v string) bool { return bad(strings.TrimSpace(v)) })
	}
	switch low {
	case "content-length", "host", "trailer", "te", "upgrade", "cookie2", "keep-alive", "transfer-encoding", "set-cookie", "available-dictionary":
		return true
	case "accept-encoding":
		return list(func(v string) bool {
			v, _, _ = strings.Cut(v, ";")
			return v == "dcb" || v == "dcz" || v == "*"
		})
	case "connection":
		return list(func(v string) bool { return v != "" && v != "close" && v != "keep-alive" })
	case "x-http-method", "x-http-method-override", "x-method-override":
		return list(func(v string) bool { return v == "connect" || v == "trace" || v == "track" })
	}
	return strings.HasPrefix(low, "proxy-")
}

func (h *paused) goOn(c *Call) (any, error) {
	var in struct {
		ID      string         `json:"requestId"`
		URL     *string        `json:"url"`
		Method  string         `json:"method"`
		Body    *[]byte        `json:"postData"`
		Headers *[]headerEntry `json:"headers"`
		Answer  *bool          `json:"interceptResponse"`
	}
	if err := h.enabled(); err != nil {
		return nil, err
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	ch := fetch.Change{Method: in.Method, WantAnswer: in.Answer}
	if in.Headers != nil {
		l, err := fieldsOf(*in.Headers, true)
		if err != nil {
			return nil, err
		}
		ch.Header, ch.Headers = l, true
	}
	if in.Body != nil {
		ch.Body = append([]byte{}, *in.Body...)
	}
	if in.URL != nil {
		u, err := url.Parse(*in.URL)
		if err != nil || u.Host == "" {
			return nil, &Error{Code: serverError, Message: "Invalid modified URL"}
		}
		ch.URL = fetch.Canonical(u)
	}
	return nil, h.settle(in.ID, heldAnswer{change: ch}, false, false)
}

type answerParams struct {
	ID      string         `json:"requestId"`
	Code    *int           `json:"responseCode"`
	Phrase  *string        `json:"responsePhrase"`
	Headers *[]headerEntry `json:"responseHeaders"`
	Binary  *[]byte        `json:"binaryResponseHeaders"`
	Body    *[]byte        `json:"body"`
}

func (h *paused) fulfill(c *Call) (any, error) {
	var in answerParams
	if err := h.enabled(); err != nil {
		return nil, err
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	return nil, h.answer(in)
}

func (h *paused) answer(in answerParams) error {
	code := 0
	if in.Code != nil {
		code = *in.Code
	}
	phrase := http.StatusText(code)
	if in.Phrase != nil {
		phrase = *in.Phrase
	}
	if phrase == "" || code < 100 || code > 999 {
		return &Error{Code: invalidParams, Message: "Invalid http status code or phrase"}
	}
	var l []headerEntry
	if in.Headers != nil {
		if in.Binary != nil {
			return &Error{Code: invalidParams, Message: "Only one of responseHeaders or binaryHeaders may be present"}
		}
		l = *in.Headers
	} else if in.Binary != nil {
		for _, line := range strings.Split(string(*in.Binary), "\x00") {
			if k, v, ok := strings.Cut(line, ":"); ok {
				l = append(l, headerEntry{k, strings.TrimSpace(v)})
			}
		}
	}
	fields, err := fieldsOf(l, false)
	if err != nil {
		return err
	}
	a := &fetch.Answer{Status: code, Text: phrase, Header: fields, Own: in.Body == nil}
	if in.Body != nil {
		a.Body = *in.Body
	}
	return h.settle(in.ID, heldAnswer{change: fetch.Change{Answer: a}}, false, !a.Own)
}

func (h *paused) goOnWith(c *Call) (any, error) {
	var in answerParams
	if err := h.enabled(); err != nil {
		return nil, err
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	in.Body = nil
	headers := in.Headers != nil || in.Binary != nil
	switch {
	case in.Code != nil && headers:
		return nil, h.answer(in)
	case in.Code == nil && in.Phrase == nil && !headers:
		return nil, h.settle(in.ID, heldAnswer{}, false, false)
	}
	return nil, &Error{Code: serverError, Message: "Cannot override only status or headers, both should be provided"}
}

func (h *paused) signedIn(c *Call) (any, error) {
	var in struct {
		ID     string `json:"requestId"`
		Answer struct {
			Response string `json:"response"`
			User     string `json:"username"`
			Password string `json:"password"`
		} `json:"authChallengeResponse"`
	}
	if err := h.enabled(); err != nil {
		return nil, err
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	var a heldAnswer
	switch in.Answer.Response {
	case "Default":
		a.ask = true
	case "CancelAuth":
	case "ProvideCredentials":
		a.user, a.password, a.ok = in.Answer.User, in.Answer.Password, true
	default:
		return nil, &Error{Code: invalidParams, Message: "Unrecognized authChallengeResponse"}
	}
	return nil, h.settle(in.ID, a, true, false)
}

// reasons are the protocol's names of errors.
var reasons = map[string]string{
	"Failed": "ERR_FAILED", "Aborted": "ERR_ABORTED", "TimedOut": "ERR_TIMED_OUT", "AccessDenied": "ERR_ACCESS_DENIED",
	"ConnectionClosed": "ERR_CONNECTION_CLOSED", "ConnectionReset": "ERR_CONNECTION_RESET", "ConnectionRefused": "ERR_CONNECTION_REFUSED",
	"ConnectionAborted": "ERR_CONNECTION_ABORTED", "ConnectionFailed": "ERR_CONNECTION_FAILED", "NameNotResolved": "ERR_NAME_NOT_RESOLVED",
	"InternetDisconnected": "ERR_INTERNET_DISCONNECTED", "AddressUnreachable": "ERR_ADDRESS_UNREACHABLE",
	"BlockedByClient": "ERR_BLOCKED_BY_CLIENT", "BlockedByResponse": "ERR_BLOCKED_BY_RESPONSE",
}

func reasonOf(err error) string {
	code := fetch.ErrorCode(err)
	for reason, c := range reasons {
		if c == code {
			return reason
		}
	}
	return "Failed"
}

// netError is an error by Chromium's name.
type netError string

func (e netError) Error() string    { return "net::" + string(e) }
func (e netError) NetError() string { return string(e) }

func (h *paused) fail(c *Call) (any, error) {
	var in struct {
		ID     string `json:"requestId"`
		Reason string `json:"errorReason"`
	}
	if err := h.enabled(); err != nil {
		return nil, err
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if reasons[in.Reason] == "" {
		return nil, &Error{Code: invalidParams, Message: "Unknown errorReason"}
	}
	return nil, h.settle(in.ID, heldAnswer{change: fetch.Change{Err: netError(reasons[in.Reason])}}, false, true)
}

func (h *paused) body(c *Call) (any, error) {
	var in struct {
		ID string `json:"requestId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	w, err := h.withBody(in.ID)
	if err != nil {
		return nil, err
	}
	w.reading = true
	answer := c.Later()
	select {
	case w.read <- func(b []byte, err error) {
		if err != nil {
			answer(nil, err)
			return
		}
		answer(map[string]any{"body": base64.StdEncoding.EncodeToString(b), "base64Encoded": true}, nil)
	}:
	default:
		c.later = false
		return nil, errCancelled
	}
	return nil, nil
}

// withBody is the request id, whose answer has a body that nobody took. It is called
// with mu held.
func (h *paused) withBody(id string) (*waiting, error) {
	w := h.waiting[id]
	switch {
	case !h.on:
		return nil, errNotEnabled
	case w == nil:
		return nil, errNoSuchID
	case !w.held.Answered && !h.wants(w.held, true):
		return nil, &Error{Code: serverError, Message: "Can only get response body on HeadersReceived pattern matched requests."}
	case w.signIn || !w.held.Answered || w.held.Read == nil || w.taken:
		return nil, &Error{Code: serverError, Message: "Can only get response body on requests captured after headers received."}
	}
	return w, nil
}

// take gives the body to the client as it comes. The page can then only get another.
func (h *paused) take(c *Call) (any, error) {
	var in struct {
		ID string `json:"requestId"`
	}
	if err := h.enabled(); err != nil {
		return nil, err
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	w, err := h.withBody(in.ID)
	if err != nil {
		return nil, err
	}
	if w.reading {
		return nil, &Error{Code: serverError, Message: "Response body is already being read by getResponseBody"}
	}
	w.taken = true
	from := w.held.Take()
	return map[string]any{"stream": h.s.flow(func(size int, then func([]byte, error)) {
		part := func() {
			b, err := io.ReadAll(io.LimitReader(from, int64(size)))
			if h.mu.Lock(); w.settled { // nobody reads it any more
				err = nil
			}
			h.mu.Unlock()
			if len(b) > 0 {
				err = nil // which the next one gets
			}
			then(b, err)
		}
		h.mu.Lock()
		over := w.settled
		h.mu.Unlock()
		if !over {
			select {
			case w.parts <- part:
				return
			default:
			}
		}
		then(nil, nil)
	})}, nil
}

// told is what all events say of r.
func (h *paused) told(r *fetch.Held) map[string]any {
	header := map[string]string{}
	for k, v := range r.Header {
		if strings.HasPrefix(strings.ToLower(k), "sec-ch-ua") {
			k = strings.ToLower(k)
		}
		header[k] = strings.Join(v, ", ")
	}
	request := map[string]any{
		"url": addressOf(r.URL), "method": r.Method, "headers": header,
		"initialPriority": priorityName(r.Urgency), "referrerPolicy": cmp.Or(r.Policy, "strict-origin-when-cross-origin"),
	}
	if f := r.URL.EscapedFragment(); f != "" {
		request["urlFragment"] = "#" + f
	}
	if len(r.Body) > 0 {
		request["hasPostData"] = true
		request["postDataEntries"] = []map[string]any{{"bytes": r.Body}}
		if utf8.Valid(r.Body) {
			request["postData"] = string(r.Body)
		}
	}
	frame := r.In
	if h.s.whole() == nil {
		frame = h.s.frameID(frame)
	} else if frame == "" {
		frame = r.Of
	}
	told := map[string]any{"requestId": r.ID, "request": request, "frameId": frame, "resourceType": typeOf(r)}
	if r.Name != "" {
		told["networkId"] = r.Name
	}
	return told
}

func addressOf(u *url.URL) string {
	c := *u
	c.Fragment, c.RawFragment = "", ""
	return c.String()
}

// priorityName is the protocol's ResourcePriority for the urgency that a request has over HTTP/2.
func priorityName(urgency int) string {
	names := []string{"VeryHigh", "High", "Medium", "Low", "VeryLow"}
	return names[min(max(urgency, 0), len(names)-1)]
}

// typeOf is the protocol's ResourceType of r, of those that Chromium's browser process has.
func typeOf(r *fetch.Held) string {
	switch {
	case r.Document:
		return "Document"
	case r.Ping:
		return "Ping"
	}
	switch r.Dest {
	case "style", "xslt":
		return "Stylesheet"
	case "image":
		return "Image"
	case "font":
		return "Font"
	case "script":
		return "Script"
	case "audio", "video", "track":
		return "Media"
	case "prefetch":
		return "Fetch"
	case "", "empty", "eventsource":
		return "XHR"
	case "report":
		return "CSPViolationReport"
	}
	return "Other"
}

// matches is base::MatchPattern: * is any text, ? one character or none, and \ takes
// the next one as it is.
func matches(s, pattern string) bool {
	for pattern != "" {
		switch pattern[0] {
		case '*':
			if pattern = strings.TrimLeft(pattern, "*"); pattern == "" {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if matches(s[i:], pattern) {
					return true
				}
			}
			return false
		case '?':
			if s != "" {
				_, n := utf8.DecodeRuneInString(s)
				if matches(s[n:], pattern[1:]) {
					return true
				}
			}
			pattern = pattern[1:]
			continue
		case '\\':
			if len(pattern) > 1 {
				pattern = pattern[1:]
			}
		}
		if s == "" || s[0] != pattern[0] {
			return false
		}
		s, pattern = s[1:], pattern[1:]
	}
	return s == ""
}
