package content

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// Windows are the tabs of a browser and the frames in them, as scripts know
// them: a page can open one, write to it, send it elsewhere and close it, and
// read where it is if that is on its own site. The pages run on goroutines of
// their own, so all they share is here, and what the browser is to do for them
// waits in Take.
type Windows struct {
	// AllowPopups lets scripts open windows without a click, for tests. It is
	// set before the first page is loaded.
	AllowPopups bool

	mu    sync.Mutex
	last  int
	group int
	all   map[int]*Window
	asks  []WindowAsk
	wake  func()
	ports *portHub
	watch []*tabWatch // see tabs.go
}

// WindowAsk is something a script wants of the browser.
type WindowAsk struct {
	Do      WindowDo
	Window  *Window
	URL     string
	Replace bool // the page it leaves is not to go back to
	Surely  bool // WindowClose is from the browser itself, and no page has a say in it
	Post    *FormSubmission
	From    Referral // of URL

	Name string          // of the file, for WindowDownload
	Blob *fetch.Response // what a blob: address had, which may be gone soon, or what a frame got
	Rest *Rest           // of a frame's answer that goes on coming, in place of Blob
}

// Rest is an answer that a frame got and doesn't show.
type Rest struct {
	In     *Incoming
	Head   *fetch.Response
	Method string
	Begun  time.Time
}

// Referral is what the page that sends a window on says of itself.
type Referral struct {
	Referrer string           // the header Referer
	Origin   string           // "" for the user, and for the browser's own pages
	by       *use             // what the user has done in the page
	Alone    bool             // the page does it by itself: no click or key came just before
	Used     int64            // when the last click or key in the page was, in Unix nanoseconds; 0: never
	Ahead    *fetch.Ahead     // pages that the page has asked for already
	By       *fetch.Initiator // for the developer tools, nil if they don't listen
	Frame    string           // that of the page, by its name for them
}

// ByPage reports whether a page leads there, not the user or the browser.
func (r Referral) ByPage() bool { return r.by != nil || r.Origin != "" }

// Referral is what the page says of itself when it leads to the address to: by
// the link, form or iframe that does, if that is not nil.
func (p *Page) Referral(to string, by *dom.Node) Referral {
	did := p.use()
	from := Referral{Origin: p.initiator(), by: &did, Alone: !p.active(), Used: p.lastUsed.Load(), Frame: p.FrameID()}
	if p.spec != nil {
		from.Ahead = &p.spec.pages
	}
	switch {
	case by != nil && by.Tag == "iframe":
		from.By = p.initiatedBy(by)
	case by == nil && p.pendingBy != nil:
		from.By, p.pendingBy = leaving(p.pendingBy), nil
	default:
		from.By = leaving(p.initiatedBy(nil))
	}
	base := p.Base
	if base == nil {
		base = &url.URL{}
	}
	u, err := base.Parse(to)
	if err != nil {
		return from
	}
	d := p.docNow()
	if by != nil {
		if policy := fetch.ParseReferrerPolicy(by.Get("referrerpolicy")); policy != "" {
			d.policy = policy
		}
		if hasWord(strings.ToLower(by.Get("rel")), "noreferrer") {
			d.policy = "no-referrer"
		}
	}
	from.Referrer = d.referrerFor(u)
	return from
}

// seenFrom is referrer as the document at u may know it, after the redirects
// that led there.
func seenFrom(referrer string, u *url.URL) string {
	from, err := url.Parse(referrer)
	if err != nil || referrer == "" || u == nil {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return referrer
	}
	return fetch.StrictOriginWhenCrossOrigin(from, u)
}

// WindowDo is what is to be done with WindowAsk.Window.
type WindowDo int

const (
	WindowOpen     WindowDo = iota // it's new: show it, with URL or Post
	WindowGo                       // load URL or Post in it
	WindowClose                    //
	WindowShow                     // bring it to the front
	WindowBlocked                  // its page wanted to open URL, and may not
	WindowDownload                 // save what URL has, as Name if nothing better is known
	WindowScripts                  // the person has forbidden the scripts of its page
)

