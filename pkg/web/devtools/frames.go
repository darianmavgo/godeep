package devtools

import (
	"cmp"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"godeep/pkg/web/content"
	"godeep/pkg/web/fetch"
)

// The frames in the page shown: Page's events of them, and how other domains find the
// page of one. content.FrameStep tells what becomes of them.

// frame is the protocol's Page.Frame.
type frame struct {
	ID             string         `json:"id"`
	Parent         string         `json:"parentId,omitempty"`
	LoaderID       string         `json:"loaderId"`
	Name           *string        `json:"name,omitempty"` // not of the page's own
	URL            string         `json:"url"`
	Fragment       string         `json:"urlFragment,omitempty"`
	Domain         string         `json:"domainAndRegistry"`
	SecurityOrigin string         `json:"securityOrigin"`
	AdStatus       map[string]any `json:"adFrameStatus"`
	Details        map[string]any `json:"securityOriginDetails"`
	MimeType       string         `json:"mimeType"`
	Unreachable    string         `json:"unreachableUrl,omitempty"`
	SecureContext  string         `json:"secureContextType"`
	CrossOrigin    string         `json:"crossOriginIsolatedContextType"`
	GatedAPIs      []any          `json:"gatedAPIFeatures"`
}

func (s *Session) frameOf(i content.FrameInfo) frame {
	address, fragment, has := strings.Cut(i.URL, "#")
	if has {
		fragment = "#" + fragment
	}
	f := frame{ID: cmp.Or(i.ID, s.FrameID()), LoaderID: i.Loader, URL: address, Fragment: fragment, SecurityOrigin: cmp.Or(i.Origin, "://"), MimeType: cmp.Or(i.Mime, "text/html"),
		Unreachable: i.Failed, SecureContext: "InsecureScheme", CrossOrigin: "NotIsolated", GatedAPIs: []any{}, AdStatus: map[string]any{"adFrameType": "none"}}
	if i.ID != "" && i.ID != s.FrameID() {
		f.Parent, f.Name = cmp.Or(i.Parent, s.FrameID()), &i.Name
		f.AdStatus["explanations"] = []any{}
	}
	local := false
	if u, err := url.Parse(f.SecurityOrigin); err == nil {
		local = fetch.Local(u.Hostname())
	}
	f.Details = map[string]any{"isLocalhost": local}
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		f.Domain = domainAndRegistry(u)
	}
	if i.Barred {
		f.CrossOrigin = "NotIsolatedFeatureDisabled"
	}
	if i.Isolated {
		f.CrossOrigin, f.GatedAPIs = "Isolated", []any{"SharedArrayBuffers", "SharedArrayBuffersTransferAllowed"}
	}
	if !i.Secure && fetch.SecureContext(i.Origin) { // it would be, but for a page around it
		f.SecureContext = "InsecureAncestor"
	}
	if i.Secure {
		if f.SecureContext = "Secure"; local {
			f.SecureContext = "SecureLocalhost"
		}
	}
	return f
}

// frame is the page's own.
func (s *Session) frame() frame {
	i := content.FrameInfo{Loader: s.LoaderID(), URL: "about:blank"}
	if s.page == nil {
		return s.frameOf(i)
	}
	i.URL = cmp.Or(s.page.URL, i.URL)
	i.Isolated = s.page.Isolated()
	if u, err := url.Parse(i.URL); err == nil && u.Scheme == "file" {
		i.Origin = "file://"
	} else if err == nil && u.Host != "" {
		i.Origin = fetch.Origin(u)
	}
	if s.page.Opaque() {
		i.Origin = ""
	}
	i.Mime = s.page.MimeType()
	i.Secure = s.page.Secure() && fetch.SecureContext(i.URL)
	if s.page.Failure != nil { // the browser's own page has no address of a site
		i.Failed, i.URL, i.Origin, i.Secure = i.URL, "chrome-error://chromewebdata/", "", false
	}
	f := s.frameOf(i)
	if parent, name, ok := s.page.Seat(); ok {
		if i, sub := s.target.(inspected); sub {
			parent = cmp.Or(parent, i.Tab())
		}
		f.Parent, f.Name = cmp.Or(parent, s.outer()), &name
		f.AdStatus["explanations"] = []any{}
	}
	if !s.page.Isolable() {
		f.CrossOrigin = "NotIsolatedFeatureDisabled"
	}
	return f
}

