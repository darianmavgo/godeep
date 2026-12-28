package content

import (
	"cmp"
	"context"
	"image"
	"image/color"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// frame is the document in an <iframe>: a page of its own, which its element
// shows like a picture. It belongs to whoever has the page around it.
type frame struct {
	load     func() // tells of its load event, until it has
	heard    bool   // its page has had that
	anchored *Page  // the page that has been scrolled to its fragment
	src      frameSource
	page     *Page   // nil until it can be shown, and if nothing of it can be seen
	zoom     float64 // of the element it is in, 0 if that is not known yet
	live     *Page   // what page was set to
	cancel   context.CancelFunc
	asked    bool                 // it is loading
	loaded   atomic.Pointer[Page] // on its way to page
	gone     atomic.Bool
	counted  *atomic.Int32 // Page.frameCount, while it counts there
	ticked   time.Time
	focus    *dom.Node
	bridge   *js.Bridge     // to the scripts of the page around it, if they may
	used     bool           // those have asked for it
	spoke    bool           // it has sent a message
	early    []earlyMessage // the messages for it from then until it has a page
	before   use            // of the page that was there before
	name     *frameName
	first    bool        // it shows the empty page that it began with
	led      bool        // scripts have sent it elsewhere from there
	kept     value.Value // of the window of that one
	engine   *Page       // whose engine watchers were told of
	signed   *SignIn     // sent from its page: the next one shows whether it worked
}

// frameName is a frame's window.name. It outlives the pages in the frame.
type frameName struct {
	mu   sync.Mutex
	id   string // see Page.FrameID
	name string

	trail  frameTrail
	target *Inspected // while it shows a page of another site
}

func (n *frameName) get() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.name
}

func (n *frameName) set(s string) {
	n.mu.Lock()
	n.name = s
	n.mu.Unlock()
}

// nameOf is the name of the frame in n, which begins as the element's.
func (p *Page) nameOf(n *dom.Node) *frameName {
	if f := p.frames[n]; f != nil && f.name != nil {
		return f.name
	}
	name := &frameName{name: n.Get("name")}
	if p.inDocument(n) {
		name.id = p.framedIn(n).id
	}
	return name
}

// frameSource is what a frame shows.
type frameSource struct {
	url, markup, referrerPolicy string
	base                        *url.URL // nil: url
	header                      http.Header
	origin                      string
	noScripts                   bool
	charset                     string          // what markup was decoded from
	incoming                    *Incoming       // where the markup comes from, if it is still coming in
	came                        *arrived        // see Page.came
	answer                      *fetch.Response // that brought it
	referrer                    string          // what it was asked for with
	inherits                    bool            // it is markup of the page around it, and so of its origin
	view                        *ownView        // of a file that Gomium shows
	mime                        string          // of such a file
	loader                      string          // names the load; see frameRecord
	failed                      error           // why nothing came: what is shown is the browser's own page
	began                       time.Time       // when it was asked for; zero: it wasn't
}

// within is the origin that the page of src itself has. A local file has none that has a
// name, and no other page may see into it.
func (s frameSource) within() string {
	if !s.inherits && fetch.SchemeOf(s.url) == "file" {
		return ""
	}
	return s.origin
}

// What a page in a tab has of frames, those in frames too, is limits.frames of the
// browser's mode, and no more than fit in a quarter of the memory: each has a
// runtime of about 10 MB. leastFrames are always allowed.
const (
	leastFrames = 24
	frameBytes  = 10 << 20
)

// frameRoom is how many more frames the page may have.
func (p *Page) frameRoom() int {
	return p.fetcher.Mode().Most("limits.frames", frameBytes, 4, leastFrames) - int(p.frameCount.Load())
}

// count has f count until it is closed.
func (p *Page) count(f *frame) {
	if f.counted == nil {
		f.counted = p.frameCount
		f.counted.Add(1)
	}
}

// inItself reports whether a frame at address would be a page in itself in
// itself: two around it have the address already (Chromium's
// NavigationRequest::IsSelfReferentialURL).
func (p *Page) inItself(address string) bool {
	if fetch.SchemeOf(address) == "about" {
		return false
	}
	address, _, _ = strings.Cut(address, "#")
	same := 0
	for _, u := range p.addresses() {
		if u == address {
			same++
		}
	}
	return same > 1
}

// addresses are those of the page and of the pages around it.
func (p *Page) addresses() []string {
	u, _, _ := strings.Cut(p.URL, "#")
	return append(p.around[:len(p.around):len(p.around)], u)
}

// Bounds, ColorModel and At make a frame the picture of its element.
func (f *frame) Bounds() image.Rectangle { return image.Rect(0, 0, 300, 150) }
func (f *frame) ColorModel() color.Model { return color.NRGBAModel }
func (f *frame) At(x, y int) color.Color { return color.NRGBA{} }

