// Package devtools is Gomium's developer tools: Chromium's own page for them
// (frontend.go), the browser's side of that page (host.go), and in Go what it
// talks to, the Chrome DevTools Protocol
// (https://chromedevtools.github.io/devtools-protocol).
//
// Each domain of the protocol is a part, in a file of its own: network.go has
// Network. A part registers itself in init:
//
//	func init() { Register("Network", newNetwork) }
//
//	func newNetwork(s *Session) Part {
//		n := &network{s: s}
//		return Part{
//			Commands: Commands{"enable": n.enable, "getResponseBody": n.body},
//			Page:     n.page,
//			Close:    n.close,
//		}
//	}
//
// All of a part's functions run on the goroutine that has the page, one at a time.
// Session.Event sends an event, from any goroutine. protocol/ of a Chromium's build
// (gen/third_party/devtools-frontend/src/front_end/generated/protocol.d.ts) has the
// names and types of all commands and events.
package devtools

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"reflect"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
	recording "github.com/darianmavgo/gomium/web/trace"
)

// Target is what is inspected: a tab.
type Target interface {
	// Do has fn run on the goroutine that has the tab's page, after what was given
	// to Do before. The page is nil while there is none. Any goroutine may call it.
	Do(fn func(*content.Page))
	// Navigate sends the tab to an address, and Reload loads its page again, past
	// what is kept if anew. The functions of parts may call them.
	Navigate(address string)
	Reload(anew bool)
	// Watch is what the tab's requests are told to, those for its documents too: the
	// contexts of all are made with fetch.WithWatch. It is the same one always.
	Watch() *fetch.Watch
}

// Referred is a Target that can say which page led to an address: referrer is the header.
type Referred interface {
	NavigateFrom(address, referrer string)
}

// Stopper is a Target whose load can be ended, as the stop button of a browser does.
type Stopper interface{ StopLoading() }

// onlyTop are the commands of Page that a frame with a target of its own doesn't take
// (PageHandler::AssureTopLevelActiveFrame).
var onlyTop = map[string]bool{
	"Page.bringToFront": true, "Page.captureScreenshot": true, "Page.captureSnapshot": true, "Page.close": true, "Page.getAppManifest": true,
	"Page.getNavigationHistory": true, "Page.navigateToHistoryEntry": true, "Page.printToPDF": true, "Page.reload": true,
	"Page.resetNavigationHistory": true, "Page.setDownloadBehavior": true, "Page.setPrerenderingAllowed": true, "Page.startScreencast": true,
	"Page.stopLoading": true,
}

// kind is the type of the target if it is within a tab, such as "worker"; "" is the tab.
func (s *Session) kind() string {
	if t, ok := s.target.(interface{ Kind() string }); ok {
		return t.Kind()
	}
	return ""
}

// Command answers one command. It returns what the protocol calls its result, which
// nil is without properties, or an error, which may be an *Error.
type Command func(c *Call) (any, error)

// Commands are those of a domain, by their names without it.
type Commands map[string]Command

// Part is a domain in one session.
type Part struct {
	Commands Commands
	// Direct are commands that run at once on the goroutine that calls Receive, many at
	// a time, and have no Call.Page: the page may wait for them.
	Direct Commands
	// Page is told of the page that the tab shows from now on; it may be nil. For the
	// page at the start it isn't called: a part finds that in Session.Page.
	Page func(*content.Page)
	// Close is called at the end of the session. The page lives on.
	Close func()
}

var parts = map[string]func(*Session) Part{}

// Register makes a domain known. Call it from init.
func Register(domain string, of func(*Session) Part) {
	if parts[domain] != nil {
		panic("devtools: two parts for " + domain)
	}
	parts[domain] = of
}

var added = map[string][]func(*Session) Part{}

// Join adds a part to a domain, whether that is registered or not. Of a command
// that both have, such as enable, both functions run, and the answer is that of the
// registered part. Call it from init.
func Join(domain string, of func(*Session) Part) { added[domain] = append(added[domain], of) }

