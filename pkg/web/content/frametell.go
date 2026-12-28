package content

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/dom"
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
	At     time.Time
}

// Parsed is the FrameStep's Event for the end of the document of a tab's page. The protocol has no
// such event.
const Parsed = "parsed"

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
	id     string
	place  int    // the frames of the page are numbered as they come
	name   string // as the element had it when the frame began
	begun  bool   // it has been sent somewhere
	far    bool   // another target shows it
	loader string // of the last load that began
	src    string // the address that its page has got
	first  string // names the empty document that it has until its own comes
	ending string // the load whose event is on its way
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

// framedIn is the frame of the iframe n, which begins with this if it is new.
func (p *Page) framedIn(n *dom.Node) *frameRecord {
	r := p.framed[n]
	if r == nil {
		p.framesMade++
		r = &frameRecord{id: newTargetID(), place: p.framesMade, name: n.Get("name")}
		if p.framed == nil {
			p.framed = map[*dom.Node]*frameRecord{}
		}
		p.framed[n] = r
		if f := p.frames[n]; f != nil && f.name != nil && f.name.target == nil {
			f.name.id = r.id
		}
		var stack []fetch.StackFrame
		if by := p.initiatedBy(n); by != nil {
			stack = by.Stack
		}
		p.tellFrame(FrameStep{Event: "frameAttached", Frame: r.id, Parent: p.FrameID(), Stack: stack})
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
	kind := "differentDocument"
	if f := p.frames[n]; f != nil && f.name != nil {
		switch f.name.trail.next.how {
		case "reload":
			why, kind = "reload", "reload"
		case "traverse":
			kind = "historyDifferentDocument"
		}
	}
	r.loader = fetch.NewID()
	if p.namesLoad != nil {
		p.namesLoad(r.loader)
	}
	again := r.begun
	if r.begun = true; !again {
		why = "initialFrameNavigation"
	}
	tell := func(event, why string) {
		p.tellFrame(FrameStep{Event: event, Frame: r.id, Why: why, URL: address, Loader: r.loader})
	}
	if again && !r.far {
		tell("frameScheduledNavigation", why)
	}
	tell("frameRequestedNavigation", why)
	if r.far || !again && blankOf(n) != "" && n.Get("srcdoc") == "" {
		return r.loader // told by the other target; or it is there already
	}
	tell("frameStartedNavigating", kind)
	tell("frameStartedLoading", "")
	if again {
		tell("frameClearedScheduledNavigation", "")
	}
	return r.loader
}

// frameShows notes that a load of the iframe n has brought a document. src.url is where
// it is from, and failed says that it can't be shown.
func (p *Page) frameShows(n *dom.Node, src frameSource, failed bool) {
	r := p.framed[n]
	if r == nil || src.loader == "" {
		return
	}
	if was := p.FramePage(n); was != nil && !r.far {
		p.partsGone(was)
	}
	blank := blankAddress(src.url) != ""
	r.src = src.url
	r.info = FrameInfo{Loader: src.loader, URL: src.url, Mime: "text/html", Origin: src.origin}
	if p.opaque || sandboxed(n) || src.origin == "" || src.origin == "null" {
		if r.info.Origin = "://"; fetch.SchemeOf(src.url) == "file" && !p.opaque && !sandboxed(n) {
			r.info.Origin = "file://"
		}
	}
	switch u := src.url; {
	case src.inherits && !blank && src.markup != "" && n.Get("srcdoc") != "":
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
	if failed {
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
	p.tellFrame(FrameStep{Event: "frameNavigated", Frame: r.id, Why: "Navigation", Info: p.frameInfo(n, r)})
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

// frameStops tells that a load of the iframe n is over, unless another one has begun.
func (p *Page) frameStops(n *dom.Node, loader string) {
	if r := p.framed[n]; r != nil && r.loader == loader && !r.far && !p.dropped {
		p.tellFrame(FrameStep{Event: "frameStoppedLoading", Frame: r.id})
	}
}

func (p *Page) frameInfo(n *dom.Node, r *frameRecord) FrameInfo {
	i := r.info
	if i.Loader == "" { // its first load is on the way
		if r.first == "" {
			r.first = fetch.NewID()
		}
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

// FramesTold tells of the frames that are not in the document any more.
func (p *Page) FramesTold() {
	for n, r := range p.framed {
		if p.inDocument(n) {
			continue
		}
		p.frameLeft(n, r)
	}
}

func (p *Page) frameLeft(n *dom.Node, r *frameRecord) {
	p.tellFrame(FrameStep{Event: "frameSubtreeWillBeDetached", Frame: r.id})
	if sub := p.FramePage(n); sub != nil && !r.far {
		p.partsGone(sub)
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
		if n.Tag == "iframe" && p.framed[n] == nil {
			l = append(l, n)
		}
	})
	for _, n := range l {
		if p.framedIn(n); !isFrame(n) {
			p.tellBlank(n)
		}
	}
}

// tellBlank tells that the iframe n shows an empty page.
func (p *Page) tellBlank(n *dom.Node) {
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
	return fetch.WithFrame(ctx, r.id, "")
}

// partsGone tells that the frames in sub, a frame's page, go with it.
func (p *Page) partsGone(sub *Page) {
	for _, n := range sub.framesInOrder() {
		r := sub.framed[n]
		if in := sub.FramePage(n); in != nil && !r.far {
			p.partsGone(in)
		}
		p.tellFrame(FrameStep{Event: "frameDetached", Frame: r.id, Why: "remove"})
	}
	sub.framed = nil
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

// tellOpened tells of document.open in p.
func (p *Page) tellOpened() {
	if p.holder == nil {
		return
	}
	if r := p.holder.framed[p.heldIn]; r != nil {
		p.tellFrame(FrameStep{Event: "documentOpened", Frame: r.id, Info: p.holder.frameInfo(p.heldIn, r)})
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

// frameWith is the iframe whose frame has the name id, in p or in the frames in it, and the
// page that it is in.
func (p *Page) frameWith(id string) (*dom.Node, *Page) {
	for n, r := range p.framed {
		if r.id == id {
			return n, p
		}
		if sub := p.FramePage(n); sub != nil {
			if n, in := sub.frameWith(id); n != nil {
				return n, in
			}
		}
	}
	return nil, nil
}

// HasFrame reports whether there is such a frame.
func (p *Page) HasFrame(id string) bool { n, _ := p.frameWith(id); return n != nil }

// GoFrame sends a frame to an address, for the developer tools. named is told of the name that
// the load has before it can end; it isn't called if the address is within the document there.
func (p *Page) GoFrame(id, to, referrer string, named func(loader string)) {
	n, in := p.frameWith(id)
	if n == nil {
		return
	}
	if sub := in.FramePage(n); sub != nil {
		if at, _, _ := strings.Cut(sub.URL, "#"); strings.HasPrefix(to, at+"#") {
			_, _ = sub.GoToFragment(to)
			p.frameDirty = true
			return
		}
	}
	in.namesLoad = named
	in.goFrameFrom(n, to, Referral{Referrer: referrer})
	in.namesLoad = nil
	p.frameDirty = true
}
