package fetch

import (
	"context"
	"errors"
	"hash/fnv"
	"io"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/board/clock"
	"godeep/pkg/web/cookies"
)

// ErrOffline is what a request ends with while the developer tools have the tab offline.
var ErrOffline = errors.New("net::ERR_INTERNET_DISCONNECTED")

// ErrInspector is what a request ends with whose address the developer tools block.
var ErrInspector = errors.New("net::ERR_BLOCKED_BY_CLIENT")

// Conditions are how fast the network seems to be for some requests.
type Conditions struct {
	For     *AddressPattern // nil: for all
	ID      string
	Offline bool
	Latency time.Duration // at least so long from what is sent to the head of the answer
	Down    float64       // bytes a second; none if not above 0
	Up      float64
}

// Emulate has the requests of the tab go as the first rule says that is for them. rules are
// those of by, in the place of what they had; those of who came first come first.
// Requests that have been slowed already go on as it says now. Kept answers aren't slowed.
func (w *Watch) Emulate(by any, rules []Conditions) {
	var now []*pace
	for _, c := range rules {
		p := newPace(c)
		p.by = by
		now = append(now, p)
	}
	w.mu.Lock()
	at, old := len(w.paces), []*pace(nil)
	if i := slices.IndexFunc(w.paces, func(p *pace) bool { return p.by == by }); i >= 0 {
		at = i
	}
	rest := slices.Clone(w.paces[:at])
	rest = append(rest, now...)
	for _, p := range w.paces[at:] {
		if p.by == by {
			old = append(old, p)
		} else {
			rest = append(rest, p)
		}
	}
	w.paces = rest
	if w.changed != nil {
		close(w.changed)
		w.changed = nil
	}
	w.mu.Unlock()
	for _, p := range old {
		p.stop(w)
	}
}

// Block has the requests of the tab, but not those for documents, fail that the block of
// anyone says so of. That of by is block from now on, or none.
func (w *Watch) Block(by any, block func(u *url.URL) bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	blocks := maps.Clone(w.blocks)
	if delete(blocks, by); block != nil {
		if blocks == nil {
			blocks = map[any]func(*url.URL) bool{}
		}
		blocks[by] = block
	}
	w.blocks = blocks
}

// blocker is what says whether an address is blocked, or nil.
func (w *Watch) blocker() func(*url.URL) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	blocks := w.blocks
	if len(blocks) == 0 {
		return nil
	}
	return func(u *url.URL) bool {
		for _, block := range blocks {
			if block(u) {
				return true
			}
		}
		return false
	}
}

// NoPeers has the WebRTC connections of the tab reach nobody, for the client who, or no longer.
func (w *Watch) NoPeers(who any, none bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if delete(w.apart, who); none {
		if w.apart == nil {
			w.apart = map[any]bool{}
		}
		w.apart[who] = true
	}
	w.peerless.Store(len(w.apart) > 0)
}

// Peerless reports whether the WebRTC connections made with ctx reach nobody.
func Peerless(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.peerless.Load()
}

func (w *Watch) paceFor(u *url.URL) *pace {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, p := range w.paces {
		if p.For == nil || p.For.Matches(u) {
			return p
		}
	}
	return nil
}

// refuses reports whether r is blocked.
func (t *watched) refuses() bool {
	switch t.kind() {
	case "document", "iframe", "frame", "object", "embed":
		return false
	}
	return t.w.refuses(t.r.URL)
}

func (w *Watch) refuses(address string) bool {
	block := w.blocker()
	if block == nil {
		return false
	}
	u, err := url.Parse(address)
	return err == nil && block(u)
}

// Refused reports whether the developer tools block a request with ctx for address.
func Refused(ctx context.Context, address string) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.refuses(address)
}

// blocked ends t, whose address is blocked. One that an answer led there ends twice, as
// in Chromium: Blink stops it, and then its loader.
func (t *watched) blocked() {
	t.mu.Lock()
	led := t.led || t.last != nil
	t.mu.Unlock()
	t.ends(nil, ErrInspector)
	if led && t.on() {
		t.tell(&Ended{ID: t.id, Err: context.Canceled, At: clock.Now()})
	}
}

// passes is allow, and that the developer tools don't block where an answer leads.
func (t *watched) passes(allow func(*url.URL) error) func(*url.URL) error {
	block := t.w.blocker()
	if block == nil || t.kind() == "document" || inFrame(t.r.Dest) {
		return allow
	}
	return func(to *url.URL) error {
		if allow != nil {
			if err := allow(to); err != nil {
				return err
			}
		}
		if !block(to) {
			return nil
		}
		t.mu.Lock()
		s := t.step(t.r.Method, to.String(), t.r.Header.Clone())
		s.Redirect, t.last, t.led = t.last, nil, true
		t.tell(s)
		t.mu.Unlock()
		return ErrInspector
	}
}

