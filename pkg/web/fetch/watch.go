package fetch

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/board/clock"
	"godeep/pkg/web/cookies"
	"github.com/darianmavgo/gomium/web/trace"
)

// Watch tells the developer tools of a tab what its pages request, as it is sent
// and answered. The requests made with a context of WithWatch belong to it.
type Watch struct {
	Trace trace.Slot // the recording of the Performance panel
	Of    string     // the id of the tab or worker, for who holds the requests of all

	mu   sync.Mutex
	next int
	to   map[int]func(any)
	some atomic.Bool           // is there anyone
	past atomic.Int32          // see PastCache
	had  map[string]bool       // see has
	by   map[string]*Initiator // who asked first for each file that Blink keeps

	workers     []*func(any) // see ListenWorkers
	someWorkers atomic.Bool
	ofWorker    atomic.Bool
	scripted    atomic.Int32 // see Scripted
	lax         atomic.Int32 // see Lax

	networks atomic.Int32 // see Networks
	styles   atomic.Int32 // see Styles
	scripts  atomic.Int32 // see Scripts

	met     []*CookieStep // the last ones, for tools that are opened later
	meeting map[int]func(*CookieStep)

	holder atomic.Pointer[[]heldBy] // held.go, never empty
	holds  atomic.Int64

	paces    []*pace                       // slow.go
	blocks   map[any]func(u *url.URL) bool // the same; not to be changed
	network  atomic.Pointer[Network]
	changed  chan struct{} // closed when paces are others
	apart    map[any]bool  // see NoPeers
	peerless atomic.Bool   // any of apart
	extra    atomic.Pointer[http.Header]
	extras   []extraHeaders // what it is made of
	direct   atomic.Bool
	limits   map[any]bool   // see LimitCookies
	limited  atomic.Bool    // any of limits is true
	controls atomic.Bool    // limits has any
	first    []*FirstScript // see First
	begins   []*func(any)   // see Begin

	around atomic.Pointer[Watch] // see WithInnerWatch
	lends  atomic.Pointer[Watch] // see HeldBy
}

// FirstScript is what a document runs before its own scripts.
type FirstScript struct {
	Source string
	Run    func(runtime any) bool // if set it does that, unless it reports false
}

// First has each document from now on run f before its own scripts, until stop
// is called.
func (w *Watch) First(f FirstScript) (stop func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := &f
	w.first = append(w.first[:len(w.first):len(w.first)], s)
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.first = slices.DeleteFunc(slices.Clone(w.first), func(o *FirstScript) bool { return o == s })
	}
}

// Scripted has each document from now on begin with scripts, though it may have none of
// its own, until stop is called: somebody runs one in them.
func (w *Watch) Scripted() (stop func()) {
	w.scripted.Add(1)
	return sync.OnceFunc(func() { w.scripted.Add(-1) })
}

// Lax has the documents do without their Content-Security-Policy from now on, until stop is
// called.
func (w *Watch) Lax() (stop func()) {
	w.lax.Add(1)
	return sync.OnceFunc(func() { w.lax.Add(-1) })
}

// WithoutCSP reports whether the document loaded with ctx is to do without policies.
func WithoutCSP(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.lax.Load() > 0
}

// WantsScripts reports whether somebody runs scripts in each document loaded with ctx.
func WantsScripts(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && (w.scripted.Load() > 0 || len(FirstScripts(ctx)) > 0)
}

// Begin has each document from now on call f with its *js.Runtime before it runs any
// script, on its own goroutine, until stop is called.
func (w *Watch) Begin(f func(runtime any)) (stop func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.begins = append(w.begins[:len(w.begins):len(w.begins)], &f)
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.begins = slices.DeleteFunc(slices.Clone(w.begins), func(o *func(any)) bool { return o == &f })
	}
}

// Begins tells those that asked of the runtime of a document that is loaded with ctx.
func Begins(ctx context.Context, runtime any) {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	if w == nil {
		return
	}
	w.mu.Lock()
	l := w.begins
	w.mu.Unlock()
	for _, f := range l {
		(*f)(runtime)
	}
}

// FirstScripts are those that a document that is loaded with ctx runs first.
func FirstScripts(ctx context.Context) []FirstScript {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var l []FirstScript
	for _, s := range w.first {
		l = append(l, *s)
	}
	return l
}

// PastCache has the requests go past what is kept, as if each asked for that with
// the cache mode "reload", until stop is called: "Disable cache" of the tools.
func (w *Watch) PastCache() (stop func()) {
	w.past.Add(1)
	return sync.OnceFunc(func() { w.past.Add(-1) })
}

// Listen has fn told of each step from now on: *Sent, *Answered, *Came and *Ended,
// for each request in that order. fn runs on the goroutine of the request, must not
// wait, and may keep but not change what it gets. stop ends it.
func (w *Watch) Listen(fn func(step any)) (stop func()) { return w.listen(fn, 1) }

// ListenFirst is Listen for one that is told before those that Listen has.
func (w *Watch) ListenFirst(fn func(step any)) (stop func()) { return w.listen(fn, -1) }

func (w *Watch) listen(fn func(step any), side int) (stop func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.to == nil {
		w.to = map[int]func(any){}
	}
	w.next++
	id := side * w.next
	w.to[id] = fn
	w.some.Store(true)
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.to, id)
		w.some.Store(len(w.to) > 0)
	}
}

// Heard reports whether someone listens to the Watch of ctx.
func Heard(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.some.Load()
}

// Tell tells the Watch of ctx, if it has listeners, of a step that isn't of a request.
func Tell(ctx context.Context, step any) {
	if w, _ := ctx.Value(watchKey{}).(*Watch); w != nil && w.some.Load() {
		w.tell(step)
	}
}