// PaintFrame paints the document at r of dst.
func (f *frame) PaintFrame(dst *image.NRGBA, r image.Rectangle, scale float64) {
	if f.page == nil || f.page.lastBox == nil {
		return
	}
	if f.zoom > 0 {
		scale *= f.zoom
	}
	top := int(f.page.scrollY*scale + 0.5)
	in := *dst.SubImage(r).(*image.NRGBA)
	if in.Rect.Empty() {
		return
	}
	in.Rect = in.Rect.Sub(r.Min).Add(image.Pt(0, top))
	paint.PaintFrame(&in, f.page.lastBox, scale, image.Rect(0, top, r.Dx(), top+r.Dy()))
}

func (f *frame) close() {
	f.engineGone()
	if f.counted != nil {
		f.counted.Add(-1)
		f.counted = nil
	}
	f.unbridge()
	f.gone.Store(true)
	if sub := f.loaded.Swap(nil); sub != nil {
		_ = sub.Close()
	}
	if f.cancel != nil {
		f.cancel()
	}
	if f.src.incoming != nil {
		f.src.incoming.Stop()
	}
	if f.page != nil {
		_ = f.page.Close()
		f.page = nil
	}
}

// refusesFrame reports whether the answer h from u doesn't want to be shown in
// a page of origin parent, which may be in others of the origins above.
func refusesFrame(h http.Header, u, parent string, above ...string) bool {
	above = append([]string{parent}, above...)
	own := ""
	if v, err := url.Parse(u); err == nil {
		own = v.Scheme + "://" + v.Host
	}
	ruled := false
	for _, policy := range strings.Split(strings.Join(h.Values("Content-Security-Policy"), ","), ",") {
		for d := range strings.SplitSeq(policy, ";") {
			w := strings.Fields(strings.ToLower(d))
			if len(w) == 0 || w[0] != "frame-ancestors" {
				continue
			}
			if slices.ContainsFunc(above, func(page string) bool {
				return !slices.ContainsFunc(w[1:], func(s string) bool {
					return s == "*" || s == "'self'" && strings.EqualFold(own, page) || sourceAllows(s, page)
				})
			}) {
				return true
			}
			ruled = true
			break // the first of a policy counts
		}
	}
	if ruled { // they take the place of the older header
		return false
	}
	asked := map[string]bool{}
	quoted, value := false, strings.Join(h.Values("X-Frame-Options"), ",")
	for from, i := 0, 0; i <= len(value); i++ {
		if i == len(value) || value[i] == ',' && !quoted {
			asked[strings.ToLower(strings.Trim(value[from:i], " \t"))] = true
			from = i + 1
		} else if value[i] == '"' {
			quoted = !quoted
		}
	}
	if len(asked) > 1 { // which of them counts is not known
		return asked["deny"] || asked["sameorigin"] || asked["allowall"]
	}
	return asked["deny"] || asked["sameorigin"] && slices.ContainsFunc(above, func(page string) bool { return !strings.EqualFold(own, page) })
}

// sourceAllows reports whether the source expression s of a policy, a scheme or
// a host with or without one, takes in origin.
func sourceAllows(s, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || strings.HasPrefix(s, "'") {
		return false
	}
	if strings.HasSuffix(s, ":") {
		return s == u.Scheme+":"
	}
	if scheme, rest, ok := strings.Cut(s, "://"); ok {
		if scheme != u.Scheme && !(scheme == "http" && u.Scheme == "https") {
			return false
		}
		s = rest
	}
	s, _, _ = strings.Cut(s, "/")
	host, port, _ := strings.Cut(s, ":")
	if port != "" && port != "*" && port != u.Port() {
		return false
	}
	if tail, ok := strings.CutPrefix(host, "*"); ok {
		return strings.HasSuffix(u.Hostname(), tail)
	}
	return host == u.Hostname()
}