// joinedPart makes the part of a domain for s, with all that was added to it.
func joinedPart(s *Session, domain string) Part {
	var all []Part
	if of := parts[domain]; of != nil {
		all = append(all, of(s))
	}
	for _, of := range added[domain] {
		all = append(all, of(s))
	}
	if len(all) == 1 {
		return all[0]
	}
	whole := Part{Commands: Commands{}, Direct: Commands{}}
	for _, p := range all {
		maps.Copy(whole.Direct, p.Direct)
		for name, do := range p.Commands {
			first := whole.Commands[name]
			if first == nil {
				whole.Commands[name] = do
				continue
			}
			whole.Commands[name] = func(c *Call) (any, error) {
				result, err := first(c)
				if _, other := do(c); err == nil {
					err = other
				}
				return result, err
			}
		}
	}
	whole.Page = func(shown *content.Page) {
		for _, p := range all {
			if p.Page != nil {
				p.Page(shown)
			}
		}
	}
	whole.Close = func() {
		for _, p := range all {
			if p.Close != nil {
				p.Close()
			}
		}
	}
	return whole
}

// Domains are the names of those there are.
func Domains() []string {
	var l []string
	for name := range parts {
		l = append(l, name)
	}
	for name := range added {
		if parts[name] == nil {
			l = append(l, name)
		}
	}
	sort.Strings(l)
	return l
}

// Call is a command that has come.
type Call struct {
	Session *Session
	Page    *content.Page // nil: the tab has none now
	Method  string
	Params  json.RawMessage
	id      int64
	later   bool
}

// Bind reads the command's parameters into the struct at v.
func (c *Call) Bind(v any) error {
	if err := c.needs(reflect.TypeOf(v).Elem(), c.Params, ""); err != nil || len(c.Params) == 0 {
		return err
	}
	if err := json.Unmarshal(c.Params, v); err != nil {
		text := err.Error()
		if e, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && e.Field != "" {
			text = undone(c.Params, inList.ReplaceAllString(e.Field, ""), expects(kindOf(e.Type)), int(e.Offset))
		}
		return &Error{Code: invalidParams, Message: "Invalid parameters", Data: text}
	}
	return nil
}

// inList is the place in a list, which Chromium leaves out of the names of parameters.
var inList = regexp.MustCompile(`\.[0-9]+`)