func (w *Watch) tell(step any) {
	w.mu.Lock()
	for _, id := range slices.Sorted(maps.Keys(w.to)) { // in the order that they came, after those of ListenFirst
		w.to[id](step)
	}
	w.mu.Unlock()
	if w.ofWorker.Load() {
		if o := w.around.Load(); o != nil {
			o.mu.Lock()
			defer o.mu.Unlock()
			for _, fn := range o.workers {
				(*fn)(step)
			}
		}
	}
}

// heard reports whether anyone is told of steps.
func (w *Watch) heard() bool {
	if w.some.Load() {
		return true
	}
	o := w.around.Load()
	return o != nil && w.ofWorker.Load() && o.someWorkers.Load()
}

// ListenWorkers is Listen for what the workers of the pages request that have a Watch of
// their own.
func (w *Watch) ListenWorkers(fn func(step any)) (stop func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	at := &fn
	w.workers = append(w.workers, at)
	w.someWorkers.Store(true)
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.workers = slices.DeleteFunc(w.workers, func(l *func(any)) bool { return l == at })
		w.someWorkers.Store(len(w.workers) > 0)
	}
}

// WithWorkerWatch is WithInnerWatch for a worker of a page.
func WithWorkerWatch(ctx context.Context, w *Watch) context.Context {
	w.ofWorker.Store(true)
	return WithInnerWatch(ctx, w)
}

// Sent is a request on its way, or one that needs none since the answer is kept.
// A redirect makes another one with the same ID.
type Sent struct {
	ID        string
	Document  string // the ID of the request that brought the page it is for; its own for a page
	Page      string // the address of that page
	Apart     bool   // that page, or one around it, is of another site than the one in the address bar
	Frame     string // see WithFrame
	Sealed    bool   // see WithSealed
	Kind      string // what for: a Dest, "icon", "document", "xhr", "preflight" or "" for a script's fetch
	Method    string
	URL       string
	Header    http.Header // all of it if Wire, else what the page gave
	Wire      bool
	Body      []byte
	Mixed     bool       // files, blobs or a stream are in Body
	From      string     // who asked, a Referrer
	Policy    string     // Request.Policy
	By        *Initiator // nil: it isn't known
	Priority  string     // Request.Priority
	At        time.Time  // when it was asked for
	Out       time.Time  // when it began to go out, zero for none that does
	Redirect  *Answered  // the answer that led here
	Gesture   bool
	Cookies   []cookies.Considered // that go along or stay behind
	Elsewhere bool                 // the site has some in another partition
	Rule      string               // the ID of the Conditions that it goes under
	Refused   string               // the rule of the page that keeps it from being made, as in RefusedError
	Told      bool                 // it has been told of already, before a service worker left it to the network
	Visit     string               // Request.Visit
	Anew      bool                 // past what is kept, as a reload with shift
	Client    *Client              // the page that asks; nil: the browser does
	asked     Request
}

// Client is what decides whether a page may ask for something local.
type Client struct {
	Space  string // its address space, "" for the public one
	Secure bool
	Free   bool // it goes there itself, which isn't held to the rules
}

func (t *watched) client(ctx context.Context) *Client {
	asks, known := clientOf(ctx)
	top := t.page
	if t.kind() == "document" {
		asks, _ = url.Parse(t.r.InitiatorOrigin)
		known, top = t.r.InitiatorOrigin != "", ""
	}
	if !known {
		return nil
	}
	switch asks {
	case nil:
		return &Client{}
	case Browser:
		return &Client{Space: "loopback"}
	}
	c := &Client{Space: t.spaceOf(asks.Hostname()), Secure: Trustworthy(asks), Free: t.kind() == "document"}
	if u, err := url.Parse(top); err == nil && top != "" && !Trustworthy(u) {
		c.Secure = false
	}
	return c
}

// Again is the request as the page made it, to be made once more.
func (s *Sent) Again() Request {
	r := s.asked
	r.Header, r.OnHead, r.OnBody, r.Named, r.Begun = r.Header.Clone(), nil, nil, nil, time.Time{}
	return r
}

// Initiator is what has made a page ask for something.
type Initiator struct {
	Type      string       // "parser", "script" or "other"
	URL       string       // of the document, the style sheet or the module that names it
	Line, Col int          // there, from 1; 0: not known
	Stack     []StackFrame // of the script that ran, the innermost first
	Blocks    string       // "Blocking" or "NonBlocking", for scripts and style sheets
	Preload   bool         // a link with rel=preload or modulepreload asks
}

// StackFrame is a function of a script that runs.
type StackFrame struct {
	Function, URL string
	Line, Column  int  // from 1
	Async         bool // it awaits what the ones before it do
	Script        int  // the script's number, of those of the page and its frames; 0: it's gone
	Led           int  // see v8.StackFrame
	Why           string
}

// Answered is the head of an answer.
type Answered struct {
	ID         string
	URL        string
	Status     int
	StatusText string
	Header     http.Header // as it came, each name with all its values
	Server     *Answered   // what the server said, if who holds the request changed the head
	Given      bool        // by who holds the request, and nothing of it by a server
	Ahead      bool        // it came, and who holds the request decides about it
	Sent       http.Header // the request's as they were sent; nil if it wasn't
	Protocol   string      // "h3", "h2", "http/1.1"
	Kept       string      // "memory" or "disk": it came from there
	Space      string      // the address space of the server, "" for the public one
	At         time.Time
	Refused    []cookies.Refused // cookies it tried to set
	Partition  string            // a cookies.PartitionKey: where partitioned ones of it go
	Timing     *Timing           // nil if the answer never came to that
	TLS        *tls.ConnectionState
	Encoded    int       // the length of the head as it came, over HTTP/1 and HTTP/2
	Text       string    // that head, if it is known
	Led        bool      // here by another answer of a worker
	Handed     bool      // it belongs to the worker whose script it is: see WorkerScript
	Barred     bool      // the page gets nothing of it, only that the request failed
	By         *ByWorker // the service worker's way to it, nil if there was none
}