// openFrame shows src in the iframe n, in place of what it showed. done is
// called when that has loaded.
func (p *Page) openFrame(n *dom.Node, src frameSource, load, done func()) {
	var before use
	if f := p.frames[n]; f != nil {
		before = f.before
		if f.page != nil {
			before = f.page.use()
		}
	}
	name := p.nameOf(n)
	address := src.url
	if src.inherits {
		address = aboutSrcdoc
	}
	was := name.trail.at
	unfinished, stays := false, name.trail.next.how == "stay"
	if f := p.frames[n]; f != nil {
		unfinished = f.asked || f.page != nil && !f.page.loaded
	}
	var kept value.Value
	if f := p.frames[n]; f != nil && f.page != nil {
		if f.first && f.bridge != nil && p.ownFrame(n, src) {
			page := f.page
			page.Tick() // the messages and timers that wait
			if p.frames[n] == f && f.page == page {
				kept = f.bridge.Kept()
			}
		}
	}
	if f := p.frames[n]; f != nil && f.page != nil {
		f.page.Leave(false)
		name.trail.leaves(f.page)
	}
	if name.trail.lands(address, src.origin, unfinished) {
		p.joint.push(jointStep{p, n, was, was + 1})
	}
	shut := p.Runtime == nil || p.frameRoom() <= 0 || !src.inherits && p.inItself(src.url) || strings.TrimSpace(src.markup) == "" && src.incoming == nil && XMLType(src.header, nil) == ""
	if r := p.framed[n]; r != nil {
		p.frameHere(n)
		r.comes = !shut && !stays
	}
	if !stays {
		p.frameShows(n, src, shut && !p.ownFrame(n, src))
	}
	p.clearFrame(n)
	if !p.isApart(n, src) {
		name.unapart()
	} else if name.target == nil && p.targets != nil {
		name.target = newInspected(name.frameID(), "iframe", p.targets)
		name.target.since = src.began
	}
	if shut {
		if src.incoming != nil {
			src.incoming.Stop()
		}
		if !p.ownFrame(n, src) {
			p.shutFrame(n)
			p.tellLife(n, "DOMContentLoaded", "load")
		}
		load()
		done()
		return
	}
	p.noticeSandbox(n, src)
	at, _ := url.Parse(src.url)
	ctx, cancel := context.WithCancel(fetch.WithTopLevel(p.withTop(p.ctxOrBG()), p.top, p.crossSiteFrame || !fetch.SameSite(p.top, at)))
	if name.target != nil {
		ctx = fetch.WithFrame(fetch.WithInnerWatch(ctx, &name.target.watch), "", address)
	} else {
		ctx = p.asFrame(ctx, name.frameID(), address)
	}
	f := &frame{src: src, cancel: cancel, asked: true, before: before, name: name, load: load, kept: kept}
	if p.frames == nil {
		p.frames = map[*dom.Node]*frame{}
	}
	p.count(f)
	p.frames[n] = f
	w, h := 300.0, 150.0
	if !p.fitting {
		p.ensureBox()
	}
	if fw, fh := p.frameSize(n); fw > 2 || fh > 2 {
		w, h = fw, fh
	}
	rt := p.Runtime
	opt := p.frameOptions(n, f, w, h)
	heard := func() {
		if f.heard = true; f.page != nil {
			f.tellLoad()
		}
	}
	opt.onLoad = func() { rt.Post(heard) } // it may go on for long after that
	turn := func(sub *Page, do func()) bool { return p.turnOf(ctx, rt, n, f, sub, do) }
	if p.ownFrame(n, src) || name.target == nil && p.isWatched() { // the tools, too, are on this goroutine
		opt.turn = turn
		opt.onLoad = func() { rt.After(0, heard) } // this is the goroutine that empties Posted
	}
	opt.OnLive = func(sub *Page) func(func()) bool { // it shows and takes clicks from now on
		turn(sub, func() { p.showFrame(n, f, sub) })
		return func(do func()) bool { return turn(sub, do) }
	}
	p.spawn(func(context.Context) {
		sub, err := LoadHTMLWithOptions(ctx, src.url, src.markup, opt)
		if sub != nil && sub == f.live {
			sub = nil // p has it
		}
		if err != nil && sub != nil {
			_ = sub.Close()
			sub = nil
		}
		f.loaded.Store(sub)
		if f.gone.Load() { // nothing takes it any more
			if sub := f.loaded.Swap(nil); sub != nil {
				_ = sub.Close()
			}
		}
		rt.Post(func() {
			f.asked = false
			if sub := f.loaded.Swap(nil); sub != nil {
				p.showFrame(n, f, sub)
			} else if f.page == nil {
				p.tellWatchers() // it shows nothing
			}
			if p.frames[n] == f {
				p.frameHere(n)
			}
			f.early = nil
			if f.page == nil || f.page.Runtime == nil || f.page.loaded || f.page.halted {
				f.tellLoad()
			} // else it still waits for something, such as a frame in it: onLoad tells
			done()
		})
	})
}