// Window is one of them. Its page comes and goes; what others know it by stays.
type Window struct {
	ws       *Windows
	id       int // changes when a page wants nothing to do with the others
	opener   int
	group    int     // of windows that know of each other
	tab      *Window // that a frame is in; nil for a tab
	name     string
	scripted bool
	popup    bool // opened as a small window of its own, which Gomium has as a tab
	page     *Page
	aside    bool   // see NewAside
	target   string // see ID
	openedBy openedFrom
	mail     []windowMail
	holds    int           // the watchers that it waits for
	goes     func()        // see WhenFree
	free     chan struct{} // closed once nobody holds it, for the script that opened it
	going    string        // see Goes
	shown    bool          // it has or had a page
	session  map[string]map[string]string

	// Of the page in it, or of the opener until there is one.
	url, origin, coop string
	title             string
	isolation         isolation
	sandboxed         bool // a sandboxed page opened it, and its sandbox counts here too
	secure            bool
	base              *url.URL
	loaded            bool
	written           string // by the opener, into a window without a page

	from, by use // see LedBy
}

type windowMail struct {
	data, origin string
	from         int
}

// maxMail is how many messages wait for a page.
const maxMail = 10000

// activeFor is how long after a click or a key a script may open a window.
const activeFor = 5 * time.Second

// NewWindows returns the windows of a browser. wake is called, on any
// goroutine, when Take has something or a page has a message.
func NewWindows(wake func()) *Windows {
	return &Windows{all: map[int]*Window{}, wake: wake}
}

// New is a tab that the user opens.
func (ws *Windows) New() *Window {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	ws.group++
	w := ws.add(&Window{group: ws.group, session: map[string]map[string]string{}})
	w.tellCame()
	return w
}

func (ws *Windows) add(w *Window) *Window {
	ws.last++
	w.ws, w.id = ws, ws.last
	if w.url == "" {
		w.url = "about:blank"
	}
	ws.all[w.id] = w
	return w
}

// Take returns what scripts have asked for, in that order.
func (ws *Windows) Take() []WindowAsk {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	asks := ws.asks
	ws.asks = nil
	return asks
}

func (ws *Windows) ask(a WindowAsk) {
	ws.mu.Lock()
	ws.asks = append(ws.asks, a)
	ws.mu.Unlock()
	ws.woken()
}

func (ws *Windows) woken() {
	if ws.wake != nil {
		ws.wake()
	}
}

// Session is the tab's sessionStorage.
func (w *Window) Session() map[string]map[string]string { return w.session }

// Scripted reports whether a script opened the window; then one may close it.
func (w *Window) Scripted() bool { return w.scripted }

// Opener is the tab whose page opened the window, if that is still there.
func (w *Window) Opener() *Window {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	o := w.ws.all[w.opener]
	if o != nil && o.tab != nil {
		o = o.tab
	}
	return o
}

// Linked reports whether scripts elsewhere know of the window, so that its page
// has to go on while the user looks at another.
func (w *Window) Linked() bool {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	for _, o := range w.ws.all {
		if o != w && o.tab == nil && o.group == w.group {
			return true
		}
	}
	return false
}

// Closed takes the window away.
func (w *Window) Closed() {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	if w.ws.all[w.id] == w {
		w.tellWent()
	}
	w.goes = nil
	w.freed()
	for _, o := range w.ws.all {
		if o.openedBy.tab == w {
			o.freed()
		}
	}
	w.gone()
}

func (w *Window) gone() {
	for id, o := range w.ws.all {
		if o == w || o.tab == w {
			delete(w.ws.all, id)
		}
	}
}

// frame is a window in the page of w.
func (w *Window) frame() *Window {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	tab := w
	if w.tab != nil {
		tab = w.tab
	}
	return w.ws.add(&Window{tab: tab, group: w.group})
}

// blank is what an empty document in the window has of its opener's.
func (w *Window) blank() (base *url.URL, origin string) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.base, w.origin
}

// HasLoaded reports whether the window has shown a page.
func (w *Window) HasLoaded() bool {
	if w == nil {
		return false
	}
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.loaded
}

// openedBySecure reports whether the page of whom the window has its empty
// document is a secure context.
func (w *Window) openedBySecure() bool {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.secure
}

// Written is what the opener has written into the empty window.
func (w *Window) Written() string {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.written
}

// opened is the isolation and the opener policy of the page that opened the
// window, which an empty page in it has too.
func (w *Window) opened() (isolation, string) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.isolation, w.coop
}

