package content

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// What the developer tools get to know of the frames in a page.

// FrameStep is something that becomes of a frame, or of the page of a tab. It is told to
// the fetch.Watch of the page around the frame, on the goroutine of that page.
type FrameStep struct {
	Event  string             // the protocol's name for it, without the domain
	Of     *Page              // the page of the tab, or of the target, that the frame is in
	Frame  string             // see Page.FrameID
	Parent string             // of frameAttached
	Stack  []fetch.StackFrame // of the script that made it, of frameAttached too
	Why    string             // the event's reason, or type
	URL    string
	Loader string
	Info   FrameInfo // of frameNavigated and documentOpened
	Comes  bool      // of frameNavigated: see FrameHere
	At     time.Time
	Where  string // of frameRequestedNavigation: "newTab" or "newWindow", "" for the frame itself
	Opens  *Opening
	Delay  time.Duration // of frameScheduledNavigation
}

// Parsed is the FrameStep's Event for the end of the document of a tab's page. The protocol has no
// such event.
const Parsed = "parsed"

// FrameHere is another such: the scripts of the page around it can use what the frame shows
// now, of which frameNavigated said that it comes.
const FrameHere = "frameHere"

// FrameInfo is what a frame shows.
type FrameInfo struct {
	ID, Parent string // the parent's is empty if that is the page of the tab
	Loader     string // names the document: the ID of the request that brought it, if one has
	URL        string
	Failed     string // the address that could not be shown
	Mime       string
	Origin     string
	Name       string
	Secure     bool
	Isolated   bool // see Page.Isolated
	Barred     bool // it can not be, as its origin is another one than that of the page around it
}

// frameRecord is a frame of a page from when its element comes into the document until it
// leaves that. Unlike p.frames it has those that show nothing yet too.
type frameRecord struct {
	parsed bool // framesBegin has told of its about:blank, and leaveBlank is still to come to it
	id     string
	place  int    // the frames of the page are numbered as they come
	name   string // as the element had it when the frame began
	begun  bool   // it has been sent somewhere
	far    bool   // another target shows it
	loader string // of the last load that began
	src    string // the address that its page has got
	first  string // names the empty document that it has until its own comes
	ending string // the load whose event is on its way
	comes  bool   // FrameHere is still to be told
	info   FrameInfo
}

// outermost is the page of the tab, or of the target, that p is in.
func (p *Page) outermost() *Page { return cmp.Or(p.outer, p) }

func (p *Page) tellFrame(s FrameStep) {
	s.Of, s.At = p.outermost(), time.Now()
	fetch.Tell(p.ctxOrBG(), &s)
}

// tellSelf tells of what becomes of p itself.
func (p *Page) tellSelf(event, why, address string) {
	p.tellFrame(FrameStep{Event: event, Frame: p.FrameID(), Why: why, URL: address})
}

// isTab reports whether p is what a tab, or another target, shows, and in no frame of another page's.
func (p *Page) isTab() bool { return p.outer == nil }

// tellGoes tells that p is sent to the address to. The browser takes it there; of a page in
// a frame the one around it tells.
func (p *Page) tellGoes(why, to string) {
	p.pendingWhy = why
	if !p.isTab() {
		return
	}
	if at, err := p.Resolve(to); err == nil {
		to = at
	}
	first, second := "frameScheduledNavigation", "frameRequestedNavigation"
	if strings.HasPrefix(why, "form") {
		first, second = second, first
	}
	p.tellSelf(first, why, to)
	p.tellSelf(second, why, to)
}

// framedIn is the frame of the iframe n, which begins with this if it is new.
func (p *Page) framedIn(n *dom.Node) *frameRecord {
	r := p.framed[n]
	if r == nil {
		p.framesMade++
		r = &frameRecord{id: newTargetID(), place: p.framesMade, name: n.Get("name"), first: fetch.NewDocumentID()}
		if p.framed == nil {
			p.framed = map[*dom.Node]*frameRecord{}
		}
		p.framed[n] = r
		if f := p.frames[n]; f != nil && f.name != nil && f.name.target == nil {
			f.name.id = r.id
		}
		p.tellFrame(FrameStep{Event: "frameAttached", Frame: r.id, Parent: p.FrameID(), Stack: p.stackNow(), Loader: r.first})
	}
	return r
}