// Came is a part of the body.
type Came struct {
	ID    string
	Bytes int
	Wire  int    // as they came, only for a request that doesn't end yet
	Body  []byte // all until now, to be read only; nil if it is longer than what is kept
	At    time.Time

	Handed bool // as Answered.Handed
}

// Here says that all of a body is there, of a request that ends when its page has taken it.
type Here struct {
	ID   string
	Body []byte // to be read only
}

// bufferDelay is when a page begins to take a body by itself that nobody reads
// (buffering_bytes_consumer.cc).
const bufferDelay = 50 * time.Millisecond

// Reading is how far a page has read an answer.
type Reading struct {
	mu             sync.Mutex
	over, canceled bool
	then           func(canceled bool)
}

// Begins notes that the page has the head h of the answer, or none. Unless h has no-store,
// it soon takes the body, whether a script reads it or not.
func (r *Reading) Begins(h http.Header) {
	if h == nil {
		r.Over(false)
	} else if !NoStore(h) {
		time.AfterFunc(bufferDelay, func() { r.Over(false) })
	}
}

// Over notes that all of it is read, or that the page doesn't want the rest.
func (r *Reading) Over(canceled bool) {
	r.mu.Lock()
	if r.over {
		r.mu.Unlock()
		return
	}
	then := r.then
	r.over, r.canceled, r.then = true, canceled, nil
	r.mu.Unlock()
	if then != nil {
		then(canceled)
	}
}

func (r *Reading) after(fn func(canceled bool)) {
	r.mu.Lock()
	over, canceled := r.over, r.canceled
	if !over {
		r.then = fn
	}
	r.mu.Unlock()
	if over {
		fn(canceled)
	}
}

// NoStore reports whether an answer with these headers may not be kept.
func NoStore(h http.Header) bool {
	for _, v := range h.Values("Cache-Control") {
		for d := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(d), "no-store") {
				return true
			}
		}
	}
	return false
}

// Event is one that an EventSource has got from the answer to a request.
type Event struct {
	ID               string
	Name, Last, Data string // Last: the id that the server gave it or one before
	At               time.Time
}

// Ended is the end of a request. Err is nil also for an answer such as 404.
type Ended struct {
	ID        string
	Err       error
	Body      []byte // decoded; nil if it is longer than what is kept
	Whole     bool   // Body is all
	WireBytes int    // with the head, and the marks of chunks or frames, over HTTP/1 and HTTP/2
	Unsent    bool   // it was offline
	Own       *Sizes // of an answer that no server gave, and of the script of a worker
	Handed    bool   // as Answered.Handed
	At        time.Time
}

// Sizes are how long an answer is said to be: with its head, and its body alone.
type Sizes struct{ All, Body int }

// watchKeeps is how much of one body the developer tools can show, as in Chromium.
const watchKeeps = 20 << 20

type (
	watchKey    struct{}
	documentKey struct{}
	watchedKey  struct{}
	frameKey    struct{}
)

// WithWatch has the requests made with ctx told to w.
func WithWatch(ctx context.Context, w *Watch) context.Context {
	ctx = context.WithValue(ctx, watchKey{}, w)
	if w == nil { // what the tools themselves ask for
		return ctx
	}
	return trace.With(ctx, &w.Trace)
}

// WithWatchOf is ctx with the requests made with it told to who is told of those of from.
func WithWatchOf(ctx, from context.Context) context.Context {
	w, _ := from.Value(watchKey{}).(*Watch)
	return WithWatch(ctx, w)
}

// WithInnerWatch is WithWatch for a part of what ctx belongs to that has a Watch of
// its own, such as a worker of a page: what it requests is told to w alone, but w shows
// the Network of the Watch around it unless it has one.
func WithInnerWatch(ctx context.Context, w *Watch) context.Context {
	if out, _ := ctx.Value(watchKey{}).(*Watch); out != w {
		w.around.Store(out)
	}
	return WithWatch(ctx, w)
}

// PastKept reports whether the requests made with ctx go past what is kept (PastCache).
func PastKept(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.past.Load() > 0
}

// Watching reports whether somebody listens to what is requested with ctx.
func Watching(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.some.Load()
}

// WithDocument says for which page the requests made with ctx are: the one that
// the request with that ID (Response.Request) has brought.
func WithDocument(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, documentKey{}, id)
}

// WithFrame says from which frame the requests made with ctx are; "" is the page of the
// tab, or of the target that the Watch is of. page is the address of the document there.
func WithFrame(ctx context.Context, id, page string) context.Context {
	return context.WithValue(ctx, frameKey{}, frame{id: id, page: page})
}

type heldAsKey struct{}

// WithHeldAs says that who holds the requests made with ctx finds them in id, not in the frame. It
// is as in WithFrame.
func WithHeldAs(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, heldAsKey{}, id)
}

type iconKey struct{}

// WithIcon says that the requests made with ctx are for the icon of a page: Kind is
// "icon" for them. Chromium tells its developer tools that such a one is no picture of it.
func WithIcon(ctx context.Context) context.Context { return context.WithValue(ctx, iconKey{}, true) }

type frame struct {
	id, page string
	sealed   bool
}

// WithSealed says of a ctx from WithFrame that what is loaded there gets an origin of its
// own, by the sandbox of the frame. Only the Watch is told.
func WithSealed(ctx context.Context) context.Context {
	f := frameOf(ctx)
	f.sealed = true
	return context.WithValue(ctx, frameKey{}, f)
}

// FrameID is what WithFrame has said.
func FrameID(ctx context.Context) string { return frameOf(ctx).id }