// slowly has send see to r, no faster than the conditions say.
func (t *watched) slowly(r *http.Request, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if t == nil {
		return send(r)
	}
	p := t.w.paceFor(r.URL)
	if p == nil {
		return send(r)
	}
	if p.Offline {
		return nil, t.offline()
	}
	ctx := r.Context()
	if r.Body != nil && r.Body != http.NoBody {
		r2 := *r
		r2.Body = &slowUpload{ReadCloser: r.Body, ctx: ctx, t: t, u: r.URL}
		if again := r.GetBody; again != nil {
			r2.GetBody = func() (io.ReadCloser, error) {
				b, err := again()
				if err != nil {
					return nil, err
				}
				return &slowUpload{ReadCloser: b, ctx: ctx, t: t, u: r.URL}, nil
			}
		}
		r = &r2
	}
	resp, err := send(r)
	if err != nil {
		return resp, err
	}
	sent := t.times.wentOut()
	b := &slowBody{ReadCloser: resp.Body, ctx: ctx, w: t.w, u: r.URL}
	if b.bytes, err = p.wait(ctx, 0, sent, true, false); err != nil {
		_ = resp.Body.Close()
		if errors.Is(err, ErrOffline) {
			err = t.offline()
		}
		return nil, err
	}
	t.times.notBefore(sent.Add(p.Latency))
	if resp.Body != nil {
		resp.Body = b
	}
	return resp, nil
}

func (t *watched) offline() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.unsent = true
	return ErrOffline
}

// slowed is rt at the pace for t.
func (t *watched) slowed(rt http.RoundTripper) http.RoundTripper {
	if t == nil {
		return rt
	}
	return roundTripFunc(func(r *http.Request) (*http.Response, error) { return t.slowly(r, rt.RoundTrip) })
}

// wentOut is when the request was sent, or now if that isn't known.
func (t *timed) wentOut() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.now == nil || t.now.Sent.IsZero() {
		return clock.Now()
	}
	return t.now.Sent
}

// stillSends says that a part of the body goes out now. The answer may be there before
// WroteRequest is called.
func (t *timed) stillSends() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.now != nil {
		t.now.Sent = clock.Now()
	}
}

// notBefore says that the head of the answer came at that time or later.
func (t *timed) notBefore(at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.now != nil && t.now.Head.Before(at) {
		t.now.Head = at
	}
}

type slowBody struct {
	io.ReadCloser
	ctx   context.Context
	w     *Watch
	u     *url.URL
	bytes int64
}

func (b *slowBody) Read(to []byte) (int, error) {
	p := b.w.paceFor(b.u)
	if p == nil {
		return b.ReadCloser.Read(to)
	}
	if p.Offline {
		return 0, ErrOffline
	}
	if p.Down > 0 && len(to) > packet {
		to = to[:packet]
	}
	n, err := b.ReadCloser.Read(to)
	if n > 0 {
		var slow error
		if b.bytes, slow = p.wait(b.ctx, b.bytes+int64(n), time.Time{}, false, false); slow != nil {
			return 0, slow
		}
	}
	return n, err
}

type slowUpload struct {
	io.ReadCloser
	ctx   context.Context
	t     *watched
	u     *url.URL
	bytes int64
}

func (b *slowUpload) Read(to []byte) (int, error) {
	n, err := b.ReadCloser.Read(to)
	if p := b.t.w.paceFor(b.u); p != nil && n > 0 {
		var slow error
		if b.bytes, slow = p.wait(b.ctx, b.bytes+int64(n), time.Time{}, false, true); slow != nil {
			return 0, slow
		}
		b.t.times.stillSends()
	}
	return n, err
}

// packet is how much of one request goes at a time.
const packet = 1500

// pace shares out what goes through the connection that Conditions say, a packet of
// each request in turn (network::ThrottlingNetworkInterceptor).
type pace struct {
	by any // who asked for it
	Conditions
	begun    time.Time
	down, up lane

	mu    sync.Mutex
	late  []*slowed // whose latency isn't over
	timer *time.Timer
	over  bool
}

type lane struct {
	tick time.Duration // for a packet
	last int64         // the ticks up to now
	in   []*slowed
}

// slowed is a request that waits until its bytes are through.
type slowed struct {
	bytes int64
	sent  time.Time
	up    bool
	done  chan error
}