// showFrame makes sub the page of f.
func (p *Page) showFrame(n *dom.Node, f *frame, sub *Page) {
	f.page, f.live = sub, sub
	sub.shownBy = shownBy{p, n}
	for _, s := range sub.Life() { // until now it was on its own
		p.tellLife(n, s.Name)
	}
	if sub.inspected != nil {
		sub.inspected.shows(p, sub)
	}
	sub.noJS = sub.noJS || f.src.noScripts
	if sub.Runtime != nil {
		if sub.place != nil {
			sub.place.holds(sub, true)
		}
		p.connectFrame(n, f)
		if f.bridge == nil {
			_, _ = p.Runtime.Call("__farFrame", p.JSDOM.ID(n))
		}
	} else if f.kept.IsObject() { // someone may listen for its load event, though it has no scripts
		if p.connectFrame(n, f); f.bridge != nil {
			defer func() { _, _ = sub.Runtime.Call("__documentLoad") }()
		}
	} else if top := p.outerWatched(); top != nil && p.Runtime != nil && p.JSDOM != nil { // the console wants to run some there
		_ = p.readyFrame(n)
	} else if p.Runtime != nil && p.JSDOM != nil {
		_, _ = p.Runtime.Call("__restFrame", p.JSDOM.ID(n)) // connected once a script wants more
	}
	sub.SetHidden(p.hidden) // which may have changed since it began to load
	sub.Emulate(p.emu.Emulation)
	sub.SetFocused(!p.unfocused)
	sub.setUnshown(p.isUnshown(n))
	sub.engineCame()
	sub.setAway(p.frameAway(n))
	p.boxDirty, p.frameDirty = true, true
	p.tellWatchers()
	for _, m := range f.early {
		if m.from == 0 {
			sub.deliverMessage(m.data, m.origin, m.led)
		} else if rt := sub.Runtime; rt != nil {
			rt.PostAll(func() {
				rt.V8().LedBy(m.led, func() { _, _ = rt.Call("__deliverFarMessage", m.data, m.origin, m.from) })
			})
		}
	}
	f.early = nil
	if f.heard {
		p.Runtime.After(0, f.tellLoad)
	}
}

// tellLoad fires the load event of the iframe, once.
func (f *frame) tellLoad() {
	if load := f.load; load != nil {
		f.load = nil
		load()
	}
}

// turnOf runs do for the page sub, which is loading in f, on the goroutine of p,
// where the scripts of the two can use each other. It waits for it, and reports
// false if f was taken away before. rt is p's engine: p may be closed by now.
func (p *Page) turnOf(ctx context.Context, rt *js.Runtime, n *dom.Node, f *frame, sub *Page, do func()) bool {
	var begun atomic.Bool // or given up
	ran, done := false, make(chan struct{})
	rt.Post(func() {
		defer close(done)
		if begun.Swap(true) || f.gone.Load() || ctx.Err() != nil {
			return
		}
		if sub.place != nil {
			sub.place.holds(sub, true)
		}
		if p.ownFrame(n, f.src) {
			p.bridgeTo(n, f, sub)
		}
		do()
		ran, p.turned = true, true
		p.frameHere(n)
	})
	select {
	case <-done:
	case <-ctx.Done():
		if !begun.Swap(true) {
			return false
		}
		<-done // do has the page yet
	}
	return ran
}

