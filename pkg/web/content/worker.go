package content

import (
	"context"
	"errors"
	"fmt"
	"github.com/darianmavgo/gomium/web/share"
	"github.com/darianmavgo/gomium/web/v8"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/raster"
	"github.com/darianmavgo/gomium/web/trace"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// worker is a Worker or a SharedWorker: a runtime of its own on a goroutine of
// its own, which has what scripts of a page have without the document. That
// runtime belongs to a Page that is never shown. prelude/42_worker.js has the
// two script sides.
type worker struct {
	shared    bool
	name      string
	module    bool
	led       *v8.Sent    // to it, until its script has run
	url       string      // after redirects
	header    http.Header // its script came with
	isolation isolation
	hub       *portHub
	key       string // in hub.shared
	ctx       context.Context
	cancel    context.CancelFunc

	mu     sync.Mutex
	rt     *js.Runtime
	sub    *Page         // set once it runs
	early  []func(*Page) // for it, until then
	users  map[*Page]int // the pages that have it, and its id there
	ended  bool
	closed bool // by its own script; of its goroutine only

	audio *audioWorklet // of an AudioWorklet only

	target *Inspected          // for developer tools, while it runs
	script *fetch.WorkerScript // for them too: how it was loaded
	failed bool                // its script came, and can't be run
	frame  string              // of a shared worker: the frame that asked for it first

	// Of a service worker only.
	sw        *swVersion
	swHub     *swHub
	boss      *Page         // it runs as long as this one
	ran       chan struct{} // closed once its script has run
	evalErr   error         // of that; set before
	retired   bool
	lastEvent int
	events    map[int]func(swAnswer) // that it has not answered
	busy      map[int]time.Time      // the events that go on, and since when
	pre       map[int]*preload       // what they have been given with them
	rested    time.Time              // when the last one was over
	resting   bool                   // it is about to end, for want of any
}

// workerSource is what a page asks for.
type workerSource struct {
	kind, url, source string
	have              bool   // source is the script, else it is to be fetched
	mime              string // the type of source
	module            bool
	name, credentials string
}

const maxWorkers = 64 // of a page

// startWorker begins a worker of p, or joins a shared one, and gives its id.
func (p *Page) startWorker(s workerSource) int {
	p.lastWorker++
	id := p.lastWorker
	hub := p.hub()
	if p.workers == nil {
		p.workers = map[int]*worker{}
	}
	if len(p.workers) >= maxWorkers {
		p.post(func() { p.workerFailed(id) })
		return id
	}
	inherits := s.have || strings.HasPrefix(s.url, "blob:") || strings.HasPrefix(s.url, "data:")
	if u, err := url.Parse(s.url); err == nil && p.allowed(p.csp, fetch.CSPUse{Directive: "worker-src", URL: u, Dynamic: true}, p.askedAt(nil)) != nil {
		p.post(func() { p.workerFailed(id) })
		return id
	}
	p.logWorker("asked for", s.url, "")
	w := &worker{shared: s.kind == "shared", name: s.name, module: s.module, url: s.url, hub: hub, users: map[*Page]int{p: id}, isolation: p.isolation}
	if w.shared {
		w.key, w.frame = p.storageKey()+"\n"+s.url+"\n"+s.name, p.FrameID()
		hub.mu.Lock()
		if old := hub.shared[w.key]; old != nil {
			old.mu.Lock()
			if !old.ended {
				old.users[p] = id
				old.mu.Unlock()
				hub.mu.Unlock()
				p.workers[id] = old
				return id
			}
			old.mu.Unlock()
		}
		hub.shared[w.key] = w
		hub.mu.Unlock()
	}
	if p.broadcast == nil {
		p.broadcast = NewBroadcastBus()
		p.broadcast.Register(p)
	}
	host := p
	if w.shared && p.broadcast.outlives() { // it goes on for the others when p is gone
		host = p.swHub().host(p)
	}
	w.ctx, w.cancel = context.WithCancel(fetch.WithWorker(host.ctxOrBG()))
	p.workers[id] = w
	sub := host.workerPage(w)
	if inherits {
		sub.csp = p.csp
	}
	req := fetch.Request{Method: http.MethodGet, URL: s.url, Mode: "same-origin", Dest: "worker", InitiatorOrigin: p.initiator(), Header: http.Header{}, Begun: time.Now()}
	if strings.HasPrefix(s.url, "blob:") && !p.fetcher.HasBlob(s.url) {
		req.Begun = time.Time{} // revoked before this, be it in the same tick of the clock
	}
	if w.shared {
		req.Dest = "sharedworker"
	}
	if s.module {
		req.Credentials = s.credentials
		if p.origin != "" {
			req.Header.Set("Origin", p.origin) // as every module
		}
	}
	if u, err := url.Parse(s.url); err == nil {
		if ref := p.referrerFor(u); ref != "" {
			req.Header.Set("Referer", ref)
		}
	}
	target := w.comes(sub)
	w.target = target
	rt := p.Runtime
	if !w.shared {
		w.led = rt.V8().LeadAway("Worker Created")
	}
	rt.Begin()
	// A shared worker outlives p, so its goroutine lets go of p as soon as it is
	// loaded: p would stay in memory with its window.
	begun := func() { p.post(rt.Done) }
	host.spawn(func(context.Context) {
		loaded := func() {
			if begun != nil {
				begun()
				begun = nil
			}
		}
		defer loaded()
		defer w.end()
		if target != nil {
			defer target.leaves(true)
		}
		src := s.source
		var err error
		if !s.have {
			src, err = w.fetch(host, req)
		} else {
			if strings.HasPrefix(req.URL, "blob:") && host.fetcher != nil {
				w.tellBlob(host, w.followed(host), req, s.mime, []byte(src))
			}
			if s.module {
				err = refuses(moduleType("", s.mime))
			}
		}
		var refused refusedWorker
		if came := errors.As(err, &refused); err == nil || came {
			if apart := w.isolate(sub.secure); apart != nil {
				err = apart
			} else {
				w.failed = came
			}
		}
		if err != nil {
			w.script.Back()
			if w.ctx.Err() == nil {
				host.logWorker("not loaded", s.url, err.Error())
			}
			if w.failed && target != nil && target.in.watched() { // Chromium begins the worker, which finds out
				_ = w.run(sub, "", loaded)
				return
			}
			w.each(func(p *Page, id int) { p.post(func() { p.workerFailed(id) }) })
			return
		}
		if err := w.run(sub, src, loaded); err != nil && w.ctx.Err() == nil {
			host.AddConsole("error", "worker: "+err.Error())
			host.logWorker("failed", s.url, err.Error())
		}
	})
	return id
}

// workerPage is the page that w runs in.
func (p *Page) workerPage(w *worker) *Page {
	sub := &Page{
		opened: time.Now(), URL: w.url, fonts: skia.NewFonts(), fetcher: p.fetcher, store: p.store,
		broadcast: p.broadcast, origin: p.origin, files: p.files, opaque: p.opaque, secure: p.secure, space: p.space, viewportW: p.viewportW, viewportH: p.viewportH, ratio: p.ratio,
		wallClock: true, darkMode: p.darkMode, darkModeSet: p.darkModeSet, spawn: p.spawn, ctx: w.ctx,
		targets: new(targets), top: p.top, crossSiteFrame: p.crossSiteFrame, limited: p.limited, respRefPolicy: p.respRefPolicy, ports: w.hub, boss: p, self: w,
		videoDecoder: p.videoDecoder, noVP9: p.noVP9, mediaLog: p.mediaLog,
	}
	if p.broadcast != nil {
		sub.targets.all = &p.broadcast.parts
	}
	if p.targets != nil && !w.shared && w.sw == nil {
		sub.targets.tab = p.targets.tab
	}
	sub.emu = emulated{Emulation: p.emu.Emulation, media: p.emu.media, away: true}
	if strings.HasPrefix(w.url, "data:") {
		sub.origin, sub.opaque = "", true
	}
	if !w.shared && w.sw == nil && w.audio == nil { // the others aren't of the page alone
		sub.trace = p.trace.Worker()
	}
	return sub
}

// followed is the context to get the script of w with, for the developer tools.
func (w *worker) followed(p *Page) context.Context {
	if !w.shared && p.targets.watched() {
		w.script = new(fetch.WorkerScript)
	}
	ctx := fetch.WithWorkerScript(p.withTop(w.ctx), w.script)
	if w.shared {
		return fetch.WithHeldAs(ctx, w.frame)
	}
	if t := w.target; t != nil && (p.self != nil || p.frameName != nil && p.frameName.target == nil) {
		return fetch.WithHeldAs(ctx, t.id) // as Chromium has it, but for the main frame of a target
	}
	return ctx
}

// tellBlob tells the developer tools of a script from a blob: address.
func (w *worker) tellBlob(p *Page, ctx context.Context, req fetch.Request, kind string, body []byte) {
	h := http.Header{"Content-Length": {strconv.Itoa(len(body))}}
	if kind != "" {
		h.Set("Content-Type", kind)
	}
	p.fetcher.TellOwn(ctx, req, &fetch.Own{Status: http.StatusOK, StatusText: "OK", Header: h, Body: body})
}

// refusedWorker is why a script that came can't be run.
type refusedWorker struct{ error }

func refuses(err error) error {
	if err == nil {
		return nil
	}
	return refusedWorker{err}
}

// fetch gets the script of w.
func (w *worker) fetch(p *Page, req fetch.Request) (string, error) {
	if strings.HasPrefix(req.URL, "data:") {
		if w.module {
			if err := moduleType("", dataType(req.URL)); err != nil {
				return "", refusedWorker{err}
			}
		}
		b, err := decodeData(req.URL)
		return string(b), err
	}
	if p.fetcher == nil {
		return "", errors.New("there is nothing at this address")
	}
	ctx := w.followed(p)
	res, err := p.fetcher.Do(ctx, req)
	if strings.HasPrefix(req.URL, "blob:") {
		if err != nil {
			p.fetcher.TellOwn(ctx, req, &fetch.Own{Err: err})
		} else {
			w.tellBlob(p, ctx, req, res.Header.Get("Content-Type"), res.Body)
		}
	}
	var status *fetch.StatusError
	if err != nil && (res == nil || !errors.As(err, &status)) {
		return "", err
	}
	if res.URL != "" {
		if a, err := url.Parse(res.URL); err == nil && p.origin != "" && fetch.Origin(a) != p.origin {
			return "", errors.New("it leads to another origin")
		}
		w.url = withFragmentOf(res.URL, req.URL)
	}
	w.header = res.Header
	if err != nil {
		return "", refusedWorker{err}
	}
	if (w.module || !strings.HasPrefix(req.URL, "blob:")) && !isScriptType(res.Header) {
		return "", refusedWorker{fmt.Errorf("its type is %q", fetch.ContentType(res.Header))}
	}
	return string(res.Body), nil
}

// withFragmentOf gives to the fragment that from has.
func withFragmentOf(to, from string) string {
	if _, f, ok := strings.Cut(from, "#"); ok && !strings.Contains(to, "#") {
		return to + "#" + f
	}
	return to
}

// run runs w until it ends. loaded is called once its script has run.
func (w *worker) run(sub *Page, src string, loaded func()) error {
	defer func() {
		w.end()
		_ = sub.Close()
	}()
	sub.URL = w.url
	sub.Base, _ = url.Parse(w.url)
	if sub.csp == nil {
		sub.csp = fetch.HeaderCSP(w.header, sub.Base)
	}
	sub.isolation = w.isolation
	target := w.inspected(sub)
	target.stopsBy(w.end)
	if target != nil && w.shared {
		sub.ctx = fetch.WithWatch(sub.ctx, &target.watch)
	} else if target != nil && w.sw == nil {
		target.watch.HeldBy(sub.ctx)
		sub.ctx = fetch.WithWorkerWatch(sub.ctx, &target.watch)
	} else if target != nil {
		sub.ctx = fetch.WithInnerWatch(sub.ctx, &target.watch)
	} else if w.shared || w.sw != nil {
		sub.ctx = fetch.WithWatch(sub.ctx, nil) // not that of the page that began it
	}
	refused, _ := sub.csp.AllowEval()
	sub.evalAllowed = refused == nil
	var err error
	if sub.Doc, err = dom.ParseString(""); err != nil {
		return err
	}
	sub.docNow()
	var from *swVersion
	if h := sub.boss.sw.Load(); h != nil && w.sw == nil && !strings.HasPrefix(w.url, "http") {
		from = h.controlOf(sub.boss)
	}
	sub.enterSW(w.kind(), from)
	started := share.Begin(sub.ctxOrBG())
	err = sub.EnsureJS()
	started()
	if err != nil {
		return err
	}
	rt := sub.Runtime
	rt.TaskTimeout = 0 // terminate ends it
	rt.DocumentURL = w.url
	w.mu.Lock()
	w.rt = rt
	gone := w.ended
	w.mu.Unlock()
	if gone {
		return nil
	}
	if sub.trace != nil {
		id := newTargetID()
		if target != nil {
			id = target.id
		}
		defer sub.trace.Enter(&trace.Thread{Page: sub.trace, Runtime: rt, URL: w.url, ID: id, Post: sub.post})()
	}
	if w.audio != nil {
		rt.Unlock()
		tools := value.FromObject(value.NewObject(rt.V8().Shapes(), nil))
		if _, err := rt.Call("__becomeWorker", "worklet", tools); err != nil {
			return err
		}
		if err := w.audio.begin(sub, tools); err != nil {
			return err
		}
		if t := target; t != nil {
			defer w.leaves(t)
			if !w.watched(t, sub) {
				return nil
			}
		}
		sub.ensureModuleLoader()
		return w.loop(sub, loaded)
	}
	kind, typ := "dedicated", "classic"
	if w.shared {
		kind = "shared"
	}
	if w.sw != nil {
		kind = "service"
	}
	if w.module {
		typ = "module"
	}
	rt.Unlock()
	if _, err := rt.Call("__becomeWorker", kind, w.name, w.url, typ); err != nil {
		return err
	}
	rt.HideSecure()
	if t := target; t != nil {
		defer w.leaves(t)
		if !w.watched(t, sub) {
			return nil
		}
	}
	if w.failed {
		w.each(func(p *Page, id int) { p.post(func() { p.workerFailed(id) }) })
		return nil
	}
	sub.logWorker("runs", w.url, "")
	sub.ensureModuleLoader()
	src = strings.TrimPrefix(src, "\uFEFF")
	if w.module {
		<-sub.fetchImports(src, w.url, "", nil).done
	}
	rt.V8().LedBy(w.led, func() {
		if w.module {
			w.evalErr = rt.EvalModule(src, w.url) // the runtime reports what goes wrong
		} else {
			w.evalErr = rt.Eval(src, w.url)
		}
	})
	w.led = nil
	target.hasRun()
	if w.sw != nil {
		on, _ := rt.Call("__swRan")
		kind := toIntAny(on)
		w.swHub.mu.Lock()
		w.sw.fetches = kind > 0
		w.swHub.mu.Unlock()
		if kind == 1 {
			sub.showNote(FromJavaScript, "warn", "Fetch event handler is recognized as no-op. No-op fetch handler may bring overhead during navigation. Consider removing the handler if possible.", "", 0)
		}
	}
	return w.loop(sub, loaded)
}

// loop runs the tasks of w once its script has run.
func (w *worker) loop(sub *Page, loaded func()) error {
	rt := sub.Runtime
	w.mu.Lock()
	early := w.early
	w.sub, w.early = sub, nil
	for _, fn := range early {
		sub.post(func() { fn(sub) })
	}
	w.mu.Unlock()
	loaded()
	w.mu.Lock()
	w.rested = time.Now()
	w.mu.Unlock()
	const frame = time.Second / 60
	drawn := time.Now()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for !w.closed && w.ctx.Err() == nil {
		wait, on := w.goesOn()
		if !on {
			return nil
		}
		if d, ok := rt.NextTimer(); ok {
			wait = min(wait, d)
		}
		if rt.WantsFrame() {
			wait = min(wait, max(0, frame-time.Since(drawn)))
		}
		timer.Reset(wait)
		select {
		case <-w.ctx.Done():
			return nil
		case fn := <-rt.Posted():
			rt.RunPosted(fn)
		case <-timer.C:
		}
		if w.closed {
			break
		}
		due := rt.WantsFrame() && time.Since(drawn) >= frame
		if due {
			drawn = time.Now()
		}
		rt.Tick(due)
	}
	return nil
}

// tell has fn run on w's goroutine once its script has run.
func (w *worker) tell(fn func(*Page)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case w.ended, w.resting:
	case w.sub == nil:
		w.early = append(w.early, fn)
	default:
		sub := w.sub
		sub.post(func() { fn(sub) })
	}
}