func newPace(c Conditions) *pace {
	tick := func(speed float64) time.Duration {
		if speed <= 0 {
			return time.Microsecond
		}
		return max(time.Duration(packet/speed*float64(time.Second)), time.Microsecond)
	}
	c.Latency = max(c.Latency, 0)
	return &pace{Conditions: c, begun: clock.Now(), down: lane{tick: tick(c.Down)}, up: lane{tick: tick(c.Up)}}
}

// wait returns when bytes are through, and how many less than none are left then, which
// go to the credit of the next ones.
func (p *pace) wait(ctx context.Context, bytes int64, sent time.Time, head, up bool) (int64, error) {
	if p.Offline {
		if up {
			return bytes, nil
		}
		return bytes, ErrOffline
	}
	if p.Latency == 0 && (up && p.Up <= 0 || !up && p.Down <= 0) {
		return bytes, nil
	}
	s := &slowed{bytes: bytes, sent: sent, up: up, done: make(chan error, 1)}
	p.mu.Lock()
	if p.over { // the conditions have just changed
		p.mu.Unlock()
		return bytes, nil
	}
	now := time.Now()
	p.passes(now)
	if head && p.Latency > 0 {
		p.late = append(p.late, s)
		p.wakes(now)
	} else {
		p.lane(s).in = append(p.lane(s).in, s)
	}
	p.arm(now)
	p.mu.Unlock()
	select {
	case err := <-s.done:
		return s.bytes, err
	case <-ctx.Done():
		p.mu.Lock()
		defer p.mu.Unlock()
		is := func(o *slowed) bool { return o == s }
		p.down.in, p.up.in, p.late = slices.DeleteFunc(p.down.in, is), slices.DeleteFunc(p.up.in, is), slices.DeleteFunc(p.late, is)
		return s.bytes, ctx.Err()
	}
}

func (p *pace) lane(s *slowed) *lane {
	if s.up {
		return &p.up
	}
	return &p.down
}

// passes takes off what has gone through up to now.
func (p *pace) passes(now time.Time) {
	for _, l := range []*lane{&p.down, &p.up} {
		tick := int64(now.Sub(p.begun) / l.tick)
		ticks := tick - l.last
		l.last = tick
		n := int64(len(l.in))
		if n == 0 {
			continue
		}
		first := ticks % n
		for i, s := range l.in {
			s.bytes -= ticks / n * packet
			if int64(i) < first {
				s.bytes -= packet
			}
		}
		l.in = append(slices.Clone(l.in[first:]), l.in[:first]...)
	}
	p.wakes(now)
}

// wakes has those begin whose latency is over.
func (p *pace) wakes(now time.Time) {
	p.late = slices.DeleteFunc(p.late, func(s *slowed) bool {
		if s.sent.Add(p.Latency).After(now) {
			return false
		}
		p.lane(s).in = append(p.lane(s).in, s)
		return true
	})
}

// arm sets the timer to when the next one is through.
func (p *pace) arm(now time.Time) {
	if len(p.down.in)+len(p.up.in)+len(p.late) == 0 {
		return
	}
	var at time.Time
	sooner := func(t time.Time) {
		if at.IsZero() || t.Before(at) {
			at = t
		}
	}
	for _, l := range []*lane{&p.down, &p.up} {
		n := int64(len(l.in))
		for i, s := range l.in {
			left := int64(i) + 1 + n*((s.bytes+packet-1)/packet-1)
			sooner(p.begun.Add(l.tick * time.Duration(l.last+left)))
		}
	}
	for _, s := range p.late {
		sooner(s.sent.Add(p.Latency))
	}
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(max(at.Sub(now), 0), p.rings)
}

func (p *pace) rings() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.over {
		return
	}
	now := time.Now()
	p.passes(now)
	for _, l := range []*lane{&p.down, &p.up} {
		l.in = slices.DeleteFunc(l.in, func(s *slowed) bool {
			if s.bytes >= 0 {
				return false
			}
			s.done <- nil
			return true
		})
	}
	p.arm(now)
}

// stop lets all go that wait, or fail if it is offline now.
func (p *pace) stop(w *Watch) {
	offline := w.paceFor(nil)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.over = true
	if p.timer != nil {
		p.timer.Stop()
	}
	for _, s := range slices.Concat(p.down.in, p.up.in, p.late) {
		var err error
		if offline != nil && offline.Offline && !s.up {
			err = ErrOffline
		}
		s.done <- err
	}
	p.down.in, p.up.in, p.late = nil, nil, nil
}