// FrameIn names the frame of the iframe n, "" if it has none.
func (p *Page) FrameIn(n *dom.Node) string {
	if r := p.framed[n]; r != nil {
		return r.id
	}
	return ""
}

// frameBegins notes that the iframe n goes to address, and names the load. why is the
// protocol's reason for it.
func (p *Page) frameBegins(n *dom.Node, address, why string) (loader string) {
	r := p.framedIn(n)
	kind, asked := "differentDocument", why == toolsSend
	if f := p.frames[n]; f != nil && f.name != nil {
		switch f.name.trail.next.how {
		case "reload":
			why, kind = "reload", "reload"
		case "traverse":
			kind = "historyDifferentDocument"
		}
	}
	r.loader = fetch.NewDocumentID()
	again := r.begun
	there := !again && !r.far && blankAddress(address) != "" && blankOf(n) != "" && n.Get("srcdoc") == ""
	if there { // it stays with the empty document that it began with
		r.loader = r.first
	}
	if r.begun = true; !again {
		why = "initialFrameNavigation"
	}
	tell := func(event, why string) {
		p.tellFrame(FrameStep{Event: event, Frame: r.id, Why: why, URL: address, Loader: r.loader})
	}
	form := strings.HasPrefix(why, "form")
	if again && !r.far && !form && !asked {
		tell("frameScheduledNavigation", why)
	}
	if !asked {
		tell("frameRequestedNavigation", why)
	}
	if again && !r.far && form {
		tell("frameScheduledNavigation", why)
	}
	if r.far { // the target that shows it until now has the rest
		if sub := p.FramePage(n); sub != nil {
			p = sub
		} else {
			return r.loader
		}
	} else if there {
		return r.loader
	}
	tell("frameStartedNavigating", kind)
	tell("frameStartedLoading", "")
	if again && !asked {
		tell("frameClearedScheduledNavigation", "")
	}
	return r.loader
}

// toolsSend is the reason that frameBegins has for GoFrame: no page asks for it.
const toolsSend = "tools"

// GoFrame sends the frame id, in p or in a frame of p, to an address, for the developer
// tools. loader names the load, or is empty if the document stays. ok is false if there is
// no such frame.
func (p *Page) GoFrame(id, to string) (loader string, ok bool) {
	for n, r := range p.framed {
		if r.id == id && p.EnsureJS() == nil {
			if f := p.frames[n]; f != nil && f.page != nil {
				if y, same := f.page.GoToFragment(to); same {
					var res ClickResult
					p.frameResult(n, f, ClickResult{ScrollTo: y}, &res)
					return "", true
				}
			}
			before := r.loader
			p.frameWhy = toolsSend
			p.goFrameFrom(n, to, Referral{})
			if p.frameWhy = ""; r.loader != before {
				loader = r.loader
			}
			return loader, true
		}
		if sub := p.FramePage(n); sub != nil && !r.far {
			if loader, ok = sub.GoFrame(id, to); ok {
				return loader, true
			}
		}
	}
	return "", false
}