func frameOf(ctx context.Context) frame {
	f, _ := ctx.Value(frameKey{}).(frame)
	return f
}

var watchedIDs atomic.Int64

// NewDocumentID is an ID for a document, and for the request that brings it or the script
// of a worker: Chromium's are random, and only the others are counted.
func NewDocumentID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%X", b)
}

// NewID is an ID for any other request.
func NewID() string { return "1000." + strconv.FormatInt(watchedIDs.Add(1), 10) }

// watched is one request that a Watch is told of.
type watched struct {
	w         *Watch
	id        string
	document  string
	page      string
	top       *url.URL // of that page if no other site comes between
	apart     bool     // one does
	refused   string
	frame     string
	sealed    bool
	r         Request
	spaceOf   func(host string) string
	referer   *string     // what AddHeaders has instead of the page's, as it was given
	added     http.Header // of the request, with those of AddHeaders; nil: none
	times     timed
	begun     time.Time
	jar       *cookies.CookieJar // nil if no cookies go with it, nor are kept
	asked     cookies.Asked
	takes     []cookies.Considered
	elsewhere bool
	icon      bool // see WithIcon

	mu     sync.Mutex
	sent   bool
	head   bool // the last answer has been told
	over   bool
	kept   string
	unsent bool
	last   *Answered
	at     time.Time // of the last Sent
	body   []byte
	size   int
	told   bool   // see Sent.Told
	shown  string // the address that the page asked for, if who holds it had another one asked
	led    bool   // see Answered.Led
	worker WorkerTimes
	by     *ByWorker

	script  *WorkerScript      // that this gets
	dressed func() http.Header // with what the browser adds
}

// watch begins to follow r; nil if nobody may ask for it. The ID is given also when
// nobody listens yet: the page that comes is known by it.
func (f *Fetcher) watch(ctx context.Context, r Request) *watched {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	if w == nil || r.Own {
		return nil
	}
	if h, _ := ctx.Value(handedKey{}).(*handed); h != nil && h.t.w == w && h.taken.CompareAndSwap(false, true) {
		h.t.r = r
		return h.t
	}
	t := &watched{w: w, id: cmp.Or(r.Name, r.ID), r: r, begun: clock.Now()}
	t.times.conns = &f.numbers
	t.dressed = func() http.Header { return f.shownHeaders(ctx, t.r) }
	t.icon = ctx.Value(iconKey{}) != nil
	if t.id == "" {
		switch t.kind() {
		case "document", "iframe", "prefetch", "worker", "sharedworker", "serviceworker":
			t.id = NewDocumentID()
		default:
			t.id = NewID()
		}
	}
	t.script, _ = ctx.Value(scriptKey{}).(*WorkerScript)
	t.document, _ = ctx.Value(documentKey{}).(string)
	if page, cross, ok := TopLevel(ctx); ok && page != nil {
		if t.page, t.apart = page.String(), cross; !cross {
			t.top = page
		}
	}
	in := frameOf(ctx)
	t.frame, t.sealed, t.page = in.id, in.sealed, cmp.Or(in.page, t.page)
	if t.kind() == "document" || r.Name != "" || forRule(r.Priority) {
		t.document, t.page = t.id, r.URL
	}
	if r.Named != nil {
		r.Named(t.id)
	}
	return t
}

func watchedOf(ctx context.Context) *watched {
	t, _ := ctx.Value(watchedKey{}).(*watched)
	return t
}

func (t *watched) kind() string {
	mode, dest := strings.ToLower(strings.TrimSpace(t.r.Mode)), strings.ToLower(strings.TrimSpace(t.r.Dest))
	switch {
	case t.r.Shown != "":
		return t.r.Shown
	case forRule(t.r.Priority):
		return "prefetch"
	case t.r.XHR:
		return "xhr"
	case t.icon:
		return "icon"
	case dest == "" && (mode == "" || mode == "navigate"):
		return "document"
	case dest == "empty":
		return ""
	}
	return dest
}

func (t *watched) on() bool { return t != nil && (t.script != nil || t.w.heard()) }

// asks is told which cookies are looked for, before goes.
func (t *watched) asks(jar *cookies.CookieJar, r cookies.Asked) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.jar, t.asked = jar, r
	t.mu.Unlock()
	if _, cross := cookies.TopSite(r.Partition); jar != nil && (cross || !r.SameSite) {
		t.meets(nil)
	}
	if !t.on() {
		return
	}
	takes, elsewhere := jar.Consider(r)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.takes, t.elsewhere = takes, elsewhere
}

// Order is when a Watch is told of a request that a script makes: after the one before it.
type Order struct {
	before <-chan struct{}
	told   chan struct{}
	once   sync.Once
}

// Next is the turn after t, which may be nil.
func (t *Order) Next() *Order {
	next := &Order{told: make(chan struct{})}
	if t != nil {
		next.before = t.told
	}
	return next
}

// turnWait is how long a request waits at most until the one before it has been told.
const turnWait = 20 * time.Millisecond

func (t *Order) wait() {
	if t == nil || t.before == nil {
		return
	}
	select {
	case <-t.before:
	default:
		late := time.NewTimer(turnWait)
		defer late.Stop()
		select {
		case <-t.before:
		case <-late.C:
		}
	}
}

// Over lets the next one be told.
func (t *Order) Over() {
	if t != nil {
		t.once.Do(func() { close(t.told) })
	}
}