// Network is what the pages of a tab are told of the network instead of how it is.
type Network struct {
	Offline bool
	RTT     time.Duration
	Down    float64 // bytes a second; below 0: not known
}

// ShowNetwork has the pages of the tab told n from now on; nil is how it is.
func (w *Watch) ShowNetwork(n *Network) { w.network.Store(n) }

// ShowsNetwork reports whether they are told anything.
func (w *Watch) ShowsNetwork() bool { return w.network.Load() != nil }

// NetworkOf is what the pages that ctx is of are told, or nil.
func NetworkOf(ctx context.Context) *Network {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	for ; w != nil; w = w.around.Load() {
		if n := w.network.Load(); n != nil {
			return n
		}
	}
	return nil
}

var networkSalt = rand.Uint32N(20)

// Shown is the effective type, round trip in ms and Mbit/s for a page of host. Both are
// blurred by up to a tenth, otherwise for each host (NetworkStateNotifier).
func (n *Network) Shown(host string) (kind string, rtt int, down float64) {
	switch {
	case n.RTT >= 2010*time.Millisecond:
		kind = "slow-2g"
	case n.RTT >= 1420*time.Millisecond:
		kind = "2g"
	case n.RTT >= 272*time.Millisecond:
		kind = "3g"
	default:
		kind = "4g"
	}
	by := 1.0
	if host != "" {
		h := fnv.New32a()
		_, _ = io.WriteString(h, host)
		by = 0.9 + float64((h.Sum32()+networkSalt)%21)*0.01
	}
	rtt = int(math.Round(min(float64(n.RTT.Milliseconds())*by, 3000)/50)) * 50
	kbit := 10000.0
	if n.Down >= 0 {
		kbit = n.Down / (1 << 17) * 1000
	}
	return kind, rtt, math.Round(min(kbit*by, 10000)/50) * 50 / 1000
}

// ErrSocketOver is why a web socket that waits gives up.
var ErrSocketOver = errors.New("the web socket is closed")

// SlowSocket is the pace of a web socket to u that is made with ctx, or nil if nobody
// can slow it.
func SlowSocket(ctx context.Context, u *url.URL) *SocketPace {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	if w == nil {
		return nil
	}
	return &SocketPace{w, u}
}

// SocketPace has a web socket wait (network::WebSocketInterceptor).
type SocketPace struct {
	w *Watch
	u *url.URL
}

// Asks reports whether there is a network to connect through.
func (s *SocketPace) Asks() error {
	if s != nil {
		if p := s.w.paceFor(s.u); p != nil && p.Offline {
			return ErrOffline
		}
	}
	return nil
}

// Opens waits until the answer may be there of what was asked at that time.
func (s *SocketPace) Opens(ctx context.Context, asked time.Time) error {
	if s == nil {
		return nil
	}
	p := s.w.paceFor(s.u)
	if p == nil {
		return nil
	}
	_, err := p.wait(ctx, 0, asked, true, false)
	return err
}

// Passes waits until a message of so many bytes is through; offline, until that is over.
func (s *SocketPace) Passes(ctx context.Context, bytes int, up bool) error {
	for s != nil {
		p, changed := s.w.paceAndChange(s.u)
		if p == nil {
			return nil
		}
		if !p.Offline {
			_, err := p.wait(ctx, int64(bytes), time.Time{}, false, up)
			if !errors.Is(err, ErrOffline) {
				return err
			}
			continue // it went offline meanwhile
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ErrSocketOver
		}
	}
	return nil
}

func (w *Watch) paceAndChange(u *url.URL) (*pace, <-chan struct{}) {
	w.mu.Lock()
	if w.changed == nil {
		w.changed = make(chan struct{})
	}
	changed := w.changed
	w.mu.Unlock()
	return w.paceFor(u), changed
}

// AddHeaders has all requests of the tab carry these too, instead of what they have
// under the same names, but not those that workers make. They are those of by, in the
// place of what they had.
func (w *Watch) AddHeaders(by any, h http.Header) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.extras = slices.DeleteFunc(slices.Clone(w.extras), func(e extraHeaders) bool { return e.by == by })
	if len(h) > 0 {
		w.extras = append(w.extras, extraHeaders{by, h})
	}
	if len(w.extras) == 0 {
		w.extra.Store(nil)
		return
	}
	all := http.Header{}
	for _, e := range w.extras {
		maps.Copy(all, e.h)
	}
	w.extra.Store(&all)
}

type extraHeaders struct {
	by any
	h  http.Header
}