// frameOptions are those of the page of f in the iframe n.
func (p *Page) frameOptions(n *dom.Node, f *frame, w, h float64) Options {
	src := f.src
	rt, parentOrigin, dark := p.Runtime, p.origin, p.DarkMode()
	id, sealed, storage := p.JSDOM.ID(n), p.opaque, p.sessionStorage
	own := cmp.Or(p.origin, "null")
	if p.opaque {
		own = "null"
	}
	if sealed || sandboxed(n) {
		storage = nil
	}
	var win *Window
	if p.win != nil {
		win = p.win.frame()
	}
	var inherited fetch.CSPs
	if f.src.inherits || strings.HasPrefix(src.url, "data:") || strings.HasPrefix(src.url, "blob:") {
		inherited = p.csp
	}
	var control *swVersion
	if h := p.sw.Load(); h != nil && src.inherits && p.ownFrame(n, src) {
		control = h.controlOf(p)
	}
	opt := Options{
		came:           src.came,
		Answer:         src.answer,
		srcdoc:         n.Get("srcdoc") != "",
		view:           src.view,
		mime:           src.mime,
		control:        control,
		Load:           p.loading(),
		Charset:        src.charset,
		Incoming:       src.incoming,
		ViewportWidth:  w,
		ViewportHeight: h,
		PixelRatio:     p.PixelRatio(),
		Emulation:      p.emu.Emulation,
		Where:          p.whereFrame(),
		Fetcher:        p.fetcher,
		asks:           p.asks.of(p, n, f),
		Passwords:      p.passwords,
		passkeys:       p.passkeys,
		Store:          p.store,
		SessionStorage: storage,
		Broadcast:      p.broadcast,
		ScriptCache:    p.scriptCache,
		BindWebRTC:     p.bindWebRTC,
		Media:          p.media,
		Sound:          p.sound,
		SoundDelay:     p.soundDelay,
		SoundClock:     p.soundClock,
		VideoDecoder:   p.videoDecoder,
		ChooseFiles:    p.filePicker,
		NoVP9:          p.noVP9,
		MediaLog:       p.mediaLog,
		MediaKeys:      p.mediaKeys,
		ReferrerPolicy: src.referrerPolicy,
		Referrer:       src.referrer,
		Header:         src.header,
		NoJS:           src.noScripts || p.noJS,
		WallClock:      p.wallClock,
		DarkMode:       dark && p.darkModeSet,
		Settle:         150 * time.Millisecond,
		IframeDepth:    p.iframeDepth + 1,
		frameIn:        p,
		around:         p.addresses(),
		ancestors:      append([]string{own}, p.ancestors...),
		maker:          p.clientURL(),
		place:          p.windowIn(n),
		onConsole:      p.showConsole,
		onNote:         p.showEntry,
		onIssue:        p.addIssue,
		onSocket:       p.tellSocket,
		request:        cmp.Or(src.loader, p.request),
		frameCount:     p.frameCount,
		Opaque:         p.opaque || sandboxed(n) || src.failed != nil,
		Failure:        src.failed,
		files:          p.files && src.inherits,
		insecure:       !p.secure || !src.secure(),
		Window:         win,
		Hidden:         p.hidden,
		Unfocused:      p.unfocused,
		quiet:          p.quietAway(n, f),
		away:           p.frameAway(n),
		unshownFrame:   p.isUnshown(n),
		name:           f.name,
		History:        f.name.trail.history(),
		Visit:          f.name.trail.visit(),
		joint:          p.joint,
		onStep: func(sub *Page) {
			if p.ownFrame(n, src) {
				p.frameSteps(n, f, sub)
			} else {
				rt.Post(func() { p.frameSteps(n, f, sub) })
			}
		},
		signed:     f.signed,
		onSigned:   func(s SignIn) { f.signed = &s },
		ports:      p.hub(),
		leaveHeard: p.leaveHeard,
		onSpend: func() {
			p.usedAt.Store(0)
			if p.onSpend != nil {
				p.onSpend()
			}
		},
		Fullscreen: p.canFull && p.mayFull(n, f),
		Float:      p.openFloat,
		noFloat:    p.noFloat || !allows(n.Get("allow"), "picture-in-picture", p.origin, f.src.origin, true),
		noKeys:     p.noKeys || !allows(n.Get("allow"), "encrypted-media", p.origin, f.src.origin, !p.opaque && !sandboxed(n) && f.src.origin == p.origin),
		onFull: func(on bool) bool {
			rt.Post(func() { _, _ = rt.Call("__frameFull", id, on) })
			return p.fullSize != sizeUnknown
		},
		frameAllow:  n.Get("allow"),
		boundPopups: p.boundPopups || n.HasAttr("sandbox") && !hasWord(strings.ToLower(n.Get("sandbox")), "allow-popups-to-escape-sandbox"),
		noPopups:    p.noPopups || n.HasAttr("sandbox") && !hasWord(strings.ToLower(n.Get("sandbox")), "allow-popups"),
		noDownloads: p.noDownloads || n.HasAttr("sandbox") && !hasWord(strings.ToLower(n.Get("sandbox")), "allow-downloads"),
		dialogs:     dialogs{p.dialogs.tabDialogs, p.dialogs.forbidden || modalsForbidden(n), p.dialogs.from},
		lead:        max(p.lead, sandboxLead(n)),
		base:        f.src.base,
		policies:    inherited,
		isolation:   p.isolationIn(n, f.src.origin),
		origin:      f.src.within(),
		AsyncImages: p.onUpdate != nil,
		Motion:      p.motions.shown,
		OnUpdate:    p.onUpdate,
		Spawn:       p.spawn,
		ParentPostMessage: func(dataJSON, targetOrigin string, led *v8.Sent) {
			if targetOrigin == "/" { // its own
				targetOrigin = f.told(p, n)
			}
			if targetOrigin != "*" && (sealed || targetOrigin == "null" || parentOrigin != "" && !strings.EqualFold(targetOrigin, parentOrigin)) {
				p.logMessage("from a frame", dataJSON, f.told(p, n), targetOrigin, "dropped: this page is of "+parentOrigin)
				return
			}
			rt.PostAll(func() {
				p.logMessage("from a frame", dataJSON, f.told(p, n), targetOrigin, "received")
				f.spoke = true
				rt.V8().LedBy(led, func() { _, _ = rt.Call("__deliverIframeMessage", id, dataJSON, f.told(p, n)) })
			})
		},
	}
	opt.forFrame, opt.frameOf = f, p
	opt.seat = seat{true, p.FrameID(), cmp.Or(f.name.get(), n.Get("id"))}
	if t := f.name.target; t != nil {
		if opt.inspected, opt.outermost = t, p.targets; p.targets.top != nil {
			opt.outermost = p.targets.top
		}
	} else {
		opt.targets, opt.outer = p.targets, p.outermost()
	}
	f.signed = nil
	p.frameSounds(&opt, n, f)
	return opt
}