// goes is told before a request goes out, with everything that it has.
func (t *watched) goes(r *http.Request) {
	if !t.on() {
		return
	}
	t.r.Order.wait()
	defer t.r.Order.Over()
	at := clock.Now()
	out := clock.Now()
	t.times.starts(out)
	if t.asksFirst(r) {
		return // see asks
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return
	}
	s := t.step(r.Method, r.URL.String(), r.Header.Clone())
	s.Wire, s.Cookies, s.Elsewhere, s.Client = true, t.takes, t.elsewhere, t.client(r.Context())
	if p := t.w.paceFor(r.URL); p != nil {
		s.Rule = p.ID
	}
	if s.Out = out; t.sent {
		s.At, s.Redirect = at, t.last
	} else {
		s.At = t.begun
	}
	s.Told, t.told = t.told, false
	if r.Method != t.r.Method && !(t.r.Method == "" && r.Method == http.MethodGet) {
		s.Body = nil // a redirect made a GET of it
	}
	t.sent, t.head, t.last, t.at = true, false, nil, s.At
	t.w.has(s, t.kept)
	t.tell(s)
}

func (t *watched) step(method, address string, h http.Header) *Sent {
	if method == "" {
		method = http.MethodGet
	}
	page := t.page
	if forRule(t.r.Priority) {
		page = address
	}
	apart := t.apart
	if t.top != nil && inFrame(t.r.Dest) {
		u, err := url.Parse(address)
		apart = err != nil || !SameSite(t.top, u)
	}
	if t.referer != nil { // the page takes it for its own, whatever the server gets
		if h = h.Clone(); h == nil {
			h = http.Header{}
		}
		h.Set("Referer", *t.referer)
	}
	body := t.r.Body
	if t.r.Mixed != nil {
		body = t.r.Mixed
	}
	return &Sent{ID: t.id, Visit: t.r.Visit, Anew: t.r.Cache == "reload", Refused: t.refused, Document: t.document, Page: page, Apart: apart, Frame: t.frame, Sealed: t.sealed, Kind: t.kind(), Method: method, URL: address, Header: h, Body: body, Mixed: t.r.Mixed != nil,
		From: t.r.Referrer, Policy: t.r.Policy, By: t.r.By, Priority: t.r.Priority, At: clock.Now(), Gesture: t.kind() == "document" && !t.r.Unasked, asked: t.r}
}

// before is told that the other site is asked for permission to send r, with the header h.
func (t *watched) before(r *http.Request, h http.Header) {
	t.r.Order.wait()
	defer t.r.Order.Over()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over || t.told {
		return
	}
	s := t.step(r.Method, r.URL.String(), h)
	if s.Client = t.client(r.Context()); t.sent {
		s.Redirect = t.last
	} else {
		s.At = t.begun
	}
	t.sent, t.head, t.last, t.at, t.told = true, false, nil, s.At, true
	t.tell(s)
}

// answered is told of the answer to r, before anything is taken from it.
func (t *watched) answered(r *http.Request, resp *http.Response, kept string) {
	if t != nil && resp != nil && kept == "" && len(resp.Header["Set-Cookie"]) > 0 && t.jar != nil {
		t.meets(http.Header{"Set-Cookie": resp.Header["Set-Cookie"], "Date": resp.Header["Date"]})
	}
	if !t.on() || resp == nil {
		return
	}
	a := answerOf(t.id, r, resp)
	a.Kept, a.Space = kept, t.spaceOf(r.URL.Hostname())
	a.Timing = t.times.done()
	if a.Timing != nil {
		a.Timing.Worker = WorkerTimes{Start: t.worker.Start, Ready: t.worker.Ready}
	}
	if kept == "" && resp.ProtoMajor == 1 && a.Timing != nil && a.Timing.got != nil {
		if a.Text = a.Timing.got.Head(); a.Text != "" {
			a.Encoded = len(a.Text)
		}
	}
	if kept == "" && resp.ProtoMajor == 2 && a.Timing != nil && a.Timing.got != nil {
		a.Encoded = int(a.Timing.got.Packed())
	}
	if t.asksFirst(r) {
		t.preflight(r, a)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	a.URL = cmp.Or(t.shown, a.URL)
	a.Partition = t.asked.Partition
	if kept == "" {
		a.Refused = t.jar.Refuses(t.asked, resp.Header)
	}
	if !t.over {
		t.last = a
	}
}

// instead is told that the page has asked for address, unlike what is sent; "": no longer.
func (t *watched) instead(address string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if address == "" || t.shown == "" {
		t.shown = address
	}
}

// asksFirst reports whether r is the question that goes before the request.
func (t *watched) asksFirst(r *http.Request) bool {
	return r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" && t.r.Method != http.MethodOptions
}

// ahead tells of the answer to r before it is held.
func (t *watched) ahead(r *http.Request) {
	if !t.on() || t.asksFirst(r) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if a := t.last; a != nil && a.Kept == "" && !t.over {
		b := *a
		b.Ahead = true
		t.tell(&b)
	}
}

// changed is told that who holds r gave out as its answer. own: with the server's body.
func (t *watched) changed(r *http.Request, out *http.Response, own bool) {
	if !t.on() || t.asksFirst(r) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return
	}
	_, text, _ := strings.Cut(out.Status, " ")
	b := Answered{ID: t.id, URL: r.URL.String(), Protocol: "http/1.1", Timing: keptTiming(t.begun), At: clock.Now(), Given: !own}
	if own && t.last != nil {
		b = *t.last
		b.Server = cmp.Or(t.last.Server, t.last)
	} else if own {
		b.TLS, b.Kept = out.TLS, t.kept
	}
	if b.Status, b.StatusText, b.Header = out.StatusCode, text, out.Header.Clone(); b.Given {
		b.Encoded = headLength(out) - len("\r\n") // as long as in Chromium: a line ends with one byte, and there is no space after the colon
		for _, l := range out.Header {
			b.Encoded -= 2 * len(l)
		}
	}
	if t.last = &b; b.Given {
		t.told = false // where that leads is told of again
	}
}