// end stops w, whatever its script is doing.
func (w *worker) end() {
	w.mu.Lock()
	was := w.ended
	w.ended, w.early = true, nil
	rt, events := w.rt, w.events
	w.events = nil
	for _, pre := range w.pre {
		pre.cancel()
	}
	w.pre = nil
	w.mu.Unlock()
	if was {
		return
	}
	w.cancel()
	if rt != nil {
		rt.Stop()
	}
	for _, fn := range events {
		fn(swAnswer{gone: true})
	}
	w.hub.mu.Lock()
	if w.shared && w.hub.shared[w.key] == w {
		delete(w.hub.shared, w.key)
	}
	maps.DeleteFunc(w.hub.media, func(_ int, of *worker) bool { return of == w })
	w.hub.mu.Unlock()
	if w.sw != nil {
		w.swHub.stops(w)
	}
	w.each(func(p *Page, id int) {
		p.post(func() {
			delete(p.workers, id)
			_, _ = p.Runtime.Call("__workerGone", id)
		})
	})
}

// each calls f for the pages that have w.
func (w *worker) each(f func(p *Page, id int)) {
	w.mu.Lock()
	users := make(map[*Page]int, len(w.users))
	for p, id := range w.users {
		users[p] = id
	}
	w.mu.Unlock()
	for p, id := range users {
		f(p, id)
	}
}