// refuses reports whether the window can't have a page with an opener policy,
// which must not take anything over from an opener, such as its sandbox. The
// window then knows of no others any more, either
// (CrossOriginOpenerPolicyStatus::SanitizeResponse).
func (w *Window) refuses() bool {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	if w.sandboxed {
		w.apart()
	}
	return w.sandboxed
}

// apart takes the window out of its group. The lock is held.
func (w *Window) apart() {
	w.gone()
	w.ws.group++
	w.group, w.opener, w.name = w.ws.group, 0, ""
	w.ws.add(w)
}

// enter puts the page p in the window. coop is the opener policy it came with.
func (w *Window) enter(p *Page, coop string) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	if w.tab == nil && p.URL != "about:blank" {
		if swapsGroup(w.coop, coop, p.origin != "" && p.origin == w.origin, !w.loaded) {
			w.apart()
		}
		w.coop, w.loaded = coop, true
		if p.isolation.group != nil {
			for _, o := range w.ws.all { // the same as that of the windows it knows of
				if o != w && o.tab == nil && o.group == w.group && o.isolation.group != nil {
					p.isolation.group = o.isolation.group
				}
			}
		}
	}
	p.coop = coop
	w.page, w.mail = p, nil
	w.shown = true
	if w.going != "" && (p.URL != "about:blank" || w.going == p.URL) {
		w.going = ""
	}
	if p.URL != "about:blank" {
		w.written = ""
	}
	w.url, w.title, w.origin, w.base, w.secure, w.isolation = p.URL, p.Title, p.origin, p.Base, p.secure, p.isolation
	w.tellChanged()
}

// leave takes the page p out of the window, if it's still there.
func (w *Window) leave(p *Page) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	if w.page != p {
		return
	}
	w.page, w.mail = nil, nil
	if w.tab != nil {
		w.gone()
	}
}

// back puts p, which was kept, in the window again.
func (w *Window) back(p *Page) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	w.page, w.mail, w.written, w.going, w.shown = p, nil, "", "", true
	w.url, w.title, w.origin, w.base, w.coop, w.isolation, w.loaded = p.URL, p.Title, p.origin, p.Base, p.coop, p.isolation, true
	w.tellChanged()
}

// titled notes the title of the page p.
func (w *Window) titled(p *Page) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	if w.page == p && w.title != p.Title {
		w.title = p.Title
		w.tellChanged()
	}
}

// moved notes the address of the page p, which history.pushState changes.
func (w *Window) moved(p *Page) {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	if w.page == p && w.url != p.URL {
		if w.url = p.URL; w.going == p.URL { // a new tab goes to a part of its empty page
			w.going = ""
		}
		w.tellChanged()
	}
}

// post gives a message to the page in the window id, if that is from the origin
// to, which can be "*".
func (w *Window) post(id int, data, to string) {
	w.ws.mu.Lock()
	o := w.ws.all[id]
	origin := w.origin
	if origin == "" {
		origin = "null"
	}
	ok := o != nil && o.page != nil && len(o.mail) < maxMail && (to == "*" || to != "" && to == o.origin)
	if ok {
		o.mail = append(o.mail, windowMail{data, origin, w.id})
	}
	w.ws.mu.Unlock()
	if ok {
		w.ws.woken()
	}
}

// readMail gives p the messages that other windows have sent it.
func (p *Page) readMail() {
	w := p.win
	if w == nil || p.Runtime == nil {
		return
	}
	w.ws.mu.Lock()
	var mail []windowMail
	if w.page == p {
		mail, w.mail = w.mail, nil
	}
	w.ws.mu.Unlock()
	for _, m := range mail {
		p.Runtime.RunPosted(func() { _, _ = p.Runtime.Call("__deliverWindowMessage", m.data, m.origin, m.from) })
	}
}

// leading is what a sandbox lets a document do with the tab it is in.
type leading int

const (
	leadFree  leading = iota // there is none, or it allows it
	leadClick                // after a click or a key only
	leadNever
)

func leadOf(flags string) leading {
	switch flags = strings.ToLower(flags); {
	case hasWord(flags, "allow-top-navigation"):
		return leadFree
	case hasWord(flags, "allow-top-navigation-by-user-activation"):
		return leadClick
	}
	return leadNever
}

