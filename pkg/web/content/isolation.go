package content

import (
	"context"
	"net/http"
	"net/url"
	"sync"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
)

// Pages that keep other origins out may share memory between threads: a script
// that can count time that way could read what else is in the process
// (https://html.spec.whatwg.org/C/#cross-origin-isolated). A tab is isolated when
// its page asks for both, Cross-Origin-Opener-Policy: same-origin and a
// Cross-Origin-Embedder-Policy, and then holds only what agreed to be there.

// isolation is what a page has of that. It doesn't change.
type isolation struct {
	embedder string         // the Cross-Origin-Embedder-Policy, see fetch.EmbedderPolicy
	group    *isolatedGroup // that the tab's page is isolated in, nil if it isn't
	may      bool           // the pages around this one let it use that
}

// shares is what the scripts of a page of origin share memory in, or nil if
// self.crossOriginIsolated is false for them.
func (i isolation) shares(origin string) *js.Shares {
	if i.group == nil || !i.may {
		return nil
	}
	if origin == "" {
		return new(js.Shares) // it is like no other
	}
	i.group.mu.Lock()
	defer i.group.mu.Unlock()
	s := i.group.by[origin]
	if s == nil {
		s = new(js.Shares)
		i.group.by[origin] = s
	}
	return s
}

// isolatedGroup is that of isolated tabs that know of each other. The pages of
// one origin in it, and their workers, may share memory.
type isolatedGroup struct {
	mu sync.Mutex
	by map[string]*js.Shares
}

func newIsolatedGroup() *isolatedGroup { return &isolatedGroup{by: map[string]*js.Shares{}} }

// openerAndEmbedder is the opener policy of an isolated page, apart from that of
// one without an embedder policy.
const openerAndEmbedder = "same-origin-plus-coep"

// isolate finds out for a document at u what it has, and gives the opener policy
// it came with, "" in a frame. origin is its own, "" for none.
func (opt *Options) isolate(u *url.URL, origin string, secure bool) (i isolation, opener string) {
	i = opt.isolation
	switch {
	case u != nil && u.Scheme == "about" && u.Opaque == "blank" && opt.Window != nil && opt.Window.tab == nil:
		i, opener = opt.Window.opened() // of the page that opened it
		return i, opener
	case opt.inheritsEmbedder(u):
	case secure:
		i.embedder = fetch.EmbedderPolicy(opt.Header)
	default:
		i.embedder = ""
	}
	if opt.IframeDepth == 0 {
		i.group, i.may = nil, true
		if secure && u != nil && fetch.Trustworthy(u) && u.Scheme != "blob" && u.Scheme != "data" {
			opener = fetch.OpenerPolicy(opt.Header)
		}
		if opener == "same-origin" && i.embedder != "" {
			opener, i.group = openerAndEmbedder, newIsolatedGroup() // or that of its window, see enter
		}
	}
	if own := opt.Header.Values("Permissions-Policy"); len(own) > 0 {
		if ok, said := fetch.PolicySays(own, "cross-origin-isolated", origin); said && !ok {
			i.may = false
		}
	}
	return i, opener
}

// swapsGroup reports whether a page with the opener policy to leaves the windows
// that know of the page before it, which had from. first is that there was only
// the empty page that a new window begins with
// (ShouldSwapBrowsingInstanceForCrossOriginOpenerPolicy).
func swapsGroup(from, to string, sameOrigin, first bool) bool {
	switch {
	case to == "":
		return from == "same-origin" || from == openerAndEmbedder || from == "same-origin-allow-popups" && !first
	case from != to || !sameOrigin:
		return true
	}
	return to == "noopener-allow-popups" && first
}

// inheritsEmbedder reports whether the document at u has the policy of the page
// that made it, not one of its own.
func (opt *Options) inheritsEmbedder(u *url.URL) bool {
	return opt.IframeDepth > 0 && (opt.srcdoc || opt.origin != "" && opt.Header == nil && u != nil && u.Scheme != "http" && u.Scheme != "https" || localScheme(u))
}

func localScheme(u *url.URL) bool {
	return u == nil || u.Scheme == "about" || u.Scheme == "blob" || u.Scheme == "data"
}

// isolationIn is what a document of origin starts with in the frame n of p.
func (p *Page) isolationIn(n *dom.Node, origin string) isolation {
	if p.opaque || sandboxed(n) {
		origin = "null"
	}
	i := p.isolation
	i.may = i.may && allows(n.Get("allow"), "cross-origin-isolated", p.origin, origin, origin != "null" && origin == p.origin)
	return i
}

// refusesEmbedding reports whether p can't show the answer h from address in a
// frame, because it doesn't say that it keeps others out as p does
// (NavigationRequest::CheckResponseAdherenceToCoep).
func (p *Page) refusesEmbedding(h http.Header, address string) error {
	if p.isolation.embedder == "" || fetch.EmbedderPolicy(h) != "" {
		return nil
	}
	if u, err := url.Parse(address); err != nil || localScheme(u) {
		return err
	}
	return &fetch.BlockedError{Reason: fetch.FrameNeedsCOEP}
}

// isolate gives w, whose script is here, what it has. Until then that is what the
// page that asked for it has. An error is that the page may not have such a
// worker (DedicatedWorkerHost::CheckCOEP).
func (w *worker) isolate(secure bool) error {
	of := w.isolation
	i := isolation{embedder: of.embedder}
	scheme := fetch.SchemeOf(w.url)
	if local := scheme == "blob" || scheme == "data"; !local && secure {
		i.embedder = fetch.EmbedderPolicy(w.header)
	} else if !local {
		i.embedder = ""
	}
	switch {
	case w.shared: // a process of its own, which is never isolated
	case w.sw != nil:
		if i.may = true; i.embedder != "" {
			i.group = newIsolatedGroup()
		}
	case of.embedder != "" && i.embedder == "":
		return &fetch.BlockedError{Reason: fetch.FrameNeedsCOEP}
	default:
		i.group, i.may = of.group, of.may && scheme != "data"
	}
	w.isolation = i
	return nil
}

// embedding is ctx for the requests of a page with i.
func (i isolation) embedding(ctx context.Context, origin string) context.Context {
	return fetch.WithEmbedder(ctx, i.embedder, origin)
}