func (p *Page) workerFailed(id int) { _, _ = p.Runtime.Call("__workerErr", id, nil, "", 0, 0) }

// closeWorkers ends the workers that only p has.
func (p *Page) closeWorkers() {
	for _, w := range p.workers {
		w.mu.Lock()
		delete(w.users, p)
		last := len(w.users) == 0
		w.mu.Unlock()
		if last {
			w.end()
		}
	}
	p.workers = nil
}

// workerHost is what scripts ask about workers.
func (p *Page) workerHost(a []any) (any, error) {
	str := func(i int) string {
		if i < len(a) && a[i] != nil {
			return fmt.Sprint(a[i])
		}
		return ""
	}
	num := func(i int) int {
		if i < len(a) {
			return toIntAny(a[i])
		}
		return 0
	}
	switch str(0) {
	case "start":
		return p.startWorker(workerSource{kind: str(1), url: str(2), source: str(3), have: len(a) > 4 && a[4] == true, module: str(5) == "module", name: str(6), credentials: str(7), mime: str(8)}), nil
	case "post":
		if w := p.workers[num(1)]; w != nil {
			m, rt := str(2), p.Runtime
			led := rt.V8().LeadAway("Worker.postMessage")
			rt.Begin()
			w.tell(func(sub *Page) {
				sub.Runtime.V8().LedBy(led, func() { _, _ = sub.Runtime.Call("__toWorker", m) })
				p.post(rt.Done)
			})
		}
	case "connect":
		if w := p.workers[num(1)]; w != nil {
			port := num(2)
			w.tell(func(sub *Page) { _, _ = sub.Runtime.Call("__connect", port) })
		}
	case "end":
		if w := p.workers[num(1)]; w != nil {
			delete(p.workers, num(1))
			w.end()
		}
	case "complain":
		p.addConsole("error", fmt.Sprintf("%s (%s:%d)", str(1), str(2), num(3)), str(1))

	// The rest is asked inside a worker.
	case "gripe": // a worklet's
		if w := p.self; w != nil {
			w.each(func(p *Page, _ int) { p.addConsole("error", fmt.Sprintf("%s (%s:%d)", str(1), str(2), num(3)), str(1)) })
		}
	case "tell":
		if w := p.self; w != nil {
			m, led := str(1), p.Runtime.V8().LeadAway("postMessage")
			w.each(func(p *Page, id int) {
				p.post(func() { p.inTime(func() { p.Runtime.V8().LedBy(led, func() { _, _ = p.Runtime.Call("__workerMsg", id, m) }) }) })
			})
		}
	case "error":
		if w := p.self; w != nil {
			msg, file, line, col := str(1), str(2), num(3), num(4)
			if w.sw != nil {
				w.swHub.informOfError(w.sw, msg, file, line, col)
				w.swHub.informOfError(w.sw, msg, file, line, -1) // that of its console
				w.boss.addConsole("error", fmt.Sprintf("%s (%s:%d)", msg, file, line), msg)
			}
			w.each(func(p *Page, id int) {
				p.post(func() { _, _ = p.Runtime.Call("__workerErr", id, msg, file, line, col) })
			})
			return true, nil
		}
	case "inside":
		return p.self != nil, nil
	case "close":
		if p.self != nil {
			p.self.closed = true
		}
	case "import":
		if p.self != nil && p.self.sw != nil {
			return p.swImport(str(1))
		}
		return p.importScript(str(1))
	}
	return nil, nil
}