// frameShows notes that a load of the iframe n has brought a document. src.url is where
// it is from, and failed says that it can't be shown.
func (p *Page) frameShows(n *dom.Node, src frameSource, failed bool) {
	r := p.framed[n]
	if r == nil || src.loader == "" {
		return
	}
	if was := p.FramePage(n); was != nil {
		if p.partsGone(was, r.far); !r.far {
			p.frames[n].engineGone()
		}
	}
	blank := blankAddress(src.url) != ""
	r.src = src.url
	r.info = FrameInfo{Loader: src.loader, URL: src.url, Mime: "text/html", Origin: src.origin}
	switch {
	case p.opaque || sandboxed(n):
		r.info.Origin = "://"
	case src.inherits && p.files || !src.inherits && fetch.SchemeOf(src.url) == "file":
		r.info.Origin = "file://"
	case src.origin == "" || src.origin == "null":
		r.info.Origin = "://"
	}
	switch u := src.url; {
	case src.inherits && n.HasAttr("srcdoc") && (n.Get("srcdoc") == "" || !blank && src.markup != ""):
		r.info.URL = aboutSrcdoc
	case src.answer != nil:
		r.info.Mime = mimeOf(src.answer.Header, "text/plain")
		fallthrough
	default:
		r.info.Secure = p.secure && fetch.SecureContext(u)
	}
	if src.inherits || blank {
		r.info.Secure = p.secure
	}
	if failed || src.failed != nil {
		r.info.Failed, r.info.URL, r.info.Origin, r.info.Secure = src.url, "chrome-error://chromewebdata/", "://", false
	}
	far := !failed && p.isApart(n, src)
	switch was := r.far; {
	case far:
		if r.far = true; !was {
			p.tellFrame(FrameStep{Event: "frameDetached", Frame: r.id, Why: "swap"})
		}
		return
	case was:
		r.far = false
		p.tellFrame(FrameStep{Event: "frameAttached", Frame: r.id, Parent: p.FrameID()})
	}
	p.tellFrame(FrameStep{Event: "frameNavigated", Frame: r.id, Why: "Navigation", Info: p.frameInfo(n, r), Comes: r.comes})
}

// frameHere tells that the page of the iframe n is there, or that none comes.
func (p *Page) frameHere(n *dom.Node) {
	if r := p.framed[n]; r != nil && r.comes {
		r.comes = false
		p.tellFrame(FrameStep{Event: FrameHere, Frame: r.id})
	}
}

// frameEnds notes that a load of the iframe n is over once its event has been told, and
// frameEnded tells of that.
func (p *Page) frameEnds(n *dom.Node, loader string) {
	if r := p.framed[n]; r != nil {
		r.ending = loader
	}
}

func (p *Page) frameEnded(n *dom.Node) {
	if r := p.framed[n]; r != nil && r.ending != "" {
		loader := r.ending
		r.ending = ""
		p.frameStops(n, loader)
	}
}

// frameStays ends a load of the iframe n that brought nothing to show: the frame stays as it
// was. loaded lets go of what waits for the load, which has no event.
func (p *Page) frameStays(n *dom.Node, loader string, loaded func()) {
	p.dropped = true
	loaded()
	p.dropped = false
	if r := p.framed[n]; r != nil && r.far && r.loader == loader {
		if sub := p.FramePage(n); sub != nil {
			sub.tellSelf("frameStoppedLoading", "", "")
		}
	}
	p.frameStops(n, loader)
}

// frameStops tells that a load of the iframe n is over, unless another one has begun.
func (p *Page) frameStops(n *dom.Node, loader string) {
	if r := p.framed[n]; r != nil && r.loader == loader && !r.far && !p.dropped {
		p.tellFrame(FrameStep{Event: "frameStoppedLoading", Frame: r.id})
	}
}

func (p *Page) frameInfo(n *dom.Node, r *frameRecord) FrameInfo {
	i := r.info
	if i.Loader == "" { // its first load is on the way
		i = FrameInfo{Loader: r.first, Mime: "text/html", Origin: p.origin, Secure: p.secure}
		if p.opaque || sandboxed(n) || p.origin == "" || p.origin == "null" {
			i.Origin, i.Barred = "://", true
		}
	}
	i.ID, i.Parent, i.Name = r.id, p.FrameID(), r.name
	if f := p.frames[n]; f != nil && f.name != nil {
		i.Name = f.name.get()
	}
	i.Name = cmp.Or(i.Name, n.Get("id"))
	if sub := p.FramePage(n); sub != nil && !r.far {
		i.Isolated = sub.Isolated()
	}
	if f := p.frames[n]; f != nil && f.page != nil && f.src.loader == i.Loader && !r.far && i.Failed == "" && f.page.URL != r.src && f.page.URL != "" && i.URL != aboutSrcdoc {
		i.URL = f.page.URL // its scripts have changed that
	}
	return i
}