// needs is an error if a parameter is missing whose field has the tag need. params are
// those of the struct t, whose own name in is with a dot.
func (c *Call) needs(t reflect.Type, params json.RawMessage, in string) error {
	if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Struct {
		var l []json.RawMessage
		if json.Unmarshal(params, &l) != nil {
			return nil
		}
		for _, one := range l {
			if err := c.needs(t.Elem(), one, in); err != nil {
				return err
			}
		}
		return nil
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	var m map[string]json.RawMessage
	for i := range t.NumField() {
		f := t.Field(i)
		if _, ok := f.Tag.Lookup("need"); !ok {
			continue
		}
		if m == nil {
			if m = map[string]json.RawMessage{}; json.Unmarshal(params, &m) != nil && len(params) > 0 {
				return nil
			}
		}
		n, what := f.Tag.Get("json"), ""
		switch string(m[n]) {
		case "":
			what = isMissing
		case "null":
			what = expects(kindOf(f.Type))
		default:
			if err := c.needs(f.Type, m[n], in+n+"."); err != nil {
				return err
			}
			continue
		}
		return &Error{Code: invalidParams, Message: "Invalid parameters", Data: undone(c.Params, in+n, what, 0)}
	}
	return nil
}

func kindOf(t reflect.Type) string {
	if t == reflect.TypeFor[[]byte]() {
		return "binary"
	}
	switch t.Kind() {
	case reflect.Bool:
		return "bool"
	case reflect.String:
		return "string"
	case reflect.Int, reflect.Int32, reflect.Int64:
		return "int32"
	case reflect.Float64:
		return "double"
	case reflect.Slice:
		return "array"
	}
	return "object"
}

// Later is for a command whose answer takes time: what the command returns is
// ignored, and the function that Later gives answers it, once, from any goroutine.
func (c *Call) Later() func(result any, err error) {
	c.later = true
	var once sync.Once
	return func(result any, err error) { once.Do(func() { c.Session.answer(c.id, result, err) }) }
}

// The codes of errors, as Chromium has them (crdtp/dispatch.cc).
const (
	parseError     = -32700
	invalidRequest = -32600
	notFound       = -32601
	invalidParams  = -32602
	internalError  = -32603
	serverError    = -32000
	noSession      = -32001
)

// Error is an answer that says why there is none. Other errors get the code of a
// server's error, -32000, which most of Chromium's have.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// Session is one client's connection to a tab.
type Session struct {
	target   Target
	send     func(message []byte)
	page     *content.Page
	inBucket *content.Page // that enterBucket was called for
	parts    map[string]Part
	run      *scripts  // the part for Runtime
	debug    *debugger // and that for Debugger
	born     int64     // one of turns
	shared   atomic.Pointer[shared]
	sampler  *js.Sampler // see profiler.go
	device   *emulation
	follow   *followed                // the part for Page, that tells of frames
	framed   func(*content.FrameStep) // is told once the client has been
	nodes    *Nodes
	breaks   *breaker
	over     bool
	// networkOn and stylesOn are whether the domains Network and CSS are on, on which some issues depend.
	networkOn, stylesOn atomic.Bool
	files               streams
	direct              atomic.Pointer[Commands] // of all parts, by their whole names

	queueMu sync.Mutex
	queue   []order
	then    []func()                   // for the end of show: what the page did before that, once its worlds are told
	arrives func()                     // of Page.navigate: answers it, before anything is told of the page
	begins  func(frame, loader string) // of the lifecycle: see there
	upTo    func(*content.FrameStep)
	waits   *time.Timer           // while the queue is for the page that comes; see holds
	coming  map[string]*frameWait // the frames that it waits for; see awaitsFrame
	// One connection has the sessions of several targets (see target.go). The first
	// is root of all; the messages of the others name theirs.
	root    *Session
	lasting lastingBodies // of a root
	id      string
	kids    atomic.Pointer[targets]
	from    *Session                // that attached it; nil for the root
	wraps   string                  // not "": its messages go inside of those of from, about this target
	lends   atomic.Pointer[network] // the part for Network
	resumed func()                  // of that one: see networkhanded.go
	leaving atomic.Pointer[leaving] // see navhold.go; nil: nothing waits
	resume  func(*Session)          // lets a target go on that waits for the client; may be nil
	overlay *Overlay
	// pausedFor is a string: what the page shows while the debugger holds it.
	pausedFor atomic.Value

	mu       sync.Mutex // for send: messages go one at a time, in order
	closed   bool
	others   map[string]*Session    // of the root: by id
	hears    atomic.Bool            // of the page's message boxes: Page is enabled
	tab      bool                   // it is with the tab, and not the page in it
	seat     *content.Window        // of the tab, for a session that the browser began; may be nil
	endPages atomic.Pointer[func()] // of one with a tab: ends those that it began with its page
	context  string                 // its browser context; "": not known without a page
	shown    *Session               // of a root with the tab: the first one with its page

	// See inspector.go.
	arrivals atomic.Int64     // counts what is told of a page before the tab shows it
	release  func(till int64) // of Network: tells what it holds from before that; may be nil

	crashed bool                     // the tab has no page because that has crashed
	onCrash func()                   // of the part for Inspector
	bodyOf  func(*Call) (any, error) // Network.getResponseBody
	detach  func()                   // from a worker or frame; may be nil
}

// NewTabSession connects a client to the tab that t is in, as Chromium's own tools are:
// that knows of targets and can record, and has the page as a target within it, which gets
// a session of its own (Target.setAutoAttach).
func NewTabSession(t Target, send func(message []byte)) *Session {
	s := &Session{born: turns.Add(1), target: t, send: send, parts: map[string]Part{}, tab: true}
	s.root = s
	s.begin()
	return s
}

// Shown is the first session with the page, on the connection of a session with its tab:
// the tab's own while there is none, and s if that isn't with a tab.
func (s *Session) Shown() *Session {
	if s.tab {
		s.root.mu.Lock()
		defer s.root.mu.Unlock()
		if s.root.shown != nil {
			return s.root.shown
		}
	}
	return s
}

// ID is what messages for s have as sessionId. The first session of a connection has none.
func (s *Session) ID() string { return s.id }

// ofTab are the domains that a session with a tab has.
var ofTab = []string{"IO", "Target", "Tracing"}

// domains are those that s has.
func (s *Session) domains() []string {
	switch {
	case s.tab:
		return ofTab
	case s.whole() != nil:
		return ofBrowser
	}
	return Domains()
}

// NewSession connects a client to t. send is given the messages for it, one at a
// time and from any goroutine; it must not wait for the client.
func NewSession(t Target, send func(message []byte)) *Session {
	s := &Session{born: turns.Add(1), target: t, send: send, parts: map[string]Part{}}
	s.root = s
	s.begin()
	return s
}

// attach begins a session with t on the connection of s. It is nil if that is closed. For
// wraps see Session.
func (s *Session) attach(t Target, id string, resume func(*Session), wraps string) *Session {
	r := s.root
	c := &Session{born: turns.Add(1), target: t, parts: map[string]Part{}, root: r, id: id, resume: resume, from: s, wraps: wraps}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	if r.others == nil {
		r.others = map[string]*Session{}
	}
	r.others[id] = c
	r.mu.Unlock()
	if i, ok := t.(inspected); ok {
		c.detach = i.Attach(func(stopped bool) {
			i.Do(func(p *content.Page) {
				if stopped && !c.over && !c.crashed {
					c.crashed = true
					if c.onCrash != nil {
						c.onCrash()
					}
				}
				c.show(p)
			})
		})
	}
	return c
}

// outer is the frame of the page that s is with, or is attached to a part of; empty if it is with
// the browser.
func (s *Session) outer() string {
	for ; s != nil; s = s.from {
		if _, sub := s.target.(inspected); !sub && s.whole() == nil {
			return s.FrameID()
		}
	}
	return ""
}

// hearsRun has the client told each time that the script of its worker has run. It comes
// after the client has heard of s.
func (s *Session) hearsRun() {
	i := s.worker()
	if i == nil {
		return
	}
	stop, leave := i.Ran(func() { s.Event("Inspector.workerScriptLoaded", nil) }), s.detach
	r := s.root
	r.mu.Lock()
	over := s.closed
	s.detach = func() { stop(); leave() }
	r.mu.Unlock()
	if over {
		stop()
	}
}

func (s *Session) begin() {
	if b := s.browser(); b != nil { // the browser answers these also while a script holds the page
		s.direct.Store(&Commands{"Target.createTarget": b.create(s), "Target.closeTarget": b.closes, "Target.loadTarget": b.loads})
	}
	if i, sub := s.target.(inspected); !sub && !s.tab && s.whole() == nil {
		s.leaving.Store(newLeaving(s))
	} else if sub && i.Early() {
		s.leaving.Store(&leaving{s: s, stop: func() {}, on: true, worker: true})
	}
	s.target.Do(func(p *content.Page) {
		s.page = p
		s.join(p)
		direct := Commands{}
		for _, name := range s.domains() {
			s.parts[name] = joinedPart(s, name)
			for k, c := range s.parts[name].Direct {
				direct[name+"."+k] = c
			}
		}
		if s.tab {
			s.parts["Runtime"] = Part{Commands: Commands{"runIfWaitingForDebugger": func(*Call) (any, error) {
				s.Resume()
				return nil, nil
			}}}
		} else if s.whole() != nil {
			c := &cookieTable{s}
			s.parts["Storage"] = Part{Commands: Commands{"getCookies": c.all, "setCookies": c.setAll, "clearCookies": c.clear}}
		}
		s.direct.Store(&direct)
	})
}

// held reports whether the target waits for Resume.
func (s *Session) held() bool {
	s.root.mu.Lock()
	defer s.root.mu.Unlock()
	return s.resume != nil
}

// Resume lets the target go on, if it was held for the client.
func (s *Session) Resume() {
	r := s.root
	r.mu.Lock()
	resume := s.resume
	s.resume = nil
	r.mu.Unlock()
	if resume != nil {
		resume(s)
		if s.resumed != nil {
			s.resumed()
		}
	}
}

// Target is the tab of s.
func (s *Session) Target() Target { return s.target }

// Page is the page that the tab shows, or nil. It is for the functions of parts.
func (s *Session) Page() *content.Page { return s.page }

// scripts is what runs the page's scripts, or nil. A page without one of its own gets it now:
// the console may run one there later.
func (s *Session) scripts() *js.Runtime {
	if s.page == nil || s.page.EnsureJS() != nil {
		return nil
	}
	return s.page.Runtime
}

// Shows tells s, and the others on its connection that are with the same tab, that this has
// another page now, or none. The tab calls it from any goroutine.
func (s *Session) Shows() {
	for _, c := range s.same() {
		s.target.Do(c.show)
	}
}

// same is s, and the others on its connection that are with its tab, the oldest first.
func (s *Session) same() []*Session {
	l, r := []*Session{s}, s.root
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.others {
		if c != s && c.target == s.target {
			l = append(l, c)
		}
	}
	slices.SortFunc(l, func(a, b *Session) int { return cmp.Compare(a.born, b.born) })
	return l
}

// Goes is Shows for a page that is still loading, or none, at once. The caller has that
// page, and sees to it that nothing else of these sessions runs meanwhile.
func (s *Session) Goes(p *content.Page) {
	for _, c := range s.same() {
		c.show(p)
	}
}

func (s *Session) show(p *content.Page) {
	if s.over || p == s.page {
		return
	}
	if h := s.shared.Load(); h != nil {
		s.leaves(h.page)
		h.mu.Lock()
		defer h.mu.Unlock()
	}
	s.page = p
	s.join(p)
	if s.arrives != nil && p != nil { // without one the page is still to come
		s.arrives()
	}
	// The client forgets the sheets it has at Page.frameNavigated, so that comes first.
	// Others use the world that Runtime has for the page.
	l := slices.DeleteFunc(s.domains(), func(n string) bool { return n == "Page" || n == "Runtime" })
	first := []string{"Page", "Runtime"}
	if kept(p) { // its worlds are there already, and it has loaded once it is told of
		first = []string{"Runtime", "Page"}
	}
	for _, name := range append(first, l...) {
		if f := s.parts[name].Page; f != nil {
			s.guard(name, func() { f(p) })
		}
	}
	then := s.then
	s.then = nil
	for _, f := range then {
		f()
	}
	if p != nil {
		s.letGo(math.MaxInt64)
		s.resumes()
	}
	s.leaving.Load().shows(p)
}

// kept reports whether p has come back as it was left.
func kept(p *content.Page) bool {
	if p == nil {
		return false
	}
	b := p.Back()
	return b != nil && b.Kept
}

func (s *Session) letGo(till int64) {
	if s.release != nil {
		s.release(till)
	}
}

// Close ends s.
func (s *Session) Close() {
	s.unhear()
	r := s.root
	r.mu.Lock()
	s.closed = true
	var others []*Session
	if s == r {
		for _, c := range r.others {
			others = append(others, c)
		}
	}
	delete(r.others, s.id)
	detach := s.detach
	r.mu.Unlock()
	for _, c := range others {
		c.Close()
	}
	if detach != nil {
		detach()
	}
	if b := cmp.Or(s.whole(), s.browser()); b != nil {
		b.closeHidden(s)
	}
	s.leaving.Load().close()
	s.Resume()
	if v, ok := s.target.(Visited); ok {
		defer v.Left(s)
	}
	s.give(func(*content.Page) {
		if s.over {
			return
		}
		s.over = true
		defer s.leave()
		for name, p := range s.parts {
			if p.Close != nil {
				s.guard(name, p.Close)
			}
		}
	}, true)
}

// guard keeps a mistake in a part from ending the page that is inspected.
func (s *Session) guard(what string, fn func()) (ok bool) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("devtools: %s: %v\n%s", what, p, debug.Stack())
		}
	}()
	fn()
	return true
}