func sandboxLead(n *dom.Node) leading {
	if !n.HasAttr("sandbox") {
		return leadFree
	}
	return leadOf(n.Get("sandbox"))
}

// mayLead reports whether the page, in a frame, may send the whole tab to the
// address to. As in Chromium, another site's has to have been used first.
func (p *Page) mayLead(to string) bool {
	ok := p.lead == leadFree && (p.everUsed.Load() || !p.crossSiteFrame && !p.opaque) || p.lead == leadClick && p.active()
	if !ok {
		p.AddConsole("error", "A frame may not send the tab elsewhere, to "+to)
	}
	return ok
}

// spend reports whether the user has just done something in the page, which
// allows one window.
func (p *Page) spend() bool {
	if !p.active() {
		return false
	}
	p.spent()
	if p.onSpend != nil {
		p.onSpend()
	}
	return true
}

func (p *Page) spent() {
	p.usedAt.Store(0)
	for _, f := range p.frames {
		if f.page != nil {
			f.page.spent()
		}
	}
}

// What openWindow returns when there is no new window to know of.
const (
	noWindow   = 0
	thisWindow = -1
)

// openWindow loads to, or post, in the window with the name, a new one if there
// is none, and returns its id. features are for the developer tools.
func (p *Page) openWindow(to, name string, apart bool, features []string, from Referral, post *FormSubmission) int {
	w, asked := p.win, cmp.Or(name, "_blank")
	if w == nil || !p.Leads(to) {
		return noWindow
	}
	switch strings.ToLower(name) {
	case "_self", "_parent", "_top":
		if w.tab != nil && !strings.EqualFold(name, "_self") {
			if !p.mayLead(to) {
				return noWindow
			}
			w.ws.ask(WindowAsk{Do: WindowGo, Window: w.tab, URL: to, Post: post, From: from})
		} else if post != nil {
			post.InPlace = p.inPlace()
			p.leadsAnew()
			p.PendingPost = post
			p.tellGoes("formSubmissionPost", post.URL)
		} else if to != "" {
			p.leadsAnew()
			p.PendingNav, p.PendingNavReplace, p.pendingBy = to, p.inPlace(), p.initiatedBy(nil)
			p.tellGoes("scriptInitiated", to)
		}
		return thisWindow
	case "", "_blank", "_new":
		name = ""
	}
	w.ws.mu.Lock()
	if top := w.top(); top != w && top.origin != p.origin && (top.coop == "same-origin" || top.coop == openerAndEmbedder) {
		name, apart = "", true // a frame of another origin opens nothing in the group
	}
	if name != "" {
		for _, o := range w.ws.all {
			if o.tab != nil || o.group != w.group || o.name != name {
				continue
			}
			w.ws.mu.Unlock()
			if to != "" || post != nil {
				w.ws.ask(WindowAsk{Do: WindowGo, Window: o, URL: to, Post: post, From: from})
			}
			switch {
			case o == w:
				return thisWindow
			case apart:
				return noWindow
			}
			return o.id
		}
	}
	w.ws.mu.Unlock()
	p.tellOpens(to, asked, features)
	if p.noPopups || !p.spend() && !w.ws.AllowPopups && !p.popupsAllowed() {
		w.ws.ask(WindowAsk{Do: WindowBlocked, Window: w.top(), URL: to, Post: post})
		p.Console = append(p.Console, ConsoleEntry{Level: "warn", Text: "Blocked a pop-up: " + to})
		return noWindow
	}
	n := &Window{scripted: true, popup: !slices.Contains(features, "menubar"), session: map[string]map[string]string{}}
	frame := cmp.Or(p.FrameID(), w.ID())
	w.ws.mu.Lock()
	if apart {
		w.ws.group++
		n.group = w.ws.group
	} else {
		n.group, n.opener, n.name = w.group, w.id, name
		n.origin, n.base, n.secure, n.isolation = w.origin, w.base, p.secure, p.isolation
		if top := w.top(); top.origin == w.origin {
			n.coop = top.coop
		}
		sessionMu.Lock()
		for origin, kept := range p.sessionStorage {
			n.session[origin] = maps.Clone(kept)
		}
		sessionMu.Unlock()
	}
	n.sandboxed = p.boundPopups
	n.openedBy = openedFrom{w.top(), frame}
	w.ws.add(n)
	if to == "" && post == nil {
		to = "about:blank"
	}
	// The browser has the ask before a watcher can want something of the tab.
	w.ws.asks = append(w.ws.asks, WindowAsk{Do: WindowOpen, Window: n, URL: to, Post: post, From: from})
	n.tellCame()
	if to != "about:blank" && !isJavaScript(to) {
		n.going = to
	}
	id := n.id
	if n.holds > 0 && !apart {
		n.free = make(chan struct{})
	}
	free := n.free
	w.ws.mu.Unlock()
	w.ws.woken()
	if apart {
		return noWindow
	}
	if free != nil { // in Chromium both have one process, which waits (WaitForDebuggerWhenShown)
		select {
		case <-free:
		case <-p.ctxOrBG().Done():
		}
		if p.Runtime != nil {
			p.Runtime.Slower.Waited()
		}
	}
	return id
}