// mayFull reports whether the document of f in n may have the full screen: one
// of the page's own origin, or one that n allows it.
func (p *Page) mayFull(n *dom.Node, f *frame) bool {
	return n.HasAttr("allowfullscreen") || strings.Contains(strings.ToLower(n.Get("allow")), "fullscreen") ||
		!sandboxed(n) && !p.opaque && f.src.origin == p.origin
}

// told is the origin of the document in n as messages say it.
func (f *frame) told(p *Page, n *dom.Node) string {
	if p.opaque || sandboxed(n) {
		return "null"
	}
	return f.src.origin
}

// shutFrame notes that n shows no document, because it failed, refused or was
// one too many: scripts get none either.
func (p *Page) shutFrame(n *dom.Node) {
	if p.shut == nil {
		p.shut = map[*dom.Node]bool{}
	}
	p.shut[n] = true
}

// closeFrame forgets what n shows.
func (p *Page) closeFrame(n *dom.Node) {
	if f := p.frames[n]; f != nil {
		f.name.unapart()
	}
	p.clearFrame(n)
}

// unapart ends the frame as a target of its own.
func (n *frameName) unapart() {
	if n != nil {
		n.target.leaves(false)
		n.target = nil
	}
}

// clearFrame is closeFrame before another page comes into n.
func (p *Page) clearFrame(n *dom.Node) {
	delete(p.shut, n)
	if f := p.frames[n]; f != nil {
		if f.name != nil {
			f.name.target.empties()
		}
		f.close()
		delete(p.frames, n)
		p.tellWatchers()
		p.dropPicture(n)
	}
}

// FramesMoved parts the frames that are not in the document any more from the
// page at once, as in Chromium. A script of theirs may be what took them out, so
// closing them waits for shutLeft.
func (p *Page) FramesMoved() {
	for n, f := range p.frames {
		if p.inDocument(n) {
			continue
		}
		if f.page != nil && f.page.Runtime != nil {
			f.page.takenOut()
		}
		f.engineGone()
		f.name.unapart()
		f.unbridge()
		if f.page != nil && f.page.Runtime != nil {
			f.page.Runtime.Leave()
		}
		p.leaving = append(p.leaving, f)
		delete(p.shut, n)
		delete(p.frames, n)
		p.dropPicture(n)
	}
}

// takenOut tells the scripts of a page that its frame is gone, and those of the
// frames in it.
func (p *Page) takenOut() {
	for _, f := range p.frames {
		if f.page != nil && f.page.Runtime != nil {
			f.page.takenOut()
		}
	}
	_, _ = p.Runtime.Call("__takenOut")
}

func (p *Page) shutLeft() {
	left := p.leaving
	p.leaving = nil
	for _, f := range left {
		f.close()
	}
}

func (p *Page) closeFrames() {
	p.shutLeft()
	for n := range p.frames {
		p.closeFrame(n)
	}
}

// frameSize is the size of what is inside the borders and the padding of n.
func (p *Page) frameSize(n *dom.Node) (w, h float64) {
	_, _, w, h = p.frameRect(n)
	z := p.Zoomed(n)
	return w / z, h / z
}

// frameRect is where that is in the layout.
func (p *Page) frameRect(n *dom.Node) (x, y, w, h float64) {
	ix := p.boxes
	if ix == nil || p.boxesOf != p.lastBox {
		ix = layout.NewIndex(p.lastBox)
		p.boxes, p.boxesOf = ix, p.lastBox
	}
	x, y, w, h, _ = ix.NodeRect(n)
	if b := ix.Box(n); b != nil {
		x, y = x+b.BorderW[3]+b.Pad[3], y+b.BorderW[0]+b.Pad[0]
		w, h = b.ContentW, b.ContentH
	}
	return x, y, w, h
}

// fitFrames lays out the frames for the layout that was just made.
func (p *Page) fitFrames() {
	p.fitting = true
	defer func() { p.fitting = false }()
	for n, f := range p.frames {
		if !p.inDocument(n) {
			p.closeFrame(n)
			continue
		}
		w, h := p.frameSize(n)
		if f.page != nil {
			f.page.setUnshown(p.isUnshown(n))
			f.page.setAway(p.frameAway(n))
		}
		switch {
		case w <= 2 && h <= 2: // it has done its work. One that has a width yet asks for its height
			if f.page != nil && !f.asked && !f.used && !f.spoke && !p.ownFrame(n, f.src) { // one that has sent a message may get an answer
				f.unbridge()
				f.name.target.empties()
				f.engineGone()
				_ = f.page.Close()
				f.page = nil
			}
			if f.page != nil {
				f.page.setSize(max(w, css.NoRoom), max(h, css.NoRoom))
			}
		case f.page == nil && !f.asked:
			f.name.trail.next.how = "stay"
			p.openFrame(n, f.src, func() {}, func() {})
		case f.page != nil:
			f.zoom = p.Zoomed(n)
			f.page.SetPixelRatio(p.PixelRatio() * f.zoom)
			f.page.setSize(max(w, css.NoRoom), max(h, css.NoRoom))
			f.layout()
		}
	}
}