// addedReferer is what goes to the server if a request says the Referer has and that is
// what AddHeaders gave: an address without a name, a password and a fragment, and "" for
// what is none (URLRequestHttpJob::Start). ok is false if it isn't from there.
func addedReferer(ctx context.Context, has string) (goes string, ok bool) {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	if w == nil {
		return "", false
	}
	h := w.extra.Load()
	if h == nil {
		return "", false
	}
	extra := h.Get("Referer")
	u := refererURL(extra)
	if extra == "" || has != extra && (u == nil || has != u.String()) {
		return "", false
	}
	if u == nil {
		return "", true
	}
	u.User, u.Fragment, u.RawFragment = nil, "", ""
	return u.String(), true
}

// refererURL is s as a URL writes it, nil if it is no whole address.
func refererURL(s string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme == "" {
		return nil
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		if u.Hostname() == "" {
			return nil
		}
		if u.Host = strings.ToLower(u.Host); u.Port() == map[string]string{"http": "80", "https": "443"}[u.Scheme] {
			u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
		}
		if u.Path == "" {
			u.Path = "/"
		}
	}
	return u
}

// addedHeaders is what AddHeaders has for a request with ctx for dest.
func addedHeaders(ctx context.Context, dest string) http.Header {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	if w == nil {
		return nil
	}
	if a := askerOf(ctx); a != nil && a.worker && dest != "worker" && dest != "sharedworker" {
		return nil
	}
	if extra := w.extra.Load(); extra != nil {
		return *extra
	}
	return nil
}

func navigates(dest string) bool { return dest == "document" || dest == "iframe" }

// WithAddedHeaders is h with those of AddHeaders for a request with ctx for dest: h
// itself if there are none.
func WithAddedHeaders(ctx context.Context, dest string, h http.Header) http.Header {
	extra := addedHeaders(ctx, dest)
	if extra == nil {
		return h
	}
	if h = h.Clone(); h == nil {
		h = http.Header{}
	}
	for k, v := range extra {
		if k == "Referer" && navigates(dest) { // NavigationRequest::OnStartChecksComplete
			if u := refererURL(strings.Join(v, "")); u != nil {
				h[k] = []string{u.String()}
			}
			continue
		}
		h[k] = v
	}
	return h
}

// LimitCookies has the documents that come from now on get no cookies of other sites, if on.
// by is one who can ask for it, for as long as LimitCookies(by, nil) has not come: then
// scripts of those documents read and set such cookies again.
func (w *Watch) LimitCookies(by any, on *bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	all := maps.Clone(w.limits)
	if all == nil {
		all = map[any]bool{}
	}
	if delete(all, by); on != nil {
		all[by] = *on
	}
	w.limits = all
	w.controls.Store(len(all) > 0)
	w.limited.Store(slices.Contains(slices.Collect(maps.Values(all)), true))
}

// LimitsCookies reports whether a document that comes with ctx is to get no cookies of
// other sites, and ControlsCookies whether that holds for its scripts.
func LimitsCookies(ctx context.Context) bool {
	return anyAround(ctx, func(w *Watch) bool { return w.limited.Load() })
}

func ControlsCookies(ctx context.Context) bool {
	return anyAround(ctx, func(w *Watch) bool { return w.controls.Load() })
}

// anyAround reports whether is holds for the Watch of ctx, or for one around it: what a
// client asks of a page holds for its frames that are targets of their own too.
func anyAround(ctx context.Context, is func(w *Watch) bool) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	for ; w != nil; w = w.around.Load() {
		if is(w) {
			return true
		}
	}
	return false
}

type limitsKey struct{}

// WithLimits is ctx for what a document asks for that LimitsCookies was, or was not, true for.
func WithLimits(ctx context.Context, limited bool) context.Context {
	if had, ok := ctx.Value(limitsKey{}).(bool); had == limited && (ok || !Watching(ctx)) {
		return ctx
	}
	return context.WithValue(ctx, limitsKey{}, limited)
}

// limitedIn is partition as a request for dest has it: a document as it is wanted now, the
// rest as its document had it.
func limitedIn(ctx context.Context, dest, partition string) string {
	is, ok := ctx.Value(limitsKey{}).(bool)
	if !ok || navigates(dest) {
		is = LimitsCookies(ctx)
	}
	if is {
		return cookies.Limited(partition)
	}
	return partition
}

// BypassWorkers has no service worker answer the requests of the tab.
func (w *Watch) BypassWorkers(on bool) { w.direct.Store(on) }

// BypassesWorkers reports whether no service worker is to answer a request with ctx.
func BypassesWorkers(ctx context.Context) bool {
	w, _ := ctx.Value(watchKey{}).(*Watch)
	return w != nil && w.direct.Load()
}