// Receive takes a message of the client, from any goroutine.
func (s *Session) Receive(message []byte) {
	var m struct {
		ID     *int64          `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		To     string          `json:"sessionId"`
	}
	if err := json.Unmarshal(message, &m); err != nil {
		if json.Valid(message) {
			s.write(map[string]any{"error": &Error{Code: invalidRequest, Message: "Message must be an object"}})
			return
		}
		s.write(map[string]any{"error": &Error{Code: parseError, Message: "JSON: " + err.Error()}})
		return
	}
	if m.ID == nil {
		s.write(map[string]any{"error": &Error{Code: invalidRequest, Message: "Message must have integer 'id' property"}})
		return
	}
	id := *m.ID
	if m.To != "" && m.To != s.id {
		to := s.reach(m.To)
		if to == nil {
			s.answer(id, nil, &Error{Code: noSession, Message: "Session with given id not found."})
			return
		}
		to.Receive(message)
		return
	}
	if m.Method == "" {
		s.answer(id, nil, &Error{Code: invalidRequest, Message: "Message must have string 'method' property"})
		return
	}
	if all := s.direct.Load(); all != nil && (*all)[m.Method] != nil {
		s.do((*all)[m.Method], &Call{Session: s, Method: m.Method, Params: m.Params, id: id})
		return
	}
	var give func()
	order := func(p *content.Page) {
		if s.over || s.leaving.Load().keep(m.Method, give) { // one before it may have had the tab go
			return
		}
		if onlyTop[m.Method] && s.kind() == "iframe" {
			s.answer(id, nil, &Error{Code: serverError, Message: "Command can only be executed on top-level targets"})
			return
		}
		domain, name, _ := strings.Cut(m.Method, ".")
		do := s.parts[domain].Commands[name]
		if do == nil {
			do = s.parts[domain].Direct[name]
		}
		if do == nil {
			s.answer(id, nil, &Error{Code: notFound, Message: fmt.Sprintf("'%s' wasn't found", m.Method)})
			return
		}
		s.do(do, &Call{Session: s, Page: p, Method: m.Method, Params: m.Params, id: id})
	}
	give = func() { s.give(order, hurried[m.Method]) }
	if s.leaving.Load().keep(m.Method, give) {
		s.give(func(*content.Page) {}, false) // which finds out if the page is there already
	} else {
		give()
	}
}

func (s *Session) do(command Command, c *Call) {
	var result any
	var err error
	if c.Page != nil && c.Page.Meter().Measured() {
		defer c.Page.Meter().Work(recording.Command)(false)
	}
	if err = checkParams(c.Method, c.Params); err != nil {
		s.answer(c.id, nil, err)
		return
	}
	if !s.guard(c.Method, func() { result, err = command(c) }) {
		result, err = nil, &Error{Code: -32603, Message: "Internal error"}
		c.later = false
	}
	if !c.later {
		s.answer(c.id, result, err)
	}
}

func (s *Session) answer(id int64, result any, err error) {
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			e = &Error{Code: serverError, Message: err.Error()}
		}
		s.write(map[string]any{"id": id, "error": e})
		return
	}
	if result == nil {
		result = struct{}{}
	}
	s.write(map[string]any{"id": id, "result": result})
}

// Event sends the event method, such as "Network.loadingFinished", from any goroutine.
func (s *Session) Event(method string, params any) {
	if params == nil {
		params = struct{}{}
	}
	s.write(map[string]any{"method": method, "params": params})
}

func (s *Session) write(m map[string]any) {
	if s.id != "" && s.wraps == "" {
		m["sessionId"] = s.id
	}
	b, err := json.Marshal(m)
	if err != nil {
		log.Printf("devtools: %v: %v", m["method"], err)
		if m["id"] == nil {
			return
		}
		m = map[string]any{"id": m["id"], "error": &Error{Code: internalError, Message: "Internal error"}}
		if s.id != "" && s.wraps == "" {
			m["sessionId"] = s.id
		}
		b, _ = json.Marshal(m)
	}
	r := s.root
	if w := s.wrapped(); w != nil {
		r.mu.Lock()
		over := s.closed || w.closed || r.closed
		r.mu.Unlock()
		if !over {
			w.from.Event("Target.receivedMessageFromTarget", map[string]any{"sessionId": w.id, "message": string(b), "targetId": w.wraps})
		}
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !s.closed && !r.closed {
		r.send(b)
	}
}

// wrapped is s, or the nearest of those that led to it, whose messages go inside of others';
// nil if there is none.
func (s *Session) wrapped() *Session {
	for ; s != nil; s = s.from {
		if s.wraps != "" {
			return s
		}
	}
	return nil
}

// reach is the session with an id that a message to s may name, or nil.
func (s *Session) reach(id string) *Session {
	if s != s.root && s.wraps == "" {
		return nil
	}
	s.root.mu.Lock()
	to := s.root.others[id]
	s.root.mu.Unlock()
	if to == nil || to.wrapped() != s.wrapped() {
		return nil
	}
	return to
}