func (f *frame) layout() {
	page := f.page // its scripts can end it
	box := page.LayoutBox(page.viewportW, f.focus)
	w, h := box.Extent()
	if frag := page.Fragment(); (frag != "" || page.cameBack()) && !page.parsing && f.anchored != page {
		f.anchored = page
		if at := page.scrolledBefore(); page.ScrollsItself() {
		} else if page.cameBack() && at != [2]float64{} {
			page.scrollX, page.scrollY = min(at[0], max(0, w-page.viewportW)), at[1]
			page.pinAcross()
		} else if y, ok := page.ScrollForFragment(frag); ok {
			page.scrollY = y
		}
	}
	if _, y, ok := page.ScrollAsked(); ok {
		page.scrollY = y
	}
	page.scrollY = max(0, min(page.scrollY, h-page.viewportH))
}

// showFrames gives the frames that have a document to their elements, which
// draw them.
func (p *Page) showFrames() {
	for n, f := range p.frames {
		if f.page != nil && p.inDocument(n) {
			p.Replaced[n] = f
		} else {
			delete(p.Replaced, n)
		}
	}
}

// awayFrame is how often the scripts of a frame run that can't be seen.
const awayFrame = 500 * time.Millisecond

// hasPosted reports whether a message or something that was fetched waits for the page.
func (p *Page) hasPosted() bool { return p.Runtime != nil && len(p.Runtime.Posted()) > 0 }

// tickFrames runs the scripts of the frames.
func (p *Page) tickFrames() (dirty bool, wait time.Duration, wantsFrame bool) {
	p.shutLeft()
	now := time.Now()
	for n, f := range p.frames {
		if f.page == nil {
			continue
		}
		x, y, _, h, ok := p.Rect(n)
		seen := ok && y+h > -100 && y < p.viewportH+100
		if !seen && now.Sub(f.ticked) < awayFrame && (f.page == nil || !f.page.hasPosted()) && !p.steered() {
			wait = minWait(wait, awayFrame)
			continue
		}
		f.ticked = now
		page := f.page
		if page == nil { // the layout that Rect made has no room for it
			continue
		}
		if p.motions.shown {
			page.ShowMotion()
		}
		p.setRoot(n, f, x, y, ok)
		if f.bridge != nil {
			page.setAround(p, n)
		}
		changed, next, wants := page.Tick()
		if f.page != page { // what it said made p take the frame away
			dirty = true
			continue
		}
		if len(page.TakeMoved()) > 0 {
			dirty = dirty || seen
		}
		if changed {
			f.layout()
			dirty = dirty || seen
		} else if _, y, ok := page.ScrollAsked(); ok {
			page.scrollY = y
			f.layout()
			dirty = dirty || seen
		}
		if seen {
			wantsFrame = wantsFrame || wants
			if next > 0 {
				wait = minWait(wait, next)
			}
		}
		p.frameSteps(n, f, page)
		p.frameLeads(n, f, page)
	}
	return dirty, wait, wantsFrame
}

func minWait(a, b time.Duration) time.Duration {
	if a == 0 {
		return b
	}
	return min(a, b)
}

// goFrameFrom loads what is at to in n, when from leads there.
func (p *Page) goFrameFrom(n *dom.Node, to string, from Referral) {
	p.fetchFrame(n, to, from, nil, p.frameLoaded(n))
}

// postFrame sends a form and shows the answer in n.
func (p *Page) postFrame(n *dom.Node, post *FormSubmission) {
	p.fetchFrame(n, post.URL, Referral{Referrer: post.Referrer, Origin: post.Origin, By: post.From.By}, post, p.frameLoaded(n))
}

// frameLoaded returns what tells scripts that n has loaded.
func (p *Page) frameLoaded(n *dom.Node) func() {
	return func() {
		if p.inDocument(n) && !p.dropped {
			_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(n), "load", false)
		}
	}
}

// frameAt is the frame at a point of the document, and the point in it.
func (p *Page) frameAt(docX, docY float64) (n *dom.Node, f *frame, x, y float64) {
	if len(p.frames) == 0 {
		return nil, nil, 0, 0
	}
	n = p.HitTest(docX, docY)
	if f = p.frames[n]; f == nil || f.page == nil {
		return nil, nil, 0, 0
	}
	fx, fy, fw, fh := p.frameRect(n)
	x, y = docX-fx, docY-fy-p.boxIndex().ShownAt(n, p.view())
	if x < 0 || y < 0 || x >= fw || y >= fh {
		return nil, nil, 0, 0
	}
	z := p.Zoomed(n)
	return n, f, x / z, y/z + f.page.scrollY
}