// renewed is told that the server's last answer, a 304, makes res what the page gets.
func (t *watched) renewed(res *Response) {
	if !t.on() {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil || t.last.Status != http.StatusNotModified {
		return
	}
	b := *t.last
	b.Server = cmp.Or(b.Server, t.last)
	b.Status, b.Header = res.StatusCode, res.Header.Clone()
	if b.StatusText != "" {
		b.StatusText = cmp.Or(res.StatusText, http.StatusText(res.StatusCode))
	}
	t.last = &b
}

func answerOf(id string, r *http.Request, resp *http.Response) *Answered {
	_, text, _ := strings.Cut(resp.Status, " ")
	if resp.ProtoMajor != 1 {
		text = ""
	}
	return &Answered{TLS: resp.TLS, Encoded: headLength(resp), ID: id, URL: r.URL.String(), Status: resp.StatusCode, StatusText: text, Header: resp.Header.Clone(),
		Sent: r.Header.Clone(), Protocol: normalizeHTTPProto(resp.Proto), At: clock.Now()}
}

// headLength is how long the head of an answer over HTTP/1 is.
func headLength(resp *http.Response) int {
	if resp.ProtoMajor != 1 {
		return 0
	}
	n := len("HTTP/1.1 \r\n\r\n") + len(resp.Status)
	for name, l := range resp.Header {
		for _, v := range l {
			n += len(name) + len(": \r\n") + len(v)
		}
	}
	for _, v := range resp.TransferEncoding { // Go takes it away
		n += len("Transfer-Encoding: \r\n") + len(v)
	}
	return n
}

// preflight tells of the question that goes before a request to another origin, which
// is a request of its own.
func (t *watched) preflight(r *http.Request, a *Answered) {
	s := t.step(r.Method, a.URL, a.Sent)
	s.ID, s.Kind, s.Body, s.Wire, s.Gesture, s.Client = t.id+".preflight", "preflight", nil, true, false, t.client(r.Context())
	a.ID = s.ID
	t.tell(s)
	t.tell(a)
	t.tell(&Ended{ID: s.ID, Whole: true, At: clock.Now()})
}

// keeps is told that the answer needs no request.
func (t *watched) keeps(where string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.kept = "memory"
	if strings.HasPrefix(where, "on disk") {
		t.kept = "disk"
	}
}

// has notes that a document has the file of s, and where it was asked for first. That is
// the place that Chromium names also for another document which gets it from memory.
func (w *Watch) has(s *Sent, kept string) {
	if !blinkKeeps[s.Kind] {
		return
	}
	address, _, _ := strings.Cut(s.URL, "#")
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.had == nil || len(w.had) > 5000 {
		w.had, w.by = map[string]bool{}, map[string]*Initiator{}
	}
	w.had[s.Document+" "+address] = true
	if kept == "" {
		w.by[address] = s.By
		return
	}
	first := w.by[address]
	if kept == "memory" && s.By != nil && first != nil && s.By.Type == "parser" && first.Type == "parser" {
		by := *s.By
		by.Line, by.Col = first.Line, first.Col
		s.By = &by
	}
}

// again reports whether a request that memory answers is for a file that its document has
// already. Chromium tells its developer tools of each once (cached_resources_map_ of
// resource_fetcher.cc).
func (t *watched) again() bool {
	if t.sent || t.kept != "memory" || !blinkKeeps[t.kind()] {
		return false
	}
	address, _, _ := strings.Cut(t.r.URL, "#")
	t.w.mu.Lock()
	defer t.w.mu.Unlock()
	return t.w.had[t.document+" "+address]
}

// blinkKeeps are the kinds of files that Blink has in its own memory (MemoryCache).
var blinkKeeps = map[string]bool{"style": true, "script": true, "image": true, "font": true}

// heads tells of the last answer, once.
func (t *watched) heads(res *Response) {
	if t.head {
		return
	}
	if !t.sent {
		t.sent = true
		s := t.step(t.r.Method, res.URL, t.asIfSent())
		t.at = s.At
		t.w.has(s, t.kept)
		t.tell(s)
	}
	if t.by != nil {
		t.head = true
		t.tell(t.workerAnswer(res))
		return
	}
	a := t.last
	if a == nil || a.URL != res.URL && t.kept != "" {
		a = &Answered{Timing: keptTiming(t.begun), TLS: res.TLS, ID: t.id, URL: res.URL, Status: res.StatusCode, StatusText: res.StatusText, Header: res.Header.Clone(), Protocol: res.Protocol, Kept: t.kept, At: clock.Now()}
	}
	if s := SchemeOf(res.URL); a.Protocol == "" && (s == "file" || s == "data") {
		a.Protocol = s
	}
	if res.onFile != nil {
		a.StatusText, a.Header, a.Encoded = "OK", res.onFile, -1
	}
	a.Space = res.local
	t.head = true
	t.tell(a)
}

// asIfSent are the headers of the request as they are shown though it never went out. Blink adds
// few to one that it answers itself; it has no cache of its own for pages and what scripts fetch.
func (t *watched) asIfSent() http.Header {
	h := t.r.Header.Clone()
	if t.added != nil && (t.kept != "memory" || !blinkKeeps[t.kind()]) {
		h = t.added.Clone()
	}
	if h == nil {
		h = http.Header{}
	}
	kind := t.kind()
	if t.refused != "" {
		return h
	}
	full := t.dressed()
	if t.kept == "memory" && (kind == "style" || kind == "script" || kind == "image" || kind == "font") {
		if kind == "image" {
			h.Set("User-Agent", full.Get("User-Agent"))
		}
		return h
	}
	if by := h.Get("Referer"); by != "" {
		full.Set("Referer", by)
	}
	return full
}

// follow has r's answer told of as the page gets it.
func (t *watched) follow(r Request) Request {
	if t == nil {
		return r
	}
	if head := r.OnHead; head != nil {
		r.OnHead = func(res *Response) {
			res.Request = t.id
			if t.on() {
				t.mu.Lock()
				t.heads(res)
				t.mu.Unlock()
			}
			head(res)
		}
	}
	if body := r.OnBody; body != nil {
		r.OnBody = func(b []byte) error {
			if t.on() {
				t.came(b)
			}
			return body(b)
		}
	}
	return r
}

// early reports whether Chromium tells of r's answer before all of it is there, though
// the page has to wait: scripts and fonts are kept back until then.
func (t *watched) early() bool {
	switch t.kind() {
	case "style", "image":
		return true
	case "prefetch":
		return !forRule(t.r.Priority)
	}
	return false
}

// reads has an answer, res, that is read as a whole told of as it comes from body.
func (t *watched) reads(res *Response, body io.Reader) io.Reader {
	t.mu.Lock()
	t.heads(res)
	t.mu.Unlock()
	return bufio.NewReaderSize(reading(func(b []byte) (int, error) {
		n, err := body.Read(b)
		if n > 0 && t.on() {
			t.came(b[:n])
		}
		return n, err
	}), 64<<10)
}

type reading func([]byte) (int, error)

func (r reading) Read(b []byte) (int, error) { return r(b) }

// came tells of b, the next part of the body.
func (t *watched) came(b []byte) {
	t.mu.Lock()
	if t.size += len(b); t.size <= watchKeeps {
		t.body = append(t.body, b...)
	} else {
		t.body = nil
	}
	all := t.body[:len(t.body):len(t.body)]
	t.mu.Unlock()
	t.tell(&Came{ID: t.id, Bytes: len(b), Body: all, At: clock.Now()})
}

// ends is told how r ended.
func (t *watched) ends(res *Response, err error) {
	if t == nil {
		return
	}
	if res != nil {
		res.Request = t.id
	}
	var bad *StatusError
	if errors.As(err, &bad) {
		bad.Request = t.id
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return
	}
	t.over = true
	if !t.on() {
		return
	}
	var status *StatusError
	if errors.As(err, &status) && res != nil {
		err = nil
	}
	if res != nil && err == nil && t.again() {
		return
	}
	if res != nil {
		t.heads(res)
	} else if !t.sent {
		t.tell(t.step(t.r.Method, t.r.URL, t.asIfSent()))
	} else if t.last != nil && !t.head { // the answer is what is wrong
		a := *t.last
		blocked := (*BlockedError)(nil)
		a.Barred = errors.Is(err, ErrCORS) || errors.As(err, &blocked) && t.kind() != "document" && !inFrame(t.kind())
		t.tell(&a)
	}
	e := &Ended{ID: t.id, Err: err, At: clock.Now(), Unsent: t.unsent}
	if !e.At.After(t.at) { // it took less than a tick of the clock, half a millisecond on Windows
		e.At = t.at.Add(time.Microsecond) // without any time it counts as not ended
	}
	if err == nil && res != nil {
		e.WireBytes = res.WireBytes
		if res.onFile != nil {
			e.WireBytes = len(res.Body)
		}
		switch {
		case t.size > 0:
			e.Body, e.Whole = t.body, t.size <= watchKeeps
		case len(res.Body) <= watchKeeps && !res.partial:
			if e.Body, e.Whole = res.Body, true; len(res.Body) > 0 {
				t.tell(&Came{ID: t.id, Bytes: len(res.Body), Body: res.Body, At: e.At})
			}
		}
		if a := t.last; a != nil && a.Given {
			e.WireBytes += a.Encoded
		} else if t.kept != "" || t.by != nil {
			e.WireBytes = 0
		} else if a := t.last; a != nil && a.Timing != nil && a.Timing.got != nil {
			e.WireBytes = int(a.Timing.got.Bytes())
		}
	}
	size := max(t.size, 0)
	if res != nil {
		size = max(size, len(res.Body))
	}
	t.body = nil
	if t.r.Reading == nil || e.Err != nil || size == 0 {
		t.tell(e)
		return
	}
	late := NoStore(res.Header)
	if n := e.WireBytes; late && n > 0 {
		if t.last != nil {
			n -= t.last.Encoded
		}
		t.tell(&Came{ID: t.id, Wire: max(n, 0), At: e.At})
	}
	if !late && e.Whole {
		t.tell(&Here{t.id, e.Body})
	}
	t.r.Reading.after(func(canceled bool) { // the loader of Blink has a pipe that is full (ResourceLoader::DidFinishLoading)
		if now := clock.Now(); (late || canceled) && now.After(e.At) {
			e.At = now
		}
		if canceled {
			e.Err, e.Body, e.Whole = context.Canceled, nil, false
		}
		t.tell(e)
	})
}

// TellData tells of a file that is in its own address, r.URL, which needs no request.
func (f *Fetcher) TellData(ctx context.Context, r Request, kind string, body []byte) {
	if !Watching(ctx) {
		return
	}
	t := f.watch(ctx, r)
	if t == nil {
		return
	}
	h := r.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("User-Agent", f.GetUserAgent())
	t.tell(t.step(http.MethodGet, r.URL, h))
	now := clock.Now()
	t.tell(&Answered{ID: t.id, URL: r.URL, Status: 200, StatusText: "OK", Header: http.Header{"Content-Type": {kind}}, Protocol: "data", Kept: "memory", At: now})
	if len(body) > 0 {
		t.tell(&Came{ID: t.id, Bytes: len(body), At: now})
	}
	t.tell(&Ended{ID: t.id, Body: body, Whole: true, At: now.Add(time.Microsecond)})
}

// Own is what a page itself has for a request.
type Own struct {
	Status     int
	StatusText string
	Header     http.Header
	Body       []byte
	Err        error
}

// TellOwn tells of a script's request that needs no server: a is the answer that a blob:
// address leads to, nil for a data: address. Chromium counts the bytes of both differently.
func (f *Fetcher) TellOwn(ctx context.Context, r Request, a *Own) {
	if script, _ := ctx.Value(scriptKey{}).(*WorkerScript); script == nil && !Watching(ctx) {
		return
	}
	kind, sizes, head := "blob", Sizes{}, -1
	if a == nil {
		kind, head, a = "data", 0, &Own{}
		if !r.XHR {
			r.Shown = "other"
		}
		if got, err := data(http.MethodGet, r.URL); err != nil {
			a.Err = errors.New("net::ERR_INVALID_URL")
		} else {
			a.Status, a.StatusText, a.Header, a.Body = got.StatusCode, got.StatusText, got.Header, got.Body
			sizes = Sizes{len(got.Body), len(got.Body)}
		}
	} else {
		sizes.Body = len(a.Body)
	}
	if r.Priority == "at_once" {
		if head = 0; kind == "data" {
			sizes = Sizes{-1, 0}
		}
	}
	t := f.watch(ctx, r)
	if t == nil {
		return
	}
	h := r.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("User-Agent", f.GetUserAgent())
	t.tell(t.step(r.Method, r.URL, h))
	now := clock.Now()
	if a.Err != nil {
		t.tell(&Ended{ID: t.id, Err: a.Err, At: now})
		return
	}
	t.tell(&Answered{ID: t.id, URL: r.URL, Status: a.Status, StatusText: a.StatusText, Header: a.Header, Protocol: kind, Encoded: head, At: now})
	if len(a.Body) > 0 {
		t.tell(&Came{ID: t.id, Bytes: len(a.Body), At: now})
	}
	t.tell(&Ended{ID: t.id, Body: a.Body, Whole: true, Own: &sizes, At: now.Add(time.Microsecond)})
}

// RefusedError is that a rule of the page has kept a request from being made: "csp" or
// "mixed-content", as the developer tools call them.
type RefusedError struct{ Rule string }

func (e *RefusedError) Error() string { return "refused by the page: " + e.Rule }

// TellRefused tells of r, which isn't made since a rule of the page is against it.
func (f *Fetcher) TellRefused(ctx context.Context, r Request, rule string) {
	if !Watching(ctx) {
		return
	}
	t := f.watch(ctx, r)
	if t == nil {
		return
	}
	h := WithAddedHeaders(ctx, r.Dest, r.Header).Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("User-Agent", f.GetUserAgent())
	if h.Get("Referer") == "" {
		h.Set("Referer", "")
	}
	t.r.Header, t.refused = h, rule
	t.ends(nil, &RefusedError{rule})
}

// Do executes an HTTP(S) request with custom headers and body.
func (f *Fetcher) Do(ctx context.Context, r Request) (*Response, error) {
	t := f.watch(ctx, r)
	if t == nil {
		return f.do(ctx, r)
	}
	if t.refuses() {
		t.blocked()
		return nil, ErrInspector
	}
	r.Allow = t.passes(r.Allow)
	t.spaceOf = f.hosts.spaceOf
	if extra := addedHeaders(ctx, r.Dest); extra != nil {
		r.Header = WithAddedHeaders(ctx, r.Dest, r.Header)
		t.added = r.Header
	}
	if by := t.added["Referer"]; by != nil && !navigates(r.Dest) {
		t.referer = &by[0]
	}
	if t.w.past.Load() > 0 && !strings.EqualFold(r.Cache, "only-if-cached") { // InspectorNetworkAgent::PrepareRequest
		r.Cache = "reload"
	}
	res, err := f.do(t.times.trace(context.WithValue(ctx, watchedKey{}, t)), t.follow(r))
	if errors.Is(err, ErrInspector) {
		t.blocked()
		return nil, err
	}
	t.ends(res, err)
	if blocked := (*BlockedError)(nil); err != nil && res == nil || errors.Is(err, ErrCORS) || errors.As(err, &blocked) {
		err = &askedError{err, t.id}
	}
	return res, err
}

// Watched reports whether the requests made with ctx are a page's, which the developer
// tools show, and not of the browser's own.
func Watched(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil
}

// askedError is what is wrong with the answer to a request, with its ID.
type askedError struct {
	error
	id string
}

func (e *askedError) Unwrap() error { return e.error }

// About is err, which is about the answer res, for RequestOf.
func (res *Response) About(err error) error { return &askedError{err, res.Request} }

// RequestOf is the ID of the request that err is about, or "".
func RequestOf(err error) string {
	if e := (*askedError)(nil); errors.As(err, &e) {
		return e.id
	}
	return ""
}

// Networks has Networked say so until stop is called: a client looks at the requests.
func (w *Watch) Networks() (stop func()) {
	w.networks.Add(1)
	return sync.OnceFunc(func() { w.networks.Add(-1) })
}

// Styles has the rules that ask for style sheets say where they are, until stop is called:
// Chromium looks for that only for the CSS of the tools.
func (w *Watch) Styles() (stop func()) {
	w.styles.Add(1)
	return sync.OnceFunc(func() { w.styles.Add(-1) })
}

// Styled reports whether someone looks at the styles of what ctx belongs to.
func Styled(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.styles.Load() > 0
}

// Scripts has whole call stacks told, until stop is called.
func (w *Watch) Scripts() (stop func()) {
	w.scripts.Add(1)
	return sync.OnceFunc(func() { w.scripts.Add(-1) })
}

// WholeStacks reports whether a client looks at the scripts. Without one V8 looks only for
// the innermost call (V8Debugger::captureStackTrace).
func (w *Watch) WholeStacks() bool { return w.scripts.Load() > 0 }

// Networked reports whether someone looks at the requests of ctx.
func Networked(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.networks.Load() > 0
}