// FramesTold tells of the frames that are not in the document any more, the oldest first.
func (p *Page) FramesTold() {
	var gone []*dom.Node
	for n := range p.framed {
		if !p.inDocument(n) {
			gone = append(gone, n)
		}
	}
	slices.SortFunc(gone, func(a, b *dom.Node) int { return cmp.Compare(p.framed[a].place, p.framed[b].place) })
	for _, n := range gone {
		if r := p.framed[n]; r != nil {
			p.frameLeft(n, r)
		}
	}
}

func (p *Page) frameLeft(n *dom.Node, r *frameRecord) {
	p.frameHere(n)
	p.tellFrame(FrameStep{Event: "frameSubtreeWillBeDetached", Frame: r.id})
	if sub := p.FramePage(n); sub != nil && r.far {
		sub.apartGone(sub)
	} else if sub != nil {
		p.partsGone(sub, false)
	}
	delete(p.framed, n)
	p.tellFrame(FrameStep{Event: "frameDetached", Frame: r.id, Why: "remove"})
}

// framesBegin tells of the iframes that the parser has brought, in their order, and of
// the empty page in those that go nowhere.
func (p *Page) framesBegin() {
	if !p.newFrames {
		return
	}
	p.newFrames = false
	var l []*dom.Node
	p.Doc.WalkShadow(func(n *dom.Node) {
		if r := p.framed[n]; n.Tag == "iframe" && (r == nil || !r.begun && blankOf(n) != "") { // a script may have looked at an empty one
			l = append(l, n)
		}
	})
	for _, n := range l {
		switch r := p.framedIn(n); {
		case !isFrame(n):
			p.tellBlank(n)
			p.showBlank(n)
		case blankOf(n) != "" && n.Get("srcdoc") == "" && p.bound[n] == 0:
			p.tellBlank(n)
			r.parsed = true
		}
	}
}

// tellBlank tells that the iframe n shows an empty page, unless framesBegin has.
func (p *Page) tellBlank(n *dom.Node) {
	if r := p.framed[n]; r != nil && r.parsed {
		if r.parsed = false; r.loader == r.first {
			return
		}
	}
	address := cmp.Or(blankOf(n), aboutBlank)
	loader := p.frameBegins(n, address, "scriptInitiated")
	r := p.framed[n]
	first := r.info.Loader == ""
	p.frameShows(n, frameSource{loader: loader, url: address, inherits: true, origin: p.origin}, false)
	if first {
		p.tellFrame(FrameStep{Event: "frameStartedLoading", Frame: r.id})
	}
	p.tellLife(n, "DOMContentLoaded", "load")
	p.frameStops(n, loader)
}

// showBlank gives the iframe n, which goes nowhere, its page while the developer tools look at
// the engines of the frames. Otherwise a script that needs it does (blankFrame).
func (p *Page) showBlank(n *dom.Node) {
	if p.frames[n] == nil && p.isWatched() && !isFrame(n) && p.framed[n] != nil && p.blankFrame(n) {
		p.frames[n].page.engineCame()
	}
}

// tellWithin tells that p has another address without another document. asked is the
// reason why it was sent there, if it was.
func (p *Page) tellWithin(why, asked string) {
	if asked != "" {
		p.tellSelf("frameScheduledNavigation", asked, p.URL)
	}
	p.tellSelf("frameStartedLoading", "", "")
	p.tellSelf("navigatedWithinDocument", why, p.URL)
	p.tellSelf("frameStoppedLoading", "", "")
	if asked != "" {
		p.tellSelf("frameClearedScheduledNavigation", "", "")
	}
}

// withFrameLoad is ctx for the request of the document that the iframe n goes to. The
// target that shows the frame now is told of it.
func (p *Page) withFrameLoad(ctx context.Context, n *dom.Node) context.Context {
	r := p.framedIn(n)
	if f := p.frames[n]; r.far && f != nil && f.name != nil && f.name.target != nil {
		return fetch.WithFrame(fetch.WithInnerWatch(ctx, &f.name.target.watch), "", "")
	}
	if ctx = fetch.WithFrame(ctx, r.id, ""); sandboxed(n) && !p.opaque {
		ctx = fetch.WithSealed(ctx)
	}
	return ctx
}