// keyFrame gives a key to the frame in n.
func (p *Page) keyFrame(n *dom.Node, ev KeyInputEvent) (res ClickResult, took bool) {
	f := p.frames[n]
	if f == nil || f.page == nil {
		return res, false
	}
	p.frameResult(n, f, f.page.KeyInput(f.focus, ev), &res)
	res.Handled = true
	return res, true
}

// frameResult is what in came to in a frame, for the page around it.
func (p *Page) frameResult(n *dom.Node, f *frame, in ClickResult, res *ClickResult) {
	if in.Focus != nil {
		f.focus = in.Focus
	} else if in.Blur {
		f.focus = nil
	}
	if in.ScrollTo != nil && f.page != nil {
		f.page.scrollY = *in.ScrollTo
	}
	res.Changed, res.Default = true, in.Default
	if m := in.Menu; m != nil {
		if m.in == nil && f.page != nil {
			m.Frame, m.in, m.around = f.page.URL, n, p
		}
		res.Menu = m
	}
	p.frameDirty = true
	if in.Post != nil {
		p.postFrame(n, in.Post)
		return
	}
	if in.Navigate != "" {
		if f.outward(in.Navigate) {
			if f.page.mayLead(in.Navigate) {
				res.Navigate, res.From = in.Navigate, in.From
			}
		} else {
			if f.page != nil {
				p.frameWhy = f.page.pendingWhy
			}
			p.goFrameFrom(n, in.Navigate, in.From)
			p.frameWhy = ""
			return
		}
	}
	if f.page != nil {
		f.layout()
	}
}

// outward reports whether the link of the frame to the address goes to the
// whole window, as its target or <base target> says.
func (f *frame) outward(to string) bool {
	all := func(t string) bool {
		t = strings.ToLower(strings.TrimSpace(t))
		return t == "_top" || t == "_parent" || t == "_blank"
	}
	if b := f.page.Doc.First("base"); b != nil && all(b.Get("target")) {
		return true
	}
	out := false
	f.page.Doc.Walk(func(n *dom.Node) {
		if n.Tag == "a" && all(n.Get("target")) {
			if abs, err := f.page.Resolve(n.Get("href")); err == nil && abs == to {
				out = true
			}
		}
	})
	return out
}

// scrollFrame scrolls the frame under a point by dy.
func (p *Page) scrollFrame(docX, docY, dx, dy float64) (n *dom.Node, took bool) {
	n, f, x, y := p.frameAt(docX, docY)
	if f == nil {
		return nil, false
	}
	if _, took = f.page.Wheel(x, y, dx, dy, false, time.Now()); took {
		return n, true
	}
	was := f.page.scrollY
	if strings.EqualFold(n.Get("scrolling"), "no") {
		return nil, false
	}
	f.page.scrollY += dy
	f.layout()
	return n, f.page.scrollY != was
}

// postToFrame gives a message from a script to the document in n.
func (p *Page) postToFrame(n *dom.Node, dataJSON, target string) bool {
	f := p.frames[n]
	if f == nil {
		return false
	}
	if f.page == nil && !f.asked { // it was closed, having no size. It is wanted after all
		f.name.trail.next.how = "stay"
		p.openFrame(n, f.src, func() {}, func() {})
		if f = p.frames[n]; f == nil {
			return false
		}
		f.spoke = true
	}
	if target == "/" {
		target = p.origin
	}
	if target != "*" && (target == "null" || !strings.EqualFold(target, f.told(p, n))) {
		p.logMessage("to a frame", dataJSON, p.origin, target, "dropped: the frame is of "+f.told(p, n))
		return true
	}
	if f.page == nil {
		if f.spoke && len(f.early) < 1<<16 {
			f.early = append(f.early, earlyMessage{dataJSON, p.origin, 0, p.Runtime.V8().Lead("postMessage")})
			p.logMessage("to a frame", dataJSON, p.origin, target, "kept until the frame has its page")
			return true
		}
		return true
	}
	from := p.origin
	if from == "" {
		from = "null"
	}
	f.page.deliverMessage(dataJSON, from, p.Runtime.V8().Lead("postMessage"))
	p.logMessage("to a frame", dataJSON, from, target, "sent")
	return true
}

// secure reports whether the document could be a secure context, if the page
// around it is one.
func (s *frameSource) secure() bool {
	return s.inherits || s.url == "" || strings.HasPrefix(s.url, "about:") || strings.HasPrefix(s.url, "data:") || fetch.SecureContext(s.url)
}