// Awaited reports whether the script that opened w stands still until nobody holds w.
func (w *Window) Awaited() bool {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.free != nil
}

// freed lets the script go on that opened w, which nobody holds any more.
func (w *Window) freed() {
	if w.free != nil {
		close(w.free)
		w.free = nil
	}
}

// ID names the tab that w is, or is in, as Chromium's developer tools name targets.
func (w *Window) ID() string {
	w = w.top()
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.named()
}

// Info describes the tab that w is, or is in.
func (w *Window) Info() TabInfo {
	w = w.top()
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return w.info()
}

// Show has the tab, and the window that it is in, brought to the front.
func (w *Window) Show() { w.ws.ask(WindowAsk{Do: WindowShow, Window: w.top()}) }

func (w *Window) top() *Window {
	if w.tab != nil {
		return w.tab
	}
	return w
}

// apart reports whether the features of window.open ask for a window that
// doesn't know who opened it.
func apart(features string) bool {
	for _, f := range strings.FieldsFunc(strings.ToLower(features), func(r rune) bool { return r == ',' || r <= ' ' }) {
		k, v, set := strings.Cut(f, "=")
		if (k == "noopener" || k == "noreferrer") && (!set || v == "" || v == "yes" || v == "true" || strings.Trim(v, "0123456789") == "" && strings.Trim(v, "0") != "") {
			return true
		}
	}
	return false
}

// elsewhere opens to, or post, where the target of the link or form n says, if
// that isn't the window that n is in.
func (p *Page) elsewhere(n *dom.Node, target, to string, post *FormSubmission) bool {
	if post == nil && p.saves(n, to) {
		return true
	}
	if target = strings.TrimSpace(target); target == "" {
		target = strings.TrimSpace(n.Get("target"))
	}
	if target == "" {
		if b := p.Doc.First("base"); b != nil {
			target = strings.TrimSpace(b.Get("target"))
		}
	}
	switch strings.ToLower(target) {
	case "", "_self":
		return false
	case "_top", "_parent":
		if n.Tag != "form" || isJavaScript(to) || p.win == nil || p.win.tab == nil {
			return false
		}
		p.openWindow(to, target, false, nil, p.Referral(to, n), post)
		return true
	}
	var in *dom.Node
	p.Doc.Walk(func(f *dom.Node) {
		if in == nil && f.Tag == "iframe" && f.Get("name") == target {
			in = f
		}
	})
	if in != nil {
		from := p.Referral(to, n)
		send := func() {
			if post != nil {
				p.postFrame(in, post)
			} else {
				if p.frameWhy = "anchorClick"; n.Tag == "form" {
					p.frameWhy = "formSubmissionGet"
				}
				p.goFrameFrom(in, to, from)
				p.frameWhy = ""
			}
		}
		if n.Tag == "form" && p.Runtime != nil {
			p.sendSoon(n, in, send)
		} else {
			send()
		}
		return true
	}
	if p.win == nil || isJavaScript(to) {
		return false
	}
	rel := strings.ToLower(n.Get("rel"))
	alone := hasWord(rel, "noopener") || hasWord(rel, "noreferrer") || strings.EqualFold(target, "_blank") && !hasWord(rel, "opener")
	features := windowFeatures("")
	if alone {
		features = append(features, "noopener")
	}
	p.openWindow(to, target, alone, features, p.Referral(to, n), post)
	return true
}