// partsGone tells that the frames in sub, a frame's page, go with it. far: sub is what
// another target shows, which is told instead of that of p.
func (p *Page) partsGone(sub *Page, far bool) {
	if far {
		p = sub
	}
	for _, n := range sub.framesInOrder() {
		r := sub.framed[n]
		if in := sub.FramePage(n); in != nil {
			p.partsGone(in, r.far)
		}
		p.tellFrame(FrameStep{Event: "frameDetached", Frame: r.id, Why: "remove"})
	}
	sub.framed = nil
}

// apartGone tells that p goes, which is what a target shows, with the frames in it that are
// targets too: the browser tells of those, and nobody of the others. in is p, or a frame's
// page in it.
func (p *Page) apartGone(in *Page) {
	for _, n := range in.framesInOrder() {
		r, sub := in.framed[n], in.FramePage(n)
		if r.far {
			if sub != nil {
				sub.apartGone(sub)
			}
			p.tellFrame(FrameStep{Event: "frameDetached", Frame: r.id, Why: "remove"})
		} else if sub != nil {
			p.apartGone(sub)
		}
	}
	in.framed = nil
}

// framesInOrder is the frames as they came, which is the order that Chromium has too.
func (p *Page) framesInOrder() []*dom.Node {
	return slices.SortedFunc(maps.Keys(p.framed), func(a, b *dom.Node) int { return p.framed[a].place - p.framed[b].place })
}

// FrameTree calls fn for each frame of p that belongs to the same target, in the order
// that they came, with the page that it shows: nil if there is none, for an empty frame, or
// one that still loads, that no script has looked at.
func (p *Page) FrameTree(fn func(i FrameInfo, sub *Page)) {
	for _, n := range p.framesInOrder() {
		if r := p.framed[n]; !r.far {
			fn(p.frameInfo(n, r), p.FramePage(n))
		}
	}
}

// tellOpened tells of document.open in p. A document without an address of its own has that
// of the page that opened it from then on.
func (p *Page) tellOpened() {
	if p.holder == nil {
		return
	}
	if r := p.holder.framed[p.heldIn]; r != nil {
		at, _, _ := strings.Cut(p.URL, "#")
		if at == aboutBlank || at == aboutSrcdoc {
			at, _, _ = strings.Cut(p.holder.URL, "#")
		}
		if r.info.Loader != "" {
			r.info.URL = at
		}
		i := p.holder.frameInfo(p.heldIn, r)
		i.URL = at
		p.tellFrame(FrameStep{Event: "documentOpened", Frame: r.id, Info: i})
	}
}

// MimeType is what the server called the page.
func (p *Page) MimeType() string { return p.mimeType }

func (o *Options) mimeOf() string {
	h := o.Header
	if o.Answer != nil {
		h = o.Answer.Header
	}
	return mimeOf(h, cmp.Or(o.mime, "text/html"))
}

func mimeOf(h http.Header, or string) string {
	kind, _, _ := strings.Cut(fetch.ContentType(h), ";")
	return cmp.Or(strings.ToLower(strings.TrimSpace(kind)), or)
}

// tellResize tells that the view of the tab's page has another size.
func (p *Page) tellResize() {
	if p.outer == nil {
		p.tellSelf("frameResized", "", "")
	}
}

// seat is the place of a page in another one when it came: for a page that is a target of
// its own, whose goroutine can't look there.
type seat struct {
	is           bool
	parent, name string
}

// Seat gives the frame that the page's frame is in, which is empty for the page of the tab,
// and the name of its own. A page that is in no frame has none.
func (p *Page) Seat() (parent, name string, ok bool) { return p.seat.parent, p.seat.name, p.seat.is }

// Opaque reports whether the page has an origin that is like no other, as in a sandbox.
func (p *Page) Opaque() bool { return p.opaque }

// Isolable reports whether the policies let the page be isolated.
func (p *Page) Isolable() bool { return p.isolation.may }