// frameTree is that of the page and the frames in it. with adds to one of them.
func (s *Session) frameTree(with func(page *content.Page, of map[string]any)) map[string]any {
	var in func(f frame, p *content.Page) map[string]any
	in = func(f frame, p *content.Page) map[string]any {
		m := map[string]any{"frame": f}
		if with != nil {
			with(p, m)
		}
		var kids []any
		if p != nil {
			p.FrameTree(func(i content.FrameInfo, sub *content.Page) { kids = append(kids, in(s.frameOf(i), sub)) })
		}
		if len(kids) > 0 {
			m["childFrames"] = kids
		}
		return m
	}
	return in(s.frame(), s.page)
}

// pageOf is the page in the frame with an id, or nil.
func (s *Session) pageOf(id string) (found *content.Page) {
	if s.page == nil || id == s.FrameID() {
		return s.page
	}
	var in func(p *content.Page)
	in = func(p *content.Page) {
		p.FrameTree(func(i content.FrameInfo, sub *content.Page) {
			if i.ID == id {
				found = sub
			}
			if sub != nil && found == nil {
				in(sub)
			}
		})
	}
	in(s.page)
	return found
}

// loaderOf names the document in the frame with an id.
func (s *Session) loaderOf(id string) (loader string) {
	if id == s.FrameID() {
		return s.frame().LoaderID
	}
	var in func(p *content.Page)
	in = func(p *content.Page) {
		p.FrameTree(func(i content.FrameInfo, sub *content.Page) {
			if i.ID == id {
				loader = s.frameOf(i).LoaderID
			}
			if sub != nil && loader == "" {
				in(sub)
			}
		})
	}
	if s.page != nil {
		in(s.page)
	}
	return loader
}

// siteOf is the page that has the site of the frame named id: its own, or the one around
// it for an empty frame that shows none.
func (s *Session) siteOf(id string) (found *content.Page) {
	if p := s.pageOf(id); p != nil || s.page == nil {
		return p
	}
	var in func(p *content.Page)
	in = func(p *content.Page) {
		p.FrameTree(func(i content.FrameInfo, sub *content.Page) {
			if i.ID == id {
				found = p
			}
			if sub != nil && found == nil {
				in(sub)
			}
		})
	}
	in(s.page)
	return found
}

// frameID is the protocol's name for a frame that content or fetch names id.
func (s *Session) frameID(id string) string { return cmp.Or(id, s.FrameID()) }

// followed tells the client of the frames. What becomes of those in a page that the tab
// doesn't show yet is told once it does: until then the client's commands are of the page before.
type followed struct {
	s     *Session
	mu    sync.Mutex
	on    bool
	shown *content.Page
	early map[*content.Page][]earlyStep
	keeps bool // also those of the page shown, for a moment

	scheduled atomic.Bool // the page is about to go somewhere
}

type earlyStep struct {
	*content.FrameStep
	nr int64 // see Session.arrivals
}

// hears reports whether the client is told.
func (f *followed) hears() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on
}

// listen has the client told from now on.
func (f *followed) listen() (stop func()) {
	f.mu.Lock()
	f.on = true
	f.mu.Unlock()
	end := f.s.target.Watch().ListenFirst(f.step)                                  // Page.frameStartedNavigating comes before the request
	if i, ok := f.s.target.(inspected); ok && i.Kind() == "iframe" && f.s.held() { // in Chromium that waits before its document comes
		f.s.target.Do(func(p *content.Page) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.on && p != nil && p == f.shown {
				f.s.Event("Page.frameNavigated", map[string]any{"frame": f.s.frame(), "type": "Navigation"})
			}
		})
	}
	return func() {
		end()
		f.mu.Lock()
		f.on, f.early = false, nil
		f.mu.Unlock()
	}
}

func (f *followed) step(step any) {
	switch t := step.(type) {
	case *fetch.Sent:
		if t.Kind == "document" && t.Redirect == nil && t.Frame == "" {
			id := f.s.FrameID()
			kind := map[string]string{"reload": "reload", "back_forward": "historyDifferentDocument"}[t.Visit]
			if t.Visit == "reload" && t.Anew {
				kind = "reloadBypassingCache"
			}
			f.s.Event("Page.frameStartedNavigating", map[string]any{"frameId": id, "url": t.URL, "loaderId": t.Document, "navigationType": cmp.Or(kind, "differentDocument")})
			f.s.Event("Page.frameStartedLoading", map[string]any{"frameId": id})
			if f.scheduled.Swap(false) {
				f.s.Event("Page.frameClearedScheduledNavigation", map[string]any{"frameId": id})
			}
		}
	case *content.FrameStep:
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case !f.on, t.Event == content.Parsed:
		case t.Of == f.shown && !f.keeps:
			f.tell(t)
		default:
			if f.early == nil {
				f.early = map[*content.Page][]earlyStep{}
			}
			f.early[t.Of] = append(f.early[t.Of], earlyStep{t, f.s.arrivals.Add(1)})
		}
	}
}