const noDownloadText = "Download is disallowed. The frame initiating or instantiating the download is sandboxed, but the flag ‘allow-downloads’ is not set. See https://www.chromestatus.com/feature/5706745674465280 for more details."

// isFile reports whether an answer, which begins with start, is to be saved and not shown.
func isFile(head *fetch.Response, start []byte) bool {
	how, _, _ := strings.Cut(head.Header.Get("Content-Disposition"), ";")
	return strings.EqualFold(strings.TrimSpace(how), "attachment") || !Shown(fetch.ContentType(head.Header), start)
}

// frameSaves has a file saved that came for the iframe n from an address, instead of a page.
// The answer goes on in in, unless it is whole.
func (p *Page) frameSaves(n *dom.Node, address, method string, from Referral, res *fetch.Response, in *Incoming, whole bool, begun time.Time) {
	switch {
	case p.noDownloads || n.HasAttr("sandbox") && !hasWord(strings.ToLower(n.Get("sandbox")), "allow-downloads"):
		p.AddConsole("warn", noDownloadText)
	case p.win == nil:
	default:
		from.Frame = p.FrameIn(n)
		ask := WindowAsk{Do: WindowDownload, Window: p.win.top(), URL: address, From: from}
		if whole {
			ask.Blob = res
		} else {
			ask.Rest = &Rest{In: in, Head: res, Method: method, Begun: begun}
		}
		p.win.ws.ask(ask)
		return
	}
	in.Stop()
}

// saves has what the link n leads to saved instead of opened, if its attribute
// download asks for that. It counts only for what the page itself may read, as in
// Chromium (html_anchor_element.cc). It reports whether that was all.
func (p *Page) saves(n *dom.Node, to string) bool {
	if p.win == nil || n.Tag != "a" && n.Tag != "area" || !n.HasAttr("download") {
		return false
	}
	u, err := url.Parse(to)
	if err != nil || u.Scheme != "data" && !p.sameOrigin(u) {
		return false
	}
	if p.noDownloads {
		p.Console = append(p.Console, ConsoleEntry{Level: "warn", Text: noDownloadText})
		return true
	}
	if name := n.Get("download"); p.leads(to, n, nil, nil, &name) {
		return true
	}
	ask := WindowAsk{Do: WindowDownload, Window: p.win.top(), URL: to, From: p.Referral(to, n), Name: n.Get("download")}
	if u.Scheme == "blob" && p.fetcher != nil {
		if ask.Blob, err = p.fetcher.Do(p.ctxOrBG(), fetch.Request{Method: "GET", URL: to, InitiatorOrigin: p.initiator()}); err != nil {
			return true
		}
	}
	p.win.ws.ask(ask)
	return true
}