// importScript gets a script for importScripts, or nil.
func (p *Page) importScript(ref string) (any, error) {
	if strings.HasPrefix(ref, "data:") {
		b, err := decodeData(ref)
		if err != nil {
			return nil, nil
		}
		return string(b), nil
	}
	u, err := url.Parse(ref)
	if err != nil || p.fetcher == nil {
		return nil, nil
	}
	first := u
	may := func(to *url.URL, redirected bool) error {
		return p.allowed(p.csp, fetch.CSPUse{Directive: "script-src-elem", URL: to, Redirected: redirected, First: first, Dynamic: true}, place{})
	}
	if may(u, false) != nil {
		return nil, nil
	}
	h := http.Header{}
	if r := p.referrerFor(u); r != "" {
		h.Set("Referer", r)
	}
	begun := time.Now()
	res, err := p.send(p.withTop(p.ctxOrBG()), fetch.Request{Method: http.MethodGet, URL: ref, Mode: "no-cors", Dest: "script", Credentials: "include", InitiatorOrigin: p.initiator(), Header: h,
		Allow: func(to *url.URL) error { return may(to, true) }})
	e := NetworkEntry{Kind: "script", Method: http.MethodGet, URL: ref, DurationMS: time.Since(begun).Milliseconds()}
	if res != nil {
		e.Status, e.Request, e.Bytes = res.StatusCode, res.Request, len(res.Body)
	}
	if err != nil {
		e.Error = err.Error()
	}
	p.AddNetwork(e)
	if err != nil || u.Scheme != "blob" && !isScriptType(res.Header) {
		return nil, nil
	}
	if fetch.Origin(u) != p.origin {
		if p.Runtime.Muted == nil {
			p.Runtime.Muted = map[string]bool{}
		}
		p.Runtime.Muted[ref] = true
	}
	return strings.TrimPrefix(string(res.Body), "\uFEFF"), nil
}

// watched has the developer tools know of w as t, and waits for those that hold it. It
// reports whether w goes on.
func (w *worker) watched(t *Inspected, sub *Page) bool {
	w.mu.Lock()
	w.target = t
	w.mu.Unlock()
	t.begins(w.ctx, sub)
	w.script.To(&t.watch, t.id)
	t.runs(func() { sub.post(t.drain) })
	return w.ctx.Err() == nil
}