// page is told that the tab shows p now.
func (f *followed) page(p *content.Page) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shown = p
	if f.early = map[*content.Page][]earlyStep{p: f.early[p]}; !f.on || p == nil {
		f.early, f.keeps = nil, false
		return
	}
	f.keeps = true
	f.s.then = append(f.s.then, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		early := f.early[p]
		f.early, f.keeps = nil, false
		for _, t := range early {
			f.s.letGo(t.nr)
			f.tell(t.FrameStep)
			if f.s.upTo != nil {
				f.s.upTo(t.FrameStep)
			}
		}
	})
	how, back := "Navigation", p.Back()
	if back != nil && back.Kept {
		how = "BackForwardCacheRestore"
	}
	if how == "Navigation" && f.s.begins != nil {
		f.s.begins(f.s.FrameID(), f.s.LoaderID())
	}
	f.s.Event("Page.frameNavigated", map[string]any{"frame": f.s.frame(), "type": how})
	if back != nil && !back.Kept {
		why := []any{map[string]any{"type": notKeptType(back.Why), "reason": back.Why}}
		f.s.Event("Page.backForwardCacheNotUsed", map[string]any{"loaderId": f.s.LoaderID(), "frameId": f.s.FrameID(), "notRestoredExplanations": why,
			"notRestoredExplanationsTree": map[string]any{"url": p.URL, "explanations": why, "children": []any{}}})
	}
}

// notKeptType is whose matter a reason of content.Page.WhyNotKept is (MapNotRestoredReasonToType
// and MapBlocklistedFeatureToType in Chromium).
func notKeptType(why string) string {
	switch why {
	case "WebRTC", "OutstandingNetworkRequestOthers", "OutstandingNetworkRequestFetch", "BroadcastChannel", "IndexedDBEvent", "LiveMediaStreamTrack",
		"CacheControlNoStoreCookieModified":
		return "PageSupportNeeded"
	case "WebSocket", "WebLocks", "Unknown":
		return "SupportPending"
	}
	return "Circumstantial"
}

func (f *followed) tell(t *content.FrameStep) {
	switch t.Event {
	case content.FrameLife: // lifecycle.go
		return
	case content.FrameHere:
		f.s.frameHere(t.Frame)
		return
	}
	m := map[string]any{"frameId": f.s.frameID(t.Frame)}
	switch t.Event {
	case "frameClearedScheduledNavigation":
		if m["frameId"] == f.s.FrameID() {
			f.scheduled.Store(false)
		}
	case "domContentEventFired", "loadEventFired":
		m = map[string]any{"timestamp": Timestamp(t.At)}
	case "frameResized":
		m = map[string]any{}
	case "frameAttached":
		m["parentFrameId"] = f.s.frameID(t.Parent)
		if len(t.Stack) > 0 {
			m["stack"] = stackTrace(t.Stack)
		}
	case "frameDetached":
		m["reason"] = t.Why
	case "frameRequestedNavigation":
		m["reason"], m["url"], m["disposition"] = t.Why, t.URL, cmp.Or(t.Where, "currentTab")
	case "windowOpen":
		m = map[string]any{"url": t.URL, "windowName": t.Opens.Name, "windowFeatures": t.Opens.Features, "userGesture": t.Opens.Used}
	case "frameScheduledNavigation":
		m["reason"], m["url"], m["delay"] = t.Why, t.URL, t.Delay.Seconds()
		if f.s.frameID(t.Frame) == f.s.FrameID() && t.Why != "fragment" {
			f.scheduled.Store(true)
		}
	case "frameStartedNavigating":
		m["url"], m["loaderId"], m["navigationType"] = t.URL, t.Loader, t.Why
	case "navigatedWithinDocument":
		m["url"], m["navigationType"] = t.URL, t.Why
	case "frameNavigated":
		if t.Comes {
			f.s.awaitsFrame(t.Frame)
		}
		if f.s.begins != nil {
			f.s.begins(t.Frame, t.Info.Loader)
		}
		m = map[string]any{"frame": f.s.frameOf(t.Info), "type": t.Why}
	case "documentOpened":
		m = map[string]any{"frame": f.s.frameOf(t.Info)}
	}
	f.s.Event("Page."+t.Event, m)
	if f.s.framed != nil {
		f.s.framed(t)
	}
}