// windowHost answers what scripts ask of windows.
func (p *Page) windowHost(op string, a []any) any {
	w := p.win
	if op == "windowActive" {
		return map[string]any{"ever": p.everUsed.Load(), "now": p.active(), "sound": p.maySound(), "uses": p.uses.Load()}
	}
	if op == "windowName" && p.frameName != nil {
		if len(a) > 0 {
			s, _ := a[0].(string)
			p.frameName.set(s)
		}
		return p.frameName.get()
	}
	if w == nil {
		if op == "windowClosed" {
			return true
		}
		return 0
	}
	str := func(i int) string {
		if i < len(a) {
			s, _ := a[i].(string)
			return s
		}
		return ""
	}
	if op == "windowOpen" {
		from := p.Referral(str(0), nil)
		if strings.Contains(strings.ToLower(str(2)), "noreferrer") {
			from.Referrer = ""
		}
		return p.openWindow(str(0), str(1), apart(str(2)), windowFeatures(str(2)), from, nil)
	}
	if op == "windowLead" {
		if w.tab == nil || !p.Leads(str(0)) || !p.mayLead(str(0)) {
			return false
		}
		w.ws.ask(WindowAsk{Do: WindowGo, Window: w.tab, URL: str(0), From: p.Referral(str(0), nil), Replace: len(a) > 1 && a[1] == true})
		return true
	}
	id := 0
	if len(a) > 0 {
		id = toIntAny(a[0])
	}
	w.ws.mu.Lock()
	o := w.ws.all[id]
	switch op {
	case "windowOpener":
		id = 0
		if w.ws.all[w.opener] != nil {
			id = w.opener
		}
		w.ws.mu.Unlock()
		return id
	case "windowName":
		if len(a) > 0 {
			w.name = str(0)
		}
		name := w.name
		w.ws.mu.Unlock()
		return name
	}
	own := o != nil && w.origin != "" && o.origin == w.origin && !p.opaque
	at := ""
	if o != nil {
		at = o.url
	}
	w.ws.mu.Unlock()
	switch op {
	case "windowClosed":
		return o == nil
	case "windowAt":
		if o != nil && !own {
			return false
		}
		return at
	}
	if o == nil {
		return nil
	}
	switch op {
	case "windowPost":
		w.post(id, str(1), str(2))
	case "windowGo":
		if !p.Leads(str(1)) {
			return nil
		}
		if o.tab == nil {
			w.ws.ask(WindowAsk{Do: WindowGo, Window: o, URL: str(1), From: p.Referral(str(1), nil), Replace: len(a) > 2 && a[2] == true})
		}
	case "windowClose":
		if o.tab == nil && o.scripted {
			o.Closed()
			w.ws.ask(WindowAsk{Do: WindowClose, Window: o})
		}
	case "windowShow":
		if o.tab == nil && p.active() {
			w.ws.ask(WindowAsk{Do: WindowShow, Window: o})
		}
	case "windowWrite":
		if o.tab == nil && own && at == "about:blank" {
			w.ws.mu.Lock()
			o.written = str(1)
			w.ws.mu.Unlock()
			w.ws.ask(WindowAsk{Do: WindowGo, Window: o, URL: "about:blank", Replace: true})
		}
	}
	return nil
}

// closeWindow is window.close of the page's own.
func (p *Page) closeWindow() {
	if p.win != nil && p.win.tab == nil {
		if p.win.scripted {
			p.win.Closed()
		}
		// The script that closes it comes to its end first, as in Chromium (Page::CloseSoon).
		ask := func() { p.win.ws.ask(WindowAsk{Do: WindowClose, Window: p.win}) }
		if p.Runtime == nil {
			ask()
			return
		}
		p.Runtime.Post(ask)
	}
}

// MayGo reports whether the page at from may take the user to the address to.
// A site may not reach the browser's own pages and the user's files, nor show a
// data: address in the whole tab, and of blob: addresses only its own.
func MayGo(from, to string) bool {
	switch fetch.SchemeOf(from) {
	case "http", "https", "about", "data", "blob", "view-source":
	default:
		return true
	}
	if to = strings.TrimSpace(to); to == "" {
		return true
	}
	u, err := url.Parse(to)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "http", "https":
		return true
	case "blob":
		v, err := url.Parse(from)
		return err == nil && fetch.Origin(v) != "null" && fetch.Origin(v) == fetch.Origin(u)
	}
	return strings.EqualFold(to, "about:blank")
}

// Mail reports whether the page in the window has messages to read.
func (w *Window) Mail() bool {
	w.ws.mu.Lock()
	defer w.ws.mu.Unlock()
	return len(w.mail) > 0
}

// Waits reports whether tasks wait for the page to run them. Any goroutine may
// ask.
func (p *Page) Waits() bool {
	b := &p.inbox // it knows the engine, under a lock
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rt != nil && len(b.rt.Posted()) > 0
}

// SetHidden tells the page that it's in a tab behind another, or in the one
// shown. A hidden page has no animation frames.
func (p *Page) SetHidden(hidden bool) {
	p.behind = hidden
	hidden = hidden && (p.emu.Emulation == nil || !p.emu.Focus)
	if p.hidden == hidden {
		return
	}
	p.hidden = hidden
	p.unseen.Store(hidden)
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__setHidden", hidden, true)
	}
	for _, f := range p.frames {
		if f.page != nil {
			f.page.SetHidden(hidden)
		}
	}
}

// Hidden reports whether the page takes itself for hidden.
func (p *Page) Hidden() bool { return p.hidden }

// Close asks the browser to close the window.
func (w *Window) Close() { w.ws.ask(WindowAsk{Do: WindowClose, Window: w, Surely: true}) }
